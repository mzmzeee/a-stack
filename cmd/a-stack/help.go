package main

import (
	"encoding/json"
	"flag"
	"io"
	"runtime"
	"strings"
)

// helpGroup is one section of the top-level help. Rows name a command, or a
// display text for the Operator shortcuts; the per-command help lists flags
// from acceptedFlags, so it follows the flag validation.
type helpGroup struct {
	title string
	rows  []helpRow
}
type helpRow struct{ command, display, text string }

var helpGroups = []helpGroup{
	{"Start here", []helpRow{
		{"", "(no command)", "Open your last Session; start the service if needed"},
		{"new", "new [NAME]", "Create a Session for this folder and open it"},
		{"", "-r, --resume", "Pick a Session in the terminal and open it"},
		{"open", "", "Open one Session in the browser by its IDs"},
		{"status", "", "Count what needs you, works, waits and finished"},
		{"watch", "", "Print each change and ring on a new Needs you"},
		{"answer", "", "Answer a Needs you question; the Agents get Task mail"},
		{"statusline", "", "Print a status line for Claude Code"},
		{"view revoke", "", "End browser view access: one Session or --all"},
	}},
	{"Agent skill", []helpRow{
		{"skill install", "", "Install the agent skill in ~/.claude and ~/.agents"},
		{"skill uninstall", "", "Remove the agent skill from ~/.claude and ~/.agents"},
		{"hook install", "", "Add a-stack hooks for one Agent to Claude Code and Codex, or Pi or OpenCode"},
		{"hook uninstall", "", "Remove this folder's a-stack hooks, or only this Agent's with a credential"},
		{"hook enroll", "", "Enroll this native harness session as the Agent"},
		{"hook status", "", "Show this Agent’s installed hooks and native-session enrollment"},
		{"hook", "", "Handle one hook event (run by the harness)"},
		{"mcp", "", "Serve Agent tools over MCP stdio (requires an Agent credential)"},
	}},
	{"Tab completion", []helpRow{
		{"completion bash", "", "Print the bash completion script"},
		{"completion zsh", "", "Print the zsh completion script"},
		{"completion fish", "", "Print the fish completion script"},
		{"completion powershell", "", "Print the PowerShell completion script"},
		{"completion install", "", "Install completion for your shell"},
		{"completion uninstall", "", "Remove your shell's completion file"},
	}},
	{"Service", []helpRow{
		{"serve", "", "Run the service in the foreground"},
		{"connect", "connect NAME URL [--code CODE] | list | remove NAME", "Connect and optionally enroll as server owner"},
		{"connect-code", "", "Print a one-time owner code on the server"},
		{"health", "", "Check the running service"},
		{"version", "", "Print the version"},
		{"update", "", "Install the latest release in place of this binary"},
		{"service install", "", "Keep the service running at login and after a crash"},
		{"service uninstall", "", "Stop the service and remove its unit, plist or task"},
		{"service status", "", "Show the service, its state and health"},
		{"storage status", "", "Show database and WAL sizes"},
		{"storage backup", "", "Write a checked backup of the database"},
	}},
	{"Workspaces, Sessions and Agents", []helpRow{
		{"workspace create", "", "Register a project folder as a Workspace"},
		{"workspace list", "", "List Workspaces"},
		{"workspace orders show", "", "Show a Workspace's standing orders"},
		{"workspace orders set", "", "Set the standing orders that every Agent reads (Operator)"},
		{"workspace orders clear", "", "Clear a Workspace's standing orders (Operator)"},
		{"session create", "", "Create a Session in a Workspace"},
		{"session list", "", "List the Sessions of a Workspace"},
		{"session inspect", "", "Show one Session"},
		{"session share", "", "Move this folder's Session to a connected server"},
		{"session unshare", "", "Move a linked Session back to this machine (server owner)"},
		{"session recover-transfer", "", "Recover an exact sealed transfer after stopping its destination (service owner)"},
		{"session link", "session link REMOTE-or-URL SESSION --code CODE", "Link an invited shared Session into this folder"},
		{"session invite", "session invite LOGIN", "Invite a Tailscale login to this Session"},
		{"session export", "", "Export a Session's Tasks and reports, without mail bodies"},
		{"session close", "", "Close a Session"},
		{"session reopen", "", "Reopen a closed Session"},
		{"session appoint", "", "Appoint the Orchestrator of a Session"},
		{"session snapshot", "", "Show a Session's revisions and counts"},
		{"session page", "", "Read one page of a Session collection"},
		{"agent register", "", "Register an Agent and write its credential"},
		{"agent list", "", "List the Agents of a Session"},
		{"agent attach", "", "Bind a running instance to an Agent"},
		{"agent rebind", "", "Replace an Agent's binding or credential"},
		{"agent observe", "", "Record an Agent's runtime state"},
	}},
	{"Tasks", []helpRow{
		{"task create", "", "Create a Task"},
		{"task list", "", "List the Tasks of a Session"},
		{"task show", "", "Show one Task with its texts"},
		{"task edit", "", "Change a Task's title, description or ticket"},
		{"task assign", "", "Assign an Agent to a Task"},
		{"task unassign", "", "Remove an Agent from a Task"},
		{"task status", "", "Set a Task's progress"},
		{"task reopen", "", "Reopen a finished or cancelled Task"},
		{"task archive", "", "Archive a finished or cancelled Task"},
		{"task unarchive", "", "Undo task archive"},
		{"task report", "", "Write a Task's report"},
		{"task history", "", "List a Task's changes"},
		{"task assignees", "", "List a Task's Agents"},
		{"task references", "", "List a Task's file references"},
		{"task claim", "", "Claim relative files or folders; overlaps warn, never block"},
		{"task unclaim", "", "Release Task file claims"},
		{"task claims", "", "Read a Task's claims and overlap warnings"},
		{"task dependencies", "", "List a Task's dependencies"},
		{"task handoff", "", "Print a brief that hands a Task to a fresh Agent"},
		{"task attention set", "", "Ask the Operator a Needs you question"},
		{"task attention resolve", "", "Resolve a Needs you question"},
		{"task reference add", "", "Add a file reference to a Task"},
		{"task reference remove", "", "Remove a file reference"},
		{"dependency add", "", "Make one Task depend on another"},
		{"dependency remove", "", "Remove a dependency"},
		{"dependency history", "", "List the changes of the Task graph"},
	}},
	{"Task mail", []helpRow{
		{"mail send", "", "Send Task mail to the other assignees"},
		{"mail ack", "", "Explicitly acknowledge a message requested from you"},
		{"mail reply", "", "Reply in the original Task, shared with all current assignees"},
		{"mail recipients", "", "List current assignees who can read mail and be mentioned"},
		{"mail read", "", "Read the mail of one Task"},
		{"mail check", "", "Check new mail on all your Tasks"},
		{"mail wait", "", "Wait for addressed mail without advancing your cursor (timeout exit 5)"},
	}},
	{"Herdr", []helpRow{
		{"relay", "", "Run a foreground machine-local notice relay from private config"},
		{"herdr bind", "", "Bind your Agent to its own Herdr pane, or replace a proven stale target"},
		{"herdr focus", "", "Show an Agent's Herdr pane (Operator)"},
	}},
	{"Notices", []helpRow{
		{"notifications status", "", "Show Herdr notice delivery by Agent name and ID"},
		{"notifications drain", "", "Send pending Herdr notices now"},
	}},
}

