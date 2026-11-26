# Agent CLI transport

Owner-authorized implementation, 2026-11-26. Replace the queue MCP workarounds
with a shared, sandbox-compatible transport for normal `ao` commands. Cover
Codex, Claude Code, OpenCode and dsh, fresh and restored Chat/Terminal sessions,
and native reviewers. Retain the unrelated HTML/browser tools.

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
signed envelope into its own 0700 mailbox. fsnotify wakes the daemon and client;
there is no agent polling script. Requests are limited to 16 MiB, envelopes to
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

Full suite/rollout results and implementing commit references are recorded below
after verification; do not infer a full CI pass from the focused checks above.
