import assert from "node:assert/strict";

// Production UI and isolated, in-memory document and paired-data ports.
export async function checkManagement({ page, button, before, capture, back, cover, unfold, metrics }) {
	const field = name => page.getByLabel(name, { exact: true });
	const dialog = name => page.getByRole("dialog", { name, exact: true });
	const row = id => page.locator('[data-anchor="' + id + '"]');
	const tap = name => button(name).tap();
	const confirm = (name, action) => dialog(name).getByRole("button", { name: action, exact: true }).tap();
	const detail = page.getByLabel("Work item", { exact: true });
	const status = pattern => detail.getByText(pattern).first().waitFor();
	const settle = () => page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	const checkReturnedRow = async (moved, scenario) => {
		assert.ok(await moved.evaluate(el => {
			const row = el.getBoundingClientRect(), pane = el.closest(".reading").getBoundingClientRect();
			return el === document.activeElement && row.top >= pane.top - 1 && row.bottom <= pane.bottom + 1;
		}), scenario);
	};
	const openQueue = async () => {
		await tap(/River Atlas/);
		if (!before) await button("Menu").click();
		await tap("Queue");
	};
	const enter = async (anchor, focus = false) => {
		await openQueue();
		if (focus) await tap("Focus Build");
		if (anchor) {
			await row(anchor).evaluate(el => el.scrollIntoView({ block: "start" }));
			await page.waitForFunction(id => JSON.parse(sessionStorage.getItem("view"))?.entries.some(([, v]) => v?.item === id && v.top > 0), anchor);
		}
		await row("contrast").tap();
		await status(/Draft · Revision/);
	};
	await enter();
	for (const [size, resize] of [["compact", cover], ["expanded", unfold]]) {
		await resize();
		await capture((before ? "before-" : "") + "proposal-" + size);
	}
	await cover();
	if (before) {
		await back();
		await row("crossings").tap();
		await button(/Open lead task/).waitFor();
		await capture("before-running");
		return;
	}
	await tap("Review & approve");
	await dialog("Approve this work?").waitFor();
	await capture("approval-compact");
	await unfold();
	await capture("approval-expanded");
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await page.evaluate(() => {
		window.editorLab.proposal.revision++;
		window.editorLab.proposal.prompt = "Updated on Desktop";
	});
	await tap("Mark pending");
	await button("Copy my edits").waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
	await back();
	await cover();
	await back();
	await row("crossings").tap();
	await button(/Open lead task/).waitFor();
	await capture("running");
	await tap("Cancel work");
	await capture("cancel-team");
	await page.keyboard.press("Tab");
	assert(await button("Close Cancel running work?").evaluate(el => el === document.activeElement));
	await page.keyboard.press("Tab");
	assert(await button("Go back").evaluate(el => el === document.activeElement));
	await confirm("Cancel running work?", "Cancel work");
	await status(/Stopping the team/);
	assert.equal(await button("Delete work item").count(), 0);
	await page.evaluate(() => {
		Object.assign(window.editorLab.items[0], { state: "completed", phase: "completed", outcome: "cancelled", revision: 5 });
		window.change();
	});
	await status(/Cancelled · Revision 5/);
	await back();
	await row("licences").tap();
	await status(/Prerequisite cancelled/);
	await back();
	if (!before) await button(/^Choose view/).click();
	await tap("History");
	await row("crossings").waitFor();
	if (!before) await button(/^Choose view/).click();
	await tap("All work");
	// Repeat the same CRUD journey at each width, starting with a fresh project.
	// The previous page can checkpoint on unload. Reset in the new document
	// before the app restores its workspace, after that last write.
	await page.addInitScript(() => sessionStorage.clear());
	// A phone copy can be outside the search results or focused lane on entry.
	await page.reload();
	await page.evaluate(() => {
		const { items } = window.editorLab;
		const template = items.find(i => i.id === "tiles");
		for (let i = 0; i < 35; i++) items.push({ ...template, id: "note-" + i, title: "Survey " + i, laneId: "lane-1", position: i + 4 });
	});
	await enter();
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	await tap("Continue phone edits");
	await brief.fill("Saved phone edits");
	await back();
	await status(/Draft · Revision/);
	await back();
	const copy = button(/Open phone copy.*contrast/);
	const returnFromCopy = async () => {
		await copy.tap();
		assert.equal(await brief.inputValue(), "Saved phone edits");
		await back();
		await status(/Draft · Revision/);
		await back();
		await settle();
	};
	await tap("Search");
	await field("Search lanes").fill("Survey");
	await tap("Close search");
	await tap(/Show more/);
	await row("note-34").waitFor();
	await returnFromCopy();
	assert.ok(await button("Clear search · Survey").isVisible());
	assert.ok(await row("note-34").isVisible());
	assert.ok(await copy.evaluate(el => el === document.activeElement));
	await tap("Clear search · Survey");
	await tap("Focus Research");
	await returnFromCopy();
	assert.ok(await button(/^Choose view · Research/).isVisible());
	assert.ok(await copy.evaluate(el => el === document.activeElement));
	const fillResearch = () => page.evaluate(() => {
		const { items } = window.editorLab;
		const template = items.find(i => i.id === "labels");
		for (let i = 0; i < 28; i++) items.push({ ...template, id: "label-" + i, position: 2 + i });
	});
	// A newly saved draft has no source row. Follow it to page two, even
	// when the user moves it before returning to All work.
	for (const move of [false, true]) {
		await page.reload();
		await fillResearch();
		await openQueue();
		await tap("Work item");
		await field("Lane").selectOption(move ? "lane-0" : "lane-1");
		await field("Title").fill("Review survey notes");
		await brief.fill("Check the new survey notes.");
		await tap("Save draft");
		await status(/Draft · Revision 1/);
		const id = await page.evaluate(() => window.editorLab.items.find(i => i.title === "Review survey notes").id);
		if (move) {
			await tap("Move");
			await field("Destination lane").selectOption("lane-1");
			await tap("Move item");
			await status(/Research · /);
		}
		await back();
		await row(id).waitFor();
		await settle();
		assert.equal(await row(id).locator(".queue-index").innerText(), "31");
		await checkReturnedRow(row(id), move ? "new draft moved before Back" : "new draft");
	}
	// Move into the old anchor's position without changing the scroll offset.
	await page.reload();
	await page.evaluate(() => {
		const lab = window.editorLab;
		lab.delayMove = true;
		lab.proposal.position = 2;
		const template = lab.items.find(i => i.id === "tiles");
		for (let i = 0; i < 12; i++) lab.items.push({ ...template, id: "tile-" + i, position: i + 3 });
	});
	await enter("tiles");
	await tap("Move up");
	await tap("Move item");
	await page.waitForFunction(() => !!window.editorLab.release);
	await back();
	await row("tiles").waitFor();
	await settle();
	assert.equal(await row("contrast").locator(".queue-index").innerText(), "3");
	await page.evaluate(() => window.editorLab.release());
	await page.locator('[data-anchor="contrast"][data-revision="4"]').waitFor();
	await settle();
	assert.equal(await row("contrast").locator(".queue-index").innerText(), "2");
	await checkReturnedRow(row("contrast"), "same lane");
	assert.equal(await page.evaluate(() => window.editorLab.actions.length), 1);
	await capture("moved-up-after-refresh");
	// Exercise Back both before the new lane arrives and after the new
	// position is known but outside the first page.
	for (const scenario of ["delayed", "moved on", "page two", "focused delayed page two"]) {
		const focused = scenario === "focused delayed page two";
		if (focused) await page.setViewportSize({ width: 692, height: 716 });
		await page.reload();
		if (scenario.endsWith("page two")) await fillResearch();
		await page.evaluate(scenario => { window.editorLab.delayMove = scenario !== "page two"; }, scenario);
		await enter(scenario === "page two" ? "crossings" : undefined, focused);
		await tap("Move");
		await field("Destination lane").selectOption("lane-1");
		await tap("Move item");
		if (scenario === "page two") await status(/Research · contrast/);
		else await page.waitForFunction(() => !!window.editorLab.release);
		await back();
		if (scenario === "moved on") await tap("Search");
		if (scenario !== "page two") await page.evaluate(() => window.editorLab.release());
		const moved = page.locator(".queue-lane").filter({ hasText: "Research" }).locator('[data-anchor="contrast"]');
		await moved.waitFor();
		// Let the reading pane's mutation and resize observers restore any saved anchor.
		await settle();
		if (scenario === "moved on") {
			assert.ok(await field("Search lanes").evaluate(el => el === document.activeElement));
		} else {
			if (scenario.endsWith("page two")) assert.equal(await moved.locator(".queue-index").innerText(), "31");
			if (focused) {
				assert.equal(await page.locator(".queue-lane").count(), 1);
				await button(/^Choose view · Research/).waitFor();
			}
			await checkReturnedRow(moved, scenario);
			await capture(focused ? "focused-moved-page-two" : scenario === "page two" ? "moved-page-two" : "moved-after-refresh");
		}
		assert.equal(await page.evaluate(() => window.editorLab.actions.length), 1);
	}
	for (const [layout, resize] of [["compact", cover], ["expanded", unfold]]) {
		await resize();
		await page.reload();
		await enter();
		await tap("Review & approve");
		await dialog("Approve this work?").waitFor();
		await button("Mark pending").evaluate(el => { el.click(); el.click(); });
		await status(/Pending item saved/);
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), 1);
		await tap("Move");
		await field("Destination lane").selectOption("lane-1");
		await field("Place before").selectOption("labels");
		await dialog("Move work item").getByText(/lane paused/).waitFor();
		await capture("move-" + layout);
		await page.keyboard.press("Escape");
		assert(await button("Move").evaluate(el => el === document.activeElement));
		await page.keyboard.press("Enter");
		await field("Destination lane").selectOption("lane-1");
		await field("Place before").selectOption("labels");
		await tap("Move item");
		await status(/Research · contrast/);
		await back();
		await capture("moved-" + layout);
		assert.ok(await row("contrast").evaluate(el => el === document.activeElement));
		await row("contrast").press("Enter");
		await tap("Move down");
		await tap("Move item");
		await status(/Revision 6/);
		assert.equal(await page.evaluate(() => window.editorLab.actions.at(-1).body.afterId), "labels");
		await tap("Move up");
		await tap("Move item");
		await status(/Revision 7/);
		await back();
		await tap("More");
		await tap("Manage lanes");
		await tap("New lane");
		await field("Lane name").fill("Checks");
		await tap("Create lane");
		await dialog("Manage lanes").getByText("Checks", { exact: true }).tap();
		await tap("Pause lane");
		await tap("New draft in Checks");
		await field("Title").fill("Check route");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Check the river crossing.");
		await tap("Attach files");
		await button(/Preview Field report/).waitFor();
		await tap("Save draft");
		await status(/Draft · Revision 1/);
		await tap("Edit work item");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Verify seasonal river closures.");
		await tap("Save draft");
		await status(/Draft · Revision 2/);
		const id = await page.evaluate(() => window.editorLab.items.find(i => i.title === "Check route").id);
		await back();
		await settle();
		await checkReturnedRow(row(id), "new draft after editing");
		await tap("Work item");
		await field("Title").fill("Publish route");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Share the verified route.");
		await tap("Choose");
		await page.getByRole("checkbox", { name: /Check route · Checks/ }).check();
		await tap(/Done · 1 selected/);
		await tap("Review & approve");
		await dialog("Approve this work?").getByText(/Requires Check route/).waitFor();
		if (layout === "expanded") await capture("create-pending");
		await page.evaluate(() => { window.editorLab.fail = "reply"; });
		await tap("Mark pending");
		await button("Use recorded item").waitFor();
		await page.evaluate(() => { window.editorLab.fail = ""; });
		await tap("Use recorded item");
		await confirm("Discard phone copy?", "Discard");
		await status(/Waiting for dependencies/);
		assert.equal(await page.evaluate(() => window.editorLab.items.filter(i => i.title === "Publish route").length), 1);
		await back();
		await row(id).tap();
		await tap("Review & approve");
		const approval = dialog("Approve this work?");
		await approval.getByText(/lane paused/).waitFor();
		await approval.getByText("Verify seasonal river closures.").waitFor();
		await approval.getByText(/Field report.md/).waitFor();
		await tap("Mark pending");
		await status(/Pending item saved/);
		await tap("Return to draft");
		if (layout === "expanded") await capture("return-draft");
		await confirm("Return to draft?", "Return to draft");
		await status(/Draft · Revision 4/);
		assert(await button("Delete work item").isDisabled());
		await detail.getByRole("button", { name: /Publish route/ }).tap();
		await tap("Edit work item");
		await tap(/Remove prerequisite Check route/);
		await tap("Review pending");
		await tap("Save pending");
		await status(/Pending item saved/);
		await back();
		await status(/Draft · Revision 4/);
		await tap("Delete work item");
		await dialog("Delete work item?").getByText("Check route").waitFor();
		if (layout === "compact") await capture("delete-item");
		await back();
		await page.evaluate(() => {
			window.aoWindow = { scale: 1.4, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		assert(await button("Move down").evaluate(el => el.getBoundingClientRect().right <= innerWidth && el.offsetHeight >= 48));
		await metrics(false);
		await tap("Delete work item");
		await confirm("Delete work item?", "Delete item");
		await status(/deleted on the host/);
		await back();
		await tap("More");
		await tap("Manage lanes");
		await dialog("Manage lanes").getByText("Checks", { exact: true }).tap();
		await tap("Delete lane");
		await confirm("Delete Checks?", "Delete lane");
		await dialog("Manage lanes").getByText("Checks", { exact: true }).waitFor({ state: "detached" });
		await back();
		assert.equal(await page.evaluate(() => window.editorLab.items.some(i => i.title === "Check route")), false);
	}
	console.log("Compact and expanded queue management, approval conflict, recovery, keyboard, Back and cancellation passed");
}
