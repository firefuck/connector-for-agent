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
	// Remember saves these choices (and Control) once this process holds the
	// connector lock, so a second instance never overwrites a running one.
	Remember bool
	Control  string
}

// RunTerminalConnector replaces the local window with a text menu on the
// caller's terminal. Resume is still an explicit local action; the menu is
// never reachable from the gateway, MCP or the Unix control socket.
func RunTerminalConnector(ctx context.Context, c *client.Client, config string, in io.Reader, out io.Writer, opts LocalOptions) error {
	if isWayland() {
		return errors.New("GNOME Wayland needs the local control window for portal consent; run without --terminal")
	}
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
	// Pause/Stop from `relaydesk control` must reach the window or menu even
	// while it is busy, so notices coalesce instead of being dropped.
	notices := newLocalNotices()
	localAction := func(op string) {
		action(op)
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
		o.Execute = FrameExecutor(session, localExecutor("terminal", hostexec.Capabilities))
		go menu.Notify(ctx, notices)
		go menu.Read(ctx, in, action)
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
		o.Execute = FrameExecutor(session, func(work context.Context, cmd protocol.Command) (any, error) {
			if isWayland() && strings.HasPrefix(cmd.Action, "desktop_") {
				args := make(map[string]any, len(cmd.Args))
				for k, v := range cmd.Args {
					if k != "frame_id" {
						args[k] = v
					}
				}
				cmd.Args = args
				return helper.Execute(work, cmd)
			}
			return localExecutor("window", o.Capabilities)(work, cmd)
		})
		o.Capabilities = func() []string {
			v := hostexec.Capabilities()
			if isWayland() {
				v = append(v, "desktop_wayland_portal", "local_pause", "local_stop")
			}
			return v
		}
	} else if isWayland() {
		return errors.New("Wayland desktop requires the local control window; remove --headless")
	}
	return RunConnectorWithOptions(ctx, c, o)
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
	if v.Control != "" {
		c.Control = v.Control
	}
	return client.SaveConfig(config, c)
}
