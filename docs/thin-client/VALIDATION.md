# Thin desktop validation

## Private build workflows selectively enabled (2026-11-26)

Owner-requested activation is limited to **Private test builds** and **Private ASB
bundle**. GitHub read-back verifies these two are active, repository Actions is
enabled, and all other 21 registered workflows remain `disabled_manually`.

The documentation branch started at main `7b51914547` and now includes main
`716e879591`. Workflow YAML and the entire frontend match that current main.
Both private workflow
definitions pass actionlint; whitespace checks pass. Product tests are not rerun
for this settings/documentation change. The ready PR triggers the existing
combined native-desktop and complete-daemon checks; hosted outcomes are recorded
on the PR and in the session report without assuming a successful build.

The first PR run (`45797597731`) ended with `startup_failure` and zero jobs while
the repository allowed only local action dependencies. After explicit owner
approval, read-back verifies `allowed_actions: all`; the two private workflows
are still the only active workflows. A follow-up PR push retriggers the build.

## All GitHub Actions paused (2026-11-26)

Owner-requested GitHub settings update and documentation-only main publication.
Read-back verification reports repository Actions `enabled: false` and all 23
registered workflows `disabled_manually`, including both private build workflows.
No active or queued workflow runs were found.

The source branch starts at verified main `2c6caa2dd6`; workflow definitions and
the entire frontend remain byte-identical to that base. The local incident
recovery revert is preserved on its separate branch. Whitespace checks pass;
product tests are not rerun for this settings/documentation change. Remote main
must still match the verified base immediately before the explicitly targeted,
non-force push; final remote state is recorded in the session report.

## Private test-build workflow (2026-11-26)

Implementation `70189aab9c`; Node 24.22.3, Linux x64.

- Both changed workflows pass actionlint 1.7.12. Every new Bash run block passes
  `bash -n`, including the inline Node scripts.
- Complete thin suite: 163 tests across 32 files. Packaging/release workflow
  suites: 43 tests. CI-script suites: 27 tests. Private daemon build/packaging
  suite: nine tests. All pass, as do full frontend typecheck and whitespace
  checks. Restricted-shell subprocess output broke the first migration-script
  run; the complete unchanged suite passes outside that sandbox.
- A real Linux `thin:package` build and `thin:audit` pass: 649 archive entries,
  88,133 main-process bytes, no excluded runtime/SDK modules. The workflow's
  actual staging, tar and checksum commands pass against that package in scratch
  storage. Checks cover source identity, launchers, sandbox helper, app archive,
  executable modes and the archive digest. Scratch archives are removed.
- Native Windows/macOS builds, interactive Electron smoke, a fresh full Docker
  daemon build and hosted workflow execution were not run for this CI-only
  change. The daemon builder/runtime are unchanged; its packaging tests pass.
  GitHub's read-only permissions query confirms repository Actions is disabled.
  No Actions setting, release, installed desktop, daemon service or user data was
  changed. See TEST-BUILDS.md for dispatch/download instructions after publishing.

### PR publication follow-up

`4ffa7a67d9` adds relevant ready-PR triggers and draft skipping. Current private
`main` merged cleanly before publication (`b028cc914f`). The complete thin suite
now passes 169 tests; all 43 packaging/workflow tests, 27 CI-script tests, nine
daemon packaging tests, frontend typecheck, actionlint and Linux packaging/audit
pass again. Seven cases evaluating the actual job guards cover ready/draft PRs,
each manual component combination and an unrelated event. New Bash blocks pass
syntax checks. The package audit retains 649 entries and no excluded runtimes.

The local Docker engine is inaccessible: its socket returns `permission denied`
even outside the restricted shell. Full container, native Windows/macOS and
hosted checks remain unverified. Broader preserved upstream backend/mobile/
frontend suites were not rerun for this private CI change; the private variant's
documented validation scope and existing gaps still apply. Repository Actions is
disabled, independently of the new PR trigger; publication alone cannot start it.

## Remote browser and scoped controls — in progress (2026-11-25)

Stop controls `934b26c148`: full Session Manager, session, Chat, coordination and
HTTP suites passed; 197 affected frontend tests, typecheck, schema drift, focused
race tests and pinned new-code lint passed. Deferred work and joins also honor
an explicitly exited caller. Native combined UI/ASB control evaluation remains.

The remote Browser adapter/service/HTTP/daemon suites pass, including request/spec
parity, Origin/preview-host fencing and disconnect cleanup. Focused race tests,
136 thin frontend tests, typecheck, six bundle tests and pinned new-code lint
pass. The real ASB Chrome 158.0.8127.88 test rendered the fixture's actual colored
pixels, accepted pointer/text input and Backspace, and confirmed shutdown with
the normal sandbox and download prohibition intact. No external model/website
was needed. A Chromium test-harness-only flag caused an early failed experiment;
it was removed, and the final native test passes in 0.55 seconds. Keep the final
native test, not the discarded flag or diagnostic overrides.

ASB `c59373f`: Linux/Windows builds and vet pass. The host's full suite fails the
pre-existing target-package guard because its local apt catalogue omits
`dnsutils`. The **entire** build/vet/test sequence passes on the real Ubuntu 24.04
ASB target, including that unchanged guard. The source/tests ran in isolated
`inspection-eval-20261125/asb-source`, without modifying production sessions.
All 28 unrelated dirty OAuth files in the original ASB checkout were verified
byte-for-byte intact after its fast-forward. ASB config `5d653da` is pushed.

Combined Electron review, complete final packaging/audit and private-daemon
production rollout remain pending for the larger inspection goal. This record
does not claim the running production daemon or current desktop is updated yet.

## Native in-flight Claude cost (2026-11-25)

Implementation `235e869f36`, client follow-up `c68998c514`. Full affected
frontend script/thin suites plus the shared meter: **448 tests in 43 files
passed** on Node 24.22.3. Full frontend
typecheck, patched real adapter syntax, thin packaging and capability audit
passed (649 archive entries, 88,133 bytes of main-process code, no excluded
runtime/SDK modules). The initial restricted run blocked test subprocesses and
loopback fixtures (`EPERM`); the same complete suite passed with those local
capabilities enabled. No unrelated code change was needed.

Regressions cover first-prompt updates, duplicated assistant blocks, one read
in flight, trailing updates, unchanged totals, meaningful zero, unsupported or
malformed usage, timeouts, credential-safe errors, late results after completion
or teardown, immediate final cost before context resolution, and immediate UI
updates despite an older in-flight cost API response. A subsequent fresh API
reading wins over an older chat snapshot, including legitimate lower totals;
quiet running tools get a one-second cost refresh. Proxy-specific helper pricing stays
authoritative. This change has no layout change or new desktop authority.

The authenticated local SDK 0.3.232 / Claude CLI 2.1.332 probe returned
$0.1132506 at 2.194s and $0.1364458 at 3.555s, before its request ended at
11.899s. An isolated ASB
daemon with the rebuilt runtime and real `claude-opus-5-5` returned $0.0676192
at **2.258s while its first durable turn was running**, $0.0744478 at 5.611s,
and $0.0793816 on completion at 18.505s. Conversation usage and the cost API
agreed. The installed external helper lacked this model's price, so this
explicitly exercises native estimation rather than the older known-rate fixture.
Only a separate scratch session ran; production PID 535286 was unchanged.

Private local evidence: `/tmp/ao-live-cost-20261125/` (`sdk-probe.jsonl`,
`asb-eval.jsonl`, full test/typecheck/build logs). Remote retained scratch data:
`/data/.config/harness/orchestrator/live-cost-eval-20261125/eval.json`.
The tests use official authenticated harness flows; no raw credential HTTP probe
or copied credential file was used. Native Windows/macOS execution and provider
pricing accuracy are outside this Linux test; incomplete model output remains
limited by when Claude records its own usage. The optional experimental SDK API
is pinned/guarded and retains the helper/result fallback.

The complete source-`235e869f36` bundle also passed the clean Docker build and
scratch smoke in [private run 45556248537](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45556248537)
(4m15s). Its ACP signature matches the locally evaluated runtime exactly.
Actions was restored to disabled afterward. Production deployment and protected
data verification are recorded in DAEMON.md. The final source-`c68998c514` thin
desktop rebuilt and audited successfully; `app.asar` SHA-256 is
`5b11e3c9c3cfd426b51432285f54afd4196712e6c2b213e224b2881ba6245bd5`.
Close/reopen that desktop to load its display changes; no native Windows/macOS
run is claimed.

---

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

## Private daemon / thinking / local-profile validation — 2026-11-22

This supersedes earlier entries saying that the daemon remained upstream or
DeepSeek effort support was unavailable. Deployed source: `1bebcc6b25`, compiled
with `ao_local`. Desktop code includes the completed-turn thinking fix `65d1f1c613`.

Passing checks:

- Full affected Go suites: session manager, OpenCode 2 TUI/ACP, model catalog,
  generic ACP/persistent host, registries, daemon, HTTP/spec/controllers, CLI,
  Sentry and system installer. Fixtures exercise literal custom/numeric effort,
  model-specific options, refused levels, reconnect catalogs and idle/active
  prompt boundaries. No external network was added to tests.
- Private build-tag boundary tests across six packages and `go vet -tags ao_local`
  for changed packages. The actual bundle build also verifies static-build
  provenance and an executable dependency graph without the Unreal provider.
- Frontend: 487 related tests across 14 files before the final completed-turn
  regression, then all 51 thin tests and frontend typecheck on the final code.
  The added thinking test also passed independently with its other three cases.
- Production Linux x64 root/lab packages and artifact audit: 628 entries, 83,706
  bytes of main-process code, no excluded runtime/SDK modules. The system Chromium
  sandbox helper is restored after packaging; no sandbox-disabling flag is used.
- Real Electron fixture: pairing/navigation, original branding/settings/defaults,
  approvals/effort, optional uninstalled harnesses with Unreal absent, thinking,
  chat send, terminal input/output and rejected unrelated localhost. No renderer
  exceptions. Final evidence: `/tmp/ao-thin-smoke-evidence-n38ADo` (temporary).
- Real ASB: successful low/high/max DeepSeek turns through the local LiteLLM
  route. High effort produced a persisted reasoning activity. Native Electron
  displayed it, retained DeepSeek/high after reconnecting to the restarted daemon
  and completed another send. Evidence:
  `/tmp/ao-private-live-desktop-Hj7p3d/real-deepseek-thinking.png` (temporary).
- Deployed local profile: correct executable/source/profile, original identity,
  three baseline projects and thirteen baseline session IDs retained. Unreal is
  absent; excluded Cloud/browser/computer-use routes return 403 and update
  advisory reports disabled. Service environment contains the four documented
  harness privacy controls; a fresh max-effort session completes successfully.
- Cleanup: two test sessions stopped, test project archived through normal safe
  teardown, its clean original Git fixture removed, and diagnostic device revoked
  with a verified 401. Temporary real-host credentials/Chromium profiles and the
  diagnostic SSH tunnel were removed. User pairings and active sessions remain.
- ASB main `0a424d5`: full Go tests, vet, native CLI build, Linux and Windows
  cross-builds pass; the installed CLI and clean local checkout include the other
  host's concurrent commits. ASB config: all 18 tests pass at `68bef58`.

Exact gaps and environment qualifications:

- The broad AO backend run with umask 022 and a normal `/tmp` test root passes
  the other packages but fails the unrelated shell interactive-history test
  `TestCueCommandCanBeRecalledFromInteractiveHistory`: Bash exceeds its five-second
  deadline and zsh is not installed. Targeted changed suites pass. No test was
  weakened or removed. Earlier failures from umask 0002 or putting test fixtures
  beneath AO's protected data directory were diagnosed as environment issues.
- ASB's distro-package-name test expects its Ubuntu 24.04 Noble guest inventory;
  this desktop is Ubuntu 26.10. The complete suite was run using the **actual
  guest's** `apt-cache pkgnames` output via a temporary host wrapper. The default
  unmodified host inventory fails that distro-specific check. Source/tests and
  pinned artifacts were not changed to conceal it.
- Linux x64 deployment/Electron were exercised. Other desktop OS/architectures,
  Docker workflow runners and remote CI were not run. Private GitHub Actions
  remain disabled to prevent inherited publishing/deployment workflows.
- Healthy real updates were exercised. Failed-health rollback and archive abuse
  have automated tests; real failure/rollback was not injected into the user's
  live host. No database restore or schema-changing rollback was tested.
- Real inference verification used Chat. TUI variant forwarding has adapter and
  session-validation tests; real native TUI inference was not separately run.
- A ten-second daemon socket sample still showed the ASB proxy plus loopback
  connections. Gateway metadata includes project GitHub polling and independent
  vendor harness traffic. The Go profile removes the documented AO paths, while
  ASB egress policy and vendor-specific controls remain necessary for children.

Repeatable daemon commands and private boundary test invocation are in
[DAEMON.md](DAEMON.md) and [DAEMON-SECURITY.md](DAEMON-SECURITY.md). Native smoke
creates fresh temporary evidence on each run; the paths above are local evidence,
not repository assets or credentials to reuse.

## Session workflows and Codex return switching — 2026-11-22

Desktop implementation: `3ac3eba0d7` and `c5bf6c6b8c`; deployed private daemon
fix: `6d2cfb6506`.

- Frontend typecheck passes. The related run passed 428 tests across 21 files
  (thin boundary/preferences/archive/defaults, upstream task composer, settings
  editor, picker, Chat, Terminal controls, toasts and removal). The final added
  Chat/Terminal refusal regression and picker/loading edits were then checked
  with all 38 tests across their three affected files. The standalone launch
  regression asserts the actual remote POST model, literal effort and approvals.
  The final no-enabled-model switch guard passed all 131 tests across the four
  affected switch/picker/Chat/control files, plus frontend typecheck.
- Private daemon state tests pass for existing `0775` roots, unchanged parents,
  symlink/root/relative rejection and upstream no-op behavior. Full daemon and
  service/agent suites and changed-package vet pass. The prior broad-suite
  shell-history environment failure above remains; no unrelated tests changed.
- Final root Linux x64 package and artifact audit pass: 628 archive entries,
  83,706 bytes of main-process code, no excluded runtimes or SDK modules. Its
  configured system Chromium helper link was restored after packaging. A pair
  of concurrent initial packaging attempts collided in Electron's shared temp
  directory; the final package ran sequentially with its own TMPDIR. Restricted
  DNS initially blocked Electron retrieval; the authorized network build passed.
- Native Electron runs from `/tmp/ao-thin-lab` with its own installed dependencies
  and scratch AO data. It verified Session defaults saving, host isolation in
  unit tests, starter suggestions filling without sending, the '+' on an empty
  Sessions list, project archive cancel/confirm and retained shortcut afterwards.
  Chat's tab menu selects a valid model/effort and posts the expected provider
  switch. An intentional fixture 409 produces a persistent prominent notice;
  **Error details** visibly expands with code, request ID and reason details.
  Existing branding, project settings/templates, thinking, chat send, terminal
  I/O, harness exclusions and OS/localhost boundaries continue passing.
- Native evidence: `/tmp/ao-thin-smoke-evidence-daT2JV` (temporary). Screenshots
  were visually inspected, including the fully expanded failure notice. The
  fixture intentionally logs one HTTP 409; it has zero renderer exceptions.
- Live ASB: Codex account API changed from unsafe-store 503 to readable accounts
  after deploying the private data-root fix. A disposable Codex Chat session
  handed off to Terminal, switched to local LiteLLM DeepSeek/OpenCode 2, then
  switched back to Codex with its actual published model/effort. An immediate
  return during OpenCode's handoff correctly refused as `PROVIDER_SWITCH_busy`;
  retry after idle succeeded. This exercises the real daemon/provider path;
  the native switch/refusal UI check above uses disposable fixtures.
- A fresh SQLite/identity baseline was saved before rollout under the guest's
  `private-update-backups/session-workflows-20261122T033516Z`. All four baseline
  projects, 21 baseline session IDs and exact host identity were retained. The
  original state root is now `0700`; original pairings were not changed.
- Cleanup used SSH-authenticated access to the primary loopback API; no
  diagnostic device token was created. The disposable
  project was archived through the normal API and its test session stopped;
  retained history accounts for the additional archived session. During cleanup
  ASB reported its workspace VM stopped. It was started again and the existing
  private bundle resumed with `asb harness ... --no-tunnel`; healthy APIs,
  baseline retention and readable Codex accounts were rechecked. The temporary
  original repository was already absent after the VM restart. The old desktop
  SSH forward no longer answered, so the standard `asb harness orchestrator
  agent-sandbox` command restored that connection on localhost:3011. No user project
  or source repository was removed.
- No additional sibling-repository changes were needed in this goal. Both ASB
  checkouts remain clean. Platform/remote-CI/Docker qualifications in the previous
  validation entry continue to apply; no new cross-platform acceptance is claimed.

Repeat the relevant frontend checks from `frontend`:

```bash
npm run typecheck
npx vitest run src/thin-client \
  src/renderer/components/TaskComposer.test.tsx \
  src/renderer/components/ProjectSettingsEditor.test.tsx \
  src/renderer/components/chat/AgentSwitchPicker.test.tsx \
  src/renderer/components/chat/SessionChatSurface.test.tsx \
  src/renderer/components/TerminalAgentControls.test.tsx \
  src/renderer/components/GlobalToast.test.tsx \
  src/renderer/hooks/useRemoveProject.test.tsx
npm run thin:package
npm run thin:audit
# In an isolated lab with its own dependencies and scratch AO data:
npm run thin:smoke
```


## Conversation/navigation and archive restore — 2026-11-22

