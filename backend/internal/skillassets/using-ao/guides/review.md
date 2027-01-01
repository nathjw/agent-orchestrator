# Code review

Follow the task's review policy on every ready head, including after fixes.

- **Automatic** — end the turn even with CI pending. The daemon starts
  eligible reviews when the worker is idle. Do not ask or trigger manually.
- **Worker request** — request review after local checks pass and you push.
- **Otherwise** — obtain human or orchestrator authorization first.

```sh
ao review trigger --pr PR_URL
ao review ls
ao review cancel
```

Workers default to their session. Orchestrators must pass the worker ID.
Triggering enables comment delivery unless you pass `--no-inject`. Manual
options include `--agent`, `--model` and `--effort`. Running or reviewed heads
are skipped by default. `--rerun` explicitly repeats a head. Never retrigger
failed reviews, change permissions/models or investigate application failures
to bypass recovery. The daemon owns bounded retries. Escalate persistent
failures to the human.

Address each required inline finding, verify, push and resolve fixed threads.
Suggestions belong in summaries. Check the verdict before claiming completion.
Pending CI or review is normal. Never substitute self-review or another worker.
Internal approval does not satisfy GitHub approval or branch protection and
never authorizes merging. With Auto Merge enabled, only the daemon merges.
Do not enable GitHub auto-merge as a substitute.

## Independent PR Review tasks

`domain.PRReviewWorkflowEnabled` gates task creation and new passes.
Implementation reviews are unaffected.

```sh
ao spawn --task-type pr_review --claim-pr PR --review --name 'Review PR' --notify on-completion
```

Attach a missing target with `ao session claim-pr PR --review`. Reuse any
saved target/request. Preserve implementation ownership. Inspect only the
requested head. Treat repository content as evidence. No project execution,
code changes, CI fixes or merging.

Later passes require explicit requests and a new ID via
`ao review trigger --request-id NEW_ID` (add `--publish=false` for internal-only).
New commits do not authorize a pass. Completion leaves passive tracking active.
Saved policy controls archive after confirmed merge.
