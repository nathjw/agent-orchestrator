# Worker reports

Use `ao report` only when the user or explicitly delegated task requests an
Orchestrator report. Otherwise keep progress, blockers and completion in this
conversation. An artifact or milestone does not request a report. Do not replace
unsolicited reports with messages or completion pings.

Requested reports may use `--checkpoint`, `--needs-input`, `--stuck`, or `--done`.
Keep notes at most 1000 characters. Register detailed files first;
`--artifact ABSOLUTE_PATH` attaches a registered session artifact and does not
register or present it. `--pr-created` and `--pr-reviewed` attach PR references.
An output is not task completion, and `--done` does not terminate the session.

The caller session is selected by `AO_SESSION_ID`. Inspect retained reports with
`ao report list`; a saved ID proves durable queuing, so do not resend or search
logs. Task agents and joined synthesis return results through automatic callbacks
and must not duplicate them with reports or pings. Exact flags are in the installed
`using-ao/commands/report.md` or `ao report --help`.
