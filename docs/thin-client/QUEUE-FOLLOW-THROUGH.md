# Queue workflow follow-through

Owner-authorized repair, 2026-11-26. The local test-build worker committed its
change but stopped before pushing/opening a PR. Its completion subscription
worked; generic freeform publishing instructions, shell-only inspection and
missing stalled-work handling prevented the configured queue workflow finishing.

## Contract

- A saved queue item is an explicit project workflow: implement, verify, commit,
  push its task branch and open/claim a PR, address configured review/CI feedback,
  then reach Ready or let the daemon merge when Auto merge is saved. Supply this
  authoritative context to the lead and supervising orchestrator. Preserve direct
  human read-only/local-only/stop restrictions; report conflicts rather than
  overriding them. Extra task agents still follow only their individual brief.
- Give sandboxed agents narrow AO tools for inspecting this item's state/results,
  reading its registered artifacts and messaging its existing lead. All routes
  enforce project/session ownership, saved queue intent and normal lifecycle
  restrictions. No generic shell/CLI/API proxy, new listener or blanket Bypass.
- Every corrective message is a durable coordination request with completion
  notification. Stable caller-supplied request identity makes retry idempotent.
  Use steer for an active correction; queue for work that should wait.
- Detect a completed requested turn with settled children and no PR as Needs
  attention. Keep the lane reserved and deliver one durable, idempotent notice to
  the original orchestrator for that ended request boundary. Never use an unknown
  runtime probe as proof, wake an explicitly stopped/locked agent, replay work
  after Stop/cancel or repeatedly notify on unrelated CDC traffic.
- Active corrective work or an observed PR clears this specific attention state;
  ordinary Ready/review/merge guards still decide completion. Other merge/startup
  failures keep their existing explicit recovery behavior.

## Implementation and validation

1. Queue-owned standing instructions plus per-item startup/follow-up context;
   freeform sessions keep their existing publishing scope.
2. Typed service/API inspection and messaging boundaries, bounded artifact reads
   through the existing preview-file boundary, narrow MCP/CLI operations.
3. Event-driven attention reconciliation using durable request IDs and the
   existing coordination outbox; preserve Stop/cancel and wakeup fences.
4. Regressions for queue provenance, scope, invalid arguments, error envelopes,
   follow-up subscriptions/idempotency, stalled/active/unknown states and races.
   Regenerate SQL/API artifacts as needed; run complete affected suites, private
   checks, races, vet and pinned lint. Existing Needs attention presentation
   should suffice without desktop execution changes.
5. Commit/push cohesive changes, document merge seams and tested limits. Back up
   and update the local daemon safely while preserving active providers. Refresh
   only idle controllers that need new tool definitions, and validate the existing
   worker's authorized workflow without duplicate leads or blind retries. ASB
   deployment is separate unless needed for the authorized validation.
