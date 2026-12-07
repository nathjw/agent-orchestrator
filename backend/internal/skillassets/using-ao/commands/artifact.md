# ao artifact

For a requested file deliverable, write it directly in the exact artifact
directory from your standing instructions, run `ao artifact add FILENAME`, and
return the registered link before ending your turn. This applies to every role,
including additional task agents. A final path/confirmation is not registration.

Do not use `/tmp`, the checkout or another agent's directory for a deliverable or
inter-agent handoff, even if a delegated brief supplies that path. Your own
standing artifact root remains authoritative. Delegators specify filenames and
the write/register/return-link steps, not absolute child paths. Do not search
the filesystem or AO source to discover a root already supplied in context.

## Syntax

```text
ao artifact add <path>... [--show] [--title TITLE] [--request-id ID] [--json]
ao artifact list [session-id] [--session <session-id>] [--json]
ao artifact read <relative-path> [--session <session-id>] [--json]
```

A path is absolute, or relative to the artifact directory. It names a regular
file or a bundle directory (`.icon`, `.app`, `.bundle`, `.xcassets`), which is
listed as one artifact.

## What registering does

Only registered files are listed as the session's artifacts. Other files stay in
the directory, so a page's relative links to its images keep working, but they
are not listed. A session that registers nothing lists the files at the root of
its artifact directory instead for compatibility; that is not registration.
Always perform the explicit registration step for each deliverable.

Register each deliverable once, as soon as it exists:

```bash
ao artifact add report.html
```

- **Edits** need no command. AO records new versions on its own.
- **A renamed or moved file** stays registered and keeps its version history and share link. Rename it with `mv` in the artifact directory.
- **A copied file** is a new file, so run `ao artifact add` on the copy if it is a deliverable.
- **Supporting files**, such as a page's images, stay unregistered.

The command prints how many files stay unlisted and names the ones at the root
of the directory. If one of those is a deliverable, register it too.

`ao report --artifact` carries a registered reference; it does not register or
present it. Keeping a render with `ao render --artifact`, `artifact: true` in
`html_render`, or Save as artifact registers it in the retention operation.
Check the returned save/registration state; an inline render can succeed while
retention fails.

## Deliberate presentation

Use prose for answers that need no file. Return a registered canonical link for
an ordinary durable result. To place an existing image, self-contained page or
document/media card in the active turn, use the same registration operation:

```bash
ao artifact add comparison.html --show --title "Before and after" --request-id comparison-1 --json
ao artifact add before.png after.png --show --request-id screenshots-1 --json
```

Multiple paths are presented individually in input order. `--title` requires
`--show` and exactly one path. The native `artifact_present` tool takes `paths`,
optional `title`, and a required `requestId` and calls this same operation.

The response includes `requestId`, registered paths, and `artifacts` with stable
artifact/owner identity, canonical `href`, media type, version (0 means live),
registered state, presentation (`inline`, `panel_only`, `unsupported`) and a
bounded reason. Canonical links never contain credentials or preview tokens.
Explicit evidence is saved as a version when supported; the UI offers View
latest. Saved versions remain subject to the existing 50-version retention limit.

A successful registration returns exit 0/HTTP 200, including `partial: true`
when a requested presentation is unavailable. Terminal, idle and interrupted
turns return `panel_only`; no turn is created. Unknown media or declarative HTML
dependencies return `unsupported`. Missing/invalid files and registration
failures are errors (CLI exit 1; usage errors exit 2). A persistence failure
after registration returns an API error containing `details.result` and exit 1;
registration already completed. Retry with the identical request ID and arguments.

Use a caller-chosen request ID before sending when lost-response recovery matters.
Without one, the command generates and returns an ID. Exact retries return the
persisted outcome, even after restart; conflicting reuse is an error. A new
request is needed to deliberately present updated evidence. Presentation never
means task completion, and reporting has no presentation side effect.

