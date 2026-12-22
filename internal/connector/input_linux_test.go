package connector

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func inputEvent(kind, code uint16, value int32) []byte {
	b := make([]byte, inputEventSize)
	tail := b[inputEventSize-8:]
	binary.NativeEndian.PutUint16(tail[0:], kind)
	binary.NativeEndian.PutUint16(tail[2:], code)
	binary.NativeEndian.PutUint32(tail[4:], uint32(value))
	return b
}

// A FIFO stands in for /dev/input/eventN; the kernel struct layout is the same.
func TestPhysicalInputCountsPressesAndRealMotionOnly(t *testing.T) {
	dir := t.TempDir()
	old := inputDir
	inputDir = dir
	t.Cleanup(func() { inputDir = old })
	path := filepath.Join(dir, "event0")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	// Keep a writer open first so the watcher's open does not block.
	w, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	touched := make(chan struct{}, 16)
	if method, err := WatchPhysicalInput(ctx, func() { touched <- struct{}{} }); err != nil || method != "evdev" {
		t.Fatalf("watch: %q %v", method, err)
	}
	expect := func(want bool, what string) {
		t.Helper()
		select {
		case <-touched:
			if !want {
				t.Fatalf("%s counted as physical input", what)
			}
		case <-time.After(200 * time.Millisecond):
			if want {
				t.Fatalf("%s not detected", what)
			}
		}
	}
	write := func(events ...[]byte) {
		for _, e := range events {
			if _, err := w.Write(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(inputEvent(evKey, 30, 0), inputEvent(evKey, 30, 2), inputEvent(0, 0, 0))
	expect(false, "key release/autorepeat/sync")
	write(inputEvent(evRel, relX, 2), inputEvent(evRel, relY, -3))
	expect(false, "sensor jitter")
	write(inputEvent(evKey, 272, 1))
	expect(true, "mouse button press")
	write(inputEvent(evKey, 30, 1))
	expect(true, "key press")
	write(inputEvent(evRel, relW, -1))
	expect(true, "wheel")
	write(inputEvent(evRel, relX, 12), inputEvent(evRel, relY, -10), inputEvent(evRel, relX, 9))
	expect(true, "pointer motion")
}

func TestPhysicalInputUnavailableWithoutDevices(t *testing.T) {
	old := inputDir
	inputDir = t.TempDir()
	t.Cleanup(func() { inputDir = old })
	if err := watchEvdev(context.Background(), func() {}); err == nil {
		t.Fatal("watching an empty input directory reported success")
	}
}
