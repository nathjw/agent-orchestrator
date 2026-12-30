import assert from "node:assert/strict";

// Exercise the production bundle at the same dimensions and text scale on
// both revisions. Count fully exposed buttons, including their hit regions.
export async function checkScan({ page, button, capture, before }, name) {
	const inbox = name === "inbox";
	const activity = name === "project-activity" || name === "chat-activity";
	const minimumRows = { inbox: 6, tasks: 5, "chat-activity": 7 };
	const rows = page.locator(".master .task-row");
	const phase = before ? "before" : "after";
	async function resize(width, height, scale = 1, ime = false) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { scale, ime });
	}
	await rows.first().waitFor();
	const calls = await page.evaluate(() => window.calls.length);
	for (const [width, height, scale] of [[351, 758, 1], [692, 716, 1], [320, 680, 1.6]]) {
		await resize(width, height, scale);
		const report = await rows.evaluateAll((rows, scale) => {
			const visible = rows.filter(row => {
				const r = row.getBoundingClientRect();
				const x = r.left + r.width / 2, y = r.top + r.height / 2;
				return r.height >= 48 && [[x, r.top + 1], [x, r.bottom - 1], [r.left + 1, y], [r.right - 1, y]]
					.every(([left, top]) => row.contains(document.elementFromPoint(left, top)));
			});
			return {
				top: rows[0].getBoundingClientRect().top, first: visible[0] === rows[0], visible: visible.length,
				title: Math.round(rows[0].querySelector("strong").getBoundingClientRect().width),
				overflow: rows.some(row => row.scrollWidth > row.clientWidth),
				clipped: visible.slice(0, 5).some(row => {
					const title = row.querySelector("strong");
					if (title.scrollHeight <= title.clientHeight + 1) return false;
					if (row.matches(".inbox-row") && scale > 1) return true;
					// Long subjects may clamp after two complete lines.
					return !row.matches(".session-row, .inbox-row") || title.title !== title.textContent ||
						Math.abs(title.clientHeight - 2 * parseFloat(getComputedStyle(title).lineHeight)) > 1;
				}),
			};
		}, scale);
		console.log(phase, name, width, height, scale, report);
		await capture([phase, name, width].join("-"));
		if (before) continue;
		assert.ok(report.first && !report.overflow && !report.clipped);
		if (scale === 1) {
			assert.ok(report.top <= 96);
			// Tasks reserves space for both a state icon and a chevron.
			const minimum = width === 351 ? (inbox ? 279 : 254) : 380;
			assert.ok(report.title >= minimum);
			const required = name === "project-activity" ? (width === 351 ? 10 : 12) : minimumRows[name];
			assert.ok(report.visible >= required);
			if (inbox || activity) {
				const first = rows.first();
				const status = await first.locator(".task-status").boundingBox();
				const context = await first.locator(inbox ? ".consequence" : "time").boundingBox();
				if (inbox) assert.equal(context.y > status.y + 5, width === 351);
				else {
					assert.equal(context.x > width - 120, width === 692);
					if (width === 351) assert.ok(Math.abs(context.y - status.y) < 2);
				}
			}
		}
	}
	await page.locator(".master .reading").evaluate(async el => {
		if (el.scrollHeight <= el.clientHeight) throw new Error("Stress list must scroll");
		for (const top of [250, el.scrollHeight, 0]) {
			el.scrollTop = top;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}
	});
	assert.equal(await page.evaluate(() => window.calls.length), calls);
	if (activity) return;
	await resize(351, 758);
	await button(/^Choose view/).click();
	await capture(phase + "-" + name + "-views");
	await page.keyboard.press("Escape");
	if (!inbox) {
		await button("Search").click();
		await page.getByLabel("Search tasks").fill("offline");
		await resize(351, 360, 1, true);
		await capture(phase + "-tasks-search");
		if (!before) {
			assert.equal(await rows.count(), 2);
			const labels = await rows.locator("small").allInnerTexts();
			assert.match(labels[1], /river-198/);
			assert.match(labels[0], /river-193/);
			await button("Clear search").click();
		}
		await button("Close search").click();
	}
	await resize(390, 810);
}