// stateDirDefault is the default state directory as the help names it.
var stateDirDefault = map[bool]string{false: "~/.local/state/a-stack", true: `%LOCALAPPDATA%\a-stack`}[runtime.GOOS == "windows"]

const helpTail = `Common flags:
  --state-dir DIR          State directory (default ~/.local/state/a-stack)
  --as KIND                Credential kind: operator, agent or browser
  --credential-file FILE   Credential file (default: operator.json)
  --json                   Machine-readable output
  -h, --help               Show help

Examples:
  a-stack new
  a-stack task list --workspace ID --session ID
  a-stack help task create

Run a-stack help <command> or a-stack <command> --help for details.
Docs: https://github.com/mzmzeee/a-stack
`

// requiredFlags marks the flags a command cannot run without. Flags that are
// required wherever a command accepts them are in alwaysRequired.
var (
	alwaysRequired = " operation-id expected-revision "
	requiredFlags  = map[string]string{
		"open": "workspace session", "storage backup": "destination", "mcp": "credential-file",
		"workspace create": "path", "session create": "workspace name",
		"session list": "workspace", "session recover-transfer": "transfer-id destination-stopped", "agent register": "name new-credential-file",
		"workspace orders show": "workspace", "workspace orders set": "workspace", "workspace orders clear": "workspace",
		"session appoint": "agent", "agent attach": "agent", "agent rebind": "agent new-credential-file",
		"agent observe": "agent runtime-id runtime-state", "task assign": "agent", "task unassign": "agent",
		"task claim": "path", "task unclaim": "path", "task create": "title", "task status": "progress", "task reference add": "location",
		"task reference remove": "reference", "dependency add": "from to", "dependency remove": "from to",
		"mail wait": "cursor-file", "mail ack": "message operation-id", "mail reply": "message", "mail recipients": "task",
		"session page": "page-kind", "answer": "question-id", "herdr bind": "agent", "herdr focus": "agent",
	}
)

