# Project workflows

Read `ao guide workflows` for the complete [authoring sequence](../guides/workflows.md).
Use `--project "$AO_PROJECT_ID"` on each catalogue command.

- `list` shows refs, kinds, storage revisions and role presets.
- `get --ref ID@VERSION` reads source and presets. Add `--example` for a template.
- `copy --base ao.implementation@1 --ref team.my-build@1` creates a fresh host draft.
- `draft --file workflow.yaml` creates from YAML. To edit, pass the same
  `--ref` and the `--revision` from get. Use `--file -` for stdin. Omit
  `--presets` to preserve overrides. Read again after a conflict.
- `validate --ref ID@VERSION --revision N` and `preview --ref ID@VERSION --revision N --base ao.implementation@1`
  check the saved source. Use `--file` for in-memory checks.
- Report changes and validation issues, then hand off in Workflows → Drafts.
  Only an operator can publish, delete, approve execution, consent to reviewers
  or a publisher, decide or recheck.
- `ao workflows run SESSION` reads pinned evidence without starting a run.
  Assigned nodes use `inputs`, `save --ref ARTIFACT_ID --output NEW_FILE`
  and `submit --file result.json` for their own assignment.
