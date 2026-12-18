# Harnesses

The supported set is defined by `backend/internal/domain/harness.go` and the adapter registries.

| Harness | Canonical ID |
| --- | --- |
| Claude Code | `claude-code` |
| Codex | `codex` |
| OpenCode | `opencode` |
| OpenCode V2 | `opencode-v2` |
| Grok | `grok` |
| Qwen | `qwen` |
| Gemini | `gemini` |
| GitHub Copilot | `copilot` |
| Kimi | `kimi` |
| DeepSeek / DSH | `deepseek-harness` |
| Docker Agent | `docker-agent` |

Install and authenticate harnesses on the daemon host. The desktop shows host readiness and models; it does not install or authenticate local executables. Runtime pins and adapter patches live in `runtime/acp` and its build scripts.

Support for spawning a harness does not imply every interface transition, reviewer role, model option, or native handoff is supported. Use registry capabilities and daemon-returned model/effort metadata. Do not add guessed transitions or preserve retired harness IDs for historical display.

Keep provider session identity and durable bindings for supported harnesses where needed for resume, cost accounting and handoff. Removing retired harness data must not destroy active supported sessions or their artifacts.

Codex Chat exposes **Daybreak** as a provider setting in the composer menu.
Type `/daybreak` to toggle it, `/daybreak on` or `/daybreak off` to set it,
or `/daybreak status` to see the current choice. These commands change settings
without sending an agent prompt; run them separately from attachments or queued
messages. Changes apply to new turns, not a turn already running.

