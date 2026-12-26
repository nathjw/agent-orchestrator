# File deliverables

An ordinary answer or comparison can stay in Chat. For a requested durable file:
1. Write directly in your exact supplied artifact directory, not /tmp, the checkout
   or another agent's directory, even when a delegated brief guesses a child path.
2. Run `ao artifact add FILENAME` once. This registers an existing file; it does not
   copy it. Edits do not need re-registration.
3. Return the registered canonical link in your final response. A path or a claim
   the file exists is not delivery. Prefer the operation's returned link.

Each agent owns its directory. Read another agent's registered result with
`ao artifact read FILENAME --session AGENT_ID`; never guess filesystem locations.
Registration does not mark a task done or submit an Orchestrator report. Planning
has an explicit delivery step: read `ao guide planning` for that workflow.

Use the current prompt’s `--assignment` value for `assignment`. Copy the exact `ID` of an `Artifact`
from the assigned inputs. Save that version, including binary data, with
`ao workflows save --assignment "$assignment" --ref "$id" --output "$new_file"`. Choose a new local
filename in a writable directory. The command never replaces a file or
prints its contents. Use the ID again for any required citation.

For DSH only, an artifact write may require sandbox_permissions=workspace-write
and justification=Create the requested session artifact for this exact directory.
Auto can start read-only. Request only that scope, never full access for a file.

Canonical links use `ao://sessions/PROJECT/OWNER/artifacts/RELATIVE_PATH` with
percent-encoded path segments. Keep the actual owner, including archived agents.
Use `ao guide links` for encoding details and `ao guide rendering` for previews.
