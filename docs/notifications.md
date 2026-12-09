# Mention notices

Task mail always works through ordinary mail checks. A mention notice is an optional nudge: when an Agent is mentioned with `@name`, a-stack can tell it through Herdr to check its mail. A notice is separate from reading mail, from Task progress and from Needs you. When Herdr accepts a notice, this does not prove that the model read the mail or acted on it.

## Keep human panes quiet

Bindings have a `notices` mode: `hook` never types into the pane; `pane` sends the fixed notice below. The Session's Orchestrator defaults to `hook`; unattended workers default to `pane`. Old Orchestrator bindings with no mode also use `hook`. Choose explicitly with `herdr bind --notices hook` or `--notices pane`. Any Agent a human talks to in its pane should use `hook`.

Hook-only Agents learn about mail through enrolled hooks, including when the human next submits a prompt. Without hooks, they must run their own mail checks. Hook mode does not change mail retention or Task progress. It also does not wake an idle Agent by typing.

Use mentions only for a question, decision, blocking finding or final DONE. Progress mail needs no mention. Wait for an answer or 10 minutes before mentioning the same Agent again.

## Turn on notices

To turn on notices, start the service with an installed Herdr executable:

```sh
a-stack serve --state-dir "$state_dir" --herdr-executable /absolute/path/to/herdr --json
```

Without this flag, service-local notices are off. A per-machine relay can still deliver notices, and mail works as usual. Herdr does not run on Windows; there, `--herdr-executable` and the `herdr` commands stop with an error, and mail works as usual. If the integration data is missing or not supported, the notices stay pending with a diagnostic, and a-stack tries again with a bounded backoff. Mail and Task updates still work. a-stack configures no accounts, no background agent launcher and no global Herdr settings.

## Relay notices on the recipient's machine

A foreground relay pulls body-free grants using explicitly listed Agent credentials. It opens no inbound port and needs no Herdr adapter on the a-stack server. Run enrollment inside the recipient's own Herdr pane, using its current revision:

```sh
a-stack herdr bind --as agent --credential-file /private/worker.json \
  --agent "$worker_id" --expected-revision 1 --operation-id worker-relay-bind-1 \
  --relay --notices pane --herdr-executable /absolute/path/to/herdr
```

For a remote service, use its enrolled Agent credential and remote profile. Remote pane bindings require `--relay`; human panes should use `--notices hook` without relay. Enrollment verifies a supported local target, saves a private capture and machine secret before attach, then enrolls the native hook identity. It does not install hooks or launch a harness. Only the secret's hash is sent to the service. Runtime IDs and target claims are namespaced by the machine marker.

Create a private JSON config (owner-only file and directory):

```json
{
  "herdr_executable": "/absolute/path/to/herdr",
  "credentials": ["/private/worker.json"]
}
```

```sh
a-stack relay --config /private/relay.json
# One scheduler tick, attempting at most four entries:
a-stack relay --config /private/relay.json --once
```

Run the relay on the machine where the Agents' panes are. List only the credential files of those Agents: 1 to 64 different absolute paths. The relay never looks for credentials itself. Do not copy, edit or delete the files under `a-stack/relay/` in your user config folder: the relay uses them to hold back notices. Windows has no relay; `relay` stops there before it opens its config.

The relay runs in the foreground. It reloads its config and polls each entry at most every 5 seconds, plus jitter. Each pass tries at most four entries, in turn. HTTP calls time out after 10 seconds. After a service failure, the relay waits longer each time, up to 60 seconds plus jitter, and it keeps a longer valid retry time that the service gives. An unauthorized or malformed response stops an entry until its credential or the config changes.

Limits:

- An Agent gets at most one relayed notice every 11 minutes.
- Herdr cannot check who is in a pane at the moment of input. A pane that closes, rebinds or suspends just after the last check can still get a prompt that was already authorized.
- a-stack does not promise that a notice arrives exactly once, or that a notice can be cancelled. When a notice is lost, `mail check` still shows the mail.

