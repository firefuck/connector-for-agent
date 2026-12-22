package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"relaydesk/internal/client"
	"relaydesk/internal/hostexec"
	"relaydesk/internal/protocol"
	"relaydesk/internal/securefile"
	"runtime"
	"strings"
	"sync"
)

func isWayland() bool {
	return runtime.GOOS == "linux" && os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

// RunInteractiveConnector keeps control UI and backend in child processes with
// private pipes. No local Resume API or remote Resume MCP tool is provided.
func RunInteractiveConnector(ctx context.Context, c *client.Client, config string, headless, autostart bool, opts LocalOptions) error {
	return runLocalConnector(ctx, c, config, headless, autostart, opts, nil, nil)
}

// LocalOptions are chosen by the PC operator, never by the gateway or agents.
type LocalOptions struct {
	Persistent bool // hold agent leases until release or local Pause/Stop
	Root       bool // allow system_exec_root through passwordless sudo
	// NoTakeover disables the terminal menu's pause on physical input.
	NoTakeover bool
	// RememberConsent keeps the GNOME portal restore token so a later local
	// Resume (also from an SSH terminal) need not click the sharing dialog.
	RememberConsent bool
	// Remember saves these choices (and Control) once this process holds the
	// connector lock, so a second instance never overwrites a running one.
	Remember bool
	Control  string
}

// RunTerminalConnector replaces the local window with a text menu on the
// caller's terminal. Resume is still an explicit local action; the menu is
// never reachable from the gateway, MCP or the Unix control socket.
// On GNOME Wayland a windowless portal helper captures and injects; GNOME
// shows its own sharing dialog unless a remembered approval is reused.
func RunTerminalConnector(ctx context.Context, c *client.Client, config string, in io.Reader, out io.Writer, opts LocalOptions) error {
	return runLocalConnector(ctx, c, config, false, false, opts, in, out)
}

func runLocalConnector(ctx context.Context, c *client.Client, config string, headless, autostart bool, opts LocalOptions, in io.Reader, out io.Writer) error {
	terminal := in != nil && out != nil
	rootMethod := ""
	if opts.Root {
		method, err := hostexec.RootMethod(ctx)
		if err != nil {
			return fmt.Errorf("root access requested: %w; configure passwordless sudo or turn root access off", err)
		}
		rootMethod = method
	}
	marker := config + ".stopped"
	if autostart {
		if _, e := os.Stat(marker); e == nil {
			fmt.Fprintln(os.Stderr, "Locally stopped; start RelayDesk manually to reconnect")
			return nil
		}
	} else if e := os.Remove(marker); e != nil && !os.IsNotExist(e) {
		return e
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	session := NewLocalSession(!headless)
	action := func(op string) {
		switch op {
		case "stop":
			// Only an explicit local Stop while running is remembered. Signals,
			// --duration, logout or a lost window end this process without
			// disabling the next autostart, which starts paused anyway.
			if ctx.Err() == nil {
				if e := securefile.WritePrivateFile(marker, []byte("Stopped locally. Explicit start is required.\n")); e != nil {
					fmt.Fprintln(os.Stderr, "Could not save local Stop marker; disable autostart manually")
				}
			}
			session.Change("stop")
			stop()
		case "lost":
			session.Change("stop")
			stop()
		default:
			session.Change(op)
		}
	}
	var gate *consentGate
	if terminal && isWayland() {
		gate = &consentGate{ctx: ctx, action: action}
	}
	// Pause/Stop from `relaydesk control` must reach the window or menu even
	// while it is busy, so notices coalesce instead of being dropped.
	notices := newLocalNotices()
	localAction := func(op string) {
		if gate != nil {
			gate.local(op)
		} else {
			action(op)
		}
		notices.Post(op)
	}
	closeControl, e := startLocalControl(ctx, config, localAction, session)
	if e != nil {
		return e
	}
	defer closeControl()
	if opts.Remember {
		if e = saveLocalOptions(config, opts); e != nil {
			return e
		}
	}
	o := ConnectorOptions{Session: session, Settings: NewLocalSettings(opts)}
	if terminal {
		check := func() (string, error) { return hostexec.RootMethod(ctx) }
		save := func(v LocalOptions) error { return saveLocalOptions(config, v) }
		menu := newTerminalMenu(out, session, o.Settings, rootMethod, check, save)
		o.Status = menu.Status
		o.Activity = menu.Activity
		menuAction := action
		if gate != nil {
			token := config + ".portal-token"
			menu.consent = gate.request
			menu.tokenFile = token
			gate.resumed = menu.markResumed
			gate.notice = menu.notice
			helper, e := startNativeHelper(ctx, gate.helperEvent, menu.notice, []string{"RELAYDESK_PORTAL_TOKEN=" + token}, "--portal")
			if e != nil {
				return fmt.Errorf("GNOME portal helper: %w", e)
			}
			defer helper.Close()
			gate.attach(helper)
			menuAction = gate.local
			o.Capabilities = waylandCapabilities
			o.Execute = FrameExecutor(session, portalExecutor(helper, localExecutor("terminal", waylandCapabilities)))
		} else {
			o.Execute = FrameExecutor(session, localExecutor("terminal", hostexec.Capabilities))
		}
		// Started once takeover is on, so a menu started with takeover off never
		// reads input devices or starts a root watcher.
		menu.watch = func() (string, error) {
			return watchPhysicalInput(ctx, func() { menu.Physical(menuAction) })
		}
		if !opts.NoTakeover {
			menu.startTakeover()
		}
		menu.intro()
		go menu.Notify(ctx, notices)
		go menu.Read(ctx, in, menuAction)
	} else if !headless {
		helper, e := StartNativeHelper(ctx, action)
		if e != nil {
			return e
		}
		defer helper.Close()
		go forwardNotices(ctx, notices, func(op string) bool {
			if !helper.SendWait(ctx, map[string]any{"op": op}) && ctx.Err() == nil {
				helper.Close()
				return false
			}
			return true
		})
		o.Status = helper.Status
		o.Capabilities = hostexec.Capabilities
		if isWayland() {
			o.Capabilities = waylandCapabilities
			o.Execute = FrameExecutor(session, portalExecutor(helper, localExecutor("window", o.Capabilities)))
		} else {
			o.Execute = FrameExecutor(session, localExecutor("window", o.Capabilities))
		}
	} else if isWayland() {
		return errors.New("Wayland desktop requires the local control window; remove --headless")
	}
	return RunConnectorWithOptions(ctx, c, o)
}

// watchPhysicalInput is replaceable so tests never read real input devices.
var watchPhysicalInput = WatchPhysicalInput

func waylandCapabilities() []string {
	return append(hostexec.Capabilities(), "desktop_wayland_portal", "local_pause", "local_stop")
}

// portalExecutor sends desktop actions to the portal helper, which keeps
// its own frame identity; everything else runs locally.
func portalExecutor(helper *NativeHelper, local func(context.Context, protocol.Command) (any, error)) func(context.Context, protocol.Command) (any, error) {
	return func(work context.Context, cmd protocol.Command) (any, error) {
		if !strings.HasPrefix(cmd.Action, "desktop_") {
			return local(work, cmd)
		}
		args := make(map[string]any, len(cmd.Args))
		for k, v := range cmd.Args {
			if k != "frame_id" {
				args[k] = v
			}
		}
		cmd.Args = args
		return helper.Execute(work, cmd)
	}
}

// consentGate makes a terminal Resume on Wayland wait for portal consent. A
// late consent after a local Pause or Stop is discarded, never applied.
type consentGate struct {
	ctx     context.Context
	mu      sync.Mutex
	pending bool
	helper  *NativeHelper
	action  func(string)
	resumed func()
	notice  func(string)
}

func (g *consentGate) attach(h *NativeHelper) {
	g.mu.Lock()
	g.helper = h
	g.mu.Unlock()
}

// request asks the helper for consent; the session resumes on its answer.
func (g *consentGate) request(remember bool) bool {
	g.mu.Lock()
	h := g.helper
	g.pending = h != nil
	g.mu.Unlock()
	return h != nil && h.SendWait(g.ctx, map[string]any{"op": "resume", "remember": remember})
}

// local applies an operator command and forwards Pause/Stop to the helper.
func (g *consentGate) local(op string) {
	g.mu.Lock()
	if op != "kick" {
		g.pending = false
	}
	g.action(op)
	h := g.helper
	g.mu.Unlock()
	if h != nil && (op == "pause" || op == "stop") && !h.SendWait(g.ctx, map[string]any{"op": op}) && g.ctx.Err() == nil {
		h.Close() // a helper that cannot be paused must not keep sharing
	}
}

// helperEvent handles the helper's own events: consent, revoked sharing, a
// locked screen or a failed request (all reported as pause), or its exit.
func (g *consentGate) helperEvent(op string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch op {
	case "resume":
		if g.pending {
			g.pending = false
			g.action("resume")
			if g.resumed != nil {
				g.resumed()
			}
			if g.notice != nil {
				g.notice("Screen sharing approved. Agents must acquire a new lease.")
			}
		} else if g.helper != nil {
			go g.helper.SendWait(g.ctx, map[string]any{"op": "pause"})
		}
	case "pause":
		g.pending = false
		g.action("pause")
	case "lost", "stop":
		// Only the operator's q writes the Stop marker, never the helper.
		if g.ctx.Err() == nil && g.notice != nil {
			g.notice("GNOME portal helper ended; stopping connector.")
		}
		g.action("lost")
	default:
		g.action(op)
	}
}

// localExecutor reports which local control the user holds so agents know a
// person can Pause or Stop them at any time.
func localExecutor(control string, capabilities func() []string) func(context.Context, protocol.Command) (any, error) {
	return func(work context.Context, cmd protocol.Command) (any, error) {
		data, err := hostexec.Execute(work, cmd)
		if cmd.Action == "system_info" && err == nil {
			if info, ok := data.(map[string]any); ok {
				info["capabilities"] = capabilities()
				info["local_control"] = control
				info["desktop_coordinates"] = "Read origin, dimensions, frame_id and coordinate_hint from each screenshot. Wayland coordinates are relative to the selected monitor."
			}
		}
		return data, err
	}
}

// saveLocalOptions remembers runtime choices for the next start.
func saveLocalOptions(config string, v LocalOptions) error {
	c, err := client.ReadConfig(config)
	if err != nil {
		return err
	}
	c.Persistent, c.Root = v.Persistent, v.Root
	c.TakeoverOff, c.RememberConsent = v.NoTakeover, v.RememberConsent
	if v.Control != "" {
		c.Control = v.Control
	}
	return client.SaveConfig(config, c)
}
