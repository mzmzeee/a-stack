package main

import (
	"os"
	"path/filepath"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// writeAtomic replaces file with data through a temporary file in its folder,
// so a reader never sees a partial file.
func writeAtomic(file string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(mode)
	}

	if err == nil {
		err = tmp.Sync()
	}

	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err != nil {
		return err
	}

	return stack.Rename(tmp.Name(), file)
}
