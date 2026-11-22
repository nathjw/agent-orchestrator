# OpenCode and DSH session forks and interface handoff

Status: implemented, verified against installed providers and deployed to ASB.
Plan `738c15554f`; implementation `34297dc355`; idle OpenCode acknowledgement
`9fed173d98`; pinned-lint follow-up/deployed source `ba887a9fb0`. This is the
evidence and merge-context index for the owner's fork/handoff goal.

## Outcome and constraints

- Fix OpenCode forks that reject the destination working directory.
- Preserve conversation context when switching OpenCode between Chat and
  Terminal; use native export/import relocation if direct resume is insufficient.
- Establish and implement DSH cloning and bidirectional interface handoff where
  the installed provider can preserve history reliably.
- Retain the original session and its working directory. A fork gets an
  independent identity bound to its own workspace. Never relax directory
  ownership validation or resume a child against its parent's checkout.
- Reuse the existing daemon fork/handoff contracts, source-dispatch fence,
  durable transition journal, replay verification and rollback. One controller
  owns a conversation at a time. Native identity/history must be proved before
  reporting a successful migration; a new empty prompt is insufficient.
- Keep provider processing on ASB and keep credentials/transcripts out of
  logs. Do not add desktop execution or widen the thin client's network/IPC
  boundary. Prefer provider APIs/commands over direct database mutation.

## Work sequence

1. Inspect the installed provider commands, ACP capabilities, native history
   storage and AO's existing adapters. Reproduce faults in disposable workspaces
   and homes/data stores; never experiment on the user's real conversations.
2. Test native fork, cross-workspace resume and Chat/Terminal round trips. Seed
   synthetic markers and verify context, source immutability, target cwd and
   continuation after restart. Clearly distinguish native support from any
   adapter migration and record limits on historical-turn forks.
3. Implement the smallest provider-specific hooks at the existing daemon
   boundaries. Add meaningful tests for ownership, isolation, history,
   cancellation/retries and failed handoff recovery. Preserve unrelated upstream
   provider code and capability checks.
4. Exercise the full daemon API on ASB with local DeepSeek. Build/deploy the
   private daemon and rebuild the thin client only as required. Verify retained
   real instance identity/session IDs and record exact commits/artifact hashes
   in CHANGES.md, DAEMON.md and VALIDATION.md.

## Initial evidence

- Installed ASB providers: OpenCode `v2.1.4`, DSH `0.2.2-rc.5`.
- OpenCode 2 uses an AO-isolated XDG data home in both ACP and Terminal.
  Its CLI exposes `session export` and `session import`; older OpenCode 1 uses
  different commands and must remain isolated from the major-two store.
- The shared ACP fork currently sends the destination cwd when asking to fork
  the source. AO already has a `ChatWorkspaceForker` contract for providers whose
  conversations are tied to a working directory. This is the candidate seam,
  pending a live cross-workspace reproduction and verification.
- The OpenCode 2 and DSH Terminal adapters do not yet declare the
  `AgentInterfaceHandoff` identity contract. Restore argv alone does not prove
  compatible native history. Provider experiments will determine which identity,
  replay and storage hooks are needed.

## Implemented provider boundaries

OpenCode 2's ACP `session/fork` rejects a source ID when the request names the
new worktree. AO now uses the existing workspace-fork strategy for this harness.
The agent adapter exports with `session export --standalone`, copies the v2 flat
message/event document with independent native IDs, then uses `session import
--standalone --directory <target>`. The source ID, cwd and selected reply must
match. Native ID prefixes, timestamp components, alphabet and lengths survive;
only their random component changes. Historical prose/tool results are not
searched/replaced. The imported copy is re-exported to verify its directory and
complete selected message prefix. Stable child IDs make retries idempotent;
a diverged existing copy is rejected and left untouched. Current-context
Terminal forks also require a settled native idle boundary.

The same copier serves Chat and Terminal through the optional
`AgentNativeSessionForker` port. Existing Claude/Codex/other native-fork paths
remain intact. New Terminal workspace copiers require identity proved for
the current runtime launch, not just a saved restore hint. OpenCode's
`ao-harness:opencode-v2:` envelope remains the durable Chat/handoff identity;
only the native CLI sees its decoded value. Major-one stores/commands remain
separate.

