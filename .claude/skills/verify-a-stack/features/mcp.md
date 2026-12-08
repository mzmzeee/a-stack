# MCP server

`a-stack mcp --credential-file FILE` is a stdio MCP server that acts as one Agent. An MCP client such as Claude Code or Codex launches it and calls Task and mail tools instead of shell commands, with the same permissions as the CLI.

## Sub-features

- `mcp-handshake` answers `initialize` with a supported protocol version.
- `mcp-tools` lists 15 tools with input schemas.
- `mcp-task-list` returns the Agent's Tasks in a `{"data":...}` envelope.
- `mcp-mail-send` sends Task mail that the other assignee reads through the CLI.
- `mcp-permission` returns `isError:true` with `forbidden` for an Orchestrator-only tool.

## How to get to it (user POV)

- The user adds `a-stack mcp --credential-file FILE` to the MCP client config (`claude mcp add --transport stdio ...`); the client launches it and talks newline-delimited JSON-RPC on stdin and stdout.

## Driving it with control.sh

Preconditions:

- Baseline state from [README.md](./README.md), `run.env` sourced.
- A Task `$M` assigned to `01-orchestrator` and `02-worker`, as in the first step of [mail.md](./mail.md).

- **Script the client.** Write the requests as one JSON object per line: `initialize` (`protocolVersion` `2025-06-18`), `notifications/initialized`, `tools/list`, `tools/call task_list {}`, `tools/call mail_send {"task_id":"$M","operation_id":"verify-mcp-mail-1","body":"Sent over MCP to @01-orchestrator"}` and `tools/call task_create {"operation_id":"verify-mcp-forbidden","title":"Worker cannot create"}`, with ids 1–5 on the requests. Save it as `$VERIFY_RUN/tmp/mcp.jsonl`.
- **Run the server as the worker.** Run `$C run mcp-session --as worker --stdin $VERIFY_RUN/tmp/mcp.jsonl -- mcp > $VERIFY_RUN/tmp/mcp.out`. Exit `0` when stdin closes; the step's `.stdin` and `.stdout` hold the full exchange.
- **Handshake and tools.** Run `jq -c '{id, proto: .result.protocolVersion, ntools: (.result.tools|length?)}' $VERIFY_RUN/tmp/mcp.out`. id 1 has `2025-06-18`; id 2 has 15 tools.
- **Calls.** Run `jq -c '{id, err: .result.isError, text: .result.content[0].text?}' $VERIFY_RUN/tmp/mcp.out`. id 3 and 4 have `err:false` and `{"data":...}` text; id 4 has `"outcome":"sent"`. id 5 has `err:true` and `forbidden` with `current Session Orchestrator required`.
- **Second view.** Run `$C run mail-read-orch --as orch -- mail read --task $M | jq -c '[.data.messages[].body]'`. The list holds `Sent over MCP to @01-orchestrator`.

## Gotchas

- Notifications have no `id` and get no response; count responses by id, not by line.
- stdout carries only MCP messages. Startup errors go to stderr and exit nonzero, for example with an Operator credential.
- `control.sh run` appends `--json`, which `mcp` accepts and ignores.
- The server keeps no mail cursor: `mail_check` needs the `cursors` map from the previous answer.
- Each server process is one Agent. Do not reuse one config for two Agents.
