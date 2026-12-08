# Agent hooks

`a-stack hook install` writes hook commands into a harness's settings so the harness reminds the Agent of its Tasks at session start, tells it about new Task mail after tool calls, and blocks one stop while a working Task has no report. A hook acts only for the native session that the Agent enrolled.

## Sub-features

- `hook-install` writes Claude Code hooks into `.claude/settings.local.json` of the project.
- `hook-enroll` binds one native Claude Code session to the Agent.
- `hook-reminder` adds Task context at `SessionStart`.
- `hook-nudge` tells the Agent about new Task mail at `PostToolUse` or `UserPromptSubmit`.
- `hook-stop-guard` blocks the first `Stop` while a working Task has no report, then lets the next one pass.
- `hook-silence` keeps hooks silent for a session that was not enrolled.
- `hook-status` reports installed, tagged and enrolled state.

## How to get to it (user POV)

- The user or Agent runs `a-stack hook install --credential-file FILE --runtime-id ID --project --claude` in the project, then `a-stack hook enroll --claude` from the Agent's session.
- Claude Code then runs the installed command on each event with the event JSON on stdin.
- `a-stack hook status` shows the result.

## Driving it with control.sh

Preconditions:

- Baseline state from [README.md](./README.md), `run.env` sourced.
- A Task `$M` assigned to `01-orchestrator` and `02-worker`, as in the first step of [mail.md](./mail.md).

- **Install.** Run `$C run hook-install -- hook install --credential-file "$VERIFY_RUN/credentials/worker.json" --runtime-id verify-runtime --project --claude`. `data.installed` lists `$PROJECT/.claude/settings.local.json` and `enrollment_required` is `true`. Run `jq '.hooks|keys' "$PROJECT/.claude/settings.local.json"` to see the events, including `SessionStart`, `PostToolUse` and `Stop`. `$VERIFY_RUN/home/.claude` does not exist.
- **Enroll.** Run `$C run hook-enroll --as worker -- hook enroll --claude --native-session verify-claude-1`. `data.enrolled` is `true`.
- **Working Task.** Run `rv=$($C run mail-task-show --as worker -- task show --task $M | jq -r .data.revision)` and `$C run mail-task-working --as worker -- task status --task $M --progress working --expected-revision $rv --operation-id verify-mail-working`.
- **Reminder.** Run `$C hook hook-session-start SessionStart verify-claude-1`. stdout is `hookSpecificOutput.additionalContext` naming `02-worker`, the Session `Verify` and `Verify: mail ... working`.
- **First tool call.** Run `$C hook hook-post-1 PostToolUse verify-claude-1`. It catches up silently, or prints only an urgent-mail note if the worker has unread urgent mail.
- **Nudge.** Send mail as `orch` on `$M` (`$C run mail-nudge-src --as orch -- mail send --task $M --body 'New info for @02-worker' --operation-id verify-mail-2`), then fire `$C hook hook-prompt UserPromptSubmit verify-claude-1`. stdout has `additionalContext` with a count of new a-stack mails and no mail body.
- **Stop guard.** Run `$C hook hook-stop-1 Stop verify-claude-1`. stdout has `"decision":"block"` and a reason that names `Verify: mail` and gives `task report` and `task status` commands. Run `$C hook hook-stop-2 Stop verify-claude-1`. stdout is empty: the guard blocks once in a row.
- **Silence.** Run `$C hook hook-stop-other Stop other-session`. stdout is empty and exit `0`.
- **Status.** Run `$C run hook-status --as worker -- hook status --claude --native-session verify-claude-1 | jq -c '.data.hooks[0]'`. `installed`, `tagged`, `agent_enrolled` and `enrolled` are `true`.

## Gotchas

- Without `--project`, `hook install` writes the user's `~/.claude/settings.json` and `~/.codex/hooks.json`. Only the isolated `HOME` of `control.sh` keeps that safe; still always pass `--project --claude`.
- After a `PostToolUse` check, normal mail is checked at most every 30 s per native session. A `PostToolUse` fired sooner prints nothing. Use `UserPromptSubmit`, which checks at once, or wait 30 s. Do not edit the hook cache to skip the wait.
- Urgent mail, including an Operator answer, bypasses that throttle, so the first `PostToolUse` may print an urgent note.
- On any error, also when the service is down, a hook prints nothing and exits `0`. An empty stdout is a pass only where the recipe expects silence; check `doctor` before trusting it.
- The hook cache is in `$VERIFY_RUN/xdg/cache/a-stack/hooks`, not the user's `~/.cache`.
- Codex, Pi and OpenCode hooks are not in this recipe yet: they need `--codex`, `--pi` or `--opencode` and their own settings files under the isolated `HOME`.
