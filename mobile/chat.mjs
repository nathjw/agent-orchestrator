import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { coordinateTap, dispatchTouch, observeControl } from "./refresh.mjs";
import { checkChatEdge, checkJump, reach, settle } from "./screen-space.mjs";

// Installed in an isolated browser frame, with no real native or network calls.
export function chatHost(screens) {
	const messages = Array.from({ length: 180 }, (_, i) => ({
		createdAt: new Date(Date.UTC(2026, 0, 1, 7, i)).toISOString(),
		kind: "message", id: "m" + i, sequence: i + 1, role: i % 2 ? "assistant" : "user",
		origin: i % 2 ? "provider" : "human", text: i % 2 ?
			"Waypoint **" + i + "** follows the ridgeline. Keep the original track and verify the next footbridge." :
			"Please review section " + i + " of the track.", revision: 1,
	}));
	const settled = { id: "crossing", state: "completed", requestedAt: "2026-01-01T10:00:00Z" };
	messages.at(-4).text = "Which crossing is safest after rain?";
	messages.at(-3).turnId = settled.id;
	messages.at(-2).text = "Is the detour marked?";
	Object.assign(messages.at(-1), { turnId: "active", streaming: true, text: "Checking the signs…" });
	messages.at(-3).text = "The **northern footbridge** is open. The lower ford is still underwater.\n\n" +
		"```ts\nconst route = crossings.filter(point => point.status === 'open');\n```\n" +
		"[Read the field report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)";
	if (screens) messages.at(-3).text += "\n\n| Crossing | Revision | Status | Required |\n|---|---|---|---|\n| North | 9f8b45fa12345678 | Superseded | Indirectly |";
	const writes = [];
	let turn = { id: "active", providerTurnId: "provider", state: "running", requestedAt: "2026-01-01T10:01:00Z" };
	window.chatWrites = writes;
	window.finishTurn = () => {
		turn.state = "completed";
		messages.at(-1).streaming = false;
	};
	const waiting = [];
	function enqueue(id, text, extra) {
		const sequence = messages.length + 1;
		messages.push({ kind: "message", id, role: "user", origin: "human", revision: 1,
			sequence, text, turnId: id, ...extra });
		waiting.push({ id, state: "queued", requestedAt: turn.requestedAt, queuedPrompt: { messageId: id, sequence, revision: 1 } });
	}
	window.fromDesktop = () => {
		enqueue("desktop", "Include a photo of the sign.", { content: [{ type: "excerpt", text: "The ford is closed." },
			{ type: "image", name: "sign.jpg" }] });
		enqueue("later", "Check the map legend.", { promptFiles: [{ name: "Legend.pdf", mimeType: "application/pdf",
			identity: "attachment-" + "d".repeat(64) + ".pdf", token: "e".repeat(64), bytes: 23000,
			projectId: "lab-0", createdAt: "2026-11-01T08:00:00Z" }] });
		window.burstEvents();
	};
	window.inspectionUpdate = () => messages.push({ ...messages[1], id: "update", sequence: messages.length + 1,
		text: "Review in progress." });
	window.inspection = () => {
		const steps = Array.from({ length: 64 }, (_, i) => ({
			kind: "activity", activityKind: "command", id: "step" + i, sequence: messages.length + i + 1,
			createdAt: new Date(Date.UTC(2026, 0, 1, 10, 2, i)).toISOString(),
			status: "completed", summary: "Check waypoint " + i, detail: { output: "Crossing " + i + " is open." },
		}));
		steps[32].detail = { outputBytes: 65703, output: "N\n".repeat(500) + "…\nEnd of retained output" };
		const first = { ...messages[1], id: "long", sequence: steps.at(-1).sequence + 1,
			senderDisplayName: "Survey team · " + "Northern region ".repeat(6),
			text: "A full report follows.\n\n" + "The northern footbridge is marked and open. ".repeat(120) +
				"\n\n| Check | Revision | Status | Required |\n|---|---|---|---|\n| Android | `9f8b45fa123456789f8b45fa123456789f8b45fa` | Superseded | Indirectly |" };
		messages.push(...steps, first, { ...messages[1], id: "last", sequence: first.sequence + 1, text: "All checks accounted for." });
		window.burstEvents();
	};
	window.burst = () => {
		const last = messages.at(-1);
		for (let n = 0; n < 100; n++) {
			last.revision++;
			last.text += " " + n;
		}
		last.streaming = true;
	};
	const settings = { model: "atlas", reasoningEffort: "high", approvalMode: "auto" };
	window.policyWrites = [];
	window.projectWrites = [];
	window.projectPolicy = { projectId: "lab-0", name: "River Atlas", revision: "a".repeat(64) };
	window.modelWrites = [];
	window.chatReply = (op, args) => {
		if (op === "setProjectPermissions" || op === "forgetProjectPermissions") {
			window.projectWrites.push({ op, args });
			const save = op === "setProjectPermissions";
			window.projectPolicy = { projectId: "lab-0", name: "River Atlas", revision: (save ? "b" : "c").repeat(64),
				shared: save ? args.permissions : undefined };
			return {};
		}
		if (op === "listSessionConversationConfigOptions") return { options: [], approvalPolicy: {
			project: window.projectPolicy,
			sessionId: args.sessionId, harness: "codex", conversationId: "field", activeBranchId: window.testBranch, providerBusy: false,
			revision: "d".repeat(64), approvalMode: settings.approvalMode, approvalModes: ["default", "accept-edits", "auto", "bypass-permissions"],
		} };
		if (op === "setSessionConversationTurnSettings") {
			window.policyWrites.push(args);
			settings.approvalMode = args.body.approvalMode;
			return settings;
		}
		if (op === "getSessionConversationModelEffort" || op === "changeSessionConversationModelEffort") {
			if (args.body) {
				window.modelWrites.push(args);
				Object.assign(settings, args.body);
				if (window.dropAcknowledgement) return {};
			}
			return { conversationId: "field", revision: "a".repeat(64), ...settings, options: [], models: [
				{ id: "atlas", displayName: "Atlas", default: true, efforts: ["low", "high"] },
				{ id: "nimbus", displayName: "Nimbus", efforts: ["medium", "deep"] },
				{ id: "river", displayName: "River " + "long ".repeat(24) },
			] };
		}
		if (op === "getSessionConversation") {
			if (window.timePage) return window.timePage(args);
			if (window.stepPage) return window.stepPage(args);
			if (window.feedbackRows) return {
				sessionId: args.sessionId, conversationId: "feedback", mode: "chat", turns: [settled], controller: "ready",
				messages: window.feedbackRows.filter(m => m.kind === "message"), activities: window.feedbackRows.filter(m => m.kind === "activity"),
				oldestSequence: 1, latestSequence: window.feedbackRows.length, hasMoreBefore: false,
			};
			if (screens && args.sessionId === "river-197") return {
				sessionId: args.sessionId, conversationId: "export", mode: "chat", turns: [settled], controller: "ready",
				messages: messages.slice(167, 179), activities: window.completedSteps ? Array.from({ length: 4 }, (_, i) => ({
					kind: "activity", id: "export" + i, sequence: 180 + i, activityKind: "command", status: "completed",
					summary: "Read", detail: { command: "cat " + ["notes", "map", "route", "ford"][i] + ".md",
						output: "N\n".repeat(500) + "…\nEnd", outputBytes: 65703 },
				})) : [], oldestSequence: 168, latestSequence: window.completedSteps ? 183 : 179, hasMoreBefore: true,
			};
			const before = args.beforeSequence ? args.beforeSequence - 1 : messages.length;
			const page = messages.slice(Math.max(0, before - 12), before);
			return { sessionId: args.sessionId, conversationId: "field", activeBranchId: window.testBranch, mode: "chat", turns: [settled, turn, ...waiting],
				settings, capabilities: ["steer", "models"], controller: turn.state === "running" ? "busy" : "ready",
				messages: page.filter(m => m.kind === "message"), activities: page.filter(m => m.kind === "activity"),
				oldestSequence: page[0].sequence, latestSequence: messages.length,
				hasMoreBefore: page[0].sequence > 1 };
		}
		if (op === "stageSessionAttachments") {
			window.stagedReply = args.body;
			return { sessionId: args.scope.owner, paths: args.ids.map(id => ".ao/attachments/attachment-" + id + ".md"), bound: true };
		}
		writes.push({ op, args });
		if (op === "sendSessionConversationMessage") {
			if (screens || window.queueLab || window.testBranch) {
				if (turn.state === "completed") return { duplicate: false, state: "running", turnId: "new" };
				sessionStorage.sent = Number(sessionStorage.sent ?? 0) + 1;
				enqueue("queued", args.text, { clientMessageId: args.clientMessageId });
				return { duplicate: false, state: "queued", turnId: "queued" };
			}
			const quote = args.excerpts[0];
			const source = messages.find(m => m.id === quote.messageId);
			if (source.streaming || source.turnId !== settled.id || source.revision !== quote.revision ||
				!source.text.includes(quote.text)) throw new Error("Stale excerpt");
			if (messages.some(m => m.clientMessageId === args.clientMessageId)) return { duplicate: true };
			messages.push({ kind: "message", id: "accepted", role: "user", origin: "human", revision: 1,
				sequence: messages.length + 1, ...args });
			return { duplicate: false, state: "running" };
		}
		if (op === "promoteQueuedSessionConversationTurn") {
			const n = waiting.findIndex(t => t.id === args.turnId) + 1;
			if (!n || n !== args.body.prefix.length || args.body.prefix.some((p, i) => p.turnId !== waiting[i].id))
				throw new Error("Wrong prefix");
			waiting.splice(0, n);
			const source = messages.find(m => m.turnId === args.turnId);
			const activityId = "guide-" + source.id;
			messages[messages.indexOf(source)] = { kind: "activity", id: activityId, turnId: "active",
				activityKind: "system", status: "completed", sequence: source.sequence, revision: 1,
				summary: "Guidance", content: source.content, detail: { event: "steer", text: source.text, origin: "human", sourceTurnId: args.turnId } };
			return { sourceTurnId: args.turnId, activityId, providerTurnId: turn.providerTurnId };
		}
		if (op === "interruptSessionConversationTurn") {
			messages.at(-1).streaming = false;
			turn = { ...turn, state: "interrupted" };
			return {};
		}
		throw new Error("Unexpected write");
	};
}

