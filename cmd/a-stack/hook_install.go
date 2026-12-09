package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mzmzeee/a-stack/contrib/opencode"
	"github.com/mzmzeee/a-stack/contrib/pi"
	"github.com/mzmzeee/a-stack/internal/stack"
)

// shims are the files, built into the binary, that run the hooks in a
// harness without command hooks, next to the hook list they read.
var shims = map[string]struct{ path, content, header, name string }{
	"pi":       {filepath.Join("extensions", "a-stack.ts"), pi.Extension, pi.Header, "Pi extension"},
	"opencode": {filepath.Join("plugins", "a-stack.js"), opencode.Plugin, opencode.Header, "OpenCode plugin"},
}

// writeShim writes a harness's shim next to its hook list. On uninstall,
// once the list has no hooks left, it removes the shim and the empty list.
// It returns the shim's path and whether it changed it. It never touches
// another file of that name.
func writeShim(harness, list string, remove bool) (string, bool, error) {
	shim := shims[harness]

	file := filepath.Join(filepath.Dir(list), shim.path)
	old, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) || err == nil && !strings.HasPrefix(string(old), shim.header) {
		if remove {
			return file, false, nil
		}

		return file, false, &stack.Error{Code: "storage_unavailable", Message: "cannot change " + file + ": it is not the a-stack " + shim.name + "; move it first"}
	}

	if !remove {
		if string(old) == shim.content {
			return file, false, nil
		}

		if err = writeAtomic(file, []byte(shim.content), 0o644); err != nil {
			return file, false, &stack.Error{Code: "storage_unavailable", Message: "cannot change " + file + ": " + err.Error()}
		}

		return file, true, nil
	}

	data, err := readHookSettings(list)
	if err != nil && !os.IsNotExist(err) {
		return file, false, settingsReadError(list, err) // an unreadable list may still hold hooks, so keep the shim
	}

	if err == nil {
		doc := map[string]json.RawMessage{}
		if json.Unmarshal(data, &doc) != nil || doc["hooks"] != nil {
			return file, false, nil // another folder's hooks still use it
		}

		if len(doc) == 0 {
			_ = os.Remove(list)
		}
	}

	return file, old != nil && os.Remove(file) == nil, nil
}

type hookInstall struct {
	identity                             hookIdentity
	name                                 string
	flags                                hookFlags
	project, remove, machine, enrollOnly bool
	stdout                               io.Writer
}

