# Thin desktop validation

Baseline: upstream `v0.15.3`. Tested on Linux x64 with Node 24.22.3, the pinned
frontend lockfile, and Electron 44.7.0. No backend or remote-host changes.

Repeatable smoke-test/validation commit: `faa89b476b`. The isolated worktree was
updated to that exact committed source before the final package/audit/native
smoke run. Its output reported chat send, terminal attach/input, blocked
unrelated localhost access, and no renderer exceptions.

**Correction to that historical run:** Playwright's default Electron launch
added `--no-sandbox` on Linux. Those results cover the UI, Node/IPC restrictions
and network filter, but did not verify Chromium's OS sandbox. Fix `77cfe2665f`
explicitly enables it and adds process-level checks; see the Linux record below.

## Passing checks

- `npm run typecheck`: the existing complete frontend TypeScript check,
  including normal upstream and thin source, passes.
- Thin capability suites: 25 tests across 4 files pass, covering direct pairing,
  token handling, identity rejection, disabled local API calls, trusted-frame
  IPC, sandbox preferences, rejected permissions/downloads, and network/URL
  restrictions.
- Focused existing renderer and host tests: 129 tests across 11 files pass,
  including the thin suites, credential store/registry/IPC, remote workspace
  queries, remote boards, remote SessionView, and remote harness settings.
- Existing transport suites: 162 tests across 3 additional files pass with
  loopback networking enabled (`remote-proxy`, `remote-request`, `remotes-main`).
  Combined with the prior group, **291 tests across 14 files** pass.
- `npm run thin:package`: the production main, sandboxed preload, and renderer
  build and package successfully for Linux x64. Normal upstream prepackage and
  backend builds are not invoked.
- `npm run thin:audit`: the archive has no daemon, tmux, ACP runtime,
  cloudflared, agent-browser or node_modules tree; its main bundle is about
  83 KB. The renderer inventory excludes PostHog/Sentry SDKs, original cloud
  authentication/client hooks, original telemetry, and browser panel/view hook.
- Read the actual packaged Electron fuse wire with `getCurrentFuseWire`:
  RunAsNode, NODE_OPTIONS, CLI inspection, and extra file-protocol privileges are
  disabled; OnlyLoadAppFromAsar is enabled. These are verified artifact values,
  not only configuration intentions.

## Native desktop check

Used the `ao-desktop-dev` isolated-worktree workflow in `/tmp/ao-thin-lab`, with
independently installed dependencies and fresh temporary `AO_DATA_DIR` values.
The real Electron app ran the thin production bundles; the host was a bounded,
authenticated local HTTP/WebSocket protocol fixture, not the user's ASB daemon.
No real AO state or host credentials were read.

Verified visually and through Playwright:

1. Empty desktop opens host setup without sign-in or local daemon startup.
2. Manual pairing exchanges the supplied code for a host-specific device token.
   Renderer host listings contain no saved password/token.
3. The remote project and sessions load; the project board opens.
4. A remote chat renders its transcript and sends a message through the host
   proxy.
5. A TUI session renders actual xterm output from the authenticated WebSocket,
   and typed input reaches that fixture's terminal channel.
6. Renderer Node access and daemon/Cloud/telemetry preload bridges are absent.
7. A fetch to a separate localhost sentinel is blocked before reaching it.
8. The app and fixture servers close after the check; remote sessions are never
   stopped by desktop shutdown.

Screenshots are generated under `/tmp` and are not committed. The repeatable
check is `npm run thin:smoke` in an isolated checkout after packaging.

## Exact gaps and intentional omissions

- The full unfiltered upstream frontend suite was attempted but **does not have
  a passing result**. It includes excluded local browser-profile/history and
  daemon/UI tests. The initial install skipped native SQLite scripts, and the
  restricted test sandbox blocked loopback/network checks. An unbounded run was
  stopped after these failures; relevant suites were then run separately with
  bounded workers and, for transport tests, loopback networking enabled. Do not
  report the complete suite as passing.
- No live ASB host, real coding-provider login, Git clone, task provisioning,
  real agent turn, or remote session deletion was exercised against the user's
  infrastructure. Existing remote UI/transport tests and the native protocol
  fixture provide coverage; live-host acceptance remains a separate check.
- macOS and Windows packages/native UI have not been verified. Electron fuses
  are set in packaging; native smoke uses the ordinary development Electron
  binary so Playwright can inspect it. The packaged archive and fuse settings
  are checked separately.
- CI remains disabled in the private repository to prevent inherited release
  workflows. No publishing/deployment or remote CI pass is claimed.
