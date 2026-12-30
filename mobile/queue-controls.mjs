import assert from "node:assert/strict";
import { dispatchTouch, observeControl } from "./refresh.mjs";
import { reach, settle } from "./screen-space.mjs";

export function watchTombstones() {
	window.tombstones = [];
	new MutationObserver(records => {
		for (const r of records) for (const node of r.addedNodes)
			if (node.textContent.includes("deleted on the host")) window.tombstones.push(node.textContent);
	}).observe(document.body, { childList: true, subtree: true });
}

export async function checkQueueControls({ page, button, before, capture, back, metrics }) {
	const tap = name => button(name).tap();
	const more = async name => { await tap("More"); await tap(name); };
	const row = page.locator('.queue-row[data-anchor="tiles"]');
	const toggle = button("3 empty lanes");
	const notice = page.getByText("Work item deleted", { exact: true });
	const status = page.locator("header .queue-status");
	const shot = async name => {
		await settle(page);
		await capture((before ? "before-" : "after-") + name + "-" + page.viewportSize().width);
	};
	const resize = async (width, height) => {
		await page.setViewportSize({ width, height });
		await settle(page);
	};
	const change = async action => {
		await more(action + " queue");
		await tap(action + " queue");
		await page.getByText(action === "Start" ? "Running" : "Stopped", { exact: true }).waitFor();
	};
	await page.addInitScript(() => sessionStorage.clear());
	if (!before || process.argv.includes("--notices")) {
		await checkNotices({ page, button, before, shot, resize, tap, more, row, back, metrics });
		if (before) return;
	}
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await resize(width, height);
		await page.reload();
		await page.evaluate(() => {
			const { lanes, items } = window.editorLab;
			lanes.push({ ...lanes[0], id: "lane-3", position: 3 });
			lanes.forEach((lane, index) => Object.assign(lane, { name: "Lane " + (index + 1), maxConcurrency: 2, paused: false }));
			items.splice(0, items.length, { ...items[1], title: "Test", draft: true });
		});
		await page.evaluate(watchTombstones);
		await tap(/River Atlas/);
		await tap("Menu");
		await tap("Queue");
		await row.waitFor();
		await change("Stop");
		await shot("stopped");
		await change("Start");
		await shot("running");
		if (!before) {
			await reach(button("Menu"), button(/^Choose view · Work queue · Running/), button("Search"), button("Work item"), button("More"));
			assert.equal(await page.getByText(/Queue (start|stop) requested/).count(), 0);
			assert.equal((await page.locator("header").boundingBox()).height, 54);
			const title = await page.getByRole("heading", { name: "Work queue" }).boundingBox();
			const state = await status.boundingBox();
			assert.ok(width === 351 ? state.y >= title.y + title.height : state.x > title.x + title.width);
			assert.equal(await toggle.getAttribute("aria-expanded"), "false");
		}
		await tap("More");
		await shot("options");
		if (!before) {
			await reach(button("Add lane"), button("Stop queue"));
			assert.equal(await page.locator(".panel-options button").count(), 2);
		}
		await back();
		await toggle.tap();
		await shot("empty");
		if (before) {
			await back();
			await tap("Lane 1 lane options");
		} else {
			assert.equal(await toggle.getAttribute("aria-expanded"), "true");
			assert.equal(await page.locator(".empty-lanes .queue-bar").count(), 3);
			assert.equal(await page.locator("dialog").count(), 0);
			await reach(toggle, button("Focus Lane 2"), button("Lane 2 lane options"));
			// Move the only card to Lane 2. Lane 1 takes its empty row mid-touch.
			const control = n => page.locator(".empty-lanes").getByRole("button", {
				name: width === 351 ? "Lane " + n + " lane options" : "Focus Lane " + n, exact: true,
			});
			await page.evaluate(() => {
				window.holdNext("getProjectWorkQueue");
				window.editorLab.items[0].laneId = "lane-1";
				window.ordered("lab-0");
			});
			await page.waitForFunction(() => window.held.has("getProjectWorkQueue"));
			await observeControl(control(2));
			const down = await page.evaluate(() => window.tapPoint());
			await dispatchTouch(page, async () => {
				await page.evaluate(() => window.held.get("getProjectWorkQueue")());
				await control(1).waitFor();
				assert.ok(await control(1).evaluate((el, { x, y }) => el.contains(document.elementFromPoint(x, y)), down));
			});
			await page.getByText(/That destination changed/).waitFor();
			assert.equal(await page.locator("dialog").count(), 0);
			assert.ok(await toggle.isVisible());
			await page.evaluate(() => {
				window.editorLab.items[0].laneId = "lane-0";
				window.ordered("lab-0");
			});
			await control(2).waitFor();
			await tap("Lane 2 lane options");
			await page.getByRole("dialog").getByText("Lane 2").waitFor();
			await reach(button("New draft"), button("Edit lane"));
		}
		await shot("lane");
		await back();
		await row.tap();
		if (!before && width === 351) {
			await tap(/^Choose view · Work item/);
			const choice = page.getByRole("dialog", { name: "Views" }).getByRole("button", { name: "Execution details" });
			await choice.tap();
			await tap("Technical details");
			await settle(page);
			const pane = page.getByRole("region", { name: "Work item" });
			const top = await pane.evaluate(el => el.scrollTop);
			assert.ok(top > 0);
			await resize(692, 716);
			await button("Refresh item").evaluate(el => el.click());
			await settle(page);
			await back();
			await row.tap();
			await button("Technical details").waitFor();
			await resize(351, 758);
			assert.equal(await button("Technical details").getAttribute("aria-expanded"), "true");
			assert.ok(Math.abs(await pane.evaluate(el => el.scrollTop) - top) < 2);
			await tap(/^Choose view · Work item/);
			assert.equal(await choice.getAttribute("aria-pressed"), "true");
			await back();
		}
		await more("Delete work item");
		if (!before) await page.evaluate(() => window.holdNext("deleteWorkQueueItem"));
		await tap("Delete item");
		if (before) await page.getByText(/deleted on the host/).waitFor();
		else {
			await page.waitForFunction(() => window.held.has("deleteWorkQueueItem"));
			await page.evaluate(() => window.ordered("lab-0"));
			await row.waitFor({ state: "detached" });
			await resize(width === 351 ? 692 : 351, width === 351 ? 716 : 758);
			await page.evaluate(() => window.held.get("deleteWorkQueueItem")());
			await notice.waitFor();
			await resize(width, height);
			await reach(button("Work item"), button("Lane 1 lane options"), button("Lane 4 lane options"));
			assert.deepEqual(await page.evaluate(() => window.tombstones), []);
			assert.equal(await page.locator(".work-item, .dual, dialog").count(), 0);
			assert.equal(await page.evaluate(() => window.editorLab.actions.length), 1);
			assert.equal(await notice.getAttribute("role"), "status");
		}
		await shot("deleted");
	}
	if (before) return;
	await resize(920, 716);
	await metrics(false, { vertical: true, start: 410, end: 438 });
	await reach(button("Lane 4 lane options"));
	assert.ok((await notice.boundingBox()).x > 438);
	await shot("hinge");
	await metrics(false);
	await notice.waitFor({ state: "detached", timeout: 4100 });
	await tap("Menu");
	await tap("Settings");
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).click();
	await back();
	await resize(351, 758);
	await shot("light-regular");
	await resize(320, 275);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await settle(page);
	await reach(button("More"), button("Work item"), button("Search"), button("Lane 1 lane options"));
	assert.ok(await status.locator("span").evaluate(el => el.clientWidth >= el.scrollWidth));
	await shot("large-short");
	await tap("Lane 1 lane options");
	await tap("Edit lane");
	const longName = "Verification of trail markers and offline navigation maps";
	await page.getByLabel("Lane name", { exact: true }).fill(longName);
	await tap("Save changes");
	const saved = page.getByText("Lane changes saved", { exact: true });
	await saved.waitFor();
	await reach(button(longName + " lane options"));
	assert.ok(await saved.evaluate(el => {
		const box = el.getBoundingClientRect();
		return box.left >= 0 && box.right <= innerWidth && box.bottom <= innerHeight && el.clientWidth >= el.scrollWidth;
	}));
	await shot("large-notice");
	await tap("More");
	await reach(button("Add lane"), button("Stop queue"));
	await back();
	await metrics(false);
	await resize(692, 716);
	await page.evaluate(() => {
		const { lanes } = window.editorLab;
		while (lanes.length < 15) lanes.push({ ...lanes[0], id: "extra-" + lanes.length, name: "Extra " + lanes.length, position: lanes.length });
		window.ordered("lab-0");
	});
	await button("Extra 14 lane options").waitFor();
	await more("Add lane");
	await page.getByLabel("Lane name", { exact: true }).fill("Final checks");
	await tap("Create lane");
	await button("Final checks lane options").waitFor();
	await settle(page);
	await reach(button("Focus Final checks"), button("Final checks lane options"));
	await tap("More");
	assert.ok(await button("Add lane").isDisabled());
	await page.getByText("Maximum of 16 lanes reached.").waitFor();
	await shot("limit");
	await back();
	await tap("Search");
	await page.getByLabel("Search lanes").fill("missing");
	await page.getByText("No matches.").waitFor();
	assert.equal(await page.locator(".empty-lanes").count(), 0);
	await back();
	await tap("Clear search · missing");
	await back();
	assert.equal(await page.locator(".work-item").count(), 0);
	assert.equal(await page.evaluate(() => window.editorLab.actions.length), 1);
	console.log("Queue state, disclosure, lane limit, notification during tap and deletion across folds passed");
}

