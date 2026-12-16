# Messaging history integration

Messaging 6/6 verifies the merged metadata (#70), outgoing events (#71), delivery
projection (#78), compact rows (#80) and specialized intents (#83). It fixes three
integration defects without changing the daemon's delivery contract:

- An older loaded page could retain a queued source after its promotion. Page
  merge now retires exact source turns named by carrier links and removes the
  selected user prompt represented by an accepted steer. Earlier carried content
  remains at its carrier. Failed/pending steer attempts do not retire sources.
- Turnless outgoing, passive-progress and pause activities between a turn's rows
  previously sorted after all of its later output. Thin Chat now places them
  inside that interval or at the still-active turn’s tail, retaining source sequence and recorded times. Notices
  remain outside completed-work folds; ordinary prior commentary can still fold.
- A settled source turn/activity could push unresolved message facts below the
  remote refresh floor. Queued/unconfirmed v1 presentations now remain eligible
  for the existing bounded tail refresh. When the row/byte budget omits a cached
  unresolved source, the refresh reconciles its bounded history window (including
  older loaded pages). Truncated windows continue only over the omitted mutable
  range, and branch changes abort reconciliation. Settled rows stay cached; a
  receipt replaces the same source without a per-row receipt API or new polling.
  A truncated tail is reused instead of fetching the same newest page twice.

Pages from another conversation or active branch are excluded from merging.
Host identity remains part of query, navigation and disclosure scope. Neither
sequence placement nor removal of stale queue controls manufactures Processed.
The daemon's source/carrier projection remains authoritative, including when the
carrier is outside the loaded page.

## State, intent and clocks

| Row | Visible delivery fact | Clock and limits |
| --- | --- | --- |
| Incoming queued | Queued | Immutable source message creation; queue reorder is not a new enqueue. |
| Incoming input awaiting a provider receipt | Awaiting confirmation | The exact input or drain carrier is bound and running. No processing clock yet. |
| Incoming accepted input | Processed | Exact provider input receipt or accepted steer; retain original queue time when recorded. |
| Incoming uncertain | Delivery unconfirmed | No completion-derived receipt or guessed time. |
| Removed input | Cancelled when the source says so | No invented processing time. |
| Outgoing accepted | Sent | Source acceptance only; never recipient processing. |
| Outgoing rejected/uncertain | Failed / Delivery unconfirmed | Diagnostics remain visible; tool success alone is insufficient. |
| Passive progress/pause activity | Recorded | Activity recording time; no input/wake is implied. |
| Coalesced source reports | Unknown unless separately proven | A carrier does not prove every retained report was included. |
| Legacy/native/unknown version | Conservative fallback | Original text and identifiers remain readable; absent facts stay absent. |

Processed means recorded inclusion in agent input. Intent, requested-response
outcome, worker progress claim, and authoritative task/PR lifecycle remain
independent. Done reports and completed callbacks do not prove a merged PR.
See [message presentation](message-presentation.md),
[metadata](message-metadata.md) and [outgoing facts](outgoing-messages.md).

## Coverage matrix

Paths below are relative to `frontend/src` or `backend/internal` as marked.
Tests use fakes, recorded readers and disposable stores, never live prompts.

| Area | Repeatable coverage | Boundary |
| --- | --- | --- |
| Multiple queued prompts; later promotion; source deduplication | Frontend `thin-client/renderer/queued-messages.test.tsx`; `renderer/hooks/mergeConversationPages.test.ts`; backend `service/chat/steer_test.go` | Includes stale loaded source turns, earlier prefix ordering and remount. |
| Queue drain, report piggyback, callbacks | Backend `service/chat/batch_test.go`, `service/report/message_metadata_test.go`, `service/coordination/message_metadata_test.go`; frontend `ChatWorkspaceWorkerUpdates.test.tsx`, `message-intent.test.tsx` | Source envelopes and earlier outcomes remain separate from delivery. |
| Rejection, ambiguity, idle fallback, retry/restart | Backend `service/chat/steer_test.go`, `batch_test.go`, `storage/sqlite/store/message_presentation_integration_test.go`, `session_manager/outgoing_message_test.go` | Includes uncertain no-redispatch and immutable receipt recovery. |
| Removal, stop, lock, archive | Backend `service/chat/steer_test.go`, `steer_withdraw_test.go`, `task_agents_test.go`; `session_manager/task_agents_test.go`, `archive_chat_integration_test.go` | Existing gates retained; native Terminal readiness is not a read receipt. |
| Active and completed turn placement | Frontend `thin-client/renderer/chat-notices.test.tsx`, `renderer/components/chat/ChatSteer.test.tsx`; native history fixture | Sent/Recorded stay between preceding and subsequent output; no generic work-fold hiding. |
| Reload, older pages, bounded tail, branch switch | Frontend `renderer/hooks/mergeConversationPages.test.ts`, `useConversation.remote-tail.test.ts`; backend `storage/sqlite/store/message_presentation_integration_test.go` | Delayed receipts refresh; carrier-outside-page lookup stays daemon-owned. |
| Host reconnect and colliding IDs | Frontend `useConversation.remote-tail.test.ts`, `thin-client/renderer/MessageRow.test.tsx`, `Sidebar.test.tsx` | One host's history/disclosure does not leak into another. |
| Native/provider reconciliation, hibernation | Backend `service/chat/controller_reconcile_test.go`, `controller_recovered_test.go`, `controller_persistent_test.go`; `session_manager/archive_chat_integration_test.go` | History remains readable; hibernation or completed native turns are not acceptance proof. |
| Main lead, Orchestrator, standalone, extra agents, reviewers | Frontend `MessageRow.test.tsx`, `ChatWorkspaceWorkerUpdates.test.tsx`, `SessionChatSurface.test.tsx`, `ReviewerChatSurface.test.tsx`; backend task-agent tests | Shared Chat contract plus surface tests; not every surface/provider combination has a separate native capture. |
| Missing names, legacy/unknown metadata, human/tool text | Frontend `MessageRow.test.tsx`, `message-intent.test.tsx`; backend `TestPresentationDoesNotClassifyNativeOrHumanText` | No role=user/prose-only upgrade to structured agent provenance. |
| Outgoing tool/structured duplication | Frontend `MessageRow.test.tsx` | Only exact single-command correlations deduplicate; compound, failed and ambiguous tools survive. |
| Intents, urgent content, artifacts, keyboard, themes/widths | `frontend/scripts/message-intents-fixture.mjs`, `message-rows-fixture.mjs`, `message-history-fixture.mjs`; MessageRow/intent tests | Production renderer in sandboxed Electron with disposable fixtures; English visual captures, all locale catalogs remain covered by the frontend i18n suite. |

## Provider evidence

| Provider | Existing adapter/recorded-reader coverage | Delivery limitation |
| --- | --- | --- |
| Codex | `adapters/chatdriver/codexappserver/history_test.go`, `provider_scope_test.go`; `TestMessagePresentationCapturesOnlyAuthoritativeSendReceipt` | Eager SendTurn admission can record Processed. Historic/native imports are not backfilled. |
| Claude Code | `TestMessagePresentationDeferredPromptReceipts`, ACP driver, prompt failure and recovery suites | The successful ACP prompt reply confirms the bound input and linked drain followers. The local start and generic completion alone carry no receipt. |
| OpenCode 2 | `adapters/chatdriver/opencodev2acp` suite and ACP history replay | Same deferred-admission limit; recorded replay does not establish universal reads. |
| dsh | `adapters/chatdriver/deepseekharnessacp/native_history_test.go` | Preserves order/identity and rejects unsettled/unrenderable input. Deferred Chat admission and native history do not imply Processed. |

Chat and native Terminal facts are deliberately different. Native outgoing Sent
requires an exact matching acceptance receipt; pane activity, runtime creation
and turn completion alone remain insufficient. No real-provider end-to-end or
paid-model acceptance run is claimed.

## Native smoke commands

Use a separate checkout, its own `npm ci`, and disposable `AO_DATA_DIR` as described
in [development](development.md). The smoke harness creates scratch host fixtures
and desktop state and verifies sandboxing; it never sends a conversation prompt.
From the checkout root:

```sh
npm ci
npm --prefix frontend run thin:package
npm --prefix frontend run thin:audit
AO_THIN_SMOKE_MESSAGE_HISTORY_ONLY=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_MESSAGE_ROWS_ONLY=1 npm --prefix frontend run thin:smoke
AO_THIN_SMOKE_MESSAGE_INTENTS_ONLY=1 npm --prefix frontend run thin:smoke
```

For matching base captures, run the current fixture scripts against base production
assets with `AO_THIN_SMOKE_MESSAGE_HISTORY_BASELINE=1`. History covers queued,
steered, drained, uncertain, cancelled and live-tail states at 980px/light and 390px/dark,
including Details Enter/Space, row counts and reload. The existing ten-row matrix
adds all four width/theme combinations; the twenty-intent matrix covers urgent
reports, callbacks, mixed joins, workflow and pause context. Screenshots are
registered session evidence, never committed repository assets.

## Merge seams and limits

Keep changes to the read projection in the daemon; do not infer receipt times in
page merge or native readers. New message sources must preserve stable source IDs,
carrier links and revision invalidation. Carrier relations retire queue controls,
not the original enqueue timestamp or report provenance. Exact outgoing command
correlation is independent of placement. Queue/steer priority, notification policy,
stop/lock/archive rules, host authentication, CSP and sandboxing are unchanged.

Final executed checks, screenshots, PR reference and precise platform/environment
limits are recorded in the registered session handoff. Linux packaging does not
establish macOS/Windows packaging; locale catalogs do not establish native layout
verification in every language. No deployment or release publishing is validation.
