package connector

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"relaydesk/internal/hostexec"
	"relaydesk/internal/protocol"
	"sync"
	"time"
)

//go:embed native/linux.py
var linuxHelper string

//go:embed native/windows.ps1
var windowsHelper string

type NativeHelper struct {
	cmd     *exec.Cmd
	input   io.WriteCloser
	queue   chan any
	done    chan struct{}
	ready   chan struct{}
	mu      sync.Mutex
	pending map[string]chan protocol.Result
	action  func(string)
}

func StartNativeHelper(ctx context.Context, action func(string)) (*NativeHelper, error) {
	return startNativeHelper(ctx, action, nil, nil)
}

// helperEnv adds explicit helper settings to the filtered environment; the
// operator's exported RELAYDESK_* secrets never reach the helper.
func helperEnv(extra []string) []string { return append(hostexec.ChildEnv(), extra...) }

// startNativeHelper passes notices (plain status text) to notice and extra
// arguments and environment to the helper process.
func startNativeHelper(ctx context.Context, action func(string), notice func(string), env []string, args ...string) (*NativeHelper, error) {
	cmd, err := nativeCommand(ctx, args...)
	if err != nil {
		return nil, err
	}
	cmd.Env = helperEnv(env)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	h := &NativeHelper{cmd: cmd, input: input, queue: make(chan any, 16), done: make(chan struct{}), ready: make(chan struct{}), pending: map[string]chan protocol.Result{}, action: action}
	go func() {
		enc := json.NewEncoder(input)
		for {
			select {
			case <-h.done:
				return
			case <-ctx.Done():
				return
			case v := <-h.queue:
				if enc.Encode(v) != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer close(h.done)
		defer action("lost") // Losing the visible local control must fail closed.
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 65536), protocol.MaxMessageBytes)
		var once sync.Once
		for scanner.Scan() {
			var m struct {
				Event, ID, Message string
				Data               any
				Error              string
			}
			if json.Unmarshal(scanner.Bytes(), &m) != nil {
				break
			}
			switch m.Event {
			case "ready":
				once.Do(func() { close(h.ready) })
			case "pause", "resume", "stop":
				action(m.Event)
			case "notice":
				if notice != nil {
					notice(m.Message)
				}
			default:
				h.mu.Lock()
				ch := h.pending[m.ID]
				h.mu.Unlock()
				if ch != nil {
					select {
					case ch <- protocol.Result{Data: m.Data, Error: m.Error}:
					default:
					}
				}
			}
		}
		input.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	select {
	case <-h.ready:
		return h, nil
	case <-h.done:
		return nil, errors.New("local control window failed to start; run relaydesk doctor")
	case <-ctx.Done():
		h.Close()
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		h.Close()
		return nil, errors.New("local control window timed out; run relaydesk doctor")
	}
}
func (h *NativeHelper) Close() {
	h.input.Close()
	if h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
}

// Send queues a droppable message (status) and never blocks.
func (h *NativeHelper) Send(v any) bool {
	select {
	case <-h.done:
		return false
	case h.queue <- v:
		return true
	default:
		return false
	}
}

// SendWait queues a message that must not be dropped (pause, stop, execute,
// cancel). A burst of status updates must not look like a dead helper; it
// fails only when the helper is gone, ctx ends or the queue stays full.
func (h *NativeHelper) SendWait(ctx context.Context, v any) bool {
	timer := time.NewTimer(helperSendTimeout)
	defer timer.Stop()
	select {
	case <-h.done:
		return false
	case h.queue <- v:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}
func (h *NativeHelper) Status(s ConnectorStatus) { h.Send(map[string]any{"op": "status", "status": s}) }
func (h *NativeHelper) Execute(ctx context.Context, c protocol.Command) (any, error) {
	id := protocol.Secret()[:24]
	ch := make(chan protocol.Result, 1)
	h.mu.Lock()
	h.pending[id] = ch
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.pending, id); h.mu.Unlock() }()
	if !h.SendWait(ctx, map[string]any{"op": "execute", "id": id, "action": c.Action, "args": c.Args}) {
		return nil, errors.New("desktop helper unavailable")
	}
	select {
	case r := <-ch:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Data, nil
	case <-h.done:
		return nil, errors.New("desktop helper stopped")
	case <-ctx.Done():
		if !h.SendWait(context.Background(), map[string]any{"op": "cancel", "id": id}) {
			h.Close()
		}
		return nil, ctx.Err()
	}
}
