# Work queues

## Propose work

`ao work-queue raise --request-id UNIQUE_ID --title TITLE --description TEXT`
saves a draft for human approval. Use `--description-file FILE` for a long brief,
`--attach FILE` for up to 8 attachments/10 MiB combined, and `--category` or `--lane`
as needed. Reuse request IDs only for exact retries.

Use `ao work-queue list` to find lane and item IDs. Repeat `--depends-on ITEM_ID`
on `raise` or `edit` for prerequisites in any lane of this project. On edit,
the list replaces all prerequisites. Omit it to preserve them or use
`--clear-dependencies` to remove them all. A person reviews **Depends on**
before approval. Every prerequisite must succeed. Cancellation blocks admission.

Read authorized drafts with `ao work-queue read ITEM`. Edit with
`ao work-queue edit ITEM --revision REV --title TITLE` or `--description-file FILE`;
delete with `ao work-queue delete ITEM --revision REV --yes`. Read before changing
and review conflicts instead of silently retrying. Omitted fields/attachments
remain. Consult `using-ao/commands/work-queue.md` before replacing attachments.
Do not modify executable briefs, execution settings or bypass human approval.

## Supervise existing work

The daemon starts the saved lead and subscribes to its requested-turn completion.
A startup notice is informational; do not spawn or instruct a duplicate lead.
A finished turn is not a finished queue item. Inspect the saved milestone with
`ao work-queue inspect ITEM`, then guide the existing lead with
`ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue`.
Steer corrects active Chat work; queue waits and supports Terminal. Every message
subscribes to completion; do not poll or create replacement leads.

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
