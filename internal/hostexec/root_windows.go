package hostexec

import (
	"context"
	"errors"
	"os/exec"
)

var errRootWindows = errors.New("root access is Linux-only; Windows UAC elevation is not automated")

func RootMethod(ctx context.Context) (string, error) { return "", errRootWindows }
func rootShell(ctx context.Context, command string) (*exec.Cmd, func(*exec.Cmd) error, error) {
	return nil, nil, errRootWindows
}
