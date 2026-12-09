package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mzmzeee/a-stack/contrib/opencode"
	"github.com/mzmzeee/a-stack/contrib/pi"
	"github.com/mzmzeee/a-stack/internal/stack"
)

// hookHome gives the test an empty home folder with no harness overrides.
func hookHome(t *testing.T) string {
	t.Helper()

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"PI_SESSION_ID", "PI_SESSION_FILE", "CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID", "OPENCODE_SESSION_ID"} {
		t.Setenv(name, "")
	}

	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("USERPROFILE", home)                           // the home folder on Windows
	t.Setenv("XDG_CACHE_HOME", "")                          // use the platform cache below the test home
	t.Setenv("LOCALAPPDATA", filepath.Join(home, ".cache")) // and on Windows there

	return home
}

type settingsFile struct {
	Hooks map[string][]struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Type    string `json:"type"`
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		} `json:"hooks"`
	} `json:"hooks"`
	Other json.RawMessage `json:"model"`
}

func readSettings(t *testing.T, file string) settingsFile {
	t.Helper()

	var s settingsFile
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &s) != nil {
		t.Fatalf("settings %s: %v %s", file, err, data)
	}

	return s
}

// commands lists the commands of one event in a settings file.
func commands(s settingsFile, event string) []string {
	out := []string{}
	for _, g := range s.Hooks[event] {
		for _, h := range g.Hooks {
			out = append(out, h.Command)
		}
	}

	return out
}

func TestHookInstallMergesAndUninstallRemovesOnlyItsOwn(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	claude := filepath.Join(home, ".claude", "settings.json")
	codex := filepath.Join(home, ".codex", "hooks.json")

	if os.MkdirAll(filepath.Dir(claude), 0o700) != nil {
		t.Fatal("fixture")
	}

	before := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}],"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh"}]}]}}`
	if os.WriteFile(claude, []byte(before), 0o644) != nil {
		t.Fatal("fixture")
	}

	t.Chdir(f.project)

	install := []string{"hook", "install", "--credential-file", f.workerFile, "--workspace", f.workspace, "--session", f.session, "--name", "02-worker", "--runtime-id", "it's-me"}
	out, errout, code := f.run("", install...)
	if code != 0 || !strings.Contains(out, "Installed the a-stack hooks for "+f.project+" in:\n  "+claude+"\n  "+codex+"\n") || !strings.Contains(out, "run /hooks in Codex") {
		t.Fatalf("install: %d %q %s", code, out, errout)
	}

	s := readSettings(t, claude)
	if string(s.Other) != `"opus"` || len(commands(s, "PreToolUse")) != 1 || commands(s, "Stop")[0] != "say done" {
		t.Fatalf("other settings lost: %+v", s)
	}

	ours := commands(s, "Stop")[1]
	exe, _ := os.Executable()

	want := quotePath(exe) + " hook --state-dir " + quotePath(f.state) + " --credential-file " + quotePath(f.workerFile) + " --workspace " + f.workspace + " --session " + f.session + " --agent " + f.worker + ` --runtime-id 'it'\''s-me' --worktree ` + quotePath(f.project) + " --harness claude"
	if ours != want {
		t.Fatalf("hook command\n got %s\nwant %s", ours, want)
	}

	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "PermissionRequest", "Notification", "SubagentStart", "SubagentStop"} {
		if c := commands(s, event); len(c) != 1 || c[0] != want {
			t.Fatalf("%s: %v", event, c)
		}
	}

	if g := s.Hooks["Notification"][0]; g.Matcher != "elicitation_dialog" || g.Hooks[0].Timeout != hookTimeoutSeconds || g.Hooks[0].Type != "command" {
		t.Fatalf("Notification group %+v", g)
	}

	c := readSettings(t, codex)
	if _, ok := c.Hooks["Notification"]; ok || len(c.Hooks) != 5 || commands(c, "SessionStart")[0] != harnessHookCommand(strings.TrimSuffix(want, " --harness claude"), "codex", runtime.GOOS) {
		t.Fatalf("Codex hooks: %+v", c.Hooks)
	}

	// The credential file names the Workspace, Session and Agent, so they can
	// be left out.
	if _, errout, code = f.run("", "hook", "install", "--credential-file", f.workerFile, "--runtime-id", "it's-me"); code != 0 {
		t.Fatalf("install from the credential context: %s", errout)
	}

	if c := commands(readSettings(t, claude), "Stop"); len(c) != 2 || c[1] != want {
		t.Fatalf("install from the credential context: %v", c)
	}

	if info, err := os.Stat(claude); err != nil || posixModes && info.Mode().Perm() != 0o644 {
		t.Fatal("install changed the file mode")
	}

	if info, err := os.Stat(codex); err != nil || posixModes && info.Mode().Perm() != 0o600 {
		t.Fatal("new hooks file is not private")
	}

	// Installing again replaces the entries; another worktree's stay.
	other := t.TempDir()
	if _, errout, code = f.run("", append(install, "--worktree", other, "--claude", "--no-stop-guard", "--no-mail-nudge")...); code != 0 {
		t.Fatalf("second worktree: %s", errout)
	}

	if out, _, _ = f.run("", install...); !strings.Contains(out, "Installed") {
		t.Fatalf("reinstall: %q", out)
	}

	if c := commands(readSettings(t, claude), "Stop"); len(c) != 3 || c[0] != "say done" || !strings.HasSuffix(c[1], " --no-stop-guard --no-mail-nudge --worktree "+quotePath(other)+" --harness claude") || c[2] != want {
		t.Fatalf("after reinstall: %v", c)
	}

	if out = runSkill(t, "hook", "uninstall"); !strings.Contains(out, "Removed the a-stack hooks for "+f.project+" from:\n  "+claude+"\n  "+codex+"\n") {
		t.Fatalf("uninstall: %q", out)
	}

	s = readSettings(t, claude)
	if c := commands(s, "Stop"); len(c) != 2 || c[0] != "say done" || len(s.Hooks) != 9 || len(commands(s, "PreToolUse")) != 1 {
		t.Fatalf("uninstall removed other hooks: %+v", s.Hooks)
	}

	if data, _ := os.ReadFile(codex); string(data) != "{}\n" {
		t.Fatalf("Codex file after uninstall: %s", data)
	}

	if out = runSkill(t, "hook", "uninstall", "--codex"); out != "No a-stack hooks for "+f.project+" were installed.\n" {
		t.Fatalf("second uninstall: %q", out)
	}

	// A linked settings file stays a link; a broken one is not overwritten.
	// Windows without Developer Mode cannot create symlinks, so skip that part.
	real := filepath.Join(home, "dotfiles.json")
	if os.Rename(claude, real) == nil && os.Symlink(real, claude) == nil {
		if _, errout, code = f.run("", append(install, "--claude")...); code != 0 {
			t.Fatalf("install through a link: %s", errout)
		}

		if target, err := os.Readlink(claude); err != nil || target != real || len(commands(readSettings(t, real), "Stop")) != 3 {
			t.Fatal("the link was replaced")
		}
	} else {
		_ = os.Rename(real, claude)
	}

	if os.WriteFile(codex, []byte("{not json"), 0o600) != nil {
		t.Fatal("fixture")
	}

	if _, errout, code = f.run("", append(install, "--codex")...); code != 1 || !strings.Contains(errout, "not a JSON object") {
		t.Fatalf("broken file: %d %s", code, errout)
	}

	if data, _ := os.ReadFile(codex); string(data) != "{not json" {
		t.Fatal("broken file was overwritten")
	}

	for _, bad := range [][]string{
		{"hook", "install", "--credential-file", "relative.json", "--workspace", f.workspace, "--session", f.session, "--agent", f.worker},
		{"hook", "install", "--credential-file", f.workerFile, "--workspace", f.workspace, "--session", f.workspace, "--claude"},
		{"hook", "install", "--credential-file", filepath.Join(f.state, "operator.json"), "--workspace", f.workspace, "--session", f.session, "--agent", f.worker},
		{"hook", "install", "--credential-file", f.workerFile, "--workspace", f.workspace, "--session", f.session, "--name", "nobody"},
	} {
		if _, errout, code := f.run("", bad...); code == 0 || !json.Valid([]byte(errout)) {
			t.Fatalf("%v: %d %s", bad, code, errout)
		}
	}
}

