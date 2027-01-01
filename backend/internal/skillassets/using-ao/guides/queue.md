# Work queues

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

## Propose work

`ao work-queue raise --request-id UNIQUE_ID --title TITLE --description TEXT`
saves a draft. Use `--description-file FILE` for a long brief,
`--attach FILE` for up to 8 attachments/10 MiB combined, and `--category` or `--lane`
as needed. Reuse request IDs only for exact retries.

Use `--workflow REF` on `raise` or `edit` to propose a compatible built-in
such as `ao.implementation@1` or a revision published in this project.
Omission uses project defaults on raise and keeps the saved choice on edit.
Use `--clear-workflow` on edit to restore **Default**. For Implementation this
resolves to `ao.implementation@1`. Check `item.settings.workflowRef` with
`read` after approval. If an upgraded item asks for review, leave the
approval and saved selection to the person.

Use `ao work-queue list` to find lane and item IDs. Repeat `--depends-on ITEM_ID`
on `raise` or `edit` for prerequisites in any lane of this project. On edit,
the list replaces all prerequisites. Omit it to preserve them or use
`--clear-dependencies` to remove them all. Every prerequisite must succeed.
Cancellation blocks admission.

## Change work before pickup

Read the brief, settings, dependencies and revision with `ao work-queue read ITEM`.
With explicit user authorization to run that work, use
`ao work-queue mark-pending ITEM --revision REV`. A running queue may pick it up
immediately. This does not start a stopped queue or resume a paused lane.

To revise pending work, first use `ao work-queue return-to-draft ITEM --revision REV`.
Use the new revision from each response. Edit a draft with
`ao work-queue edit ITEM --revision REV --title TITLE` or `--description-file FILE`;
delete with `ao work-queue delete ITEM --revision REV --yes`. Read before changing
and review conflicts instead of silently retrying. Omitted fields/attachments
remain. Consult `using-ao/commands/work-queue.md` before replacing attachments.
Mark the revised draft pending only if authorized. If pickup wins, guide the
existing lead. Leave task type, reviewers and automation settings to the person.

## Supervise existing work

The daemon records starts, queue transitions and successful lead turns without
waking the supervisor. Check the saved milestone separately.
For a decision, run `ao work-queue inspect ITEM --summary` once. Check the brief,
restrictions, current PRs and latest lead result. Use `ao work result REQUEST_ID`
for the exact response and artifacts. Ask the human once about unclear authority.

Leave routine CI, review and conflict delivery to the workflow. For a retry
decision, confirm the same failure still needs action and a retry is permitted.
Guide only the existing lead with
`ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue`.
Steer corrects active Chat work. Queue waits and supports Terminal. The result
stays on the receipt. Do not poll or create replacement leads.

The lead's saved workflow authorizes its publishing scope. Implementation leads
commit, push, open/update and explicitly claim their PRs; satisfy CI and configured
reviews. With Auto Merge enabled the daemon owns merging. Follow-up work after a
merge uses a fresh branch from the current default unless instructed otherwise,
then opens/claims the new PR in the same session namespace. Planning and PR Review
keep their distinct completion policies; they do not inherit implementation fixing.

Human Stop, local-only/read-only restrictions, holds and queue cancellation win.
The daemon owns bounded application retries. Never diagnose or delegate diagnosis
of daemon/reviewer/harness failures, retrigger failed reviews or widen permissions
as a workaround. Persistent failures need human intervention. Keep the existing
lead and report the blocker honestly.
