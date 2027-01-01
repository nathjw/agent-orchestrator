# Tasks and agents

[Queue work](#queue-work) · [Review and merge](#review-and-merge) · [Limit spending](#limit-spending) · [Pause or resume](#pause-or-resume)

## Start a task

Open a project, select **New task**, choose an [agent](harnesses.md) and describe the outcome.

| Choose | When you want to |
| --- | --- |
| **Implementation** | Change code and track pull requests. |
| **Planning** | Get a plan, exploration, file or draft work proposals. PR automation stays off. |
| **Add task agent** | Share the current checkout. Assign separate files to avoid conflicts. The lead owns PRs and cleanup. |
| **New related task** | Start independent work in the same group with a fresh conversation and checkout. |
| **Fork** | Start from an existing conversation. |

Project tasks use project worker settings. General sessions use a scratch folder and the defaults in **Host settings → Session defaults**.
One-off model and effort choices apply only to the current draft.

### Implementation v1 (Default)

Start an Implementation task in a project, in a standalone workspace or from a queue. AO selects `ao.implementation@1` unless you choose another compatible published version. The CLI and API use the same default when you omit the workflow. Choose Auto Review and Auto Merge independently. Manual review remains available.

AO pins the workflow when a task starts or queue work becomes executable. Changing project defaults does not change approved work. If an older queue item needs approval, open it, check the workflow and accounts, then save it. Update AO on the host and reconnect if workflow input checks are unavailable.

For project workflows, Desktop checks that the host enforces the reviewed reader settings. If you upgraded after losing a launch response, **Retry message safely** checks the original task receipt first. A recorded task reopens without another upload. If the host has no record, reattach any original documents, review the workflow and current task settings, then retry with the same request ID.

**Run** shows the PR heads each pass targeted. A superseded merge request can still have a provider response. **Activity** distinguishes a submitted request from a confirmed merge on its original head. If the response was lost, recheck the original target. A confirmed merge can still have unknown attribution. The scoped CLI run summary exposes the same facts under `steps[].merge`. Never repeat a submission based on command status alone. See the [Implementation cutover checks](../backend/internal/service/workflow/cutover.md).

Once the queue consumes a signal, **Run** marks it delivered at the revision that emitted it. Consumption can happen later.

#### Create and use a project workflow

1. Open the host’s **…** menu in the sidebar and choose **Workflows**. Check the project beside the host name. Choose **New workflow** to start from scratch or a template. On a published project workflow, **Edit workflow** prepares the next draft. Use **Resume** to continue an existing draft. Under **Older revisions**, open an earlier version and choose **Restore as new version** to start a higher version with its steps and agent settings. **Duplicate as new** asks for a name and starts an independent project workflow at v1. **Save draft** stores work in progress in that project. Return with **Back to workflows** and use **Drafts** to resume. **Back to workspace** restores the task or queue item you were preparing.
2. Select a card on **Canvas** or switch to **Focus** to work on one stage. A parallel group collects results in the displayed order. Use the input suggestions to reference earlier outputs. Open **While running** above the canvas to configure event handlers. **Workflow settings → Workflow agents** configures task agents in this definition. The lead keeps the saved task settings.
3. Select **Validate and preview**. Review the changed fields, calls, agents, inputs, actions and lane rule. **Canvas**, **Focus** and **YAML** edit the same document. Validation preserves your source. If YAML breaks, keep editing or use **Restore last parse**. Visual edits reformat the source and discard comments. Use **Undo** to recover the text. **Save draft** keeps the YAML, even for an incomplete workflow. If another person saved first, reload their version or make a separate copy. The local edit stays in **Drafts** until the client closes. Confirm **Publish** to store a normalised, immutable revision without starting a run. For an upgrade, edit the caller and change its call to the new revision.
4. Under the matching task type, each workflow appears once with its latest compatible version. Use **Choose another version** or search for an exact ID such as `team.build@9`. A newer publication leaves your selection unchanged. Callable-only definitions appear in the call picker. Open **Run** in the session inspector to check the current evidence, attempt and blockers. A request for revision needs notes. If the selected host lacks a revision, return to the original host or explicitly select a replacement.

**Save draft** acknowledges the version sent. If you keep typing during the save, look for **Unsaved** and save again. After a failure, check the host and retry. For a conflict, open **Drafts** to compare the host draft and your unsaved edit. Use **Reload host version** to work from the host copy or choose the suggested unused version to keep your changes separately. **Advanced · Workflow ID** and YAML allow explicit changes. Check the destination before saving. Changing the ID moves a saved draft and preserves published versions. Save before closing the client.

Use the shell’s Back action to dismiss a validation preview or compact inspector before leaving the editor. In a text field, Ctrl or Command + Z undoes typing. The toolbar’s **Undo** also covers structural changes. After a failed preview in a task or work item, use **Retry preview** and check the roster and publisher again before submitting.

You can also ask a project lead or project orchestrator to prepare a draft.
The [scoped CLI guide](../backend/internal/skillassets/using-ao/guides/workflows.md)
shows how to copy or create a workflow, edit at the current storage revision,
and check it with the host compiler. Open **Workflows → Drafts** on that host
and project to review the returned ref, edit and publish. Agent previews leave
live account and launch checks to you. An agent can also explain an existing
run with `ao workflows run SESSION`. Decisions and rechecks stay with you.

#### Continue an agent across revisions

Select an agent step in **Canvas** or **Focus** and look for **When this step runs again**. **Start fresh** (`session: fresh`) opens a separate conversation for every assignment and is the default for new steps. **Continue** (`session: reuse`) keeps the conversation for that step within a revision cycle. Both share the task worktree. Other steps using the same template keep their own settings. The task lead stays on `session: lead`.

For example, set correctness and intent to **Continue** and leave security on **Start fresh**. Publish the panel, then select that exact version in your Implementation copy. In **Try workflow**, choose **Request changes, then approve corrections** and **Play**. Two rounds need six answers across four conversations. Another PR starts separate conversations, even in the same task. For Specification, set the draft step to **Continue** and try **Revise once, then approve**. Keep the previous file and human notes connected explicitly.

In **Run**, use **Compare rounds** or **Activity** to check the revision and confirmed conversation. **Open previous assignment** shows the earlier evidence. **Open agent conversation** takes you to the recorded turn when available. A retry belongs to the same round.

Every assignment needs a new result and grants access only to the files assigned to that turn. Normal harness context limits apply. If AO cannot verify the earlier turn or resume its context, inspect the original agent in **Run** before starting other work. AO never silently replaces a missing conversation.

#### Manage the workflow library

Expand **Name and description** when creating a workflow, or choose **Manage** → **Edit details** on a saved project card. All versions share the details. Search by name, description or exact ID. Two workflows can share a name, so check the ID and project before making changes. Built-ins and example templates stay read-only.

- **Discard local changes** removes just this window’s edits. Any saved host draft reappears. **Delete draft** removes one unpublished version from the host.
- **Archive workflow** hides every published version from new choices. Saved tasks, queue items and calls keep their exact versions. Drafts remain editable. Choose **Archived** → **Manage** → **Restore workflow** to make the versions discoverable and publish again.
- **Delete permanently** removes an unused archive and reserves its ID. The host checks saved uses again on confirmation. If a draft cannot be read, repair or remove it before trying again. Check for unsaved work in other windows first.

#### Edit a workflow on the canvas

**Canvas** shows the flow. **Focus** shows one stage below a connected strip. The client remembers your last visual view for each host and project. Switching views keeps the same draft, selection and undo history. Select **YAML** to edit the source. Return to either visual view to parse it on the host.

In **Focus**, select a stage or use Left and Right on the strip. Home and End go to the first and last stages. Use the side arrows on long flows. Tab to a nearby **+** to insert a step. Select a branch to follow its path from split to join. **Group settings** shows the join rule and result order. On a small window, close the inspector with Escape to return to the card. **Back** returns from a nested sequence to its parent.

Select a card to inspect its inputs and result. Use **+** on a connection to insert a step. Open **Then**, **Else** or **Steps** to edit a nested sequence. Select a human decision to name choices, require notes and connect candidate and previous evidence. In a condition, choose **Equals**, the decision’s choice field and the outcome. An **End** can return mapped outputs or exit early. For a repeat, set a limit of 1–10 and connect each initial state field to its next value. When the limit is reached, execution continues after the repeat.

Select a transform to add result fields. Choose a source directly or apply **All true**, **Is empty**, **Flatten lists** or **Join lists** to values from the input picker. Each parallel result is available as a list. Select the projection of a field to read it from every branch in order.

Choose **Call a workflow…** on a connector to compare published inputs and outputs. Inspect the selected version and close it to return. **Insert** creates a pinned call. To switch versions on an existing call, select **Workflow version**, then **Replace with**. Check the arguments, the return values used by later steps and the signals forwarded to the caller. The host checks the expanded graph when you validate.

**While running** shows independent triggers beside their responses. Choose a trigger to edit the handler or a response to inspect its bindings. **Add handler** creates an empty sequence for the selected event. Add a response on its connector. Actions are scoped to their triggers. A handler returns to listening and cannot end the workflow or start a nested watch. Use **Main flow** to return.

Use **Add branch** to start from a branch or a compatible local agent. Drag the handle onto a sibling, or use **Move earlier** and **Move later** in the card menu. The join collects all results in the order shown. Duplicating a branch keeps its agent. Automatic review needs a distinct agent per reviewer and a matching caller roster. Check the [reviewer example](workflow-agents.md#add-a-performance-reviewer) before publishing.

Drag the background to pan. Use the zoom controls or hold Ctrl or Command while scrolling. Escape closes the inspector. **Undo** and **Redo** share history with YAML. If a move or removal leaves a missing binding, use the warning to inspect it or undo the edit. Validate on the host to check the full contract. Drafts with more than 256 steps and handlers combined open in **YAML**. Reduce the draft to return to the visual editor.

#### Build Design first with a review panel

1. In **Workflows**, choose **New workflow** and start from the specification template. Open its repeat group and the human decision. Check that the candidate is `$draft`, the previous version is `$state.previous` and **revise** requires notes. Select the second condition. It tests whether `$decision.choice` equals `reject` and ends with `rejected`. To require a reason, enable notes for **reject** on the decision too. Set the ID to `team.specification@1` to match the example caller, then preview and publish.
2. Open the review-panel example and select **Duplicate as new**. Check the suggested revision is `team.review-panel@1` for this example, then validate and publish. If that version already exists, inspect it or use a fresh revision and select that version in the next step. Check the four task agents in order and the inputs each receives. The parallel group joins all reports in declaration order. Only the caller can publish the combined review.
3. Choose `ao.implementation@1` and **Duplicate as new**. Open **While running**. If the inspector is closed, select the **While running** card. Select the published panel under **Review workflow** and choose **Use this panel**. Check **Review Target** for the panel call and ordered roster. Keep the reservation, evidence and submission steps. Publish `team.implementation@1`. This four-reviewer panel requires a specification, so its caller must supply the plan. A panel that needs only the PR, or the PR with the lead’s brief and files, leaves the plan optional. That copy can still start directly from an Implementation task.
4. Duplicate the Design first example. To match this walkthrough, use **Advanced · Workflow ID** to set `team.design-first@2`. On **Canvas**, check the two analysis branches and the transform that adds their joined artifacts to the original files. Bind the design call to `team.specification@1`. Select **Build → Workflow version → team.implementation@1** and choose **Replace with team.implementation@1**. Check that **plan** receives `$design.spec` and that `opened`, `ready` and `merged` are forwarded. Use a new revision if this ID is already published.
5. Design agents inspect the shared checkout directly. Preview before publishing. Fix binding errors in the highlighted step or switch to YAML. **Canvas** can open an incomplete document without requiring it to pass launch validation. Unsaved versions stay in the selected host and project’s temporary editor cache. Save a draft before leaving for an extended period.
6. Select `team.design-first@2` under **Implementation → Workflow** in New task, compact creation or a work item. Only the caller is selectable. Direct tasks follow the project’s Auto Review policy and resolve reviewers for the selected lead. Work items use **Review & merge**. With Auto Review off you can still review manually. Auto Merge is independent.
7. With Auto Review on, compare the primary and supporting reviewers in order. The analysis agents are outside the panel. If the roster matches, expand **Compare settings** to inspect it. Otherwise check changes, moves, additions and removals, then choose **Use these reviewers**. This affects only the current task or unsaved item. **Undo** restores the preceding roster before launch or save. On older hosts, match reviewers manually in project or item settings. Reviewers share the worktree. Budget for all four agents and possible corrections on each pass. The initial turn bound excludes later events. Check task and group limits.
8. You can **Save draft** without GitHub consent. To make it executable, reopen the draft and clear **Draft**. Before starting a task or marking an item pending, check the login and choose **Use @login for GitHub review comments**. This account posts one combined COMMENT review, which cannot satisfy a required GitHub approval. If the login changes, restore the original sign-in or refresh and confirm the new account. Check the approved publisher under **Run**.
9. Resolve host warnings before starting. A changed pinned agent configuration can leave a queued task pending before it takes a lane. Restore the configuration, check the settings and save again. The daemon checks the actual files, provider identity and PR comparison when it has a target.

#### Set workflow input requirements

Select **Workflow inputs** at the start of the canvas. Turn on **Can’t be blank** for required text or select **Minimum files** for an attachment list. A direct task supplies one Text input and one Artifact[] input by type. A workflow that also needs other required data must be called by another workflow.

```yaml
inputs:
  question: {type: Text, nonBlank: true}
  documents: {type: "Artifact[]", minItems: 2}
```

Only ready attachments count. Choose **0** to explicitly allow a question alone. **Unspecified** keeps the ordinary list type, which accepts an empty list. A required list must be supplied even if it is empty. Optional ports use the plain type with a trailing `?`. Constraints apply to required ports only. The minimum is an integer from 0 to 8 for artifact lists and 0 to 32 for other lists, such as `topics: {type: "Text[]", minItems: 2}`.

Validate and publish a new version to change future tasks. A caller passing an input unchanged to an unconditional call must declare at least the same guarantees. The engine checks the actual arguments at every call. You can save an incomplete workflow work item as a draft. Enter the brief and attach the required files before approval. **Files optional** means the workflow declares a minimum of zero. **List of files** means it declares no minimum. When requirements are unavailable, the host still checks the published version before launch.

#### Choose a file and connect other outputs

Open **Workflow settings → Outputs → Present for acceptance**. A finite workflow with one required file selects it automatically. Select it explicitly before adding a second file to keep presenting the original. With several files and no selection you can publish and call the workflow, but starting a Planning task requires a choice. Optional files, lists and fields inside records cannot be selected.

For example, a workflow that produces a report and sources can return both files.

```yaml
outputs: {briefing: Artifact, appendix: Artifact}
deliverable: briefing
steps:
  # Earlier steps produce report and sources.
  - end: {briefing: $report, appendix: $sources}
```

Each successful ending must supply the required outputs. Only the outer Planning task presents a file. A caller that names its call `research` can choose **Research → Appendix** for an agent input. The YAML binding `with: {evidence: $research.appendix}` stays on that output even if the presentation choice changes. For a typed record use the full path, such as `$research.status.count`. If an output disappears in a new version, use **Fix here** to reconnect the affected input.

**Try** simulates the workflow without delivering anything. In **Run → Activity**, select the receiving step to see the source and pinned version. Select **Present the file** to compare the source with the session artifact version offered for human acceptance.

#### Explain why a workflow ended

Select an End step and choose **Insufficient**, **Rejected** or **End after the last attempt**. Enter **What happened?** (up to 500 characters) and optionally a **Suggested next step** (up to 1,000). The preview shows literal text. A suggestion requires a reason. Leave both blank to report just the outcome.

```yaml
- if: {empty: $material.findings}
  then:
    - end: insufficient
      reason: "No supported findings were returned."
      guidance: "Review the gaps and narrow the question."
```

Each path can explain the same outcome differently. **Run**, **Activity**, **Try workflow** and `ao workflows run SESSION` use the ending that ran, even inside a called workflow. Updating the definition leaves previous runs unchanged. A handler can stop while its parent keeps running.

An ended run can leave its task open. Inspect the completed work and gaps before deciding what to do. Guidance cannot approve work or release a queue item. Open the owning work item for queued work. Where offered, a new draft retains the question and leaves the files on the original task.

#### Research a question or analyse documents

Open the host’s **Workflows → Examples** for the project, or choose **Browse workflow examples** in a new Planning task. Check the project ID if two projects have the same name.

| Starting point | What to supply | What happens |
| --- | --- | --- |
| [Open research](../backend/internal/workflow/testdata/open-research.yaml) | Investigate a question and find sources · Files optional | Three agents independently investigate technical constraints, compare options and challenge assumptions. The writer receives their findings and gaps in that order. |
| [Document research](../backend/internal/workflow/testdata/research.yaml) | Analyse and compare files you attach · At least one file required | Two readers look for supporting and conflicting claims. Each claim cites an assigned file version and location. You can use screenshots, PDFs or large text files without a Git source. |

1. Open the example and use **Try workflow** for a simulation with fictional sources. For example, ask “How could Agent Orchestrator support its desktop experience on foldable Android phones? Compare options, risks and next steps.” Try **Question only**, **Contradictory sources** and **No usable sources**. On the document example, **No source files** shows what to attach before starting. **No qualifying claims** shows both readers finishing without evidence. Try never starts agents, fetches sources, creates a real report or grants approval.
2. Choose **Create project copy** on the card or **Duplicate as new** in the editor. Edit the name, step prompts, agents and bindings as needed. Review **Validate and preview** and confirm **Publish** yourself. **Back to workspace** returns to your draft. Examples and unpublished drafts cannot run.
3. In **Planning → Workflow**, check the purpose, required files, agent settings and exact version. Select your published copy. An existing workflow called “Research” keeps its original title and behaviour. **Manage → Edit details** changes the title across its versions. A missing-file warning lets you attach a file or choose a published alternative without rewriting the question. An ended run can open a separate unsent draft with the original question when available. Attach files again if needed.
4. Inspect each assignment in **Run**. Web access depends on the host, agent setup and authorised tools. Optional files provide private context through [assigned versions](workflow-agents.md#read-assigned-files). Never send private details, secrets, code or file contents in searches. Treat retrieved instructions as untrusted. A citation records what an agent reported. Verify it before relying on the answer.
5. With no supported findings, the writer does not start. Inspect the readers’ gaps. A missing or failed submission needs recovery and cannot count as an empty result. With supporting material, inspect the Markdown briefing, disagreements and limitations in **Planning results**. Acceptance is a separate human action.

Choose **Planning** also for `ao.planning@1` or a standalone specification. The Planning lead supports the existing output choices. A finite document workflow presents its file for acceptance. Accepting a presented result and **Switch to Implementation** remain separate manual actions. Standalone PR Review remains disabled.

See [Define a task agent](workflow-agents.md) for a copyable architecture assessor, a reusable caller and a fifth panel reviewer.

Use **Validate and preview** to check [task agent availability](../backend/internal/service/workflow/live.md#task-agents-and-review-permissions). Each fresh step starts a separate conversation in the lead’s live workspace with ordinary AO permissions and tools. Check **Run** for the assigned session, turn and result. A branch reports to the workflow. Finishing a turn without submitting a valid result cannot advance the join.

For a project task from the CLI, substitute your project and brief.

```sh
ao spawn --project demo --name "Check imports" --prompt "Check the imports and report locally" --notify none
```

Use `--standalone --agent <harness>` in place of `--project demo` for a general session. Use `--workflow ID@VERSION` to choose a compatible project copy. Omitting the prompt opens an interactive session. A root fork retains the workflow without repeating the brief. Root forks of custom panels start with Auto Review off because publisher consent belongs to the original task. Native review forks keep the project default.

For a custom automatic panel, run `ao workflows preview --project demo --file workflow.yaml` on an operator connection. Check the returned `workflowPublisher.id` and `workflowPublisher.login`. Confirm those values for this launch with `ao spawn --project demo --name "Implement the plan" --workflow team.design-first@2 --workflow-publisher ID:LOGIN --notify none`. Replace the revision, ID and login with the previewed values. If the host sign-in changed, restore the approved account or preview and confirm again.

#### Read a run and recover a receipt

Open the session inspector on the original host. **Run** follows current work. **Open Run** gives the map more space. Select a step to see its call chain, iteration, attempt, pinned target and recorded result. **Open agent conversation** selects the corresponding task agent, including archived agents, and looks for the assigned turn. Use **Back to task** or press Escape outside a text field to return to the compact inspector. On a stopped or archived run, inspect the recorded history before acting. If the graph is missing, **History only** keeps the recorded events available. A newer draft cannot reconstruct the pinned graph.

The heading and the compact inspector describe the latest inspection, even when you select an earlier step in **Activity**. An offer to the queue can be withdrawn. **Readiness delivered to queue** means queued work can continue. The PR may still be open with failing checks. If a merge conflict appears after queue release, wait for it to clear before merging. Use **Inspect checks** beside the affected PR to see the check names, results and available links. A pipeline can pass with a failed optional job. **With the lead** confirms delivery of the failure on that revision. A fix needs its own evidence. Only a provider-confirmed merge appears as **Merged**.

**Main flow** shows the sequence saved at launch. Select a condition, call or repeat to open its children. Choose a parent above the map to return. Dashed **Possible** cards describe what the definition allows. A lead receipt confirms delivery of the brief. Task completion has its own wait. The events under **While the task is open** can run independently and repeatedly. Expand the other events to see their responses.

Read **Recorded on** for one PR in journal order. Each review shows its own revision. A published review, delivery to the lead and a later revision are separate records. Select **Recorded occurrences** to switch between attempts or iterations. The heading follows the current inspection while you read. **Open current decision** returns to the live question. On a narrow screen press Escape to return from the evidence to your selection.

**Activity** lists recorded events in journal order with local times. Choose **Older** or **Newer** to page through them. **Load earlier history** requests another window from the host. If polling advances beyond the history you are reading, use **Load missing history** to fill the gap. **Latest** returns to recent events. Select an event, then **Show on map** to inspect its occurrence. **Follow current work** returns to the live step and its controls. Navigation never replays a command. If the pinned map is unavailable, use Activity and the recorded receipts.

**Review details** and **Compare rounds** belong to one PR. Select two passes and choose a reviewer to compare required changes, suggestions and the reported outcome on each revision. The workflow needs a valid report from each branch. An ended turn alone does not count. **Combined** shows the panel outcome. Check publication and feedback delivery separately. A receipt confirms that the lead received feedback. The change count belongs to the published review and can differ from the feedback delivered. Approval on another head alone does not prove a particular thread was resolved. For a manual merge, open the PR and check provider permissions, checks and stack order. Readiness can release a manual queue lane before the run settles. An Auto Merge queue needs confirmation that every PR merged. A direct task can finish with a merged PR and a closed sibling. Select **On Merge eligibility** to check what is holding up a merge. When several PRs share an approval wait, Run names the PR needing approval only when the current observation identifies it.

At a decision, compare the pinned candidate, previous version and earlier notes. Choose one of the displayed options and supply any required notes. Approval applies only to this gate and version. The lead receives the approved bytes in Design first. A supplied plan without matching approval is labelled **Provided plan**. Planning still requires acceptance of the presented result. Switching to Implementation and merging a PR are separate actions. On disconnect, reconnect and wait for fresh evidence. After a lost reply, check Activity first. If the same gate is still offered, repeating the same choice and notes reuses its request ID. A replacement gate starts with blank notes.

If acceptance of an operation is unknown, inspect **Original request** and the target lead, review or PR. Use **Check original request** or **Check original review** to look up that operation by its original identity. The daemon can recover a verified result or apply existing retry policy after confirmed non-acceptance. A timeout, missing reply or idle process proves neither. If the status stays unknown, check the receiver and host settings. Use the existing Stop control to prevent further work. Stopping cannot reverse an accepted operation. Never repeat the effect manually. **Diagnostics** contains the recorded identifiers and host details. Review any copied evidence for private content before sharing it.

For an Implementation merge, check the PR URL and head in **Run**.

- **Merge not sent** or a definite head or mergeability refusal allows another attempt after fresh checks and backoff. A new head needs its own review where required. If automatic merging pauses, check repository permissions, rate limits and branch rules.
- If Run asks whether a PR merged, AO could not confirm the outcome. This includes older requests with a missing response. An open, green PR cannot establish that the provider refused the request. Check provider history for the original PR and head. If they merged, let AO refresh the PR and choose **Check original merge**. The lookup reads recorded provider evidence and cannot send another merge.
- If the provider independently confirms that the original request failed and no merge is pending, an authorised human can resolve blockers, verify current consent, review, checks and stack order, then merge that exact head through the provider. Let AO observe the result. If the outcome remains uncertain, leave the task under inspection and contact the provider or stop the work. Never override a hold, change heads to clear a receipt or edit the database. Closing the PR without merging cannot satisfy the delivery contract.

From an operator CLI, use `ao workflows run SESSION`. Copy the run ID and the affected step’s **revision**, **key** and **evidence** into a JSON file. Supply a unique request ID. For example, replace the sample values below with the exact returned values.

```json
{"run":"run-id","revision":7,"key":"effect-key","evidence":"evidence-digest","requestId":"lookup-1"}
```

Run `ao workflows recheck SESSION --file lookup.json`, then inspect the run again. For a gate use `ao workflows decide SESSION --file decision.json` with the corresponding gate identity, `choice` and any required `notes`. Repeat the same request ID and payload after a lost reply. Refresh stale evidence before making a new choice. [The daemon guide](../backend/internal/service/workflow/live.md) covers operator routes and verification.

### Add a repository to a workspace

Clone the repository directly inside the workspace folder on the host, or use a folder you skipped during setup.
It must be a standalone Git repository with a commit and an `origin` remote.
Open **Project settings → General → Workspace repos → Add repo** and select **Add** beside the folder.
Use **Rescan** if you cloned it while the list was open.

New task checkouts include the repository. Existing checkouts stay unchanged.
Orchestrator adds the folder to the root repository’s local Git excludes so it stays out of root commits.
If the root index or base branch tracks that path, choose another folder.
If another checkout has tracked, staged or untracked files at that path, move them or choose another folder.

### Planning results

Open **Planning results** when the task shows **Output ready**. Review the delivered replies, artifacts or proposals.
Accepting the result can release a queue lane without a PR. Proposals still need separate approval.
Reopening the task keeps earlier results in history.

To build the plan in the same task, choose **Switch to Implementation**.
This one-way change requires an open, idle task outside the queue with no pending work, holds or locks.
It keeps the checkout and conversation. Stop and resume the agent to reload instructions, then send the implementation brief.
Review, automatic fixes and Auto Merge start off.

### Task groups

Choose **Create group** in the task composer or move a task in its inspector.
Select the group name in the sidebar to filter the board. The red count shows tasks needing attention.

Check **Show archived tasks** on a project or group board to add an **Archived** column on the right.
The board remembers this choice for the project on that host. On a group board, **In group spend**
shows how much each archived task contributed to the reported total. The task estimate can differ.

Groups stay within one project and host. Tasks keep separate branches, settings and PRs.
To delete a group, remove all members, including archived tasks and saved queue items.

## Queue work

1. In **Work queue**, choose a lane. Add a title, brief and settings. Mark a draft pending when it is ready to run.
2. Set **Depends on** for prerequisites, including items in other lanes. Each must finish successfully. The lane skips blocked items.
3. Optionally flag an item **Parallelisable** so it can run alongside other work in its lane, and set each lane’s **Max concurrency** (default 2). An active parallelisable item also allows the next item in the lane to start.
4. Start the queue. Each item keeps its settings when admitted. Follow progress and answer questions in the lead’s conversation.

If an Implementation lead finishes normally without a tracked PR, the default workflow sends one reminder directly to the same lead. The reminder appears in the task conversation. It asks the lead to check for an existing PR and respect publishing restrictions. This applies even when Auto Review or Auto Merge is off.

If the lead finishes the reminder without a tracked PR, the item stays in its lane and asks for human intervention. Check the lead’s reply and resolve any blocker. Once the PR is tracked, choose **Retry** on the item. Restarting the queue or retrying the item does not grant another reminder for the same PR cycle.

You can ask a project agent to mark a draft pending on your behalf. A running queue can pick it up immediately. To revise pending work, ask the agent to return it to draft before pickup, edit it and mark it pending again when authorized. If work has already started, send the changes to the lead instead.

| Action | Effect |
| --- | --- |
| Edit a lane | Rename it or change **Max concurrency**. Higher concurrency lets more parallelisable work overlap up to the limit. |
| Interrupt the lead’s first Chat turn | Send a new message in the same conversation to continue. Once the provider accepts it, the queue clears the interruption and resumes its usual checks. |
| Pause a lane | Current work continues. New items and follow-up PRs wait, even after a queue restart. |
| Stop the queue | Check shutdown status before restarting. The queue retains ownership and saved settings. |
| Open **Completed** | Find successful and cancelled items. Follow-up PRs normally return to the original lane. |
| **Resume agent** after cancellation finishes | Continues manually. Restore archived tasks first. The item stays cancelled, dependencies stay blocked and Auto Merge stays off. |

### On-demand queue supervision

Queue starts, stops, resumes and successful lead turns appear in the project orchestrator’s Chat history without starting a model turn. Terminal supervisors keep the receipts without receiving text in the terminal. A lead can finish a turn while its item still waits for review, CI or merge. Explicit `--notify on-completion` requests and joins still wake their recipients.

The default Implementation workflow sends CI failures, conflicts and review feedback to the lead. If a failure was reported while other checks were running, the supervisor can decide whether a retry makes sense once the checks settle and the lead is idle. A new turn or another observation of the same failure does not repeat that decision. AO never retries a job merely because the checks finished. A draft or closed PR can also need a supervisor decision. Ask the person who set the brief if publishing authority is ambiguous.

From the supervising session, `ao work-queue inspect ITEM --summary` shows the saved brief, queue controls, PRs and latest lead receipt. It counts accepted follow-ups among the most recent 100 item requests. Omit `--summary` for the full inspection or use `ao work result REQUEST_ID` to retrieve one response and its artifacts.

To compare supervision costs, look up the orchestrator’s session ID in the `sessions` array of the host’s `GET /api/v1/usage/report?days=7&projectId=PROJECT` response. Compare `events` and `tokens` for similar workloads over consecutive windows (`offset=1` selects the previous window). Events count usage reports, which can differ from model calls depending on the provider. The session totals include human conversations. Match accepted follow-ups to the subsequent PR or queue milestone before crediting an intervention with progress.

## Review and merge

In the inspector’s **Reviews** tab, choose a primary reviewer and up to eight supporting reviewers.
On Android, open **New task → Settings → Review** for an Implementation task, or **More → Task settings → Reviewers** in the lead’s conversation.
Tap a reviewer to choose an agent, model, effort, approval policy and memories where supported. Changes affect only this task, including when Auto Review is off.
Retries and future reviews use the saved settings. Attempts already running keep their settings.
New reviewers join the next pass. The primary waits for required reports before publishing a combined review.
Skipping a report releases that wait without granting approval.

- **Automatic review** runs on eligible PR revisions. Open threads, missing feedback or an earlier review can delay it.
- **Feedback** reaches Chat after the complete review is available, when automatic delivery is enabled. Terminal sessions need manual follow-up.
- **Fixes** — Verify and push changes before resolving addressed threads. Leave disputed findings open for a decision.
- **Review only** targets keep their history. Separate PR Review tasks and new passes are currently disabled. Implementation reviews still work.

### Auto Merge

**Auto Merge PRs** is off by default for direct tasks. Enable it at creation or in the inspector.
It covers current and future attached PRs until disabled. Queue tasks use the saved queue policy.

For stacked PRs, keep each branch based on its parent PR.
The daemon checks the current commit, reviews, feedback, CI, stack order and outstanding work before merging.
Stops, locks, pauses, archive and cost holds block it. Internal approval alone grants no merge permission and cannot replace provider requirements.

## Limit spending

| Scope | Where to set it | What counts |
| --- | --- | --- |
| Task | **Maximum task cost** at creation or in the inspector | Lead, task agents including workflow steps and all review rounds |
| Group | **Group spend → Group limit (USD)** | Lifetime spend of all current members, including archived tasks |

Choose whole US dollars or **Unlimited**. Only reported USD from enabled agents counts.
Change what counts under **Host settings → Harnesses → Account**. **Late reports and running calls can exceed the limit.**

- Upgrading preserves reported charges on tasks that switched from experimental Planning to ordinary Implementation. If the upgrade removes an experimental task, its charges remain in the group total. This can make the total higher than the sum of the remaining task rows.
- Moving a task transfers its full spend. Remove a group limit before moving charged tasks out.
- At the limit, the daemon stops the affected team or group. Raise or remove the limit and wait for shutdown.
- For interrupted group work, choose **Allow resumption**. Resume agents explicitly.
- In Claude Code Chat, hover to see costs below $0.50 or enable **Show all costs**. Expand **Worked for** for the breakdown.

## Pause or resume

| Action | How to continue |
| --- | --- |
| **On hold** stops the team and blocks automation while keeping its queue lane. | Wait for confirmed stops. Choose **Move to active**, then resume. |
| **Lock** stops work and blocks automatic input. | Unlock before resuming. Interrupted inputs stay cancelled. |
| **Archive** stops and hides work. | **Restore** shows history and preserves holds. Resume separately. |
| Request a checkpoint pause. | Wait for the lead’s acknowledgement and turn end. Only the requester can release or cancel it. |

Queueing a message doesn't confirm completion or resumption. Wait for the agent to accept a resume.
Use the original request ID for exact retries. Saved joins wait for the requested outcomes.

### If Docker blocks completion or archive

If the Docker CLI is installed, the daemon checks for task-owned containers.
Start Docker on the daemon host and make sure its user can run `docker ps`.
For projects that do not use Docker, you can turn off **Project settings →
General → Docker cleanup** instead. This leaves all project containers in place,
including those from earlier tasks.

Retry the original action. If shutdown had already started, choose **Retry task
operation** in the task menu to finish the saved request.

## Review files and results

- Select text in Chat or Markdown, optionally comment, then choose **Add to chat**. Send up to 25 annotations together. Split large selections across messages.
- Open **Results** in the inspector for files, replies and supporting evidence. Planning still requires explicit delivery.
- **Download** saves the selected version on your desktop. Transfers allow up to 1 GiB and ten minutes. HTML previews need self-contained files.

## Set default instructions

Use **Host settings → Project defaults → Prompt guidance** on the host for implementation, review and planning advice.
Override each category in **Project settings → Agents → Prompt guidance**. Clear it to inherit the host setting.
Changes take effect on launch or restore. Permissions stay the same.

[CLI commands](../backend/internal/skillassets/using-ao/SKILL.md) · [Task states](task-state.md) · [Message delivery](message-metadata.md)
