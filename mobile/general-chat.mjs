import { drawer } from "./screen-space.mjs";
import { coordinateTap, observeControl } from "./refresh.mjs";
import assert from "node:assert/strict";

// Synthetic secondary. Retain a committed request across recreation, independently
// of the phone's encrypted draft fixture. Only the exact ID can recover it.
export function generalHost() {
	const rows = JSON.parse(sessionStorage.generalRows ?? "[]");
	window.openings = [];
	window.lifecycleWrites = [];
	window.confirmations = [];
	window.generalReply = (op, args, reply) => {
		const ok = body => { reply({ status: 200, body }); return true; };
		if (op === "listSessions" && args.project === "" && !sessionStorage.delayTasks)
			return ok({ sessions: rows.map(r => r.session) });
		if (op === "ensureAgentReadiness" && window.refuseReady) return ok({ agents: [] });
		if (op === "listAgentAccounts") return ok({ accounts: [{ id: "test-1", provider: "codex", signedIn: true }] });
		if (op === "getStandaloneLaunch") {
			return ok({ worker: args.worker, chatHarnesses: ["codex", "claude-code"],
				memories: args.worker === "codex" ? window.launchLab.memories : { status: "unsupported" } });
		}
		if (op === "spawnStandalone") {
			window.openings.push(args);
			const { clientRequestId, harness, prompt, displayName } = args.body;
			const session = { id: "chat-" + rows.length, kind: "worker", mode: "chat", harness, displayName,
				createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-01T08:00:00Z", prs: [],
				interactionState: "available", statusReadiness: "ready", status: "idle" };
			const accept = () => {
				rows.unshift({ session, clientRequestId, texts: [prompt] });
				sessionStorage.generalRows = JSON.stringify(rows);
				if (window.silent) return;
				if (window.drop) reply({ status: 504, body: {} });
				else ok({ session });
			};
			if (window.hold) window.accept = accept;
			else accept();
			return true;
		}
		if (op === "getStandaloneReceipt") return ok({ ...args, projectId: "",
			sessionId: rows.find(r => r.clientRequestId === args.clientRequestId)?.session.id ?? "" });
		const row = rows.find(r => r.session.id === args.sessionId);
		if (!row) return false;
		if (row.task) {
			if (op === "getSessionConversationModelEffort") return ok({ conversationId: "first", models: [], options: [],
				model: "Atlas", reasoningEffort: "High", revision: "b".repeat(64) });
			if (op === "getTaskWorkflow") return ok({ task: row.task });
			if (op === "getTaskCostLimit") return ok({ taskId: args.sessionId, revision: 1, reached: false, stopPending: false });
			if (op === "listTaskAgents") return ok({ agents: [] });
			if (op === "resumeAgent" || op === "applyTaskCommand") {
				window.lifecycleWrites.push({ op, args });
				if (window.dropFinish) {
					reply({ status: 504, body: {} });
					return true;
				}
				const { task, session } = row;
				if (op === "resumeAgent") {
					session.activity.state = session.status = "idle";
					task.revision++;
					return ok({ ok: true, sessionId: session.id, session });
				}
				task.revision++;
				if (args.command === "restore" || args.command === "reopen") {
					task.epoch++;
					task.lifecycle = "open";
				} else {
					task.lifecycle = args.command === "complete" ? "completed" : "archived";
					task.completionReason = args.reason;
				}
				session.activity.state = session.status = "exited";
				session.taskLifecycle = task.lifecycle;
				session.isTerminated = task.lifecycle === "archived";
				session.interactionState = task.lifecycle === "open" ? "available" : "blocked";
				return ok({ task });
			}
		}
		if (row.restored && op === "setSessionConversationConfigOption") {
			window.confirmations.push(args);
			row.policy = args.body.value;
			return ok({});
		}
		if (row.restored && op === "listSessionConversationConfigOptions") return ok({
			options: [{ id: "mode", type: "select", currentValue: "default", choices: [
				{ name: "Default", value: "default", permissionMode: "default" },
			] }],
			approvalPolicy: { sessionId: args.sessionId, harness: row.session.harness, conversationId: "first", providerBusy: false,
				revision: (row.policy === "auto" ? "e" : "f").repeat(64), approvalMode: "default", approvalModes: ["default"],
				approvalModeLimits: row.policy === "auto" ? { model: "Haiku", requested: "auto", unavailable: ["auto"],
					confirmationRequired: true } : undefined },
		});
		if (op === "listSessionConversationConfigOptions") return ok({ options: [], approvalPolicy: {
			sessionId: args.sessionId, harness: row.session.harness, conversationId: "first", providerBusy: false,
			revision: "c".repeat(64), approvalMode: row.policy ?? "auto", approvalModes: ["accept-edits", "auto"],
		} });
		if (op === "setSessionConversationTurnSettings") {
			row.policy = args.body.approvalMode;
			return ok({ approvalMode: row.policy });
		}
		if (op === "getSession") return ok({ session: row.session });
		if (op === "getSessionConversation") return ok({ sessionId: args.sessionId, conversationId: "first",
			...(row.task && { capabilities: ["config_options"] }), turns: [], activities: [], controller: "ready", mode: "chat", latestSequence: row.texts.length,
			messages: row.texts.map((text, i) => ({ kind: "message", id: "sent-" + i, sequence: i + 1, role: "user", text })) });
		if (op === "sendSessionConversationMessage") {
			row.texts.push(args.text);
			return ok({ duplicate: false, state: "accepted" });
		}
		return false;
	};
}

