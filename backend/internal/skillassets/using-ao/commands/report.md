# ao report

Persist a meaningful worker report for durable delivery to the active project
orchestrator.

## Syntax

```text
ao report <free-form-text>
ao report --checkpoint --note <text> [output flags]
ao report --needs-input --note <text> [output flags]
ao report --stuck --note <text> [output flags]
ao report --done --note <text> [output flags]
ao report list [--project <project-id>] [--session <worker-id>] [--json]
```

Output flags are repeatable:

```text
--artifact <absolute-path>
--pr-created <pr-or-mr-url>
--pr-reviewed <pr-or-mr-url>
```

Only main project workers submit reports. Additional task agents return their
result to the caller in their final response; a requested completion callback is
automatic. Orchestrators do not report to themselves.

For a saved `ao work join` synthesis, register deliverables and return the final
response. The daemon automatically sends that turn's result/artifacts to the
original caller; do not also submit `ao report --done` or a completion ping for
it. Ordinary project assignments still use the reports below.

Queue task leads do not send free-form or checkpoint progress reports, including
milestones, PR/CI progress, review waits and retries. Keep progress updates in the
task conversation; do not replace reports with progress messages to the
Orchestrator. Use `--needs-input` for decisions or missing input, `--stuck` for
genuine blockers, and `--done` only when the saved queue workflow is complete.
Register artifacts as soon as they exist and attach them to the next blocker or
final completion report; an artifact does not require a progress report.

Notes and free-form text are limited to 1000 characters. Use one short summary
sentence and attach the detailed deliverable; do not squeeze the document into
the note. Successful submission prints the saved report ID (or returns it with
`--json`). This confirms durable recording and queuing, not that the orchestrator
has read it. Do not resend. `ao report list` reads this worker's saved reports;
`--project` reads the project list.

For assignments outside the work queue, use reports for meaningful transitions,
decisions, blockers, required input, outputs, and terminal judgment. Do not file a
report for routine commands. Outputs do not imply completion, and `--done` does
not terminate the session.

For assignments outside the work queue, attach a reviewable deliverable as soon
as it is ready, not only at `--done`:
use `--artifact <absolute-path>` on the report for the milestone that produced it,
one flag per deliverable, not its supporting files. Examples include a requested
document, a rendered dashboard, or another output the orchestrator or human
needs to open directly. `--artifact` takes only a path to a file in the session
artifact directory; mention issues, links, and other URLs in the note.
`--artifact` does not make a file appear as a session artifact: run
[`ao artifact add`](artifact.md) for that, before you report it.
Reporting does not present artifacts. Follow the [result decision table](artifact.md#choose-the-result)
for explicit placement or a registered canonical link. Retained renders already
register themselves; do not register them again. Visibility never
proves task completion.

Routine test logs, command output, scratch notes, and intermediate diagnostics
are working material, not deliverables. Do not attach them unless requested or
needed to explain an actionable failure. Summarize validation in the report note;
when a separate deliverable is useful, prefer one consolidated report over
individual logs. Ordinary progress updates and concise final answers do not
need separate artifact files.

Saving a local artifact or attaching its reference to an Orchestrator report is not
external publishing authorization. Publish externally only within the
user-authorized scope.

`--pr-created` and `--pr-reviewed` accept complete GitHub PR or GitLab MR URLs.

`--needs-input` requests immediate non-interrupting delivery. `--stuck`
requests immediate delivery plus a rate-limited interrupt. Informational work
batches for up to one hour, while the first done report opens a fixed five
minute settlement window in the upstream profile. The private `ao_local` profile
queues done reports immediately, preserving busy/approval/draft delivery fences.
A delegated-turn callback can arrive before this final assignment report if the
worker ended an earlier turn while waiting for children.

**Examples:**

```bash
ao report "The focused tests pass; I am checking the generated diff."
ao report --done --note "Ready for review." \
  --pr-created https://github.com/owner/repo/pull/88
```