OpenCode 2's existing activity plugin now reports an admitted user prompt only
when a previously observed native inbox entry is **delivered**, never merely
queued or cancelled. Root callbacks carry the same major-version envelope as
Chat. One execution produces one Stop; a later idle status reports readiness
without inventing another completed turn. `session.viewed`, when emitted, acknowledges a native TUI selection. Idle
restores do not reliably emit it in the installed version; the launch-owned
UI-state proof described below handles that path without a fabricated prompt. Child/subagent
turns still cannot replace the root identity. Existing daemon checkpoint,
source-stop, replay/high-water, rollback and ownership gates remain in place.

DSH's installed ACP profile supports `session/resume`, but neither fork nor
history replay. Its native session library does support both reading and fork
seeds. AO mounts only the installed `dsh-session-persistence-jsonl` plugin in a
small private Node helper, reads through its versioned/checksummed persistence
API, and creates a new UUID through its exclusive writer lease. It never edits
compressed JSONL files or boots the full provider profile for copying. Forks
preserve the inherited event prefix and use `buildForkSeed`; a child-owned
`working-directory/change` event rebinds the effective cwd after any inherited
cwd changes. Root identity, source/destination cwd, contiguous event sequence,
closed source turn and persisted copy are verified. Stable IDs/seed times make
an interrupted publication retryable without overwriting a changed child.
Subagent/custom-agent-preset sessions are refused.

DSH's `headless` profile is one-shot and cannot open an interactive composer with
no task. New DSH Terminals therefore use an explicitly labelled **AO DSH terminal
bridge**, an ACP client running on ASB. It owns one native process/session,
accepts further prompt lines, prints response/thinking/tool notifications,
handles permission choices, and supports Ctrl-C cancellation and `/exit`.
Creation/restoration sends the selected native model and literal effort before
any prompt; opening a restored session needs no new model request. All four AO
permission postures follow the same ACP request policy as Chat. Readiness and
native identity use the existing launch-fenced `ao hooks` route. The original
headless argv/settings helpers and their provider-contract tests are retained
as an explicit upstream merge seam.

A small optional `NativeHistory` callback in the shared ACP transport supplies
DSH's settled native replay. The concrete conversation wrapper retains deferred
dispatch, host reconnection, acknowledgement, hibernation and termination.
Replay item IDs use the **same ACP provider scope as live messages**; otherwise
the durable AO high-water check correctly refuses a return from Terminal.
Refresh performs a new provider read. User input, assistant text, thinking and
tool events retain native order/identities; runtime-injected reminders are not
presented as human input. Open/native-incomplete turns and unsupported user
content fail closed rather than silently starting a fresh Chat.

## Experiment evidence

Installed versions: OpenCode `2.1.4`, DSH `0.2.2-rc.5`, Node `24.22.3`, on Linux
x64 ASB, using the local LiteLLM DeepSeek route. Every experiment used disposable
AO data, native stores/homes, Git repositories and worktrees, plus synthetic
markers. No user conversation was used as a fork source.

- Reproduced OpenCode's exact cross-cwd `session/fork` rejection.
- Native OpenCode export/import relocation retained context through native run
  and ACP reload; the parent's messages/cwd remained unchanged after child work.
- Native DSH persistence copy retained context through headless continuation and
  ACP resume in the destination worktree.
- Full daemon API tests passed Chat-origin forks for both providers. A child
  recalled its parent's marker in its new worktree.
- Full daemon API tests passed Chat → Terminal → Chat for both providers with
  **strict** history policy. A real prompt sent over AO's terminal mux appeared
  in Chat replay; a subsequent model response recalled both source and Terminal
  markers. This caught/fixed admission-hook, duplicate-Stop and ACP-scope bugs
  that direct provider tests alone missed.
- Both providers passed Terminal-origin creation/fork/return-to-Chat with
  independent native identity and context recall, including immediate child
  entry to Chat without sending an extra Terminal prompt.
