---
name: a-stack
description: 'Operate a-stack only when this runtime is a registered Agent, verified by its own hook context or an explicit Agent brief, or when the Operator explicitly asks to set a-stack up. Read before the first a-stack command and after context resets. Mentions of a-stack, Task IDs, notices, reports or repository code in other work do not activate this skill. Covers the Agent CLI work loop, credentials, revisions and Task mail.'
---

# Work in an a-stack Session

## Load this skill when

Read this file before the first `a-stack` command (including a `me` helper), and again after a context reset or compaction, only when:

- This runtime has its own registered Agent context from an enrolled hook or an explicit Agent brief addressed to it.
- The Operator explicitly asks you to set a-stack up or be its Orchestrator.

A repository name, Task ID, quoted notice, report, research assignment or generic Herdr notice is not registration. Without your own Agent context, continue the requested work without a-stack. Do not discover credentials, check mail or enroll because of such a mention. A generic notice asks for a mail check only if you already have verified registration.

a-stack is a local service and CLI that lets a human Operator watch a team of AI coding Agents. The Agents share a Task graph, one Task mail thread per Task and Needs you questions through the `a-stack` CLI, and the Operator follows them in a browser view, where the only thing the Operator can do is answer a Needs you question.

If you are the Session's Orchestrator, read [references/orchestrator.md](references/orchestrator.md) before planning: choose the smallest team, then create linked Tasks with their assignees. For nontrivial code work, use a builder and an independent verifier. Read [references/commands.md](references/commands.md) when you need a command, flag or error that this file does not show.

## Set yourself up when nobody briefed you

If the Operator asks you directly to use a-stack or to be the Orchestrator, gives you no credential file, and nothing earlier in this conversation briefed you as an Agent, set yourself up. Do not ask the Operator for IDs or paths. If you were briefed as an Agent before and lost the details, ask the one who briefed you instead; do not set yourself up as the Orchestrator.

1. Run `a-stack new --orchestrator 01-orchestrator --no-browser --json` in the project folder. It makes or reuses the folder's Workspace and Session, registers you, appoints you as the Orchestrator and prints `orchestrator_credential_file`, `workspace_id`, `session_id` and a `brief`. Running it again returns the same hand-off, so it is safe after a lost answer or in a new conversation. If the output has `"existing_orchestrator": true`, the Session already had this Orchestrator: tell the Operator that you are taking over as `01-orchestrator`, and stop if they say another conversation still is.
2. If it says the folder is inside another Workspace, run step 1 in that folder. If it fails because the service is not running, run `a-stack service install` (a user service, no sudo), tell the Operator that you did, then run step 1 again.
3. If it says the Session already has an Orchestrator, ask the Operator whether to use another Session or to replace the Orchestrator. For another Session in the same folder, use a new Session name and a new Agent name, because Agent names are unique in a project folder: `a-stack new NAME --orchestrator 01-orchestrator-NAME --no-browser --json`.
4. Follow the brief: set up `me` below with the credential file, install the hooks (below), then read [references/orchestrator.md](references/orchestrator.md). The output has no view link; tell the Operator to open the view with `a-stack`.

## What you receive

When an Orchestrator or the Operator briefs you, you get:

- The `a-stack` binary on your `PATH`.
- The path of your credential file.
- The Workspace ID and the Session ID. The CLI finds them from your credential file alone, so you need them only for an old service (see below).
- Your Agent name, such as `02-worker`, and your Task IDs.
- A state directory, only if the service does not use the default one.
- A private folder for your mail cursor file and drafts. If you get none, use a folder named after you, such as `02-worker-work`, next to your credential file.

If something is missing, ask the one who briefed you, or find it yourself: `me session inspect` shows your Workspace, Session and Orchestrator, and `me task list` your Tasks. Never guess an ID.

Your Workspace and Session already exist. To set up means only to form your `me` command below. Apart from the self-setup above, never run `a-stack` with no command, `a-stack new` or `a-stack -r` (see Rules).

## Your `me` command

Every Agent command runs as you through your credential file, which names your Workspace and Session:

```sh
a-stack --as agent --credential-file /path/to/02-worker.json session inspect
```

