# Private daemon in ASB

The latest verified rollout runs main `4da037c484` on ASB and the separate local
service, with the rebuilt thin client connected to both. See
[AGENT-CLI-TRANSPORT.md](AGENT-CLI-TRANSPORT.md#final-main-rollout-2026-11-27) for
the exact executable/bundle hashes, backups, preservation checks and cancelled
navigation-task cleanup. Earlier deployment entries below are historical.

## Remote Browser runtime (2026-11-25)

The private bundle now includes `resources/browser`: a pinned official Linux x64
Chrome package, manifest and installer. ASB config `5d653da` verifies/installs it
before activating a bundle; ASB `c59373f` adds the bounded
`bundle.verifyTimeoutSeconds` setting (600 seconds for first-install libraries).
Update/build ASB and pull its config on other hosts before deploying this bundle.
The root build/deploy commands stay the same. Docker stages the browser itself;
runtime-reuse builds stage the selected source's pin alongside reused ACP/tmux.

The installer runs only in Ubuntu 24.04 ASB. It extracts trusted binaries into
root-owned `/opt/ao-remote-browser`, preserves the Chromium sandbox helper,
installs missing libraries, and never runs Chrome package maintainer/update
scripts. Browser state stays under the daemon data directory. An explicitly
configured `AO_REMOTE_BROWSER_BINARY` can name another compatible absolute host
binary; no renderer chooses executable paths or arguments. No desktop browser
or debug listener is added. See INSPECTION-AND-CONTROL.md and DAEMON-SECURITY.md.

Native ASB pixels, mouse/text/Backspace and sandboxed shutdown pass against a
loopback fixture. The private app/daemon rollout for this goal is still pending;
the production daemon has not yet been switched to this source.

Status: implemented and live-tested, authorized 2026-11-22. This extends the
original desktop-only scope: the desktop remains remote-only, while ASB may run
our narrowly patched backend. Existing host data and authentication stay intact.
The builder now selects the compile-time [local security profile](DAEMON-SECURITY.md).

## Native in-flight Claude cost update (2026-11-25)

Installed source `235e869f36634714ee0bea298935aab542a21406` after the isolated
real-model cost evaluation and the clean Docker build/scratch smoke in
[run 45556248537](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45556248537).
This update replaces the ACP runtime as well as the daemon: rebuilding Go alone
would retain the old end-of-prompt-only cost behavior. Node 22.23.5, tmux 3.8,
`ao_local`, storage compatibility and listener authentication stay unchanged.

- Bundle SHA-256: `80ce29aac8ec27b29f066ff714020939b9154040b53da74c7bd8cc9d41c81e22`.
- Running daemon SHA-256: `d5fb2448a291360381ad6d84731c28f1e983cf17e73fcedff47d731b0de989ca`.
- ACP signature: `914777e55ccb8da6035a8d67484193e2d2ef00d4a0bdd0c0826192ad2895136c`,
  identical to the real-model scratch evaluation runtime.
- Verified production PID: `652957`; readiness and actual executable match.
  Primary sessions/identity return 200; unauthenticated secondary projects return
  401 and the existing exact identity probe returns 200. Existing tunnel retained.
- Fresh idle backup:
  `/data/.config/harness/orchestrator/data/private-update-backups/live-claude-cost-20261125T055515Z`.
  SQLite integrity, all protected IDs (93 sessions, 8 projects, 74 conversations,
  887 messages, 193 turns, 2,415 activities, 91 branches, 18 work requests),
  session tuning, project config, settings, 49 artifact hashes and pairing
  identity verified intact, including after the idle provider reload.

The service uses `KillMode=process`; persistent providers survive daemon restarts.
The sole live idle Claude controller, `standalone-12`, was therefore stopped
through `exit-agent` after backup and resumed after installation. Its native
conversation ID/history stayed unchanged; host PID moved from 645521 to 654578,
and the adapter loads from the new runtime. No user request was sent. The scratch
daemon was stopped after its completed test; retained evidence is under
`/data/.config/harness/orchestrator/live-cost-eval-20261125`. Private local build,
deployment and verification logs are in `/tmp/ao-live-cost-20261125`.

## Quick commands

### Daemon on the desktop's host

The owner also authorizes a separately managed private daemon on the desktop's
host (2026-11-26). Add its authenticated address in **Remote hosts**, just like
ASB. The thin application still owns no daemon or agent lifecycle. Agents on this
host run with the host user's filesystem and network access, outside ASB.

`ao remote-host enable --loopback-only` enables the existing paired-host API on
`127.0.0.1:3011`, without a LAN bind or managed tunnel. It persists across restarts
and retains normal device credentials and host identity checks. The primary API
stays unauthenticated on `127.0.0.1:3001`; use the authenticated secondary address
in the desktop. An already LAN-bound listener must be disabled before changing
its bind mode. Existing ASB `remote-host enable` behavior is unchanged.

This host's isolated installation is `~/.ao/local-host`, with a complete private
daemon/ACP/Node/tmux runtime under `current/resources`, data under `data`, and
the user service `ao-host.service`. The `ao` wrapper beside `data` supplies its
data/run-file/port/runtime environment for both daemon and CLI commands:

```bash
~/.ao/local-host/ao status --json
~/.ao/local-host/ao remote-host pair
systemctl --user restart ao-host.service
systemctl --user stop ao-host.service
systemctl --user start ao-host.service
```

Update this existing Linux x64 installation from a checkout:

```bash
./deploy-local-daemon.sh
./deploy-local-daemon.sh --ref HEAD          # committed source only
./deploy-local-daemon.sh --builder docker    # rebuild all runtime components
./deploy-local-daemon.sh --bundle /path/to/bundle.tar.gz
```

The default builds the current working directory, including safe uncommitted
daemon source, without fetching or switching branches. It reuses the installed
ACP/tmux runtime when its source inputs match and Go is available; otherwise it
uses the complete Docker builder. Neither local path needs ASB or SSH. Python
3.12+ is required. Build scratch defaults to disk under `~/.ao/fork-builds/tmp`;
an explicitly supplied `TMPDIR` is respected. `--bundle` needs its adjacent
`.sha256` file and requires no Git, Go or Docker.

The updater validates the private profile, archive paths/links, checksums,
runtime architecture and source version before stopping anything. It requires
the existing `ao-host.service` unit file beneath `~/.ao/local-host`, with
`KillMode=process`. It stops only that daemon, makes an integrity-checked SQLite
backup plus settings/pairing snapshots, switches to an immutable release and
starts/verifies the actual executable and existing authenticated endpoint.
Provider processes survive; saved sessions, worktrees and artifacts are retained.
Changed provider runtimes load when those providers next restart. A missing or
disabled paired endpoint stays disabled; the updater never creates a LAN bind,
tunnel, pairing or new service. `--root` and `--service` select another existing
private installation beneath `~/.ao`, with a matching unit file.

Failed activation automatically restores the previous release only when its
schema compatibility matches. After a schema-changing failure, the service is
left stopped and the matching backup path is printed; the script never silently
downgrades a migrated database. Backups are under
`data/private-update-backups/local-deploy-*`. Release provenance is stored in
`current/resources/local-install.json`, with readiness results in
`verification.json`. Existing host credentials are not printed or rotated.

Validation for this updater (2026-11-27): all 27 build/deployment tests pass on
Python 3.14 and the CI-pinned Python 3.12, including archive traversal/link and
profile rejection, backup failures, same-schema rollback and refusal to rewind
a migrated database. Complete Docker and native-reuse bundles were built from
`7205599abd` (this change has no Go/runtime source edits); the Docker bundle's
Node, patched ACP, tmux and fresh-data daemon smoke passed. An isolated real
systemd user service passed the default build/deploy path and a second offline
`--bundle` update with no Git, Go or Docker on PATH. Database backups, settings,
an artifact and host credentials were retained; actual executable, PID and
authenticated loopback checks passed. The test service and extracted runtimes
were removed. Evidence remains under `~/.ao/maintenance/local-deploy-command`;
production was not redeployed as validation. Hosted workflows are manually
disabled; no remote CI or macOS/Windows local deployment is claimed.

Pair **This host** at `http://127.0.0.1:3011` using the printed one-time code.
The existing ASB SSH forward at `127.0.0.1:3012` remains separate. Service enablement
starts this daemon with the user's systemd session; closing the thin desktop
leaves it running. Local harnesses use their own host installations and auth.
The bundled remote Browser service uses the explicitly selected system Chrome
with its own daemon-owned profile, rather than the user's interactive profile.

Installed source: `da6c055163fc4e6ee88bdc08e9f7f8c93349c372`; local daemon SHA-256:
`29dd431e5e3ae56a6450bda3004a23e2a2ad9cb101761dca0a781f9774430aa6`.
The private ASB bundle supplied the unchanged ACP/Node/tmux resources. Actual
one-time pairing and a device-authenticated request survived a service restart;
wrong-host requests returned 421, secondary control requests 404, and requests
without credentials 401. The disposable verification device was revoked.
Safe local evidence: `/tmp/ao-local-host-{smoke,verification}.log` and
`~/.ao/local-host/verification.json`. No existing desktop or upstream data was
modified, no agent prompt was sent, and ASB's daemon was not redeployed.

Local queue fix: source `e12a3f799daca4f6d3da020beac855be23ae8edb` is now installed
with daemon SHA-256
`4cf95eb194a7be6a6fe09dc206bda8e9a2d4e5d3b383db12bb154953aa565081`.
Backup: `~/.ao/local-host/data/private-update-backups/codex-queue-tool-20261126T074155Z`
(SQLite integrity OK). The existing project, pending item, pairing and orchestrator
history are retained; its idle controller was refreshed to load the new AO tool
server. Auto approvals remain Auto. Localhost-only bind and authenticated access
checks pass. Actual stale-attempt MCP dispatch is fenced; no user work was
replayed. Evidence: `/tmp/ao-local-queue-{backup,activation,verification,restore}.log`.
After explicit owner approval, one Retry started `agent-orchestrator-2` in about
12 seconds through one successful AO tool call, with saved prompt/settings and
automatic review/merge unchanged. Its first turn is active; completion/merge has
not been verified. See WORK-QUEUE.md and `/tmp/ao-local-queue-retry-verified.json`.
ASB is unchanged.

### ASB bundle build and deployment

Install Git, Python 3.11+, and Docker Desktop (Linux containers) or Docker Engine
with Buildx. Start Docker. For deployment, install the updated `agent-sandbox`
CLI and use your normal ASB configuration. No host Go, Node, npm, compiler,
upstream release, or existing Orchestrator runtime is needed.

From this private checkout, build and install the latest committed private main:

```bash
./deploy-asb-daemon.sh agent-sandbox
```

Windows, using PowerShell 7.4+:

```powershell
.\deploy-asb-daemon.ps1 agent-sandbox
```

Both commands build **all** required host components in Docker, then upload and
activate the resulting bundle using `asb harness orchestrator --bundle`. The same
command works for a first install and subsequent updates. `--sandbox NAME` is
also accepted. Add `--no-tunnel` to preserve an existing SSH forward.

Build without connecting to any sandbox:

```bash
./build-asb-daemon.sh
```

Windows: `.\build-asb-daemon.ps1`. The final output line is the absolute bundle
path under `~/.ao/fork-builds/artifacts/docker`, alongside its `.sha256` file.
Docker builds Linux x64 for the current ASB guest, including on an Apple Silicon
host through Docker Desktop's Linux emulation. This does not build Electron or
install provider CLIs; those remain managed by your ASB agent profiles.

By default, both scripts build source from this checkout's **working directory**,
including uncommitted changes and new source files. They do not fetch or select
`origin/main`. A temporary Git index records a reproducible local snapshot without
changing your branch or staged work. Ignored files, untracked environment/key/
credential files and non-source binaries are excluded. Add `--ref HEAD` to build
only the current commit, or use another explicit committed ref.
Builds need internet access to download pinned toolchains/dependencies on their
first run; subsequent builds reuse Docker layer and dependency caches. A valid
cached bundle skips Docker entirely. `--rebuild` re-exports using those layers.
`AO_FORK_BUILD_DIR` changes the host cache directory.

Upload a previously built bundle without Docker, Git or a compiler:

```bash
./deploy-asb-daemon.sh agent-sandbox --bundle /path/to/bundle.tar.gz
# Or directly, without these wrappers or Python:
asb harness orchestrator agent-sandbox --bundle /path/to/bundle.tar.gz
```

Deployment restarts the AO service, checks readiness and its actual executable,
and preserves its data directory, identity and pairings. The printed pairing
code is a credential. Ordinary `asb harness orchestrator agent-sandbox` reuses
the installed private bundle; it does not fetch/build moving main.

`asb harness orchestrator agent-sandbox --rollback` selects the retained previous
release only when recorded storage compatibility markers match. It does not undo
database migrations. Take a consistent backup before schema-changing upgrades.
An initial replacement of an unmanaged upstream install has no known rollback
compatibility; a portable Docker artifact cannot infer that host's old schema.

### Ownership and build boundaries

The [container build plan and maintenance notes](CONTAINER-BUILD.md) describe the
implementation and verification. `scripts/asb-container/Dockerfile` invokes the
existing pinned ACP/tmux scripts in Debian Bookworm (glibc 2.36, older than the
Ubuntu 24.04 guest). It compiles a static `ao_local` daemon and rejects Unreal
provider dependencies. The resulting archive contains only
`resources/{daemon,acp-runtime,tmux,browser}` and bundle metadata. Node, patched ACP
adapters and the remote ASB Chrome payload/installer are included; Electron,
desktop browser execution and Cloud tooling are excluded.

Only a narrow source snapshot enters Docker. `.git`, credentials, local
state and prebuilt host resources do not. Private Git access stays on the host;
no GitHub credential, SSH key, ASB API or service data enters the builder. Docker
may use an existing selected context or `DOCKER_HOST`; this script creates no
network listener and requires no privileged build container.

`agent-sandbox` still owns generic bundle validation, checksum verification,
staged installation, activation, readiness and rollback. The existing
`agent-sandbox-config/harnesses/orchestrator/harness.json` retains its service,
installation root, data directory, host identity, primary port 3001 and
authenticated port 3011. No ASB/config change is needed for this build workflow;
use the ASB CLI version that supports `--bundle`.

### Legacy runtime reuse

For an explicitly selected native-Go build using an already installed runtime:

```bash
./deploy-asb-daemon.sh agent-sandbox --builder reuse
```

This older path requires Python 3.12+, Go, SSH, ASB and matching runtime inputs.
`--runtime-bundle ... --runtime-ref ...` or `--runtime-release TAG` can supply its
runtime, but are **not needed for Docker builds**. Retained older deployment
records below describe that legacy path; pre-container source refs require it.
The original shell/PowerShell entry points remain compatible, and no excluded
upstream source has been removed.

## ASB deployment transaction

Add optional bundle settings to a harness manifest and `--bundle`/`--rollback`
to the existing command. Existing harnesses without bundle settings keep their
current behavior. Preserve the legacy VM stamp; track bundle identity separately.

1. Validate options and the host artifact before changing the running service.
2. Transfer to a private staging path without logging binary contents; compare
   SHA-256 on both ends. Validate archive paths, links and entry types.
3. Extract into a new immutable release, run its declared verification command
   and record provenance. Keep the current and previous releases.
4. Capture the previous target, then atomically replace `current` using a
   temporary symlink and rename. Preserve `KillMode=process`.
5. Restart through the existing ASB service, verify readiness and the executable
   actually running, then commit the deployment receipt and print pairing details
   through the existing credential-redacted path.
6. Restore the previous target on a storage-compatible failed activation. Keep
   failures reviewable. A binary rollback does not undo SQLite migrations: the
   first effort patch must keep schema unchanged, and later schema-changing
   upgrades need a consistent database backup and explicit restore policy.

Plain invocations must not silently replace a recorded private build with the
upstream download. Recreated VMs need a cached/pinned bundle or a clear instruction
to deploy one. Do not create a competing upstream user service, enable Cloud
linking, change listener authentication, or expand VM egress for private builds.

## Effort discovery

The upstream baseline used `opencode models`, retaining IDs only. The private
OpenCode 2 discoverer opens ACP without sending a prompt, selects each model and
reads its actual effort choices. The installed local model publishes
`low, medium, high, xhigh, max`. These are literal provider values, not an AO
mapping to another vendor's tiers. The catalog has an explicit schema version so
old ID-only caches are invalidated. The ASB startup hook refreshes that catalog.

Session creation now includes OpenCode 2 in effort validation. Chat forwards
model then effort through ACP; TUI writes a native `provider/model#variant`
reference to its inline session agent. Model/effort metadata stays separate.
Unrecognized values for a listed model are refused. The original CLI catalog
remains available to older OpenCode (v1); an OpenCode 2 lacking ACP model options
reports discovery failure instead of inventing effort support.

Detached ACP hosts retain the latest complete config-option catalog from setter
responses and update notifications. Reconnection uses that catalog instead of
session/new's defaults. Older idle OpenCode bindings restore their durable
selection after replay correlation and the reader gate are ready; active prompts
are never reconfigured to repair a label.

## Implementation and live result

- AO: `5e9716d1bb` adds discovery; `615b410d91` adds root build/deploy commands;
  `2b7022519a` fixes effort launch validation and TUI forwarding;
  `442b8212fc` / `65d1f1c613` expose thinking, including completed turns;
  `5ac8b3797d` adds the local profile; `1bebcc6b25` preserves live ACP selections.
- ASB: `dad68e9` adds generic bundle transactions. The local main checkout and
  installed CLI also include concurrent origin changes through `0a424d5`.
- ASB config: `54d534b` selects private bundles, `f04589d` refreshes model caches,
  and `68bef58` adds harness privacy environment controls and usage instructions.
- That earlier rollout used `1bebcc6b25` with `ao_local`; its source
  commit, profile, migration-tree compatibility and runtime provenance are in
  `resources/asb-bundle.json`. No schema or generated API changes were needed.
- Real DeepSeek turns completed at low, high and max effort. A harder high-effort
  turn emitted persisted thinking; the real sandboxed desktop displayed it,
  retained DeepSeek after a daemon reconnect and sent another successful request.
- The original host identity and all three projects / thirteen baseline sessions
  were retained. Before the first update, consistent SQLite backups and an API
  baseline were stored under the guest data directory's
  `private-update-backups/20261122T015838Z` (owner-only). No restore was needed.
- The temporary test project was archived through the normal API and its two
  sessions stopped; upstream intentionally keeps their durable history. The
  diagnostic device was revoked and its token rejected with 401. Temporary
  desktop credentials/profiles and the diagnostic tunnel were removed.

See [validation](VALIDATION.md) for commands, evidence and exact gaps. Deployment
verification exercised healthy updates; real failed-activation rollback was not
injected into the user's running host. Archive rejection, atomic switching and
rollback mechanics have automated coverage; no database rollback is promised.

## Original implementation sequence

1. Commit this plan before implementation. Fix discovery with model-specific
   fixtures, no network calls in unit tests, and the relevant backend suites.
2. Implement artifact building and ASB transaction tests: first install, update,
   same-bundle reuse, checksum/archive rejection, failed health rollback,
   cancellation, legacy manifests and VM recreation. Run ASB's required Go build,
   tests, vet and cross-build checks.
3. Push each repository without force; fetch/rebase onto current ASB origin/main
   before pushing so concurrent work from the other host is preserved.
4. Deploy to the real ASB host, verify fork commit, identity and retained projects,
   then test effort discovery/selection with a disposable local-model session.
   Record cleanup, results and exact limitations in the change ledger.
5. Only after that works, add thinking display to the existing chat UI and verify
   the full path from harness events through persistence/API to rendering. Keep
   original upstream presentation where available and avoid a parallel transcript.
6. After those features work, audit and ablate unnecessary daemon capabilities
   in the private build: embedded Unreal Agent, telemetry/error reporting,
   upstream update checks, Cloud/account integrations and other phone-home paths.
   Preserve remote authentication/pairing, upstream API boundaries, agent execution
   on ASB and the configured local inference/provider connections. Prefer a small,
   explicit private build profile and centralized registration/startup seams to
   deleting upstream implementations. Verify actual outbound behavior and record
   remaining authority and exclusions.

Do not claim binary rollback guarantees, session survival or inference behavior
until verified. Record implementation commit references and merge notes here and
in the ledger as work lands.


## Archived project restore extension

The live private daemon was updated to `b76780ef5b` for archived project listing
and restoration. It includes the earlier `6d2cfb6506` Codex state-permission fix
and the existing `ao_local` exclusions. No migration or runtime-input change was
needed. The thin desktop's Archive page requires this API; older daemons retain
session browsing and show an explicit update instruction for project restore.

A fresh consistent backup/baseline lives on ASB under
`private-update-backups/conversation-20261122T055318Z`. The current one-project,
25-session baseline and exact host identity were retained. Disposable OpenCode
archive/restore preserved exact stored project config and conversation history;
project restore left its session archived until restored separately. See
[validation](VALIDATION.md) and [merge notes](CHANGES.md).

## Reviewer error: JSON body followed by another POST request

Read-only investigation on 2026-11-22 traced the reported
`provider.invalid-request` / `Hosted_vllmException` to this route:

```text
OpenCode 2.1.4 on ASB
  -> LiteLLM at 192.168.0.189:4000
  -> hosted_vllm/litellm-active/deepseek-v4.1-flash
     at 192.168.0.177:18000
```

The failing payload asks for a conversation title. Its exact system-prompt
prefix is embedded in the installed `@opencode/cli` binary, whereas AO's own
background task-naming prompt is different. Authenticated LiteLLM `/model/info`
inspection supplied the backend route; credentials and raw model configuration
were not copied into diagnostics.

The returned HTML says `Bad request syntax` and quotes JSON immediately followed
by `POST /v1/chat/completions HTTP/1.1`. This matches Python `http.server`'s
request-line parser error. It means an HTTP parser saw body bytes where it
expected the next request line. It is not a structured model/effort validation
response. An unread request body on a reused connection, incorrect framing or
an intervening proxy can produce this symptom; the responsible handler was not
isolated. The configured backend is the next place to inspect, including its
reverse proxy and any Python OpenAI-compatible wrapper.

The gateway source/SSH access is not present in these three checkouts. To fix it,
inspect body consumption on all handler paths, Content-Length/chunked handling,
and connection closure after early errors. Reproduce with consecutive requests
on one HTTP connection and verify both reach the model handler with independent
JSON bodies. Do not change effort choices or hide the error as a workaround.

The matching review was still marked running and had a TUI reviewer surface
when inspected. It was not restarted or replayed, and no claim is made that this
older Chat title failure stopped the current reviewer. No inference-stack fix
has been applied without the responsible gateway source/access.

## OpenCode 2 reviewer Chat deployment

The live daemon was updated to `081075aca64f663d3fbcae376e76f59b74053452`
with the `ao_local` profile. Bundle SHA-256:
`dc4f6741419a3cbbaf29e62584979694c6af81af3b2d1ac0d1262833e82174de`.
The actual `/proc/<health-pid>/exe` resolves below
`~/.ao/host/releases/fork-dc4f6741419a3cbbaf29e62584979694c6af81af3b2d1ac0d1262833e82174de/resources/daemon/ao`.
Existing compatible ACP/tmux resources were verified and reused from the
previous `b76780ef5b` deployment; no migration or ASB installer change was needed.

There were no active tasks or running reviews at the pre-deployment check.
A consistent SQLite backup and API baseline are stored on ASB under
`private-update-backups/reviewer-chat-20261122T111944Z`. Readiness, the exact host
identity and all baseline IDs were checked after activation: one project and
27 sessions retained, with no missing IDs. No user review was started or stopped.

New OpenCode 2 reviewer identities prefer Chat. Existing Terminal reviewers
retain their saved interface; select **Reviews → Review interface → Chat** for
the next pass. Explicit approval settings apply to a fresh reviewer launch;
Chat recovery retains its saved choice and an existing Terminal process keeps
its launch settings.
See REVIEWER-CHAT.md for the configured permission semantics and VALIDATION.md
for live native/provider checks and broad-suite limitations.

## DSH shared-home rollout

The local ASB CLI includes `123cac5` and `fa42c93`; the config repository uses
`ee1e31b`. Its agent profile enables DSH through the existing global mapping,
with the DSH agent's `globalConfigHarness` referencing the single harness seed.
ASB binds `~/.dsh` to `/data/.config/harness/dsh`, so AO, direct CLI launches and
the Web service share persistent credentials, state and provider configuration.
The old default home is preserved under `.asb-home-backups` inside that home.
An additional pre-update snapshot of both homes is in
`/data/.config/harness/dsh-backups/before-global-20261122T131207Z`.

The shared root patch configures local models for ACP and headless as well as
Web. Web-specific UI/preset settings remain in its profile. Both telemetry
plugins are disabled globally, and the DSH and AO service manifests supply
`DSH_TELEMETRY_DISABLED=1` in their launch environment. DSH rejects that key in
`.env`. Web's `danger-full-access` setting is not exported into AO sessions.

AO source `2bbaf0a110571549f3a8a714c48c5e24237c1b76` adds the root patch and home
`.env` to DSH model-cache invalidation. The `ao_local` bundle is deployed:

- Bundle SHA-256:
  `036457471903eae1cd228714aa937260669f010dc3c0994a558dbd2f26ac5a79`.
- Daemon executable SHA-256:
  `0a93bbfe6c14028b0b07ff08376a332a3c319646c36673addbca21225dfeb226`.
- Release directory:
  `~/.ao/host/releases/fork-036457471903eae1cd228714aa937260669f010dc3c0994a558dbd2f26ac5a79/`.
- Consistent SQLite backup/API baseline:
  `private-update-backups/dsh-global-20261122T131718Z` under the AO data dir.

No active turns were running before activation. The host identity and all 37
baseline sessions remain. The real daemon's DSH refresh discovers
`deepseek-v4.1-flash`, `deepseek-v4.1-flash-fast` and `glm-5.3-flash` on `litellm`.
Real isolated ACP and headless low-effort requests pass against local DeepSeek;
Web is healthy. A desktop rebuild is not needed. See VALIDATION.md for the
Ubuntu host package-catalog mismatch and exact platform/suite gaps.

## DSH launch selection fix

Source `22cade9abcfe8dc38f7c324668da5083b7986da2` is deployed with `ao_local`:

- Bundle SHA-256:
  `e5eab2db84efe0f1124051cdd5b7643dc315dad911ec855e5be116eacf3b5108`.
- Daemon executable SHA-256:
  `da88aac0695ee6ac40e561d5c8f0de1b9356725676bc378cb8ada68f4bdc678c`.
- Release directory:
  `~/.ao/host/releases/fork-e5eab2db84efe0f1124051cdd5b7643dc315dad911ec855e5be116eacf3b5108/`.
- Consistent `ao.db` backup and API baseline:
  `private-update-backups/dsh-launch-20261122T134405Z` under the AO data dir.

The actual ready daemon's `/proc/<pid>/exe` hash matches the archive. The host
identity, all 42 pre-update sessions, one project and the exact DSH disabled-model
list remain. No active turns were present before activation. Compatible existing
ACP/tmux runtime resources were reused; there is no SQLite migration.

After refresh, the real daemon reports a fresh `acp` catalog whose local DeepSeek
model offers `low`, `medium`, `high`, `xhigh`, `max`. Chat sends the chosen literal
effort after setting the model. Terminal launch/restore supplies the chosen
route and effort through a final, launch-scoped DSH patch, overriding the shared
headless profile default. See CHANGES.md for the precise merge seams.

No desktop rebuild or ASB/config update is required. Reopen the creation form;
restart the desktop if its existing view still holds a cached model list. The
fix applies to new launches and explicit setting changes, without rewriting
existing session choices or the shared DSH default.

## DSH Max launch admission

The previous DSH update left the session manager's explicit-effort harness
allowlist unchanged. Thus the real catalog could advertise Max, but creation
returned `UNSUPPORTED_EFFORT` before DSH started; Chat also dropped inherited
effort. `611d15756a9fa52d0d05fcf82fa4a88f5f8096e6` adds DSH to the existing
model-catalog validation path and resolves a default model for effort-only
launches. The model/provider configuration does not need changing.

The tested `ao_local` bundle is deployed:

- Bundle SHA-256:
  `056a11de58ba34b7ffdd498781d11f7ec2d694e752339a993571741c522cc3e5`.
- Running daemon executable SHA-256:
  `4f6b1482719c7dee1627e89f8224ddc80dddf30a2e65700390a10b514c08d871`.
- Release directory:
  `~/.ao/host/releases/fork-056a11de58ba34b7ffdd498781d11f7ec2d694e752339a993571741c522cc3e5/`.
- Consistent SQLite backup/API baseline:
  `private-update-backups/dsh-max-20261122T142111Z` under the AO data dir.

Before activation, a disposable daemon using the old binary reproduced the exact
HTTP rejection in Chat and Terminal. Its replacement using the new binary and
verified existing runtimes accepted both requests and returned the local model's
markers at Max, with the Terminal overlay checked independently. The disposable
data, processes and launch records are separate from the user's AO instance.

The live daemon is ready and its actual executable hash matches the bundle.
All 44 baseline session IDs, the project, host identity and complete DSH harness
defaults are retained. No active Chat turns were present before activation;
existing Terminal processes are preserved by ASB's service lifecycle. There is
no migration, API change or shared DSH configuration change. Max works with the
existing desktop; the separately packaged shared-start-page change needs a
desktop restart.

## Native OpenCode 2 / DSH forks and interface switching

Deployed source: `ba887a9fb096c33cce798f563880a41d103ee68a`, including
`34297dc355` (native forks/handoff) and `9fed173d98` (idle OpenCode UI proof).
The existing root commands build and deploy this pinned source:

```bash
./build-asb-daemon.sh --sandbox agent-sandbox --ref ba887a9fb096c33cce798f563880a41d103ee68a
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle "$HOME/.ao/fork-builds/artifacts/ba887a9fb096c33cce798f563880a41d103ee68a-local-linux-x64.tar.gz" --no-tunnel
```

- Bundle SHA-256:
  `4680e46bbda039971dfe46958bd581f02e4edf537532a3ae6ae4480163efe3c0`.
- Actual running daemon executable SHA-256:
  `a79e12469a5b6eb970eb2041447d4a557fff40e2dbcf13d38d638f537252c922`.
- Release directory:
  `~/.ao/host/releases/fork-4680e46bbda039971dfe46958bd581f02e4edf537532a3ae6ae4480163efe3c0/`.
- Consistent SQLite backup, baseline and post-update verification:
  `private-update-backups/native-fork-handoff-20261122T165639Z` under the ASB AO
  data directory (`/data/.config/harness/orchestrator/data`). The UTC backup
  timestamp precedes the local Australian date used in the validation heading.

The system-managed `asb-harness-orchestrator.service` is active and `/readyz`
returns 200. Its actual `/proc/<MainPID>/exe` matches the bundle, all 52 baseline
sessions and eight projects remain, and host identity plus exact harness defaults
are unchanged. No active Chat turns were running before activation. Compatible
ACP/tmux resources are reused from the previous `611d15756a` release; there is
no migration, frontend build or ASB/config change.

Existing desktop controls discover these capabilities from the daemon. OpenCode
uses its native TUI; DSH uses the explicitly labelled AO interactive ACP terminal
bridge because the provider's shipped headless profile is one-shot. Existing
Terminal processes keep their old launch code: relaunch them through AO to gain
new identity/bridge support. OpenCode native handoff requires a single tab in
the managed TUI; close additional tabs before switching or forking. Historical
turn forks and DSH replay of image/non-text user input remain unsupported.
See FORK-HANDOFF.md for precise contracts, source-preservation guarantees and
upgrade checks, and VALIDATION.md for provider experiments and suite gaps.

## Default context trimming

Source `9030c1370dbe3eb10518e8ec555e80b9e4a3df36` is deployed with `ao_local`.
Generated default context no longer includes Browser panel, Showing pages in
chat or Session Artifacts instructions. Normal upstream builds retain them.

- Bundle SHA-256:
  `e67e3f728a4ea15bdfc640e0bb6b65c17fd0280be0393d277407d3629376bde8`.
- Running executable SHA-256:
  `7d422308905bf3f4ce00bb34d0465a9e58caa6c82c12cbc68451fc529113e9d7`.
- Release directory:
  `~/.ao/host/releases/fork-e67e3f728a4ea15bdfc640e0bb6b65c17fd0280be0393d277407d3629376bde8/`.
- Consistent SQLite backup, baseline and verification under AO data:
  `private-update-backups/desktop-prompt-20261122T212537Z`.

No active Chat turns were running before activation. Readiness and the actual
system-service executable hash pass; all 56 baseline session IDs, eight project
IDs, host identity and exact harness defaults are retained. Compatible ACP/tmux
resources are reused from `ba887a9fb0`. No migration or desktop rebuild is needed.
Existing conversations keep instructions already delivered to the provider;
new starts and standing-prompt regeneration use the trimmed defaults.

## Claude Chat session cost

Final daemon source `5d779f341f0de311cd5067fc2b8e5e5a744cab41` is deployed with
`ao_local`. It includes cost API/bridge `2e0cfd3ec6` and the explicit route-funding
fix. The root thin desktop is packaged from `01275ed944` and needs a restart to
load the cost readout; no ASB/config repository change is required.

- Bundle SHA-256:
  `1c999b12fd7de594492d6df62404e59969b2197a86be25cdcad0072735a2f95e`.
- Actual running executable SHA-256:
  `d06375045fad817aa94a02400a0b560181d14433318f32826348109a59a8a8bd`.
- Release directory:
  `~/.ao/host/releases/fork-1c999b12fd7de594492d6df62404e59969b2197a86be25cdcad0072735a2f95e/`.
- Final consistent SQLite backup, baseline and verification:
  `private-update-backups/claude-chat-cost-funding-20261123T034442Z` under AO data.
- The crash handshake and recovery baseline are preserved in
  `private-update-backups/claude-chat-cost-final-20261123T032450Z`.
  The initial cost deployment also has backup
  `private-update-backups/claude-chat-cost-20261123T031730Z`.

The final service is ready and its actual executable matches the bundle. All 56
baseline sessions, eight projects, host identity and exact harness defaults
remain. SQLite quick-check passes; none of the baseline IDs for 361 messages,
80 turns or 1,350 activities are missing. The unsupported-harness cost read returns
`supported:false` without an amount, and missing-session behavior is HTTP 404.
Compatible ACP/tmux resources are reused; no migration is needed.

During final verification, concurrent full frontend tests and packaging caused
host memory pressure: the kernel OOM-killed the 20 GiB sandbox VM. The gateway
survived. The VM restart exposed an empty `~/.ao/running.json`, blocking daemon
startup. With the service stopped and no daemon process/listener present, that
zero-byte handshake was copied/fsynced to `running.json.crash` beside the backup
and only the stale original was removed. The normal ASB bundle command then
completed activation and recreated the handshake. No database repair or manual
session rewrite was performed. Native Terminal processes running before the VM
crash may need Resume. The original loopback-only SSH forward at
`127.0.0.1:3012 → ASB 127.0.0.1:3011` was restored and answers the identity probe.
The finished lab and its 2 GiB of memory-backed dependencies were removed.

See SESSION-COST.md for pricing/module semantics and VALIDATION.md for exact
fixture/native checks, unrun paid-model validation and known lint/platform gaps.

## Additional task-agent deployment (2026-11-23)

Daemon source: `4842b67b2ab59f1d490c17601aacb9d5c785b88a`.
The daemon adds migration `20261123055355726_task_agents.sql`; upgrade the
private daemon as well as the desktop to use additional task subtabs.

```bash
./build-asb-daemon.sh --sandbox agent-sandbox --ref 4842b67b2ab59f1d490c17601aacb9d5c785b88a
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle "$HOME/.ao/fork-builds/artifacts/4842b67b2ab59f1d490c17601aacb9d5c785b88a-local-linux-x64.tar.gz" --no-tunnel
```

- Bundle SHA-256:
  `35de4a250b0d29298970b0de3ccd9925a3a15895c8905a5f2b6ce20825a45eda`.
- Actual running executable SHA-256:
  `1c6ff6a2b32efc607373ade064e53c03d6debe624e20ff4135a9cda210a40920`.
- Consistent pre-migration backup, baseline and post-update verification:
  `private-update-backups/task-agents-20261123T072917Z` under the ASB AO data dir.

No Chat turns or native sessions reported active work before the update. The
system service is ready and its actual `/proc/<MainPID>/exe` matches the bundle.
SQLite quick-check passes. All 57 baseline sessions, eight projects, 363 message
IDs, 81 turn IDs and 1,351 activity IDs remain; host identity and exact settings
are unchanged. The existing SSH tunnel was reused. Compatible ACP/tmux runtime
resources are reused from the previous `5d779f341f` daemon bundle.

Before production update, a separate loopback daemon and disposable repository
on the same guest exercised OpenCode Chat with the local DeepSeek model, DSH
Terminal, archive/lock/restore, parent teardown and history across daemon restart.
See VALIDATION.md and TASK-AGENTS.md. No existing project/session was used as the
experimental parent. To roll back across this migration, stop the daemon and use
the consistent database backup together with the previous matching binary;
never run an older binary against the migrated database as a rollback shortcut.

## Task-agent refinements and suggestion ablation (2026-11-23)

Daemon source `44a3902f201245fac4ad4eb4fb8cbd81035f433f` is deployed with
`ao_local`. It adds native sibling forks and lead/orchestrator coordination
guidance, and disables generated next-prompt suggestions before any model call.
The root desktop package includes shared agent creation, tab menus, interface
switching, hidden locked composers and native paste/fullscreen fixes.

- Bundle SHA-256:
  `bf0a3ad870e22f0545547d0c4a8b705e961359036ff50fc205bad345017dcf11`.
- Actual running executable SHA-256:
  `df8320639901c6397ae1324b097afdceb38ec9604b143c57e7b5bb88166fefb6`.
- Consistent backup, baseline and post-update verification under AO data:
  `private-update-backups/task-agent-refinement-20261123T115220Z`.

No active/queued Chat turns or active native sessions were reported before
activation. The system service is ready and its actual `/proc/<MainPID>/exe`
matches the bundle. SQLite quick-check passes; all 62 baseline sessions, eight
projects, 395 message IDs, 93 turn IDs and 1,435 activity IDs remain. Exact
settings and host identity are unchanged. The existing SSH forward is reused.
This update adds no migration and reuses compatible ACP/tmux runtime inputs.

Before deployment, a separate loopback daemon on the same guest exercised
OpenCode and DSH using only the local DeepSeek route. Both sibling forks retain
visible history and native model recall while sharing the parent's exact
checkout/branch. CLI create/list/read/send, strict Chat/Terminal round trips,
locked input/fork refusal, stopped Unlock and parent archive pass. Experimental
sessions are archived and the isolated daemon is shut down. See VALIDATION.md
for the live-discovered service admission fix, actual PR claim experiment and
remaining platform/test gaps. Existing agent processes keep their previously
loaded standing instructions until their next controller start.

## Deterministic completion rollout (2026-11-24)

Deployed source `f928db69773defdf805fe926a1518780fb29509e`, including integration
`ad1a6962c3` and storage core `a26135ad58`. The unrelated concurrent private-main
GitHub fix `2a95522b2e` is retained. No desktop rebuild is needed for these
CLI/daemon messages; the existing Chat stream renders callbacks normally.

Built with the root command, reusing compatible ACP/tmux inputs from the previous
`44a3902f201245fac4ad4eb4fb8cbd81035f433f` install:

```bash
./build-asb-daemon.sh --sandbox agent-sandbox --ref f928db69773defdf805fe926a1518780fb29509e
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle ~/.ao/fork-builds/artifacts/f928db69773defdf805fe926a1518780fb29509e-local-linux-x64.tar.gz --no-tunnel
```

- Bundle SHA-256:
  `888736a903053688eb51b9f153120c0be1866b12f89a3953efb39ee0aebaf457`.
- Executable SHA-256, verified both inside that archive and through the live
  system-service `/proc/<MainPID>/exe`:
  `e8ef461bf40fae2e1ae17829e729d5b85509b710ab068e14b2166e7f00f0377c`.
- Before activation, no running/queued Chat turns, active native agents or
  pending approval states were present. Consistent SQLite backup and settings /
  identity baseline:
  `/data/.config/harness/orchestrator/data/private-update-backups/deterministic-messaging-20261123T145948Z`.
- After activation, service readiness and SQLite quick-check pass. All baseline
  IDs remain: 66 sessions, eight projects, 537 messages, 127 turns and 1,666
  activities. Exact settings and host identity are unchanged. Both new
  coordination migrations are applied, and a missing-policy API request is
  rejected without starting work.
- The existing desktop SSH forward on local port 3012 remains healthy. No
  pairing credentials are rotated. Deployment logs contain pairing material
  and remain private; do not publish them.
- Ten owned disposable messaging sessions are archived with history retained;
  the isolated daemon is stopped. Real OpenCode/DSH Chat/Terminal, native caller,
  failure and offline-receipt/restart evidence is recorded in VALIDATION.md.

Inside an agent session, choose explicitly:

```bash
ao task-agent create TASK_ID --name 'Cross check' --prompt 'Review cancellation' --notify on-completion
ao send --session AGENT_ID --message 'Check this specific issue' --notify on-completion
ao send --session AGENT_ID --message 'Thanks; no further work' --notify none
ao work get REQUEST_ID
```

Completion is the requested prompt/turn ending. Native opt-in currently requires
managed OpenCode 2 or DSH with a launch acknowledgement. Existing native processes
retain their loaded code/instructions: explicitly relaunch them to enable the
protocol, or use Chat / opt-out. Do not restart user work automatically. Supported
Chat harnesses use durable AO turn records. See DETERMINISTIC-MESSAGING.md for
retry semantics, execution fences and conservative native-input limitations.

## General agent presets rollout (2026-11-24)

Source: `35081484cfe7c97c6501577190a319185d603709` (core `8c47c9b9b4`).
[Design and merge seams](GENERAL-AGENTS.md). Build and install:

```sh
./build-asb-daemon.sh --sandbox agent-sandbox --ref 35081484cfe7c97c6501577190a319185d603709
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle /home/nathanw/.ao/fork-builds/artifacts/35081484cfe7c97c6501577190a319185d603709-local-linux-x64.tar.gz --no-tunnel
```

- Bundle/archive SHA-256:
  `9bf26d0fec0fd860501c60f9e87659f24a9212081ab416b1190f07af7a15378e`.
- Bundled and running **executable** SHA-256:
  `fb9c8690bc204068fcb6a92171231eb2d1726e59571bb17dce1e6b186568ba8e`.
- Compatible ACP/tmux inputs reused from the previously deployed `f928db6977`;
  no runtime dependency changes were needed.
- Zero active/queued turns, active native sessions or blocked approvals were
  confirmed before taking the consistent SQLite backup at
  `/data/.config/harness/orchestrator/data/private-update-backups/general-agent-presets-20261123T234445Z`.
  Its baseline and `verification.json` record the successful update.
- The running service PID/executable match readiness and the bundle. SQLite
  quick_check is `ok`. All 66 sessions, eight projects, 537 messages, 127 turns,
  1,666 activities and prior work-request IDs remain. Exact session model,
  effort and permission values, project configs, existing settings, identity
  files and authenticated host identity are preserved. The new catalog is `[]`.
- The existing desktop SSH forward on local 3012 is healthy; no pairing
  credential was rotated. No production test session, model request or preset
  was created. `ao agent-preset list --global` reads the initial empty catalog.
- Real local-model tests used a separate daemon on loopback 3003 and scratch
  data under `/home/agent/.ao/task-agents-validation`. Owned fixtures are
  stopped/archived with histories retained; test preferences are restored and
  that daemon is stopped. Claude settings lookup incurred no inference call.
- The checkout's thin desktop is rebuilt and audited. Restart its currently
  open process to load the new General editor; the existing session data and
  saved host credentials are left intact. Existing agents can use the CLI now;
  fresh launches receive the new concise preset instructions.

## Prompt reporting follow-up, 2026-11-24

Source `6d9ccc6ae4c47d2cb49b19d7c35046e869b2564a` is deployed with `ao_local`.
Done reports enter the existing durable delivery queue immediately; ordinary
upstream settlement, informational batching and delivery fences remain intact.
The CLI confirms saved reports and provides report/artifact lookup commands.
Private agent instructions explicitly distinguish requested-turn callbacks from
final assignment reporting and give the artifact registration/report recipe.
The actual local-model two-agent lead test measured 24.115 ms report delivery.

Archive SHA-256: `2c15b70d21cd6cf31b40891213551ee3735674c068d01bb1c10afb1323ac139d`.
Executable SHA-256: `aa4b367c3923072da89199f8243ba40088794ae0288b3837eb0721afefaa8e7a`.
After an idle check and database backup, health, executable identity, all existing
record IDs, project settings, presets and the original user artifact were
verified. See [REPORTS-AND-ARTIFACTS.md](REPORTS-AND-ARTIFACTS.md) for evidence,
merge points, backup location and validation limits. There is no new migration
or ACP/tmux runtime input change.

### Artifact writes and stop-first Chat handoff, 2026-11-24

The live `agent-sandbox` daemon now uses source
`4df158fc2725be76110f0e8e866c4448f4be6273` with profile `ao_local`.
Bundle SHA-256 `e304467d2ce54844a6dc8aa79b7bc7e59c5be68b305a5d387795e6d0f991e3fa`;
executable SHA-256 `b31902a1cac53b3ad9b000b5b92e78fb269b5924704c05996e7eeee1c259774b`.
A fresh idle check and consistent backup preceded deployment. Readiness,
executable hash, SQLite integrity, baseline IDs, settings/tuning/config, identity,
every retained artifact hash and the existing desktop SSH forward pass.
The isolated test daemon was stopped after owned fixtures were terminated.
[ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md) records real DSH
Auto/Bypass artifact writes, DSH/OpenCode handoffs and `ao render` verification,
backup location, merge seams and exact limits.

## Dependency security refresh rollout (2026-11-24)

Production `agent-sandbox` now runs source
`42bc9826e97058d762ccf4e8ae50777ef0577e07`, profile `ao_local`, replacing
`4df158fc2725be76110f0e8e866c4448f4be6273`. Dependency versions, compatibility
holds and build provenance are documented in [DEPENDENCIES.md](DEPENDENCIES.md).
The owner explicitly approved this production rollout after the isolated ASB
bundle test and desktop validation.

```sh
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle \
  /home/nathanw/.ao/fork-builds/artifacts/42bc9826e97058d762ccf4e8ae50777ef0577e07-local-linux-x64.tar.gz \
  --no-tunnel
```

- Bundle SHA-256:
  `df301714355bac2e07dfda54be473ef3b290632e84e7e56d2bd0fa15fae43930`.
- Executable SHA-256, checked through the live process's `/proc/<pid>/exe`:
  `d94a237eb0c8692aa4e3cae48401f7d15892a2967c100d7ce2ddb3718f68c186`.
- Runtime: Node 22.23.5, tmux 3.8, libevent 2.1.13-stable, ncurses 6.6 and
  utf8proc 2.12.0. The portable tmux build was already exercised on ASB; no
  system package installation was required. The schema compatibility marker is
  unchanged: `ao-sqlite-b74046e4bb8d719fcdc5d6f7d69d0035ab88bfaf`.
- Before activation, there were zero running/queued turns, active sessions,
  blocked inputs or tmux sockets. Consistent SQLite backup, baseline
  and post-rollout `verification.json`:
  `/data/.config/harness/orchestrator/data/private-update-backups/dependency-refresh-20261124T094658Z`.
  The backup and metadata are private (directory 0700, files 0600).
- The running daemon reports `ready`; its process resolves to the new immutable
  release. SQLite quick_check is `ok`. All baseline IDs remain: 79 sessions,
  eight projects, 63 conversations, 756 messages, 171 turns, 2,111 activities,
  77 branches and six coordination requests. Exact session tuning/native IDs,
  project configs, persistent app settings, all 35 artifact hashes and host
  identity match the baseline.
- Loopback sessions/identity routes respond successfully. The authenticated
  listener on 3011 rejects unauthenticated project requests with 401 and retains
  its public identity probe. The existing desktop SSH forward on local 3012
  remains healthy. No production test session or model request was needed.
- The root desktop package was already rebuilt and audited. Close and reopen
  it with `./run-thin-client.sh` if its previous process is still running.
  Compatibility holds and full-suite/platform gaps remain as documented in
  [VALIDATION.md](VALIDATION.md#dependency-security-refresh-2026-11-24).

## Live cost and linked-worktree rollout (2026-11-24)

Production `agent-sandbox` now runs source
`3462f3c305d2a6be488363212d508649f5741456`, profile `ao_local`, for live Claude
cost, task-agent/worktree file review and explicit steer-versus-queue guidance.
[Implementation and merge seams](LIVE-COST-AND-WORKTREE-REVIEW.md).

```sh
./deploy-asb-daemon.sh --sandbox agent-sandbox --bundle \
  /home/nathanw/.ao/fork-builds/artifacts/3462f3c305d2a6be488363212d508649f5741456-local-linux-x64.tar.gz \
  --no-tunnel
```

- Bundle SHA-256:
  `89410cebf89f8b3cb375c3eb069402ffd143ed0fd84e7449f820ae0dfecb6a09`.
  Bundled and actual running executable SHA-256:
  `b05afd5bced054e5c3a68873bf8988182d3ae2070f830464a11a54e96cd30ebe`.
- The compatible ACP/tmux resources come from `42bc9826e9`: Node 22.23.5,
  tmux 3.8, libevent 2.1.13-stable, ncurses 6.6 and utf8proc 2.12.0.
  The storage marker remains
  `ao-sqlite-b74046e4bb8d719fcdc5d6f7d69d0035ab88bfaf`; no migration is added.
- Before activation, zero running/queued turns, blocked inputs, active sessions
  and tmux sockets were confirmed. Consistent backup, baseline and verification:
  `/data/.config/harness/orchestrator/data/private-update-backups/live-cost-worktree-20261124T110038Z`.
- Readiness and the live process's executable identity match. SQLite integrity
  and preservation pass for all 79 sessions, eight projects, 63 conversations,
  756 messages, 171 turns, 2,111 activities, 77 branches and six coordination
  requests. Exact session tuning/native IDs, project configs, app settings,
  35 artifact hashes and host identity remain unchanged.
- Primary sessions/identity reads succeed; unauthenticated project reads on
  port 3011 still return 401. The existing desktop SSH forward on local 3012
  remains healthy. No production model request or test session was created.
- The root thin desktop is rebuilt and audited, including the later Chat-column
  alignment. Close and reopen it with `./run-thin-client.sh` to load the new UI.
  Existing native agents keep loaded instructions; fresh launches/restores use
  the new steering guidance. Full checks and exact limits are in VALIDATION.md.

## Messaging joins rollout (2026-11-24)

Production `agent-sandbox` runs source
`a4a401256a5b723b593bbf8fa873c60a79333a59`, profile `ao_local`, for quiet progress,
exact request results, callback inspection and deterministic joined assignment
reporting. [Behavior/evaluation](MESSAGING-EVAL.md).

```sh
./deploy-asb-daemon.sh agent-sandbox --bundle \
  /home/nathanw/.ao/fork-builds/artifacts/a4a401256a5b723b593bbf8fa873c60a79333a59-local-linux-x64.tar.gz \
  --no-tunnel
```

- Bundle SHA-256:
  `7965e6912654ccd9a4901ebfc260b9e30e231cbfb4df333c4a43d900cef48b73`.
  Bundled and actual running executable SHA-256:
  `7c0f447b0d24ff1110924098c43c39b8180979b6cef91033ea75ebf49aa00a83`.
  Readiness reports `ready`; live process PID is `449298`.
- The complete archive was built with explicit `--builder reuse` for this
  iteration, reusing the matching runtime from `3462f3c305`: Node 22.23.5,
  tmux 3.8, libevent 2.1.13-stable, ncurses 6.6 and utf8proc 2.12.0. Runtime
  inputs are unchanged. Docker remains the default source-to-bundle build;
  [CONTAINER-BUILD.md](CONTAINER-BUILD.md) contains its portable commands.
- New additive migration `20261124123854815` installs member bindings and saved
  dispatch text. Storage compatibility is now
  `ao-sqlite-8d486fb963aa5a8af190d02632e80c3bf1ad8e40`; the old marker was
  `ao-sqlite-b74046e4bb8d719fcdc5d6f7d69d0035ab88bfaf`. Do not assume an old
  binary alone can roll back a changed schema. The consistent pre-update backup
  remains available at
  `/data/.config/harness/orchestrator/data/private-update-backups/messaging-join-20261124T132629Z`.
- Before activation there were zero queued/running turns, blocked inputs, active
  sessions and tmux sockets. All existing 79 sessions, eight projects, 63
  conversations, 756 messages, 171 turns, 2,111 activities, 77 branches and six
  work requests are preserved. Session tuning/native IDs, project configuration,
  app settings, all 35 artifact hashes and host identity match the baseline.
  SQLite quick_check is `ok`; the new table and dispatch column are present.
- Loopback sessions/identity return 200. Unauthenticated project access on the
  existing port 3011 still returns 401, while its identity probe returns 200.
  The desktop's existing SSH forward on local 3012 remains healthy. No production
  test session or model prompt was created. The separate evaluation daemon and
  its four completed agents were stopped; retained evidence is isolated from
  production data.
- The root thin package is rebuilt and audited. Close and reopen the desktop
  with `./run-thin-client.sh` to load the passive progress display. Already
  running native agents retain their loaded instructions; fresh launches use
  the updated coordination guidance. Full validation is in VALIDATION.md.

## Focused CLI guidance rollout (2026-11-25)

Production `agent-sandbox` runs source
`75082fdfc47dc6b510a49af84f5e0c3dbacbf0f3`, profile `ao_local`. This is the
guidance-only follow-up described in [MESSAGING-EVAL.md](MESSAGING-EVAL.md).
No desktop, permissions, task strategy, protocol or migration changed.

- Bundle SHA-256:
  `c4d1ebd43e9e32f08b99ea7db0155792264d928daf0b532f6b86af95627749d5`.
  Actual running executable matches bundled SHA-256:
  `d38d35ae74f4b9da8e241da8f927d3bac97b222f588f385b5a2c7e553d910c4f`.
  Readiness is `ready`, PID `515874`; installed catalog/work/report guides
  contain the new invocation, request-ID and automatic-report guidance.
- Explicit `--builder reuse` retained the matching runtime from `a4a401256a`:
  Node 22.23.5 and tmux 3.8. Docker remains the default complete-bundle builder.
  Storage compatibility remains
  `ao-sqlite-8d486fb963aa5a8af190d02632e80c3bf1ad8e40`.
- Production had zero active/queued turns, blocked inputs, active sessions and
  tmux sockets. Consistent backup and baseline/verification are retained at
  `/data/.config/harness/orchestrator/data/private-update-backups/cli-guidance-20261124T232347Z`
  (timestamp in UTC).
- All 83 sessions, eight projects, 66 conversations, 798 messages, 178 turns,
  2,218 activities, 81 branches and ten work requests are preserved. Session
  tuning/native IDs, project configs, app settings, 38 artifact hashes and host
  identity match; SQLite quick_check is `ok`. Existing primary/secondary auth
  behavior and the desktop's local 3012 SSH forward are healthy.
- Fresh agent launches use the compiled guidance; already-running native
  processes retain loaded instructions. The daemon installs its embedded guides
  at startup. No desktop rebuild/restart or model test prompt was needed.

## Artifact handoff guidance rollout (2026-11-25)

Production runs source `422785f946d8a32cffae8b96b1c7da8ae92edbb3`, profile
`ao_local`, with explicit own-root/write/register/link instructions and resolved
session-owned artifact links. [Diagnosis and isolated test](MESSAGING-EVAL.md).

- Bundle SHA-256:
  `cb611cceada0307b0a01b9a6d7b3a834905d4d66303066b05be842605cc4ddfe`.
  Bundled and actual running executable SHA-256:
  `3621610dbaacd140823df85a0a3531fb9b2d97e76e76cdd3312ffef8b1edaf2f`.
  PID `535286` is ready; installed guides contain the strict artifact contract.
- Explicit runtime reuse from `75082fdfc4` retains Node 22.23.5/tmux 3.8;
  Docker remains the default builder. No migration, API or runtime input changed.
  Storage compatibility remains
  `ao-sqlite-8d486fb963aa5a8af190d02632e80c3bf1ad8e40`.
- Idle checks found zero running/queued turns, blocked inputs, active sessions
  and tmux sockets. Consistent backup, baseline and verification:
  `/data/.config/harness/orchestrator/data/private-update-backups/artifact-guidance-20261124T235848Z`
  (UTC timestamp).
- All 87 sessions, eight projects, 69 conversations, 839 messages, 185 turns,
  2,308 activities, 85 branches and 14 work requests are preserved. Session
  tuning/native IDs, project configs, settings, 41 artifact hashes and host
  identity match. SQLite quick_check is `ok`; existing listener authentication
  and the desktop's local 3012 SSH forward remain healthy.
- The separate local-model test passed before rollout: both children and the
  lead explicitly registered their own report, with zero guide/help reads,
  AO-tool probes or temporary Markdown handoffs. Its four agents and daemon are
  stopped; evidence is retained separately. No production model/test prompt was
  sent and the owner's original run/files were not repaired or rewritten.
- Fresh launches receive the new standing instructions. Existing native
  processes keep loaded text; use a fresh orchestrator/session for a new check.
  No desktop rebuild is needed. Task strategy and permissions are unchanged.

## Remote inspection and controls rollout (2026-11-25)

Production `agent-sandbox` runs complete private bundle source
`1ac3517eaeb4f1e51329326a82d05c718fcbfece`, profile `ao_local`, PID `74793`
at verification. This includes the earlier inspection/control changes and the
ASB Chrome long-profile socket fix. Later fixture/docs commits do not change
its daemon/runtime source. Restart the rebuilt desktop with `./run-thin-client.sh`
to load the inspector, source filters and timeline/board UI.

- Bundle SHA-256:
  `2b5ee02cb6d3094bc2ebff84779ad02ecc6555837b417ea3deb795c46e9ff7e6`.
  The actual running executable matches bundled SHA-256:
  `d5b0ae0c3c91a0a5cd640852e79ca8d937f62d2ccc62755107c9654345617a8e`.
- The explicit private Docker build and complete-component smoke passed in
  [run 45621745842](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45621745842).
  Artifact `15026226462` contains the full daemon, ACP runtime, Node, tmux and
  pinned ASB browser installer payload. Actions are restored to disabled.
  No release publication or deployment workflow was run.
- ACP runtime signature:
  `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`.
  Runtime Node 22.23.5 / tmux 3.8; remote Chrome 158.0.8127.88 remains sandboxed,
  root-installed, with pipe-only CDP and no debugging TCP port. `7dee0d1d78`
  keeps Chrome's Unix socket paths short inside its private AO profile.
- Schema compatibility:
  `ao-sqlite-ada4d6aa00e066f5ee7369c29c22630562f03614`.
  This goal adds migration `20261125102251464_conversation_usage_samples.sql`.
  Reverting to a pre-inspection binary requires restoring the matching consistent
  pre-migration database/state, not simply replacing the executable. That original
  backup remains at
  `/data/.config/harness/orchestrator/data/private-update-backups/inspection-20261125T124657Z`.
- A fresh idle check/consistent final backup is retained at
  `/data/.config/harness/orchestrator/data/private-update-backups/inspection-20261125T132408Z`.
  All 94 then-existing sessions, eight projects, conversation/turn/message/activity/
  reviewer IDs, exact app settings/project configs, native bindings, 49 artifact
  file hashes, host identity and three paired device hashes are preserved.
  SQLite integrity_check is `ok`; the usage-sample migration is present. Derived
  search DB/WAL/SHM files may rebuild and are not canonical session state.
- Primary API, task usage and authenticated secondary API pass. Unauthenticated
  secondary project/session requests still return 401. The desktop's existing
  local SSH forward on `127.0.0.1:3012` is healthy. No production model prompt or
  test session was created. Existing native controllers retain their loaded
  code/instructions until naturally reopened; the rollout does not resume agents.
- The separate six-agent ASB evaluation and loopback web fixture are stopped;
  their histories/evidence are retained outside production. The temporary 3151
  SSH forward and owned Electron lab worktree are removed. The real desktop
  profile and unrelated worktrees remain untouched.

The Context view includes Claude's actual saved system prompts, full native tool
schemas and retained request messages/tool results, with source filters. Other
harness exports currently provide partial context; coverage notes and the latest-
request/historical limits are documented in VALIDATION.md. USD remains measured
Claude spend, never inferred per-tool billing. Root/lab desktop packages match
and pass the capability audit; the full native desktop smoke and separate real
Electron-to-ASB browser control check pass.

## Context/timeline rollout — 2026-11-26

- Production runs source `b44f30ed51147e57e99b128ff16efc858d9be28f`,
  `ao_local`, verified PID 154313. Running executable SHA-256:
  `6682a31b7c25cf2e3f3c36651042fca1c9afbe83bb0f19fbc2417fd045cd5b76`.
- Complete installable bundle:
  `~/.ao/fork-builds/artifacts/b44f30ed51147e57e99b128ff16efc858d9be28f-local-linux-x64.tar.gz`.
  Archive SHA-256:
  `354351388f8a99b01ab520781855bd582ee9f13cc12c993eb722dfbaccd5c054`.
- The local native-Go reuse builder was used with the prior verified bundle from
  `1ac3517eae`. Every runtime input was unchanged; all ACP/tmux archive entries,
  modes, link targets and bytes were independently compared with that baseline.
  ACP signature remains
  `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`;
  bundled Node 22.23.5 and tmux 3.8 pass native scratch smoke. The ordinary Docker
  default remains unchanged. This host's process lacks Docker socket access;
  automatic approval rejected broad repository Actions enabling. No repository
  security setting changed and Actions remains disabled.
- No schema migration. Compatibility remains
  `ao-sqlite-ada4d6aa00e066f5ee7369c29c22630562f03614`.
- Fresh idle-checked consistent SQLite/state/artifact backup:
  `/data/.config/harness/orchestrator/data/private-update-backups/context-timeline-20261125T160346Z`.
  Verification preserves all 101 sessions/eight projects, conversation/history/
  reviewer IDs, 53 artifact file hashes, exact app settings/project configs,
  native bindings, host identity and all three paired credential hashes.
  SQLite integrity is `ok`. Primary API and authenticated secondary pass;
  unauthenticated secondary session requests still return 401. Existing desktop
  forward `127.0.0.1:3012` is retained (`--no-tunnel` deployment).
- Read-only deployed checks cover default-70 Claude, default-71 OpenCode 2,
  default-73 dsh and default-74 Codex under the owner's default-69 task. All expose
  raw JSON and classified tool calls/results; saved system/tool definitions are
  present for Claude, dsh and Codex. OpenCode's historical partial coverage is
  labelled; a fresh separate local-model evaluation verifies future capture.
- Scratch agents/daemon at port 3141 are stopped; their histories remain under
  `inspection-eval-20261126/live`. No production prompt or example mutation was
  needed. Existing provider processes load new observation code on their next
  ordinary reopen; the updater does not admit work to force capture.


## Project work queue rollout (2026-11-26)

Production is updated to `b71d2f7bd74a83ca11bc53b3a15a744125f398f6` (`ao_local`),
PID `271559`. The bundle is
`~/.ao/fork-builds/artifacts/b71d2f7bd74a83ca11bc53b3a15a744125f398f6-local-linux-x64.tar.gz`;
SHA-256 `739e7e24ee8515b13e37ebeb5c583b76d4e1c96876b739634c854084cc7c877b`.
Executable hash `4e7e717d9971de03ab97a54fefa8bbeaa749e7e904556c86ae9ae804f2570b44`.

This adds queue migrations `20261125221305777` and `20261125224635123` and advances
compatibility to `ao-sqlite-3bec32b56c1dcc885663d989b33e00add8c33f87`. ACP runtime
signature remains `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`;
its inputs match the verified `1ac3517eae` baseline. The new bundle is complete,
including ACP/Node, tmux and existing remote browser resources.

Rollback requires the corresponding old database/state and executable. The
idle-checked consistent pre-migration backup is
`/data/.config/harness/orchestrator/data/private-update-backups/work-queue-20261125T235049Z`.
Its manifest and `work-queue-deploy-verification.json` confirm SQLite integrity,
all 101 sessions, eight projects, 53 artifact files, three pairings, exact settings
and native identities. The default queue is stopped/empty; no inference starts
as a deployment side effect. The temporary deployment tunnel is closed and the
existing host forward remains available.

Detailed implementation, native desktop evidence, real local-model OpenCode and
DSH/restart evaluations, unchanged security boundaries and exact test gaps:
[WORK-QUEUE.md](WORK-QUEUE.md).


Upgrade compatibility follow-up `b71d2f7bd7` pins new startup commands to the
current daemon's CLI path. Preserved provider processes may retain an old `ao`
on PATH; the queue does not require resetting those sessions. Original saved
startup receipts keep their exact message/identity across replacement. This fix
adds no migration. The final same-schema pre-update backup is
`/data/.config/harness/orchestrator/data/private-update-backups/work-queue-cli-pin-20261126T000351Z`;
`work-queue-cli-pin-deploy-verification.json` confirms PID `271559`, source/hash,
all baseline state and the authenticated listener. Original pre-migration backup
requirements above still apply to a rollback before the queue feature.


## Codex reviewer approvals and restart recovery (2026-11-26)

Production now runs `52c3dbe7e4c83fe54e57581f0ab70feac303e253`, PID `349067`.
`91e93324f3` fixes hard-coded Auto/read-only overrides of explicit reviewer
permissions; `52c3dbe7e4` carries the matching selected role's approvals through
startup recovery. WORK-QUEUE.md records the live failure, tests and successful
review retry. Native identities/model choices are retained; no migration,
ASB kernel/egress change or desktop rebuild is involved.

- Bundle SHA-256: `f51b8efc70ccbe5b8761a0f51e049be25ecb9616ce9a14261f026c5f18c935f4`.
- Running executable SHA-256: `63261468cb7e7c71c447c4b7c50f79fdc53bbbed3fd1c43dabcbed196ace9ffe`.
- Unchanged runtime signature: `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`.
- Unchanged storage compatibility: `ao-sqlite-3bec32b56c1dcc885663d989b33e00add8c33f87`.
- Idle-checked same-schema backup: `/data/.config/harness/orchestrator/data/private-update-backups/codex-review-permissions-20261126T040130Z`.
- Final deployment verification: `data/private-update-backups/codex-review-permissions-deploy-verification.json`.
  All 106 sessions, eight projects, 65 artifact files, three pairings, saved
  settings, native identities and queue intent/frozen items pass preservation
  checks. SQLite integrity is `ok`; unauthenticated secondary API requests are
  still refused. The existing SSH forward is retained.
- `codex-review-permissions-live-verification.json` in that backup directory
  records the preserved reviewer completing the retried pass with an approved
  verdict and GitHub review ID `6068391210`; its queue item then completed.


## Local queue workflow follow-through (2026-11-26)

The local service is subsequently updated to `e44276751d` with the shared
sandbox-compatible CLI transport. See
[AGENT-CLI-TRANSPORT.md](AGENT-CLI-TRANSPORT.md) for the exact binary, backup,
preserved-session checks, native harness evidence and validation gaps. The
historical rollout below describes the preceding version.

The separately managed local service now runs `bd45d7be00`; ASB remains on its
previous deployment. [QUEUE-FOLLOW-THROUGH.md](QUEUE-FOLLOW-THROUGH.md) records
the exact executable, backup, preserved identities/settings, scoped tool probes
and real attention-to-corrective-request verification. Only idle controllers
were refreshed; active work was retained. No desktop rebuild or runtime bundle
upgrade was required. The existing direct-to-main items are reported as a
saved PR-workflow mismatch, not silently completed or given fabricated PRs.

## Per-item automatic merges (2026-11-26)

Production runs `a19a7004974b2a9b9499a0c65f2744ee7ba2519c`, PID `375227`.
Work-item Auto merge is explicit/default-off. The daemon reuses guarded squash
merges and holds the lane until all PRs are merged. Confirmed-empty checks retain
the existing settling rule; Stop/cancel fences are checked before mutation.
WORK-QUEUE.md and CHANGES.md record implementation seams and complete validation.

- Bundle SHA-256: `e90dc39075089dbfa8017aec319a769df0504b04dbc20bd399a4e9c9fdefa5f5`.
- Executable SHA-256: `3b2e250946785d0f91656b0a6b827fb776f42599f1c24a9677f6ea18a92c392c`.
- Runtime signature unchanged: `d166f236179284359462b0dbc7666465d269b607136023f6cd0450df7f0ff383`.
- Storage compatibility unchanged: `ao-sqlite-3bec32b56c1dcc885663d989b33e00add8c33f87`.
- Idle-checked backup: `/data/.config/harness/orchestrator/data/private-update-backups/work-queue-auto-merge-20261126T044320Z`.
- Verification: `data/private-update-backups/work-queue-auto-merge-deploy-verification.json`.
  All 108 sessions, eight projects, 70 artifact files, three pairings, exact
  settings/native identities and three frozen queue items are preserved. The
  capability is published and legacy work is not opted in; SQLite/authentication
  and the existing SSH forward pass. No migration or production PR merge was
  needed for rollout validation. Stop queues before a pre-feature downgrade.
