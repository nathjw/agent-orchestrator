import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

// Synthetic host only. The base bundle receives the same over-limit entry
// through the legacy transport, the current one receives its projection.
export function largeHost(before) {
	const intro = "I checked both approaches to the northern creek crossing.";
	const section = "## Ridge track\n\nThe ridge is the shorter route. Follow the blue markers until the path turns east above the creek.";
	const report = intro + "\n\n" + section + "\n\nThe steps are dry and the handrail is in place. Take care on the loose gravel just past the bend.\n\n" +
		"## Lower ford\n\nThe lower path crosses open water after rain. Use the footbridge upstream until the water falls.\n\nThe return track meets the main trail just beyond the picnic area. Look for the new sign by the gate.\n\n";
	const reply = [report, "## Field notes\n\n[Crossing map](https://example.invalid/map)\n\n", "~~~txt\n", ...Array(60).fill("Survey result 🧭\n".repeat(600)), "~~~"];
	const log = ["Ridge track passed\n", ...Array(90).fill("Lower ford closed\n".repeat(500))];
	const size = text => new TextEncoder().encode(text).length;
	const ref = (format, parts) => ({ format, token: (format === "output" ? "a" : "b").repeat(64),
		bytes: size(parts.join("")), truncated: false, partial: false });
	const output = ref("output", log), markdown = ref("markdown", reply);
	const stamp = (sequence, minute) => ({ sequence, id: "row" + sequence, revision: 1, createdAt: "2026-11-01T21:" + minute + ":00Z" });
	const msg = (seq, minute, text, human = false) => ({ ...stamp(seq, minute), kind: "message", role: human ? "user" : "assistant",
		origin: human ? "human" : "provider", text });
	const steps = [3, 4, 5].map(n => ({ ...stamp(n, 41), kind: "activity", activityKind: "command", summary: "Read trail data",
		status: "completed", detail: { command: "cat route-" + n + ".json" } }));
	const latest = { ...msg(6, 42, intro + "\n\n" + section), bodyRef: markdown };
	window.largeReads = [];
	window.largeReply = (op, args, respond) => {
		if (op === "getSessionConversationSection") {
			const parts = args.token === output.token ? log : reply;
			let offset = 0;
			for (const text of parts) {
				if (args.offset === offset) {
					const body = { token: args.token, offset, text, next: offset + size(text) };
					return respond({ status: 200, body }), true;
				}
				offset += size(text);
			}
			throw new Error("Unexpected section offset");
		}
		if (op !== "getSessionConversation") return false;
		window.largeReads.push(args.limit);
		if (before && markdown.bytes > 524288) return respond({ failure: "LIMIT" }), true;
		const earlier = !!args.beforeSequence;
		const messages = earlier ? [msg(1, 38, "I’ll compare both tracks.")] : [msg(2, 40, "Which crossing should we use after rain?", true), latest];
		if (window.showLog && !earlier) {
			messages.splice(1, 1, msg(6, 42, "The ridge track is open. Take the marked path to the bridge."),
				msg(7, 43, "Where do we turn?", true), msg(8, 43, "Turn east at the last blue marker. The bridge is visible from the bend."));
			Object.assign(steps[2], { summary: "Ran tests", detail: { command: "npm test", output: "Ridge…", outputBytes: output.bytes }, bodyRef: output });
		}
		return respond({ status: 200, body: { sessionId: args.sessionId, mobilePage: true, conversationId: "survey", activeBranchId: "main",
			usage: { contextUsed: 48000, contextWindow: 128000 }, mode: "chat", controller: "ready", turns: [],
			oldestSequence: earlier ? 1 : 2, latestSequence: window.showLog ? 8 : 6, hasMoreBefore: !earlier, messages, activities: earlier ? [] : window.showLog ? steps.slice(-1) : steps } }), true;
	};
}

export async function checkLarge({ page, button, before, capture, back }) {
	const resize = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(value => {
			window.aoWindow = value;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: false, hour24: false, hinge });
		await settle(page);
	};
	const sizes = [[351, 758], [692, 716]];
	async function show(state) {
		for (const size of sizes) {
			await resize(...size);
			await capture(state + "-" + size[0]);
		}
	}
	await resize(...sizes[0]);
	await button(/River Atlas/).tap();
	await button(/Survey creek/).tap();
	if (before) {
		await page.getByText(/response is too large/).waitFor();
		assert.deepEqual(await page.evaluate(() => window.largeReads), [12, 4, 1]);
		await show("before");
		return;
	}
	const field = page.locator(".reply textarea").first();
	const reader = button("Read full reply");
	await reader.waitFor();
	assert.equal(await field.evaluate(el => el === document.activeElement), false);
	await show("thread");
	await field.fill("Keep this draft");
	await field.evaluate(el => el.setSelectionRange(2, 5));
	await reader.tap();
	await button("Load more").waitFor();
	await show("reading");
	await button("Load more").tap();
	await button("Crossing map").waitFor();
	await resize(740, 716, 1.4, { vertical: true, start: 360, end: 380 });
	assert.ok((await page.getByRole("dialog").boundingBox()).width <= 360);
	await capture("reader-hinge");
	await resize(351, 376, 1.4);
	await capture("reader-short");
	await back();
	assert.equal(await field.inputValue(), "Keep this draft");
	assert.deepEqual(await field.evaluate(el => [el.selectionStart, el.selectionEnd]), [2, 5]);
	await field.fill("");
	await resize(...sizes[0]);
	await page.evaluate(() => { window.showLog = true; window.burstEvents(); });
	await button(/1 step.*tests/i).tap();
	const output = button("Read full output");
	await output.waitFor();
	await page.evaluate(() => Promise.all(document.getAnimations().filter(a => a.playState === "running" && a.effect.getTiming().iterations === 1).map(a => a.finished)));
	assert.equal(await page.getByLabel("Command", { exact: true }).textContent(), "npm test");
	await show("older");
	await output.tap();
	await page.getByText("Ridge track passed").waitFor();
	await capture("output");
	await button("Return to conversation").tap();
	await button("Earlier messages").tap();
	await page.getByText("I’ll compare both tracks.").waitFor();
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: /Compact spacing/ }).click();
	await back();
	await resize(351, 758, 1.25);
	await capture("light-regular");
	for (const control of [output, button("Earlier messages")]) assert.ok((await control.boundingBox()).height >= 48);
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
	console.log("Large conversation, reader, output, fold, Back and earlier history passed");
}
