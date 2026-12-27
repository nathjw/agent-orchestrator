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
		await capture([phase, name, width].join("-"));
		if (!before) {
			assert.ok(report.visible && !report.overflow);
			assert.ok(report.header <= 56 && report.top <= 165);
		}
	}
}
