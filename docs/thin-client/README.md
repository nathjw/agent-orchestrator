# Private desktop thin client

This is the entry point for maintaining the private remote-only desktop variant.
Read this directory before changing or merging the thin client.

The desktop keeps upstream's **Orchestrator** title, mascot and app icon. Its
internal `ao-remote` executable/package identity and isolated data directory stay
distinct from the full upstream desktop.

- [Implementation plan](PLAN.md): intended behavior, implementation boundaries,
  and validation milestones.
- [Change ledger](CHANGES.md): what was trimmed, why, the implementing commits,
  and what to preserve when merging upstream.
- [Privacy and security boundary](SECURITY.md): removed capabilities, enforcement,
  remaining authority, and the audit required after an upstream merge.
- [Validation record](VALIDATION.md): repeatable checks, native desktop evidence,
  intentional omissions, and exact test/platform gaps.
- [Private test builds](TEST-BUILDS.md): PR and manual builds of thin desktops
  for Linux, Windows and macOS alongside the complete private remote daemon.
- [Private daemon deployment](DAEMON.md): the authorized extension for building
  and deploying the fork daemon into ASB or a separately managed same-host
  service, followed by effort and thinking support.
- [Docker bundle builds](CONTAINER-BUILD.md): complete daemon/ACP/tmux builds for
  fresh hosts, using the root build/deploy scripts on Linux, macOS and Windows.
- [Private daemon security profile](DAEMON-SECURITY.md): compile-time exclusions,
  remaining agent authority and upstream merge checks.
- [OpenCode/DSH forks and interface switching](FORK-HANDOFF.md): native provider
  contracts, experimental evidence, limitations and upstream merge seams.
- [Independent task agents](TASK-AGENTS.md): shared-checkout subtabs, archive/restore,
  reversible locking, retained history and merge seams for project tasks and
  standalone sessions.
- [Host process cleanup](PROCESS-LIFECYCLE.md): turn completion, reviewer retirement,
  idle hibernation, archive shutdown and retained conversation history.
- [Deterministic completion messages](DETERMINISTIC-MESSAGING.md): explicit caller
  notification choices, correlated work outcomes and durable queued wakeups.
- [Messaging refinement and evaluation](MESSAGING-EVAL.md): quiet progress,
  exact request results, saved joins and automatic final assignment reporting.
- [Reports and remote artifacts](REPORTS-AND-ARTIFACTS.md): TLDR workflow diagnosis,
  prompt/final-result delivery, artifact actions and upstream merge seams.
- [Artifact discovery and Chat controls](ARTIFACTS-AND-CHAT-POLISH.md): grouped artifact libraries,
  session-owned DSH writes, thinking controls, stop-first handoff and isolated remote renders.
- [Adversarial review panels](MULTI-REVIEW.md): optional independent reviewers,
  saved per-reviewer tuning and a durable barrier before the main review publishes.
- [Project work queues](WORK-QUEUE.md): daemon-scheduled parallel lanes, saved
  agent settings, deterministic startup, safe stop/resume and optional PR merging.
- [Bounded failure recovery](FAILURE-RECOVERY.md): daemon-owned retry limits,
  human-only manual-intervention notices and blocked diagnostic follow-ups.
- [Queue workflow follow-through](QUEUE-FOLLOW-THROUGH.md): publishing context,
  scoped supervision tools and durable Needs attention notices.
- [Sandbox-compatible CLI transport](AGENT-CLI-TRANSPORT.md): normal `ao` commands
  for Codex, Claude Code, OpenCode and dsh; replaces the queue MCP workarounds.
- [General agent presets](GENERAL-AGENTS.md): named global defaults, project
  overrides and CLI discovery/spawning.
- [Chat goals](GOALS.md): provider-reported objectives, status and usage, with
  exact Codex, Claude Code, dsh and OpenCode transport coverage.
- [Claude Chat session cost](SESSION-COST.md): existing status-line pricing,
  host-owned estimates, subscription separation and coverage warnings.
- [Consistent context and timeline](CONTEXT-TIMELINE.md): native requests, raw/parsed
  inspection, thinking, semantic types and exact provider coverage.
- [Remote inspection and controls](INSPECTION-AND-CONTROL.md): current goal for
  context/timeline views, board usage, stop controls, browsing and related fixes.
