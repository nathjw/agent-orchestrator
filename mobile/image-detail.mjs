import assert from "node:assert/strict";
import { touchDriver } from "./pull.mjs";

// Render the same source at the Android overview sample and at native resolution.
export function chart([width, height]) {
	const canvas = document.createElement("canvas");
	canvas.width = width;
	canvas.height = height;
	const ctx = canvas.getContext("2d");
	ctx.fillStyle = "#f6f9f2";
	ctx.fillRect(0, 0, width, height);
	ctx.translate(width / 2, height / 2);
	ctx.fillStyle = "#cbdad4";
	for (let i = -2000; i <= 2000; i += 120) {
		ctx.fillRect(i, -1500, 1, 3000);
		ctx.fillRect(-2000, i, 4000, 1);
	}
	for (let i = -12; i <= 12; i++) {
		ctx.beginPath();
		for (let x = -2000; x <= 2000; x++) ctx.lineTo(x, 215 * Math.sin(x / 265) + i * 10);
		ctx.strokeStyle = i ? "#7ca490" : "#98d8d3";
		ctx.lineWidth = i ? 1 : 58;
		ctx.stroke();
	}
	ctx.fillStyle = "#183c41";
	ctx.font = "bold 72px sans-serif";
	ctx.fillText("River Atlas", 110 - width / 2, 170 - height / 2);
	for (const x of [-800, 0, 800]) {
		const y = 215 * Math.sin(x / 265);
		ctx.beginPath();
		ctx.arc(x, y, 20, 0, 2 * Math.PI);
		ctx.fill();
		ctx.fillRect(x, y - 120, 2, 120);
		ctx.font = "bold 32px sans-serif";
		ctx.fillText("Station 0" + (7 + x / 800), x, y - 160);
		ctx.font = "22px sans-serif";
		ctx.fillText("12.4 m    •    08:45", x, y - 130);
	}
	for (let i = -160; i < 160; i += 2) ctx.fillRect(i, 164, 1, i % 10 ? 20 : 32);
	window.chart = canvas;
	window.detail = { width, height, source: "chart-" + width };
	window.regions = new Map();
	window.crop = ({ left, top, right, bottom, sample }) => {
		const out = document.createElement("canvas");
		out.width = (right - left) / sample;
		out.height = (bottom - top) / sample;
		out.getContext("2d").drawImage(canvas, left, top, right - left, bottom - top, 0, 0, out.width, out.height);
		return out.toDataURL().split(",")[1];
	};
	return window.crop({ left: 0, top: 0, right: width, bottom: height, sample: width === 3600 ? 4 : 2 });
}

