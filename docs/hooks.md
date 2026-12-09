# Agent hooks

Claude Code, Codex, Pi and OpenCode can run a command on events in an agent's session; Pi does it through an a-stack extension and OpenCode through an a-stack plugin. `a-stack hook install` adds such hooks for one Agent. They do four things:

- When a session starts, resumes, is cleared or is compacted, the agent gets a short reminder in its context: its a-stack name and Session, how to run a-stack as itself, its open Tasks with their status, to load the `a-stack` skill before running commands and then run `mail check`, and the Workspace's [standing orders](lifecycle.md#standing-orders) (the first 8 lines, and the command for the rest). So the agent keeps the a-stack protocol after a compaction.
- The Agent's runtime state in the Operator's view follows the agent: `working` when you send a prompt and after each tool call, `blocked` when it waits for a permission or an input dialog, and `idle` when it stops.
- The [Stop guard](#stop-guard) keeps the agent from stopping once while a Task that it set `working` has no report.
- The [Task mail nudge](#task-mail-nudge) tells the agent when another assignee wrote Task mail, at most every 30 seconds for normal mail, or at the next eligible boundary for urgent mail.

## Enrollment

Hooks act only for a native harness session that you enrolled on this machine. A matching folder does not count. A session that is not enrolled gets no reminder, mail nudge, Stop guard, runtime state or cache files.

With Herdr (Linux and macOS), install the hooks, then run `herdr bind` as the Agent from the hook working folder. A successful bind enrolls the native session that Herdr verified. This works for all four harnesses. For Pi, the native session ID comes from the header of the session file, not its filename.

Without Herdr, install the hooks, then enroll from the Agent's own session:

```sh
a-stack --as agent --credential-file /path/to/02-worker.json hook enroll --claude
# With the Agent's me helper:
me hook enroll --claude
```

Choose `--claude`, `--codex`, `--pi` or `--opencode`. The command reads native metadata only when you ask it to enroll:

| Harness | Native session metadata |
| --- | --- |
| Claude Code | `CLAUDE_CODE_SESSION_ID` in tool subprocesses |
| Codex | `CODEX_THREAD_ID` |
| Pi | `PI_SESSION_ID`, or the header of `PI_SESSION_FILE` |
| OpenCode | `OPENCODE_SESSION_ID`, when supplied by the harness or its shell-env plugin |

Without a harness flag, exactly one session variable must be present. When you start one harness from another, name the harness you mean. Older harness versions and OpenCode installations may not set these values. With missing or ambiguous metadata, the command fails and enrolls nothing. Then use `me hook enroll --opencode --native-session NATIVE_SESSION_ID` with the ID that the harness reports, or bind through Herdr. Never use the a-stack Session ID. The command does not search transcripts, choose an identity by the current folder or install config files.

`hook install --claude --native-session NATIVE_SESSION_ID` installs and enrolls in one command. You can install without enrollment, also before you start an Agent; the output then tells the Agent to enroll. While the hooks are silent, the Agent still gets mail with the CLI commands from its brief.

Resume and compaction keep the same native ID and enrollment. A new session, a fork or a replacement must enroll again. Each Agent has one local enrollment at a time; a new one stops the hooks of the previous session. An attach or rebind changes the Agent's identity revision, and the old enrollment stops working. Ordinary runtime observations do not change that revision.

Enrollment is a private local cache file, `enrollment`, next to the Agent's hook cursors. It records the machine marker, credential fingerprint, native session, harness, canonical folder and Agent identity revision. The machine marker is random and is kept in the parent hook cache folder. Keep this cache on this machine; do not sync it to other machines. If you delete it, the hooks stay silent until the Agent enrolls again. Before they act, hooks authenticate and check the current Agent revision and that the Session is open.

`a-stack update` and `update --refresh` add the harness name to recognized released hook commands in the user settings and the current project settings. They keep foreign commands, other settings and linked files. When the refresh changes commands, it prints a one-time migration message; JSON output carries it in `warnings`, also through the updater handoff. Each Agent then runs `me hook enroll` or binds through Herdr. Hooks of a deleted worktree or credential get the harness name too, with no marker, and never stop the refresh of the other hooks in their file. When a linked settings file still holds hooks to upgrade, or the refresh cannot read it, the refresh names the file in a warning: run `hook install` again for each folder whose hooks it holds. `hook enroll` refuses hooks that lack the harness name or use an older form, because such hooks stay silent; it asks for `hook install` or `a-stack update --refresh`. The refresh also saves a private pending-enrollment marker for each Agent credential and hook worktree, so an old updater that drops the JSON warning cannot hide it. Until enrollment succeeds, explicit Agent commands such as `me session inspect`, `me mail check` and `me task show` print one short reminder on stderr each time they run. They do not choose an Agent by the current folder or change the JSON on stdout. Enrollment clears the markers for that credential and worktree, including those of harnesses installed by default and not used; it leaves other worktrees and credentials alone. Hook events never print this reminder.

After a Session share or unshare, installed hook commands point to the new credentials, but the native enrollment does not move with them. Every Agent must bind or enroll again; the old enrollment belongs to the old credential and does not work for the imported Agent.

Use `me hook status` (or `--json`) to see this Agent's recognized hook commands in the user settings, the current project, and the worktrees named in local enrollment or migration records. For each harness and worktree, it shows whether the commands have the harness name, whether the Agent's enrollment is still valid, and whether the current native session matches. Without native metadata, it shows the session as unknown, not as enrolled; to check a session, pass a harness flag and `--native-session ID`. Status needs an Agent credential and a running service. It does not enroll, and it does not check that the harness has loaded or trusted its hooks.

For edited commands, renamed binaries or settings in other project folders, run `hook install` again with the harness flag, then enroll. Older hooks without the harness name stay silent. Hooks for your home folder or a folder above it are also silent, even if an older release installed them.

## Install

Run the command in the Agent's working folder, with the values from its brief. The brief of `a-stack new --orchestrator` names it for the Orchestrator, and the Orchestrator's briefs name it for each Agent ([orchestrator reference](../skills/a-stack/references/orchestrator.md#4-brief-each-agent)):

```sh
a-stack hook install --credential-file /path/to/02-worker.json \
  --workspace WORKSPACE_ID --session SESSION_ID --name 02-worker \
  --runtime-id RUNTIME_ID
```

- A credential file written by v0.1.5 or later names its Workspace, Session and Agent, so `--workspace`, `--session` and `--name` can be left out: `a-stack hook install --credential-file FILE --runtime-id RUNTIME_ID` is enough. A `--workspace` or `--session` that you give must match the file. For an older file, `hook install` asks the service for the Workspace, Session and Agent of its credential. This works without `--state-dir` too: discovery uses the default state directory, not the working folder.
- `--name` finds the Agent's ID with the service. Instead, `--agent ID` gives the ID and needs no running service.
- `--runtime-id` is the instance ID of the Agent's runtime binding, as in `agent attach --runtime-id`. a-stack records runtime state only for an attached Agent with the same runtime ID. Without `--runtime-id`, the hooks record no runtime state. The reminder, the Stop guard and the Task mail nudge still work. To attach a new Agent first, see [Runtime bindings](lifecycle.md#runtime-bindings).
- `--state-dir` goes into the hook command when you give it.
- `--worktree DIR` is the folder the hooks act in; it defaults to the current folder. The hooks do nothing outside it, even for an enrolled session. Paths are canonicalized, so a symlink alias of the same folder counts; similarly prefixed siblings do not. Install refuses your home folder and the folders above it. `a-stack new` refuses those folders for the same reason.
- `--no-stop-guard` and `--no-mail-nudge` turn off the Stop guard and the Task mail nudge. Both are on by default. Run install again without them to turn them on.

The hook command names the a-stack binary, the credential file path, the Workspace, Session and Agent IDs, the harness, the runtime ID and the folder, all explicitly. It does not use environment variables or the current folder to choose an identity. The credential file stays where it is; the settings hold only its path.

By default the command writes the user settings of Claude Code and Codex. With `--pi` it writes Pi's files, with `--opencode` OpenCode's:

| Harness | User settings | With `--project` |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR/settings.json`) | `.claude/settings.local.json` |
| Codex | `~/.codex/hooks.json` (or `$CODEX_HOME/hooks.json`) | `.codex/hooks.json` |
| Pi | `~/.pi/agent/a-stack-hooks.json` and `~/.pi/agent/extensions/a-stack.ts` (or in `$PI_CODING_AGENT_DIR`) | none |
| OpenCode | `~/.config/opencode/a-stack-hooks.json` and `~/.config/opencode/plugins/a-stack.js` (or in `$XDG_CONFIG_HOME/opencode`, or in `$OPENCODE_CONFIG_DIR`) | none |

`--claude`, `--codex`, `--pi` or `--opencode` writes only those you name; `--pi` or `--opencode` alone leaves Claude Code and Codex out. With `--project` the files are in the current folder. For Claude Code that is `settings.local.json`, which is not meant to be committed, because the hooks name a private credential path. Codex has no such local file: `.codex/hooks.json` holds the same credential path, so add it to `.gitignore`, or install the Codex hooks without `--project`. Several Agents can have hooks in the same user settings and in the same folder, one set per folder and Agent: installing for a second Agent in a folder keeps the first Agent's hooks there. Installing again for the same Agent replaces only that Agent's hooks. For the shells that run hooks on Windows, and the harnesses that cannot have hooks there, see [On Windows](install.md#on-windows).

The command keeps every other setting and hook in the file. It replaces only the a-stack hooks of the same folder and Agent, so you can run it again after a change. It rewrites the file with sorted top-level keys and event names and two-space indents; every other object keeps its key order, and the values it does not change keep their escapes. Uninstall leaves a file without a-stack hooks as it is. When the file is a link, it writes the file the link points to. It refuses a file that is not a JSON object.

Codex runs a new or changed hook only after you trust it: run `/hooks` in Codex and trust the a-stack hooks. Project hooks in `.codex/` also need a trusted project.

To remove the hooks of the current folder, run `a-stack hook uninstall` (or with `--worktree DIR`), with the same `--project`, `--claude`, `--codex`, `--pi` or `--opencode` as for install. With `--credential-file` or `--agent ID` it removes only that Agent's a-stack hooks for the folder; without either it removes every Agent's a-stack hooks for that folder. It matches the credential path and Agent ID in the installed hook commands, so it works while the service is down. `--name` needs `--credential-file`, because the service resolves the name.

### Pi

Pi has no command hooks, so `hook install --pi` writes two files in Pi's agent folder, `~/.pi/agent` or `$PI_CODING_AGENT_DIR` (an absolute path):

- `a-stack-hooks.json` holds the hook commands, in the same form as Claude Code's settings. Several folders can have hooks in it, one set each.
- `extensions/a-stack.ts` is a small extension that comes with the a-stack binary. On Pi's events it runs those commands with the JSON that Claude Code would send, and passes their output back to Pi. It needs Pi 0.87 or later and `/bin/sh`, so it works on Linux and macOS; on Windows, `hook install --pi` refuses with `invalid_input`.

Pi loads the extension when it starts; in a running Pi, run `/reload`. The reminder goes into the agent's context as a hidden message, and the mail nudge is added to the tool result or to the prompt. When the Stop guard blocks, Pi makes one more model request with the reason as a message. `a-stack update` refreshes the extension automatically if it still matches a known released version. It leaves edited, foreign and linked files alone, and upgrades only recognized released commands in the hook list; see [Enrollment](#enrollment). Use `--no-refresh` to skip this, or `a-stack update --refresh` to refresh without updating the binary; then run `/reload` in Pi. `hook uninstall --pi` removes both files once no folder has hooks left. Another file named `a-stack.ts` in the extensions folder is never changed.

Pi hooks have no `--project`: Pi loads a project's extensions only after you trust the project, and the hook list would put a credential path in it. `a-stack skill install` already gives Pi the skill, in `~/.agents/skills`.

### OpenCode

OpenCode has no command hooks either, so `hook install --opencode` writes two files in OpenCode's global config folder: `$OPENCODE_CONFIG_DIR` when it is set, else `~/.config/opencode` (`$XDG_CONFIG_HOME/opencode` when that is set, also on macOS). The folders must be absolute paths.

- `a-stack-hooks.json` holds the hook commands, in the same form as for Pi.
- `plugins/a-stack.js` is a small plugin that comes with the a-stack binary. It runs those commands with the JSON that Claude Code would send, and passes their output back to OpenCode. It needs OpenCode 1.19 or later and `/bin/sh`, so it works on Linux and macOS; on Windows, `hook install --opencode` refuses with `invalid_input`.

OpenCode loads the plugin when it starts, in its TUI and in `opencode serve` or `opencode run`; restart a running OpenCode after install. The reminder goes into the session's system prompt, and again after a compaction. The mail nudge is added to the tool output, or to the prompt as hidden text. OpenCode cannot block a stop, so when the session goes idle and the Stop guard blocks, the plugin starts one new turn with the reason as the prompt, with the same agent and model. It does not do that after an error or after you abort the turn. A subagent's session gets no reminder, nudge or Stop guard; its permission questions still record `blocked`. When the plugin cannot ask OpenCode whether a session is a subagent's, it skips the session the same way, until OpenCode reports a change to the session. `opencode run` ends at the first idle, so there the Stop guard's turn may not run. `a-stack update` refreshes the plugin automatically if it still matches a known released version. It leaves edited, foreign and linked files alone, and upgrades only recognized released commands in the hook list; see [Enrollment](#enrollment). Use `--no-refresh` to skip this, or `a-stack update --refresh` to refresh without updating the binary; then restart OpenCode. `hook uninstall --opencode` removes both files once no folder has hooks left. Another file named `a-stack.js` in the plugins folder is never changed.

OpenCode hooks have no `--project`: the hook list would put a credential path in the project's `.opencode` folder. `a-stack skill install` already gives OpenCode the skill, in `~/.agents/skills`.

Cursor CLI and GitHub Copilot CLI also read Claude Code's settings files: Cursor the user's `~/.claude/settings.json`, Copilot a project's `.claude/settings.json` and `.claude/settings.local.json`. a-stack does not support them yet, so the hooks there may do nothing or misfire; Copilot, for example, would record `blocked` before each tool call.

## Events

| Event | Pi event | OpenCode | What the hook does |
| --- | --- | --- | --- |
| `SessionStart` | `session_start`, `session_compact` | first request of a session, `session.compacted` | Prints the reminder as `hookSpecificOutput.additionalContext` JSON. The harnesses add it to the agent's context. It tells the agent to do requests about other work without a-stack. In a closed Session it prints nothing. Starts the Task mail nudge's cursor file. |
| `UserPromptSubmit`, `PostToolUse` | `before_agent_start`, `tool_result` | `chat.message`, `tool.execute.after` | Records `working`. Runs the Task mail nudge. |
| `PermissionRequest` | `ui_prompt_start` | `permission.asked`, `question.asked` | Records `blocked`. The hook makes no permission decision. |
| `Notification` with `elicitation_dialog` (Claude Code only) | | | Records `blocked`. |
| `Stop` | `agent_before_settle` | `session.idle` | Runs the Stop guard. When the guard does not block, records `idle`. |
| `SubagentStart` (Claude Code only) | | | Prints the reminder for a [subagent](#claude-code-subagents) of the Agent's own. |
| `SubagentStop` (Claude Code only) | | | Runs the Stop guard for such a subagent. When the guard does not block, records `idle`. |

Every enrolled hook checks the open Session and current Agent identity revision before any cache or state write. A state hook writes only when the state changes. The harness gives each hook 5 seconds, and the hook stops itself after 2. On any error, also when the service is down, the hook prints nothing and exits with 0, so it never stops or slows the agent. `a-stack hook` itself reads the event as JSON on stdin; the harness runs it, not you.

### Claude Code subagents

A Claude Code subagent's hook input names the parent's session, its own folder as `cwd`, and its `agent_id`. Measured with Claude Code 2.1.310: a subagent started with `isolation: "worktree"` reports its new worktree, `.claude/worktrees/agent-ID` below the parent's folder, and a subagent without it reports the parent's folder, also after a `cd` in its shell. So a subagent's events, `SubagentStart`, its tool calls and `SubagentStop`, reach the hooks of every folder that holds its own.

An event with `agent_id` counts only when that exact parent-session/subagent pair was explicitly enrolled, and only in the exact enrolled folder. To enroll one, use `hook install --claude --native-session PARENT_SESSION_ID --native-agent SUBAGENT_ID`. Parent enrollment never enrolls its subagents. A parent visiting the worker's folder never becomes the worker. Each enrolled subagent still has its own cursor and Stop guard marker.

Claude Code reads hooks when a session starts, for the session and its subagents: hooks added during a session ran only after `claude --continue`. A worktree that Claude Code makes for a subagent is new, so no hooks were installed for it at that time. In practice a Claude Code subagent gets no a-stack hooks of its own, and the rule above keeps the parent's hooks from acting for it. `SubagentStart` and `SubagentStop` count for a subagent whose worktree had hooks when the parent session started or resumed.

## Stop guard

When the agent stops, the hook reads the Agent's Tasks. It blocks the stop when one of them is `working`, this Agent set it to `working`, it does not wait for the Operator's answer, and it has no report written since. A report written earlier, before the Task was set to `working` again, does not count. The other assignees of the Task, such as a helper or an Orchestrator that follows it, can stop. In a closed Session the guard never blocks.

The agent gets a reason that names the Task and gives the ways out as whole commands, with the Task's revision and operation IDs, and goes on:

```text
a-stack: your Task "Build the parser" (Task TASK_ID) is still working and has no report since you set it working. Before you stop, do one of these, with your own text:
1. Report and finish:
a-stack --as agent --credential-file '/path/to/02-worker.json' --workspace WORKSPACE_ID --session SESSION_ID task report --task TASK_ID --report 'What you did, and where' --expected-revision 5 --operation-id guard-TASK_ID_ST-5-report
a-stack --as agent … task status --task TASK_ID --progress finished --summary 'What you did' --expected-revision 6 --operation-id guard-TASK_ID_ST-6-finish
2. Wait:
a-stack --as agent … task status --task TASK_ID --progress waiting --reason 'What it waits for' --expected-revision 5 --operation-id guard-TASK_ID_ST-5-wait
```

When other Agents share the Task, the reason adds: read its report with `task show` before you replace it, and if only your part is done, say so with `mail send` and leave the Task working.

The guard blocks at most once in a row. When the agent stops again right after, the harness sets `stop_hook_active`. The hook also leaves a marker file next to the [mail nudge's cursor file](#task-mail-nudge), `HASH.stop`, so that the next stop passes also in a harness that does not send the flag. The guard lets the agent stop when the service is down, a read fails or the 2 seconds run out. A blocked stop records no `idle`.

The hook prints `{"decision":"block","reason":"..."}`, the same for Claude Code and Codex. Claude Code shows the reason as Stop hook feedback; Codex continues the turn with the reason as a new prompt; the Pi extension adds it as a message for one more model request; the OpenCode plugin sends it as a new prompt.

The guard costs two reads at each stop: the assignments and the Task list. A working Task whose latest change is not its status change also costs a read of its history, to find who set it working. A block costs one more read, to check that the Session is open.

## Task mail nudge

After a tool call, the hook checks the Agent's normal Task mail at most once every 30 seconds per harness session. A human prompt checks immediately, even inside that interval, and adds one line such as `5 new a-stack mails, run your mail check`. The count covers the bounded page fetched, not necessarily the whole backlog. It includes no Task titles or message bodies. When urgent mail arrives at the same prompt, the hook shows the urgent nudge and the normal-mail count together. Repeated prompts do not repeat mail already surfaced by that hook.

This is how a `herdr bind --notices hook` Agent learns about mail without typed pane notices. The Orchestrator uses this mode by default. Its hooks must be enrolled; without hooks it must check mail itself.

When a tool-result check finds mail from another assignee, the agent gets this in its context:

```text
a-stack: New Task mail on "Build the parser"; run your own mail check (load the a-stack skill first if you have not in this session).
```

The note names only the Task titles: no sender and no mail text. The agent then reads the mail as usual, with its own `mail check --cursor-file`.

The hook keeps its own mail cursor file, so it never moves the Agent's cursor file. There is one per Agent and harness session: `~/.cache/a-stack/hooks/AGENT_ID/HASH.json` (below `$XDG_CACHE_HOME` when set; on macOS below `~/Library/Caches`; on Windows `%LOCALAPPDATA%\a-stack-hooks\AGENT_ID\HASH.json`), where `HASH` comes from the Agent identity revision, harness and native session ID (plus subagent ID, when enrolled). The folder has mode 0700 and the files 0600. The hook removes files unused for 7 days. Deleting the folder is safe.

- For normal mail, at `SessionStart`, or at the first tool check of a harness session, the hook reads up to the newest message and says nothing about earlier mail. The reminder already says to run `mail check`. When this first check runs out of time on a long backlog, it keeps its place in `HASH.first.json`, and the next hook run goes on from there, still without a note.
- Each normal check moves the cursor past the messages it saw, so the hook names a normal message once. It skips urgent messages, which have their own high-water marks. Mail the Agent sent itself is skipped.
- Of two hook runs of the same Agent at once, one checks and the other skips the check.
- When the normal check fails, the hook waits 30 seconds before it checks again. When the cursor file is broken or a cursor no longer fits, it starts again at the newest message.

Hook peeks do not re-arm Herdr notices and do not create acknowledgements.

### Urgent mail

`mail send --urgent` and `mail reply --urgent` bypass only the normal scan's throttle. Each eligible `PostToolUse` or `UserPromptSubmit` boundary polls body-free urgent references, under the same lock. It keeps separate high-water marks in `HASH.urgent.json`, including overdue ACK reminders. A successful poll covers at most 100 assigned Tasks; larger assignment sets continue on subsequent boundaries. Normal scans cannot consume urgent references, and urgent scans never move the normal or Agent-owned cursor. First catch-up does not discard urgent mail. Rejoining restores history, not old urgent wake attempts.

One fixed note covers each new batch, with no Task titles, senders or message bodies:

```text
a-stack: Urgent Task mail; run your own mail check now (load the a-stack skill first if you have not in this session).
```

The note is under 128 bytes. The existing 2-second deadline remains fail-open. A failed poll leaves the urgent marks unchanged. After share or unshare changes the database, Workspace or credential, the hook resets its urgent cursor and silently catches up to the current position, then resumes urgent-mail and overdue-ACK nudges. This reset does not move the Agent's own mail cursor. Urgency requires installed, enabled and enrolled mail hooks; `hook status` exposes `urgent_mail` for the checked native session. It cannot prove that the harness loaded or trusted those hooks. `--no-mail-nudge` disables both priorities.

This is the next eligible boundary after a successful poll, not an interrupt or a wall-clock guarantee. A foreground tool or a whole batch of tools can delay it. Claude Code's `PostToolUse` covers successful tools; Codex covers local tools, not hosted tools. Pi and OpenCode use their existing tool-result adapters. No-tools responses and idle panes have no tool-result boundary. Herdr delivery, permission-dialog safety and its one-pending-notice rule are unchanged. The Agent must fetch its authorized mail; the nudge is not proof of understanding or compliance.

Enrollment adds an open-Session read and an Agent-list read before acting. A mail note costs one more read for each Task with new mail. Unenrolled sessions make no service requests.

Claude Code, Codex, the Pi extension and the OpenCode plugin take the note as `hookSpecificOutput.additionalContext`. Codex runs `PostToolUse` only for its local tools, not for hosted tools such as web search.
