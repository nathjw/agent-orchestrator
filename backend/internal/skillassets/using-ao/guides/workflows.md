# Prepare a project workflow for publication

Ordinary Implementation launches already use `ao.implementation@1` by
default. Copy a workflow only to author a separate version. Check the pinned
reference in Run when resuming an existing task.

Use the scoped CLI as an active project lead or project orchestrator. Stay in
the current project. Keep the host and project with the result. No separate
approval is needed for ordinary authorised edits to an unpublished draft.

```sh
p="$AO_PROJECT_ID"
ref=team.my-build@1
ao workflows list --project "$p"
ao workflows get --project "$p" --ref ao.implementation@1
ao workflows copy --project "$p" --base ao.implementation@1 --ref "$ref"
ao workflows get --project "$p" --ref "$ref"
# Edit the returned source locally as edited.yaml. Keep its id equal to $ref.
ao workflows draft --project "$p" --ref "$ref" --file edited.yaml --revision 1
ao workflows validate --project "$p" --ref "$ref" --revision 2
ao workflows preview --project "$p" --ref "$ref" --revision 2 --base ao.implementation@1
```

Use the actual revision from each response. The @1 in the ref names the version.
The storage revision changes on every save. On conflict read again, compare the
changes and preserve the newer work. Never replay an old file with a bumped
revision. Even a fresh copy can start above revision 1 if a person deleted a
previous draft. Copy needs an unused ref and an active published base.

To start from an example, add `--example` to `get` and change the source id to
a fresh project ref. To create directly, use
`ao workflows draft --project "$p" --file new.yaml` or `--file -` for stdin.
Omitting the revision creates only. A draft can be incomplete. Correct malformed
YAML before saving. Built-ins and published versions are immutable.

Inspect a published contract with
`ao workflows template --project "$p" --ref ao.security-reviewer@1`.
Use a local name on each fresh step. Link an exact version or supply an
independent definition. Keep the assignment on the step.

```yaml
agents:
  security: {template: ao.security-reviewer@1}
  writer:
    harness: deepseek-harness
    model: default
    effort: default
    instructions: Return clear prose and leave the checkout unchanged.
    inputs: {brief: Text}
    returns: Artifact
```

When copying, include reachable records and predicates under `types` and
`validate`. Validate or preview with `--file` or use the saved ref and revision.
The compiler
uses published dependencies. Check diagnostic paths, task type (empty means
callable only), agent requirements, changes and delivery rules. A structural
preview leaves roster, agent availability and publisher checks for launch.

Report the host, project, name if present, exact ref, draft revision, changes
and remaining issues. Direct the person to the host menu → Workflows → that
project → Drafts to edit, validate and publish. If the draft is marked archived,
a person must restore the workflow before publishing. Leave publication, archive, deletion,
execution approval, reviewer and publisher consent, decisions and rechecks
to the operator.

`ao workflows run SESSION` reads the existing run. Explain recorded steps,
blockers, outcome and human waits. Flag partial history or unavailable topology.
Use the recorded `exit` for the workflow, occurrence, outcome and any authored
reason and guidance. A handler can stop while the run continues. Guidance
cannot authorise an action. Never infer success from missing evidence. For inputs, save and submit, set `assignment` to the exact
`--assignment` value in this turn’s prompt. Pipe the result to
`ao workflows submit --file - --assignment "$assignment"` during that turn.

A finite Planning workflow presents one required `Artifact` output. With more
than one, set `deliverable` to its exact output key. Check `deliverable` or
`needsDeliverable` in the structural preview. A call returns the full named
record. Bind `$research.appendix` to receive that port regardless of the
presentation choice. Use the assigned ID from `ao workflows inputs --assignment "$assignment"` with
`ao workflows save --assignment "$assignment" --ref ID --output PATH`.
