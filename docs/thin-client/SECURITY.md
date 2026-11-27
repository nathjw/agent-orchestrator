# Thin-client privacy and desktop capability boundary

The owner additionally requested removal of usage statistics and unnecessary
desktop execution/RCE surfaces. These requirements extend the implementation
plan and apply to every future upstream merge.

## Excluded capabilities

- Analytics, usage identifiers, crash/error reporting, telemetry retries, Cloud
  authentication, billing, account host synchronization, and Cloud SDK startup.
- Upstream updater/version-floor requests, release installation, and publishers.
- Local daemon/agent/shell/PTY startup, local Git operations, harness installers,
  local repository discovery/import, and global CLI linking.
- Local editor launching, arbitrary OS URL protocols, browser automation/CDP,
  webviews, general embedded browsing, implicit downloads, and unsolicited
  permission requests (camera, microphone, location, notifications, etc.).
- Reading the desktop clipboard through the preload bridge. Ordinary explicit
  paste uses Electron's native Edit menu/keyboard handling.

## Enforcement

The owner additionally authorizes a **remote ASB Browser panel** (2026-11-25).
The thin renderer receives JPEG pixels and sends a bounded set of navigation,
pointer, key and explicit-paste commands through its authenticated host proxy.
It never loads the remote page's HTML, runs page scripts, imports browser/CDP
libraries, exposes a webview or starts a local browser. No preload capability,
local clipboard-read permission or arbitrary renderer network grant is added.
Remote Chrome execution and its private pipe are described in
[INSPECTION-AND-CONTROL.md](INSPECTION-AND-CONTROL.md). The upstream local browser
module remains excluded from the artifact audit.

The thin Electron entry point imports only the remote transport, credential
store, UI preferences, and its own explicit IPC handlers. It never imports
`frontend/src/main.ts`. Preload exposes named operations, not a generic IPC,
filesystem, command, or shell API. Main accepts IPC only from the trusted main
renderer frame. Local API requests fail with `LOCAL_EXECUTION_DISABLED` even if
an API URL or local daemon happens to be present.

Explicit Terminal paste uses the focused-window-only `thin:paste` action. Main
asks Electron to paste into the focused control and returns no clipboard data;
the normal DOM paste event enters xterm's existing bracketed-paste path. The
preload still has no clipboard-read method, and browser clipboard-read permission
stays denied. Keyboard and context-menu paste use the same action.

Original branding and navigation styling do not enable the full desktop shell.
The thin sidebar imports shared presentation components and receives explicitly
host-scoped actions from its own shell. The artifact audit rejects the original
`components/Sidebar.tsx`, alongside the removed Cloud/telemetry/browser modules.
Unscoped workspaces and cached lists from a host rejecting authentication are
excluded from thin navigation. Search filters only already loaded remote data.

The sidebar notification inbox reads connected hosts' authenticated notification
APIs and existing SSE streams. Its urgency styling uses existing notification
types, unread/resolved states and host query errors; no new feed is introduced.
Thin unread snapshots follow each host’s existing cursors in a separate query
cache; failed or repeated-cursor history cannot establish a quiet inbox. Request
cancellation follows the existing host/query lifecycle. Failed REST snapshots
retain recovery polling despite a connected SSE stream; success restores the
stream-only refresh policy. Fullscreen inbox content
portals only into its owning visible pane, with no new IPC or OS permission. A thin-only guard keeps the shared local inbox
query disabled with an empty snapshot, preventing a local-daemon request or a
spurious local-load error. Acknowledgement, clear and session/queue navigation remain
host scoped. No OS notification IPC or notification runtime was added.

The saved thinking-display choice is a nonsecret renderer preference within the
isolated desktop profile, shared across its chats. The running-command disclosure
only renders existing authenticated conversation metadata and bounded output.
It adds no local or remote execution/kill operation, process inventory, polling,
provider request or IPC authority. Completed tool calls do not establish that a
detached shell is still running. Claude Monitor is the explicit exception: its
start receipt and native task lifecycle/output events identify a background watch
that can outlive the launch turn. These bounded facts use the existing authenticated
conversation stream; no output-file read, process inspection or execution action
is added. The extra raw SDK filter requests task notifications by origin rather
than forwarding ordinary user prompts or tool results. Structured SDK task
statuses determine completion; terminal-looking stdout stays display data.

