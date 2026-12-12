package hostexec

import (
	"context"
	"errors"
	"relaydesk/internal/protocol"
	"strings"
)

// executeRoot runs system_exec_root. The PC operator enables it locally; the
// gateway separately requires the agent to hold the system_exec_root tool.
func ExecuteRoot(ctx context.Context, enabled bool, c protocol.Command) (any, error) {
	if !enabled {
		return nil, errors.New("root access is disabled by the local operator on this PC")
	}
	command := value(c.Args, "command")
	if strings.TrimSpace(command) == "" {
		return nil, errors.New("command required")
	}
	cmd, cancel, err := rootShell(ctx, command)
	if err != nil {
		return nil, err
	}
	cmd.Dir = value(c.Args, "cwd")
	return runCancel(ctx, cmd, cancel)
}
