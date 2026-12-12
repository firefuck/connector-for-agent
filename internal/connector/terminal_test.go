package connector

import (
	"context"
	"relaydesk/internal/testutil"
	"strings"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"30": 30 * time.Minute, "90s": 90 * time.Second, "1h30m": 90 * time.Minute} {
		if got, e := parseDuration(in); e != nil || got != want {
			t.Fatalf("%s: %v %v", in, got, e)
		}
	}
	for _, bad := range []string{"0", "-5m", "soon"} {
		if _, e := parseDuration(bad); e == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestHelperControlMessagesSurviveStatusBurst(t *testing.T) {
	h := &NativeHelper{queue: make(chan any, 1), done: make(chan struct{})}
	h.Status(ConnectorStatus{State: "idle"}) // queue now full
	if h.Send(map[string]any{"op": "pause"}) {
		t.Fatal("droppable send should not block or succeed on a full queue")
	}
	go func() { time.Sleep(100 * time.Millisecond); <-h.queue }()
	if !h.SendWait(context.Background(), map[string]any{"op": "pause"}) {
		t.Fatal("pause was dropped behind a status update")
	}
	close(h.done)
	if h.SendWait(context.Background(), map[string]any{"op": "pause"}) {
		t.Fatal("send succeeded to a stopped helper")
	}
}

func TestRootOffCancelsRunningWork(t *testing.T) {
	session := NewLocalSession(false)
	settings := NewLocalSettings(LocalOptions{Root: true})
	out := &testutil.SyncBuffer{}
	m := newTerminalMenu(out, session, settings, "sudo", func() (string, error) { return "sudo", nil }, func(LocalOptions) error { return nil })
	begin := func() context.Context {
		t.Helper()
		epoch, _, _ := session.Snapshot()
		work, _, ok := session.Begin(context.Background(), epoch)
		if !ok {
			t.Fatal("could not begin work")
		}
		return work
	}

	work := begin()
	m.command("root", "off", session.Change)
	if work.Err() == nil {
		t.Fatal("root off left a running root command alive")
	}
	if settings.Get().Root {
		t.Fatal("root still on after root off")
	}
	if !strings.Contains(out.String(), "cancelled") {
		t.Fatal("root off did not report the cancellation:", out.String())
	}
	session.End()

	work = begin()
	m.command("root", "on", session.Change)
	if !settings.Get().Root {
		t.Fatal("root on was not applied:", out.String())
	}
	if work.Err() != nil {
		t.Fatal("root on cancelled running work")
	}
}

// A Pause from `relaydesk control` is applied before Notify sees it. If the
// operator resumes with an auto-pause in between, Notify must not drop that
// new timer, or the connector would run without its promised auto-pause.
func TestTerminalNotifyKeepsAutoPauseSetAfterExternalPause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &testutil.SyncBuffer{}
	session := NewLocalSession(true)
	m := newTerminalMenu(out, session, NewLocalSettings(LocalOptions{}), "", nil, nil)
	hasTimer := func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.autoPause != nil }
	notices := newLocalNotices()

	// Normal case: an external pause while running clears the timer.
	m.command("r", "30m", session.Change)
	session.Change("pause")
	notices.Post("pause")
	go m.Notify(ctx, notices)
	testutil.Eventually(t, "first notice", func() bool { return strings.Count(out.String(), "Local control command") == 1 }, out.String)
	if hasTimer() {
		t.Fatal("external pause left the auto-pause timer running")
	}

	// Race: the operator resumes before Notify handles the pause.
	cancel()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	late := newLocalNotices()
	session.Change("pause")
	late.Post("pause")
	m.command("r", "30m", session.Change)
	go m.Notify(ctx, late)
	testutil.Eventually(t, "second notice", func() bool { return strings.Count(out.String(), "Local control command") == 2 }, out.String)
	if _, paused, _ := session.Snapshot(); paused {
		t.Fatal("session not running after resume")
	}
	if !hasTimer() {
		t.Fatal("Notify dropped the auto-pause set by a later resume")
	}
	m.command("p", "", session.Change) // stop the 30m timer
}