The renderer runs sandboxed with context isolation, no Node integration, no
webviews, restricted navigation, denied permissions and downloads. The sole UI
permission exception is user-initiated fullscreen in the trusted main app frame;
automatic fullscreen, subframes, foreign origins and other permissions stay denied.
CSP denies objects and permits frames only on local preview origins. The main
request filter further limits subframes to exact render documents issued by a
connected host (see the narrow rendering exception below). It permits app assets
and currently connected token-bearing loopback proxies; it denies Cloud, telemetry,
external images/tracking, and unrelated localhost services. User-initiated web
links use one HTTP(S)-only external-link operation; custom OS protocols and
embedded credentials are rejected. External web pages open in the user's
browser and do not receive the app's preload privileges.

The thin entry point forces Electron sandboxing globally and rejects explicit
`--no-sandbox`, `--disable-gpu-sandbox`, `--disable-seccomp-filter-sandbox`, and
`--disable-setuid-sandbox` flags. Linux launch setup may symlink the generated
helper to a verified, existing root-owned mode-4755 Chrome/Chromium helper. It
does not install a new setuid executable, request sudo, or relax system namespace
policy. Without a working helper or permitted namespaces Chromium fails closed.
See the README's Linux sandbox section for setup and maintenance implications.

Packaging disables Electron's RunAsNode, NODE_OPTIONS, CLI inspection, and extra
file-protocol privilege fuses. It does not package local execution runtimes or
upstream publishing/update integration. State and credentials use a separate
`~/.ao/thin-client` directory (or explicit `AO_DATA_DIR`), never upstream AO data
by default. Credentials use the OS keychain where genuine encryption is
available; the existing owner-only file fallback remains when it is not.

## What still has authority

The owner explicitly authorizes a separately managed daemon on the same host
(2026-11-26). The desktop can pair its authenticated loopback address as a host
using the existing proxy. This adds no implicit local API path, local process
launcher or daemon ownership to the thin artifact. Work sent to that paired host
does execute on this machine with the daemon user's authority, outside ASB.
See DAEMON.md for the isolated data directory and loopback-only listener.

The owner-invoked `deploy-local-daemon.sh` updates that existing Linux service;
it is not bundled into or invoked by the thin desktop. It retains `ao_local`,
existing paired-host consent and credentials, loopback binding and
`KillMode=process`. It validates a complete bundle before stopping the daemon,
backs up SQLite and pairing/settings state, and refuses an automatic binary
rollback across different schema compatibility markers. Build scratch and all
deployment state default beneath `~/.ao`; no ASB connection is required.

The standalone recorded-change viewer may display an absolute path outside its
scratch directory only when a completed structured edit is durably attributed
to that exact AO session. It returns the saved edit text/patch from SQLite,
never the current host file. The path is not a grant to read blobs, edit, follow
symlinks, launch previews or watch external directories. Both sides are bounded
and snapshot-fenced. Unrelated paths remain rejected; the UI labels the saved
snapshot explicitly. This additive `ao_local` exception changes no desktop
filesystem or process authority.

New-project templates are nonsecret renderer preferences, scoped by verified
host ID inside the isolated Electron profile. The client copies their role
settings into authenticated remote project API requests; templates do not add a
local executable, filesystem API or IPC channel. Approval settings apply to
agents on that host. A model disabled on the host cannot be selected implicitly
by the thin client's project/task/orchestrator preparation; preparation fails
when no runnable model remains. Existing sessions keep their saved identity.

General-session defaults use the same host-scoped, nonsecret renderer storage.
Named General agent presets are an exception to desktop-owned templates: the
authenticated daemon settings API stores their global list, and project config
stores optional overrides. They contain only names and launch tuning. CLI lookup
reads those same boundaries, and named spawning posts concrete settings through
the existing session/work-request routes. No setting starts an agent, changes a
running session, approves a request or adds desktop filesystem/process authority.
Starter prompts are plain label/text preferences across this desktop's hosts;
choosing one fills the composer and does not send or execute it. Project archive
uses the existing authenticated remote DELETE boundary, explicit confirmation
and upstream dirty-worktree protections. No local execution/IPC surface is added.
Switch diagnostic rendering selects the API message/code/request ID/details,
bounds output and redacts common credential-named fields rather than dumping
request objects, headers or transport internals. Remote error text can still
contain host/project details; review diagnostics before sharing them.

