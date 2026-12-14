// Render the same SVG for Electron and OS launchers. See docs/development.md.
const sharp = require("sharp");
const { writeFile } = require("node:fs/promises");
const { join } = require("node:path");

async function generate() {
	const svg = join(__dirname, "../assets/brand/agent-orchestrator.svg");
	const output = join(__dirname, "../frontend/assets");
	const png = new Map();
	for (const size of [16, 24, 32, 48, 64, 128, 256, 512, 1024]) {
		png.set(size, await sharp(svg).resize(size).png().toBuffer());
	}
	await writeFile(join(output, "icon.png"), png.get(512));

	// ICO uses a directory of offsets into the concatenated PNG images.
	const sizes = [16, 24, 32, 48, 64, 128, 256];
	const ico = Buffer.alloc(6 + sizes.length * 16);
	ico.writeUInt16LE(1, 2);
	ico.writeUInt16LE(sizes.length, 4);
	let offset = ico.length;
	const frames = sizes.map((size, i) => {
		const entry = 6 + i * 16;
		ico[entry] = ico[entry + 1] = size === 256 ? 0 : size;
		ico.writeUInt16LE(1, entry + 4);
		ico.writeUInt16LE(32, entry + 6);
		const data = png.get(size);
		ico.writeUInt32LE(data.length, entry + 8);
		ico.writeUInt32LE(offset, entry + 12);
		offset += data.length;
		return data;
	});
	await writeFile(join(output, "icon.ico"), Buffer.concat([ico, ...frames]));

	// ICNS uses length-prefixed chunks, including the eight-byte header.
	function chunk(type, data) {
		const header = Buffer.alloc(8);
		header.write(type);
		header.writeUInt32BE(data.length + 8, 4);
		return Buffer.concat([header, data]);
	}
	const icons = { icp4: 16, icp5: 32, icp6: 64, ic07: 128, ic08: 256, ic09: 512, ic10: 1024 };
	const chunks = Object.entries(icons).map(([type, size]) => chunk(type, png.get(size)));
	await writeFile(join(output, "icon.icns"), chunk("icns", Buffer.concat(chunks)));
}

generate().catch(error => { console.error(error); process.exitCode = 1; });