To retry an enrollment, use the same operation ID, revision, credential and saved local capture. If the capture is missing or does not match, or the Agent already has a relay binding, the Operator must clear the runtime and give the Agent a new credential. Then enroll again with the new credential file. A Session transfer clears all runtime bindings, so enroll again at the destination. A transfer keeps used extra-notice budgets and pane cooldowns.

### Relay records and trust

The relay keeps its enrollment and interval records under `a-stack/relay/` in the platform's user config folder. Their file names are hashes of the credential path or of the database and Agent identity. An operating system lock lets only one attempt run at a time for one database and Agent, also across binding generations. Before it begins an attempt, the relay saves the 11-minute minimum interval. After a restart, the relay does not run an old grant, even when the service makes up a new one. When the interval data is missing or damaged, or the clock went back, the relay types nothing. A repair must keep any interval that has not ended.

The server still decides which mail can wake a pane. A dishonest server can send one generic wake to a pane that opted in. It cannot choose the local executable, socket or pane, or the prompt text. A copied Agent credential does not hold the machine secret, but a copy of the credential together with the enrollment files does. Suspend and clock changes are not yet tested on each platform.

## Supported combinations

Notices are turned on for a harness only after a native fixture showed how it queues input. A harness release in the same minor line, from the verified version up, is accepted too:

| Harness | Accepted versions | Verified with |
| --- | --- | --- |
| Codex | 0.164.0 up to, not including, 0.165 | native Codex 0.164.0, 2026-10-24 ([fixture](#native-codex-fixture)) |
| Pi | 1.4.0 up to, not including, 1.5 | native Pi 1.4.0, 2026-10-25 ([fixture](#native-pi-fixture)) |
| Claude Code | 2.1.310 up to, not including, 2.2 | native Claude Code 2.1.310, 2026-10-26 ([fixture](#native-claude-code-fixture)) |

Herdr is accepted when its running server reports private protocol 22, the protocol of Herdr 0.9.5 that the fixtures used, and says that the CLI and the endpoint are compatible (`herdr status server --json`). a-stack does not compare the Herdr release string.

All other harnesses, versions outside these lines and other Herdr protocols stay mail-only. That includes OpenCode, which `herdr bind` can bind, until a native fixture verifies it. In Pi, `/new`, `/resume` and `/fork` change the session file, so Herdr's metadata no longer matches the binding and notices stop until the Agent runs `herdr bind` again, as with a new Claude Code session ID. A Codex 0.165, a Pi 1.5 or a Claude Code 2.2 needs a new fixture run before it gets notices. A test-only fixture service allows one exact disposable binding, for isolated checks. Production delivery always needs the complete identity checks below.

The Codex fixture had Herdr client and server 0.9.5 with protocol 22, and the actual native `/status` (gpt-6.1-sol, OpenAI, xhigh, Full Access) through the existing oc/YOLO launcher.

## Enroll a recipient

Enroll the recipient as described in [Workspaces, Sessions and Agents](lifecycle.md). Then the Agent binds its new registration to its own Herdr pane. It runs this inside that pane, with its own credential:

```sh
a-stack herdr bind --as agent --credential-file "$credential_dir/worker.json" \
  --workspace "$workspace_id" --session "$session_id" --agent "$worker_id" \
  --expected-revision 1 --operation-id worker-bind-1 --json
```

`herdr bind` needs Herdr's integration for the harness, because only the integration reports the harness's native session to Herdr. Install it once with `herdr integration install claude`, `herdr integration install codex`, `herdr integration install pi` or `herdr integration install opencode`, then start the harness again in its pane.

The command does these steps:

1. It reads `HERDR_ENV`, `HERDR_PANE_ID` and `HERDR_SOCKET_PATH`, which Herdr sets in each pane. Outside a Herdr pane it fails with `invalid_input`.
2. It checks the Herdr server, like a notice does, and runs `herdr agent get` for its own pane.
3. The pane must hold Claude Code, Codex, Pi or OpenCode, with a native session that Herdr's integration reported. For Claude Code, Codex and OpenCode that is the session ID. Herdr's Pi integration reports the absolute path of Pi's session file, and a-stack keeps that path as the native session. Otherwise it fails with `integration_missing`, and the message names the `herdr integration install` command.
4. If the pane's agent has no Herdr name yet, it names it `a-` plus the lowercase a-stack name, cut to 32 characters, with `herdr agent rename`. It renames only its own pane. If Herdr refuses the name, it fails with `conflict`.
5. It runs the harness's own `--version`, such as `codex --version`, and keeps the first `MAJOR.MINOR.PATCH`.
6. It sends the binding to the service, with the instance ID `herdr:` plus the terminal ID. With its Herdr adapter enabled, the service checks the new target before it changes a binding. Without the adapter, only a fresh attach works. For legacy local enrollment, the binding never goes to a file; relay enrollment keeps a private local capture. The receipt does not show the binding.

The authenticated `POST /v1/herdr/bind` takes the same fields as `agent attach`; only the named Agent's own credential can use it. The service, not a client flag, decides whether the old target is stale.

Give `--herdr-executable` when `herdr` is not on your `PATH`. A retry with the same operation ID returns the original receipt, as long as the pane and the harness version are unchanged. `herdr bind` can attach a new registration or replace its own proven stale Herdr target. With the service's Herdr adapter enabled, it checks the old endpoint and pane: an explicit missing-pane response, a different terminal, or a different native harness session proves staleness. It checks the new pane too, then rechecks the Agent revision and replaces the target claims atomically. Take the current revision from `agent list`; it is no longer 1 after the first bind. The credential stays the same. An unavailable server, malformed metadata, changed alias or blocked/stopped runtime is not proof. A live or unverifiable binding still needs the Operator's `agent rebind --clear-runtime`, with a new credential file, followed by the Agent's bind. Ordinary `agent attach` cannot replace any binding. a-stack never reports agent state or sessions to Herdr, because Herdr restarts a pane with a reported session after a server restart.

Without Herdr's integration, or for another tool, you can attach a binding by hand with `agent attach --runtime-file PRIVATE_FILE`. Keep it in a private JSON file like this one:

```json
{
  "instance_id": "unique-running-instance",
  "herdr_alias": "registered-herdr-alias",
  "endpoint": "/absolute/path/to/herdr.sock",
  "pane_id": "recorded-pane-id",
  "terminal_id": "recorded-terminal-id",
  "native_session_id": "recorded-native-session-id",
  "harness": "codex",
  "harness_version": "0.164.0",
  "notices": "pane"
}
```

Record these values from the real running Agent. Do not guess them, and do not copy them from another Agent. Herdr aliases follow Herdr's lowercase name rules and are separate from a-stack Agent names.

Before a delivery, the adapter checks all of these:

- All binding fields are present.
- The declared harness and version are in a supported line.
- The Herdr server at the recorded endpoint is running, reports protocol 22, and is compatible with the CLI.
- Herdr's current metadata matches the alias, pane, terminal, harness, and the native session ID and its source.

A Herdr target in the state Working, Idle or Done accepts normal queued input. A target that is Blocked, Unknown, stopped, missing or changed does not. The dispatcher also uses a-stack's hook observations to hold notices for a working Agent, as described below.

Herdr's `agent get` does not report the harness version. So `harness_version` is what `herdr bind` read from the harness, or what you declared in the file, and it is separate from the queue-test evidence. When you upgrade the harness to another minor line, bind the new native session again, or have the Operator rebind a still-live binding. Unsupported versions stay mail-only.

## How a-stack calls Herdr

The service sets `HERDR_SOCKET_PATH` to the recorded endpoint, and it passes the target explicitly in the arguments. It does not pass on inherited Herdr session, pane or machine selectors or unrelated credential variables. Each command is an argument array: the server check `status server --json`, a scoped `agent get`, and `agent prompt PANE NOTICE`. Each process has a deadline of five seconds. Herdr 0.9.5 allows its CLI `--timeout` only together with `--wait`, so a normal submission uses neither flag.

The notice is always this fixed text:

> a-stack: new Task mail for you. If you are a registered a-stack Agent, run your mail check.

a-stack decodes only a bounded allowlist of metadata fields and error codes. It never logs terminal text, titles, working directories, raw diagnostics, transcripts, mail bodies, credentials or private paths, and it never puts them in a notice. It does not inject mail bodies into panes, answer permission dialogs, rename, start or restart Agents, or control their lifecycle.

## Delivery and recovery

The mail transaction stores the body once, with a pending reference for each mentioned recipient. After the commit, it signals the dispatcher. When a recipient is eligible, the dispatcher groups the references that are already pending for it, across all of its Tasks.

After one successful pane submission, further notices wait at least 10 minutes, even if that Agent immediately runs `mail check`, `mail read` or `task handoff`. Reading mail does not shorten the cooldown or acknowledge a message. Later mentions stay pending and join the next batch. The hold survives a service restart. Urgent mail can reach enrolled hooks immediately; it does not bypass the pane limit.

### Unread mentions and stalls

The service records the time of each successful own Agent mail read, independently of notice delivery. Browser reads and another Agent's reads never count. This records a read attempt, not understanding or an acknowledgement.

After a submitted mention notice has waited 10 minutes without an own read since the message arrived, the dispatcher may send one extra notice. It never bypasses hook-only mode or the strict pane cooldown, and keeps the same runtime identity, membership and preflight checks. Hook-only recipients remain visible as Stalled without typed input. A durable per-mention consumed flag bounds it to one extra submission even when delivery history is not carried by a transfer; uncertain submissions are never retried automatically. An own read cancels an extra notice that has not passed preflight. No repeated reminder timer is created.

After 30 minutes without an own read, the Task shows **Stalled**, with text such as “29-urgent has waited 34 min for 01-orchestrator”. The Now board puts these items first. `watch` and `notifications status` expose them too. Reading clears the wait; acknowledging alone does not. No Needs you question is created automatically. These fixed thresholds are 10 minutes for an extra notice, 30 minutes for Stalled and 15 minutes for Orchestrator reachability.

`session inspect` and the Agents panel share this warning when the Orchestrator has no usable pane-mode notice route, no recent runtime observation and no own mail read in 15 minutes: “the Orchestrator cannot be reached by mail: send the blocking question as Task mail with --ack-required, set the Task Waiting naming the recipient, and use Needs you only when the Operator must unblock it.” No question is created automatically. A hook-only binding alone is not evidence that its hooks have run. A binding on another machine is not a local pane route; it needs recent runtime or own-mail-read evidence too. Enrolled hooks refresh their runtime observation on state changes and, while active, every five minutes. This heartbeat does not count as reading or acknowledging mail, clear Stalled waits, or shorten the pane cooldown. This uses stored binding and delivery diagnostics, not a live probe. The Orchestrator must enroll its hooks or bind in Herdr, and keep a mail check in its work loop.

A runtime observed as working by a-stack also waits until its next idle or done observation, or 10 minutes after the hold began. Hook observations require exact runtime enrollment; its mail nudge can reach the Agent between tool calls. The server does not inspect machine-local enrollment files. An unknown or unobserved a-stack runtime state keeps the ordinary first-notice behavior; Herdr's independent identity and state checks still apply. Reading mail does not bypass a working-runtime hold. An explicit new binding clears the old target diagnostic and working hold, but not the minimum pane cooldown. Successful local delivery advances a separate durable pane deadline; own reads and clear/rebind cannot shorten it.

- One batch holds at most 500 exact message and recipient references, plus the recipient's binding revision and hash.
- A partial unique index allows only one submitting batch per Session and Agent.
- The service serializes recipients and checks at most four per pass. If more work is ready, it starts another pass.
- Mentions that arrive during a batch stay pending for a later batch.

Herdr commands run outside SQLite transactions. First the dispatcher checks the current runtime metadata. Then the claim and a final preflight check again that the Session is open, that the Agent is still assigned and that the binding has not changed. An unassignment permanently suppresses the references in the same transaction. All outcome and recovery writes change only the captured references that are still `submitting`. So a suppression stays final, and later mentions are not included. A rejoin or a rebind never brings back suppressed or uncertain notices.

| State | Meaning |
| --- | --- |
| `pending` | Waiting for an eligible target, or for a retry after a failure that happened before any input |
| `submitting` | Captured in a batch before the input is sent |
| `submitted` | The Herdr CLI accepted the input. There is no proof that the Agent read or acted. |
| `uncertain` | The input was possibly sent. a-stack never resends it automatically. |
| `suppressed` | The recipient was removed, or an own read cancelled an extra notice before preflight. This reference will never be delivered. |
| `self` | A mention of the sender itself, kept for attribution, with no notice |

If the process cannot start, or Herdr answers `agent_blocked` before any input, the captured references go back to `pending`. An unknown failure, malformed success output, a timeout or a cancellation after the process started makes them `uncertain`. At startup, and after a failed commit of an outcome, recovery marks the remaining `submitting` references as `uncertain`. New pending references can form another batch.

A storage failure never records a successful outcome that was not committed. Recovery sends no input and does not assume that an old target is still current. Every later delivery checks the current binding again.

After a failure, a-stack waits 5, 10, 20 and then 30 seconds before it tries the target again. A timer wakes the dispatcher every five seconds, and each commit wakes it at once. A closed Session pauses new claims. When the Session is reopened, its pending notices can be sent again. Nothing resets a final state. An Agent without a complete Herdr binding (`binding_incomplete`), or with a harness outside the supported lines (`unsupported_harness`), gets no timed retries: these reasons depend only on the binding. Its notices stay pending until its binding is attached or changed, or the service starts again. Each check would otherwise be a committed write, every 30 seconds for each such Agent.

A notice that has passed the final preflight can still finish during a concurrent close, rebind or removal. Herdr 0.9.5 has no atomic check that the expected Agent is still in the pane between the lookup and the input, so this race remains. That is why notices stay generic, and why each later mail read checks the current assignment again. See the [tagged Herdr prompt contract](https://github.com/herdrdev/herdr/blob/v0.9.5/docs/next/website/src/content/docs/agent-automation.mdx).

## Relay protocol

Relay-bound Agents use three POST endpoints: `/v1/relay/claim`, `/v1/relay/begin` and `/v1/relay/result`. Each request requires the current Agent credential, binding revision, raw runtime ID and per-binding secret. Operator credentials cannot deliver on an Agent's behalf. Replies contain only lease identity and timing, never mail text or local routing paths.

A claim reserves the Agent for at most 60 seconds. Begin captures at most 500 eligible references and grants one attempt; repeating begin cannot grant another. It also reserves a durable pane cooldown through lease expiry plus ten minutes. After begin, failures and ambiguous outcomes are uncertain, never pending. A result changes only the captured references still submitting; later mail and withdrawn references are not consumed.

The server retires all old relay leases and orphaned submitting relay batches before startup admits requests. During operation, a 30-second sweep retires at most 100 expired leases or orphan batches. Rebinding and transfer sealing retire affected work in their own transactions. Local notifier drains never recover relay-owned batches. These operations preserve pane cooldowns, including after a lost result.

A grant cannot cancel external input already authorized before closure or rebinding. This protocol does not provide exactly-once input or control harness lifecycle. Mail checks remain the correctness fallback.

## Diagnostics and maintenance

```sh
a-stack notifications status --state-dir "$state_dir" \
  --workspace "$workspace_id" --session "$session_id" --json
# An Agent gives its own private credential and sees only its own delivery state.
# Operator-only maintenance pass, with 4 recipient checks by default and 16 at most:
a-stack notifications drain --state-dir "$state_dir" \
  --workspace "$workspace_id" --session "$session_id" --limit 4 --json
```

`notifications status` lists 50 Agents by default and 100 at most. To get the next page, give the `data.next` value with `--after`. The Operator can select one Agent with `--agent`. An Agent sees only itself. Each row names the Agent and its ID. The status shows whether notices are enabled, a safe reason, the time of the next attempt (`-1` while it waits for a new binding), and the number of references in each state. It never shows private bindings, mail bodies or read positions.

Held targets show `notice_waiting_mail`, `mail_checked` or `notice_waiting_idle` in `notifications status`, with the cooldown deadline in `next_attempt_unix_ms`. The Agents panel shows **Notice waiting** until an own read, or while waiting for idle. An own read clears that marker, not the pane cooldown or uncertain references. Pending reference counts still include every held mention. Hook-only recipients and services started without the Herdr adapter do not get setup warnings for disabled pane delivery. Retained uncertain deliveries still show their warning.

The Agent's own `mail check` adds one `notice_warning` with a reason and a fix when its binding is incomplete, its harness is unsupported, the last delivery check could not reach it, or retained notices are uncertain. The browser's Agents panel shows a small **Notices off** marker with the same reason in its tooltip. These read only the stored binding and last delivery diagnostic, run no Herdr command and change no mail position on the service. A new bind clears the old diagnostic; a changed delivery warning refreshes the view. They are not a live probe and do not prove that a notice was read. Mail checks work without notices.

Uncertain references have priority over the last delivery diagnostic. `mail check` includes their `unresolved_uncertain` count with reason `delivery_uncertain` or `recovery_uncertain`. The Agents panel shows **Notices uncertain (N)**, and each `notifications status` row includes the same count. A later successful submission or new binding does not clear it. The count is retained uncertainty, not unread mail: a-stack has no acknowledgment or reconciliation command, and checking mail does not change it. Uncertain notices are never resent automatically.

The hook's separate mail-nudge cursor advances only after it has fetched the Task titles and produced the nudge text. A failed title lookup leaves that batch available for a later hook event. Its first catch-up still suppresses older mail. This does not prove that the harness displayed the nudge; the Agent's own mail cursor is separate.

When `a-stack new --orchestrator` runs inside Herdr (`HERDR_ENV=1`), its brief tells the Orchestrator to bind itself too. Missing integrations must be installed and the harness restarted in that pane before binding.

`agent list` shows the separate `runtime_state` reported by the a-stack hooks. Without those hooks it can stay `unknown` even when notices work. Notice eligibility checks Herdr's current `agent_status` and native session, and uses the hook's working observation for the additional hold above. Use `notifications status` to check delivery.

`notifications drain` runs one bounded maintenance pass over the durable batches. It does not change mail, and it does not resend anything. It may submit the one bounded extra notice for an unread `submitted` reference after 10 minutes. It never resends an `uncertain` reference.

The HTTP endpoints are authenticated `POST /v1/notifications/status` and `POST /v1/notifications/drain`, with explicit Workspace and Session and the same fields. Browser credentials cannot use either endpoint.

## Jump to an Agent's pane

The Operator can show a bound Agent's pane in Herdr:

```sh
a-stack herdr focus --workspace "$workspace_id" --session "$session_id" --agent "$worker_id" --json
```

`--agent` takes the Agent ID, like every other command. The service runs it, because only the service can read bindings, so it needs `--herdr-executable` like notices do. It first checks the binding against Herdr's current metadata, as before a notice, but it also accepts a Blocked agent and a harness outside the supported lines. Then it runs `herdr agent focus PANE`, and `herdr tab focus TAB` if that fails. The answer is `{"focused": "agent"}` or `{"focused": "tab"}`, never the binding. A changed or missing pane gets `integration_unavailable`, and nothing is focused. Only the Operator can run it; the HTTP endpoint is `POST /v1/herdr/focus` with `agent_id`.

## Measurements and limits

### Fake Herdr fixture

Before the per-Agent hold was added, a deterministic fixture with a fake Herdr executable retained exactly 1,120 messages, 54,300 body bytes, 3,320 mention and batch reference rows, and 29 submitted batches. These historical timings below describe that earlier behavior. The current fixture advances its fake clock by 10 minutes between rounds. It measures submission cost, not the time spent waiting for the pane cooldown.

- Twenty separate sends to one recipient used twenty submissions.
- A burst of 100 waiting messages with three recipients used three submissions.
- A burst of 1,000 messages with three recipients used six submissions, because of the cap of 500 references per batch.

Later arrivals and multiple Tasks are tested separately. Bodies are still stored once.

One local run on 2026-10-24 (Intel Core i5-13420H, Linux x86_64, Go 1.27.3, SQLite 3.53.4), after the correction of the prompt arguments, measured these times:

- A single send through the fake submission: 10,386 µs at p50 and 11,474 µs at p95.
- The burst of 100 messages: 40,682 µs to drain.
- The burst of 1,000 messages: 124,654 µs to drain.

These times include the fake process start, the metadata checks and the SQLite work. They do not include real harness queues or model actions. They are observations, not a promise of production performance.

The physical database grew from 4,096 to 3,338,240 bytes, and the WAL from 770,472 to 4,614,432 bytes. Integrity-checked compact SQLite backups grew from 237,568 to 3,059,712 bytes. A read-only `dbstat` analysis with Python's SQLite 3.54.0 measured these increases:

- Batch rows: 8,192 bytes. Exact batch reference rows: 471,040 bytes.
- The inflight index and the three diagnostic rows each stayed at one 4,096-byte page.
- Mail message and mention tables: 258,048 and 610,304 bytes. Their pending and membership indexes: 344,064 and 507,904 bytes. Operation receipts: 413,696 bytes.

No copy of only the live main database was used. Exact references and retained attempt data use storage, and a-stack promises no fixed limit on total retention.

### Native Codex fixture

A separate fixture with a real native Codex, under root control, verified two completed mail checks that a notice started. Both used the corrected arguments without `--wait`.

- Working: while a 45-second foreground work step was active, the notice steered the native context before that step and the first turn ended. The Agent's own authorized check returned four retained message IDs, including the new mention.
- Idle: after the earlier turn ended, a new notice started one check by the Agent itself, which returned all five retained IDs.

Neither the first work step nor the end of the timer started a check without a notice. This shows that steering while working and delivery while idle were observed for this pair. It does not show that all harnesses queue input until the end of a turn.

| Completed phase | Receipt stamp → submission record | Claim stamp → submission record | Receipt stamp → notice helper | Own mail CLI |
| --- | ---: | ---: | ---: | ---: |
| Working | 305.790 ms | 302.890 ms | 7,505.239 ms | 4.762 ms |
| Idle | 305.020 ms | 302.462 ms | 3,751.567 ms | 3.413 ms |

These are two single wall-clock observations in UTC on the same machine, with no percentile and no service level. The message `received_at` is set inside the send transaction, before the commit. The claim time is also set inside its transaction. The submission record time comes after Herdr's response. The helper time is when the model ran the notice helper after it saw the notice, not the exact time that the input arrived. The times include scheduling and model handling, and the mail CLI time includes the subprocess and HTTP work. None of them is a pure notification latency after the commit.

Two earlier corrected submissions had incomplete fixture metadata and are not part of this timing evidence. The first attempt, with invalid arguments, stayed `uncertain` across restarts and was never submitted again. In total, the fixture stored five bodies, five mention and batch references, and five batches: four submitted and one uncertain. The fixture was verified and closed, and its private credentials were removed.

### Native Pi fixture

On 2026-10-25 a real Pi 1.4.0 TUI ran in a pane of an isolated Herdr 0.9.5 server (protocol 22) with Herdr's Pi integration, against a disposable a-stack service with notices on. Pi used pi-ai's scripted `faux` model, so no account was needed: the script ran `a-stack herdr bind` when asked to, and its own `mail check` when the a-stack notice came in as a user message. The Agent bound itself from inside the pane; Herdr reported the session as kind `path`, and `pi --version` gave 1.4.0. Then three mentions:

- Idle: the notice was submitted, and Pi's next turn ran the Agent's own mail check, which returned the new mention.
- Working: during a 20-second work step, the notice was submitted and Pi queued it like a message typed with Enter. The work step finished; then the notice started one own mail check, which returned the mention.
- Dialog open: an extension dialog was open, and Herdr reported the pane as `blocked`. a-stack kept the notice `pending` (`runtime_unavailable`) and sent no input, so the dialog stayed open with its first choice still selected. After the dialog was answered in the pane, the next retry submitted the notice, and it started one own mail check.

The scripted model ran a mail check only after a notice, so this fixture shows how Pi takes queued input, not how a real model reacts to the notice text. Pi, like OpenCode in the same setup, dropped input typed in the first seconds after it started; a bound Agent has run its own `herdr bind` by then.

On 2026-10-26 the same isolated Herdr 0.9.5/Pi 1.4.0 setup checked stale-target recovery. Pi bound itself, then its pane was closed. A mention stayed pending with `runtime_unavailable`. The same a-stack Agent and credential started in a new Pi pane and ran its own `herdr bind` again, at its current revision. The service verified the old pane was gone and attached the new one. Both the pending mention and a fresh mention reached the replacement Pi and started its own authorized mail check. This used the production identity checks, not a fixture-only delivery override.

### Native Claude Code fixture

On 2026-10-26 a real Claude Code 2.1.310 TUI ran from a private, pinned install, with a private config folder and a local scripted Anthropic Messages API. It ran in a private Herdr 0.9.5 server (protocol 22) with Herdr's Claude integration, against a disposable a-stack service with the production notice checks. No account or real API was used. Claude ran its own `herdr bind` from the pane; Herdr reported kind `id`, source `herdr:claude` and the native session ID. Then three mentions:

- Idle: the notice started a turn and one authorized mail check, which returned the new mention.
- Working: during a 20-second foreground Bash command, the notice was submitted, but no mail check ran yet. When the command ended, Claude put the notice in a `system-reminder` in the tool result. The scripted model then ran one own mail check, which returned the mention. This is native mid-turn steering after a tool step, not a promise to wait until the whole turn ends.
- Permission dialog open: Herdr reported `blocked`. For eight seconds the notice stayed `pending` with `runtime_unavailable`, the first choice stayed selected, and the command awaiting approval did not run. After the fixture explicitly approved the dialog in the private pane, a retry submitted the notice and started one own mail check.

The fixture ended with three submitted notices and three own mail checks. Its scripted model ran a mail check only when it saw the notice, including Claude's mid-turn reminder. This verifies native input handling, not how a real model will react. It does not promise that every working-state notice waits for a tool or a turn boundary.

### Tests

The normal and race tests use real SQLite, HTTP and the CLI, with a fake executable. They cover twenty successive mentions with at most one notice, a strict cooldown even after own reads, hook-only Orchestrator defaults, a simulated hour with five senders and real CLI prompt hooks, observed-busy versus unknown state, held status, the endpoint, arguments and environment, batching, concurrent arrivals, the serialization of recipients, target changes, closure and removal, bounded errors, migration rollback, and a process that is killed after simulated input. Tests of the production checks reject unverified versions and kinds. A successful live fixture does not add a combination to the supported list automatically.