Plan `46e1ecea90`; daemon/API `b76780ef5b`; UI `9b38975e98`; inner composer
width correction `1f3bd358bc`. The daemon API is deployed on ASB with `ao_local`.

Passing verification:

- Generated sqlc queries using the repository's pinned v1.31.1 tool and OpenAPI
  spec/types using the documented 7.4.4 TypeScript generator. No migration changed.
  Full HTTP/spec/controller, project-service and SQLite-store suites pass.
  Project tests cover archived workspace repository/config/timestamp preservation,
  idempotence, missing folders, invalid/unknown IDs and atomic active-path conflict
  refusal. HTTP tests cover list/restore/config preservation and 409/404 envelopes.
- `go build ./...`, changed-package `go vet`, private daemon/router profile checks,
  and existing ACP/controller usage projection tests pass. These verify immediate
  usage forwarding and omission before provider measurements. Initial restricted
  HTTP test runs could not bind loopback; the authorized rerun passed unchanged.
- Frontend typecheck and 382 related tests across 18 files pass (thin display,
  archive/prefs/sidebar, shared ChatWorkspace/ContextMeter and upstream archive/
  session restore paths). All 233 tests in the two composer/display files then
  pass for the final inner-width correction. The streaming regression updates
  reasoning mid-turn, leaves that running thought open and groups 20 finished
  activities. Width selection persists; measured usage replaces the pending
  indicator before completion. Host-scoped archive actions and older-daemon
  fallback are covered.
- Final production Linux x64 package and capability audit pass: 628 entries,
  83,706 main-process bytes, no excluded runtimes/SDKs. Chromium's configured
  system sandbox helper is restored. No local desktop execution authority was
  added by archive browsing, width settings or thinking grouping.
- Real Electron runs in `/tmp/ao-thin-lab` with its own installed dependencies
  and fresh scratch AO_DATA_DIR. Final evidence:
  `/tmp/ao-thin-smoke-evidence-27uMws` (temporary). It verifies orchestrator/pinned
  ordering, collapsed completed tasks, full-width actual composer geometry,
  grouped thinking, project archive/restore and selective native-session restore.
  Project restoration leaves every fixture session archived; restoring one agent
  reveals that agent alone. Existing branding/settings, chat send, terminal I/O,
  error details, installed-harness exclusions and OS/localhost boundaries still
  pass. The intentional switch-refusal fixture logs HTTP 409, with zero renderer
  exceptions. Screenshots were visually inspected; the input-box screenshot
  confirms the inner width cap is gone.

Live host evidence and qualifications:

- A fresh consistent backup/API baseline was captured under
  `private-update-backups/conversation-20261122T055318Z`: one currently active
  project, 25 baseline session IDs and host identity. This reflects the user's
  current state; earlier validation baselines describe earlier points in time.
- The updated daemon lists existing archived project registrations. A disposable
  local DeepSeek/OpenCode project was created with an explicit local main branch.
  Initial spawn without that branch correctly refused DEFAULT_BRANCH_UNRESOLVED;
  the fixture configuration was corrected without changing user projects.
- Two bounded tool-free prompts completed. First observation saw thinking and
  measured usage at completion (13.86 s after send acknowledgement). A second
  check acknowledged sending in 0.02 s, made 35 snapshot reads with a maximum
  request duration of 0.02 s, and first saw thinking at completion around 7.15 s.
  Thus this route did not deliver usable reasoning before completion in these
  samples; renderer live-delta behavior is separately verified. The exact
  buffering layer among OpenCode, LiteLLM and inference was not isolated. These
  measurements are not a universal claim about all OpenCode/provider versions.
- The real disposable project was archived, appeared in the archive API and was
  restored. Its session remained archived until the existing session restore
  endpoint returned native success. The session resumed with conversation history
  retained. Exact stored project config remained byte-for-byte unchanged across
  restoration; comparing seed JSON initially differed because existing settings
  normalization adds defaults, not because restoration changed the config.
- The test project was archived again, its agent stopped, and its clean original
  Git fixture removed. Another registration-only restore confirmed a missing
  folder is reported explicitly; the project was archived again afterwards.
  All baseline project/session IDs and exact host identity remain. The owner-only
  verification record stays beside the backup. No diagnostic pairing or extra
  SSH forward was needed; no existing project/source repository was removed.
- The shared archive retains upstream limits: native history/retention can make
  a session unavailable to resume. Project restore preserves existing automation
  configuration, which may run again after registration is active. Full upstream
  CI, Docker runners and other desktop OS/architectures were not rerun; the prior
  documented broad-suite environment gaps remain. Private publishing workflows
  stay disabled.

Reproduce the frontend checks from `frontend`:

```bash
npm run typecheck
npx vitest run --maxWorkers=4 src/thin-client \
  src/renderer/components/chat/ChatWorkspace.test.tsx \
  src/renderer/components/chat/ContextMeter.test.tsx \
  src/renderer/components/chat/ChatComposer.test.tsx \
  src/renderer/components/SessionArchiveModal.test.tsx \
  src/renderer/components/ArchiveModalHost.test.tsx \
  src/renderer/hooks/useRestoreSession.test.tsx
npm run thin:package
npm run thin:audit
# Isolated desktop lab, own dependencies and scratch data:
npm run thin:smoke
```

## Collapsed rail, full-width navigation and readouts — 2026-11-22

Implementation `1a61920b1e`. Frontend-only refinement; no daemon/API changes or
live ASB mutations were needed.

- Frontend typecheck and 673 related tests across 22 files pass. Coverage includes
  the thin preferences/projection/minimap regression, ordinary titlebar history,
  ChatWorkspace/ChatComposer/ContextMeter and workspace query behavior. The new
  minimap test checks the actual overlap boundary and keyboard scrolling; token
  tests cover measured known/unknown windows and role labels preserve worker and
  ordinary upstream names.
- Native Electron smoke in the existing isolated `/tmp/ao-thin-lab`, with its own
  dependencies and fresh scratch profile, passes with zero renderer exceptions.
  Evidence: `/tmp/ao-thin-smoke-evidence-EgeImx` (temporary). Visually inspected
  `collapsed-navigation.png` and `session.png` show the reserved narrow column,
  full-width quick-jump markers and visible 156k of 1M readout.
- Native checks measure a 48px rail and main-pane left edge, verify the three
  controls are stacked inside its bounds, exercise Back/Forward and expand again.
  An unset width is full; selecting Normal then Full through Appearance changes
  the actual composer width, with no width button exposed in Chat. At full width,
  the quick-jump rail stays interactive and both keyboard End and a real turn
  marker change scroll position. A default-1 fixture displays as Orchestrator.
- Existing archive/restore, thinking, chat send, terminal I/O, harness exclusions,
  error details, branding and OS/localhost boundaries also pass in the same smoke.
- Production Linux x64 package and artifact audit pass: 628 entries, 83,706
  main-process bytes and no excluded runtime/SDK modules. The configured system
  Chromium helper link is restored after packaging. No user desktop profile was
  opened or changed. Native macOS/Windows, Docker and remote CI were not rerun;
  the previously recorded platform/CI qualifications remain.

## Thinking chronology and collapsed spacing — 2026-11-22

Implementation `f3f9de9cc9`.

- 618 tests across 34 related files pass: the complete private thin suite,
  ChatWorkspace and its account/provider/history/worker/subagent variants,
  CenterPane/CenterPanelShell, PageTopbar, titlebar navigation and sidebar chrome
  geometry. A mixed completed turn verifies the DOM order of thinking groups,
  an assistant progress message and a command inside **Worked for…**; the final
  answer stays outside. Live updates and ordinary upstream behavior still pass.
- Frontend typecheck passes. The CenterPanelShell tests also check the thin
  Linux/macOS clearance guard; these are unit checks, not native macOS evidence.
- Isolated real Electron smoke passes with scratch data and zero renderer
  exceptions. The intentional provider-switch fixture still returns HTTP 409.
  Temporary evidence: `/tmp/ao-thin-smoke-evidence-0YXOUg`; visually inspected
  `collapsed-chat.png`, `collapsed-terminal.png` and the earlier equivalent
  `thinking.png` in `/tmp/ao-thin-smoke-evidence-6Xmz5F`.
- Geometry assertions measure a 48px rail and main left edge at 56px, verify
  stacked controls and Back/Forward, sample expansion without an initial backward
  jump, and confirm zero extra tab-region padding in both Chat and Terminal.
  The thinking fixture uses two ten-thought groups separated by progress/tool
  activity; neither group appears outside the completed turn's folded work.
- Linux x64 production packaging and capability audit pass: 628 entries and
  83,706 main-process bytes, with no excluded runtime/SDK modules. Packaging
  needed network access for pinned Electron after the sandboxed attempt failed
  DNS resolution. The existing system Chromium helper link was restored.
- No user desktop profile or live ASB session was changed. No backend code,
  generated API, migration or deployment changed. Backend suites, native
  macOS/Windows, Docker and remote CI were not rerun for these renderer fixes;
  the private repository's inherited publishing workflows remain disabled.

The reported reviewer HTTP 400 was investigated separately with read-only ASB
and model-route checks. The exact title prompt exists in installed OpenCode
2.1.4; it differs from AO's task-naming prompt. See DAEMON.md for the route,
protocol evidence, likely cause and remaining gateway-access requirement. No
replacement generation or restart was injected into the active review.

## Restore the remote notification center — 2026-11-22

Implementation `4c6eedbe41`.

- 215 tests across 26 files pass: the complete private thin suite, shared
  NotificationCenter (including remote hosts), NotificationRuntime, PageTopbar,
  CenterPanelShell, local/remote notification hooks and notification transport.
  Three new cases verify that thin unread/all queries stay empty without calling
  the local fetcher, including invalidation, while the full desktop still fetches.
- Frontend typecheck passes. No generated types or backend files changed.
- Real Electron smoke in `/tmp/ao-thin-lab`, with its own dependencies and fresh
  scratch data, passes with zero renderer exceptions. The intentional provider
  switch failure still produces its expected HTTP 409. Temporary evidence:
  `/tmp/ao-thin-smoke-evidence-va0ivz/notifications.png`, visually inspected.
- The native authenticated HTTP/SSE fixture starts empty, then emits needs-input
  and PR-merged notifications. The header badge becomes 2; the drawer shows both
  with the host label and acknowledges their concrete IDs remotely. Opening the
  task navigates to its host/project/session. Reopening in Chat and clearing one
  then all changes the remote inbox without a local-inbox error. Existing Chat,
  Terminal, archive/restore, navigation and capability checks also pass.
- Linux x64 production package and artifact audit pass: 628 entries, 83,706
  main-process bytes, no excluded runtime/SDK modules. Restored the existing
  system Chromium helper link after packaging; no user profile was opened.
- This verifies the in-app inbox, not native OS notifications. No real ASB
  notification was acknowledged/deleted and no daemon deployment was needed.
  Backend suites, native macOS/Windows, Docker and remote CI were not rerun for
  this renderer-only fix. Inherited private publishing workflows remain disabled.

## OpenCode reviewer Chat, approval settings and active ready tasks — 2026-11-22

Inspection allowlist `1651ae43a5`, sidebar correction `a17b421949`, plan
`c0ef78c9a6`, CLI fixture repair `6c30723926`, implementation `081075aca6`.

- The native OpenCode conversation database was opened read-only to inventory
  the selected reviewer's tool calls: 47 shell calls, with concrete
  `permission.rejected` outcomes for gh PR view, branch/remote listing,
  merge-base/rev-parse and ls/grep/head inspection. Only bounded command/error
  metadata was surfaced; credentials and long review payloads were omitted.
- All reviewer adapters, native ACP/OpenCode ACP, review engine, Chat service,
  daemon and CLI suites pass. The complete HTTP suite/spec-drift checks also pass.
  The affected-suite run initially used a private AO temp root; project clone/
  initialization correctly refused that root as AO state, so the full HTTP suite
  was rerun with ordinary temp paths and passed. Backend build and focused vet
  pass. Private `TestLocalProfile*` checks pass in all six relevant packages.
- Focused race checks pass for the changed review/Chat ownership, approval,
  cancellation and restore boundaries. Tests cover fresh Chat selection with
  configured approvals and prompt-root ownership, native launch/restore modes,
  refusal of unexpected restricted approvals, durable Bypass restoration and
  unchanged read-only behavior for other reviewer harnesses.
- 386 frontend tests across 20 files pass, including the complete private suite,
  SessionInspector and ReviewerChatSurface. The interface chooser sends the
  existing host-scoped trigger's `interfaceMode`; ordinary desktop triggers still
  omit it. Frontend typecheck passes.
- A compiled opt-in test executable ran on ASB against the actual installed
  OpenCode, using temporary HOME/XDG directories, a local scripted HTTP model and
  a disposable Git checkout. Both restricted-default and Bypass launches passed:
  `git branch -a` returned the fixture branch, a file write was refused under
  Default and performed under Bypass, no human approval was left pending, and
  detach/resume retained provider identity. Isolated services were stopped.
- A separate opt-in test copied the existing local provider config into a private
  temporary profile and used `litellm/deepseek-v4.1-flash`, effort low, with the
  actual ASB proxy environment. The restricted reviewer read its fixture and
  returned its expected contents. No real PR/review was published; live GitHub
  submission was not exercised. Existing review result/controller tests pass.
- Isolated real Electron smoke passes with zero renderer exceptions (the existing
  intentional switch fixture returns HTTP 409). It displays OpenCode's Reviewer
  Chat tab and routes a follow-up to its reviewer-owned endpoint. Ready-to-merge
  stays visible while only the merged fixture goes into Completed (1). Temporary,
  visually inspected evidence: `/tmp/ao-thin-smoke-evidence-F8iqxr/reviewer-chat.png`.
- Linux x64 thin packaging and artifact audit pass: 628 entries, 83,706 main bytes,
  no excluded runtime/SDK modules. The trusted system Chromium helper link is
  restored. No real desktop profile was opened. The private daemon was built,
  activated and verified as recorded in DAEMON.md, retaining one project,
  27 baseline sessions and the exact host identity.

Full-repository validation was attempted and is **not a blanket pass**:

- The CLI fake lacked the earlier private archive Manager methods; this is fixed
  by `6c30723926`, after which the complete CLI suite passes.
- `TestDelegateEndpointDoesNotDependOnCodexDeviceReconciliation` reports
  `CODEX_ACCOUNT_SETUP_INCOMPLETE` / `account_storage_unsafe`. The unchanged
  baseline in `/tmp/ao-thin-lab` reproduces it. No account safety checks were
  relaxed to make this unrelated fixture pass.
- Session-import tests see a synthetic Git ancestor in the shared sandbox temp
  root. Their complete suite passes with a private temp root outside the checkout.
- Shell history tests time out for Bash, and Zsh is not installed on this host.
  No shell production behavior or test expectations were changed for this task.
- Native macOS/Windows, Docker and remote CI were not run. The private repository's
  inherited publishing workflows remain disabled. No claim of seamless native
  Terminal/Chat handoff or immediate permission changes in a running reviewer.

## Task Board and exited/merged grouping — 2026-11-22

Implementation: `cd9e5079b7`.

- Read-only inspection of ASB's sessions API confirms `default-2`, displayed as
  `refactor: dedupe 5 repeated code areas`, reports `status: exited`,
  `scmStatus: merged`, exited activity, `kanbanColumn: ready`, and no pin. The
  previous sidebar checked only the combined execution/display status. No
  project/session state or real notifications were changed during diagnosis.
- From `frontend/`, `npm exec -- vitest run --maxWorkers=4
  src/renderer/components/SessionTopbarActions.test.tsx src/thin-client` passes
  138 tests across 19 files. The complete `SessionInspector.test.tsx` passes
  another 300 tests; total 438 tests across 20 files. `npm run typecheck` passes
  after removing unsupported test-query options, including one in the prior
  reviewer-interface test. An accidental test invocation from the repository
  root failed npm registry resolution; the documented frontend invocation is
  the successful run.
- Isolated lab production renderer build and native Electron smoke pass. The
  merged fixture uses `exited` plus `scmStatus: merged`, appears only after
  expanding Completed, while Ready remains visible. Board is present beside
  Orchestrator in both Chat and Terminal and navigates to the same remote
  host/project; returning to either task works. The fixture reports zero
  renderer exceptions; its intentional switch refusal still returns HTTP 409.
- Visually inspected temporary evidence:
  `/tmp/ao-thin-smoke-evidence-jj4gvF/task-board-link.png` and `terminal.png`.
  The lab uses scratch data, separate from the real desktop profile.
- Linux x64 `npm run thin:package` and `npm run thin:audit` pass: 628 archive
  entries, 83,706 main-process bytes and no excluded runtime/SDK modules. The
  existing trusted Chromium sandbox-helper link is restored after packaging.
- Backend suites, native macOS/Windows, Docker and remote CI were not rerun for
  these renderer-only changes. No daemon update is required. Earlier broad-suite
  limitations remain recorded above; private publishing workflows stay disabled.

## Creation interface, approvals and main-area dialog width — 2026-11-22

Implementation: `0552a0837f`, approval-label fallback `6e5cb48ca9`.

- From `frontend/`, `npm exec -- vitest run --maxWorkers=4
  src/renderer/components/TaskComposer.test.tsx
  src/renderer/components/NewChatPage.test.tsx
  src/renderer/components/NewTaskDialog.test.tsx src/thin-client` passes 343
  tests across 21 files. After the container refinement, the complete private
  suite and NewTaskDialog pass again. The later approval-label tests bring
  the unique relevant total to 345 tests across 22 files; that private/dialog
  rerun passes 84 tests across 20 files. Frontend typecheck passes on final code.
