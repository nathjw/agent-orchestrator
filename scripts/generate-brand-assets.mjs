// Regenerate the committed Key Crew exports from the SVG used by both clients.
// See docs/development.md for the pinned, generation-only sharp dependency.
import { readFile, writeFile } from "node:fs/promises";
import sharp from "sharp";

const assets = new URL("../frontend/assets/", import.meta.url);
const source = await readFile(new URL("ao-logo.svg", assets));
const master = await sharp(source, { density: 144 }).png().toBuffer();
const clear = { r: 0, g: 0, b: 0, alpha: 0 };
const write = (name, data) => writeFile(new URL(name, assets), data);

// Keep the desktop tile at 824 / 1024. Windows icons and in-app marks use
// the entire canvas so the keys stay legible at 16 px.
function render(size, edge = size) {
	const pad = (size - edge) / 2;
	return sharp(master).resize(edge, edge)
		.extend({ top: pad, bottom: pad, left: pad, right: pad, background: clear })
		.png().toBuffer();
}

const windows = [16, 24, 32, 48, 64, 72, 96, 128, 256];
const mac = {
	ic04: 16, ic11: 32, ic05: 32, ic12: 64,
	ic07: 128, ic13: 256, ic08: 256, ic14: 512, ic09: 512, ic10: 1024,
};
const desktop = new Map();
for (const size of new Set(Object.values(mac))) {
	desktop.set(size, await render(size, 2 * Math.round(size * 412 / 1024)));
}

// Finder can garble PNGs in icp4/icp5/icp6. Match iconutil's small 1x
// frames with four separately run-length encoded, non-premultiplied planes.
async function argb(png) {
	const rgba = await sharp(png).ensureAlpha().raw().toBuffer();
	const bytes = [];
	for (const channel of [3, 0, 1, 2]) {
		const plane = rgba.filter((_, index) => index % 4 === channel);
		// ICNS packets hold 1–128 literal bytes or 3–130 copies of one byte.
		for (let start = 0; start < plane.length;) {
			let end = start;
			while (end < plane.length && end - start < 128) {
				if (plane[end] === plane[end + 1] && plane[end] === plane[end + 2]) break;
				end++;
			}
			if (end > start) {
				bytes.push(end - start - 1, ...plane.subarray(start, end));
			} else {
				end += 3;
				while (end - start < 130 && plane[end] === plane[start]) end++;
				bytes.push(128 + (end - start - 3), plane[start]);
			}
			start = end;
		}
	}
	return Buffer.concat([Buffer.from("ARGB"), Buffer.from(bytes)]);
}

async function icns() {
	const blocks = [];
	for (const [type, size] of Object.entries(mac)) {
		const png = desktop.get(size);
		const image = type === "ic04" || type === "ic05" ? await argb(png) : png;
		const header = Buffer.alloc(8);
		header.write(type);
		header.writeUInt32BE(image.length + 8, 4);
		blocks.push(header, image);
	}
	const file = Buffer.concat([Buffer.alloc(8), ...blocks]);
	file.write("icns");
	file.writeUInt32BE(file.length, 4);
	return file;
}

async function ico() {
	const directory = Buffer.alloc(6 + 16 * windows.length);
	directory.writeUInt16LE(1, 2);
	directory.writeUInt16LE(windows.length, 4);
	const images = [];
	let offset = directory.length;
	for (const size of windows) {
		const image = await render(size);
		const entry = 6 + 16 * images.length;
		directory[entry] = directory[entry + 1] = size % 256; // 0 encodes 256 px.
		directory.writeUInt16LE(1, entry + 4);
		directory.writeUInt16LE(32, entry + 6);
		directory.writeUInt32LE(image.length, entry + 8);
		directory.writeUInt32LE(offset, entry + 12);
		images.push(image);
		offset += image.length;
	}
	return Buffer.concat([directory, ...images]);
}

await write("icon.png", desktop.get(1024));
await write("icon.icns", await icns());
await write("icon.ico", await ico());
await write("../src/renderer/assets/ao-logo.png", await render(256));
await write("../src/renderer/assets/ao-qr-logo.png", await render(160));

// Outlined lettering keeps the DEV badge independent of installed fonts.
const badge = Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="124">
	<rect width="320" height="124" rx="28" fill="#ffa821"/>
	<path d="M47 27H70C116 27 116 97 70 97H47Z M183 27H133V97H183 M133 62H177 M212 27L242 97L272 27"
		fill="none" stroke="#19192e" stroke-width="18" stroke-linejoin="round" stroke-linecap="round"/>
</svg>`);
await write("icon-dev.png", await sharp(desktop.get(1024))
	.composite([{ input: badge, left: 352, top: 798 }]).png().toBuffer());

// Template icons use the light keys as ink, cutting out the dark eyes and
// prompt. The awake variant keeps the Lucide cup (trayAwakeIcon.LICENSE).
const { data: mask, info: { width, height } } = await sharp(master)
	.flatten({ background: "black" }).greyscale().threshold(100).raw().toBuffer({ resolveWithObject: true });
const silhouette = await sharp({ create: { width, height, channels: 3, background: "black" } })
	.joinChannel(mask, { raw: { width, height, channels: 1 } }).png().toBuffer();

// Android supplies the mask and motion. At xxxhdpi the 108 dp layer is
// 432 px. A 240 px SVG puts even the rounded key corners within radius
// (sqrt(2) * 81 + 26) * 240 / 256 = 131.8 px (33 dp safe radius).
const android = new URL("../android/app/src/main/res/drawable-xxxhdpi/", import.meta.url);
const keys = source.toString().replace(/<g id="tile">[\s\S]*?<\/g>/, "");
if (keys === source.toString()) throw new Error("Missing Key Crew background tile");
async function launcherLayer(name, input) {
	const png = await sharp(input).resize(240)
		.extend({ top: 96, bottom: 96, left: 96, right: 96, background: clear })
		.png().toBuffer();
	await writeFile(new URL(name, android), png);
}
await launcherLayer("launcher_keys.png", Buffer.from(keys));
await launcherLayer("launcher_monochrome.png", silhouette);

for (const scale of [1, 2]) {
	const suffix = scale === 1 ? "" : "@2x";
	const icon = await sharp(silhouette).resize(20 * scale).png().toBuffer();
	await write(`trayIconTemplate${suffix}.png`, icon);
	const cup = Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="${16 * scale}" height="${16 * scale}" viewBox="0 0 24 24">
		<path fill="none" stroke="black" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"
			d="M6 2V4M10 2V4M14 2V4M16 8a1 1 0 0 1 1 1v8a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4V9a1 1 0 0 1 1-1h14a4 4 0 1 1 0 8h-1"/>
	</svg>`);
	await write(`trayAwakeIconTemplate${suffix}.png`, await sharp(icon)
		.extend({ right: 16 * scale, background: clear })
		.composite([{ input: cup, top: 2 * scale, left: 20 * scale }]).png().toBuffer());
}