// TestHookInstallKeepsTwoAgentsHooksInOneFolder covers two Agents sharing a
// folder: each install keeps the other Agent's hooks, reinstalling replaces
// only its own, and uninstall removes both.
func TestHookInstallKeepsTwoAgentsHooksInOneFolder(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)
	claude := filepath.Join(home, ".claude", "settings.json")

	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "hook-two-agents-peer")...).ResourceID

	install := func(credential string) {
		t.Helper()

		if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", credential); code != 0 {
			t.Fatalf("install %s: %s", filepath.Base(credential), errout)
		}
	}

	hasAgent := func(stops []string, agent string) bool {
		for _, command := range stops {
			if strings.Contains(command, " --agent "+agent+" ") {
				return true
			}
		}

		return false
	}

	install(f.workerFile)
	install(peerFile)

	stops := commands(readSettings(t, claude), "Stop")
	if len(stops) != 2 || !hasAgent(stops, f.worker) || !hasAgent(stops, peer) {
		t.Fatalf("two Agents in one folder: %v", stops)
	}

	install(f.workerFile)

	if stops = commands(readSettings(t, claude), "Stop"); len(stops) != 2 || !hasAgent(stops, f.worker) || !hasAgent(stops, peer) {
		t.Fatalf("reinstall replaced the other Agent: %v", stops)
	}

	// Uninstall with one Agent's credential keeps the other Agent's hooks, and
	// matches locally: a state folder with no service is enough.
	runSkill(t, "hook", "uninstall", "--claude", "--credential-file", f.workerFile, "--state-dir", t.TempDir())

	if stops = commands(readSettings(t, claude), "Stop"); len(stops) != 1 || !hasAgent(stops, peer) {
		t.Fatalf("one Agent's uninstall removed the other: %v", stops)
	}

	if _, errout, code := f.run("", "hook", "uninstall", "--claude", "--credential-file", peerFile); code != 0 {
		t.Fatalf("uninstall the other Agent: %s", errout)
	}

	if s := readSettings(t, claude); len(s.Hooks) != 0 {
		t.Fatalf("per-Agent uninstall left hooks: %+v", s.Hooks)
	}

	// --agent alone removes only that Agent's hooks; --name needs a credential.
	install(f.workerFile)
	install(peerFile)

	if _, errout, code := f.run("", "hook", "uninstall", "--claude", "--name", "03-peer"); code != 2 || !strings.Contains(errout, "--name needs --credential-file") {
		t.Fatalf("--name without a credential: %d %s", code, errout)
	}

	runSkill(t, "hook", "uninstall", "--claude", "--agent", peer)

	if stops = commands(readSettings(t, claude), "Stop"); len(stops) != 1 || !hasAgent(stops, f.worker) {
		t.Fatalf("--agent uninstall removed the other Agent: %v", stops)
	}

	// Without a credential or Agent, uninstall stays folder-wide.
	install(peerFile)

	if out := runSkill(t, "hook", "uninstall", "--claude"); !strings.Contains(out, "Removed the a-stack hooks for "+f.project) {
		t.Fatalf("folder-wide uninstall: %q", out)
	}

	if s := readSettings(t, claude); len(s.Hooks) != 0 {
		t.Fatalf("folder-wide uninstall left hooks: %+v", s.Hooks)
	}
}

// Concurrent installs of two Agents in one folder keep both Agents' hooks.
func TestHookInstallConcurrentAgentsKeepBothHooks(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)
	claude := filepath.Join(home, ".claude", "settings.json")

	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "hook-concurrent-peer")...).ResourceID

	for range 5 {
		var wg sync.WaitGroup
		for _, credential := range []string{f.workerFile, peerFile} {
			wg.Go(func() {
				if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", credential); code != 0 {
					t.Error("concurrent install:", errout)
				}
			})
		}

		wg.Wait()

		stops := strings.Join(commands(readSettings(t, claude), "Stop"), "\n")
		if !strings.Contains(stops, " --agent "+f.worker+" ") || !strings.Contains(stops, " --agent "+peer+" ") {
			t.Fatalf("a concurrent install lost an Agent's hooks: %s", stops)
		}

		runSkill(t, "hook", "uninstall", "--claude")
	}
}

// --pi writes the hook list and the extension into Pi's agent folder, and
// nothing else. Uninstall removes both once no folder has hooks left.
// withShims sets whether this system runs the Pi extension and the
// OpenCode plugin, for one test.
func withShims(t *testing.T, on bool) {
	old := shimsSupported
	shimsSupported = on
	t.Cleanup(func() { shimsSupported = old })
}

func TestHookInstallPiWritesTheExtension(t *testing.T) {
	withShims(t, true)
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)
	agentDir := filepath.Join(home, ".pi", "agent")
	list, extension := filepath.Join(agentDir, "a-stack-hooks.json"), filepath.Join(agentDir, "extensions", "a-stack.ts")

	install := []string{"hook", "install", "--pi", "--credential-file", f.workerFile}
	out, errout, code := f.run("", install...)
	if code != 0 || !strings.HasPrefix(out, "Installed the a-stack hooks for "+f.project+" in:\n  "+list+"\n  "+extension+"\n") || !strings.Contains(out, "hook enroll --pi\n") || !strings.Contains(out, "Hooks stay silent until enrollment") || !strings.HasSuffix(out, "Pi loads the extension when it starts; in a running Pi, run /reload.\n") {
		t.Fatalf("install --pi: %d %q %s", code, out, errout)
	}

	s := readSettings(t, list)
	exe, _ := os.Executable()

	want := quotePath(exe) + " hook --state-dir " + quotePath(f.state) + " --credential-file " + quotePath(f.workerFile) + " --workspace " + f.workspace + " --session " + f.session + " --agent " + f.worker + " --worktree " + quotePath(f.project) + " --harness pi"
	if _, ok := s.Hooks["Notification"]; ok || len(s.Hooks) != 5 || commands(s, "Stop")[0] != want || commands(s, "PermissionRequest")[0] != want {
		t.Fatalf("Pi hook list: %+v", s.Hooks)
	}

	if data, err := os.ReadFile(extension); err != nil || string(data) != pi.Extension || !strings.HasPrefix(string(data), pi.Header) {
		t.Fatalf("extension: %v", err)
	}

	for _, other := range []string{".claude", ".codex"} {
		if _, err := os.Stat(filepath.Join(home, other)); !os.IsNotExist(err) {
			t.Fatalf("--pi wrote %s", other)
		}
	}

	// A second folder shares the extension; uninstalling one keeps it.
	other := t.TempDir()
	if _, errout, code = f.run("", append(install, "--worktree", other)...); code != 0 {
		t.Fatalf("second folder: %s", errout)
	}

	if out = runSkill(t, "hook", "uninstall", "--pi"); out != "Removed the a-stack hooks for "+f.project+" from:\n  "+list+"\n" {
		t.Fatalf("uninstall of one folder: %q", out)
	}

	if _, err := os.Stat(extension); err != nil || len(readSettings(t, list).Hooks) != 5 {
		t.Fatal("the other folder lost its Pi hooks")
	}

	if out = runSkill(t, "hook", "uninstall", "--pi", "--worktree", other); out != "Removed the a-stack hooks for "+other+" from:\n  "+list+"\n  "+extension+"\n" {
		t.Fatalf("uninstall of the last folder: %q", out)
	}

	if entries, err := os.ReadDir(agentDir); err != nil || len(entries) != 1 || entries[0].Name() != "extensions" {
		t.Fatalf("left in the agent folder: %v %v", entries, err)
	}

	// PI_CODING_AGENT_DIR moves both files; another a-stack.ts stays.
	custom := filepath.Join(home, "pi-agent")
	t.Setenv("PI_CODING_AGENT_DIR", custom)

	if os.MkdirAll(filepath.Join(custom, "extensions"), 0o700) != nil || os.WriteFile(filepath.Join(custom, "extensions", "a-stack.ts"), []byte("// mine\n"), 0o600) != nil {
		t.Fatal("fixture")
	}

	if _, errout, code = f.run("", install...); code != 1 || !strings.Contains(errout, "not the a-stack Pi extension") {
		t.Fatalf("a foreign a-stack.ts: %d %s", code, errout)
	}

	t.Setenv("PI_CODING_AGENT_DIR", "relative")

	if _, errout, code = f.run("", install...); code != 2 || !strings.Contains(errout, "PI_CODING_AGENT_DIR must be absolute") {
		t.Fatalf("relative agent folder: %d %s", code, errout)
	}

	if _, errout, code = f.run("", append(install, "--project")...); code != 2 || !strings.Contains(errout, "--pi has no --project") {
		t.Fatalf("--project --pi: %d %s", code, errout)
	}
}

