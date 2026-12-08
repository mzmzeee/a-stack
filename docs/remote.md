# Remote service over Tailscale

An a-stack service can accept HTTPS connections from your tailnet. The service still listens only on loopback. Tailscale Serve terminates HTTPS and forwards requests to it. There is no Funnel or public-internet mode.

A shared Session has one writable copy, on the server. Sharing moves a Session there; linking makes it appear beside your local Sessions. This is not database sync, and there are no offline writes. Existing bearer credentials control access. Enrollment needs a one-time code as well as a Tailscale identity. A Session invitation is bound to that exact login and Session.

## On the server

Install Tailscale, sign in, and enable MagicDNS and HTTPS/Serve for the tailnet. The account running a-stack must be allowed to configure Serve. Then run:

```sh
a-stack serve --share
```

The service binds to `127.0.0.1:41677`. It does not choose another port if that port is busy. After it starts, a-stack calls the local `tailscale` CLI and prints the HTTPS URL, such as `https://server.example.ts.net`. The ready JSON also has `shared_url`. `--listen` with `--share` must name that same fixed address.

For a service that starts at login:

```sh
a-stack service install --share
```

The setting is kept in `share.json` in the state directory. It applies on each start, on Linux, macOS and Windows. If the service already runs, the command prints a restart hint; it does not restart that service for you. The restart rechecks the proxy rule, including after a disable-and-enable cycle. A fresh install waits for the shared URL. The service manager's log has startup errors, including missing Tailscale, sign-in, HTTPS permission and port conflicts.

To turn sharing off for a foreground run, use `a-stack serve --share=false`. To turn it off persistently for an installed service, run `a-stack service install` without `--share`. The explicit foreground flag overrides the installed setting only for that run.

Repeated setup is safe. a-stack records its Serve rule in `tailscale-serve.json` in the state directory. It refuses an existing HTTPS port 443 configuration that it did not create, even if the target is the same. Removal checks that the rule is still exactly its own, removes only that HTTPS rule, and leaves other ports alone. It never calls `tailscale serve reset`. If somebody changed the rule or added another handler, removal stops with a conflict instead of deleting their work. Do not edit Serve configuration concurrently with a-stack setup or removal. Keep the ownership file until you have disabled sharing.

Serve runs in the background and keeps its configuration when a-stack stops. No a-stack data is served while the backend is stopped. Disable sharing before removing the service or its state directory.

## On a client

Connect to the URL printed by the server:

```sh
a-stack connect team https://server.example.ts.net
a-stack connect list
a-stack --remote team --as agent --credential-file /private/agent.json task list
a-stack connect remove team
```

`connect` checks reachability, the running version and discovery fields through HTTPS `/v1/health`. Without `--code`, it saves only the URL, version and database ID. With an owner code, it also enrolls a fresh owner credential in the private `a-stack/remote-credentials` config directory. The CLI saves a private preliminary credential before joining. If enrollment returns an error after a lost response, it authenticates that saved secret against the pinned server and checks that it is an enrolled service owner. A successful check finishes enrollment even if the code expired or was replaced. Recovery lasts while that credential remains valid; it does not depend on a server-side code recovery window. The database identity stays pinned. Unused codes cannot enroll after expiry. Owner-code rows are kept permanently as small hash-based retirement records, so replaying issuance of a used or expired hash returns `conflict` rather than making that secret valid again. This owner-only metadata can grow over time; it does not contain plaintext codes. Names use letters, digits, underscores and hyphens, up to 64 characters; `list` and `remove` are reserved. An existing name is not overwritten. Collision and missing/inaccessible-file errors name the private file, including its profile name or `operator.json`. Remove the profile before connecting again.

Profiles are private JSON files under the operating system's config directory: `$XDG_CONFIG_HOME/a-stack/remotes` or `~/.config/a-stack/remotes` on Linux, `~/Library/Application Support/a-stack/remotes` on macOS, and `%AppData%\a-stack\remotes` on Windows.