- New tests exercise project tasks and general sessions with Chat→Terminal and
  Terminal→Chat choices, prompt retention, inherited OpenCode Bypass and explicit
  approval changes through actual host-scoped create requests. A Terminal-only
  harness disables Chat. An unanswered send retries its original interface and
  approval policy despite changed current picks. Missing permission discovery
  keeps the inherited label and cannot introduce unsupported menu choices.
- Read-only ASB inspection finds both `standalone-6` and `default-9` durably
  pinned to `bypass-permissions`. The running standalone OpenCode v2.1.4 process
  has the bypass command flag and its selected `ao-standalone-6` agent has
  `action: *, resource: *, effect: allow`. The project worker also has Bypass
  saved. Only bounded permission metadata/flags were inspected; prompts and
  unrelated environment values were not surfaced. No session was restarted,
  changed or created on real ASB during these checks.
- Native Electron smoke uses the isolated lab and scratch profile with an
  authenticated local fixture. All four launch combinations reach the existing
  correct create/delegate API, carry the requested mode and navigate to the
  matching surface. Choosing an alternative preserves the prompt and leaves the
  saved default unchanged. The dialog and overlay are measured inside the main
  panel at Normal, Wide, Wider and Full width, leaving the sidebar uncovered.
- Automation now waits for width menus to close before Back, and resets its
  terminal-attachment fixture marker before its later terminal-input check.
  These avoid a menu exit swallowing a fast click and an earlier launch falsely
  satisfying the later connection wait. The final smoke reports zero renderer
  exceptions; the existing deliberate agent-switch refusal still returns 409.
- Visually inspected final native evidence:
  `/tmp/ao-thin-smoke-evidence-TXOsXu/terminal-start-full.png` and
  `general-session-starter.png`. These are disposable local screenshots.
- Final Linux x64 production package and capability audit pass: 628 entries,
  83,706 main-process bytes, no excluded runtime/SDK modules. The trusted system
  Chromium-helper link is restored after packaging. No real desktop profile is
  opened and no daemon update is needed.
- The full upstream frontend/backend suites, native macOS/Windows, Docker and
  remote CI were not run for this renderer change. Private publishing workflows
  stay disabled; earlier broad-suite limitations remain recorded above.

## Shared persistent DSH home — 2026-11-22

ASB `123cac5` / `fa42c93`, config `ee1e31b`, AO cache fix `2bbaf0a110`.

- Before the update, live AO had no DSH_HOME. The default `~/.dsh` contained
  ACP/headless state while `/data/.config/harness/dsh` held the configured Web
  profile. Existing default and persistent homes were snapshotted to ASB's
  `/data/.config/harness/dsh-backups/before-global-20261122T131207Z`.
- ASB regression checks cover shared seed/home hashing, exclusive config
  sources, invalid roots, session/credential retention, destination conflict
  precedence, idempotency, missing-link repair and active/foreign-home refusal.
  A real `/tmp` versus `/dev/shm` test covers separate devices. The live migration
  initially refused the cross-device rename, leaving the old home intact;
  `fa42c93` copies the persistent backup before swapping the default directory
  and link on the VM filesystem. The complete affected app suite passes again.
- ASB's full host suite passes with only `TestTemplatePackagesAreRealNames`
  explicitly excluded. Its unchanged code fails on this Ubuntu 26.10 host's
  missing `dnsutils` package name; the compiled guard passes on the actual
  Ubuntu 24.04 guest. Other full affected packages, host/Linux/Windows builds
  and vet pass. All 18 config-repository Python tests pass. No template pins or
  availability tests were changed. Native Windows/Hyper-V execution and VM
  deletion/recreation were not performed; link repair is regression tested.
- Actual DSH 0.2.2-rc.5 composes Web, ACP and headless with the same three local
  model IDs and both telemetry plugins disabled. Isolated ACP advertises local
  choices and accepts the DeepSeek model plus low effort; a no-tools prompt
  returns its fixed marker. The headless runner does the same through a
  temporary final model/effort overlay. No real project/session was created or
  changed by these fixture model requests. Private seed values and raw model
  payloads were not printed. Temporary test homes/logs are removed after checks.
- The normal updated `asb harness dsh agent-sandbox --no-tunnel` applies the
  migration and serves Web successfully. The default-home link resolves to the
  persistent directory; Web, ACP and headless profiles remain, and one complete
  migration backup is present. A later normal harness invocation exercises the
  unchanged-seed gate while Web is running, retaining the link and backup count.
- Complete AO modelcatalog, DSH agent and ACP driver suites pass normally and
  with `ao_local`; focused fingerprint race checks and vet pass. The static
  private daemon bundle builds and deploys. Its real API discovers the local
  DSH models through the default home, with DSH_HOME still unset. Launch-level
  telemetry opt-out is present. Host identity and all 37 baseline sessions are
  verified unchanged. Exact artifact and backup details are in DAEMON.md.
- Frontend suites/package were not rebuilt: this change adds no desktop UI or
  IPC. Full AO backend suites were not rerun; the earlier recorded unrelated
  broad-suite gaps still apply. Private publishing workflows remain disabled.

## DSH pre-launch effort and Terminal model selection — 2026-11-22

Source `22cade9abc`.

- Live DSH 0.2.2-rc.5 advertises the local DeepSeek model's efforts as `low`,
  `medium`, `high`, `xhigh`, `max`. The prior discovery callback retained only
  model choices; the fixed per-model callback retains these literal values.
  Shared ACP regression tests cover different effort vocabularies per model,
  models without effort, and discovery that never sends an inference prompt.
- The 219-test TaskComposer suite passes, including new Chat/Terminal creation
  cases for both project tasks and general sessions. Before starting, they pick
  the opaque DSH model and Extra high effort; the request preserves `xhigh` and
  the chosen route. The disabled GLM catalog default is absent from those menus.
- Complete DSH adapter, modelcatalog, DSH ACP binding, shared ACP transport and
  daemon suites pass normally and with the race detector. Initial restricted
  runs could not open test listeners or start persistent test hosts; complete
  reruns with the required socket/process access pass. Frontend typecheck,
  affected Go vet and an `ao_local` CLI build pass.
- The opt-in Terminal adapter test executes AO's generated headless argv against
  real local DeepSeek with `xhigh`; its no-tool marker succeeds despite the
  shared headless GLM default. A separate opt-in test executes the native AO
  Chat binding, selects DeepSeek plus literal `medium`, and receives its marker.
  Its persistent host is explicitly shut down after the test. Neither test
  edits shared profiles/defaults or creates a real AO project/task/session.
- The first native Chat test omitted a test-binary handler for the daemon's
  hidden `chat-host` command. Self-execution recursively ran tests instead of
  starting the host. Those exact temporary test executables were terminated,
  scratch data removed, and the helper corrected to serve the actual host
  protocol. The corrected test passes. Cleanup excluded production daemon and
  agent executable paths; the daemon remained ready and 42 sessions were present
  before deployment. This was a test setup error, not a runtime workaround.
- No desktop renderer/main/preload changes are required; existing picker and
  retry semantics are retained. Native desktop packaging and the full AO suite
  were not rerun for this daemon-only fix. Earlier unrelated broad-suite and
  native-platform gaps remain; private publishing workflows stay disabled.
- All four affected adapter/catalog/ACP suites pass with `ao_local`. The complete
  daemon suite under that profile has six unchanged failures, reproduced on
  previous commit `20b7c7e864` in an isolated worktree: mobile serve restoration,
  Cloud address publication, three telemetry-sink assumptions and the Unreal
  adapter resolver assertion. These expect intentionally excluded features;
  this fix neither restores those features nor weakens their tests. The first
  baseline build exhausted memory-backed `/tmp` space; its completed rerun used
  AO-owned disk-backed Go scratch space. The normal daemon suite and race run
  pass, so the private-profile suite is not reported as fully passing.
- Bundle build/deployment passes. The ready daemon's executable hash matches
  the new archive, its catalog is fresh with all five local effort values, and
  its identity, exact disabled-model list, 42 session IDs and one project ID
  match the pre-deployment baseline. Backup/artifact provenance is in DAEMON.md.

## DSH Max admission and shared start page — 2026-11-23

Daemon `611d15756a`, desktop `adb78d6579`.

- The live DSH catalog already offers Max for local DeepSeek. New session-manager
  regression tests fail against the old code: explicit Max returns the fixed
  harness-support rejection, and inherited Chat effort clears. After the fix,
  actual Chat and Terminal spawns preserve explicit/inherited Max and the chosen
  model, while unpublished effort fails before creating a session or controller.
  Effort-only requests and explicit provider-default clearing are covered too.
- Complete `session_manager`, `service/session`, and `httpd/controllers` suites
  pass. Focused DSH/neighboring effort tests pass with the race detector, and
  session-manager vet passes. Initial full checks exhausted memory-backed `/tmp`;
  the test build cache moves to AO-owned disk storage. HTTP folder-safety tests
  deliberately reject roots under `~/.ao`, so their full successful rerun uses
  ordinary disk-backed `/var/tmp` fixtures. No safety checks are weakened.
- The built private daemon is tested on ASB in a disposable, loopback-only
  instance with separate `AO_DATA_DIR`, run file and port. The old binary returns
  `UNSUPPORTED_EFFORT` for both HTTP creation modes. The new binary discovers the
  live catalog, starts both through `POST /api/v1/sessions`, and receives the
  no-tool markers from local DeepSeek at Max. Chat's settled settings retain
  `max`; Terminal's patch contains the selected local route plus `max`, and its
  terminal stream contains the standalone response marker. Test sessions are
  terminated and the disposable daemon is shut down, without adding rows to the
  user's real AO data. Detached test hosts are explicitly stopped by their exact
  scratch executable path before that runtime is removed.
- The new bundle deploys successfully. Readiness, actual executable SHA-256,
  all 44 session IDs, one project, host identity and exact DSH defaults match the
  pre-update baseline. No active Chat turns were running before the update.
  DAEMON.md records the bundle, executable and consistent-backup provenance.
- All 83 thin tests (19 files), 266 creation-page/composer/dialog tests (3 files),
  frontend typecheck and the isolated production renderer build pass. Existing
  upstream dialog tests remain, even though thin creation no longer opens it.
- Native Electron evidence: `/tmp/ao-thin-smoke-evidence-oAnpN1`. The default
  Terminal path now displays the same start page as Chat, including the saved
  model, effort and Bypass policy. Project/general entry points cover unchanged
  Terminal launches and switching to Chat; earlier checks cover Chat defaults
  switching to Terminal. Their authenticated fixture payloads preserve the
  intended interface and approvals without changing the saved default. All four
  Appearance widths stay within the main panel with no dialog/overlay. The page
  can accept Enter while discovery loads; the smoke poll allows its existing
  ten-second readiness wait. An initial five-second assertion was too short.
- The same native run passes navigation, sidebar sizing/collapse, notifications,
  review Chat, archive/restore, thinking, terminal input and blocked unrelated
  localhost access, with no unexpected renderer errors. Its deliberate provider
  switch rejection logs an expected HTTP 409. The visible Terminal start-page
  screenshot is inspected. Only scratch desktop data and HTTP/WS fixtures are
  used; no desktop daemon starts.
- The root Linux thin package is rebuilt and its artifact audit passes: 633
  entries, 83,706 bytes of main-process code, no excluded runtime/SDK modules.
  Its generated sandbox helper points to the existing trusted system helper.
  The exact packaged main/preload/renderer assets are staged into the isolated
  lab for the final successful native check, covering production-relative asset
  URLs as well as the source build. The user's current desktop process is left
  running; quit and reopen it to load the new start page. The daemon-side Max
  fix is already live.
- Full AO/CI and native macOS/Windows suites are not rerun. Previously documented
  private-profile daemon wiring assumptions and unrelated broad-suite gaps still
  apply. Private publishing workflows remain disabled.

## OpenCode 2 / DSH native forks and interface switching — 2026-11-23

Implementation `34297dc355`, idle native TUI proof `9fed173d98`, deployed source
`ba887a9fb0`. Provider contracts and maintenance limits are in FORK-HANDOFF.md.

- Complete normal Go suites pass for the OpenCode 2/DSH agent adapters,
  activity dispatch, shared ACP, native ACP and both provider ACP bindings,
  CLI, session manager, Chat/session services, lifecycle and all HTTP packages
  (including controllers and spec drift). The affected provider/ACP/CLI suites
  pass again after the final lint follow-up. Focused race checks cover native
  copying, UI-state ownership, admission hooks, DSH bridge and fork planning.
  Go vet passes for changed implementation packages. Pinned golangci-lint
  `v2.14.0` reports zero issues across those packages; `git diff --check` passes.
- Folder-safety HTTP fixtures must live outside AO-owned data. The full passing
  HTTP run sets **both** `TMPDIR` and `GOTMPDIR` to
  `/var/tmp/ao-max-validation`; leaving Go's temporary test executable beneath
  `~/.ao` correctly trips two safety tests. No validation guard was weakened.
- Focused `ao_local` provider/fork/handoff HTTP checks pass. The full private
  controller suite still expects excluded browser/mobile/tunnel capabilities.
  Four representative failures reproduce on pre-implementation `738c15554f`
  in an isolated worktree. Normal full HTTP suites pass. The previously recorded
  six private daemon wiring assumptions also remain; neither excluded features
  nor their upstream tests were removed to make a green private suite.
- Installed ASB providers are OpenCode `2.1.4`, DSH `0.2.2-rc.5`, Node `24.22.3`.
  Disposable Git repositories, worktrees, AO/native stores and synthetic markers
  exercise the local LiteLLM DeepSeek route. No user conversation is a source.
  Native tests reproduce OpenCode's cross-cwd ACP rejection, verify relocated
  native copies, and prove the parent history/cwd remains unchanged.
- Both providers pass full daemon API Chat-origin and Terminal-origin forks,
  independent child identity, destination worktree binding and context recall.
  OpenCode's immediate idle child can switch to Chat without a fabricated
  Terminal prompt. DSH's opt-in installed-SDK test passes idempotent retry,
  invalid cut/cwd refusal and exact source preservation.
- Both pass strict Chat → Terminal → Chat: a real prompt sent through AO's
  terminal mux is replayed into Chat; later responses recall both synthetic
  source and Terminal markers. Both then pass repeated idle round trips without
  extra prompts. Daemon restarts retain native identity and context. Final child
  prompts invoke an actual shell `pwd` tool and return each child's own worktree.
  These checks caught admission-event, duplicate completion, native UI identity
  and ACP replay-ID scope problems that direct provider tests did not expose.
- Early native TUI probes isolated conversation data but missed OpenCode's
  separate global UI-state directory, adding temporary recent-tab/prompt entries.
  Later probes isolate state/cache, and the managed production launcher now
  isolates UI state per launch. Existing user conversations were never forked
  or used as test input. Experiment-owned detached hosts/providers are stopped
  by their exact private scratch environment, excluding production processes.
- The committed static `ao_local` bundle builds and deploys successfully. Its
  running executable hash matches the archive. Readiness, all 52 baseline
  session IDs, eight project IDs, host identity and exact harness defaults pass
  post-update verification. A consistent SQLite backup and private verification
  record are retained; DAEMON.md records their paths and artifact hashes.
- No frontend/API/schema/ASB configuration change is required. Desktop tests,
  packaging and native Electron checks were not rerun for this daemon-only work.
  Full repository/CI and native macOS/Windows execution are not claimed; private
  publishing workflows remain disabled. Windows retains the native-hook identity
  path; the new POSIX idle TUI acknowledgement is verified on Linux ASB.

## Unsupported default context sections — 2026-11-23

Source `9030c1370d`:

- A new private-profile regression initially reproduces the unwanted sections.
  After the fix, all twelve role/interface/legacy-browser cases pass with the
  race detector. They check section bodies as well as headings and retain the
  human prompt, CLI pointer, confidentiality guard and project rules.
- `go test ./internal/session_manager -count=1` passes the full normal suite
  (97.5 seconds), retaining upstream Browser/render/artifact expectations.
  Private `go vet` and golangci-lint `v2.14.0` for the package pass (zero issues);
  `git diff --check` passes. No frontend or API shape changes require generation.
- The static private bundle builds/deploys and its actual running executable
  matches the archive. All baseline IDs/settings/identity and readiness pass;
  DAEMON.md records the hashes and consistent backup. Existing conversations
  are not rewritten or restarted for testing. The full private session-manager
  suite includes upstream tests expecting these deliberately omitted sections;
  it is not claimed passing. Full repository/platform/CI suites are not rerun
  for this prompt-only change.

## Claude Code Chat session cost — 2026-11-23

Main implementation `2e0cfd3ec6`; final daemon `5d779f341f`, desktop `01275ed944`.
See SESSION-COST.md for semantics and the complete merge-seam ledger.

- Full normal suites pass for the Claude agent adapter, Claude ACP binding,
  Session Manager, session service and every HTTP package, including spec drift
  and route parity. Session Manager completes in 102 seconds. New focused cost
  suites also pass under `ao_local` with the race detector. After the final
  funding-annotation/exception regression, the private provider race suite and
  vet pass again. API YAML and TS types are regenerated together; the TS output
  is verified using the documented `openapi-typescript@7.4.4`.
- The real user-supplied pricing module is tested through AO's bridge with a
  loopback `/model/info` fixture. A root transcript's streaming snapshots count
  once, a native subagent is included, and incremental rereads keep the correct
  USD total. The same static test executable passes on ASB against its actually
  installed `~/.claude/status_line_pricing.py`, with only synthetic transcripts,
  fixture credentials and prices. No paid model request or real conversation is
  created. The sandbox currently has no AO Claude sessions, so a real paid-model
  turn's billed amount is not claimed as independently validated.
