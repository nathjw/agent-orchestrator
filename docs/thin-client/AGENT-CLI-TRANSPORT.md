# Agent CLI transport

Owner-authorized implementation, 2026-11-26. Replace the queue MCP workarounds
with a shared, sandbox-compatible transport for normal `ao` commands. Cover
Codex, Claude Code, OpenCode and dsh, fresh and restored Chat/Terminal sessions,
and native reviewers. Retain the unrelated HTML/browser tools.

## Final main rollout (2026-11-27)

PRs [#6](https://github.com/nathanw-io/agent-orchestrator/pull/6) and
[#7](https://github.com/nathanw-io/agent-orchestrator/pull/7) are merged. All five
private build jobs passed for each: Linux, Windows, both Mac desktops and the
complete daemon Docker bundle/smoke check. The final deployed code is main
`4da037c48464ac0b99bfd627c6ff1c834624f7d4`, including the cancelled-session archive
fix `a4786fe059`. Subsequent rollout documentation does not change that code.

- Both daemons use executable SHA-256
  `5979df0f42444e46b325bb0278c0eece400e7623e49981b32cc8cbbca34dcc1f`.
  Complete bundle SHA-256:
  `0623bd44116a03e609388d8b362f4c9cf2a5506187f9e74d24b15cb9ae08ad87`.
  The exact main daemon was built against the matching, checksummed runtime from
  the successful PR #6 Docker build. ACP/tmux/browser inputs and SQLite
  compatibility are unchanged; no migration or dependency change was needed.
- Local `ao-host.service`: PID `1174086`, release
  `~/.ao/local-host/releases/20261126135406-4da037c48464`. Its latest online backup
  is `data/private-update-backups/agent-cli-transport-20261126T135406Z` beneath
  `~/.ao/local-host`. All eight original sessions, native identities, messages,
  settings, saved review results and 161 artifact hashes are preserved.
- ASB `asb-harness-orchestrator.service`: PID `481222`, source/hash verified from
  the actual process. Backup:
  `/data/.config/harness/orchestrator/data/private-update-backups/agent-cli-transport-20261126T135409Z`.
  All 108 original sessions, eight projects, 70 artifact files, three pairings,
  exact settings, native/reviewer identities and all three frozen queue items
  pass preservation checks. SQLite integrity and authenticated secondary API
  checks pass; the existing SSH forward remains in use.
- Existing transport-equipped providers were retained during daemon replacement.
  The actual local Codex orchestrator and ASB OpenCode orchestrator pass ordinary
  CLI status/session/preset calls with their original native launch credentials.
  Earlier Claude and dsh evidence remains recorded below. No production model
  prompt was sent for rollout checks. Idle Claude may hibernate normally.
- The requested cancelled navigation task, `agent-orchestrator-3`, is now archived
  through the normal API; its cancellation hold remains intact. Its history and
  artifacts remain. The clean worktree was released after saving a validated
  snapshot and transcript under
  `~/.ao/local-host/data/private-update-backups/cancelled-navigation-session-20261126T135515Z`.
  The source snapshot is commit `0b111cfb8470a470da4ac38871c19a3169f10eb0`.
- The thin client is rebuilt from the same main code, audited (649 archive entries,
  no excluded SDK/runtime modules) and running against both saved hosts. Package
  `app.asar` SHA-256:
  `53a57012456975f211648a6d76a34c8f1bda244d12df71277800a7e308d9a111`.
  A stale instance from this checkout was closed. Only the derived remote-view
  IndexedDB/quota cache was backed up and regenerated after an open failure;
  preferences, Local Storage, Session Storage and credentials were retained.
  Cache backup: `~/.ao/thin-client/profile-backups/remote-view-cache-20261126T140854Z`.
- Local `main` now tracks private `origin/main`. Its previous upstream-tracking
  tip is retained as `upstream-main-before-private-sync-080a1a2a58`; it was not
  reset or pushed over. The earlier stage records below are historical.

## Contract and plan

- The CLI remains an HTTP API client, with no direct storage/runtime execution.
  Agent calls authenticate through a session-scoped local IPC gateway using the
  existing handlers/services. The primary loopback listener and paired remote
  listener retain their existing behavior; no extra TCP listener is introduced.
- Unix HTTP handles reachable local IPC. A bounded filesystem request/response
  transport handles Linux sandboxes that deny all connections. A real Codex
  0.172.0 probe confirms read-only/network-enabled Unix IPC succeeds, while a
  network-isolated profile blocks Unix IPC but permits a specifically granted
  request directory. Grant that directory only, retaining existing workspace,
  approval and network restrictions.
- Issue protected credentials and endpoint environment from the daemon for
  agents and reviewers. Bind requests to their saved identity/role rather than
  trusting agent-supplied caller headers. Restrict reviewers to their own review
  inspection/submission/activity; refuse unrelated runs, management and files.
  Ordinary agents retain project-scoped coordination/session/artifact commands.
  Preserve service lifecycle, Stop/cancel, permissions and PR/review fences.
- Prefer IPC whenever its launch environment is present; an IPC failure must
  not silently switch to the unrestricted loopback API. Never replay a mutation
  merely because its response was lost. Retain API error envelopes, request IDs,
  cancellation and existing idempotent command retries.
- Update status/liveness so a hidden PID is not proof of daemon death. Verify
  actual endpoint identity/health instead. Audit other CLI connection helpers.
- Remove `work_queue_launch`, `work_queue_inspect`, `work_queue_read_artifact`,
  `work_queue_message` and `work_queue_claim_pr` from the AO MCP catalog. Keep
  their useful CLI/service behavior and durable queue completion notifications;
  rewrite agent guidance around the normal CLI. Retain accepted request bytes
  and explicit legacy guidance rather than replaying already-dispatched work.
- Test authentication/scope, malformed/symlink/oversized IPC, cancellation,
  daemon restart and uncertain results; exercise actual sandbox commands and
  all four harnesses. Run affected full suites, private/race/lint/type checks,
  document platform gaps, create a PR and follow repository merge rules.
- Back up and update the separate local daemon while preserving active work.
  Refresh idle controllers to pick up the new environment. Validate review
  submission without resetting approvals or manufacturing a verdict; reuse
  already-posted GitHub reviews during any authorized reviewer-owned recovery.

## Upstream merge boundary

Keep the private transport launch wiring behind `ao_local`. Shared CLI and
adapter changes should be additive and inactive without the daemon-issued
transport environment. The desktop remains remote-only. Keep the security
profile, excluded upstream code and normal upstream tests intact. Record the
implementing commits and real deployment evidence here and in CHANGES.md.

## Implemented transport

`backend/internal/agentcli` carries bounded HTTP requests to the daemon's existing
router. Production wiring creates it only in `ao_local`; shared adapters are
inactive without its protected launch environment. CLI commands retain their
existing arguments, response decoding, API errors and request IDs. User CLI calls
outside an AO agent retain the ordinary loopback connection. A hidden daemon PID
now triggers an identity/health check instead of declaring a healthy daemon dead.

The daemon exports `AO_CLI_SOCKET`, `AO_CLI_MAILBOX`, `AO_CLI_IDENTITY` and
`AO_CLI_SIGNING_SEED`. The seed is secret and intentionally inherited by the
agent's shell children. DSH scrubs credential-shaped `*_KEY` names, so a generic
API-key variable is unsuitable. Never print the seed, put it in argv, persist it
in provider settings, or add it to task prompts. The transport stores public
verifiers only. A fresh launch gets a new signing key; a surviving provider's
public verifier remains valid after a daemon replacement. Stable mailbox paths
preserve its original sandbox grant. Session creation epochs prevent a deleted
identity from acquiring a newly created session with the same name.

On Unix, the endpoint is `<AO_DATA_DIR>/agent-cli/api.sock` (0600). The path must
fit the portable 103-byte Unix socket limit; use a shorter AO_DATA_DIR if needed.
Windows uses an owner/SYSTEM named pipe and protected, inheritable directory ACLs.
The private daemon distribution remains Linux; Windows/macOS native behavior
requires separate validation.

If a sandbox refuses the initial socket connection, the CLI writes an Ed25519
signed envelope into its own 0700 mailbox. The daemon's shared fsnotify watcher
receives requests. The CLI checks only its nonce's reply file every 50 ms until
the response or cancellation, without creating a per-call filesystem watcher.
This avoids intermittent `couldn't initialize inotify: too many open files`
failures when concurrent CLI processes compete for Linux's per-user inotify
instance limit; saving the same work item again only retried that allocation.
Reply detection can add up to one polling interval. Deploy the updated CLI
executable as part of the private daemon bundle; an existing agent invoking a
pinned older release path still uses the old wait behavior. No thin desktop
rebuild or host limit increase is required. Requests are limited to 16 MiB, envelopes to
24 MiB, and 64 concurrent dispatches. Expiry, nonce, method, path, body and the
small forwarded-header set are signed. Mailbox reads reject symlinks and
nonregular/oversized files; writes use confined atomic replacements. Cancellation
reaches the existing handler context. A durable dispatch claim/reply journal
prevents the same envelope running twice across restart. Expired claims are
removed after 25 hours. A lost response after connecting never causes a second
filesystem dispatch: report uncertainty and inspect the existing receipt before
retrying the action. Incomplete launch credentials fail closed and never fall
back to unrestricted loopback HTTP.

The broker assigns the saved caller rather than accepting a caller header from
the shell. Normal agents have project or standalone-task scope, including
coordination joins, activity hooks, artifacts, renders, presets and queue actions.
Reviewers have a separate role restricted to their own review inspection,
activity and exact saved-run submission. Neither role can use host administration
or cross-project operations. Existing services still own lifecycle, Stop/cancel,
lock/archive, original queue caller, review-run/head and SCM ownership checks.
This is a local capability boundary, not isolation between hostile processes
running as the same OS user; the ordinary host loopback API remains unchanged.

Providers started before this transport was installed need an idle Stop/Resume
to receive the new launch environment. Upgrading the daemon cannot inject a
credential into an already-running shell. Preserve active work and refresh it
only after it becomes idle; providers that already have transport credentials
survive subsequent daemon replacements without that refresh.

## Harness and merge seams

- Session-manager runtime environment and reviewer launcher issue protected
  credentials on fresh/restored Chat and Terminal launches. Reviewer terminal
  adapters receive the same launch context before building sandbox settings.
- Codex app-server reads configured writable roots and adds just the mailbox
  and existing additional directories. Per-turn approval changes retain those
  roots. Read-only Chat reviewers keep their filesystem read-only and use Unix
  IPC. Terminal workers get the equivalent `--add-dir` grant.
- Claude Code merges one mailbox write grant into its existing Bash sandbox
  settings; macOS can additionally allow the exact socket. No sandbox disabling,
  all-sockets grant or general network access is added. ACP uses SDK flag settings;
  Terminal uses the existing combined `--settings` argument.
- dsh extends its existing session-artifact sandbox overlay with the mailbox;
  DSH_HOME and provider settings are preserved. OpenCode inherits the same launch
  environment and needs no additional filesystem/sandbox override.
- Remove the five `work_queue_*` MCP tools and their private dispatchers. Keep
  HTML/browser tools, the CLI commands and original scoped queue services. All
  new queue instructions use the pinned CLI, including Codex. Existing accepted
  queue payloads remain byte-identical; legacy instructions explain how to use
  their saved item/attempt IDs with the CLI without dispatching another lead.
- Reviewer instructions permit reusing a verified, already-posted GitHub review
  on the same target head when only AO bookkeeping failed. Existing review state
  guards remain authoritative; humans must not synthesize an approval/result.

No API/schema migration, desktop build, provider installation, new TCP listener,
cloud capability, telemetry or approval relaxation is part of this change.

## Verification

Transport regressions exercise Unix and filesystem HTTP, attributed callers,
project/reviewer scope, foreign run IDs, saved joins and native hooks, filtered
listings, cancellation, confined files, oversize rejection, altered signatures,
durable uncertain delivery, no fallback after a lost socket response, expiry
cleanup, partial credentials and adoption after daemon replacement. Adapter
regressions preserve existing Codex roots/read-only policy and confine Claude/dsh
grants. CLI tests use the real broker with ordinary status, queue and review
commands; removed MCP tools are rejected while HTML tools remain available.

The Linux inotify regression installs a process-local seccomp filter in a CLI
subprocess, making `inotify_init1` return `EMFILE` while leaving the parent broker
and host limits untouched. It reproduces the original launch error before the
fix, then verifies one successful dispatch and mailbox cleanup afterward.
Concurrent filesystem calls also verify that each receives its own reply;
the existing cancellation and uncertain-delivery tests retain their guards.

The opt-in Linux check runs the actual Codex sandbox executable, with no model
request, and executes the built private CLI inside a network-isolated worker and
a read-only reviewer. Both pass, including reviewer submission:

```sh
AO_CLI_LIVE_CODEX=/absolute/path/to/codex \
AO_CLI_TEST_BINARY=/absolute/path/to/private/ao \
go -C backend test ./internal/cli -run '^TestAgentCLILinuxSandbox$' -v -count=1
```

An isolated ASB daemon on 127.0.0.1:4017 exercised real Chat shells with Codex,
Claude Code, OpenCode 2 and dsh: `ao status --json`, `ao session get
"$AO_SESSION_ID"`, and `ao agent-preset list`. OpenCode session 7, Claude session
9, dsh session 10 and Codex session 11 in project `cli-transport-eval` complete
those checks. Only the exact read-only Claude commands received Allow Once;
approval defaults were preserved. ASB's Codex 0.171 sandbox fails before shell
execution with `bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted`, so
its live model check used explicit bypass on that throwaway fixture only. This
does not count as an ASB sandbox pass; actual sandbox coverage is the local
Codex 0.172 check above. No production ASB project or daemon was modified.

## Suite results and local rollout

Implementation: `9068a26744`, standalone metadata fence `e44276751d`, after plan
`261b4ee42f`. The E2E status/ownership expectations are in `917e036f5e` and
`42d7269199`; the pre-existing OpenCode restore fixture is repaired in
`a91a77f06f`. No default branch or existing PR workflow was bypassed.

The complete affected CLI, daemon, session-manager, review, coordination/queue,
agent/Chat adapter and skill suites pass with race detection. Use the CI settings
for broad runs, including `umask 0022` and
`GOFLAGS='-gcflags=modernc.org/...=-race=false'` (our code remains race checked).
The Linux native CLI E2E suite passes, including ordinary IPC commands and the
new unreachable-endpoint/run-file preservation behavior. Private transport,
private daemon security and dsh artifact/mailbox-grant checks pass. Go build/vet,
178 thin tests and frontend typecheck pass. Windows transport tests cross-compile;
no native Windows/macOS execution pass is claimed.

Broad validation gaps are explicit:

- The full pinned lint run reports 16 existing findings, reproduced on the
  untouched base `1364836ae4`. The committed change has zero new findings.
- The full Go race run reaches unrelated Cue interactive-shell failures on this
  host: bash prompt/history timing and an absent `zsh` executable. Baseline
  interactive-history tests reproduce the failure. Two `pkg/agentcreds` keychain
  account-isolation fixture failures also reproduce on the untouched base.
  This is not a clean full-tree pass. The invalid OpenCode fixture found by that
  run is repaired and its full package passes on rerun. All other package suites,
  including SQLite/store, integration, Chat and session manager, finish passing;
  no data race is reported.
- A blanket `ao_local` run of preserved upstream tests expects features that the
  private profile deliberately excludes (browser CLI, Cloud/telemetry and Unreal,
  as well as different prompt/interface policies). Do not label that run passed;
  the focused private-boundary tests and affected compatible suites pass.
- Docker fresh-install validation cannot access this host's Docker socket.
  Native macOS/Windows and complete cross-platform package jobs require CI.
  The desktop artifact itself is unchanged.

The separately managed local `ao-host.service` runs source
`e44276751d93625bd6525e91a61a7d9ab44ece0a`, PID `1130948`, from
`~/.ao/local-host/releases/20261126125603-e44276751d93`. Executable SHA-256:
`48d4fd7529a668836a430ddbf0257ff59ba1c09262e02b1bc712fc1c16f5e6dd`.
Existing private ACP/Node/tmux resources are reused. The thin desktop needs no
rebuild for this daemon/CLI change.

The online SQLite/settings/pairing/transcript backup is
`~/.ao/local-host/data/private-update-backups/agent-cli-transport-20261126T124816Z`;
integrity/quick-check are `ok`. All eight session/native identities, harness/model/
approval settings, retained messages and review results survive. All 161 artifact
hashes match. Five previously idle controllers were stopped through the normal
process-only API and resumed without a new prompt; already exited agents remain
exited. Independent reviewer processes were stopped without archiving their
retained reviews. The refreshed Codex orchestrator and Claude standalone provider
both pass ordinary status/session/preset CLI calls using their own native launch
credentials, which were kept private. No model prompt was sent during rollout.

Authenticated access remains strictly loopback-only on port 3011: identity is
200, unauthenticated projects 401, authenticated projects 200. ASB production
remains ready at PID `375227`. The isolated four-harness evaluation daemon and
all its agents are stopped; 11 setup/evaluation session histories remain in
`~/.ao/cli-transport-eval/evaluation-results.json` on ASB, outside production data.

The change is published as private PR #6. The repository transfer left both
previously selected private build workflows disabled; their owner-authorized
selection is restored: only **Private test builds** and **Private ASB bundle**
are active. All other workflows remain disabled. Remote build results must be
checked separately from the local verification above.