async function checkNotices({ page, button, before, shot, resize, tap, more, row, back, metrics }) {
	const notice = page.locator(".queue-notice");
	const lane = button("Focus Mobile");
	const brief = page.locator(".work-item article");
	const top = async locator => (await locator.boundingBox()).y;
	const check = async text => {
		await notice.waitFor();
		assert.equal(await notice.innerText(), text);
		assert.equal(await notice.getAttribute("role"), "status");
		assert.equal(await page.locator(".item-feedback, .queue-notice button").count(), 0);
		const { width, height } = page.viewportSize();
		const box = await notice.boundingBox();
		assert.ok(Math.abs(box.x * 2 + box.width - width) < 1);
		assert.equal(height - box.y - box.height, 22);
		assert.equal(await notice.evaluate(el => getComputedStyle(el).pointerEvents), "none");
		assert.equal(await page.evaluate(text => sessionStorage.getItem("view")?.includes(text), text), false);
	};
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await resize(width, height);
		await page.reload();
		await page.evaluate(() => {
			const { lanes, items } = window.editorLab;
			lanes.forEach((lane, i) => Object.assign(lane, { name: ["Mobile", "Map data", "Other"][i], maxConcurrency: 2, paused: false }));
			const [, tiles, permits, contrast, labels] = items;
			Object.assign(tiles, { position: 3, parallelisable: true,
				prompt: "Save the visible map tiles before the next trip. Keep the last good copy if coverage drops." });
			Object.assign(contrast, { position: 2, dependencies: [] });
			Object.assign(labels, { title: "Review trail labels", draft: true, dependencies: [] });
			Object.assign(permits, { title: "Check access permits", position: 2, dependencies: [] });
		});
		await tap(/River Atlas/);
		await tap("Menu");
		await tap("Queue");
		await row.waitFor();
		const start = await top(lane);
		await tap("Mobile lane options");
		await tap("Edit lane");
		await tap("Pause lane");
		await lane.getByText("Paused").waitFor();
		await row.getByText("Lane paused").waitFor();
		await shot("paused");
		if (!before) {
			await check("Lane paused");
			assert.equal(await page.locator(".queue-list > [role=status]").count(), 0);
			assert.equal(await top(lane), start);
			await page.locator('[data-anchor="crossings"]').getByText("Working").waitFor();
		}
		await page.evaluate(() => {
			window.editorLab.lanes[0].paused = false;
			window.ordered("lab-0");
		});
		await lane.getByText("1/2 active").waitFor();
		await row.getByText("Awaiting host admission").waitFor();
		await shot("resumed");
		if (!before) {
			assert.equal(await top(lane), start);
			assert.equal(await page.getByText(/Lane paused/).count(), 0);
			assert.equal(await notice.count(), 0);
		}
		await row.tap();
		await brief.waitFor();
		const original = await top(brief);
		await more("Return to draft");
		await tap("Return to draft");
		await page.locator(".work-item").getByText("Draft", { exact: true }).waitFor();
		await shot("draft");
		if (before) continue;
		await check("Returned to draft");
		assert.equal(await top(brief), original);
		if (width === 692) {
			await more("Show list");
			await page.locator(".dual").waitFor();
			assert.equal(await page.getByText("Returned to draft").count(), 1);
			assert.equal(await row.getAttribute("aria-pressed"), "true");
			await resize(920, 716);
			await metrics(false, { vertical: true, start: 410, end: 438 });
			assert.ok((await notice.boundingBox()).x > 438);
			await metrics(false);
			await resize(351, 758);
			await check("Returned to draft");
			await resize(width, height);
			await more("Hide list");
		}
		await notice.waitFor({ state: "detached", timeout: 4000 });
		await shot("cleared");
		assert.equal(await top(brief), original);
		assert.deepEqual(await page.evaluate(() => [window.editorLab.actions.length, window.editorLab.laneWrites.length]), [1, 1]);
		await back();
		await row.tap();
		assert.equal(await notice.count(), 0);
	}
}
