package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"relaydesk"
	"relaydesk/internal/client"
	"relaydesk/internal/connector"
	"relaydesk/internal/gateway"
	"relaydesk/internal/hostexec"
	"relaydesk/internal/protocol"
	"strings"
	"syscall"
	"time"
)

type exitStatus int

func (e exitStatus) Error() string { return "diagnosis incomplete" }
func main() {
	if e := mainRun(); e != nil {
		if code, ok := e.(exitStatus); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "Error:", e)
		// The wizard is usually started by double-click, in a console that
		// closes on exit. Keep the error readable; never wait when scripted.
		if info, se := os.Stdin.Stat(); len(os.Args) < 2 && se == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(os.Stderr, "Press Enter to close. ")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		os.Exit(1)
	}
}
func mainRun() error {
	if len(os.Args) < 2 {
		return wizard()
	}
	switch os.Args[1] {
	case "version":
		fmt.Println(relaydesk.Name, relaydesk.Version)
		return nil
	case "license":
		fmt.Print(relaydesk.NoticeText(), relaydesk.LicenseText())
		return nil
	case "help", "--help", "-h":
		fmt.Println(relaydesk.Name + ": gateway | pair | connector (alias: start) | control | sudoers | doctor | admin | mcp | token | version | license\nRun a command with --help for flags. No arguments starts the pairing wizard.")
		return nil
	case "token":
		fmt.Println(protocol.Secret())
		return nil
	}
	if os.Args[1] == "start" {
		os.Args[1] = "connector" // short alias
	}
	f := flag.NewFlagSet(os.Args[1], flag.ContinueOnError)
	jsonOutput := f.Bool("json", false, "Machine-readable diagnosis")
	headless := f.Bool("headless", false, "Run without the local window (X11/shell testing only)")
	autostart := f.Bool("autostart", false, "Respect a previous local Stop")
	terminal := f.Bool("terminal", false, "Use a text menu in this terminal instead of the local window (X11/Windows; default: saved wizard choice)")
	persistent := f.Bool("persistent", false, "Hold agent sessions until release or local Pause/Stop (default: saved wizard choice)")
	window := f.Bool("window", false, "Use the local window even when the terminal menu was saved")
	root := f.Bool("root", false, "Allow system_exec_root via passwordless sudo, Linux only (default: saved wizard choice)")
	gatewayURL := f.String("gateway", os.Getenv("RELAYDESK_GATEWAY"), "Gateway URL")
	wg := f.Bool("wireguard-http", os.Getenv("RELAYDESK_WIREGUARD_HTTP") == "1", "Allow HTTP over your WireGuard network")
	config := f.String("config", client.DefaultConfig(), "Connector credential file")
	name := f.String("name", "", "Device or agent name")
	code := f.String("code", "", "One-time pairing code; prefer RELAYDESK_PAIR_CODE")
	listen := f.String("listen", "127.0.0.1:8787", "Gateway bind address")
	state := f.String("state", "data/state.json", "Gateway persistent state")
	cert := f.String("tls-cert", "", "TLS certificate PEM")
	key := f.String("tls-key", "", "TLS private key PEM")
	duration := f.Duration("duration", 0, "Connector session duration (0 = persistent process)")
	devices := f.String("devices", "", "Comma-separated device IDs or *")
	tools := f.String("tools", "*", "Comma-separated tool permissions; * = all, empty = none")
	id := f.String("id", "", "Identity to revoke")
	kind := f.String("kind", "", "device or agent")
	op := f.String("op", "list", "admin: list, pair, agent, permissions, revoke; control: pause, stop, status; sudoers: enable, disable, status")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "doctor":
		report := connector.Doctor(ctx, *config)
		if *jsonOutput {
			if e := json.NewEncoder(os.Stdout).Encode(report); e != nil {
				return e
			}
		} else {
			fmt.Print(report.Text())
		}
		if report.ExitCode != 0 {
			return exitStatus(report.ExitCode)
		}
		return nil
	case "input-watch":
		// Internal: started by the terminal menu through sudo -n for takeover.
		return connector.RunInputWatch(ctx, os.Stdin, os.Stdout)
	case "sudoers":
		if *op == "list" {
			*op = "status"
		}
		result, e := hostexec.ConfigureSudoers(*op, os.Getenv("SUDO_USER"))
		if e != nil {
			return e
		}
		fmt.Println(result)
		return nil
	case "control":
		result, e := connector.LocalControl(*config, *op)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "gateway":
		g, e := gateway.NewGateway(*state, os.Getenv("RELAYDESK_ADMIN_TOKEN"))
		if e != nil {
			return e
		}
		defer g.Close()
		s := &http.Server{Addr: *listen, Handler: g, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 330 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
		shutdownDone := make(chan struct{})
		go func() {
			defer close(shutdownDone)
			<-ctx.Done()
			_ = g.Close()
			c, cc := context.WithTimeout(context.Background(), 5*time.Second)
			defer cc()
			if s.Shutdown(c) != nil {
				_ = s.Close()
			}
		}()
		fmt.Fprintln(os.Stderr, relaydesk.Name+" gateway listening on", *listen)
		if *cert != "" {
			e = s.ListenAndServeTLS(*cert, *key)
		} else {
			e = s.ListenAndServe()
		}
		if errors.Is(e, http.ErrServerClosed) {
			<-shutdownDone
			return nil
		}
		return e
	case "pair":
		if *code == "" {
			*code = os.Getenv("RELAYDESK_PAIR_CODE")
		}
		if *code == "" {
			return errors.New("pairing code required")
		}
		if _, e := os.Stat(*config); e == nil {
			return errors.New("configuration already exists; use a new --config or remove the old one intentionally")
		}
		c, e := client.NewClient(strings.TrimRight(*gatewayURL, "/"), "", *wg)
		if e != nil {
			return e
		}
		var out struct {
			ID    string `json:"id"`
			Token string `json:"token"`
		}
		if e = c.Post(ctx, "/pair", map[string]string{"code": *code, "name": *name}, &out); e != nil {
			return e
		}
		if e = client.SaveConfig(*config, client.Config{Gateway: c.URL, Token: out.Token, ID: out.ID, Wireguard: *wg}); e != nil {
			return e
		}
		fmt.Println("Paired device:", out.ID, "\nSaved configuration:", *config)
		return nil
	case "connector":
		cfg, e := client.ReadConfig(*config)
		if e != nil {
			return e
		}
		c, e := client.NewClient(cfg.Gateway, cfg.Token, cfg.Wireguard)
		if e != nil {
			return e
		}
		// Saved wizard/menu choices apply unless a flag says otherwise.
		opts := connector.LocalOptions{Persistent: cfg.Persistent, Root: cfg.Root, NoTakeover: cfg.TakeoverOff, RememberConsent: cfg.RememberConsent}
		useTerminal := cfg.Control == "terminal" && !*headless && !*autostart
		f.Visit(func(v *flag.Flag) {
			switch v.Name {
			case "persistent":
				opts.Persistent = *persistent
			case "root":
				opts.Root = *root
			case "terminal":
				useTerminal = *terminal
			case "window":
				useTerminal = !*window
			}
		})
		interactive := false
		if info, se := os.Stdin.Stat(); se == nil && info.Mode()&os.ModeCharDevice != 0 {
			interactive = true
		}
		if useTerminal && !interactive && !*terminal {
			fmt.Fprintln(os.Stderr, "Saved terminal menu needs an interactive terminal; opening the local window instead")
			useTerminal = false
		}
		if *duration > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, *duration)
			defer cancel()
		}
		if useTerminal {
			if *headless || *autostart {
				return errors.New("--terminal cannot be combined with --headless or --autostart")
			}
			if !interactive {
				return errors.New("--terminal needs an interactive terminal on stdin")
			}
			fmt.Fprintln(os.Stderr, "Connecting device:", cfg.ID, "— type q to stop, Ctrl+C to disconnect")
			return connector.RunTerminalConnector(ctx, c, *config, os.Stdin, os.Stdout, opts)
		}
		fmt.Fprintln(os.Stderr, "Connecting device:", cfg.ID, "— Ctrl+C to disconnect")
		return connector.RunInteractiveConnector(ctx, c, *config, *headless, *autostart, opts)
	case "admin":
		c, e := client.NewClient(strings.TrimRight(*gatewayURL, "/"), os.Getenv("RELAYDESK_ADMIN_TOKEN"), *wg)
		if e != nil {
			return e
		}
		ds := []string{}
		for _, s := range strings.Split(*devices, ",") {
			if strings.TrimSpace(s) != "" {
				ds = append(ds, strings.TrimSpace(s))
			}
		}
		ts := []string{}
		for _, tool := range strings.Split(*tools, ",") {
			if tool = strings.TrimSpace(tool); tool != "" {
				ts = append(ts, tool)
			}
		}
		var out any
		e = c.Post(ctx, "/admin/"+*op, map[string]any{"name": *name, "devices": ds, "tools": ts, "id": *id, "kind": *kind}, &out)
		if e != nil {
			return e
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	case "mcp":
		c, e := client.NewClient(strings.TrimRight(*gatewayURL, "/"), os.Getenv("RELAYDESK_AGENT_TOKEN"), *wg)
		if e != nil {
			return e
		}
		go func() { <-ctx.Done(); _ = os.Stdin.Close(); _ = os.Stdout.Close() }()
		return client.RunMCPBridge(ctx, c, os.Stdin, os.Stdout)
	}
	return errors.New("unknown command; use relaydesk help")
}
func wizard() error {
	reader := bufio.NewReader(os.Stdin)
	ask := func(q string) string { fmt.Print(q); s, _ := reader.ReadString('\n'); return strings.TrimSpace(s) }
	fmt.Printf("%s connector %s\nWindows / Linux X11 / GNOME Wayland. Local controls open after pairing.\n", relaydesk.Name, relaydesk.Version)
	path := client.DefaultConfig()
	if _, e := os.Stat(path); os.IsNotExist(e) {
		u := ask("Gateway URL: ")
		code := ask("Pairing code: ")
		name := ask("Device name: ")
		wg := false
		if strings.HasPrefix(u, "http://") {
			wg = strings.EqualFold(ask("Is this your trusted WireGuard network? (yes/no): "), "yes")
		}
		c, e := client.NewClient(strings.TrimRight(u, "/"), "", wg)
		if e != nil {
			return e
		}
		var out struct{ ID, Token string }
		if e = c.Post(context.Background(), "/pair", map[string]string{"code": code, "name": name}, &out); e != nil {
			return e
		}
		if e = client.SaveConfig(path, client.Config{Gateway: c.URL, Token: out.Token, ID: out.ID, Wireguard: wg}); e != nil {
			return e
		}
	}
	cfg, e := client.ReadConfig(path)
	if e != nil {
		return e
	}
	c, e := client.NewClient(cfg.Gateway, cfg.Token, cfg.Wireguard)
	if e != nil {
		return e
	}
	fmt.Println("Config:", filepath.Clean(path))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, changed := connector.ChooseLocalSettings(reader, os.Stdout, cfg, connector.DefaultWizardEnv(ctx, setupSudo))
	// Saved by the connector after it takes the lock, never by a second instance.
	opts := connector.LocalOptions{Persistent: cfg.Persistent, Root: cfg.Root, NoTakeover: cfg.TakeoverOff, RememberConsent: cfg.RememberConsent, Remember: changed, Control: cfg.Control}
	if cfg.Control == "terminal" {
		return connector.RunTerminalConnector(ctx, c, path, reader, os.Stdout, opts)
	}
	return connector.RunInteractiveConnector(ctx, c, path, false, false, opts)
}

// setupSudo re-runs this binary through sudo so the password prompt and the
// sudoers change are visible to the operator in this terminal.
func setupSudo() error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	cmd := exec.Command("sudo", exe, "sudoers", "--op", "enable")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
