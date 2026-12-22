package connector

import (
	"context"
	"errors"
	"io"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// The terminal menu installs the same low-level keyboard and mouse hooks as
// the WinForms window, on a locked OS thread with its own message loop.
var (
	user32              = syscall.NewLazyDLL("user32.dll")
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procSetHook         = user32.NewProc("SetWindowsHookExW")
	procUnhook          = user32.NewProc("UnhookWindowsHookEx")
	procCallNext        = user32.NewProc("CallNextHookEx")
	procGetMessage      = user32.NewProc("GetMessageW")
	procPeekMessage     = user32.NewProc("PeekMessageW")
	procPostThreadMsg   = user32.NewProc("PostThreadMessageW")
	procGetModuleHandle = kernel32.NewProc("GetModuleHandleW")
	procGetThreadID     = kernel32.NewProc("GetCurrentThreadId")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14
	wmQuit       = 0x12
)

type kbdLLHook struct {
	VKCode, ScanCode, Flags, Time uint32
	ExtraInfo                     uintptr
}

type msLLHook struct {
	X, Y        int32
	MouseData   uint32
	Flags, Time uint32
	ExtraInfo   uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

// WatchPhysicalInput calls touched for each physical key press, mouse
// button, wheel and sustained mouse motion. Input injected by the agent
// (SendInput, keybd_event, mouse_event) is flagged by Windows and ignored.
// Hooks see the interactive desktop of this session only: not the UAC
// secure desktop or the lock screen.
func WatchPhysicalInput(ctx context.Context, touched func()) (string, error) {
	events := make(chan struct{}, 1)
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	ready := make(chan error, 1)
	go hookLoop(ctx, signal, ready)
	if err := <-ready; err != nil {
		return "", err
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-events:
				touched()
			}
		}
	}()
	return "low-level keyboard/mouse hooks", nil
}

func hookLoop(ctx context.Context, signal func(), ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var motion motionDetector
	var lastX, lastY int32
	var seen bool
	var kh, mh uintptr
	// The callbacks must return quickly or Windows drops the hook, so they
	// only classify and signal; touched runs on another goroutine.
	keyboard := syscall.NewCallback(func(code, message uintptr, info *kbdLLHook) uintptr {
		if int32(code) >= 0 && physicalKey(message, info.Flags) {
			signal()
		}
		r, _, _ := procCallNext.Call(kh, code, message, uintptr(unsafe.Pointer(info)))
		return r
	})
	mouse := syscall.NewCallback(func(code, message uintptr, info *msLLHook) uintptr {
		if int32(code) >= 0 {
			press, move := physicalMouse(message, info.Flags)
			if press {
				signal()
			} else if move {
				if seen {
					dx, dy := int64(info.X-lastX), int64(info.Y-lastY)
					if dx < 0 {
						dx = -dx
					}
					if dy < 0 {
						dy = -dy
					}
					if motion.add(dx+dy, time.Now()) {
						signal()
					}
				}
				lastX, lastY, seen = info.X, info.Y, true
			}
		}
		r, _, _ := procCallNext.Call(mh, code, message, uintptr(unsafe.Pointer(info)))
		return r
	})
	module, _, _ := procGetModuleHandle.Call(0)
	tid, _, _ := procGetThreadID.Call()
	var msg winMsg
	// Create this thread's message queue before anyone posts WM_QUIT to it.
	procPeekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)
	kh, _, _ = procSetHook.Call(whKeyboardLL, keyboard, module, 0)
	mh, _, _ = procSetHook.Call(whMouseLL, mouse, module, 0)
	if kh == 0 || mh == 0 {
		if kh != 0 {
			procUnhook.Call(kh)
		}
		if mh != 0 {
			procUnhook.Call(mh)
		}
		ready <- errors.New("could not install keyboard/mouse hooks; run inside the logged-in desktop session")
		return
	}
	defer procUnhook.Call(kh)
	defer procUnhook.Call(mh)
	stop := context.AfterFunc(ctx, func() { procPostThreadMsg.Call(tid, wmQuit, 0, 0) })
	defer stop()
	ready <- nil
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 { // WM_QUIT or error
			return
		}
	}
}

func RunInputWatch(context.Context, io.Reader, io.Writer) error {
	return errors.New("input-watch is Linux only")
}

func takeoverCheck(context.Context) (string, string, string) {
	return "takeover", "unknown", "Terminal menu pauses on physical keyboard/mouse via low-level hooks; injected agent input is ignored. Not exercised by doctor."
}
