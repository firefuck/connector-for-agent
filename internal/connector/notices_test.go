package connector

import (
	"context"
	"relaydesk/internal/testutil"
	"sync"
	"testing"
	"time"
)

// While the local window is busy (its helper queue full), more Pause/Stop
// requests may arrive than any fixed buffer holds. The window must still learn
// the last one, or it keeps sharing the screen and its Resume does nothing.
func TestForwardNoticesDeliversStopWhileHelperIsBusy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notices := newLocalNotices()
	release := make(chan struct{})
	var mu sync.Mutex
	var sent []string
	go forwardNotices(ctx, notices, func(op string) bool {
		mu.Lock()
		sent = append(sent, op)
		first := len(sent) == 1
		mu.Unlock()
		if first {
			<-release // the helper is slow to take the first notice
		}
		return true
	})
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(sent) == 0 {
			return ""
		}
		return sent[len(sent)-1]
	}

	notices.Post("pause")
	testutil.Eventually(t, "first notice reaches the helper", func() bool { return last() == "pause" })
	for i := 0; i < 6; i++ {
		notices.Post("pause") // must not block the control socket
	}
	notices.Post("stop")
	close(release)
	testutil.Eventually(t, "stop reaches the helper", func() bool { return last() == "stop" })
}

// Stop is final: a Pause that arrives before the consumer reads the Stop must
// not replace it, or the window would think the connector is only paused.
func TestLocalNoticesKeepStopOverLaterPause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	notices := newLocalNotices()
	notices.Post("pause")
	notices.Post("stop")
	notices.Post("pause")
	if op, ok := notices.Next(ctx); !ok || op != "stop" {
		t.Fatalf("got %q, %v; want stop", op, ok)
	}
}