// run installs or removes the hook entries of one worktree in each settings
// file. Install replaces this worktree's earlier a-stack entries for this
// Agent; other hooks, other Agents' entries and other worktrees' entries stay.
// Uninstall with --agent, --name or a credential removes only the matching
// Agent's hooks of the worktree; without them it removes every a-stack hook
// of the worktree.
func (h *hookInstall) run(ctx context.Context) error {
	id := &h.identity
	if id.worktree == "" {
		dir, err := os.Getwd()
		if err != nil {
			return invalid("cannot read the current folder")
		}

		id.worktree = dir
	}

	if !filepath.IsAbs(id.worktree) {
		return invalid("--worktree must be absolute")
	}

	if canonical, err := stack.ResolvePath(id.worktree); err == nil {
		id.worktree = canonical
	}

	if home, err := os.UserHomeDir(); err == nil && !h.remove && holdsHome(id.worktree, home) {
		return invalid("hooks need the Agent's own folder, not your home folder or a folder above it: every agent started below it would act as this Agent; run hook install in the project folder or pass --worktree")
	}

	if h.enrollOnly {
		return h.runEnroll(ctx)
	}

	for _, harness := range h.flags.selected {
		if _, ok := shims[harness]; ok && !h.remove && !shimsSupported {
			return invalid("--" + harness + " needs /bin/sh, so it works only on Linux and macOS")
		}
	}

	// Install replaces only this Agent's hooks in the folder, so two Agents
	// can share it. Uninstall removes the hooks that match --agent and the
	// credential path it is given, matched locally so the service can be down;
	// with neither it removes every a-stack hook for the folder.
	command, match := "", hookIdentity{}
	switch {
	case !h.remove:
		var err error
		if command, err = h.command(ctx); err != nil {
			return err
		}

		match.agent = id.agent
	case h.name != "":
		if id.credential == "" {
			return invalid("--name needs --credential-file; or pass --agent ID")
		}

		if _, err := h.command(ctx); err != nil {
			return err
		}

		match.agent = id.agent
	default:
		if id.credential != "" && !filepath.IsAbs(id.credential) {
			return invalid("--credential-file with an absolute path required")
		}

		if id.agent != "" && !stack.ValidID(id.agent) {
			return invalid("invalid Agent ID")
		}

		match.agent, match.credential = id.agent, id.credential
	}

	if !h.remove {
		if err := h.enroll(ctx); err != nil {
			return err
		}
	}

	files, err := hookSettings(h.flags, h.project)
	if err != nil {
		return err
	}

	// Uninstall never writes a missing file, so it needs no lock, and leaves
	// no lock folder behind, when no settings file exists.
	locked := !h.remove
	for _, file := range files {
		if _, err := os.Lstat(file); err == nil {
			locked = true
		}
	}

	if locked {
		release, err := lockHookSettings()
		if err != nil {
			return err
		}
		defer release()
	}

	done := []string{}
	for _, harness := range harnesses {
		file, ok := files[harness]
		if !ok {
			continue
		}

		harnessCommand := command
		if command != "" {
			harnessCommand = harnessHookCommand(command, harness, runtime.GOOS)
		}

		changed, err := mergeHooks(file, harness, id.worktree, match, harnessCommand)
		if err != nil {
			return err
		}

		if changed {
			done = append(done, file)
		}

		if _, ok := shims[harness]; ok {
			if file, changed, err = writeShim(harness, file, h.remove); err != nil {
				return err
			}

			if changed {
				done = append(done, file)
			}
		}
	}

	return h.report(files, done)
}

// report prints what run changed and, after install, how to enroll.
func (h *hookInstall) report(files map[string]string, done []string) error {
	id := &h.identity
	key, text := "installed", "Installed the a-stack hooks for "+printable(id.worktree)+" in:\n"
	if h.remove {
		key, text = "removed", "Removed the a-stack hooks for "+printable(id.worktree)+" from:\n"
	}

	enrollmentCommand := agentCommand(*id) + " hook enroll"
	if len(files) == 1 {
		for harness := range files {
			enrollmentCommand += " --" + harness
		}
	}

	if h.machine {
		return json.NewEncoder(h.stdout).Encode(map[string]any{"data": map[string]any{"enrollment_command": enrollmentCommand, "worktree": id.worktree, "agent_id": id.agent, key: done, "enrollment_required": !h.remove && h.flags.nativeSession == ""}})
	}

	if len(done) == 0 {
		text = "No a-stack hooks for " + printable(id.worktree) + " were installed.\n"
	}

	for _, file := range done {
		text += "  " + file + "\n"
	}

	if !h.remove {
		if h.flags.nativeSession == "" {
			text += "Hooks stay silent until enrollment. From your own native session, run " + enrollmentCommand + "\nOr run your own herdr bind.\n"
		}

		if id.runtimeID == "" {
			text += "Without --runtime-id the hooks record no runtime state.\n"
		}

		if _, ok := files["codex"]; ok {
			text += "Codex runs new hooks only after you trust them: run /hooks in Codex.\n"
		}

		if _, ok := files["pi"]; ok {
			text += "Pi loads the extension when it starts; in a running Pi, run /reload.\n"
		}

		if _, ok := files["opencode"]; ok {
			text += "OpenCode loads the plugin when it starts; restart a running OpenCode.\n"
		}
	}

	_, err := io.WriteString(h.stdout, text)

	return err
}

