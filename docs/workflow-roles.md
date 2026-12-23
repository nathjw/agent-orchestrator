# Define a task agent role

Open **Edit workflows** in the project. To reuse a built-in contract, add an Agent step and choose its role, then edit **Task agent presets**. To introduce a different contract, use **types** for the records and **Custom fresh roles** for the reader. Enter a unique name, select **Add fresh role**, and set the harness, model, effort, instructions, inputs and return type. Choose that role on a fresh Agent step and check each binding. **Validate and preview** shows the reader settings, ports, output contract and host availability. **Publish** saves an immutable revision without running it.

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
    instructions: Assess architecture and cite supplied files.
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

Select `team.assessments@1` under **Planning** in New task or queue settings and attach UTF-8 documents. It calls the assessor twice in parallel. The writer receives both assessments in declared order, any files cited in them, and the combined safety flag. It produces a document for normal human acceptance. The assessor alone is callable only. Publish a new version and update the caller explicitly to change a pinned role. Default and omitted selections keep the usual executor.

## Contract rules

- Define each new role in the document using it. Names must be unique across reachable documents and cannot replace presets. Calls can reuse the same published revision. Use `--presets` only to configure predefined readers.
- Use `Text`, `Bool`, `Int`, named closed records, `{enum: [a, b]}` fields, `T[]` lists and `T?` optional fields. Use the same record shapes and predicates across calls. The step's `returns` must match the role. Declare every input, including prompt and file ports. Bind only the values the reader needs.
- A completed reply is one JSON object up to 256 KiB including lists. Records are returned directly. Scalar and list results use a single `value` field. A top-level `Artifact` uses a single `content` string and AO pins the bytes. Nested artifacts use exact supplied IDs. A reader cannot issue decisions or service receipts. Invalid replies allow one correction on that branch. Uncertain execution requires receipt reconciliation.
- Roles share the task workspace and ordinary AO tools. Pipe the result to `ao workflows submit --file -` during the assigned turn. Neither an instruction nor a result authorises a lead turn, review publication or merge.

## Work in the shared checkout

Design and review agents each have their own AO conversation and share the lead’s branch and worktree. They have normal AO permissions and can see local edits and other repositories. Assignment inputs describe the requested work. They provide no confidentiality boundary. Ask agents to leave the checkout unchanged.

Declare `PullRequest: {url: Text, repository: Text, head: Text, base: Text}` under `types`. Another record name with the same fields works too. AO resolves the actual repository, including a registered workspace child. Reviewers inspect the supplied commits using their usual Git and provider tools. The general reviewer receives the PR alone, intent also receives the prompt and attachments, compliance receives the approved spec, and security is asked to inspect related source.

The caller binds the result of `ao.reserveReview` as `$pr`, passes `pr: $pr` to the panel and submits `{pr: $pr, report: $panel.report}`. The record describes a comparison. Only the service can reserve or publish a review. A change to either commit invalidates the pass.

## Add a performance reviewer

Copy the four-reviewer panel to `team.review-panel@2`. Keep its record types and validation. Add this declaration at the top level.

```yaml
roles:
  performance-reviewer:
    harness: claude-code
    model: performance-model
    effort: default
    instructions: Check the diff for performance regressions.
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

Publish the copy. In the [Implementation copy](workflows.md#create-and-use-a-project-workflow), change the panel call and add its ordered roster alongside `with`. Keep the existing pass, evidence bindings and submission action.

```yaml
call: team.review-panel@2
roster: [general-reviewer, context-reviewer, spec-reviewer, security-reviewer, performance-reviewer]
```

Match the task's enabled primary and supporting reviewers in this order, including the new harness, model and effort. Retain the authorised GitHub primary. The caller checks every current-pass receipt and reconstructs the verdict, changes and suggestions before one guarded publication. An incomplete panel, changed head or altered aggregate cannot approve the change.
