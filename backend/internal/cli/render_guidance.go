package cli

// Shared by CLI help and the native tool; details and recipes live in commands/render.md.
const (
	renderPageRules = "Source HTML is limited to 5 MiB (5,242,880 UTF-8 bytes) before image embedding. " +
		"Inline scripts/styles, data/blob images and data fonts work; sibling files, CDNs, network requests, workers and nested frames are blocked. " +
		"Absolute local image paths in quoted src, CSS url() or JS strings are embedded by the tool " +
		"(PNG, JPEG, GIF, WebP, AVIF, SVG, BMP, ICO; 10 MiB each, 25 MiB expanded page). " +
		"Missing images or declarative dependencies fail with diagnostics; embed resources and retry."
	renderLayoutGuide = "The thin client uses a bordered toolbar and white page surface with bounded scrolling height. " +
		"Expand preview opens fullscreen; Reduce preview or Escape restores the same iframe and its state. " +
		"Use fluid width and explicit page styles; no automatic height fitting or injected live theme is provided."
	renderHeightGuide = "Initial height in CSS pixels, 80-2000 (default 400); the thin client clamps to 180-2000 and scrolls"
)
