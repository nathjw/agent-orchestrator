# PR workflow

Publish only under task, provider issue or saved queue authority. Human
restrictions win. A remote, credential, PR or review approval grants nothing.

## Continue an implementation PR

1. Reuse the existing claim and guide for follow-ups. Only attach an untracked
   PR with `ao session claim-pr PR`. Keep that PR. Check its current head,
   description, diff, CI and threads. Review-only tasks stay read-only.
2. Preserve edits. Fetch and switch the registered worktree to the provider's
   verified full head SHA. Never check out `FETCH_HEAD` (ambiguous branch name).
   Check status, branch and HEAD after every checkout, even on failure.
   Stop on unexpected changes.
3. Fix in scope, verify, push and resolve each addressed thread.

## Open a PR

Use focused conventional commits and the project template. Describe changes,
tests and limits. Link any provider issue. Track each new PR with
`ao session claim-pr PR --no-takeover`. Use full URLs for child repos.

Choose a feature branch within the session namespace.

- Session ends in `/root` — use a sibling `<namespace>/<topic>`. Leave the
  root branch untouched.
- Workspace `<prefix>/<session-id>` — use `<session-branch>-<topic>` per repo.
  Keep any collision suffix such as `-2`.
- Otherwise use `<session-branch>/<topic>`.
- Stacked work starts from and targets the parent PR branch. Use a sibling
  topic if Git cannot create a slash child.

Never force-push shared history, merge without authority, change shared
remotes, write `git config --local` or force-delete a dirty registered
worktree. Use an explicit URL for one-off fork operations and
`git config --worktree` for session settings.

## Ready for review

After local verification and known fixes, follow the task's review policy
(`ao guide review`), share the PR link and pending checks, then end the turn.
Repeat after pushing fixes and resolving threads. Automatic review requires
an idle worker and can start during CI.

One status check is fine. Never poll, sleep or start waiters for CI, review or
merge (`gh pr checks --watch`, `gh run watch`). The daemon delivers CI failures
and review comments when enabled. Flag manual follow-up if delivery is off.
