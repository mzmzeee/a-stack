# Tasks and Needs you

The Orchestrator creates a Task and assigns an Agent to it; the assignee sets it working, asks the Operator a Needs you question, gets the answer as Task mail, writes a report and finishes the Task, and every change is visible to the Operator.

## Sub-features

- `task-create` creates a Task with an assignee in one step.
- `task-progress` moves a Task through waiting, working and finished.
- `task-question` sets a Needs you question on a Task.
- `task-answer` answers it as the Operator and delivers the answer as Task mail.
- `task-report` stores the assignee's report.
- `task-permission` refuses Task creation by a non-Orchestrator.

## How to get to it (user POV)

- Agents run `a-stack task create|status|attention set|report|show|list` with their credential file.
- The Operator runs `a-stack task show` and `a-stack answer`, or answers in the browser view.
- The same actions exist as MCP tools; see [mcp.md](./mcp.md).

## Driving it with control.sh

Preconditions:

- Baseline state from [README.md](./README.md), `run.env` sourced, no Tasks yet.

- **Create.** The Orchestrator creates a Task for `02-worker`. Run `T=$($C run task-create --as orch -- task create --title 'Verify: task lifecycle' --description 'Prove the task loop' --assign 02-worker --operation-id verify-task-1 | jq -r .data.resource_id)`. The receipt has `"outcome":"created"` and `"revision":2`.
- **List as worker.** Run `$C run task-list --as worker -- task list | jq -c '.data.items[] | {title,progress,unassigned}'`. One item: `Verify: task lifecycle`, `waiting`, `unassigned:false`.
- **Start.** Run `r=$($C run task-working --as worker -- task status --task $T --progress working --expected-revision 2 --operation-id verify-working | jq -r .data.revision)`. `r` is `3`.
- **Ask.** Run `r=$($C run task-ask --as worker -- task attention set --task $T --question 'Ship in next release?' --expected-revision $r --operation-id verify-ask | jq -r .data.revision)`. The Operator's `task show` now has `needs_you:true` and a `question.id`.
- **Answer.** Run `q=$($C run task-show-question -- task show --workspace $WS --session $SESSION --task $T | jq -r .data.question.id)` and `$C run answer -- answer --workspace $WS --session $SESSION --task $T --question-id $q --text 'Yes, ship it.' --operation-id verify-answer`. Outcome `answered`.
- **Answer arrives as mail.** Run `$C run mail-check-answer --as worker -- mail check --cursor-file "$VERIFY_RUN/tmp/worker-cursor.json"`. One message from `Operator` with body `Yes, ship it.` and `priority:"urgent"`.
- **Report and finish.** Run `r=$($C run task-show-worker --as worker -- task show --task $T | jq -r .data.revision)`, then `r=$($C run task-report --as worker -- task report --task $T --report 'Lifecycle verified' --expected-revision $r --operation-id verify-report | jq -r .data.revision)`, then `$C run task-finish --as worker -- task status --task $T --progress finished --summary 'Done' --expected-revision $r --operation-id verify-finish`.
- **Second view.** Run `$C run task-show-final -- task show --workspace $WS --session $SESSION --task $T | jq -c '.data | {progress, report, needs_you, question}'`. Exactly `{"progress":"finished","report":"Lifecycle verified","needs_you":false,"question":null}`.
- **Refusal.** Run `$C run task-create-denied --as worker --expect-fail -- task create --title 'Not mine' --operation-id verify-task-denied`. stderr has `"code":"forbidden"` and `current Session Orchestrator required`.

## Gotchas

- `task create` with `--assign` returns revision 2, not 1. Use the receipt's `data.revision`; a guessed revision fails with `conflict` and `current_revision`.
- `task list` returns `data.items`, not `data.tasks`. `mail check` returns `data.tasks`.
- The answer clears the question and bumps the revision. Read the revision again before `task report`.
- A failed step stays in `$EVIDENCE/steps` with its `.exit`. Do not delete it: say which step failed and why.
