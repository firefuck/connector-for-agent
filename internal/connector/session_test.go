package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"relaydesk/internal/client"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestLocalPauseCancelsAndInvalidatesGeneration(t *testing.T) {
	s := NewLocalSession(false)
	epoch, _, _ := s.Snapshot()
	ctx, cancel, ok := s.Begin(context.Background(), epoch)
	if !ok {
		t.Fatal("active session rejected")
	}
	defer cancel()
	s.Change("pause")
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("Pause did not cancel local work")
	}
	s.Change("resume")
	if _, _, ok = s.Begin(context.Background(), epoch); ok {
		t.Fatal("old queued job survived Resume")
	}
	epoch, _, _ = s.Snapshot()
	_, cancel, ok = s.Begin(context.Background(), epoch)
	if !ok {
		t.Fatal("fresh session refused")
	}
	cancel()
	s.Change("stop")
	s.Change("resume")
	_, paused, stopped := s.Snapshot()
	if !paused || !stopped {
		t.Fatal("Resume overrode Stop")
	}
}

func TestDoctorNeverEchoesMaliciousGatewayError(t *testing.T) {
	secret := "super-private-token-do-not-log"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401); _, _ = w.Write([]byte(secret)) }))
	defer server.Close()
	cfg := filepath.Join(t.TempDir(), "config.json")
	if e := client.SaveConfig(cfg, client.Config{Gateway: server.URL, Token: secret, ID: "test"}); e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(Doctor(context.Background(), cfg))
	if strings.Contains(string(b), secret) {
		t.Fatal("doctor echoed secret")
	}

}

func TestFrameInvalidation(t *testing.T) {
	s := NewLocalSession(false)
	calls := 0
	run := FrameExecutor(s, func(ctx context.Context, c protocol.Command) (any, error) {
		calls++
		if c.Action == "desktop_screenshot" {
			return map[string]any{"width": 800}, nil
		}
		return "ok", nil
	})
	input := protocol.Command{Action: "desktop_click", Args: map[string]any{}}
	if _, e := run(context.Background(), input); e == nil {
		t.Fatal("input without frame accepted")
	}
	frame, e := run(context.Background(), protocol.Command{Action: "desktop_screenshot"})
	if e != nil {
		t.Fatal(e)
	}
	input.Args["frame_id"] = frame.(map[string]any)["frame_id"]
	if _, e = run(context.Background(), input); e != nil {
		t.Fatal(e)
	}
	if _, e = run(context.Background(), input); e == nil {
		t.Fatal("frame reused")
	}
	run(context.Background(), protocol.Command{Action: "desktop_screenshot"})
	s.Change("pause")
	s.Change("resume")
	if _, e = run(context.Background(), input); e == nil {
		t.Fatal("frame survived local session change")
	}
	if calls != 3 {
		t.Fatalf("unexpected execution count %d", calls)
	}
}

func TestFrameCannotCrossLeaseOrAgent(t *testing.T) {
	s := NewLocalSession(false)
	run := FrameExecutor(s, func(ctx context.Context, c protocol.Command) (any, error) { return map[string]any{}, nil })
	_, err := run(context.Background(), protocol.Command{Action: "desktop_screenshot", AgentID: "a", LeaseID: "first"})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []protocol.Command{{Action: "desktop_move", AgentID: "a", LeaseID: "second"}, {Action: "desktop_move", AgentID: "b", LeaseID: "first"}} {
		if _, e := run(context.Background(), input); e == nil {
			t.Fatal("frame crossed lease/agent")
		}
	}
}
