import { drawer } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import assert from "node:assert/strict";
import { coordinateTap, observeControl } from "./refresh.mjs";

export async function checkEditor({ page, button, before, back, capture, cover, unfold, metrics }) {
	await checkRolePolicies({ page, button, before, back, capture, cover, unfold, metrics });
	await page.evaluate(() => sessionStorage.clear());
	await page.reload();
	await cover();
	await button(/River Atlas/).click();
	await drawer(button);
	await button("Queue").click();
	const proposal = page.locator('[data-anchor="contrast"]');
	const field = name => page.getByLabel(name, { exact: true });
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const settle = () => page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	// Restore the previous FileComposer format after Desktop deleted its source.
	await proposal.waitFor();
	await page.evaluate(() => {
		const workspace = JSON.parse(sessionStorage.view);
		const project = "lab-0", item = "survey", revision = "7";
		const instance = JSON.stringify([item, "2026-01-01T00:00:00Z"]);
		const field = key => JSON.stringify([project, instance, item, "queue/edit", revision, key]);
		workspace.entries.push(
			[JSON.stringify([project, null, null, "queue-edit", null, "edits"]), [{ item, instance, revision }]],
			[field("title"), "Verify creek crossings"],
			[field("draft"), { text: "Check each crossing against the latest field report.", start: 0, end: 0, direction: "none", top: 0 }],
			[field("files"), [{ id: "one", name: "Field report.md", mimeType: "text/markdown", bytes: 1842 }]],
		);
		// Chat can checkpoint a brief before the first queue settings read.
		const capture = key => JSON.stringify([project, project, project, "queue/orchestrator", "1", key]);
		workspace.entries.push(
			[JSON.stringify([project, null, null, "queue-edit", null, "new"]), [{ draft: "orchestrator", lane: "" }]],
			[capture("draft"), { text: "Check which crossings need a new survey.", start: 0, end: 0, direction: "none", top: 0 }],
		);
		sessionStorage.view = JSON.stringify(workspace);
	});
	await page.reload();
	{
		const pane = page.getByRole("region", { name: "Queue briefs" });
		const summary = page.getByText("Phone copies (2)");
		await summary.waitFor();
		await page.setViewportSize({ width: 351, height: 400 });
		await settle();
		await pane.evaluate(el => el.scrollTop = el.scrollHeight);
		await settle();
		assert.ok(await pane.evaluate(el => el.scrollTop > 0));
		await pane.evaluate(el => el.scrollTop = 0);
		await settle();
		const expandCopies = async () => {
			await summary.click();
			await settle();
			for (const control of [summary, button("Continue phone draft · Orchestrator")]) {
				assert.ok(await control.evaluate(el => {
					const rect = el.getBoundingClientRect(), pane = el.closest(".reading").getBoundingClientRect();
					return rect.top >= pane.top && rect.bottom <= pane.bottom;
				}), "Phone copies should stay visible after expansion");
			}
		};
		await expandCopies();
		await summary.click();
		await settle();
		// Back pins the row itself even when it was visible without scrolling.
		const first = pane.locator(".queue-row").first();
		await first.click();
		await button("More").click();
		await button("Lead").waitFor();
		await back();
		await back();
		await settle();
		assert.ok(await first.evaluate(el => el === document.activeElement));
		assert.equal(await pane.evaluate(el => el.scrollTop), 0);
		await expandCopies();
		await cover();
	}
	await button(/Open phone copy.*survey/).click();
	await brief.waitFor();
	assert.equal(await brief.inputValue(), "Check each crossing against the latest field report.");
	assert(await brief.evaluate(el => el.readOnly));
	await capture("editor-recovery");
	await back();
	{
		await page.evaluate(() => { window.editorLab.defaults.mode = "tui"; });
		await pull(page, "queue");
		await button("Continue phone draft · Orchestrator").click();
		await button("Retry settings").waitFor();
		assert(await brief.evaluate(el => el.readOnly));
		assert.equal(await brief.inputValue(), "Check which crossings need a new survey.");
		await capture("editor-unsupported");
		await button("Discard").click();
		await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
		await button("Continue phone draft · Orchestrator").waitFor({ state: "detached" });
		assert(await button(/Open phone copy.*survey/).isVisible());
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
		await page.reload();
	}
	await proposal.click();
	await button("More").click();
	await button("Edit work item").click();
	await brief.waitFor();
	await page.getByRole("region", { name: "Attachments" }).getByRole("button", { name: /Preview Crossings.csv/ }).waitFor();
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await page.evaluate(() => document.fonts.ready.then(() => true));
		await settle();
		const visible = await brief.evaluate(el => {
			let { left, right, top, bottom } = el.getBoundingClientRect();
			for (let parent = el.parentElement; parent && parent.tagName !== "DIALOG"; parent = parent.parentElement) {
				if (getComputedStyle(parent).overflowY === "visible") continue;
				const r = parent.getBoundingClientRect();
				top = Math.max(top, r.top);
				bottom = Math.min(bottom, r.bottom);
			}
			// Probe both straight edges beside each rounded corner. Fractional
			// layout can put a 3px diagonal inset outside the textarea's arc.
			const radius = parseFloat(getComputedStyle(el).borderTopLeftRadius);
			const hit = (x, y) => document.elementFromPoint(x, y) === el;
			const edges = [left + radius, right - radius].every(x => hit(x, top + 3) && hit(x, bottom - 3)) &&
				[top + radius, bottom - radius].every(y => hit(left + 3, y) && hit(right - 3, y));
			return { height: Math.round(bottom - top), edges };
		});
		console.log(width, height, "visible Brief", visible);
		if (!before) {
			assert.ok(visible.edges && visible.height >= .4 * height);
			assert.ok((await field("Title").boundingBox()).width >= width - 40);
			assert.equal(await page.getByLabel("Execution settings").isVisible(), width === 692);
			const ratio = (await brief.boundingBox()).width / (await field("Title").boundingBox()).width;
			assert.ok(width === 692 ? ratio > .55 && ratio < .65 : ratio > .98);
		}
		await capture("editor-" + (before ? "before-" : "after-") + width);
	}
	if (before) return;
	const settings = page.getByRole("dialog", { name: "Settings", exact: true });
	const section = name => settings.getByRole("button", { name }).click();
	await unfold();
	await button(/^Implementation.*Implementation v1 \(Default\)/).click();
	await field("Task type").selectOption("implementation");
	await section(/^Prerequisites/);
	await button("Choose").click();
	await field("Search prerequisites").fill("Research");
	assert(await page.getByRole("checkbox", { name: /Would create a cycle/ }).isDisabled());
	await field("Search prerequisites").fill("crossings");
	await page.getByRole("checkbox", { name: /Survey creek/ }).check();
	await back();
	await button(/Remove prerequisite Publish route/).click();
	await section(/^Codex/);
	await field("Lead agent").evaluate(el => el.scrollIntoView({ block: "center" }));
	assert.ok(await field("Use memories").isDisabled());
	await capture("editor-options");
	const budget = field("Max cost · USD");
	await budget.fill("4.5");
	await budget.press("Shift+ArrowLeft");
	await page.setViewportSize({ width: 692, height: 457 });
	await metrics(true);
	assert.deepEqual(await budget.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd]), [true, 2, 3]);
	await metrics(false);
	await back();
	assert.ok(await button("Save draft").isDisabled());
	await cover();
	await capture("editor-invalid");
	await button(/whole USD limit/).click();
	assert.ok(await field("Max cost · USD").evaluate(el => el === document.activeElement));
	await field("Max cost · USD").fill("45");
	await back();
	await cover();
	// The saved model disappears on the host between editing and promotion.
	await page.evaluate(() => { window.launchLab.unavailableModel = "atlas"; });
	await page.getByRole("dialog", { name: "Edit work item" }).getByRole("button", { name: "Review", exact: true }).click();
	await page.getByRole("dialog", { name: "Approve this work?" }).getByRole("alert").filter({ hasText: /Model unavailable/ }).waitFor();
	assert.ok(await button("Mark pending").isDisabled());
	await back();
	assert.ok(await button("Save draft").isEnabled());
	await button(/^Fix Agent .*Model unavailable/).click();
	assert.ok(await field("Model").evaluate(el => el === document.activeElement && el.value === "atlas" &&
		el.selectedOptions[0].disabled));
	await capture("editor-model-fix");
	await page.evaluate(() => { delete window.launchLab.unavailableModel; });
	await field("Model").selectOption("stream");
	await back();
	assert.equal(await button(/^Fix Agent/).count(), 0);
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	const long = "Compare contour lines in both themes.\n".repeat(900);
	await brief.fill(long);
	await brief.press("Control+Home");
	for (let i = 0; i < 8; i++) await brief.press("ArrowRight");
	for (let i = 0; i < 12; i++) await brief.press("Shift+ArrowRight");
	await page.setViewportSize({ width: 390, height: 400 });
	await metrics(true);
	assert(await button("Save draft").evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
	await page.waitForFunction(() => window.savedRange?.[0] === 8 && window.savedRange[1] === 20);
	await unfold();
	await metrics(false);
	await page.reload();
	await brief.waitFor();
	assert.equal(await brief.inputValue(), long);
	assert.deepEqual(await brief.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd]), [true, 8, 20]);
	await button("Attach files").click();
	await button(/Preview Field report/).click();
	await page.getByRole("heading", { name: "Creek crossings" }).waitFor();
	await back();
	await brief.fill("Compare contour colours on the cover and inner screens.");
	await page.evaluate(() => {
		Object.assign(window.editorLab.proposal, { revision: 4, prompt: "Also check contrast at night." });
		window.change();
	});
	await button("Copy my edits").waitFor();
	assert(await button("Save draft").isDisabled());
	await page.getByText("This item changed").scrollIntoViewIfNeeded();
	await capture("editor-conflict");
	await button("Copy my edits").click();
	await button("Prepare draft").click();
	await button(/Remove Crossings.csv.*1 of/).click();
	// Fill the first page of Build. The copy keeps the original's title.
	await page.evaluate(() => {
		const { items } = window.editorLab;
		const template = items.find(i => i.id === "tiles");
		for (let i = 0; i < 27; i++) items.push({ ...template, id: "tile-" + i, position: i + 2 });
	});
	await button("Save draft").click();
	await page.locator('.work-item [data-anchor="title"]').getByText("Draft", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 1/).waitFor();
	const first = await page.evaluate(() => window.editorLab.writes);
	assert.equal(first.length, 1);
	assert.equal(first[0].body.draft, true);
	assert.deepEqual(first[0].body.dependencyIds, ["crossings"]);
	assert.equal(first[0].body.settings.maxCostUsd, 45);
	assert.equal(first[0].body.settings.workflowPublisher, undefined);
	assert.deepEqual(first[0].ids, ["one", "two"]);
	const copyId = "wq-" + first[0].body.clientRequestId;
	await back();
	const copy = page.locator('[data-anchor="' + copyId + '"]');
	await copy.waitFor();
	await settle();
	assert.equal(await page.evaluate(() => document.activeElement.dataset.anchor), copyId);
	assert.equal(await copy.locator('[aria-label="Position 31"]').count(), 1);
	assert.ok(await copy.evaluate(el => {
		const row = el.getBoundingClientRect(), pane = el.closest(".reading").getBoundingClientRect();
		return row.top >= pane.top - 1 && row.bottom <= pane.bottom + 1;
	}));
	await cover();
	await button("Research lane options").click();
	await button("New draft").click();
	await button("Settings").click();
	await section(/^Lane ·/);
	assert.equal(await field("Lane").inputValue(), "lane-1");
	await back();
	await field("Title").fill("Check trail access");
	await brief.fill("Check public access to the planned route.");
	await button("Settings").click();
	await section(/^Lane ·/);
	await field("Category").selectOption("chore");
	await section(/^Implementation/);
	await field("Task type").selectOption("planning");
	await field("Workflow").selectOption("field.open@1");
	await field("Expected output").selectOption("plan");
	await field("Task group").selectOption("map");
	await field("Task type").selectOption("implementation");
	await button("Cancel").click();
	assert.equal(await field("Workflow").inputValue(), "field.open@1");
	await back();
	await page.evaluate(() => { window.editorLab.fail = "upload"; });
	await button("Save draft").click();
	await page.getByText(/No receipt found/).waitFor();
	await capture("editor-lost-save");
	await brief.fill("Check public access and show any seasonal restrictions.");
	await button("Save draft").click();
	await page.waitForFunction(() => window.editorLab.writes.length === 3);
	await page.getByText(/No receipt found/).waitFor();
	await page.evaluate(() => { window.editorLab.fail = "reply"; });
	await button("Save draft").click();
	await button("Use recorded item").waitFor();
	const writes = await page.evaluate(() => window.editorLab.writes);
	assert.notEqual(writes[1].body.clientRequestId, writes[2].body.clientRequestId);
	assert.equal(writes[2].body.clientRequestId, writes[3].body.clientRequestId);
	assert.deepEqual(writes[1].body.taskGroup, { id: "map", revision: 1 });
	assert.equal(writes[1].body.settings.requestedOutput, "plan");
	await button("Use recorded item").click();
	await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
	await back();
	// Desktop deletes a recorded draft before the phone can recover its receipt.
	await button("Work item").click();
	await field("Title").fill("Lost reply");
	await brief.fill("Keep the selected files.");
	await button("Attach files").click();
	await button(/Preview Field report/).waitFor();
	await page.evaluate(() => { window.editorLab.fail = "delete"; });
	await button("Save draft").click();
	await page.getByText(/No receipt found/).waitFor();
	await page.evaluate(() => { window.editorLab.fail = ""; });
	await button("Save draft").click();
	await page.getByText(/previous draft was deleted/).waitFor();
	assert(await button("Save draft").isDisabled());
	assert.equal(await page.getByText(/No receipt found/).count(), 0);
	await capture("editor-retired");
	await button("Prepare separate draft").click();
	await back();
	assert(await button("Save draft").isDisabled());
	const retiredID = await page.evaluate(() => window.editorLab.writes.at(-1).body.clientRequestId);
	assert.equal(retiredID, await page.evaluate(() => window.editorLab.writes.at(-2).body.clientRequestId));
	await page.reload();
	await button("Prepare separate draft").click();
	await button("Prepare draft").click();
	assert.equal(await brief.inputValue(), "Keep the selected files.");
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await button("Save draft").click();
	await page.locator('.work-item [data-anchor="title"]').getByText("Draft", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 1/).waitFor();
	const retry = await page.evaluate(() => window.editorLab.writes);
	assert.equal(retry.length, 1);
	assert.notEqual(retry[0].body.clientRequestId, retiredID);
	assert.deepEqual(retry[0].ids, ["one", "two"]);
	assert.equal(retry[0].body.draft, true);
	await back();
	await page.locator('[data-anchor="tiles"]').click();
	await button("More").click();
	await button("Edit work item").click();
	await brief.fill("Save map tiles offline.");
	await button("Settings").click();
	await section(/^Codex/);
	await settings.getByRole("button", { name: /^Approval policy.*Lead/ }).tap();
	await page.getByRole("radio", { name: /^Accept edits/ }).tap();
	await back();
	await button("Review pending").click();
	const check = page.getByRole("checkbox", { name: /Use @field-review/ });
	const csv = page.getByRole("dialog", { name: "Keep work pending?" }).getByRole("button", { name: /Preview Crossings.csv/ });
	const inspect = async checked => {
		const writes = await page.evaluate(() => window.editorLab.writes.length);
		await csv.click();
		await page.getByText("North,Open,Use footbridge").waitFor();
		await back();
		assert.ok(await csv.evaluate(el => document.activeElement === el));
		assert.equal(await check.isChecked(), checked);
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), writes);
	};
	await inspect(false);
	await check.check();
	await inspect(true);
	await capture("editor-pending");
	await observeControl(button("Save pending"));
	const reviewed = await page.evaluate(() => {
		window.holdNext("listProjects");
		window.holdNext("getTaskLaunch");
		window.ordered("lab-0");
		return window.editorLab.writes.length;
	});
	await page.waitForFunction(() => window.held.has("listProjects") && window.held.has("getTaskLaunch"));
	assert(await check.isChecked());
	await page.evaluate(() => { window.launchLab.login = "second-review"; window.editorLab.fail = ""; });
	await coordinateTap(page, () => page.evaluate(() => window.held.get("getTaskLaunch")()));
	await page.evaluate(() => window.held.get("listProjects")());
	const next = page.getByRole("checkbox", { name: /Use @second-review/ });
	await next.waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), reviewed);
	assert(await button("Save pending").isDisabled());
	await next.check();
	await button("Save pending").click();
	await page.getByText(/Pending item saved/).waitFor();
	const saved = await page.evaluate(() => window.editorLab.writes.at(-1));
	assert.equal(saved.body.settings.workflowPublisher.login, "second-review");
	assert.equal(saved.body.settings.lead.agentConfig.permissions, "accept-edits");
	assert.deepEqual(saved.body.settings.reviewer, { harness: "codex" });
	assert.equal(saved.body.workflowReaderKey, "b".repeat(64));
	assert.equal(saved.body.draft, false);
	assert.equal(saved.body.revision, 3);
	await back();
	await page.locator('[data-anchor="licences"]').click();
	await button("More").click();
	await button("Edit work item").click();
	await brief.fill("Keep this on the phone if the host admits work.");
	const count = await page.evaluate(() => {
		const lab = window.editorLab;
		const item = lab.items.find(i => i.id === "licences");
		Object.assign(item, { state: "in_progress", phase: "running", revision: 4 });
		window.change();
		return lab.writes.length;
	});
	await button("Copy my edits").waitFor();
	assert.equal(await brief.inputValue(), "Keep this on the phone if the host admits work.");
	assert(await button("Review pending").isDisabled());
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), count);
	await back();
	await page.locator('.work-item [data-anchor="title"]').getByText("Working", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	await button("More").click();
	await button("Cancel work").click();
	await page.getByRole("dialog", { name: "Cancel running work?" }).getByRole("button", { name: "Cancel work" }).click();
	await page.getByText(/Stopping the team/).waitFor();
	const cancellation = await page.evaluate(() => window.editorLab.actions.at(-1));
	assert.equal(cancellation.op, "cancelWorkQueueItem");
	assert.equal(cancellation.itemId, "licences");
	assert.equal(cancellation.body.revision, 4);
	await button("More").click();
	await button("Continue phone edits").click();
	await button("Copy my edits").waitFor();
	assert.equal(await brief.inputValue(), "Keep this on the phone if the host admits work.");
	await button("Use latest").click();
	await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
	await page.getByText(/Stopping the team/).waitFor();
	await back();
	await button("Work item").click();
	await stressWriting({ page, field, brief, button, capture, metrics, back });
	await field("Title").fill("Unsent");
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.45, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	assert(await field("Title").evaluate(el => el.getBoundingClientRect().right <= innerWidth));
	await page.locator("dialog.editor").getByRole("button", { name: "More" }).click();
	await button("Discard").click();
	await back();
	assert.equal(await field("Title").inputValue(), "Unsent");
	await page.locator("dialog.editor").getByRole("button", { name: "More" }).click();
	await button("Discard").click();
	await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
	await page.evaluate(() => window.launchLab.agents.push({ ...window.launchLab.agents[0], id: "deepseek-harness" }));
	await button("Work item").click();
	assert.equal(await field("Title").inputValue(), "");
	// A local refusal after the recovery checkpoint must compare the exact
	// payload, including the panel key added by the workflow preview.
	await field("Title").fill("Prepare design");
	await brief.fill("Keep the draft on this phone.");
	await button("Settings").click();
	await section(/^Reviewers/);
	await section(/^Approval policy.*Primary reviewer/);
	await page.getByRole("radio", { name: /^Accept edits/ }).click();
	await field("Primary reviewer").selectOption("deepseek-harness");
	await button(/^Approval policy.*Primary reviewer.*Choose again/).waitFor();
	await section(/^Implementation/);
	await field("Workflow").selectOption("field.design@2");
	await section(/^Reviewers/);
	await page.getByText(/project worker permissions/).waitFor();
	assert.equal(await button(/^Approval policy.*Primary reviewer/).count(), 0);
	await back();
	assert.ok(await button("Save draft").isEnabled(), "A hidden native approval must not block a workflow panel");
	await button("Settings").click();
	await section(/^Implementation/);
	await field("Workflow").selectOption("ao.implementation@1");
	await section(/^Reviewers/);
	await button(/^Approval policy.*Primary reviewer.*Choose again/).waitFor();
	await field("Primary reviewer").selectOption("codex");
	await button(/^Approval policy.*Primary reviewer.*Accept edits/).waitFor();
	await field("Primary reviewer").selectOption("deepseek-harness");
	await section(/^Implementation/);
	await field("Workflow").selectOption("field.design@2");
	await back();
	const baseline = await page.evaluate(() => {
		window.holdNext("commitCheckpoint");
		return { writes: window.editorLab.writes.length, previews: window.launchLab.checks.length };
	});
	await button("Save draft").click();
	await page.waitForFunction(() => window.held.has("commitCheckpoint"));
	await page.evaluate(() => {
		window.launchLab.panelKey = "replacement-panel";
		window.ordered("lab-0");
		window.held.get("commitCheckpoint")();
	});
	await page.waitForFunction(n => window.launchLab.checks.length === n + 2, baseline.previews);
	await page.getByText(/workflow review panel changed/).waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), baseline.writes);
	assert.equal(await brief.inputValue(), "Keep the draft on this phone.");
	await page.evaluate(() => { window.editorLab.fail = "upload"; });
	await button("Save draft").click();
	await page.getByText(/No receipt found/).waitFor();
	await page.evaluate(() => { window.editorLab.fail = ""; });
	await button("Save draft").click();
	await button(/^Choose view · Work item .*Revision 1/).waitFor();
	const [lost, resent] = await page.evaluate(() => window.editorLab.writes.slice(-2));
	assert.equal(lost.body.settings.workflowPanelKey, "replacement-panel");
	const reviewer = { harness: "deepseek-harness", agentConfig: {} };
	assert.deepEqual(await page.evaluate(() => window.launchLab.checks.at(-1).queue.reviewers), [reviewer]);
	assert.deepEqual(lost.body.settings.reviewer, reviewer);
	assert.equal(resent.body.clientRequestId, lost.body.clientRequestId);
	assert.deepEqual(resent.body, lost.body);
	console.log("Changed draft panel, 0 stale creates, unchanged retry reused the checkpointed request ID");
	await back();
	await button("Work item").click();
	// A definitive reader conflict permits fresh review of the same brief and files.
	await field("Title").fill("Review evidence");
	await brief.fill("Compare the reports.");
	await button("Settings").click();
	await section(/^Implementation/);
	await field("Task type").selectOption("planning");
	await field("Workflow").selectOption("lab.research-brief@3");
	await back();
	await page.getByText(/Before approval.*Attach 2 more files/).waitFor();
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await metrics(false);
		await settle();
		assert.ok(await page.getByText(/Before approval.*Attach 2 more files/).evaluate(el => el.scrollWidth <= el.clientWidth));
		await capture("workflow-draft-" + width);
	}
	assert.ok(await button("Save draft").isEnabled());
	await brief.fill("   ");
	await page.getByText(/Before approval.*Enter a question.*Attach 2 more files/).waitFor();
	assert.ok(await button("Save draft").isEnabled());
	await brief.fill("Compare the reports.");
	await button("Attach files").click();
	await button(/Preview Field report/).waitFor();
	await button("Review").click();
	await page.evaluate(() => { window.editorLab.fail = "oldHost"; });
	await button("Mark pending").click();
	await page.getByText(/Update AO on the host to verify workflow readers/).waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.items.some(i => i.title === "Review evidence")), false);
	await button("Review").click();
	await page.evaluate(() => { window.editorLab.fail = "readers"; });
	await button("Mark pending").click();
	await page.getByText(/Workflow readers changed/).waitFor();
	assert.equal(await brief.inputValue(), "Compare the reports.");
	await page.evaluate(() => { window.editorLab.fail = ""; });
	await button("Review").click();
	await button("Mark pending").click();
	await button("More").click();
	await button("Return to draft").waitFor();
	const [rejected, approved] = await page.evaluate(() => window.editorLab.writes.slice(-2));
	assert.equal(rejected.body.workflowReaderKey, "b".repeat(64));
	assert.equal(approved.body.workflowReaderKey, "c".repeat(64));
	assert.notEqual(approved.body.clientRequestId, rejected.body.clientRequestId);
	assert.deepEqual(approved.ids, ["one", "two"]);
	console.log("Queue editor, conflict recovery, create receipt, launcher checks, folds and Back passed");
}

