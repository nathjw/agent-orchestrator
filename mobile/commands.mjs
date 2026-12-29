import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export function commandHost() {
	window.commandWrites = [];
	window.testBranch = "field:root";
	const note = (sequence, text, human = false) => ({
		kind: "message", id: "m" + sequence, sequence, text, revision: 1,
		role: human ? "user" : "assistant", origin: human ? "human" : "provider",
		createdAt: new Date(Date.UTC(2026, 1, 12, 12, 30 + Math.floor(sequence / 4))).toISOString(),
	});
	const step = (sequence, activityKind, summary, detail) => ({ kind: "activity", activityKind, summary, detail,
		status: "completed", id: "s" + sequence, sequence, revision: 1 });
	const messages = [note(1, "Map", true), note(3, "I have the trail map. Ready to start."), note(4, "Access?", true),
		note(5, "Open."), note(6, "Check the ford", true),
		note(7, "I’ll check the crossing notes and recent rain reports for the northern trail."),
		note(10, "The ford is closed. Use the footbridge further north. ".repeat(8))];
	const activities = [step(2, "reasoning", "Reasoning", { text: "Checking the trail name." }),
		step(8, "command", "Read", { command: "cat rain.md", output: "Light showers" }),
		step(9, "command", "Read", { command: "cat crossings.md", output: "Closed" })];
	const usage = { contextUsed: 32016, contextWindow: 128000 };
	window.commandReply = (op, args, tasks, reply) => {
		tasks[0].displayName = "Trail";
		const respond = (body, status = 200) => { reply({ body, status }); return true; };
		if (op === "getSessionConversation") return respond({ sessionId: args.sessionId, conversationId: "field",
			activeBranchId: window.testBranch, mode: "chat", harness: "codex", controller: "ready", compactionBranchGuard: true, capabilities: ["compaction"],
			settings: { model: "atlas" }, turns: [], usage, messages, activities, oldestSequence: 1, latestSequence: 10, hasMoreBefore: false });
		if (op === "listSessionConversationSkills") return respond({ skills: (window.skills || []).map(name =>
			({ name, displayName: name, description: "Inspect trail details." })) });
		if (op === "compactSessionConversation" || op === "sendSessionConversationMessage") {
			window.commandWrites.push({ op, args });
			if (op === "compactSessionConversation") usage.contextUsed = 8050;
			return respond(op === "compactSessionConversation" ? {} : { duplicate: false }, 202);
		}
	};
}