// command checks the identity and builds the hook command. With --name it
// asks the service for the Agent ID.
func (h *hookInstall) command(ctx context.Context) (string, error) {
	id := &h.identity
	if id.credential == "" || !filepath.IsAbs(id.credential) {
		return "", invalid("--credential-file with an absolute path required")
	}

	credential, err := stack.ReadCredential(id.credential)
	if err != nil {
		return "", err
	}

	if credential.Kind != stack.AgentCapability {
		return "", invalid("the credential file is not an Agent credential")
	}

	// The service is asked only when the flags and the file leave a gap.
	var client *stack.Client
	connect := func() error {
		if client != nil {
			return nil
		}

		state := id.state
		if state == "" {
			var err error
			if state, err = stack.DefaultStateDir(); err != nil {
				return err
			}
		}

		c, err := stack.NewClient(state, id.credential, stack.AgentCapability)
		client = c

		return err
	}
	// A credential file from v0.1.5 on names its Workspace, Session and Agent;
	// for an older one the service names the Workspace and Session.
	ref := lifecycleFlags{workspace: id.ref.WorkspaceID, session: id.ref.SessionID}
	if (credential.WorkspaceID == "" || credential.SessionID == "") && (ref.workspace == "" || ref.session == "") {
		if err = connect(); err != nil {
			return "", err
		}

		if err = loadContext(ctx, client, ref, "hook install"); err != nil {
			return "", err
		}

		credential = client.Credential
	}

	if err = fillContext(credential, &ref, "hook install"); err != nil {
		return "", err
	}

	id.ref = stack.Context{WorkspaceID: ref.workspace, SessionID: ref.session}
	if id.agent == "" && h.name == "" {
		h.name = credential.AgentName
	}

	if !stack.ValidID(id.ref.WorkspaceID) || !stack.ValidID(id.ref.SessionID) {
		return "", invalid("--workspace and --session required; this credential file does not name them")
	}

	if id.agent == "" && h.name == "" && client != nil {
		// A file from before v0.1.5 does not name its Agent either; the
		// service knows whose credential it is.
		session, err := inspectSession(ctx, client, id.ref)
		if err != nil {
			return "", err
		}

		id.agent = session.YourAgentID
	}

	if (id.agent == "") == (h.name == "") {
		return "", invalid("choose --agent ID or --name NAME")
	}

	if h.name != "" {
		if err = connect(); err != nil {
			return "", err
		}

		agents, err := listPages[stack.Agent](ctx, client, "/v1/agent/list", id.ref)
		if err != nil {
			return "", err
		}

		for _, a := range agents {
			if a.Name == h.name {
				id.agent = a.ID
			}
		}

		if id.agent == "" {
			return "", &stack.Error{Code: "not_found", Message: "no Agent with this name in the Session"}
		}
	}

	if !stack.ValidID(id.agent) {
		return "", invalid("invalid Agent ID")
	}

	exe, err := os.Executable()
	if err != nil {
		return "", invalid("cannot find the a-stack binary")
	}

	parts := []string{quotePath(exe), "hook"}
	if id.state != "" {
		parts = append(parts, "--state-dir", quotePath(id.state))
	}

	parts = append(parts, "--credential-file", quotePath(id.credential), "--workspace", id.ref.WorkspaceID, "--session", id.ref.SessionID, "--agent", id.agent)
	if id.runtimeID != "" {
		parts = append(parts, "--runtime-id", shellQuote(id.runtimeID))
	}

	if h.flags.noStopGuard {
		parts = append(parts, "--no-stop-guard")
	}

	if h.flags.noMailNudge {
		parts = append(parts, "--no-mail-nudge")
	}

	parts = append(parts, "--worktree", quotePath(id.worktree))

	return strings.Join(parts, " "), nil
}

// isOurs reports whether a hook command is an a-stack hook for worktree and
// for the Agent and credential path that match names. An empty match matches
// every Agent's hooks in the worktree.
func isOurs(command, worktree string, match hookIdentity) bool {
	for _, harness := range harnesses {
		command = strings.TrimSuffix(command, " --harness "+harness)
	}

	if !strings.Contains(command, "' hook ") || !strings.HasSuffix(command, " --worktree "+quotePath(worktree)) {
		return false
	}

	if match.agent == "" && match.credential == "" {
		return true
	}

	installed, ok := installedHookIdentity(command, "")

	return ok && (match.agent == "" || installed.agent == match.agent) && (match.credential == "" || filepath.Clean(installed.credential) == filepath.Clean(match.credential))
}

