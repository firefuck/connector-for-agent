package gateway

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"relaydesk/internal/client"
	"relaydesk/internal/connector"
	"relaydesk/internal/hostexec"
	"relaydesk/internal/protocol"
	"relaydesk/internal/testutil"
	"strings"
	"testing"
	"time"
)

func startTerminal(t *testing.T, opts connector.LocalOptions) (*Gateway, string, string, *io.PipeWriter, *testutil.SyncBuffer, string, chan error) {
	t.Helper()
	cache, e := os.MkdirTemp("", "rd") // Unix socket paths must stay short.
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(cache) })
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("XDG_SESSION_TYPE", "x11")
	// Takeover reads real keyboards/mice; connector tests cover it.
	opts.NoTakeover = true
	g, admin, _ := fixture(t)
	t.Cleanup(func() { g.Close() })
	device, id := pairDevice(t, admin)
	token := agentToken(t, admin, []string{id})
	config := filepath.Join(t.TempDir(), "connector.json")
	if e := client.SaveConfig(config, client.Config{Gateway: device.URL, ID: id}); e != nil {
		t.Fatal(e)
	}
	in, feed := io.Pipe()
	t.Cleanup(func() { feed.Close() })
	out := &testutil.SyncBuffer{}
	done := make(chan error, 1)
	go func() { done <- connector.RunTerminalConnector(context.Background(), device, config, in, out, opts) }()
	testutil.Eventually(t, "first poll", func() bool { return strings.Contains(out.String(), "paused") }, out.String, func() string {
		select {
		case e := <-done:
			return fmt.Sprint(" connector returned: ", e)
		default:
			return ""
		}
	})
	return g, token, id, feed, out, config, done
}

func TestTerminalMenuGatesAgentsAndStops(t *testing.T) {
	g, token, id, feed, out, config, done := startTerminal(t, connector.LocalOptions{})
	if _, e := g.Call(token, "session_acquire", map[string]any{"device_id": id}); e == nil {
		t.Fatal("agent acquired a terminal connector that was never resumed")
	}
	io.WriteString(feed, "r\n")
	testutil.Eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	info, e := g.Call(token, "system_info", map[string]any{"device_id": id})
	if data, _ := info.(map[string]any); e != nil || data["local_control"] != "terminal" {
		t.Fatalf("system_info: %v %+v", e, info)
	}
	if _, e = g.Call(token, "desktop_click", map[string]any{"device_id": id, "x": 1.0, "y": 1.0}); e == nil || !strings.Contains(e.Error(), "fresh screenshot") {
		t.Fatalf("input without a frame was not refused: %v", e)
	}
	io.WriteString(feed, "p\n")
	testutil.Eventually(t, "pause", func() bool {
		_, e := g.Call(token, "system_info", map[string]any{"device_id": id})
		return e != nil
	})
	if _, e = g.Call(token, "session_acquire", map[string]any{"device_id": id}); e == nil {
		t.Fatal("agent acquired a paused terminal connector")
	}
	io.WriteString(feed, "q\n")
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not end the connector")
	}
	if _, e = os.Stat(config + ".stopped"); e != nil {
		t.Fatal("explicit Stop marker missing:", e)
	}
	if !strings.Contains(out.String(), "Stopping") {
		t.Fatal("no Stop feedback:", out.String())
	}
}

func TestTerminalClosedFailsClosedWithoutStopMarker(t *testing.T) {
	_, _, _, feed, _, config, done := startTerminal(t, connector.LocalOptions{})
	io.WriteString(feed, "r\n")
	feed.Close()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connector kept running after its terminal closed")
	}
	if _, e := os.Stat(config + ".stopped"); !os.IsNotExist(e) {
		t.Fatal("lost terminal must not disable autostart:", e)
	}
}