func flagRequired(command, name string) bool {
	if command == "session invite" {
		return false
	}

	if strings.Contains(alwaysRequired, " "+name+" ") || strings.Contains(" "+requiredFlags[command]+" ", " "+name+" ") {
		return true
	}

	scoped := isTaskCommand(command) || isMailCommand(command) || isNotificationCommand(command) || strings.HasPrefix(command, "agent ") || strings.HasPrefix(command, "session ") || strings.HasPrefix(command, "herdr ")
	switch name {
	case "workspace":
		return scoped && command != "session list"
	case "session":
		return scoped && command != "session list"
	case "task":
		return isTaskCommand(command) && command != "session page" || command == "mail send" || command == "mail read"
	}

	return false
}

func knownCommand(command string) bool {
	for _, g := range helpGroups {
		for _, r := range g.rows {
			if r.command == command && command != "" {
				return true
			}
		}
	}

	return false
}

// writeHelp prints help for the words before --help, or after `help`. With
// --json it prints the machine list of commands and flags, whatever the words.
func writeHelp(fs *flag.FlagSet, words []string, machine bool, stdout io.Writer) error {
	if machine {
		flags := []string{}
		fs.VisitAll(func(f *flag.Flag) {
			if len(f.Name) == 1 {
				flags = append(flags, "-"+f.Name)
			} else {
				flags = append(flags, "--"+f.Name)
			}
		})
		return json.NewEncoder(stdout).Encode(map[string]any{"data": map[string]any{"commands": append([]string{"serve", "open", "version", "health", "storage status", "storage backup", "notifications status", "notifications drain"}, append(append(append(lifecycleCommands, taskCommands...), mailCommands...), "new", "skill install", "skill uninstall", "update", "view revoke", "service install", "service uninstall", "service status", "status", "watch", "hook install", "hook uninstall", "hook", "statusline", "herdr bind", "herdr focus", "completion bash", "completion zsh", "completion fish", "completion powershell", "completion install", "completion uninstall", "mcp", "connect", "hook enroll", "hook status", "connect-code", "relay")...), "flags": flags}})
	}

	command := strings.Join(words, " ")
	var text string
	switch {
	case command == "":
		text = topHelp()
	case knownCommand(command):
		text = commandHelp(fs, command)
	default:
		text = prefixHelp(command)
		if text == "" {
			return invalid("no help for " + short(command) + didYouMean(command) + "; use --help")
		}
	}

	_, err := io.WriteString(stdout, text)

	return err
}

