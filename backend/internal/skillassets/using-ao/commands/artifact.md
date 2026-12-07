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
