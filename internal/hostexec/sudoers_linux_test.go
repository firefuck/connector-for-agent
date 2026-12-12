package hostexec

import (
	"context"
	"os"
	"path/filepath"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestSudoersRuleValidatedAndRemovable(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	SudoersDir = t.TempDir()
	defer func() { SudoersDir = "/etc/sudoers.d" }()
	for _, bad := range []string{"", "root", "a b", "x\nALL"} {
		if _, e := ConfigureSudoers("enable", bad); e == nil {
			t.Fatalf("accepted user %q", bad)
		}
	}
	if _, e := ConfigureSudoers("enable", "alice"); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(SudoersDir, "relaydesk-alice")
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0440 {
		t.Fatal("rule file missing or wrong mode:", e, info)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "alice ALL=(ALL) NOPASSWD: ALL") {
		t.Fatal(string(b))
	}
	if _, e = ConfigureSudoers("disable", "alice"); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("rule not removed")
	}
}

func TestRootCommandCancelStopsRootChildren(t *testing.T) {
	method, e := RootMethod(context.Background())
	if e != nil {
		t.Skip("needs root or passwordless sudo:", e)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	start := time.Now()
	out, e := ExecuteRoot(ctx, true, protocol.Command{Args: map[string]any{"command": "sleep 60 & echo $! > " + pidFile + "; wait"}})
	if e != nil || time.Since(start) > 10*time.Second {
		t.Fatalf("%s: %v %v after %v", method, out, e, time.Since(start))
	}
	b, e := os.ReadFile(pidFile)
	if e != nil {
		t.Fatal(e)
	}
	proc := "/proc/" + strings.TrimSpace(string(b))
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, e = os.Stat(proc); os.IsNotExist(e) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("root child %s survived cancellation (%s)", proc, method)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