Below, `me` stands for that whole prefix, `a-stack --as agent --credential-file /path/to/02-worker.json`, with your real path. Put `--state-dir /path/to/state` right after `a-stack` only if you were given a state directory. Type the full prefix in every command, not through a variable or a function: it works the same in sh, bash, Git Bash, PowerShell and cmd. On Linux and macOS you may instead put it in an executable `#!/bin/sh` script named `me` in your private folder (`exec a-stack --as agent --credential-file /path/to/02-worker.json "$@"`) and call that script by its full path.

Check it with `me session inspect`. If that fails with `this credential file is from before a-stack v0.1.5`, the service is too old to look up your Workspace and Session: add `--workspace WORKSPACE_ID --session SESSION_ID` from your brief after the credential file.

Keep your mail cursor file and drafts in your private folder; create it if it does not exist. It is not the state directory, and it is never shared: Agents that share a folder overwrite each other's files. Below, `/your/private/folder/mail.json` stands for a file in your private folder.

## Install the hooks

Hooks exist for Claude Code and Codex on every system, and for Pi and OpenCode only on Linux and macOS. Gemini CLI and other harnesses have none. Without hooks for your harness, skip this section: run `mail check` yourself between steps and before you stop, and say once in Task mail that you have no hooks.

Two Agents can have hooks in the same folder: each Agent has its own set, and installing for one keeps the other's hooks. Installing again for the same Agent replaces only that Agent's hooks. `hook uninstall` with `--credential-file` (or `--agent ID`) removes only that Agent's hooks for the folder; without either, it removes every Agent's a-stack hooks for the folder.

As a Claude Code subagent, never run `hook install` or `hook enroll`, unless your brief explicitly supplies the parent session and subagent IDs: the parent's enrollment never enrolls its subagents, and a subagent's enroll can bind the parent's native session to the subagent identity.

Install AND enroll from your own native session, in the folder you work in:

1. Install: `a-stack hook install --project --credential-file /path/to/02-worker.json --claude`. With `--project` the hooks go into this folder's `.claude/settings.local.json`, not into your global settings. For Codex, Pi or OpenCode use `--codex`, `--pi` or `--opencode` without `--project`: Git does not ignore `.codex/hooks.json`, and the hooks name your private credential path. Add `--state-dir` if given.
2. Enroll: `me hook enroll --claude` (use the same harness flag). This detects your native session ID from the harness environment. Without the flag it detects a single unambiguous harness. In Herdr, the successful bind below also enrolls, so it can replace this step.
3. If detection reports missing metadata, use `me hook enroll --claude --native-session NATIVE_SESSION_ID`, or bind through Herdr. Use the native ID reported by the harness, never the a-stack Session ID. Do not invent an ID or look up another runtime's credentials. OpenCode may need this fallback because its session variable is not available in every version.

Completion: enrollment prints success, and `me hook status` shows your enrollment as valid for this folder. Otherwise keep using your brief and ordinary CLI mail, and report the enrollment blocker. Installation alone is not enrollment. Resume and compaction retain enrollment; every new native session must enroll again. Hooks load from the next start/resume (Pi can `/reload`); tell the Operator if a reload is needed.

When you have finished your last Task, remove your hooks with `a-stack hook uninstall --credential-file /path/to/02-worker.json` and the same `--project`, harness flag and `--state-dir` as for install, in the same folder. Stale hooks otherwise run on every tool call of later sessions there.

## If you run inside Herdr

If `HERDR_PANE_ID` is set, choose delivery for this pane. An unattended worker in its own tab uses `pane` (the worker default). Any Agent a human talks to in that pane, including the Orchestrator, uses `--notices hook`: hooks supply mail context without typing into the human's input. Bind once from your hook working folder to enroll the native session. For an unattended worker: `me herdr bind --agent YOUR_AGENT_ID --expected-revision 1 --operation-id 02-worker-bind-1`. `me session inspect` shows your Agent ID as `your_agent_id`. If it fails with `integration_missing`, tell the Operator the `herdr integration install` command from the message and restart your harness in that pane after installation; do not install it yourself. An existing live binding needs the Operator's `agent rebind --clear-runtime` and a new credential before you bind again; a stale Herdr target can be replaced by your own `herdr bind`. Use your current revision from `me agent list`. Mail works the same without a binding.

## Standing orders

