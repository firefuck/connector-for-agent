package connector

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"relaydesk/internal/client"
	"relaydesk/internal/hostexec"
	"runtime"
	"strings"
)

// WizardEnv isolates the host checks the setup questions depend on.
type WizardEnv struct {
	Wayland   bool
	RootProbe func() (string, error) // nil when root commands are unsupported
	SetupSudo func() error           // nil when sudo setup cannot be offered
}

// DefaultWizardEnv describes this host. Root commands are Linux-only.
func DefaultWizardEnv(ctx context.Context, setup func() error) WizardEnv {
	env := WizardEnv{Wayland: isWayland()}
	if runtime.GOOS == "linux" {
		env.RootProbe = func() (string, error) { return hostexec.RootMethod(ctx) }
		env.SetupSudo = setup
	}
	return env
}

func describeSettings(c client.Config) string {
	onOff := func(v bool) string {
		if v {
			return "on"
		}
		return "off"
	}
	return fmt.Sprintf("Local control: %s | Persistent session: %s | Root commands: %s", c.Control, onOff(c.Persistent), onOff(c.Root))
}

// ChooseLocalSettings asks the operator how this PC is controlled. Saved
// answers are reused when the operator just presses Enter. It returns true
// when the configuration changed and should be saved.
func ChooseLocalSettings(in *bufio.Reader, out io.Writer, c client.Config, env WizardEnv) (client.Config, bool) {
	ask := func(q string) string {
		fmt.Fprint(out, q)
		s, _ := in.ReadString('\n')
		return strings.ToLower(strings.TrimSpace(s))
	}
	yes := func(q string, def bool) bool {
		hint := "yes/no, default no"
		if def {
			hint = "yes/no, default yes"
		}
		switch ask(q + " (" + hint + "): ") {
		case "y", "yes", "ya":
			return true
		case "n", "no", "tidak", "t":
			return false
		}
		return def
	}
	if c.Control != "" {
		fmt.Fprintln(out, describeSettings(c))
		if ask("Press Enter to start, or type c to change settings: ") != "c" {
			return c, false
		}
	}
	before := c
	def := "1"
	if c.Control == "terminal" {
		def = "2"
	}
	choice := ask("Local control: 1) window  2) terminal menu (default " + def + "): ")
	if choice == "" {
		choice = def
	}
	c.Control = "window"
	if choice == "2" || choice == "terminal" {
		c.Control = "terminal"
	}
	if env.Wayland && c.Control == "terminal" {
		fmt.Fprintln(out, "GNOME asks once per Resume which monitor to share and whether to allow remote control.")
		c.RememberConsent = yes("Remember that approval so later Resume (also over SSH) needs no click at the PC?", true)
	}
	c.Persistent = yes("Keep an agent's session until it releases or you Pause/Stop?", c.Persistent)
	c.Root = false
	if env.RootProbe != nil {
		method, err := env.RootProbe()
		if err != nil && env.SetupSudo != nil {
			fmt.Fprintln(out, "Root commands need passwordless sudo:", err)
			if yes("Set up passwordless sudo for this user now? It asks your password once.", false) {
				if setupErr := env.SetupSudo(); setupErr != nil {
					fmt.Fprintln(out, "Sudo setup failed:", setupErr)
				}
				method, err = env.RootProbe()
			}
		}
		if err != nil {
			fmt.Fprintln(out, "Root commands stay off.")
		} else {
			via := "passwordless sudo (sudo -n)"
			if method == "process" {
				via = "this connector, which already runs as root"
			}
			c.Root = yes("Allow agents with the system_exec_root tool to run root commands via "+via+"?", true)
		}
	}
	return c, c != before
}
