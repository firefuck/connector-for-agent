package securefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
	if err := WritePrivateFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 1 || synced[0] != filepath.Dir(path) {
		t.Fatalf("directory sync calls: %v", synced)
	}
	syncDirectory = func(string) error { return errors.New("disk failed") }
	if err := WritePrivateFile(path, []byte("newer")); err == nil {
		t.Fatal("failed directory sync reported as durable")
	}
}
