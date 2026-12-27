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
	const reviewers = [{ harness: "codex" }, { harness: "claude-code" }];
	const agents = reviewers.map(({ harness }) => ({ id: harness, installation: { state: "installed" },
		authentication: { state: "authorized" }, effectiveReadiness: "ready" }));
	window.launchLab = { workflows, login: "field-review", worker: "codex", writes: [], checks: [], fail: "" };
	window.launchReply = (op, args, tasks, reply) => {
		const lab = window.launchLab;
		const finish = body => { reply({ status: 200, body }); return true; };
		if (op === "listTaskGroupCosts") return finish({ projectId: "lab-0", groups: [{ groupId: "map", maxCostUsd: 60 }] });
		if (op === "getTaskTypes") return finish({ types: ["planning", "implementation", "pr_review"].map(type => ({ type })) });
		if (op === "getAgentReadiness" || op === "ensureAgentReadiness") return finish({ agents });
		if (op === "getTaskLaunch") return finish({ chatHarnesses: agents.map(a => a.id), outputs: ["plan", "artifact"],
			defaults: { worker: args.worker || lab.worker, defaultWorker: lab.worker, projectId: "lab-0", key: lab.worker.repeat(8),
				config: { permissions: "auto", model: lab.alias }, reviewers, autoReview: true } });
		if (op === "getAgentModels") return finish({ agentId: args.agent, customModelEntry: "direct", models: lab.alias ? [] : [
			{ id: "atlas", label: "Atlas", isDefault: true, efforts: ["low", "high"] },
			{ id: "stream", label: "Stream", efforts: ["low", "medium"] },
		].filter(model => model.id !== lab.unavailableModel) });
		if (op === "listAgentAccounts") return finish({ accounts: [{ id: "survey", provider: "codex",
			default: true, email: "survey@example.invalid", signedIn: true }] });
		if (op === "getWorkflowCatalogue") return finish({ definitions: workflows, launchChecks: true, launchInputs: true });
		if (op === "previewWorkflow") {
			lab.checks.push(args);
			const definition = workflows.find(w => w.ref === args.workflowRef);
			return finish({ definition, readerKey: lab.readerKey ?? "b".repeat(64), digest: definition.ref, readers: [{ role: "Reader", harness: "codex", model: "Atlas" }],
				maxTurns: 4, ...(args.taskType === "implementation" && { panel: { active: true, matches: true, key: "panel", reviewers },
					workflowPublisher: { id: 14, login: lab.login }, humanSteps: ["approve-design"] }) });
		}
		if (op === "spawnSession") {
			lab.writes.push(args);
			if (lab.fail === "incomplete") {
				sessionStorage.setItem("incomplete", args.body.clientRequestId);
				reply({ status: 409, body: { code: "CLIENT_REQUEST_INCOMPLETE" } });
				return true;
			}
			const row = { ...tasks[0], id: lab.alias ? "lab-alias" : "lab-task", model: lab.alias || args.body.model, displayName: args.body.displayName || "Plan survey",
				taskType: args.body.taskType, workflowRef: args.body.workflowRef, status: "working" };
			if (lab.fail !== "upload") {
				tasks.unshift(row);
				sessionStorage.setItem("created", JSON.stringify({ row, id: args.body.clientRequestId }));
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

export async function checkLaunch({ page, button, before, capture, back, cover, unfold }) {
	const field = name => page.getByLabel(name, { exact: true });
	const brief = page.getByRole("textbox", { name: "Brief", exact: true });
	const submit = button("Review & start");
	const start = button("Start task");
	const writes = () => page.evaluate(() => window.launchLab.writes);
	const question = "Compare the two creek crossings and recommend a route for the field team.";
	await button(/River Atlas/).click();
	if (!before) {
		// Desktop changes the committed worker's interface while the phone is offline.
		await page.evaluate(() => Object.assign(window.launchLab, { alias: "gateway/field", fail: "receipt" }));
		await button("New task").click();
		await brief.fill("Assess flood risks along the route.");
		await submit.click();
		await page.getByText("gateway/field · Default effort").waitFor();
		await capture("gateway-review");
		await start.click();
		await button("Check original receipt").waitFor();
		const sent = await writes();
		assert.equal(sent.length, 1);
		assert.ok(!("model" in sent[0].body));
		await page.evaluate(() => {
			const saved = JSON.parse(sessionStorage.getItem("created"));
			saved.row.mode = "tui";
			sessionStorage.setItem("created", JSON.stringify(saved));
		});
		await page.reload();
		await page.getByText("Terminal", { exact: true }).waitFor();
		await page.getByText(/lab-alias ·/).waitFor();
		assert.deepEqual(await writes(), []);
		assert.ok(!await page.evaluate(() => sessionStorage.getItem("view").includes("intentId")));
		await capture("recovered-summary");
		await back();
	}
	await button("New task").click();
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
		await field("Task type").selectOption("planning");
		await field("Workflow").selectOption("field.open@1");
		await submit.click();
		await page.getByText(/Up to 4 initial/).waitFor();
		await back();
		await field("Workflow").selectOption("field.documents@2");
		assert.ok(await submit.isDisabled());
		await page.getByText("Attach 1 more file.").waitFor();
	} else await page.getByRole("combobox", { name: /Task type/ }).selectOption("planning");
	await button("Attach files").click();
	await button(/Preview Field report/).waitFor();
	await brief.focus();
	await brief.press("Home");
	await brief.press("Shift+ArrowRight");
	await capture(before ? "before-cover" : "new-task-cover");
	await unfold();
	await capture(before ? "before-expanded" : "new-task-expanded");
	if (before) return;
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.5, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.setViewportSize({ width: 390, height: 445 });
	assert.ok(await brief.evaluate(el => document.activeElement === el && el.selectionEnd === el.selectionStart + 1));
	assert.ok(await submit.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight));
	await page.reload();
	await button(/Preview Field report/).waitFor();
	assert.equal(await brief.inputValue(), question);
	assert.ok(await brief.evaluate(el => document.activeElement === el && el.selectionEnd === el.selectionStart + 1));
	await cover();
	await field("Task group").selectOption("map");
	await field("Expected output").selectOption("artifact");
	await field("Model").selectOption("stream");
	await field("Effort").selectOption("medium");
	await field("Max cost · USD").fill("24");
	await field("Max cost · USD").evaluate(el => el.scrollIntoView({ block: "center" }));
	await capture("settings-cover");
	await page.evaluate(() => {
		const lab = window.launchLab;
		lab.workflows.push({ ...lab.workflows[1], ref: "field.documents@3" });
		lab.worker = "claude-code";
	});
	await button("Refresh settings").click();
	await page.waitForFunction(() => document.querySelector('option[value="field.documents@3"]'));
	assert.equal(await field("Workflow").inputValue(), "field.documents@2");
	await field("Lead agent").selectOption("codex");
	await field("Model").selectOption("stream");
	await field("Effort").selectOption("medium");
	await submit.click();
	await page.getByText(/Up to 4 initial/).waitFor();
	await page.getByText("$60 USD · Shared").waitFor();
	await capture("review-cover");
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
	await page.locator("dialog button:enabled", { hasText: "Start task" }).waitFor();
	await start.evaluate(el => { el.click(); el.click(); });
	// The preflight lookup itself failed. No retry may pass it.
	await button("Check original receipt").waitFor();
	assert.equal((await writes()).length, 1);
	await page.evaluate(() => { window.launchLab.fail = ""; });
	await button("Check original receipt").click();
	await button("Review retry").click();
	await start.click();
	await page.getByRole("textbox", { name: /^Message / }).waitFor();
	const [first, retry] = await writes();
	assert.deepEqual(first, retry);
	assert.deepEqual(first.ids, ["one", "two"]);
	assert.equal(first.scope.project, "lab-0");
	assert.deepEqual(first.body, { prompt: question, taskType: "planning", expectedLaunchKey: "claude-code".repeat(8),
		harness: "codex", displayName: "Compare creek crossings", requestedOutput: "artifact", model: "stream",
		effort: "medium", accountId: "survey", maxCostUsd: 24, taskGroup: { group: { id: "map", revision: 1 } },
		workflowRef: "field.documents@2", workflowReaderKey: "b".repeat(64), clientRequestId: first.body.clientRequestId });
	await cover();
	await button("Menu").click();
	await button("Published workflows").click();
	await button("Use field.design@2").waitFor();
	await unfold();
	await capture("published-expanded");
	await cover();
	await button("Use field.design@2").click();
	await brief.fill("Design and implement a crossing alert.");
	await submit.click();
	const consent = page.getByRole("checkbox");
	await consent.waitFor();
	assert.ok(await start.isDisabled());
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
	await start.evaluate(el => { el.click(); el.click(); });
	await button("Check original receipt").waitFor();
	const sent = await writes();
	assert.equal(sent.length, 3);
	assert.deepEqual(sent[2].body.workflowPublisher, { id: 14, login: "new-review" });
	assert.equal(sent[2].body.workflowPanelKey, "panel");
	assert.ok(!await page.evaluate(() => sessionStorage.getItem("view").includes("new-review")));
	await page.reload();
	await page.getByRole("textbox", { name: /^Message / }).waitFor();
	assert.deepEqual(await writes(), []);
	await back();
	assert.equal(await brief.count(), 0);
	console.log("Direct Chat launch, inherited model, Terminal receipt recovery, pinned research, defaults, review consent, lost receipt, upload retry, Back and recreation passed");
}
