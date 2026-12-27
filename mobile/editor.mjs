import assert from "node:assert/strict";

export async function checkEditor({ page, button, before, back, capture, cover, unfold, metrics }) {
	await button(/River Atlas/).click();
	if (!before) await button("Menu").click();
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
	if (!before) {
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
		await button(/Open lead task/).waitFor();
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
	await capture(before ? "editor-before-recovery" : "editor-recovery");
	await back();
	if (!before) {
		await page.evaluate(() => { window.editorLab.defaults.mode = "tui"; });
		if (!before) await button("More").click();
		await button("Refresh queue").click();
		await button("Continue phone draft · Orchestrator").click();
		await button("Refresh settings").waitFor();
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
	if (before) {
		await brief.scrollIntoViewIfNeeded();
		await capture("editor-before-cover");
		await unfold();
		await brief.scrollIntoViewIfNeeded();
		await capture("editor-before-expanded");
		return;
	}
	await button("Edit work item").click();
	await brief.waitFor();
	await field("Task type").selectOption("implementation");
	await capture("editor-cover");
	await unfold();
	await capture("editor-expanded");
	await button("Choose").click();
	await field("Search prerequisites").fill("Research");
	assert(await page.getByRole("checkbox", { name: /Would create a cycle/ }).isDisabled());
	await field("Search prerequisites").fill("crossings");
	await page.getByRole("checkbox", { name: /Survey creek/ }).check();
	await back();
	await button(/Remove prerequisite Publish route/).click();
	await button(/Agent, budget/).click();
	await field("Lead agent").evaluate(el => el.scrollIntoView({ block: "center" }));
	await capture("editor-options");
	await field("Max cost · USD").fill("45");
	await cover();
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
	await page.getByText(/Draft · Revision 1/).first().waitFor();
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
	assert.equal(await copy.locator(".queue-index").innerText(), "31");
	assert.ok(await copy.evaluate(el => {
		const row = el.getBoundingClientRect(), pane = el.closest(".reading").getBoundingClientRect();
		return row.top >= pane.top - 1 && row.bottom <= pane.bottom + 1;
	}));
	await cover();
	await button("Research lane options").click();
	await button("New draft").click();
	assert.equal(await field("Lane").inputValue(), "lane-1");
	await field("Title").fill("Check trail access");
	await brief.fill("Check public access to the planned route.");
	await field("Category").selectOption("chore");
	await field("Task type").selectOption("planning");
	await field("Workflow").selectOption("field.open@1");
	await field("Expected output").selectOption("plan");
	await field("Task group").selectOption("map");
	await page.evaluate(() => { window.editorLab.fail = "upload"; });
	await button("Save draft").click();
	await page.getByText(/No receipt found/).waitFor();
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
	await page.getByText(/Draft · Revision 1/).first().waitFor();
	const retry = await page.evaluate(() => window.editorLab.writes);
	assert.equal(retry.length, 1);
	assert.notEqual(retry[0].body.clientRequestId, retiredID);
	assert.deepEqual(retry[0].ids, ["one", "two"]);
	assert.equal(retry[0].body.draft, true);
	await back();
	await page.locator('[data-anchor="tiles"]').click();
	await button("Edit work item").click();
	await brief.fill("Save map tiles offline.");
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
	await page.evaluate(() => window.unrelated());
	await page.waitForFunction(() => document.querySelector("dialog dialog .actions button:disabled"));
	assert(await check.isChecked());
	await page.waitForFunction(() => document.querySelector("dialog dialog .actions button:enabled"));
	assert(await check.isChecked());
	await page.evaluate(() => { window.launchLab.login = "second-review"; window.editorLab.fail = ""; });
	await button("Save pending").click();
	const next = page.getByRole("checkbox", { name: /Use @second-review/ });
	await next.waitFor();
	assert(await button("Save pending").isDisabled());
	await next.check();
	await button("Save pending").click();
	await page.getByText(/Pending item saved/).waitFor();
	const saved = await page.evaluate(() => window.editorLab.writes.at(-1));
	assert.equal(saved.body.settings.workflowPublisher.login, "second-review");
	assert.equal(saved.body.workflowReaderKey, "b".repeat(64));
	assert.equal(saved.body.draft, false);
	assert.equal(saved.body.revision, 3);
	await back();
	await page.locator('[data-anchor="licences"]').click();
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
	await page.getByText("Working · Revision 4").waitFor();
	await button("Cancel work").click();
	await page.getByRole("dialog", { name: "Cancel running work?" }).getByRole("button", { name: "Cancel work" }).click();
	await page.getByText(/Stopping the team/).waitFor();
	const cancellation = await page.evaluate(() => window.editorLab.actions.at(-1));
	assert.equal(cancellation.op, "cancelWorkQueueItem");
	assert.equal(cancellation.itemId, "licences");
	assert.equal(cancellation.body.revision, 4);
	await button("Continue phone edits").click();
	await button("Copy my edits").waitFor();
	assert.equal(await brief.inputValue(), "Keep this on the phone if the host admits work.");
	await button("Use latest").click();
	await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
	await page.getByText(/Stopping the team/).waitFor();
	await back();
	await button("Work item").click();
	await field("Title").fill("Unsent");
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.45, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	assert(await field("Title").evaluate(el => el.getBoundingClientRect().right <= innerWidth));
	await button("Discard").click();
	await back();
	assert.equal(await field("Title").inputValue(), "Unsent");
	await button("Discard").click();
	await page.getByRole("dialog", { name: "Discard phone copy?" }).getByText("Discard", { exact: true }).click();
	await button("More").click();
	await button("Work item").click();
	assert.equal(await field("Title").inputValue(), "");
	// A definitive reader conflict permits fresh review of the same brief and files.
	await field("Title").fill("Review evidence");
	await brief.fill("Compare the reports.");
	await field("Task type").selectOption("planning");
	await field("Workflow").selectOption("field.documents@2");
	await button("Attach files").click();
	await button(/Preview Field report/).waitFor();
	await button("Review & approve").click();
	await page.evaluate(() => { window.editorLab.fail = "oldHost"; });
	await button("Mark pending").click();
	await page.getByText(/Update AO on the host to verify workflow readers/).waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.items.some(i => i.title === "Review evidence")), false);
	await button("Review & approve").click();
	await page.evaluate(() => { window.editorLab.fail = "readers"; });
	await button("Mark pending").click();
	await page.getByText(/Workflow readers changed/).waitFor();
	assert.equal(await brief.inputValue(), "Compare the reports.");
	await page.evaluate(() => { window.editorLab.fail = ""; });
	await button("Review & approve").click();
	await button("Mark pending").click();
	await button("Return to draft").waitFor();
	const [rejected, approved] = await page.evaluate(() => window.editorLab.writes.slice(-2));
	assert.equal(rejected.body.workflowReaderKey, "b".repeat(64));
	assert.equal(approved.body.workflowReaderKey, "c".repeat(64));
	assert.notEqual(approved.body.clientRequestId, rejected.body.clientRequestId);
	assert.deepEqual(approved.ids, ["one", "two"]);
	console.log("Queue editor, conflict recovery, create receipt, launcher checks, folds and Back passed");
}
