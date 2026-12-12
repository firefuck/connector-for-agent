package hostexec

import (
	"context"
	"path/filepath"
	"relaydesk/internal/protocol"
	"syscall"
	"testing"
	"time"
)

func TestFileToolsRejectPipesWithoutHanging(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"files_read", "files_write", "files_list"} {
		done := make(chan error, 1)
		go func() {
			_, err := Execute(context.Background(), protocol.Command{Action: action, Args: map[string]any{"path": pipe, "overwrite": true, "base64": "eA=="}})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("pipe accepted")
			}
		case <-time.After(time.Second):
			t.Fatalf("%s hung on pipe", action)
		}
	}
}