// --opencode writes the hook list and the plugin into OpenCode's config
// folder, below XDG_CONFIG_HOME or OPENCODE_CONFIG_DIR, and nothing else.
func TestHookInstallOpenCodeWritesThePlugin(t *testing.T) {
	withShims(t, true)
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)
	config := filepath.Join(home, ".config", "opencode")
	list, plugin := filepath.Join(config, "a-stack-hooks.json"), filepath.Join(config, "plugins", "a-stack.js")

	install := []string{"hook", "install", "--opencode", "--credential-file", f.workerFile, "--runtime-id", "oc-1"}
	out, errout, code := f.run("", install...)
	if code != 0 || !strings.HasPrefix(out, "Installed the a-stack hooks for "+f.project+" in:\n  "+list+"\n  "+plugin+"\n") || !strings.Contains(out, "hook enroll --opencode\n") || !strings.Contains(out, "Hooks stay silent until enrollment") || !strings.HasSuffix(out, "OpenCode loads the plugin when it starts; restart a running OpenCode.\n") {
		t.Fatalf("install --opencode: %d %q %s", code, out, errout)
	}

	s := readSettings(t, list)
	if _, ok := s.Hooks["Notification"]; ok || len(s.Hooks) != 5 || !strings.HasSuffix(commands(s, "Stop")[0], " --runtime-id 'oc-1' --worktree "+quotePath(f.project)+" --harness opencode") {
		t.Fatalf("OpenCode hook list: %+v", s.Hooks)
	}

	if data, err := os.ReadFile(plugin); err != nil || string(data) != opencode.Plugin || !strings.HasPrefix(string(data), opencode.Header) {
		t.Fatalf("plugin: %v", err)
	}

	for _, other := range []string{".claude", ".codex", ".pi"} {
		if _, err := os.Stat(filepath.Join(home, other)); !os.IsNotExist(err) {
			t.Fatalf("--opencode wrote %s", other)
		}
	}

	if out = runSkill(t, "hook", "uninstall", "--opencode"); out != "Removed the a-stack hooks for "+f.project+" from:\n  "+list+"\n  "+plugin+"\n" {
		t.Fatalf("uninstall: %q", out)
	}

	if entries, err := os.ReadDir(config); err != nil || len(entries) != 1 || entries[0].Name() != "plugins" {
		t.Fatalf("left in the config folder: %v %v", entries, err)
	}

	// XDG_CONFIG_HOME moves both files, OPENCODE_CONFIG_DIR wins over it.
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))

	if _, errout, code = f.run("", install...); code != 0 {
		t.Fatalf("XDG_CONFIG_HOME: %s", errout)
	}

	if _, err := os.Stat(filepath.Join(home, "xdg", "opencode", "plugins", "a-stack.js")); err != nil {
		t.Fatal("XDG_CONFIG_HOME: no plugin")
	}

	custom := filepath.Join(home, "oc")
	t.Setenv("OPENCODE_CONFIG_DIR", custom)

	if os.MkdirAll(filepath.Join(custom, "plugins"), 0o700) != nil || os.WriteFile(filepath.Join(custom, "plugins", "a-stack.js"), []byte("// mine\n"), 0o600) != nil {
		t.Fatal("fixture")
	}

	if _, errout, code = f.run("", install...); code != 1 || !strings.Contains(errout, "not the a-stack OpenCode plugin") {
		t.Fatalf("a foreign a-stack.js: %d %s", code, errout)
	}

	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "relative")

	if _, errout, code = f.run("", install...); code != 2 || !strings.Contains(errout, "XDG_CONFIG_HOME must be absolute") {
		t.Fatalf("relative XDG_CONFIG_HOME: %d %s", code, errout)
	}

	if _, errout, code = f.run("", append(install, "--project")...); code != 2 || !strings.Contains(errout, "--opencode has no --project") {
		t.Fatalf("--project --opencode: %d %s", code, errout)
	}
}

// The Pi extension and the OpenCode plugin run hooks with /bin/sh, so on
// Windows install refuses them and changes nothing; uninstall still works.
func TestHookInstallRefusesPiAndOpenCodeOnWindows(t *testing.T) {
	withShims(t, false)
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)

	for _, flag := range []string{"--pi", "--opencode"} {
		_, errout, code := f.run("", "hook", "install", flag, "--credential-file", f.workerFile)
		if code != 2 || !strings.Contains(errout, flag+" needs /bin/sh, so it works only on Linux and macOS") {
			t.Fatalf("install %s: %d %s", flag, code, errout)
		}

		if out := runSkill(t, "hook", "uninstall", flag); out != "No a-stack hooks for "+f.project+" were installed.\n" {
			t.Fatalf("uninstall %s: %q", flag, out)
		}
	}

	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("install wrote %v %v", entries, err)
	}

	if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", f.workerFile); code != 0 {
		t.Fatalf("install --claude: %d %s", code, errout)
	}
}

func enrollTestHook(t *testing.T, id hookIdentity, session, subagent string) {
	t.Helper()

	client, err := stack.NewClient(id.state, id.credential, stack.AgentCapability)
	if err != nil {
		t.Fatal(err)
	}

	agents, err := listPages[stack.Agent](context.Background(), client, "/v1/agent/list", id.ref)
	if err != nil {
		t.Fatal(err)
	}

	for _, a := range agents {
		if a.ID == id.agent {
			if err = enrollHook(id, id.harness, session, subagent, a.Revision); err != nil {
				t.Fatal(err)
			}

			return
		}
	}

	t.Fatal("Agent not found")
}

