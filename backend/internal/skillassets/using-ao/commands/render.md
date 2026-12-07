# ao render

Record a self-contained HTML preview in an active Chat turn. Ordinary prose and
tables need no page. See the [delivery decision table](artifact.md#choose-the-result)
for durable files, deliberate placement and primary/supporting results.

```sh
cat > /tmp/result.html <<'HTML'
<!doctype html><html lang="en"><meta charset="utf-8"><title>Comparison</title>
<style>body{font:16px system-ui;background:white;color:#17212b}main{display:flex;gap:1rem}section{flex:1}</style>
<main><section><h2>Before</h2><p>Three manual steps</p></section>
<section><h2>After</h2><p>One operation</p></section></main>
<label>Notes <input></label>
</html>
HTML
ao render /tmp/result.html --title "Comparison" --height 420 --artifact --request-id result-1 --json
```

`html_render` takes `html`, `title`, optional `height`, `artifact` and `requestId`.
It uses the same publishing operation as the shell command. `--artifact` (native
`artifact: true`) and the user's **Save as artifact** save **and register** the
page automatically. Return the response's canonical `artifact.href`; do not add
it again. A transient page needs no registration. Do not paste executable HTML
into Chat or use `visualize{...}`: neither is this preview interface.

## Outcomes and retries

The response contains `requestId`, `renderId`, `activityId`, a daemon-relative
`path`, and retention fields `artifact`, `artifactPath`, `artifactError`.
The path is transport plumbing, not a durable result link. A recorded event does
not prove the client displayed it. Retention can fail after a successful preview:
exit 0 then includes `artifactError`; check `artifact.registered` and `artifact.href`.
API/storage errors exit 1; invalid local input exits 2. Exact retries use the same
request ID and arguments; conflicting reuse is an error.

Unlike register-and-show, rendering requires an active Chat turn. With no turn,
`RENDER_NO_ACTIVE_TURN` is an error and does not retain the page. For an idle or
Terminal session, write the durable file in your supplied artifact directory and
use `ao artifact add FILE --show --json`: registration survives with `panel_only`
and a reason. Do not start a turn or submit a report just to show it.

## Limits and resources

| Boundary | Limit |
| --- | --- |
| Shell file / native `html` source | 5 MiB = 5,242,880 UTF-8 bytes before embedding (not characters) |
| Each local image embedded by either tool | 10 MiB |
| Expanded page, including all repeated image data | 25 MiB |
| Native JSON-RPC input line | 30 MiB + 64 KiB, including JSON escaping and wrapper |
| Render HTTP publish body | 50 MiB + 64 KiB, including JSON escaping and metadata |
| Existing artifact preview / saved-version capture | 50 MiB; separate from render source input |
| Text returned by `ao artifact read` | 4 MiB; binary files use the desktop |
| Desktop artifact download | 1 GiB, ten-minute transfer bound |

For `ao render` / `html_render`, absolute local image paths in quoted HTML
`src="/absolute/shot.png"`, CSS `url(/absolute/bg.webp)` or a whole JS string are
replaced with data URLs using the **tool process's** file access. PNG, JPEG, GIF,
WebP, AVIF, SVG, BMP and ICO are supported. Missing/unreadable/non-image files
fail before publishing. This convenience is specific to render input; it is
not arbitrary filesystem access for Markdown or existing artifact pages.

Use inline scripts and styles, data/blob images and data fonts. The thin client
uses an opaque render origin, `sandbox="allow-scripts"`, and a restrictive CSP:
no network fetches, CDN scripts/styles/fonts, sibling files, workers, nested
frames, forms, popups, storage, credentials or desktop bridge. Inline script
execution is allowed, not `eval`. External navigation from a page is not a
supported link-opening contract; use surrounding canonical links and the viewer
controls for navigation/downloads.

The tools do not bundle sibling CSS, JS or relative images. Declarative resource
diagnostics reject render input; register-and-show preserves registration but
returns `unsupported` with a bounded reason. Runtime script requests remain
blocked by CSP even if static diagnostics cannot see them. Inline the dependencies
and retry with a **new** request ID for changed content, or return the canonical
file link with the limitation. **Open in Artifacts** / Download retain access to
the original; they do not promise unsupported dependencies will execute.

## Thin-client layout

The preview has a bordered toolbar, white page surface, fluid reply-column width
and a scrolling frame. `--height` accepts 80–2000 CSS pixels (default 400); the
thin frame clamps the displayed height to 180–2000. There is no automatic content
height fitting or injected live theme. Supply readable page colors/fonts and
fluid width; avoid relying on `100vh` for the initial embedded view.

**Expand preview** opens fullscreen. **Reduce preview** or Escape restores the
inline frame and focuses Expand; the same iframe stays mounted with its state.
Closing a page preview releases it and can lose that state. Pages load near the
viewport, with at most three active frames. Offline, missing or pruned resources
keep a readable fallback and navigation/retry controls; they are not task status.
