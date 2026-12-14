// Package fsx holds the one file helper both sides need.
package fsx

import (
	"io/fs"
	"os"
	"path/filepath"
)

// WriteAtomic replaces path in one step, so a reader never sees half a file.
// An existing file keeps its permissions; a new one gets mode.
func WriteAtomic(path string, data []byte, mode fs.FileMode) error {
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crossmem-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