func rowName(r helpRow) string {
	if r.display != "" {
		return r.display
	}

	return r.command
}

func topHelp() string {
	var b strings.Builder
	b.WriteString("Keep an eye on your AI coding agents.\n\nUsage: a-stack <command> [flags]\n")

	for _, g := range helpGroups {
		b.WriteString("\n" + g.title + ":\n")

		for _, r := range g.rows {
			b.WriteString(column(rowName(r), r.text))
		}
	}

	b.WriteString("\n" + strings.Replace(helpTail, "~/.local/state/a-stack", stateDirDefault, 1))

	return b.String()
}

// prefixHelp lists the commands that start with the given words, such as
// `a-stack help task` or `a-stack task attention --help`.
func prefixHelp(prefix string) string {
	var b strings.Builder
	for _, g := range helpGroups {
		for _, r := range g.rows {
			if r.command != "" && strings.HasPrefix(r.command+" ", prefix+" ") {
				b.WriteString(column(r.command, r.text))
			}
		}
	}

	if b.Len() == 0 {
		return ""
	}

	return "Usage: a-stack " + prefix + " <command> [flags]\n\nCommands:\n" + b.String() + "\nRun a-stack help " + prefix + " <command> for its flags.\n"
}

func commandHelp(fs *flag.FlagSet, command string) string {
	text := ""
	for _, g := range helpGroups {
		for _, r := range g.rows {
			if r.command == command && r.command != "" {
				text = r.text
			}
		}
	}

	usage := "a-stack " + command
	if command == "new" {
		usage += " [NAME]"
	}

	accepted := acceptedFlags(command)
	var own, common strings.Builder
	for _, name := range strings.Fields(accepted) {
		label := flagLabel(fs, name)
		if command == "task create" && name == "after" {
			label = "--after ID" // a prerequisite, not a cursor
		}

		if !strings.Contains(commonFlags, " "+name+" ") {
			own.WriteString(column(label, flagText(fs, command, name)))
		}
	}

	for _, name := range strings.Fields(commonFlags) {
		if strings.Contains(accepted, " "+name+" ") {
			common.WriteString(column(flagLabel(fs, name), flagText(fs, command, name)))
		}
	}

	out := text + ".\n\nUsage: " + usage + " [flags]\n"
	if own.Len() > 0 {
		out += "\nFlags:\n" + own.String()
	}

	return out + "\nCommon flags:\n" + common.String()
}

// commonFlags are listed last, in this order, in each command's help.
const commonFlags = " state-dir as credential-file remote json help "

func flagLabel(fs *flag.FlagSet, name string) string {
	switch name {
	case "help":
		return "-h, --help"
	case "resume":
		return "-r, --resume"
	case "version":
		return "--version VERSION"
	}

	label := "--" + name
	if b, ok := fs.Lookup(name).Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
		return label
	}

	if value, ok := flagValues[name]; ok {
		return label + " " + value
	}

	return label + " VALUE"
}

// flagValues names the value of each flag that takes one. A test checks that
// no help shows the fallback VALUE.
var flagValues = map[string]string{
	"harness": "NAME", "native-session": "ID", "native-agent": "ID",
	"remote": "NAME", "transfer-id": "ID",
	"code": "CODE", "config": "FILE", "state-dir": "DIR", "agent-files": "FILE", "credential-file": "FILE", "as": "KIND", "listen": "ADDR", "destination": "FILE", "output": "FILE",
	"herdr-executable": "FILE", "workspace": "ID", "session": "ID", "operation-id": "ID", "path": "DIR",
	"name": "NAME", "orchestrator": "NAME", "agent": "ID", "worktree": "DIR", "new-credential-file": "FILE", "runtime-id": "ID",
	"runtime-file": "FILE", "runtime-state": "STATE", "expected-revision": "N", "limit": "N", "after": "CURSOR",
	"task": "ID", "title": "TEXT", "description": "TEXT", "ticket": "REF", "report": "TEXT", "progress": "STATE",
	"reason": "TEXT", "summary": "TEXT", "question": "TEXT", "question-id": "ID", "text": "TEXT", "note": "TEXT", "location": "PATH",
	"reference-revision": "REV", "reference": "ID", "from": "ID", "to": "ID", "body-file": "FILE",
	"page-kind": "KIND", "read-revision": "N", "known-revision": "N", "body": "TEXT", "ack-from": "NAME", "ack-due": "DURATION", "mention": "NAME", "message": "ID",
	"timeout": "DURATION", "cursor": "CURSOR", "cursor-file": "FILE", "notices": "MODE", "after-task": "TOKEN", "task-limit": "N", "assign": "AGENT", "shell": "SHELL",
}