- Unit checks cover native/deferred fallback, missing/unknown rates and models,
  subscription separation/explicit API-route precedence, web-overhead warnings,
  invalid amounts, unknown versus zero, cancellation, bounded helper output and
  exception redaction. The status-line shell command is never executed. Manager
  checks cover all three Chat roles, native identity, project environment and
  unsupported/missing sessions. The controller retains the standard error envelope.
- All 497 tests across 23 affected Chat/thin files pass, including 15 cost-meter
  tests and the 83 thin tests. Typecheck passes after the final renderer update.
  The tests cover the owning remote host, three session IDs/contexts, estimates,
  partial coverage, separate subscription value, provider fallback on older
  daemons, immediate post-turn refresh, persistence lag, failure without invented
  money, and zero pricing IO for unsupported/Cloud/unscoped/local thin views.
- The pinned linter reports no new findings against pre-feature `c9cb734c08`.
  Its complete touched-package run retains one pre-existing import-format
  failure in `httpd/controllers/projects_archive.go:3`; that unrelated file is
  unchanged. The affected private vet check passes. Full repository/remote CI
  and native Windows/macOS execution are not claimed; private publish workflows
  remain disabled.
- The real Electron thin client passes the full native smoke with the final
  packaged main/preload/renderer assets extracted into its isolated worktree.
  Evidence: `/tmp/ao-thin-smoke-evidence-MskZDW`, including the visually inspected
  `claude-session-cost.png`. The badge and tooltip show partial cost separately
  from plan value and request only the authenticated fixture host. Navigation,
  creation/defaults, notifications, review Chat, thinking, archive/restore,
  Terminal input and blocked unrelated localhost access also pass. There are no
  unexpected renderer errors; the deliberately rejected provider switch logs
  its expected HTTP 409. A prior run is in `ao-thin-smoke-evidence-LGTNyQ`.
- The root installer passes its thin tests, typecheck, packaging and artifact
  audit; final renderer follow-ups are repackaged and rechecked. The audit finds
  633 entries, 83,706 bytes of main code and no excluded runtime/SDK modules.
  Electron sandboxing uses the existing trusted system helper. The invoking
  app's user data is never used as test data. Restart the desktop to load the
  rebuilt package; the ASB daemon cost API is deployed.

### Validation memory incident and recovery

At 13:25:45 Brisbane time, the host kernel OOM-killed QEMU while full frontend
tests and packaging ran together. The host has 30 GiB RAM, `/tmp` is memory
backed, and ASB reserves 20 GiB. This validation concurrency was a mistake. No
further heavy checks run concurrently; the finished isolated lab and its 2 GiB
dependency tree are removed, and screenshots retained. Future large labs should
use disk-backed storage with independent dependencies and serialized builds/tests.
Limit frontend test workers while the large sandbox VM is running.

The gateway survived; the sandbox was restarted. A crash-truncated zero-byte
`~/.ao/running.json` prevented daemon startup. With the service stopped and no
daemon process/listener, the invalid handshake was preserved with fsync in the
consistent backup, then only that stale file was removed. The normal bundle
workflow completed activation and recreated the handshake. The original
loopback SSH forward on port 3012 is restored and its identity probe succeeds.

Final verification checks the actual `/proc/<service MainPID>/exe` hash, ready
endpoint, exact host identity/defaults and all 56 baseline sessions/eight projects.
SQLite quick-check passes. No pre-update message, turn or activity IDs are missing
(361 messages, 80 turns, 1,350 activities). No manual session rewrite or database
repair occurs. Native Terminal processes running before the VM crash may need
Resume. DAEMON.md records final archive/executable hashes and backup provenance.

## Independent task agents (2026-11-23)

Backend source: `4842b67b2a`; final desktop application source: `c67be42633`.
`5d401b7f53` records the accepted design before implementation. The feature and
its exact merge seams are documented in TASK-AGENTS.md.

- Full affected Go suites pass: Session Manager, SQLite/migrations/store, session
  and Chat services, HTTP/spec/controllers, daemon, CLI, SCM observer, session
  input guard and CLI telemetry classification. Focused `ao_local` race checks
  pass in manager, store, Chat, session service and daemon.
- Pinned new-code Go lint reports zero issues. The touched-package full lint
  baseline still contains six unrelated findings in `local_state_unix.go`,
  `projects_archive.go` and `store/project_archive.go`; no full lint pass is claimed.
- Complete frontend typecheck passes. The thin suite passes 89 tests, six affected
  renderer suites pass 737 tests, and the task-agent/ChatWorkspace pair passes
  297 tests (six task-agent tests overlap the thin suite).
- API spec drift tests pass and generated frontend types match the documented
  `openapi-typescript@7.4.4` generator. sqlc artifacts are regenerated.
- The isolated desktop checkout is `/var/tmp/ao-task-agents-lab`, with independent
  locked dependencies, its own Electron binary and disposable temporary app data.
  No user's local AO state or credentials are used by native fixture tests.
- The complete final native smoke passes using the `c67be42633` application:
  clickable named tabs, Chat/Terminal creation including empty instructions,
  lock/unlock without resume, archive/restore without resume, retained Terminal
  output and deep links back into the parent task. Existing main/reviewer Chat,
  notifications, appearance, thinking and Terminal checks also pass. Chromium's
  OS sandbox and blocked unrelated-localhost probe pass; renderer exceptions: 0.
  Screenshots are under `/tmp/ao-thin-smoke-evidence-XUtfxK` (not committed).
- Both final packages pass the thin artifact audit: 628 archive entries, 83,706
  bytes of main-process code, no excluded runtime or SDK modules. The root package
  used by `run-thin-client.sh` and native-tested lab have identical `app.asar`
  SHA-256: `125f6582c477c47245bc1321aaa2c0f32b89aefa5196f70ecd794d5fac09a8b9`.
- A separate real daemon on ASB loopback port 3003 used disposable data under
  `/home/agent/.ao/task-agents-validation`, with its own tmux socket. OpenCode Chat
  received a response from the local DeepSeek model. DSH Terminal started with
  an explicitly selected local model. Both extras shared the parent's exact
  checkout and branch, and remained absent from the root session list.
- Live Lock/Unlock/Archive/Restore, explicit rename, locked send and scoped-shell
  refusal, and parent archive pass. Both history formats survive a full isolated
  daemon restart without automatically starting the extras. The isolated daemon
  is shut down afterwards; evidence stays in its disposable directory.

All live inference used the existing local DeepSeek route, with low effort; no
paid Claude/API session was invoked. No macOS/Windows, complete unfiltered upstream
frontend suite or remote CI pass is claimed. CI/publishing remains disabled.

## Task-agent refinements, native paste and suggestion ablation (2026-11-23)

Application source: `aaea371fc2`; final repeatable native smoke: `ef5f3d01ad`.
Final daemon source: `44a3902f20`. See CHANGES.md for the implementing commits
and TASK-AGENTS.md for the shared-checkout fork and lifecycle contracts.

- Full affected Go suites pass: session service, sessionfork, Session Manager,
  Chat, daemon and skillassets. Focused `ao_local` race checks cover the same
  changed lifecycle/service boundaries. Final affected-package vet passes.
  Pinned golangci-lint v2.14.0 reports zero new issues against `fe35c8ff0c`.
  The six pre-existing full-lint findings remain documented above.
- Complete frontend typecheck passes. The thin suite passes 91 tests in 20
  files. Five focused renderer/thin suites pass 272 tests; four broader
  ChatWorkspace/SessionView/TaskComposer suites pass 864. These groups overlap;
  they are not an additive total or a full unfiltered upstream frontend pass.
- The actual `NewChatPage` start screen, target/name and empty-start behavior,
  tab menu operations, interface handoff, sibling fork and read-only composer
  behavior have focused coverage. Shared main task/session surfaces retain their
  existing behavior. Paste tests cover Linux Ctrl+Shift+V and Windows Ctrl+V,
  with exactly one native paste event and no raw clipboard-read bridge.
- The full real sandboxed Electron smoke passes in the independent-dependency
  `/var/tmp/ao-task-agents-lab` against authenticated HTTP/WebSocket fixtures and
  scratch app data. Native keyboard and context-menu paste both reach the remote
  terminal exactly once. Fullscreen enters/exits successfully. The previous
  host, navigation, reviewer, defaults, notifications, thinking, width, archive,
  Chat and Terminal flows pass, with no unexpected renderer exceptions and no
  suggestion POSTs. The deliberate provider-switch refusal remains expected 409.
- Final native evidence: `/tmp/ao-thin-smoke-evidence-rfdbqO`. The agent start,
  locked history and Terminal fullscreen screenshots were inspected. Focused
  native checks are also in `ao-thin-smoke-evidence-d8CHg8` and
  `ao-thin-smoke-evidence-95JvjW`. These temporary screenshots are not committed.
  The smoke snapshots and restores the complete clipboard via Electron 44's
  async ClipboardItem API, without logging its contents.
- Root and lab package audits pass: 627 archive entries, 84,029 main-code bytes,
  no excluded runtime/SDK modules. Their `app.asar` SHA-256 is identical:
  `a40c814269253243853c7697a71b6fe8ceab3ec9f4974b64b53a6480a76eeb2b`.
  Restart the desktop through `run-thin-client.sh` to load the root package.
- A separate ASB daemon on port 3003 and disposable data exercises OpenCode
  2.1.4 and DSH 0.2.2-rc.5 against local DeepSeek, low effort. CLI create/list,
  Chat transcript reads and send pass. Both providers' native sibling forks
  expose the copied transcript and recall an earlier marker; source, parent and
  fork share the exact checkout/branch. Strict Chat → Terminal → Chat round
  trips, locked input/fork refusal, stopped Unlock and parent Archive pass.
  Tests wait for native Terminal session acknowledgement before the next switch.
- The first live sibling fork exposed a missed session-service boundary that
  stripped its native callback, creating a fresh conversation despite correct
  manager behavior. `44a3902f20` fixes that boundary with a service regression.
  The final live test verifies both visible history and native model recall,
  rather than treating successful process startup as proof of a valid fork.
- The direct private suggestion endpoint returns an empty prompt; the service
  test proves it needs neither a store nor a background provider runner. All
  experimental agents and their parent are archived, and the isolated daemon is
  shut down. Detailed guest evidence remains under
  `/home/agent/.ao/task-agents-validation/refinement-check.json`.

### Real unowned PR claim experiment

At the user's request, private `nathjw/agent-orchestrator` draft PR #1 contained
only a four-line fixture note. A new task in a disposable clone/project on ASB
had no existing PR ownership row. The previously deployed daemon `4842b67b2a`
claimed it with HTTP 200 and `takenOverFrom: []`; `ao session claim-pr` also
returned exit 0. The claim records ownership; as upstream documents, it does
not check out the PR branch automatically (`branchChanged:false`).

An initial isolated daemon launched from SSH lacked the normal harness's GitHub
credentials and returned SCM_UNAVAILABLE. Repeating with the service's existing
environment, with credentials kept inside the VM and never printed, succeeded.
That first response was a test-setup error, not a reproduced product defect.
The user's failure on another machine remains unconfirmed. Its exact error and
request ID plus project/repository/auth context are still needed to identify
that cause; this work does not claim to fix an unreproduced PR claim bug.

The temporary PR is closed, the remote and local fixture branch
`test/ao-pr-claim-20261123-1130` are deleted, and its creation worktree is removed.
The closed PR retains the experiment result. No fixture commit entered main.

A follow-up on daemon `44a3902f20` covers the distinct complete new-task path:
`ao spawn --project pr-claim-validation --agent opencode-v2 --mode chat
--claim-pr <URL> --no-takeover`. Fresh private draft PR #2 has no ownership row
beforehand. The CLI returns exit 0 with no stderr, creates exactly one task,
waits for its start and claims the PR for that new task. The persisted owner
matches. This uses the local model configuration with no initial prompt or model
inference. The task is archived afterwards; PR #2 is closed, temporary branch
`test/ao-pr-spawn-20261123` is deleted and the isolated daemon is stopped. Guest
evidence is `task-agents-validation/pr-spawn-claim-check.json` beneath AO state.

Source audit finds both CLI paths call the same session claim API and no
separate thin-renderer claim mutation. These results leave the reported failure
on the other machine unresolved, rather than proving a product fix. The active
task list keeps that requirement open pending its exact error and context.

This change has no native macOS/Windows run, paid Claude inference, complete
unfiltered upstream frontend pass or remote CI run. Existing private CI remains
disabled; publishing/release workflows were not used for validation.

## Deterministic completion messages (2026-11-24)

Implementation: core `a26135ad58`, integration `ad1a6962c3`, native failure/input
fixes `f928db6977`. Plan/contract: DETERMINISTIC-MESSAGING.md. All commands use
Go 1.27.4 / GOMAXPROCS=2 and Node 24.22.3 where Node fixtures are involved.

- Complete ordinary suites pass for SQLite migrations/store, coordination,
  session service/manager, lifecycle, daemon, all HTTP packages, OpenCode 2,
  DSH, CLI, skill assets and command classification. SQLite/store took about
  150/100 seconds; the session-manager suite about 122 seconds. Its full suite
  was rerun after the final input guard (118 seconds); final coordinator and
  lifecycle suites pass after failure-path corrections.
- Focused private `ao_local` CLI/controller/coordinator/native-spool checks pass,
  including missing/invalid policy, safe handles, sender attribution, opt-out,
  unknown JSON fields, API error envelopes, native launch races and retry state.
  Running the complete unfiltered private CLI/controller suites also encounters
  the deliberately excluded upstream browser/start/telemetry/tunnel tests. Those
  are retained; this is not claimed as a full private-profile pass.
- Race checks pass for coordination, native spool, lifecycle recovery and work
  storage; final native failure/history/input guards also pass targeted race
  checks. Pinned golangci-lint v2.14.0 new-code checks pass. Generated SQL/API
  artifacts are committed; HTTP contract drift/parity tests and the complete
  frontend typecheck pass. The preserved concurrent GitHub adapter change passes
  its complete suite.

Real tests run on a separate loopback daemon at port 3003, scratch data beneath
`~/.ao/task-agents-validation` in ASB, with OpenCode 2.1.4 and DSH 0.2.2-rc.5.
They use only local LiteLLM/DeepSeek with low effort, bypass in disposable
workspaces and explicit no-tools/no-child-ping prompts. The live daemon is not
used as their controller. Verified behavior:

1. Omitted notification choice exits 2 before new work. OpenCode Chat, DSH Chat,
   DSH Terminal and fresh OpenCode Terminal turns each finish and queue one
   caller Chat callback. Exact create retries retain the same target and logical
   callback. The initial OpenCode early-input failure was reproduced and fixed
   by binding native launch-prompt delivery before Runtime.Create.
2. DSH and OpenCode native callers each receive a callback acknowledged by their
   own native prompt hook. Tracked steering to an idle Chat follows its created
   turn. A rejected model/launch produces a factual failure callback without an
   agent remembering to send a completion message.
3. An admitted DSH native turn runs while the isolated daemon is stopped. Its
   exact Stop receipt remains on disk while the durable request is still
   running. Restart drains it into completed plus exactly one caller Chat
   callback; the receipt is removed only after acknowledgement. Evidence request:
   `restart-da9c5f0771924e3e8e1605c1cd0df927`.

Private guest evidence: `coordination-live-results-2.json`,
`coordination-restart-result.json` and retained work rows. Failed startup
experiments remain honest failed/uncertain rows, rather than being relabelled as
successful. Unit tests additionally cover locked/archived parents and callers,
explicit stops, queued callback recovery, fast native completion, stale/foreign
native boundaries, original event ordering, batched Chat turns and uncertain
steering/native writes.

No new UI presentation is added, so no desktop repack is required for this
feature; generated client types are checked. This work does not claim native
macOS/Windows daemon runs, paid Claude inference, a complete unrelated frontend
suite or remote CI. Private CI remains disabled and no publish/release workflow
is used.

Rollout is complete: production runs `f928db6977`; the exact bundled executable,
new migrations, ready endpoint, SQLite quick-check, all baseline IDs, settings,
host identity and desktop SSH forward pass verification. See DAEMON.md for the
separate bundle/executable hashes and consistent backup path. Only a deliberately
invalid request was used on production for the new route; model/workflow tests
used the isolated daemon. Ten owned test sessions are archived and that daemon
is stopped. No production test sessions were created.

## General agent presets (2026-11-24)

Implementing commits: `8c47c9b9b4`, `68940ca3d3`, `35081484cf`; plan
`59bb5715bf`. [GENERAL-AGENTS.md](GENERAL-AGENTS.md) contains the behavioral
contract, exact merge seams and native evidence paths.

- Complete ordinary affected Go suites pass: `domain`, `service/settings`,
  `service/project`, `cli`, `httpd/...`, `storage/sqlite`,
  `storage/sqlite/store`, `daemon`, `session_manager`, `skillassets`,
  `telemetrymeta`. Log: `/tmp/ao-presets-full-go.log`. The final full CLI rerun
  passes (`/tmp/ao-presets-final-cli.log`).
- Focused `ao_local` settings/CLI/storage tests and required notify-policy tests
  pass (`/tmp/ao-presets-private.log`, `...private-notify.log`). Focused races
  pass with the CI SQLite race exclusion (`...race.log`). Pinned golangci-lint
  2.14.0 new-code checks pass (`...lint-final.log`).
- Full frontend typecheck passes. The broader selected thin/settings/Cloud/UI
  run passes 990 tests in 77 files (`/tmp/ao-presets-ui-full.log`). Final accessible
  label changes pass 15 affected tests (`...ui-labels.log`). Earlier focused
  runs overlap those counts and are not additive coverage.