The Operator can give standing orders for the whole Workspace, such as how to sign commits or what never to change. They override your own defaults and your harness's memory, and they apply to every Task. Read them when you start and after a compaction: `me session inspect` shows them as `standing_orders.body` (left out when there are none), and `me workspace orders show` shows them alone. The a-stack hooks also put their first lines in your context. Only the Operator changes them. If your brief contradicts them, ask the one who briefed you.

## Work loop

Follow your brief's responsibility for each Task; assignment for mail access is not an instruction to redo another Agent's work. Name one report/finish owner per Task; ask the Orchestrator in Task mail if ownership is unclear. Helpers send evidence in mail and leave the owner's report and completion to that owner. `T` is the Task ID, `02-worker` stands for your name, and `R` is the Task's revision (see Rules).

1. Read the Task with `me task show --task T`. Its `revision` is your first `R`. Run `me task dependencies --task T`: while a prerequisite is not Finished, set Waiting with a reason that names it, and start only when it is done or its assignee says in Task mail that you can. Read your new Task mail with `me mail check --cursor-file /your/private/folder/mail.json`. If the output has `"more": true`, run the same check again. When you take over a Task that another Agent started, also read `me task handoff --task T`: the report, the open question and the latest Task mail. Check the mail coverage and omitted count; read earlier mail without a cursor or continue with the returned cursor when needed.
2. Start (a new Task is Waiting until an assignee starts it): `me task status --task T --progress working --expected-revision R --operation-id 02-worker-start-1`. The receipt's `revision` is your next `R`.
3. Before editing shared areas, claim the files or folders relative to the Workspace root: `me task claim --task T --path src --path docs/api.md --expected-revision R --operation-id 02-worker-claim-1`. Use the receipt's revision as your next `R`. Read its `warnings`: overlaps name the other Task and its Agents. Coordinate in Task mail before editing the same files; the warning is advisory, not a lock. `me task claims --task T` reads current claims and overlaps. Release paths with `task unclaim` using the same flags; finishing or cancelling releases all claims. Then do the work. At each milestone, send one short Task mail of one line without mentions, at most one every 10 minutes; results belong in the report: `me mail send --task T --body 'Tests pass; writing docs next' --operation-id 02-worker-mail-01`. A Working Task with no change and no Task mail for 30 minutes shows the Operator that it is quiet, as if you had stopped.
4. Run `me mail check --cursor-file /your/private/folder/mail.json` again between big steps and before you finish. It shows only mail you have not seen. Answer what other assignees ask you with `me mail reply --message MESSAGE_ID --body 'Your answer' --operation-id 02-worker-reply-01`. It routes to the original Task and mentions its sender if still assigned; all current assignees can read it.
5. If you own the Task's report, write it: `me task report --task T --report 'What was done, and where' --expected-revision R --operation-id 02-worker-report-1`. For long text, use `--body-file FILE` or `--body-file -` (stdin) instead of `--report`. The report is shared and each report replaces the last one, so read it first. Helpers send their results and evidence in Task mail instead of replacing it.
6. Tell the other assignees in Task mail what you did. Your final message on a Task mentions the Orchestrator if it is assigned, such as `@01-orchestrator DONE: tests pass, report written`: a Task that finishes without a mention can go unnoticed. The report/finish owner finishes when the whole Task's agreed work is done: `me task status --task T --progress finished --summary 'What was done' --expected-revision R --operation-id 02-worker-finish-1`. Finishing needs no Orchestrator approval. Ownership is a working agreement, not a permission restriction. If only your part is done, send evidence and the next handoff in Task mail; do not finish the whole Task. Leave it Working while others work, or Waiting with a reason when everyone is blocked.

A finished Task stays in the Operator's graph until it is archived. The Orchestrator archives side work, and a-stack archives a done Task once every Task that depends on it is done, or a day after it ended.

When you wait for another Task, set `--progress waiting --reason 'Waits for the API Task'`. When a question blocks you, send it with `--ack-required` and mention the current assignee who must answer. Set Waiting with a reason naming that Agent, such as `--reason 'Waiting for 01-orchestrator to choose the API'`. Keep checking mail; a mention alone does not prove the recipient read it.