Existing artifacts use the version/file route (up to 50 MiB), not the 5 MiB
inline HTML input. Pages must embed their resources. Missing/sibling/external
resources are not fetched; declarative dependencies are reported as unsupported.
Runtime script requests remain blocked by CSP. No filesystem or network proxy
is provided. Snapshot failures, including oversized files, retain registration
and report a panel-only result.

## Reading deliverables

`list` (alias `ls`) and `read` return JSON. They default to `AO_SESSION_ID`;
pass `--session` to read another agent without starting it. `read` accepts only a
path relative to that session's artifact directory and returns UTF-8 text up to
4 MiB. Use the desktop for binary files. These commands use the daemon API,
not preview hosts or filesystem searches.

`ao artifact add` registers an existing file in your own artifact directory; it
does not copy a `/tmp` file there. If an earlier mistake left a finished file in
`/tmp`, recover it into your supplied artifact root, then register it. Create new
deliverables directly in that root. To report an ordinary main project worker
assignment (outside a saved join's synthesis):

```bash
ao artifact add report.md
ao report --done --note "Finished; detailed report attached." --artifact /your/exact/artifact/directory/report.md
```

Replace the example directory with your supplied path. Additional task agents
return the artifact path in their final response instead of submitting a worker
report. Link it for the desktop with
`[Report](ao://sessions/PROJECT_ID/SESSION_ID/artifacts/report.md)`, using actual IDs.

## Primary results and supporting evidence

Registration alone stays neutral. To select a main result and ordered evidence in
one existing operation:

```sh
ao artifact add report.md before.png after.png diagnostics.log --show \
  --primary report.md --support before.png --support after.png --support diagnostics.log \
  --request-id results-1
```

`--primary` and `--support` reference registered paths (including paths registered
by this call). For captions, comparison groups, several primary results, child
artifacts, conversation answers or proposals, use `--results-file metadata.json`.
This is a JSON array using the same result references as planning delivery:

```json
[
  {
    "kind": "artifact", "reference": "report.md", "caption": "Verification report",
    "supporting": [
      {"kind": "artifact", "sessionId": "child-id", "reference": "before.png", "caption": "Before", "group": "Settings"},
      {"kind": "artifact", "sessionId": "child-id", "reference": "after.png", "caption": "After", "group": "Settings"}
    ]
  }
]
```

Top-level references explicitly designate primary results; `supporting` assigns
evidence to that primary. Array order is authored order. Captions are limited to
200 characters, group labels to 100, the complete request to 100 references and
the hierarchy to one evidence level. Evidence must already be registered; child
and archived-child ownership is retained. Other projects/tasks are rejected.
Do not register page assets solely to make them dependencies.

The native `artifact_present` tool accepts the same array as `results`. Paths can
be empty when presenting existing references. Use `kind: "response"` with a saved
completed assistant message ID, or `kind: "proposal"` with an attributed draft
item ID. These open the conversation or actual proposal; no fabricated file is
needed. Proposals remain drafts until human approval.

Artifact evidence is pinned to saved versions. An optional `version` selects an
existing version; zero/omitted captures the current bytes. Later declarations for
the same primary identity replace its current presentation, retaining previous
ones in result history. Distinct primary results remain visible. Reuse the exact
request ID and arguments after a lost reply.

Chat and the inspector show primary results first, then four supporting previews.
**Show all evidence** expands the remainder; **Show all files** opens the full
inspector gallery. Tab focuses the disclosure; Enter or Space toggles it without
moving focus. Unannotated sessions keep four neutral previews with expansion.
Saved versions offer downloads and View latest; unavailable versions never fall
back to live bytes. Existing version retention limits still apply.

Presentation-only entries can be shown during active, blocked or interrupted work.
They do not declare output-ready or completion. Planning still requires explicit
workflow delivery and acceptance; pending agents/messages and execution guards
are unchanged. The result area shows current workflow state separately from
historical response text.
