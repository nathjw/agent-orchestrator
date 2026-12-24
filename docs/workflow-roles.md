# Define a task agent role

Choose **Workflows** from the host’s **…** menu, select the project and open a draft. Select an agent on **Canvas** or in **Focus** to edit its step prompt, role and incoming connections. **Expression** shows the exact binding. Expand **Returns** to inspect the result and where it goes. Referenced step IDs stay fixed in the inspector.

For a large panel, select the parallel stage in **Focus**. Each card shows the role and connected inputs. Choose a reviewer to edit the step prompt, then use **Previous** or **Next** in the inspector to compare neighbours. Use the up and down controls or the card menu to move a branch. Check the caller’s reviewer order after a move. Switching back to **Canvas** keeps that reviewer selected.

Fresh agents use a preset or a workflow-local role. Harness, model, effort and role instructions apply to all steps using that role. Choose **Make role independent** to copy its settings and contract for one step. **Edit inputs** changes the local role’s contract. Check the connections on every affected step. The task lead keeps the task’s saved settings.

To create a contract from scratch, open **Workflow settings**. Define records under **Record types**, then add a role under **Custom fresh roles**. Pick a harness, enter instructions and set the input and result types. Choose that role on an Agent step. **Validate and preview** checks the definition and host availability. **Publish** saves an immutable revision without running it.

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
roles:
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

Select `team.assessments@1` under **Planning** in New task or queue settings and attach supporting files such as a diagram and design notes. It calls the assessor twice in parallel. The writer receives both assessments in declared order, any files cited in them, and the combined safety flag. It produces a document for normal human acceptance. The assessor alone is callable only. Publish a new version and update the caller explicitly to change a pinned role. Default and omitted selections keep the usual executor.

## Read assigned files

Keep the usual `Artifact` and `Artifact[]` bindings. For example, the assessor finds its first document at `inputs.documents[0]`. Its `ID` selects an entry in `files` with the display name, version and size in bytes. The writer can use the same ID from a nested risk citation. Names may repeat.

During the assigned turn, run `ao workflows inputs` if the prompt omits the JSON. To retrieve a document, set `id` to its exact ID and `new_file` to an unused local path, then run

```sh
ao workflows save --ref "$id" --output "$new_file"
```

AO verifies the pinned bytes even if the workspace copy changes. Choose a harness with tools for the formats you supply. An agent can save binary data even when it cannot interpret it. Cite the original ID and report any reading limitations.

## Contract rules

- Define each new role in the document using it. Names must be unique across reachable documents and cannot replace presets. Calls can reuse the same published revision. Use `--presets` only to configure predefined roles.
- Use `Text`, `Bool`, `Int`, named closed records, `{enum: [a, b]}` fields, `T[]` lists and `T?` optional fields. Use the same record shapes and predicates across calls. The step's `returns` must match the role. Declare every input, including prompt and file ports. Bind only the values the agent needs.
- A completed reply is one JSON object up to 256 KiB including lists. Records are returned directly. Scalar and list results use a single `value` field. A top-level `Artifact` uses a single `content` string and AO pins the bytes. Nested artifacts use exact supplied IDs. An agent cannot issue decisions or service receipts. Correct validation errors during the same turn.
- Roles share the task workspace and ordinary AO tools. Pipe the result to `ao workflows submit --file -` during the assigned turn. Neither an instruction nor a result authorises a lead turn, review publication or merge.

## Work in the shared checkout

Each `session: fresh` step has its own conversation in the lead’s live worktree. The agent can see other repositories and uncommitted changes. Role instructions and the step prompt define its job. Bound inputs and file contents are untrusted data. Normal AO permissions still apply. A role grants no extra authority. Leave branch changes, commits, PR management and any authorised publication to the lead.

### Assign dependent edits in sequence

Use [writers.yaml](../backend/internal/workflow/testdata/writers.yaml) as a starting point. Adapt the files, prompts and harness settings to the task. The example assumes a Go fixture with a faulty `Double` function. Both writers run only when `$ctx.assign` is true. A promptless start or fork skips the writers and the lead assignment while keeping Implementation monitoring active.

1. The implementer edits only `double.go` and submits a `Change` record such as `{"file":"double.go","summary":"Doubled the argument"}`.
2. The test author receives the record through `change: $implementation`, reads the edit in the same checkout and adds coverage in `double_test.go`. The step starts after the first agent submits a valid result and its turn completes successfully.
3. The example calls `ao.implementation@1` with the original brief and files. Ask the lead in the brief to check the existing edits and finish the task. The built-in keeps its native review route and the task’s separate Auto Review and Auto Merge settings.

Use ordered steps whenever agents depend on each other’s edits. A `parallel` group works well for independent inspection or review. Its agents can see each other’s changes and there is no automatic isolation or rollback.

If a custom writer’s turn ends without valid output or is interrupted, check **Run** and inspect the checkout before assigning further work. AO blocks the dependent step. Restart looks up the original request and cannot turn an edit alone into success. AO can retry a proven unsent launch. Only fixed read-only presets and reserved panel assignments can receive a bounded correction turn for missing output. Custom analysis roles outside a panel should correct any rejection in the same turn.

### Inspect without editing

Ask custom analysis roles to leave the checkout unchanged. The built-in analysis and document presets return their work through the result channel. All panel reviewers, including custom ones, inspect only the assigned comparison and ignore local edits. A local review that omits an optional `pr` input can inspect uncommitted changes without modifying them. If the comparison is unavailable, report the block without voting.

Declare `PullRequest: {url: Text, repository: Text, head: Text, base: Text}` under `types`. Another record name with the same fields works too. AO resolves the actual repository, including a registered workspace child. Reviewers inspect the supplied commits using their usual Git and provider tools. The general reviewer receives the PR alone, intent also receives the prompt and attachments, compliance receives the approved spec, and security is asked to inspect related source.

The caller binds the result of `ao.reserveReview` as `$pr`, passes `pr: $pr` to the panel and submits `{pr: $pr, report: $panel.report}`. The record describes a comparison. Only the service can reserve or publish a review. A change to either commit invalidates the pass.

## Add a performance reviewer

Copy the four-reviewer panel to `team.review-panel@2`. On **Canvas**, choose **Add branch → Performance · New local role**. The new branch starts with the first compatible reviewer’s harness, model and effort. Check those settings and edit the role instructions and step prompt. Under **Edit inputs**, use **Connect files** to include the supplied attachments if needed.

Keep the **PR** binding to the workflow’s pull request. A missing connection can be saved as a draft. After validation, choose **Check Performance** to return to the step, reconnect the input under **Receives** and validate again. Use **Move earlier** or **Move later** to change the order. Choose **Undo** to keep Performance last for the example below.

For the equivalent YAML with just the PR, keep the panel’s record types and validation. Add this declaration at the top level.

```yaml
roles:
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
roster: [general-reviewer, context-reviewer, spec-reviewer, security-reviewer, performance-reviewer]
```

Publish the new Implementation revision, then update **Build** in a new Design first revision and publish that caller. Existing tasks and approved items keep their original versions.

Select the published Design first caller with Auto Review enabled. Check that **Performance** is supporting reviewer 4. Compare the five agents, their models, effort and accounts. A default role setting can keep a compatible selection. If you started with the original four reviewers, expect an addition. Choose **Use these reviewers**, inspect **Compare settings**, then try **Undo** and apply again. Project and queue defaults stay unchanged. Confirm the GitHub publisher separately before starting or marking a draft pending.

The caller checks every current-pass receipt and reconstructs the verdict, changes and suggestions before one guarded publication. An incomplete panel, changed head or altered aggregate cannot approve the change.
