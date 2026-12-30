import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

// Exercise the same mounted controls across a fold, including Android font scaling.
export async function actionLayout({ page, capture, before }, name, controls, count) {
	for (const [width, height, large] of [[692, 716], [351, 758], [351, 758, true]]) {
		await page.setViewportSize({ width, height });
		if (large) await preferences(page, true);
		await settle(page);
		await controls.first().scrollIntoViewIfNeeded();
		await settle(page);
		await capture([before ? "before" : "after", name, width + (large ? "-large" : "")].join("-"));
		if (before) continue;
		const boxes = await controls.evaluateAll(rows => rows.map(el => {
			const pane = el.closest(".reading");
			const r = el.getBoundingClientRect();
			const fits = [pane, el, ...el.querySelectorAll("span, small")].every(node =>
				node.scrollWidth <= node.clientWidth + 1 && (node === pane || node.scrollHeight <= node.clientHeight + 1));
			return { top: r.top, bottom: r.bottom, height: r.height, fits, background: getComputedStyle(el).backgroundColor };
		}));
		assert.equal(boxes.length, count);
		for (const [i, box] of boxes.entries()) {
			assert.ok(box.fits && box.height >= 48 && (!i || box.top >= boxes[i - 1].bottom), JSON.stringify(boxes));
			assert.equal(box.background, "rgba(0, 0, 0, 0)");
		}
	}
	await preferences(page, false);
	await settle(page);
}

async function preferences(page, large) {
	await page.evaluate(large => {
		document.documentElement.dataset.theme = large ? "light" : "dark";
		document.documentElement.dataset.density = large ? "compact" : "normal";
		window.aoWindow = { scale: large ? 1.45 : 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	}, large);
}
