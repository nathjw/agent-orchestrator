import { drawer } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import { tapDuringRefresh } from "./refresh.mjs";
import assert from "node:assert/strict";

// In-page, disposable secondary and document replies only. No host requests.
export function launchHost() {
	const entries = [
		["planning", "Open research", "field.open@1", 0, "Investigate a question and compare independent findings."],
		["planning", "Document research", "field.documents@2", 1, "Compare evidence from the selected files and prepare a briefing."],
		["implementation", "Design first", "field.design@2", 0, "Review the design before approving implementation."],
	];
	const workflows = entries.map(([taskType, name, ref, minItems, description]) => ({
		taskType, ref, published: true, revision: 3, family: { name, description },
		requirements: { question: { type: "Text", nonBlank: true }, evidence: { type: "Artifact[]", minItems } },
	}));
	// The workday fixture pins this panel to the revision from the Go inspection.
	const design = workflows.find(w => w.ref === "field.design@2");
	design.reviewPanel = true;
	workflows.push({ ...workflows[1], ref: "lab.research-brief@3", family: { name: "Research brief" },
		requirements: { question: { type: "Text", nonBlank: true }, documents: { type: "Artifact[]", minItems: 2 } } });
	workflows.push({ taskType: "implementation", ref: "ao.implementation@1", published: true, revision: 1,
		family: { name: "Implementation" }, requirements: { prompt: { type: "Text" }, files: { type: "Artifact[]", minItems: 0 } } });
	const reviewers = [{ harness: "codex" }, { harness: "claude-code" }];
	const agents = reviewers.map(({ harness }) => ({ id: harness, installation: { state: "installed" },
		authentication: { state: "authorized" }, effectiveReadiness: "ready" }));
	const automation = [undefined, false, true].flatMap((autoReview, i) => [false, true].map(autoMerge => ({
		autoReview, autoMerge, key: String(2 + i * 2 + Number(autoMerge)).repeat(64),
	})));
	window.launchLab = { autoReview: true, automation, workflows, design, reviewers, agents, login: "field-review", worker: "codex",
		memories: { status: "available", source: "host", key: "c".repeat(64) }, writes: [], checks: [], fail: "" };
	window.launchReply = (op, args, tasks, reply) => {
		const lab = window.launchLab;
		const finish = body => { reply({ status: 200, body }); return true; };
		if (op === "listTaskGroupCosts") return finish({ projectId: "lab-0", groups: [{ groupId: "map", maxCostUsd: 60 }] });
		if (op === "getTaskTypes") return finish({ types: ["planning", "implementation", "pr_review"].map(type => ({ type })) });
		if (op === "getAgentReadiness" || op === "ensureAgentReadiness") return finish({ agents });
		if (op === "getStandaloneLaunch") return finish({ worker: args.worker, chatHarnesses: ["codex"], memories: lab.memories });
		if (op === "getTaskLaunch") return finish({ automation: lab.automation, chatHarnesses: agents.map(a => a.id),
			reviewerHarnesses: agents.map(a => a.id), outputs: ["plan", "artifact"],
			defaults: { worker: args.worker || lab.worker, defaultWorker: lab.worker, projectId: args.projectId, key: lab.worker.repeat(8),
				memories: (args.worker || lab.worker) === "claude-code" ? { status: "unsupported" } : lab.memories,
				config: { permissions: lab.permissions ?? "auto", model: lab.alias }, reviewers, autoReview: lab.autoReview } });
		if (op === "listChatPermissionModes") return finish({ launchApprovalCheck: true, agents: [
			{ agent: args.agents, modes: lab.modes ?? ["default", "accept-edits", "auto", "bypass-permissions"] },
		] });
		if (op === "getAgentModels") return finish({ agentId: args.agent, customModelEntry: "direct", models: lab.alias ? [] : [
			{ id: "atlas", label: "Atlas", isDefault: true, efforts: ["low", "high"] },
			{ id: "stream", label: "Stream", efforts: ["low", "medium"] },
		].filter(model => model.id !== lab.unavailableModel) });
		if (op === "listAgentAccounts") return finish({ accounts: [{ id: "survey", provider: "codex",
			default: true, email: "survey@example.invalid", signedIn: true }] });
		if (op === "getWorkflowCatalogue") return finish({ definitions: workflows, launchChecks: true, launchInputs: true });
		if (op === "previewWorkflow") {
			lab.checks.push(args);
			const active = args.direct?.autoReview ?? args.queue?.autoReview ?? lab.autoReview;
			const definition = workflows.find(w => w.ref === args.workflowRef);
			return finish({ definition, actions: lab.workflowActions, readerKey: lab.readerKey ?? "b".repeat(64), digest: definition.ref, readers: [{ role: "Reader", harness: "codex", model: "Atlas" }],
				maxTurns: 4, ...(definition === design && { panel: { active, matches: true, key: lab.panelKey ?? "panel",
					reviewers: args.queue?.reviewers ?? args.direct?.reviewers ?? reviewers },
					workflowPublisher: active ? { id: 14, login: lab.login } : undefined, humanSteps: ["approve-design"] }) });
		}
		if (op === "getTaskAutoMerge" && sessionStorage.created && args.sessionId === tasks[0].id) {
			const { row, merge } = JSON.parse(sessionStorage.created);
			return finish({ taskId: row.id, enabled: merge, revision: merge ? 1 : 0, owner: "task",
				state: merge ? "pending" : "off", reason: merge ? "Waiting for tracked PRs" : "Daemon Auto Merge is off" });
		}
		if (op === "spawnSession") {
			lab.writes.push(args);
			if (lab.fail === "incomplete") {
				sessionStorage.setItem("incomplete", args.body.clientRequestId);
				reply({ status: 409, body: { code: "CLIENT_REQUEST_INCOMPLETE" } });
				return true;
			}
			const id = lab.alias ? "lab-alias" : lab.writes.length === 1 ? "lab-task" : "lab-task-" + lab.writes.length;
			const row = { ...tasks[0], id, model: lab.alias || args.body.model, displayName: args.body.displayName || "Plan survey",
				prs: [], autoReviewEnabled: args.body.taskType === "implementation" && (args.body.autoReview ?? lab.autoReview),
				taskType: args.body.taskType, workflowRef: args.body.workflowRef, status: "working" };
			if (lab.fail !== "upload") {
				tasks.unshift(row);
				const launches = JSON.parse(sessionStorage.getItem("launches") || "[]");
				sessionStorage.setItem("launches", JSON.stringify([...launches, args.body.clientRequestId]));
				sessionStorage.setItem("created", JSON.stringify({ row, merge: args.body.autoMerge === true, id: args.body.clientRequestId }));
			}
			if (!lab.fail) return finish({ session: row });
			reply({ status: 504, body: {} });
			return true;
		}
		if (op === "getTaskReceipt") {
			if (sessionStorage.getItem("incomplete") === args.clientRequestId) {
				reply({ status: 409, body: { code: "CLIENT_REQUEST_INCOMPLETE" } });
				return true;
			}
			if (lab.fail === "receipt") { reply({ status: 503, body: {} }); return true; }
			const saved = JSON.parse(sessionStorage.getItem("created"));
			if (saved?.id === args.clientRequestId && tasks[0].id !== saved.row.id) tasks.unshift(saved.row);
			return finish({ ...args, sessionId: saved?.id === args.clientRequestId ? saved.row.id : "" });
		}
		return false;
	};
}

