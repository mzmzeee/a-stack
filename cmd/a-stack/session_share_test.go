package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mzmzeee/a-stack/internal/stack"
)

func TestCLIShareUnshareRequiresFreshEnrollment(t *testing.T) {
	source := newTeam(t)
	destination := newTeam(t)
	home := hookHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "config"))
	t.Chdir(source.project)

	profileClient, err := stack.NewClient(destination.state, "", stack.OperatorCapability)
	if err != nil {
		t.Fatal(err)
	}

	linkTestProfile(t, "team", profileClient.Discovery.DatabaseID)

	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@example.com:team/project.git"}} {
		cmd := exec.Command("git", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git fixture: %v %s", err, out)
		}
	}

	var installOut, installErr bytes.Buffer
	if code := run([]string{"hook", "install", "--state-dir", source.state, "--credential-file", source.workerFile, "--claude", "--native-session", "exact-native-session"}, &installOut, &installErr); code != 0 {
		t.Fatal(installErr.String())
	}

	enrollmentPath, err := enrollmentFile(source.worker)
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(enrollmentPath)
	if err != nil {
		t.Fatal(err)
	}

	var before hookEnrollment
	if json.Unmarshal(data, &before) != nil {
		t.Fatal("enrollment")
	}

	manifest := filepath.Join(home, "agents.json")
	data, _ = json.Marshal(map[string]string{source.orch: source.orchFile, source.worker: source.workerFile})
	if err = os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatal(err)
	}

	original := sharingRemoteClient
	sharingRemoteClient = func(_ context.Context, name string, credential string, kind stack.CapabilityKind) (*stack.Client, error) {
		if credential == "" {
			return nil, invalid("server credential required")
		}

		client, err := stack.NewClient(destination.state, "", stack.OperatorCapability)
		if err != nil {
			return nil, err
		}

		client.RemoteName = name
		if kind == stack.AgentCapability {
			client.Credential, err = stack.ReadCredential(credential)
		}

		return client, err
	}
	t.Cleanup(func() { sharingRemoteClient = original })

	var out, errout bytes.Buffer
	if code := run([]string{"session", "share", "--state-dir", source.state, "--remote", "team"}, &out, &errout); code == 0 {
		t.Fatal("missing credential should fail preflight")
	}

	private, err := transferDirectory()
	if err != nil {
		t.Fatal(err)
	}

	journals, err := filepath.Glob(filepath.Join(private, "*.json"))
	if err != nil || len(journals) != 0 {
		t.Fatal("failed preflight persisted a journal", err)
	}

	out.Reset()
	errout.Reset()

	args := []string{"session", "share", "--state-dir", source.state, "--remote", "team", "--credential-file", filepath.Join(destination.state, "operator.json"), "--agent-files", manifest}
	if code := run(args, &out, &errout); code != 0 {
		t.Fatalf("share exit %d: %s", code, errout.String())
	}

	local, err := stack.NewClient(source.state, "", stack.OperatorCapability)
	if err != nil {
		t.Fatal(err)
	}

	links, err := sessionLinks(context.Background(), local)
	if err != nil || len(links) != 1 {
		t.Fatal(links, err)
	}

	h := homeForShareTest(source)

	rows, err := h.sessions(context.Background(), local)
	if err != nil || len(rows) != 1 || rows[0].Remote != "team" {
		t.Fatal(rows, err)
	}

	out.Reset()
	errout.Reset()

	if code := run([]string{"new", "OTHER", "--orchestrator", "03-new", "--no-browser", "--json", "--state-dir", source.state}, &out, &errout); code != 0 {
		t.Fatalf("new Session after share: %s", errout.String())
	}

	if _, err = inspectSession(context.Background(), local, stack.Context{WorkspaceID: source.workspace, SessionID: source.session}); err == nil {
		t.Fatal("sealed recovery copy became readable")
	}

	out.Reset()
	errout.Reset()

	if code := run([]string{"new", "RESERVED", "--orchestrator", "02-worker", "--no-browser", "--json", "--state-dir", source.state}, &out, &errout); code == 0 || !strings.Contains(errout.String(), "Agent name already registered") {
		t.Fatalf("sealed Agent name was not reserved: %s", errout.String())
	}

	data, err = os.ReadFile(enrollmentPath)
	if err != nil {
		t.Fatal(err)
	}

	var after hookEnrollment
	if json.Unmarshal(data, &after) != nil {
		t.Fatal("enrollment")
	}

	if after.Credential != before.Credential || after.Machine != before.Machine || after.Session != before.Session || after.Revision != before.Revision {
		t.Fatal("transfer must not authorize an old native enrollment with new credentials")
	}

	out.Reset()
	errout.Reset()

	if code := run([]string{"session", "unshare", "--state-dir", source.state, "--agent-files", manifest}, &out, &errout); code != 0 {
		t.Fatalf("unshare exit %d: %s", code, errout.String())
	}

	links, err = sessionLinks(context.Background(), local)
	if err != nil || len(links) != 0 {
		t.Fatal(links, err)
	}

	if _, err = inspectSession(context.Background(), local, stack.Context{WorkspaceID: source.workspace, SessionID: source.session}); err != nil {
		t.Fatal(err)
	}

	data, err = os.ReadFile(enrollmentPath)
	if err != nil {
		t.Fatal(err)
	}

	var restored hookEnrollment
	if json.Unmarshal(data, &restored) != nil || restored.Session != before.Session || restored.Machine != before.Machine || restored.Credential != after.Credential {
		t.Fatal("return enrollment")
	}
}

