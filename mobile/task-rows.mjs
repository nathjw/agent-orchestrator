import assert from "node:assert/strict";
import { checkTextFit, drawer, settle } from "./screen-space.mjs";

export function taskRowsHost() {
	window.prepareTaskRows = tasks => {
		tasks.splice(10);
		for (const [i, task] of tasks.entries()) {
			task.status = "idle";
			task.activity.state = "idle";
			task.taskLifecycle = i < 2 ? "open" : i < 4 ? "on_hold" : "completed";
			task.prs = i < 4 ? [] : [{ number: 88 - i, state: "merged", review: "approved" }];
			if ([1, 3, 4, 5].includes(i)) task.updatedAt = "2099-01-01T00:00:00Z";
		}
		Object.assign(tasks[0], { outputType: "artifact", displayStatus: "Awaiting review" });
		tasks[1].displayName = "Trail notes";
		tasks[4].displayName = "Check trail access rules near the eastern park boundary before reopening the old walking tracks";
		tasks[5].displayName = "Improve contour labels on high contrast walking maps and preserve the scale when rotating";
		tasks[6].displayName = "Save the selected campsite after switching map layers in offline mode";
		tasks[7].displayName = "Warn when the survey data for a trail has expired";
		tasks[8].displayName = "Export route summaries together with field observations";
		tasks[9].displayName = "Restore the last survey location when reconnecting";
		window.updateNotes = () => {
			tasks[1].updatedAt = "2099-01-02T00:00:00Z";
			window.ordered("lab-0", tasks[1].id);
		};
	};
}

export async function checkLayout(rows, wide, gutter) {
	const report = await rows.evaluateAll(nodes => nodes.map(row => {
		const box = el => el.getBoundingClientRect();
		const title = row.querySelector("strong"), status = row.querySelector("small");
		const children = [...row.children];
		const button = box(row), first = box(title), last = box(status);
		// On the cover an unread chat also fits its state on the title line.
		// Allow the state up to 35% of the text grid across system fonts.
		const inlineChat = row.matches(".chat-row") && last.left >= first.right;
		const copy = row.querySelector(".task-copy");
		const titleFits = inlineChat
			? first.width >= box(copy).width * .65 - parseFloat(getComputedStyle(copy).columnGap) - 1 &&
				title.scrollHeight <= title.clientHeight && title.scrollWidth <= title.clientWidth
			: first.width > button.width / 2;
		return {
			y: button.top, gutter: button.left - box(row.closest(".master")).left,
			height: button.height, width: button.width, title: first.width, titleFits,
			icons: children.filter(el => el.matches(':is(svg, .busy-icon)[aria-hidden="true"]')).map(el => box(el).width),
			aligned: last.left >= first.right && last.right >= button.right - button.width / 3,
			stacked: last.top >= first.bottom && first.left === last.left,
			fits: row.scrollWidth <= row.clientWidth && status.scrollWidth <= status.clientWidth &&
				children.every((el, i) => !i || box(el).left >= box(children[i - 1]).right) &&
				first.height <= 2 * parseFloat(getComputedStyle(title).lineHeight) + 1,
		};
	}));
	assert.ok(report.length);
	for (const r of report) {
		assert.ok(r.fits && r.height >= 48 && r.titleFits && (wide ? r.aligned : r.stacked), JSON.stringify(r));
		assert.equal(r.gutter, gutter);
		assert.equal(r.icons.length, 2);
	}
	console.log(report.length, "tasks", report[0]);
	return report[0];
}