- Embedded browser/automation, active HTML previews, implicit downloads,
  external image loading, local editors, and normal upstream global settings
  are deliberately unavailable. Thin settings offer hosts, appearance, and
  explicitly remote agents/project configuration.
- The Electron runtime and shared renderer widgets remain substantial. No
  measured RAM/CPU improvement or specific package-size reduction is claimed.
  Unused upstream source is retained for merging and comparison.

## Root script verification

For `0a6a3ef32d`, `install-thin-client.sh` was run end to end on Linux x64 with
Node/npm absent from the normal PATH and `AO_THIN_DATA_DIR` set to a scratch
directory. Official Node 24.22.3 download/checksum verification, dependency
installation, all 25 thin tests, the complete frontend typecheck, Linux packaging
and archive audit passed. It produced a packaged executable; this check did not
launch through the root wrapper or verify the Linux OS sandbox. The subsequent
user-reported setuid-helper failure is corrected by `77cfe2665f`.

Both scripts pass `bash -n` and their help paths work without Node. Isolated
launcher checks verify an arbitrary current directory, a checkout/argument with
spaces, no Node runtime dependency, exact argument and exit-code forwarding,
replacement of an inherited upstream `AO_DATA_DIR`, the dedicated absolute data
override, and a useful error when the package is missing. Installer failure
checks verify lifecycle scripts stay disabled, a failed typecheck prevents
packaging/audit, and a mismatched Node checksum prevents installation/extraction
and cleans its temporary download. macOS execution remains unverified.

## Linux OS sandbox correction

Implementing commit: `77cfe2665f`. On the local Ubuntu host, user namespace
creation is restricted by AppArmor and the bundled helper lacks root/setuid
ownership. Setting `CHROME_DEVEL_SANDBOX` alone was insufficient because Chromium
prefers the adjacent bundled helper. Linking that generated helper to the
existing `/opt/google/chrome/chrome-sandbox` (root, mode `4755`) fixes startup
without administrator access or system configuration changes.

- All **29 thin tests** and the complete frontend typecheck pass. Four new
  regression cases refuse explicit sandbox-disabling switches before UI startup.
- Linux x64 packaging and the artifact audit pass. The main bundle is 83,571
  bytes; the excluded runtime/SDK audit remains green.
- The isolated worktree at the exact implementing commit passes `thin:smoke`
  with `chromiumSandbox: true`. Pairing, project/chat navigation, chat send,
  terminal output/input, the blocked localhost sentinel, and zero renderer
  exceptions are verified with the OS sandbox active. Linux `/proc` confirms
  renderer `NoNewPrivs: 1`, `Seccomp: 2`, and a separate PID namespace. The script
  also asserts the absence of `--no-sandbox` and the sandbox web preference.
- A separate check launches the actual packaged artifact through the root run
  script in that isolated worktree and verifies the same renderer process
  restrictions. It uses scratch `AO_THIN_DATA_DIR`, disposable basic-store
  credentials, no inspector, and closes its exact launched process afterward.
- Both local generated packages use the existing OS-managed helper. No sudo,
  chown, setuid installation, AppArmor edits, or sysctl changes were made.
- Isolated wrapper fixtures cover retaining a configured helper, replacement and
  idempotence, rejecting incorrect owner/mode or a nonexecutable helper, namespace
  fallback, paths/arguments with spaces, cleared sandbox/Node environment
  overrides, data isolation, and exit-code forwarding. All shell scripts pass
  `bash -n`.

The fixture smoke uses `--password-store=basic` only for its fake credentials to
avoid interacting with the desktop keyring. It does not disable sandboxing or
change the real launcher's credential storage. Initial restricted packaging
attempts failed DNS resolution; both builds passed with network access enabled.
This update does not claim a full upstream suite, live ASB, or macOS/Windows pass.

## Original navigation and branding review

Implementing commit: `09d09ef0b7`, reviewed on Linux x64 on 2026-11-22. The
isolated `/tmp/ao-thin-lab` worktree used its own dependencies, the implementing
commit's changed source files, production bundles and fresh fixture data.

- All **34 thin tests across 5 files** pass, including the new navigation tests
  for remote host scoping with duplicate IDs, search, disclosure, rejected-host
  behavior, retained settings actions and exclusion of local workspaces.
- **305 existing tests across 6 files** pass: the complete selected Sidebar,
  Sidebar keyboard, RemoteHostsSection, TitlebarNav, Linux TitlebarNav and
  session-presentation suites. The shared presentation extraction preserves
  these upstream behaviors. Combined relevant total: **339 tests**.
