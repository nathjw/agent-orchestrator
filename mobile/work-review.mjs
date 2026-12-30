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
	const details = page.locator(".work-review").getByRole("button", { name: "Execution details" });
	const load = async (autoReview = true) => {
		await page.reload();
		await page.evaluate(autoReview => {
			const { proposal, defaults, lanes } = window.editorLab;
			Object.assign(proposal, { prompt: "Check route labels.", title: "Check route labels", dependencies: [],
				attachments: [], raisedByAgent: undefined });
			const reviewer = { harness: "codex", agentConfig: { model: "atlas", effort: "high", permissions: "auto", useMemories: true } };
			Object.assign(defaults, { useMemories: true, maxCostUsd: undefined, autoMerge: true, reviewer });
			window.launchLab.reviewers.splice(0, 2, reviewer,
				{ harness: "codex", agentConfig: { model: "stream-v2", effort: "xhigh" } });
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
		const id = "wq-check-route-labels-" + "a".repeat(48);
		await page.evaluate(id => {
			const { proposal, items } = window.editorLab;
			items.find(row => row.id === "licences").dependencies = [];
			Object.assign(proposal, { id, raisedByAgent: { name: "lab-101", sessionId: "lab-101" } });
		}, id);
		await drawer(button);
		await button("Queue").tap();
		await page.locator('[data-anchor="' + id + '"]').tap();
		await button(/^Choose view · Work item/).tap();
		await page.getByRole("dialog", { name: "Views" }).getByRole("button", { name: "Execution details" }).tap();
		const saved = page.locator(".work-item");
		await page.locator('[data-anchor="settings"]:focus').waitFor();
		await shot("saved");
		if (!before) {
			assert.match(await saved.innerText(), /Build · Revision 3[\s\S]*Unlimited · Whole task[\s\S]*Primary reviewer\s*Codex · atlas · High\s*Auto · Memories requested/);
			assert.doesNotMatch(await saved.innerText(), /lane-0|wq-check|lab-101/);
			const technical = button("Technical details");
			await technical.focus();
			await page.keyboard.press("Enter");
			assert.equal(await technical.getAttribute("aria-expanded"), "true");
			assert.match(await saved.innerText(), /Origin\s*lab-101[\s\S]*Item ID\s*wq-check[^\s]*[\s\S]*Lane ID\s*lane-0/);
			await page.setViewportSize({ width: width === 351 ? 692 : 351, height });
			await settle(page);
			assert.ok(await technical.evaluate(el => el === document.activeElement));
			await page.setViewportSize({ width, height });
			await settle(page);
			await technical.evaluate(el => el.scrollIntoView({ block: "start" }));
			assert.ok(await saved.evaluate(el => el.scrollWidth <= el.clientWidth));
			assert.equal(await saved.getByText(id, { exact: true }).count(), 1);
			assert.equal((await saved.innerText()).split("lab-101").length, 2);
		}
		await shot("technical");
		const technicalTop = !before && (await button("Technical details").boundingBox()).y;
		await button("More").tap();
		await button("Review").tap();
		await approve.getByLabel("Brief to send").waitFor();
		await details.evaluate(el => el.scrollIntoView({ block: "end" }));
		await shot("approve");
		const body = approve.locator(".sheet-body");
		const top = await body.evaluate(el => el.scrollTop);
		if (!before) {
			await checkButtons(approve);
			assert.match(await approve.innerText(), /as soon as it’s eligible[\s\S]*revision 3[\s\S]*can push[\s\S]*host can merge/);
			assert.doesNotMatch(await approve.innerText(), /lane-0|https:|wq-check/);
			assert.equal(await details.getAttribute("aria-expanded"), "false");
			assert.ok((await details.boundingBox()).height >= 48);
			assert.match(await approve.innerText(), /Primary reviewer\s*Codex · atlas · High\s*Auto · Memories requested/);
		}
		await details.tap();
		if (!before) {
			assert.equal(await details.getAttribute("aria-expanded"), "true");
			assert.match(await approve.innerText(), /survey@example.invalid[\s\S]*Primary reviewer[\s\S]*Memories requested[\s\S]*Item ID\s*wq-check[^\s]*[\s\S]*Lane ID\s*lane-0/);
			await checkButtons(approve);
		}
		await shot("details");
		if (!before) {
			await approve.getByText("Workflow action IDs").evaluate(el => el.scrollIntoView({ block: "end" }));
			await shot("references");
			await details.tap();
			await settle(page);
			assert.equal(await body.evaluate(el => el.scrollTop), top);
			await button("Cancel").tap();
			assert.equal(await brief.inputValue(), "Check route labels.");
			assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
			await back();
			await page.getByRole("dialog", { name: "Edit work item" }).waitFor({ state: "detached" });
			await settle(page);
			assert.equal(await button("Technical details").getAttribute("aria-expanded"), "true");
			assert.ok(Math.abs((await button("Technical details").boundingBox()).y - technicalTop) < 2);
		}
		await load();
		await button("New task").tap();
		await page.getByLabel("Title · optional").fill("Survey");
		await brief.fill("Check the route.");
		await button("Review & start").tap();
		await start.getByLabel("Brief to send").waitFor();
		await button("Start task").tap({ trial: true });
		await details.evaluate(el => el.scrollIntoView({ block: "end" }));
		await shot("start");
		if (before) continue;
		assert.doesNotMatch(await start.innerText(), /lane|eligible|Prerequisites|revision 3/i);
		assert.match(await start.innerText(), /Primary reviewer\s*Codex · atlas · High\s*Auto · Memories requested\s*Supporting reviewer 1\s*Codex · stream-v2 · Extra high\s*Read-only \(default\)/);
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
	assert.doesNotMatch(await pending.innerText(), /Primary reviewer/);
	await capture("pending-update");
	await details.tap();
	assert.match(await pending.innerText(), /Primary reviewer\s*Codex · atlas · High\s*Inactive · Auto · Memories requested/);
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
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
	await page.setViewportSize({ width: 320, height: 758 });
	const support = start.locator(".execution-facts").getByText("Supporting reviewer 1");
	await support.evaluate(el => el.scrollIntoView({ block: "center" }));
	await settle(page);
	await checkButtons(start);
	await capture("large-reviewers");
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
