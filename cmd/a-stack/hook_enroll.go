package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// Enrollment is local to this machine and credential generation. Reading it
// never creates cache folders: unrelated hook events must leave no footprint.
type hookEnrollment struct {
	Machine, Credential, Harness, Session, Subagent, Worktree, Runtime string
	Revision                                                           int64
}

func enrollmentFile(agent string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	if !stack.ValidID(agent) {
		return "", invalid("invalid Agent ID")
	}

	return filepath.Join(hookCacheDir(cache, agent), "enrollment"), nil
}

// cannotWriteHooks reports a local write failure as invalid_input that names
// the folder, not as a retryable service outage.
func cannotWriteHooks(dir string, err error) error {
	return invalid("cannot write the hook enrollment in " + printable(dir) + ": " + err.Error())
}

// The random machine marker stays local, outside per-Agent enrollment files.
// The hostname also rejects an accidentally copied cache on a renamed host.
func hookMachine(create bool) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	file := filepath.Join(filepath.Dir(hookCacheDir(cache, "agent")), "machine")
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) && create {
		if err = writeHookMachine(file); err != nil {
			return "", cannotWriteHooks(filepath.Dir(file), err)
		}

		data, err = os.ReadFile(file)
	}

	if err != nil {
		if create {
			return "", invalid("cannot read the hook machine marker " + printable(file) + ": " + err.Error())
		}

		return "", err
	}

	if len(data) != 64 {
		return "", invalid("invalid hook machine marker; remove it and enroll again")
	}

	host, err := os.Hostname()
	if err != nil || host == "" {
		return "", invalid("cannot identify this machine")
	}

	return host + ":" + string(data), nil
}

// writeHookMachine creates the random machine marker file, unless another
// enroll created it first.
func writeHookMachine(file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}

	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}

	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		return nil
	}

	if err != nil {
		return err
	}

	_, err = f.Write([]byte(hex.EncodeToString(token[:])))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	return err
}

func credentialGeneration(file string) string {
	c, err := stack.ReadCredential(file)
	if err != nil {
		return ""
	}

	sum := sha256.Sum256([]byte(c.Token))
	return hex.EncodeToString(sum[:])
}

func enrollHook(id hookIdentity, harness, session, subagent string, revision int64) error {
	if revision < 1 {
		return invalid("current Agent revision required for enrollment")
	}

	if session == "" || len(session) > 4096 || strings.ContainsAny(session, "\r\n\x00") {
		return invalid("a native harness session ID is required")
	}

	if !slices.Contains(harnesses, harness) {
		return invalid("choose exactly one harness to enroll")
	}

	if subagent != "" && harness != "claude" {
		return invalid("native subagents are supported only for Claude Code")
	}

	worktree, err := stack.ResolvePath(id.worktree)
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil || holdsHome(worktree, home) {
		return invalid("cannot enroll hooks for home or an ancestor")
	}

	machine, err := hookMachine(true)
	if err != nil {
		return err
	}

	if machine == "" {
		return invalid("cannot identify this machine")
	}

	generation := credentialGeneration(id.credential)
	if generation == "" {
		return invalid("cannot read Agent credential")
	}

	file, err := enrollmentFile(id.agent)
	if err != nil {
		return err
	}

	data, err := json.Marshal(hookEnrollment{machine, generation, harness, session, subagent, worktree, id.runtimeID, revision})
	if err != nil {
		return err
	}

	if err := writeAtomic(file, data, 0o600); err != nil {
		return cannotWriteHooks(filepath.Dir(file), err)
	}

	return clearHookPending(id, worktree)
}

func enrolledHook(id hookIdentity, in hookInput) int64 {
	file, err := enrollmentFile(id.agent)
	if err != nil {
		return 0
	}

	data, err := os.ReadFile(file)
	var e hookEnrollment
	if err != nil || json.Unmarshal(data, &e) != nil {
		return 0
	}

	machine, err := hookMachine(false)
	// Enrollment need not repeat an installed runtime ID; the server revision
	// guards binding changes, and observations still validate their runtime ID.
	if err == nil && machine != "" && machine == e.Machine &&
		e.Harness == id.harness && e.Session != "" && e.Session == in.SessionID &&
		e.Subagent == in.AgentID && e.Worktree == id.worktree && (id.runtimeID == "" || e.Runtime == "" || e.Runtime == id.runtimeID) &&
		e.Credential != "" && e.Credential == credentialGeneration(id.credential) {
		return e.Revision
	}

	return 0
}

// oneHarness returns the one harness the flags name.
func (f hookFlags) oneHarness() (string, error) {
	if len(f.selected) != 1 {
		return "", invalid("choose exactly one harness to enroll")
	}

	return f.selected[0], nil
}