// hookFlagText is the text of shared flags that mean something else in the
// hook commands.
var hookFlagText = map[string]string{
	"project":         "Use .claude and .codex in the current folder, not in your home folder",
	"name":            "Agent name",
	"credential-file": "The Agent's credential file",
	"agent":           "Agent ID",
}

// commandFlagText is the text of a flag that means something else in one
// command. The key is {command, flag}.
var commandFlagText = map[[2]string]string{
	{"mail wait", "all"}:               "Any new mail on your Tasks, except your own",
	{"mail wait", "cursor-file"}:       "Your mail check cursor file; read without changing it",
	{"session invite", "session"}:      "Session ID; choose explicitly when this folder has several open Sessions",
	{"session invite", "workspace"}:    "Workspace ID; defaults to this folder or the credential context",
	{"session invite", "operation-id"}: "Mutation ID (generated when omitted)",
	{"task create", "after"}:           "Prerequisite Task ID; repeat for more",
	{"workspace orders set", "body"}:   "The standing orders as text",
	{"agent register", "name"}:         "Agent name",
	{"session create", "name"}:         "Session name",
	{"task handoff", "limit"}:          "How many of the latest Task mails to show: 1 to 500 (default 20)",
	{"hook status", "native-session"}:  "Check this native harness session ID; needs a harness flag",
	{"hook status", "native-agent"}:    "Claude Code subagent ID to check with its parent",
}

// harnessDefault is what the harness flags default to in the hook commands
// that read hooks; install and uninstall keep the flag's own text.
var harnessDefault = map[string]string{"hook enroll": "the one harness detected", "hook status": "all harnesses"}

// flagText applies, in order: the hook text, the harness default, the
// command table, then the --body fallback, then the required suffix. A
// later step wins.
func flagText(fs *flag.FlagSet, command, name string) string {
	text := fs.Lookup(name).Usage
	if hook, ok := hookFlagText[name]; ok && isHookCommand(command) {
		text = hook
	}

	if title, ok := harnessTitles[name]; ok && harnessDefault[command] != "" {
		text = title + " (default: " + harnessDefault[command] + ")"
	}

	if override, ok := commandFlagText[[2]string{command, name}]; ok {
		text = override
	} else if name == "body" && command != "mail send" && command != "mail reply" {
		text = "Same as --" + textFlag(command, "")
		if command == "task status" {
			text += ", or --summary with --progress finished"
		}
	}

	switch {
	case !flagRequired(command, name):
	case name == "workspace" || name == "session":
		// With an Agent credential, loadContext and fillContext find them.
		text += " (required with the Operator credential)"
	default:
		text += " (required)"
	}

	return text
}

// column prints an aligned two-column row in at most 80 columns, wrapping
// the text below itself when it is long.
func column(name, text string) string {
	const indent, width = 27, 80
	line := "  " + name
	if len(line) >= indent-1 {
		line += "\n" + strings.Repeat(" ", indent)
	} else {
		line += strings.Repeat(" ", indent-len(line))
	}

	used := indent
	for i, word := range strings.Fields(text) {
		if i > 0 && used+1+len([]rune(word)) > width {
			line += "\n" + strings.Repeat(" ", indent)
			used = indent
		} else if i > 0 {
			line += " "
			used++
		}

		line += word
		used += len([]rune(word))
	}

	return line + "\n"
}
