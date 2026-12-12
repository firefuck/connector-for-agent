package core

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
)

func remote(addr string) *http.Request {
	r := httptest.NewRequest("POST", "/admin/list", nil)
	r.RemoteAddr = addr
	return r
}

// One host on IPv6 normally owns a whole /64, so per-address budgets would let
// a single machine rotate source addresses and never be blocked.
func TestAuthLimiterGroupsIPv6ByPrefix(t *testing.T) {
	same := [][2]string{
		{"[2001:db8:1:2::1]:1000", "[2001:db8:1:2:ffff:ffff:ffff:fffe]:2000"},
		{"[::ffff:10.0.0.1]:1000", "10.0.0.1:2000"},
		{"[fe80::1%eth0]:1000", "[fe80::2]:2000"},
	}
	for _, pair := range same {
		if a, b := clientAddress(remote(pair[0])), clientAddress(remote(pair[1])); a != b {
			t.Errorf("%s and %s use separate budgets: %q, %q", pair[0], pair[1], a, b)
		}
	}
	different := [][2]string{
		{"[2001:db8:1:2::1]:1000", "[2001:db8:1:3::1]:1000"},
		{"10.0.0.1:1000", "10.0.0.2:1000"},
	}
	for _, pair := range different {
		if clientAddress(remote(pair[0])) == clientAddress(remote(pair[1])) {
			t.Errorf("%s and %s share a budget", pair[0], pair[1])
		}
	}

	g, _, _ := fixture(t)
	for i := 0; i < maxAuthFailures; i++ {
		w := httptest.NewRecorder()
		r := remote("[2001:db8:1:2::" + string(rune('a'+i%6)) + ":" + string(rune('a'+i/6)) + "]:4000")
		r.Header.Set("Authorization", "Bearer "+protocol.Secret())
		g.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("attempt %d: HTTP %d", i, w.Code)
		}
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, remote("[2001:db8:1:2:dead:beef::1]:4000"))
	if w.Code != 429 {
		t.Fatalf("rotating addresses inside one /64 evaded the limit: HTTP %d", w.Code)
	}
}

// An unauthenticated client chooses the path that the block record stores.
// Unbounded, a few hundred blocked clients could push the whole audit history
// out through rotation.
func TestAuthBlockedAuditRecordIsBounded(t *testing.T) {
	g, _, _ := fixture(t)
	path := "/admin/" + strings.Repeat("A", 8000) + "%0a%1b"
	for i := 0; i < maxAuthFailures; i++ {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", path, nil)
		r.RemoteAddr = "192.0.2.7:4000"
		r.Header.Set("Authorization", "Bearer "+protocol.Secret())
		g.ServeHTTP(w, r)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	audit, err := os.ReadFile(g.Path + ".audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(audit), []byte("\n"))
	if len(lines) != 1 || !bytes.Contains(lines[0], []byte(`"auth_blocked"`)) {
		t.Fatalf("expected one block record: %s", audit)
	}
	if len(lines[0]) > 512 {
		t.Fatalf("block record has %d bytes", len(lines[0]))
	}
	if bytes.ContainsAny(lines[0], "\n\x1b") {
		t.Fatalf("raw control characters in audit: %q", lines[0])
	}
}

// Rename alone is not durable: after a power loss the directory entry can
// still point at the previous state, bringing back a revoked device or agent.
func TestWritePrivateFileSyncsDirectoryAfterRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := syncDirectory
	t.Cleanup(func() { syncDirectory = old })
	var synced []string
	syncDirectory = func(dir string) error {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != "new" {
			t.Errorf("directory synced before the rename: %q, %v", b, err)
		}
		synced = append(synced, dir)
		return nil
	}
	if err := writePrivateFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 1 || synced[0] != filepath.Dir(path) {
		t.Fatalf("directory sync calls: %v", synced)
	}
	syncDirectory = func(string) error { return errors.New("disk failed") }
	if err := writePrivateFile(path, []byte("newer")); err == nil {
		t.Fatal("failed directory sync reported as durable")
	}
}

type stalledResponse struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
}

func (w *stalledResponse) Header() http.Header { return w.header }
func (w *stalledResponse) WriteHeader(int)     {}
func (w *stalledResponse) Write(p []byte) (int, error) {
	select {
	case w.entered <- struct{}{}:
	default:
	}
	<-w.release
	return len(p), nil
}

// The request-tracking slots are shared by every agent. A client that stops
// reading its responses must not keep them, or it can exhaust maxMCPRequests
// and lock every other agent out.
func TestMCPSlotReleasedBeforeResponseWrite(t *testing.T) {
	g, admin, _ := fixture(t)
	token := agentToken(t, admin, []string{"*"})
	w := &stalledResponse{header: http.Header{}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"ping"}`))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	done := make(chan struct{})
	go func() { defer close(done); g.ServeHTTP(w, r) }()
	<-w.entered
	g.mu.Lock()
	held := len(g.mcpRequests)
	g.mu.Unlock()
	close(w.release)
	<-done
	if held != 0 {
		t.Fatalf("%d request slot(s) held while the response was being written", held)
	}
}
