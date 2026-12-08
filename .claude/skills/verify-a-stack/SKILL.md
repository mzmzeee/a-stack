---
name: verify-a-stack
description: Build a-stack from this checkout, start a disposable isolated a-stack service, and drive it the way a user and their Agents do (CLI Tasks and Task mail, Claude Code hooks, the `a-stack mcp` stdio server, the browser view), capturing evidence. Use to prove a CLI, hook, MCP or view change works in the real binary, not only in `go test`.
---

# Verify a-stack

a-stack is one Go binary: `a-stack serve` is a local HTTP service over one SQLite file, and every other command is a client of it. Users and Agents touch it through the CLI, the hook commands their harness runs, the `a-stack mcp` stdio server and the read-only browser view. This skill drives all four against a throwaway service with `scripts/control.sh`.

Use only the disposable service and data.

- Do not use `~/.local/state/a-stack`, `~/.local/state/a-stack-agents`, `~/.claude/settings.json`, `~/.codex` or an installed `a-stack` on `PATH`.
- Do not run `a-stack service install|uninstall`, `a-stack update`, `skill install`, `completion install`, `hook install` without `--project`, or `serve --share`. They change the user's machine, not the run.
- Run the binary only through `control.sh run` or `control.sh hook`. They start it with `env -i`, a throwaway `HOME`, `XDG_*`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`, `OPENCODE_CONFIG_DIR` and `TMPDIR` inside the run dir, the same isolation as `cmd/a-stack/scenarios_test.go`.

Each run has its own directory, state and loopback port. Keep one `VERIFY_RUN` per shell and run one step at a time in that shell.

## Launch

Requires Linux 5.3 or later, Go 1.27 with cgo, Bash, Python 3.9 or later and `jq`. Make sure Go is on `PATH`. From the repo root:

```bash
C=.claude/skills/verify-a-stack/scripts/control.sh
launch=$($C up) &&
  eval "$launch" &&
  $C doctor &&
  $C seed &&
  source "$VERIFY_RUN/run.env"
```

`up` builds into a private run directory under `${TMPDIR:-/tmp}`, starts `serve --state-dir $STATE --listen 127.0.0.1:0` in its own process group and waits for `a-stack health`. If launch fails, `up` removes the run directory and keeps the evidence.

`seed` stores the IDs in `$VERIFY_RUN/run.env`. Credentials are in `$VERIFY_RUN/credentials/{orch,worker}.json`; pass the short name to `--as`.

## Doctor

`$C doctor` is read-only. It checks that the run dir is private, the state dir is not the user default, the recorded serve PID is our binary on our state dir, `health` answers, the service version equals this build's `version`, the database ID did not change since `up`, and `service.json` names a `127.0.0.1` URL. Run it first and whenever something looks off. A `FAIL` line means do not drive this instance: run `$C down` and `up` again.

## Drive

```bash
$C run LABEL [--as orch|worker] [--stdin FILE] [--expect-fail] -- ARGS...
$C hook LABEL EVENT NATIVE_SESSION_ID
```

`run` executes the recipe commands in `$PROJECT` with `--state-dir $STATE --json`. Pass `--no-browser` to `open` and `--project` to `hook install`. Use absolute paths inside `$VERIFY_RUN` for input files, output files and project paths. Use `--as orch` or `--as worker` for an Agent. Operator commands that act on a Session need `--workspace $WS --session $SESSION`.

A nonzero exit stops the helper unless you pass `--expect-fail`. With `--expect-fail`, check the error code and message to confirm that the command refused for the expected reason.

`hook` reads the command that `hook install --project --claude` wrote for EVENT in `$PROJECT/.claude/settings.local.json`, and runs it with `sh -c` and a Claude Code event JSON (`hook_event_name`, `cwd`, `session_id`, `tool_name`) on stdin, as Claude Code does.

For a command that needs `--operation-id`, use a new ID of 8 to 128 letters, digits, underscores or hyphens. When a command needs `--expected-revision`, read the current revision from the previous receipt or a new read. See [the feature recipes](features/README.md).

## Evidence

Evidence lives outside the repo and outside the run dir, at `~/.local/state/verify-a-stack/<YYYYMMDD-HHMMSS-PID>/` (set `VERIFY_EVIDENCE_ROOT` to move the parent):

- `revision` and `build-status`: HEAD and any local changes before the build. An empty `build-status` means the checkout was clean.
- `health.json`, `serve.stdout`, `serve.stderr`: the service at start.
- `steps/NN-LABEL.{cmd,stdin,stdout,stderr,exit}`: every `run` and `hook` step in order. `.cmd` shows the run dir as `$VERIFY_RUN`.
- Anything else you save into `$EVIDENCE`, such as `agent-browser` screenshots.

Proof standards:

- Drive the user path: CLI commands, the installed hook command, the MCP stdio server, the view link. Not `internal/stack` calls, not the HTTP API with hand-made headers, not test helpers.
- Capture the action and the resulting state: after each change, read it back from a second view (`task show` as another actor, `mail read`, the browser view, `hook status`).
- Prove side effects: the hook settings file written in `$PROJECT/.claude`, mail visible to the other assignee, a replayed operation ID returning the original receipt.
- Prove a refusal too where the feature has one (`--expect-fail`): a non-assignee sending mail, a worker creating a Task over MCP.
- The evidence holds the disposable run's credential paths and one-time view URLs. They die with `down`, but do not paste them into PRs or chat.

## Cleanup

```bash
cleanup=$($C down) && eval "$cleanup"
```

`down` checks the recorded process start time, executable and arguments. It sends SIGTERM through a Linux process descriptor and waits up to 10 seconds before sending SIGKILL through the same descriptor. It removes the private run directory and keeps `$EVIDENCE`. Run `down` after each recipe, including a failed recipe. If you ran the browser recipe, close the browser session that it opened.

## Helpers

- `scripts/control.sh up|doctor|seed|run|hook|env|down`: everything above. `env` prints the run's `run.env`.
