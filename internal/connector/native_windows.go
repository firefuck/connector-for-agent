package connector

import (
	"context"
	"os/exec"
	"relaydesk/internal/hostexec"
)

func nativeCommand(ctx context.Context, _ ...string) (*exec.Cmd, error) {
	return hostexec.PowerShell(ctx, windowsHelper), nil
}