API commands, including `open`, `watch` and `mcp`, accept `--remote NAME`. They use the owner credential enrolled by `connect --code`, or an explicit `--credential-file` enrolled for that server's database and profile. A credential with missing or mismatched enrollment is refused before contacting the remote; use `connect --code` or `session link --code` to enroll it, not a copy of the server's local `operator.json`. a-stack never substitutes your local Operator credential. `--remote` does not apply to local service management or `new`. The Session picker opens linked Sessions on their server. Transferred and remotely registered Agent credential files remember their remote profile, so their CLI commands and hooks reach that server without an extra flag. Local Agent credentials keep using the local service. Remote discovery shares the hook's deadline, so an unreachable server does not hold up the harness. Cross-machine Herdr delivery uses `herdr bind --relay --notices pane` on the recipient's machine, followed by foreground `relay --config FILE`. The server never probes or prompts a laptop's local runtime endpoint. Human panes should instead bind `--notices hook`; ordinary hooks and mail checks do not require a relay. See [relay enrollment and private configuration](notifications.md#relay-notices-on-the-recipients-machine).

A request arriving through the configured Serve host is classified as remote independently of optional user-login attribution. Tagged devices and requests with missing or invalid login metadata do not fall back to server-local Herdr probing. Remote hook-only bindings retain this classification, so server-side focus also refuses them.

Before discovery, each remote client checks that the credential's enrollment database matches the profile and that its recorded profile name matches when present. It then fetches the current instance ID. If the database ID changed, it stops before sending the bearer credential. Check the server before removing and recreating the profile. A network failure is an error, not a switch to the local service. Nothing is queued offline. If a write may have committed, retry it with the same operation ID.

## Work together

Start the server with `a-stack serve --share` as above (or install its shared service). In another terminal **on the server**, run:

```sh
a-stack connect-code
```

It prints a single-use owner code using that service's local `operator.json`. Use `--state-dir DIR` for a custom service directory. `connect-code` rejects `--as`, `--credential-file` and `--remote`; it does not silently ignore credential selection. Send the code to your laptop through a private channel. The code expires after 24 hours; it grants service-wide ownership, so do not give it to friends. No credential file needs to be copied. On your laptop, connect and share the open Session of your project folder:

```sh
cd ~/code/my-project
a-stack connect team https://server.example.ts.net --code OWNER_CODE
a-stack session share --remote team
a-stack session invite friend@example.com
```

Use the owner code with `connect --code` and a Session invitation code with `session link --code`; they are not interchangeable. Both commands accept `--code` after their positional arguments.

`session invite` prints the Session name, Session ID and a separate single-use code for the friend as text. Use `--json` for the code, target IDs, name and receipt in a JSON response. With `--remote NAME --workspace WORKSPACE_ID --session SESSION_ID`, it uses only the remote service and needs no local service or local Operator credential. A Session-scoped credential can supply those IDs. Otherwise it uses the same current-folder rules as bare `a-stack`: the nearest parent Workspace and links covering the folder, excluding closed and unavailable copies. If more than one open Session matches, it lists their names and IDs and refuses to issue a code until you choose `--session ID`; `--workspace` can narrow the selection too. It does not fall back to a Session in another folder. `--operation-id` is generated when omitted. A local-only service is refused: first move the Session with `session share --remote NAME`, or enable `--share` on the service holding it. Send the printed code and Session ID through a private channel. It expires after 24 hours; inviting the same login again replaces its unused code. Codes are stored hashed, never as plaintext in the service. Invited Operators share a limit of 16 active (unused, unexpired) invitations per Session. The service owner's invitations are not limited and do not count toward that limit. At the friend limit, a new friend-issued invitation returns retryable `rate_limited`; replacing another friend-issued invitation for the same login still works. Replacing an owner-issued invitation as a friend needs a free friend slot. Owner issuance records a trusted tag beside the stored digest, which moves with the invitation during transfer; callers cannot supply that tag. Older untagged invitations conservatively count as friend-issued until replaced, used or expired. A fresh invitation for an already-enrolled login works immediately, for example for a second device or a lost credential, subject to the active cap. Issuing an invitation removes used and expired rows in the same transaction. To recover a lost join response, the CLI authenticates its saved preliminary credential with `GET /v1/credential`, verifies its Operator kind and exact Session, then inspects that Session and fills in the Workspace ID. Neither the old code nor a caller-supplied credential hash is sufficient: the saved bearer secret must still authenticate. Recovery therefore survives invitation replacement without a server-side recovery window or same-login cooldown. Unused expired codes cannot enroll, including within the same second as expiry, and a consumed code cannot enroll a second credential. Enrollment timestamps use fixed-width nanoseconds; comparisons also accept older variable-width timestamps. Cleanup does not revoke enrolled credentials. Exact invitation-operation retries return their original receipt without issuing another code. Successful new invitation operations still add audit history and receipts under the normal retention rules, including replacements for the same login; the active-invitation cap is not a bound on total history or database storage. For `session share`, with exactly one remote profile, `--remote` can be omitted. The repository must have a network `origin` remote. SSH and HTTPS forms of the same host and repository match; repository path case and non-default ports remain significant.

