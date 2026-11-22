# Remote-only desktop implementation plan

Status: initial implementation complete. This plan was committed before code
changes. See [the change ledger](CHANGES.md) for implementing commits and
[validation](VALIDATION.md) for passing checks and exact remaining gaps.
The later authorized private ASB daemon extension is documented in
[DAEMON.md](DAEMON.md); it preserves this desktop's remote-only boundary.

## Required outcome

Run Electron on the user's desktop as a client of an upstream AO daemon in ASB,
reachable over the user's existing SSH connection/forward. No AO Cloud account
is required. Desktop startup and shutdown never launch, adopt, stop, upgrade,
or require a local AO daemon or coding agent. Agent execution, project storage,
Git operations, session lifecycle, agent authentication, and terminal PTYs stay
on the host. Closing the desktop leaves remote sessions running.

Keep manually saved host addresses, per-device host credentials, host-ID and
contract-version checks, authenticated proxying, terminal WebSockets, events,
chat, project/session browsing, and remote session creation. Preserve remote
ownership when rendering links and artifacts. A disconnected host never becomes
the desktop's localhost or a local execution target.

## Implementation strategy

Prefer an additive thin-client build and narrowly documented shared seams:

1. A dedicated Electron main/preload entry point with an allowlisted IPC surface.
   Reuse upstream remote request, credential storage, registry, and proxy modules.
   Do not import the upstream desktop main entry point: it bundles and starts
   local runtimes and cloud integrations.
2. A dedicated renderer entry and small remote-only shell, reusing upstream
   router/session/chat/terminal/project components where practical. Preserve
   explicit host IDs for remote requests and navigation. Build-time replacements
   may select the thin shell and host management without copying large upstream
   components. Keep the replacement list short and centralized.
3. Decouple manual host pairing from AO account identity and account directory
   synchronization. Credentials remain in the Electron main process, encrypted
   with the OS keychain when available, and never enter renderer host lists.
   Do not fabricate a signed-in Cloud user or turn off host authentication.
4. Replace assumptions about a local daemon with desktop connection state and
   local presentation preferences. Unscoped local execution calls must fail
   closed, not silently execute on another host. Daemon-owned agent/session
   settings still use the explicit remote host.
5. Separate thin packaging: exclude the Go daemon, tmux, ACP/Node agent runtime,
   cloudflared, local agent-browser tooling, local wake/dictation helpers, and
   upstream update/publishing integration. Keep Electron, renderer assets, and
   dependencies actually used by the remote client. Give the thin app a distinct
   identity. All its persisted data stays under `~/.ao` or `AO_DATA_DIR`.

Cloud sign-in, cloud projects, billing, teams/sharing, account host registration,
cloud directory synchronization, telemetry initialization, local repository
pickers/importers, local harness installs/logins, local machine management, and
daemon ownership/recovery UI are excluded from the thin user flow.

The upstream backend, mobile application, generated contracts, and excluded
desktop features stay in the source tree for easier merges. They are not part
of the thin artifact. Avoid a rewrite of existing transport or session logic.

## Commit milestones

| Milestone | Deliverable | Validation |
| --- | --- | --- |
| 0 | Private repository, remotes, baseline, this plan | Verify private visibility and upstream ancestry; push before implementation |
| 1 | Account-independent host connection layer and tests | Pairing, saved credentials, identity/contract mismatch, reconnect/offline, no Cloud requests |
| 2 | Remote-only Electron entry/preload and build profile | No local process spawning, no daemon dependency, explicit IPC capability boundary |
| 3 | Usable remote-only shell and shared remote views | Empty setup, add/remove/reconnect host, project/session navigation, chat/terminal, remote creation |
| 4 | Thin packaging and build instructions | Build on this Linux host; inspect artifact for excluded runtimes and upstream auto-update wiring |
| 5 | Verification, limitation record, merge checklist | Relevant tests, typecheck, production renderer/main build, and available desktop smoke checks |

Push cohesive commits as work progresses. After each trimming commit, record its
hash in the change ledger in the next documentation update. A commit cannot
contain its own hash; do not amend published commits merely to add references.
Each ledger entry lists paths, behavior, checks, and upstream merge considerations.

## Validation policy

Keep upstream tests and the normal upstream build available. Add meaningful tests
for changed boundaries, particularly account-free host pairing and rejected local
execution, rather than deleting tests to obtain a green result.

Run narrow checks first, then the relevant existing frontend suite and TypeScript
check where the local toolchain supports them. Build the thin main, preload, and
production renderer. Reuse injected fakes/local HTTP servers for transport tests;
do not require AO Cloud or access the user's actual host sessions to run tests.

Use an isolated worktree and scratch `AO_DATA_DIR` for any real Electron review,
following the repository's `ao-desktop-dev` skill. Never use the user's real AO
state to test initialization or cleanup. Record exact gaps if display access,
native libraries, credentials, a remote daemon, or platform runners are missing.
Passing unit tests alone is not proof of a successful live-host desktop workflow.

Full upstream backend, mobile, publishing, and release suites are not required
to develop this desktop variant. The owner explicitly permits proceeding with
documented test gaps if repairing unrelated upstream suites becomes substantial.
Never describe unrun or failing checks as passing, and do not publish or deploy
as validation.

## Initial environment findings

The checkout is clean at the requested `v0.15.3`. GitHub account `nathjw` is
authenticated outside the restricted sandbox. Node/npm are absent from the
default PATH; a checksum-verified Node 24 toolchain and disposable npm cache
will be installed under `/tmp` for local checks. No local daemon or user AO data
is needed for implementation. Private GitHub Actions are disabled before the
first push to prevent inherited release automation from running.
