# a-stack verification map

This directory is the maintained source for verifying the user-facing behavior of a-stack. Read the index before driving the app, then use the matching feature file as the recipe.

## Baseline preconditions

- Launch with `eval "$(.claude/skills/verify-a-stack/scripts/control.sh up)"` from the repo root, so the binary is this checkout's build.
- Run `control.sh doctor` and require only `ok` lines.
- Run `control.sh seed`, then `source "$VERIFY_RUN/run.env"`. The Session `Verify` has `01-orchestrator` (appointed Orchestrator, `--as orch`) and `02-worker` (`--as worker`), and no Tasks.
- Set `C=.claude/skills/verify-a-stack/scripts/control.sh` in the shell.
- Never drive a service that this run did not start, and never the user's default state dir.

## Driving conventions

- Start every recipe from the seeded state unless its preconditions say otherwise.
- Run every a-stack command through `$C run LABEL [--as NAME] -- ARGS`, and every hook event through `$C hook LABEL EVENT SESSION`.
- Give every change a new `--operation-id` and the `--expected-revision` from the previous receipt's `data.revision`.
- Treat commands as literal. Keep quoted names, Agent names and flags unchanged.
- Use the `verify-` prefix for operation IDs and labels that name the step.

## Proof and skip reporting

- The evidence folder is `$EVIDENCE`; each step leaves `.cmd`, `.stdout`, `.stderr` and `.exit` in `$EVIDENCE/steps`.
- Prove a change from a second view: another actor's `task show`, `mail read`, `hook status`, or the browser view.
- Prove the refusal of each feature with `--expect-fail` and its `error.code`.
- Record the feature file and entry point you drove in your report.
- Report an unreachable path with the attempted command and the unmet precondition. Do not report a skipped entry point as verified through a different path.

## Feature entry contract

Each feature file starts with an H1 title and one paragraph describing the user-visible behavior. It then uses exactly four H2 sections in this order.

1. `Sub-features` lists short IDs with one line for each behavior.
2. `How to get to it (user POV)` lists every user entry point.
3. `Driving it with control.sh` starts with `Preconditions:` and uses labeled bullets that pair each user action with an exact command and observable result.
4. `Gotchas` lists traps that can waste or invalidate a verification run.

Keep implementation details out of the map. Name only user paths, stable handles, required state, commands, and observable proof.

## Features

- [Tasks and Needs you](./tasks.md) covers creating, assigning, starting, asking the Operator, answering, reporting and finishing a Task.
- [Task mail](./mail.md) covers sending with mentions, cursor-based checks, idempotent replay, reading and the assignee-only rule.
- [Agent hooks](./hooks.md) covers project hook install, enrollment, the SessionStart reminder, the mail nudge and the Stop guard.
- [MCP server](./mcp.md) covers `a-stack mcp` over stdio: handshake, tool list, Task and mail tools, and permission errors.
- [Browser view](./browser-view.md) covers the one-time view link and the Now tab.
