# Security boundaries

The thin desktop never launches or manages a daemon, harness, interactive shell, local Git operation, or browser automation runtime. Execution stays on the paired daemon host, with that host user's authority. A same-machine daemon has no VM isolation merely because the client treats it as remote.

- Keep the primary daemon listener on `127.0.0.1`, unauthenticated and local-only. Never expose it through a public bind or proxy.
- The opt-in secondary listener requires its bearer/device authentication and retains lockout and control-route fences. Same-host operation uses its loopback-only mode. Direct plaintext LAN access is only for a trusted network; SSH forwarding supplies transport protection for remote access. Lockouts use the connection source address; forwarded-IP headers cannot override it, including on loopback and inside WebSocket tunnels.
- The exact unauthenticated `GET /api/v1/identity` probe verifies opaque host identity and contract version before credentials are presented. It does not authorize another unauthenticated route.
- Pairing credentials stay in Electron main-process storage, encrypted through the OS facilities when available. Renderer host lists contain no credentials. IPC is allowlisted and restricted to the trusted app frame.
- Keep renderer sandboxing, context isolation, CSP, Origin checks, preview-host checks, and bounded request/response handling. Do not add generic filesystem, shell, IPC, or arbitrary protocol execution bridges.
- AO-owned state belongs under `~/.ao`, with supported data/run-file overrides for isolated testing. Never commit credentials, run state, database files, worktrees, or build outputs.
- Local token/cost accounting for agent sessions is product data, not permission to restore external telemetry or a public pricing-catalog runtime.
- Do not force-delete dirty registered worktrees, bypass agent locks, infer permission from credentials, or deploy while merely validating a build.

Cloud accounts, telemetry exporters, public-tunnel setup, original desktop automation and upstream auto-update behavior are excluded from this fork.

## Agent Sandbox handoff

The managed launcher accepts a single-use `ao://sandbox/<port>/<key>` reference
through `AO_SANDBOX_LINK`. There is no browser protocol registration. A second
instance forwards the reference to the active desktop using the profile lock.
Electron main redeems it directly on IPv4 loopback. The response contains the
sandbox name, forwarded port and pairing code. Only a host ID or a fixed error
message reaches the renderer.

A saved address must match the daemon identity before its device token can be
used. A new address requires pairing and preserves the label of a previously
paired identity. A different identity at an occupied address cannot replace
the saved connection through a link.

## Managed desktop updates

Only the packaged client launched from the active managed release can update
itself. Electron main reads the installer receipt, queries the fixed GitHub
release API over HTTPS, requires an immutable release and matches the feed and archive
digests against GitHub. It verifies the sidecars and embedded
identity. Public installs use anonymous requests. For private installs only
the main process requests a github.com credential from GitHub CLI's OS keyring.
It never sends the credential on redirects, stores it, or exposes it to the UI.
GitHub repository access and HTTPS are the publisher trust boundary.

The sandboxed renderer can observe progress, defer, hand off queue drafts and
accept the offered update. It cannot select a release, URL, path, command or
executable. Native operations are limited to credential lookup, extraction,
the installed client monitor and the stable launcher. They have no daemon
lifecycle capability.

## Inline pages and artifact identity

The thin client's render-only opaque origin exposes one document, no daemon API
capability or preload bridge. Its sandbox allows scripts; CSP allows inline
scripts/styles, data/blob images and data fonts, while blocking connections,
external/sibling resources, workers, nested frames, forms and `eval`. Do not
loosen CSP to make a deliverable render. Dependency diagnostics and canonical
Open in Artifacts/Download fallbacks preserve access without promising execution.

Local image embedding happens before publishing in the CLI/native tool process,
with that process's file access and bounded image/content checks; it is not a
renderer filesystem bridge. Existing HTML artifacts must already contain their
resources. See the [render contract](../backend/internal/skillassets/using-ao/commands/render.md#limits-and-resources)
for distinct byte and transport limits.

Canonical links encode project, owner and relative path segments. The source
message's host qualifies their resolution, including archived children; switching
hosts must not adopt cached bytes or credentials from the previous host. Saved
versions never silently fall back to live bytes. Keep transient capability URLs
out of agent-authored prose. Visibility does not prove completion or acceptance.

## Android startup

The Android bootstrap APK has no Internet permission. Kotlin serves only the
bundled entry document and hashed JS, CSS and AO logo from
`https://appassets.androidplatform.net`. The WebView blocks network loads,
file and content access, navigation and new windows. CSP denies connections,
frames, forms and inline code. Only debug builds enable WebView inspection.

The AndroidX message listener accepts version 1 string requests from the main
app frame only. A single numeric string ID correlates each bounded startup
request. `bootstrap` reports the unpaired state, `ready` acknowledges the mounted
screen and `cancel` discards pending work. Destroying the view closes the channel.
The bridge carries no credentials, host addresses, paths or arbitrary requests.
Future pairing belongs in Kotlin and must use a separate device pairing on the
reachable authenticated secondary listener. Desktop loopback forwards are
local to the desktop.
