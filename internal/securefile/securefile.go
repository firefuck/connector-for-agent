// Package securefile holds the file primitives used for credentials, state and
// agent file tools: private atomic replacement and regular-file-only opens.
package securefile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// WritePrivateFile replaces path through a private, unpredictable file. WriteFile on an existing path
// preserves its old mode and follows symlinks, which is unsafe for credentials.
func WritePrivateFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".relaydesk-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	// The rename is durable only once the directory entry reaches the disk.
	// Without this a crash can restore the previous state, for example a
	// device or agent that the admin was already told is revoked.
	return syncDirectory(filepath.Dir(path))
}

// syncDirectory is a variable so tests can observe and fail it.
var syncDirectory = func(dir string) error {
	if runtime.GOOS == "windows" {
		return nil // NTFS commits renames itself; directory handles cannot be flushed.
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	return err
}

// OpenRegularFile opens path only when it is, and stays, a regular file.
func OpenRegularFile(path string, flags int) (*os.File, error) {
	// Preflight also avoids opening named pipes on Windows. Recheck the handle
	// before reading/truncating; Linux additionally opens nonblocking to close
	// the FIFO replacement race between stat and open.
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("only regular files are supported")
	}
	if err != nil && !(os.IsNotExist(err) && flags&os.O_CREATE != 0) {
		return nil, err
	}
	f, err := os.OpenFile(path, flags|ONonblock, 0600)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("only regular files are supported")
	}
	return f, nil
}
