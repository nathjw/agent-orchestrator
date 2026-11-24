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
ao artifact add <path>...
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

`ao report --artifact` does not register a file. Neither does keeping a render
with `ao render --artifact` or `artifact: true` in `html_render`: run
`ao artifact add` on the path it returns.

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