// mergeHooks removes the hooks of worktree that match (see isOurs) from file.
// When command is set it adds them again. It keeps every other key and hook,
// and writes nothing when nothing changes.
func mergeHooks(file, harness, worktree string, match hookIdentity, command string) (bool, error) {
	if target, err := stack.ResolvePath(file); err == nil {
		file = target // a settings file kept in a dotfiles folder stays a link
	}

	fail := func(message string) error {
		return &stack.Error{Code: "storage_unavailable", Message: "cannot change " + file + ": " + message}
	}
	doc := map[string]json.RawMessage{}

	mode := os.FileMode(0o600)

	old, err := readHookSettings(file)
	var tooBig *stack.Error
	if errors.As(err, &tooBig) {
		return false, err
	} else if err == nil {
		if json.Unmarshal(old, &doc) != nil || doc == nil {
			return false, fail("it is not a JSON object; fix or move it first")
		}

		if info, err := os.Stat(file); err == nil {
			mode = info.Mode().Perm()
		}
	} else if !os.IsNotExist(err) {
		return false, fail(err.Error())
	} else if command == "" {
		return false, nil
	}

	hooks := map[string][]json.RawMessage{}
	if raw, ok := doc["hooks"]; ok && json.Unmarshal(raw, &hooks) != nil {
		return false, fail(`"hooks" is not an object of event lists`)
	}

	removed := false
	for event, groups := range hooks {
		kept := []json.RawMessage{}
		for _, group := range groups {
			left, err := withoutOurs(group, worktree, match)
			if err != nil {
				return false, fail(err.Error())
			}

			removed = removed || !bytes.Equal(left, group)
			if left != nil {
				kept = append(kept, left)
			}
		}

		hooks[event] = kept
		if len(kept) == 0 {
			delete(hooks, event)
		}
	}

	if command == "" && !removed {
		return false, nil // a file without our hooks stays byte for byte
	}

	if command != "" {
		for _, e := range hookEvents {
			if e.claude && harness != "claude" {
				continue // Codex, the Pi extension and the OpenCode plugin have no such event
			}

			group := map[string]any{"hooks": []map[string]any{{"type": "command", "command": command, "timeout": hookTimeoutSeconds}}}
			if e.matcher != "" {
				group["matcher"] = e.matcher
			}

			raw, _ := marshalSettings(group)
			hooks[e.event] = append(hooks[e.event], raw)
		}
	}

	delete(doc, "hooks")

	if len(hooks) > 0 {
		doc["hooks"], _ = marshalSettings(hooks)
	}

	data, err := encodeSettings(doc)
	if err != nil {
		return false, fail(err.Error())
	}

	if old != nil {
		var a, b bytes.Buffer
		if json.Compact(&a, old) == nil && json.Compact(&b, data) == nil && a.String() == b.String() {
			return false, nil
		}
	}

	if err = writeAtomic(file, data, mode); err != nil {
		return false, fail(err.Error())
	}

	return true, nil
}

// withoutOurs drops the worktree's a-stack hooks that match (see isOurs) from
// one matcher group. It returns nil when no hook is left in it.
func withoutOurs(raw json.RawMessage, worktree string, match hookIdentity) (json.RawMessage, error) {
	var group map[string]json.RawMessage

	var list []json.RawMessage
	if json.Unmarshal(raw, &group) != nil || json.Unmarshal(group["hooks"], &list) != nil {
		return raw, nil // not ours to judge
	}

	kept := []json.RawMessage{}
	for _, h := range list {
		var hook struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(h, &hook) == nil && isOurs(hook.Command, worktree, match) {
			continue
		}

		kept = append(kept, h)
	}

	if len(kept) == len(list) {
		return raw, nil
	}

	if len(kept) == 0 {
		return nil, nil
	}

	value, _ := marshalSettings(kept)

	return setJSONKey(raw, "hooks", value)
}
