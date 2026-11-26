# Private local daemon profile

The root bundle builder compiles the daemon with `-tags ao_local`. A plain
upstream `go build` retains upstream behavior. The desktop remains remote-only;
this profile applies to the executable running **inside ASB**.

The owner additionally authorizes running this same profile as an independently
managed daemon on the desktop host (2026-11-26). Explicit pairing to its
`--loopback-only` authenticated listener uses the ordinary remote-host transport;
the thin desktop never starts or adopts it. This mode binds only `127.0.0.1`,
persists `LoopbackOnly` and `NoPublicTunnel`, and preserves normal authentication,
identity and loopback-control-route fences. Agent execution then has this host
user's authority and ASB's outer VM boundary does not apply. See DAEMON.md.

The build tag selects constants in `backend/internal/localprofile`. These are
compile-time restrictions: old settings, environment variables and API requests
cannot switch excluded capabilities back on. Keep upstream implementations and
tests in the repository. Do not replace this profile with a collection of optional
environment defaults.

| Capability | Private build behavior and enforcement |
| --- | --- |
| Unreal Agent | Agent and Chat registry constructors, and the internal `unreal-provider` command, use separate build-tagged files. The builder rejects an executable dependency graph containing the embedded provider. Install/spawn/model access is unavailable. Thin harness pickers exclude Unreal; historical labels remain readable. |
| Product telemetry / install identity | Startup overrides telemetry config; `newTelemetrySink` returns a no-op with no identity. No PostHog exporter, telemetry install-ID creation, usage exporter or GitHub-login telemetry resolver. Internal telemetry routes are refused; CLI invocation/error counters are disabled. Existing telemetry data is retained. |
| Sentry | `sentryobs.Init` is a no-op in this build, including when a legacy or inherited DSN exists. Ordinary application logs remain local. |
| Automatic harness updates | Startup disables update checks, update-while-running, update-when-idle and session version refresh. Existing update-advisory requests report checks disabled. Explicit user-requested installation/update of external harnesses remains available. |
| AO Cloud | Cloud offering/control-plane URL are cleared. Account linking and legacy account-token authentication are refused. The host-address publisher exits immediately. Pairing/device credentials remain separate and usable. |
| Public tunnels / Tailscale TLS proxy | Cloudflared lookup/download/start and connector restoration are disabled. Public-tunnel and secure-pairing API actions are refused. SSH and the existing authenticated listener remain available. A stale AO-owned cloudflared process is still reaped on startup. |
| Mobile push | No Expo push dispatcher starts. Device pairing/roster and local notification records remain available. |
| Remote pricing catalog | The runtime that fetches the external LiteLLM price catalog does not start. This does not affect the user's local LiteLLM inference endpoint. Local transcript usage/token accounting remains; remote catalog enrichment and price overrides from that runtime are unavailable. |
| Browser / computer use | Browser automation and streaming runtime listeners do not start; Chrome mode is not prepared. Browser and computer-use API routes are refused; new agents receive no AO computer-use tools. Browser/browser-host CLI commands and configured browser forwarding are disabled. Cloudflared and Cua Driver installers are refused. |
| Default desktop prompt sections | Generated context omits upstream Browser panel, Showing pages in chat and Session Artifacts promises. Later owner requests authorize concise artifact/report recipes and self-contained `ao render` guidance through the isolated thin viewer; see [ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md). User/project instructions and retained upstream command/skill source remain. No browser automation or Cloud publishing guidance is restored. |
| Generated next-prompt suggestions | Private startup disables suggestion generation and never wires its background model runner. The service returns an empty suggestion before history reads or provider work, including direct API requests. The thin renderer also suppresses requests and cached suggestions. User-configured starter prompts remain available. Implemented in `d8ee072be9`. |
| Claude Chat session cost | A host-scoped cost read may run the trusted status-line pricing module on ASB. It resolves the current native session/config/account on the host, uses the existing provider/proxy configuration, bounds execution/output and keeps caches beneath AO data. There is no renderer-supplied command/path/credential, terminal-status-line shell execution, public price-catalogue runtime or desktop process launch. Other harnesses and local/unscoped thin views do no pricing IO. |
| Desktop bootstrap | The daemon bundle's CLI has no `ao start` desktop download/bootstrap command. Start its service with ASB or `ao daemon`. |

The primary listener remains unauthenticated loopback at `127.0.0.1:3001`.
The opt-in secondary listener keeps upstream bearer/device authentication,
lockout, identity verification and loopback-control-route exclusions. The profile
adds no listener and does not change the exact unauthenticated identity probe.
ASB owns SSH and VM egress policy; this build does not relax that policy.

## Remaining authority and limits

The owner-authorized remote Browser panel adds one session-scoped WebSocket
route, `/api/v1/sessions/{sessionId}/remote-browser`. It uses the existing app
listener authentication and terminal Origin/preview-host gate. A plain HTTP read
does not launch anything. The owning session must exist and be writable; one
view leases its isolated profile beneath AO_DATA_DIR. Disconnect or daemon
shutdown cancels its browser process tree. No additional network listener,
unauthenticated route, desktop browser owner, arbitrary CDP/evaluation command,
profile import, file navigation, download or computer-use tool is enabled.

The private ASB bundle contains a checksum-pinned official Chrome package and
installer. ASB extracts it into a versioned root-owned `/opt/ao-remote-browser`
directory, keeps the root-owned `4755` sandbox helper and installs missing Ubuntu
24.04 libraries. Package maintainer scripts, Google update jobs and repositories
are not installed. Chrome receives an AO-owned profile/cache/home/temp root,
background-network/update/metrics suppression and only the existing proxy's
credential-free host/port; provider/daemon credentials are not inherited. ASB's
egress allowlist still governs browser requests. No `--no-sandbox` fallback exists.

