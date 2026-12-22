package connector

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"relaydesk/internal/protocol"
	"strconv"
	"strings"
	"sync"
	"time"
)

const terminalMenuHelp = `Commands (type, then Enter):
  r [30m]          resume; optional auto-pause after a duration (30 = minutes)
  p                pause: cancel running work and block agents
  k                kick the agent holding this PC; it must acquire again
  s                status
  l                recent agent actions
  persist on|off   keep an agent's session until it releases or you pause/stop
  root on|off      allow system_exec_root via passwordless sudo (Linux)
  takeover on|off  pause when someone uses this PC's keyboard or mouse
  consent on|off   GNOME Wayland: remember the screen-sharing approval so a
                   later r (also over SSH) needs no click at the PC
  q                stop and disconnect (autostart stays off until a manual start)
  h                this help
`

const terminalLogSize = 20

type terminalAction struct {
	at          time.Time
	agent, tool string
	err         string
}

// terminalMenu is the text replacement for the local control window. Status
// lines are printed only when they change so the terminal stays readable.
type terminalMenu struct {
	// control serializes local commands with the auto-pause timer, so a
	// timer that fires while the operator types cannot undo their command.
	control    sync.Mutex
	mu         sync.Mutex
	out        io.Writer
	session    *LocalSession
	settings   *LocalSettings
	rootMethod string
	// check verifies root access before "root on"; save remembers choices.
	check     func() (string, error)
	save      func(LocalOptions) error
	last      ConnectorStatus
	seen      bool
	log       []terminalAction
	autoPause *time.Timer
	pauseAt   time.Time
	// consent, on GNOME Wayland, asks the portal helper for sharing consent;
	// the session resumes only when it is granted.
	consent   func(remember bool) bool
	tokenFile string
	// watch starts the physical-input watcher once; takeover names it
	// ("" when not started or unavailable, then takeoverErr says why).
	watch                 func() (string, error)
	watchOnce             sync.Once
	takeover, takeoverErr string
	resumedAt             time.Time
}

// takeoverGrace ignores the operator's own last keypress or consent click.
var takeoverGrace = 2 * time.Second

func newTerminalMenu(out io.Writer, session *LocalSession, settings *LocalSettings, rootMethod string, check func() (string, error), save func(LocalOptions) error) *terminalMenu {
	return &terminalMenu{out: out, session: session, settings: settings, rootMethod: rootMethod, check: check, save: save}
}
func (m *terminalMenu) intro() {
	m.print("%s%sStarted PAUSED. Type r and Enter to allow agents.\n", terminalMenuHelp, m.describeSettings())
}
func (m *terminalMenu) notice(text string) {
	m.print("[%s] %s\n", time.Now().Format("15:04:05"), printable(text))
}
func (m *terminalMenu) markResumed() {
	m.mu.Lock()
	m.resumedAt = time.Now()
	m.mu.Unlock()
}
func (m *terminalMenu) startTakeover() {
	m.watchOnce.Do(func() {
		method, err := "", errors.New("no input watcher")
		if m.watch != nil {
			method, err = m.watch()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.takeover, m.takeoverErr = method, ""
		if err != nil {
			m.takeover, m.takeoverErr = "", err.Error()
		}
	})
}

// Physical pauses a running session on keyboard or mouse use at this PC.
// It never resumes: the operator types r when the agent may continue.
func (m *terminalMenu) Physical(action func(string)) {
	if m.settings.Get().NoTakeover {
		return
	}
	if _, paused, stopped := m.session.Snapshot(); paused || stopped {
		return
	}
	m.control.Lock()
	defer m.control.Unlock()
	m.mu.Lock()
	grace := time.Since(m.resumedAt) < takeoverGrace
	m.mu.Unlock()
	if _, paused, stopped := m.session.Snapshot(); grace || paused || stopped {
		return
	}
	m.setAutoPause(0, action)
	action("pause")
	m.notice("Keyboard/mouse used on this PC: paused (takeover). Type r to resume.")
}
func (m *terminalMenu) print(format string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fmt.Fprintf(m.out, format, args...)
}
func (m *terminalMenu) describeSettings() string {
	current := m.settings.Get()
	persistent, root := "off (lease ends after 5 idle minutes)", "off"
	if current.Persistent {
		persistent = "on (until the agent releases or you pause/stop)"
	}
	if current.Root {
		root = "on via sudo -n"
		if m.rootMethod == "process" {
			root = "on (connector runs as root)"
		}
	}
	m.mu.Lock()
	takeover, reason := m.takeover, m.takeoverErr
	m.mu.Unlock()
	switch {
	case current.NoTakeover:
		takeover = "off"
	case takeover == "":
		takeover = "unavailable (" + reason + ")"
	default:
		takeover = "on (" + takeover + ")"
	}
	text := "Persistent session: " + persistent + "\nRoot commands: " + root + "\nTakeover: " + takeover + "\n"
	if m.consent != nil {
		consent := "ask GNOME each Resume"
		if current.RememberConsent {
			consent = "remembered after the first approval"
		}
		text += "Screen sharing: " + consent + "\n"
	}
	return text
}

// printable replaces terminal control characters (C0, DEL, C1) in text from
// the gateway or an agent, so names, tool names and error text (which can
// hold an agent-supplied path) cannot move the cursor, clear the screen or
// fake a local status line in the operator's terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || (r >= 127 && r <= 159) {
			return ' '
		}
		return r
	}, s)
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
	return printable(text)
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

