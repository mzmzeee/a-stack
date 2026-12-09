package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mzmzeee/a-stack/internal/stack"
)

// `a-stack hook` runs as a Claude Code, Codex, Pi or OpenCode hook for one Agent. The hook
// configuration that `hook install` writes names the Agent explicitly:
// credential file, Workspace, Session and Agent ID, never the environment.

func isHookCommand(command string) bool {
	return command == "hook" || command == "hook install" || command == "hook uninstall" || command == "hook enroll" || command == "hook status"
}

// isHookRun reports whether args run the hook handler, which always exits 0.
func isHookRun(args []string) bool {
	return len(args) > 0 && args[0] == "hook" && (len(args) == 1 || strings.HasPrefix(args[1], "-"))
}

type hookFlags struct {
	selected                            []string // the harness flags given; none means the default
	noStopGuard, noMailNudge            bool
	harness, nativeSession, nativeAgent string
}

func (f *hookFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.harness, "harness", "", "Harness that emitted the hook event")
	fs.StringVar(&f.nativeSession, "native-session", "", "Enroll this native harness session ID")
	fs.StringVar(&f.nativeAgent, "native-agent", "", "Claude Code subagent ID to enroll with its parent session")

	usage := map[string]string{
		"claude":   "Only Claude Code (default: Claude Code and Codex)",
		"codex":    "Only Codex (default: Claude Code and Codex)",
		"pi":       "Pi, with the a-stack extension; not in the default",
		"opencode": "OpenCode, with the a-stack plugin; not in the default",
	}
	for _, harness := range harnesses {
		fs.BoolFunc(harness, usage[harness], func(value string) error {
			on, err := strconv.ParseBool(value)
			f.selected = slices.DeleteFunc(f.selected, func(h string) bool { return h == harness })
			if on {
				f.selected = append(f.selected, harness)
			}

			return err
		})
	}

	fs.BoolVar(&f.noStopGuard, "no-stop-guard", false, "Let the agent stop with a working Task that has no report")
	fs.BoolVar(&f.noMailNudge, "no-mail-nudge", false, "Do not tell the agent about new Task mail after tool calls")
}

// hookTimeout bounds one hook run; the harness gets hookTimeoutSeconds.
const hookTimeout, hookTimeoutSeconds = 2 * time.Second, 5

// hookEvents maps each event that install registers to the runtime state it
// records; SessionStart and SubagentStart print the reminder instead. Only
// Claude Code gets the events marked claude.
var hookEvents = []struct {
	event, matcher, state string
	claude                bool
}{
	{"SessionStart", "", "", false},
	{"UserPromptSubmit", "", "working", false},
	{"PostToolUse", "", "working", false},
	{"PermissionRequest", "", "blocked", false},
	{"Notification", "elicitation_dialog", "blocked", true},
	{"Stop", "", "idle", false},
	{"SubagentStart", "", "", true},
	{"SubagentStop", "", "idle", true},
}

type hookInput struct {
	enrollmentRevision int64
	Event              string `json:"hook_event_name"`
	SessionID          string `json:"session_id"`
	AgentID            string `json:"agent_id"` // set by Claude Code in a subagent
	Cwd                string `json:"cwd"`
	NotificationType   string `json:"notification_type"`
	StopHookActive     bool   `json:"stop_hook_active"`
	Source             string `json:"source"` // of SessionStart, such as startup or compact
}

type hookIdentity struct {
	state, credential, agent, runtimeID, worktree, harness string
	ref                                                    stack.Context
	noStopGuard, noMailNudge                               bool
}

