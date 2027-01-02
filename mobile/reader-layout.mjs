import assert from "node:assert/strict";

export async function readerLayout({ page, before, capture }, name, region) {
	const phase = before ? "before" : "after";
	const sizes = [[351, 758], [692, 716]];
	if (name === "patch") sizes.unshift([320, 680]);
	for (const [width, height] of sizes) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async () => {
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		});
		const report = await region.evaluate(el => {
			let { left, right, top, bottom } = el.getBoundingClientRect();
			for (let node = el.parentElement; node && node !== document.body; node = node.parentElement) {
				const box = node.getBoundingClientRect();
				if (getComputedStyle(node).overflow !== "visible") {
					left = Math.max(left, box.left);
					right = Math.min(right, box.right);
					top = Math.max(top, box.top);
					bottom = Math.min(bottom, box.bottom);
				}
				if (node.matches("dialog:modal")) break;
			}
			const first = el.querySelector(".hunk, article h1, article h3");
			const row = first.getBoundingClientRect();
			return { width: right - left, height: bottom - top, first: row.top,
				visible: [left + 2, right - 2].every(x => [top + 2, bottom - 2].every(y =>
					el.contains(document.elementFromPoint(x, y)))) && first.contains(document.elementFromPoint(row.left + 8, row.top + 8)),
				overflow: document.documentElement.scrollWidth > innerWidth };
		});
		console.log(phase, name, width, height, report);
		await capture([phase, name, width].join("-"));
		if (!before) {
			assert.ok(report.visible && !report.overflow);
			const rail = await page.evaluate(() => document.querySelector(".task-rail")?.offsetWidth ?? 0);
			assert.ok(rail <= 64);
			if (name === "patch" && width === 692) {
				assert.equal(rail, 64);
				const list = await page.getByRole("region", { name: "Changed files" }).boundingBox();
				assert.ok(Math.abs(report.width + list.width + rail - width) <= 1);
				assert.ok(report.width >= width / 2);
			} else assert.equal(report.width, width);
			if (name === "patch") {
				// The pinned controls leave space for the patch at both phone widths.
				assert.ok(report.first <= 222 && report.height >= height - 276);
				assert.equal(await page.locator(".change-context .review-tabs button").count(), 3);
				assert.ok(await page.locator(".change-file").getByText(/Partial list/).isVisible());
			}
			else assert.ok(report.height >= height - 56);
		}
	}
}