- Native isolated Electron smoke passes with the OS sandbox, disposable data and
  authenticated fixture credentials, including actual General preset controls
  and project override/reset. Log `/tmp/ao-presets-native-final.log`; screenshots
  `/var/tmp/ao-max-validation/ao-thin-smoke-evidence-L5bkeC`. The initial run found
  an incorrect test selector for the worker approval label; final controls have
  distinct General-agent labels and the full rerun passes. No unexpected
  renderer error remains; an intentional fixture 409 tests error handling.
- Root and isolated-lab package/audit pass, with app.asar SHA-256
  `6022a0f3e397539889aae8e1b85f7f666712986ae3d014322fe29b0d431c1634`.
  Independent installed lab dependencies were retained; dependency lockfiles
  are unchanged. The user's live desktop data/process was not used for UI tests.
- Real isolated ASB/local DeepSeek flows pass: global/inherited/project lookup,
  OpenCode Chat Max and DSH Terminal High preset launch settings, one callback,
  exact-retry identity, Low/Auto project override, empty override refusal and
  inheritance restoration (`/tmp/ao-presets-live.log`). The first inspection
  script incorrectly expected a metadata column; the rerun uses actual typed
  model/effort/permission columns and passes. Claude was inspected without paid
  inference. Scratch settings restored, fixtures stopped/archived with history,
  isolated daemon stopped. Production settings/session tests were not created.
- The final ASB daemon deployment is verified against the bundled executable:
  integrity, baseline records, exact tuning/config/settings/identity and desktop
  SSH forward all pass. Backup and hashes are in DAEMON.md. Live CLI global
  lookup returns the initial empty list without starting an agent.

Gaps: complete unrelated frontend/repository suites, native macOS/Windows builds,
paid Claude inference and remote CI were not run. Private Actions stay disabled;
no publishing/release workflow was executed. The user must restart their current
thin desktop to load its rebuilt package.

### General settings UI cleanup

`fc4f477ff1` (presentation/copy), `a95067bc21` (native test focus/evidence).
106 focused tests in 23 files pass (`/tmp/ao-presets-polish-tests.log`), followed
by nine overlapping label checks (`...polish-final-copy-tests.log`). Final full
frontend typecheck passes (`...polish-typecheck-final.log`).

The complete native smoke passes (`/tmp/ao-presets-polish-native-final.log`),
including actual global/project settings edits and normal Terminal keyboard and
menu paste. The initial attempt failed its later paste count; the rerun explicitly
focuses the fixture window, matching the existing paste capability's precondition.
The app paste guard is unchanged. Native evidence:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-pbweut`.
A separate 900px window check passes (`...polish-narrow.log`): card bounds stay
inside the main area, no horizontal overflow, height 157px. Readable inherited
labels and compact cards are captured under
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-ZwGtlP`.

Root/lab builds and artifact audits pass with the same app.asar SHA-256
`443771d15d6cc029aceba1517f40364ad0dbfe67ba0673a6d06696dc46ebd386`.
Only disposable fixtures were used; no live host settings or sessions changed.
The running desktop needs restart. No backend/provider change or daemon update
was needed. Native macOS/Windows, unrelated repository-wide suites and remote CI
were not rerun for this UI-only pass.

## TLDR reports and remote artifacts, 2026-11-24

Implementation: `404c2c7639` and `6d9ccc6ae4`; native fixtures through
`c365f38384`. Full affected ordinary Go suites pass (CLI, report service, skill
assets, telemetry metadata, session manager, reviewer), alongside focused
`ao_local` report/prompt/reviewer tests and private race checks. Frontend
typecheck and 534 affected UI/transport/security tests pass. Pinned new-code
golangci-lint v2.14.0 has zero issues.

The complete isolated native smoke passes, with OS sandboxing and zero
unexpected renderer errors. It opens an artifact from a Chat link, resolves a
relative image through the authenticated proxy, copies, edits/saves, previews
history, restores and deletes with confirmation. Existing notification, settings,
agent/tab, provider-switch error, terminal paste/fullscreen and local-request
blocking checks still pass. Evidence:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-4uhG7j`.
The deliberate provider-switch 409 remains expected. Root and lab packages have
identical app archives and pass the thin capability audit.

Real local-model ASB lead/two-agent reporting measured 24.115 ms from report
creation to durable acknowledgement, with one report, visible CLI receipt and
readable artifact. The idle-backed-up production deployment preserves settings,
identity, history IDs and the original user artifact. Exact source/bundle hashes,
backup, commands, merge seams and limits (including incompatible full upstream
`ao_local` suites and Linux-only native coverage) are recorded in
[REPORTS-AND-ARTIFACTS.md](REPORTS-AND-ARTIFACTS.md). Close and reopen the desktop
to use the rebuilt checkout package.

## Artifact discovery and Chat controls, 2026-11-24

Final affected frontend selection: 350 tests in 31 files and full frontend
typecheck pass (`/tmp/ao-artifacts-chat-ui-final.log`,
`/tmp/ao-artifacts-chat-typecheck-final.log`). Complete affected ordinary Go
suites pass, as do focused `ao_local`/race checks and pinned golangci-lint
v2.14.0 (zero issues). Real scratch ASB/local-model tests pass DSH Auto/Bypass
artifact creation without approval, DSH/OpenCode open-CLI to Chat transitions
with native history/new prompts, and `ao render` plus retained HTML registration.
Production is deployed and verified with baseline settings, identity, tuning,
history and every artifact unchanged. Scratch sessions/daemon are stopped.

The real isolated Electron run passes every new feature check and existing
artifact actions through delete, then stops at the existing Terminal paste
focus precondition (`contents=true`, `window=false`). Bounded activation and a
temporary topmost attempt did not fix OS activation; the topmost attempt was
removed. **This final complete native smoke did not pass.** No final paste,
fullscreen or downstream assertion pass is claimed, and the app's focused-window
paste guard is unchanged. Native screenshots:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-afhdcM`.
CSP-denied probe fetches and the deliberate provider-switch 409 are expected.
An independent UDP control verifies STUN packets without a Connection-Allowlist
and zero with it; the maintained native render check likewise observes zero.

Root/lab package audits pass with identical app.asar SHA-256
`2525b5c098ded410f8900fc460ac48692b5c939f58035ab226a556353d78739b`.
No excluded runtime/SDK is present. The user's desktop was not restarted; close
and reopen it to load the rebuilt package. Native macOS/Windows, unrelated full
repository suites, private Actions and paid inference were not run. Exact daemon
bundle/backup identities, implementation references, merge seams and limits:
[ARTIFACTS-AND-CHAT-POLISH.md](ARTIFACTS-AND-CHAT-POLISH.md).

### Artifact UI follow-up

`5bc2d1ac09`: full frontend typecheck and 853 tests in 27 affected files pass
(`/tmp/ao-artifacts-polish-typecheck.log`, `/tmp/ao-artifacts-polish-tests-final.log`).
The explicit native artifact/composer scope passes with no unexpected renderer
errors (`/tmp/ao-artifacts-polish-native.log`), including archive defaults,
owner galleries, single attributed breadcrumbs, transcript URLs, nested agents,
file actions, checkbox placement/behavior and render padding/isolation. Screenshots
were reviewed in light/dark modes:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-hc2N9U`.

Run after packaging in the isolated lab:
`AO_THIN_SMOKE_ARTIFACTS_ONLY=1 npm run thin:smoke`.
The default complete smoke retains its previous behavior; this scoped pass does
not cover its later Terminal focus/paste/fullscreen checks. No Go, daemon, API,
storage or desktop permission changes were made. Backend suites, real model
inference, macOS/Windows native runs and remote CI were not rerun for this UI pass.

Root and independent lab packages pass the capability audit and match with
app.asar SHA-256 `605b30c30a2590d686a73c87e9c81eb0a8c7c745c80626918a9d7c1d3f214b74`.
The current desktop process was left running. Close/reopen it to use this build.

### Project navigation and handoff refresh alerts

`0aad2577d1` / `d02f98a690`: 285 tests in the complete eight affected navigation,
conversation, remote-session and interface-switch suites pass, with frontend
typecheck. Tests retain genuine remote-load errors, recover stale refresh flags
on successful live reads, preserve them on failed/older reads, and suppress only
handoff-time refresh alerts. No Go, daemon/API or persistence changes were made.

The explicit artifact/composer native scope passes with scratch data. It checks
Artifacts/Orchestrator order, the mascot image, and actual label alignment within
one pixel for project Artifacts, Orchestrator, task rows and standalone Artifacts.
Screenshot review:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-9Lx9Jp`.
The first native attempt used an ambiguous task locator matching the board and
sidebar; it was scoped to the sidebar and the full targeted rerun passed.
CSP probe denial and shutdown-time connection refusals are expected; there are
zero unexpected page errors. The full default smoke and its later Terminal
focus checks were not rerun. No new real ASB/model calls or non-Linux native
checks were needed or performed for these client changes.

Root/lab thin packages pass the capability audit and match with app.asar SHA-256
`920ad041da6ab415785fbc37ff2562e418e8182052b4062cd8e6dc94f080f73a`.
The existing desktop and remote daemon remain running. Close/reopen the desktop
to load its rebuilt package.

### Persisted thinking and visible running commands

`c1e14e3e3b`: 741 tests in 28 files pass, covering the complete thin-client
selection and shared ChatWorkspace, ChatLiveTurn, ChatComposer and
SessionChatSurface suites (`/tmp/ao-thinking-commands-tests.log`). Full frontend
typecheck passes (`/tmp/ao-thinking-commands-types.log`). Tests include preference
sharing across mounted chats, remount persistence and cross-window storage
events; native/MCP shell extraction; approval/turn/controller lifecycle exclusions;
concurrent commands, no-output waits, output updates and completion removal.

The real isolated Electron artifact/composer scope passes with scratch data and
zero unexpected page errors (`/tmp/ao-thinking-commands-native.log`). It reloads
the app with the preference enabled, changes it on a new-session start screen
and verifies the original chat updates. Native and generic MCP command fixtures
show count, command, directory, string process handle, waiting state and output;
one command completes while another remains, then the panel disappears. Actual
bounds verify it stays above the input. Screenshot reviewed:
`/var/tmp/ao-max-validation/ao-thin-smoke-evidence-BN5s9E/running-commands.png`.
Existing artifact actions/render isolation in this scope still pass; CSP probe
denials are intentional. Invocation from the independent lab after packaging:
`AO_THIN_SMOKE_ARTIFACTS_ONLY=1 npm run thin:smoke`.

Read-only SQLite metadata inspection on production ASB confirmed both native
command details and generic MCP inputs carrying commands/directory information.
Only key shapes were printed; commands, output and credentials were not. No
model requests, production writes, daemon restart or deployment were performed.

Root and independent lab packages pass `thin:audit`: 632 archive entries,
87,309 bytes of main-process code, no excluded runtime/SDK modules. Their app.asar
SHA-256 matches:
`585ee0d46bce7ba330d3bf7638fbb1d6c3db49fea28664af4a5c0fef5398ee7d`.
Build/audit logs: `/tmp/ao-thinking-commands-root-build.log`,
`/tmp/ao-thinking-commands-root-audit.log`,
`/tmp/ao-thinking-commands-lab-audit.log`.

This scoped native pass does not cover the later Terminal OS-focus checks in
the full default smoke; that previously recorded gap remains. No backend suites,
paid/real inference, macOS/Windows native runs or remote CI were rerun for this
renderer-only change. The panel shows unresolved harness-reported shell activity,
not an inventory of detached OS processes lacking lifecycle updates. The user's
running desktop is unchanged; close it and run `./run-thin-client.sh` for the
rebuilt package. No daemon update is needed.

### DSH background shell waits

`bba3d03a88`: inspected the requested ASB **Process Tests** session read-only.
Observed completed `bash` background launches, foreground timeout-to-background
receipts, and subsequent blocking `job_output` calls with a job ID but no command.
DSH publishes their output as nested ACP text content with an empty `output`
field. Existing records were sufficient; no agent prompt, production write or
daemon change/deployment was performed.

All 746 tests in the complete 28-file thin-client/shared-chat selection pass
(`/tmp/ao-background-waits-tests.log`); frontend typecheck passes
(`/tmp/ao-background-waits-types.log`). The ten command-panel tests cover launch
correlation, timeout receipts, prior/current ACP output, missing or rolled-back
launch history, job-ID isolation, completion/failure, nonblocking reads, kills
and controller/approval guards. A completed launch alone remains invisible.

The isolated real Electron artifact/composer scope passes with zero unexpected
page errors (`/tmp/ao-background-waits-native.log`). Its fixtures use the observed
DSH shapes: completed launch, completed partial read, pending blocking wait,
running output update, then completed wait. The row shows the original command,
job ID, working directory and output, and clears on completion. Screenshot
reviewed: `/var/tmp/ao-max-validation/ao-thin-smoke-evidence-SWxCuy/background-command-wait.png`.
Existing ordinary-command, persisted-thinking, artifact and render-isolation
checks in the same scope also pass. CSP-denied probe fetches are expected.

Root and independent lab packages pass the capability audit (632 entries,
87,309 bytes of main-process code, no excluded runtime/SDK modules). App archives
match SHA-256 `0b218b2042fda644ed2e3afdfce5815ac80317d1262e77d82b282292d8cad2a4`.
Logs: `/tmp/ao-background-waits-root-build.log`,
`/tmp/ao-background-waits-lab-build.log`,
`/tmp/ao-background-waits-root-audit.log`,
`/tmp/ao-background-waits-lab-audit.log`.

The full default native smoke's later Terminal OS-focus checks, backend suites,
real inference, macOS/Windows native runs and remote CI were not rerun for this
private renderer change. A background row tracks an unresolved blocking wait,
not detached process liveness after that wait returns. The user's running app
and ASB daemon were left unchanged; close the desktop and run
`./run-thin-client.sh` to load the rebuilt package.

## Dependency security refresh, 2026-11-24

Plan `c7bda97386`; implementation `33e34f9621`, `3cfda93119` and `42bc9826e9`.
The owner scoped this pass to the thin desktop, private daemon and build tools.
Exact versions, compatibility holds, overrides and reproduction/deployment notes:
[DEPENDENCIES.md](DEPENDENCIES.md). No migration/API-wire changes were made.

### Advisories and artifacts

- Full npm audits, including dev dependencies, report **zero findings** for
  root tooling (baseline 3), desktop (55), product UI (5) and ACP runtime (9).
  Reports are in `/tmp/ao-security-refresh/*audit.json`; the installed override
  tree is valid (`override-tree-final.json`). Separate excluded product trees
  were inventoried but left unchanged. Counts are affected package entries,
  not distinct CVEs or a claim about all possible vulnerabilities.
- `govulncheck` reports zero findings for `ao_local ./cmd/ao` and the **actual
  executable extracted from the final bundle**. JSON reports:
  `go-vuln-final.json`, `go-binary-vuln-final.json` in that directory.
- Root/lab Linux x64 packages pass `thin:audit`: 649 archive entries and
  88,133 bytes of main-process code, no excluded execution runtimes/SDKs.
  Their app.asar SHA-256 matches
  `def3e019e4b45d754a381c9d487326a60b77641f8aa6efe5e7da30dcb5069c3f`.
  Reading the produced executable's fuse wire confirms RunAsNode, NODE_OPTIONS,
  CLI inspection and extra file-protocol privileges are disabled, and
  OnlyLoadAppFromAsar is enabled (`final-fuses.json`).
- Managed daemon bundle source `42bc9826e97058d762ccf4e8ae50777ef0577e07`,
  runtime source `3cfda93119`, profile `ao_local`. Bundle SHA-256
  `df301714355bac2e07dfda54be473ef3b290632e84e7e56d2bd0fa15fae43930`;
  executable SHA-256
  `d94a237eb0c8692aa4e3cae48401f7d15892a2967c100d7ce2ddb3718f68c186`.
  The schema fence equals the installed daemon's
  `ao-sqlite-b74046e4bb8d719fcdc5d6f7d69d0035ab88bfaf`.
- The exact bundle ran on ASB in a disposable directory: daemon version/commit,
  Node 22.23.5, tmux 3.8 and a synthetic shell result from a separate socket all
  pass (`asb-final-bundle-test.log`). The portable C build uses verified Zig
  0.17.1 targeting glibc 2.28; actual imported glibc symbols stop at 2.27 and it
  executes on ASB glibc 2.39. Sources/digests and compiler-cache details are in
  DEPENDENCIES.md. No ASB system packages were installed; scratch resources and
  the test server were removed. Production deployment followed separately after
  the owner's approval; see the rollout verification below.

### Passing checks

- Full frontend typecheck and unchanged OpenAPI generation output pass
  (`frontend-types-release.log`, `api-codegen.log`). Shared product UI completes
  typecheck, 180 tests in 12 files and its build (`product-ui-check.log`).
- The complete 31-file thin/chat/composer/settings/preload/runtime-helper
  selection passes 1,090 tests (`frontend-focused-final.log`). Following the
  CSSOM/async fixture updates, all 539 tests in the complete six affected UI
  suites pass with CI's UTC timezone (`frontend-compatibility-fixtures-utc.log`).
  The earlier run differed only on the already-baseline timestamp-label test.
- Complete affected ordinary Go suites pass: storage and store, HTTP/spec/
  controllers, chat drivers, session manager and CLI (`go-core-tests-final.log`).
  The private localprofile suite, final `go vet ./...`, static private build and
  runtime provenance checks pass. With the built tmux available, the complete
  conpty suite passes (`go-terminal-with-bundle.log`).
