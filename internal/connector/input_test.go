package connector

import (
	"testing"
	"time"
)

func TestMotionNeedsSustainedMovement(t *testing.T) {
	now := time.Now()
	var m motionDetector
	if m.add(500, now) {
		t.Fatal("one cursor jump (agent SetCursorPos) counted as a person")
	}
	m = motionDetector{}
	for i := 0; i < 10; i++ {
		if m.add(2, now) {
			t.Fatal("sensor jitter counted as a person")
		}
	}
	m = motionDetector{}
	m.add(12, now)
	m.add(-10, now.Add(100*time.Millisecond))
	if !m.add(9, now.Add(200*time.Millisecond)) {
		t.Fatal("hand movement not detected")
	}
	m = motionDetector{}
	m.add(20, now)
	m.add(20, now.Add(1500*time.Millisecond)) // window expired, starts over
	if m.add(20, now.Add(1600*time.Millisecond)) {
		t.Fatal("slow drift over seconds counted as one movement")
	}
}

// Windows hook messages: only physical presses, wheels and moves count;
// anything with an injected flag (the agent's own input) never does.
func TestWindowsHookClassification(t *testing.T) {
	if !physicalKey(wmKeyDown, 0) || !physicalKey(wmSysKeyDown, 0) {
		t.Fatal("physical key press missed")
	}
	if physicalKey(wmKeyDown, 0x10) || physicalKey(wmKeyDown, 0x02) || physicalKey(0x101, 0) {
		t.Fatal("injected key or key release counted")
	}
	for _, msg := range []uintptr{wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown, wmMouseWheel, wmMouseHWheel} {
		if press, _ := physicalMouse(msg, 0); !press {
			t.Fatalf("mouse message %#x missed", msg)
		}
		if press, move := physicalMouse(msg, 0x01); press || move {
			t.Fatalf("injected mouse message %#x counted", msg)
		}
	}
	if press, move := physicalMouse(wmMouseMove, 0); press || !move {
		t.Fatal("physical move not reported as a move")
	}
	if press, move := physicalMouse(0x202, 0); press || move { // button up
		t.Fatal("button release counted")
	}
}
