import assert from "node:assert/strict";
import { checkHeaderProgress, drawer, reach, settle } from "./screen-space.mjs";

export function stepHost() {
	const rows = Array.from({ length: 24 }, (_, i) => ({
		kind: "activity", id: "s" + (i + 1), sequence: i + 1, activityKind: "command", status: "completed",
		createdAt: new Date(Date.UTC(2026, 0, 1, 12, 0, i)).toISOString(),
		turnId: "survey", summary: "Checked waypoint " + (i + 1), revision: 1, detail: { output: "Accessible" },
	}));
	const edit = (n, props) => Object.assign(rows[n - 1], props);
	const prose = (n, text) => edit(n, { kind: "message", origin: "provider", role: "assistant", text });
	for (let n = 1; n <= 8; n++) prose(n, "Section " + n + ". " + "The ford is closed. ".repeat(10));
	edit(13, { detail: { command: "cat trail.json", output: "North" } });
	edit(14, { activityKind: "mcp_tool", summary: "Grep", detail: { providerToolName: "Grep", input: { pattern: "bridge" }, result: "Found 3" } });
	const output = Array.from({ length: 170 }, (_, i) => String(i + 1).padStart(3, "0")).join("\n") + "\n…\nLast crossing";
	const test = edit(15, { status: "running", summary: "npm test", detail: { command: "npm test", output, outputBytes: 65703 } });
	edit(16, { activityKind: "file_change", summary: "Edited notes", detail: { files: [{ path: "notes.md", status: "modified" }] } });
	edit(17, { turnId: "previous", activityKind: "user_input", status: "pending", requestId: "q", summary: "Which trail should stay open?",
		detail: { inputMode: "form", schema: { type: "object", properties: { trail: { type: "string", title: "Trail" } } } } });
	edit(18, { activityKind: "system", detail: { event: "steer", origin: "human", text: "Keep the bridge open." } });
	for (let i = 19; i <= 22; i++) edit(i, { turnId: i < 21 ? "second" : "third" });
	const body = token => ({ format: "output", bytes: 50000, token: token.repeat(64) });
	edit(19, { detail: { command: "npm run check:trails", rawCommand: "sh -c 'npm run check:trails'", cwd: "/work/atlas", exitCode: 0 },
		bodyRef: body("a") });
	edit(20, { detail: { command: "cat trails.json" }, bodyRef: body("b") });
	window.sections = [];
	window.commandReply = (op, args, tasks, reply) => {
		if (op !== "getSessionConversationSection") return;
		window.sections.push(args);
		const text = args.sequence === 19 ? "Checked the crossings" : "Northern trail";
		const deliver = () => reply({ status: 200, body: { token: args.token, offset: 0, text, next: text.length } });
		if (window.sections.length === 1) reply({ status: 500, body: {} });
		else if (window.sections.length === 2) window.lateSection = deliver;
		else deliver();
		return true;
	};
	const thought = edit(23, { activityKind: "reasoning", summary: "Reasoning", status: "running", detail: { text: "Checking the northern approach." } });
	prose(24, "The lower track is closed. ".repeat(65));
	edit(24, { turnId: "second" });
	window.stepRevision = (done = false) => {
		test.detail.output += "\nMore lines";
		thought.detail.text += " Checking the detour.";
		test.revision++;
		thought.revision++;
		if (done) test.status = thought.status = "completed";
		window.burstEvents();
	};
	window.splitSteps = (n = 13) => {
		edit(n, { status: "failed", revision: 10 });
		window.burstEvents();
	};
	window.largeSteps = () => {
		for (let i = 0; i < 900; i++) rows.push({
			kind: "activity", id: crypto.randomUUID(), sequence: 25 + i, activityKind: "command",
			createdAt: new Date(Date.UTC(2026, 0, 1, 12, 1, i)).toISOString(),
			turnId: "large", status: "completed", revision: 1, summary: "Waypoint " + i, detail: { output: "Crossing " + i },
		});
		window.burstEvents();
	};
	window.stepPage = args => {
		const earlier = !!args.beforeSequence;
		const page = earlier ? rows.slice(0, 12) : rows.slice(12);
		return { sessionId: args.sessionId, mobilePage: true, conversationId: "steps", mode: "chat", controller: "busy",
			turns: [{ id: "survey", state: "running" }], messages: page.filter(m => m.kind === "message"),
			activities: page.filter(m => m.kind === "activity"), latestSequence: rows.length, oldestSequence: page[0].sequence, hasMoreBefore: !earlier };
	};
}