- HTTP/spec/controllers/envelope and ACP driver race suites pass
  (`go-core-race.log`). The full store race run has a separate gap below.
- The real isolated Electron 45 artifact/composer scope passes with zero
  unexpected page errors, independent `npm ci` dependencies and scratch data
  (`native-smoke-isolated.log`). Actual KaTeX/Mermaid rendering, artifact reads,
  keyboard editing/save, history/restore/delete, saved/global thinking, native
  and background command indicators, navigation and render network isolation
  all pass. Visually reviewed formula/diagram screenshot:
  `/var/tmp/ao-max-validation/security-lab-tmp/ao-thin-smoke-evidence-4JWI2Y/updated-renderers.png`.
- The **complete default native smoke also passes** on this final build
  (`native-smoke-complete.log`), including real terminal input, keyboard/menu
  paste, fullscreen, notification actions, settings/defaults, agent interfaces,
  session/archive workflows, deliberate provider-switch error details and local
  request blocking. It reports `osSandbox: true`, `errors: []`. Evidence:
  `/var/tmp/ao-max-validation/security-lab-tmp/ao-thin-smoke-evidence-r7Yoks`.
  The prior OS-focus gap is not present in this run; no focused-window paste or
  permission guard was weakened.

### Full-suite attempts and limits

- The complete frontend run after the first compatibility fixes executed
  15,009 tests in 831 files: 14,985 passed, 14 failed, 10 skipped
  (`frontend-tests-final-full.log`). All eight newly identified failures were
  fixed by awaiting ready controls, using genuine pointer/text-selection input
  and comparing equivalent CSSOM styles. The six complete affected suites then
  pass as recorded above. Baseline comparison of the original failures is saved
  in `frontend-baseline-comparison.json`. Remaining pre-existing cases are
  renderer localization coverage, an optimistic-start fixture lacking its Chat
  setup and three Cloud-board mock cases. A timestamp-label case passes under
  UTC. **No completely green repository-wide frontend result is claimed.**
- Final complete ordinary Go run: 232 packages pass, four fail
  (`go-tests-final-full.log`): the OpenCode native-ID refresh fixture, Codex
  account/integration safety tests and interactive-shell history fixtures.
  This execution environment exposes root-owned ancestors as UID 65534; the
  safety failure also reproduces on the baseline (`go-safety-baseline.log`).
  The native-ID and account-integration cases also reproduce with unchanged
  dependencies (`go-remaining-baseline.log`).
  The shell suite lacks zsh and its bash history recall times out. Do not weaken
  account-directory validation or delete tests to hide these gaps. The two
  storage-repair regressions from newer SQLite/goose combinations were resolved
  by retaining the validated pair; the full final storage suites pass.
- The complete sqlite/store race suite timed out after 600 seconds. Its ordinary
  suite passes, but a full store race pass is not claimed. No backend source
  workaround, skipped test or disabled safety check was introduced.
- Initial native failures were fixtures, not relabelled successes: dollar math
  is opt-in (fixed by an explicit math fence); CodeMirror is edited through real
  keyboard input. One overlapping packaging attempt lost a staging file;
  rebuilding with a dedicated lab TMPDIR and rerunning the entire scoped check
  passes. The subsequent complete default native run passes as recorded above;
  earlier failed/scoped attempts are not relabelled as complete passes.
- No macOS/Windows native runs, paid inference, external harness upgrades,
  excluded-product validation or private remote CI/publishing were performed.
  The user's running desktop was left open; close it and run
  `./run-thin-client.sh` to use the rebuilt package. The daemon rollout below is
  complete; these test and platform limitations remain unchanged.

### Production rollout verification

After explicit owner approval, the exact bundle above was deployed to
`agent-sandbox` with `--no-tunnel`. Before activation, the idle check found no
running/queued turns, blocked inputs, active sessions or tmux sockets. A
consistent SQLite backup passed quick_check. The private backup directory
contains `ao.db`, `baseline.json` and post-rollout `verification.json`:
`/data/.config/harness/orchestrator/data/private-update-backups/dependency-refresh-20261124T094658Z`.

The running process resolves to the new release and its `/proc/<pid>/exe` hash
matches the documented executable. `ao status --json` reports `ready` and exits
zero; the active runtime reports Node 22.23.5 and the expected tmux manifest.
SQLite quick_check remains `ok`. Baseline ID preservation passes for all 79
sessions, eight projects, 63 conversations, 756 messages, 171 turns, 2,111
activities, 77 branches and six coordination requests. Exact session tuning and
native IDs, project configs, persistent app settings, 35 artifact hashes and host
identity are unchanged.

