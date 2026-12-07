# ao render

Show a self-contained HTML page inline in the current **chat** session's
thread, above your final reply. Use it when a chart, table, diagram, image
collage, or mockup says more than prose.

In a chat session, the `html_render` tool publishes the same pages as `ao render`
without shell access to the daemon. Use it when available.

```bash
ao render "$TMPDIR/turns-by-day.html" --title "Turns by day" --height 420
```

## Rules

- Call it before your final reply. The reader already sees the page, so the
  reply must not announce it, say where it is, or restate it. Add only what the
  page does not say.
- One self-contained HTML file: inline `<style>` and `<script>`, at most 5 MiB (5,242,880 UTF-8 bytes) before local images are embedded.
  Both `ao render` and `html_render` enforce this byte limit, including for non-ASCII text.
  The expanded page may be at most 25 MiB; JSON transport overhead is separate.
  Sibling and external resources are blocked; embed all dependencies. Web
  workers do not run, and the page cannot make network requests.
- To show a local image, write its absolute path: `src="/abs/shot.png"`, CSS
  `url(/abs/bg.webp)`, or a JS string. `ao render` puts the image into the page. PNG, JPEG, GIF,
  WebP, AVIF, SVG, BMP, and ICO files work, each up to 10 MiB. Remote http(s) image URLs remain blocked.
- Write the file outside the repository (for example under `$TMPDIR`) so it does
  not appear in the diff. Orchestrator stores its own copy.
- `--height` (80-2000) sets the initial frame height. The frame is bounded and scrolls.
- Chat sessions only. In a terminal session, register the file with `ao artifact add`.
- Do not use a built-in visualize skill, for example the Codex visualize skill, or a
  `visualize{...}` line. Orchestrator does not show them. Use `ao render`/`html_render` for new pages or `ao artifact add --show`/`artifact_present` for existing files.

## ao render or a session artifact

Use `ao render` (or `html_render`) when the page answers a question in the thread.
Write a session artifact when the user asks for something to keep, for example a
report, a dashboard, or a document. Write it to the artifact directory that your
prompt names, run `ao artifact add <path>` so it is listed, and attach it with
`ao report --artifact <path>`.
In a chat session, an HTML file from the artifact directory that you attach
with `--artifact` also shows in the thread.

To keep a rendered page as an artifact as well, add `--artifact` to `ao render`
(or set `artifact: true` in `html_render`). Do this only when the user asks to keep
the page. Retention registers it automatically and returns a canonical reference
and truthful registration state. No follow-up add command is needed. Failed
retention preserves the successful inline render. The user’s Save as artifact
button uses the same retention path.

Use `--request-id ID` (`requestId` in the native tool) with identical arguments
to retry safely after a lost response, including after restart. `--json` returns
machine-readable render and retention outcomes. A successful inline render with
failed retention exits 0 and includes `artifactError`; an API/storage failure
exits 1. Conflicting request ID reuse is an error.

Reporting does not present artifacts. Use `ao artifact add FILE --show` to deliberately present an existing registered file.

## Layout

- The frame is borderless on the thread background, as wide as the reply column,
  and its left edge lines up with your text.
- Use a fluid width with no outer padding, card, border, or banner title. The
  page is part of your reply.
- Expansion opens fullscreen and preserves the same iframe and its state.
- Give charts fixed pixel heights. Do not size `html` or `body` with `100vh` or
  `height: 100%`: use a fluid layout inside the bounded scrolling frame.
- Scripts run in a sandbox with no access to Orchestrator, cookies, or storage. Links open
  in the user's browser.

## Theme

Orchestrator injects its active theme as CSS custom properties on `:root`. They follow
light/dark mode live:

`--background` (identical to the thread), `--foreground`, `--muted`,
`--muted-foreground`, `--card`, `--card-foreground`, `--popover`, `--border`,
`--border-strong`, `--primary`, `--primary-foreground`, `--accent`,
`--accent-foreground`, `--success`, `--warning`, `--destructive`, `--code`,
`--link`, `--chart-1` … `--chart-6` (categorical series), `--radius`,
`--font-sans`, `--font-mono`.

The base stylesheet sets the page background, text color, and font from these,
sets `body` margin to 0, and hides the page scrollbar in the thread. Use the variables rather
than hard-coded colors so the page reads correctly in both themes.