- Repeated idle interface round trips and daemon restarts retained native
  identity and context. Both forked children ran an actual shell `pwd` tool in
  their destination worktrees. Final validation/deployment provenance is in
  VALIDATION.md and DAEMON.md.

## Limits and maintenance seams

- These changes target the installed OpenCode **2** adapter. OpenCode 1 retains
  its upstream behavior and isolated store.
- Forking is current-context only. Neither provider gains an advertised
  historical-turn fork; unknown cut IDs are refused. A failed provisioning step
  may retain a native copy in the provider store. AO removes its private export
  staging, but deliberately does not delete arbitrary provider conversations.
- DSH needs its Node/npm module installation and default `DSH_HOME/sessions`
  persistence contract. A custom storage plugin/root or incompatible provider
  upgrade fails explicitly. Compressed-file mutation is never a fallback.
- DSH user image/non-text blocks currently prevent native replay/handoff; they
  are not silently discarded. The terminal bridge is a basic line composer,
  not a claim that DSH ships a full-screen native TUI. Existing old headless
  Terminals without a captured native UUID cannot be safely guessed by cwd.
- Existing OpenCode Terminal processes must reload their managed plugin to gain
  the new identity/admission hooks. A saved ID alone is not retroactive proof
  that an old visible TUI has loaded that history.
- Provider reads/exports are bounded (64 MiB) with cancellation/timeouts. Private
  helper scripts/configuration and transient exports live under AO's data root;
  none are packaged into the thin desktop. No desktop, ASB source/config, API
  shape, migration, Cloud, telemetry or update-policy change is needed.
- Merge points: the two provider adapter packages and ACP bindings; shared ACP's
  optional native-history callback/concrete wrappers; `AgentNativeSessionForker`
  and Terminal fork planning; the OpenCode inbox/viewed hook and CLI fact mapping.
  Keep the strict lifecycle/history/ownership gates. Recheck actual installed
  provider exports, persistence APIs, native-ID envelopes and event ordering
  when upstream changes any of these seams.

## Idle native TUI acknowledgement follow-up

OpenCode `2.1.4` does not reliably emit any session/plugin event when opening an
already idle imported conversation. An authenticated native server event-stream
probe confirmed the absence; manufacturing a prompt or treating `--session` as
proof would hide a failed resume. The native TUI does, however, commit its
selected session tab while running, even before another prompt.

On POSIX AO launches its unchanged native TUI with a fresh `XDG_STATE_HOME`
under `AO_DATA_DIR/agent-runtime/opencode-v2/terminal-state/<session-hash>/<launch>`.
A fixed argv-preserving launcher expands only the daemon-owned launch id and
then execs the existing native command. This also prevents native recent tabs,
prompt history and model/effort preferences from bleeding between AO tasks or
launches. Native conversation/configuration/authentication stores stay shared
through the existing isolated major-two data home and user profile.

The optional `AgentInterfaceHandoffIdentityProbe` accepts the native tab record
only from this exact runtime launch, for one valid session in the expected
workspace. Old launch directories, incomplete/oversized state, other workspaces,
global tabs or multiple native tabs cannot certify a handoff. Close extra native
TUI tabs before switching/forking. Session Manager still requires a current hook
receipt or this positive provider acknowledgement, then verifies durable native
history and stops the source before activating its successor. Terminal forks
use the same identity boundary. No database field/API/desktop authority was
added. Windows retains the native hook path; POSIX UI-state acknowledgement is
tested on Linux ASB.

Full API checks now pass native Terminal-origin forks for **both** providers,
including immediate entry to Chat without an extra child prompt. Both providers
also pass repeated idle Chat → Terminal → Chat cycles after a real Terminal
turn, with strict policy and context recall. DSH's opt-in native persistence test
also proves retry identity, cut/directory refusal and unchanged source history
using the installed SDK. These are native provider/daemon checks, not mocked
renderer assertions.

Test isolation correction: early native TUI probes isolated their conversation
store but used OpenCode's separate global UI-state directory, adding disposable
recent-tab/prompt entries. Later probes isolate UI state/cache too, and the
production launcher now isolates UI state per launch. User AO sessions and
conversation stores were never used as experimental sources.
