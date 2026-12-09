package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
func harnessFlags(harness string) hookFlags { return hookFlags{selected: []string{harness}} }

// selects reports whether the flags select harness.
func (f hookFlags) selects(harness string) bool { return slices.Contains(f.selected, harness) }

// hookSettings returns the settings files to change: Claude Code's
// settings.json (settings.local.json in a project, so it is not committed),
// Codex's hooks.json, and with --pi or --opencode the hook list of the Pi
// extension or the OpenCode plugin.
func hookSettings(f hookFlags, project bool) (map[string]string, error) {
	files := map[string]string{}
	both := len(f.selected) == 0
	if project {
		if f.selects("pi") {
			return nil, invalid("--pi has no --project: Pi loads a project's extensions only in a trusted project, and the hook list would put a credential path in it; install the Pi hooks without --project")
		}

		if f.selects("opencode") {
			return nil, invalid("--opencode has no --project: the hook list would put a credential path in the project's .opencode folder; install the OpenCode hooks without --project")
		}

		dir, err := os.Getwd()
		if err != nil {
			return nil, invalid("cannot read the current folder")
		}

		for _, harness := range harnesses {
			if file, ok := projectHookSettings(dir, harness); ok && (both || f.selects(harness)) {
				files[harness] = file
			}
		}

		return files, nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, invalid("cannot find home directory")
	}

	config := filepath.Join(home, ".config") // OpenCode's, also on macOS and Windows
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" && f.selects("opencode") {
		if !filepath.IsAbs(v) {
			return nil, invalid("XDG_CONFIG_HOME must be absolute")
		}

		config = v
	}

	for _, h := range []struct {
		harness, variable, dir, name string
		on                           bool
	}{
		{"claude", "CLAUDE_CONFIG_DIR", ".claude", "settings.json", both || f.selects("claude")},
		{"codex", "CODEX_HOME", ".codex", "hooks.json", both || f.selects("codex")},
		{"pi", "PI_CODING_AGENT_DIR", filepath.Join(".pi", "agent"), "a-stack-hooks.json", f.selects("pi")},
		{"opencode", "OPENCODE_CONFIG_DIR", filepath.Join(config, "opencode"), "a-stack-hooks.json", f.selects("opencode")},
	} {
		if !h.on {
			continue
		}

		dir := h.dir
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(home, dir)
		}

		if v := os.Getenv(h.variable); v != "" {
			if !filepath.IsAbs(v) {
				return nil, invalid(h.variable + " must be absolute")
			}

			dir = v
		}

		files[h.harness] = filepath.Join(dir, h.name)
	}

	return files, nil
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

// hasSymlink reports whether file or a folder above it is a symlink.
func hasSymlink(file string) (bool, error) {
	for dir := file; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return false, err
		}

		if info.Mode()&os.ModeSymlink != 0 {
			return true, nil
		}

		if filepath.Dir(dir) == dir {
			return false, nil
		}
	}
}

// rewriteHookCommands replaces each hook command in file with what rewrite
// returns for it; "" keeps the command. It walks the command hooks of every
// event, not only the events install writes, because a share must repoint
// them all. It holds the lock of install and uninstall, so it never drops the
// hooks they write at the same time. It leaves a missing, linked or malformed
// file alone and keeps every other key.
func rewriteHookCommands(file string, rewrite func(command string) (string, error)) (bool, error) {
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	if !info.Mode().IsRegular() {
		return false, nil
	}

	release, err := lockHookSettings()
	if err != nil {
		return false, err
	}
	defer release()

	if linked, err := hasSymlink(file); err != nil || linked {
		return false, err
	}

	data, err := readHookSettings(file)
	if err != nil {
		return false, err
	}

	var doc, events map[string]json.RawMessage
	if json.Unmarshal(data, &doc) != nil || json.Unmarshal(doc["hooks"], &events) != nil {
		return false, nil
	}

	// Groups and hooks stay raw, and a changed hook or group gets only its one
	// new value, so every object keeps its key order.
	changed := false
	for event, raw := range events {
		var groups []json.RawMessage
		if json.Unmarshal(raw, &groups) != nil {
			continue
		}

		eventChanged := false
		for i, rawGroup := range groups {
			var group map[string]json.RawMessage
			var hooks []json.RawMessage
			if json.Unmarshal(rawGroup, &group) != nil || json.Unmarshal(group["hooks"], &hooks) != nil {
				continue
			}

			groupChanged := false
			for k, rawHook := range hooks {
				var hook map[string]json.RawMessage
				var kind, command string
				if json.Unmarshal(rawHook, &hook) != nil || json.Unmarshal(hook["type"], &kind) != nil || kind != "command" || json.Unmarshal(hook["command"], &command) != nil {
					continue
				}

				updated, err := rewrite(command)
				if err != nil {
					return false, err
				}

				if updated != "" && updated != command {
					value, _ := marshalSettings(updated)
					if hooks[k], err = setJSONKey(rawHook, "command", value); err != nil {
						return false, err
					}

					groupChanged = true
				}
			}

			if groupChanged {
				value, _ := marshalSettings(hooks)

				var err error
				if groups[i], err = setJSONKey(rawGroup, "hooks", value); err != nil {
					return false, err
				}

				eventChanged = true
			}
		}

		if eventChanged {
			events[event], _ = marshalSettings(groups)
			changed = true
		}
	}

	if !changed {
		return false, nil
	}

	doc["hooks"], _ = marshalSettings(events)

	if data, err = encodeSettings(doc); err != nil {
		return false, err
	}

	return true, writeAtomic(file, data, info.Mode().Perm())
}

// encodeSettings writes doc as a settings file: sorted top-level keys,
// two-space indent and a final newline. Callers sort the event names in
// "hooks" too, as they write that object from a map. Values a-stack did not change stay
// raw, so they keep their key order and escapes, and a settings file in a
// dotfiles repository gets no noisy diff.
func encodeSettings(doc map[string]json.RawMessage) ([]byte, error) {
	data, err := marshalSettings(doc)
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err = json.Indent(&out, data, "", "  "); err != nil {
		return nil, err
	}

	return append(out.Bytes(), '\n'), nil
}

// marshalSettings is json.Marshal that keeps &, < and > as written, as the
// harnesses write them, such as the call operator of a Windows Codex command.
func marshalSettings(v any) (json.RawMessage, error) {
	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(v)

	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), err
}

// setJSONKey returns the JSON object raw with the value of key replaced by
// value. Every other member keeps its place, and every member keeps the bytes
// of its name; the untouched values keep theirs too.
func setJSONKey(raw json.RawMessage, key string, value json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, invalid("hook settings hold a malformed object")
	}

	out := []byte{'{'}
	for decoder.More() {
		start := decoder.InputOffset()

		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}

		name := bytes.TrimLeft(raw[start:decoder.InputOffset()], " \t\r\n,")

		var member json.RawMessage
		if err = decoder.Decode(&member); err != nil {
			return nil, err
		}

		if token == key {
			member = value
		}

		if len(out) > 1 {
			out = append(out, ',')
		}

		out = append(append(append(out, name...), ':'), member...)
	}

	return append(out, '}'), nil
}
