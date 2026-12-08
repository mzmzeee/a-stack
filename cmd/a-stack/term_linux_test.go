package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The picker turns off autowrap while it draws and turns it on again on
// return: a row of wide characters must take one line, or the redraw leaves
// stale rows behind.
func TestPickerTurnsOffAutowrapOnATerminal(t *testing.T) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()

	var unlock int32
	var n uint32

	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Skip(e)
	}

	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Skip(e)
	}

	tty, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(n), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer tty.Close()

	var mu sync.Mutex
	var out bytes.Buffer
	go func() {
		buf := make([]byte, 4096)
		for {
			k, err := master.Read(buf)
			mu.Lock()
			out.Write(buf[:k])
			mu.Unlock()

			if err != nil {
				return
			}
		}
	}()
	wait := func(want string) string {
		t.Helper()

		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			mu.Lock()
			got := out.String()
			mu.Unlock()

			if strings.Contains(got, want) {
				return got
			}
		}

		t.Fatalf("the terminal never got %q", want)

		return ""
	}

	done := make(chan error, 1)
	go func() {
		_, err := runPicker(context.Background(), tty, tty, newPicker(rowsFixture(time.Now())), "/home/u")
		done <- err
	}()

	// The cursor is hidden once the terminal is raw; then Ctrl-C cancels.
	wait("\x1b[?25l")

	if _, err := master.WriteString("\x03"); err != nil {
		t.Fatal(err)
	}

	if err := <-done; !errors.Is(err, errPickerCancelled) {
		t.Fatal(err)
	}

	got := wait("\x1b[?25h")
	if off, on := strings.Index(got, "\x1b[?7l"), strings.LastIndex(got, "\x1b[?7h"); off < 0 || on < off {
		t.Fatalf("autowrap is not off while the picker draws, or not on again after it:\n%q", got)
	}
}
