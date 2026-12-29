import assert from "node:assert/strict";
import { checkDialogAncestors, drawer, settle } from "./screen-space.mjs";

// Use the production bundle and disposable bridge replies. Neither path
// should need to submit a request to inspect the reviewed snapshot.
async function checkButtons(sheet) {
	await checkDialogAncestors(sheet);
	assert.ok(await sheet.evaluate(dialog => {
		const body = dialog.querySelector(".sheet-body");
		const footer = dialog.querySelector(".actions").getBoundingClientRect();
		const buttons = [...dialog.querySelectorAll(":scope > .sheet-content > :is(.bar, .actions) button")];
		return buttons.length === 3 && buttons.every(button => {
			const r = button.getBoundingClientRect();
			return r.width >= 48 && r.height >= 48 && r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight &&
				button.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
		}) && body.scrollWidth <= body.clientWidth && body.getBoundingClientRect().bottom <= footer.top + 1;
	}));
}

export async function checkWorkReview({ page, button, before, capture, back, metrics }) {
	await page.addInitScript(() => sessionStorage.clear());
	const start = page.getByRole("dialog", { name: "Start this task?" });
	const approve = page.getByRole("dialog", { name: "Approve this work?" });
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const details = button("Execution details");
	const load = async (autoReview = false) => {
		await page.reload();
		await page.evaluate(autoReview => {
			const { proposal, defaults, lanes } = window.editorLab;
			Object.assign(proposal, { prompt: "Check route labels.", title: "Check route labels", dependencies: [],
				attachments: [], raisedByAgent: undefined });
			Object.assign(defaults, { useMemories: true, maxCostUsd: undefined, autoMerge: true });
			lanes[0].maxConcurrency = 2;
			window.launchLab.autoReview = autoReview;
			window.launchLab.workflowActions = ["ao.requestNativeReview", "ao.sendCI", "ao.sendFeedback",
				"ao.sendConflict", "ao.notifySupervisor", "ao.merge", "ao.requestCompletion"];
		}, autoReview);
		await button(/River Atlas/).click();
	};
	for (const [width, height] of [[351, 758], [692, 716]]) {
		const shot = async name => {
			await settle(page);
			await capture((before ? "before-" : "after-") + width + "-" + name);
		};
		await page.setViewportSize({ width, height });
		await load();
		await drawer(button);
		await button("Queue").tap();
		await page.locator('[data-anchor="contrast"]').tap();
		await button("More").tap();
		await button("Review").tap();
		await approve.getByLabel("Brief to send").waitFor();
		await shot("approve");
		if (before) {
			await approve.locator("dl").evaluate(el => el.scrollIntoView({ block: "start" }));
		} else {
			await checkButtons(approve);
			assert.match(await approve.innerText(), /as soon as it’s eligible[\s\S]*revision 3[\s\S]*can push[\s\S]*host can merge/);
			assert.doesNotMatch(await approve.innerText(), /lane-0|https:|contrast/);
			assert.equal(await details.getAttribute("aria-expanded"), "false");
			assert.ok((await details.boundingBox()).height >= 48);
			await details.tap();
			assert.equal(await details.getAttribute("aria-expanded"), "true");
			assert.match(await approve.innerText(), /survey@example.invalid[\s\S]*Primary reviewer[\s\S]*Read-only[\s\S]*Item ID · contrast[\s\S]*Lane ID · lane-0/);
			await checkButtons(approve);
		}
		await shot("details");
		if (!before) {
			await details.tap();
			assert.equal(await approve.locator(".sheet-body").evaluate(el => el.scrollTop), 0);
			await button("Cancel").tap();
			assert.equal(await brief.inputValue(), "Check route labels.");
			assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
		}
		await load();
		await button("New task").tap();
		await page.getByLabel("Title · optional").fill("Survey");
		await brief.fill("Check the route.");
		await button("Review & start").tap();
		await start.getByLabel("Brief to send").waitFor();
		await button("Start task").tap({ trial: true });
		await shot("start");
		if (before) continue;
		assert.doesNotMatch(await start.innerText(), /lane|eligible|Prerequisites|revision 3/i);
		await checkButtons(start);
		await button("Edit").tap();
		const text = "  Check each bend.\n\n\tRecord distance and severity.  \n".repeat(350);
		await page.getByLabel("Title · optional").fill("");
		await brief.fill(text);
		await button("Review & start").tap();
		await start.getByRole("heading", { name: "Implementation task" }).waitFor();
		await button("Show full brief").tap();
		assert.equal(await start.getByLabel("Brief to send").textContent(), text);
		await button("Show less").click();
		await checkButtons(start);
		await back();
		assert.equal(await brief.inputValue(), text);
		assert.equal(await page.evaluate(() => window.launchLab.writes.length), 0);
	}
	if (before) return;
	// A valid edit can clear the old workflow diagnostic on a free lane.
	await load();
	await page.evaluate(() => {
		const { defaults, items } = window.editorLab;
		defaults.autoReview = false;
		const item = items.find(row => row.id === "tiles");
		Object.assign(item, { phase: "blocked", error: "Implementation workflow approval required" });
	});
	await drawer(button);
	await button("Queue").tap();
	await page.locator('[data-anchor="tiles"]').tap();
	await button("More").tap();
	await button("Edit work item").tap();
	await button("Review pending").tap();
	const pending = page.getByRole("dialog", { name: "Keep work pending?" });
	await button("Save pending").tap({ trial: true });
	const notice = await pending.locator(".review-notice").innerText();
	assert.match(notice, /The host can merge when required checks pass/);
	assert.match(notice, /Can start as soon as it’s eligible/);
	assert.doesNotMatch(notice, /will wait|approval required/);
	assert.match(await pending.innerText(), /Previous item error · Implementation workflow approval required/);
	assert.deepEqual(await pending.locator(".review-automation dd").allTextContents(), ["Off", "On"]);
	await checkButtons(pending);
	await capture("pending-update");
	await back();

	await load();
	await page.evaluate(() => {
		const { proposal, items, lanes, queue, defaults } = window.editorLab;
		proposal.id = "detour";
		proposal.dependencies = [items[0], items[5]];
		proposal.raisedByAgent = { name: "Planner", sessionId: "lab-1" };
		defaults.maxCostUsd = 0;
		lanes[0].paused = true;
		queue.running = false;
	});
	await drawer(button);
	await button("Queue").tap();
	await page.locator('[data-anchor="detour"]').tap();
	await button("More").tap();
	await button("Review").tap();
	await approve.getByText(/Requires Survey creek crossings/).waitFor();
	assert.match(await approve.innerText(), /Proposed by Planner[\s\S]*queue stopped · lane paused[\s\S]*Requires Publish route files · History · cancelled[\s\S]*\$0 USD/);
	assert.doesNotMatch(await approve.innerText(), /start immediately|as soon as/);
	await checkButtons(approve);
	await capture("waiting");
	await back();
	const review = button("Review");
	const bounds = await review.boundingBox();
	await page.touchscreen.tap(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2);
	await page.touchscreen.tap(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2);
	await approve.waitFor();
	await button("Mark pending").tap({ trial: true });
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await back();

	await load();
	await button("New task").tap();
	await brief.fill("Check the footbridge.");
	await button("Review & start").tap({ trial: true });
	await page.evaluate(() => { window.launchLab.readerKey = ""; });
	await button("Review & start").tap();
	await start.getByRole("alert").filter({ hasText: /Cannot verify workflow readers/ }).waitFor();
	await button("Retry preview").waitFor();
	assert.ok(await button("Start task").isDisabled());
	await checkButtons(start);
	await capture("blocked");
	await details.tap();
	await checkButtons(start);
	await back();
	assert.equal(await brief.inputValue(), "Check the footbridge.");
	await load(true);
	await button("New task").click();
	await brief.fill("Review the proposed detour and update the crossing map.");
	await button(/^Settings · /).tap();
	await page.getByLabel("Workflow", { exact: true }).selectOption("field.design@2");
	await back();
	await button("Review & start").tap();
	const publisher = start.getByRole("checkbox", { name: /Use @field-review .*COMMENT.*cannot grant PR approval/ });
	await publisher.waitFor();
	assert.ok(!await publisher.isChecked() && await button("Start task").isDisabled());
	await publisher.check();
	await details.click();
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await checkButtons(start);
	assert.ok(await publisher.isChecked());
	await details.click();
	await page.evaluate(() => {
		document.documentElement.dataset.theme = "light";
		document.documentElement.dataset.density = "compact";
		window.aoWindow = { scale: 1.55, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await publisher.scrollIntoViewIfNeeded();
	await settle(page);
	await checkButtons(start);
	await capture("light-compact-consent");
	await page.setViewportSize({ width: 320, height: 275 });
	await details.click();
	await checkButtons(start);
	await capture("large-short-details");
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false, { vertical: true, start: 330, end: 350 });
	assert.ok((await start.boundingBox()).x >= 350);
	await checkButtons(start);
	await capture("hinge-details");
	await back();
	assert.equal(await start.count(), 0);
	assert.equal(await page.evaluate(() => window.launchLab.writes.length), 0);
	console.log("Work review passed on cover, unfolded, large text, short window and separating hinge");
}
