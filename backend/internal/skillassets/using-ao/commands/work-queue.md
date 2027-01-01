# Drafts and pending work

Scheduled Chat has no queue access unless the current brief grants draft
creation. In that case use `ao work-queue raise --project PROJECT_ID
--lane LANE_ID --request-id STABLE_ID --title TITLE --description TEXT`.
Use the granted destination, reuse the same ID and content on retries, and
return the receipt's item ID and link. Leave drafts for human review unless
the current brief explicitly allows marking them pending. With that grant, use
`ao work-queue mark-pending ITEM_ID --project PROJECT_ID --revision ITEM_REVISION`
only for your own unchanged drafts from this run. Use the creation receipt's
`itemRevision` and never retry with a newer revision. Pickup may be immediate.
No other queue operations are permitted.
The remaining instructions apply to ordinary project agents.

Use these commands only for authorized work in your current project. A live,
unlocked, unarchived project agent can manage earlier drafts and pending items
before pickup. The original creator attribution is retained. The commands use the scoped CLI
transport, including inside sandboxes. A caller header alone is insufficient.

```sh
ao work-queue raise --request-id plan-1 --title 'Reconnect' --description-file brief.md --category bug --attach screenshot.png
ao work-queue list
ao work-queue read ITEM
ao work-queue edit ITEM --revision 1 --title 'Reconnect to the selected host'
ao work-queue edit ITEM --revision 2 --description-file refined-brief.md
ao work-queue delete ITEM --revision 3 --yes
```

`read` returns structured JSON containing the full description (`item.prompt`),
ID, project, revision, title, category, lane, draft/state, settings, attachment
references and `raisedByAgent`. Read the latest state before editing or deleting.
Use the explicit revision from that read. `edit` returns the item at its new
revision and the applied field names. `delete` returns ID, deleted revision and
`deleted: true`. Without `--yes`, deletion uses a confirmation prompt; a declined
or noninteractive prompt returns `deleted: false` without deleting anything.

Edits can supply `--title`, `--description` or `--description-file`, `--category`
(feature, bug, chore, other), and `--lane LANE_ID`. Omitted fields are preserved.
Empty required content is rejected. Moving lanes appends the item to that lane;
otherwise its identity and queue position are preserved.

## Mark pending or return to draft

Read the saved brief, settings, files and dependencies first. Mark work pending
only with explicit user authorization. An active lane can pick it up immediately.
To change pending work, return it to draft before editing. Leave it in draft
unless the user also authorized scheduling the revision.

```sh
ao work-queue read ITEM
ao work-queue return-to-draft ITEM --revision 4
ao work-queue edit ITEM --revision 5 --description-file revised.md
ao work-queue mark-pending ITEM --revision 6
```

Use the actual `item.revision` from each read or successful change. Both forms
have `item.state` set to `pending` before pickup. Only a draft has `item.draft`
set to true. Each transition returns the saved item and `changedFields: ["draft"]`.
The scoped API accepts `revision` and `transition` (the command name) together
without edit fields. Promotion validates the saved workflow again.
`WORKFLOW_READERS_CHANGED` leaves the draft unchanged. Review the reader accounts,
models and efforts before saving a new revision. Returning to draft works even
when readers are unavailable, so you can repair or clear the workflow. It clears
publisher consent. If required, the person must supply it again in the editor.

## Workflow proposals

```sh
ao work-queue raise --request-id trial-1 --title 'Reconnect' --description-file brief.md --workflow ao.implementation@1
ao work-queue read wq-trial-1
ao work-queue edit wq-trial-1 --revision 1 --workflow team.build@1
ao work-queue edit wq-trial-1 --revision 2 --clear-workflow
```

Propose one exact `ID@VERSION` from the project's host. It must be a built-in
or published project revision that can run as the saved task type with its
existing settings. For example, `ao.implementation@1` requires Implementation
and `ao.planning@1` requires Planning. Callable-only workflows cannot be selected.
If the choice does not fit, ask the person to review the item in the editor.

Omit `--workflow` on raise for project defaults. An exact retry must repeat
the same choice or omission. Omit both workflow flags on edit to preserve the
selection. Use `--clear-workflow` alone on edit to restore **Default**, even
if the project's current defaults name a workflow.

