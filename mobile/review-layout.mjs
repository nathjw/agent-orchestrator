import { checkTextFit, reach, settle } from "./screen-space.mjs";
import assert from "node:assert/strict";

// Measure the same question or delivered recommendation in both production bundles.
export async function reviewLayout({ page, before, capture }, name, content) {
	const phase = before ? "before" : "after";
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async () => {
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		});
		const report = await content.evaluate(el => {
			const pane = el.closest(".reading");
			const r = el.getBoundingClientRect();
			const x = r.left + r.width / 2;
			return { header: document.querySelector("header").getBoundingClientRect().height,
				top: Math.round(r.top), visible: [r.top + 1, r.bottom - 1].every(y => el.contains(document.elementFromPoint(x, y))),
				overflow: pane.scrollWidth > pane.clientWidth };
		});
		console.log(phase, name, width, height, report);
		if (before && name === "results") console.log("Returned response", width, (await page.locator(".delivery blockquote").boundingBox()).height);
		await capture([phase, name, width].join("-"));
		if (!before) {
			assert.ok(report.visible && !report.overflow);
			assert.ok(report.header <= 56 && report.top <= 165);
		}
	}
}

// The default views must expose the next decision without scrolling. Use
// hit tests as well as boxes so a clipped or covered control fails the check.
export async function checkDisclosure({ page, capture, kind, name, text, block, header, next, context, height }) {
	const read = block.getByRole("button", { name: "Read full " + kind, exact: true });
	const collapse = block.getByRole("button", { name: "Collapse " + kind, exact: true });
	const full = block.locator("article");
	const preview = block.locator(".excerpt");
	for (const [width, viewportHeight] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height: viewportHeight });
		await settle(page);
		const box = await block.boundingBox();
		const lines = width === 692 ? await checkTextFit(preview, 624) : 2;
		const end = await context.boundingBox();
		console.log(kind, { width, height: box.height, lines, visibleThrough: end.y + end.height });
		assert.ok(Math.abs(box.height - height + (2 - lines) * 20) < 3);
		assert.equal((await preview.boundingBox()).height, lines * 20);
		assert.equal(await preview.textContent(), text.split("\n")[0].replaceAll("**", ""));
		assert.equal(await full.count(), 0);
		assert.equal(await read.getAttribute("aria-expanded"), "false");
		assert.ok(await block.evaluate(el => !el.closest(".reading").scrollTop && !el.querySelector("button button")));
		assert.ok(end.y >= 54 && end.y + end.height <= viewportHeight);
		await reach(header, read, ...next);
	}
	await read.tap();
	for (const [width, height] of [[692, 716], [351, 758]]) {
		await page.setViewportSize({ width, height });
		await settle(page);
		assert.equal(await collapse.getAttribute("aria-expanded"), "true");
		assert.equal(await preview.count(), 0);
		assert.equal(await full.locator("li").count(), 3);
		assert.equal(await full.locator("strong").count(), 1);
		assert.equal((await full.textContent()).replaceAll(/\s/g, ""), text.replaceAll("**", "").replaceAll(/^- /gm, "").replaceAll(/\s/g, ""));
		assert.ok(await full.evaluate(el => getComputedStyle(el).userSelect === "text"));
		await reach(header, collapse);
		await capture("after-" + name + "-" + width + "-open");
	}
	// Leave it open for refresh, routing and Back checks in the owning view.
}