func TestPersistentSessionHeldUntilLocalPause(t *testing.T) {
	g, token, id, feed, out, _, _ := startTerminal(t, connector.LocalOptions{Persistent: true})
	if !strings.Contains(out.String(), "Persistent session: on") {
		t.Fatal("menu does not show the persistent session:", out.String())
	}
	io.WriteString(feed, "r\n")
	var granted any
	testutil.Eventually(t, "resume", func() bool {
		var e error
		granted, e = g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	if m, _ := granted.(map[string]any); m["persistent"] != true {
		t.Fatalf("lease not persistent: %v", granted)
	}
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e != nil {
		t.Fatal(e)
	}
	g.mu.Lock()
	until := g.leases[id].Until
	g.mu.Unlock()
	if time.Until(until) < 365*24*time.Hour {
		t.Fatal("action shortened the persistent lease to", until)
	}
	io.WriteString(feed, "p\n")
	testutil.Eventually(t, "pause to end the persistent lease", func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		_, held := g.leases[id]
		return !held
	})
}

func TestRootCommandsNeedLocalOptIn(t *testing.T) {
	if os.Geteuid() != 0 {
		if _, e := hostexec.RootMethod(context.Background()); e != nil {
			t.Skip("needs root or passwordless sudo:", e)
		}
	}
	g, token, id, feed, _, _, _ := startTerminal(t, connector.LocalOptions{Root: true})
	io.WriteString(feed, "r\n")
	testutil.Eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	out, e := g.Call(token, "system_exec_root", map[string]any{"device_id": id, "command": "id -u"})
	if m, _ := out.(map[string]any); e != nil || strings.TrimSpace(fmt.Sprint(m["output"])) != "0" {
		t.Fatalf("root command: %v %v", out, e)
	}
	if _, e = hostexec.ExecuteRoot(context.Background(), false, protocol.Command{Action: "system_exec_root", Args: map[string]any{"command": "id -u"}}); e == nil || !strings.Contains(e.Error(), "disabled by the local operator") {
		t.Fatal("root command ran without local opt-in:", e)
	}
}

func TestTerminalKickLogAndAutoPause(t *testing.T) {
	g, token, id, feed, out, _, _ := startTerminal(t, connector.LocalOptions{})
	io.WriteString(feed, "r\n")
	testutil.Eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e != nil {
		t.Fatal(e)
	}
	io.WriteString(feed, "l\n")
	testutil.Eventually(t, "log entry", func() bool {
		return strings.Contains(out.String(), "system_info") && strings.Contains(out.String(), " ok")
	}, out.String)
	io.WriteString(feed, "k\n")
	testutil.Eventually(t, "kick to drop the lease", func() bool {
		_, e := g.Call(token, "system_info", map[string]any{"device_id": id})
		return e != nil && strings.Contains(e.Error(), "session_acquire")
	})
	io.WriteString(feed, "r 1s\n")
	testutil.Eventually(t, "auto-pause", func() bool { return strings.Contains(out.String(), "Auto-pause") }, out.String)
	testutil.Eventually(t, "gateway to see the auto-pause", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e != nil && strings.Contains(e.Error(), "paused")
	})
	io.WriteString(feed, "r soon\n")
	testutil.Eventually(t, "bad duration refused", func() bool { return strings.Contains(out.String(), "invalid duration") }, out.String)
}

func TestTerminalTogglesApplyNowAndAreSaved(t *testing.T) {
	g, token, id, feed, out, config, _ := startTerminal(t, connector.LocalOptions{})
	io.WriteString(feed, "r\npersist maybe\npersist on\n")
	testutil.Eventually(t, "persist on", func() bool { return strings.Contains(out.String(), "Persistent session: on") }, out.String)
	var granted any
	testutil.Eventually(t, "persistent lease", func() bool {
		var e error
		granted, e = g.Call(token, "session_acquire", map[string]any{"device_id": id})
		m, _ := granted.(map[string]any)
		return e == nil && m["persistent"] == true
	})
	if !strings.Contains(out.String(), "Use: persist on|off") {
		t.Fatal("bad toggle value accepted:", out.String())
	}
	if c, e := client.ReadConfig(config); e != nil || !c.Persistent {
		t.Fatalf("persist not saved: %+v %v", c, e)
	}
	io.WriteString(feed, "persist off\n")
	testutil.Eventually(t, "persist off to drop the persistent lease", func() bool {
		_, e := g.Call(token, "system_info", map[string]any{"device_id": id})
		return e != nil
	})
	if _, e := hostexec.RootMethod(context.Background()); e != nil {
		io.WriteString(feed, "root on\n")
		testutil.Eventually(t, "root refused without sudo", func() bool { return strings.Contains(out.String(), "Root stays off") }, out.String)
		if c, _ := client.ReadConfig(config); c.Root {
			t.Fatal("unavailable root was saved")
		}
		return
	}
	if _, e := g.Call(token, "session_acquire", map[string]any{"device_id": id}); e != nil {
		t.Fatal(e)
	}
	if _, e := g.Call(token, "system_exec_root", map[string]any{"device_id": id, "command": "true"}); e == nil {
		t.Fatal("root command ran while root was off")
	}
	io.WriteString(feed, "root on\n")
	testutil.Eventually(t, "root on", func() bool {
		_, e := g.Call(token, "system_exec_root", map[string]any{"device_id": id, "command": "true"})
		return e == nil
	})
	if c, _ := client.ReadConfig(config); !c.Root || c.Persistent {
		t.Fatalf("root choice not saved: %+v", c)
	}
}

func TestTerminalResumeWhileRunningKeepsAgent(t *testing.T) {
	g, token, id, feed, out, _, _ := startTerminal(t, connector.LocalOptions{})
	io.WriteString(feed, "r\n")
	testutil.Eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	io.WriteString(feed, "r 1h\n")
	testutil.Eventually(t, "timer extended", func() bool { return strings.Contains(out.String(), "Already running; auto-pause at") }, out.String)
	time.Sleep(1500 * time.Millisecond) // let the connector sync any generation change
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e != nil {
		t.Fatal("changing the auto-pause timer dropped the agent:", e)
	}
}

func TestSecondInstanceDoesNotOverwriteSettings(t *testing.T) {
	_, _, _, feed, _, config, done := startTerminal(t, connector.LocalOptions{})
	c, _ := client.ReadConfig(config)
	second, _ := client.NewClient(c.Gateway, "", false)
	in, _ := io.Pipe()
	err := connector.RunTerminalConnector(context.Background(), second, config, in, io.Discard, connector.LocalOptions{Persistent: true, Remember: true, Control: "terminal"})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatal("second instance started:", err)
	}
	if saved, _ := client.ReadConfig(config); saved.Persistent || saved.Control != "" {
		t.Fatalf("second instance overwrote the running one's settings: %+v", saved)
	}
	io.WriteString(feed, "q\n")
	<-done
}