// runHook handles one hook event. Any failure ends it silently: a hook must
// never stop the Agent, also when a-stack is down.
func runHook(id hookIdentity, stdin io.Reader, stdout io.Writer) {
	var in hookInput
	if json.NewDecoder(io.LimitReader(stdin, 16<<20)).Decode(&in) != nil {
		return
	}

	cwd, err := stack.ResolvePath(in.Cwd)
	if err != nil || !filepath.IsAbs(in.Cwd) {
		return
	}

	id.worktree, err = stack.ResolvePath(id.worktree)
	if err != nil {
		return
	}

	if !ownEvent(id, &in, cwd) {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()

	client, err := stack.NewClientContext(ctx, id.state, id.credential, stack.AgentCapability)
	if err != nil {
		return
	}

	current, err := inspectSession(ctx, client, id.ref)
	if err != nil || current.Closed || current.YourAgentID != id.agent {
		return
	}

	agents, err := listPages[stack.Agent](ctx, client, "/v1/agent/list", id.ref)
	if err != nil {
		return
	}

	var self stack.Agent
	for _, a := range agents {
		if a.ID == id.agent && a.Revision == in.enrollmentRevision {
			self = a
		}
	}

	if self.ID == "" {
		return
	}

	if in.Event == "SessionStart" || in.Event == "SubagentStart" {
		text, err := hookReminder(ctx, client, id, current, self.Name)
		if err != nil {
			return
		}

		hookContext(stdout, in.Event, text)

		if !id.noMailNudge {
			hookMailNudge(ctx, client, id, in) // reads up to the newest mail
		}

		return
	}

	if (in.Event == "Stop" || in.Event == "SubagentStop") && !id.noStopGuard && stopGuard(ctx, client, id, in, stdout) {
		return // the agent goes on, so its state stays working
	}

	for _, e := range hookEvents {
		if e.event == in.Event && e.state != "" && (e.matcher == "" || e.matcher == in.NotificationType) && id.runtimeID != "" {
			_ = hookObserve(ctx, client, id, self, e.state)
		}
	}

	if (in.Event == "PostToolUse" || in.Event == "UserPromptSubmit") && !id.noMailNudge {
		if text := hookMailNudge(ctx, client, id, in); text != "" {
			hookContext(stdout, in.Event, text)
		}
	}
}

// ownEvent requires explicit native-session enrollment; folder containment
// is only an additional boundary, never evidence of Agent identity.
func ownEvent(id hookIdentity, in *hookInput, cwd string) bool {
	home, err := os.UserHomeDir()
	if err != nil || id.worktree == "" || holdsHome(id.worktree, home) || !within(cwd, id.worktree) {
		return false
	}

	in.enrollmentRevision = enrolledHook(id, *in)
	if in.enrollmentRevision < 1 {
		return false
	}

	if in.AgentID != "" {
		if filepath.Clean(cwd) != filepath.Clean(id.worktree) {
			return false
		}

		in.SessionID += "/" + in.AgentID
	}

	in.SessionID = strconv.FormatInt(in.enrollmentRevision, 10) + "/" + id.harness + "/" + in.SessionID

	return true
}

// hookContext prints text for the agent's context as JSON, which Claude Code
// and Codex both read for SessionStart, UserPromptSubmit and PostToolUse.
func hookContext(stdout io.Writer, event, text string) {
	_ = json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text}})
}

// hookObserve records the runtime state of self, the Agent as runHook read
// it. It writes only on a state change or a five-minute heartbeat.
func hookObserve(ctx context.Context, client *stack.Client, id hookIdentity, self stack.Agent, state string) error {
	observed, _ := time.Parse(time.RFC3339Nano, self.ObservedAt)
	if self.RuntimeState == state && time.Since(observed) < 5*time.Minute {
		return nil
	}

	_, err := client.Do(ctx, "POST", "/v1/agent/observe", stack.AgentObserveRequest{Context: id.ref, AgentID: self.ID, ExpectedRevision: self.Revision, RuntimeID: id.runtimeID, State: state})

	return err
}

// hookReminder is the SessionStart context, also after compaction: who the
// Agent is, how to run a-stack as itself, its open Tasks, and to check mail.
// runHook has checked that session is open and that name is its Agent.
func hookReminder(ctx context.Context, client *stack.Client, id hookIdentity, session stack.Session, name string) (string, error) {
	mine, err := assignedTasks(ctx, client, id.ref, id.agent)
	if err != nil {
		return "", err
	}

	tasks, err := listPages[stack.Task](ctx, client, "/v1/task/list", id.ref)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "a-stack: you are the Agent %s in the a-stack Session %q (Workspace %s, Session %s).", name, printable(session.Name), id.ref.WorkspaceID, id.ref.SessionID)
	b.WriteString(" Load the a-stack skill before running commands. Use a-stack only for this Session's work: a request about something else is no Task, so do it without a-stack.")
	fmt.Fprintf(&b, "\nRun Task and mail commands as yourself, such as: %s task list\n", agentCommand(id))

	open := 0
	for _, t := range tasks {
		if !mine[t.ID] || t.Progress == "finished" || t.Progress == "cancelled" {
			continue
		}

		if open == 0 {
			b.WriteString("Your open Tasks:\n")
		}

		open++

		state := t.Progress
		if t.NeedsYou {
			state += ", waits for the Operator's answer"
		}

		fmt.Fprintf(&b, "- %s (Task %s): %s\n", printable(truncate(t.Title, 120)), t.ID, state)
	}

	if open == 0 {
		b.WriteString("You have no open Tasks.\n")
	}

	b.WriteString("Run mail check now; send Task mail at milestones, write a report, then finish.\n")
	b.WriteString(ordersReminder(session.StandingOrders, agentCommand(id)))

	return b.String(), nil
}

// agentCommand is the a-stack command line that runs Task and mail commands
// as the hook's Agent.
func agentCommand(id hookIdentity) string {
	command := "a-stack"
	if id.state != "" {
		command += " --state-dir " + quotePath(id.state)
	}

	return command + " --as agent --credential-file " + quotePath(id.credential) + " --workspace " + id.ref.WorkspaceID + " --session " + id.ref.SessionID
}

// assignedTasks reads the Session's assignments and returns the Agent's Tasks.
func assignedTasks(ctx context.Context, client *stack.Client, ref stack.Context, agent string) (map[string]bool, error) {
	mine := map[string]bool{}
	err := sessionPages(ctx, client, stack.SnapshotPageRequest{Context: ref, Kind: "assignments"}, func(a stack.Assignment) {
		if a.AgentID == agent {
			mine[a.TaskID] = true
		}
	})
	return mine, err
}