Your friend signs into Tailscale with the invited login, then runs this in their clone:

```sh
a-stack connect team https://server.example.ts.net
a-stack session link team SESSION_ID --code INVITE_CODE
a-stack
```

Use the Session ID printed by share. `session link` also accepts the URL of an already connected profile. The friend needs a running local a-stack. If it is missing, run `a-stack service install` locally, then retry link; the error includes the exact command for a custom state directory. The server checks the Tailscale identity, invitation and code, then accepts a fresh private Session-scoped Operator credential. No server credential needs to be sent to the friend. The link result names its private credential file for explicit remote CLI commands. Both Operators open the same server Session view. They can answer questions, close or reopen that Session, appoint its Orchestrator, and invite another login. They cannot read unrelated Sessions, create unrelated Sessions, revoke all views, or back up the server. They can read the Workspace standing orders but cannot change them. The server owner retains service-wide access. Only that owner can seal or cut over the server copy. Invited Operators keep their other Session powers, but must ask the server owner to unshare.

Run `a-stack` or `a-stack -r` to open a linked Session. The listing checks links concurrently, at most eight at a time, each with its own remote profile and credential. Current-folder links get the first slots. A shared two-second deadline bounds the listing. With up to eight links, every probe can use the remaining budget. Larger queues use a 600 ms first-pass cap so hung probes release slots; probes that time out get a second pass with any remaining budget. Slow healthy links can therefore use spare time instead of always being cut off at 600 ms. Large or slow link sets may still leave rows unknown when the total budget ends; the listing never waits for every server indefinitely. Closed remote Sessions show as closed. If a linked database no longer matches its local profile (for example, after reusing the profile name for another server), it shows `needs re-link` with a JSON `link_error`. Credential identity conflicts get the same treatment: an older copied credential without enrollment, a different recorded profile name or a mismatched enrollment database needs profile restoration or a newly enrolled credential. Folder invitations preserve that guidance rather than reporting no open Session. No probe or credential is sent to that replacement server. Restore the original profile or enroll and link the intended server; stale links remain visible but folder commands skip them when a valid replacement link exists. Links that cannot be checked show as `unreachable` (their open/closed state is unknown); JSON rows include `unreachable: true`. Bare `a-stack` only selects Sessions known to be open. Linked Task counts, Needs you counts and latest Task activity are not fetched: the picker shows them as unknown, and JSON uses `null` for `tasks`, `needs_you` and `changed_at`. Local Sessions sort by known activity, followed by links sorted by name and ID; the current folder still takes priority when automatically choosing an open Session. If the server is unavailable, opening the link fails; it never opens the old local copy. To bring the Session back to the machine holding its Agent credentials:

```sh
a-stack session unshare
```

Run unshare as the server owner on the machine holding the Agent credentials and the owner's link. An invited friend asks that owner to do it; a Session-scoped credential cannot cut over the server copy. This moves the current server data back and seals the server copy. Other machines' links then fail clearly; they do not continue writing to the old server copy.

### Credentials and hooks

Share and unshare need every registered Agent's current private credential **on the machine running the transfer**, including Agents that ran on other machines. They check the standard `a-stack-agents` paths and recognized installed hooks, not a recursive search of your home directory. For files kept elsewhere, pass `--agent-files /private/agents.json`. This is a JSON object whose keys are Agent IDs and whose values are absolute credential-file paths. Explicit paths are tried first. Agent IDs and names are validated before looking for files. A credential is probed only through its recorded service, after its enrollment database and its profile's resolved URL and database match the source. Different profile names for that same server are allowed; local credentials are never probed against a remote source. If a copied credential's profile is missing on this machine, the error names the `a-stack connect PROFILE URL` command to install it. Verify that server before connecting; do not edit the credential to bypass its recorded service. Missing or mismatched credentials stop the transfer before cutover.

If Agents run on several machines, pause them first. Either keep the Session shared, or bring all their current credential files to the unsharing machine through a private channel and list those paths in the manifest. Do not put credentials in Git. Unshare does not copy remote harnesses or edit their hooks. To resume on the local service, move the harnesses to that machine and explicitly rebind/enroll their native sessions there. Keep the Session shared if they must continue running remotely; old links and credentials will not forward to the local copy.

