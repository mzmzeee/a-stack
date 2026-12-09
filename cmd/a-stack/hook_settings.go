package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// harnesses are the harnesses a-stack installs hooks for, in report order.
var harnesses = []string{"claude", "codex", "pi", "opencode"}

// harnessTitles names each harness for people; a test checks that every
// harness has one.
var harnessTitles = map[string]string{"claude": "Claude Code", "codex": "Codex", "pi": "Pi", "opencode": "OpenCode"}

// harnessFlags returns flags that select harness alone.
func harnessFlags(harness string) hookFlags {
	return hookFlags{claude: harness == "claude", codex: harness == "codex", pi: harness == "pi", opencode: harness == "opencode"}
}

// selects reports whether the flags select harness.
func (f hookFlags) selects(harness string) bool {
	return map[string]bool{"claude": f.claude, "codex": f.codex, "pi": f.pi, "opencode": f.opencode}[harness]
}

// shimsSupported is false on Windows, where the shims cannot run their
// hooks: both start each hook command with /bin/sh.
var shimsSupported = runtime.GOOS != "windows"

// projectHookSettings returns the project settings file of harness in dir:
// Claude Code's settings.local.json, so it is not committed, or Codex's
// hooks.json. Other harnesses, and an empty dir, have no project hooks.
func projectHookSettings(dir, harness string) (string, bool) {
	name, ok := map[string]string{"claude": filepath.Join(".claude", "settings.local.json"), "codex": filepath.Join(".codex", "hooks.json")}[harness]
	return filepath.Join(dir, name), ok && dir != ""
}

// harnessHookCommand tags command with its harness. Codex on Windows runs
// hook commands in PowerShell, which needs the call operator & to run a
// quoted program path.
// shortcut: PowerShell escapes a single quote unlike sh does, so a
// path with a single quote breaks there; quote per shell if anyone needs it.
func harnessHookCommand(command, harness, goos string) string {
	if harness == "codex" && goos == "windows" && !strings.HasPrefix(command, "& ") {
		command = "& " + command
	}

	return command + " --harness " + harness
}

// maxHookSettingsBytes is far above any real settings file, so a runaway file
// cannot fill memory.
const maxHookSettingsBytes = 64 << 20

// readHookSettings reads a hook settings file of at most maxHookSettingsBytes.
func readHookSettings(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxHookSettingsBytes+1))
	if err == nil && len(data) > maxHookSettingsBytes {
		err = invalid(fmt.Sprintf("hook settings file is larger than %d MiB: %s", maxHookSettingsBytes>>20, printable(file)))
	}

	return data, err
}

// lockHookSettings serializes the read, merge and write of hook settings on
// this machine, so installs, uninstalls and refreshes never drop each other's hooks.
// It holds a lock on the a-stack hook cache folder, which stays out of the
// user's settings folders.
func lockHookSettings() (func(), error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, invalid("cannot find the user cache folder")
	}

	dir := filepath.Dir(hookCacheDir(cache, "agent"))
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, invalid("cannot create the hook lock folder " + printable(dir) + ": " + err.Error())
	}

	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if release, ok := tryLock(dir); ok {
			return release, nil
		}

		if time.Now().After(deadline) {
			return nil, &stack.Error{Code: "storage_unavailable", Message: "another hook install, uninstall or refresh holds the lock on " + printable(dir), Retryable: true}
		}
	}
}

// settingsReadError keeps readHookSettings' own error, such as the size cap,
// and reports any other read failure as storage_unavailable naming the file.
func settingsReadError(file string, err error) error {
	var known *stack.Error
	if errors.As(err, &known) {
		return err
	}

	return &stack.Error{Code: "storage_unavailable", Message: "cannot read " + printable(file) + ": " + err.Error()}
}