async function checkModelEffort({ page, button, before, capture, back, editor }) {
	const resize = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500 });
		await settle(page);
	};
	const dialog = page.getByRole("dialog", { name: "Model & effort" });
	const model = dialog.getByRole("combobox", { name: "Model" });
	const effort = dialog.getByRole("combobox", { name: "Effort" });
	const menu = button(/^Model & effort/);
	const pane = page.getByRole("region", { name: "Conversation" });
	await resize(351, 758);
	await editor.press("End");
	await editor.press("Shift+ArrowLeft");
	const selection = () => editor.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]);
	const saved = await selection();
	await pane.hover();
	await page.mouse.wheel(0, -185);
	const jump = button("Jump to latest");
	await jump.waitFor();
	await settle(page);
	const top = await pane.evaluate(el => el.scrollTop);
	await button("More").tap();
	if (!before) await button(/Model & effort.*Atlas.*High/).waitFor();
	if (!before) await button(/Approval policy.*Approve for me/).waitFor();
	await capture("model-menu-" + (before ? "before" : "after"));
	if (before && process.argv.includes("--project-policy")) {
		await button(/Approval policy.*Approve for me/).tap();
		await capture("ux46-before-cover");
		await resize(692, 716);
		await capture("ux46-before-inner");
		await resize(351, 758);
		await back();
		await jump.tap();
		return;
	}
	if (before) { await back(); await jump.tap(); return; }
	const policy = page.getByRole("dialog", { name: "Approval policy" });
	await button(/Approval policy.*Approve for me/).tap();
	const radio = name => policy.getByRole("radio", { name });
	assert.ok(await radio(/^Approve for me/).isChecked());
	assert.ok(await button("Apply").isDisabled());
	const remember = policy.getByRole("switch", { name: "Remember for this project" });
	await remember.waitFor();
	assert.ok(!await remember.isChecked());
	assert.ok((await remember.boundingBox()).height >= 48);
	await capture("policy-cover");
	await radio(/^Full access/).tap();
	await radio(/^Ask for approval/).tap();
	await page.evaluate(() => window.burstEvents());
	await resize(692, 716);
	assert.ok(await radio(/^Ask for approval/).isChecked());
	await policy.getByText(/Applied.*Approve for me/).waitFor();
	await policy.getByText("Apply this choice before remembering it").waitFor();
	assert.ok(await remember.isDisabled());
	await capture("policy-inner");
	for (const width of [692, 351]) {
		await resize(width, 420, 1.4);
		await radio(/^Ask for approval/).scrollIntoViewIfNeeded();
		await settle(page);
		const box = await button("Apply").boundingBox();
		assert.ok(box.height >= 48 && box.y + box.height <= 420);
		assert.ok(await policy.evaluate(el => el.scrollWidth <= el.clientWidth &&
			[...el.querySelectorAll("label")].every(row => row.offsetHeight >= 48)));
		await capture("policy-keyboard-" + width);
	}
	await resize(351, 758);
	await back();
	assert.ok(await editor.evaluate(el => document.activeElement === el));
	assert.deepEqual(await selection(), saved);
	assert.deepEqual(await page.evaluate(() => window.policyWrites), []);
	await button("More").tap();
	await button(/Approval policy.*Approve for me/).tap();
	await radio(/^Ask for approval/).tap();
	await button("Apply").tap();
	await policy.waitFor({ state: "hidden" });
	assert.deepEqual(await page.evaluate(() => window.policyWrites), [
		{ sessionId: "river-200", body: { approvalRevision: "d".repeat(64), approvalMode: "accept-edits" } },
	]);
	assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
	assert.deepEqual(await selection(), saved);
	await button("More").tap();
	await button(/Approval policy.*Ask for approval/).waitFor();
	await capture("policy-applied");
	assert.deepEqual(await page.evaluate(() => window.projectWrites), []);
	await page.evaluate(() => {
		window.projectPolicy = { ...window.projectPolicy, name: "River Atlas · Northern region and creek crossing field surveys",
			worker: "auto", orchestrator: "default", revision: "e".repeat(64) };
	});
	await button(/Approval policy.*Ask for approval/).tap();
	await page.evaluate(() => window.ordered("lab-0", "", "session_updated"));
	await policy.getByText("Saved · Approve for me").waitFor();
	await capture("ux46-different");
	await button("Forget saved policy").tap();
	await page.getByText(/won’t restore previous overrides/).waitFor();
	await page.getByText(/default to Auto-approve.*only native permissions/).waitFor();
	await page.getByText(/OpenCode and DSH automatically approve every request.*Allow once.*including commands/).waitFor();
	await capture("ux46-forget");
	await resize(692, 716);
	await capture("ux46-forget-inner");
	await resize(351, 758);
	await back();
	assert.deepEqual(await page.evaluate(() => window.projectWrites), []);
	await remember.tap();
	const warning = page.getByRole("dialog", { name: "Remember for this project?" });
	await warning.getByText(/Worker · Auto-approve.*Orchestrator · Use agent permissions/).waitFor();
	await warning.getByText(/default to Accept edits/).waitFor();
	await warning.getByText(/OpenCode and DSH automatically approve edit, delete and move requests/).waitFor();
	for (const [w, h, scale] of [[351, 758, 1], [692, 716, 1], [692, 420, 1.4], [351, 420, 1.4]]) {
		await resize(w, h, scale);
		await warning.getByText(/Both role overrides/).scrollIntoViewIfNeeded();
		const save = await button("Save").boundingBox();
		assert.ok(save.height >= 48 && save.y + save.height <= h);
		assert.ok(await warning.evaluate(el => el.scrollWidth <= el.clientWidth));
		await capture("ux46-scope-" + w + "-" + h);
	}
	await resize(692, 716);
	await button("Save").tap();
	await policy.getByText("Project policy saved.").waitFor();
	assert.ok(await remember.isChecked());
	await capture("ux46-checked");
	await remember.tap();
	await button("Forget").tap();
	await policy.getByText("Project policy cleared.").waitFor();
	assert.ok(!await remember.isChecked());
	const args = { sessionId: "river-200", projectId: "lab-0", approvalRevision: "d".repeat(64),
		permissions: "accept-edits", sourceHarness: "codex" };
	assert.deepEqual(await page.evaluate(() => window.projectWrites), [
		{ op: "setProjectPermissions", args: { ...args, revision: "e".repeat(64) } },
		{ op: "forgetProjectPermissions", args: { ...args, revision: "b".repeat(64) } },
	]);
	assert.equal(await page.evaluate(() => window.policyWrites.length), 1);
	await resize(351, 758);
	await back();
	assert.deepEqual(await selection(), saved);
	await button("More").tap();
	await menu.tap();
	assert.equal(await dialog.getByText(/Linux lab|river-200/).count(), 0);
	assert.equal(await dialog.getByRole("searchbox").count(), 0);
	await reach(model, effort, button("Cancel"), button("Apply"));
	await capture("model-cover");
	await model.press("End");
	assert.ok(await effort.isDisabled());
	await model.press("ArrowUp");
	assert.equal(await effort.inputValue(), "");
	assert.equal(await effort.getByText("High").count(), 0);
	assert.equal(await effort.getByText(/Default/).count(), 0);
	assert.ok(await button("Apply").isDisabled());
	await effort.press("End");
	await resize(692, 716);
	await capture("model-inner");
	assert.equal(await model.inputValue(), "nimbus");
	assert.equal(await effort.inputValue(), "deep");
	await button("Cancel").tap();
	assert.deepEqual(await page.evaluate(() => window.modelWrites), []);
	await resize(351, 758);
	await settle(page);
	assert.deepEqual(await selection(), saved);
	assert.ok(Math.abs(await pane.evaluate(el => el.scrollTop) - top) <= 2);
	await button("More").tap();
	await menu.tap();
	await model.selectOption("nimbus");
	await effort.selectOption("deep");
	await page.evaluate(() => window.holdNext("getSession"));
	await observeControl(button("Apply"));
	await coordinateTap(page);
	await page.waitForFunction(() => window.held.has("getSession"));
	await page.evaluate(() => {
		window.ordered("lab-0", "river-200");
		window.held.get("getSession")();
	});
	await dialog.waitFor({ state: "hidden" });
	assert.deepEqual(await selection(), saved);
	assert.deepEqual(await page.evaluate(() => window.modelWrites), [
		{ sessionId: "river-200", body: { revision: "a".repeat(64), model: "nimbus", reasoningEffort: "deep" } },
	]);
	await button("More").tap();
	await button(/Model & effort.*Nimbus.*Deep/).tap();
	await page.evaluate(() => { window.dropAcknowledgement = true; });
	await effort.selectOption("medium");
	await button("Apply").tap();
	await dialog.getByText(/unconfirmed.*Nimbus.*Medium/).waitFor();
	await capture("model-reconciled");
	await back();
	await settle(page);
	assert.ok(Math.abs(await pane.evaluate(el => el.scrollTop) - top) <= 2);
	// The evidence journey starts at the latest message. A fold can clamp
	// the scroll position without clearing the saved history anchor.
	await jump.tap();
	await jump.waitFor({ state: "hidden" });
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button("More").tap();
	await menu.tap();
	for (const [width, height] of [[351, 425], [692, 457]]) {
		await resize(width, height, 1.4);
		const apply = await button("Apply").boundingBox(), cancel = await button("Cancel").boundingBox();
		assert.equal(apply.y, cancel.y);
		assert.ok(apply.y + apply.height <= height);
		await model.focus();
		await effort.press("Tab");
		await dialog.locator(".sheet-body").hover();
		await page.mouse.wheel(0, 280);
		await settle(page);
		assert.ok(await dialog.evaluate(el => [...el.querySelectorAll("select,button")].every(b =>
			b.offsetHeight >= 48 && b.offsetWidth >= 48) && el.scrollWidth <= el.clientWidth));
		await capture("model-large-" + width);
	}
	await back();
	await resize(351, 758);
	assert.deepEqual(await selection(), saved);
	assert.equal(await page.evaluate(() => window.modelWrites.length), 2);
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Dark").check();
	await back();
	await page.emulateMedia({ reducedMotion: null });
	// Back restores the chat's reading anchor during layout.
	await settle(page);
	assert.ok(await pane.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop < 2));
}