export async function checkGeneral({ page, button, before, capture, back }) {
	const first = page.getByLabel("First message", { exact: true });
	const send = button("Send message");
	const plus = page.locator('header [aria-label="New chat"]');
	const resize = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(async value => {
			window.aoWindow = value;
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { ime: height < 500, scale });
	};
	const target = async el => {
		const box = await el.boundingBox();
		assert.ok(box && box.height >= 48 && box.width >= 48 && box.y >= 0 &&
			box.y + box.height <= page.viewportSize().height, JSON.stringify(box));
	};
	await page.emulateMedia({ reducedMotion: "reduce" });
	await checkLifecycle({ page, button, before, capture, back, resize, target });
	await page.evaluate(() => sessionStorage.clear());
	await page.evaluate(() => { sessionStorage.noProjects = "1"; });
	await page.reload();
	await button("General Chat").tap();
	await page.getByText("Start a conversation").waitFor();
	for (const size of [[351, 758], [692, 716]]) {
		await resize(...size);
		await capture("general-" + (before ? "before-" : "after-") + size[0]);
		assert.equal((await page.locator("header").boundingBox()).height, 54);
		if (!before) await target(plus);
	}
	await resize(351, 758);
	await page.locator(".empty-chats button").tap();
	assert.ok(await first.evaluate(e => e === document.activeElement));
	await page.keyboard.type("Compare the routes");
	await back();
	await plus.tap();
	assert.equal(await first.inputValue(), "Compare the routes");
	await first.press("End");
	await first.press("Enter");
	await page.keyboard.type("Check access after heavy rain.");
	await resize(351, 338);
	await target(send);
	await target(button("Attach files"));
	assert.equal(await first.evaluate(el => getComputedStyle(el).fontSize), "16px");
	await capture("general-writing");
	await page.evaluate(() => { window.refuseReady = true; });
	await button("More").tap();
	await button("Expand reply").tap();
	await page.getByRole("dialog", { name: /^Write reply/ }).waitFor();
	await send.tap();
	const reason = page.getByRole("status").filter({ hasText: "Check installation" });
	await reason.waitFor();
	assert.equal(await page.getByRole("dialog").count(), 0);
	assert.ok(await reason.evaluate(el => el.getBoundingClientRect().top >= 0 &&
		el.getBoundingClientRect().bottom <= el.parentElement.getBoundingClientRect().bottom));
	assert.equal(await first.inputValue(), "Compare the routes\nCheck access after heavy rain.");
	assert.equal(await page.evaluate(() => window.openings.length), 0);
	await page.evaluate(() => { window.refuseReady = false; });
	await button("Chat settings").tap();
	await page.getByLabel("Agent", { exact: true }).selectOption("claude-code");
	await page.getByText("Claude Code uses its own memories.").waitFor();
	await page.getByLabel("Agent", { exact: true }).selectOption("codex");
	await page.getByLabel("Account", { exact: true }).selectOption("test-1");
	await page.getByLabel("Model", { exact: true }).selectOption("stream");
	await page.getByLabel("Effort", { exact: true }).selectOption("medium");
	await page.getByRole("switch", { name: "Use memories" }).tap();
	await resize(692, 716);
	await capture("ux44-general-" + (before ? "before" : "after"));
	if (before) return checkRecovery({ page, button, before, capture, back, resize, target });
	await button(/^Approval policy.*Agent default · Approve for me/).tap();
	assert.equal(await page.getByText(/Project default|Remember for this project/).count(), 0);
	await page.getByRole("radio", { name: /^Approve for me/ }).tap();
	await button(/^Approval policy.*Approve for me/).waitFor();
	assert.equal(await page.evaluate(() => window.openings.length), 0);
	await capture("general-settings");
	await back();
	await button("Attach files").tap();
	await button(/^2 files/).waitFor();
	await resize(692, 415);
	await page.evaluate(() => { window.hold = true; window.drop = true; });
	await target(send);
	await send.tap();
	await page.waitForFunction(() => window.accept);
	await resize(351, 338);
	assert.ok(await page.locator(".chat-arrow").isDisabled());
	await first.fill("Another idea");
	await page.evaluate(() => window.accept());
	await page.locator('[data-anchor="sent-0"]').waitFor();
	const [opening] = await page.evaluate(() => window.openings);
	assert.equal(opening.scope.instance, opening.body.clientRequestId);
	assert.equal(opening.scope.project, "");
	assert.deepEqual(opening.ids, ["one", "two"]);
	assert.deepEqual(opening.body, { clientRequestId: opening.scope.instance, prompt: "Compare the routes\nCheck access after heavy rain.",
		displayName: "Compare the routes\nCheck access after heavy rain.", harness: "codex", useMemories: true,
		approvalMode: "auto", expectedApprovalMode: "auto",
		expectedMemoryKey: "c".repeat(64), accountId: "test-1", model: "stream", effort: "medium" });
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(spawn|send|stage|create)/.test(op))), ["spawnStandalone"]);
	await page.locator(".reply textarea").fill("And on Sunday?");
	await button("More").tap();
	await button(/Approval policy.*Approve for me/).tap();
	await page.getByRole("radio", { name: /^Ask for approval/ }).tap();
	assert.equal(await page.getByText("Remember for this project").count(), 0);
	await capture("policy-general");
	await button("Apply").tap();
	await page.getByRole("dialog").waitFor({ state: "hidden" });
	await button("More").tap();
	await button(/Approval policy.*Ask for approval/).waitFor();
	await back();
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(set|spawn|send|stage|create)/.test(op))),
		["spawnStandalone", "setSessionConversationTurnSettings"]);
	await observeControl(send);
	await page.evaluate(() => window.holdNext("getSessionConversation"));
	await coordinateTap(page, () => page.evaluate(() => window.unrelated()));
	await page.waitForFunction(() => window.held.has("getSessionConversation"));
	await page.evaluate(() => {
		window.ordered("", "chat-0");
		window.held.get("getSessionConversation")();
	});
	await page.locator('[data-anchor="sent-1"]').waitFor();
	assert.equal(await page.evaluate(() => window.calls.filter(op => op === "sendSessionConversationMessage").length), 1);
	await back();
	await button(/^Compare the routes/).waitFor();
	await resize(351, 758);
	await capture("general-populated");
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await drawer(button);
	await button("General Chat").tap();
	assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
	await button("Search").tap();
	await page.getByLabel("Search tasks").fill("nothing");
	await page.getByText("No matching tasks.").waitFor();
	assert.equal(await page.locator(".empty-chats").count(), 0);
	await button("Clear search").tap();
	await back();
	await plus.tap();
	assert.equal(await first.inputValue(), "Another idea");
	await resize(351, 340, 1.4);
	await target(send);
	await capture("general-light-large");
	await page.evaluate(() => { sessionStorage.offline = "1"; window.disconnect(); });
	await page.getByText(/Offline. Reconnect to check this chat/).waitFor();
	assert.ok(await send.isDisabled());
	await resize(351, 340, 1.4);
	await target(send);
	await page.evaluate(() => { delete sessionStorage.offline; });
	await button("Reconnect").tap();
	await page.waitForFunction(() => document.querySelector(".chat-arrow:enabled"));
	await page.evaluate(() => { window.launchLab.modes = ["default"]; });
	await button("Chat settings").tap();
	await page.getByLabel("Agent", { exact: true }).selectOption("claude-code");
	await button(/^Approval policy.*Use agent permissions/).tap();
	assert.ok(await page.getByRole("radio", { name: /^Use agent permissions/ }).isChecked());
	await back();
	await back();
	await first.press("Control+Enter");
	await first.press("Control+Enter");
	await page.waitForFunction(() => window.openings.length === 2);
	assert.deepEqual(await page.evaluate(() => {
		const { harness, approvalMode, expectedApprovalMode, useMemories } = window.openings[1].body;
		return [harness, approvalMode, expectedApprovalMode, useMemories];
	}), ["claude-code", "default", "default", false]);
	await page.evaluate(() => {
		window.silent = true;
		window.accept();
	});
	await page.getByText("Starting chat…").waitFor();
	await page.reload();
	await page.locator('[data-anchor="sent-0"]').getByText("Another idea").waitFor();
	assert.equal(await page.evaluate(() => JSON.parse(sessionStorage.generalRows).length), 2);
	assert.equal(await page.evaluate(() => window.openings.length), 0);

	await back();
	await back();
	await button("General Chat").waitFor();
	await checkRecovery({ page, button, before, capture, back, resize, target });
}

