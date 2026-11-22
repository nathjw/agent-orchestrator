# Thin-client change ledger

This file is the maintenance record for future upstream merges. Entries below
must reference the commit that implements the described trim, not merely the
documentation commit. See [the plan](PLAN.md) for the intended milestones.

## Baseline

- Upstream: `v0.15.3` / `dec37bc994`.
- Private origin: `nathjw/agent-orchestrator`; public source retained as `upstream`.
- Implementation ledger: no trims applied when this file is first committed.

Subsequent entries will include implementing commit, affected paths, removed
behavior, reused upstream boundaries, tests, known limitations, and merge notes.

## Plan and account-free host transport

- Plan commit: `7651f5b3cc` (`docs: plan remote-only desktop thin client`), pushed
  before implementation.
- Implementing trim: `19506ff5d2` (`feat: add account-free thin client host connections`).
- Paths: `frontend/src/thin-client/hosts.ts` and its tests.
- Removes dependency on `remotes-main.ts`'s AO account requirement, account host
  directory, and local-daemon identity. Does not fabricate a Cloud session.
- Reuses upstream `remote-request`, `remote-registry`, `remotes-store`, and
  password-free renderer views. Preserves per-device token exchange, exact
  host identity/version checks, credential downgrade restrictions, and retry
  after spending a one-time pairing code.
- Validation: 6 new tests, plus existing request/registry/store/IPC suites;
  72 tests passed across 5 files.
- Merge note: review upstream changes to pairing, device token rollback/revoke
  behavior, registry lifecycle, and credential storage against this adapter.

## Separate remote-only application and privacy boundary

- Implementing trim: `0524c208b7` (`feat: build a remote-only desktop without a local daemon`).
- Dedicated entry points: `frontend/src/thin-client/main.ts`, `preload.ts`, and
  `renderer/`, with `forge.thin-client.config.ts`, `vite.thin.*.config.ts`, and
  `scripts/thin-client.mjs`. No upstream desktop main or preload is imported.
- A separate route tree contains home, new remote chat, and host-qualified
  project/session routes only. It lazily reuses upstream session/chat/terminal
  and board components, remote project creation, project settings, and remote
  agent configuration. Its own shell never offers a local execution target.
- The main process provides named, origin/frame-checked host/preference/copy/link
  IPC operations. No generic IPC, daemon controls, command execution, local file
  operations, editor launches, telemetry, Cloud sign-in, or updates are exposed.
- The renderer network filter admits only app assets and live token-bearing
  proxies. CSP, sandbox/context isolation, denied permissions/downloads, blocked
  popups/navigation, HTTP(S)-only external links, and packaging fuses constrain
  local authority. Embedded browser/automation is replaced by a disabled view.
- The centralized replacement manifest in `vite.thin.renderer.config.ts`
  replaces telemetry, error reporting, Cloud session/client hooks, and the
  browser panel at build time. Original source implementations/tests remain
  untouched for merging and normal upstream builds.
- Shared source seams: four small renderer guards/bridge adaptation in
  `api-client.ts`, `bridge.ts`, `useWorkspaceQuery.ts`, `useSettings.ts`; Forge's
  profile selector; and additive package scripts. The API guard rejects local
  calls even when an explicit API URL is provided. Global settings become local
  presentation defaults; explicit host settings still query the upstream daemon.
- Validation at this commit: frontend typecheck passed; 25 thin tests passed;
  initial Linux package built and archive contained only renderer/main/preload
  assets plus package metadata, with no daemon or agent runtime tree. Later
  validation updates below record real Electron and broader suite results.
- Merge notes: preserve all IPC/network/CSP boundaries and explicit host IDs;
  update reused component props and the replacement exports when upstream
  changes them. Never remove a guard merely because an old local flow fails in
  the thin build. Review any new default/unscoped HTTP calls as local capability
  regressions. See `SECURITY.md` for remaining authority and privacy scope.

## Completed browser-hook removal and artifact auditing

- Implementing commit: `abaf32d652` (`fix: finish browser ablation and verify thin client boundaries`).
- The native desktop check exposed two integration requirements hidden by the
  component-level mocks: shared sessions need `SessionTopbarProvider`, and the
  upstream `useBrowserView` hook accesses native browser events even when the
  browser panel is absent. The thin root now supplies the provider and the
  build replaces the browser hook with an inert model. Preload retains only
  inert browser close/overlay compatibility callbacks, with no browser IPC.
- `scripts/audit-thin.mjs` / `npm run thin:audit` inspects the actual archive:
  no execution runtime trees or native dependencies, no subprocess/cloud/update
  modules in main, no original telemetry/Sentry/Cloud/browser implementations in
  the renderer, and enforced frame/object CSP restrictions.
