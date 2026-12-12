package hostexec

import (
	"context"
	"os"
	"path/filepath"
	"relaydesk/internal/protocol"
	"strconv"
	"strings"
	"testing"
)

func TestAgentCommandsDoNotInheritCredentials(t *testing.T) {
	t.Setenv("RELAYDESK_ADMIN_TOKEN", "admin-secret-1")
	t.Setenv("RELAYDESK_AGENT_TOKEN", "agent-secret-2")
	t.Setenv("RELAYDESK_PAIR_CODE", "pair-secret-3")
	t.Setenv("RELAYDESK_GATEWAY", "https://gateway.example")
	out, e := Execute(context.Background(), protocol.Command{Action: "system_exec", Args: map[string]any{"command": "env"}})
	if e != nil {
		t.Fatal(e)
	}
	env := out.(map[string]any)["output"].(string)
	for _, secret := range []string{"admin-secret-1", "agent-secret-2", "pair-secret-3"} {
		if strings.Contains(env, secret) {
			t.Fatalf("agent command can read %s from its environment", secret)
		}
	}
	if !strings.Contains(env, "RELAYDESK_GATEWAY=https://gateway.example") || !strings.Contains(env, "PATH=") {
		t.Fatal("non-secret environment was not passed on:", env)
	}
}

func TestAgentCommandsHaveNoControllingTerminal(t *testing.T) {
	// A session leader of its own session cannot reach the operator's
	// terminal (no /dev/tty, no TIOCSTI into the terminal menu).
	out, e := Execute(context.Background(), protocol.Command{Action: "system_exec", Args: map[string]any{"command": `set -- $(cat /proc/$$/stat); echo "$1 $6 $7"`}})
	if e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(out.(map[string]any)["output"].(string))
	if len(fields) != 3 {
		t.Fatal("unexpected /proc output:", fields)
	}
	if fields[0] != fields[1] {
		t.Fatalf("command pid %s shares session %s with the connector", fields[0], fields[1])
	}
	if tty, _ := strconv.Atoi(fields[2]); tty != 0 {
		t.Fatalf("command has controlling terminal %d", tty)
	}
}

func TestSudoersStatusUncheckableIsNotDisabled(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if e := os.WriteFile(file, nil, 0600); e != nil {
		t.Fatal(e)
	}
	old := SudoersDir
	SudoersDir = file
	defer func() { SudoersDir = old }()
	if result, e := ConfigureSudoers("status", "alice"); e == nil {
		t.Fatalf("status reported %q although the rule could not be checked", result)
	}
}