Primary sessions/identity and secondary identity routes return 200. An
unauthenticated request for projects on port 3011 returns 401. The existing
desktop SSH forward on local 3012 still reaches the host identity route. No
production test sessions, prompts or inference calls were created. See
[DAEMON.md](DAEMON.md#dependency-security-refresh-rollout-2026-11-24) for the
command and provenance. Deployment output stays private because it may contain
pairing material.

## Live Claude cost, worktree review and Chat polish, 2026-11-24

Plan `15295e2a6e`; live cost `0433b55d1c`; worktree/file actions `2885260ed1`;
artifact text and communication guidance `ad2b2c8eea`; native coverage
`3462f3c305`; Chat alignment `37cfdfb225`. The owner added column alignment to
the same goal. Design, limitations and merge seams:
[LIVE-COST-AND-WORKTREE-REVIEW.md](LIVE-COST-AND-WORKTREE-REVIEW.md).

- Complete affected ordinary Go suites pass: Claude plugin, Session Manager,
  session services and all HTTP/spec/controller/envelope packages
  (`/tmp/ao-live-cost-go-upstream-suites.log`). The same touched packages pass
  `go vet`. Focused `ao_local` profile, cost, prompt and worktree checks pass,
  as do the corresponding race checks (`ao-live-cost-go-private-focused.log`,
  `ao-live-cost-go-race.log` under `/tmp`). The complete session service suite
  also passes with `ao_local`.
- Running the entire affected suite with `ao_local` is **not green**: preserved
  upstream capability and launch expectations include Cloud/browser/telemetry,
  pairing, prompts and interface-handoff cases that differ under the private
  profile (`/tmp/ao-live-cost-go-suites.log`). No full private-suite pass or
  repair of unrelated upstream/profile expectations is claimed.
- The installed real pricing module is exercised with
  `AO_CLAUDE_COST_HELPER_TEST=/home/nathanw/code/agent-sandbox-config/agents/octopus/config/status_line_pricing.py`.
  First-turn direct/API-proxy/subscription estimates, subsequent active turns,
  native final-total takeover and streaming/subagent deduplication pass. All
  rates/HTTP inputs for these tests are loopback fixtures. Normal helper/error,
  cancellation, coverage and credential-redaction regressions remain enabled.
- A **genuine Claude CLI** in a disposable ASB config/workspace used a local
  mock Anthropic provider. The provider held its second model step open; while
  Claude was still running and no final result existed, its real transcript
  produced a positive USD estimate through the new bridge. The CLI then exited
  successfully and its owned process/files were removed. There was no paid
  inference or production AO session. Evidence:
  `/tmp/ao-live-cost-native-claude.log`.
- Real Git tests cover a task agent and its lead viewing a registered external
  worktree's committed, working and untracked changes, without modifying either
  checkout or session metadata. Unrelated repositories, prefix lookalikes,
  existing/missing symlink escapes, removed worktrees and writes are rejected.
  NUL-delimited registration handles a newline in a worktree directory name.
  The same static test binary passes on ASB's actual Git/filesystem and removes
  its fixtures (`/tmp/ao-live-cost-asb-worktree-tests.log`). The original failure
  occurred on another host and its particular history was not replayed.
- Frontend typecheck passes. The complete ten affected UI suites pass **871
  tests** (`/tmp/ao-live-cost-ui-suites.log`); all 25 thin-client files pass
  **129 tests** (`ao-live-cost-thin-tests.log`). Following the alignment change,
  the complete ChatWorkspace suite passes 292 tests
  (`ao-live-cost-alignment-tests.log`). No repository-wide frontend or native
  macOS/Windows result is claimed.
- Independent lab/root Linux x64 packages match app.asar SHA-256
  `17bc2e18f264a2a357655f3514503f35ba581a40bf4586b5368fa8f0bef4d9e8`.
  Capability audits pass: 649 archive entries, 88,133 bytes of main-process code,
  no excluded runtime/SDK. The lab installed its own locked dependencies and
  used scratch AO state; the user's desktop process/data were left intact.
- The native desktop runs prove cost refresh while the first turn is active,
  task-agent file and Review actions opening the linked worktree's actual diff,
  14px artifact body/15px first-heading text, and input/transcript edge alignment
  within one pixel at all four Appearance widths. The complete workflow suite
  retains artifact copy/edit/history/restore/delete, notifications, task-agent
  locks/forks/interfaces, terminal paste/fullscreen and isolated-render network
  denials. One early artifact-copy check failed; temporary fixture-only
  instrumentation confirmed the expected write/readback on repetition, and a
  subsequent uninstrumented full run passed. No clipboard/focus guard changed.
  The geometry fixture now waits for settings dismissal and preserves the
  earlier unset-default assertion before changing widths.

The final complete uninstrumented native run reports `ok: true`,
`osSandbox: true`, `errors: []` in `/tmp/ao-live-cost-native-final.log`.
Evidence: `/var/tmp/ao-live-cost-lab-tmp/ao-thin-smoke-evidence-aWNc6N`.
The Normal-width alignment and task-agent linked-worktree screenshots were
visually reviewed. Explicit keyboard activation in the focused fixture window
and settled inspector geometry are recorded by `c063420f99`; no app permission
or focus guard was relaxed. The temporary desktop worktree was removed after
verification; evidence remains outside it.

The private daemon bundle is built from `3462f3c305d2a6be488363212d508649f5741456`
with unchanged storage compatibility and the `42bc9826e9` ACP/tmux runtime.
Bundle SHA-256 `89410cebf89f8b3cb375c3eb069402ffd143ed0fd84e7449f820ae0dfecb6a09`;
executable SHA-256 `b05afd5bced054e5c3a68873bf8988182d3ae2070f830464a11a54e96cd30ebe`.
Production rollout and preservation results are recorded separately in DAEMON.md.
After the idle/backup rollout, the actual running executable matches that hash,
`ao status` reports ready, SQLite quick_check is `ok`, all baseline records and
protected settings/artifact/identity hashes match, and the existing desktop
forward is healthy. No production prompts or test sessions were created.

## Self-contained Docker host bundles (2026-11-24)

Implementation `caafae632b`, proxy support `8969706fa9`, manual clean-runner
build/smoke `dbeb833200`, failure guard `77bfa27e05`. See
[CONTAINER-BUILD.md](CONTAINER-BUILD.md#verified-build-2026-11-24) for the full
source/artifact identity and maintenance commands.

- Six local Python build/packaging tests pass, including deterministic archive
  metadata, executable/link preservation, escaping-link/architecture/component
  rejection, committed-only Docker context, checked cache reuse and corruption
  rebuild, direct bundle deploy without Docker/Git, required target validation,
  and prevention of ASB installation after build failure.
- All 27 CI-script tests pass under Node 24.22.3; root shell syntax, Python
  compilation and `git diff --check` pass. No frontend/backend source changed.
- [Manual run 45386322226](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45386322226)
  is green: clean Linux x64 Docker build, five Python tests at its source ref,
  private artifact upload and fresh-data daemon smoke on Ubuntu 24.04. The
  68,942,391-byte archive has source/runtime `dbeb833200`, profile `ao_local`,
  SHA-256 `1bba80e7359bd0e3f2b99bb20cc30ddcfd3f1bef0343244346a4a72c9ccf2d6b`.
- The same exported bundle passed the complete smoke inside the existing ASB:
  Node 22.23.5, patched adapter syntax, tmux 3.8 session creation/control, empty
  data daemon startup/readiness, correct executable identity and project API.
  Readelf confirms no glibc imports in the daemon and maximum glibc 2.36 for
  tmux. Production PID `411488` stayed unchanged. Owned scratch files were
  removed; installed releases, production data and credentials were untouched.
- ASB's existing egress policy blocks several build-dependency hosts. No
  allowlist change was made: build on the desktop/CI runner and upload the
  complete bundle. The fork's originally disabled Actions setting was restored
  after manual verification; no unrelated workflow ran.
- Windows/macOS Docker Desktop and Linux arm64 emulation were not exercised
  natively in this pass. The cross-platform wrappers keep the existing Python
  entry point; all Linux permissions/symlinks are now created inside Docker,
  and only the finished archive/checksum are exported to the host filesystem.

## Messaging refinement and explicit joins (2026-11-24)

Core `4e22b84d8fc5`; native notice fixture `c5caf60e4e`; contract comments and
input-gate release cleanup `a4a401256a`. Design, commands, merge seams and the
original/new workflow comparison: [MESSAGING-EVAL.md](MESSAGING-EVAL.md).

- Complete affected ordinary Go suites pass: HTTP/controllers/spec contracts,
  coordination, reports, CLI, SQLite/migrations/store, daemon, session manager,
  embedded skill assets and CLI command classification. The ordinary lane
  retains upstream expectations; private `ao_local` focused tests and race tests
  for coordination/reports/daemon also pass. This does not claim every preserved
  upstream suite passes under the intentionally reduced private profile.
- Tests cover join-before-child reservation, one synthesis and one final
  callback, restart/retry, immutable deferred dispatch frames, failed children,
  stopped/read-only leads, wrong callers, stolen/duplicate/nested/cyclic member
  IDs, exact-turn result reads and callback queued/processing/finished states.
  Real SQLite progress tests prove no model messages/turns and one record for
  duplicate IDs. Strict DTO/CLI flag tests retain error envelopes and fences.
  Final progress tests pass again after the gate-release cleanup.
- API generation and drift checks, frontend typecheck, all 65 timeline tests
  and all 129 thin tests in 25 files pass. Pinned golangci-lint v2.14.0 reports
  zero new issues against `bc7f8b0c03`. `git diff --check` passes.
- Adding the migration moved SQLite's pointer-map boundary in the preserved
  telemetry-vacuum fixture. It now measures the bounded 256 reclaimed freelist
  pages separately from physical file shrinkage; SQLite can also remove a
  pointer-map page. Private telemetry remains disabled. CLI classification
  metadata retains new paths for the ordinary upstream lane only.
- An actual ASB run used the same human prompt, folder and settings in a new
  isolated project. It completed with seven model turns versus eleven in the
  original run, two lead turns versus six, no manual pings/roster/transcript/
  word-count calls and no manual final report. The joined synthesis/artifact
  reached its caller automatically 1.763 seconds after turn completion. The
  recipient began processing 11 ms after queueing. Generated child briefs varied,
  so the observed 6m30s versus 4m07s is not a controlled speed benchmark.
- A separate real quiet-progress test sent one notice twice: one activity, no
  additional messages or turns. The exact joined-result endpoint returned its
  final Chat response and registered artifact. Owned evaluation agents and the
  isolated daemon were then stopped; their data/artifact remain under
  `/data/.config/harness/orchestrator/messaging-eval-20261124`. Production was
  untouched during evaluation. Private evidence is in `/tmp/ao-messaging-eval`.

Detailed local logs: `/tmp/ao-messaging-full-go-final.log`,
`/tmp/ao-messaging-private-go.log`, `/tmp/ao-messaging-race.log`,
`/tmp/ao-messaging-progress-final.log`, `/tmp/ao-messaging-typecheck.log`,
`/tmp/ao-messaging-ui-tests.log`, `/tmp/ao-messaging-lint.log` and
`/tmp/ao-messaging-lab-build.log`. Native desktop/package evidence and production
activation are recorded below.

The isolated lab used `/var/tmp/ao-messaging-lab`, its own real locked install,
scratch profiles and separate evidence directories. The passive progress notice
was visually reviewed in the actual Electron window: muted sender/text, an
explicit no-wakeup label and no response controls. The lab and rebuilt checkout
archives match app.asar SHA-256
`0c7f7c44ce9f3952c643dcbb2b5865bdf00d29bb0077e7b774aec41f79ff2f93`.
Both capability audits pass: 649 entries, 88,133 bytes of main-process code,
no excluded runtime or SDK. The user's desktop process/profile was left intact.

Production activation is separately verified in [DAEMON.md](DAEMON.md): source
`a4a401256a`, matching actual executable, ready state, installed join schema,
unchanged baseline record IDs/settings/artifacts/identity, SQLite integrity and
unchanged listener authentication/desktop forward. No production validation
prompt or session was created. Existing native agents retain loaded prompts;
fresh launches use the new coordination instructions. The desktop package needs
close/reopen to load the new progress renderer.

Native fixture synchronization now waits for the destination hash-route project
and uses keyboard activation in the model menu. Linux fixture launches use
Xwayland for programmatic window focus. These affect only the smoke launcher;
product sandbox, focus, clipboard and network guards are unchanged.

**Complete native smoke gap:** the full run is not green in this window
environment. After passing the new notice and settings/start flows, its existing
sidebar expansion check captured only one 56px animation sample instead of the
required frame series (`ao-thin-smoke-evidence-9KePlj`). A prior run reached the
Terminal paste check but Wayland refused native focus. The full animation/paste
assertions are preserved; no complete native pass is claimed for this change.
An explicit `AO_THIN_SMOKE_PROGRESS_ONLY=1` scope verifies the new notice and
startup sandbox checks independently. Windows/macOS native checks were not run
in this pass. Existing private-suite and platform gaps remain as documented.

The focused native run passes with `ok: true`, `osSandbox: true`,
`progressNotice: true`, `noPromptSubmitted: true` and `errors: []` in
`/tmp/ao-messaging-native-progress.log`. Evidence:
`/var/tmp/ao-messaging-lab-tmp/ao-thin-smoke-evidence-bUsNeP`. The renderer's
seccomp/no-new-privileges/PID-namespace assertions pass, and the notice has no
response controls. No product preference or security guard was changed for this
check. Fixture synchronization/focused scope: `fe53dec55c`. The owned desktop
worktree was removed after verification; evidence remains outside its checkout.

## Focused CLI guidance (2026-11-25)

Implementation `75082fdfc4` changes standing/embedded instructions only. Scope:
direct shell invocation, accurate daemon-versus-project discovery, copyable
notification choices, unambiguous automatic join reporting and lead/assignment
request IDs. Task strategy, actual repository analysis, runtime protocols,
permissions and the desktop are unchanged.

- Complete `go test ./internal/session_manager ./internal/skillassets` passes
  against the final source (session-manager suite 86.625 seconds).
- Private `ao_local` rendered-prompt/embedded-guide checks pass across existing
  roles/interfaces: `go test -tags ao_local ./internal/session_manager
  ./internal/skillassets -run 'TestLocal|TestBuildSystemPrompt|TestEmbedded'`.
- Pinned golangci-lint v2.14.0 reports zero issues against `9b6e2583ce`;
  `gofmt -l` emits nothing and `git diff --check` passes. Logs:
  `/tmp/ao-cli-guidance-default-final.log`,
  `/tmp/ao-cli-guidance-private-final.log`, `/tmp/ao-cli-guidance-lint.log`.
- No frontend/API generation or native desktop run is needed for these text
  changes. No new model prompt/evaluation was sent. The existing native-smoke
  and platform gaps above remain; they are not claimed resolved by this pass.
- The committed daemon bundle carries the compiled role text and installed
  guides. Actual production executable/readiness, guide installation and
  protected-data verification pass and are recorded in DAEMON.md. All existing
  83 sessions, eight projects, protected settings, 38 artifacts and host identity
  are preserved; SQLite integrity and existing listener/desktop-forward checks
  pass. Desktop code is unchanged; no model test prompt was sent.

## Artifact handoff guidance (2026-11-25)

Implementation `422785f946`; context and merge seams are in MESSAGING-EVAL.md.

- Full ordinary `session_manager` / `skillassets` suites pass (88.292 seconds
  for session manager). Private `ao_local` prompt/guide checks pass. The existing
  all-role/interface matrix now checks a resolved owning-session artifact link;
  task-agent spawn/restore checks ensure the child's artifact section has its
  own root/link and excludes the parent's root. Standalone links resolve to
  `__standalone__` without a discovery placeholder.
- Pinned golangci-lint v2.14.0 reports zero new issues against `c8bc1b7dec`.
  Formatting/whitespace pass. Logs: `/tmp/ao-artifact-guidance-default-tests.log`,
  `/tmp/ao-artifact-guidance-private-tests.log`,
  `/tmp/ao-artifact-guidance-lint.log`.
- Actual local-model ASB evaluation: `artifact-eval-1` orchestrator,
  `artifact-eval-2` lead, `artifact-eval-3` and `-4` DSH/DeepSeek low children.
  Four tracked requests and seven model turns completed. Both children and the
  lead registered their own `report.md`, with three distinct roots/content
  hashes, three actual registration commands and successful scoped API reads.
  The saved join returned the synthesis/artifact automatically. There were no
  guide/help reads, `tools.ao` probes or temporary Markdown deliverable writes.
  The lead also made single artifact-list checks; this is not a claim of zero
  status/metadata inspection. `verification.json` records `ok: true`.
- The test used an isolated loopback daemon/data directory; production remained
  on PID `515874` until the separate rollout. All four owned evaluation agents
  and their daemon were stopped. Retained ASB evidence:
  `/data/.config/harness/orchestrator/artifact-eval-20261125`;
  private host evidence: `/tmp/ao-artifact-guidance-audit`. The owner's original
  run/history and incorrectly staged files were left intact for diagnosis.
- No frontend/API/schema or permission change occurred. Native desktop/platform
  gaps above are unchanged. The focused test verifies artifact handoff rather
  than changing or evaluating the lead's task strategy. Production activation
  and data preservation are recorded separately in DAEMON.md.

Production verification passes for actual executable/readiness, installed strict
artifact guides, SQLite integrity, all existing record IDs, session/project
tuning, settings, 41 artifact hashes, host identity and existing listener/desktop
forward behavior. Evaluation writes were isolated; the original production run
and its staged files were retained unchanged. Source/bundle/backup identities
are recorded in DAEMON.md.

## Harness submenu pointer navigation (2026-11-25)

Fix `0b20884446`; native regression `76638489f6`.

- A real native reproduction failed before the fix when moving diagonally from
  the Agent row toward a lower harness. The outer tab menu retained focus while
  the nested picker disappeared. Evidence:
  `/var/tmp/ao-harness-menu-tmp/ao-thin-smoke-evidence-xHflzo`;
  `/tmp/ao-harness-menu-before-lower.log`. A straight route alone passed, so the
  regression explicitly crosses ancestor-menu rows on a slow diagonal.
- All 185 tests in 29 files pass: the complete thin-client suite plus affected
  option-menu, menu-focus, terminal agent control and Chat agent-picker suites.
  New nested-menu tests cover both opening directions, travel toward the panel,
  moving away, expiration and Escape. Existing selection/keyboard/focus tests
  retain their assertions. Full frontend typecheck and whitespace checks pass.
  Logs: `/tmp/ao-harness-menu-tests.log`,
  `/tmp/ao-harness-menu-typecheck.log`.
- The native scope `AO_THIN_SMOKE_HARNESS_MENU_ONLY=1` passes slow horizontal and
  diagonal routes, selecting a harness, Cancel and Escape in both dropdown and
  context tab menus: `ok: true`, `osSandbox: true`, `errors: []`.
  Log: `/tmp/ao-harness-menu-final-native.log`; screenshots:
  `/var/tmp/ao-harness-menu-tmp/ao-thin-smoke-evidence-BZ63w1`.
  Both after-crossing screenshots were visually reviewed. An early fixture
  repetition needed the tab's actual provider-qualified accessible name and a
  wait for each asynchronous Escape dismissal; no product guard was relaxed.
- The lab had its own locked install and scratch profile. Root/lab app.asar
  SHA-256 matches:
  `e424ac0c9a22bc1832ab08569ef0c0fa8628f19d4e767569c1e8b61c2a376e49`.
  Both audits pass: 649 entries, 88,133 main-process bytes, no excluded runtime
  or SDK. Native checks use the configured Chromium sandbox. The user's app,
  profile and ASB service were not restarted or mutated. The owned lab checkout
  was removed; evidence is outside it. Close/reopen the rebuilt desktop to load
  the UI change.
- This is Linux x64 native coverage. Windows/macOS and the unrelated complete
  desktop smoke were not rerun; their earlier recorded gaps remain. No backend
  or protocol changed, so no daemon bundle/deployment was needed.

## Remote inspection and controls (2026-11-25)

Plan/merge map: INSPECTION-AND-CONTROL.md. Implementation: `2721c5db20`
(artifact links/headings), `6ee278e222` (recorded standalone edits), `4f3659c616`
(OpenCode questions), `934b26c148` (scoped stops), `9b2c5d8df0` (remote browser),
`bca6bddae9` (inspection foundation), `2b68fa5a41` (views/aggregation),
`7dee0d1d78` (long browser paths), `1ac3517eae` (context sources/timeline fit).

- Complete affected ordinary Go suites pass: session insights, native inspection,
  Claude Code, OpenCode 2, dsh, session manager, SQLite migrations/store, all HTTP
  packages/spec parity and daemon. The final cost aggregation correction passes
  the complete store/service suites. Focused inspection race checks pass. Pinned
  golangci-lint v2.14.0 reports zero issues. Foundation runtime tests: 53 passed.
  Evidence: `/tmp/ao-insights-complete-go-v5.log`,
  `/tmp/ao-insights-deploy-cost-final.log`, `/tmp/ao-insights-final-race.log`,
  `/tmp/ao-insights-deploy-lint.log`.
- Frontend typecheck passes. All 364 tests across 35 affected UI suites passed
  before the final polish; the entire thin suite passes again afterwards
  (29 files, 143 tests). Root installer completes its locked installs, tests,
  typecheck, package and capability audit. Final standalone audit reports zero
  dependency vulnerabilities. Evidence: `/tmp/ao-insights-ui-v7.log`,
  `/tmp/ao-insights-source-groups-tests.log`,
  `/tmp/ao-insights-source-groups-typecheck.log`,
  `/tmp/ao-insights-root-install-final.log`,
  `/tmp/ao-insights-root-package-final-v2.log`.
- The native Electron lab at `/var/tmp/ao-inspection-lab-20261125` used its own
  real npm installs and disposable AO profile. The sandboxed inspection scope
  passes context totals, system text, complete tool input schemas, source filters,
  search, expanded native child hierarchy, command output, default fit/4x zoom,
  main-area containment, Escape and timeline reopening, without submitting a
  model prompt. Board badges show aggregated tokens/Claude USD and explicitly
  include archived tabs/reviewers. Evidence:
  `/tmp/ao-insights-native-board-and-inspection-v2.log`,
  `/tmp/ao-thin-smoke-evidence-AgYUf2`. Screenshots were visually reviewed.
- Root and isolated-lab app.asar match SHA-256
  `6a7ea49f92cd3d6668e989d8bb7132a5b996e2d1add82cf392337c392ee1db7a`.
  Capability audit: 649 entries, 88,133 main-process bytes, no excluded runtime
  or SDK modules. No invoking-worktree Electron launch or real desktop profile
  was used. Restart the installed checkout's app to load these UI changes.

### Real ASB experiments

All experiments used a separate daemon/data directory beneath
`/data/.config/harness/orchestrator/inspection-eval-20261125/insights-live`,
primary loopback port 3141. No production model request/test session was created.

- Claude's first request returned cost in about two seconds, before completing
  at 15.803 seconds; live allocation exposed nine categories. Its saved request
  reconstructed all retained references. A real native Agent child contributes
  two spans under its exact scoped ACP parent; the same recorded request was
  reused after restart to check the join without another model call.
- Explicit Claude stop/resume restores cumulative USD: 0.1974276 became
  0.2018294 after another tiny request. Summing SDK-query maxima would overcount.
  SQL retains one maximum per native conversation; source query IDs remain
  provenance, not evidence of a new bill. No intermediate/tool-specific cost
  is invented.
- Real OpenCode 2 delivers and persists a question/answer, and both OpenCode 2
  and dsh return native context text/timeline events with actual 2026 timestamps.
  Task stop interrupts a lead and dsh child running real shell sleeps. Individual,
  project and scratch-host stops retain histories/workspaces and do not auto-resume;
  an archived child remains in the task usage aggregate. Logs:
  `/tmp/ao-insights-local-native-resumed.log`,
  `/tmp/ao-insights-stops-native-resumed.log`,
  `/tmp/ao-insights-native-cost-resume.log`.
- Real remote Chrome streams pixels and receives clicks, typing and Backspace
  from the Electron Browser panel. The authenticated fixture host/proxy relays
  its browser socket over SSH to the real scratch ASB daemon; the page itself
  is served only on ASB loopback. No model prompt/external website is involved.
  Evidence: `/tmp/ao-insights-real-browser-desktop-fixed-v2.log`,
  `/tmp/ao-thin-smoke-evidence-vvPtTc/remote-asb-browser.png`.
- That combined test found Chrome's SingletonSocket exceeded Linux's Unix socket
  path limit under a normal AO-owned profile. `7dee0d1d78` sets the browser's
  working directory to its private profile tmp directory and TMPDIR to `.`.
  Every file remains under AO state, with the normal Chrome sandbox and pipe-only
  CDP. The native regression deliberately uses a profile longer than 108 bytes
  and passes real pixels, pointer, text and Backspace:
  `/tmp/ao-insights-browser-native-long.log`. Origin/command/ownership tests pass.

### Coverage limits

Claude exposes the latest recorded model request: system instructions, complete
native tool definitions (including schemas), retained messages and tool results.
Instructions/memory injected into those messages remain visible as their actual
text. OpenCode 2 and dsh currently expose versioned conversation histories, not
complete system/tool/compaction payloads; the UI labels that partial coverage.
The inspector does not claim that visible chat is the full request. Encoded
attachments and thinking contents are explicitly omitted; reads have size caps.
Historical per-model-call payload selection is not implemented by this view.

The complete unfiltered upstream `ao_local` HTTP suite still expects intentionally
excluded Cloud/mobile/browser-automation/telemetry capabilities; those tests are
preserved, not claimed passed. This goal has Linux x64 native coverage, not native
Windows/macOS runs or a complete unrelated upstream frontend/CI pass. The complete
portable bundle build has a separate explicit private CI run; no release publish
workflow is involved. Production source, hashes, backup and data checks are in
DAEMON.md.

The complete isolated native desktop smoke also passes after correcting its
stale 15px heading expectation to the requested 20px scale. It covers native
Terminal paste/fullscreen, Chat/Terminal launch/switch/fork, notifications,
artifacts and history/actions, archive/restore, settings/defaults, thinking,
widths, navigation and blocked local/render networking: `ok: true`,
`osSandbox: true`, `errors: []`. Log:
`/tmp/ao-insights-full-native-final-v2.log`; evidence:
`/tmp/ao-thin-smoke-evidence-OB3Lp3`. Expected CSP refusals and the deliberate
409 switching fixture are boundary assertions, not ignored failures.

The six evaluation agents, scratch daemon and ASB loopback web fixture are
stopped; retained histories/evidence remain separate from production. The test
SSH forward on local 3151 is closed. Production's local 3012 forward is retained.
Private bundle run
[45621745842](https://github.com/nathanw-io/agent-orchestrator/actions/runs/45621745842)
built exact source `1ac3517eaeb4f1e51329326a82d05c718fcbfece` and passed its
complete-component scratch smoke. Actions were restored to disabled immediately
after this explicit run. No release publishing or deployment job was invoked.

Production rollout passes final source/runtime/executable, SQLite integrity,
primary/secondary authentication and saved-data checks. All 94 baseline sessions,
eight projects, 49 artifact hashes, three pairings, settings/project configs and
native identities survive. Final log: `/tmp/ao-insights-production-verify-final.log`;
source/bundle hashes and both backups are recorded in DAEMON.md. The owned
Electron lab is removed after proving all five modified files were retained in
the root checkout. The user's desktop data and unrelated worktrees were untouched.

## Consistent context and timeline — 2026-11-26

Source `0872b4ff1b` / `57b8706743`; Codex fallback `e287c7fad7`;
native test timing/selection fixes `be13c1df90` / `8f8398ddc2`.
Node 24.22.3, Go 1.27.4, pinned golangci-lint 2.14.0, Linux x64.

- Complete affected Go suites pass: shared native inspection, Claude Code, Codex,
  dsh, OpenCode 2, sessioninsights, Session Manager and all HTTP/spec/controller/
  daemon tests. Race-enabled native-reader/service suites pass. API regeneration,
  contract drift checks and pinned new-code lint pass. Regression coverage keeps
  thinking/raw fidelity, source bounds, call/result attribution, native identity,
  foreign-binding refusal and pending/queued/other-branch turns.
- All 147 thin tests in 30 files and 48 shared fork/remote-session tests pass,
  plus full frontend typecheck. An early shared test overlapped the installer's
  node_modules replacement and saw missing diff modules; its clean rerun passes.
- The documented root installer packages/audits successfully. Root and pristine
  isolated-lab `app.asar` match SHA-256
  `b1fab794cf1a2f0c4d4f9464a4bc8b01a6fde6c1015a003832348a9d01353643`.
  Capability audit: 649 archive entries, 88,133 bytes main-process code, no
  excluded runtime/SDK modules. No production desktop profile was launched.
- Focused actual Electron inspection passes with the real Linux namespace/seccomp
  sandbox: JSON/parsed defaults, system/schema and thinking visibility, input
  before result, native children, default-fit timeline/zoom, Context/Timeline
  menu icons, Escape, route/settings/same-session navigation, no model prompt
  and no renderer errors. Synthetic evidence:
  `/tmp/ao-thin-smoke-evidence-eVfB1o/` (context, thinking, schemas and timeline).
- Read-only parser binaries executed inside ASB on the four owner's native
  examples. A rejected raw-record export was replaced with in-sandbox execution;
  only counts/pass-fail were returned. Real dsh exposes 27 schemas and three
  model steps. Fresh isolated OpenCode/local-DeepSeek captured four primary/title
  requests, 11 schemas, system prompt and call/result records; verified owner,
  mode 0600, no transport URL/header persistence, unchanged model response.
- The final complete bundle passes bundled Node/ACP syntax, native tmux control
  and fresh-data daemon readiness/API smoke. Runtime archive entries are byte-
  identical to the trusted baseline; exact source/profile/runtime signature and
  SHA-256 checks pass. It was built locally with supported runtime reuse, not a
  new Docker/CI build; no fresh container build is claimed for this goal.
- Final deployed API checks pass against all four examples, including native
  Codex system/tool additions, dsh system/27 schemas and Claude saved request
  records; thinking is present where recorded. No production work was admitted.
  Backup and complete protected-data/authentication verification pass; see DAEMON.md.

Private local logs: `/tmp/ao-inspection-v2-*` (affected/race/contract/UI tests,
installer, native UI, bundle smoke, deployment and examples). Private raw ASB
recordings/evaluation data remain under
`/data/.config/harness/orchestrator/inspection-eval-20261126`, never committed.
No native Windows/macOS run, provider-unreported token categories, decryption of
opaque reasoning or recovery of old unrecorded wire requests is claimed.

The first full desktop smoke attempted to measure a sidebar animation before
Playwright dispatched its click. The sample finished with only the pre-click
56px value while the final UI correctly expanded. The fixture now scopes the visible collapsed rail, arms on its actual click
and measures through the settled width with a bounded timer. Its disposable
window keeps rendering when covered; no product setting changes. The focused
real native navigation check passes with the original no-backwards-layout and
final-width assertions. Final complete smoke result is appended below.


Final native result: **focused inspection and collapsed-navigation pass; full
monolithic smoke does not pass**. The full run cleared settings/defaults, sidebar
and widths, thinking, running/background shells, Markdown/Mermaid, isolated render
network denial, artifact libraries/actions, live cost and linked-worktree review.
It then timed out at task-agent `Switch to Terminal UI`, waiting for
`[role="menu"]` to unmount (script `agentAction`, 15-second timeout). The captured
UI showed the task-agent tab and a blank main area. This is a remaining broad
regression/fixture investigation; its cause is not established and no full-pass
claim is made. Evidence: `/tmp/ao-thin-smoke-evidence-PbCwgu/`, log
`/tmp/ao-inspection-v2-native-all.log`. Native test-only reload deadline `fb41360cb3`
allows proxy reconnection; behavior/security assertions remain intact.

Final source `b44f30ed51` also passes the real-Fetch request-capture race suite,
including exclusion of opaque SDK model metadata and unchanged outgoing request
body/headers. Codex missing-rollout fallback `e287c7fad7` passes race-enabled
Codex/sessioninsights suites. Final pinned lint reports zero new issues. The
final bundle passes component/readiness smoke and deployed example/protected-data
checks again. All scratch ASB agents/daemon and owned Electron lab are stopped;
the owned worktree is removed, preserving private evidence and the user's app.

Repeat the relevant native checks after `thin:package` in an isolated worktree:

```bash
AO_THIN_SMOKE_INSPECTION_ONLY=1 npm run thin:smoke
AO_THIN_SMOKE_NAVIGATION_ONLY=1 npm run thin:smoke
```


## Project work queues (2026-11-26)

Shipped: storage `426661a768`, feature `a38b68ed42`, recovery/UI fixes `617f3e77a3`,
native adoption `2cd2c8147a`, retry fences `098c78eff8`, current-CLI pin and production `b71d2f7bd7`.
[WORK-QUEUE.md](WORK-QUEUE.md#final-rollout-and-validation-2026-11-26) contains exact
commands/evidence, bundle/app hashes, protected-data verification and rollback.

Complete affected ordinary suites, private queue/coordination services and focused
security/API checks, race tests, private vet, pinned new-code lint, generated
contract drift, frontend typecheck and 211 affected UI tests pass. Actual sandboxed
Electron queue checks pass, and the root/lab archives match. Real local DeepSeek
Max/bypass tests pass for OpenCode Chat lane scheduling/stop/resume/cancellation
and DSH Terminal across running-daemon replacement, with retained native identity
and zero prompt replay. Evaluation agents and daemon are stopped.

The complete ordinary Go run was also attempted. `umask 0022` fixes this shell's
credential-fixture permission failures; complete agent/integration packages then
pass without weakening guards. Remaining agent registry, Cursor sidecar import,
interactive shell and keychain failure groups reproduce on pre-queue `f57ab26452`
in an independent checkout. Complete preserved upstream private-profile tests
continue to expect excluded capabilities; focused private tests pass. Native
macOS/Windows and hosted CI remain unavailable; Actions is still disabled. None
of those wider checks is represented as passing.

## Test isolation and repeatability (2026-11-27)

Shuffling the complete thin suite with seed `4101` exposed a startup-test leak:
a sandbox-refusal case retained its mocked Chromium flag and failed module
import, making the later sandboxed-startup case fail. Each startup case now
resets its module cache, mocks and IPC registrations before importing main.
All sandbox, permission and network-denial assertions are retained.

After merging the newer navigation changes from main, the same shuffled seed
exposed retained Artifact Library GET calls from the transcript case. Its
pagination assertion then inspected the preceding test's project-filtered call.
Reset the GET mock before each case, retaining cursor and earlier-page checks.

Run the full thin suite with different file and test orders:

```bash
for seed in 4101 4102 4103; do
  npm --prefix frontend run thin:test -- --maxWorkers=2 --sequence.shuffle --sequence.seed="$seed" || exit
done
```

On the initial base, each seed passed all 43 files and 373 tests. After
integrating main `fcb8c3213f`, each seed passes 45 files and 406 tests (1,218
completed executions). An earlier seed-4103 attempt was interrupted and is not
counted as a pass. Both typechecks, the thin renderer, Linux packaging and
capability audit pass on integrated head `c1e4214224a9` (649 archive entries;
88,133-byte main process bundle).

Backend tests launched inside AO must discard the enclosing session's private
CLI connection credentials as well as its data directory and session identity.
The shared `testenv.ClearSession` helper covers the protected transport keys;
the real-daemon E2E harness now calls it before running tests. Provider fixture
markers remain available to child test binaries.
The CLI's shared `setConfigEnv` fixture also clears those protected keys within
the test scope. Its account-list regression starts with a valid synthetic
parent connection and requires the response from its own HTTP fixture. With
the fixture guard disabled it fails at the synthetic lookup; with the guard
restored it passes three race-enabled repetitions. No live host is contacted.

Race-enabled backend shuffling with seed `41` also exposed discarded-worktree
cleanup escaping its originating test: the clean-stash fixture's background
removal read the retry hook while the following cancellation fixture replaced
it. Workspace fixtures that can discard or roll back worktrees now register
`t.Cleanup(ws.waitForDiscards)`, including shared task/orphan helpers, so their
background work finishes before another test replaces the hooks.

The full backend run also exposed catalog fixtures changing shared retry/load
timings while an earlier service still had background work. Five timing tests
now use Go's `testing/synctest` with the production timing values, retaining the
retry, readiness-budget, timeout and cache-first assertions. The complete agent
service suite passes three race-enabled repetitions with seed `41`.

Keychain fixtures now provide a temporary `HOME`, so a negative fake-keychain
answer cannot accidentally resolve the invoking user's real credentials file.
All credential tests pass three race-enabled repetitions with seed `41`.
Supply real zsh and fish executables for the Cue tests, as CI does; missing zsh
is a dependency failure and is not suppressed by changing the assertions.

Match CI's `umask 0022` for backend fixture permissions. On this host, use owned
disk-backed compiler/test scratch outside any Git worktree rather than the shared memory-backed `/tmp`;
quota exhaustion can otherwise produce unrelated Git, SQLite and linker failures.
Use a real short path such as `/var/tmp/ao41`: symlinks also invalidate fixtures
that compare Git's canonical repository paths. Live coordination
environment variables must remain intact in the invoking agent shell; cleanup
belongs inside the test processes.

Hosted workflows remain manually disabled. Native Windows/macOS execution and
remote CI are unavailable and are not represented as passing.

The first complete frontend run on `c1e4214224a9` used Node 24.22.3,
`CI=true`, `TZ=UTC`, umask 0022, pinned agent-browser 0.38.1 and the locked
better-sqlite3 native binding:

```bash
npm --prefix frontend test -- --maxWorkers=2
```

It completed 852 files: 850 passed and two failed; 15,351 cases passed, two
failed and seven were skipped (747.60s). These failures are required repairs:
the optimistic-chat shell fixture lacked a real query provider, and the
localization gate found 29 hardcoded JSX literals across nine renderer files.
The other five cases reported from an earlier full run pass in this completed
run; they are not excluded from the selection.

The shell fixture now supplies a QueryClientProvider while retaining its
imperative-client mocks and composer-identity assertions. The history limit
fixture crosses both caps with fewer repeated large serializations and now
asserts a strict entry reduction below 5,000. Global settings preloads its real
lazy Updates section during fixture setup, keeping module transformation out
of interaction deadlines. Localization uses existing activity labels and 32
new keys in all nine catalogs; the gate and interpolation checks remain intact.
Visible English copy and the private artifact's capability boundary are preserved;
the working spinner reuses the existing translated activity label.
Focused checks pass; final repeated full-frontend validation remains pending.

Focused shuffling then exposed ChatWorkspace cases sharing retained draft and
attachment state, plus a platform mock left on Linux before a macOS Find test.
Give each case fresh fixture session identities (stable across remounts inside
that case), reset the platform mock and restore spies after each case. All 294
ChatWorkspace tests pass with each of seeds 4101, 4102 and 4103, at one worker
(882 passing executions). The four initial ordering failures pass alone;
failed/intermediate runs are retained separately, not counted as passes.

Cold shell-fixture loading was separately reproduced on integrated head
`726907758fe5` with one worker and a new empty Vite cache. The unchanged
10-second beforeAll import of OrchestratorStartingChat timed out: 68 cases
passed and 32 startup cases did not run (18.25s total). The module performs no
startup I/O; it declares components and loads the real chat dependency graph.
Move that existing preload into fixture collection, as with the lazy settings
section. Keep the normal hook, interaction and 20-second test budgets unchanged.
A separate empty-cache run with seed 4103 passes all 100 cases in 10.90s; reusing
that cache with seed 4102 passes all 100 in 9.04s. No partial/hook-failed case is
counted as a pass, and no mock replaces the starting-chat component.

Further complete-suite shuffling on integrated main8d found fixture ordering
failures in menu focus, API reporting, ScriptRunPanel snapshots, conversation
error text, workspace warnings and ChatImage. Menu fixtures now remove directly
appended DOM nodes. All API-reporting cases advance the same controlled clock,
preventing a future-dated dedupe window from leaking into remote-fetch cases.
Script snapshots canonicalize only generated React IDs with a one-to-one map,
retaining every attribute and relationship; live disclosure-target assertions
remain. Conversation error fixtures use a stable message across renders. Restore
Zustand's original toast action after spies copied into replacement state.
Workspace warning assertions move to a fresh test module and additionally prove
repeat reads do not emit duplicates, matching their lifetime contract. All
original assertions remain covered, with no source behavior change. Two focused
batches (152 and68 cases) pass each of seeds4101/4102/4103 at one worker. The
complete run that exposed these issues is still running and is not a pass.

The completed integrated full-suite diagnostic on96ce0936c6, seed4101,
maxWorkers2, took1173.75s:857files (846pass/11fail),15,414cases
(15,393pass/14fail/7skip), plus2unhandled asynchronous errors. The thin
subset passed50files/454cases; it is not the full suite total. Every failed
fixture now has focused3-seed repairs. Repository picker caches are isolated
per case; abort-aware SCM streams remove an undefined-promise error and assert
unmount closes the signal. A controlled real-HoverCard diagnostic demonstrates
that hover+focus creates2open timers but unmount cancels only1 (single-event
controls clean up). Markdown routing clicks omit unrelated hover simulation;
explicit hover-preview coverage uses a controlled clock and unmount. Product
hover behavior is unchanged. Fixed repository/SCM/Markdown files pass4/5/136
cases respectively, with seeds4101/4102/4103 and no unhandled errors. Complete
repetitions including these final repairs remain required before publication.

The first repaired complete selection on49baffd6cd passes858files and15,408
cases (7intentional skips,0failures,0unhandled errors), seed4101,maxWorkers2,
1125.82s. Its thin subset is50files/454cases, allpassing. The different-seed4102
repetition completed with four fixture failures. Fresh telemetry module
lifetimes, restored folder-picker spies and driving JSDOM's actual rendering
focus-fixup phase repair those cases without changing assertion deadlines.
The four complete affected files pass130cases for each4101/4102/4103.

Native smoke independently reproduced the old topbar Notifications click
timeout (30s). Locate the actual sidebar control and retain explicit status
labels and all original navigation/acknowledgement/clearing assertions. Use the
shared lead's localized Working label and retain the separate thin task-agent
Agent working label. A later intermittent startup failure exposed an incomplete
GET project fixture: its missing required repo field lets inspector polling
return undefined into the project cache shared with new chat. Make GET match
PUT and the wire schema. The focused Notifications flow and complete standard
native flow now pass in sandboxed Linux Electron45.4.1 with0rendererJavaScript
errors. Expected CSP/409/503fixture responses are distinct from JavaScript errors.
All intermediate failures and one interrupted missing-recorder attempt are
retained in the registered report, not counted as passes.

Complete backend count3/race/shuffle41 plus mapped integration proof on backend
tree67d1d06ac42cb70519a7717623bb482a1eebc805 covers239passing core packages,
18no-test package skips,52,905test/subtestpasses/429skips,allrequiredheavygroups
and tagged CLI E2E (5,340passes/12skips). Build,vet,gofmt,ao_local build and
75private-profile test executions,public-boundary,and3fresh-install Docker
repetitions pass. Real Electron origin boundaries pass9/9 with XDG_SESSION_TYPE
x11 only in native test children under owned Xvfb. At that stage full lint
reported16findings; the later authorized mechanical cleanup is a separate
commit81283e4210. Full pinned golangci2.14 then reports0issues; both ordinary
and ao_local build/vet pass. Affected ordinary packages pass10,560test/subtest
executions with count3/race/shuffle41, and the supported private boundary
selection passes75executions. The extra whole ao_local diagnostic has3,822pass
and18fail events (six upstream excluded-feature assumptions repeated three
times). It is unsupported by DAEMON-SECURITY.md's validation contract, retained
as a diagnostic and never called a pass; no upstream assertion is removed.

Both complete frontend repetitions on81283e4210 pass858files/15,408cases,
7intentional skips,0failures and0unhandled asynchronous errors each, with seeds
4101/4102 and maxWorkers2 (872.50s/879.64s). Their thin subset is454cases each,
already included in the totals. Both typechecks, browser postcondition checks,
thin build/package/audit and the complete sandboxed native smoke pass. The
selected renderer job remains separately red at this point:188clean passes
and one windowed-chat live-row position failure, including its retry.

Controlled real-layout checks establish a5.484375px live-row jump when Motion's
popLayout microtask corrects an absolute position after AO measured it. Removing
AO's translation alone still jumps; measuring after the correction, before
paint, produces0px drift. Commit30a012b4c7 applies only that synchronization,
retaining spacing, fade/slide durations and the strict<1px assertion. All four
original browser cases pass three repetitions; the two affected React files
pass299cases for each4101/4102/4103. Matching sandboxed native recordings show
5.484375px before and0px after, with active fade frames, no renderer JavaScript
errors and no agents launched. Recordings and geometry are registered in this
session's native-evidence.md and chat-row-settle-geometry.json artifacts.

The renderer CI image now matches the existing Playwright1.65.1 lockfile, with
Node24.22.3 and UID1001. Its first isolated full diagnostic has171clean passes,
13failures and5retry flakes. A controlled cold-cache trace shows lazy chat
initialization finishing after a view assertion's five-second budget; the
mocked conversation request then succeeds. Chat fixtures now await that real
response before asserting rendering and interaction, with unchanged assertion
and test deadlines. Context HTTP fallback blocks unspecified API reads and
writes, while explicit page mocks retain precedence. This also prevents fake
daemon requests from reaching services on the host. The final changed-tree
renderer/full-suite repetitions and selected CI results are recorded separately
in the registered report; earlier diagnostic or deferred runs are not passes.

Hosted workflows remain manually disabled by the owner. Local Linux checks and
native smoke do not imply hosted, Windows, macOS or live-provider execution.

The matching-container CI phase on c50f9a91a4 is a further nonpassing diagnostic:
shard 1 passes 101 cases without retries; shard 2 has 87 clean passes, two board
startup failures and three retry flakes (board reload, another transparency
variant and streaming session switching). Its second repetition and final
unit/build checks were not started. Preserve these results separately.

On the same unchanged source, all four transparency cases pass cold with one
worker in 34.4s, and all four session-switch cases pass with one worker and
tracing in 1.8m. The original 4x/6x CPU throttles, 5s hold bound and 120s stress
budget remain. CI now uses one renderer worker so separate pages do not multiply
that deliberate stress. Board fixtures await the actual workspace snapshot;
stream teardown awaits its last CDC delivery and checks delivery errors.
The root-only API fallback has schema-checked settings/notification defaults,
actionable missing-fixture errors and a real module-import bypass regression.
The earlier broad wildcard could match nested source API paths; it is not
claimed as the proven cause of the board failures. Five complete affected files
then pass 32 cold and 32 warm cases in reversed file order, with no retries.
Required committed-tree broad repetitions remain recorded in the report.

Candidate 5d86d283b3 passes both complete matching-container renderer
repetitions (197 cases each, no failures, skips or retry flakes). Its full unit
seed4101 passes 15,408 cases with seven existing skips and no unhandled errors.
Seed4102 finishes with 15,407 passes, one snapshot queue fixture failure and the
same seven skips, with no unhandled errors; this is not a passing repetition.
The subsequent thin/build/package/audit/native and selected CI jobs were not
started by that stopped pipeline.

Controlled reversed disk-cache completions reproduce the snapshot fixture's
invalid ordering precondition. Controlled settled misses and explicit teardown
repair the test without changing production queue behavior. All 20 cases pass
seeds4101/4102/4103 and another4102 run after restoring a temporary FIFO
negative control (80 passing executions). That FIFO control fails the unchanged
newest-first assertion as expected; its 19 filtered cases are not full-suite
skips. Final committed-head unit repetitions and remaining jobs are recorded
separately, retaining the earlier failure and exact source provenance.