// Restore a pending Claude opening after the model has withdrawn Auto.
async function checkRecovery({ page, button, before, capture, back, resize, target }) {
	await page.evaluate(() => {
		delete sessionStorage.view;
		sessionStorage.generalRows = JSON.stringify([{ restored: true, policy: "auto", texts: ["Another idea"],
			session: { id: "chat-1", kind: "worker", mode: "chat", harness: "claude-code", displayName: "Another idea",
				createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-01T08:00:00Z", prs: [],
				interactionState: "available", statusReadiness: "ready", status: "idle" } }]);
	});
	await page.reload();
	await button("General Chat").tap();
	await button(/^Another idea/).tap();
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await resize(351, 758);
	const reply = page.locator(".reply textarea");
	await reply.fill("Keep this draft");
	await button("More").tap();
	const legacy = before && await button(/Approval policy.*Use agent permissions/).count() > 0;
	await button(legacy ? /Approval policy.*Use agent permissions/ : /Approval policy.*Confirmation required/).tap();
	const choice = page.getByRole("radio", { name: /^Use agent permissions/ });
	assert.ok(await button("Apply").isDisabled());
	if (before) {
		assert.equal(await choice.isDisabled(), legacy);
		await capture("ux44-recovery-before-cover");
		await resize(692, 716);
		await capture("ux44-recovery-before-unfolded");
		return;
	}
	assert.equal(await choice.isChecked(), false);
	await capture("ux44-recovery-cover");
	await choice.tap();
	await resize(692, 716);
	assert.ok(await choice.isChecked());
	await target(button("Apply"));
	await capture("ux44-recovery-unfolded");
	await button("Apply").tap();
	await page.getByRole("dialog").waitFor({ state: "hidden" });
	assert.equal(await reply.inputValue(), "Keep this draft");
	assert.deepEqual(await page.evaluate(() => window.confirmations), [
		{ sessionId: "chat-1", configId: "mode", body: { approvalRevision: "e".repeat(64), value: "default" } },
	]);
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(spawn|send|stage|create)/.test(op))), []);
	await button("More").tap();
	await button(/Approval policy.*Use agent permissions/).waitFor();
	await back();
}

