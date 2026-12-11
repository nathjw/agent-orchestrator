# HTML previews

Use prose/tables when sufficient. For a visual or interactive result, create a
self-contained HTML document with inline CSS/scripts and data URLs for images.
The preview has no network, desktop bridge or sibling-file access; do not weaken
CSP or the sandbox. Scratch render input can live in /tmp.

```sh
ao render /tmp/page.html --title 'Preview'
ao render /tmp/page.html --title 'Retained result' --artifact
```

Retention saves and registers automatically. Check the returned save/registration
state. A requested ordinary file belongs directly in the supplied artifact root.

To deliberately show an existing registered result:
`ao artifact add FILE --show --request-id ID --json`. Check its
inline/panel_only/unsupported outcome; registration alone does not prove display.
Use `--primary`, `--support`, or `--results-file` for a curated result. Without an
active turn a file can remain registered with panel_only. Do not send a report
just to force display. Never promise live theme injection, auto height fitting,
Cloud sharing, publishing or a browser panel.

For detailed resource limits read the installed `using-ao/commands/render.md`;
for result hierarchy and galleries read `using-ao/commands/artifact.md`.