- Thin source was formatted for review without formatting upstream components.
  Root README and AGENTS now link this maintenance directory so future merges
  discover the private variant before following the normal upstream dev flow.
- Validation: typecheck and thin boundary tests pass; native pairing, remote
  project/chat rendering and chat send work without a local AO daemon. Final
  verification, including terminal I/O, is recorded in `VALIDATION.md`.

## Reproducible native smoke and final acceptance record

- Test/documentation commit: `faa89b476b` (`test: add native thin client smoke check and validation record`).
- Adds `scripts/smoke-thin-desktop.mjs` / `npm run thin:smoke`, which runs the
  real Electron thin client against a disposable authenticated host fixture,
  checks chat and terminal I/O plus negative local-access boundaries, and
  captures screenshots outside the repository. This adds no application
  capability or test-only bridge to the packaged client.
- The isolated lab was then checked out at this exact commit and the committed
  package, artifact audit, and native smoke commands all passed. Packaged fuse
  values were independently read and confirmed. Full details and gaps are in
  `VALIDATION.md`; no live ASB or native macOS/Windows acceptance is implied.

## Root install and run commands

- Implementing commit: `0a6a3ef32d` (`feat: add root install and run scripts for thin client`).
- Adds executable `install-thin-client.sh` and `run-thin-client.sh` at the root,
  keeping setup separate from the upstream build/start scripts.
- Install uses Node 24 on PATH or bootstraps pinned Node 24.22.3 from the official
  distribution after SHA-256 verification, under the thin client's build-tools
  directory. It installs locked shared UI/frontend dependencies with lifecycle
  scripts disabled, runs thin tests and typecheck, then packages/audits AO Remote.
  It never builds the daemon, runs upstream prepackage, publishes, or launches UI.
- Run executes only the platform-specific thin package, needs no Node/npm, and
  gives a build instruction when missing. Its data directory comes from the
  dedicated absolute `AO_THIN_DATA_DIR` or `~/.ao/thin-client`, replacing inherited
  upstream `AO_DATA_DIR`. It preserves arguments, signals and exit status.
- Validation: a complete Linux x64 install with Node initially absent from PATH
  passed bootstrap, 25 thin tests, typecheck, packaging and archive audit using
  scratch data. Additional isolated checks cover launcher paths/arguments with
  spaces, missing builds, data isolation/overrides, failure propagation, and
  rejection/cleanup of a mismatched Node download checksum.
- Merge note: retain the `thin:*` pipeline and explicit data boundary. Review the
  pinned build-time Node version if upstream changes its supported toolchain;
  the native package path must stay consistent with `forge.thin-client.config.ts`.

## Linux sandbox startup and smoke-test correction

- Implementing commit: `77cfe2665f` (`fix: preserve Linux sandboxing when launching thin client`).
- The user's root-script launch exposed Ubuntu's restricted user namespaces and
  the unprivileged bundled `chrome-sandbox`. The shared setup script at
  `scripts/prepare-thin-sandbox.sh` reuses only an executable root-owned mode-4755
  helper from the installed Chrome/Chromium paths, linking it into ignored build
  output. Root install/run, thin development, and smoke paths use that setup.
  No daemon or upstream desktop entry point changed.
- The environment override alone could not work because Chromium selects its
  adjacent helper first. Launches clear `CHROME_DEVEL_SANDBOX`, whose empty value
  disables setuid sandboxing. The thin main forces global sandboxing and refuses
  explicit sandbox-disabling switches. The setup requests no privilege and
  changes no system policy; Chromium still requires a working sandbox.
- The earlier Playwright smoke implicitly injected `--no-sandbox`. The corrected
  check sets `chromiumSandbox: true`, rejects that argument, and checks Linux
  renderer PID namespace, seccomp and no-new-privileges state. Only the smoke's
  fake credentials use the basic password store, avoiding desktop keyring prompts.
  No test credential-store override is added to the real launcher.
- Validation: 29 thin tests, frontend typecheck, Linux packaging/audit, corrected
  native fixture smoke and a separate packaged-root-launch process check pass.
  See `VALIDATION.md` for exact evidence and continuing platform/ASB/suite gaps.
- Merge note: preserve the central Linux setup across all thin launch paths;
  review Chromium helper ABI and system helper locations when Electron changes.
  Keep explicit OS sandbox checks in future native tests. The symlink is local
  build output, not an included setuid binary or a portable distribution artifact.

## Original desktop navigation and branding

