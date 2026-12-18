# Workflows

## Tasks and agents

A project task owns its checkout and main agent. Additional named agents share that checkout and receive their own instructions and model settings. Assign distinct file scopes when editing concurrently. They do not claim the parent's PR or perform its cleanup. Standalone sessions support the same agent tabs within their scratch workspace.

New task and agent launch forms use the project's worker settings; general
sessions use the host's Session defaults saved in the desktop. One-off harness,
model, mode and effort choices apply only to the current draft and never become
defaults for the next launch. Without configured defaults, the form uses a fixed
harness priority and the harness's reported model default, regardless of recent
usage. Switching projects, hosts or parent tasks resets draft overrides.

New sessions and work items enable memories by default when a host or project
memory folder is configured. You can turn memories off before creating the work.
Saved work item defaults and existing items retain their memory choice. Claude
Code continues to use its own memory support.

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


Archive stops and hides an agent while retaining its conversation. Restore reveals it without starting it. Lock stops work and blocks automatic input; unlocking does not replay cancelled work. Do not unlock or resume another agent just to force delivery.

## Task groups

Use a **Task group** to keep independent tasks for one feature together in a
project on one host. For example, the API and desktop changes can each have
their own implementation lead, alongside a planning task. Existing tasks start
ungrouped. Group membership adds no permissions, launches no agents and changes
no task settings.

- Choose a group in the project task composer or use **Create group**. Names
  are trimmed, limited to 120 characters and unique within a project, ignoring
  case and differences in whitespace. Creating or renaming a group saves the
  group immediately. A new task joins when the daemon creates its root.
- In a root task's inspector, choose another group or **Ungrouped** to move or
  clear that task. Renaming updates the shared name. **Delete group** requires
  an empty group. Archived tasks and saved work items still count as references.
  If another edit wins, check the refreshed selection before trying again.
- **New related task** in a task's menu opens a blank project composer with
  the current group selected. From an ungrouped task, choose or create a group
  for both tasks. The source joins when the new root is created. Leaving the
  composer before submitting leaves the source unchanged. If another person
  changes membership while you write, review the refreshed selection and
  choose **Use current group** or select another group before resubmitting.
  If the original task was deleted, choose **Continue without** that task
  to keep the selected group for the new root alone. Review and send the
  brief again when ready. The composer keeps the brief and staged files.
- In the work queue, choose the group on a draft or pending item. Drafts still
  need human approval. The saved choice belongs only to that item. Admission
  applies it once to the lead. Later edits in the inspector survive retries
  and follow-up PRs, while the admitted brief retains its original choice.

Each lead keeps its conversation, task type, checkout, branch, PRs, feedback,
reviewers, merge settings, budget and lifecycle. Related tasks start from the
normal project base. Use **Fork** for a conversation fork or **Add task agent**
to share the current checkout. Helpers and reviewers have no separate group.
Holding, completing, archiving, restoring or reopening a task keeps its membership
and leaves sibling tasks alone. Standalone sessions and Orchestrators have no
group picker. Older daemons can continue launching ungrouped tasks.

### Follow a group

In the sidebar, use the arrow beside a group to fold or expand its tasks.
Select the name to open the project board filtered to that group. Each heading
counts only the tasks in its section. The red indicator counts active tasks
that need attention, such as a request for input or changes. A task in review
alone does not add to that count. Search by task or group name. Search and
selection reveal folded rows temporarily. The desktop remembers your choices
separately for each host, project, group and section.

On the board, choose **All groups**, **Ungrouped** or a group name. Cards
keep their own columns and PRs. The task type and **Hide on-hold tasks**
filters still apply. The group counts cover all its current tasks. Select a
count to narrow the board to that section and select it again to clear it.
**On hold** temporarily shows held cards even if you normally hide them.
**Archived sessions** opens the group's history without restoring anything.
Use **Back** after opening a task to return to the filtered board.

With a named group selected, **New task** opens a blank composer with that
group selected, including when it has no tasks yet. The usual project model
checks run first. If the group cannot be loaded, **New task** stays disabled.
Retry loading groups or switch to **All groups** to see the rest of the
project and start an ungrouped task.

### Group spend

The first visible sidebar heading for a group shows one lifetime total in USD. The
task count beside it still belongs to that section. Select **Group spend**
on the filtered board or in a member’s inspector to see each task’s amount
and open its history. Search, filters and folded sections leave the total
unchanged.

Adding or moving a task transfers its entire history to its current group.
Choosing **Ungrouped** removes that contribution. Unlimited, held, completed,
archived and reopened tasks all count. Each lead contributes once, including
retained helpers and all review rounds, even archived helpers and supporting
reviewers. Pending queue items have no spend of their own. A retry, follow-up
or additional PR on the same task adds no second entry.