export async function checkLaunch({ page, button, before, capture, back, cover, unfold, metrics }) {
	const field = name => page.getByLabel(name, { exact: true });
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const submit = button("Review & start");
	const start = button("Start task");
	const retryTask = button("Retry identical request");
	const settings = button(before ? "Settings" : /^Settings · /);
	const agent = page.getByRole("dialog", { name: "Settings", exact: true }).getByRole("button", { name: /USD|Unlimited/ });
	const writes = () => page.evaluate(() => window.launchLab.writes);
	const question = "Compare the two creek crossings and recommend a route for the field team.";
	if (!before) {
		await button("General Chat").click();
		await page.locator("header [aria-label='New chat']").click();
		await page.getByLabel("First message").fill("Keep this separate");
		await back();
		await back();
		assert.equal((await writes()).length, 0);
	}
	await button(/River Atlas/).click();
	// Older comparison bundles predate the Settings sheet.
	if (before) await button("New task").click();
	if (!before || await settings.isVisible()) {
		await checkAutomation({ page, button, back, before, metrics, capture });
		if (before) return;
	}
	if (!before) {
		// Desktop changes the committed worker's interface while the phone is offline.
		const alias = "gateway/field-survey-remote-model-for-northern-river-crossings";
		await page.evaluate(alias => Object.assign(window.launchLab, { alias, fail: "receipt" }), alias);
		await button("New task").click();
		await page.getByRole("dialog", { name: "New task", exact: true }).waitFor();
		assert.equal(await page.getByRole("combobox").count(), 0);
		assert.equal(await button("Save draft").count(), 0);
		assert.equal(await page.getByText(/survey@example/).count(), 0);
		assert.match(await settings.getAttribute("aria-description"), /Implementation v1 \(Default\)/);
		await brief.fill("Assess flood risks along the route.");
		await submit.click({ trial: true });
		const rect = await submit.boundingBox();
		const x = rect.x + rect.width * .75, y = rect.y + rect.height / 2;
		await page.touchscreen.tap(x, y);
		await page.touchscreen.tap(x, y);
		const model = page.getByText(alias + " · Default effort");
		await model.evaluate(el => el.scrollIntoView({ block: "center" }));
		assert.ok(await model.evaluate(el => el.scrollWidth <= el.clientWidth));
		await capture("gateway-review");
		assert.equal((await writes()).length, 0);
		await start.click();
		await button("Check original receipt").waitFor();
		const sent = await writes();
		assert.equal(sent.length, 1);
		assert.ok(!("model" in sent[0].body));
		assert.equal(sent[0].body.workflowRef, "ao.implementation@1");
		assert.equal(sent[0].body.workflowReaderKey, "b".repeat(64));
		assert.equal(sent[0].scope.draft, "new");
		await page.evaluate(() => {
			const saved = JSON.parse(sessionStorage.getItem("created"));
			saved.row.mode = "tui";
			sessionStorage.setItem("created", JSON.stringify(saved));
		});
		await page.reload();
		await page.getByText("Technical details").click();
		await page.getByText("Terminal", { exact: true }).waitFor();
		await page.getByText(/lab-alias/).first().waitFor();
		assert.deepEqual(await writes(), []);
		assert.ok(!await page.evaluate(() => sessionStorage.getItem("view").includes("intentId")));
		await capture("recovered-summary");
		await back();
	}
	if (!before) await button("New task").click();
	await brief.fill(question);
	if (!before) {
		await page.evaluate(() => { window.launchLab.fail = "incomplete"; });
		await submit.click();
		await start.click();
		await button("Set aside launch").waitFor();
		assert.equal((await writes()).length, 1);
		await page.reload();
		await button("Set aside launch").click();
		await capture("incomplete-cover");
		await back();
		assert.ok(await button("Review retry").isDisabled());
		await button("Set aside launch").click();
		await button("Set aside").click();
		await submit.waitFor();
		assert.deepEqual(await writes(), []);
		await page.reload();
		await submit.waitFor();
		assert.equal(await brief.inputValue(), question);
		await field("Title · optional").fill("Compare creek crossings");
		const long = Array.from({ length: 150 }, (_, i) => "Survey point " + i).join("\n");
		await brief.fill(long);
		await field("Title · optional").focus();
		const offset = await brief.evaluate(el => {
			el.scrollTop = (el.scrollHeight - el.clientHeight) / 2;
			return el.scrollTop;
		});
		assert.ok(offset > 0);
		await metrics(false);
		await button("Close New task").click();
		await button("New task").click();
		await metrics(false);
		assert.ok(await field("Title · optional").evaluate(el => el === document.activeElement));
		assert.equal(await brief.inputValue(), long);
		assert.equal(await brief.evaluate(el => el.scrollTop), offset);
		await brief.fill(question);
		await settings.click();
		await field("Task type").selectOption("planning");
		await field("Workflow").selectOption("field.open@1");
		assert.match(await page.locator(".workflow-info").innerText(), /Files optional/);
		await back();
		await submit.click();
		if (!before) await button("Execution details").click();
		await page.getByText(/Up to 4 initial/).waitFor();
		await back();
		await settings.click();
		await field("Workflow").selectOption("lab.research-brief@3");
		assert.match(await page.locator(".workflow-info").innerText(), /At least 2 files required/);
		await back();
		await page.getByText("Attach 2 more files.").waitFor();
		await capture("workflow-direct");
		assert.ok(await submit.isDisabled());
		await button("Attach files").click();
		await button(/Preview Field report/).waitFor();
		await brief.fill("   ");
		await page.getByText("Enter a question or task prompt.").waitFor();
		assert.ok(await submit.isDisabled());
		await brief.fill(question);
		await submit.click();
		if (!before) await button("Execution details").click();
		await page.getByText(/Up to 4 initial/).waitFor();
		const checked = await page.evaluate(() => window.launchLab.checks.at(-1));
		assert.equal(checked.workflowRef, "lab.research-brief@3");
		assert.equal(checked.fileCount, 2);
		assert.equal(checked.promptProvided, true);
		await back();
		await button(/Remove Crossings.csv/).click();
		await page.getByText("Attach 1 more file.").waitFor();
		assert.ok(await submit.isDisabled());
		await button(/Remove Field report/).click();
		await settings.click();
		await field("Workflow").selectOption("field.documents@2");
		await back();
		assert.ok(await submit.isDisabled());
		await page.getByText("Attach 1 more file.").waitFor();
		await button(/^Fix Attachments/).click();
		assert.ok(await button("Attach files").evaluate(el => document.activeElement === el));
	} else {
		await field("Title · optional").fill("Compare creek crossings");
		await field("Task type").selectOption("planning");
		await field("Workflow").selectOption("field.documents@2");
	}
	await button("Attach files").click();
	await button(/Remove Crossings.csv/).click();
	await button(/Preview Field report/).waitFor();
	await brief.focus();
	await brief.press("Home");
	await brief.press("Shift+ArrowRight");
	for (const [width, height] of [[351, 758], [692, 716], [692, 457]]) {
		const ime = height === 457;
		await page.setViewportSize({ width, height });
		await page.evaluate(() => document.fonts.ready.then(() => true));
		await metrics(ime);
		const visible = await brief.evaluate(el => {
			let { left, right, top, bottom } = el.getBoundingClientRect();
			top = Math.max(top, 0);
			bottom = Math.min(bottom, innerHeight);
			for (let parent = el.parentElement; parent && !parent.matches("dialog, .frame"); parent = parent.parentElement) {
				if (getComputedStyle(parent).overflowY === "visible") continue;
				const r = parent.getBoundingClientRect();
				top = Math.max(top, r.top);
				bottom = Math.min(bottom, r.bottom);
			}
			const edges = [left + 3, right - 3].every(x => [top + 3, bottom - 3].every(y => document.elementFromPoint(x, y) === el));
			return { height: Math.round(bottom - top), width: Math.round(right - left), edges };
		});
		console.log(width, height, "visible task Brief", visible);
		await capture("task-" + (before ? "before-" : "after-") + (ime ? "ime" : width));
		if (!before) {
			assert.ok(visible.edges && visible.height >= (ime ? 96 : .4 * height));
			assert.equal(await page.getByLabel("Execution settings").isVisible(), false);
			assert.ok(await settings.isVisible() && visible.width > width * .8);
			assert.ok(await brief.evaluate(el => document.activeElement === el && el.selectionEnd === el.selectionStart + 1));
		}
	}
	if (!before) {
		await button("More").click();
		await button("Expand brief").click();
		for (const [width, height] of [[692, 716], [320, 275]]) {
			await page.setViewportSize({ width, height });
			await metrics(height === 275);
			assert.ok((await brief.boundingBox()).width >= width - 40);
			assert.ok((await brief.boundingBox()).height > height * .65);
			assert.equal(await settings.count(), 0);
			if (height === 275) await brief.fill((question + "\n").repeat(50));
			await brief.press("Control+End");
			await brief.press("Enter");
			await brief.pressSequentially("Check access.");
			assert.ok((await brief.inputValue()).endsWith("Check access."));
			if (height === 275) {
				assert.ok(await brief.evaluate(el => el.scrollTop > 0 && el.selectionEnd === el.value.length));
				await button("Done").click({ trial: true });
			}
			await capture("task-focus-" + width);
			await brief.fill(question);
		}
		await back();
		await page.setViewportSize({ width: 692, height: 716 });
		for (const vertical of [true, false]) {
			const hinge = { vertical, start: 336, end: 356 };
			await metrics(false, hinge);
			for (const target of [brief, settings, submit, button("More")]) {
				const { x, y, width, height } = await target.boundingBox();
				assert.ok(vertical ? x >= hinge.end || x + width <= hinge.start : y >= hinge.end || y + height <= hinge.start);
			}
		}
		await brief.press("Home");
		await brief.press("Shift+ArrowRight");
		assert.deepEqual(await writes(), []);
	}
	await metrics(false);
	await unfold();
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.5, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.setViewportSize({ width: 390, height: 445 });
	assert.ok(await brief.evaluate(el => document.activeElement === el && el.selectionEnd === el.selectionStart + 1));
	await capture(before ? "task-before-scale" : "task-after-scale");
	assert.ok(await submit.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
	await page.reload();
	await button(/Preview Field report/).waitFor();
	assert.equal(await brief.inputValue(), question);
	assert.ok(await brief.evaluate(el => document.activeElement === el && el.selectionEnd === el.selectionStart + 1));
	await cover();
	// Add the second file again through the same picker for the upload/retry checks.
	await button(/Remove Field report/).click();
	await button("Attach files").click();
	await button(/Preview Crossings.csv/).waitFor();
	if (!before) await settings.click();
	await field("Task group").selectOption("map");
	await field("Expected output").selectOption("artifact");
	if (!before) await agent.click();
	await field("Model").selectOption("stream");
	await field("Effort").selectOption("medium");
	await field("Max cost · USD").fill("24");
	await button(/^Approval policy.*Project default/).tap();
	await page.getByRole("radio", { name: /^Ask for approval/ }).tap();
	await button(/^Approval policy.*Ask for approval/).waitFor();
	await field("Max cost · USD").evaluate(el => el.scrollIntoView({ block: "center" }));
	await capture(before ? "task-before-settings" : "settings-cover");
	await page.evaluate(() => {
		const lab = window.launchLab;
		lab.workflows.push({ ...lab.workflows[1], ref: "field.documents@3" });
		lab.worker = "claude-code";
	});
	await pull(page, "settings");
	if (!before) await page.getByRole("dialog", { name: "Settings", exact: true }).getByRole("button", { name: /^Planning/ }).click();
	await page.waitForFunction(() => document.querySelector('option[value="field.documents@3"]'));
	assert.equal(await field("Workflow").inputValue(), "field.documents@2");
	if (!before) await agent.click();
	await field("Lead agent").selectOption("codex");
	await field("Model").selectOption("stream");
	await field("Effort").selectOption("medium");
	if (!before) await back();
	await submit.click();
	if (!before) await button("Execution details").click();
	await page.getByText(/Up to 4 initial/).waitFor();
	await page.getByText("$60 USD · Shared").waitFor();
	await capture(before ? "task-before-review" : "review-cover");
	if (before) {
		await back();
		await back();
		await unfold();
		await drawer(button);
		await button("Published workflows").click();
		await button("Use field.design@2").waitFor();
		await capture("task-before-published");
		return;
	}
	assert.equal(await page.getByLabel("Brief to send").innerText(), question);
	await page.getByRole("dialog", { name: "Start this task?" }).getByRole("button", { name: /Preview Field report/ }).click();
	await page.getByRole("dialog", { name: /Field report.md/ }).waitFor();
	await back();
	await start.waitFor();
	await unfold();
	await capture("review-expanded");
	await back();
	assert.deepEqual(await writes(), []);
	await page.evaluate(() => { window.launchLab.fail = "upload"; });
	await submit.click();
	await start.click();
	await page.getByText(/No receipt yet/).waitFor();
	await page.evaluate(() => { window.launchLab.fail = "receipt"; });
	await button("Review retry").click();
	await page.locator("dialog button:enabled", { hasText: "Retry identical request" }).waitFor();
	await retryTask.evaluate(el => { el.click(); el.click(); });
	// The preflight lookup itself failed. No retry may pass it.
	await button("Check original receipt").waitFor();
	assert.equal((await writes()).length, 1);
	await page.evaluate(() => { window.launchLab.fail = ""; });
	await button("Check original receipt").click();
	await button("Review retry").click();
	await retryTask.click();
	await page.getByRole("textbox", { name: /^Message / }).waitFor();
	const [first, retry] = await writes();
	assert.deepEqual(first, retry);
	assert.deepEqual(first.ids, ["one", "two"]);
	assert.equal(first.scope.project, "lab-0");
	assert.deepEqual(first.body, { approvalMode: "accept-edits", expectedApprovalMode: "accept-edits", prompt: question, taskType: "planning", expectedLaunchKey: "claude-code".repeat(8),
		harness: "codex", useMemories: true, expectedMemoryKey: "c".repeat(64), displayName: "Compare creek crossings", requestedOutput: "artifact", model: "stream",
		effort: "medium", accountId: "survey", maxCostUsd: 24, taskGroup: { group: { id: "map", revision: 1 } },
		workflowRef: "field.documents@2", workflowReaderKey: "b".repeat(64), clientRequestId: first.body.clientRequestId });
	await cover();
	await drawer(button);
	await button("Published workflows").click();
	await button("Use field.design@2").waitFor();
	await unfold();
	await capture("published-expanded");
	await cover();
	// With two versions listed, remove the chosen one during review. The exact
	// draft remains reachable independent of the newer and ordinary drafts.
	await button("Use field.documents@2").click();
	assert.equal(await brief.inputValue(), "");
	await brief.fill(question);
	await button("Attach files").click();
	await submit.click();
	await start.waitFor();
	await page.evaluate(() => window.launchLab.workflows.splice(1, 1));
	await start.click();
	await button(/^Fix Workflow/).click();
	assert.ok(await field("Workflow").evaluate(el => document.activeElement === el && el.selectedOptions[0].disabled));
	assert.equal(await field("Workflow").inputValue(), "field.documents@2");
	await back();
	await capture("task-vanished");
	await back();
	await button("Continue phone draft · field.documents@2").click();
	assert.equal(await brief.inputValue(), question);
	await button(/Preview Field report/).waitFor();
	assert.ok(await submit.isDisabled());
	await back();
	await button("Use field.documents@3").click();
	assert.equal(await brief.inputValue(), "");
	assert.match(await settings.getAttribute("aria-description"), /field.documents@3/);
	await back();
	await button("Use field.design@2").click();
	await brief.fill("Design and implement a crossing alert.");
	await settings.tap();
	await button(/^Review Auto Review/).tap();
	await page.getByText(/project worker permissions/).waitFor();
	await button(/^Primary reviewer/).tap();
	assert.equal(await page.getByRole("switch", { name: "Use memories" }).count(), 0);
	assert.equal(await button(/^Approval policy · Primary reviewer/).count(), 0);
	await capture("task-workflow-reviewers");
	await page.getByRole("switch", { name: "Auto Merge PRs" }).tap();
	await back();
	await tapDuringRefresh(page, submit, ["getTaskLaunch"]);
	const consent = page.getByRole("checkbox");
	await consent.waitFor();
	await page.getByText(/project worker permissions/).waitFor();
	assert.ok(await start.isDisabled());
	await consent.check();
	await page.evaluate(() => window.launchLab.reviewers.reverse());
	await start.click();
	await button("Execution details").click();
	await page.locator(".execution-details").getByText("Claude Code", { exact: false }).first().waitFor();
	assert.match(await page.locator(".execution-details").innerText(), /Primary reviewer\s*Claude/);
	assert.ok(!await consent.isChecked() && await start.isDisabled());
	assert.equal((await writes()).length, 2);
	await consent.check();
	await page.evaluate(() => { window.launchLab.login = "new-review"; });
	await start.click();
	await page.getByText(/Use @new-review/).waitFor();
	assert.equal(await consent.isChecked(), false);
	assert.ok(await start.isDisabled());
	await consent.check();
	await page.locator(".publisher").scrollIntoViewIfNeeded();
	await capture("publisher-cover");
	await page.evaluate(() => { window.launchLab.fail = "receipt"; });
	await page.locator("dialog button:enabled", { hasText: "Start task" }).waitFor();
	await tapDuringRefresh(page, start, ["previewWorkflow"], "ensureAgentReadiness", "");
	await button("Check original receipt").waitFor();
	const sent = await writes();
	assert.equal(sent.length, 3);
	assert.equal(sent[2].scope.draft, "published-field.design@2");
	assert.equal(sent[2].body.harness, "claude-code");
	assert.equal(sent[2].body.useMemories, false);
	assert.ok(!("expectedMemoryKey" in sent[2].body));
	assert.equal(sent[2].body.autoMerge, true);
	assert.ok(!("autoReview" in sent[2].body));
	assert.equal(sent[2].body.workflowRef, "field.design@2");
	assert.deepEqual(sent[2].body.workflowPublisher, { id: 14, login: "new-review" });
	assert.equal(sent[2].body.workflowPanelKey, "panel");
	assert.ok(!await page.evaluate(() => sessionStorage.getItem("view").includes("new-review")));
	await page.reload();
	await page.getByRole("textbox", { name: /^Message / }).waitFor();
	assert.deepEqual(await writes(), []);
	const created = await page.evaluate(() => JSON.parse(sessionStorage.launches));
	assert.equal(created.filter(id => id === sent[2].body.clientRequestId).length, 1);
	await back();
	assert.equal(await brief.count(), 0);
	console.log("Direct Chat launch, inherited model, Terminal receipt recovery, pinned research, removed version, changed reviewers and publisher, single creation after lost receipt, upload retry, Back and recreation passed");
}

export async function checkMemories({ page, button, before, capture, back, metrics }) {
	const resize = async (width, height, ime = false) => {
		await page.setViewportSize({ width, height });
		await metrics(ime);
	};
	const shot = name => capture("memories-" + (before ? "before-" : "after-") + name);
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const settings = button(before ? "Settings" : /^Settings · /);
	const sheet = page.getByRole("dialog", { name: "Settings", exact: true });
	const toggle = page.getByRole("switch", { name: "Use memories" });
	const submit = button("Review & start");
	const lead = page.getByLabel("Lead agent", { exact: true });
	const openAgent = async () => {
		await settings.tap();
		await sheet.getByRole("button", { name: /Unlimited/ }).tap();
	};
	const check = async enabled => {
		await toggle.scrollIntoViewIfNeeded();
		assert.equal(await toggle.getAttribute("aria-checked"), String(enabled));
		const box = await toggle.boundingBox();
		assert.ok(box.width >= 48 && box.height >= 48 && box.x >= 0);
		return box;
	};
	await resize(351, 758);
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button(/River Atlas/).tap();
	await button("New task").tap();
	const question = "Compare the two creek crossings.";
	await brief.tap();
	await brief.pressSequentially(question);
	await submit.tap({ trial: true });
	await shot("cover");
	if (!before) assert.match(await settings.getAttribute("aria-description"), /Memories On/);
	await openAgent();
	await lead.waitFor();
	if (!before) await check(true);
	await shot("settings");
	await back();
	await resize(692, 716);
	if (!before) {
		await openAgent();
		const box = await check(true);
		console.log("Unfolded memory switch", box.width, box.height);
		await back();
	}
	await shot("inner");
	await submit.tap();
	await page.getByText(before ? "Permissions" : "Approval policy", { exact: true }).scrollIntoViewIfNeeded();
	if (!before) await page.getByText("On · Host memories").waitFor();
	await shot("review");
	await back();
	if (before) return;

	await openAgent();
	await toggle.tap();
	await check(false);
	await back();
	await brief.tap();
	await brief.press("End");
	await brief.press("Shift+ArrowLeft");
	for (const [w, h] of [[692, 457], [351, 425], [351, 758]]) {
		await resize(w, h, h < 500);
		assert.ok(await brief.evaluate(el => el === document.activeElement && el.selectionEnd === el.selectionStart + 1));
		assert.equal(await brief.inputValue(), question);
		assert.match(await settings.getAttribute("aria-description"), /Memories Off/);
	}
	await button("Attach files").tap();
	await button(/Preview Field report/).waitFor();
	await page.reload();
	await button(/Preview Field report/).waitFor();
	assert.equal(await brief.inputValue(), question);
	assert.match(await settings.getAttribute("aria-description"), /Memories Off/);
	await openAgent();
	await check(false);
	await toggle.press("Space");
	await check(true);
	await lead.selectOption("claude-code");
	await sheet.getByText("Claude Code uses its own memories.", { exact: true }).waitFor();
	await check(true);
	await back();
	assert.ok(await submit.isDisabled());
	await button(/^Fix Agent/).tap();
	assert.ok(await toggle.evaluate(el => document.activeElement === el));
	await shot("unsupported");
	await toggle.tap();
	await check(false);
	assert.ok(await toggle.isDisabled());
	await lead.selectOption("codex");
	await sheet.getByText("Host memories", { exact: true }).waitFor();
	await check(false);
	await back();
	await back();
	const switchProject = async name => {
		await drawer(button);
		await button(/Switch project or host/).tap();
		await button(name).tap();
	};
	await switchProject("Project 1");
	await button("New task").tap();
	await submit.waitFor();
	assert.match(await settings.getAttribute("aria-description"), /Memories On/);
	assert.equal(await brief.inputValue(), "");
	await back();
	await switchProject(/River Atlas/);
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await drawer(button);
	await button("Tasks").tap();
	await button("New task").tap();
	assert.equal(await brief.inputValue(), question);
	assert.match(await settings.getAttribute("aria-description"), /Memories Off/);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.5, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.setViewportSize({ width: 351, height: 425 });
	await openAgent();
	await lead.hover();
	await page.mouse.wheel(0, 340);
	const box = await check(false);
	console.log("Large type memory switch", box.width, box.height);
	await shot("large-light");
	await toggle.tap();
	await back();
	await resize(351, 758);
	await submit.tap();
	await page.getByText("On · Host memories").waitFor();
	await page.evaluate(() => { window.launchLab.memories = { status: "unavailable", source: "project" }; });
	await button("Start task").tap();
	await button(/^Fix Use memories/).tap();
	assert.equal(await page.evaluate(() => window.launchLab.writes.length), 0);
	await sheet.getByText("Project memories are unavailable.", { exact: true }).waitFor();
	await toggle.tap();
	await back();
	assert.equal(await brief.inputValue(), question);
	await submit.tap();
	await page.getByText("Off · Project memories are unavailable.").waitFor();
	await button("Start task").tap();
	await page.getByRole("textbox", { name: /^Message / }).waitFor();
	const [sent] = await page.evaluate(() => window.launchLab.writes);
	assert.equal(sent.body.useMemories, false);
	assert.ok(!("expectedMemoryKey" in sent.body));
	assert.equal(sent.body.prompt, question);
	assert.deepEqual(sent.ids, ["one", "two"]);
	console.log("Memory default, opt-out, fold, files, recreation, worker change, unavailable review and explicit Off passed");
}

async function checkAutomation({ page, button, back, before, metrics, capture }) {
	const resize = async (width, height) => {
		await page.setViewportSize({ width, height });
		await metrics(height < 500);
	};
	const sheet = page.getByRole("dialog", { name: "Settings", exact: true });
	const review = sheet.getByRole("button", { name: /^Review/ });
	const both = async (r, m) => {
		for (const [name, checked] of [["Auto Review", r], ["Auto Merge PRs", m]]) {
			const control = page.getByRole("switch", { name, checked });
			await control.waitFor();
			const box = await control.boundingBox();
			assert.ok(box.width >= 48 && box.height >= 48);
		}
	};
	const captureBoth = async (name, target) => {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await resize(width, height);
			await target.evaluate(el => el.scrollIntoView({ block: "center" }));
			assert.ok(await page.locator("dialog[open] .sheet-body").evaluateAll(nodes =>
				nodes.every(node => node.scrollWidth <= node.clientWidth + 1)));
			await capture("automation-" + (before ? "before-" : "after-") + name + "-" + width);
		}
		await resize(351, 758);
	};
	await resize(351, 758);
	await page.emulateMedia({ reducedMotion: "reduce" });
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const prompt = "Add a flood alert to the trail map.";
	for (const [r, m] of [[false, true], [true, false], [true, true], [false, false]]) {
		await page.evaluate(value => { window.launchLab.autoReview = value; }, !r);
		if (!before) await button("New task").tap();
		assert.equal(await brief.inputValue(), "");
		await brief.fill(prompt);
		await button(before ? "Settings" : /^Settings · /).tap();
		if (!r && m) {
			const agent = sheet.getByRole("button", { name: /Unlimited/ });
			await agent.tap();
			const trigger = button(/^Approval policy/);
			await page.getByLabel("Effort", { exact: true }).evaluate(el => el.scrollIntoView({ block: "center" }));
			await capture("ux44-agent-" + (before ? "before" : "after"));
			if (!before) {
				await trigger.tap();
				const inherit = page.getByRole("radio", { name: /^Project default · Approve for me/ });
				assert.ok(await inherit.isChecked());
				const choices = page.getByRole("radio");
				assert.equal(await choices.count(), 5);
				for (const [w,h] of [[351,758],[692,716],[351,338]]) {
					await resize(w,h);
					assert.ok(await inherit.isChecked());
					assert.ok(await choices.evaluateAll(els => els.every(el => el.offsetHeight >= 48)));
					if (h === 338) await choices.last().scrollIntoViewIfNeeded();
					await capture("ux44-picker-" + w + "-" + h);
				}
				await back();
				assert.ok(await trigger.evaluate(el => document.activeElement === el));
				await resize(351,758);
				await trigger.tap();
				await page.getByRole("radio", { name: /^Ask for approval/ }).tap();
				await button(/^Approval policy.*Ask for approval/).waitFor();
				const defaults = permissions => page.evaluate(value => {
					window.launchLab.permissions = value;
					window.ordered("lab-0", "", "session_updated");
				}, permissions);
				await defaults("bypass-permissions");
				await trigger.tap();
				assert.equal(await page.getByRole("switch", { name: "Remember for this project" }).count(), 0);
				const updated = page.getByRole("radio", { name: /^Project default · Bypass permissions/ });
				await updated.waitFor();
				assert.ok(await page.getByRole("radio", { name: /^Ask for approval/ }).isChecked());
				await updated.tap();
				await button(/^Approval policy.*Project default · Bypass permissions/).waitFor();
				await defaults("auto");
				await button(/^Approval policy.*Project default · Approve for me/).waitFor();
				await button(/^Approval policy.*Project default/).waitFor();
			}
		}
		await review.tap();
		if (!before) {
			await both(!r, false);
			await page.getByText("Project default · " + (r ? "Off" : "On"), { exact: true }).waitFor();
			const toggle = page.getByRole("switch", { name: "Auto Review" });
			if (!r && m) {
				await captureBoth("default", review);
				await tapDuringRefresh(page, toggle, ["getTaskLaunch"]);
			} else await toggle.tap();
			if (m) await page.getByRole("switch", { name: "Auto Merge PRs" }).tap();
			await both(r, m);
			if (r && m) {
				await sheet.getByRole("button", { name: /^Primary reviewer/ }).tap();
				const model = sheet.getByLabel("Primary reviewer model", { exact: true });
				await model.selectOption("stream");
				await sheet.getByLabel("Primary reviewer effort", { exact: true }).selectOption("medium");
				await captureBoth("reviewers", model);
			}
		}
		if (!r && m) await captureBoth("review", review);
		await back();
		if (!r && m) {
			await button("Attach files").tap();
			await button(/Preview Field report/).waitFor();
			await brief.focus();
			await resize(692, 457);
			assert.equal(await brief.inputValue(), prompt);
			await resize(692, 716);
			await capture("automation-" + (before ? "before" : "after") + "-pane");
			if (!before) {
				const notices = page.locator(".editor-notices");
				const review = button("Review & start");
				const bounds = await review.boundingBox();
				await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
				await page.getByText(/Reconnecting · Drafts only/).waitFor();
				assert.equal(await notices.locator(":scope > *").count(), 0);
				assert.ok(await review.isDisabled());
				assert.deepEqual(await review.boundingBox(), bounds);
				await page.evaluate(() => {
					window.holdNext("listProjects");
					window.holdNext("listChatPermissionModes");
					window.dispatchEvent(new Event("ao-network"));
				});
				await page.waitForFunction(() => window.held.has("listProjects"));
				await button("Attach files").tap({ trial: true });
				assert.ok(await review.isDisabled());
				assert.deepEqual(await review.boundingBox(), bounds);
				assert.equal(await notices.locator(":scope > *").count(), 0);
				await capture("task-reconnecting");
				await page.evaluate(() => window.held.get("listProjects")());
				await page.locator(".editor .bar").getByRole("status").filter({ hasText: /Checking approval policy/ }).waitFor();
				assert.equal(await notices.locator(":scope > *").count(), 0);
				assert.ok(await review.isDisabled());
				assert.deepEqual(await review.boundingBox(), bounds);
				await capture("task-checking-policy");
				await page.evaluate(() => window.held.get("listChatPermissionModes")());
				await review.tap({ trial: true });
				assert.deepEqual(await review.boundingBox(), bounds);
				assert.equal(await notices.locator(":scope > *").count(), 0);
			}
			await page.reload();
			await button(/Preview Field report/).waitFor();
			assert.equal(await brief.inputValue(), prompt);
			await resize(351, 758);
		}
		await button("Review & start").tap();
		const summary = before ? page.locator(".launch-summary strong").filter({ hasText: "Auto Review" }) : page.locator(".review-automation");
		await summary.waitFor();
		await button("Start task").tap({ trial: true });
		if (!r && m) {
			await captureBoth("confirm", summary);
			await captureBoth("policy", page.locator(".launch-summary dt").filter({ hasText: before ? "Permissions" : "Approval policy" }));
		}
		if (before) return;
		assert.deepEqual(await summary.locator("dt, dd").allTextContents(), ["Auto Review", r ? "On" : "Off", "Auto Merge", m ? "On" : "Off"]);
		await button("Start task").tap();
		await page.getByRole("textbox", { name: /^Message / }).waitFor();
		const { sent, preview, choice } = await page.evaluate(() => {
			const { writes, checks, automation } = window.launchLab;
			const sent = writes.at(-1);
			return { sent, preview: checks.at(-1), choice: automation.find(c => c.key === sent.body.expectedLaunchKey) };
		});
		assert.ok(!("approvalMode" in sent.body));
		assert.equal(sent.body.expectedApprovalMode, "auto");
		assert.equal(sent.body.autoReview, r);
		assert.equal(sent.body.autoMerge, m);
		assert.equal(choice.autoReview, r);
		assert.equal(choice.autoMerge, m);
		const reviewers = r && m ? [
			{ harness: "codex", agentConfig: { model: "stream", effort: "medium" } }, { harness: "claude-code", agentConfig: {} },
		] : undefined;
		assert.deepEqual(sent.body.reviewers, reviewers);
		assert.deepEqual(preview.direct, { autoReview: r, autoMerge: m, ...(reviewers && { reviewers }) });
		assert.ok(!("queue" in preview));
		if (!r && m) assert.deepEqual(sent.ids, ["one", "two"]);
		await button("More").tap();
		await button("Task settings").tap();
		await both(r, m);
		await back();
		await back();
	}
	assert.equal(await page.evaluate(() => window.launchLab.writes.length), 4);
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => op.startsWith("set"))), []);
	await page.evaluate(() => { window.launchLab.writes = []; });
	await resize(390, 810);
	console.log("Four direct policies verified in both launch and task settings before tracking a PR");
}
