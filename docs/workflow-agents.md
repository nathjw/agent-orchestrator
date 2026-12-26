# Define a task agent

Choose **Workflows** from the host’s **…** menu, select the project and open a draft. Select an agent on **Canvas** or in **Focus** to edit its step prompt, agent and incoming connections. **Expression** shows the exact binding. Check **Returns** to inspect the result and where it goes. Referenced step IDs stay fixed in the inspector.

For a large panel, select the parallel stage in **Focus**. Each card shows the agent and connected inputs. Choose a reviewer to edit the step prompt, then use **Previous** or **Next** in the inspector to compare neighbours. Use the up and down controls or the card menu to move a branch. Check the caller’s reviewer order after a move. Switching back to **Canvas** keeps that reviewer selected.

## Try a workflow

Choose **Try workflow** on a published version or in the editor. The host checks the current YAML, including unsaved edits, against exact published dependencies. **Simulation only** uses sample data in memory. Nothing starts, publishes or changes on GitHub. A successful example confers no approval or access.

Select an example or choose **Supply each answer**. Open **Sample inputs** to change the prompt, mock filenames or other inputs. Enter filenames without paths. For an artifact inside a record, use the exact sample ID shown in the request. The result contract shows required fields and validators.

**Step** and **Back** move through the example. Choose a row to inspect it without moving the current step. **Play** stops at the end or when a sample is missing. Changing a reply replays the prefix and replaces later answers with the selected example’s defaults. **Leave unanswered** shows what would wait. A merge request needs a separate sample confirmation.

Close the simulation to resume editing. After a source change, try the current draft again. Replay is bounded to 64 engine turns and one sample per event type. The trace describes only that example.

## Agent templates

Open **Workflows → Agent templates** on the host and check the project. Search by purpose, name or exact ID. **All versions** includes earlier publications. Open any version to see its instructions, settings, data contract and direct uses. Included versions are read-only. Choose **Duplicate to project** to start your own history or **New template** to start from scratch.

Set a project ID such as `team.api-security@1`. Choose a harness, model and effort. Put instructions that apply to every assignment here. Define inputs, a required result and any record types and validation rules. **YAML** shows the complete source. **Save draft** stores even incomplete YAML on the host. Until then, local changes stay in the current client session. Resume from **Drafts**. If another author saved first, continue as a separate version to keep both copies.

**Review & publish** asks the host to check the definition. Confirm publication to make that exact version available. No task starts. **Edit as v2** leaves v1 and its uses intact. **Archive** hides every version from future selection. Saved links still resolve. Choose **Archived** to restore a family.

## Choose an agent for a step

Open **Agents** to see the local definitions. Select a step and choose **Choose another** to reuse a local agent, create an independent one or compare a template version. Review the affected steps, inputs and results. For a shared name, choose **Only this step** and supply a new name to leave the other assignments alone. Check any unresolved connections and run **Validate and preview**. Undo and redo act on the workflow draft.

Declare every non-lead agent under `agents` in the workflow that uses it. Select a template version to link its settings and contract. Choose **Make independent** to copy the linked settings and reachable records into this workflow. **Save as template** starts a project copy of an independent agent. Its step prompt and connections stay in the workflow. After publication, review a link to the new version or leave the agent independent. **Edit inputs** changes that independent agent’s contract. Check connections on every affected step. The task lead keeps the task’s saved settings.

```yaml
agents:
  security: {template: ao.security-reviewer@1}
```

The [included templates](../backend/internal/workflow/templates) use ordinary versioned documents. Inspect the complete contract with `ao workflows template --project demo --ref ao.security-reviewer@1`. A link contains only the exact template reference. To customise settings in YAML, replace the link with harness, model, effort, instructions, inputs and returns. Include all reachable records and validation rules in the workflow’s `types` and `validate` sections.

| Workflow | Included versions |
| --- | --- |
| Specification | `ao.impact-reader@1`, `ao.test-reader@1`, `ao.specification-writer@1` |
| [Open research](../backend/internal/workflow/testdata/open-research.yaml) | Three assignments link [`ao.source-researcher@1`](../backend/internal/workflow/templates/source-researcher.yaml). The briefing writer is independent. |
| [Document research](../backend/internal/workflow/testdata/research.yaml) | `ao.evidence-reader@1`, `ao.critical-reader@1`, `ao.research-writer@1` |
| Review panel | `ao.general-reviewer@1`, `ao.context-reviewer@1`, `ao.spec-reviewer@1`, `ao.security-reviewer@1` |

To create a contract from scratch, open **Workflow settings**. Define records under **Record types**, then add an agent under **Workflow agents**. Pick a harness, enter instructions and set the input and result types. Choose that agent on an Agent step. **Validate and preview** checks the definition and host availability. **Publish** saves an immutable revision without running it.

