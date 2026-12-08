package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mzmzeee/a-stack/internal/stack"
)

func installedHookIdentity(command, harness string) (hookIdentity, bool) {
	command = strings.TrimSuffix(command, " --harness "+harness)
	if !legacyHookCommand(command) {
		return hookIdentity{}, false
	}

	m := legacyHookPattern.FindStringSubmatch(command)
	unquote := func(s string) string { return filepath.FromSlash(strings.ReplaceAll(s[1:len(s)-1], `'\''`, `'`)) }
	return hookIdentity{credential: unquote(m[2]), agent: m[3], worktree: unquote(m[4]), harness: harness, noMailNudge: strings.Contains(command, " --no-mail-nudge --worktree ")}, true
}

const maxHookSettingsBytes = 64 << 20

func installedHookCommands(file string) ([]string, error) {
	f, err := os.Open(file)
	if os.IsNotExist(err) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	defer f.Close()

	// A cap far above any real settings file keeps a runaway file from
	// filling memory.
	data, err := io.ReadAll(io.LimitReader(f, maxHookSettingsBytes+1))
	if err != nil {
		return nil, err
	}

	if len(data) > maxHookSettingsBytes {
		return nil, invalid("hook settings file is larger than 64 MiB: " + file)
	}

	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return nil, invalid("cannot read hook settings: " + file)
	}

	var commands []string
	for _, groups := range doc.Hooks {
		for _, group := range groups {
			for _, h := range group.Hooks {
				if h.Type == "command" {
					commands = append(commands, h.Command)
				}
			}
		}
	}

	return commands, nil
}

// installedHook is one a-stack hook command found in a settings file, with
// its worktree resolved.
type installedHook struct {
	command  string
	identity hookIdentity
}

// forAgent reports whether the hook runs for agent with the credential
// generation that the hook handler checks.
func (h installedHook) forAgent(agent, generation string) bool {
	return h.identity.agent == agent && generation != "" && credentialGeneration(h.identity.credential) == generation
}

// installedHooks returns the a-stack hooks of harness in its user settings
// and in the project settings of each root. Hook status and hook enroll both
// use it, so they agree on which hooks are installed. It reads the files in
// a fixed order, so the first unreadable file is always the one reported.
func installedHooks(harness string, roots []string) ([]installedHook, error) {
	settings, err := hookSettings(harnessFlags(harness), false)
	if err != nil {
		return nil, err
	}

	files := []string{settings[harness]}
	for _, root := range roots {
		switch {
		case root == "":
		case harness == "claude":
			files = append(files, filepath.Join(root, ".claude", "settings.local.json"))
		case harness == "codex":
			files = append(files, filepath.Join(root, ".codex", "hooks.json"))
		}
	}

	sort.Strings(files)

	hooks := []installedHook{}
	for i, file := range files {
		if i > 0 && file == files[i-1] {
			continue
		}

		commands, err := installedHookCommands(file)
		if err != nil {
			return nil, err
		}

		for _, command := range commands {
			id, ok := installedHookIdentity(command, harness)
			if !ok {
				continue
			}

			if id.worktree, err = stack.ResolvePath(id.worktree); err != nil {
				continue // the folder is gone, so no hook runs for it
			}

			hooks = append(hooks, installedHook{command, id})
		}
	}

	return hooks, nil
}

type hookStatusRow struct {
	UrgentMail       bool   `json:"urgent_mail"`
	Harness          string `json:"harness"`
	Worktree         string `json:"worktree,omitempty"`
	Installed        bool   `json:"installed"`
	Tagged           bool   `json:"tagged"`
	AgentEnrolled    bool   `json:"agent_enrolled"`
	SessionKnown     bool   `json:"session_known"`
	Enrolled         bool   `json:"enrolled"`
	MigrationPending bool   `json:"migration_pending"`
}

