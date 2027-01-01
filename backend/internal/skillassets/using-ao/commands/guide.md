# Focused workflow guides

`ao guide` lists supported topic names, titles and when to read each one.
`ao guide TOPIC` returns one guide with a content revision. Add `--json` for
structured metadata and content. Read only the topic needed for the next operation.
Guides explain procedure; they do not change task authority or saved policy.

The CLI reads the connected daemon's embedded documentation through
`GET /api/v1/guides` or `GET /api/v1/guides/{topic}`. It does not open arbitrary
files or start a runtime. Unknown or malformed topics exit 2; connection/server
failures exit 1. The revision is a SHA-256 of the guide content.

The same content is installed at `using-ao/guides/TOPIC.md` beneath the skill root
supplied in the session prompt. Use that absolute fallback if the command is
unavailable. Reuse guidance across turns. Refresh after a version/policy change,
an error showing different behavior or context loss after compaction. These guides
target task agents. Native reviewers retain restricted inspection and submission
commands.