New credentials are written beside the old files, with the transfer ID in the filename. The old files are not overwritten. Installed hook commands are repointed to the new files and Workspace, also in a linked settings file. Native-session enrollment does not migrate. All imported runtime attachments, including same-machine local bindings, are cleared and each Agent revision advances once. Each Agent must bind or enroll its native session again with its new credential. The machine display label, mail, used extra-notice budgets and pane cooldowns survive. A transfer cannot grant another extra wake or bypass the pane cooldown. Keep the original and new files private. Agents with hand-written shell helpers must update those helpers to the new credential paths; installed hooks are updated automatically.

When you register an Agent through `--remote`, its new credential remembers that profile. Its worktree path belongs to the caller's machine, not the server. The Agents view shows the recorded machine. Install and enroll its hooks on the machine running the harness, using its own credential.

### How a transfer works

The destination imports the snapshot in one transaction, initially read-only. The CLI keeps the source writable until it receives the destination's import response. Only the source service owner can authorize sealing; a destination database ID alone is not proof of import. The source then checks its read revision and a fingerprint of retained rows, runtime bindings and delivery leases/holds against the snapshot, seals itself, and the destination activates. The portable snapshot excludes runtime routing, binding secrets and delivery leases; changes to that source-only state still invalidate sealing. During the short gap while the source is sealed and the destination is staged, requests fail with an error. A transfer never automatically unseals a source whose destination might already be active.

A newer export blocks the older transfers of the source, and the source saves this before it goes on. Only then does the source give out a secret proof; the destination needs that proof before it replaces an older staged copy. A transfer that a newer one replaced cannot seal the source. When a newer transfer replaces an outbound transfer, the source clears its snapshot in the same transaction and keeps its ID and release proof. Sealing also clears the outbound snapshot. Inbound rows keep only a small snapshot digest for safe retries, also after activation or replacement. Later writes reuse the freed SQLite pages; clearing a snapshot does not shrink the database file or run `VACUUM`. So a service keeps at most one full outbound snapshot, and the export limit below sets how often it makes one. Transfer IDs and release proofs are never deleted, and later snapshots include them.

### Transfer recovery

After a network failure or an interruption, run the same share or unshare command again. A private journal in `a-stack/transfers` under the config folder of the operating system keeps the transfer ID and the prepared credential paths, so the retry continues the transfer. Do not delete the journal during a transfer. A folder lock in the same config folder stops a second share or unshare command on the same machine, on Linux, macOS and Windows. The CLI checks remote profiles and credentials before it saves the first journal, so you can correct a mistake found then and run the command again. Once the export begins, the connection arguments and database identities are fixed. If the source changed during the import, the command leaves the source as it is and asks you to run it again; the next import replaces the inactive staged copy. A failed import rolls back and does not change work on the source. If the error names an older transfer, resume the newer one. To start over while the source is still open, stop other share and unshare commands, delete the journal that the error names and run the command again. The CLI does not delete a journal after an uncertain network failure.

If a transfer cannot be completed, the source owner can explicitly recover its sealed copy. First stop or discard the destination copy and any process retrying that transfer. If activation might have succeeded, stop that destination too: the source does not know its activation state and cannot verify your confirmation. Do not use recovery for a temporary outage; retry the original transfer instead. Recovery can create divergent writable copies if you falsely confirm that the destination is stopped.

Use the exact transfer ID from the private recovery journal (its `ID` field) or the successful share/unshare output. On the source service, run:

```sh
a-stack session recover-transfer --workspace WORKSPACE_ID --session SESSION_ID \
  --transfer-id TRANSFER_ID --destination-stopped
```

For a remote source, add `--remote NAME` with its owner credential. `--destination-stopped` is your explicit confirmation that its destination copy is stopped or discarded. The CLI refuses a missing or false confirmation before making any request, and the server checks it again. A missing transfer ID and a malformed one have distinct errors. Never restart that copy or resume the old transfer after recovery. Once recovery succeeds, remove the obsolete local recovery journal before starting a new transfer. Recovery restores the source's earlier open/closed state; it does not import destination changes or migrate credentials/hooks back. Use the original source credentials and re-enroll hooks if necessary. A previously closed Session remains closed and can then be reopened normally. Only the current sealed outgoing transfer is recoverable. An exact retry returns the same result without applying recovery again, and an old transfer cannot recover a newer cutover. Recovery is never automatic.

