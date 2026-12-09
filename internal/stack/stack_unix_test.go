//go:build linux || darwin

package stack

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFIFOCredentialFailsWithoutBlocking(t *testing.T) {
	path := filepath.Join(privateTestDir(t), "fifo.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { _, err := ReadCredential(path); done <- err }()

	select {
	case err := <-done:
		requireCode(t, err, "invalid_input")
	case <-time.After(time.Second):
		t.Fatal("FIFO credential blocked")
	}
}

// TestUnsafeStateFilesGetThePrivacyError: openPrivate itself refuses the
// database, the lock file or a credential that others can read.
func TestUnsafeStateFilesGetThePrivacyError(t *testing.T) {
	dir := privateTestDir(t)
	for _, name := range []string{"state.db", "service.lock", "operator.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	_, dbErr := ensureDatabaseFile(dir)
	_, lockErr := lockFile(filepath.Join(dir, "service.lock"))
	_, readErr := privateRead(filepath.Join(dir, "operator.json"))

	for _, err := range []error{dbErr, lockErr, readErr} {
		if err == nil || !strings.Contains(err.Error(), "owner-only permissions") {
			t.Fatal("want the privacy error, got", err)
		}
	}
}