func hookEvent(t *testing.T, id hookIdentity, event string, extra string) string {
	t.Helper()
	var out bytes.Buffer
	input := `{"session_id":"abc","cwd":` + jsonString(id.worktree) + `,"hook_event_name":"` + event + `"` + extra + `}`
	runHook(id, strings.NewReader(input), &out)
	return out.String()
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// hookContextText returns the context a hook printed for event, as JSON.
func hookContextText(t *testing.T, out, event string) string {
	t.Helper()

	var o struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string } `json:"hookSpecificOutput"`
	}
	if json.Unmarshal([]byte(out), &o) != nil || o.HookSpecificOutput.HookEventName != event || !strings.HasSuffix(out, "}\n") {
		t.Fatalf("%s output is not JSON context: %q", event, out)
	}

	return o.HookSpecificOutput.AdditionalContext
}

func runtimeState(t *testing.T, f *team) string {
	t.Helper()

	out, _, _ := f.run("", f.scoped("agent", "list", "--json")...)
	var envelope struct {
		Data stack.Page[stack.Agent] `json:"data"`
	}
	if json.Unmarshal([]byte(out), &envelope) != nil {
		t.Fatalf("agent list %s", out)
	}

	for _, a := range envelope.Data.Items {
		if a.ID == f.worker {
			return a.RuntimeState
		}
	}

	return ""
}

func TestHookRecordsRuntimeStateAndPrintsTheReminder(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	f.receipt(f.workerFile, f.scoped("agent", "attach", "--agent", f.worker, "--runtime-id", "worker-runtime", "--expected-revision", "1", "--operation-id", "hook-attach")...)
	rev := f.taskChange(f.workerFile, "hook-working", 2, "status", "--progress", "working")
	f.taskChange(f.workerFile, "hook-ask", rev, "attention", "set", "--question", "Which?")
	done := f.receipt(f.orchFile, f.scoped("task", "create", "--title", "Old work", "--operation-id", "hook-old")...)
	f.receipt(f.orchFile, f.scoped("task", "assign", "--task", done.ResourceID, "--agent", f.worker, "--expected-revision", "1", "--operation-id", "hook-old-assign")...)
	f.receipt(f.workerFile, f.scoped("task", "status", "--task", done.ResourceID, "--progress", "finished", "--summary", "Done", "--expected-revision", "2", "--operation-id", "hook-old-finish")...)
	f.receipt(f.orchFile, f.scoped("task", "create", "--title", "Not mine", "--operation-id", "hook-not-mine")...)
	id := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, runtimeID: "worker-runtime", worktree: f.project, ref: stack.Context{WorkspaceID: f.workspace, SessionID: f.session}}
	enrollTestHook(t, id, "abc", "")

	text := hookContextText(t, hookEvent(t, id, "SessionStart", `,"source":"compact"`), "SessionStart")
	for _, want := range []string{"a-stack: you are the Agent 02-worker in the a-stack Session \"Build\"", "--credential-file " + quotePath(f.workerFile) + " --workspace " + f.workspace, "Your open Tasks:\n- Build the parser (Task " + f.task + "): working, waits for the Operator's answer\n", "Load the a-stack skill before running commands", "do it without a-stack", "Run mail check now"} {
		if !strings.Contains(text, want) {
			t.Fatalf("reminder misses %q:\n%s", want, text)
		}
	}

	if strings.Contains(text, "Old work") || strings.Contains(text, "Not mine") {
		t.Fatalf("reminder lists other Tasks:\n%s", text)
	}

	for _, step := range []struct{ event, extra, want string }{
		{"UserPromptSubmit", `,"prompt":"go"`, "working"},
		{"PermissionRequest", `,"tool_name":"Bash"`, "blocked"},
		{"PostToolUse", `,"tool_response":{"stdout":"` + strings.Repeat("x", 1<<20) + `"}`, "working"},
		{"Notification", `,"notification_type":"idle_prompt"`, "working"},
		{"Notification", `,"notification_type":"elicitation_dialog"`, "blocked"},
		{"Stop", `,"stop_hook_active":false`, "idle"},
		{"Stop", "", "idle"},
	} {
		if out := hookEvent(t, id, step.event, step.extra); out != "" {
			t.Fatalf("%s printed %q", step.event, out)
		}

		if got := runtimeState(t, f); got != step.want {
			t.Fatalf("after %s: %s, want %s", step.event, got, step.want)
		}
	}

	// Another folder, another runtime or no runtime ID changes nothing.
	elsewhere := id
	elsewhere.worktree = t.TempDir()
	runHook(elsewhere, strings.NewReader(`{"cwd":"`+f.project+`","hook_event_name":"UserPromptSubmit"}`), &bytes.Buffer{})
	stranger := id
	stranger.runtimeID = "someone-else"
	hookEvent(t, stranger, "UserPromptSubmit", "")
	unbound := id
	unbound.runtimeID = ""
	hookEvent(t, unbound, "UserPromptSubmit", "")

	if got := runtimeState(t, f); got != "idle" {
		t.Fatalf("a foreign hook changed the state to %s", got)
	}

	var out bytes.Buffer
	runHook(id, strings.NewReader("not json"), &out)

	if out.Len() != 0 {
		t.Fatal("bad input printed")
	}
}

// A Claude Code subagent's hook input names the parent's session and the
// subagent's own folder, with agent_id. The subagent events reach the Agent
// whose hooks are installed for exactly that folder, such as a worktree made
// for the subagent, and never the Agent of a folder above it, or of the
// parent's own folder.
func TestHookSubagentEventsReachOnlyTheirOwnAgent(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	ref := stack.Context{WorkspaceID: f.workspace, SessionID: f.session}

	worktree := filepath.Join(f.project, ".claude", "worktrees", "agent-a1")
	if os.MkdirAll(worktree, 0o700) != nil {
		t.Fatal("fixture")
	}

	orch := hookIdentity{harness: "claude", state: f.state, credential: f.orchFile, agent: f.orch, worktree: f.project, ref: ref, noMailNudge: true}
	worker := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: worktree, ref: ref, noMailNudge: true}
	event := func(id hookIdentity, session, agentID, cwd, event, extra string) string {
		t.Helper()
		var out bytes.Buffer

		input := `{"session_id":"` + session + `","cwd":` + jsonString(cwd) + `,"hook_event_name":"` + event + `"`
		if agentID != "" {
			input += `,"agent_id":"` + agentID + `","agent_type":"general-purpose"`
		}

		runHook(id, strings.NewReader(input+extra+`}`), &out)
		return out.String()
	}
	enrollTestHook(t, orch, "parent", "")
	enrollTestHook(t, worker, "parent", "a1")
	// The parent session runs in the project folder: the Orchestrator's hooks.
	if text := hookContextText(t, event(orch, "parent", "", f.project, "SessionStart", ""), "SessionStart"); !strings.Contains(text, "you are the Agent 01-orchestrator") {
		t.Fatalf("parent reminder: %s", text)
	}

	// A subagent in its own worktree gets the worker's reminder only.
	if out := event(orch, "parent", "a1", worktree, "SubagentStart", ""); out != "" {
		t.Fatalf("the Orchestrator's hooks answered a subagent below its folder: %q", out)
	}

	if text := hookContextText(t, event(worker, "parent", "a1", worktree, "SubagentStart", ""), "SubagentStart"); !strings.Contains(text, "you are the Agent 02-worker") {
		t.Fatalf("subagent reminder: %s", text)
	}

	// SubagentStop runs the worker's Stop guard, once per stop_hook_active.
	f.taskChange(f.workerFile, "sub-working", 2, "status", "--progress", "working")

	if out := event(worker, "parent", "a1", worktree, "SubagentStop", `,"stop_hook_active":false`); !strings.Contains(out, `"decision":"block"`) || !strings.Contains(out, f.task) {
		t.Fatalf("SubagentStop passed: %q", out)
	}

	if out := event(worker, "parent", "a1", worktree, "SubagentStop", `,"stop_hook_active":true`); out != "" {
		t.Fatalf("blocked twice: %q", out)
	}

	// The parent's own Stop is not the worker's: outside its folder.
	if out := event(worker, "parent", "", f.project, "Stop", ""); out != "" {
		t.Fatalf("the parent's stop reached the worker: %q", out)
	}

	// A subagent in the parent's folder is not the parent's Agent.
	if out := event(orch, "parent", "a2", f.project, "SubagentStart", ""); out != "" {
		t.Fatalf("a subagent in the parent's folder got the parent's reminder: %q", out)
	}

	// Nor is one whose session never ran there itself, below the folder.
	if out := event(orch, "other", "a3", filepath.Join(f.project, ".claude"), "SubagentStart", ""); out != "" {
		t.Fatalf("a subagent below the folder got the reminder: %q", out)
	}
}

