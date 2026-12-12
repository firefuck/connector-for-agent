package hostexec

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
	// sudo relays SIGTERM to the wrapper, which kills its own group. No
	// delayed group kill: once Wait reaps sudo, its PID may already belong to
	// an unrelated process group. WaitDelay then kills sudo itself.
	cancel := func(c *exec.Cmd) error {
		if c.Process == nil {
			return nil
		}
		return c.Process.Signal(syscall.SIGTERM)
	}
	return cmd, cancel, nil
}
