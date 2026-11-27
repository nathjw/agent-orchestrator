# Adversarial review panels

Implementation plan: preserve existing manual and automatic review triggers and
the main reviewer selection. Add an optional, separately configured roster of
adversarial reviewers to project and work-item settings.

The daemon snapshots each roster with the PR heads and launch settings. Supporting
reviewers independently inspect the same heads and submit internal reports. They
do not publish provider reviews or decide readiness. After every supporting run
succeeds, the main reviewer receives all reports, independently checks their
claims against the code, and publishes the single final review through the
existing workflow. A failed, cancelled or stale member cannot silently count as
an approval. Cancellation and restart recovery use persisted run relationships;
no agent waits or polls for another agent.

Implementation order:

1. Add independent reviewer slots and durable panel/run facts in an additive
   migration; preserve existing reviewer identities and history.
2. Add report-only prompts, completion barriers and recovery in the daemon.
3. Add host-scoped roster controls to thin project and queue settings.
4. Verify lifecycle, submission isolation, readiness, contracts and native UI;
   record exact validation gaps and upstream merge seams in the change ledger.

The desktop remains a remote supervisor. It gains no execution, filesystem,
credential, listener or preload capability. A compatible private daemon is
required for panel reviews.