export async function checkCommands({ page, before, capture, button, back, metrics }) {
	const field = page.locator(".reply textarea");
	const option = button(/^\/compact Summarise/);
	const pane = page.getByRole("region", { name: "Conversation" });
	const size = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(m => { window.aoWindow = m; window.dispatchEvent(new Event("ao-window")); },
			{ scale, ime: height < 500, hour24: false, hinge });
		await settle(page);
	};
	const record = async name => {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await size(width, height);
			if (name !== "policy") await pane.evaluate(el => el.scrollTop = 0);
			await settle(page);
			await capture((before ? "before-" : "after-") + name + "-" + width);
			if (!before && name === "compact") await reach(option, field, button("Send message"));
		}
	};
	await size(351, 758);
	await button(/River Atlas/).tap();
	await button(/^Trail/).first().tap();
	await field.waitFor();
	assert.ok(await field.evaluate(el => el !== document.activeElement));
	if (!before) {
		const labels = await page.locator("header button, header [role=img]").evaluateAll(rows => rows.map(el => el.getAttribute("aria-label")));
		assert.deepEqual(labels, ["Menu", "Back", "Choose view · Trail · Chat · Codex · Input needed", "Context · 32,016 of 128,000 tokens used", "More"]);
	}
	await pane.evaluate(el => el.scrollTop = 0);
	await button(/^1 step/).tap();
	await page.locator(".step-group > button").first().evaluate(el => Promise.all(el.getAnimations({ subtree: true }).map(a => a.finished)));
	await record("chat");
	await field.fill("/co");
	await record("compact");
	await field.fill("");
	await button("More").tap();
	await button(/Approval policy.*Approve for me/).tap();
	await page.getByRole("switch", { name: "Remember for this project" }).waitFor();
	await record("policy");
	await back();
	if (before) return;

	await size(351, 380);
	await field.fill("/co");
	await reach(option, field, button("Send message"));
	await back();
	assert.equal(await option.count(), 0);
	await field.press("Backspace");
	await option.waitFor();
	await field.press("Escape");
	assert.equal(await option.count(), 0);
	await page.evaluate(() => window.holdNext("listSessionConversationSkills"));
	await field.fill("/co");
	await option.tap();
	assert.equal(await field.inputValue(), "/compact");
	assert.ok(await field.evaluate(el => el === document.activeElement && el.selectionStart === 8));
	assert.deepEqual(await page.evaluate(() => window.commandWrites), []);
	await button("Compact conversation").tap();
	await page.getByText("8.1k / 128k").waitFor();
	assert.equal(await field.inputValue(), "");
	assert.deepEqual(await page.evaluate(() => window.commandWrites), [{ op: "compactSessionConversation", args: {
		sessionId: "river-200", expectedConversationId: "field", expectedActiveBranchId: "field:root",
	} }]);
	await page.evaluate(() => {
		window.held.get("listSessionConversationSkills")();
		window.skills = ["compact", "new", "CLEAR", "btw", "daybreak", "review", "review-pr", "review", "../path"];
	});
	await field.fill("/");
	await button(/^\/review-pr/).waitFor();
	assert.deepEqual(await page.locator(".slash-picker strong").allTextContents(), ["/compact", "/review", "/review-pr"]);
	await field.fill("/rev");
	await button("Send message").tap();
	assert.equal(await field.inputValue(), "/rev");
	assert.equal(await page.evaluate(() => window.commandWrites.length), 1);
	await field.fill("/review");
	await field.press("ArrowDown");
	await field.press("ArrowDown");
	await field.press("Enter");
	assert.equal(await field.inputValue(), "/review-pr");
	await field.pressSequentially(" north --short");
	await field.press("Control+Enter");
	await page.waitForFunction(() => document.querySelector(".reply textarea").value === "");
	assert.equal(await page.evaluate(() => window.commandWrites[1].args.text), "/review-pr north --short");
	await button("More").tap();
	await button("Expand reply").tap();
	await field.fill("/co");
	await reach(option, field, button("Send message"));
	await back();
	await page.getByRole("dialog", { name: "Write reply" }).waitFor();
	await back();
	await field.fill("");
	await size(351, 758);
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: /Compact spacing/ }).click();
	await back();
	await page.reload();
	await field.waitFor();
	assert.ok(await field.evaluate(el => el !== document.activeElement));
	await page.locator('html[data-theme="light"][data-density="normal"]').waitFor({ state: "attached" });
	await field.fill("/co");
	for (const args of [[351, 390, 1.4], [692, 370], [740, 716, 1, { vertical: true, start: 360, end: 380 }]]) {
		await size(...args);
		if (args[3]) {
			await button("More").tap();
			await button("Show list").tap();
			await field.fill("");
			await field.fill("/co");
		}
		await reach(field, button("Send message"), option);
		assert.ok(await page.locator("header").evaluate(el => el.scrollWidth <= el.clientWidth));
		await capture("commands-light-" + args[0]);
	}
	await size(351, 758);
	await field.fill("Keep this draft");
	for (const project of ["Project 1", /River Atlas/]) {
		await button("Menu").tap();
		await button(/Switch project or host/).tap();
		await button(project).tap();
	}
	await field.waitFor();
	assert.equal(await field.inputValue(), "Keep this draft");
	assert.ok(await field.evaluate(el => el !== document.activeElement));
	await field.fill("/compact");
	await page.evaluate(() => {
		const pick = window.aoDocuments.postMessage.bind(window.aoDocuments);
		window.aoDocuments.postMessage = raw => {
			if (JSON.parse(raw).op === "pick") window.selectionReady = () => pick(raw);
			else pick(raw);
		};
	});
	await button("Attach files").tap();
	await page.getByText("Wait for file preparation to finish before compacting.").waitFor();
	await field.press("Control+Enter");
	await page.evaluate(() => window.selectionReady());
	await button(/2 files/).waitFor();
	await page.getByText("Remove files and quotes before compacting.").waitFor();
	assert.ok(await button("Compact conversation").isDisabled());
	await field.press("Enter");
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(compact|send|stage|steer|promote|interrupt)/.test(op))), []);
	await page.reload();
	await button(/2 files/).waitFor();
	assert.equal(await field.inputValue(), "/compact");
	assert.ok(await field.evaluate(el => el !== document.activeElement));
	assert.equal(await option.count(), 0);
	await metrics(false);
	assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(compact|send|stage|steer|promote|interrupt)/.test(op))), []);
}
