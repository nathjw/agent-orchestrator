import { actionLayout } from "./action-layout.mjs";
import { drawer } from "./screen-space.mjs";
import { watchTombstones } from "./queue-controls.mjs";
import { pull } from "./pull.mjs";
import assert from "node:assert/strict";
import { coordinateTap, observeControl } from "./refresh.mjs";

// Production UI and isolated, in-memory document and paired-data ports.
export async function checkManagement({ page, button, before, capture, back, cover, unfold, metrics }) {
	const field = name => page.getByLabel(name, { exact: true });
	const dialog = name => page.getByRole("dialog", { name, exact: true });
	const row = id => page.locator('[data-anchor="' + id + '"]');
	const tap = name => button(name).tap();
	const confirm = (name, action) => dialog(name).getByRole("button", { name: action, exact: true }).tap();
	const detail = page.getByLabel("Work item", { exact: true });
	const more = async name => { await tap("More"); await tap(name); };
	const revision = async (phase, number = "") => {
		await detail.locator('[data-anchor="title"]').getByText(phase, { exact: true }).waitFor();
		await button(new RegExp("^Choose view · Work item .*Revision " + number)).waitFor();
	};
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
		await drawer(button);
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
		await revision("Draft");
	};
	await openQueue();
	await button(/^Choose view/).tap();
	await tap("Focus Design");
	const create = button("New draft");
	await actionLayout({ page, capture, before }, "empty-lane", create, 1);
	if (!before) {
		const heading = await button("Show all work").boundingBox();
		const box = await create.boundingBox();
		assert.ok(Math.abs(box.x - heading.x) < 1 && box.y >= heading.y + heading.height && box.width < heading.width);
		await button("Design lane options").focus();
		await page.keyboard.press("Tab");
		assert.ok(await create.evaluate(el => el === document.activeElement));
		await create.press("Enter");
		await field("Title").waitFor();
		await page.locator("dialog.editor").getByText(/^Design ·/).first().waitFor();
		await back();
		await create.waitFor();
		assert.ok(await create.evaluate(el => el === document.activeElement));
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), 0);
		await create.tap();
		await field("Title").fill("Check map");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Check the route.");
		await tap("Save draft");
		await revision("Draft", 1);
		assert.deepEqual(await page.evaluate(() => window.editorLab.writes.map(w => w.body.laneId)), ["lane-2"]);
		await back();
		await button("Show all work").tap();
		await button("Focus Research").waitFor();
		await page.addInitScript(() => sessionStorage.clear());
		await page.reload();
		await openQueue();
	} else await button("Show all work").tap();
	await checkBrief({ page, button, row, detail, capture, before, back, settle });
	if (before) {
		await back();
		await cover();
		await row("crossings").tap();
		await button(/Open lead task/).waitFor();
		await capture("before-running");
		return;
	}
	await page.addInitScript(() => sessionStorage.clear());
	await checkDeletion({ page, button, openQueue, tap, back, more, row, settle, confirm, capture });
	await checkLiveApproval({ page, button, enter, tap, back, dialog, settle, capture });
	await page.reload();
	await enter();
	for (const [size, resize] of [["compact", cover], ["expanded", unfold]]) {
		await resize();
		await capture("proposal-" + size);
	}
	await cover();
	await more("Review");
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
	await button("More").tap();
	await button("Lead").waitFor();
	await back();
	await detail.getByText("Input needed", { exact: true }).filter({ visible: true }).waitFor();
	await capture("running");
	await more("Cancel work");
	await capture("cancel-team");
	await page.keyboard.press("Tab");
	assert(await button("Close Cancel running work?").evaluate(el => el === document.activeElement));
	await page.keyboard.press("Tab");
	assert(await button("Go back").evaluate(el => el === document.activeElement));
	await confirm("Cancel running work?", "Cancel work");
	await status(/Stopping the team/);
	await tap("More");
	assert.equal(await button("Delete work item").count(), 0);
	await back();
	await page.evaluate(() => {
		window.editorLab.items[0].error = "Manual intervention required: shutdown interrupted.";
		window.change();
	});
	await status(/shutdown interrupted/);
	await more("Retry");
	await dialog("Retry this operation?").getByText(/continue shutdown/).waitFor();
	await confirm("Retry this operation?", "Retry");
	await page.getByText("Retry requested", { exact: true }).waitFor();
	assert.deepEqual(await page.evaluate(() => window.editorLab.actions.map(a => [a.op, a.body.revision])),
		[["cancelWorkQueueItem", 3], ["retryWorkQueueItem", 4]]);
	await page.evaluate(() => {
		Object.assign(window.editorLab.items[0], { state: "completed", phase: "completed", outcome: "cancelled", revision: 6 });
		window.change();
	});
	await revision("Cancelled", 6);
	await back();
	await row("licences").tap();
	await status(/Prerequisite cancelled/);
	await back();
	await button(/^Choose view/).click();
	await tap("History");
	await row("crossings").waitFor();
	await button(/^Choose view/).click();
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
	await more("Continue phone edits");
	await brief.fill("Saved phone edits");
	await back();
	await revision("Draft");
	await back();
	const copy = button(/Open phone copy.*contrast/);
	const returnFromCopy = async () => {
		await copy.tap();
		assert.equal(await brief.inputValue(), "Saved phone edits");
		await back();
		await revision("Draft");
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
		await tap("Settings");
		await dialog("Settings").getByRole("button", { name: /^Lane ·/ }).tap();
		await field("Lane").selectOption(move ? "lane-0" : "lane-1");
		await back();
		await field("Title").fill("Review survey notes");
		await brief.fill("Check the new survey notes.");
		await tap("Save draft");
		await revision("Draft", 1);
		const id = await page.evaluate(() => window.editorLab.items.find(i => i.title === "Review survey notes").id);
		if (move) {
			await more("Move to lane or position");
			await field("Destination lane").selectOption("lane-1");
			await tap("Move item");
			await button(/^Choose view · Work item · Research · Revision/).waitFor();
		}
		await back();
		await row(id).waitFor();
		await settle();
		assert.equal(await row(id).locator('[aria-label="Position 31"]').count(), 1);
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
	await more("Move up");
	await tap("Move item");
	await page.waitForFunction(() => !!window.editorLab.release);
	await back();
	await row("tiles").waitFor();
	await settle();
	assert.equal(await row("contrast").locator('[aria-label="Position 3"]').count(), 1);
	await page.evaluate(() => window.editorLab.release());
	await page.locator('[data-anchor="contrast"][data-revision="4"]').waitFor();
	await settle();
	assert.equal(await row("contrast").locator('[aria-label="Position 2"]').count(), 1);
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
		await more("Move to lane or position");
		await field("Destination lane").selectOption("lane-1");
		await tap("Move item");
		if (scenario === "page two") await button(/^Choose view · Work item · Research · Revision/).waitFor();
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
			if (scenario.endsWith("page two")) assert.equal(await moved.locator('[aria-label="Position 31"]').count(), 1);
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
		await more("Review");
		await dialog("Approve this work?").waitFor();
		await button("Mark pending").evaluate(el => { el.click(); el.click(); });
		await status(/Pending item saved/);
		assert.equal(await page.evaluate(() => window.editorLab.writes.length), 1);
		await more("Move to lane or position");
		await field("Destination lane").selectOption("lane-1");
		await field("Place before").selectOption("labels");
		await dialog("Move work item").getByText(/lane paused/).waitFor();
		await capture("move-" + layout);
		await page.keyboard.press("Escape");
		assert(await button("More").evaluate(el => el === document.activeElement));
		await page.keyboard.press("Enter");
		await button("Move to lane or position").press("Enter");
		await field("Destination lane").selectOption("lane-1");
		await field("Place before").selectOption("labels");
		await tap("Move item");
		await button(/^Choose view · Work item · Research · Revision/).waitFor();
		await page.getByText("Item moved", { exact: true }).waitFor();
		await back();
		await capture("moved-" + layout);
		assert.ok(await row("contrast").evaluate(el => el === document.activeElement));
		await row("contrast").press("Enter");
		await more("Move down");
		await tap("Move item");
		await button(/Choose view · Work item .*Revision 6/).waitFor();
		assert.equal(await page.evaluate(() => window.editorLab.actions.at(-1).body.afterId), "labels");
		await more("Move up");
		await tap("Move item");
		await button(/Choose view · Work item .*Revision 7/).waitFor();
		await back();
		await more("Add lane");
		await field("Lane name").fill("Checks");
		await tap("Create lane");
		await tap("Checks lane options");
		await tap("Edit lane");
		await tap("Pause lane");
		await tap("Checks lane options");
		await tap("New draft");
		await field("Title").fill("Check route");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Check the river crossing.");
		await tap("Attach files");
		await button(/Preview Field report/).waitFor();
		await tap("Save draft");
		await revision("Draft", 1);
		await more("Edit work item");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Verify seasonal river closures.");
		await tap("Save draft");
		await revision("Draft", 2);
		const id = await page.evaluate(() => window.editorLab.items.find(i => i.title === "Check route").id);
		await back();
		await settle();
		await checkReturnedRow(row(id), "new draft after editing");
		await tap("Work item");
		await field("Title").fill("Publish route");
		await page.getByRole("textbox", { name: "Brief", exact: true }).fill("Share the verified route.");
		await tap("Settings");
		await dialog("Settings").getByRole("button", { name: /^Prerequisites/ }).tap();
		await tap("Choose");
		await page.getByRole("checkbox", { name: /Check route · Checks/ }).check();
		await tap(/Done · 1 selected/);
		await back();
		await tap("Review");
		await dialog("Approve this work?").getByText(/Requires Check route/).waitFor();
		assert.match(await dialog("Approve this work?").innerText(), /Mark pending creates and authorizes a new work item/);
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
		await more("Review");
		const approval = dialog("Approve this work?");
		await approval.getByText(/lane paused/).waitFor();
		await approval.getByText("Verify seasonal river closures.").waitFor();
		await approval.getByText(/Field report.md/).waitFor();
		await tap("Mark pending");
		await status(/Pending item saved/);
		await more("Return to draft");
		if (layout === "expanded") await capture("return-draft");
		await confirm("Return to draft?", "Return to draft");
		await revision("Draft", 4);
		await tap("More");
		assert(await button("Delete work item").isDisabled());
		await button("Delete work item").getByText(/Open Dependent work/).waitFor();
		await back();
		await detail.getByRole("button", { name: /Publish route/ }).tap();
		await more("Edit work item");
		await tap("Settings");
		await dialog("Settings").getByRole("button", { name: /^Prerequisites/ }).tap();
		await tap(/Remove prerequisite Check route/);
		await back();
		await tap("Review pending");
		await tap("Save pending");
		await status(/Pending item saved/);
		await back();
		await revision("Draft", 4);
		await more("Delete work item");
		await dialog("Delete work item?").getByText("Check route").waitFor();
		if (layout === "compact") await capture("delete-item");
		await back();
		await page.evaluate(() => {
			window.aoWindow = { scale: 1.4, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		await tap("More");
		assert(await button("Move down").evaluate(el => el.getBoundingClientRect().right <= innerWidth && el.offsetHeight >= 48));
		await metrics(false);
		await tap("Delete work item");
		await confirm("Delete work item?", "Delete item");
		await page.getByText("Work item deleted", { exact: true }).waitFor();
		assert.equal(await page.locator(".work-item").count(), 0);
		assert.equal(await page.evaluate(() => window.editorLab.actions.filter(a => a.op === "deleteWorkQueueItem").length), 1);
		await tap("Checks lane options");
		await tap("Edit lane");
		await tap("Delete lane");
		await confirm("Delete Checks?", "Delete lane");
		await button("Checks lane options").waitFor({ state: "detached" });
		assert.equal(await page.evaluate(() => window.editorLab.items.some(i => i.title === "Check route")), false);
	}
	console.log("Compact and expanded queue management, approval conflict, recovery, keyboard, Back and cancellation passed");
}

async function checkBrief({ page, button, row, detail, capture, before, back, settle }) {
	const prompt = "Check each **crossing** against the field notes. Flag seasonal closures and return a short report with the safest route.\n\n" +
		"## What to check\n\n- Compare both approaches after rain.\n- Mark flooded crossings on the map.\n\n" +
		"| Crossing | Status |\n| --- | --- |\n| North | Open |\n| South | Flooded |";
	const prefix = before ? "before" : "after";
	await page.evaluate(prompt => { window.editorLab.proposal.prompt = prompt; }, prompt);
	await row("contrast").tap();
	const brief = detail.locator('[data-anchor="brief"]');
	await brief.waitFor();
	await page.evaluate(() => document.fonts.ready);
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await settle();
		const metrics = await brief.evaluate(el => {
			const range = document.createRange();
			range.selectNodeContents(el.querySelector("p") ?? el);
			const line = range.getClientRects()[0];
			const pane = el.closest(".reading").getBoundingClientRect();
			const hit = x => el.contains(document.elementFromPoint(x, line.top + line.height / 2));
			return { y: line.y, visible: line.top >= pane.top && line.bottom <= pane.bottom && hit(line.left + 1) && hit(line.right - 1),
				width: pane.width, bottom: pane.bottom };
		});
		console.log(prefix, width, metrics);
		await capture(prefix + "-brief-" + width);
		if (!before) {
			assert.ok(metrics.visible && metrics.y <= 165 && metrics.width === width && metrics.bottom === height);
			assert.ok(await detail.evaluate(el => {
				const box = el.getBoundingClientRect();
				return el.contains(document.elementFromPoint(box.left + box.width / 2, box.bottom - 1)) &&
					!el.querySelector("button.danger") && el.scrollWidth === el.clientWidth;
			}));
			assert.equal(await button("Delete work item").count(), 0);
			assert.equal(await brief.locator("strong").innerText(), "crossing");
			assert.equal(await brief.locator("table tr").count(), 3);
		}
	}
	if (!before) {
		await button("More").tap();
		await capture("brief-menu");
		await button("View source").tap();
		assert.equal(await page.getByRole("dialog").locator(".literal").textContent(), prompt);
		await back();
		await button("More").tap();
		await button("Review").tap();
		const review = page.getByRole("dialog", { name: "Approve this work?" });
		await review.waitFor();
		assert.equal(await review.getByLabel("Brief to send").textContent(), prompt);
		await back();
		assert.equal(await page.getByRole("textbox", { name: "Brief", exact: true }).inputValue(), prompt);
		await back();
		assert.deepEqual(await page.evaluate(() => window.editorLab.writes), []);
	}
	await page.setViewportSize({ width: 351, height: 758 });
	await back();
	const title = "Improve contour contrast across the northern and western trail networks";
	const large = (prompt + "\n\n" + "Check the route. ".repeat(4300)).slice(0, 70 * 1024);
	await page.evaluate(({ title, large }) => Object.assign(window.editorLab.proposal, { title, prompt: large }), { title, large });
	await row("contrast").tap();
	const heading = detail.getByRole("heading", { name: title });
	await heading.waitFor();
	await settle();
	const lines = await heading.evaluate(el => el.offsetHeight / parseFloat(getComputedStyle(el).lineHeight));
	console.log(prefix, "title lines", lines);
	await capture(prefix + "-long");
	if (before) return;
	assert.equal(lines, 3);
	assert.equal(await brief.locator("strong").innerText(), "crossing");
	assert.ok((await brief.innerText()).length > 70000);
	const jump = async name => {
		await button(/^Choose view · Work item/).tap();
		await page.getByRole("dialog", { name: "Views" }).getByRole("button", { name }).tap();
		await settle();
	};
	await jump("Saved files · 1");
	assert.ok(await detail.evaluate(el => el.scrollTop > 10000));
	const saved = button(/Preview Crossings.csv/);
	const fileTop = (await saved.boundingBox()).y;
	await page.evaluate(() => { window.editorLab.fail = "conflict"; });
	await button("More").tap();
	await button("Move to lane or position").tap();
	await button("Move item").tap();
	const failure = detail.getByRole("alert").filter({ hasText: /host state changed/ });
	await failure.waitFor();
	await settle();
	const visibleFailure = await failure.evaluate(el => {
		const r = el.getBoundingClientRect();
		const pane = el.closest(".reading").getBoundingClientRect();
		return r.top >= pane.top && r.bottom <= pane.bottom &&
			el.contains(document.elementFromPoint(r.left + 5, r.top + 5));
	});
	assert.ok(visibleFailure, "Host conflict should be visible above the saved files");
	await capture("brief-conflict");
	await button("Dismiss result").tap();
	await settle();
	assert.ok(Math.abs((await saved.boundingBox()).y - fileTop) < 2);
	await page.evaluate(() => { window.editorLab.fail = ""; });
	const dependency = button(/Verify trail permissions/);
	for (const opener of [saved, dependency]) {
		if (opener === dependency) await jump(/^Prerequisites · \d+/);
		const top = (await opener.boundingBox()).y;
		assert.ok(top >= 52 && top < 710);
		await opener.tap();
		if (opener === saved) {
			await page.getByText(/North,Open,Use footbridge/).waitFor();
			await capture("brief-file");
		} else await detail.getByRole("heading", { name: "Verify trail permissions" }).waitFor();
		await back();
		await heading.waitFor();
		await settle();
		assert.ok(await opener.evaluate(el => el === document.activeElement));
		assert.ok(Math.abs((await opener.boundingBox()).y - top) < 2);
	}
	await jump("Execution details");
	await button("Technical details").tap();
	await detail.getByText(/Project orchestrator · lab-1/).waitFor();
	await settle();
	assert.ok((await detail.getByText(/Project orchestrator · lab-1/).boundingBox()).y < 700);
	await capture("brief-details");
	await jump("Brief");
	assert.ok(await detail.evaluate(el => el.scrollTop < 20));
	await back();
	await page.evaluate(large => { window.editorLab.items[0].prompt = large; }, large);
	await row("crossings").tap();
	await jump(/^Prerequisites · \d+/);
	await dependency.tap();
	await detail.getByRole("heading", { name: "Verify trail permissions" }).waitFor();
	await back();
	await dependency.waitFor();
	await settle();
	assert.ok(await dependency.evaluate(el => el === document.activeElement));
	await jump("Brief");
	await button("More").tap();
	await button("Lead").tap();
	await page.getByLabel(/^Message /).waitFor();
	await back();
	await dependency.waitFor();
	await settle();
	assert.ok(await page.locator(".primary").evaluate(el => document.activeElement === el));
	assert.ok(await detail.evaluate(el => el.scrollTop < 20));
	await back();
	await settle();
	assert.ok(await row("crossings").evaluate(el => document.activeElement === el));
	const sparse = ["|cell".repeat(100) + "|", "|---".repeat(100) + "|", ...Array(1000).fill("|x|")].join("\n");
	await page.evaluate(prompt => {
		const previous = window.editorLab.items.find(i => i.id === "export");
		Object.assign(previous, { prompt, canCancelFollowup: true, leadSessionId: "river-199", outcome: "completed" });
	}, sparse);
	await pull(page, "queue");
	await button(/^Choose view/).tap();
	await button("History").tap();
	await row("export").tap();
	assert.equal(await brief.locator(".literal").evaluate(el => {
		const selection = window.getSelection();
		selection.selectAllChildren(el);
		const text = selection.toString();
		selection.removeAllRanges();
		return getComputedStyle(el).userSelect === "text" && text;
	}), sparse);
	await button("More").tap();
	await button("Cancel follow-up").tap();
	await page.getByRole("dialog", { name: "Cancel follow-up?" }).getByRole("button", { name: "Cancel follow-up", exact: true }).tap();
	await page.getByText("Cancellation requested", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	await detail.locator('[data-anchor="title"]').getByText("Completed", { exact: true }).waitFor();
	await button("More").tap();
	assert.equal(await button("Cancel follow-up").count(), 0);
	assert.equal(await button("Delete work item").count(), 0);
	await back();
}

// Exercise both refresh windows without Playwright waiting for a button
// to become enabled again. The bridge freezes each reply independently.
async function checkLiveApproval({ page, button, enter, tap, back, dialog, settle, capture }) {
	const held = op => page.waitForFunction(key => window.held.has(key), op);
	const release = op => page.evaluate(key => window.held.get(key)(), op);
	const edits = () => page.evaluate(() => window.editorLab.writes);
	const review = dialog("Approve this work?");
	const brief = review.getByLabel("Brief to send");
	async function fresh() {
		await page.setViewportSize({ width: 351, height: 758 });
		await page.reload();
		await enter();
		await settle();
	}
	async function refresh(name, op, during) {
		await observeControl(button(name));
		await page.evaluate(key => {
			window.holdNext("listProjects");
			window.holdNext(key);
			window.ordered("lab-0");
		}, op);
		await held("listProjects");
		await release("listProjects");
		await held(op);
		await settle();
		await coordinateTap(page, during);
		console.log(name, op, await page.evaluate(() => window.tapTrace));
	}
	// The event stream can publish our own commit before its write reply.
	await fresh();
	await tap("More");
	await tap("Review");
	await page.evaluate(() => window.holdNext("editWorkQueueItem"));
	await tap("Mark pending");
	await held("editWorkQueueItem");
	await page.evaluate(() => window.ordered("lab-0"));
	await page.locator('button[aria-label^="Choose view · Work item"][aria-label$="Revision 4"]').waitFor({ state: "attached" });
	assert.ok(await review.isVisible());
	assert.equal(await page.locator(".queue-conflict").count(), 0);
	await release("editWorkQueueItem");
	await page.getByText("Pending item saved · Revision 4").waitFor();
	assert.equal((await edits()).length, 1);
	assert.equal(await page.locator(".queue-conflict").count(), 0);
	await tap("More");
	await button("Edit work item").waitFor();
	assert.equal(await button("Continue phone edits").count(), 0);
	console.log("Live revision 4 before the receipt, 1 edit, phone copy cleared");

	await fresh();
	await tap("More");
	await refresh("Move to lane or position", "getWorkQueueItem", async () => {
		await release("getWorkQueueItem");
		await settle();
	});
	await dialog("Move work item").waitFor();
	assert.equal(await page.evaluate(() => window.editorLab.actions.length), 0);
	await back();
	await tap("More");
	await refresh("Review", "getProjectWorkQueue");
	await review.waitFor();
	assert.match(await brief.textContent(), /^Check each crossing against the field notes/);
	assert.equal((await edits()).length, 0);
	await release("getProjectWorkQueue");
	await refresh("Mark pending", "getTaskLaunch", () => page.evaluate(() => window.holdNext("getWorkQueueItem")));
	await held("getWorkQueueItem");
	await page.evaluate(() => window.unrelated());
	await release("getWorkQueueItem");
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	await release("getTaskLaunch");
	const [write] = await edits();
	assert.equal((await edits()).length, 1);
	assert.deepEqual([write.scope.owner, write.body.revision, write.body.draft], ["contrast", 3, false]);
	console.log("Different project during approval, 1 edit to contrast at revision 3, draft=false");

	for (const op of ["getProjectWorkQueue", "getWorkQueueItem"]) {
		await fresh();
		await tap("More");
		await tap("Review");
		await review.waitFor();
		await refresh("Mark pending", op);
		await button(/^Choose view · Work item .*Revision 4/).waitFor();
		await release(op);
		await settle();
		assert.equal((await edits()).length, 1);
		assert.deepEqual((await edits()).map(w => [w.scope.owner, w.body.revision, w.body.draft]), [["contrast", 3, false]]);
	}
	await fresh();
	await tap("More");
	await tap("Review");
	await review.waitFor();
	await page.evaluate(() => { window.editorLab.lanes[0].paused = true; });
	await tap("Mark pending");
	await review.getByText(/lane or start conditions changed/).waitFor();
	assert.equal((await edits()).length, 0);
	await review.getByText(/lane paused/).waitFor();

	for (const action of ["unrelated item", "approved", "started", "edited", "disconnect", "revision", "unknown receipt"]) {
		await fresh();
		await tap("More");
		await tap("Review");
		const original = await brief.textContent();
		await page.evaluate(action => {
			const lab = window.editorLab;
			if (action === "revision") lab.fail = "revision";
			else if (action === "unknown receipt") lab.fail = "reply";
			else window.holdNext("getWorkQueueItem");
		}, action);
		await button("Mark pending").evaluate(el => { el.click(); el.click(); });
		if (action !== "unknown receipt" && action !== "revision") {
			await held("getWorkQueueItem");
			await page.evaluate(action => {
				const { items, proposal } = window.editorLab;
				if (action === "disconnect") {
					sessionStorage.offline = "1";
					return window.disconnect();
				}
				if (action === "unrelated item") items.find(i => i.id === "tiles").revision++;
				else {
					proposal.revision++;
					if (action === "edited") proposal.prompt = "Changed while checking";
					else proposal.draft = false;
					if (action === "started") Object.assign(proposal, { state: "in_progress", phase: "starting" });
				}
				window.ordered("lab-0");
			}, action);
			await release("getWorkQueueItem");
		}
		if (action === "unrelated item") {
			await button(/^Choose view · Work item .*Revision 4/).waitFor();
			await capture("approval-live");
		} else if (action === "disconnect") {
			const editor = dialog("Edit work item");
			await editor.getByText("Offline · Drafts only", { exact: true }).waitFor();
			assert.equal(await page.locator(".offline").count(), 1);
			await editor.getByRole("button", { name: "Reconnect", exact: true }).tap({ trial: true });
		} else {
			await button("Use latest").waitFor();
			if (action === "edited") await page.getByText("Changed while checking", { exact: true }).filter({ visible: true }).first().waitFor();
			if (action === "approved" || action === "started") {
				await page.locator(".queue-conflict").getByText(/already (pending|started)/).waitFor();
				if (action === "approved") await capture("approved-elsewhere");
			}
			if (action === "revision") {
				await page.getByText(/host rejected this revision/).waitFor();
				assert.equal((await edits())[0].body.revision, 3);
				assert.equal(await page.evaluate(() => window.editorLab.proposal.draft), true);
			}
			if (action === "unknown receipt") await page.getByText(/Couldn’t confirm the save/).waitFor();
		}
		if (action !== "unrelated item") assert.equal(await page.getByRole("textbox", { name: "Brief", exact: true }).inputValue(), original);
		const count = (await edits()).length;
		assert.equal(count, ["unrelated item", "revision", "unknown receipt"].includes(action) ? 1 : 0);
		console.log(action, "double activation, edit requests", count);
	}
}

async function checkDeletion({ page, button, openQueue, tap, back, more, row, settle, confirm, capture }) {
	const receipt = page.getByText("Work item deleted", { exact: true });
	const deleted = page.getByText(/This item was deleted on the host/);
	const writes = () => page.evaluate(() => window.editorLab.actions.filter(a => a.op === "deleteWorkQueueItem"));
	async function fresh() {
		await page.reload();
		await openQueue();
		await row("tiles").tap();
		await button(/^Choose view · Work item/).waitFor();
	}
	async function remove(failure = "") {
		await more("Delete work item");
		await page.evaluate(failure => { window.editorLab.fail = failure; }, failure);
		await confirm("Delete work item?", "Delete item");
	}

	// The cached list still has revision 3. Detail and both preflight reads see 4.
	await page.reload();
	await openQueue();
	await row("tiles").waitFor();
	await page.evaluate(watchTombstones);
	await page.evaluate(() => window.editorLab.items.find(i => i.id === "tiles").revision++);
	await row("tiles").tap();
	await button(/^Choose view · Work item .*Revision 4/).waitFor();
	await remove();
	await receipt.waitFor();
	assert.deepEqual((await writes()).map(a => a.revision), [4]);
	assert.deepEqual(await page.evaluate(() => window.tombstones), []);

	for (const returnFirst of [true, false]) {
		await page.reload();
		await page.evaluate(() => {
			window.editorLab.items.find(i => i.id === "tiles").dependencyIds = ["contrast"];
			window.holdNext("deleteWorkQueueItem");
		});
		await page.evaluate(watchTombstones);
		await openQueue();
		await row("tiles").tap();
		await remove();
		await page.waitForFunction(() => window.held.has("deleteWorkQueueItem"));
		await row("Prerequisites/contrast").tap();
		const prerequisite = page.getByRole("heading", { name: "Improve contour contrast" });
		await prerequisite.waitFor();
		if (returnFirst) {
			await back();
			await page.getByRole("heading", { name: "Cache offline map tiles" }).waitFor();
		}
		await page.evaluate(() => window.held.get("deleteWorkQueueItem")());
		if (returnFirst) await receipt.waitFor();
		else {
			await row("tiles").waitFor({ state: "detached" });
			assert.ok(await prerequisite.isVisible());
			assert.equal(await receipt.count(), 0);
			await back();
		}
		await button(/^Choose view · Work queue/).waitFor();
		assert.deepEqual(await page.evaluate(() => window.tombstones), []);
		assert.equal((await writes()).length, 1);
	}

	await fresh();
	await remove("conflict");
	await page.locator(".work-item").getByText(/host state changed/).waitFor();
	assert.equal(await receipt.count(), 0);
	assert.equal((await writes()).length, 1);
	await fresh();
	await remove("action");
	await deleted.waitFor();
	assert.equal(await receipt.count(), 0);
	assert.equal((await writes()).length, 1);

	// A lost reply or an independent host delete must not consume a phone draft.
	await fresh();
	await more("Edit work item");
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	await brief.fill("My route changes");
	await back();
	await page.evaluate(() => {
		const { items } = window.editorLab;
		items.splice(items.findIndex(i => i.id === "tiles"), 1);
		window.ordered("lab-0");
	});
	await deleted.waitFor();
	await tap("Recover phone copy");
	assert.equal(await brief.inputValue(), "My route changes");
	assert.equal(await receipt.count(), 0);
	assert.deepEqual(await writes(), []);
	await capture("remote-delete-with-edits");
	await page.getByRole("dialog", { name: "Edit work item" }).getByRole("button", { name: "More", exact: true }).tap();
	await tap("Discard");
	await confirm("Discard phone copy?", "Discard");
	await button("Work item").waitFor();

	await page.setViewportSize({ width: 692, height: 716 });
	await fresh();
	await more("Show list");
	await page.evaluate(() => window.holdNext("deleteWorkQueueItem"));
	await remove();
	await page.waitForFunction(() => window.held.has("deleteWorkQueueItem"));
	await row("contrast").tap();
	await button(/^Choose view · Work item/).waitFor();
	await page.evaluate(() => window.held.get("deleteWorkQueueItem")());
	await row("tiles").waitFor({ state: "detached" });
	await page.getByRole("heading", { name: "Improve contour contrast" }).waitFor();
	assert.equal(await receipt.count(), 0);
	assert.equal((await writes()).length, 1);

	await page.reload();
	await page.evaluate(() => {
		const { items } = window.editorLab;
		const tile = items.find(i => i.id === "tiles");
		for (let i = 0; i < 32; i++) items.push({ ...tile, id: "note-" + i, title: "Note " + i, position: i + 2 });
		tile.position = 34;
	});
	await openQueue();
	await tap("Focus Build");
	await tap("Search");
	await page.getByRole("searchbox").fill("Build");
	await tap("Close search");
	await tap(/Show more/);
	await row("tiles").tap();
	await more("Show list");
	await remove();
	await receipt.waitFor();
	await settle();
	assert.equal(await page.locator(".dual").count(), 0);
	await button(/^Choose view · Build/).waitFor();
	await button("Clear search · Build").waitFor();
	assert.ok(await row("note-31").evaluate(el => {
		const box = el.getBoundingClientRect();
		return document.activeElement === el && box.y >= 54 && box.bottom <= el.closest(".reading").getBoundingClientRect().bottom + 1;
	}));
	assert.deepEqual((await writes()).map(a => [a.projectId, a.itemId, a.revision]), [["lab-0", "tiles", 3]]);
	await back();
	await button(/^Choose view · Work queue/).waitFor();
	assert.equal(await deleted.count(), 0);

	await page.reload();
	await page.evaluate(() => {
		const lab = window.editorLab;
		const item = lab.items.find(i => i.id === "tiles");
		lab.inbox = [{ kind: "item", project: item.projectId, item: item.id, ref: item.id,
			created: item.createdAt, title: "Check the map", revision: item.revision }];
	});
	await tap(/River Atlas/);
	await tap("Menu");
	await tap(/^Inbox/);
	await tap(/Check the map/);
	await remove();
	await receipt.waitFor();
	await button(/^Choose view · Work queue/).waitFor();
	await back();
	await button(/^Choose view · Needs you/).waitFor();
	assert.equal(await deleted.count(), 0);
	assert.equal((await writes()).length, 1);
}
