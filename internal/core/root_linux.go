package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// rootWrapper runs as root. On TERM (relayed by sudo) it kills its whole
// process group, so cancellation reaches root-owned children.
const rootWrapper = `trap 'kill -KILL 0' TERM HUP INT
/bin/sh -c "$1" &
wait $!`

// RootMethod reports how root commands would run: "process" when the
// connector already is root, "sudo" when passwordless sudo works.
func RootMethod(ctx context.Context) (string, error) {
	if os.Geteuid() == 0 {
		return "process", nil
	}
	path, err := exec.LookPath("sudo")
	if err != nil {
		return "", errors.New("sudo is not installed")
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, path, "-n", "true")
	cmd.Stdin = nil
	if cmd.Run() != nil {
		return "", errors.New("passwordless sudo is not configured for this user (sudo -n true failed)")
	}
	return "sudo", nil
}
func rootShell(ctx context.Context, command string) (*exec.Cmd, func(*exec.Cmd) error, error) {
	if os.Geteuid() == 0 {
		return shell(ctx, command), nil, nil
	}
	cmd := exec.CommandContext(ctx, "sudo", "-n", "--", "/bin/sh", "-c", rootWrapper, "relaydesk-root", command)
	cancel := func(c *exec.Cmd) error {
		if c.Process == nil {
			return nil
		}
		pid := c.Process.Pid
		err := syscall.Kill(pid, syscall.SIGTERM)
		go func() {
			time.Sleep(time.Second)
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}()
		return err
	}
	return cmd, cancel, nil
}
