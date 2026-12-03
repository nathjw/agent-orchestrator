// AO_TEST_BROWSER may select an installed Chromium; its sandbox stays enabled.
import { createServer } from "vite";
import { chromium, expect } from "@playwright/test";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const baseline = process.env.AO_SENT_ANNOTATIONS_BASELINE === "1";
const evidence = process.env.AO_SENT_ANNOTATIONS_EVIDENCE_DIR ?? await mkdtemp(join(tmpdir(), "ao-sent-annotations-"));
await mkdir(evidence, { recursive: true });
const server = await createServer({ configFile: join(root, "vite.thin.renderer.config.ts"), root,
	server: { host: "127.0.0.1", port: 0 },
	plugins: [{ name: "sent-annotation-regression-page", configureServer(server) {
		server.middlewares.use(async (req, res, next) => {
			if (!req.url?.startsWith("/__sent-annotations__")) return next();
			res.setHeader("Content-Type", "text/html");
			res.end(await server.transformIndexHtml(req.url, '<!doctype html><html><body><div id="root"></div><script type="module" src="/scripts/sent-annotation-fixture.tsx"></script></body></html>'));
		});
	} }],
});
await server.listen();
const browser = await chromium.launch({ executablePath: process.env.AO_TEST_BROWSER, chromiumSandbox: true });
const measurements = [];
try {
	for (const mode of ["message", "edit", "steer"]) for (const width of [720, 260]) for (const count of [1, 3]) {
		const context = await browser.newContext({ viewport: { width: 1000, height: 900 } });
		const page = await context.newPage();
		const errors = [];
		page.on("pageerror", error => errors.push(error.message));
		await page.goto(`http://127.0.0.1:${server.httpServer.address().port}/__sent-annotations__?mode=${mode}&width=${width}&count=${count}`);
		const row = page.getByRole("region", { name: "Referenced chat annotations" });
		await expect(row).toBeVisible({ timeout: 60000 });
		const files = page.locator('li[title^="attachment-project-notes-"]');
		await expect(files).toHaveCount(4);
		const geometry = await row.evaluate(el => ({ width: el.getBoundingClientRect().width,
			height: el.clientHeight, scrollHeight: el.scrollHeight, scrollWidth: el.scrollWidth,
			cards: [...el.children].map(card => ({ width: card.getBoundingClientRect().width,
				height: card.getBoundingClientRect().height, top: card.getBoundingClientRect().top })) }));
		const fileWidths = await files.evaluateAll(els => els.map(el => el.getBoundingClientRect().width));
		const result = { mode, width, count, ...geometry, fileWidths };
		measurements.push(result);
		await page.screenshot({ path: join(evidence, `${mode}-${width}-${count}.png`) });
		if (baseline) {
			assert.ok(geometry.width > width * .9 + 1 || fileWidths.some(w => Math.abs(w - 128) > 1), "baseline reproduces incorrect annotation/file sizing");
		} else {
			assert.ok(geometry.width <= width * .9 + 1, "annotation region bounded by visible message panel");
			assert.equal(geometry.height, geometry.scrollHeight, "no vertical annotation overflow");
			for (const card of geometry.cards) {
				assert.ok(card.width <= geometry.width, "individual card fits the viewport");
				assert.equal(card.top, geometry.cards[0].top, "cards stay on one row");
				assert.equal(card.height, geometry.cards[0].height, "row stretches to tallest card");
			}
			for (const w of fileWidths) assert.equal(w, 128, "file tiles retain their normal width");
			if (count > 1) {
				assert.ok(geometry.scrollWidth > geometry.width, "multiple annotations scroll horizontally");
				await row.evaluate(el => { el.scrollLeft = el.scrollWidth; });
				const last = row.locator(":scope > div").last();
				const end = await last.boundingBox();
				const bounds = await row.boundingBox();
				assert.ok(end.x >= bounds.x && end.x + end.width <= bounds.x + bounds.width + 1, "last card fully reachable");
			}
			const fileStrip = files.first().locator("xpath=ancestor::div[contains(@class,'overflow-x-auto')][1]");
			await fileStrip.evaluate(el => { el.scrollLeft = el.scrollWidth; });
			const lastFile = await files.last().boundingBox();
			const strip = await fileStrip.boundingBox();
			assert.ok(lastFile.x >= strip.x && lastFile.x + lastFile.width <= strip.x + strip.width + 1, "last file fully reachable");
		}
		assert.deepEqual(errors, []);
		console.log(`${baseline ? "REPRODUCED" : "PASS"} ${mode} ${width}px ${count} annotation(s): row ${geometry.width}px; files ${fileWidths.join(", ")}px`);
		await context.close();
	}
} finally {
	await writeFile(join(evidence, "measurements.json"), JSON.stringify(measurements, null, 2));
	await browser.close();
	await server.close();
}