func homeForShareTest(f *team) *home { return &home{state: f.state, cwd: f.project} }

// A settings file kept in a dotfiles folder stays a link through hook install,
// so the share repoints its hooks through the link too, and a rerun succeeds.
// This is a Go test, not a regression scenario: a share needs a second,
// remote service, which the scenarios do not start.
func TestShareMigratesHooksThroughLinkedSettings(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)

	target := filepath.Join(t.TempDir(), "dotfiles", "claude-settings.json")
	settings := filepath.Join(home, ".claude", "settings.json")
	if os.MkdirAll(filepath.Dir(target), 0o700) != nil || os.WriteFile(target, []byte(`{"model":"keep"}`), 0o600) != nil || os.MkdirAll(filepath.Dir(settings), 0o700) != nil {
		t.Fatal("dotfiles fixture")
	}

	if err := os.Symlink(target, settings); err != nil {
		t.Skip("symlink unavailable")
	}

	if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", f.workerFile); code != 0 {
		t.Fatalf("install: %s", errout)
	}

	moved := f.workerFile + ".transfer.json"
	agents := map[string]shareAgent{f.worker: {Old: f.workerFile, New: moved}}
	source := stack.Context{WorkspaceID: f.workspace, SessionID: f.session}
	dest := stack.Context{WorkspaceID: strings.Repeat("D", 43), SessionID: f.session}

	for range 2 {
		if err := migrateShareHooks(agents, source, dest); err != nil {
			t.Fatal(err)
		}
	}

	if info, err := os.Lstat(settings); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("settings no longer a link", err)
	}

	stop := commands(readSettings(t, target), "Stop")
	if len(stop) != 1 || !strings.Contains(stop[0], "--credential-file "+quotePath(moved)) || !strings.Contains(stop[0], "--workspace "+dest.WorkspaceID) {
		t.Fatalf("hooks not repointed: %q", stop)
	}

	if data, err := os.ReadFile(target); err != nil || !strings.Contains(string(data), `"model": "keep"`) {
		t.Fatal("other settings lost", err)
	}
}

// Share fails, naming the file, when it finds hooks to repoint in a settings
// file but cannot rewrite them, so it never finishes with hooks that still
// name the old credential. Here the keys differ in case: Go's JSON reader
// finds the hook, the rewrite does not.
func TestShareFailsWhenHooksStayUnrepointed(t *testing.T) {
	f := newTeam(t)
	home := hookHome(t)
	t.Chdir(f.project)

	if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", f.workerFile); code != 0 {
		t.Fatalf("install: %s", errout)
	}

	settings := filepath.Join(home, ".claude", "settings.json")

	command := commands(readSettings(t, settings), "Stop")[0]
	data, _ := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"Hooks": []any{map[string]any{"Type": "command", "Command": command}}}}}})
	if err := os.WriteFile(settings, data, 0o600); err != nil {
		t.Fatal(err)
	}

	agents := map[string]shareAgent{f.worker: {Old: f.workerFile, New: f.workerFile + ".transfer.json"}}
	source := stack.Context{WorkspaceID: f.workspace, SessionID: f.session}

	err := migrateShareHooks(agents, source, stack.Context{WorkspaceID: strings.Repeat("D", 43), SessionID: f.session})
	if err == nil || !strings.Contains(err.Error(), "cannot repoint the a-stack hooks in "+settings) {
		t.Fatalf("share accepted unrepointed hooks: %v", err)
	}
}

// Two paths that lead to one settings file both end with the new credential:
// a symlink is one file to the share, and a hard link gets its own rewrite,
// because the atomic write of the first path gives it a file of its own.
func TestShareRepointsOneFileReachedTwice(t *testing.T) {
	for name, link := range map[string]func(old, new string) error{"symlink": os.Symlink, "hardlink": os.Link} {
		t.Run(name, func(t *testing.T) {
			f := newTeam(t)
			home := hookHome(t)
			t.Chdir(f.project)

			if _, errout, code := f.run("", "hook", "install", "--claude", "--credential-file", f.workerFile); code != 0 {
				t.Fatalf("install: %s", errout)
			}

			// Enrollment names the worktree, so the share reads its project settings too.
			if _, errout, code := f.run(f.workerFile, "hook", "enroll", "--claude", "--native-session", "native"); code != 0 {
				t.Fatalf("enroll: %s", errout)
			}

			settings := filepath.Join(home, ".claude", "settings.json")

			project := filepath.Join(f.project, ".claude", "settings.local.json")
			if os.MkdirAll(filepath.Dir(project), 0o700) != nil {
				t.Fatal("project fixture")
			}

			if err := link(settings, project); err != nil {
				t.Skip(name + " unavailable")
			}

			moved := f.workerFile + ".transfer.json"
			agents := map[string]shareAgent{f.worker: {Old: f.workerFile, New: moved}}
			if err := migrateShareHooks(agents, stack.Context{WorkspaceID: f.workspace, SessionID: f.session}, stack.Context{WorkspaceID: strings.Repeat("D", 43), SessionID: f.session}); err != nil {
				t.Fatal(err)
			}

			for _, file := range []string{settings, project} {
				if stop := commands(readSettings(t, file), "Stop"); len(stop) != 1 || !strings.Contains(stop[0], quotePath(moved)) {
					t.Fatalf("hooks in %s not repointed: %q", file, stop)
				}
			}
		})
	}
}
