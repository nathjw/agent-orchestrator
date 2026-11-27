# Readable coordination posts in Chat

Implementation plan, 2026-11-27:

1. Present agent messages, reports, completion receipts and passive progress with
   a shared thin-only card: sender/task name, plain-language event, timestamp,
   readable content and existing host-scoped session/artifact links.
2. Recognize only the daemon's known completion envelope. Lead with the response
   excerpt and recorded outcome; retain the exact original in a collapsed
   technical-details disclosure. A finished turn never implies a finished PR.
3. Resolve names from the Chat link provider's owning-host workspace snapshot.
   Retain unavailable identities in details without guessing another host.
   Preserve unknown text, human messages, native history and agent inputs.
4. Verify parsing and actual Chat integration, older formats, unavailable senders,
   failure/uncertainty, reports and mid-turn guidance. Compare base/head in an
   isolated sandboxed Electron fixture; run affected CI checks, thin packaging
   and the capability audit. Record precise validation gaps and merge seams.

No daemon/API, IPC, network permission or execution behavior changes are needed.

## Implementation and merge seams

`thin-client/renderer/CoordinationPost.tsx` owns the thin-only presentation.
Shared Chat's `FromAgent`, `WorkerUpdateRow`, `OriginMessage`, `SteerMessage`
and passive-progress dispatch select it only under `VITE_AO_THIN_CLIENT`.
The orchestrator's direct-steer run delegates to `SteerMessage` so attachments,
annotations and delete-delivery warnings retain their normal renderer.

The pure `coordination-post.ts` parser recognizes the exact private daemon
completion/assignment envelope, its result command and footer. Unknown or partial
formats stay ordinary text. Completion labels describe the response, rather
than asserting a finished task/PR. Combined results keep unsuccessful child
facts visible. Excerpts are labelled as excerpts; missing text stays missing.
The original envelope, request IDs and delivery guidance remain in a native
`details` disclosure. Existing registered artifact links remain actionable.

Name resolution reads the surrounding Chat link provider's workspace snapshot,
which is scoped to the owning host. Missing/ambiguous names fall back to Agent;
their recorded identity remains in details. Earlier superseded reports carry a
context note. Human and provider-authored messages retain their normal paths.
The existing plain-prose reference hook is shared in `chat/agent-prose.ts`, with
its `WorkerUpdates` export preserved. It keeps session mentions and paths useful
without introducing a second link/navigation implementation.

The queue parser also recognizes saved-task launch and needs-attention notices.
It presents the recorded reason and a named lead link when available, keeping
executable paths, attempts and delivery commands in details. A launch request
never claims the saved task has started. Unfamiliar queue envelopes remain text.

The native fixture's `AO_THIN_SMOKE_COORDINATION_ONLY=1` mode exercises nine
post states. Set `AO_THIN_SMOKE_COORDINATION_BASELINE=1` against the base app with
the same fixture script to obtain matching before captures. No prompt is sent.
Normal upstream Chat formatting remains available outside the thin build.