The shared project settings surface is presentation extracted from upstream's
settings dialog. The thin shell supplies only remote General/Agents pages;
local scripts, environment, Cloud and other full-shell settings remain excluded.
Interface handoff capability and model effort support remain the daemon's
decision. No unsupported handoff or effort choice is forced by the client.

OpenCode 2 reviewers now support the existing remote Chat controller. Their
absent/default approval setting retains the restricted inspection/reporting
policy, shared between native Terminal and ACP. Explicit Auto, Accept edits and
Bypass choices follow the harness's normal approval semantics; Bypass grants
general commands and edits in the worker's checkout on ASB. This is an explicit
remote-agent setting, not local desktop execution. Already-running reviewers
keep their launch posture, and other reviewer harnesses keep their policies.
The Chat permission binding refuses unexpected requests under the restricted
default rather than leaving an unattended reviewer waiting for approval.

Codex reviewers likewise retain a read-only sandbox with missing/default
approval settings. Explicit Auto, Accept edits and Bypass use Codex's native
policies in Chat and Terminal; Bypass deliberately removes the inner Codex OS
sandbox on ASB. It never disables the desktop/Chrome sandbox or ASB isolation.
The matching selected reviewer's approval setting survives startup recovery;
worker permissions are not inherited and another reviewer's identity/model is
not replaced. There is no automatic sandbox downgrade after a `bwrap` failure.
See the implementing commits and merge seams in CHANGES.md.

Per-item Auto merge is explicit authorization for the ASB daemon to squash merge
that task's tracked PRs after work/review and fresh provider readiness checks.
The thin client's host work-item template initially offers Automatic review and
Auto merge on; either can be switched off. Saved host templates are nonsecret,
verified-host-scoped renderer preferences copied into authenticated new-project
requests. Project copies live in typed daemon config and seed new-item settings;
explicit off choices are retained. Saving defaults starts no work and changes no
existing item or open draft. Older hosts fail closed through the advertised
capability check. Auto merge remains off
and unavailable on hosts without support. Saved items retain their choices,
which are immutable after admission. Existing PR action
credentials, branch protections, exact-head guards and listener authentication
remain in force; queue Stop/cancel and project/PR ownership are rechecked before
the mutation. Confirmed-empty checks use the existing settling guard, not an
ignore-checks or admin override. No new desktop execution, filesystem or IPC
capability is added. See WORK-QUEUE.md for rollout evidence and merge seams.

The Electron main process holds remote host credentials and can access the
selected host through upstream's authenticated API. The client deliberately
permits remote project/session creation, agent setup, and terminal input: those
commands execute on ASB. The remote daemon remains responsible for host security and execution. The
subsequently authorized private `ao_local` profile removes AO-owned telemetry,
Cloud, update and browser capabilities; see [DAEMON-SECURITY.md](DAEMON-SECURITY.md)
for its enforcement and remaining network authority. Explicit user-selected attachments can still be supplied to a
remote agent. Local Electron app data and saved UI preferences remain necessary.

Keep Electron and reused rendering dependencies updated. Removing unnecessary
capabilities narrows exposure; it does not establish immunity to Electron,
rendering-library, or remote-host vulnerabilities.
The 2026-11-24 refresh, compatible-version exceptions, scoped transitive fixes
and separate deployment status are recorded in [DEPENDENCIES.md](DEPENDENCIES.md).
Preserve its `.cjs`/Forge, packaging-patch and native-ABI boundaries on merges.

## Merge audit

Review the centralized build-time replacement manifest and emitted module
inventory. Reject new main-process dependencies on execution, credentials for
other products, auto-update or telemetry SDKs. Verify new UI actions cannot
default to a local host; add regression tests for any new boundary. Keep the
renderer allowlist limited to connected proxy capabilities, not all loopback
ports or arbitrary HTTPS. Do not relax host authentication, identity checking,
origin checking, sandboxing, or frame restrictions to make a feature work.

## Linked worktree review

Private linked-worktree review adds read-only access through the authenticated
session file API to another live Git worktree registered by the session's own
repository. Each read revalidates its common Git directory and symlink-aware
containment. Arbitrary `/data` paths and other repositories remain outside that
boundary. The UI preserves the host and absolute file identity, never retargets
the session, hides editing and cannot turn the read flag into write permission:
the daemon rejects absolute write requests. No desktop filesystem/IPC authority
or unauthenticated route is added. See
[the implementation and merge seams](LIVE-COST-AND-WORKTREE-REVIEW.md).