Tasks, graph edges, mail and acknowledgements, reports, history, Agent identities and needed standing orders move together. Opaque IDs, revisions and per-Task mail sequence numbers stay. Database-local integer history row keys are reassigned, retaining order and content. Conflicting destination IDs, Agent names or nonempty standing orders stop the import. Browser grants, source capability hashes and local notice-delivery batches are not copied. In-flight notices become uncertain rather than being sent again. Agent retry tombstones move with their Session. Sealing or activating a Session refreshes claim-overlap warnings in other Sessions of its Workspace.

Transfers currently accept snapshots up to 64 MiB, allow 5 minutes to send or receive one, and require the same schema and transfer format on both services (currently format 2). Upgrade both services and start a fresh transfer after a mismatch. Imports and exports require the service owner before the server reads the request body. Friends cannot export transfer snapshots, supersede the owner's transfer, receive release proofs or spend its export budget. Export requests use the normal API size limit. Each service processes one import or export at a time, returning a retryable `rate_limited` error to others. A Session can prepare at most 16 new exports per UTC clock hour on each service. The budget survives service restarts and is shared by the service owners, not invited Session Operators. Moving the server clock backwards does not refill it; its stored window must pass before a fresh allowance is available. Further exports return retryable `rate_limited` with a retry delay until the next hour; retries of the current prepared transfer do not consume the budget. Failed exports roll back their budget use. Larger Sessions fail before cutover. Staged data and read-only source recovery rows remain private service data; only the destination is writable. `a-stack new OTHER --orchestrator NEW` skips these recovery copies when checking existing Agents. Their Agent names remain reserved in the local Workspace so a later unshare can restore them without a name conflict; choose a new Orchestrator name.

## Security boundary

- Remote URLs must be HTTPS origins without credentials, a path, a query or a fragment. Certificates are verified normally. Clients ignore proxy environment variables and never follow redirects.
- The service accepts only its loopback Host or its exact configured MagicDNS Host. An Origin must match the URL for that Host. There is no wildcard Host allowance or CORS.
- On the configured Serve Host from a loopback peer, `Tailscale-User-Login` and `Tailscale-User-Name` become request attribution. Serve strips client copies and supplies its own. Missing headers, such as on tagged devices, produce no actor. Non-ASCII names are decoded from Serve's RFC 2047 header encoding. Requests marked by Serve as Funnel traffic are rejected. These headers do not replace bearer authorization, except at enrollment endpoints, which also require a valid one-time code. Operator actions record the login and display name in history; answers also keep them on the question and its Task mail.
- The configured Serve Host exposes only database ID, instance ID and version at unauthenticated `/v1/health`. Data endpoints retain their bearer and instance checks. Local health remains authenticated.
- Processes on the server can forge proxy headers by calling loopback directly, but those headers alone cannot enroll an owner or Session Operator: the one-time code is also required. Keep codes private. Do not host untrusted local users there. Tailnet ACLs and HTTPS do not protect the backend from them.

## Operator labels

Operators with the same scope remain equal. Labels identify who made a change; they are not accounts or permissions. The service records the trusted login and display name for Needs you answers, standing-order changes, Session close/reopen, Orchestrator appointments, view issue/revoke and Agent credential changes. Agent actions keep their Agent identity, even when sent through Serve.

The view shows the answerer's display name, or `Operator (login)` when no name is supplied, and the answer time. `task history`, `task show`, answer mail and mutation receipts include `actor_login` and `actor_name` when available. A retry returns the original receipt and actor. A second answer with a new operation ID names who already answered and when; it never replaces the answer or sends another mail.

Local requests, SSH forwarding, missing identity headers and older history have no actor fields and read as `Operator`. Names are plain text. The login is retained separately from the display name.

## SSH fallback

For an existing local-only service, keep it on a fixed loopback port and forward that same port:

```sh
# On the server:
a-stack serve --listen 127.0.0.1:41677

# On your laptop, if that local port is free:
ssh -N -L 41677:127.0.0.1:41677 server
```

You can open the server's one-time view link through the tunnel. Keep its fragment private. For CLI use, securely copy the server's `service.json` and the appropriate credential into a private client directory outside any checkout, then give that directory with `--state-dir` and the credential with `--credential-file`. Refresh the discovery file after a server restart; its instance ID changes. Do not start a local service on that directory.

`connect` does not accept plain HTTP, including the SSH tunnel. The fallback uses local discovery instead. Both ends must use the same port so the Host check passes. SSH forwarding supplies no Tailscale identity labels.
