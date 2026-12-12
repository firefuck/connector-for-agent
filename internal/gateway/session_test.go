package gateway

import (
	"context"
	"encoding/json"
	"path/filepath"
	"relaydesk/internal/client"
	"relaydesk/internal/connector"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestPauseGatewayDropsJobsAndRequiresNewLease(t *testing.T) {
	g, admin, _ := fixture(t)
	defer g.Close()
	device, id := pairDevice(t, admin)
	post(t, device, "/poll", map[string]any{"local_epoch": "initial"})
	token := agentToken(t, admin, []string{id})
	if _, e := g.Call(token, "session_acquire", map[string]any{"device_id": id}); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); done <- e }()
	deadline := time.Now().Add(time.Second)
	for {
		g.mu.Lock()
		n := len(g.jobs)
		g.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job not queued")
		}
		time.Sleep(time.Millisecond)
	}
	post(t, device, "/connector-state", map[string]any{"local_epoch": "pause", "paused": true})
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancelled call succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("job survived pause")
	}
	if _, e := g.Call(token, "session_acquire", map[string]any{"device_id": id}); e == nil {
		t.Fatal("agent acquired paused device")
	}
	post(t, device, "/poll", map[string]any{"local_epoch": "resume"})
	if _, e := g.Call(token, "system_info", map[string]any{"device_id": id}); e == nil || !strings.Contains(e.Error(), "session_acquire") {
		t.Fatalf("old lease survived: %v", e)
	}
	if post(t, device, "/poll", map[string]any{"local_epoch": "resume"})["idle"] != true {
		t.Fatal("old action replayed")
	}
}
func TestDoctorReadOnlyAndRedacted(t *testing.T) {
	g, admin, _ := fixture(t)
	defer g.Close()
	device, id := pairDevice(t, admin)
	cfg := filepath.Join(t.TempDir(), "config.json")
	if e := client.SaveConfig(cfg, client.Config{Gateway: device.URL, Token: device.Token, ID: id}); e != nil {
		t.Fatal(e)
	}
	g.mu.Lock()
	before := g.State.Devices[id].LastSeen
	g.jobs["held"] = &job{Command: protocol.Command{ID: "held"}, device: id, done: make(chan protocol.Result, 1)}
	g.leases[id] = lease{Owner: "held"}
	g.mu.Unlock()
	report := connector.Doctor(context.Background(), cfg)
	b, _ := json.Marshal(report)
	if strings.Contains(string(b), device.Token) || strings.Contains(string(b), device.URL) {
		t.Fatal("doctor exposed credentials or URL")
	}
	found := false
	for _, c := range report.Checks {
		if c.Name == "pairing" && c.State == "ready" {
			found = true
		}
	}
	if !found {
		t.Fatalf("valid authentication not reported: %s", b)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.State.Devices[id].LastSeen.Equal(before) || g.jobs["held"].delivered || len(g.leases) != 1 {
		t.Fatal("diagnostic probe mutated state")
	}
}
