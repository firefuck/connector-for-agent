package hostexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

var sudoUserName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// SudoersDir is a variable so tests can use a temporary directory.
var SudoersDir = "/etc/sudoers.d"

func sudoersFile(user string) string { return filepath.Join(SudoersDir, "relaydesk-"+user) }

// ConfigureSudoers enables or disables passwordless sudo for the user who
// invoked sudo. It must run as root and validates the rule with visudo
// before installing it, so a bad file never locks sudo.
func ConfigureSudoers(op, user string) (string, error) {
	if !sudoUserName.MatchString(user) || user == "root" {
		return "", errors.New("run through sudo as the desktop user, e.g. sudo relaydesk sudoers --op enable")
	}
	path := sudoersFile(user)
	switch op {
	case "status":
		_, e := os.Stat(path)
		if e == nil {
			return "enabled: " + path, nil
		}
		if !os.IsNotExist(e) {
			// Unknown is not "disabled": the rule may still grant root.
			return "", fmt.Errorf("cannot check %s: %w", path, e)
		}
		return "disabled", nil
	case "disable":
		if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
			return "", e
		}
		return "disabled: removed " + path, nil
	case "enable":
	default:
		return "", errors.New("--op must be enable, disable or status")
	}
	if os.Geteuid() != 0 {
		return "", errors.New("must run as root through sudo")
	}
	tmp, e := os.CreateTemp(SudoersDir, ".relaydesk-")
	if e != nil {
		return "", e
	}
	defer os.Remove(tmp.Name())
	rule := fmt.Sprintf("# Managed by RelayDesk: remove with 'sudo relaydesk sudoers --op disable'\n%s ALL=(ALL) NOPASSWD: ALL\n", user)
	if _, e = tmp.WriteString(rule); e == nil {
		e = tmp.Chmod(0440)
	}
	if e == nil {
		// A torn rule file after a crash would break sudo for every user.
		e = tmp.Sync()
	}
	if ce := tmp.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return "", e
	}
	if out, e := exec.Command("visudo", "-cf", tmp.Name()).CombinedOutput(); e != nil {
		return "", fmt.Errorf("visudo rejected the rule: %s", out)
	}
	if e = os.Rename(tmp.Name(), path); e != nil {
		return "", e
	}
	return "enabled: " + path, nil
}
