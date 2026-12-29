import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export function activityHost() {
	let phase = "working";
	window.setPhase = value => { phase = value; window.burstEvents(); };
	window.commandReply = (op, args, tasks, reply) => {
		Object.assign(tasks[0], { displayName: "Trail survey", status: "working", taskType: "implementation", artifactFiles: [] });
		if (op !== "getSessionConversation") return;
		const turn = { id: "survey", state: phase === "finished" ? "completed" : "running", providerTurnId: "trail" };
		const at = new Date();
		at.setHours(9, 15, 0, 0);
		const row = sequence => ({ sequence, id: "entry-" + sequence, revision: 1, turnId: turn.id, createdAt: at.toISOString() });
		const note = (sequence, text, human = false) => ({ ...row(sequence), kind: "message", text,
			role: human ? "user" : "assistant", origin: human ? "human" : "provider" });
		const read = (sequence, path) => ({ ...row(sequence), kind: "activity", activityKind: "command",
			summary: "Read", status: "completed", detail: { command: "cat " + path, output: "Footbridge open" } });
		const messages = [note(1, "Check the route for tomorrow", true),
			note(2, "I’ll compare the trail map with the latest river report and check which crossings are open."),
			note(8, "The lower ford is closed. I’ll check the northern approach for a safe detour.")];
		const activities = [read(3, "trail.md"), read(4, "map.md"),
			{ ...read(5, ""), status: "failed", detail: { command: "npm test", exitCode: 1 } },
			read(6, "forecast.md"), read(7, "river.md"), read(9, "bridge.md"), read(10, "detour.md")];
		if (phase === "compacting" || phase === "finished") {
			const done = phase === "finished";
			activities.push({ ...row(11), kind: "activity", activityKind: "system", revision: done ? 2 : 1,
				status: done ? "completed" : "running", summary: done ? "Compacted the conversation history" : "Compacting conversation history",
				detail: { event: done ? "compaction" : "compaction.started" } });
		}
		if (phase === "tool") activities.push({ ...read(11, "signs.md"), status: "running" });
		if (phase === "stream") messages.push({ ...note(12, "The bridge is open. ".repeat(120)), streaming: true });
		reply({ status: 200, body: { sessionId: args.sessionId, conversationId: "field", activeBranchId: window.nextBranch ? "next" : "field:root",
			harness: "codex", mode: "chat", settings: {}, controller: turn.state === "completed" ? "ready" : "busy",
			usage: { contextUsed: phase === "finished" ? 16000 : 98000, contextWindow: 128000 },
			turns: [turn], messages, activities, latestSequence: phase === "working" ? 10 : phase === "stream" ? 12 : 11,
			oldestSequence: 1, hasMoreBefore: false } });
		return true;
	};
}

