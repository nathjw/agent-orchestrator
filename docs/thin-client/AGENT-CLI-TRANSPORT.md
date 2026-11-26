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