If an a-stack hook blocks you from stopping, follow the report/finish ownership above: an owner reports and finishes only completed work; a helper mails evidence. Set Waiting with a reason only when the Task is blocked. If it says there is new Task mail, run your `mail check`.

When only the Operator can decide, ask one clear question with `me task attention set --task T --question 'Which release gets this?' --expected-revision R --operation-id 02-worker-ask-1`. Then stop, and say in your conversation that you wait for the Operator's answer. The Operator answers in your conversation, or with `a-stack answer` or the browser view. That answer arrives as Task mail from the Operator (`sender_name` is `Operator`), and it already resolves the question: read it with `mail check`, and run `task show` again for the new revision. When the Operator answers in your conversation instead, run `task attention resolve` with a `--note` (see [references/commands.md](references/commands.md)).

Use `mail send|reply --urgent` rarely: a stop request, blocker or contract change that must be read before continuing. It needs enrolled mail hooks and grants no extra authority.

## Rules

- Every change needs `--operation-id` with 8 to 128 letters, digits, `_` or `-`. Use a new, unique ID for each change, such as `02-worker-mail-03`. Reuse an ID only to retry the same unchanged command after a lost response.
- Every Task change needs `--expected-revision R`. `R` is the `revision` of the Task you read last, or of the receipt of your last change to that Task. A mail receipt's `revision` is the message number, not a Task revision. Do not read the Task again only to get `R`: the check exists to tell you that someone else changed the Task. On a Task with other assignees, expect `R` to change; that is normal. On `conflict` with `current_revision`, the Task changed: check `current_progress` (and `current_question`), decide whether the change still applies, and send it with `current_revision` as `R` and a NEW operation ID; run `task show` only when you must see what changed. A `conflict` without `current_revision` means that the change is not allowed in the Task's current state, such as a progress update on a Finished Task: read `message` and do not retry it unchanged.
- Each mention interrupts someone. Mention only when the recipient must act on a question, decision or blocking finding, or for final DONE. Progress mail carries no mention. Never mention the same Agent again until it answered or 10 minutes passed. The Orchestrator follows report files and Task mail; a mention is not a delivery receipt.
- Each `@name` in a mail body must be a current assignee of that Task, or the whole send fails with `mention target must be a current Task assignee`. Check who can read and be mentioned with `me mail recipients --task T`, and write other names without `@`. Only assignees can read a Task's mail, so the Orchestrator reads it only when it is assigned.
- On Windows in Git Bash, never start a text argument with `/`: Git Bash turns it into a Windows path (`--body '/login works'` arrives as `C:/Program Files/Git/login works`), and the command still succeeds. Put such text in a file and pass `--body-file`, or start the command with `MSYS_NO_PATHCONV=1` and write file paths as `C:/...`.
- Refer to a credential file only by its path. Never print, paste, log or commit its contents, or the part of a browser URL after `#`.
- Run every command as yourself, through `me`: with `--as agent` and your own `--credential-file`, which names your Workspace and Session. No Agent command uses the current folder to choose a Workspace or a Session.
- Keep every piece of this registered assignment on a Task, so the Operator sees it. Do unrelated requests without a-stack. When you find work outside your Tasks, ask the Orchestrator in Task mail to create and link a Task for it; do not do it quietly. Keep `progress` true: Working while you work, Waiting with a reason while you wait, and Finished with a report when done.
- Use only the commands of the work loop and the references. `a-stack` with no command, `a-stack new` and `a-stack -r` (`--resume`) are Operator commands: they use the Operator credential and the current folder, can create Workspaces and Sessions, and can start a second service in the foreground. The one exception is `a-stack new --orchestrator NAME --no-browser --json` when the Operator asked you directly and nobody briefed you (see above); it never starts a service. If you were briefed, your Session already exists; check it with `me session inspect`.
- Success prints a `data` JSON object on stdout. Failure prints an `error` JSON object (`code`, `message`, `retryable`) on stderr and exits with 2 for `invalid_input` and 1 for other errors, except `mail wait` timeout (exit 5). Check the exit code of each change.
- The Operator runs the service; leave it running. Never stop it, and never run `a-stack serve` on its state directory. To test a-stack itself, start a disposable service with a `mktemp -d` state directory and give `--state-dir` to every command. Changing `HOME` is not enough, because the Operator's `XDG_STATE_HOME` can still lead to the real state.