- Frontend typecheck, Linux packaging and both root/lab artifact audits pass.
  The main bundle is 83,706 bytes. The original full sidebar stays outside the
  emitted module inventory, and the packaged app icon matches the original
  asset byte for byte.
- The real sandboxed Electron smoke passes with the original Orchestrator title
  and mascot, correct active project/session rows, search/Escape, sidebar
  collapse/expand, pointer resizing and double-click width reset, retained footer
  navigation, dark mode, pairing, chat send and terminal I/O. The localhost
  sentinel remains blocked and no renderer exceptions occur. The prior Linux
  renderer OS sandbox assertions continue to pass.
- Light and dark screenshots were inspected from the final run's temporary
  evidence directory. All app/fixture processes close after the check. No real
  AO state, credentials or ASB sessions were used. No full upstream suite,
  remote CI, or native macOS/Windows validation is claimed.

Repeat the additional upstream UI checks from `frontend` with:

```bash
npx vitest run --config vite.renderer.config.ts --maxWorkers=4 \
  src/renderer/components/Sidebar.test.tsx \
  src/renderer/components/Sidebar.keyboard.test.tsx \
  src/renderer/components/RemoteHostsSection.test.tsx \
  src/renderer/components/TitlebarNav.test.tsx \
  src/renderer/components/TitlebarNav.linux.test.tsx \
  src/renderer/lib/session-presentation.test.ts
```

## Project settings, defaults and live ASB verification

Implementing commits: `136737dd6f`, `32d8cb35e2` and `04198a573d`, tested on 2026-11-22 with
the same Linux/Node/Electron toolchain. No backend or daemon changes.

- **558 tests across 18 files pass** in one combined run: the thin suites,
  SettingsDialog (unit/popover/integration), ProjectSettingsEditor,
  ProjectSettingsForm (ordinary/remote), project creation flow/sheet, settings
  hook, interface-switch hook, NewTaskDialog and TaskComposer. This includes 41
  thin tests. Typecheck, Linux packaging and artifact auditing also pass.
- An additional **17 tests across 2 files** pass for `spawn-orchestrator` and
  `remote-orchestrator`: **575 relevant tests across 20 files** in total.
- The expanded real Electron fixture smoke verifies the original project modal,
  General/Agents navigation, changing and persisting orchestrator effort and
  approval settings through the remote API, saving per-host new-project defaults,
  updating the host-owned interface preference and opening a new terminal task.
  All previous branding, sidebar, chat send, terminal I/O, localhost-denial and
  Linux OS sandbox checks remain green, with no renderer exceptions.
- After the final defaults-navigation fix, the 41 thin tests, typecheck, Linux
  package/audit and native smoke were repeated successfully. The native check
  now leaves Project defaults immediately after changing effort, verifies the
  pending edit was persisted, and reopens the page. Its final result reports
  `projectSettings`, `projectDefaults`, `terminalDefaults` and `osSandbox` as true,
  with an empty renderer-error list. Parallel package builds need separate
  `TMPDIR` values to avoid Electron packager's shared temporary-directory race.
