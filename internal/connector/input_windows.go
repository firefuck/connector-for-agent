package connector

import (
	"context"
	"errors"
	"io"
)

// The Windows window helper detects takeover with low-level hooks; the
// terminal menu has no hook thread yet, so Pause stays manual there.
func WatchPhysicalInput(context.Context, func()) (string, error) {
	return "", errors.New("not available in the Windows terminal menu yet; use p or the window")
}

func RunInputWatch(context.Context, io.Reader, io.Writer) error {
	return errors.New("input-watch is Linux only")
}

func takeoverCheck(context.Context) (string, string, string) {
	return "takeover", "unsupported", "Linux only."
}
