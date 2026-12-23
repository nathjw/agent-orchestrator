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
- A completed reply is one JSON object up to 256 KiB including lists. Records are returned directly. Scalar and list results use a single `value` field. A top-level `Artifact` uses a single `content` string and AO pins the bytes. Nested artifacts use exact supplied IDs. A reader cannot issue decisions, service receipts, heads or snapshots. Invalid replies allow one correction on that branch. Uncertain execution requires receipt reconciliation.
- Roles share the task workspace and ordinary AO tools. Pipe the result to `ao workflows submit --file -` during the assigned turn. Neither an instruction nor a result authorises a lead turn, review publication or merge.

## Select committed source

Put `sourceScope` in the **root workflow YAML** alongside `inputs` and `steps`. Use **Validate and preview** to check the selection before publishing a new revision. Calls inherit the root selection. Leave out either section you do not use.

```yaml
sourceScope:
  design:
    repository: agent-orchestrator
    required:
      - backend/internal/service/workflow/task_agents.go
    optional:
      - docs/workflow-roles.md
  review:
    repository: agent-orchestrator
    required:
      - backend/internal/service/workflow/panel.go
    optional:
      - backend/internal/service/workflow/github.go
```

- **Design** readers bind `source: $ctx.source`. The daemon captures the session worktree's committed HEAD at launch. In a workspace, select the registered child by name, or explicitly choose `__root__`. A single repository needs no name. For small single repositories only, omitting the design section selects the committed tree under the same limits.
- **Review** uses the reserved pass's source at the provider head. The PR must match exactly one registered repository and its session checkout. If the registered origin has moved, GitHub must confirm the same repository ID and current name for both URLs. The optional repository name narrows that match. Omit the name for PRs across repositories with the same required paths. Omit the review section to select changed paths present at the head. For a deletion-only PR, select relevant surviving files explicitly.
- An explicit list replaces the automatic source selection. The PR diff still covers the full change. Only a reader with a bound Snapshot receives source files, repository name, commit and optional omission reasons. A document workflow with no source binding or PR review needs no checkout.

Use up to 64 distinct literal file paths per section, each at most 512 UTF-8 bytes relative to the selected repository. Use forward slashes. Globs, traversal, Git metadata, symlinks, submodules, other repositories, binary files and untracked data are unavailable. Dirty edits never change the committed bytes. No reader gets a filesystem or shell.

List at least one **required** file. The daemon reads required files first, then **optional** files in order. Each file must be UTF-8 text without NUL bytes, at most 256 KiB. Selected source has a 1 MiB budget including JSON quoting. The encoded reader input, including diff, attachments and source, must fit 4 MiB. A large diff reduces the source allowance. The daemon never sends a partial file or diff.

A missing or oversized required file blocks assessment. Check the named repository, commit and path, restore missing Git objects, or publish a narrower selection for a new run. Use `sourceEvidence.omitted` in the reader input to identify optional files skipped and why. Source and diff bytes are pinned with the run. Restart and correction attempts reuse those bytes. A changed PR head or base cannot reuse the prior comparison for publication.

## Add a performance reviewer

Copy the four-reviewer panel to `team.review-panel@2`. Keep its record types and validation. Add this declaration at the top level.

```yaml
roles:
  performance-reviewer:
    harness: claude-code
    model: performance-model
    effort: default
    instructions: Check the diff for performance regressions.
    inputs: {head: Head, diff: Artifact}
    returns: ReviewResult
```

Replace the illustrative model with the one configured for the fifth reviewer. Append this branch under `parallel`.

```yaml
- id: performance
  agent: performance-reviewer
  session: fresh
  prompt: Check for quadratic work.
  with: {head: $in.head, diff: $in.diff}
  returns: ReviewResult
```

Keep the single mandatory join and aggregation. Pure transforms may prepare inputs before the group. For example, insert `{id: prepared, transform: {patch: $in.diff}}` and bind the new branch's diff to `$prepared.patch`. AO checks that the projection comes from the reserved diff.

Publish the copy. In the [Implementation copy](workflows.md#create-and-use-a-project-workflow), change the panel call and add its ordered roster alongside `with`. Keep the existing pass, evidence bindings and submission action.

```yaml
call: team.review-panel@2
roster: [general-reviewer, context-reviewer, spec-reviewer, security-reviewer, performance-reviewer]
```

Match the task's enabled primary and supporting reviewers in this order, including the new harness, model and effort. Retain the authorised GitHub primary. The caller checks every current-pass receipt and reconstructs the verdict, changes and suggestions before one guarded publication. An incomplete panel, changed head or altered aggregate cannot approve the change.