- [Live cost and worktree review](LIVE-COST-AND-WORKTREE-REVIEW.md): in-flight
  Claude estimates, task-agent file actions, confined linked-worktree diffs,
  compact artifact text, aligned chat columns and steer-versus-queue guidance.
- [Cooperative checkpoint pauses](COOPERATIVE-PAUSES.md): correlated request, lead acknowledgement, confirmed pause and explicit resume with compact Chat notices.
- [Readable Chat posts](CHAT-POSTS.md): named senders, contextual outcomes,
  response excerpts, progress, reports and queue notices with details on demand.
- [Dependency security refresh](DEPENDENCIES.md): upgraded desktop/daemon tooling,
  clean in-scope audits, compatibility pins and the prepared ASB bundle.

## Local commands

From the repository root:

```bash
./install-thin-client.sh
./run-thin-client.sh
```

To update the separately managed local daemon, use `./deploy-local-daemon.sh`.
It builds this working directory, backs up the existing local host and verifies
the restarted service. `--bundle /path/to/bundle.tar.gz` installs a complete
checksummed bundle without a build toolchain. This requires an existing Linux
x64 local-host service; see [local daemon deployment](DAEMON.md#daemon-on-the-desktops-host).

The installer uses Node 24 on PATH or downloads a checksum-verified Node 24.22.3
under `~/.ao/thin-client/build-tools`. It installs the locked frontend/shared UI
dependencies without dependency lifecycle scripts, runs the thin tests and
frontend typecheck, then packages and audits the thin app in `frontend/out`.
It requires Git and, when bootstrapping Node, curl, tar and a SHA-256 utility.
It does not need Go, sudo, or a local AO daemon. Run it again after source updates.

The launcher needs no Node/npm and works from any current directory. It launches
only that checkout's packaged thin client and reports how to build if it is
missing. Both scripts support Linux/macOS on x64/arm64; Linux x64 is verified.
Keep the generated application directory together, and retain its checkout path.

On Windows, use the PowerShell 7.4+ (`pwsh`) equivalents:

```powershell
.\install-thin-client.ps1
.\run-thin-client.ps1
```

They behave like the shell scripts. When Node 24 is missing, the installer
downloads the checksum-verified `win-<arch>` zip. It also overrides any `os`/`cpu`
setting in a user `.npmrc` for its own npm calls, because such a setting would
install another platform's native build tools. There is no sandbox preparation
step. The launcher waits for the app and returns its exit code. Both scripts
restore the caller's environment variables. If script execution is blocked,
run `pwsh -ExecutionPolicy Bypass -File .\install-thin-client.ps1`. Windows
x64 install, package, audit and launch are verified.

Use `AO_THIN_DATA_DIR=/absolute/path` with either root script for an explicit
alternative data/build-tools directory. The launcher deliberately replaces any
inherited `AO_DATA_DIR`, keeping the full upstream app's data separate.

### Linux sandbox

Linux needs either permitted user namespaces or a configured Chromium setuid
helper. Ubuntu's AppArmor policy can deny user namespaces to an unpackaged app.
The installer and launcher reuse an already installed Chrome/Chromium helper
when it is executable, owned by root, and has mode `4755`. They replace only the
generated app directory's `chrome-sandbox` with a symlink to the system helper.
The same setup runs before `thin:dev` and `thin:smoke`.

This requires no sudo or password and changes no system files or kernel policy.
It does not make a checkout-owned binary setuid. Keep the system browser updated;
the symlink follows its installed helper. Re-run the launcher after rebuilding
or moving the application. An inherited `CHROME_DEVEL_SANDBOX` is cleared because
an empty value disables the setuid sandbox, and Chromium prefers its adjacent
helper over a nonempty environment override.

If no configured system helper exists, Electron attempts its normal namespace
sandbox. If local policy denies that too, launch stops. An administrator would
then need to configure an app-specific AppArmor policy or a trusted sandbox
helper; the scripts do not perform privileged setup. See
[Chromium's AppArmor guidance](https://chromium.googlesource.com/chromium/src/+/main/docs/security/apparmor-userns-restrictions.md).
The thin app refuses `--no-sandbox` and the explicit GPU/seccomp/setuid sandbox
disabling flags.

The regular app may separately ask to unlock the desktop keyring for stored host
credentials. Automated smoke checks use only disposable fixture credentials and
Linux's basic password store to avoid that dialog; the real launcher retains the
OS credential-store default.

### Development commands

Use Node 24. Install the pinned dependencies with `npm ci` in `frontend` and
`packages/product-ui` (TypeScript resolves shared UI imports from that package).
From `frontend`:

```bash
npm run thin:dev       # Real Electron thin client; no daemon build or startup
npm run thin:test      # Thin host, capability, and security regression tests
npm run typecheck      # Existing frontend TypeScript check, including thin code
npm run thin:build     # Production renderer only
npm run thin:package   # Local Electron package; no publish or upstream prepackage
npm run thin:audit     # Inspect the packaged archive for excluded capabilities
npm run thin:smoke     # Real Electron UI/HTTP/WebSocket smoke test with scratch data
```

`npm test` remains the normal upstream frontend suite. The normal upstream
`npm run dev` / `npm run package` commands are retained for comparing upstream
behavior; they are not the thin client and still build/run local execution.

The thin package uses its own app identity, a small Electron main/preload, and
only the renderer assets. It deliberately retains source dependencies for
upstream comparisons, while excluding their unused runtime bundles from the
application. The Linux executable is
`frontend/out/ao-remote-linux-x64/ao-remote` after packaging.

Default thin state: `~/.ao/thin-client`, with Chromium state beneath `electron`.
For an isolated test, pass an absolute scratch `AO_DATA_DIR`, for example
`AO_DATA_DIR=/tmp/ao-thin-test npm run thin:dev` from an isolated worktree.

Run `thin:smoke` after packaging in an isolated worktree with a working display
and the pinned Electron binary installed. The script launches that Electron
runtime against the production main/preload/renderer bundles, creates its own
temporary AO data directory and authenticated HTTP/WebSocket fixture, tests
pairing, project navigation, chat read/send, terminal output/input and rejected
unrelated localhost access, then closes its app and fixture servers. It prints
the temporary screenshot evidence directory. It never contacts a real ASB host
or reads the user's AO credentials. If install scripts skipped Electron's binary,
run `node node_modules/electron/install.js` in that worktree before this check.

On this host `/tmp` is memory backed and ASB reserves 20 GiB. Use a disk-backed
isolated lab for large dependency installs and run full frontend tests and
packaging sequentially with a limited test worker count; concurrent runs have
OOM-killed the sandbox VM. Keep the
lab's dependencies independent and remove its scratch outputs after verification.

## Navigation and upstream UI reuse

Mouse Back, keyboard Back and the sidebar Back button dismiss the topmost
temporary view before returning through page history. This includes image,
Markdown and HTML previews, maximized Files/Browser panes, work-item details,
inspection and host settings panels. Closing with X, Escape or a view's own Back control
leaves no extra page-history step. Busy editors and settings saves retain their
existing close guards. Forward continues through page history; it does not
reopen dismissed dialogs.
Keyboard Back uses `Cmd+[` on macOS and `Alt+Left` on Windows/Linux, with exact
modifiers. macOS `Option+Left` retains native word navigation in editable fields.

The thin sidebar uses upstream's titlebar/mascot, sidebar provider and controls,
host connection indicators, project icons, row highlights, and session status
indicators. Every saved host has a visible heading with a Sessions section and
its projects as direct children. The host chevron collapses all of these together;
Sessions and individual project chevrons remain independent, and their choices
survive collapsing the host. Clicking the host name selects it for host-scoped
actions. Each host heading's **⋮** menu opens **New project**, Project
defaults, Work item defaults, Session defaults, Archive, and Harnesses for that
host, including when another host's project or session is open. The menu remains
available while its host is collapsed or offline; project creation requires a
connected host. Hosts without projects show **+ Add project** after Sessions.
Both creation entry points use that host's project defaults; filtering existing
projects does not show the empty-host shortcut. Both actions stay disabled while
project setup is registering or initializing, retaining that host’s error/retry
and cloned-checkout recovery. Search temporarily reveals matches in
collapsed hosts/projects and restores their expansion choices when cleared.
Opening a session reveals its owning host and project. Offline hosts retain
connection/retry status and allowed cached rows; password-rejected hosts hide
cached rows. The sidebar keeps search within loaded remote lists, project
creation/settings, new sessions, host settings menus and the Settings footer.
The host menu's **Work item defaults** page edits a separate, host-scoped
launch template on this desktop. New projects copy that template into their
remote project config. **Project settings → Work items** edits the project's
copy, including the lead, interface, named task agents, reviewer, Automatic
review and Auto merge. The New work item dialog starts with those defaults;
explicit off choices are retained. Later edits affect new projects or new items
only, respectively. Saved items and open navigation drafts keep their settings.
These controls require a daemon advertising work-item default support; older
hosts show an update message and cannot silently discard a saved template.

The **Settings** footer opens a dialog with **Appearance** and **Remote hosts**
sections. Appearance controls apply across this desktop; Remote hosts manages
saved host connections. With no saved hosts, **Add remote host** opens that
dialog directly to Remote hosts. Closing Settings returns to the current page.
Resize uses the upstream control. Collapsing leaves a 48px rail with Expand,
Notifications, Back and Forward stacked vertically.

**Notifications** is the first sidebar item, replacing the general New session
shortcut. It stays available across boards, queues, archives and host settings,
and as a bell in the collapsed rail. The drawer combines connected remote hosts;
ordinary page headers no longer repeat its bell. Fullscreen panes keep an in-pane
bell and inbox because they cover the sidebar. General and project sessions
retain their own creation controls.

Routine unread updates show a plain count. Unread input requests, merge decisions,
review change requests and work-item startup failures emphasize the single-line
label and give the bell and count warm amber colours, with a soft glow and gentle
pulse around the icon. The thin unread snapshot follows each host’s unread
pages, so older decisions retain the cue. Resolved or acknowledged notices become
quiet; inbox load failures use a glowing alert icon until recovery, with details
in the tooltip and accessible label. Failed
snapshots retry even while SSE is connected; healthy streams stop that polling.
Reduced-motion preferences disable the pulse. Opening the drawer acknowledges visible notices
on their owning hosts; session and queue links respect pending settings saves and
close host panels, while individual clearing and Clear all retain host ownership.
The thin desktop has no local inbox or native OS notifications.

`SidebarNavigation.tsx` and `SidebarSessionStatus.tsx` hold presentation extracted
from the original `components/Sidebar.tsx`; both desktops use those same pieces.
The thin build deliberately excludes that original full sidebar, which owns
Cloud/account, updater and local-execution actions. When upstream changes these
rows or status indicators, reconcile the shared presentation files as well as
the original sidebar. See implementing commit `09d09ef0b7` in the change ledger.

## Agent favourites

Model stars and their saved effort, fast and thinking settings belong to the
host where they were starred. The chat input, new-session picker and harness
switcher show that host's favourites, independently of the other connected
hosts. They survive reconnecting and desktop restarts in this desktop profile.

The previous shared list did not record a host. It stays preserved in storage,
but remote hosts start with an empty list: star the models again on each host
to save the right configuration there.

## Project agents and defaults

Open a project's **⋮ → Project settings → Agents**. This uses the original
upstream General/Agents dialog and editor: change the worker, orchestrator and
reviewer harnesses, models, supported effort levels and approval policies. These
are settings on the selected ASB host. Upstream's save, validation and
orchestrator-replacement behavior is retained.

The host menu calls the sandbox-wide agent management page **Harnesses**;
project role configuration stays **Agents**. Harnesses initially shows installed
external harnesses, including those needing login. **Show all harnesses** reveals
uninstalled/unknown external entries; this desktop remembers the choice.
Unreal Agent is excluded from this desktop's pickers and the private local daemon
profile. Historical Unreal sessions retain their labels. This supersedes the
initial quiet built-in row used with the unmodified upstream daemon.

DSH uses ASB's shared persistent global configuration: `~/.dsh` points to
`/data/.config/harness/dsh`. Its root patch supplies local models to Web, ACP
Chat and the headless Terminal runner; the Web profile retains UI-specific
settings. ASB's `agent` profile enables this through `globalAgents.dsh` and a
reference to the single DSH harness seed. The private daemon also tracks edits
to the shared patch and home `.env` when invalidating its model catalog. See
[rollout and backup details](DAEMON.md#dsh-shared-home-rollout).

**Project defaults** provides the
same role controls for future projects. These templates are stored per host in
this desktop's isolated profile and copied into the remote project's actual
configuration when it is created. Other clients/CLI do not inherit this desktop
template: the upstream daemon exposes no project-template preference API.
Selecting a different harness during creation does not inherit another harness's
saved model/effort tuning.

The **General agents** list on that page is daemon-owned instead: add named
presets such as Deepseek and Claude with explicit harness, model, effort and
approvals. Projects inherit the host's list until **Customize** is
selected in project Agents settings. **Use project defaults** removes the project
override; removing every entry from a customized list deliberately leaves it
empty. Existing running agents and the automatic reviewer flow stay unchanged.
`ao agent-preset list/get` discovers effective settings; `ao spawn --preset NAME`
and `ao task-agent create TASK_ID --preset NAME` apply them with the normal
explicit notification choice. See [the design and CLI contract](GENERAL-AGENTS.md).

The default session interface on that page is an upstream, host-owned setting.
New tasks and general sessions open the upstream start page for either default.
Its **Start in → Chat UI / Terminal UI** picker overrides the interface for this
launch, keeping the prompt and agent settings. This does not change the saved default. Unsupported interfaces
are disabled, and an uncertain launch retry retains its original interface.
Current sessions keep their interface.

Automatic project/task/orchestrator preparation resolves model defaults against
the owning host's disabled-model list and runnable catalog. It persists an
enabled choice in the remote role configuration before starting, preserving
approval policy and supported/unknown effort settings. With no enabled runnable
model, preparation stops. Existing running sessions retain their historical model.

## Sessions, starter prompts and archiving

**⋮ → Session defaults** beside a host configures the harness, model, published
model effort and approvals for new general sessions on the selected host. It
reuses the upstream agent settings controls and validation. These nonsecret
preferences belong to this desktop and are scoped by verified host ID; project
sessions keep their project's role settings. The interface selector is the same
host-owned preference shown on Project defaults. Changes to agent defaults save
on navigation using the existing settings editor's save guard.

The start page shows the inherited approval policy and lets you change
it for that launch. OpenCode 2's native UI may label its approval state **Auto**
even when AO starts it with Bypass: the bypass launch uses
`--dangerously-skip-permissions` plus an allow-all rule on AO's selected agent.
The native mode label alone does not distinguish that policy from ordinary Auto.

The **+ beside Sessions** starts a general session on that host, including when
its Sessions list is empty. It does not inherit the selected project.

The Sessions **Artifacts** row is indented with its general sessions and hides
when Sessions is collapsed. Host, Sessions, Projects and project collapse choices
are saved in this desktop profile across reloads and app restarts. Search reveals
matches temporarily; navigating to a different session or project opens its
ancestors. Reloading the current route preserves saved collapse choices.

The **Starter prompts** section on Session defaults edits the suggestions under
“What do you want to work on?” across hosts in this desktop. Each row has a
short label and the text it puts into the composer. Edits save immediately;
blank rows stay hidden, removing all rows hides the suggestions, and **Restore
default prompts** restores upstream suggestions. Clicking a suggestion fills
the composer without sending it. The heading stays unchanged.

Use a project's **⋮ → Archive project** (or **Archive workspace**) to remove it
from the active sidebar. Confirmation identifies the host and active-session
consequences. This uses upstream's authenticated project DELETE, including its
safe worktree cleanup, optimistic navigation and error rollback. It stops the
project's sessions and preserves original repositories and durable history;
it is not permanent deletion of source files or history.

Open a host's **⋮ → Archive** to list and restore archived projects/workspaces
on the selected host. Restore preserves their stored configuration and repository
associations. Existing sessions remain archived and can be restored separately;
configured project automation may run again. Missing original folders are flagged
explicitly. A competing active registration for the same path blocks restoration.
The project archive API requires the current private daemon bundle.

**Browse archived sessions**, or a project's **⋮ → Archived sessions**, opens the
upstream searchable archive browser. It can read history and restore tasks/general
sessions on their owning host. Restore the project first if its registration is
archived. Native provider history and retention still determine resume availability;
the upstream unavailable-restore explanation remains authoritative.

The **New work item** editor keeps its prompt, lane and launch settings when
navigating elsewhere. Returning to that project's **Work queue** reopens the
draft. Drafts are separate for each host/project and live only in this running
desktop; reloading or quitting clears them. **Cancel**, the close button and
Escape discard the draft. A successful **Add to queue** clears it; a failed
submission retains the same draft and retry identity. Pending submission keeps the
form locked across navigation until the response arrives. Failures unlock it
and remain visible after returning, so retry cannot silently replace unsent edits.

Project children show **Board**, **Work queue**, **Artifacts**, then **Orchestrator** with
the AO mascot icon. **Board** opens the project board; clicking the project name
does nothing. The project chevron still expands or collapses its children.
Tasks follow the Board's status order: Building, Validating,
In review, Ready. Within a status, the most recently active task comes first,
using the agent activity timestamp and falling back to the session update time.
Pins do not override this order. Task circles use the Board's status colors,
including its needs-attention and merged overrides, and pulse while working.
Ready-to-merge tasks stay active. Merged tasks sit under **Completed (N)**,
initially collapsed, including pinned tasks; a task still working or waiting for
input stays active. Searching or opening a completed task reveals it. This
grouping changes presentation while preserving session lifecycle state.

**Settings → Appearance → Chat width** provides Normal (48rem), Wide (64rem), Wider (80rem),
and Full width. Full width is the default when no preference is saved; existing
saved choices are retained. It changes both transcript and actual input box and
persists across sessions/hosts in this desktop. The transcript reserves a gutter
for its interactive quick-jump rail at every width. The shared start page uses
the same width for Chat and Terminal, centred within the main content area;
there is no creation-dialog overlay covering the sidebar. Chat itself
has no width control.

The start-page input grows with its text into the remaining vertical space,
keeping its heading, settings and launch controls visible. Active-chat inputs
grow to 20rem (320px at the default scale), twice the previous 10rem limit,
then scroll internally. Clearing a draft returns the input to its compact height.

The thin client displays project orchestrators as **Orchestrator** while retaining
their IDs and stored names. Context usage shows actual abbreviated values such as
**156k of 1M** beside the meter. Exact values and percentage remain in the tooltip;
when the provider supplies no window size, the readout shows the used count.

The task inspector and board group GitHub PRs by their native **Stack #** and
show layers in merge order, starting at the base. Merged layers retain their
positions. Dependencies outside the task remain visible and are labelled in
the inspector. A task can show several stacks alongside **Other PRs**; repository
names distinguish stacks across repositories. Stack and layer links open on
GitHub.
This uses the paired host's existing stack API. Reference-only PRs join a known
stack when a tracked layer identifies it; otherwise they stay under Other PRs.
Missing or unavailable stack data never hides a linked PR.
Board stack reads run at most every five minutes; the open inspector refreshes
every minute. One complete read covers the task's known layers in that stack.
Comment counts and reviewer avatars remain visible for stacked and other PRs.

Chat web links open in the desktop's external browser by default, including
keyboard activation, middle clicks and links in hover previews. Use the link's
context menu **Open in Orchestrator Browser** to explicitly open the remote
Browser panel. File, session and artifact links retain their existing navigation;
remote host-local addresses remain unavailable on the desktop.

Click a Chat image to open a maximised viewer filling the app window. Close it
with **X** or **Escape**. **Left/Right arrow keys** and the header's previous/next
buttons move through the rendered conversation images in order; the counter
shows your position, and navigation stops at each end. Closing returns focus to
the clicked thumbnail. Each transcript has its own gallery. Images in earlier
unloaded or unmounted history are outside the current set; reopen the viewer
after bringing them into the transcript. Images arriving while it is open join
the next opening. Linked images keep their link action.

A Chat HTML preview's **Expand preview** fills the app window, including the
sidebar area. **Reduce preview** or **Escape** returns it inline; Escape also
works while a control inside the sandboxed page has focus. Expanding and reducing
keep the same page mounted, preserving its interactive state.

The file/artifact viewer reads `.html` and `.htm` artifacts without a preview
file-size rejection. Documents up to 1 MiB and 25,000 lines use the normal source
view. Larger or denser files open as read-only 64 KiB source sections with
**Previous section** and **Next section** controls. Sections stay on the owning
host's authenticated file route and update when the open file refreshes. Hover
cards read and parse only a 64 KiB excerpt. Other text previews and the existing
edit limit are unchanged.

An orchestrator's **⋮ → Remind orchestrator** resends its current core instructions
to the same conversation, including after `/compact`. **Reset orchestrator…**
confirms replacement with a fresh session seeded from the project's configured
agent and standard startup instructions; previous conversation history is retained.
Chat rejects `/new` and `/clear`; Terminal retains its native commands. Reminders
require the updated private daemon. See [context controls](ORCHESTRATOR-CONTEXT.md).

A Chat session's **⋮ → Switch to another agent** offers the same explicit switch
flow as Terminal, alongside the existing composer's pending-agent selection.
The target uses the matching project role's valid settings, or a runnable,
enabled model and its published effort options. General sessions use their
matching Session defaults. Target settings finish loading before Switch/send
is enabled. A busy agent must finish its turn or handoff before switching again.

Switch failures stay visible until dismissed, with the daemon's message and
expandable **Error details** containing the available error code, request ID
and failure details. The pending choice remains available to retry or cancel.
The private daemon also secures its own state directory at `0700` on startup so
Codex can safely initialize its account store on ASB; it does not relax Codex's
credential safety checks. See [the workflow plan](SESSION-WORKFLOWS.md) and
[the implementing commits](CHANGES.md).

Two upstream host capabilities matter:

- `opencode-v2` currently reports `INTERFACE_HANDOFF_UNSUPPORTED` on the tested
  ASB host: it has not declared compatible Chat/TUI identities. The desktop
  preserves that refusal and shows its reason. A reviewer that already started
  in TUI needs no handoff. Start a new session in the preferred interface until
  upstream provides handoff support; the desktop does not force it.
- Effort controls follow the harness/model catalog. The private daemon now
  discovers model-specific OpenCode 2 ACP choices, validates session creation
  against those literal values and forwards the selected level in Chat or the
  native TUI variant reference. The real local DeepSeek route was tested with
  both low and high effort; see [daemon deployment](DAEMON.md).

Chat displays harness-supplied thinking in an expandable **Thought** block.
Streaming thinking opens automatically. Adjacent finished thinking activities
share a counted disclosure, such as **20 thinking responses**, with bounded
scrolling. Messages and tool calls split these groups so thinking stays in its
original position in the conversation. Completed thinking folds into **Worked
for…** with the other work. The currently streaming thought stays separate and
visible; single finished thoughts retain their own disclosure. No thought row is
invented without provider text.

Compaction markers, including their reported token savings, stay visible after a
turn finishes. Permission decisions, session/PR actions, failed/stopped/unknown
tool outcomes and unsuccessful or missing subagent outcomes also stay outside
**Worked for…** and routine activity groups. Detailed output remains expandable.
Outgoing **Messaged session** blocks also stay at the top level, with the command
and delivery output available in their own disclosure.
Successful routine tools, finished thinking and successful subagent teams still
fold into the work history. Context resets, agent switches, warnings, errors,
questions, plans and artifacts retain their existing visible summaries.

**Keep thinking collapsed**, after the model/effort controls, overrides automatic
streaming expansion. The choice is saved in this desktop profile and applies
immediately to every chat, across hosts and sessions. It survives app restarts;
manual expansion remains available and model effort is unchanged.

When the harness reports an unresolved shell command in a running turn, a
**Commands in progress** disclosure appears above the input. Expand it for the
command, elapsed time, working directory, process/terminal handle and latest
output when supplied. It includes shell calls reported as generic MCP tools and
clears completed work. This uses conversation activity, not process polling;
detached shells without further harness lifecycle updates cannot be tracked.
DSH's blocking `job_output(wait: true)` also appears here, linked by job ID to
the original background command (including commands moved to the background on
timeout). Its row shows **Waiting for background process** and available output
until that wait returns. If the launch is outside loaded history, the job ID is
shown instead of inventing a command.

Claude Code **Monitor** commands also appear here after their launch tool returns,
including persistent watches between chat turns. Native task notifications refresh
the latest event output and remove stopped, failed or completed watches. Provider
restarts and agent switches clear the previous watches. WebSocket monitors are
not shell commands and stay outside this panel. This lifecycle tracking needs the
matching private daemon; the desktop starts no monitor and reads no output file.

The UI renders thinking and context usage when the harness publishes them. Before
the first usage measurement, a running turn shows **Context usage pending**.
Later turns retain the latest measured value until another update arrives. AO
does not estimate context usage from visible text. In two local OpenCode 2 /
DeepSeek / LiteLLM checks, thinking and usage appeared only at completion. Fast
snapshot reads ruled out polling latency in that observation; the precise source
of buffering between OpenCode and the provider stack was not isolated. Live UI
updates are separately covered by regression tests. See `VALIDATION.md`.

See commits `136737dd6f` and `32d8cb35e2` in the change ledger and the live/fixture
evidence and remaining agent-turn gap in `VALIDATION.md`.

## OpenCode 2 reviewer Chat and approvals

The current private daemon supports OpenCode 2 reviewers in Chat as well as
Terminal. New reviewer identities prefer Chat. Existing reviewers retain their
saved interface; in the task inspector's **Reviews** panel, choose **Review
interface → Chat** before starting the next pass. The control is disabled while
a review runs. **Saved / automatic** preserves the existing interface.
An explicit interface change starts a fresh provider conversation and retains
previous review results; it is not seamless Chat/Terminal handoff.

Project settings' reviewer approval choice applies to a fresh reviewer launch.
Chat recovery retains that conversation's saved approval choice. An absent/default choice keeps the restricted reviewer
policy. Explicit **Auto**, **Accept edits** and **Bypass permissions** use the
normal OpenCode approval posture. Bypass permits general shell commands and
edits in the worker's checkout; it is no longer silently replaced by a fixed
read-only policy. Already-running reviewers retain their launch settings; use
a fresh reviewer launch to apply changed project approvals. Other reviewer
harnesses keep upstream's existing policies.

The restricted OpenCode policy now includes common inspection commands observed
in the review log: `gh pr view`, bare Git status/log/show/diff, literal branch-list
forms such as `git branch -a`, remote listing, merge-base/rev-parse, and
`ls`/`grep`/`head`. Branch mutation, redirection, command substitution and general
curl/sed/find execution remain outside that policy. See
[the implementation plan and boundaries](REVIEWER-CHAT.md).

## Repository and baseline

- Private repository: <https://github.com/nathanw-io/agent-orchestrator>.
- Transferred from `nathjw/agent-orchestrator` on 2026-11-26. Existing historical
  references may use the previous owner; `origin` uses the transferred repository.
- `origin`: the private repository. `upstream`: OrchestratorInc/agent-orchestrator.
- Initial upstream baseline: tag `v0.15.3`, commit `dec37bc994`.
- The local `thin-client` branch tracks private `origin/main`. The pre-existing
  local `main` branch is retained without rewriting it.
- Plain `git push` from `thin-client` updates private `origin/main`. The upstream
  push URL is deliberately `DISABLED`; fetching upstream remains available.
- GitHub does not permit a private fork of a public repository. This is an
  independent private copy retaining upstream ancestry, so Git merges still work.
- The original scope kept the ASB daemon upstream. The owner subsequently
  authorized a narrowly patched private daemon for effort discovery and a local
  security profile; see [DAEMON.md](DAEMON.md). API contracts and database
  migrations remain unchanged.

GitHub Actions are initially disabled in the private repository. Inherited
release/publish/deploy workflows must not be enabled or executed. Local builds
are the first distribution path; any future automation must explicitly select
the thin-client checks and build without publishing upstream artifacts.

## Updating upstream

1. Start from a clean thin-client checkout. Read the plan and change ledger.
2. Fetch the desired upstream release/tag. Create an integration branch from the
   private branch, then **merge** the desired tag; retain ancestry and trimming
   commits rather than copying a source snapshot or rebasing published history.
3. Review changed shared seams, remote transport/authentication, API schema,
   component props, and build configuration against the ledger. Preserve the
   thin entry point and its disabled capabilities even if upstream adds a new
   local/cloud execution route.
4. Run the documented local checks. Confirm a desktop with no local AO daemon,
   Git checkout, harness installation, or AO account can connect to a manually
   paired upstream host. Confirm unavailable/offline hosts cannot fall back to
   local execution.
5. Append the merged upstream version, any conflict resolutions, validation,
   and implementing commit references to the ledger. Push only to `origin`.

Retain upstream source files that are excluded from the thin build rather than
mass deleting them. Smaller application bundles and smaller upstream diffs are
different goals: excluding execution code from the artifact achieves both.