export async function checkActivity({ page, button, before, capture, back }) {
	const pane = page.getByRole("region", { name: "Conversation" });
	const field = page.locator(".reply textarea");
	const line = page.locator(".chat-work");
	const lattice = page.locator(".chat-lattice");
	const views = button(/^Choose view/);
	const menu = page.getByRole("dialog", { name: "Views" });
	const choose = phase => page.evaluate(value => window.setPhase(value), phase);
	const size = async (width, height, scale = 1, hinge = null) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(value => {
			window.aoWindow = value;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500, hinge });
		await settle(page);
	};
	const sizes = [[351, 758], [692, 716]];
	const record = async (state, prefix = before ? "before" : "after") => {
		for (const [width, height] of sizes) {
			await size(width, height);
			await capture([prefix, state, width].join("-"));
			if (before) continue;
			if (state === "views") {
				const box = await menu.locator(".sheet-content").boundingBox();
				assert.deepEqual(box, { x: 10, y: 56, width: Math.min(width - 20, 352), height: 254 });
				const rows = menu.locator(".panel-list button");
				assert.deepEqual(await rows.allTextContents(), ["Chat", "Run", "Changes", "Team1", "Details"]);
				await reach(...await rows.all());
				continue;
			}
			await reach(field, button("Attach files"), button(state === "finished" ? "Send message" : "Queue message"));
			const reading = await pane.boundingBox();
			const composer = await page.locator(".reply").boundingBox();
			const active = state !== "finished";
			assert.equal(await lattice.count(), Number(active));
			assert.equal(composer.y - reading.y - reading.height, active ? 33 : 0);
			if (active) {
				const icon = await lattice.boundingBox();
				assert.equal(icon.x, width === 351 ? 17 : 22);
				assert.equal((await line.boundingBox()).y + 33, composer.y);
			}
		}
	};
	await size(...sizes[0]);
	await button(/River Atlas/).tap();
	await button(/^Trail survey/).first().tap();
	await field.waitFor();
	await record("working");
	if (!before) {
		assert.equal(await line.innerText(), "Working…");
		await page.waitForFunction(() => document.querySelector(".chat-work .in-view"));
		const trail = lattice.locator("[data-trail-step]").first();
		await trail.evaluate(el => {
			window.trail = el.getAnimations()[0];
			window.changes = 0;
			new MutationObserver(() => window.changes++).observe(el.closest(".chat-work").querySelector("[aria-live]"),
				{ childList: true, characterData: true, subtree: true });
			window.burstEvents();
		});
		await page.waitForFunction(() => window.calls.filter(op => op === "getSessionConversation").length >= 2);
		await settle(page);
		assert.ok(await trail.evaluate(el => window.changes === 0 && window.trail === el.getAnimations()[0] && window.trail.currentTime > 0));
	}
	await choose("compacting");
	await page.getByText("Compacting conversation…", { exact: true }).waitFor();
	await record("compacting");
	if (!before) {
		assert.doesNotMatch(await pane.innerText(), /Update · Running|Compacting conversation/);
		await page.emulateMedia({ reducedMotion: "reduce" });
		assert.deepEqual(await lattice.evaluate(el => [el.getAnimations({ subtree: true }).length,
			getComputedStyle(el.querySelector("[data-trail-step]")).opacity]), [0, "0.45"]);
		await capture("reduced-motion");
		await page.emulateMedia({ reducedMotion: "no-preference" });
	}
	await choose("finished");
	await page.getByText("16k / 128k").waitFor();
	await record("finished");
	await views.tap();
	await menu.waitFor();
	await record("views");
	if (before) return;
	await size(740, 716, 1, { vertical: true, start: 331, end: 360 });
	assert.equal((await menu.locator(".sheet-content").boundingBox()).x, 370);
	await reach(button("Details"));
	await capture("views-hinge");
	await size(351, 252, 1.4);
	await button("Details").scrollIntoViewIfNeeded();
	await reach(button("Details"));
	await capture("views-short");
	await back();
	assert.ok(await views.evaluate(el => document.activeElement === el));
	await size(...sizes[0]);
	await button("Menu").tap();
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await page.getByRole("switch", { name: "Compact spacing" }).tap();
	await back();
	await page.getByText("Conversation compacted").waitFor();
	assert.deepEqual(await page.locator("html").evaluate(el => [el.dataset.theme, el.dataset.density]), ["light", "normal"]);
	await record("finished", "light");
	await views.tap();
	await record("views", "light");
	await page.touchscreen.tap(20, 24);
	await menu.waitFor({ state: "hidden" });
	assert.ok(await views.evaluate(el => document.activeElement === el));
	// Use a fresh turn on a fresh branch, reusing the activity IDs.
	await page.evaluate(() => window.nextBranch = true);
	await choose("working");
	await line.getByText("Working…").waitFor();
	await record("working", "light");
	await choose("compacting");
	await line.getByText("Compacting conversation…").waitFor();
	await record("compacting", "light");
	await choose("tool");
	await line.getByText("Running command…").waitFor();
	const toggle = pane.locator(".step-group").last().locator(":scope > button");
	await toggle.tap();
	await pane.locator(".working.in-view").waitFor();
	await toggle.tap();
	await line.getByText("Running command…").waitFor();
	await toggle.tap();
	await pane.locator(".working.in-view").waitFor();
	assert.equal(await line.count(), 0);
	await size(...sizes[0]);
	await choose("stream");
	const writing = pane.getByText("Writing…");
	await writing.waitFor({ state: "attached" });
	await writing.evaluate(el => el.scrollIntoView({ block: "center" }));
	await writing.waitFor();
	await reach(button("Jump to latest"));
	await line.waitFor({ state: "hidden" });
	const top = await pane.evaluate(el => el.scrollTop);
	const reads = await page.evaluate(() => window.calls.filter(op => op === "getSessionConversation").length);
	await page.evaluate(() => window.burstEvents());
	await page.waitForFunction(n => window.calls.filter(op => op === "getSessionConversation").length > n, reads);
	await settle(page);
	assert.equal(await pane.evaluate(el => el.scrollTop), top);
	await button("Jump to latest").tap();
	await line.getByText("Writing…").waitFor();
	await size(351, 380, 1.4);
	await reach(field, button("Attach files"), button("Queue message"));
	await capture("light-regular-large");
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(/Last known data/).waitFor();
	assert.equal(await lattice.count(), 0);
	assert.equal(await line.count(), 0);
	console.log("Chat activity passed across revisions, hidden steps, streaming, host loss, folds and reduced motion");
}
