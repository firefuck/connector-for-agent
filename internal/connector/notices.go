package connector

import (
	"context"
	"sync"
)

// localNotices carries Pause/Stop from `relaydesk control` to the local
// window or terminal menu. It never blocks the sender and never loses the
// latest notice: pending notices coalesce into the newest one, except that a
// Stop is final and is never replaced by a later notice.
type localNotices struct {
	mu      sync.Mutex
	pending string
	stopped bool
	ready   chan struct{} // holds one token while a notice is pending
}

func newLocalNotices() *localNotices {
	return &localNotices{ready: make(chan struct{}, 1)}
}

// Post records op as the latest notice without blocking.
func (n *localNotices) Post(op string) {
	n.mu.Lock()
	if !n.stopped {
		n.pending = op
		n.stopped = op == "stop"
	}
	n.mu.Unlock()
	select {
	case n.ready <- struct{}{}:
	default: // a token is already waiting; the consumer will read pending
	}
}

// Next waits for the latest pending notice; ok is false once ctx is done.
func (n *localNotices) Next(ctx context.Context) (op string, ok bool) {
	for {
		select {
		case <-ctx.Done():
			return "", false
		case <-n.ready:
		}
		n.mu.Lock()
		op, n.pending = n.pending, ""
		n.mu.Unlock()
		if op != "" {
			return op, true
		}
	}
}

// forwardNotices hands each notice to send, one at a time. A slow send only
// makes later notices coalesce; it returns when send fails or ctx is done.
func forwardNotices(ctx context.Context, n *localNotices, send func(op string) bool) {
	for {
		op, ok := n.Next(ctx)
		if !ok || !send(op) {
			return
		}
	}
}