The daemon intentionally executes agents, shell commands, Git, workspace scripts,
terminal input and explicitly requested installers in ASB. Project approvals and
agent permissions remain meaningful; removing those abilities would remove its
purpose. An authenticated host client and sandbox agents retain that authority.

Historically, `bd45d7be00` added narrow queue-supervision tools to the AO stdio server.
Inspection is scoped to the item's original orchestrator/owned agents; only its
orchestrator can correct its saved lead in a running queue. Registered artifact
reads retain the confined file boundary. PR tracking uses the ordinary SCM
ownership checks with takeover disabled. These tools cannot run arbitrary CLI,
shell or HTTP operations, change approvals or launch a replacement worker.
Durable Needs attention notices retain Stop/cancel delivery fences. See
[QUEUE-FOLLOW-THROUGH.md](QUEUE-FOLLOW-THROUGH.md) for the contract and tests.

Those queue MCP workarounds are now replaced by the
[sandbox-compatible CLI transport](AGENT-CLI-TRANSPORT.md). It authenticates normal
HTTP API calls over private Unix/named-pipe IPC, with signed filesystem envelopes
for network-isolated Linux shells. Only a session's own mailbox is added to its
filesystem grants; existing network and approval restrictions remain. Saved
session/reviewer identities scope calls before the existing router/services.
No TCP listener or arbitrary command executor is added. This does not sandbox
hostile same-UID processes or remove the host's existing loopback API authority.

External harness executables and their bundled dependencies are separate products.
Their own update checks, telemetry, provider authentication and tool network calls
are not globally filtered by this Go profile. Model calls use the configured
provider, including the user's local LiteLLM route. Explicit Git/SCM operations,
account login, harness installs and user-configured integrations may use the
network. Existing historical rows and configuration files are not scrubbed or
deleted. Existing agent processes may continue using an older executable until
they are restarted. Use ASB's deny-by-default egress policy for network enforcement;
this change is not a claim that every child process is offline.

A 2026-11-23 investigation of denied regional `*.oaiusercontent.com/files/.../raw`
requests found Codex's `codex_core_plugins::remote::remote_installed_plugin_sync`
diagnostics reporting failed remote plugin bundle downloads. Both the default
`/home/agent/.codex/logs_2.sqlite` and the ASB `codextest` Codex home record the
`openai-curated-remote` plugins: openai-templates, pages, work-pets,
plugin-management, sites and visualize. Squid records the reported file URL and
related regional hosts with GET 403 outcomes, recurring in groups of six.
No signed URL queries or file contents are retained in this documentation.
This identifies a harness-owned download path. AO's Codex catalog discovery
starts `codex app-server`, so AO can trigger provider startup indirectly even
without opening a Codex thread; the retained proxy logs alone do not prove the
parent process for every individual request. This diagnosis does not change
Codex plugin settings or the ASB allowlist.

The ASB Orchestrator manifest now sets `OPENCODE_DISABLE_AUTOUPDATE=1` and
`OPENCODE_DISABLE_MODELS_FETCH=1`, plus `DO_NOT_TRACK=1` and
`OTEL_SDK_DISABLED=true`. The installed OpenCode 2.1.4 binary recognizes those
names; the update/catalog controls are also described in the
[upstream offline-VM guidance](https://github.com/anomalyco/opencode/issues/55308).
The deployed service environment and a fresh max-effort local-model turn were
verified. Previously started shared OpenCode servers and detached providers keep
their own environment. These controls do not constitute a network sandbox.

A bounded sample of the daemon's sockets still showed an ASB proxy connection;
gateway metadata showed existing project GitHub polling and independent vendor
harness traffic. No claim of zero network traffic is made. The AO-owned paths in
the table are disabled; ASB continues to enforce its egress policy for the rest.

There is no inherited desktop auto-updater in a headless bundle. The ASB manifest
no longer downloads GitHub's latest upstream daemon: updates require an explicit
host-supplied bundle. Runtime ACP/tmux resources are retained only when the builder
proves their upstream inputs match; their presence does not start a harness.

## Validation and upstream merges

Run the original suites with the ordinary build to catch regressions in shared
seams. Separately compile and exercise the private boundary:

```bash
cd backend
go test -tags ao_local ./internal/localprofile ./internal/daemon ./internal/httpd \
  ./internal/observe/sentryobs ./internal/cli ./internal/service/systeminstall \
  -run '^TestLocalProfile' -count=1
go test -tags ao_local ./internal/session_manager -run '^TestLocalProfile' -count=1
go vet -tags ao_local ./internal/localprofile ./internal/daemon ./internal/httpd/... \
  ./internal/observe/sentryobs ./internal/cli ./internal/service/systeminstall
```

Ordinary upstream tests that specifically require Unreal, telemetry or browser
features describe the upstream artifact; they are intentionally not all run with
the private build tag. The private tests cover refusal despite legacy credentials,
registry/command exclusions, installer exclusions and preserved remote routes.
The root builder checks the actual executable dependency graph and Go build info.

After an upstream merge review startup workers, new outbound clients, new
registrations/CLI commands and newly introduced browser/cloud/telemetry routes.
Keep unsupported desktop sections out of generated standing context, including
when old remote-browser configuration exists. Retain upstream prompt templates
and their normal-build tests when reconciling the two small prompt guards.
Reconcile the small `localprofile` guards with upstream changes; do not simply
accept the upstream side of conflicts. Build/package both variants, inspect the
private artifact and verify real pairing, effort launch and thinking display.
The change ledger records implementing commits and observed deployment evidence.
