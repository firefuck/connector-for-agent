package connector

import (
	"bytes"
	"errors"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
)

func TestTerminalOutputStripsControlCharacters(t *testing.T) {
	var out bytes.Buffer
	session := NewLocalSession(true)
	menu := newTerminalMenu(&out, session, NewLocalSettings(LocalOptions{}), "", func() (string, error) { return "", errors.New("no") }, func(LocalOptions) error { return nil })
	evil := "\x1b[2J\x1b[HLocal: paused\r\x07\u009b"
	menu.Status(ConnectorStatus{State: "idle", AgentName: "agent" + evil, DeviceName: "pc" + evil})
	menu.Activity(protocol.Command{Action: "files_read" + evil, AgentName: "agent" + evil}, errors.New("open /tmp/"+evil+": no such file"))
	menu.notice("portal error" + evil)
	menu.report()
	menu.showLog()
	if text := out.String(); strings.ContainsAny(text, "\x1b\r\x07\u009b") {
		t.Fatalf("terminal control characters reached the operator's terminal: %q", text)
	}
}

// The Wayland terminal helper gets its token-file path, never the secrets an
// operator exported in the same shell.
func TestHelperEnvKeepsSecretsOut(t *testing.T) {
	t.Setenv("RELAYDESK_ADMIN_TOKEN", "admin-secret")
	t.Setenv("RELAYDESK_AGENT_TOKEN", "agent-secret")
	env := strings.Join(helperEnv([]string{"RELAYDESK_PORTAL_TOKEN=/home/u/connector.json.portal-token"}), "\n")
	if strings.Contains(env, "admin-secret") || strings.Contains(env, "agent-secret") {
		t.Fatal("helper inherited a RELAYDESK secret")
	}
	if !strings.Contains(env, "RELAYDESK_PORTAL_TOKEN=/home/u/connector.json.portal-token") {
		t.Fatal("helper lost its own setting; remembered consent would not work")
	}
}
