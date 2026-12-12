package core

import (
	"os"
	"path/filepath"
	"runtime"
)

// Replace through a private, unpredictable file. WriteFile on an existing path
// preserves its old mode and follows symlinks, which is unsafe for credentials.
func writePrivateFile(path string, data []byte) error {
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
