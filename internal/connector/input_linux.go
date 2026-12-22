package connector

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"relaydesk/internal/hostexec"
	"strconv"
	"sync"
	"time"
)

// Physical input is read from evdev. Agent input never passes through it:
// xdotool injects through XTEST and the GNOME portal through Mutter's own
// virtual devices, so any evdev press or real pointer motion is a person.
var inputDir = "/dev/input"

const (
	evKey  = 1
	evRel  = 2
	relX   = 0
	relY   = 1
	relHW  = 6
	relW   = 8
	motion = 30 // relative units within inputMotionWindow; ignores sensor jitter
)

const inputMotionWindow = time.Second

// inputEventSize is struct input_event: a timeval (two longs), then
// type/code (uint16) and value (int32).
const inputEventSize = 2*strconv.IntSize/8 + 8

// WatchPhysicalInput calls touched for each physical key or button press and
// for deliberate pointer motion. It reads evdev directly when this user may
// (the "input" group), otherwise through `sudo -n relaydesk input-watch`
// when passwordless sudo works. Only a newline per event ever leaves the root
// process: no key codes, so it cannot act as a keylogger for the connector.
func WatchPhysicalInput(ctx context.Context, touched func()) (string, error) {
	if err := watchEvdev(ctx, touched); err == nil {
		return "evdev", nil
	} else if os.Geteuid() == 0 {
		return "", err
	}
	if _, err := hostexec.RootMethod(ctx); err != nil {
		return "", errors.New("needs read access to /dev/input: add this user to the input group or set up passwordless sudo")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, "sudo", "-n", "--", exe, "input-watch")
	stdin, err := c.StdinPipe() // closing it ends the root watcher
	if err != nil {
		return "", err
	}
	stdout, err := c.StdoutPipe()
	if err != nil {
		return "", err
	}
	c.Cancel = func() error { return stdin.Close() }
	c.WaitDelay = 2 * time.Second
	if err = c.Start(); err != nil {
		return "", err
	}
	ready := make(chan error, 1)
	go func() {
		defer func() { _ = c.Wait() }()
		r := bufio.NewReader(stdout)
		line, err := r.ReadString('\n')
		if err != nil || line != "ready\n" {
			ready <- fmt.Errorf("root input watcher failed: %q", line)
			return
		}
		ready <- nil
		for {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			touched()
		}
	}()
	select {
	case err = <-ready:
		if err != nil {
			return "", err
		}
		return "evdev via sudo", nil
	case <-time.After(5 * time.Second):
		_ = stdin.Close()
		return "", errors.New("root input watcher timed out")
	}
}

// RunInputWatch is the root side: it prints "ready", then one newline per
// physical input (at most every 100 ms), and exits when stdin closes.
func RunInputWatch(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _, _ = io.Copy(io.Discard, in); cancel() }()
	events := make(chan struct{}, 1)
	if err := watchEvdev(ctx, func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}); err != nil {
		return err
	}
	if _, err := io.WriteString(out, "ready\n"); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-events:
			if _, err := io.WriteString(out, "\n"); err != nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// watchEvdev opens every event device it may read and rescans for hotplug.
// It fails only when no device could be opened at all.
func watchEvdev(ctx context.Context, touched func()) error {
	var mu sync.Mutex
	open := map[string]bool{}
	scan := func() (opened int, firstErr error) {
		paths, _ := filepath.Glob(filepath.Join(inputDir, "event*"))
		for _, p := range paths {
			mu.Lock()
			already := open[p]
			mu.Unlock()
			if already {
				opened++
				continue
			}
			f, err := os.Open(p)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			opened++
			mu.Lock()
			open[p] = true
			mu.Unlock()
			go func() {
				readEvdev(ctx, f, touched)
				mu.Lock()
				delete(open, p)
				mu.Unlock()
			}()
		}
		return
	}
	n, err := scan()
	if n == 0 {
		if err == nil {
			err = errors.New("no input devices under " + inputDir)
		}
		return err
	}
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				scan()
			}
		}
	}()
	return nil
}

func readEvdev(ctx context.Context, f *os.File, touched func()) {
	stop := context.AfterFunc(ctx, func() { _ = f.Close() })
	defer stop()
	defer f.Close()
	buf := make([]byte, inputEventSize)
	var moved int64
	var since time.Time
	for {
		if _, err := io.ReadFull(f, buf); err != nil {
			return
		}
		tail := buf[inputEventSize-8:]
		kind := binary.NativeEndian.Uint16(tail[0:])
		code := binary.NativeEndian.Uint16(tail[2:])
		value := int32(binary.NativeEndian.Uint32(tail[4:]))
		switch {
		case kind == evKey && value == 1: // press; 0 is release, 2 autorepeat
			touched()
		case kind == evRel && (code == relW || code == relHW):
			touched()
		case kind == evRel && (code == relX || code == relY):
			now := time.Now()
			if now.Sub(since) > inputMotionWindow {
				moved, since = 0, now
			}
			if value < 0 {
				value = -value
			}
			if moved += int64(value); moved >= motion {
				moved, since = 0, now
				touched()
			}
		}
	}
}

// takeoverCheck reports, without reading any event, whether the terminal
// menu can detect physical input. The GTK window has no takeover.
func takeoverCheck(ctx context.Context) (string, string, string) {
	paths, _ := filepath.Glob(filepath.Join(inputDir, "event*"))
	for _, p := range paths {
		if f, err := os.Open(p); err == nil {
			f.Close()
			return "takeover", "ready", "Terminal menu pauses on physical keyboard/mouse input (evdev). The window has no automatic takeover."
		}
	}
	if len(paths) > 0 {
		if _, err := hostexec.RootMethod(ctx); err == nil {
			return "takeover", "ready", "Terminal menu reads physical input through passwordless sudo. The window has no automatic takeover."
		}
	}
	return "takeover", "unsupported", "Terminal menu takeover needs /dev/input access: add the user to the input group or set up passwordless sudo. Otherwise use local Pause."
}
