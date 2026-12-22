package connector

import "time"

// Pointer motion counts as a person only when it is sustained: at least
// motionEvents events moving motionDistance units within motionWindow.
// Sensor jitter and a single cursor jump (Windows SetCursorPos from the
// agent's desktop_move) stay below it.
const (
	motionDistance = 30
	motionEvents   = 3
	motionWindow   = time.Second
)

type motionDetector struct {
	since  time.Time
	events int
	moved  int64
}

// add records one movement of distance d and reports deliberate motion.
func (m *motionDetector) add(d int64, now time.Time) bool {
	if now.Sub(m.since) > motionWindow {
		*m = motionDetector{since: now}
	}
	if d < 0 {
		d = -d
	}
	m.events++
	m.moved += d
	if m.events >= motionEvents && m.moved >= motionDistance {
		*m = motionDetector{since: now}
		return true
	}
	return false
}

// Windows low-level hook classification. Flags come from KBDLLHOOKSTRUCT
// and MSLLHOOKSTRUCT; the agent's SendInput/keybd_event/mouse_event input
// carries an injected flag and is never a takeover.
const (
	wmKeyDown     = 0x100
	wmSysKeyDown  = 0x104
	wmMouseMove   = 0x200
	wmLButtonDown = 0x201
	wmRButtonDown = 0x204
	wmMButtonDown = 0x207
	wmMouseWheel  = 0x20a
	wmXButtonDown = 0x20b
	wmMouseHWheel = 0x20e

	llkhfInjected = 0x10 | 0x02 // LLKHF_INJECTED | LLKHF_LOWER_IL_INJECTED
	llmhfInjected = 0x01 | 0x02 // LLMHF_INJECTED | LLMHF_LOWER_IL_INJECTED
)

func physicalKey(message uintptr, flags uint32) bool {
	return (message == wmKeyDown || message == wmSysKeyDown) && flags&llkhfInjected == 0
}

// physicalMouse reports a press or wheel; moves are reported separately so
// the caller can require sustained motion.
func physicalMouse(message uintptr, flags uint32) (press, move bool) {
	if flags&llmhfInjected != 0 {
		return false, false
	}
	switch message {
	case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown, wmMouseWheel, wmMouseHWheel:
		return true, false
	case wmMouseMove:
		return false, true
	}
	return false, false
}
