package core

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const terminalMenuHelp = `Local control menu:
  r  Resume   allow agents (each agent must acquire a new lease)
  p  Pause    cancel running work and block agents
  s  Status   show connection and agent activity
  q  Stop     disconnect; autostart stays off until a manual start
  h  Help     show this menu
`

// terminalMenu is the text replacement for the local control window. Status
// lines are printed only when they change so the terminal stays readable.
type terminalMenu struct {
	mu      sync.Mutex
	out     io.Writer
	session *LocalSession
	last    ConnectorStatus
	seen    bool
	options string
}

func newTerminalMenu(out io.Writer, session *LocalSession, opts LocalOptions, rootMethod string) *terminalMenu {
	persistent, root := "off (lease expires after 5 idle minutes)", "off"
	if opts.Persistent {
		persistent = "on (until agent release or your Pause/Stop)"
	}
	if opts.Root {
		root = "on via sudo -n (passwordless)"
		if rootMethod == "process" {
			root = "on (connector already runs as root)"
		}
	}
	m := &terminalMenu{out: out, session: session, options: "Persistent session: " + persistent + "\nRoot commands: " + root + "\n"}
	m.print("%s%sStarted PAUSED. Type r and Enter to allow agents.\n", terminalMenuHelp, m.options)
	return m
}
func (m *terminalMenu) print(format string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fmt.Fprintf(m.out, format, args...)
}
func describeStatus(v ConnectorStatus) string {
	text := v.State
	if v.AgentName != "" || v.AgentID != "" {
		agent := v.AgentName
		if agent == "" {
			agent = v.AgentID
		}
		text += ", lease: " + agent
	}
	if v.DeviceName != "" {
		text += ", device: " + v.DeviceName
	}
	return text
}
func (m *terminalMenu) Status(v ConnectorStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen && m.last == v {
		return
	}
	m.last, m.seen = v, true
	fmt.Fprintf(m.out, "[%s] %s\n", time.Now().Format("15:04:05"), describeStatus(v))
}
func (m *terminalMenu) report() {
	m.mu.Lock()
	last, seen := m.last, m.seen
	m.mu.Unlock()
	_, paused, stopped := m.session.Snapshot()
	local := "running"
	if stopped {
		local = "stopped"
	} else if paused {
		local = "paused"
	}
	gateway := "not contacted yet"
	if seen {
		gateway = describeStatus(last)
	}
	m.print("Local: %s | Gateway: %s\n%s", local, gateway, m.options)
}

// Notify reports Pause/Stop requested through `relaydesk control`.
func (m *terminalMenu) Notify(ctx context.Context, external <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case op := <-external:
			m.print("Local control command: %s\n", op)
		}
	}
}

// Read handles one command per line. Losing the terminal fails closed like a
// lost window: the connector stops without writing the explicit Stop marker.
func (m *terminalMenu) Read(ctx context.Context, in io.Reader, action func(string)) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 1024), 4096)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		switch strings.ToLower(strings.TrimSpace(scanner.Text())) {
		case "r", "resume":
			action("resume")
			m.print("Resumed. Agents must acquire a new lease.\n")
		case "p", "pause":
			action("pause")
			m.print("Paused. Running work cancelled; completed effects are not undone.\n")
		case "s", "status":
			m.report()
		case "q", "stop", "quit", "exit":
			m.print("Stopping...\n")
			action("stop")
			return
		case "h", "help", "?", "":
			m.print("%s", terminalMenuHelp)
		default:
			m.print("Unknown command. Type h for the menu.\n")
		}
	}
	if ctx.Err() == nil {
		m.print("Terminal input closed; stopping connector.\n")
		action("lost")
	}
}