- Implementing commit: `09d09ef0b7` (`feat: restore upstream navigation and branding in thin desktop`).
- The owner requested the original sidebar's appearance and original app title
  and icon. The plain custom sidebar is replaced by a thin composition using
  upstream's `TitlebarNav`, `AOMascot`, `ui/sidebar`, `RemoteHostsSection`,
  `ProjectIcon`, `NavRowHighlight`, resize hook and resize handle.
- Original row styles/`SidebarTopNavRow` and session status/marker presentation
  moved from `components/Sidebar.tsx` to `SidebarNavigation.tsx` and
  `SidebarSessionStatus.tsx`. The original sidebar imports the same pieces and
  retains its public `SessionStatusDot` export. Its behavior stays covered by
  the existing tests. This small extraction avoids importing the full sidebar's
  Cloud/account/updater/local-execution dependencies into the thin app.
- `thin-client/renderer/Sidebar.tsx` supplies remote-only Projects/Sessions,
  active-row highlighting, disclosure, host choice, search over loaded lists,
  and Remote hosts/Agents/Appearance footer rows. All project/session callbacks
  retain host IDs, including when hosts share project/session IDs. Unscoped
  projects and cached data for an unauthorized host do not appear. Local paths,
  Cloud accounts, updates and other excluded actions are absent.
- The HTML/visible brand reads `Orchestrator`; Electron's app/window name follows
  upstream's `Orchestrator.inc`. Packaging and runtime use the original assets,
  including the macOS app icon catalog. The private executable/bundle identity
  and thin data directory are retained, so branding does not select upstream
  desktop data. No native permissions, executable runtime, or IPC was added.
- Artifact auditing now rejects the original full sidebar and verifies that the
  packaged icon bytes match `assets/icon.png`. Native smoke additionally checks
  branding, search, active rows, collapse, resize/reset, footer navigation and
  dark mode alongside the previous remote chat/terminal/security checks.
- Validation: 34 thin tests, 305 existing navigation/presentation tests, frontend
  typecheck, Linux packaging/audit and real sandboxed Electron review pass. The
  existing live-ASB, full-suite and native macOS/Windows gaps still apply.
- Merge note: review the two extracted presentation files when resolving
  upstream edits inside the old sidebar. Preserve the re-export for existing
  consumers, explicit remote callbacks, artifact exclusion and original assets.
  Do not switch the thin entry point back to the full upstream shell to get a
  new visual change; reuse its presentation without its extra authority.

## Restore project agents, defaults, model policy and interface diagnosis

- Implementing commits: `136737dd6f` (`feat: restore remote project agent settings and defaults`)
  and `32d8cb35e2` (`fix: honor remote terminal defaults and verify agent settings`).
- The thin shell previously exposed only the General page of
  `ProjectSettingsForm`. It now uses the upstream modal presentation and exposes
  General and Agents, restoring each role's harness/model/effort/approval
  controls. `ProjectSettingsDialog.tsx` is extracted from `SettingsDialog.tsx`;
  the original dialog wraps the same component with its existing save status.
  Portal ownership, outside-click behavior, focus restoration and popup handling
  remain shared. Only `LocalAgentPicker` is additionally exported from the
  original form for reuse; its runtime behavior is unchanged.
- `thin-client/renderer/ProjectSettings.tsx` supplies remote-only navigation and
  save-state handling. Project drafts stay mounted while sections change or
  host harness-recovery settings cover the dialog. No local-only settings tabs
  or new Electron IPC are exposed.
- Global **Agents** becomes **Harnesses**; project settings retain **Agents**.
  `ProjectDefaults.tsx` reuses `ProjectSettingsEditor` and its remote pickers.
  `project-defaults.ts` stores nonsecret templates by host ID in the isolated
  profile. Creation copies role model/effort/approval settings, reviewers and
  review policy into the remote config, matching tuning to the selected
  harness. Optional `agentDefaults`/`initialAgents` props in the original creation
  flow/sheet preselect saved harness choices and preserve explicit user choices.
  The daemon has no project-template preference API; these desktop templates do
  not change CLI/other-client defaults.
- Live diagnosis confirmed an unset project orchestrator model falling back to
  disabled GLM. Thin-only preparation now reads host settings/catalogs, resolves
  enabled runnable choices and updates remote role config before new starts.
  Empty enabled catalogs fail closed; approvals and unrelated project config
  remain intact. Incompatible effort is cleared only when the new model
  explicitly reports its supported levels; unknown effort support preserves an
  explicit effort. Shared `spawn-orchestrator.ts` invokes this preparation only
  under the thin build flag and with a remote host. The new-project path reuses
  `openRemoteOrchestrator` instead of bypassing it with a bare POST.
