# ao artifact

Register files in the session's artifact directory as its deliverables.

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
its artifact directory instead.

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

Use the exact artifact directory supplied in your standing instructions. A file
in `/tmp` is working material: move the final deliverable into your artifact
directory before registering it. To report completion as a main project worker:

```bash
ao artifact add report.md
ao report --done --note "Finished; detailed report attached." --artifact /your/exact/artifact/directory/report.md
```

Replace the example directory with your supplied path. Additional task agents
return the artifact path in their final response instead of submitting a worker
report. Link it for the desktop with
`[Report](ao://sessions/PROJECT_ID/SESSION_ID/artifacts/report.md)`, using actual IDs.
