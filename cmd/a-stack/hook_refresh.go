package main

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const hookMigrationNotice = "Hook commands were upgraded. Each Agent must enroll from its own native session: run me hook enroll --claude (or --codex, --pi, --opencode), or me herdr bind. If the native ID is unavailable, add --native-session ID. Hooks stay silent until enrollment; never use the a-stack Session ID."

// Only the complete command grammar emitted by released installers is ours.
// Shell wrappers, extra flags and other binaries are deliberately left alone.
var legacyHookPattern = func() *regexp.Regexp {
	q := `'(?:[^']|'\\'')*'`
	id := `[A-Za-z0-9_-]{43}`
	return regexp.MustCompile(`^(?:& )?(` + q + `) hook(?: --state-dir ` + q + `)? --credential-file (` + q + `) --workspace ` + id + ` --session ` + id + ` --agent (` + id + `)(?: --runtime-id ` + q + `)?(?: --no-stop-guard)?(?: --no-mail-nudge)? --worktree (` + q + `)$`)
}()

func legacyHookCommand(command string) bool {
	if strings.ContainsAny(command, "\r\n\x00") {
		return false
	}

	match := legacyHookPattern.FindStringSubmatch(command)
	if match == nil {
		return false
	}

	exe := strings.ReplaceAll(match[1][1:len(match[1])-1], `'\''`, `'`)
	current, _ := os.Executable()

	return filepath.IsAbs(filepath.FromSlash(exe)) && (filepath.Base(exe) == "a-stack" || filepath.Base(exe) == "a-stack.exe" || filepath.FromSlash(exe) == current)
}

// refreshedHookCommand returns command in its current form, or "" when refresh
// leaves it alone. Besides untagged released commands, it fixes tagged ones
// whose form changed, such as Codex commands tagged on Windows before they
// started with the call operator.
func refreshedHookCommand(command, harness, goos string) string {
	untagged := strings.TrimSuffix(command, " --harness "+harness)
	updated := harnessHookCommand(untagged, harness, goos)

	released := legacyHookCommand(command)
	staleTagged := untagged != command && legacyHookCommand(untagged) && updated != command
	if released || staleTagged {
		return updated
	}

	return ""
}

// refreshHookCommands brings the a-stack hook commands of harness in file to
// their current form, and marks each migrated released command as pending
// enrollment.
func refreshHookCommands(file, harness string) (bool, error) {
	return rewriteHookCommands(file, func(command string) (string, error) {
		updated := refreshedHookCommand(command, harness, runtime.GOOS)
		if updated != "" && legacyHookCommand(command) {
			id, _ := installedHookIdentity(command, harness)
			return updated, markHookPending(id)
		}

		return updated, nil
	})
}

// linkedHooksNeedRefresh reports whether file is a link, which refresh leaves
// alone, and still holds a hook command of harness that refresh would rewrite.
// A linked file it cannot read may hold such hooks too.
func linkedHooksNeedRefresh(file, harness string) bool {
	if linked, err := hasSymlink(file); err != nil || !linked {
		return false
	}

	commands, err := installedHookCommands(file)
	if err != nil {
		return true
	}

	for _, command := range commands {
		if refreshedHookCommand(command, harness, runtime.GOOS) != "" {
			return true
		}
	}

	return false
}
