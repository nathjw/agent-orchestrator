# OpenCode 2 reviewer Chat and approval settings

Owner-authorized extension, 2026-11-22. Implement after the reviewer inspection
allowlist (`1651ae43a5`); ready-to-merge sidebar correction is `a17b421949`.

Status: implemented in `081075aca6`. Unit/transport, real OpenCode and local-model
checks and native desktop verification are recorded in VALIDATION.md. Deployment
provenance is recorded in DAEMON.md.

## Intended behavior

- OpenCode 2 may use the existing reviewer-owned Chat service and UI, alongside
  its retained Terminal adapter. New reviewers prefer Chat; existing reviewers
  keep their saved interface until an explicit subsequent pass selects another.
- An absent/default reviewer approval setting retains AO's restricted inspection
  and review-submission policy. Explicit Auto, Accept edits and Bypass settings
  use the harness's corresponding approval behavior, in either interface.
  Bypass explicitly permits edits and general shell commands in the worker's
  worktree. Other reviewer harnesses retain their existing policies.
- Chat reuses the review owner, request prompt/environment, provider model/effort,
  persisted history, cancellation, result submission and recovery boundaries.
  Replacing a Terminal reviewer starts a fresh Chat conversation and preserves
  previous review results; seamless native Chat/Terminal handoff is not promised.
- The desktop remains remote-only. No provider, Cloud, telemetry or local daemon
  capability is added. No ASB installer change or database migration is expected.

## Implementation and verification

1. Share the existing OpenCode 2 reviewer permission overlay between native and
   ACP launches. Add the small optional read-only binding to the shared native
   ACP wrapper; do not duplicate the transcript or permission policy.
2. Opt the reviewer into Chat, propagate configured approvals, and retain the
   restricted default while honoring explicit modes only for OpenCode 2.
3. Expose interface choice for a subsequent OpenCode review pass using the
   existing trigger API. Preserve replacement rollback and busy-review guards.
4. Test launch/restore, selected approval settings, allowed/denied commands,
   cancellation, provider identity and results. Run relevant backend/frontend
   suites, private-profile checks, builds and the thin artifact audit.
5. Verify with isolated native desktop fixtures and a disposable ASB review using
   the configured local model. Build/deploy the private bundle with the existing
   root scripts; avoid interrupting the user's active reviews. Record exact
   implementation references, deployment provenance and remaining gaps in the
   change ledger and validation record.

The command inventory came from 47 shell tool calls in the existing reviewer.
It included denied `gh pr view`, `git branch -a`, `git merge-base`, `git remote -v`,
`git rev-parse`, `ls` and `grep`/`head` calls. The allowlist preserves mutating
command/ref/redirection restrictions and does not generally allow curl, sed,
find or tool execution hooks. `git pr view` is spelled `gh pr view` in the log.
See the official [Git branch documentation](https://git-scm.com/docs/git-branch)
and [GitHub PR view flags](https://cli.github.com/manual/gh_pr_view) when extending
the literal branch-listing and non-browser inspection shapes.