async function stressWriting({ page, field, brief, button, capture, metrics, back }) {
	const text = "Check each crossing against the field notes. Flag seasonal closures and give a safe route.\n".repeat(820).slice(0, 70 * 1024);
	const title = "Improve contour contrast and verify the crossings on the northern and western trail networks before the field survey";
	assert.equal(Buffer.byteLength(text), 70 * 1024);
	const writes = await page.evaluate(() => {
		window.editorLab.selection = Array.from({ length: 8 }, (_, i) => ({
			name: "Survey " + (i + 1) + ".md", mimeType: "text/markdown", id: "sample-" + i, bytes: 817,
		}));
		return window.editorLab.writes.length;
	});
	await page.setViewportSize({ width: 351, height: 758 });
	await field("Title").fill(title);
	await brief.fill(text);
	assert.ok((await field("Title").boundingBox()).height > 48);
	await button("Attach files").click();
	const last = button(/Preview Survey 8.*Ready/);
	await last.scrollIntoViewIfNeeded();
	assert.ok(await button("Attach files").isDisabled());
	assert.ok(await button("Settings").isVisible());
	await brief.press("Control+End");
	await brief.press("Shift+ArrowLeft");
	const intact = async () => {
		assert.equal(await brief.count(), 1);
		assert.deepEqual(await brief.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd,
			el.selectionDirection, el.scrollTop > 0]), [true, text.length - 1, text.length, "backward", true]);
	};
	await intact();
	await capture("editor-stress");
	await page.setViewportSize({ width: 920, height: 780 });
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.35, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await intact();
	assert.equal(await page.getByLabel("Execution settings").count(), 0);
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await button("Expand brief").click();
	await intact();
	assert.ok((await brief.boundingBox()).height > 650);
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false);
	await intact();
	await capture("editor-focus");
	await button("Done").click();
	await intact();
	assert.equal(await field("Title").inputValue(), title.slice(0, 120));
	await page.setViewportSize({ width: 692, height: 457 });
	await metrics(true);
	await intact();
	assert.equal(await page.getByLabel("Execution settings").count(), 0);
	await brief.press("ArrowRight");
	await brief.press("x");
	assert.ok((await brief.inputValue()) === text + "x");
	const height = (await brief.boundingBox()).height;
	console.log("692 457 keyboard Brief", Math.round(height));
	assert.ok(height > 145);
	await capture("editor-keyboard");
	await button("Expand brief").click();
	await back();
	assert.ok(await brief.evaluate(el => el === document.activeElement));
	await brief.press("Control+Enter");
	assert.ok(await button("Review").isEnabled());
	assert.equal(await page.getByRole("dialog", { name: "Approve this work?" }).count(), 0);
	for (const hinge of [{ vertical: true, start: 340, end: 352 }, { vertical: false, start: 350, end: 366 }]) {
		await page.setViewportSize({ width: 692, height: 716 });
		await metrics(false, hinge);
		for (const control of [brief, button("Save draft"), button("Expand brief")]) {
			const r = await control.boundingBox();
			assert.ok(hinge.vertical ? r.x + r.width <= hinge.start || r.x >= hinge.end :
				r.y + r.height <= hinge.start || r.y >= hinge.end);
		}
	}
	await page.setViewportSize({ width: 320, height: 275 });
	await metrics(true);
	await brief.press("Control+End");
	await brief.press("y");
	assert.ok(await brief.evaluate(el => {
		const { x, y, width, height } = el.getBoundingClientRect();
		return document.elementFromPoint(x + width / 2, y + height - 8) === el;
	}));
	assert.ok(await button("Save draft").evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
	await page.setViewportSize({ width: 351, height: 758 });
	await metrics(false);
	await button("Review").click();
	const review = page.getByRole("dialog", { name: "Approve this work?" });
	assert.equal(await review.getByLabel("Brief to send").textContent(), text + "xy");
	assert.equal(await review.getByRole("button", { name: /Preview Survey/ }).count(), 8);
	assert.equal(await review.getByRole("button", { name: /Remove Survey/ }).count(), 0);
	await capture("editor-review");
	await back();
	assert.equal(await page.evaluate(() => {
		delete window.editorLab.selection;
		return window.editorLab.writes.length;
	}), writes);
}