// A main session that starts in a folder above a worker's, such as the
// Orchestrator's, and then cds into the worker's folder is not the worker.
// Claude Code 2.1.310 reports the main session's folder after a cd. The
// worker's hooks never act for it, and the worker's subagent of that session
// keeps its hooks.
func TestHookParentSessionInAWorkersFolderIsNotTheWorker(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	ref := stack.Context{WorkspaceID: f.workspace, SessionID: f.session}

	worktree := filepath.Join(f.project, ".claude", "worktrees", "agent-a1")
	if os.MkdirAll(worktree, 0o700) != nil {
		t.Fatal("fixture")
	}

	worker := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: worktree, ref: ref, noMailNudge: true}
	event := func(session, agentID, cwd, event, extra string) string {
		t.Helper()
		var out bytes.Buffer

		input := `{"session_id":"` + session + `","cwd":` + jsonString(cwd) + `,"hook_event_name":"` + event + `"`
		if agentID != "" {
			input += `,"agent_id":"` + agentID + `","agent_type":"general-purpose"`
		}

		runHook(worker, strings.NewReader(input+extra+`}`), &out)
		return out.String()
	}
	f.taskChange(f.workerFile, "parent-working", 2, "status", "--progress", "working")
	// Every Claude Code session runs the worker's hooks. The parent starts in
	// the project folder, compacts there, then cds into the worker's folder.
	if out := event("parent", "", f.project, "SessionStart", `,"source":"startup"`); out != "" {
		t.Fatalf("the parent's start reached the worker: %q", out)
	}

	event("parent", "", f.project, "SessionStart", `,"source":"compact"`)

	for _, step := range []struct{ event, extra string }{
		{"PostToolUse", `,"tool_name":"Bash"`},
		{"UserPromptSubmit", `,"prompt":"go"`},
		{"Stop", `,"stop_hook_active":false`},
		{"SessionStart", `,"source":"compact"`},
	} {
		if out := event("parent", "", worktree, step.event, step.extra); out != "" {
			t.Fatalf("the parent's %s in the worker's folder reached the worker: %q", step.event, out)
		}
	}

	enrollTestHook(t, worker, "parent", "a1")
	// The explicitly enrolled subagent keeps the worker's hooks.
	if text := hookContextText(t, event("parent", "a1", worktree, "SubagentStart", ""), "SubagentStart"); !strings.Contains(text, "you are the Agent 02-worker") {
		t.Fatalf("subagent reminder: %s", text)
	}

	if out := event("parent", "a1", worktree, "SubagentStop", `,"stop_hook_active":false`); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("the subagent's stop passed: %q", out)
	}

	enrollTestHook(t, worker, "own", "")
	// The worker's own session, explicitly enrolled, keeps its hooks; a
	// subagent of it in the same folder is not the worker.
	if text := hookContextText(t, event("own", "", worktree, "SessionStart", `,"source":"startup"`), "SessionStart"); !strings.Contains(text, "you are the Agent 02-worker") {
		t.Fatalf("own reminder: %s", text)
	}

	if out := event("own", "", worktree, "Stop", ""); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("the worker's own stop passed: %q", out)
	}

	if out := event("own", "b1", worktree, "SubagentStart", ""); out != "" {
		t.Fatalf("a subagent in the worker's own folder got the reminder: %q", out)
	}
}

func TestHookExitsZeroQuicklyWithoutService(t *testing.T) {
	dir := t.TempDir()
	credential := filepath.Join(dir, "none.json")
	command := child(t, "hook", "--state-dir", filepath.Join(dir, "state"), "--credential-file", credential, "--workspace", "x", "--session", "y", "--agent", "z", "--runtime-id", "r", "--no-such-flag")
	command.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","cwd":"/"}`)
	var stdout, stderr bytes.Buffer

	command.Stdout, command.Stderr = &stdout, &stderr
	start := time.Now()
	if err := command.Run(); err != nil || stdout.Len() != 0 || stderr.Len() != 0 || time.Since(start) > 5*time.Second {
		t.Fatalf("bad flags: %v %q %q", err, stdout.String(), stderr.String())
	}

	for _, event := range []string{"SessionStart", "Stop"} {
		command = child(t, "hook", "--state-dir", filepath.Join(dir, "state"), "--credential-file", credential, "--workspace", "x", "--session", "y", "--agent", "z", "--runtime-id", "r")

		command.Stdin = strings.NewReader(`{"hook_event_name":"` + event + `","cwd":"/"}`)
		command.Stdout, command.Stderr = &stdout, &stderr
		if err := command.Run(); err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
			t.Fatalf("%s without service: %v %q %q", event, err, stdout.String(), stderr.String())
		}
	}
}