// Activity keeps the tool name and outcome only, never arguments or output.
func (m *terminalMenu) Activity(c protocol.Command, err error) {
	entry := terminalAction{at: time.Now(), agent: c.AgentName, tool: c.Action}
	if entry.agent == "" {
		entry.agent = c.AgentID
	}
	if err != nil {
		entry.err = err.Error()
		if len(entry.err) > 120 {
			entry.err = entry.err[:120] + "..."
		}
	}
	m.mu.Lock()
	m.log = append(m.log, entry)
	if len(m.log) > terminalLogSize {
		m.log = m.log[len(m.log)-terminalLogSize:]
	}
	m.mu.Unlock()
}
func (m *terminalMenu) report() {
	m.mu.Lock()
	last, seen, pauseAt := m.last, m.seen, m.pauseAt
	m.mu.Unlock()
	_, paused, stopped := m.session.Snapshot()
	local := "running"
	if stopped {
		local = "stopped"
	} else if paused {
		local = "paused"
	} else if !pauseAt.IsZero() {
		local += ", auto-pause in " + time.Until(pauseAt).Round(time.Second).String()
	}
	gateway := "not contacted yet"
	if seen {
		gateway = describeStatus(last)
	}
	m.print("Local: %s | Gateway: %s\n%s", local, gateway, m.describeSettings())
}
func (m *terminalMenu) showLog() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.log) == 0 {
		fmt.Fprintln(m.out, "No agent actions yet.")
		return
	}
	for _, e := range m.log {
		result := "ok"
		if e.err != "" {
			result = "error: " + e.err
		}
		fmt.Fprintf(m.out, "%s  %-12s %-20s %s\n", e.at.Format("15:04:05"), printable(e.agent), printable(e.tool), printable(result))
	}
}

// setAutoPause replaces any earlier timer; zero clears it.
func (m *terminalMenu) setAutoPause(d time.Duration, action func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.autoPause != nil {
		m.autoPause.Stop()
		m.autoPause, m.pauseAt = nil, time.Time{}
	}
	if d <= 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		m.control.Lock()
		defer m.control.Unlock()
		m.mu.Lock()
		current := m.autoPause == timer
		if current {
			m.autoPause, m.pauseAt = nil, time.Time{}
		}
		m.mu.Unlock()
		if current {
			action("pause")
			m.print("Auto-pause: time is up. Type r to resume.\n")
		}
	})
	m.autoPause, m.pauseAt = timer, time.Now().Add(d)
}

// parseDuration accepts Go durations (90s, 1h30m) or plain minutes (30).
func parseDuration(s string) (time.Duration, error) {
	if n, err := strconv.Atoi(s); err == nil {
		s = strconv.Itoa(n) + "m"
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid duration %q; use e.g. 30, 90s or 1h30m", s)
	}
	return d, nil
}

