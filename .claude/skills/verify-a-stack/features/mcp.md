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

- **Script the client and run it as the worker.** Exit `0` when stdin closes. The step's `.stdin` and `.stdout` hold the exchange.

  ```bash
  cat > "$VERIFY_RUN/tmp/mcp.jsonl" <<EOF
  {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"verify-a-stack","version":"1"}}}
  {"jsonrpc":"2.0","method":"notifications/initialized"}
  {"jsonrpc":"2.0","id":2,"method":"tools/list"}
  {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"task_list","arguments":{}}}
  {"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"mail_send","arguments":{"task_id":"$M","operation_id":"verify-mcp-mail-1","body":"Sent over MCP to @01-orchestrator"}}}
  {"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"task_create","arguments":{"operation_id":"verify-mcp-forbidden","title":"Worker cannot create"}}}
  EOF
  $C run mcp-session --as worker --stdin "$VERIFY_RUN/tmp/mcp.jsonl" -- mcp > "$VERIFY_RUN/tmp/mcp.out"
  ```

- **Handshake and tools.** Run `jq -c '{id, proto: .result.protocolVersion, ntools: (.result.tools|length?)}' "$VERIFY_RUN/tmp/mcp.out"`. ID 1 has `2025-06-18`. ID 2 has 15 tools.
- **Calls.** Run `jq -c '{id, err: .result.isError, text: .result.content[0].text?}' "$VERIFY_RUN/tmp/mcp.out"`. IDs 3 and 4 have `err:false` and `{"data":...}` text. ID 4 has `"outcome":"sent"`. ID 5 has `err:true` and `forbidden` with `current Session Orchestrator required`.
- **Second view.** Run `$C run mail-read-orch --as orch -- mail read --task $M | jq -c '[.data.messages[].body]'`. The list holds `Sent over MCP to @01-orchestrator`.

## Gotchas

- Notifications have no `id` and get no response; count responses by id, not by line.
- stdout carries only MCP messages. Startup errors go to stderr and exit nonzero, for example with an Operator credential.
- `control.sh run` appends `--json`, which `mcp` accepts and ignores.
- The server keeps no mail cursor: `mail_check` needs the `cursors` map from the previous answer.
- Each server process is one Agent. Do not reuse one config for two Agents.