export async function checkDetail({ page, button, back, capture }) {
	const touch = await touchDriver(page);
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button(/River Atlas/).click();
	await button(/Survey creek/).click();
	const link = page.getByText("Unfolded", { exact: true });
	const used = new Set();
	let overview;
	await page.route("https://appassets.androidplatform.net/preview/**", async route => {
		const url = route.request().url();
		assert.ok(!used.has(url));
		used.add(url);
		const data = await page.evaluate(url => {
			const region = window.regions.get(url);
			if (!region) return;
			if (region.source !== window.detail.source) throw new Error("Wrong revision");
			return window.crop(region);
		}, url);
		await route.fulfill({ headers: { "Cache-Control": "no-store" }, contentType: "image/png",
			body: Buffer.from(data ?? overview, "base64") });
	});
	for (const [width, height] of [[3600, 2400], [2248, 2480]]) {
		await link.waitFor();
		overview = await page.evaluate(chart, [width, height]);
		await link.click();
		const image = page.locator("img.page-image");
		await image.evaluate(img => img.decode());
		for (const [w, h] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width: w, height: h });
			await page.waitForFunction(w => document.querySelector(".page-image").clientWidth === (w === 351 ? w : w / 2), w);
			await capture("fit-" + width + "-" + w);
			await button("Expand image").click();
			const stage = page.locator(".image-stage");
			const box = await stage.boundingBox();
			const x = box.width / 2, y = box.y + box.height / 2;
			const count = await page.evaluate(() => window.regions.size);
			await touch("Start", [x - 20, y], [x + 20, y]);
			for (const s of [35, 55, 75, 95, 115]) await touch("Move", [x - s, y], [x + s, y]);
			await touch("End");
			const transform = await image.evaluate(img => img.style.transform);
			const tile = stage.locator(".image-detail img");
			await tile.waitFor();
			const result = await tile.evaluate(img => {
				const { left, top, right, bottom, sample } = window.regions.get(img.src);
				const { width, height } = window.detail;
				const ctx = document.createElement("canvas").getContext("2d");
				ctx.canvas.width = img.naturalWidth;
				ctx.canvas.height = img.naturalHeight;
				ctx.drawImage(img, 0, 0);
				const data = ctx.getImageData(0, 0, img.naturalWidth, img.naturalHeight).data;
				const expected = window.chart.getContext("2d").getImageData(left, top, right - left, bottom - top).data;
				const box = img.getBoundingClientRect();
				return { sample, count: window.regions.size, width: img.naturalWidth, height: img.naturalHeight,
					error: data.length !== expected.length || data.some((v, i) => v !== expected[i]),
					x: box.x + (width / 2 - left) * box.width / (right - left),
					y: box.y + (height / 2 - top) * box.height / (bottom - top) };
			});
			const drift = Math.hypot(x - result.x, y - result.y);
			console.log("Detail", width, w, result.width, result.height, "drift", drift);
			assert.equal(result.count - count, 1);
			assert.equal(result.sample, 1);
			assert.equal(result.error, false);
			assert.ok(drift < 1);
			assert.equal(await image.evaluate(img => img.style.transform), transform);
			await capture("zoom-" + width + "-" + w);
			if (w === 692) {
				// Reflow the magnified image around an off-centre point.
				await touch("Start", [x, y]);
				await touch("Move", [x + 45, y - 50]);
				await touch("End");
				const anchor = () => image.evaluate(img => {
					const box = img.getBoundingClientRect();
					const stage = img.parentElement.getBoundingClientRect();
					return [(stage.width / 2 - box.x) / box.width, (stage.y + stage.height / 2 - box.y) / box.height];
				});
				const start = await anchor();
				for (const size of [{ width: 351, height: 758 }, { width: 758, height: 351 }, { width: w, height: h }]) {
					await page.setViewportSize(size);
					await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
					const end = await anchor();
					assert.ok(Math.hypot(start[0] - end[0], start[1] - end[1]) * width < 1);
				}
			}
			await page.evaluate(() => window.holdNext("imageRegion"));
			await touch("Start", [x, y]);
			await touch("Move", [x - 60, y + 32]);
			await touch("End");
			await page.waitForFunction(() => window.held.has("imageRegion"));
			assert.ok(await tile.isVisible());
			await back();
			await page.evaluate(() => window.held.get("imageRegion")());
			await page.locator(".media-preview img").waitFor();
			assert.equal(await page.locator(".image-detail").count(), 0);
		}
		if (width === 3600) {
			const session = await page.context().newCDPSession(page);
			await session.send("Emulation.setDeviceMetricsOverride", {
				width: 692, height: 716, mobile: true, deviceScaleFactor: 3,
			});
			await button("Expand image").click();
			await page.waitForFunction(() => document.querySelector(".image-detail img")?.naturalWidth === 1800);
			await button("Zoom image").focus();
			await page.keyboard.press("Enter");
			await page.waitForFunction(() => document.querySelectorAll(".image-detail img").length === 2);
			const strips = await page.locator(".image-detail img").evaluateAll(images =>
				images.map(img => [img.naturalWidth, img.naturalHeight, window.regions.get(img.src).sample]));
			console.log("DPR 3 strips", strips);
			assert.ok(strips.every(([w, h, sample]) => sample === 1 && w * h <= 2_560_000));
			await back();
			await session.detach();
		}
		await back();
	}
}