func TestHookStopGuardBlocksOnceUntilTheTaskHasAReport(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	f.receipt(f.workerFile, f.scoped("agent", "attach", "--agent", f.worker, "--runtime-id", "worker-runtime", "--expected-revision", "1", "--operation-id", "guard-attach")...)
	id := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, runtimeID: "worker-runtime", worktree: f.project, ref: stack.Context{WorkspaceID: f.workspace, SessionID: f.session}, noMailNudge: true}
	enrollTestHook(t, id, "abc", "")

	stop := func(active bool) string {
		return hookEvent(t, id, "Stop", `,"stop_hook_active":`+strconv.FormatBool(active))
	}
	if out := stop(false); out != "" || runtimeState(t, f) != "idle" {
		t.Fatalf("a waiting Task blocked the stop: %q", out)
	}

	rev := f.taskChange(f.workerFile, "guard-working", 2, "status", "--progress", "working")
	hookEvent(t, id, "PostToolUse", "")
	var block struct{ Decision, Reason string }
	out := stop(false)
	r := strconv.FormatInt(rev, 10)

	if json.Unmarshal([]byte(out), &block) != nil || block.Decision != "block" || !strings.Contains(block.Reason, `"Build the parser" (Task `+f.task+`)`) || strings.Contains(block.Reason, "Other Agents") {
		t.Fatalf("no block: %q", out)
	}

	for _, want := range []string{
		agentCommand(id) + " task report --task " + f.task + " --report '",
		"' --expected-revision " + r + " --operation-id guard-" + f.task[:10] + "-" + r + "-report\n",
		" task status --task " + f.task + " --progress finished --summary '",
		" task status --task " + f.task + " --progress waiting --reason '",
	} {
		if !strings.Contains(block.Reason, want) {
			t.Fatalf("the reason misses %q:\n%s", want, block.Reason)
		}
	}

	if got := runtimeState(t, f); got != "working" {
		t.Fatalf("a blocked stop recorded %s", got)
	}

	if out = stop(true); out != "" || runtimeState(t, f) != "idle" {
		t.Fatalf("blocked twice in a row: %q", out)
	}

	off := id
	off.noStopGuard = true
	if out = hookEvent(t, off, "Stop", ""); out != "" {
		t.Fatalf("--no-stop-guard blocked: %q", out)
	}

	// A report lets the agent stop, also after a later edit; a new status
	// change needs a new report.
	rev = f.taskChange(f.workerFile, "guard-report", rev, "report", "--report", "Parser half done")

	if out = stop(false); out != "" {
		t.Fatalf("blocked after the report: %q", out)
	}

	rev = f.taskChange(f.orchFile, "guard-edit", rev, "edit", "--title", "Build the parser")

	if out = stop(false); out != "" {
		t.Fatalf("blocked after an edit: %q", out)
	}

	rev = f.taskChange(f.workerFile, "guard-wait", rev, "status", "--progress", "waiting", "--reason", "Needs the lexer")

	if out = stop(false); out != "" {
		t.Fatalf("a waiting Task blocked: %q", out)
	}

	rev = f.taskChange(f.workerFile, "guard-again", rev, "status", "--progress", "working")

	if out = stop(false); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("an old report let the agent stop: %q", out)
	}

	// A harness that does not send stop_hook_active: the hook's marker file
	// lets the next stop pass, and the stop after that blocks again.
	if out = hookEvent(t, id, "Stop", ""); out != "" {
		t.Fatalf("blocked twice in a row without stop_hook_active: %q", out)
	}

	if out = hookEvent(t, id, "Stop", ""); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("a later stop passed: %q", out)
	}

	stop(true)
	f.taskChange(f.workerFile, "guard-ask", rev, "attention", "set", "--question", "Which grammar?")

	if out = stop(false); out != "" {
		t.Fatalf("a Task that waits for the Operator blocked: %q", out)
	}
}

// The guard blocks only the Agent that set the Task working: not a helper on
// the same Task, and not an Orchestrator that watches it. It never blocks in
// a closed Session.
func TestHookStopGuardBlocksOnlyTheAgentThatSetTheTaskWorking(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "owner-peer")...).ResourceID
	rev := f.taskChange(f.orchFile, "owner-assign-peer", 2, "assign", "--agent", peer)
	rev = f.taskChange(f.orchFile, "owner-assign-orch", rev, "assign", "--agent", f.orch)
	rev = f.taskChange(f.workerFile, "owner-working", rev, "status", "--progress", "working")
	ref := stack.Context{WorkspaceID: f.workspace, SessionID: f.session}
	worker := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: f.project, ref: ref, noMailNudge: true}
	helper := hookIdentity{harness: "claude", state: f.state, credential: peerFile, agent: peer, worktree: f.project, ref: ref, noMailNudge: true}
	orch := hookIdentity{harness: "claude", state: f.state, credential: f.orchFile, agent: f.orch, worktree: f.project, ref: ref, noMailNudge: true}

	stop := func(id hookIdentity, session string) string {
		enrollTestHook(t, id, session, "")
		return hookEvent(t, id, "Stop", `,"session_id":"`+session+`","stop_hook_active":false`)
	}
	if out := stop(helper, "s1"); out != "" {
		t.Fatalf("a helper's stop blocked: %q", out)
	}

	if out := stop(orch, "s1"); out != "" {
		t.Fatalf("the Orchestrator's stop blocked: %q", out)
	}

	if out := stop(worker, "s1"); !strings.Contains(out, "Other Agents share this Task") || !strings.Contains(out, "mail send --task "+f.task) {
		t.Fatalf("the Agent that set the Task working: %q", out)
	}

	// The last action is no longer the status change: the history decides.
	rev = f.taskChange(f.orchFile, "owner-edit", rev, "edit", "--title", "Build the parser")

	if out := stop(worker, "s2"); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("after an edit: %q", out)
	}

	if out := stop(helper, "s2"); out != "" {
		t.Fatalf("a helper's stop blocked after an edit: %q", out)
	}

	// The helper sets the Task working again, so now it is the helper's.
	f.taskChange(peerFile, "owner-peer-working", rev, "status", "--progress", "working")

	if out := stop(worker, "s3"); out != "" {
		t.Fatalf("blocked after another Agent set the Task working: %q", out)
	}

	if out := stop(helper, "s3"); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("the helper set the Task working: %q", out)
	}

	f.receipt("", f.scoped("session", "close", "--expected-revision", "2", "--operation-id", "owner-close")...)

	if out := stop(helper, "s4"); out != "" {
		t.Fatalf("a closed Session blocked: %q", out)
	}

	if out := hookEvent(t, orch, "SessionStart", `,"session_id":"s5"`); out != "" {
		t.Fatalf("a closed Session's reminder: %q", out)
	}
}

// Hooks for the home folder, or a folder above it, would make every agent
// started in the home folder this Agent, so install refuses them.
func TestHookInstallRefusesTheHomeFolder(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	for _, dir := range []string{home, filepath.Dir(home)} {
		_, errout, code := f.run("", "hook", "install", "--pi", "--credential-file", f.workerFile, "--workspace", f.workspace, "--session", f.session, "--worktree", dir)
		if code != 2 || !strings.Contains(errout, "not your home folder") {
			t.Fatalf("install for %s: exit %d %s", dir, code, errout)
		}
	}

	if _, err := os.Stat(filepath.Join(home, ".pi")); !os.IsNotExist(err) {
		t.Fatalf("install wrote Pi files: %v", err)
	}
}

// A first check that ends before it reaches the newest message goes on at the
// next hook run, and does not report the rest of the old mail as new.
func TestHookMailNudgeFirstCheckThatRunsOutReportsNoOldMail(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "catch-peer")...).ResourceID
	f.taskChange(f.orchFile, "catch-assign", 2, "assign", "--agent", peer)

	for i := range 101 { // one page holds 100 messages
		f.receipt(peerFile, f.scoped("mail", "send", "--task", f.task, "--body", "Old news", "--operation-id", "catch-old-"+strconv.Itoa(i))...)
	}

	catchUpPages = 1 // as if the 2 seconds ran out after the first page
	t.Cleanup(func() { catchUpPages = 20 })
	id := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: f.project, ref: stack.Context{WorkspaceID: f.workspace, SessionID: f.session}, noStopGuard: true}
	enrollTestHook(t, id, "abc", "")
	sum := sha256.Sum256([]byte("1/claude/abc"))
	file := filepath.Join(hookCacheDir(testUserCacheDir(t), f.worker), hex.EncodeToString(sum[:16])+".json")
	later := func() {
		old := time.Now().Add(-mailNudgeEvery - time.Second)
		if os.Chtimes(file, old, old) != nil {
			t.Fatal("chtimes")
		}
	}
	hookEvent(t, id, "SessionStart", "")

	if _, err := os.Stat(file); err == nil {
		t.Fatal("the cursor file exists before the first check read everything")
	}

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("the rest of the first check nudged: %q", out)
	}

	later()

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("old mail nudged: %q", out)
	}

	f.receipt(peerFile, f.scoped("mail", "send", "--task", f.task, "--body", "New", "--operation-id", "catch-new")...)
	later()

	if out := hookEvent(t, id, "PostToolUse", ""); !strings.Contains(out, "New Task mail") {
		t.Fatalf("new mail: %q", out)
	}
}

