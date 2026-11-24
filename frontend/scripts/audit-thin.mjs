import assert from "node:assert/strict";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { readFileSync } from "node:fs";
import { extractFile, listPackage } from "@electron/asar";

const frontend = fileURLToPath(new URL("../", import.meta.url));
const defaultPath =
	process.platform === "darwin"
		? `out/ao-remote-darwin-${process.arch}/ao-remote.app/Contents/Resources/app.asar`
		: `out/ao-remote-${process.platform}-${process.arch}/resources/app.asar`;
const archive = path.resolve(frontend, process.argv[2] ?? defaultPath);
// asar looks entries up with native separators.
const readEntry = (entry) => extractFile(archive, path.normalize(entry)).toString();
// Windows lists entries with backslashes; normalize so the exclusion check cannot pass vacuously.
const files = listPackage(archive).map((file) => file.replaceAll("\\", "/"));
const excludedFiles = files.filter((file) =>
	/\/(?:node_modules|daemon|tmux|cloudflared|acp-runtime|agent-browser)(?:\/|$)/.test(file),
);
assert.deepEqual(excludedFiles, [], "The thin artifact contains an excluded execution runtime");
const main = readEntry(".vite/build/main.cjs");
const preload = readEntry(".vite/build/preload.cjs");
assert.doesNotMatch(
	main,
	/node:child_process|electron-updater|@workos|posthog-js|@sentry\//,
	"The thin main process includes an excluded capability",
);
assert.doesNotMatch(
	preload,
	/daemon:(?:start|stop|restart)|cloudCp:|browser:execute|exposeInMainWorld\([^)]*ipcRenderer/s,
);
const modules = JSON.parse(readEntry(".vite/renderer/main_window/thin-modules.json"));
const excludedModules = modules.filter(
	(file) =>
		/node_modules\/(?:posthog-js|@sentry|@workos-inc)\//.test(file) ||
		/^src\/renderer\/(?:lib\/(?:telemetry|sentry|cloud-session)|hooks\/(?:useCloudCp|useBrowserView)|components\/(?:BrowserPanel|Sidebar))\.tsx?$/.test(
			file,
		),
);
assert.deepEqual(excludedModules, [], "A disabled cloud/telemetry/browser implementation entered the renderer build");
const html = readEntry(".vite/renderer/main_window/thin-client.html").replaceAll("&#39;", "'");
assert.match(html, /frame-src http:\/\/\*\.localhost:\*/);
assert.match(main, /connect-src 'none'/);
assert.match(html, /object-src 'none'/);
assert.deepEqual(
	readFileSync(path.join(path.dirname(archive), "icon.png")),
	readFileSync(path.join(frontend, "assets/icon.png")),
	"The packaged desktop must retain the original app icon",
);
console.log(
	`Thin artifact audit passed: ${files.length} archive entries; ${main.length} bytes of main-process code; no excluded runtime or SDK modules.`,
);