The host applies the same [harness settings and reporting rules](#task-cost-limits)
as individual task limits. Only provider-reported USD counts. Estimates and
other currencies are excluded. The breakdown lists excluded harnesses and
how many tasks have reported USD. A subtotal can change as reports arrive,
and even a task with reports may have gaps. **No reported USD** means no
eligible reading yet. An empty group shows $0.00. **Unavailable** means the
desktop could not read the total.

### Shared group limit

Open **Group spend** and set **Group limit (USD)** to a whole dollar amount
or **Unlimited** (the default). Zero blocks work immediately, even in an
empty group. Edits use the group's current revision. If someone changes the
group while you edit, reload its details and review the change before saving.

The limit applies to the lifetime total above. Members share the full balance.
For example, with $29 and $20 reported against $50, a $1 reviewer report
stops both teams. A task's own limit still stops only its team. The inspector
shows when either or both limits apply. The daemon enforces the limits with
the desktop closed. **Delayed reports and calls already in flight can take
actual spend over the limit.**

When attaching existing work, review its history and the projected total.
The daemon checks again when saving. A move that reaches the limit holds the
whole group. A related task launch that would do this is refused together
with its proposed membership change. While a limit is set, charged tasks
must stay in the group and their history cannot be deleted. Archive and
reopen preserve charges. Remove the limit and finish any pending recovery
before moving charged work.

At the limit, one group notice opens the filtered board. **Group spend**
shows how many teams still need to stop. The daemon retries unconfirmed
stops, including after restart. Waiting assignments skip lane reservation.
Active assignments keep their lanes and attempts. A budget stop does not
count as a queue failure.

Raise the limit above reported spend or select **Unlimited**. Shutdown must
finish before the hold clears. For interrupted work, choose **Allow resumption**
in **Group spend**, then resume the stopped agents you need. Changing the
limit never restarts them or replays interrupted inputs. Other task limits,
holds, locks, queue rules and review and merge requirements still apply.

## On hold

Put an unfinished task **On hold** from its task menu to stop its agents and
keep it for later. Held tasks appear in a collapsed section above Completed;
search and selection reveal them. The hold preserves the checkout, conversation,
artifacts, task agents and delivered results. Opening history does not resume work.

A hold commits only after every agent has a confirmed stop. An uncertain stop
retains operation ownership and offers Retry task operation. Like an explicit
stop, holding interrupts queued task inputs and callbacks; releasing does not
replay them. Automatic work, merging, completion and auto-archive stay blocked.
A queue-owned task remains assigned to its lane while held. Restarting its queue
waits for the hold to be released without consuming the queue failure budget or
replaying earlier interrupted inputs. A hold requested during agent startup is
refused without cancelling startup; retry after preparation settles.

**Move to active** releases the hold without launching agents or starting a new
result-delivery cycle. It is available even while the queue is paused; the queue
execution fence remains until its ordinary restoration finishes. Resume or send
new work explicitly afterward. Archiving a
held task remains an explicit action; restoring it restores the hold.
The CLI equivalents are `ao session workflow ID hold` and
`ao session workflow ID release_hold`.

## Saved task types

Root tasks have a saved `taskType` of `implementation`, `planning`, or
`pr_review`. Omitted types, existing tasks and existing queue assignments use
Implementation. The type is independent of role, harness, Chat/Terminal mode,
approvals and requested or observed output. Additional task agents inherit the
root type. Queue settings retain the type and carry it into the admitted lead.
`ao spawn --task-type planning` selects it; task inspection returns `taskType`
and `taskEligibility`.

PR Review is temporarily hidden behind `domain.PRReviewWorkflowEnabled`.
While false, the daemon offers Implementation and Planning only. It rejects
PR Review creation, queue admission, new passes and dispatch. The queue skips
saved PR Review items before reserving a lane. They stay pending and editable
so eligible work can start. The inspector hides the request form and explains
that PR Review is unavailable. Pending review requests are cancelled with a
reason. Running reviews can still submit, and existing tasks, targets, results
and history remain readable. Implementation reviews are unaffected.
To re-enable PR Review, set the source value to `true` in
`backend/internal/domain/task_type.go` and rebuild the daemon.

The New task composer and Work queue editor use the host’s workflow catalogue.
Choose the initial workflow before launch. Planning
keeps the ordinary brief and offers an optional expected output: plan, exploration,
artifact or work proposals. When enabled, PR Review requires a target URL or project PR number
and a review brief, shows the requested reviewer settings, and defaults to
publishing the review and auto-archiving after confirmed merge. A provider that
cannot verify publication can be used with publication disabled. Invalid,
closed, cross-repository or unavailable targets produce a validation error.
Queue draft saves validate the target, and admission rechecks its current head.

The initial review request and verified head are saved with the root task. Retrying
creation retains that request; new commits never start another attempt. The review
brief survives reviewer restoration. Completion stays visible on the board, and
review targets remain separate from implementation-owned PRs. Change auto-archive
in the inspector; use its explicit review action to request another pass.

Planning hides implementation PR automation. PR Review offers its requested
review and reviewer settings without Auto Merge or automatic fixing. Harness,
model, effort, permissions, interface, cost limits and task-agent settings keep
their ordinary behavior. Task agents inherit the parent workflow. Switching type
clears incompatible draft settings, and switching host/project resets direct-task
choices. Queue drafts remain scoped to their host and project. Hosts without the
workflow catalogue support Implementation only; specialized drafts cannot silently
launch as Implementation on older daemons.

The daemon enforces workflow eligibility at settings and automation boundaries.
Planning and PR Review do not inherit implementation auto-review, Auto Merge,
CI/conflict fixing or review-comment fixing, even if restored switches are on.
Generated task and standing instructions use the saved workflow on launch and
restore. Planning issues request a plan for acceptance; specialized workflows
omit implementation-review and Auto Merge guidance even when project defaults
request worker reviews. Explicit task text remains intact.
Planning completion does not require a PR. Agents must explicitly deliver final
results before reporting ready for acceptance, including with no output preference.
Artifact registration and done reports do not deliver results. A human can manually
accept a Planning task without a delivery record; acceptance does not create
output-ready evidence. Pending work and execution holds still apply.

PR Review uses a separate requested review capability: implementation auto-review never launches its reviews. Review
completion leaves the task open. Passive tracking and default archive on confirmed
merge do not schedule reviews.
New heads do not reopen tasks or start implementation automation. Eligibility does
not replace lifecycle, stop, lock, pause, cost or queue ownership checks.

### Switch from Planning to Implementation

When a plan turns into implementation work, choose **Switch to Implementation**
from the task menu or under **Planning results** in the inspector. Confirm the
one-way change on the main task. The human CLI equivalent is
`ao session workflow SESSION implement`.

Use an open Planning task with no pending work. Wait for all agents to finish
their turns and resolve any holds or locks first. Queue tasks keep their admitted
workflow. No plan delivery or acceptance is required to switch.

The task and its agents keep their conversations, checkout, permissions and
artifacts. Earlier results move to history. The planning output preference is
cleared and only new PR settlements count toward automatic completion.
For project tasks, implementation review and PR settings become available
immediately. Auto Review, automatic fixes and Auto Merge stay off until enabled.

Switching starts no work and grants no publication or merge authority. Send the
agent the implementation scope when ready. A running agent keeps its original
instructions until relaunched. Stop and resume it to reload the implementation
instructions without creating a new task.

## Daemon Auto Merge

Direct tasks default to Auto Merge off. Explicitly enable **Auto Merge PRs**
when creating a task, or edit it below Maximum task cost in the task inspector.
The chat composer puts the explanation in an info popup. The permission covers all
current and future PRs attached to that task until disabled, matching queue
follow-up semantics. It does not grant a worker permission to publish unrelated
work. Conversation text and review approval never change the setting.

The daemon reconciles opted-in tasks without a worker continuation, including
after restart. The inspector shows off, pending, blocked or merged with a reason.
“Merged” means all currently tracked PRs are merged, including after the task is
completed, archived or stopped. The opt-in remains active for later PRs; attaching
an unmerged PR requires all execution and merge guards again. This feature calls
the guarded provider merge operation; it does not enable GitHub's native auto-merge feature or bypass provider protection.

A queue-owned task always uses its saved queue policy, including completed-task
follow-ups, lane admission, Stop and cancellation. Its inspector displays queue
ownership instead of offering a competing task override. Direct tasks recheck
permission, ownership, reviewed head, review panels, complete actionable feedback,
checks (including confirmed no checks), stack order and settled task/agent work.
Stop, locks, archive/termination, pauses and cost holds prevent merging. A stopped
terminal remains held until resume; idle Chat hibernation is still eligible.
Every nonterminal task agent must have verified runtime readiness on the current
daemon, including after restart. Settled coordination history does not consume
the outstanding-work safety bound. Retired children's interrupted Chat history
does not block the live task, but their pending stops and locks still do. A finished
request waiting only to notify a retired child also does not block merging; its
callback remains saved and becomes relevant again if that child is restored.
Unfinished requests, uncertain delivery and callbacks already dispatching remain
barriers. You can revoke direct-task Auto Merge while a cost hold is active or
the task is completed or archived; revision, queue ownership and active-operation checks still apply.
Disabling the setting before the final mutation check cancels automatic merge
permission.
Workers handle fixes and publishing within the authorized scope; the daemon owns
merging only when this saved policy is enabled. An approval notification alone
is not a promise that an idle worker will resume.

## Messaging and completion

Choose completion notification behavior explicitly. A queued message, transport receipt, or report is not proof the requested work finished. Use stable request IDs for exact retries; conflicting reuse is an error. Saved joins wait for declared work outcomes and deliver synthesis without polling loops. Register artifacts before returning their links.

The executable CLI guide is [using-ao](../backend/internal/skillassets/using-ao/SKILL.md); read only the relevant command document. Keep detailed command syntax there rather than duplicating it in project history logs.

The [message metadata contract](message-metadata.md) defines producer provenance,
declared purpose, correlation and the evidence required for delivery labels.
The [conversation presentation contract](message-presentation.md) defines delivery
states, timestamp provenance and unavailable-data rules for Chat consumers.

## Cooperative checkpoint pauses

A pause is a persisted request to a named lead, not termination or a task lock. The lead must explicitly acknowledge it and its active turn must finish before readiness is reported. Only the original requester releases or cancels that pause ID. Resume becomes effective after durable provider acceptance/start evidence; queue admission alone is insufficient. Retained automated follow-ups remain held until the protocol releases them.

## Queues and reviews

New work queue items, including drafts, require a non-blank title of at most 120 characters. Existing untitled items remain editable.

Work queue items snapshot their execution settings at admission. Draft proposals need human approval before execution. Stop/resume and failure recovery must preserve saved ownership and attempt identity. Do not turn a proposal into executable work by bypassing that approval. Authorized project agents can read, partially edit and delete unadmitted planning drafts using explicit revisions, including drafts from earlier sessions. Omitted attachments are preserved; use stable saved references for file changes. Conflicts require reviewing the latest state, and a repeated deletion reports not found. See the [draft command reference](../backend/internal/skillassets/using-ao/commands/work-queue.md).

The daemon launches admitted work directly through its durable coordination request,
using the saved prompt and settings. After confirmed startup it sends a deduplicated
`NO ACTION NEEDED` notice identifying the lead to the project Orchestrator. No
Orchestrator command or acknowledgement is required; notice delivery does not gate
task progress.

Workers, including queue task leads, keep progress, blockers, decisions and
completion in their task conversation. Session-to-orchestrator reports are
opt-in: use `ao report` only when the user or an explicitly delegated task asks
for one. Reaching a milestone, creating an artifact or finishing work does not
require a report. Register requested artifacts and return their links in the task
conversation. Explicit reports and requested completion callbacks remain available.

The launch request's completion notice to the orchestrator is also informational.
Once that request has finished with known delivery, its pending notification does
not prevent a settled, reviewed task from merging or releasing its queue lane.
This includes resumed work whose former orchestrator has terminated. The notice
and its original recipient remain intact; ordinary worker callbacks, active work,
uncertain delivery, and the current review and merge guards still hold the lane.

Queue stop/start transitions send concise `NO ACTION NEEDED` notices to the project's
existing Orchestrator. Stop notices identify queue-owned tasks and agents, distinguish
pending or failed shutdown from confirmed shutdown, and prohibit manual messages or
restarts. These informational notices can arrive while ordinary queue callbacks remain
held; they do not release locks, lane pauses or other execution safeguards. Superseded
undelivered notices are retired, and retries retain the original delivery identity.

Work items can depend on any number of other items in the same project, including
items in other lanes. Edit **Depends on** on a pending item; cards and saved details
show both **Depends on** and **Required by**. Every dependency must have a successful
completed queue outcome before the item can start. Draft, pending, active and
cancelled dependencies keep it waiting. A lane skips dependency-blocked items and
drafts to select its next eligible item, preserving the order of eligible work.
Self-dependencies, duplicate links and cycles are rejected. Remove incoming links
before deleting a referenced item. Dependencies remain attached when items move
between lanes or into completed history. Admission checks current completion facts;
work already admitted is not stopped if a prerequisite later begins follow-up work.

Each lane can be paused from its options menu or with `ao work-queue lane pause <lane-id>` (`resume` releases it). A paused lane admits no new items or follow-up PR cycles, even after the project queue is stopped and started again. Already admitted work continues, and other lanes keep picking up work while the project queue is running.

Completed and cancelled work lives in a system-owned Completed lane, opened from the Work queue footer. It accepts no new or draft items and does not count toward the editable lane limit. Completion history no longer prevents deleting an otherwise empty lane; the final execution lane is retained. Follow-up PR cycles return to their original lane and respect its pause and occupancy. If that lane has been removed, they wait for the first available unpaused execution lane.

Once a cancelled item reaches Completed with outcome `cancelled`, you can
continue its task manually. If archived, restore it first. Choose **Resume agent**
on the lead or run `ao session resume-agent ID` from your terminal. To reopen
without starting the agent, run `ao session workflow ID reopen`. Restore alone
only reveals history. The queue item stays cancelled, dependencies stay blocked,
and the queue won't replay old inputs or resume Auto Merge for that item.
A pending cancellation, a queue pause and cancellation of a successful item's
PR follow-up still block execution.

PR stacks retain branch/base relationships and head identity. Merge readiness is checked against the current provider facts and expected head SHA. Session completion does not itself authorize a merge.

Additional adversarial reviewers inspect the same saved PR heads independently. The primary reviewer first produces its own draft, then reconciles supporting reports and publishes the final review. Failed, cancelled or stale members do not count as approval. Internal review is not provider branch-protection approval and never authorizes merging by itself.

Type `/compact` in a reviewer chat to summarize its earlier history and reclaim
context, just as in a task chat. This affects only the selected reviewer. Finish
or stop its current turn first; providers without compaction support report that
the command is unavailable. Progress and completion appear in the review chat.

Review reports submitted through shell JSON encode apostrophes as `\u0027`,
which JSON decoding restores to the original prose. The strict reviewer command
policy remains enforced. Automatic permission denials are recorded separately
from human decisions; a provider's generic “User refused permission” message
is not proof that a person rejected a request.

`ao review ls <worker-session-id> --json` includes supporting runs and their
submission failures. A failed panel cannot synthesize or accept a final verdict.
Use the normal review rerun control after correcting the reported cause; this
creates fresh runs under the existing head, feedback and execution checks.
Primary drafts and additional reports are internal and cannot carry provider
review IDs. Only the final synthesis queue supplies final run IDs. Preserve an
already-posted provider review ID for reconciliation and avoid duplicate posts.


The daemon delivers review feedback as one complete selected snapshot, after the
native review panel finishes and its published result is observed. Feedback steers
an active Chat turn or starts an idle turn through the same idempotent receipt
path. Unsupported steering and uncertain acceptance never fall back to queued
delivery. Stop, lock, archive, permission and pause boundaries still apply.
Incomplete provider snapshots remain pending instead of delivering a partial set.
GitHub feedback reads follow every thread and comment page, including resolved
history. Publication evidence survives the recent review-summary window; missing
native results are looked up directly. Feedback identity uses selected review
content and IDs, so pushing a new head alone does not deliver it again. Feedback
transport errors do not suppress independent conflict nudges. Accepted finding
content is remembered, so resolving a subset does not resend the remainder. New
or edited feedback still delivers the complete selected set. Reserved batches
retain their membership and payload until their original receipt is reconciled.
The first rendered payload is saved before delivery, so moving diff anchors keep
the same retry identity and bytes. A native result releases delivery only after a
complete snapshot fetched later than its publication verification; a failed
refresh cannot release cached pre-completion findings. A pending snapshot requests
a new review fetch on the next observer poll, even when the aggregate provider
review decision is `none` and the PR metadata has not changed. A running panel
keeps lifecycle pending without requesting extra review fetches; snapshot refresh
resumes after the panel finishes. Deferred delivery still
reconciles stale ready-to-merge notifications. An idle TUI lead with feedback is
shown as requiring manual intervention because automatic feedback requires Chat.
Permanent steering refusals and uncertain receipts are saved as delivery blockers;
restarting or editing a finding does not bypass them with another input handle.
Provider review IDs are canonicalized and verified against the PR before a native
result becomes complete. Invalid or unverifiable submissions remain running so
the reviewer can correct the ID and resubmit.

The feedback includes the fix, verify, push and reconcile instructions. New
feedback payloads encode comment/review bodies and metadata as separate JSON
fields under a versioned header. Quoted headings and IDs stay in the authored body
and cannot create reviewer identities or be stripped as transport metadata.
Already-reserved payloads retain their original bytes; older prose batches render
as a single neutral snapshot rather than guessing their boundaries. No delivery or review-readiness policy depends on this
presentation envelope. Routine
queue notifications tell the orchestrator that the daemon owns this work; they
must not cause another instruction to the lead. Decisions and genuine blockers
can still require intervention. Queue supervision checks each outstanding
finding’s saved injection policy and delivery blockers before issuing a no-action
notice. Disabled delivery requires manual attention rather than silently enabling
injection. Feedback attention remains in scheduler reconciliation, so later work,
CI failures and exhausted reviews replace stale attention reasons.

Review coverage and readiness are distinct: `needs_review` means the published
head lacks a review, not that it is ready for one. Both automatic and requested
review launches refresh provider feedback at admission. Open actionable threads,
incomplete or unavailable feedback, a preceding running review, an unobserved
published native result, or a changed head block launch. The API reports
`REVIEW_FEEDBACK_OUTSTANDING` with the reason and available thread links. Resolve
addressed feedback after pushing fixes before requesting another review; a
disputed finding requires a decision, not an unsupported resolution.

Worker review instructions follow the session's effective automatic-review setting,
including queue/task overrides and saved choices on restore. When enabled, the
daemon owns review launch without another approval request. Waiting for checks,
review admission or bounded retries is checkpoint progress, not a `needs_input`
report by itself. Concrete decisions, missing information and exhausted recovery
still require attention. Queue leads keep this progress in the task conversation
without unsolicited reports to the Orchestrator. With automatic review off,
the project's worker-request or ask-before-review policy applies.

## Artifacts and inspection

Artifacts are session-owned files registered with the daemon. Preserve host/session identity in links, previews and downloads.

`ao artifact add FILE --show --request-id ID` and native `artifact_present`
register and deliberately present through one durable operation. Exact retries
return saved outcomes; partial presentation success never hides successful
registration. Titles require one path. Retained renders register automatically.
Reports carry status and references only, without creating previews. See the
[artifact contract](../backend/internal/skillassets/using-ao/commands/artifact.md)
for the single delivery decision table, runnable examples, result fields and
partial-success exits. Ordinary prose/tables need no artifact or HTML. Naming a
primary result or presenting evidence does not deliver or accept a Planning result;
conversation responses and proposed work remain valid results. See the
[render guide](../backend/internal/skillassets/using-ao/commands/render.md) for exact
source/image/transport limits, dependency diagnostics and bounded sizing.

Chat resolves canonical artifact links and Markdown image sources through the
source host and the artifact's owner, including archived task agents. For example,
`![Caption](ao://sessions/project/owner/artifacts/diagram.png)` embeds the image;
standalone image links become bounded, labelled gallery previews. Adjacent image
links preserve their source order and labels. Image references in prose, lists
and tables stay compact. Standalone HTML links preview the existing artifact in
the isolated render surface; inline references offer an explicit preview action.
Markdown/PDF and other files retain document navigation. Quoted or forwarded
text and code do not request media presentations.

Within a turn, authored previews, stored presentation events and result tiles
share resolved host/owner/artifact/version identity. The earliest reference owns
the visual; repeats retain links and inspector access. Reopening history does not
publish events. Active-turn previews do not imply completion. HTML pages mount
near the viewport, with at most three active frames; close a page preview to free
a slot. Expansion keeps the same iframe and its state. Only self-contained pages
work in this surface: sibling and external resources remain blocked, with Open
in Artifacts available. Encode each path segment, including spaces,
`#` and `?`. Known listed artifact paths use the same resolution. This does not
grant arbitrary filesystem or `file://` access.

Plain artifact links follow the live file. Renamed paths follow their artifact
unless a new file now occupies that path. Renderer presentation consumers can
request a saved version explicitly with a typed owner/artifact/version reference;
that identity is distinct from the live document, and an unavailable saved version
never falls back to live bytes. The canonical navigation link still opens the live
document. Transient content URLs stay in trusted desktop plumbing and must not be
written into agent prose. Reference availability does not imply task completion.


Download saves an artifact to a location selected on the machine running the thin
client. It is available from artifact lists, file menus, the viewer toolbar, chat
artifact links, HTML artifact previews and artifact image Save actions. Viewing
a saved version downloads that version. Transfers preserve the original bytes,
are limited to 1 GiB and ten minutes, and leave an existing destination intact
if the transfer fails. Failed transfers show a dismissible notification identifying
the original artifact, even after navigating away or switching versions.
Cancelling the Save dialog creates no file.

Self-contained rendered pages use opaque, network-blocked surfaces with inline
scripts/styles and data/blob images. The thin frame has a bordered toolbar and
white page surface, bounded scrolling height and fullscreen Expand/Reduce without
remounting. It does not inject live theme variables or auto-fit content height.
Use surrounding canonical links and viewer controls for navigation/downloads;
links inside executable pages are not a supported external-navigation contract.

Task reviewers can be managed from the inspector's Reviews tab before a PR exists
or while a review is running. The task roster starts with its queue snapshot or
project defaults; editing it saves task-local choices. Supporting reviewers can be
added with their own harness, model, effort and approval settings, up to eight
supporting members. Codex and OpenCode 2 support editable approval policies, with a selectable read-only default. Other harnesses
show their fixed reviewer policy instead of offering unsupported overrides.
Additions join the next review; they do not extend an in-progress panel. The primary drafts independently and waits
for every required supporting report before publishing its synthesis. Harness,
model, effort and approval changes apply to subsequent launches, including normal
failed-review retries,
without replacing current attempts. The primary reviewer is always required.
Supporting reviewers can be skipped or required again for future reviews. Skipping
also releases their reports from a primary reviewer that is still waiting; the
synthesis receives an explicit skipped report, never an approval. Requiring a
reviewer again does not reopen a report already skipped in the current panel.
Existing retry limits and stopped-task execution boundaries still apply.

## Finding costs in Claude Code chat

The timestamp column shows costs of **$0.50 or more** by default. Hover a row
or focus its controls to reveal smaller amounts. Select a price for the time
range and the cumulative USD readings. The composer's **Show all costs**
checkbox, shown for harnesses that report chat costs, reveals every turn total;
clearing it restores the $0.50+ default. Select the session cost in the composer
to choose the hover-only mode or jump to the most expensive turns in loaded
history.

**Worked for** shows the turn total. Expand it to see where Claude reported
increases. A purple line groups activity between readings, and each increase
appears once. Several tools can share one reading, and Claude can process
earlier output in a later request. If only the turn total is known, it stays
on the summary. Live readings can arrive late.

The daemon uses up to 2,000 recent cost readings for the selected lead, task
agent or reviewer. Missing history or a counter reset can leave gaps. The
session meter can use different proxy or subscription pricing. These labels
do not change task or group budgets.

## Task cost limits

A task can have a maximum cost in whole US dollars, or an explicit Unlimited
setting. Set it when creating an ad-hoc task or work queue item; add, change or
remove it in the task inspector. Existing tasks default to unlimited. The limit
covers the lead, retained task agents and every reviewer round, including archived
agents. Only reported USD costs count; token counts and token-derived price
estimates do not. Repeated cumulative provider readings count once.

Hosts → Harnesses → Account has a “Count reported costs towards task limits”
setting for each harness, enabled by default. Disabling it excludes that harness's
reported costs from task budgets on that host.

When observed spend reaches the limit, the daemon persists an execution hold,
stops the lead, task agents and reviewers, and raises a notification requiring
user action. Failed stops remain pending and are retried, including after a daemon
restart. The hold blocks queued input, agent starts, reviews and queue completion.
Raise or remove the limit after shutdown, then explicitly resume the task. Costs
arrive asynchronously from harnesses, so delayed reporting and in-flight calls can
overshoot the limit; this is an observed-spend stop, not a provider billing cap.

## Chat annotation limits

A message can attach up to 25 annotations in total, combining chat excerpts and
captured file references. Side questions can attach up to 25 chat excerpts.
The count does not increase the size budgets: selected excerpt text and captured
raw source each have a separate combined 24 KiB UTF-8 limit, comments are limited
to 4,096 characters each at the API (1,000 in the selection editor), and captured
source turns retain the 16 KiB per-role
budget (plus a truncation marker). Legacy side-reference context remains capped
at 512 KiB combined.

The composer still fits the complete expanded message into 128 KiB, dropping
optional captured-turn context first and rejecting it if required content alone
is too large. Each captured file remains limited to 8,000 characters including
row separators, with at most 700 characters per row. The daemon's HTTP body and
image limits are unchanged. Twenty-five large annotations may therefore require
smaller selections or separate messages.

Rendered Markdown selections use the same Chat draft as chat excerpts: select
text, optionally comment, then choose Add to chat. Continue reviewing without
leaving the document; send the combined draft when ready. Comments can be edited
or removed in the composer before sending. Markdown annotations share the
25-item limit and the combined 24 KiB selected-text and raw-source budgets.
Each capture retains the file source, line range, zero-based UTF-16 source
offsets (end exclusive), original Markdown and surrounding context. Hidden
frontmatter still counts toward source offsets. Transformed content captures
its surrounding source block. These are captured revision coordinates; the
harness is instructed to verify the current document before making changes.

## Planning results

Planning tasks accept an optional `requestedOutput` preference (`plan`,
`exploration`, `work_proposals`, or `artifact`) on direct creation and saved queue
settings. This changes instructions only, never harness modes or permissions.
Launch, restore and queued continuation use the same delivery instructions.

Explicitly deliver final results with `ao session workflow TASK deliver
--request-id ID --summary TEXT`, adding repeatable `--artifact RELATIVE_PATH`,
`--response MESSAGE_ID`, and/or `--proposal DRAFT_ITEM_ID`. Artifact references
must already be registered. `--artifact` uses the root task; use
`--artifact-from CHILD_SESSION=RELATIVE_PATH` for an artifact owned by a task
agent, including when both sessions have the same relative path. Responses must be saved
assistant messages from completed, non-rolled-back turns; the current streaming
turn cannot be referenced. Proposals must still be unadmitted drafts attributed
to the task or its agents. A delivery can combine these kinds. Registration,
reports, arbitrary files, idle turns, questions and failed attempts alone never
establish delivery.

The host-qualified session workflow API returns `planningResults` with stable
artifact/message/proposal identities, source project/session IDs, delivery time
and cycle, plus derived `outputReady`. Consumers must carry the responding host
when navigating these references. Draft items retain their existing
`raisedByAgent` backlink. Delivery does not approve or execute proposals.

Output-ready remains open until accepted through the existing revision-checked
`complete --reason accepted` workflow. Acceptance requires current delivery
and all ordinary settlement, stop, pause, lock and cost guards. Queue completion
then releases its lane without a PR or waiting for proposed work. Archive and
history-only restore preserve accepted evidence; reopening (or restoring an
unfinished archive) marks old results historical and requires explicit delivery
for the new cycle. Exact delivery retries retain their original request ID and
revision; conflicting reuse is rejected.

Delivery receipts record references validated at declaration time. Later source
edits, deletion or conversation rollback do not revoke that explicit receipt;
the saved identity remains in history even if its content is no longer available.
To replace accepted results, explicitly reopen, deliver the revised result and
accept again. The same recovery applies to Planning tasks accepted before
explicit delivery existed: old acceptance alone does not satisfy queue readiness.

## Independent PR Review work

Creation and new passes below require [PR Review to be enabled](#saved-task-types).

A PR Review task attaches one review target separately from implementation PR
ownership. `ao session claim-pr PR --review` on that type verifies the provider,
project repository, canonical PR identity and exact head, then records the initial
request. It can coexist with an implementation owner and never changes that
owner's settings, checkout or native review barriers. `ao spawn --review
--claim-pr PR` creates this saved task type. Existing Implementation claims retain
their explicit takeover behavior; review tasks cannot convert into owners.

The daemon dispatches saved review requests using the native reviewer and task
reviewer roster. Request identity is durable and doubles as the primary run ID;
recovery never creates a second attempt for the same request. A failed or
cancelled request is terminal. A later review requires an explicit
`ao review trigger --request-id NEW_ID`, which verifies the head again. New heads
alone never schedule work. Configure reviewer settings before requesting a pass.
Use `--publish=false` to request an internal result; v1 publication verification
is supported for GitHub. Published results require a verified provider review on the exact requested commit. Uncertain publication
retains the submitted provider ID and error without declaring completion.

Task workflow inspection includes the target, request history and native result
references. Pending, running, completed, failed and cancelled outcomes are
separate from task lifecycle and provider approval. Changes requested is a
completed review, not a fixing instruction. Completion leaves the task OPEN.
The board and inspector label these PRs as review targets rather than owned PRs.
Open review tasks passively refresh their target. New commits retain the reviewed
SHA and result and show “New commits since review”; comments and failing checks
never launch fixing work. Closed without merge remains distinct and can be archived
manually. A completed review, including changes requested, releases its queue lane
once task and agent work settles, while the task remains open on the board.

Review tasks default to automatic archive after a provider-confirmed merge. This
preference is independent of Auto Merge: read `reviewAutoArchiveOnMerge` from the
task workflow and update it with `PATCH /api/v1/sessions/{sessionId}/workflow/review-settings`
using `autoArchiveOnMerge` and `expectedRevision`. Disabling it retains the task.
Unavailable observations and closure alone never establish a merge. Active work,
operations, stops, locks, pauses and cost holds defer automatic archive. The daemon
reconciles saved merge evidence after restart through the guarded lifecycle,
retaining the review result, transcript, target history and workspace. Archived or
completed tasks are never reopened by observations.

## Task purpose and result presentation

Task headers, sidebar rows, board cards and queue items share the Implementation,
Planning and PR Review badges. The board type filter stays within the current
host/project; it filters the existing columns without changing task placement.
Agent activity remains a separate signal. Planning progress comes from explicit
result delivery and acceptance: Planning, Needs input, Output ready, Completed.
Reopening starts a new delivery cycle and retains previous results as history.
The result area opens registered artifacts, saved conversation responses and draft
proposals on their owning host, including task-agent artifacts.

Implementation PRs are labelled **Implementation owned**. Independent targets are
labelled **Review only** in both board and inspector, even when another task owns
the same PR. The review attempt's pending/running/completed/failed/cancelled state
is independent of task lifecycle and current provider head. Task attention and
lifecycle transitions take precedence in task progress; the result remains visible.
Changes requested is a completed review, not an instruction to fix the PR.

Review targets show the last confirmed PR state, reviewed and current heads,
publication link when verified, verdict/report, aggregate CI and provider review
observations. Failed refreshes retain confirmed facts and show an unavailable
notice. Observation timestamps are evidence freshness, never merge permission.
Review completion does not mean approval or merge readiness. New commits show a
coverage notice without automatically requesting another review or fixing CI.

Completed reviews keep their task open and visible. The inspector retains the
saved auto-archive-on-merge preference; the board also shows whether it is off,
waiting for a confirmed merge, or pending/deferred after merge. These labels do
not promise a merge action or bypass stop, lock, pause, cost or settlement guards.
Closed-without-merge targets stay distinct. Archived tasks preserve review history
and the existing explicit restore/reopen actions.

See the [task-type regression matrix](task-type-regression-matrix.md) for coverage
across creation, restart, result delivery and passive tracking.

## Result hierarchy

Register-and-show can explicitly select primary results with ordered supporting
references, captions and comparison groups. It reuses planning result references
for artifacts, completed conversation responses and attributed draft proposals.
Presentation-only entries never satisfy planning delivery or completion guards.
See the [artifact guide](../backend/internal/skillassets/using-ao/commands/artifact.md#primary-results-and-supporting-evidence)
for CLI/native-tool metadata and limits.

Chat shows a slim primary-result count bar that opens the host-qualified Results
section in the inspector. Full result cards and supporting previews stay in the
inspector, keeping the conversation visible. All distinct primary results remain
accessible; a later declaration for the same stable primary
identity moves the earlier presentation into history. Four support references
appear initially, with remaining evidence under a keyboard-operable disclosure.
Absent metadata, four neutral previews and Show all retain discoverability without
inferring importance. Saved artifact evidence keeps its version; View latest,
download and the existing version history remain available. Unregistered assets
remain dependencies and are not promoted to results. Workflow status is current;
historical answers retain their original wording.

## Prompt guidance

Host **Project defaults → Prompt guidance** controls advice for implementation and
verification, code review, and planning outputs. These defaults live on that
daemon and apply to every client and CLI session on it. They are independent of
the desktop-only defaults for new project agent selections. Project **Settings →
Agents → Prompt guidance** overrides each category. Empty or whitespace-only
fields inherit: built-in guidance → host preference → project preference.
Reset clears that category's override. The editor shows inherited text.

Guidance replaces the advisory text for that category, not the role or workflow
contract. Permissions, ownership, publishing authority, saved automatic-review
and merge policy, review submission, and planning acceptance remain separately
controlled. Existing worker/orchestrator project rules still apply. Task briefs
add assignment-specific instructions; independent PR Review briefs also reach
every reviewer phase. An implementation task's brief is not automatically copied
to its native reviewers.

Worker and task-agent instructions resolve current guidance on launch and when
rebuilt on restore. Planning tasks receive planning guidance; implementation tasks
receive implementation guidance. Native reviewers receive review guidance in each
new task, including additional reviewers, primary drafts and synthesis, so reused
reviewer conversations receive updated preferences. Editing settings never sends
input to an already running turn or starts a review.

`GET /api/v1/settings` exposes `promptGuidance` and `promptGuidanceDefaults`.
`PUT /api/v1/settings/prompt-guidance` accepts
`{"promptGuidance":{"review":"Focus on cancellation and data loss."}}`; it replaces
host overrides, and `{"promptGuidance":{}}` restores all built-ins. Project config
uses the same `promptGuidance` object, including through `ao project` config JSON.
Each category allows at most 16 KiB of UTF-8 text without NUL characters. No files
are read or commands executed to load this guidance.