async function checkDelivery({ page, button, before, capture }) {
	await page.setViewportSize({ width: 351, height: 758 });
	await page.evaluate(() => { window.testBranch = "delivery"; });
	await button(/River Atlas/).tap();
	await button(/Survey creek/).tap();
	const field = page.getByRole("textbox", { name: /^Message / });
	await field.fill("Use the bridge.");
	if (!before) await page.evaluate(() => window.holdNext("pick"));
	await button("Attach files").tap();
	if (!before) {
		// Chromium can retarget the click to Queue when the picker returns under a finger.
		await page.waitForFunction(() => window.held.has("pick"));
		await observeControl(button("Cancel file preparation"));
		await dispatchTouch(page, async () => {
			await page.evaluate(() => window.held.get("pick")());
			await page.locator(".reply .chat-arrow:enabled").waitFor();
		});
		assert.deepEqual(await page.evaluate(() => window.calls.filter(op =>
			/^(stageSessionAttachments|sendSessionConversationMessage|interruptSessionConversationTurn)$/.test(op))), []);
		assert.equal(await field.inputValue(), "Use the bridge.");
	}
	await page.locator(".reply .chat-arrow:enabled").waitFor();
	await settle(page);
	await observeControl(button("Queue message"));
	await page.evaluate(() => {
		window.holdNext("getSession");
		window.holdNext("stageSessionAttachments");
		window.holdNext("commitCheckpoint");
	});
	await coordinateTap(page, () => page.evaluate(() => window.unrelated()));
	for (const op of ["getSession", "stageSessionAttachments", "commitCheckpoint"]) {
		await page.waitForFunction(key => window.held.has(key), op);
		if (op === "getSession") {
			await page.setViewportSize({ width: 692, height: 716 });
			await settle(page);
			await page.setViewportSize({ width: 351, height: 758 });
			await settle(page);
		}
		await page.evaluate(key => {
			if (key === "stageSessionAttachments") window.finishTurn();
			window.ordered("lab-0", "river-200");
			window.held.get(key)();
		}, op);
	}
	await page.getByText(before ? /destination changed/i : /Message accepted/).waitFor();
	await capture((before ? "before" : "after") + "-delivery");
	const writes = await page.evaluate(() => window.chatWrites);
	assert.equal(await page.evaluate(() => window.calls.filter(op => op === "stageSessionAttachments").length), 1);
	assert.equal(writes.length, before ? 0 : 1);
	assert.equal(await field.inputValue(), before ? "Use the bridge." : "");
	if (!before) {
		assert.equal(writes[0].op, "sendSessionConversationMessage");
		assert.equal(writes[0].args.sessionId, "river-200");
		assert.ok(writes[0].args.clientMessageId);
		assert.deepEqual(await page.evaluate(() => window.stagedReply),
			{ prompt: "Use the bridge.", clientMessageId: writes[0].args.clientMessageId });
		assert.match(writes[0].args.text, /^Use the bridge\.[\s\S]*attachment-one.md[\s\S]*attachment-two.md/);
		assert.equal(await page.getByText(/Use the bridge\./).count(), 1);
		assert.equal(await page.locator(".reply [role=alert]").count(), 0);
		await field.fill("Keep this draft.");
		await page.evaluate(() => window.holdNext("getSessionConversation"));
		await field.press("Control+Enter");
		await page.waitForFunction(() => window.held.has("getSessionConversation"));
		await page.evaluate(() => {
			window.testBranch = "replacement";
			window.ordered("lab-0", "river-200");
			window.held.get("getSessionConversation")();
		});
		await page.getByText(/branch changed/).waitFor();
		assert.equal(await field.inputValue(), "Keep this draft.");
		assert.equal(await page.evaluate(() => window.chatWrites.length), 1);
	}
	console.log("Busy → idle, river-200", await page.evaluate(() => window.tapTrace), "1 upload,", writes.length, "message writes");
	await page.evaluate(() => sessionStorage.clear());
	await page.setViewportSize({ width: 390, height: 810 });
	await page.reload();
}

