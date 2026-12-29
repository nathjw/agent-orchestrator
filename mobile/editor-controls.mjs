import assert from "node:assert/strict";
import { checkDialogAncestors, drawer, settle } from "./screen-space.mjs";

async function footer(page) {
	const row = page.locator(".launch-files");
	const [clip, type, review] = await row.locator(".attachments > button, :scope > button").evaluateAll(nodes =>
		nodes.map(el => {
			const { x, y, width, height, right, bottom } = el.getBoundingClientRect();
			return { x, y, width, height, right, bottom, fits: el.scrollWidth <= el.clientWidth + 1 };
		}));
	for (const box of [clip, type, review]) {
		assert.ok(box.width >= 48 && box.height >= 48 && box.fits && box.x >= 0 &&
			box.right <= page.viewportSize().width, JSON.stringify(box));
	}
	assert.ok(clip.right <= type.x && type.right < review.x);
	assert.ok(type.y < review.bottom && review.y < type.bottom);
	return { row: await row.boundingBox(), type, review };
}

export async function checkEditorControls({ page, button, before, capture, back, metrics }) {
	const settings = page.getByRole("dialog", { name: "Settings", exact: true });
	const agent = settings.getByRole("button", { name: /^Codex/ });
	const policy = settings.getByRole("button", { name: /^Approval policy.*Lead/ });
	const picker = page.getByRole("dialog", { name: "Approval policy" });
	const opener = button(before ? "Settings" : /^Settings · /);
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const focused = el => el === document.activeElement;
	await page.addInitScript(() => sessionStorage.clear());
	const reset = async () => {
		await page.reload();
		await button(/River Atlas/).click();
	};
	for (const [width, height] of [[351, 758], [692, 716]]) {
		const shot = async name => {
			await settle(page);
			await capture("controls-" + (before ? "before" : "after") + "-" + width + "-" + name);
		};
		await page.setViewportSize({ width, height });
		await reset();
		await button("New task").click();
		await opener.waitFor();
		await shot("new");
		await opener.tap();
		await agent.tap();
		const inherited = settings.getByRole("button", { name: /^Approval policy.*Project default · Approve for me/ });
		await inherited.waitFor();
		await shot("launch-agent");
		await inherited.tap();
		assert.ok(await picker.getByRole("radio", { name: /^Project default/ }).isChecked());
		await shot("launch-policy");
		await back();
		assert.ok(await inherited.evaluate(focused));
		await back();
		if (before) await back();
		else {
			const editor = page.getByRole("dialog", { name: "New task", exact: true });
			assert.equal(await editor.getByRole("button", { name: /^Settings/ }).count(), 1);
			assert.equal(await opener.getAttribute("aria-label"), "Settings · Implementation");
			assert.equal(await opener.getAttribute("aria-haspopup"), "dialog");
			const { row, type, review } = await footer(page);
			const gap = Math.min(type.y, review.y) - row.y - 1;
			assert.ok(gap >= 8 && gap <= 10 && height - review.bottom >= 8);
			await opener.press("Enter");
			assert.ok(await settings.getByLabel("Task type", { exact: true }).evaluate(focused));
			await page.keyboard.press("Escape");
			assert.ok(await opener.evaluate(focused));
			await page.evaluate(() => window.holdNext("pick"));
			await button("Attach files").tap();
			await page.getByText("Preparing files…", { exact: true }).waitFor();
			await shot("import");
			const pendingType = await opener.boundingBox();
			const pendingReview = await button("Review & start").boundingBox();
			assert.ok(pendingType.x + pendingType.width < pendingReview.x, JSON.stringify({ pendingType, pendingReview }));
			assert.deepEqual([pendingType.x, pendingType.width, pendingReview.x], [type.x, type.width, review.x]);
			await page.evaluate(() => window.held.get("pick")());
			const files = page.locator(".launch-files .file-chip");
			await files.first().waitFor();
			const count = await files.count();
			await brief.fill("Survey this crossing.\n".repeat(90));
			await brief.press("Control+End");
			await brief.press("!");
			await settle(page);
			const state = el => [el.value, el.selectionStart, el.selectionEnd, el.scrollTop];
			const saved = await brief.evaluate(state);
			assert.ok(saved[0].endsWith("!") && saved[3] > 0);
			await opener.tap();
			await settings.getByLabel("Task type", { exact: true }).selectOption("planning");
			await back();
			await settle(page);
			assert.ok(await brief.evaluate(focused));
			assert.deepEqual(await brief.evaluate(state), saved);
			assert.equal(await files.count(), count);
			assert.equal(await opener.getAttribute("aria-label"), "Settings · Planning");
			await shot("planning-files");
			await footer(page);
			await button("Review & start").tap();
			await button("Start task").waitFor();
			assert.equal(await settings.count(), 0);
			await back();
			await button("More").tap();
			await button("Discard").tap();
			await page.getByRole("dialog", { name: "Discard phone draft?" }).getByRole("button", { name: "Discard", exact: true }).tap();
		}
		await drawer(button);
		await button("Queue").click();
		await button("Work item").click();
		await shot("work");
		await button("Settings").click();
		await agent.waitFor();
		await shot("settings");
		if (!before) {
			assert.deepEqual(await settings.locator(".setting-group").evaluateAll(groups =>
				groups.map(g => g.querySelectorAll(".setting-summary").length)), [3, 2]);
			assert.equal(await settings.getByRole("button", { name: "Prerequisites None" }).count(), 1);
			assert.ok(await settings.locator(".setting-summary").evaluateAll(rows =>
				rows.every(row => row.offsetHeight >= 64 && row.querySelectorAll("svg").length === 2)));
		}
		await agent.tap();
		await policy.waitFor();
		await shot("agent");
		if (!before) {
			assert.equal(await agent.getAttribute("aria-expanded"), "true");
			assert.equal(await policy.getAttribute("aria-haspopup"), "dialog");
			assert.equal(await policy.getAttribute("aria-expanded"), null);
			assert.ok((await policy.boundingBox()).height >= 48);
			const model = await settings.getByLabel("Model", { exact: true }).boundingBox();
			const effort = await settings.getByLabel("Effort", { exact: true }).boundingBox();
			assert.ok(model.y === effort.y && model.width > width * .38);
		}
		await policy.tap();
		await page.getByRole("radio", { name: /^Auto / }).waitFor();
		await checkDialogAncestors(picker);
		await shot("policy");
		await back();
		assert.ok(await policy.evaluate(focused));
		if (!before) {
			assert.equal(await agent.getAttribute("aria-expanded"), "true");
			await agent.tap();
			assert.equal(await policy.count(), 0);
		}
		await back();
		assert.deepEqual(await page.evaluate(() => [window.editorLab.writes, window.launchLab.writes]), [[], []]);
	}
	if (before) return;
	await reset();
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).tap();
	await back();
	await button("New task").tap();
	await page.setViewportSize({ width: 351, height: 396 });
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await settle(page);
	await footer(page);
	await capture("controls-light-large-short");
	await opener.tap();
	await agent.tap();
	await policy.waitFor();
	await policy.scrollIntoViewIfNeeded();
	assert.ok(await settings.getByLabel("Effort", { exact: true }).evaluate(el =>
		el.getBoundingClientRect().top > el.closest(".work-grid").querySelector('[aria-label="Model"]').getBoundingClientRect().bottom));
	await capture("controls-light-large-field");
	await policy.tap();
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false, { vertical: true, start: 336, end: 356 });
	const box = await picker.boundingBox();
	assert.ok(box.x >= 356 || box.x + box.width <= 336);
	await capture("controls-light-hinge");
	await back();
	await metrics(false);
	assert.ok(await policy.evaluate(focused));
	await back();
	await opener.tap();
	await settings.getByLabel("Task type", { exact: true }).waitFor();
	await back();
	assert.deepEqual(await page.evaluate(() => [window.editorLab.writes, window.launchLab.writes]), [[], []]);
}
