# Task mail

Assignees of a Task send each other Task mail with `@name` mentions, check only new mail through a cursor file, read the whole thread, and get the original receipt when they resend with the same operation ID. Non-assignees cannot send or read.

## Sub-features

- `mail-send` sends a message with a mention of a current assignee.
- `mail-check` returns only messages after the cursor and moves the cursor.
- `mail-replay` returns the original receipt for a repeated operation ID.
- `mail-read` shows the whole thread to each assignee.
- `mail-permission` refuses mail from a non-assignee.

## How to get to it (user POV)

- Agents run `a-stack mail send|check|read` with their credential file.
- MCP clients call `mail_send`, `mail_check` and `mail_read`; see [mcp.md](./mcp.md).
- The browser view shows the thread under Task mail in the Task details.

## Driving it with control.sh

Preconditions:

- Baseline state from [README.md](./README.md), `run.env` sourced.

- **Shared Task.** The Orchestrator assigns itself so it may take part. Run `M=$($C run mail-task --as orch -- task create --title 'Verify: mail' --assign 01-orchestrator --assign 02-worker --operation-id verify-mail-task | jq -r .data.resource_id)`.
- **Prime the cursor.** Run `$C run mail-cursor-start --as worker -- mail check --cursor-file "$VERIFY_RUN/tmp/worker-mail.json"`. Exit `0` and the cursor file exists.
- **Send.** Run `$C run mail-send --as orch -- mail send --task $M --body 'Ping @02-worker: callback is /auth/callback' --operation-id verify-mail-1`. Outcome `sent` with a `resource_id`.
- **Replay.** Run the same command again with label `mail-send-replay`. The `resource_id` equals the first one; nothing new is stored.
- **Check new.** Run `$C run mail-check-new --as worker -- mail check --cursor-file "$VERIFY_RUN/tmp/worker-mail.json" | jq -c '[.data.tasks[].messages[] | {sender_name, body, mention_ids}]'`. One message from `01-orchestrator`, and `mention_ids` holds `$WORKER_ID`.
- **Check again.** Run the check again with label `mail-check-again`. `[.data.tasks[].messages[]] | length` is `0`.
- **Read thread.** Run `$C run mail-read --as worker -- mail read --task $M | jq -c '[.data.messages[].body]'`. The list holds the one body exactly once.
- **Refusal.** Run `P=$($C run mail-private-task --as orch -- task create --title 'Verify: private mail' --assign 01-orchestrator --operation-id verify-mail-private | jq -r .data.resource_id)`. Run `$C run mail-outsider-send --as worker --expect-fail -- mail send --task $P --body hi --operation-id verify-mail-outsider` and `$C run mail-outsider-read --as worker --expect-fail -- mail read --task $P`. Both report `forbidden` and `current Task assignee required`.

## Gotchas

- A new cursor file starts at the beginning, so the first check also returns older mail, such as an Operator answer from [tasks.md](./tasks.md). Prime it before the send you want to prove.
- A mention must use the exact name of a current assignee; mentioning someone else fails with `invalid_input`.
- The Orchestrator can read or send mail only on Tasks it is assigned to.
- The Operator sends mail only through `answer`; `mail send` as Operator fails with `forbidden`.
- A replay with the same operation ID but a changed body fails with `operation_conflict`. Use a new ID for new mail.