export async function checkChat({ page, button, before, capture, back, cover, unfold }) {
	if (!before || !process.argv.includes("--project-policy")) await checkDelivery({ page, button, before, capture });
	await button(/River Atlas/).click();
	await button(/Survey creek/).tap();
	await page.getByRole("region", { name: "Conversation" }).getByText("Checking the signs…").waitFor();
	const editor = page.getByRole("textbox", { name: /^Message / });
	assert.equal(await editor.evaluate(el => el === document.activeElement), false);
	await editor.fill("Use the bridge and keep the ford marked closed.");
	await checkModelEffort({ page, button, before, capture, back, editor });
	await cover();
	if (before) {
		await capture("before-compact");
		await unfold();
		await capture("before-expanded");
		await page.setViewportSize({ width: 692, height: 716 });
		await button("Read the field report").click();
		await page.locator(".companion").getByText(/Revision 3/).waitFor();
		await editor.focus();
		await capture("before-report-chat");
		return;
	}
	const pane = page.getByRole("region", { name: "Conversation" });
	const jump = button("Jump to latest");
	const fallback = page.locator(".chat-work");
	// Folds and editor resizes can restore a saved reading position. Use
	// the app's jump action to clear it before measuring the live tail.
	async function followStream() {
		const writing = fallback.getByText("Writing…", { exact: true });
		await writing.filter({ visible: true }).or(jump).first().waitFor();
		await settle(page);
		if (await jump.isVisible()) await jump.tap();
		await jump.waitFor({ state: "hidden" });
		await writing.waitFor();
		await settle(page);
	}
	const anchor = () => pane.evaluate(el => {
		const top = el.getBoundingClientRect().top;
		const row = [...el.querySelectorAll("[data-anchor]")].find(r => r.getBoundingClientRect().bottom > top);
		return [row.dataset.anchor, Math.round(row.getBoundingClientRect().top - top)];
	});
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await page.setViewportSize({ width, height });
		await settle(page);
		await reach(editor, button("Queue message"));
		assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth));
	}
	await cover();
	await settle(page);
	const pre = pane.locator("pre");
	assert.ok(await pre.evaluate(el => el.scrollWidth <= el.clientWidth && el.querySelector("code").getClientRects().length > 1));
	await capture("chat-compact");
	await unfold();
	await button("Read the field report").click();
	await page.locator(".companion").getByText(/Revision 3/).waitFor();
	await followStream();
	await checkJump(page, pane, button);
	await editor.focus();
	await capture("chat-evidence");
	await page.setViewportSize({ width: 692, height: 716 });
	await capture("after-report-chat");
	const previewReads = () => page.evaluate(() => window.calls.filter(op =>
		["previewVersion", "listSessionArtifactVersions"].includes(op)));
	const initialReads = await previewReads();
	await editor.evaluate(el => el.setSelectionRange(2, 9));
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	await cover();
	await button("Back to evidence").waitFor();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 2, 9]);
	await editor.press("Control+Enter");
	assert.ok(await button("Queue message").isDisabled());
	await back();
	await page.getByRole("dialog", { name: /Field report.md/ }).waitFor();
	await page.getByRole("dialog").getByText(/Revision 3/).waitFor();
	assert.deepEqual(await previewReads(), initialReads);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByRole("dialog").getByText(/Revision 3/).waitFor();
	await back();
	// An explicit tap while folded should open the linked version before Back.
	await unfold();
	await button("Read the field report").tap();
	const companion = page.locator(".companion");
	await companion.getByText(/Revision 3/).waitFor();
	await button("File actions").click();
	await button(/^Saved versions/).click();
	await button(/^Version 2 /).click();
	await companion.getByText(/Revision 2/).waitFor();
	await editor.focus();
	await cover();
	await button("Back to evidence").waitFor();
	await button("Read the field report").tap();
	await page.getByRole("dialog", { name: /Field report.md/ }).getByText(/Revision 3/).waitFor();
	await back();
	assert.equal(await editor.inputValue(), "Use the bridge and keep the ford marked closed.");
	assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
	await page.waitForFunction(() => !document.querySelector(".dual"));
	await editor.fill("Review these routes.");
	await editor.press("End");
	await editor.press("Enter");
	await editor.pressSequentially("Include distances.");
	assert.equal(await editor.inputValue(), "Review these routes.\nInclude distances.");
	assert.ok((await editor.boundingBox()).height > 48);
	await editor.fill("Long line of survey data.\n".repeat(80));
	await editor.press("Control+End");
	await editor.press("x");
	await page.waitForFunction(() => {
		const el = document.querySelector(".reply textarea");
		return el.scrollTop > 0 && el.scrollHeight - el.scrollTop - el.clientHeight < 16;
	});
	await editor.press("Shift+ArrowLeft");
	await button("More").click();
	await button("Expand reply").click();
	assert.ok((await editor.boundingBox()).height > 500);
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.value.slice(el.selectionStart, el.selectionEnd)]), [true, "x"]);
	await capture("chat-writing");
	await back();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.value.slice(el.selectionStart, el.selectionEnd)]), [true, "x"]);
	await editor.fill("Use the bridge and keep the ford marked closed.");
	await followStream();
	const reading = await pane.boundingBox();
	await pane.evaluate(el => { el.scrollTop = 0; });
	await jump.waitFor();
	await fallback.getByText("Writing…").waitFor();
	await reach(jump);
	const latest = await jump.boundingBox();
	const away = await pane.boundingBox();
	assert.deepEqual(away, reading);
	assert.equal((await fallback.boundingBox()).y, away.y + away.height);
	assert.ok(latest.y >= reading.y && latest.y + latest.height <= away.y + away.height &&
		reading.y + reading.height <= (await editor.boundingBox()).y);
	const initial = await anchor();
	await button("Earlier messages").click();
	await pane.locator('[data-anchor="m156"]').waitFor();
	// The preceding reply can now fill the space occupied by the paging button.
	assert.equal(await pane.locator('[data-anchor="' + initial[0] + '"]').evaluate(el =>
		Math.round(el.getBoundingClientRect().top - el.closest(".reading").getBoundingClientRect().top)), initial[1]);
	// Load enough real rows to exercise reflow and restoration across many pages.
	for (let oldest = 144; oldest >= 48; oldest -= 12) {
		await button("Earlier messages").click();
		await pane.locator('[data-anchor="m' + oldest + '"]').waitFor();
	}
	// Let the final prepend restore its anchor before scrolling into that page.
	// Otherwise its ResizeObserver can undo the scroll before the scroll event.
	await settle(page);
	await pane.evaluate(el => { el.scrollTop = 350; });
	const position = await anchor();
	await page.waitForFunction(([item, offset]) => JSON.parse(sessionStorage.view).entries.some(([, value]) =>
		value?.item === item && value.top === 350 && Math.round(value.offset) === offset), position);
	await editor.focus();
	await editor.evaluate(el => el.setSelectionRange(4, 10));
	await page.evaluate(() => window.burst());
	await pane.getByText(/97 98 99/).waitFor();
	assert.deepEqual(await anchor(), position);
	await unfold();
	await cover();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 4, 10]);
	await page.reload();
	await pane.locator('[data-anchor="m48"]').waitFor();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [false, 4, 10]);
	assert.deepEqual(await anchor(), position);
	await button(/^Choose view/).tap();
	await button("Details").tap();
	await page.getByText("Technical details").click();
	await page.getByText("Interface").waitFor();
	await button(/^Choose view/).tap();
	await button("Chat").tap();
	await pane.locator('[data-anchor="m48"]').waitFor();
	assert.deepEqual(await anchor(), position);
	assert.equal(await editor.inputValue(), "Use the bridge and keep the ford marked closed.");
	await button("Jump to latest").click();
	const quote = pane.locator('[data-anchor="m177"]').getByRole("button", { name: "Quote" });
	await page.evaluate(() => window.getSelection().removeAllRanges());
	await quote.click();
	await button(/^Quote · /).click();
	assert.equal((await page.locator(".quoted blockquote").textContent()).replace(/\s+/g, " "),
		"The northern footbridge is open. The lower ford is still underwater. " +
		"const route = crossings.filter(point => point.status === 'open'); Read the field report");
	await button("Remove quote").click();
	await pane.getByText("northern footbridge", { exact: true }).evaluate(el => {
		const range = new Range();
		range.selectNodeContents(el);
		window.getSelection().removeAllRanges();
		window.getSelection().addRange(range);
	});
	const activeQuote = pane.locator('[data-anchor="m179"]').getByRole("button", { name: "Quote" });
	assert.equal(await activeQuote.count(), 0);
	await quote.click();
	await button(/^Quote · /).click();
	assert.equal(await page.locator(".quoted blockquote").textContent(), "northern footbridge");
	await back();
	await button("Attach files").click();
	await button(/2 files/).waitFor();
	await button("More").tap();
	await button(/Approval policy.*Approve for me/).tap();
	await page.getByRole("radio", { name: /^Ask for approval/ }).tap();
	await button("Apply").tap();
	await page.getByRole("dialog", { name: "Approval policy" }).waitFor({ state: "hidden" });
	await button("More").tap();
	await button(/Model & effort.*Atlas.*High/).tap();
	await page.getByRole("combobox", { name: "Effort" }).selectOption("low");
	await button("Apply").tap();
	await page.getByRole("dialog", { name: "Model & effort" }).waitFor({ state: "hidden" });
	// The paired host reconciles before the draft can be queued with new settings.
	await page.locator(".reply .chat-arrow:enabled").waitFor();
	assert.deepEqual(await page.evaluate(() => window.modelWrites.map(w => w.body)), [{ revision: "a".repeat(64), reasoningEffort: "low" }]);
	assert.equal(await editor.inputValue(), "Use the bridge and keep the ford marked closed.");
	await button(/2 files/).click();
	assert.equal(await page.locator(".quoted blockquote").textContent(), "northern footbridge");
	await button(/Preview Field report/).waitFor();
	await capture("chat-included");
	await back();
	await unfold();
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await cover();
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	// The same controls stay anchored to the bottom corners through a host
	// state change, including in the expanded editor with attachments.
	const arrow = async name => {
		const action = button(name);
		await settle(page);
		await reach(button("Attach files"), action, editor);
		assert.ok(await action.isEnabled());
		assert.equal(await action.innerText(), "");
		const icon = action.locator("svg");
		const box = await action.boundingBox();
		const disc = await icon.boundingBox();
		assert.equal(box.width, 48);
		assert.equal(box.height, 48);
		assert.ok(disc.width >= 34 && disc.width <= 36 && disc.height === disc.width);
		assert.equal(disc.x + disc.width / 2, box.x + 24);
		assert.equal(disc.y + disc.height / 2, box.y + 24);
		return { box, path: await icon.locator("path").getAttribute("d") };
	};
	const queued = await arrow("Queue message");
	await button("More").click();
	await button("Expand reply").click();
	assert.deepEqual(await arrow("Queue message"), queued);
	await back();
	await button("More").click();
	await button("Interrupt response").click();
	await back();
	assert.equal(await page.evaluate(() => window.chatWrites.length), 0);
	await button("More").click();
	await button("Interrupt response").click();
	await page.getByRole("dialog").getByRole("button", { name: "Interrupt", exact: true }).click();
	// The conversation can switch to idle before the foreground refresh
	// re-enables writes. Wait without tapping or scrolling the control.
	await page.getByRole("button", { name: "Send message", exact: true, disabled: false }).waitFor();
	assert.equal(await activeQuote.count(), 0);
	assert.deepEqual(await arrow("Send message"), queued);
	await button("More").click();
	await button("Expand reply").click();
	assert.deepEqual(await arrow("Send message"), queued);
	await back();
	await button("Send message").tap();
	await pane.locator('[data-anchor="accepted"]').waitFor();
	const writes = await page.evaluate(() => window.chatWrites);
	assert.deepEqual(writes.map(x => x.op), ["interruptSessionConversationTurn", "sendSessionConversationMessage"]);
	assert.deepEqual(writes[1].args.excerpts, [{ conversationId: "field", messageId: "m177", revision: 1, text: "northern footbridge" }]);
	assert.match(writes[1].args.text, /attachment-one.md/);
	assert.equal(await editor.inputValue(), "");
	await page.evaluate(() => window.inspection());
	const table = pane.locator(".table-scroll");
	await table.waitFor();
	assert.ok(await table.evaluate(el => el.scrollWidth > el.clientWidth && el.parentElement.scrollWidth === el.parentElement.clientWidth &&
		[...el.querySelectorAll("td")].every(td => td.offsetHeight < 48)));
	await table.evaluate(el => { el.scrollLeft = el.scrollWidth; });
	assert.ok(await table.evaluate(el => el.scrollLeft > 0));
	if (await button("Jump to latest").isVisible()) await button("Jump to latest").click();
	await page.waitForFunction(() => {
		const pane = document.querySelector(".thread .reading");
		return pane.scrollHeight - pane.scrollTop - pane.clientHeight < 2;
	});
	await pane.locator('[data-anchor="last"] p').evaluate(el => {
		const range = new Range();
		range.selectNodeContents(el);
		window.getSelection().removeAllRanges();
		window.getSelection().addRange(range);
	});
	const selected = await anchor();
	await page.evaluate(() => { window.inspectionUpdate(); window.burstEvents(); });
	await pane.getByText("Review in progress.").waitFor();
	assert.deepEqual(await anchor(), selected);
	assert.equal(await page.evaluate(() => window.getSelection().toString()), "All checks accounted for.");
	await page.evaluate(() => window.getSelection().removeAllRanges());
	await button("Jump to latest").click();
	await table.scrollIntoViewIfNeeded();
	await capture("chat-table");
	const steps = pane.getByText("64 steps");
	await steps.click();
	const details = pane.locator(".step-group:has(> button[aria-expanded=true])");
	await details.locator("strong").getByText("Check waypoint 63", { exact: true }).waitFor();
	assert.deepEqual(await details.locator("strong").allTextContents(), Array.from({ length: 64 }, (_, i) => "Check waypoint " + i));
	assert.equal(await details.locator("pre").count(), 0);
	await details.getByText("Check waypoint 32").tap();
	assert.equal(await button(/65,703 bytes on host/).getAttribute("aria-expanded"), "false");
	await details.getByText("Check waypoint 32").evaluate(el => el.scrollIntoView({ block: "center" }));
	const offset = await anchor();
	await page.evaluate(() => { window.burst(); window.burstEvents(); });
	await pane.locator('[data-anchor="update"]').getByText(/97 98 99/).waitFor();
	assert.deepEqual(await anchor(), offset);
	await unfold();
	await cover();
	assert.equal(await details.count(), 1);
	await button(/65,703 bytes on host/).tap();
	await details.locator("pre").evaluate(el => el.scrollIntoView({ block: "center" }));
	await settle(page);
	const header = details.locator(":scope > button");
	await reach(header);
	await header.tap();
	await reach(steps.locator(".."));
	assert.equal(await details.count(), 0);
	assert.equal(await page.evaluate(() => window.chatWrites.length), 2);
	console.log("Paged chat, live revisions, anchor, fold, selection, evidence, interrupt, quote and attached send passed");
}

