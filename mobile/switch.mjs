import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { coordinateTap, observeControl } from "./refresh.mjs";
import { settle } from "./screen-space.mjs";

export async function checkSwitch({ page, button, before, capture, metrics, back }) {
	const name = "Switch to Implementation";
	const task = button(/Compare tile providers/);
	const field = page.getByRole("textbox", { name: /^Message / });
	const confirm = page.getByRole("dialog", { name: name + "?" });
	const submit = confirm.getByRole("button", { name, exact: true });
	const openMenu = async () => {
		await button("More").tap();
		await page.getByRole("dialog", { name: "More" }).getByRole("button", { name }).tap();
	};
	const select = async tab => { await button(/^Choose view/).tap(); await button(tab).tap(); };
	const sessionId = "river-200";
	const post = expectedRevision => ({ op: "switchToImplementation", args: { sessionId, expectedRevision } });
	const writes = async expected => {
		assert.deepEqual(await page.evaluate(() => window.resultLab.writes), expected);
		assert.deepEqual(await page.evaluate(() => window.calls.filter(op => !/^(get|list|events|previewVersion)/.test(op))), expected.map(e => e.op));
	};
	const both = async (review, merge) => {
		await page.getByRole("switch", { name: "Auto Review", checked: review }).waitFor();
		await page.getByRole("switch", { name: "Auto Merge PRs", checked: merge }).waitFor();
	};
	const record = async state => {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await metrics(false);
			await settle(page);
			assert.equal(await page.locator("dialog[open] .sheet-body, .reading").evaluateAll(nodes =>
				nodes.every(node => node.scrollWidth <= node.clientWidth + 1)), true);
			await capture("switch-" + (before ? "before-" : "") + state + "-" + width);
		}
		await page.setViewportSize({ width: 351, height: 758 });
		await metrics(false);
	};
	const reset = async setup => {
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
		if (setup) await page.evaluate(setup);
		await button(/River Atlas/).tap();
		await task.tap();
		await field.waitFor();
	};
	await page.setViewportSize({ width: 351, height: 758 });
	await button(/River Atlas/).tap();
	await task.tap();
	await field.fill("Keep this draft");
	await field.evaluate(el => el.setSelectionRange(2, 7));
	await button("More").tap();
	await record("menu");
	if (!before) {
		await button(name).tap();
		await record("confirm");
		assert.match(await confirm.innerText(), /Compare tile providers.*river-200/s);
		await button("Cancel").tap();
		assert.deepEqual(await field.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]),
			["Keep this draft", 2, 7, true]);
		await openMenu();
	}
	await back();
	await select("Results");
	await page.getByText("Review acceptance in the task menu.").waitFor();
	await record("results");
	if (before) return;
	await writes([]);
	await openMenu();
	await page.evaluate(() => { window.resultLab.task.revision = 13; window.holdNext("switchToImplementation"); });
	await observeControl(submit);
	await coordinateTap(page, () => page.evaluate(() => window.ordered("lab-0", "other")));
	await page.waitForFunction(() => window.held.has("switchToImplementation"));
	await submit.evaluate(node => node.click());
	await page.evaluate(() => window.held.get("switchToImplementation")());
	await both(false, false);
	await page.getByText(/Switched to Implementation.*reload their instructions/).waitFor();
	await record("settings");
	await writes([post(13)]);
	await page.getByRole("switch", { name: "Auto Review" }).tap();
	await both(true, false);
	await page.getByRole("switch", { name: "Auto Merge PRs" }).tap();
	await both(true, true);
	await back();
	await page.getByText("Plan history").waitFor();
	await button("More").tap();
	await button("Copy task reference").waitFor();
	for (const label of [name, "Review acceptance", "Request changes in Chat", "Quote in Chat"])
		assert.equal(await button(label).count(), 0);
	await back();
	await button("Inspect evidence").first().tap();
	await page.getByText("Regional pack · 42 MB for the trial route.").waitFor();
	await button(/coverage.csv · v2/).first().tap();
	await page.getByText(/Cedar Ridge/).waitFor();
	await back();
	await record("history");
	await select("Chat");
	assert.equal(await field.inputValue(), "Keep this draft");
	await button("More").tap();
	await button("Task settings").tap();
	await both(true, true);
	await page.evaluate(() => { window.resultLab.review = false; window.ordered("lab-0"); });
	await both(false, true);
	await writes([post(13), { op: "setSessionAutoReview", args: { sessionId, enabled: true } },
		{ op: "setTaskAutoMerge", args: { sessionId, enabled: true, revision: 0 } }]);

	await reset();
	await page.evaluate(() => {
		Object.assign(window.resultLab.task, { planningResults: [], outputReady: false });
		window.resultLab.lost = true;
	});
	await button(/^Choose view/).tap();
	assert.equal(await button("Results").count(), 0);
	await back();
	await openMenu();
	await submit.tap();
	await both(false, false);
	await page.getByText(/This task is now Implementation/).waitFor();
	await back();
	await field.waitFor();
	await button(/^Choose view/).tap();
	await button("Results").waitFor({ state: "hidden" });
	await writes([post(9)]);

	await reset();
	await openMenu();
	await page.evaluate(() => window.resultLab.convert());
	await submit.tap();
	await both(false, false);
	await page.getByText(/This task is now Implementation/).waitFor();
	await writes([]);

	await reset();
	await select("Results");
	await button("More").tap();
	for (const [patch, message] of [[{ queueOwned: true }, /original workflow/],
		[{ hasActiveTaskAgent: true }, /agents to be idle/], [{ taskCostLimitReached: true }, /Cost limit reached/]]) {
		await page.evaluate(patch => { window.resultLab.patch = patch; window.ordered("lab-0"); }, patch);
		await button(name).getByText(message).waitFor();
		assert.ok(await button(name).isDisabled());
	}
	await writes([]);
	await page.evaluate(() => { window.resultLab.patch = {}; window.ordered("lab-0"); });
	const attempts = [];
	for (const [code, message] of [["WORK_QUEUE_CONFLICT", /original workflow/],
		["TASK_UNSETTLED", /pending work/], ["TASK_CHANGED", /task changed/]]) {
		if (attempts.length) await button("More").tap();
		await button(name).tap();
		await page.evaluate(code => { window.resultLab.reject = code; }, code);
		await submit.tap();
		await confirm.getByText(message).waitFor();
		await back();
		attempts.push(post(9));
		await writes(attempts);
	}
	// Reopen a converted task without files or cached workflow data.
	await reset(() => {
		const lab = window.resultLab;
		const delivery = lab.task.planningResults.at(-1);
		delivery.references = [delivery.references[0]];
		delete delivery.references[0].supporting;
		lab.task.planningResults = [delivery];
		lab.convert();
		lab.failedRead = "getTaskWorkflow";
		window.holdNext("getTaskWorkflow");
	});
	await button(/^Choose view/).tap();
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	const views = page.getByRole("dialog", { name: "Views" });
	await views.getByText("Checking plan history…").waitFor();
	await page.evaluate(() => window.held.get("getTaskWorkflow")());
	await views.getByText("Retry plan history").waitFor();
	await record("history-retry");
	await page.evaluate(() => { window.resultLab.failedRead = undefined; });
	await button("Results").tap();
	await page.getByText("Plan history").waitFor();
	await button("Inspect evidence").tap();
	await page.getByText("Regional pack · 42 MB for the trial route.").waitFor();
	await writes([]);

	await reset();
	await openMenu();
	await page.evaluate(() => { window.resultLab.failedRead = "getSession"; });
	await submit.tap();
	const committed = page.getByRole("dialog", { name: "Switched to Implementation" });
	await committed.getByText(/Couldn’t refresh task details/).waitFor();
	assert.equal(await committed.getByText(/Updating task|Switching task/).count(), 0);
	await record("task-retry");
	await writes([post(9)]);
	await page.evaluate(() => { window.resultLab.failedRead = undefined; });
	await button("Check task receipt").tap();
	await both(false, false);
	await writes([post(9)]);

	// An Inbox pin follows only its original declaration into history. A
	// competing Desktop conversion also retires an open acceptance sheet.
	await reset();
	await page.evaluate(() => { window.resultLab.pin = true; window.ordered("lab-0"); });
	await drawer(button);
	await button(/^Inbox ·/).tap();
	await button(/Review Planning result/).tap();
	await button("More").tap();
	await button("Review acceptance").tap();
	await page.evaluate(() => { window.resultLab.convert(); window.ordered("lab-0"); });
	await page.getByText("Plan history").waitFor();
	assert.equal(await button("Accept result").count(), 0);
	assert.equal(await page.getByText("First survey").count(), 0);
	await page.getByText(/^Trial regional/).waitFor();
	await page.evaluate(() => {
		window.resultLab.task.planningResults.pop();
		window.ordered("lab-0");
	});
	await page.getByText(/linked delivery is unavailable/).waitFor();
	assert.equal(await page.getByText("First survey").count(), 0);
	assert.match(await page.getByLabel(/Reference · select/).inputValue(), /report-2 .*9/);
	await writes([]);

	await reset();
	await openMenu();
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await confirm.waitFor({ state: "hidden" });
	await page.evaluate(() => {
		delete sessionStorage.offline;
		window.savedGeneration = "e".repeat(36);
		window.dispatchEvent(new Event("ao-network"));
	});
	await page.waitForFunction(() => window.requests.some(r => r.op === "getSession" && r.generation.startsWith("e")));
	await openMenu();
	await page.evaluate(() => window.holdNext("getTaskWorkflow"));
	await submit.tap();
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	await page.evaluate(() => window.replaceHost());
	await page.waitForFunction(() => window.requests.some(r => r.op === "listProjects" && r.handle.startsWith("c")));
	await button(/River Atlas/).tap();
	await task.tap();
	await field.waitFor();
	await page.evaluate(() => window.held.get("getTaskWorkflow")());
	await settle(page);
	await writes([]);
	assert.equal(await confirm.count(), 0);
	console.log("Switch to Implementation · cover and inner · history, refresh retries, automation, conflicts, lost response and host change");
}