async function checkRolePolicies({ page, button, before, back, capture, cover, unfold, metrics }) {
	const settings = page.getByRole("dialog", { name: "Settings", exact: true });
	const section = name => settings.getByRole("button", { name });
	const radio = name => page.getByRole("radio", { name });
	const policy = page.getByRole("dialog", { name: "Approval policy" });
	const writes = () => page.evaluate(() => window.editorLab.writes);
	const pick = async (role, mode) => {
		await section(role).click();
		await radio(mode).tap();
		await policy.waitFor({ state: "detached" });
	};
	const shot = name => capture("ux45-" + name + (before ? "-before" : "-after"));
	await page.evaluate(() => Object.assign(window.editorLab.defaults, {
		taskAgents: [{ name: "Accessibility and cartographic contrast specialist", harness: "claude-code",
			agentConfig: { permissions: "accept-edits", model: "atlas", effort: "high" }, useMemories: false }],
		reviewer: { harness: "codex", agentConfig: { permissions: "accept-edits", useMemories: false } },
		additionalReviewers: [{ harness: "codex", agentConfig: { permissions: "auto", useMemories: true } }],
	}));
	await cover();
	await button(/River Atlas/).click();
	await drawer(button);
	await button("Queue").click();
	await button("Work item").click();
	await page.getByLabel("Title", { exact: true }).fill("Check the trail colours");
	await page.getByLabel("Brief", { exact: true }).fill("Verify contour contrast with the survey team.");
	await button("Attach files").click();
	await button("Settings").click();
	await section(/^Codex/).click();
	await metrics(false);
	await shot("agent");
	if (!before) {
		const trigger = section(/^Approval policy.*Lead/);
		await trigger.click();
		assert.ok(await radio(/^Auto /).isChecked());
		assert.equal(await radio(/Full access/).count(), 0);
		assert.equal(await policy.getByRole("radio").count(), 3);
		assert.ok(await policy.locator("label").evaluateAll(rows => rows.every(r => r.offsetHeight >= 48)));
		await shot("cover");
		await back();
		assert.ok(await trigger.evaluate(el => document.activeElement === el));
		await pick(/^Approval policy.*Lead/, /^Accept edits/);
		await section(/^Approval policy.*Accessibility/).click();
		await radio(/^Use Claude/).waitFor();
		await page.evaluate(() => window.ordered("lab-0"));
		await unfold();
		await metrics(false);
		assert.ok(await radio(/^Accept edits/).isChecked());
		await shot("fold");
		await page.setViewportSize({ width: 692, height: 457 });
		await metrics(true);
		await policy.getByText(/Save to apply/).scrollIntoViewIfNeeded();
		await shot("keyboard");
		await radio(/^Use Claude/).tap();
	}
	await unfold();
	await metrics(false);
	await section(/^Reviewers/).click();
	await metrics(false);
	await shot("reviewers");
	if (!before) {
		await pick(/^Approval policy.*Primary/, /^Auto /);
		await pick(/^Approval policy.*Supporting/, /^Bypass permissions/);
	}
	await back();
	assert.equal((await writes()).length, 0);
	await button("Save draft").click();
	await button(/^Choose view · Work item .*Revision 1/).waitFor();
	const [create] = await writes();
	assert.equal(create.body.draft, true);
	assert.deepEqual(create.ids, ["one", "two"]);
	const expected = create.body.settings;
	if (!before) {
		assert.deepEqual([expected.lead, expected.taskAgents[0], expected.reviewer, expected.additionalReviewers[0]]
			.map(row => row.agentConfig.permissions), ["accept-edits", "default", "auto", "bypass-permissions"]);
	}
	const details = page.locator(before ? '.work-item details[data-anchor="settings"]' : ".work-item > .execution-details");
	await details.locator(before ? "summary" : '[data-anchor="settings"]').click();
	await details.evaluate(el => el.scrollIntoView({ block: "start" }));
	await metrics(false);
	await shot("details");
	if (!before) assert.match(await details.innerText(), /Supporting reviewer 1[\s\S]*Bypass permissions/);
	await button("More").click();
	await button("Edit work item").click();
	if (!before) {
		await button("Settings").click();
		await section(/^Reviewers/).click();
		await pick(/^Approval policy.*Supporting/, /^Accept edits/);
		expected.additionalReviewers[0].agentConfig.permissions = "accept-edits";
		await back();
		await button("Save draft").click();
		await button(/^Choose view · Work item .*Revision 2/).waitFor();
		const edit = (await writes())[1];
		assert.equal(edit.body.draft, true);
		assert.equal(edit.body.revision, 1);
		assert.deepEqual(edit.body.settings, expected);
		assert.equal(edit.retained.length, 2);
		await button("More").click();
		await button("Edit work item").click();
		await button("Settings").click();
		await section(/^Reviewers/).click();
		await section("Add supporting reviewer").click();
		await settings.getByLabel("Supporting reviewer 2", { exact: true }).selectOption("codex");
		await back();
		expected.additionalReviewers.push({ harness: "codex" });
	}
	await page.getByRole("dialog", { name: "Edit work item" }).getByRole("button", { name: "Review", exact: true }).click();
	const review = page.getByRole("dialog", { name: "Approve this work?" });
	await review.locator(".launch-summary dl").first().evaluate(el => el.scrollIntoView({ block: "start" }));
	await metrics(false);
	await shot("review");
	if (before) {
		await back();
		await back();
		await page.getByRole("dialog", { name: "Edit work item" }).waitFor({ state: "detached" });
		return;
	}
	assert.match(await review.innerText(), /Approval policy[\s\S]*Accept edits[\s\S]*Use Claude permissions[\s\S]*Primary reviewer\s*Codex · Provider default · Default effort\s*Auto[\s\S]*Supporting reviewer 1\s*Codex · Provider default · Default effort\s*Accept edits/);
	const defaultReviewer = /Supporting reviewer 2\s*Codex · Provider default · Default effort\s*Read-only \(default\)/;
	assert.match(await review.locator(".execution-facts").innerText(), defaultReviewer);
	await review.getByRole("button", { name: "Execution details" }).click();
	assert.match(await review.locator(".execution-details").innerText(), defaultReviewer);
	assert.equal((await writes()).length, 2);
	await button("Mark pending").click();
	await button(/^Choose view · Work item .*Revision 3/).waitFor();
	const sent = await writes();
	assert.equal(sent.length, 3);
	assert.equal(sent[2].body.draft, false);
	assert.equal(sent[2].body.revision, 2);
	assert.deepEqual(sent[2].body.settings, expected);
	assert.deepEqual(sent[2].retained, sent[1].retained);
	await button("More").click();
	await button("Edit work item").click();
	await button("Settings").click();
	await section(/^Implementation/).click();
	await settings.getByLabel("Task type").selectOption("planning");
	await button("Change type").click();
	await settings.getByLabel("Workflow", { exact: true }).selectOption("field.open@1");
	await section(/^Reviewers/).click();
	await section(/Saved reviewers/).click();
	await section(/^Approval policy.*Supporting reviewer 1/).click();
	await radio(/^Read-only/).waitFor();
	await shot("readonly");
	await radio(/^Read-only/).tap();
	await policy.waitFor({ state: "detached" });
	await back();
	await button("Review pending").click();
	const planning = page.getByRole("dialog", { name: "Keep work pending?" });
	await planning.getByText(/Planning results require acceptance/).evaluate(el => el.scrollIntoView({ block: "center" }));
	await shot("planning");
	assert.match(await planning.innerText(), /Save pending authorizes your update to revision 3.*Planning results require acceptance/);
	assert.doesNotMatch(await planning.innerText(), /push changes|host can merge/);
	await planning.getByRole("button", { name: "Execution details" }).click();
	assert.match(await planning.innerText(), /PR automation stays off[\s\S]*Primary reviewer\s*Codex · Provider default · Default effort\s*Inactive · Auto[\s\S]*Supporting reviewer 1\s*Codex · Provider default · Default effort\s*Inactive · Read-only \(default\)/);
	assert.equal((await writes()).length, 3);
	await button("Save pending").click();
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	const saved = (await writes())[3].body;
	assert.equal(saved.draft, false);
	expected.additionalReviewers[0].agentConfig.permissions = "default";
	assert.deepEqual(saved.settings, { ...expected, taskType: "planning", workflowRef: "field.open@1", autoReview: false, autoMerge: false });
	console.log("Queue role policies, fold and keyboard, draft create, isolated edit, explicit promotion and Planning confirmation passed");
}