The choice is saved in the Codex thread and survives resume. It does not change
the global Codex default or Orchestrator permissions. An unset thread uses the
host's Codex `daybreak` configuration default. A supporting Codex app-server is
required: the thread must expose `daybreakEnabled` and accept
`thread/metadata/update`. Unsupported threads do not offer the control.
For every enabled turn, Orchestrator reads the account's model catalog and sends
its advertised Daybreak program (`daybreakBlue` or `daybreakRed`); off explicitly
sends `standard`. Missing access or an incompatible selected model returns an
error rather than silently claiming Daybreak is active. Terminal sessions keep
Codex's own `/daybreak` command. See [Codex's Daybreak integration guide](https://help.openai.com/en/articles/20001607-using-daybreak-in-codex-cli).

### Usage after handoff and stop

AO tracks a usage binding per session, harness and native conversation. For
transcripts, database sources and snapshots, `active` means collection is open.
It says nothing about process liveness. Claude uses JSONL transcripts. DeepSeek
reads assistant replies from `session.v4.jsonl.zstd` by sequence number. Chat's
current context and cost samples are separate from these accounting events.

A confirmed stop or a committed switch to another Chat harness moves open
bindings to `finalizing`. The ingestor reads from the saved cursor and waits for
a stable end before settling as `complete` or, with anomalies, `partial`.
Missing sources remain eligible for discovery or retry. Claude subagent logs
alone cannot settle a binding while the main transcript is missing. Codex
bindings that reach the source limit stay `partial` even during collection, so
AO checks whether their admitted sources have finished.

Startup and periodic reconciliation pick up stranded open bindings for
terminated sessions that have exited, exited members of completed or archived
tasks, and superseded Chat harnesses.
Restoring a task reveals its records. Resuming the provider continues collection
from its existing cursor.

### DeepSeek worker permissions

DSH Chat and Terminal use the same policy for workers and shared-checkout task
agents. The integration requires native session policy setters, writable-root
registration and the pre-step hook (verified with DSH 0.2.2-rc.5).

| Selection | Native filesystem mode | Approval requests |
| --- | --- | --- |
| Use agent settings | Preserves profile defaults and saved session choices | Preserves native policy; asks through Orchestrator when native policy is `ask` |
| Accept edits | `workspace-write` | Automatically accepts edit/delete/move requests; asks about others |
| Auto | `workspace-write` | Automatically accepts native one-shot requests |
| Bypass Permissions | `danger-full-access` | Automatically accepts native one-shot requests |

Explicit selections use native approval policy `ask`. DSH's `never` policy
**rejects** approval requests; it is not an automatic allow setting. Auto can
approve a later escalation, but an ordinary un-escalated operation still respects
the workspace boundary. Bypass removes DSH filesystem confinement and permits
writes with the host process's authority.

Artifact and CLI-mailbox access is registered on the exact live native session.
It does not replace the profile's sandbox configuration or grant access to other
agents' directories. Under native read-only mode those grants remain read-only.
On Windows, DSH's extra directory grants apply to file tools, not confined
processes; native Windows verification is still required for that platform.

Explicit selections override saved native read-only/approval choices through
DSH's supported setters, without rewriting history files. Chat changes apply at
the next turn boundary, including after provider reuse. Resume and Chat/Terminal
handoff apply the current explicit choice. A provider process launched by the
pre-fix adapter must be closed and resumed once after its active turn settles;
new explicit turns refuse a missing policy integration rather than silently
retaining its old sandbox. Use agent settings leaves the saved
native choice intact, including a previous explicit full-access choice.

For hosts intended to run unsandboxed DSH workers, select **Bypass Permissions**
in each host's project worker settings and any overriding task-agent preset or
task selection after installing a daemon containing this fix. A host already
using Bypass needs the integration update, not another setting change. Reviewer
and orchestrator settings are separate. Implementation verification does not
change live defaults or deploy the daemon.

DeepSeek reviewers use native ACP Chat, including supporting adversarial reviews.
The default reviewer approval setting keeps DSH's file sandbox read-only and
installs a native pre-execution tool guard before ACP starts. Only file inspection,
fixed Git/GitHub inspection commands and canonical review report/status commands
are admitted. Reports and status are pinned to the worker session; public review
submission retains the canonical publication command. Other tools and arbitrary
shell/network commands are denied even when DSH would not request approval.
The installed DSH must support native tool guards; otherwise reviewer startup
cannot become ready. Only canonical report/status commands can request wider
sandbox access.
Explicit reviewer Auto, Accept edits and Bypass retain their existing workspace
sandbox and approval behavior. Worker Bypass does not widen reviewer authority. Model identifiers and effort
values must come from the selected host's DSH catalog. Terminal reviewer launches
are rejected; the worker Terminal bridge does not enforce the reviewer policy.

### Full Claude Chat → DeepSeek Chat transfer

In an idle Claude Code Chat, choose DeepSeek and an explicit configured model in
its composer. **Full retained history** is selected by default; choose
**Summarized handoff** for a separate, abbreviated alternative. Full transfer
currently supports Chat only, in this one direction.
It keeps the task, checkout, branch, PR ownership and existing Chat timeline.

Full transfer reads the bound Claude account's native active lineage, including
its final assistant response and completed tool exchanges. It does not use the
bounded display history. Text and tool arguments/results are retained without
turn or character clipping; source records and their digest remain in a private
immutable transfer bundle under the daemon's data directory. The transferred
DSH session is independently identified, saved with the installed native API and
reloaded before activation. Old tool calls are history, never commands to replay;
old Claude usage is not charged as new DSH usage.

The validated contract is DSH **0.2.2-rc.5, session format 4**. Other versions fail
closed. Missing ancestry, unreadable or changing source data, unfinished turns,
images, unrecognized attachments, redacted/encrypted reasoning, external persisted tool-output
references and unknown semantic blocks refuse the full transfer. A resource
limit (256 MiB source, 32 MiB record) also refuses rather than truncates. Earlier
summarized provider switches cannot establish a complete original lineage.
Claude's shutdown may append bookkeeping such as `last-prompt`, `cost-state` and
the saved session `mode`.
AO accepts this only when the captured source remains an exact byte prefix and
the exporter proves that no history record was appended. The complete stopped
snapshot becomes the immutable bundle; rewrites and new history still refuse.
Export refusals after shutdown keep their provider-switch error code and
compatibility diagnostic in the API response.
Claude remains active or is restored when preparation fails; no summary is
silently substituted. Resolve the reason or explicitly select summarized handoff.

After an export refusal, the error also reports a compatibility scan of all
readable non-sidechain source records, including inactive branches. It groups
unsupported record types, system subtypes, content blocks and fields, and reports
counts and the first record location without including message or tool payloads.
Malformed rows do not stop this diagnostic scan; cancellation or a record-size
limit explicitly marks it incomplete. The original refusal remains authoritative:
scan findings from inactive branches do not change successful-transfer admission.
Claude's `atis-latch`, `tools-used` and `cost-state` bookkeeping is retained in
raw provenance without becoming target instructions, changing the active lineage
or charging old usage to the destination. Tool calls with the exact
`caller: {"type":"direct"}` metadata are portable; that metadata remains in raw
provenance. Server-tool callers and caller extensions still refuse transfer.
Claude's `environment`, `model`, `deferred_tools_delta`, `agent_listing_delta`,
`mcp_instructions_delta`, `skill_listing`, `auto_mode`, `instructions`,
`session_context`, `date`, `credential_org`, `prompt_snapshot`,
`remote_session_change` and `deferred_tools_record` attachments
are source configuration/context. Their complete payloads remain in the private
source bundle and their ancestry remains checked; they do not become destination
messages, tools, credentials or instructions. Other attachments still refuse
transfer and identify their subtype in the diagnostic scan.

Plaintext Claude `thinking` blocks become assistant text prefixed with
`[Historical Claude thinking]`, keeping their full text and block order visible
to the destination model. They are historical context, not native DeepSeek
reasoning or a new assistant answer. Claude signatures remain only in the private
source bundle. Redacted/encrypted thinking, malformed thinking fields and unknown
block extensions still refuse transfer.

DSH's current instructions and tools remain authoritative. Before dispatch, a
strict guard verifies the imported messages exactly and checks the configured
route's advertised context window against a conservative UTF-8 byte estimate of
the **whole request**, current tools and output reserve. This estimate can refuse
histories an exact tokenizer might fit. Unknown capacity also refuses. The
selected LAN route `deepseek-v4.1-flash` advertises 1,047,552 tokens; that capacity
is read from configuration, not assumed for other routes.

Automatic compaction and tool-result pruning stay disabled for this transferred
conversation. The guard continues checking later requests: if a manual edit,
compaction or model change loses the imported prefix, it refuses dispatch. This
initial strict mode does not automatically transition to a compacted conversation.
Incompatible model selections are refused before changing saved settings or the
running provider. Cold resume keeps the verified route, and switching to another
provider remains available.
A successful archive import alone does not prove model-visible context; the
request guard enforces that distinction on every continuation.

Retries use the same operation identity and complete child. The native API
atomically publishes the initial seed. A corrupt/incomplete or conflicting child
is left untouched and refused; recovery never rewrites provider storage. Restart
uses the durable branch manifest and cannot fall back to an empty DSH session.

A failed switch away restores the transferred branch's complete policy, including
its verified digest, model binding and refusal of empty-session fallback. Branch
reactivation uses the same durable binding. The request guard applies to the
transferred parent; native DSH subagents use their own authorization and model
policy. Separately forked AO tasks are new native conversations and do not inherit
this parent's strict-transfer guarantee.

To verify a real conversion, prepare an isolated `CLAUDE_CONFIG_DIR` containing
only a copy of the authenticated login (not existing sessions or settings), set
`AO_TRANSFER_LIVE_URL` to the configured DeepSeek gateway's `/v1` URL and provide
`LITELLM_API_KEY` in the test environment. With the installed AO ACP runtime
selected by `AO_ACP_RUNTIME_DIR`, run from `backend`:

```sh
AO_LIVE_CLAUDE_TRANSFER=1 go test -race -count=1 -timeout=6m ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestLiveClaudeToDeepSeekTransfer$' -v
```

This opt-in check spends real Claude and DeepSeek V4.1 Flash turns. AO starts
Claude, records a user fact and a native file-read result, exports the actual
transcript, performs the full switch-and-send transaction and verifies recall
again after shutting down and resuming the DSH provider. The fixture file is
deleted before switching, and target turns must use no tools. AO storage and DSH
configuration/sessions are disposable; no running daemon or desktop is involved.

### DSH startup integration recovery

An existing DSH Chat provider can outlive a daemon update. On continuation, Chat
checks its startup policy and standing-instruction integration before preparing a prompt. A missing
policy-selection file or an incompatible integration fingerprint triggers bounded
recovery: verify the settled native history against Chat's completed checkpoint,
stop the captured provider without closing its native session, and resume that
same conversation with the current integration and selected permissions. Compatible
providers stay alive. Model-server errors, corrupt policy state and missing native
history do not trigger this replacement.

Recovery uses the ordinary dispatch, cancellation and execution barriers. The
continuation stays behind ACP's durable prompt-binding boundary; recovery never
replays a prompt or permits an empty-session fallback. A private recovery record
under `agent-runtime/deepseek-harness` preserves the native identity, history digest,
shutdown phase and launch reservations across daemon restarts. There is one shutdown
attempt per captured provider and at most two launch reservations, including an
interrupted launch. Reattachment to an existing replacement spends no launch, but
its history must still match before sending. An uncertain shutdown or exhausted
budget retains the task and reports the failed boundary; exhaustion names the
recovery record for host-side inspection. Do not reset that record until provider
shutdown and native history have been independently verified. A failed continuation
is not automatically replayed after repair.

### Shared file memories

For harnesses other than Claude Code, **Use memories** is an explicit choice in
New task, general/ad-hoc sessions, and work queue items. Configure an existing
absolute **Memory folder on this host** in that host's Session defaults. Project
settings can override that folder on the same host; clearing the override
inherits the host folder. No folder is assumed. Without one, the opt-in is disabled
and its info popup explains where to configure it. Claude Code retains its native
memory support without an extra injected index.

The daemon saves the opt-in with the task or queued assignment, resolves the
folder on its own host, and includes memory guidance and `MEMORY.md` in standing
context at launch and restore. Individual memory files are read by the agent
when relevant, using its ordinary tool permissions. A missing index is allowed
for a new collection; the loader creates no files. An unreadable, non-regular,
non-UTF-8 or over-256-KiB index fails startup with an explicit error. The folder
path is a host/project setting, never a per-session path. Updating it affects
subsequent prompt construction, including restored opted-in sessions.

OpenCode Chat uses a private prompt file shared by its permission modes, keeping
the full index out of its environment. OpenCode 2 Chat and OpenCode 2 Terminal
carry their standing context in a JSON environment entry. Opted-in tasks also validate that complete
encoded configuration before creation (with a 4 KiB source-text reserve for
session-specific context). These transports refuse configurations above 128 KiB,
including the environment key and terminator; escaping, existing configuration
all count. OpenCode Chat also checks its remaining inline configuration. Their usable memory-index size
can therefore be smaller than 256 KiB. Shorten the index or standing instructions
when this explicit transport error appears. Launch and restore recheck the actual
encoded configuration, including an index changed since admission.

Chat recognizes explicit file reads beneath the current project/host memory folder
for every harness, including sessions without **Use memories**. These reads stay
visible outside folded routine work. Expand **Read memory** to load the complete
current saved UTF-8 file from that session's host; the file may have changed since
the tool call. The original call/output remains available in the same disclosure.
Missing or unreadable files show an error and retry; files over 1 MiB are refused
rather than truncated. Loading is confined to the configured directory, including
symlink checks. Changing the folder changes which historical calls are recognized.
Detection covers native read tools/ACP read locations and literal common shell
reads with standard wrappers; it does not interpret arbitrary programs, variable
expansion, globs or implicit provider memory injection.

Task agents default to shared memories when a host/project memory folder is configured.
Their launch form, named agent profiles, and work item task-agent profiles offer
**Use memories**. `ao task-agent create --use-memories` explicitly opts in;
`--use-memories=false` opts out, overriding a named profile. Omitting the flag
uses the profile choice or the task-agent default. Explicit opt-in without a
configured folder fails before creating a session.

Reviewers default to shared memories off, independently of the lead. Configure
**Use memories** in host/project reviewer defaults, primary/supporting work item
reviewers, or a task's reviewer settings. `ao review trigger --use-memories`
(or `--use-memories=false`) overrides the choice for that pass. Choices survive
saved rosters, review panels and restores. Memory references do not authorize a
reviewer to write files or change its permissions. Claude Code keeps its native
memory behavior.

#### Manage and back up memory files

Open **Manage memories** in a host's **Session defaults** to browse `MEMORY.md`
and its Markdown files. A project with a distinct configured memory folder has
its own **Project memories** action in project settings. Inherited folders and
folders that resolve to the host's folder are edited at host level. Claude Code's
native memory storage is not discovered or changed by this feature.
You can also choose **Manage memories** from a host or project's **…** menu.
The project shortcut opens its distinct collection or the shared host collection
with a host-scope notice when it inherits the host folder.

The editor uses the available window for raw Markdown and a rendered preview.
Drag the file-list divider or focus it and use the arrow keys to resize the list;
its width is remembered. **Show full file names** wraps long paths.
**Save** explicitly writes
a file; typing never writes to disk. New files and deletions do not automatically
rewrite the index. Update `MEMORY.md` links explicitly. File switching, closing,
navigation and desktop close/reload warn about unsaved edits. Disconnection keeps
the draft in the open editor. If an agent or sync changes the file, a stale save
or deletion is refused; copy any draft you want to preserve before reloading it.
The editor accepts regular UTF-8 `.md` files up to 256 KiB, including files in
existing subfolders. Hidden paths and symbolic links are excluded.

Memories are important: use a **private Git repository** for personal memories.
The configured memory folder must be the repository root; being a subfolder of
another repository does not enable sync. Set up the repository, Git author
identity, credentials and a remote upstream branch on the daemon host. The editor
does not initialize repositories or choose remotes on your behalf.

The daemon syncs configured repositories at startup and every five minutes,
including agent-written changes, whether the desktop is open or closed. Shared
physical folders sync once per cycle. **Commit & sync now** runs the same process
on demand. Sync commits changed Markdown files, fetches and fast-forwards from
the configured upstream, then pushes the current branch to that upstream. It
never force-pushes, rebases, resets or stashes user work. Unrelated staged files,
other dirty files, unfinished Git operations and divergent histories stop sync
with a visible explanation. Resolve these on the host and retry. Authentication
and network failures are retried on the next cycle. Sync status and the last
successful sync since daemon startup appear in the editor.

### DSH standing instructions and compaction

AO registers its standing instructions as a root-agent native system-prompt
section in both Chat and Terminal. DSH retains that section verbatim when it
summarizes conversation history and reconstructs it on cold resume. The section
adds to DSH's own prompt; literal template expressions are not interpolated.
Instructions live in private, invocation-specific files under AO's data directory,
so workers and shared-checkout task agents do not overwrite one another's prompt.
Native DSH subagents retain their own instructions. Read-only reviewer guidance
uses the same section without changing the reviewer's tool restrictions.

Providers started before this integration use the bounded startup recovery
described above. A newly launched or cold-resumed provider loads the current AO
instructions; reconnecting to a compatible live provider preserves its launch
instructions.

### DSH Chat steering

Use **Steer** during a running DSH Chat turn to send a correction to the same
agent. DSH accepts the guidance into its native inbox and reads it at the next
step. Work already in progress can finish first. Stopping the turn or a model
failure can discard guidance before the model reads it.

Steering supports text and resource links. Send images as a separate prompt.
Full-history transfers retain their request checks and compaction restrictions.
Reviewers and Terminal sessions keep their existing behavior. Exit and resume
an older Chat provider once to load the new adapter.

To exercise the installed harness with a local model fixture, run from
`backend` with scratch state supplied by the test.

```sh
AO_TEST_DSH_STEERING=1 go test ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestInstalledDSHSteering$' -v -count=1
```

For real DeepSeek V4.1 Flash inference, also set `AO_DSH_STEERING_URL` to the
configured OpenAI-compatible gateway's `/v1` URL and supply `LITELLM_API_KEY`.
The test holds the first request open, steers the running turn, and checks both
replies and the single correction in native history.

### Manual DSH compaction

Ordinary DSH Chat workers expose `/compact` through AO's launch adapter. It calls
DSH's native idle-session `compactNow` API, retains the selected model route,
and reports success only after DSH persists the summary. Cancellation reaches
the native maintenance operation; summary failures and insufficient history
are reported without claiming a successful compaction. This integration is
verified with DSH 0.2.2-rc.5 and DeepSeek V4.1 Flash.

The composer offers the command only when the live provider advertises it.
Existing providers must be exited and resumed once to load the launch adapter.
Strict full-history transfers and reviewer providers retain their existing
compaction policy and do not gain this command.

For an isolated real-model check, set `AO_TEST_DSH_COMPACTION=1`,
`AO_DSH_COMPACTION_URL` to the configured OpenAI-compatible gateway's `/v1` URL,
and `LITELLM_API_KEY` in the test environment, then run from `backend`:

```sh
go test ./internal/adapters/chatdriver/deepseekharnessacp -run '^TestLiveDSHInstructionCompaction$' -v -count=1
```

The test explicitly selects `deepseek-v4.1-flash` for chat and summarization,
uses scratch DSH/AO state and a lowered automatic-compaction threshold, checks
repeated manual and automatic compaction, and verifies exact system-role
instruction retention after subsequent model turns and cold resume. It also
checks token reduction, the durable summary's model, and recall of a user marker.
Set `AO_DSH_INSTRUCTION_FIXTURE` to a UTF-8 file to test a larger standing prompt.
It never uses the host's default model.