- The live ASB harness was started/reused through the user's authorized `asb
  harness orchestrator` flow. A private loopback SSH forward and a diagnostic
  device token connected an isolated desktop profile. The real project Agents
  dialog, remote role/model/approval controls, Harnesses and Project defaults
  pages worked without renderer errors. Screenshots were inspected; no existing
  project settings or tasks were changed by this review.
- A disposable empty Git project in the sandbox reproduced an unset model
  default. Starting its orchestrator through the UI caused the thin preflight to
  persist enabled `litellm/deepseek-v4.1-flash`; the live session metadata recorded
  that model instead of disabled GLM. The test orchestrator was stopped and its
  project removed through normal APIs, with no forced worktree removal. The
  temporary diagnostic device was identified by its own token hash and revoked
  through the host's loopback API. Its credentials were removed from the scratch
  desktop profiles and the diagnostic SSH tunnel closed. The ASB harness remains
  running; existing user sessions were not stopped.

Exact remaining host/validation limits:

- The upstream ASB host reports `INTERFACE_HANDOFF_UNSUPPORTED` for
  `opencode-v2`, stating it has not declared compatible TUI and Chat identities.
  Running-session migration remains unavailable. Reviewers already started in
  TUI do not perform this migration. New-session interface selection works; the
  client does not override the daemon's handoff refusal.
- Its DeepSeek v4.1 Flash catalog advertises no effort levels. The real UI has
  no effort choices for that model. The fixture advertises low/high and verifies
  that effort selection persists for supported models; no actual DeepSeek effort
  change is claimed.
- An optional no-tools turn in the disposable live session was refused with
  `409 CHAT_CONTROLLER_NOT_READY`; its conversation controller remained stopped,
  and the real composer stayed disabled. Live model-selection metadata and
  settings were verified, but **no completed live agent reply** is claimed. The
  chat/terminal protocol fixture continues to pass. Bounded service-journal
  inspection was unavailable to the sandbox's ordinary agent user; no sudo or
  host policy change was used to obtain it.
- The desktop's per-host templates are client preferences copied into new
  project configurations, not daemon-wide template settings shared with CLI or
  other desktops. The interface preference uses the upstream host settings API.
- Full unfiltered upstream suites, native macOS/Windows and remote CI retain the
  previously documented gaps. No publishing or release workflow was run.

Repeat the settings/task coverage from `frontend` with:

```bash
npx vitest run --config vite.renderer.config.ts --maxWorkers=4 src/thin-client \
  src/renderer/components/SettingsDialog.test.tsx \
  src/renderer/components/SettingsDialog.popovers.test.tsx \
  src/renderer/components/SettingsDialog.integration.test.tsx \
  src/renderer/components/ProjectSettingsEditor.test.tsx \
  src/renderer/components/ProjectSettingsForm.test.tsx \
  src/renderer/components/ProjectSettingsForm.remote.test.tsx \
  src/renderer/components/CreateProjectAgentSheet.test.tsx \
  src/renderer/components/CreateProjectFlow.test.tsx \
  src/renderer/hooks/useSettings.test.tsx \
  src/renderer/hooks/useSessionInterfaceSwitch.test.tsx \
  src/renderer/components/NewTaskDialog.test.tsx \
  src/renderer/components/TaskComposer.test.tsx \
  src/renderer/lib/spawn-orchestrator.test.ts \
  src/renderer/lib/remote-orchestrator.test.ts
```

## Harness catalogue visibility

Implementing commit: `d4d6391f67`, tested on 2026-11-22 with the same Linux,
Node 24 and Electron toolchain.

- **214 tests across 11 files pass**, including **45 thin tests**. The new tests
  render the original harness manager through the thin wrapper and cover hidden
  uninstalled/unknown/built-in entries, installed harnesses needing login,
  opt-in persistence, quiet Unreal status/order, explicit setup links and active
  installations. The original ordinary/remote/Cloud harness settings and
  `describe-harness` suites also pass.
- Frontend typecheck, Linux package and artifact audit pass. The archive retains
  628 entries and 83,706 bytes of main-process code, without excluded modules.
- The real Electron fixture smoke passes with `harnessVisibility: true` and no
  renderer errors. It checks the default installed-only view, reveals uninstalled
  Aider and embedded Unreal, verifies **Built into host** without an error mark,
  reopens Harnesses to confirm the remembered choice, and hides those rows again.
  Default/full catalogue screenshots were inspected. Existing branding, project
  settings/defaults, chat, terminal and Linux OS sandbox checks also pass.
- This step uses only disposable loopback fixture data and isolated app state;
  it does not modify the ASB daemon or real projects. Previously documented full
  suite, remote CI and native macOS/Windows gaps remain.

Repeat the relevant tests from `frontend`:

```bash
npx vitest run --config vite.renderer.config.ts --maxWorkers=4 src/thin-client \
  src/renderer/components/settings/HarnessSettingsSection.test.tsx \
  src/renderer/components/settings/HarnessSettingsSection.remote.test.tsx \
  src/renderer/components/settings/HarnessSettingsSection.cloud.test.tsx \
  src/renderer/components/settings/harness/describe-harness.test.ts
```

## Repeating relevant suites

From `frontend`, with Node 24 and dependencies installed:

```bash
npm run typecheck
npm run thin:test
npx vitest run --config vite.renderer.config.ts --maxWorkers=4 \
  src/main/remote-registry.test.ts src/main/remotes-store.test.ts \
  src/main/remotes-ipc.test.ts src/renderer/hooks/useWorkspaceQuery.remote.test.tsx \
  src/renderer/components/SessionsBoard.remote.test.tsx \
  src/renderer/components/SessionView.remote.test.tsx \
  src/renderer/components/settings/HarnessSettingsSection.remote.test.tsx
npx vitest run --config vite.renderer.config.ts --maxWorkers=4 \
  src/main/remote-proxy.test.ts src/main/remote-request.test.ts \
  src/main/remotes-main.test.ts
npm run thin:package
npm run thin:audit
npm run thin:smoke
```

The transport and native checks need permission to bind/connect to loopback;
the native check also needs a display and the Electron runtime. Check failures
before attributing an environment restriction to the trimming changes.