// Session variables are read only for an explicit enroll command. A cwd or
// a generic harness marker never enrolls a hook event.
func (f *hookFlags) detectNativeSession() error {
	variables := map[string]string{"claude": "CLAUDE_CODE_SESSION_ID", "codex": "CODEX_THREAD_ID", "pi": "PI_SESSION_ID", "opencode": "OPENCODE_SESSION_ID"}

	if len(f.selected) > 1 {
		return invalid("choose exactly one harness to enroll")
	}

	if len(f.selected) == 0 {
		var found []string
		for _, harness := range harnesses {
			if os.Getenv(variables[harness]) != "" {
				found = append(found, harness)
			}
		}

		if len(found) != 1 {
			return invalid("cannot identify one native harness session; choose --claude, --codex, --pi or --opencode and --native-session ID, or run your own herdr bind")
		}

		f.selected = found
	}

	harness := f.selected[0]
	if f.nativeSession == "" {
		f.nativeSession = os.Getenv(variables[harness])
	}

	if f.nativeSession == "" && harness == "pi" && os.Getenv("PI_SESSION_FILE") != "" {
		var err error
		f.nativeSession, err = hookNativeSession(&stack.RuntimeBinding{Harness: "pi", NativeSessionID: os.Getenv("PI_SESSION_FILE")})
		if err != nil {
			return err
		}
	}

	if f.nativeSession == "" {
		return invalid("this harness does not expose its native session ID here; pass --native-session ID from its session metadata, or run your own herdr bind (never use the a-stack Session ID)")
	}

	return nil
}

// runEnroll enrolls the current native session for the hooks installed for
// this Agent in the worktree.
func (h *hookInstall) runEnroll(ctx context.Context) error {
	if err := h.flags.detectNativeSession(); err != nil {
		return err
	}

	if _, err := h.command(ctx); err != nil {
		return err
	}

	if err := h.requireInstalledHooks(); err != nil {
		return err
	}

	if err := h.enroll(ctx); err != nil {
		return err
	}

	if h.machine {
		return json.NewEncoder(h.stdout).Encode(map[string]any{"data": map[string]any{"enrolled": true, "agent_id": h.identity.agent}})
	}

	_, err := io.WriteString(h.stdout, "Enrolled this native session for a-stack hooks.\n")

	return err
}

// hookNeedsRefresh reports whether an installed hook command stays silent
// until refresh or install rewrites it: it has no --harness tag, so the hook
// drops every event, or it is a tagged command in an older form, such as a
// Codex command on Windows without the call operator.
func hookNeedsRefresh(command, harness, goos string) bool {
	return !strings.HasSuffix(command, " --harness "+harness) || refreshedHookCommand(command, harness, goos) != ""
}

// requireInstalledHooks refuses to enroll unless hook status would show this
// Agent's hooks for the worktree as installed, so enrollment cannot report
// success while the hooks stay silent. Hooks of another Agent or of an older
// credential in the folder are named, because the fix is to install again.
func (h *hookInstall) requireInstalledHooks() error {
	harness, err := h.flags.oneHarness()
	if err != nil {
		return err
	}

	roots := []string{h.identity.worktree}
	if dir, err := os.Getwd(); err == nil {
		roots = append(roots, dir)
	}

	hooks, err := installedHooks(harness, roots)
	if err != nil {
		return err
	}

	generation := credentialGeneration(h.identity.credential)
	otherAgent, oldCredential, untagged := false, false, false
	for _, hook := range hooks {
		switch {
		case hook.identity.worktree != h.identity.worktree:
		case hook.identity.agent != h.identity.agent:
			otherAgent = true
		case !hook.forAgent(h.identity.agent, generation):
			oldCredential = true
		case hookNeedsRefresh(hook.command, harness, runtime.GOOS):
			untagged = true
		default:
			return nil
		}
	}

	if untagged {
		return invalid("the a-stack hooks for " + printable(h.identity.worktree) + " are from an older release; run hook install there again, or a-stack update --refresh")
	}

	if oldCredential {
		return invalid("the a-stack hooks for " + printable(h.identity.worktree) + " name an older credential of this Agent; run hook install there again")
	}

	if otherAgent {
		return invalid("the a-stack hooks for " + printable(h.identity.worktree) + " belong to another Agent; run hook install for this Agent there, or pass --worktree")
	}

	return invalid("no a-stack hooks are installed for " + printable(h.identity.worktree) + "; run hook install there first, or pass --worktree")
}

func (h *hookInstall) enroll(ctx context.Context) error {
	session := h.flags.nativeSession
	if session == "" {
		if h.flags.nativeAgent != "" {
			return invalid("--native-agent needs --native-session")
		}

		return nil
	}

	harness, err := h.flags.oneHarness()
	if err != nil {
		return err
	}

	state := h.identity.state
	if state == "" {
		state, err = stack.DefaultStateDir()
		if err != nil {
			return err
		}
	}

	client, err := stack.NewClient(state, h.identity.credential, stack.AgentCapability)
	if err != nil {
		return err
	}

	current, err := inspectSession(ctx, client, h.identity.ref)
	if err != nil {
		return err
	}

	if current.Closed || current.YourAgentID != h.identity.agent {
		return invalid("enrollment needs this Agent's open Session")
	}

	agents, err := listPages[stack.Agent](ctx, client, "/v1/agent/list", h.identity.ref)
	if err != nil {
		return err
	}

	for _, a := range agents {
		if a.ID == h.identity.agent {
			return enrollHook(h.identity, harness, session, h.flags.nativeAgent, a.Revision)
		}
	}

	return invalid("Agent not found")
}
