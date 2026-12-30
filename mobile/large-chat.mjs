import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

// Synthetic host only. Exercise the host conflict separately from the native limit.
export function largeHost() {
	const intro = ":robot: I checked both approaches to the northern creek crossing. Label `:robot:`.";
	const section = "## Ridge track\n\nThe ridge is the shorter route. Follow the blue markers until the path turns east above the creek.";
	const report = intro + "\n\n" + section + "\n\nThe steps are dry and the handrail is in place. Take care on the loose gravel just past the bend.\n\n" +
		"## Lower ford\n\nThe lower path crosses open water after rain. Use the footbridge upstream until the water falls.\n\nThe return track meets the main trail just beyond the picnic area. Look for the new sign by the gate.\n\n";
	const reply = [report + ":white_check_", "mark: `:white_check_mark:`\n\n## Field notes\n\n[Crossing map](https://example.invalid/map)\n\n", "~~~txt\n", ...Array(60).fill("Survey result 🧭\n".repeat(600)), "~~~"];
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
	window.prepareTaskRows = tasks => { tasks[0].displayName = "Creek survey"; };
	window.largeReads = [];
	window.historyReads = [];
	window.pageFailure = "latest";
	const crossing = (sequence, minute, text, human) => ({ ...msg(sequence, minute, text, human), turnId: "creek",
		createdAt: "2026-11-01T23:0" + minute + ":00Z" });
	const current = [
		crossing(3, 3, "Which crossing should we use after rain?", true),
		crossing(4, 3, "I’ll compare the two tracks and check the river report."),
		crossing(8, 4, "**Take the northern footbridge.** The ford is still underwater.\n\nFollow the blue markers along the ridge. Turn east at the last sign and rejoin the creek path after the bridge."),
	];
	const comparison = "Yes. I’ve kept the full comparison available below, including the earlier results and screenshots.";
	const reportParts = [comparison + "\n\n", ...Array(6).fill("Survey result 🧭\n".repeat(600)), "Final survey result"];
	const settings = ["Survey settings", ...Array(18).fill("Model ".repeat(2300)), "Last setting"];
	const details = { ...ref("metadata", settings), token: "c".repeat(64), pageLimit: 12 };
	window.detailReads = [];
	window.largeReply = (op, args, respond) => {
		if (window.pageFailure === "projected" && op === "getSessionConversation") {
			window.largeReads.push(args.limit);
			return respond({ status: 200, body: {
				sessionId: args.sessionId, mobilePage: true, conversationId: "survey", activeBranchId: "main",
				mode: "chat", controller: "ready", turns: [], activities: [], metadataRef: details, desktopDetails: true,
				oldestSequence: 1, latestSequence: 4, hasMoreBefore: false, messages: [
					msg(1, 37, "Can I keep using the chat while the full report loads?", true),
					{ ...msg(2, 38, comparison), bodyRef: ref("markdown", reportParts) },
					msg(3, 40, "Please include the queue history too.", true),
					msg(4, 41, "I’ll compare the active and completed lanes and include both sets of results."),
				],
			} }), true;
		}
		if (op === "getSessionConversationSection") {
			window.detailReads.push(args);
			const parts = args.token === output.token ? log : args.token === details.token ? settings :
				window.pageFailure === "projected" ? reportParts : reply;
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
		if (window.pageFailure === "legacy" && markdown.bytes > 524288) {
			window.largeReads.push(args.limit);
			return respond({ failure: "LIMIT" }), true;
		}
		if (window.pageFailure) {
			const earlier = !!args.beforeSequence;
			if (earlier) window.historyReads.push([args.beforeSequence, args.limit]);
			else window.largeReads.push(args.limit);
			if (window.pageFailure === "latest" || earlier && window.pageFailure === "history")
				return respond({ status: 409, body: { code: "CHAT_PAGE_METADATA_LIMIT" } }), true;
			return respond({ status: 200, body: { sessionId: args.sessionId, mobilePage: true, conversationId: "crossing", activeBranchId: "main",
				usage: { contextUsed: 48000, contextWindow: 128000 }, mode: "chat", controller: "ready", turns: [],
				oldestSequence: earlier ? 1 : 3, latestSequence: 8, hasMoreBefore: !earlier,
				messages: earlier ? [crossing(1, 2, "Use yesterday’s field notes.", true), crossing(2, 2, "The ranger confirmed the bridge opened on Friday.")] : current,
				activities: earlier ? [] : steps.map((item, i) => ({ ...item, id: "step" + i, sequence: 5 + i,
					summary: "Read route-" + (5 + i) + ".json", detail: { command: "cat route-" + (5 + i) + ".json" } })),
			} }), true;
		}
		window.largeReads.push(args.limit);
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
	const task = button(/Creek survey/);
	const field = page.locator(".reply textarea").first();
	const retry = button("Retry conversation");
	const limits = [12, 4, 1];
	await page.evaluate(base => { window.pageFailure = base ? "latest" : "projected"; }, before);
	await task.tap();
	const link = button("Read full reply");
	await (before ? retry : link).waitFor();
	assert.deepEqual(await page.evaluate(() => window.largeReads), before ? limits : [12]);
	assert.deepEqual(await page.evaluate(() => window.detailReads), []);
	for (const mode of ["dark", "light", "enlarged"]) {
		if (mode === "light") {
			await button("Menu").tap();
			await button("Settings").tap();
			await page.getByLabel("Light").check();
			await back();
		}
		for (const size of sizes) {
			await resize(...size, mode === "enlarged" ? 1.4 : 1);
			assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
			assert.ok((await (before ? retry : link).boundingBox()).height >= 48);
			if (!before) {
				assert.ok(await field.isEditable());
				assert.ok((await button("Send message").boundingBox()).height >= 48);
			}
			await capture((before ? "before" : "after") + "-" + mode + "-" + size[0]);
		}
	}
	if (before) return;
	await resize(...sizes[0]);
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByLabel("Dark").check();
	await back();
	await field.fill("Keep reading");
	await link.tap();
	await button("Load more").waitFor();
	await capture("report");
	for (let i = 0; i < 12 && !await page.getByText("End of reply").count(); i++) {
		await button("Load more").tap();
		await settle(page);
	}
	await page.getByText("End of reply").waitFor();
	assert.match(await page.locator(".full-reply").innerText(), /Final survey result/);
	await back();
	await button("More").tap();
	await button("Conversation details").tap();
	await button("Load more").waitFor();
	assert.deepEqual(await page.evaluate(() => {
		const { sequence, pageLimit, offset } = window.detailReads.at(-1);
		return [sequence, pageLimit, offset];
	}), [0, 12, 0]);
	await back();
	assert.equal(await field.inputValue(), "Keep reading");
	await field.fill("");
	await back();
	await page.evaluate(() => { window.pageFailure = "legacy"; window.largeReads = []; });
	await task.tap();
	await retry.waitFor();
	assert.deepEqual(await page.evaluate(() => window.largeReads), limits);
	await back();
	await page.evaluate(() => { window.pageFailure = "latest"; window.largeReads = []; });
	await task.tap();
	await retry.waitFor();
	assert.equal(await field.count(), 0);
	assert.deepEqual(await page.evaluate(() => window.largeReads), limits);
	await show("latest");
	await page.evaluate(() => { window.pageFailure = "history"; });
	await retry.tap();
	await field.fill("Add this to the map.");
	await resize(...sizes[0]);
	await field.evaluate(el => el.setSelectionRange(4, 8));
	await button("Earlier messages").tap();
	const earlier = button("Retry earlier messages");
	await earlier.waitFor();
	assert.deepEqual(await page.evaluate(() => window.historyReads), limits.map(n => [3, n]));
	assert.equal(await button("Send message").isEnabled(), true);
	assert.deepEqual(await field.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 8, true]);
	await field.blur();
	await show("history");
	assert.equal(await retry.count(), 0);
	assert.ok((await earlier.boundingBox()).height >= 48);
	await button("Attach files").tap();
	await button(/^2 files/).waitFor();
	await field.focus();
	await field.evaluate(el => el.setSelectionRange(4, 8));
	await resize(...sizes[0]);
	await resize(...sizes[1]);
	await page.evaluate(() => { window.burstEvents(); });
	await page.waitForFunction(() => window.largeReads.length === 5);
	await page.evaluate(() => { window.pageFailure = "recovered"; window.holdNext("getSessionConversation"); });
	await earlier.tap();
	await page.waitForFunction(() => window.held.has("getSessionConversation"));
	assert.ok(await earlier.isDisabled());
	await page.evaluate(() => window.held.get("getSessionConversation")());
	await page.getByText("The ranger confirmed the bridge opened on Friday.").waitFor();
	assert.ok(await button(/^2 files/).isVisible());
	assert.deepEqual(await page.evaluate(() => window.historyReads), [12, 4, 1, 12].map(n => [3, n]));
	assert.equal(await earlier.count(), 0);
	assert.equal(await button("Earlier messages").count(), 0);
	assert.equal(await field.inputValue(), "Add this to the map.");
	assert.deepEqual(await field.evaluate(el => [el.selectionStart, el.selectionEnd, el === document.activeElement]), [4, 8, true]);
	await field.fill("");
	await back();
	await resize(...sizes[0]);
	await page.evaluate(() => { window.pageFailure = ""; });
	await task.tap();
	const reader = button("Read full reply");
	await reader.waitFor();
	assert.equal(await field.evaluate(el => el === document.activeElement), false);
	await show("thread");
	assert.match(await page.locator(".message-text").last().innerText(), /🤖 I checked.*Label :robot:/);
	await field.fill("Keep this draft");
	await field.evaluate(el => el.setSelectionRange(2, 5));
	await reader.tap();
	await button("Load more").waitFor();
	await show("reading");
	await button("Load more").tap();
	await button("Crossing map").waitFor();
	const readerText = await page.locator(".full-reply").innerText();
	assert.match(readerText, /🤖 I checked.*Label :robot:/);
	assert.match(readerText, /✅ :white_check_mark:/);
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
	assert.equal(await output.count(), 0);
	await button(/^Ran tests/).tap();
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
	console.log("Latest and earlier page recovery, draft, files, large conversation, reader, output, fold and Back passed");
}
