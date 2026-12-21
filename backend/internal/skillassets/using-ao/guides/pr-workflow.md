# PR workflow

This guide explains procedure. Publishing still requires authority from the task,
provider issue workflow or saved queue policy; direct human restrictions win.
A remote, credential, existing PR or review approval alone is not permission.

## Continue an existing implementation PR

1. Attach it with `ao session claim-pr PR`. Inspect its description, diff, CI and
   review threads. Keep the existing PR; do not create a replacement.
2. Preserve local edits, fetch the PR, and switch the registered worktree to the
   provider's verified full head SHA. Never check out `FETCH_HEAD`: a branch with
   that name can cause an unexpected partial checkout. Check status, branch and
   HEAD after every checkout, including a failed one; stop on unexpected changes.
3. Implement scoped fixes, verify, push and resolve every review thread fixed.
   Review-only work does not enter this implementation lifecycle.

## New authorized PR

Use a feature branch, focused conventional commits, and the project's PR template.
Describe the change, tests and limitations; link the provider issue when present.
Do not force-push shared history or merge without authority. Track the PR with
`ao session claim-pr PR --no-takeover` so daemon automation can find it.

Keep branches inside the session namespace:
- Session branch ending in `/root`: independent topics are siblings,
  `<namespace>/<topic>`, never `<namespace>/root/<topic>` or the root itself.
- Workspace branch `<prefix>/<session-id>` (including collision suffix `-2`):
  use `<session-branch>-<topic>` in each registered repository. Keep the entire
  collision suffix; explicitly claim child-repository PRs using their full URLs.
- Otherwise use a child of the session branch, `<session-branch>/<topic>`.
- Stacked work starts from and targets the parent PR branch. Use a sibling topic
  if Git cannot create a slash child. Do not merge either PR unless authorized.

Linked worktrees share Git configuration/remotes with the human checkout.
Do not add/remove/change remotes or write `git config --local`. Use an explicit
URL for one-off fork operations and `git config --worktree` for session settings.
Never force-delete a dirty registered worktree.

For review launch policy and the distinction between internal and provider
approval, read `ao guide review`. Follow the policy supplied for this task.

## When a tracked PR is ready

Finish local verification, claim the PR and follow the task's review policy.
Once you have handled known failures and comments, share the PR link and any
pending checks, then end the turn. Automatic review needs an idle session and
can start while CI runs. Repeat after pushing fixes and resolving addressed threads.

Leave monitoring to the daemon. Do not run `gh pr checks --watch`, `gh run watch`,
polling loops, sleeps or background waiters for CI, review or merge. A one-time
status check is fine. When enabled, the daemon delivers CI failures and review
comments for you to address. If delivery is off, flag any manual follow-up.