async function checkLifecycle({ page, button, before, capture, back, resize, target }) {
	const sessionId = "chat-0";
	const writes = () => page.evaluate(() => window.lifecycleWrites);
	const more = () => button("More").tap();
	const reply = page.locator(".reply textarea");
	async function record(label) {
		for (const size of [[351, 758], [692, 716]]) {
			await resize(...size);
			await capture("lifecycle-" + (before ? "before-" : "after-") + label + "-" + size[0]);
		}
		await resize(351, 758);
	}
	await page.evaluate(id => {
		sessionStorage.noProjects = "1";
		sessionStorage.generalRows = JSON.stringify([{ texts: ["Hi"], task: { taskId: id, revision: 3, epoch: 1, lifecycle: "open" },
			session: { id, kind: "worker", mode: "chat", harness: "codex", displayName: "Hi", taskType: "implementation",
				createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-01T08:00:00Z", prs: [], taskLifecycle: "open",
				interactionState: "available", statusReadiness: "ready", status: "idle", activity: { state: "idle" } } }]);
	}, sessionId);
	await page.reload();
	await resize(351, 758);
	await button("General Chat").tap();
	await button(/^Hi/).tap();
	await reply.waitFor();
	await more();
	await button("Put on hold").waitFor();
	await record("general");
	if (before) return;
	assert.deepEqual(await page.locator(".menu-actions button, .menu-reply button").allTextContents(),
		["Put on hold", "Complete chat", "Archive chat", "Expand reply"]);
	await target(button("Complete chat"));
	await target(button("Archive chat"));
	await page.evaluate(() => window.unrelated());
	await button("Archive chat").tap();
	await button("Stop and archive").tap({ trial: true });
	await record("stop");
	await page.keyboard.press("Tab");
	assert.ok(await button("Cancel").evaluate(el => el === document.activeElement));
	await back();
	await more();
	await button("Complete chat").tap();
	await button("Complete chat").tap({ trial: true });
	await record("complete");
	await resize(351, 758, 1.5);
	await target(button("Cancel"));
	await target(button("Complete chat"));
	await button("Cancel").tap();
	await resize(351, 758);
	assert.deepEqual(await writes(), []);
	await reply.fill("Keep this draft");
	await more();
	await button("Complete chat").tap();
	await page.getByText(/Unsent replies stay/).waitFor();
	await button("Complete chat").tap();
	await page.getByText("Chat marked complete").waitFor();
	await reply.waitFor({ state: "hidden" });
	await more();
	await button("Resume chat").waitFor();
	await button("Archive chat").tap();
	await button("Archive chat").tap();
	await page.getByText("Chat archived").waitFor();
	await button(/^Choose view/).tap();
	await button("Archived").tap();
	await button(/^Hi/).tap();
	await more();
	await button("Resume chat").tap();
	await button("Restore and resume").tap();
	await reply.waitFor();
	assert.equal(await reply.inputValue(), "Keep this draft");
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await more();
	await button("Archive chat").tap();
	await button("Stop and archive").tap({ trial: true });
	await record("light");
	await back();
	// A dropped finish request must not require a retry to unlock Send.
	await page.evaluate(() => { window.dropFinish = true; });
	for (const stop of [false, true]) {
		await more();
		await button(stop ? "Archive chat" : "Complete chat").tap();
		await button(stop ? "Stop and archive" : "Complete chat").tap();
		const check = button("Check task state");
		await check.tap({ trial: true });
		await page.evaluate(() => window.holdNext("getTaskWorkflow"));
		await check.tap();
		await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
		const message = stop ? "Still active" : "Continue after checking";
		await reply.fill(message);
		assert.ok(await button("Send message").isDisabled());
		await page.evaluate(() => window.held.get("getTaskWorkflow")());
		await button("Send message").tap();
		await page.getByText(message, { exact: true }).waitFor();
		assert.equal((await writes()).length, stop ? 6 : 5);
	}
	await page.evaluate(() => { window.dropFinish = false; });
	await more();
	await button("Archive chat").tap();
	await button("Stop and archive").tap();
	await page.getByText("Chat archived").waitFor();
	const calls = await writes();
	assert.deepEqual(calls[6], calls[5]);
	assert.equal(new Set(calls.map(w => w.args.requestId)).size, 6);
	assert.deepEqual(calls.slice(0, 6), ["complete", "archive", "restore", "resumeAgent", "complete", "stop_and_archive"].map((command, i) =>
		command === "resumeAgent" ? { op: command, args: { sessionId, expectedOpenRevision: 6 } } :
			{ op: "applyTaskCommand", args: { sessionId, command, expectedRevision: Math.min(i + 3, 7),
				requestId: calls[i].args.requestId, ...(command === "complete" && { reason: "accepted" }) } }));
	assert.equal(await page.evaluate(() => window.calls.includes("getProjectWorkQueue")), false);
}
