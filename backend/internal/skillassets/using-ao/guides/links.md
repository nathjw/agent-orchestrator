# Session links

Use the returned canonical href when available. Otherwise build:
`ao://sessions/PROJECT_ID/SESSION_ID` or
`ao://sessions/PROJECT_ID/OWNER_SESSION_ID/artifacts/RELATIVE_PATH`.

Use stable IDs, never display names. Percent-encode each ID as one URL segment
and each relative file-path segment separately, retaining slash separators.
Do not add query strings, fragments, action routes, credentials or host authorities.
The artifact's owner may differ from the parent task; retain the actual owner.

These links navigate only inside the running Orchestrator app on the message's
source host. They are not operating-system deep links, commands or portable
access grants. Do not claim navigation executes an action. Transient preview URLs
are not durable artifact links.
