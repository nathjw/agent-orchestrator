# Security boundaries

The thin desktop never launches or manages a daemon, harness, shell, local Git operation, browser automation runtime, or updater. Execution stays on the paired daemon host, with that host user's authority. A same-machine daemon has no VM isolation merely because the client treats it as remote.

- Keep the primary daemon listener on `127.0.0.1`, unauthenticated and local-only. Never expose it through a public bind or proxy.
- The opt-in secondary listener requires its bearer/device authentication and retains lockout and control-route fences. Same-host operation uses its loopback-only mode. Direct plaintext LAN access is only for a trusted network; SSH forwarding supplies transport protection for remote access. Lockouts use the connection source address; forwarded-IP headers cannot override it, including on loopback and inside WebSocket tunnels.
- The exact unauthenticated `GET /api/v1/identity` probe verifies opaque host identity and contract version before credentials are presented. It does not authorize another unauthenticated route.
- Pairing credentials stay in Electron main-process storage, encrypted through the OS facilities when available. Renderer host lists contain no credentials. IPC is allowlisted and restricted to the trusted app frame.
- Keep renderer sandboxing, context isolation, CSP, Origin checks, preview-host checks, and bounded request/response handling. Do not add generic filesystem, shell, IPC, or arbitrary protocol execution bridges.
- AO-owned state belongs under `~/.ao`, with supported data/run-file overrides for isolated testing. Never commit credentials, run state, database files, worktrees, or build outputs.
- The remote Browser panel receives pixels and sends bounded input/navigation commands to the daemon. Chrome runs with a daemon-owned profile and private transport. The client does not execute remote page HTML, start a local browser, import user profiles, or expose arbitrary CDP/evaluation commands.
- Local token/cost accounting for agent sessions is product data, not permission to restore external telemetry or a public pricing-catalog runtime.
- Do not force-delete dirty registered worktrees, bypass agent locks, infer permission from credentials, or deploy while merely validating a build.

Cloud accounts, telemetry exporters, public-tunnel setup, original desktop automation and upstream auto-update behavior are excluded from this fork. Remaining cleanup scaffolding is not authorization to re-enable them.