- Host-owned default interface updates now accept `hostId` in
  `useUpdateSessionInterface` and invalidate only that host's settings. Thin new
  task preparation reads the target host's preference, opens the original chat
  page or the upstream `NewTaskDialog`/`TaskComposer`, and retains explicit host
  scope. The dialog's project filter now accepts remote projects when a host is
  supplied; its ordinary upstream Cloud flow is preserved.
- The ASB host explicitly refuses running `opencode-v2` Chat/TUI handoff with
  `INTERFACE_HANDOFF_UNSUPPORTED`. The chat-to-terminal disabled reason no longer
  incorrectly says terminal-to-chat. A UI bypass would not enable a transition
  the daemon refuses. The tested DeepSeek catalog also reports no effort levels;
  the UI explains why effort choices depend on harness/model support. Both
  capabilities require upstream host support; no daemon changes were made.
- Validation: 558 tests across 18 files plus 17 orchestrator-spawn tests across
  2 files (575 relevant tests), typecheck, Linux package/audit,
  fixture native settings/defaults/effort/approval/terminal-default checks and live
  ASB settings/model-selection checks pass. The disposable ASB project/session
  was removed and the diagnostic device revoked. A live test reply did not run
  because its controller stayed stopped; see `VALIDATION.md` for this exact gap.
- Merge note: reconcile upstream modal changes in the extracted shared dialog;
  retain its wrapper contract. Review creation-sheet props, scoped settings
  mutation/cache keys, thin-only spawn preflight and the remote task-dialog
  filter. Preserve host namespaces, original validation and unsupported-capability
  errors. Migrate desktop templates only when upstream supplies a suitable
  host-owned API; do not silently treat these preferences as daemon defaults.

## Save project defaults before leaving the page

- Implementing commit: `04198a573d` (`fix: save thin project defaults before navigation`).
- The upstream editor debounces autosave for 650 ms. The thin shell now receives
  its save state, submits pending edits before navigation, and waits for a
  successful save before switching host, page, project or session. Failed saves
  remain visible. Keyboard new-task requests use the same guard.
- The native regression check selects effort and immediately leaves Project
  defaults, verifies the persisted template, then reopens the page. It waits for
  the upstream option menu's closing animation before clicking Back; that menu
  intentionally swallows outside clicks while it closes.
- Validation: the 41 thin tests, frontend typecheck, Linux packaging, artifact
  audit and expanded native smoke pass. The native run also retains the original
  settings, effort/approval, terminal-default, chat, terminal and OS sandbox
  checks, with no renderer exceptions.
- Merge note: preserve `ProjectSettingsEditor`'s save-state/submit contract when
  updating it upstream. Keep this navigation guard in the additive thin shell;
  no daemon or original editor implementation changed for this fix.

## Installed harnesses first, with a quiet built-in entry

- Implementing commit: `d4d6391f67` (`feat: prioritize installed remote harnesses in thin client`).
- The additive `thin-client/renderer/Harnesses.tsx` wraps the original harness
  manager. The default list includes only external harnesses whose host snapshot
  reports `installed`; authentication problems do not hide installed harnesses.
  Unknown/uninstalled entries and Unreal Agent appear through **Show all
  harnesses**. The view preference is remembered in this desktop profile under
  `ao.thin.harnesses.show-all`, independently of daemon settings.
- Unreal Agent is compiled into the upstream daemon: its binary resolver returns
  the daemon executable. The desktop does not falsify that installation snapshot.
  Its optional row instead appears last, with a muted icon/name and **Built into
  host** label, replacing login/update attention marks. Its explicitly opened
  account/models/health pages retain their original behavior.
- Shared seam: `LocalHarnessContent` accepts optional `filterAgent` and
  `quietAgents` presentation props. Ordinary upstream callers omit them and keep
  their existing catalogue, ordering and status UI. Selected rows, explicit
  recovery targets, active install jobs and authentication workflows bypass the
  filter. The thin shell also forwards focus/login/diagnostic requests to keep
  project setup recovery working when the target is hidden by default.
- Validation: 214 tests across 11 files pass, including 45 thin tests and the
  original ordinary/remote/Cloud harness settings and description suites.
  Typecheck, Linux packaging, archive audit and the real Electron fixture check
  pass. Native screenshots of the default and full catalogues were inspected;
  preference persistence, neutral Unreal status and all previous sandbox and
  session checks pass without renderer errors.
- Merge note: retain the optional list props and recovery/active-job exceptions
  when updating the upstream manager. Keep the filtering and remembered choice
  in the thin wrapper. Revisit the explicit Unreal classification if upstream
  stops embedding it or adds built-in metadata; avoid changing daemon inventory
  or treating a display filter as a harness execution restriction.