## Remote artifact files

The private main process maps a session-owned `ao-preview-artifact` file URL
to the connected host's existing token-bearing API proxy and confined
`preview/files?...source=artifact&raw=true` route. It rejects foreign origins,
other sessions, credentials and escaping paths. The renderer network allowlist
is unchanged: preview origins and unrelated localhost services remain blocked.
Relative Markdown assets retain the same host/session capability and source
query. Existing remote file reads, copy, editing, versions/restoring and deletion
use the authenticated daemon; HTML is source only. This adds no desktop
filesystem, execution, browser, Cloud sharing or download capability.


The ordinary HTML source viewer uses a separate bounded display path: a maximum
1 MiB/25,000-line inline source, or read-only 64 KiB sections from the existing
authenticated artifact file URL. These are escaped text, never executed HTML.
Only the current section is retained; replaced reads are aborted. A host that
ignores Range is streamed with preceding bytes discarded, rather than buffered.
The proxy exposes existing Content-Range response metadata so the source reader
can validate partial responses. No route, origin, credential, sandbox or IPC
authority is added. HTML hover queries and DOM parsing each have a 64 KiB budget
and cannot reuse the larger source query's cached content as an unbounded parse.

## Isolated remote render documents

The owner explicitly requested remote `ao render` viewing. This exception does
not restore browser automation, arbitrary browsing or upstream browser IPC.
`thin:render` accepts a connected host, session and render ID or confined HTML
artifact path, only from the trusted main frame. The existing authenticated
proxy allocates a random `ao-render-<128-bit>.localhost` origin serving exactly
one GET/HEAD document at `/`; other paths, methods, queries and WebSocket
upgrades are rejected. Its URL contains no API capability. Disconnecting the
host retires the proxy and its render origins.

The iframe has `sandbox="allow-scripts"` without same-origin, forms, popups,
parent navigation or downloads. It has no preload, Node, Electron bridge or
parent DOM access. A response CSP independently enforces that sandbox and allows
only inline scripts/styles and data/blob images. `Connection-Allowlist: ()` closes non-Fetch channels (including WebRTC and
speculative connections); DNS prefetch is additionally disabled. Render IPC fails
closed on engines older than Chromium 152. Connections, frames, workers,
objects, base changes and form submission are denied. Cookies are stripped and
referrers disabled. The desktop request filter rejects navigation away from the
issued document and external resource requests. Ordinary artifact-file viewing
still presents HTML source; only an explicit render reference runs a document.
Pages must be self-contained. No API credentials, local filesystem operations,
remote execution capability or additional listening port are exposed to them.

When merging, retain the exact resource validation in `main/render-resource.ts`,
render-host routing ahead of API fallback in `main/remote-proxy.ts`, trusted-frame
IPC and exact subframe request check in `thin-client/main.ts`, and the opaque
sandbox in `RemoteRenderFrame.tsx`. Test hostile inline scripts in the native
Electron build as well as transport routing and artifact audits.

Engine rationale: [Chromium connection allowlists](https://developer.chrome.com/docs/modern-web-guidance/guides/security/restrict-outbound-connections). Native verification uses an owned UDP STUN sentinel; constructors and local ICE candidates can still exist without network traffic.

## Explicit native request inspection (2026-11-26)

The owner requests recorded thinking and raw context/timeline JSON across Claude,
OpenCode 2, dsh and Codex. These are privileged session data, read only by the
owning daemon and served through the existing authenticated remote API. Nothing
is uploaded, sent to telemetry, written to the desktop filesystem by a new API,
or used to start/resume an agent. Existing native identity/workspace and scoped
child-link fences remain in place. Raw is labelled native, native projection,
provider request body or AO event; missing data is never called a full request.

The passive OpenCode body observer stores bounded private mode-0600 journals
under the daemon's AO data directory. It excludes headers, endpoint URLs,
environments and account settings, and removes known top-level credential fields. Opaque SDK model objects are
excluded from journals and removed when an older journal is next rewritten
(`b44f30ed51`); the body already carries its public model identifier.
Prompt text/tool results can themselves contain sensitive user data, just as native
harness recordings already can; retain the same host access boundary and backup
handling. Per-owner/native identity checks, atomic writes and size/count limits
are required merge invariants. No new outbound call, IPC authority or listener is
introduced. See CONTEXT-TIMELINE.md for precise caps, coverage and lifecycle.
