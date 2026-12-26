# Architecture

The Electron client is a remote supervisor. The Go daemon owns execution, storage, Git workspaces, harness authentication, agent processes, queues, and review lifecycle. This boundary is identical when both run on one machine.

| Location | Responsibility |
| --- | --- |
| `android` | Kotlin launcher, bundled WebView assets, restricted messages, verified secondary transport and encrypted device registry |
| `mobile` | Android React entry, pairing, host selection and mobile build boundary. Shares product-ui, brand assets and CSS tokens with Desktop |
| `frontend/src/thin-client` | Electron entry/preload, remote transport integration, thin shell and routes |
| `frontend/src/renderer` | Shared UI components and host-qualified API consumers |
| `packages/product-ui` | Shared presentation models, formatters and React components; callers own API, routing, persistence and platform policy |
| `backend/internal/cli` | Thin CLI over daemon HTTP; no direct storage/runtime access |
| `backend/internal/httpd` | Authentication boundaries, controllers, DTOs, generated OpenAPI |
| `backend/internal/service` | Session, work, queue, review and lifecycle policy |
| `backend/internal/domain`, `ports` | Domain vocabulary and adapter contracts |
| `backend/internal/adapters` | Harnesses, trackers, runtimes and workspaces |
| `backend/internal/storage/sqlite` | Durable facts, migrations, queries and generated accessors |
| `backend/internal/skillassets` | Runtime CLI guidance delivered to agents |

Projects normally give tasks isolated Git worktrees. Standalone sessions use managed scratch directories. Additional task agents share their parent's checkout deliberately; they do not own its cleanup or PR lifecycle. Chat and Terminal are interface modes over daemon-managed providers. Provider transitions must honor stop, cancellation, ownership and native-session handoff rules.

Session display status is derived from durable activity, termination and provider/PR facts. Do not store a parallel display status or treat an inconclusive runtime probe as proof of death. SQLite triggers write change events; do not emit a second manual change stream from stores.

Host identity qualifies requests, caches, navigation, streams and artifacts. A session ID alone is not a globally unique UI identity. Reconnection must not adopt a stale connection after host removal or URL changes.

Work requests, completion delivery, review panels and cooperative pauses persist their correlations. Delivery does not prove execution; an ended turn does not prove a requested pause was acknowledged. Recovery uses durable facts and provider evidence rather than guessed timing.

## Presentation

AO uses English throughout the desktop. Keep UI text with the components or shared formatters that use it.

Use existing shared UI primitives, theme tokens, typography and spacing. Keep status and actions legible in the sidebar, task views and terminal. Product UI components receive neutral models and English labels; they do not own API clients, credentials, routing or daemon policy. Avoid one-off styling and preserve keyboard/focus behavior when simplifying screens.
