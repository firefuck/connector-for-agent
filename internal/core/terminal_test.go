package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"relaydesk/internal/client"
	"relaydesk/internal/hostexec"
	"relaydesk/internal/protocol"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func eventually(t *testing.T, what string, ok func() bool, extra ...func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			detail := ""
			for _, f := range extra {
				detail += f()
			}
			t.Fatal("timed out waiting for ", what, ": ", detail)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func startTerminal(t *testing.T, opts LocalOptions) (*Gateway, string, string, *io.PipeWriter, *syncBuffer, string, chan error) {
	t.Helper()
	cache, e := os.MkdirTemp("", "rd") // Unix socket paths must stay short.
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(cache) })
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("XDG_SESSION_TYPE", "x11")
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
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- RunTerminalConnector(context.Background(), device, config, in, out, opts) }()
	eventually(t, "first poll", func() bool { return strings.Contains(out.String(), "paused") }, out.String, func() string {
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
	g, token, id, feed, out, config, done := startTerminal(t, LocalOptions{})
	if _, e := g.Call(token, "session_acquire", map[string]any{"device_id": id}); e == nil {
		t.Fatal("agent acquired a terminal connector that was never resumed")
	}
	io.WriteString(feed, "r\n")
	eventually(t, "resume", func() bool {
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
	eventually(t, "pause", func() bool {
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
	_, _, _, feed, _, config, done := startTerminal(t, LocalOptions{})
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
	g, token, id, feed, out, _, _ := startTerminal(t, LocalOptions{Persistent: true})
	if !strings.Contains(out.String(), "Persistent session: on") {
		t.Fatal("menu does not show the persistent session:", out.String())
	}
	io.WriteString(feed, "r\n")
	var granted any
	eventually(t, "resume", func() bool {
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
	eventually(t, "pause to end the persistent lease", func() bool {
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
	g, token, id, feed, _, _, _ := startTerminal(t, LocalOptions{Root: true})
	io.WriteString(feed, "r\n")
	eventually(t, "resume", func() bool {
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
	g, token, id, feed, out, _, _ := startTerminal(t, LocalOptions{})
	io.WriteString(feed, "r\n")
	eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e != nil {
		t.Fatal(e)
	}
	io.WriteString(feed, "l\n")
	eventually(t, "log entry", func() bool {
		return strings.Contains(out.String(), "system_info") && strings.Contains(out.String(), " ok")
	}, out.String)
	io.WriteString(feed, "k\n")
	eventually(t, "kick to drop the lease", func() bool {
		_, e := g.Call(token, "system_info", map[string]any{"device_id": id})
		return e != nil && strings.Contains(e.Error(), "session_acquire")
	})
	io.WriteString(feed, "r 1s\n")
	eventually(t, "auto-pause", func() bool { return strings.Contains(out.String(), "Auto-pause") }, out.String)
	eventually(t, "gateway to see the auto-pause", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e != nil && strings.Contains(e.Error(), "paused")
	})
	io.WriteString(feed, "r soon\n")
	eventually(t, "bad duration refused", func() bool { return strings.Contains(out.String(), "invalid duration") }, out.String)
}

func TestTerminalTogglesApplyNowAndAreSaved(t *testing.T) {
	g, token, id, feed, out, config, _ := startTerminal(t, LocalOptions{})
	io.WriteString(feed, "r\npersist maybe\npersist on\n")
	eventually(t, "persist on", func() bool { return strings.Contains(out.String(), "Persistent session: on") }, out.String)
	var granted any
	eventually(t, "persistent lease", func() bool {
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
	eventually(t, "persist off to drop the persistent lease", func() bool {
		_, e := g.Call(token, "system_info", map[string]any{"device_id": id})
		return e != nil
	})
	if _, e := hostexec.RootMethod(context.Background()); e != nil {
		io.WriteString(feed, "root on\n")
		eventually(t, "root refused without sudo", func() bool { return strings.Contains(out.String(), "Root stays off") }, out.String)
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
	eventually(t, "root on", func() bool {
		_, e := g.Call(token, "system_exec_root", map[string]any{"device_id": id, "command": "true"})
		return e == nil
	})
	if c, _ := client.ReadConfig(config); !c.Root || c.Persistent {
		t.Fatalf("root choice not saved: %+v", c)
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"30": 30 * time.Minute, "90s": 90 * time.Second, "1h30m": 90 * time.Minute} {
		if got, e := parseDuration(in); e != nil || got != want {
			t.Fatalf("%s: %v %v", in, got, e)
		}
	}
	for _, bad := range []string{"0", "-5m", "soon"} {
		if _, e := parseDuration(bad); e == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestTerminalResumeWhileRunningKeepsAgent(t *testing.T) {
	g, token, id, feed, out, _, _ := startTerminal(t, LocalOptions{})
	io.WriteString(feed, "r\n")
	eventually(t, "resume", func() bool {
		_, e := g.Call(token, "session_acquire", map[string]any{"device_id": id})
		return e == nil
	})
	io.WriteString(feed, "r 1h\n")
	eventually(t, "timer extended", func() bool { return strings.Contains(out.String(), "Already running; auto-pause at") }, out.String)
	time.Sleep(1500 * time.Millisecond) // let the connector sync any generation change
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e != nil {
		t.Fatal("changing the auto-pause timer dropped the agent:", e)
	}
}

func TestSecondInstanceDoesNotOverwriteSettings(t *testing.T) {
	_, _, _, feed, _, config, done := startTerminal(t, LocalOptions{})
	c, _ := client.ReadConfig(config)
	second, _ := client.NewClient(c.Gateway, "", false)
	in, _ := io.Pipe()
	err := RunTerminalConnector(context.Background(), second, config, in, io.Discard, LocalOptions{Persistent: true, Remember: true, Control: "terminal"})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatal("second instance started:", err)
	}
	if saved, _ := client.ReadConfig(config); saved.Persistent || saved.Control != "" {
		t.Fatalf("second instance overwrote the running one's settings: %+v", saved)
	}
	io.WriteString(feed, "q\n")
	<-done
}

func TestHelperControlMessagesSurviveStatusBurst(t *testing.T) {
	h := &NativeHelper{queue: make(chan any, 1), done: make(chan struct{})}
	h.Status(ConnectorStatus{State: "idle"}) // queue now full
	if h.Send(map[string]any{"op": "pause"}) {
		t.Fatal("droppable send should not block or succeed on a full queue")
	}
	go func() { time.Sleep(100 * time.Millisecond); <-h.queue }()
	if !h.SendWait(context.Background(), map[string]any{"op": "pause"}) {
		t.Fatal("pause was dropped behind a status update")
	}
	close(h.done)
	if h.SendWait(context.Background(), map[string]any{"op": "pause"}) {
		t.Fatal("send succeeded to a stopped helper")
	}
}

func TestRootOffCancelsRunningWork(t *testing.T) {
	session := NewLocalSession(false)
	settings := NewLocalSettings(LocalOptions{Root: true})
	out := &syncBuffer{}
	m := newTerminalMenu(out, session, settings, "sudo", func() (string, error) { return "sudo", nil }, func(LocalOptions) error { return nil })
	begin := func() context.Context {
		t.Helper()
		epoch, _, _ := session.Snapshot()
		work, _, ok := session.Begin(context.Background(), epoch)
		if !ok {
			t.Fatal("could not begin work")
		}
		return work
	}

	work := begin()
	m.command("root", "off", session.Change)
	if work.Err() == nil {
		t.Fatal("root off left a running root command alive")
	}
	if settings.Get().Root {
		t.Fatal("root still on after root off")
	}
	if !strings.Contains(out.String(), "cancelled") {
		t.Fatal("root off did not report the cancellation:", out.String())
	}
	session.End()

	work = begin()
	m.command("root", "on", session.Change)
	if !settings.Get().Root {
		t.Fatal("root on was not applied:", out.String())
	}
	if work.Err() != nil {
		t.Fatal("root on cancelled running work")
	}
}

// A Pause from `relaydesk control` is applied before Notify sees it. If the
// operator resumes with an auto-pause in between, Notify must not drop that
// new timer, or the connector would run without its promised auto-pause.
func TestTerminalNotifyKeepsAutoPauseSetAfterExternalPause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuffer{}
	session := NewLocalSession(true)
	m := newTerminalMenu(out, session, NewLocalSettings(LocalOptions{}), "", nil, nil)
	hasTimer := func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.autoPause != nil }
	notices := newLocalNotices()

	// Normal case: an external pause while running clears the timer.
	m.command("r", "30m", session.Change)
	session.Change("pause")
	notices.Post("pause")
	go m.Notify(ctx, notices)
	eventually(t, "first notice", func() bool { return strings.Count(out.String(), "Local control command") == 1 }, out.String)
	if hasTimer() {
		t.Fatal("external pause left the auto-pause timer running")
	}

	// Race: the operator resumes before Notify handles the pause.
	cancel()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	late := newLocalNotices()
	session.Change("pause")
	late.Post("pause")
	m.command("r", "30m", session.Change)
	go m.Notify(ctx, late)
	eventually(t, "second notice", func() bool { return strings.Count(out.String(), "Local control command") == 2 }, out.String)
	if _, paused, _ := session.Snapshot(); paused {
		t.Fatal("session not running after resume")
	}
	if !hasTimer() {
		t.Fatal("Notify dropped the auto-pause set by a later resume")
	}
	m.command("p", "", session.Change) // stop the 30m timer
}
