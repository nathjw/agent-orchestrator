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

## Android connections

Kotlin serves only the bundled entry, hashed scripts, CSS and AO logo from
`https://appassets.androidplatform.net`. The WebView blocks network loads,
file and content access, navigation and new windows. CSP denies connections,
frames, forms and inline code. Inspection stays disabled even for debug builds.
The versioned AndroidX message listener accepts bounded operations from the
trusted main frame only. Registry messages carry local handles, display names, origins,
selection, a transient connection generation and fixed status values. No general HTTP, header or route interface
is exposed. Pairing code entry and paste use a native password dialog with
screen capture, view saving, keyboard learning and autofill disabled or
discouraged. Use a trusted keyboard and clear any copied code.

Native requests require INTERNET. At target SDK 36 Android grants ordinary
LAN access implicitly. Do not request ACCESS_LOCAL_NETWORK until targeting
37. Revisit runtime gating before that upgrade using the
[Android permission guide](https://developer.android.com/privacy-and-security/local-network-permission).
A device or VPN policy can still deny access. TCP timeouts can look like a
missing route. Check Settings → Apps → AO → Permissions and network access,
restore access where restricted and reconnect explicitly.

HTTPS uses platform certificate and name verification. The manifest allows
cleartext for user-supplied secondary origins. Kotlin requires explicit trust
for each new HTTP destination, including an omitted scheme. HTTP exposes
credentials to anyone able to observe the route. Use an authenticated tunnel
or trusted private network. An opaque ID detects accidental reassignment,
but cannot stop active impersonation on plaintext. No proxy discovery,
credential replay, redirect following or automatic TLS downgrade.

Each transaction checks the exact identity route and API v1, then requires
the unauthenticated health challenge on the same connection to distinguish
the secondary listener from the primary. A changed socket fails closed.
Registration and authenticated health include the expected host ID.
A saved token is committed before the first health check. The registry
uses AES-GCM with a fresh IV and Android Keystore key, atomic writes under
noBackupFilesDir and backup disabled. Codes are never saved. No wire
exceptions, credentials or raw diagnostics reach React.
Revocation invalidates access on the phone. Forgetting removes local state
and cancels work without revoking the device on the host. The device has
normal paired authority on the daemon. UI restrictions do not create a
restricted server role.

Android stores navigation, bounded caches and request receipts in the encrypted
pairing registry. The trusted frame can checkpoint up to 131072 UTF-16 code
units per active handle. Kotlin returns only the selected handle’s workspace
with host snapshots, including reconnect responses.

The trusted main frame opens phone drafts for the active pairing once and
patches changed fields with a session identifier and increasing sequence.
Text, selections, form settings and file references live in immutable AES-GCM
files under noBackupFilesDir. Each record authenticates the handle and a random
file ID. The encrypted registry commits the index and removes legacy inline
fields together. Old files remain until the commit succeeds. The limit per
pairing is 4096 fields and 4194304 UTF-16 units including keys, with at most
262144 units of keys. A patch envelope is limited to 2097152 units. Failed
edits stay in memory for copying or explicit local retry.

The single open host settings draft is bound to the edited pairing, which can
differ from the active one. Only its name, address and view position survive
process death. Both the renderer and the native bridge restrict saved addresses
to partial host and port input with an optional HTTP or HTTPS scheme. Userinfo,
paths, queries and fragments stay out of the draft. Local writes continue during
network probes. Registry commits preserve newer checkpoints when probes finish.
Chat delivery, Android launches, decisions and queue creates wait for a correlated acknowledgement of the saved
recovery ID and hashes. An oversized workspace or failed write prevents launch.
Saving or discarding clears the draft. Forget and revocation
erase the corresponding workspace, draft index and editor together. A storage
failure leaves edits in memory and warns the user. Keep pairing codes, credentials,
action requests and transient confirmations out of checkpoints. No draft uses
WebView storage. Window callbacks expose only font scale, keyboard visibility
and separating bounds relative to the inset WebView.

### Foreground Android data

The second trusted-frame listener accepts named operations for the active
pairing and generation only. Kotlin probes identity and the secondary
challenge on the same socket before each authorized call. Results and
error envelopes cross back in bounded messages, correlated by pairing,
generation and call ID. One change stream projects cursor, heartbeat and
invalidation keys. Switching, forgetting, revoking, backgrounding and
network transitions retire the binding. ACCESS_NETWORK_STATE observes
default network changes. The WebView still cannot open connections.

For daemon updates the frame can request status, optionally inspecting idle
activity, check releases or force the reviewed offer. Kotlin inserts the
verified saved identity on POST and checks the response identity before
delivery, including large statuses. The force token and unresolved decision
exist only in memory on the phone. Reconnection can read status but cannot
replay a decision. A retry needs another explicit review.

For Codex sign-in the frame can start, read or cancel a device code login
and ask the host to check the result. Kotlin fixes the harness and method, so
API keys, access tokens and other login methods cannot cross the bridge. To
open the browser the frame supplies only the code. Kotlin checks its format,
copies it as sensitive clipboard content and opens a fixed OpenAI address. The
code stays in memory on the phone and the credential stays on the host.

Requests are limited to 262,144 UTF-16 units and change frames to 64 KiB.
For JSON reads, 512 KiB decompressed and 1,100,000 encoded UTF-16 units are
inline targets. Queue lists, PR and review lists, reviewer conversations,
workspace manifests, PR range selections and single-file comparisons use
3 MiB and 3,500,000 units. Neither target cuts off a valid read.

For larger responses Kotlin continues on the verified connection and checks
the decompressed bytes and decoded JSON strings for reflected credentials.
Ordinary large results are parsed incrementally. Native policy and ownership
checks still decode successful objects before delivery. For JSON read errors
over 512 KiB, Kotlin walks the envelope and discards diagnostics incrementally.
It retains the HTTP status and only the `error`, `code`, `message` and
`requestId` strings that fit in 8 KiB each on the wire. Missing or oversized
request IDs fall back to the request's own ID. Kotlin checks JSON escapes
even in discarded strings. An invalid escape keeps the binding intact.
A valid 401 with `DEVICE_REVOKED` revokes the pairing before delivery,
without waiting for WebView acknowledgement of an error body.

If encoding alone exceeds the bridge target, Kotlin splits that reply too.
The trusted frame acknowledges each numbered chunk of up to
32,768 UTF-16 units before the next one is sent. It accepts the result only
after the final count matches and the complete message parses. The WebView
holds the chunks and assembles one JSON result in memory. Cancellation and
binding changes discard unfinished transfers. Progress renews the read
deadline. No operation is reissued to transfer a large result. Write
responses retain their 512 KiB limit and file and preview limits are unchanged.

Changes requests the entire PR range through a read-only selection POST
and pins file reads to the associated PR URL, number, base and head.
The workspace uses a separate per-file fingerprint for mutable content.
External PR navigation accepts only plain HTTPS pull or merge request
pages on github.com and gitlab.com. A separate Android viewing intent
carries the URL alone. The WebView stays on the bundled origin.

The document picker is a separate trusted-frame listener so a system selection
can complete across foreground recovery. It accepts the selected pairing
and a project, owner, instance, draft and revision scope. Only explicit
OPEN_DOCUMENT content URIs are read. No persistable grant or storage permission
is used. Kotlin snapshots up to eight files (50 MiB each, 100 MiB total) in
private descriptors unlinked before writing. At most 32 files and 200 MiB
can be held across drafts. Removal, successful submission, pairing changes
and final activity destruction release those descriptors. A configuration
recreation in the same process transfers Chat, New task and queue draft descriptors to the replacement
Activity with the same scope checks. After process death, saved metadata
requires a fresh selection. Only handles cross into upload requests.
Kotlin streams the endpoint-specific JSON body to the verified connection.

Results downloads use a separate trusted-frame listener. The active pairing
and foreground generation authorize a registered artifact pin. Only the
[system Save picker](https://developer.android.com/training/data-storage/shared/documents-files#create-file)
can supply the native destination. The job retains the original pairing
while the picker backgrounds the reader. Kotlin stages the raw version in
an unlinked file, verifies its tag, length and SHA-256, then checks ownership
and version again before copying to the provider. No URI, bytes, credentials
or persistent grants cross the bridge. Android rechecks destination metadata
before opening the output and before cleaning up an unopened placeholder.
A changed placeholder is left alone. Only fresh empty documents with provider
deletion support qualify for cleanup.

Saved previews verify the exact version, size and SHA-256. Supported text, images,
PDFs and ZIPs use the 50 MiB file limit. Large prompt images download only on
explicit selection. Automatic thumbnails retain the 16 MiB limit.
Android streams to an unlinked file and passes only a read-only source
descriptor to the decoder. A random identifier bound to this reader selects
subsequent PDF pages or image regions until cancellation or disconnection.
Registered HTML uses the host’s exact version length. UTF-8 text crosses
the bridge in windows of at most 96 KiB. A reader can request only byte
offsets issued for its random snapshot ID. Closing the reader, its parent
archive or the pairing releases the descriptor. React renders a bounded
text-only Markdown subset. Raster and PDF decoders run in an isolated
service with no app permissions. Only a bounded rasterized PNG is served once
to an image element from a random same-origin path.

ZIP previews keep the verified archive in an unlinked descriptor. Android
indexes at most 2,048 records and 3,072 nodes including implicit folders.
It checks local headers, directory boundaries, names, file modes and data
descriptors before listing. Paths are limited to 16 levels and 1,024 UTF-8
bytes. The aggregate uncompressed limit for selectable
members is 128 MiB. Each selected member must fit the corresponding reader
limit and a 200-fold expansion limit. Entries that cannot be selected
do not consume the expansion budget. Indexing and decompression
each have a five-second budget. Stored and deflated data must match the
declared lengths and CRC before reaching the existing readers.

The WebView receives names and metadata with random identifiers. A member
request takes the archive ID, entry ID and page. No file is extracted by
name. Closing the reader or losing the binding retires its handles and
derived raster tickets. An accepted Save job holds the verified descriptor
through the picker. Only the same pairing and exact preview request can
reclaim the descriptor with fresh handles. An unclaimed copy expires 30
seconds after the job finishes. The writer rechecks the original owner and
revision before opening the destination.

Download ZIP copies the complete source. Download file inflates only the
selected safe member into private scratch and checks its lengths and CRC
before writing. The same expansion limits include safe files without a
renderer. Nested archives and HTML can be saved as inert bytes. They never
open a renderer or another archive reader. Encrypted members, links and
unsupported compression cannot be exported individually.

Registered HTML artifacts open on explicit request from Chat, Files, Team,
Results and workflow evidence. Live links resolve to an exact saved revision.
Kotlin checks the paired generation, session creation time, project, registration,
artifact ID and path. It streams the pinned revision into an unlinked file
with a 32 KiB buffer, checks the strong ETag, exact length, digest and
complete UTF-8, then rechecks the owner and revision. A live open must also
still match the latest file. The verified selection stays pinned until changed.
The trusted header and shell version rows use the system Save flow to fetch
and verify an independent copy of the requested original. Planning can verify
a delivery without opening a page. No HTML bytes cross back to React.
Each report uses a new WebView and a one-use main-frame response on a
fresh random .invalid host. The CSP sandbox gives inline scripts an opaque
origin and DOM storage is disabled. Reports share one dedicated profile
per process, separate from the shell. On cold start Android deletes the
previous report profiles before loading any. If cleanup fails, previews
stay unavailable. There are no app listeners, asset routes or external navigation.
The view blocks network, file and content loads and disables WebRTC before
page scripts. Providers without multiple profiles or document-start scripts
cannot open a report. The native header stays outside page control.
The version and Save pickers can temporarily hide and pause one page.
Resuming it requires the mounted reader ID, original pairing, matching pin and
fresh owner and version checks. The trusted main frame can discard its matching
parked reader locally even while offline. The 15-minute expiry continues while hidden.
Back, cancellation, ordinary backgrounding and renderer failure dispose of
the displayed page. Resizing preserves it. A replacement Activity can restore
scroll only after verifying the same report version.

Document previews cannot open externally or export files.
No filesystem path on the device, arbitrary host path, token or request
header is accepted. The daemon enforces queue policy and revision checks.
