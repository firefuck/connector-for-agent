package gateway

import (
	"os"
	"path/filepath"
	"relaydesk/internal/client"
	"relaydesk/internal/protocol"
	"testing"
)

func TestCredentialAndStateWritesDoNotFollowSymlinks(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("unchanged"), 0644)
	config := filepath.Join(dir, "config.json")
	os.Symlink(victim, config)
	if err := client.SaveConfig(config, client.Config{Token: "synthetic-secret"}); err != nil {
		t.Fatal(err)
	}
	g, err := NewGateway(filepath.Join(dir, "state.json"), protocol.Secret())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	os.Symlink(victim, g.Path+".tmp")
	if err := g.save(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(victim)
	if string(b) != "unchanged" {
		t.Fatal("symlink target overwritten")
	}
}
