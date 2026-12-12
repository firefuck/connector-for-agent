// Package testutil holds small helpers shared by tests in several packages.
// It is imported only from _test.go files.
package testutil

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// SyncBuffer is a bytes.Buffer that is safe for one writer and concurrent
// readers.
type SyncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *SyncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *SyncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// Eventually polls ok for up to five seconds and fails the test with what and
// any extra detail if it never holds.
func Eventually(t *testing.T, what string, ok func() bool, extra ...func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			detail := ""
			for _, f := range extra {
				detail += f()
			}
			t.Fatal("timed out waiting for ", what, ": ", detail)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