The same fields work in **YAML** and `ao workflows`. This example defines a callable assessor. Choose a [configured task agent harness](../backend/internal/service/workflow/live.md#task-agents-and-review-permissions) and replace the model and effort with supported values.

```yaml
apiVersion: ao/v1
id: team.architecture@1
types:
  Risk: {detail: Text, source: Artifact, mitigation: "Text?"}
  Assessment:
    verdict: {enum: [clear, revise]}
    risks: "Risk[]"
validate:
  Assessment: {eq: [{eq: [$value.verdict, clear]}, {empty: $value.risks}]}
agents:
  architect:
    harness: deepseek-harness
    model: default
    effort: default
    instructions: Assess architecture and cite supplied files. Leave the checkout unchanged.
    inputs: {brief: Text, documents: "Artifact[]"}
    returns: Assessment
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {assessment: Assessment, safe: Bool}
steps:
  - id: check
    agent: architect
    session: fresh
    prompt: Identify concrete design risks.
    with: {brief: $in.prompt, documents: $in.files}
    returns: Assessment
  - if: {eq: [$check.verdict, clear]}
    then:
      - end: {assessment: $check, safe: true}
  - end: {assessment: $check, safe: false}
```

The verdict must be `clear` exactly when the risk list is empty. Each risk must cite a supplied file ID. AO resolves these references against the files bound to this attempt. The optional mitigation can be omitted. The condition passes a checked Boolean to the caller.

Download or copy [architecture.yaml](../backend/internal/workflow/testdata/architecture.yaml) and [assessments.yaml](../backend/internal/workflow/testdata/assessments.yaml). From the repository root, run the following commands with your project ID.

```sh
dir=backend/internal/workflow/testdata
ao workflows validate --project demo --file "$dir/architecture.yaml"
ao workflows publish --project demo --file "$dir/architecture.yaml"
ao workflows preview --project demo --file "$dir/assessments.yaml"
ao workflows publish --project demo --file "$dir/assessments.yaml"
```

Select `team.assessments@1` under **Planning** in New task or queue settings and attach supporting files such as a diagram and design notes. It calls the assessor twice in parallel. The writer receives both assessments in declared order, any files cited in them, and the combined safety flag. It produces a document for normal human acceptance. The assessor alone is callable only. Publish a new version and update the caller explicitly to change a pinned agent. Default and omitted selections keep the usual executor.

## Read assigned files

Keep the usual `Artifact` and `Artifact[]` bindings. For example, the assessor finds its first document at `inputs.documents[0]`. Its `ID` selects an entry in `files` with the display name, version and size in bytes. The writer can use the same ID from a nested risk citation. Names may repeat.

Set `assignment` to the exact `--assignment` value in the current prompt. During the assigned turn, run `ao workflows inputs --assignment "$assignment"` if the prompt omits the JSON. To retrieve a document, set `id` to its exact ID and `new_file` to an unused local path, then run

```sh
ao workflows save --assignment "$assignment" --ref "$id" --output "$new_file"
```

AO verifies the pinned bytes even if the workspace copy changes. Choose a harness with tools for the formats you supply. An agent can save binary data even when it cannot interpret it. Cite the original ID and report any reading limitations.

## Contract rules

- Names are local to a workflow version. Two callees can use the same name for different agents. Calls can reuse a published revision.
- Use `Text`, `Bool`, `Int`, named closed records, `{enum: [a, b]}` fields, `T[]` lists and `T?` optional fields. Use the same record shapes and predicates across calls. The step's `returns` must match the agent. Declare every input, including prompt and file ports. Bind only the values the agent needs.
- A completed reply is one JSON object up to 256 KiB including lists. Records are returned directly. Scalar and list results use a single `value` field. A top-level `Artifact` uses a single `content` string and AO pins the bytes. Nested artifacts use exact supplied IDs. An agent cannot issue decisions or service receipts. Correct validation errors during the same turn.
- Agents share the task workspace and ordinary AO tools. Pipe the result to `ao workflows submit --file - --assignment "$assignment"` during the assigned turn. Neither an instruction nor a result authorises a lead turn, review publication or merge.

## Work in the shared checkout

Choose [conversation lifetime](workflows.md#continue-an-agent-across-revisions) on the step. Use `session: fresh` for a new task agent on each assignment or `session: reuse` to continue the same step’s conversation across revisions. Both use the lead’s live worktree. The agent can see other repositories and uncommitted changes. Agent instructions and the step prompt define its job. Bound inputs and file contents are untrusted data. Normal AO permissions still apply. An agent grants no extra authority. Leave branch changes, commits, PR management and any authorised publication to the lead.

### Assign dependent edits in sequence

Use [writers.yaml](../backend/internal/workflow/testdata/writers.yaml) as a starting point. Adapt the files, prompts and harness settings to the task. The example assumes a Go fixture with a faulty `Double` function. Both writers run only when `$ctx.assign` is true. A promptless start or fork skips the writers and the lead assignment while keeping Implementation monitoring active.

1. The implementer edits only `double.go` and submits a `Change` record such as `{"file":"double.go","summary":"Doubled the argument"}`.
2. The test author receives the record through `change: $implementation`, reads the edit in the same checkout and adds coverage in `double_test.go`. The step starts after the first agent submits a valid result and its turn completes successfully.
3. The example calls `ao.implementation@1` with the original brief and files. Ask the lead in the brief to check the existing edits and finish the task. The built-in keeps its native review route and the task’s separate Auto Review and Auto Merge settings.

Use ordered steps whenever agents depend on each other’s edits. A `parallel` group works well for independent inspection or review. Its agents can see each other’s changes and there is no automatic isolation or rollback.

If a custom writer’s turn ends without valid output or is interrupted, check **Run** and inspect the checkout before assigning further work. AO blocks the dependent step. Restart looks up the original request and cannot turn an edit alone into success. AO can retry a proven unsent launch. AO can request a bounded correction after a missing result only for a verified, reserved panel member. Correct ordinary submission errors in the same turn.

### Inspect without editing

Ask analysis agents to leave the checkout unchanged and return their work through the result channel. All panel reviewers, including custom ones, inspect only the assigned comparison and ignore local edits. A local review that omits an optional `pr` input can inspect uncommitted changes without modifying them. If the comparison is unavailable, report the block without voting.

Declare `PullRequest: {url: Text, repository: Text, head: Text, base: Text}` under `types`. Another record name with the same fields works too. AO resolves the actual repository, including a registered workspace child. Reviewers inspect the supplied commits using their usual Git and provider tools. The general reviewer receives the PR alone, intent also receives the prompt and attachments, compliance receives the approved spec, and security is asked to inspect related source.

The caller binds the result of `ao.reserveReview` as `$pr`, passes `pr: $pr` to the panel and submits `{pr: $pr, report: $panel.report}`. The record describes a comparison. Only the service can reserve or publish a review. A change to either commit invalidates the pass.

## Add a performance reviewer

Copy the four-reviewer panel to `team.review-panel@2`. On **Canvas**, choose **Add branch → Performance · New independent agent**. The new branch starts with the first compatible reviewer’s harness, model and effort. Check those settings and edit the agent instructions and step prompt. Under **Edit inputs**, use **Connect files** to include the supplied attachments if needed.

Keep the **PR** binding to the workflow’s pull request. A missing connection can be saved as a draft. After validation, choose **Check Performance** to return to the step, reconnect the input under **Receives** and validate again. Use **Move earlier** or **Move later** to change the order. Choose **Undo** to keep Performance last for the example below.

For the equivalent YAML with just the PR, keep the panel’s record types and validation. Add this declaration at the top level.

```yaml
agents:
  performance-reviewer:
    harness: claude-code
    model: performance-model
    effort: default
    instructions: Inspect the assigned commits for performance regressions. Leave the checkout unchanged.
    inputs: {pr: PullRequest}
    returns: ReviewResult
```

Replace the illustrative model with the one configured for the fifth reviewer. Append this branch under `parallel`.

```yaml
- id: performance
  agent: performance-reviewer
  session: fresh
  prompt: Check for quadratic work.
  with: {pr: $in.pr}
  returns: ReviewResult
```

Keep the single mandatory join and aggregation. Bind each branch to the same PR.

Publish the panel copy. In a fresh [Implementation copy](workflows.md#build-design-first-with-a-review-panel), choose **While running → Review workflow → team.review-panel@2** and **Replace native review with panel**. This fills the roster in branch order. If editing the panel call in YAML, put the ordered roster alongside `with`. Keep the existing pass, evidence bindings and submission action.

```yaml
call: team.review-panel@2
roster: [general, intent, compliance, security, performance-reviewer]
```

Publish the new Implementation revision, then update **Build** in a new Design first revision and publish that caller. Existing tasks and approved items keep their original versions.

Select the published Design first caller with Auto Review enabled. Check that **Performance** is supporting reviewer 4. Compare the five agents, their models, effort and accounts. A default agent setting can keep a compatible selection. If you started with the original four reviewers, expect an addition. Choose **Use these reviewers**, inspect **Compare settings**, then try **Undo** and apply again. Project and queue defaults stay unchanged. Confirm the GitHub publisher separately before starting or marking a draft pending.

The caller checks every current-pass receipt and reconstructs the verdict, changes and suggestions before one guarded publication. An incomplete panel, changed head or altered aggregate cannot approve the change.
