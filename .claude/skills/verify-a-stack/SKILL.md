---
name: verify-a-stack
description: Build a-stack from this checkout, start a disposable isolated a-stack service, and drive it the way a user and their Agents do (CLI Tasks and Task mail, Claude Code hooks, the `a-stack mcp` stdio server, the browser view), capturing evidence. Use to prove a CLI, hook, MCP or view change works in the real binary, not only in `go test`.
---

# Verify a-stack

a-stack is one Go binary: `a-stack serve` is a local HTTP service over one SQLite file, and every other command is a client of it. Users and Agents touch it through the CLI, the hook commands their harness runs, the `a-stack mcp` stdio server and the read-only browser view. This skill drives all four against a throwaway service with `scripts/control.sh`.

Never drive the user's real service or data. The helper refuses nothing on its own: you keep the rules below.

- Do not use `~/.local/state/a-stack`, `~/.local/state/a-stack-agents`, `~/.claude/settings.json`, `~/.codex` or an installed `a-stack` on `PATH`.
- Do not run `a-stack service install|uninstall`, `a-stack update`, `skill install`, `completion install`, `hook install` without `--project`, or `serve --share`. They change the user's machine, not the run.
- Run the binary only through `control.sh run` or `control.sh hook`. They start it with `env -i`, a throwaway `HOME`, `XDG_*`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `PI_CODING_AGENT_DIR`, `OPENCODE_CONFIG_DIR` and `TMPDIR` inside the run dir, the same isolation as `cmd/a-stack/scenarios_test.go`.

Two runs can go side by side: each has its own run dir, state dir and free port (`--listen 127.0.0.1:0`). Keep one `VERIFY_RUN` per shell.

## Launch

Needs Go 1.27 with cgo (on this host: `export PATH="$(dirname "$(mise which go)"):$PATH"`), bash and `jq`. From the repo root:

```bash
C=.claude/skills/verify-a-stack/scripts/control.sh
eval "$($C up)"        # builds ./cmd/a-stack, starts serve, exports VERIFY_RUN
$C doctor              # must print only "ok" lines
$C seed                # Workspace, Session "Verify", 01-orchestrator (appointed), 02-worker
source "$VERIFY_RUN/run.env"   # BIN STATE PROJECT EVIDENCE WS SESSION ORCH_ID WORKER_ID
```

`up` builds into `$VERIFY_RUN/bin/a-stack` (about 1 minute cold, seconds with a warm Go cache), creates the private run dir `${TMPDIR:-/tmp}/verify-a-stack.XXXXXX`, starts `serve --state-dir $STATE --listen 127.0.0.1:0` in its own process group and waits until `a-stack health` answers on that state dir. Ready means health answered: the schema is migrated and `operator.json` exists. It prints `a-stack up: run=... evidence=... pid=...` on stderr. If it fails, it prints the service's stderr; run `$C down` before you retry.

`seed` stores the IDs in `$VERIFY_RUN/run.env`. Credentials are in `$VERIFY_RUN/credentials/{orch,worker}.json`; pass the short name to `--as`.

## Doctor

`$C doctor` is read-only. It checks that the run dir is private, the state dir is not the user default, the recorded serve PID is our binary on our state dir, `health` answers, the service version equals this build's `version`, the database ID did not change since `up`, and `service.json` names a `127.0.0.1` URL. Run it first and whenever something looks off. A `FAIL` line means do not drive this instance: run `$C down` and `up` again.

## Drive

```bash
$C run LABEL [--as orch|worker] [--stdin FILE] [--expect-fail] -- ARGS...
$C hook LABEL EVENT NATIVE_SESSION_ID
```

`run` executes `a-stack ARGS --state-dir $STATE --json` in `$PROJECT` (adding `--as agent --credential-file ...` with `--as`), prints stdout and stderr, and records the step. Without `--as` it acts as the Operator, so Operator commands need `--workspace $WS --session $SESSION`. A nonzero exit stops the helper unless you pass `--expect-fail`, which instead fails when the command succeeds. Read values from stdout with `jq`, for example `| jq -r .data.revision`.

`hook` reads the command that `hook install --project --claude` wrote for EVENT in `$PROJECT/.claude/settings.local.json`, and runs it with `sh -c` and a Claude Code event JSON (`hook_event_name`, `cwd`, `session_id`, `tool_name`) on stdin, as Claude Code does.

Every change needs a new `--operation-id` (8–128 letters, digits, `_`, `-`) and the latest `--expected-revision`; take it from the previous receipt's `data.revision`, not from a guess. Feature recipes are in [features/README.md](features/README.md).

## Evidence

Evidence lives outside the repo and outside the run dir, at `~/.local/state/verify-a-stack/<YYYYMMDD-HHMMSS-PID>/` (set `VERIFY_EVIDENCE_ROOT` to move the parent):

- `revision`: the commit that was built.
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
eval "$($C down)"
```

`down` sends SIGTERM to the recorded serve PID only after `ps` shows it is `$BIN serve --state-dir $STATE`, waits up to 10 s, then SIGKILLs that PID, and deletes only a run dir named `verify-a-stack.*`. It keeps `$EVIDENCE` and prints its path. Close any `agent-browser --session verify-a-stack` you opened. Never `pkill a-stack`: the user's own service has the same name. Run `down` after every failed attempt too, then check `ls -d ${TMPDIR:-/tmp}/verify-a-stack.*` is empty of your runs.

## Helpers

- `scripts/control.sh up|doctor|seed|run|hook|env|down`: everything above. `env` prints the run's `run.env`.
