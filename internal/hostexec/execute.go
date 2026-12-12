// Package hostexec runs agent actions on the local host: shell commands,
// root commands through sudo -n, bounded file tools, browser open and the
// desktop backends. It knows nothing about the gateway or leases.
package hostexec

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"relaydesk/internal/protocol"
	"relaydesk/internal/securefile"
	"runtime"
	"strings"
	"sync"
)

func value(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func integer(m map[string]any, k string) int  { f, _ := m[k].(float64); return int(f) }

// CappedBuffer is an io.Writer that keeps at most max bytes and records
// whether anything was dropped. Writes never fail, so a chatty child process
// cannot block on a full pipe.
type CappedBuffer struct {
	mu        sync.Mutex
	b         []byte
	max       int
	truncated bool
}

// NewCappedBuffer returns a buffer that keeps at most max bytes.
func NewCappedBuffer(max int) *CappedBuffer { return &CappedBuffer{max: max} }

// Bytes returns a copy of the bytes kept so far.
func (b *CappedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.b...)
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	left := b.max - len(b.b)
	if left < n {
		b.truncated = true
		p = p[:left]
	}
	b.b = append(b.b, p...)
	return n, nil
}
func run(ctx context.Context, c *exec.Cmd) (map[string]any, error) {
	return runCancel(ctx, c, nil)
}

// runCancel lets a caller replace process-group SIGKILL, e.g. for sudo,
// whose root-owned children cannot be signalled by the connector user.
func runCancel(ctx context.Context, c *exec.Cmd, cancel func(*exec.Cmd) error) (map[string]any, error) {
	b := &CappedBuffer{max: maxShellOutputBytes}
	if c.Env == nil {
		c.Env = ChildEnv()
	}
	c.Stdout = b
	c.Stderr = b
	configureProcess(c)
	if cancel != nil {
		c.Cancel = func() error { return cancel(c) }
	}
	e := c.Run()
	code := 0
	if e != nil {
		var ee *exec.ExitError
		if errors.As(e, &ee) {
			code = ee.ExitCode()
		} else {
			return nil, e
		}
	}
	return map[string]any{"output": string(b.b), "exit_code": code, "truncated": b.truncated, "cancelled": ctx.Err() != nil}, nil
}

// childEnv is the connector's environment without RelayDesk credentials.
// An operator may export RELAYDESK_ADMIN_TOKEN or RELAYDESK_AGENT_TOKEN in the
// shell that starts the connector; agent commands must not read them.
func ChildEnv() []string {
	env := os.Environ()
	out := env[:0:0]
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "RELAYDESK_") && (strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") || strings.HasSuffix(upper, "_CODE")) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// powershellOpenURL is the Windows browser_open script. The URL travels as
// base64: PowerShell also ends a '...' literal at the typographic quotes
// U+2018..U+201B, which url.URL.String keeps verbatim in a query, so doubling
// ASCII quotes alone would let a URL run arbitrary PowerShell.
func powershellOpenURL(u string) string {
	return "$ErrorActionPreference='Stop'; Start-Process -FilePath ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(u)) + "')))"
}

func Execute(ctx context.Context, c protocol.Command) (any, error) {
	a := c.Args
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch c.Action {
	case "system_info":
		host, _ := os.Hostname()
		return map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "hostname": host, "capabilities": Capabilities(), "display": os.Getenv("DISPLAY"), "session_type": os.Getenv("XDG_SESSION_TYPE"), "desktop_coordinates": "Windows: virtual desktop can have negative origin. Linux: X11 root coordinates."}, nil
	case "system_exec":
		command := value(a, "command")
		if strings.TrimSpace(command) == "" {
			return nil, errors.New("command required")
		}
		cmd := shell(ctx, command)
		cmd.Dir = value(a, "cwd")
		return run(ctx, cmd)
	case "files_read":
		f, e := securefile.OpenRegularFile(value(a, "path"), os.O_RDONLY)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
		if len(b) > maxFileBytes {
			return nil, errors.New("file exceeds 4 MiB")
		}
		return map[string]any{"base64": base64.StdEncoding.EncodeToString(b), "bytes": len(b)}, e
	case "files_write":
		b, e := base64.StdEncoding.DecodeString(value(a, "base64"))
		if e != nil {
			return nil, e
		}
		if len(b) > maxFileBytes {
			return nil, errors.New("file exceeds 4 MiB")
		}
		flags := os.O_CREATE | os.O_WRONLY | os.O_EXCL
		if overwrite, _ := a["overwrite"].(bool); overwrite {
			flags = os.O_CREATE | os.O_WRONLY
		}
		f, e := securefile.OpenRegularFile(value(a, "path"), flags)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		if e = f.Truncate(0); e != nil {
			return nil, e
		}
		n, e := f.Write(b)
		ce := f.Close()
		if e == nil {
			e = ce
		}
		return map[string]any{"bytes": n}, e
	case "files_list":
		path := value(a, "path")
		info, e := os.Stat(path)
		if e != nil {
			return nil, e
		}
		if !info.IsDir() {
			return nil, errors.New("directory required")
		}
		f, e := os.OpenFile(path, os.O_RDONLY|securefile.ONonblock, 0)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		ds, e := f.ReadDir(maxDirectoryEntries)
		if e != nil && !errors.Is(e, io.EOF) {
			return nil, e
		}
		out := []map[string]any{}
		for _, d := range ds {
			out = append(out, map[string]any{"name": d.Name(), "directory": d.IsDir()})
		}
		return out, nil
	case "browser_open":
		u, e := url.Parse(value(a, "url"))
		if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, errors.New("absolute http/https URL required")
		}
		return openURL(ctx, u.String())
	default:
		if strings.HasPrefix(c.Action, "desktop_") {
			return desktop(ctx, c.Action, a)
		}
		return nil, fmt.Errorf("unsupported action: %s", c.Action)
	}
}
