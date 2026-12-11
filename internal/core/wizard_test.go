package core

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
)

func wizardRun(input string, c Config, env WizardEnv) (Config, bool) {
	return ChooseLocalSettings(bufio.NewReader(strings.NewReader(input)), io.Discard, c, env)
}

func TestWizardChoosesAndRemembersLocalSettings(t *testing.T) {
	sudo := WizardEnv{RootProbe: func() (string, error) { return "sudo", nil }}
	// Enter on the root question accepts the passwordless sudo default.
	c, changed := wizardRun("2\nyes\n\n", Config{}, sudo)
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
	if c, _ = wizardRun("\n\n", Config{}, wayland); c.Control != "window" || c.Root {
		t.Fatalf("Wayland or missing root support: %+v", c)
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
	if c, _ := wizardRun("1\nno\nno\n", Config{}, env); c.Root || configured {
		t.Fatalf("root enabled without sudo: %+v", c)
	}
	if c, _ := wizardRun("1\nno\nyes\n\n", Config{}, env); !c.Root || !configured {
		t.Fatalf("sudo setup not offered: %+v", c)
	}
}