// toggle changes a setting at runtime. Ending or starting a persistent
// session also drops the current lease, so no lease outlives the choice.
// Turning root off does the same, so a root command already running is
// cancelled instead of finishing as root.
func (m *terminalMenu) toggle(name, value string) {
	if value != "on" && value != "off" {
		m.print("Use: %s on|off\n", name)
		return
	}
	next := m.settings.Get()
	on := value == "on"
	switch name {
	case "persist":
		if next.Persistent == on {
			m.print("Persistent session already %s.\n", value)
			return
		}
		next.Persistent = on
		m.settings.Set(next)
		m.session.Change("kick")
	case "root":
		if next.Root == on {
			m.print("Root commands already %s.\n", value)
			return
		}
		if on {
			method, err := m.check()
			if err != nil {
				m.print("Root stays off: %v\nSet up with: sudo relaydesk sudoers --op enable\n", err)
				return
			}
			m.mu.Lock()
			m.rootMethod = method
			m.mu.Unlock()
		}
		next.Root = on
		m.settings.Set(next)
		if !on {
			m.session.Change("kick")
		}
	case "takeover":
		if !next.NoTakeover == on {
			m.print("Takeover already %s.\n", value)
			return
		}
		next.NoTakeover = !on
		m.settings.Set(next)
		if on {
			m.startTakeover()
		}
	case "consent":
		if m.consent == nil {
			m.print("consent applies to GNOME Wayland only.\n")
			return
		}
		if next.RememberConsent == on {
			m.print("Remembered consent already %s.\n", value)
			return
		}
		next.RememberConsent = on
		m.settings.Set(next)
		if !on {
			if err := os.Remove(m.tokenFile); err != nil && !os.IsNotExist(err) {
				m.print("Could not delete the remembered approval %s: %v\n", m.tokenFile, err)
			}
			m.print("Forgotten here. Also revoke it in GNOME Settings > Privacy > Screen Sharing if listed.\n")
		}
	}
	m.print("%s", m.describeSettings())
	if name == "root" && !on {
		m.print("Running work cancelled; completed effects are not undone. Agents must acquire again.\n")
	}
	if err := m.save(next); err != nil {
		m.print("Applied now, but not saved for the next start: %v\n", err)
	}
}

// Notify reports Pause/Stop requested through `relaydesk control`.
func (m *terminalMenu) Notify(ctx context.Context, notices *localNotices) {
	for {
		op, ok := notices.Next(ctx)
		if !ok {
			return
		}
		if op == "pause" || op == "stop" {
			// The session changed before this notice; if the operator
			// resumed since, the timer belongs to that resume.
			m.control.Lock()
			if _, paused, _ := m.session.Snapshot(); paused {
				m.setAutoPause(0, nil)
			}
			m.control.Unlock()
		}
		m.print("Local control command: %s\n", op)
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
		fields := strings.Fields(strings.ToLower(scanner.Text()))
		command, arg := "", ""
		if len(fields) > 0 {
			command = fields[0]
		}
		if len(fields) > 1 {
			arg = fields[1]
		}
		if m.command(command, arg, action) {
			return
		}
	}
	m.control.Lock()
	m.setAutoPause(0, action)
	m.control.Unlock()
	if ctx.Err() == nil {
		m.print("Terminal input closed; stopping connector.\n")
		action("lost")
	}
}

// command runs one menu command; it reports true after Stop.
func (m *terminalMenu) command(command, arg string, action func(string)) bool {
	m.control.Lock()
	defer m.control.Unlock()
	switch command {
	case "r", "resume":
		var d time.Duration
		if arg != "" {
			var err error
			if d, err = parseDuration(arg); err != nil {
				m.print("%v\n", err)
				return false
			}
		}
		// Resume while running only changes the timer: a new generation
		// would cancel the agent's action and drop its lease.
		_, paused, _ := m.session.Snapshot()
		if paused && m.consent != nil {
			if !m.consent(m.settings.Get().RememberConsent) {
				m.print("Portal helper unavailable; still paused.\n")
				return false
			}
			m.setAutoPause(d, action)
			if m.settings.Get().RememberConsent {
				m.print("Asking GNOME for screen sharing; a remembered approval is reused, otherwise approve the dialog on this PC.\n")
			} else {
				m.print("Asking GNOME for screen sharing: approve the dialog on this PC (pick one monitor, allow remote control).\n")
			}
			return false
		}
		if paused {
			action("resume")
			m.markResumed()
		}
		m.setAutoPause(d, action)
		switch {
		case !paused && d > 0:
			m.print("Already running; auto-pause at %s.\n", time.Now().Add(d).Format("15:04:05"))
		case !paused:
			m.print("Already running; auto-pause cleared.\n")
		case d > 0:
			m.print("Resumed until %s, then auto-pause. Agents must acquire a new lease.\n", time.Now().Add(d).Format("15:04:05"))
		default:
			m.print("Resumed. Agents must acquire a new lease.\n")
		}
	case "p", "pause":
		m.setAutoPause(0, action)
		action("pause")
		m.print("Paused. Running work cancelled; completed effects are not undone.\n")
	case "k", "kick":
		action("kick")
		m.print("Current agent dropped; running work cancelled. Agents must acquire again.\n")
	case "s", "status":
		m.report()
	case "l", "log":
		m.showLog()
	case "persist", "root", "takeover", "consent":
		m.toggle(command, arg)
	case "q", "stop", "quit", "exit":
		m.setAutoPause(0, action)
		m.print("Stopping...\n")
		action("stop")
		return true
	case "h", "help", "?", "":
		m.print("%s", terminalMenuHelp)
	default:
		m.print("Unknown command %q. Type h for the menu.\n", command)
	}
	return false
}