export async function checkQueued({ page, button, before, capture, back }) {
	const prefix = before ? "before-" : "after-";
	const resize = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500 });
		await settle(page);
	};
	await page.emulateMedia({ reducedMotion: "reduce" });
	await resize(351, 758);
	await button(/River Atlas/).tap();
	await button(/Survey creek/).tap();
	const field = page.getByRole("textbox", { name: /^Message/ });
	const pane = page.getByRole("region", { name: "Conversation" });
	await pane.getByText("Checking the signs…").waitFor();
	assert.equal(await page.locator(".queued-replies").count(), 0);
	await page.evaluate(() => window.queueLab = true);
	await field.fill("Use the western route.");
	await button("Queue message").tap();
	await (before ? pane.getByText("Use the western route.") : button("Steer")).waitFor();
	const draft = "Keep the ford closed.";
	await field.fill(draft);
	await field.press("Shift+ArrowLeft");
	await capture(prefix + "single");
	await button("More").tap();
	await button("Interrupt response").waitFor();
	assert.equal(await button("Steer current turn").count(), Number(before));
	await capture(prefix + "more");
	await back();
	await field.focus();
	await field.press("End");
	await field.press("Shift+ArrowLeft");
	await page.evaluate(() => window.fromDesktop());
	const list = button(/^Show 3 queued messages/);
	await (before ? pane.getByText("Check the map legend.") : list).waitFor();
	for (const [w, h, scale] of [[351, 758, 1], [692, 716, 1], [692, 457, 1], [351, 425, 1], [351, 275, 1.4]]) {
		await resize(w, h, scale);
		await capture(prefix + "queue-" + w + "x" + h);
		if (before) continue;
		await reach(list, button("Steer"), field, button("Attach files"), button("Queue message"));
		assert.equal(await pane.locator("article.human").filter({ hasText: /western route|map legend/ }).count(), 0);
		assert.deepEqual(await field.evaluate(el => [el.value, el === document.activeElement, el.selectionStart, el.selectionEnd]),
			[draft, true, draft.length - 1, draft.length]);
		const strip = await page.locator(".queued-replies").boundingBox();
		assert.equal(strip.height, 48);
		const line = page.locator(".chat-work");
		assert.equal(await line.innerText(), "Writing…");
		assert.equal(await pane.getByText("Writing…", { exact: true }).count(), 0);
		const box = await line.boundingBox();
		assert.equal(box.y, strip.y + strip.height);
		assert.equal(box.y + box.height, (await page.locator(".reply").boundingBox()).y);
		if (h === 275) {
			await pane.evaluate(el => el.scrollTop -= 100);
			await button("Jump to latest").waitFor();
			await checkChatEdge(pane, true);
			await button("Jump to latest").tap();
		}
		console.log("Queue", w, h, "strip", strip.height, "reading", (await pane.boundingBox()).height);
	}
	if (before) return;
	await list.tap();
	const sheet = page.locator("dialog[open] .sheet-body");
	await sheet.hover();
	await page.mouse.wheel(0, 600);
	await page.waitForFunction(() => document.querySelector("dialog[open] .sheet-body").scrollTop > 0);
	await back();
	await resize(351, 758);
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
	await pane.hover();
	await page.mouse.wheel(0, -400);
	await button("Jump to latest").waitFor();
	await reach(list, button("Jump to latest"));
	await checkChatEdge(pane, true);
	// Tap through the fade without Playwright scrolling the link into view.
	const report = button("Read the field report");
	await report.evaluate(el => {
		const pane = el.closest(".reading");
		const box = el.getBoundingClientRect();
		pane.scrollTop += box.top + box.height / 2 - pane.getBoundingClientRect().bottom + 12;
	});
	await settle(page);
	await checkChatEdge(pane, true);
	const link = await report.boundingBox();
	assert.ok(Math.abs(link.y + link.height / 2 - (await list.boundingBox()).y + 12) <= 1);
	await capture("edge-queue");
	await page.touchscreen.tap(link.x + 12, link.y + link.height / 2);
	await page.getByRole("dialog", { name: /Field report.md/ }).getByText(/Revision 3/).waitFor();
	await back();
	await button("Attach files").tap();
	const files = button(/^2 files/);
	await files.waitFor();
	await reach(files, field, list, button("Steer"));
	await capture("after-attachments");
	await resize(351, 425, 1.4);
	await reach(files, field, list, button("Steer"), button("Jump to latest"));
	const working = await page.locator(".chat-work").boundingBox();
	const queued = await page.locator(".queued-replies").boundingBox();
	await checkChatEdge(pane, true);
	assert.ok(working.y >= queued.y + queued.height && working.y + working.height <= (await files.boundingBox()).y);
	await resize(351, 758);
	await button("Jump to latest").tap();
	await checkChatEdge(pane, false);
	await list.tap();
	await capture("after-list");
	const writes = await page.evaluate(() => window.chatWrites.length);
	const checkDownload = async (title, tag) => {
		const dialog = page.getByRole("dialog", { name: title, exact: true });
		await dialog.locator(".prompt-file summary").filter({ hasText: "Legend.pdf" }).tap();
		await button("Download Legend.pdf").tap();
		const source = await page.evaluate(() => window.downloadSource);
		assert.equal(source.token, "e".repeat(64));
		await page.evaluate(() => window.downloadReply("SAVING"));
		await settle(page);
		await capture(tag + "-saving");
		const cancel = dialog.getByRole("button", { name: "Cancel download of Legend.pdf" });
		assert.equal(await cancel.count(), 1, "Cancel must belong to " + title);
		assert.equal(await dialog.getByRole("progressbar").getAttribute("value"), "42");
		const close = button("Close " + title);
		await reach(close, cancel);
		await page.evaluate(() => window.downloadReply("OFFLINE"));
		const retry = dialog.getByRole("button", { name: "Retry" });
		await reach(close, retry);
		await capture(tag + "-offline");
		if (tag === "steering") {
			await resize(351, 758, 1.4);
			await reach(close, retry);
			await capture("steering-offline-enlarged");
		}
		await retry.tap();
		assert.deepEqual(await page.evaluate(() => window.downloadSource), source);
		await reach(cancel);
		await cancel.tap();
		await cancel.waitFor({ state: "hidden" });
		assert.ok(await dialog.isVisible());
		assert.equal(await page.evaluate(() => window.chatWrites.length), writes);
	};
	await checkDownload("Queued messages", "queue");
	await button("Steer through message 3").tap();
	await resize(692, 716);
	await checkDownload("Steer through message 3", "steering");
	assert.equal(await page.evaluate(() => window.cancelledDownloads.length), 2);
	await back();
	await resize(351, 758);
	assert.equal(await page.evaluate(() => window.chatWrites.length), writes);
	assert.equal(await field.inputValue(), draft);
	await button("Steer through message 2").tap();
	const review = page.getByRole("dialog");
	await review.locator(".prompt-files summary").tap();
	assert.match(await review.innerText(), /Codex[\s\S]*western route[\s\S]*ford is closed[\s\S]*sign.jpg[\s\S]*photo/);
	assert.doesNotMatch(await review.innerText(), /map legend/);
	await capture("after-prefix");
	await page.keyboard.press("Escape");
	await button("Steer through message 2").tap();
	await button("Steer 2 messages").tap();
	await button("Show 1 queued message · Check the map legend.").waitFor();
	await pane.getByText("Include a photo of the sign.").waitFor();
	await pane.locator(".prompt-files summary").first().tap();
	await pane.getByText("sign.jpg").waitFor();
	await pane.getByText("The ford is closed.").waitFor();
	await button("Steer").tap();
	await pane.getByText("Check the map legend.").waitFor();
	assert.equal(await page.locator(".queued-replies").count(), 0);
	assert.deepEqual(await page.evaluate(() => window.chatWrites.map(({ op, args }) => [op, args.turnId, args.text])),
		[["sendSessionConversationMessage", undefined, "Use the western route."],
			["promoteQueuedSessionConversationTurn", "desktop", undefined], ["promoteQueuedSessionConversationTurn", "later", undefined]]);
	assert.equal(await field.inputValue(), draft);
	await reach(files, field, button("Queue message"));
	await capture("after-delivery");
}
