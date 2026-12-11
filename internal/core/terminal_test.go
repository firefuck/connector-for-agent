package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

func startTerminal(t *testing.T) (*Gateway, string, string, *io.PipeWriter, *syncBuffer, string, chan error) {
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
	in, feed := io.Pipe()
	t.Cleanup(func() { feed.Close() })
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- RunTerminalConnector(context.Background(), device, config, in, out) }()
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
	g, token, id, feed, out, config, done := startTerminal(t)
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
	_, _, _, feed, _, config, done := startTerminal(t)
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
