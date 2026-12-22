package connector

import (
	"context"
	"errors"
	"relaydesk/internal/testutil"
	"strings"
	"sync"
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

func TestTerminalTakeoverPausesOnPhysicalInput(t *testing.T) {
	old := takeoverGrace
	takeoverGrace = 300 * time.Millisecond
	t.Cleanup(func() { takeoverGrace = old })
	session := NewLocalSession(true)
	settings := NewLocalSettings(LocalOptions{})
	out := &testutil.SyncBuffer{}
	menu := newTerminalMenu(out, session, settings, "", nil, func(LocalOptions) error { return nil })
	var touched func()
	menu.watch = func() (string, error) { touched = func() { menu.Physical(session.Change) }; return "test", nil }
	menu.startTakeover()
	paused := func() bool { _, p, _ := session.Snapshot(); return p }
	touched() // paused already: nothing to take over
	menu.command("r", "", session.Change)
	touched() // the operator's own Enter, inside the grace period
	if paused() {
		t.Fatal("grace-period input paused the agent")
	}
	time.Sleep(takeoverGrace)
	touched()
	if !paused() || !strings.Contains(out.String(), "takeover") {
		t.Fatalf("physical input did not pause: %s", out.String())
	}
	menu.command("takeover", "off", session.Change)
	menu.command("r", "", session.Change)
	time.Sleep(takeoverGrace)
	touched()
	if paused() {
		t.Fatal("takeover off still paused")
	}
}

func TestTakeoverWatcherStartsOnlyWhenOn(t *testing.T) {
	settings := NewLocalSettings(LocalOptions{NoTakeover: true})
	menu := newTerminalMenu(&testutil.SyncBuffer{}, NewLocalSession(true), settings, "", nil, func(LocalOptions) error { return nil })
	started := 0
	menu.watch = func() (string, error) { started++; return "", errors.New("no access") }
	if !strings.Contains(menu.describeSettings(), "Takeover: off") || started != 0 {
		t.Fatal("watcher started while takeover was off")
	}
	menu.command("takeover", "on", func(string) {})
	menu.command("takeover", "off", func(string) {})
	menu.command("takeover", "on", func(string) {})
	if started != 1 || !strings.Contains(menu.describeSettings(), "unavailable (no access)") {
		t.Fatalf("started %d times: %s", started, menu.describeSettings())
	}
}

// The Wayland Resume waits for portal consent, and a consent that arrives
// after a local Pause is discarded and the helper told to stop sharing.
func TestConsentGateAppliesOnlyCurrentConsent(t *testing.T) {
	session := NewLocalSession(true)
	var mu sync.Mutex
	var ops []string
	action := func(op string) {
		mu.Lock()
		ops = append(ops, op)
		mu.Unlock()
		session.Change(op)
	}
	helper := &NativeHelper{queue: make(chan any, 16), done: make(chan struct{})}
	gate := &consentGate{ctx: context.Background(), action: action}
	resumed := 0
	gate.resumed = func() { resumed++ }
	gate.attach(helper)
	sent := func() map[string]any {
		t.Helper()
		select {
		case v := <-helper.queue:
			return v.(map[string]any)
		case <-time.After(2 * time.Second):
			t.Fatal("nothing sent to the helper")
			return nil
		}
	}
	paused := func() bool { _, p, _ := session.Snapshot(); return p }
	if !gate.request(true) {
		t.Fatal("request failed")
	}
	if m := sent(); m["op"] != "resume" || m["remember"] != true || !paused() {
		t.Fatalf("resume before consent: %v paused=%v", m, paused())
	}
	gate.helperEvent("resume")
	if paused() || resumed != 1 {
		t.Fatal("consent did not resume")
	}
	gate.local("pause")
	if m := sent(); m["op"] != "pause" || !paused() {
		t.Fatalf("local pause: %v", m)
	}
	gate.request(false)
	sent()
	gate.local("pause")
	sent()
	gate.helperEvent("resume") // late consent for the cancelled Resume
	if m := sent(); m["op"] != "pause" || !paused() || resumed != 1 {
		t.Fatalf("late consent applied: %v paused=%v", m, paused())
	}
	gate.helperEvent("stop")
	mu.Lock()
	last := ops[len(ops)-1]
	mu.Unlock()
	if last != "lost" {
		t.Fatalf("helper exit mapped to %q; only the operator may write the Stop marker", last)
	}
}