async function scroll(page, target) {
	await target.evaluate(el => el.scrollIntoView({ block: "start" }));
	await settle(page);
}

export async function checkSteps({ page, button, before, capture, back }) {
	const size = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500 });
		await settle(page);
	};
	await size(351, 758);
	await button(/River Atlas/).tap();
	await button(/Survey creek/).tap();
	const pane = page.getByRole("region", { name: "Conversation" });
	const pair = pane.locator('[data-start="s19"]');
	const parent = pair.locator(":scope > button");
	await scroll(page, parent);
	await parent.tap();
	const first = pair.locator('[data-anchor="s19"]');
	const second = pair.locator('[data-anchor="s20"]');
	const call = first.locator("button.step-title");
	const sibling = second.locator("button.step-title");
	const outputLink = first.getByRole("button", { name: "Read full output" });
	const countReads = () => page.evaluate(() => window.sections.map(r => r.sequence));
	const record = async state => {
		for (const [w, h] of [[351, 758], [692, 716]]) {
			await size(w, h);
			await scroll(page, pair);
			await pair.evaluate(el => Promise.all(el.getAnimations({ subtree: true }).map(a => a.finished)));
			await capture([before ? "before" : "after", state, w].join("-"));
		}
	};
	await record("collapsed");
	if (!before) {
		assert.doesNotMatch(await pair.ariaSnapshot(), /Read full output|Command|Working directory|npm run/);
		assert.equal(await pair.getByRole("button").count(), 3);
		await reach(parent, call, sibling);
	}
	await call.tap();
	await record("expanded");
	if (before) return;
	assert.deepEqual(await countReads(), []);
	assert.equal(await sibling.getAttribute("aria-expanded"), "false");
	assert.equal(await pair.getByText("Read full output").count(), 1);
	assert.equal(await first.getByLabel("Command").textContent(), "npm run check:trails");
	await reach(call, outputLink, sibling);
	await call.focus();
	await page.keyboard.press("Tab");
	assert.equal(await first.getByLabel("Command").evaluate(el => el === document.activeElement), true);
	await page.keyboard.press("Tab");
	assert.ok(await outputLink.evaluate(el => el === document.activeElement));
	await outputLink.press("Enter");
	await button("Retry section").tap();
	await checkHeaderProgress(page, "Loading section…");
	assert.deepEqual(await countReads(), [19, 19]);
	await back();
	assert.ok(await outputLink.evaluate(el => el === document.activeElement));
	await call.tap();
	assert.equal(await first.getByRole("button").count(), 1);
	await sibling.tap();
	await second.getByText("Read full output").tap();
	await page.getByText("Northern trail").waitFor();
	await page.evaluate(() => window.lateSection());
	await settle(page);
	assert.doesNotMatch(await page.getByRole("dialog").innerText(), /Checked the crossings/);
	await back();
	assert.equal(await call.getAttribute("aria-expanded"), "false");
	assert.deepEqual(await countReads(), [19, 19, 20]);
	await sibling.tap();
	await call.tap();
	await size(351, 758, 1.4);
	await scroll(page, pair);
	await reach(outputLink, parent);
	assert.equal(await pane.evaluate(el => el.scrollWidth), 351);
	await size(351, 758);
	await outputLink.tap();
	await page.getByText("Checked the crossings").waitFor();
	await capture("after-verified-output");
	await back();
	await call.tap();
	assert.ok(await call.evaluate(el => el === document.activeElement));
	await parent.tap();
	assert.deepEqual(await countReads(), [19, 19, 20, 19]);
	const group = pane.locator(".step-group").first();
	const head = group.locator(":scope > button");
	await scroll(page, head);
	await head.tap();
	await settle(page);
	for (const [w, h] of [[351, 758], [692, 716]]) {
		await size(w, h);
		await scroll(page, group);
		await capture("after-steps-" + w);
	}
	assert.equal(await group.locator("pre").count(), 0);
	assert.deepEqual(await group.locator("strong").allTextContents(), ["Read trail.json", "Searched for bridge", "Running tests", "Edited notes.md"]);
	assert.deepEqual(await group.locator(".step-title small").allTextContents(), ["Running"]);
	assert.equal(await pane.locator(".step-group").count(), 4);
	assert.deepEqual(await head.evaluate(el => [getComputedStyle(el).position, getComputedStyle(el).boxShadow,
		getComputedStyle(el, "::after").borderTopWidth]), ["sticky", "none", "1px"]);
	assert.match(await pane.innerText(), /Which trail.*Keep the bridge open.*2 steps.*2 steps/s);
	const thinking = pane.locator('[data-start="s23"] > button');
	await scroll(page, thinking);
	assert.doesNotMatch(await thinking.innerText(), /Thinking/);
	const line = page.locator(".chat-work");
	await line.getByText("Thinking…").waitFor();
	await capture("after-thinking");
	await pane.evaluate(el => { el.scrollTop = 0; });
	await settle(page);
	assert.equal(await line.innerText(), "Thinking…");
	await scroll(page, group);
	await button(/^Running tests/).press("Enter");
	assert.equal(await group.getByLabel("Command").textContent(), "npm test");
	const output = button(/Partial output · 65,703 bytes on host/);
	await output.waitFor();
	await output.evaluate(el => Promise.all(el.parentElement.getAnimations().map(a => a.finished)));
	await reach(output);
	await capture("step-parts");
	await page.evaluate(() => window.stepRevision());
	await page.waitForFunction(() => window.calls.filter(op => op === "getSessionConversation").length > 1);
	assert.equal(await pane.getByText(/Checking the detour/).count(), 0);
	assert.equal(await thinking.getAttribute("aria-expanded"), "false");
	await thinking.click();
	await button(/^Thinking/).click();
	await pane.getByText(/Checking the detour/).waitFor();
	assert.equal(await output.getAttribute("aria-expanded"), "false");
	await output.tap();
	await group.getByText(/More lines/).waitFor();
	const test = group.locator('[data-anchor="s15"] > .step-title');
	await test.tap();
	assert.equal(await output.count(), 0);
	assert.equal(await group.getByText(/More lines/).count(), 0);
	await test.tap();
	assert.equal(await output.getAttribute("aria-expanded"), "false");
	await output.tap();
	await group.getByText(/More lines/).waitFor();
	assert.equal(await group.locator("pre").count(), 2);
	await page.evaluate(() => window.stepRevision(true));
	await button(/^Thought/).waitFor();
	await button(/^4 steps/).waitFor();
	await line.getByText("Working…").waitFor();
	assert.equal(await output.getAttribute("aria-expanded"), "true");
	await button("Earlier messages").tap();
	await button(/^8 steps/).waitFor();
	assert.deepEqual(await group.locator(".step").evaluateAll(rows => rows.map(r => Number(r.dataset.sequence))), [9,10,11,12,13,14,15,16]);
	assert.equal(await output.getAttribute("aria-expanded"), "true");
	await scroll(page, output);
	const box = await pane.boundingBox();
	await page.mouse.move(box.x + 40, box.y + box.height / 2);
	await page.mouse.wheel(0, Math.ceil(3 * box.height));
	await page.waitForFunction(() => document.querySelector(".step-body pre:not([aria-label])").getBoundingClientRect().top < -1000);
	await settle(page);
	await back();
	await button(/Survey creek/).tap();
	await output.waitFor();
	await button(/^8 steps/).waitFor();
	assert.equal(await output.getAttribute("aria-expanded"), "true");
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await page.emulateMedia({ reducedMotion: "reduce" });
	for (const [w, h, scale] of [[692, 716], [351, 758], [351, 471, 1.4], [692, 425, 1.4], [351, 275, 1.4], [758, 351], [351, 758]]) {
		await size(w, h, scale);
		const rect = await pane.boundingBox();
		assert.ok((await group.boundingBox()).y < rect.y - 2 * rect.height);
		assert.ok(Math.abs((await head.boundingBox()).y - rect.y) < 1);
		await reach(head);
		assert.ok(await pane.evaluate(el => el.scrollWidth === el.clientWidth));
		await capture("pinned-" + w + "-" + h);
	}
	// Tap the measured coordinates directly. No locator auto-scroll.
	const hit = await head.boundingBox();
	await page.touchscreen.tap(hit.x + hit.width - 12, hit.y + hit.height / 2);
	await settle(page);
	await reach(head);
	assert.equal(await head.getAttribute("aria-expanded"), "false");
	assert.ok(await head.evaluate(el => document.activeElement === el));
	assert.equal(await group.locator("pre").count(), 0);
	assert.ok(await pane.evaluate(el => el.scrollTop > 300));
	await button("Jump to latest").waitFor();
	await page.keyboard.press("Enter");
	assert.equal(await output.getAttribute("aria-expanded"), "true");
	await scroll(page, button(/^2 steps/).first());
	assert.ok((await head.boundingBox()).y + hit.height <= (await pane.boundingBox()).y);
	// A late failure splits the run while the reader is deep in step 15.
	await scroll(page, output);
	await page.mouse.wheel(0, Math.ceil(3 * (await pane.boundingBox()).height));
	await page.waitForFunction(() => document.querySelector(".step-body pre:not([aria-label])").getBoundingClientRect().top < -1000);
	await settle(page);
	const result = pane.locator(".step-body pre:not([aria-label])");
	const prior = await result.boundingBox();
	await page.evaluate(() => window.splitSteps());
	const segment = button(/^3 steps/);
	await segment.waitFor();
	await settle(page);
	assert.equal(await segment.getAttribute("aria-expanded"), "true");
	assert.equal(await output.getAttribute("aria-expanded"), "true");
	assert.ok(Math.abs((await result.boundingBox()).y - prior.y) < 1);
	await reach(segment);
	await segment.tap();
	await settle(page);
	assert.equal(await segment.getAttribute("aria-expanded"), "false");
	assert.equal(await result.count(), 0);
	await button("Jump to latest").tap();
	await settle(page);
	assert.ok(await pane.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight < 2));
	// A second split after explicit collapse must leave the failed row folded.
	await page.evaluate(() => window.splitSteps(15));
	const failed = pane.locator('[data-anchor="s15"]');
	await failed.getByText("Failed").waitFor();
	assert.equal(await failed.locator("button").getAttribute("aria-expanded"), "false");
	assert.equal(await result.count(), 0);
	await page.evaluate(() => window.largeSteps());
	const large = pane.locator('[data-start-sequence="25"]');
	const toggle = large.locator(":scope > button");
	await toggle.tap();
	assert.equal(await large.locator(".step").count(), 900);
	assert.equal(await large.locator("pre").count(), 0);
	await large.locator(".step-title").last().tap();
	await large.locator(".step-part").tap();
	await large.getByText("Crossing 899").waitFor();
	await settle(page);
	await reach(toggle);
	await toggle.tap();
	assert.equal(await large.locator(".step").count(), 0);
	console.log("Steps passed across folds, Back, prepend, streaming, open and closed splits, 900 UUIDs, rotation and reduced motion");
}
