package connector

import (
	"bufio"
	"errors"
	"io"
	"relaydesk/internal/client"
	"strings"
	"testing"
)

func wizardRun(input string, c client.Config, env WizardEnv) (client.Config, bool) {
	return ChooseLocalSettings(bufio.NewReader(strings.NewReader(input)), io.Discard, c, env)
}

func TestWizardChoosesAndRemembersLocalSettings(t *testing.T) {
	sudo := WizardEnv{RootProbe: func() (string, error) { return "sudo", nil }}
	// Enter on the root question accepts the passwordless sudo default.
	c, changed := wizardRun("2\nyes\n\n", client.Config{}, sudo)
	if !changed || c.Control != "terminal" || !c.Persistent || !c.Root {
		t.Fatalf("first run: %+v changed=%v", c, changed)
	}
	if again, changed := wizardRun("\n", c, sudo); changed || again != c {
		t.Fatalf("Enter did not keep saved settings: %+v", again)
	}
	c, _ = wizardRun("c\n1\nno\nno\n", c, sudo)
	if c.Control != "window" || c.Persistent || c.Root {
		t.Fatalf("change: %+v", c)
	}
	wayland := WizardEnv{Wayland: true}
	if c, _ = wizardRun("\n\n", client.Config{}, wayland); c.Control != "window" || c.Root {
		t.Fatalf("Wayland or missing root support: %+v", c)
	}
	if c, _ = wizardRun("2\n\nno\n", client.Config{}, wayland); c.Control != "terminal" || !c.RememberConsent {
		t.Fatalf("Wayland terminal menu: %+v", c)
	}
}

func TestWizardRootNeedsWorkingSudo(t *testing.T) {
	configured := false
	env := WizardEnv{
		RootProbe: func() (string, error) {
			if configured {
				return "sudo", nil
			}
			return "", errors.New("sudo -n true failed")
		},
		SetupSudo: func() error { configured = true; return nil },
	}
	if c, _ := wizardRun("1\nno\nno\n", client.Config{}, env); c.Root || configured {
		t.Fatalf("root enabled without sudo: %+v", c)
	}
	if c, _ := wizardRun("1\nno\nyes\n\n", client.Config{}, env); !c.Root || !configured {
		t.Fatalf("sudo setup not offered: %+v", c)
	}
}
