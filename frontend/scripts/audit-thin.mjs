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

// Check the source on every platform. A byte-for-byte copy can still contain
// icp4/icp5/icp6 PNGs that macOS renders as noise in small icon views.
const macIcon = readFileSync(path.join(frontend, "assets/icon.icns"));
assert.equal(macIcon.toString("ascii", 0, 4), "icns");
assert.equal(macIcon.readUInt32BE(4), macIcon.length);
const frames = new Map();
for (let offset = 8; offset < macIcon.length;) {
	const type = macIcon.toString("ascii", offset, offset + 4);
	const length = macIcon.readUInt32BE(offset + 4);
	assert.ok(length >= 8 && offset + length <= macIcon.length, `Invalid ICNS length for ${type}`);
	assert.doesNotMatch(type, /^icp[456]$/, `Incompatible macOS icon frame ${type}`);
	frames.set(type, macIcon.subarray(offset + 8, offset + length));
	offset += length;
}
for (const [type, size] of [["ic04", 16], ["ic05", 32]]) {
	const frame = frames.get(type);
	assert.equal(frame?.toString("ascii", 0, 4), "ARGB", `Expected ${size}px ARGB frame ${type}`);
	// Each channel must decode to exactly one plane of pixels.
	let offset = 4;
	for (const channel of "ARGB") {
		let pixels = 0;
		while (pixels < size * size) {
			const run = frame.readUInt8(offset++);
			pixels += run < 128 ? run + 1 : run - 128 + 3;
			offset += run < 128 ? run + 1 : 1;
		}
		assert.equal(pixels, size * size, `Invalid ${type} ${channel} plane`);
	}
	assert.equal(offset, frame.length, `Invalid ${type} payload length`);
}
for (const [type, size] of [["ic11", 32], ["ic12", 64]]) {
	const frame = frames.get(type);
	assert.equal(frame?.toString("hex", 0, 8), "89504e470d0a1a0a", `Expected ${size}px Retina PNG ${type}`);
	assert.equal(frame.readUInt32BE(16), size);
	assert.equal(frame.readUInt32BE(20), size);
}
if (process.platform === "darwin") {
	const resources = path.dirname(archive);
	assert.deepEqual(readFileSync(path.join(resources, "electron.icns")), macIcon);
	assert.deepEqual(readFileSync(path.join(resources, "Assets.car")), readFileSync(path.join(frontend, ".cache/Assets.car")));
}
console.log(
	`Thin artifact audit passed: ${files.length} archive entries; ${main.length} bytes of main-process code; no excluded runtime or SDK modules.`,
);