The API accepts only the reference in `workflowRef`. An empty string clears
it on edit. Null is invalid. Check `item.settings.workflowRef` on raise, read
or edit and `items[].workflowRef` on list. A draft may omit its reference. Approval pins Implementation to
`ao.implementation@1` unless a compatible revision was selected. A workflow
edit reports `workflowRef` in `changedFields`. The daemon resolves the snapshot.
A person can change **Workflow** before approval, when the daemon validates it
again. A draft cannot start, even in a running lane.

## Dependencies

Use the item IDs returned by `raise` or `ao work-queue list`. This follow-up
depends on the reconnect draft raised above.

```sh
ao work-queue raise --request-id plan-2 --title 'Test reconnect' --description 'Verify reconnection' --depends-on wq-plan-1
```

Repeat `--depends-on ITEM_ID` for each prerequisite, up to 1,000 distinct items
from any lane in this project. Self-links and cycles are rejected. For an exact
retry, keep the same IDs in the same order.

On `edit`, supply the full replacement set with `--depends-on`. Omit the flag
to preserve all links or use `--clear-dependencies` to remove them all. The two
flags are mutually exclusive. The API uses `dependencyIds` and accepts `[]`
to clear. A dependency edit reports `dependencyIds` in `changedFields`.

Read and mutation responses include saved links in `item.dependencyIds` and
`item.dependencies` when present. A person can review and change **Depends on**
in the editor before approval. The queue waits for every prerequisite to succeed.
A cancelled prerequisite keeps the item blocked.

## Attachments

Use the exact `item.attachments[].path` reference from `read`, never a display
filename. The references are scoped to one item. Files and registered artifacts
belonging to other items or sessions are not deleted.

- No attachment flags: preserve all saved files.
- `--attach FILE` (repeatable): append uploads to the saved files.
- `--remove-attachment PATH` (repeatable): remove selected saved references.
- `--keep-attachment PATH` (repeatable): replace the retained set with exactly
  these references. Combine with `--attach` to replace selected files.
- `--clear-attachments`: retain no saved files. Combine with `--attach` to replace
  all files. Do not combine clear, keep-list and removal modes with each other.

The resulting list supports 8 files. New uploads are limited to 10 MiB combined
per command; the saved list retains the existing 100 MiB total bound (50 MiB per
file for human uploads). Descriptions are UTF-8, up to 100 KiB; titles are up to
120 characters and are required when raising a new item. The daemon API uses a complete `attachments` replacement list
of saved `path` references and uploads; omission preserves and `[]` clears.
Edits reject null fields. On raise, null `attachments` and `category` are
treated as omitted. Both commands reject a null `workflowRef`.

## Conflicts and retries

Only unstarted drafts and pending items are eligible. Edit and delete require a
draft. Concurrent edits, transitions, pickup or deletion invalidate the revision. `WORK_QUEUE_CHANGED` or
`WORK_QUEUE_NOT_DRAFT` is a conflict: inspect and discuss the new state rather
than silently retrying with a fresh revision. `WORK_ITEM_NOT_FOUND` means the
item is missing/already removed, not that this request deleted it.

The transport replays a cached response for an identical transport request.
Repeating an edit command with the old revision conflicts after a successful
edit; repeating deletion returns not found. Neither operation creates an item
or resurrects a deleted draft. If the result was lost, read to reconcile before
any further authorized change. Do not rerun `raise` to recover an edit/delete.
Every deleted work item ID is retired across projects, including human deletion
before any agent mutation and deletion after promotion: creation with that
request ID returns `WORK_QUEUE_ITEM_RETIRED` (409). Use a fresh request ID for a newly
authorized proposal. Retained audit rows are never overwritten.

Changing eligibility does not start or stop the queue, resume a paused lane
or cancel work. Use the editor for lead and reviewer settings, Auto Review,
Auto Merge, the item **Parallelisable** flag and lane **Max concurrency**
(default 2). Never rewrite an admitted or running brief. Guide its existing lead
through the saved workflow instead.

## Task types in the editor

The human Work queue editor can create and edit unstarted drafts as Implementation,
Planning or PR Review. Planning offers an optional expected output. PR Review
requires a target PR and review brief, displays requested reviewer configuration,
and defaults to auto-archive after confirmed merge. Planning and PR Review omit
implementation Auto Merge and automatic fixing. Harness settings and permissions
remain ordinary launch settings. Running tasks cannot change type.

A workflow proposal leaves the task type, target, reviewer roster, automation and
project defaults unchanged. Reading a draft returns its saved `settings.taskType`,
`settings.requestedOutput` and `settings.review` when applicable.
