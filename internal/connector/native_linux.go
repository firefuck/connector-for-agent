package connector

import (
	"context"
	"os/exec"
)

func nativeCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, "/usr/bin/python3", append([]string{"-u", "-c", linuxHelper}, args...)...), nil
}