// One run of the first check reads up to catchUpPages pages, not one. No
// deadline applies, so the page cap alone decides the number of runs.
func TestHookMailNudgeFirstCheckReadsManyPagesPerRun(t *testing.T) {
	f := newTeam(t)
	hookHome(t)
	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "pages-peer")...).ResourceID
	f.taskChange(f.orchFile, "pages-assign", 2, "assign", "--agent", peer)

	for i := range 201 { // three pages of 100 messages
		f.receipt(peerFile, f.scoped("mail", "send", "--task", f.task, "--body", "Old news", "--operation-id", "pages-old-"+strconv.Itoa(i))...)
	}

	catchUpPages = 2
	t.Cleanup(func() { catchUpPages = 20 })
	id := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: f.project, ref: stack.Context{WorkspaceID: f.workspace, SessionID: f.session}}

	client, err := stack.NewClient(f.state, f.workerFile, stack.AgentCapability)
	if err != nil {
		t.Fatal(err)
	}

	in := hookInput{Event: "PostToolUse", SessionID: "1/claude/abc"}

	sum := sha256.Sum256([]byte(in.SessionID))
	file := filepath.Join(hookCacheDir(testUserCacheDir(t), f.worker), hex.EncodeToString(sum[:16])+".json")
	for run, want := range []bool{false, true} {
		if out := hookMailNudge(context.Background(), client, id, in); out != "" {
			t.Fatalf("run %d nudged: %q", run+1, out)
		}

		if _, err := os.Stat(file); (err == nil) != want {
			t.Fatalf("after run %d: cursor file exists=%v, want %v", run+1, err == nil, want)
		}
	}
}

func TestHookMailNudgeNamesTheTaskOnceAndKeepsTheAgentsCursor(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	peerFile := filepath.Join(filepath.Dir(f.workerFile), "peer.json")
	peer := f.receipt(f.orchFile, f.scoped("agent", "register", "--name", "03-peer", "--new-credential-file", peerFile, "--operation-id", "nudge-peer")...).ResourceID
	f.receipt(f.orchFile, f.scoped("task", "assign", "--task", f.task, "--agent", peer, "--expected-revision", "2", "--operation-id", "nudge-assign")...)
	mail := func(credential, op, body string) {
		f.receipt(credential, f.scoped("mail", "send", "--task", f.task, "--body", body, "--operation-id", op)...)
	}
	mail(peerFile, "nudge-old", "Old news")
	own := filepath.Join(home, "own-cursor.json")
	f.run(f.workerFile, f.scoped("mail", "check", "--cursor-file", own)...)
	ownBefore, _ := os.ReadFile(own)
	id := hookIdentity{harness: "claude", state: f.state, credential: f.workerFile, agent: f.worker, worktree: f.project, ref: stack.Context{WorkspaceID: f.workspace, SessionID: f.session}, noStopGuard: true}
	enrollTestHook(t, id, "abc", "")
	dir := hookCacheDir(testUserCacheDir(t), f.worker)
	sum := sha256.Sum256([]byte("1/claude/abc"))
	file := filepath.Join(dir, hex.EncodeToString(sum[:16])+".json")
	later := func(path string) {
		old := time.Now().Add(-mailNudgeEvery - time.Second)
		if os.Chtimes(path, old, old) != nil {
			t.Fatal("chtimes")
		}
	}

	// The session start reads up to the newest message and says nothing of it.
	if text := hookEvent(t, id, "SessionStart", ""); !strings.Contains(text, "Run mail check now") || strings.Contains(text, "New Task mail") {
		t.Fatalf("SessionStart: %q", text)
	}

	if info, err := os.Stat(file); err != nil || posixModes && info.Mode().Perm() != 0o600 {
		t.Fatalf("cursor file: %v", err)
	}

	if info, err := os.Stat(dir); err != nil || posixModes && info.Mode().Perm() != 0o700 {
		t.Fatalf("cursor folder: %v", err)
	}

	later(file)

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("old mail nudged: %q", out)
	}

	mail(peerFile, "nudge-new", "Secret plan inside")

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("nudged within 30 seconds: %q", out)
	}

	later(file)

	want := `{"hookSpecificOutput":{"additionalContext":"a-stack: New Task mail on \"Build the parser\"; run your own mail check (load the a-stack skill first if you have not in this session).","hookEventName":"PostToolUse"}}` + "\n"
	if out := hookEvent(t, id, "PostToolUse", ""); out != want {
		t.Fatalf("nudge\n got %q\nwant %q", out, want)
	}

	later(file)

	if out := hookEvent(t, id, "UserPromptSubmit", ""); out != "" {
		t.Fatalf("the same message nudged twice: %q", out)
	}

	mail(f.workerFile, "nudge-own", "My own note")
	later(file)

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("own mail nudged: %q", out)
	}

	mail(peerFile, "nudge-peer-2", "From 03-peer again")
	later(file)

	if out := hookEvent(t, id, "UserPromptSubmit", ""); !strings.Contains(out, `"hookEventName":"UserPromptSubmit"`) || strings.Contains(out, "03-peer") {
		t.Fatalf("UserPromptSubmit nudge: %q", out)
	}

	if after, _ := os.ReadFile(own); string(after) != string(ownBefore) {
		t.Fatal("the hook moved the Agent's own cursor file")
	}

	// Another, unenrolled harness session stays silent; a broken cursor
	// file starts again; --no-mail-nudge checks nothing.
	if out := hookEvent(t, id, "PostToolUse", `,"session_id":"other"`); out != "" {
		t.Fatalf("a new harness session nudged old mail: %q", out)
	}

	if os.WriteFile(file, []byte("not json"), 0o600) != nil {
		t.Fatal("fixture")
	}

	later(file)

	if out := hookEvent(t, id, "PostToolUse", ""); out != "" {
		t.Fatalf("broken cursor file: %q", out)
	}

	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("broken cursor file kept")
	}

	off := id
	off.noMailNudge = true
	hookEvent(t, off, "PostToolUse", `,"session_id":"off"`)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	wantFiles := []string{hex.EncodeToString(sum[:16]) + ".urgent.json", "enrollment"}
	if !posixModes {
		// Windows locks a persistent file; Unix locks the directory itself.
		wantFiles = append([]string{".lock"}, wantFiles...)
	}

	var files []string
	for _, entry := range entries {
		files = append(files, entry.Name())
	}

	if !slices.Equal(files, wantFiles) {
		t.Fatalf("cursor files: %v, want %v", files, wantFiles)
	}
}