func hookStatus(ctx context.Context, id hookIdentity, flags hookFlags, machine bool, out io.Writer) error {
	h := hookInstall{identity: id}
	if _, err := h.command(ctx); err != nil {
		return err
	}

	id = h.identity

	state := id.state
	var err error
	if state == "" {
		state, err = stack.DefaultStateDir()
		if err != nil {
			return err
		}
	}

	client, err := stack.NewClient(state, id.credential, stack.AgentCapability)
	if err != nil {
		return err
	}

	session, err := inspectSession(ctx, client, id.ref)
	if err != nil {
		return err
	}

	if session.YourAgentID != id.agent {
		return invalid("hook status requires this Agent's own identity")
	}

	agents, err := listPages[stack.Agent](ctx, client, "/v1/agent/list", id.ref)
	if err != nil {
		return err
	}

	var revision int64
	for _, a := range agents {
		if a.ID == id.agent {
			revision = a.Revision
		}
	}

	file, err := enrollmentFile(id.agent)
	if err != nil {
		return err
	}

	var e hookEnrollment
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &e)
	}

	pending := pendingHooks(id.credential)

	roots := []string{e.Worktree}
	if cwd, err := os.Getwd(); err == nil {
		roots = append(roots, cwd)
	}

	for _, p := range pending {
		roots = append(roots, p.Worktree)
	}

	generation := credentialGeneration(id.credential)

	all := !flags.claude && !flags.codex && !flags.pi && !flags.opencode
	if flags.nativeSession != "" && all {
		return invalid("choose a harness with --native-session")
	}

	rows := []hookStatusRow{}
	for _, harness := range harnesses {
		if !all && !flags.selects(harness) {
			continue
		}

		f := harnessFlags(harness)
		f.nativeSession, f.nativeAgent = flags.nativeSession, flags.nativeAgent
		known := f.detectNativeSession() == nil

		hooks, err := installedHooks(harness, roots)
		if err != nil {
			return err
		}

		found := map[string]*hookStatusRow{}
		for _, hook := range hooks {
			if !hook.forAgent(id.agent, generation) {
				continue
			}

			worktree, command, installed := hook.identity.worktree, hook.command, hook.identity
			row := found[worktree]
			if row == nil {
				row = &hookStatusRow{Harness: harness, Worktree: worktree, Installed: true, SessionKnown: known}
				found[worktree] = row
			}

			row.Tagged = row.Tagged || strings.HasSuffix(command, " --harness "+harness)
			check := id
			check.harness = harness
			check.worktree = worktree
			home, _ := os.UserHomeDir()
			row.AgentEnrolled = !session.Closed && revision > 0 && !holdsHome(worktree, home) && enrolledHook(check, hookInput{SessionID: e.Session, AgentID: e.Subagent}) == revision

			row.Enrolled = row.Tagged && row.AgentEnrolled && known && e.Session == f.nativeSession && e.Subagent == f.nativeAgent
			row.UrgentMail = row.Enrolled && !installed.noMailNudge
			for _, p := range pending {
				if p.Harness == harness && p.Worktree == worktree {
					row.MigrationPending = true
				}
			}
		}

		if len(found) == 0 {
			rows = append(rows, hookStatusRow{Harness: harness, SessionKnown: known})
		}

		for _, row := range found {
			rows = append(rows, *row)
		}
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Harness != rows[j].Harness {
			return rows[i].Harness < rows[j].Harness
		}

		return rows[i].Worktree < rows[j].Worktree
	})

	if machine {
		return json.NewEncoder(out).Encode(map[string]any{"data": map[string]any{"agent_id": id.agent, "hooks": rows}})
	}

	for _, row := range rows {
		current := "not enrolled"
		if row.Enrolled {
			current = "enrolled"
		} else if !row.SessionKnown {
			current = "unknown (native session metadata unavailable)"
		}

		if _, err := fmt.Fprintf(out, "%s: installed=%t, Agent enrolled=%t, current session=%s, migration pending=%t, urgent mail=%t (requires enrolled mail hooks) %s\n", row.Harness, row.Installed, row.AgentEnrolled, current, row.MigrationPending, row.UrgentMail, printable(row.Worktree)); err != nil {
			return err
		}
	}

	return nil
}
