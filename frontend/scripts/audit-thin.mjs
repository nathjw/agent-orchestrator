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
assert.match(readEntry(".vite/build/main-licenses.md"), /^## ws - /m);
assert.match(readEntry(".vite/renderer/main_window/renderer-licenses.md"), /^## react - /m);
const main = readEntry(".vite/build/main.cjs");
const preload = readEntry(".vite/build/preload.cjs");
assert.doesNotMatch(
	main,
	/electron-updater|@workos|posthog-js|@sentry\//,
	"The thin main process includes an excluded capability",
);
// Permit only the client updater's fixed native helpers. Check actual bundled
// references as well as the source boundary (the bundler deduplicates imports).
assert.equal(main.match(/child_process/g)?.length, 1);
const native = main.match(/([\w$]+)=require\("node:child_process"\)/)?.[1];
assert.ok(native);
assert.deepEqual(Array.from(main.matchAll(new RegExp(`(?<![\\w$])${native.replaceAll("$", "\\$")}\\.(\\w+)`, "g")), hit => hit[1]).sort(),
	["execFile", "spawn", "spawn"]);
assert.match(main, /https:\/\/api\.github\.com\/repos\/nathjw\/agent-orchestrator\/releases/);
assert.match(main, /--secure-storage/);
assert.doesNotMatch(main, /shell:(!0|true)|electron-updater|daemon:(?:start|stop|restart)/);
assert.deepEqual(preload.match(/thin:update:\w+/g)?.sort(),
	["thin:update:apply", "thin:update:change", "thin:update:check", "thin:update:later", "thin:update:ready", "thin:update:restore",
		"thin:update:status", "thin:update:statusChanged"]);
assert.doesNotMatch(
	preload,
	/child_process|api\.github\.com|secure-storage|daemon:(?:start|stop|restart)|cloudCp:|browser:execute|exposeInMainWorld\([^)]*ipcRenderer/s,
);
const modules = JSON.parse(readEntry(".vite/renderer/main_window/thin-modules.json")).map(file => file.replaceAll("\\", "/"));
const excludedModules = modules.filter(
	(file) =>
		/src\/thin-client\/update\/|child_process|node_modules\/(?:posthog-js|@sentry|@workos-inc)\//.test(file) ||
		/^src\/renderer\/(?:lib\/(?:telemetry|sentry|cloud-session)|hooks\/(?:useCloudCp|useBrowserView)|components\/(?:BrowserPanel|Sidebar))\.tsx?$/.test(
			file,
		),
);
assert.deepEqual(excludedModules, [], "A disabled cloud/telemetry/browser implementation entered the renderer build");
const html = readEntry(".vite/renderer/main_window/thin-client.html").replaceAll("&#39;", "'");
assert.match(html, /<title>Agent Orchestrator<\/title>/);
assert.match(html, /frame-src http:\/\/\*\.localhost:\*/);
assert.match(main, /connect-src 'none'/);
assert.match(html, /object-src 'none'/);
assert.deepEqual(
	readFileSync(path.join(path.dirname(archive), "icon.png")),
	readFileSync(path.join(frontend, "assets/icon.png")),
	"The packaged desktop must contain the Agent Orchestrator icon",
);
if (process.platform === "darwin") {
	const resources = path.dirname(archive);
	assert.deepEqual(readFileSync(path.join(resources, "electron.icns")), readFileSync(path.join(frontend, "assets/icon.icns")));
	assert.deepEqual(readFileSync(path.join(resources, "Assets.car")), readFileSync(path.join(frontend, ".cache/Assets.car")));
}
console.log(
	`Thin artifact audit passed: ${files.length} archive entries; ${main.length} bytes of main-process code; no excluded runtime or SDK modules.`,
);