func testUserCacheDir(t *testing.T) string {
	t.Helper()

	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

// PowerShell, which runs Codex hooks on Windows, needs the call operator to
// run a quoted program; a-stack still reads the command as its own.
func TestHookCodexCommandOnWindowsUsesCallOperator(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	worktree := "C:/work/project"
	agent := strings.Repeat("A", 43)
	command := quotePath(exe) + " hook --credential-file 'C:/creds/w.json' --workspace " + agent + " --session " + agent + " --agent " + agent + " --worktree '" + worktree + "'"

	got := harnessHookCommand(command, "codex", "windows")
	if got != "& "+command+" --harness codex" || harnessHookCommand(command, "claude", "windows") != command+" --harness claude" || harnessHookCommand(command, "codex", "linux") != command+" --harness codex" {
		t.Fatalf("hook command: %q", got)
	}

	if harnessHookCommand("& "+command, "codex", "windows") != got {
		t.Fatal("the call operator was added twice")
	}

	// Refresh adds the call operator to Codex commands tagged before it existed,
	// and leaves current commands alone.
	if refreshedHookCommand(command+" --harness codex", "codex", "windows") != got || refreshedHookCommand(command, "codex", "windows") != got {
		t.Fatal("refresh did not add the call operator")
	}

	if refreshedHookCommand(got, "codex", "windows") != "" || refreshedHookCommand(command+" --harness codex", "codex", "linux") != "" || refreshedHookCommand(command+" --harness claude", "claude", "windows") != "" {
		t.Fatal("refresh rewrote a current command")
	}

	id, ok := installedHookIdentity(got, "codex")
	if !ok || id.agent != agent || id.credential != filepath.FromSlash("C:/creds/w.json") {
		t.Fatalf("installed identity: %+v %v", id, ok)
	}

	if !isOurs(got, filepath.FromSlash(worktree), hookIdentity{agent: agent}) {
		t.Fatal("the Windows Codex command is not recognized as ours")
	}
}

func TestUninstallKeepsShimWhenListIsTooLarge(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "settings.json")

	shim, _, err := writeShim("pi", list, false)
	if err != nil {
		t.Fatal(err)
	}

	f, err := os.Create(list)
	if err != nil {
		t.Fatal(err)
	}

	if err = f.Truncate(maxHookSettingsBytes + 1); err != nil {
		t.Fatal(err)
	}

	_ = f.Close()

	_, changed, err := writeShim("pi", list, true)

	var cause *stack.Error
	if !errors.As(err, &cause) || cause.Code != "invalid_input" || !strings.Contains(cause.Message, list) {
		t.Fatalf("want invalid_input naming the list, got %v", err)
	}

	if _, statErr := os.Stat(shim); changed || statErr != nil {
		t.Fatalf("the shim was removed while its list could still hold hooks: changed=%v, %v", changed, statErr)
	}
}

// Settings files keep &, < and > as written, so a Windows Codex command with
// the call operator reads the same in the file as in the harness.
func TestHookSettingsKeepAmpersand(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(file, []byte(`{"note":"a < b & c"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	command := harnessHookCommand("'/bin/a-stack' hook --worktree '/w'", "codex", "windows")
	if _, err := mergeHooks(file, "codex", "/w", hookIdentity{}, command); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), `"command": "& '/bin/a-stack'`) || !strings.Contains(string(data), `"a < b & c"`) || strings.Contains(string(data), `\u00`) {
		t.Fatalf("settings escaped: %v %s", err, data)
	}
}

// Install and uninstall change only a-stack's own hooks: foreign values keep
// their key order, escapes and numbers, and uninstall leaves a file with no
// a-stack hooks byte for byte, as the harness wrote it.
func TestHookSettingsKeepForeignBytes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	foreign := `{"zeta":{"Z":"1","A":"\u00e9 \/ & x"},"hooks":{"Stop":[{"matcher":"","hooks":[{"type":"command","command":"foreign","timeout":5}]}]},"alpha":1.50}`
	if err := os.WriteFile(file, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}

	if changed, err := mergeHooks(file, "claude", "/w", hookIdentity{}, ""); err != nil || changed {
		t.Fatal("uninstall changed a file without a-stack hooks", err)
	}

	if data, err := os.ReadFile(file); err != nil || string(data) != foreign {
		t.Fatalf("uninstall rewrote foreign bytes: %v %s", err, data)
	}

	if _, err := mergeHooks(file, "claude", "/w", hookIdentity{}, "'/bin/a-stack' hook --worktree '/w' --harness claude"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(file)
	text := string(data)
	if err != nil || !strings.Contains(text, `\u00e9 \/ & x`) || !strings.Contains(text, "1.50") || strings.Index(text, `"Z"`) > strings.Index(text, `"A"`) || strings.Index(text, `"matcher"`) > strings.Index(text, `"command": "foreign"`) {
		t.Fatalf("install rewrote foreign values: %v %s", err, text)
	}

	// Refresh and share rewrite a hook command in place: the foreign group
	// beside it keeps its key order.
	foreignGroup := regexp.MustCompile(`"matcher": "",\s*"hooks": \[\s*\{\s*"type": "command",\s*"command": "foreign",\s*"timeout": 5`)

	if changed, err := rewriteHookCommands(file, func(command string) (string, error) {
		if strings.Contains(command, "a-stack") {
			return strings.Replace(command, " hook --worktree", " hook --no-mail-nudge --worktree", 1), nil
		}

		return "", nil
	}); err != nil || !changed {
		t.Fatal("rewrite changed nothing", err)
	}

	if data, err = os.ReadFile(file); err != nil || !foreignGroup.Match(data) || !strings.Contains(string(data), "--no-mail-nudge") {
		t.Fatalf("rewrite reordered a foreign group: %v %s", err, data)
	}

	if changed, err := mergeHooks(file, "claude", "/w", hookIdentity{}, ""); err != nil || !changed {
		t.Fatal("uninstall kept a-stack's hooks", err)
	}

	if data, err = os.ReadFile(file); err != nil || strings.Contains(string(data), "a-stack") || !strings.Contains(string(data), `"command": "foreign"`) {
		t.Fatalf("uninstall did not remove only a-stack's hooks: %v %s", err, data)
	}
}

// A hand-made group that holds an a-stack hook beside a foreign one keeps its
// key order when refresh or share rewrites the hook and when uninstall drops
// it, and so does the hook object itself.
func TestHookSettingsKeepMixedGroupOrder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	ours := `'/bin/a-stack' hook --worktree '/w' --harness claude`

	mixed := `{"hooks":{"Stop":[{"z":1,"hooks":[{"type":"command","command":"foreign"},{"type":"command","command":"` + ours + `","timeout":5}],"a":2}]}}`
	if err := os.WriteFile(file, []byte(mixed), 0o600); err != nil {
		t.Fatal(err)
	}

	order := func(want ...string) {
		t.Helper()

		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		last := -1
		for _, part := range want {
			at := strings.Index(string(data), part)
			if at <= last {
				t.Fatalf("%q out of order in %s", part, data)
			}

			last = at
		}
	}

	if _, err := rewriteHookCommands(file, func(command string) (string, error) {
		if command == ours {
			return strings.Replace(ours, " hook --worktree", " hook --no-mail-nudge --worktree", 1), nil
		}

		return "", nil
	}); err != nil {
		t.Fatal(err)
	}

	order(`"z": 1`, `"command": "foreign"`, `"command": "'/bin/a-stack' hook --no-mail-nudge`, `"timeout": 5`, `"a": 2`)

	if data, _ := os.ReadFile(file); !regexp.MustCompile(`"type": "command",\s*"command": "'/bin/a-stack'`).Match(data) {
		t.Fatalf("rewrite reordered the a-stack hook: %s", data)
	}

	if changed, err := mergeHooks(file, "claude", "/w", hookIdentity{}, ""); err != nil || !changed {
		t.Fatal("uninstall kept the a-stack hook", err)
	}

	order(`"z": 1`, `"command": "foreign"`, `"a": 2`)

	if data, _ := os.ReadFile(file); strings.Contains(string(data), "a-stack") {
		t.Fatalf("uninstall kept the a-stack hook: %s", data)
	}
}

// setJSONKey changes one value; member names keep their bytes, escapes too.
func TestSetJSONKeyKeepsNames(t *testing.T) {
	got, err := setJSONKey(json.RawMessage(`{"\u00e9": "\u00e9", "hooks": 1, "\u0068ooks": 2}`), "hooks", json.RawMessage(`3`))
	if want := `{"\u00e9":"\u00e9","hooks":3,"\u0068ooks":3}`; err != nil || string(got) != want {
		t.Fatalf("setJSONKey = %s, %v; want %s", got, err, want)
	}
}