export async function checkTaskRows({ page, button, before, capture, back }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	const rows = page.locator(".master .task-row");
	const notes = rows.filter({ hasText: "Trail notes" });
	const input = page.getByRole("textbox", { name: /^Message / });
	const shot = async name => {
		await settle(page);
		await capture((before ? "before-" : "after-") + name);
	};
	async function resize(width, height, scale = 1, hinge = null) {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, hinge });
		await settle(page);
	}
	await button(/River Atlas/).click();
	await notes.waitFor();
	const reads = () => page.evaluate(() => window.calls.filter(op => op === "listSessions").length);
	const initial = await reads();
	for (const [size, width, height] of [["cover", 351, 758], ["inner", 692, 716]]) {
		await resize(width, height);
		await shot("tasks-" + size);
		if (!before) {
			const first = await checkLayout(rows, width === 692, width === 692 ? 19 : 13);
			assert.equal(first.y, 96);
			assert.equal(await rows.first().locator("svg.lucide-file-text").count(), 1);
			assert.deepEqual(first.icons, [18, 14]);
			const corners = await rows.evaluateAll(nodes => nodes.slice(0, 2).map(row => {
				const s = getComputedStyle(row);
				return [s.borderTopLeftRadius, s.borderBottomLeftRadius, s.borderTopColor !== s.borderBottomColor];
			}));
			assert.deepEqual(corners, [["12px", "0px", false], ["0px", "12px", true]]);
			assert.equal(first.height, width === 692 ? 49 : 58);
			assert.equal(await page.locator(".task-bucket").count(), 3);
			assert.equal(await button(/Check trail.*old walking tracks.*Merged #84.*Unread/).count(), 1);
		}
	}
	assert.equal(await reads(), initial);
	await notes.tap();
	await input.waitFor();
	await button("More").tap();
	await button("Show list").tap();
	await notes.waitFor();
	assert.equal(await notes.locator(".unread").count(), 0);
	const position = await notes.boundingBox();
	await page.evaluate(() => {
		window.holdNext("listSessions");
		window.updateNotes();
	});
	await page.waitForFunction(() => window.held.has("listSessions"));
	assert.deepEqual(await notes.boundingBox(), position);
	await page.evaluate(() => window.held.get("listSessions")());
	await notes.locator(".unread").waitFor();
	assert.deepEqual(await notes.boundingBox(), position);
	await shot("split-inner");
	assert.equal(await notes.getAttribute("aria-pressed"), "true");
	if (!before) {
		await checkLayout(rows, false, 10);
		assert.equal(await notes.evaluate(el => {
			const s = getComputedStyle(el);
			return s.borderRadius === "10px" && s.borderColor === getComputedStyle(el.querySelector(".unread")).backgroundColor;
		}), true);
	}
	await resize(351, 758);
	await shot("split-cover");
	assert.ok(!await notes.isVisible());
	const draft = "Keep this crossing closed";
	await input.fill(draft);
	await resize(740, 716, 1, { vertical: true, start: 360, end: 380 });
	assert.ok((await notes.boundingBox()).x + (await notes.boundingBox()).width <= 360);
	assert.ok((await input.boundingBox()).x >= 380);
	await shot("hinge");
	await resize(692, 716);
	await rows.first().press("Enter");
	await page.getByLabel(/^Message .*Survey creek/).waitFor();
	assert.equal(await input.inputValue(), "");
	await notes.tap();
	await page.getByLabel(/^Message .*Trail notes/).waitFor();
	assert.equal(await input.inputValue(), draft);
	await button("More").tap();
	await button("Hide list").tap();
	assert.ok(!await notes.isVisible());
	await resize(351, 758);
	assert.equal(await input.inputValue(), draft);
	await back();
	await notes.waitFor();
	assert.ok(await notes.evaluate(el => el === document.activeElement));
	await button("Search").click();
	await page.getByLabel("Search tasks").fill("trail");
	await resize(351, 360);
	await shot("filtered");
	assert.equal(await page.locator(".task-bucket").count(), 0);
	if (!before) await checkLayout(rows, false, 13);
	await button("Clear search").click();
	await button("Close search").click();
	await resize(351, 758);
	await drawer(button);
	await button("Queue").click();
	const queue = page.locator(".queue-lane .queue-row").first();
	await queue.waitFor();
	await shot("queue-cover");
	if (!before) {
		const box = await queue.boundingBox();
		assert.equal(box.x, 13);
		// The same title can wrap on another system font.
		const lines = await checkTextFit(queue.locator("strong"), 150);
		assert.equal(Math.round(box.height), lines === 1 ? 58 : 80);
	}
	await resize(692, 716);
	await shot("queue-inner");
	await resize(351, 758);
	await drawer(button);
	await button("Tasks").click();
	await drawer(button);
	await button("Settings").click();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).click();
	await back();
	await notes.waitFor();
	await shot("light-regular");
	await resize(320, 480, 1.6);
	await shot("large");
	if (!before) await checkLayout(rows, false, 13);
	await resize(692, 716);
	await shot("light-inner");
	await notes.tap();
	await input.waitFor();
	await button("More").tap();
	await button("Show list").tap();
	await notes.waitFor();
	await shot("light-split");
}
