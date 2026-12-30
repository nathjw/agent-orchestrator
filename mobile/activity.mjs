import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export function activityHost() {
	const scene = sessionStorage.requestScene;
	let phase = "working";
	window.setPhase = value => { phase = value; window.burstEvents(); };
	window.commandReply = (op, args, tasks, reply) => {
		Object.assign(tasks[0], { displayName: scene ? "Trail checks" : "Trail survey", status: "working", taskType: "implementation", artifactFiles: [] });
		if (op !== "getSessionConversation") return;
		const turn = { id: "survey", state: phase === "finished" ? "completed" : "running", providerTurnId: "trail" };
		const at = new Date();
		at.setHours(9, 15, 0, 0);
		const row = sequence => ({ sequence, id: "entry-" + sequence, revision: 1, turnId: turn.id, createdAt: at.toISOString() });
		const note = (sequence, text, human = false) => ({ ...row(sequence), kind: "message", text,
			role: human ? "user" : "assistant", origin: human ? "human" : "provider" });
		const read = (sequence, path) => ({ ...row(sequence), kind: "activity", activityKind: "command",
			summary: "Read", status: "completed", detail: { command: "cat " + path, output: "Footbridge open" } });
		if (scene) {
			const approval = scene === "approval";
			const resolved = phase === "resolved";
			const queued = phase === "queued" || resolved && scene !== "grouped";
			const kind = approval ? "approval" : "user_input";
			const detail = approval ? { commandScopeComplete: true, method: "item/commandExecution/requestApproval",
				rawCommand: "npm run check:trails", cwd: "/work/atlas",
				decisions: [{ id: "decline", kind: "reject_once" }, { id: "accept", kind: "allow_once" }] } :
				{ inputMode: "form", schema: { type: "object", properties: {
					track: { type: "string", enum: ["North ridge", "Lower ford"] } } } };
			const steps = (...ids) => ids.map(id => read(id, "route-" + id + ".json"));
			const rows = [
				note(1, approval ? "Run the checks on the saved trails." : "Prepare an offline trail map.", true),
				...(scene === "unknown" ? steps(2) : [{ ...row(2), kind: "activity", activityKind: kind,
					summary: approval ? "Check the test command" : "Which track should the offline map include?",
					requestId: "trail-check", detail, status: resolved ? "resolved" : "pending", revision: resolved ? 2 : 1 }]),
				note(3, "I checked the cached tiles for both tracks. The north ridge has full coverage. The lower ford loses detail near the creek."),
				...steps(4, 5),
				note(6, "The saved route still includes the old crossing. I found the marker that needs to move."),
				...steps(7, 8),
				note(9, "The new footbridge is 400 m upstream. The route can rejoin the trail at the picnic area."),
				...steps(10, 11, 12, 13, 14),
			];
			const turns = [turn];
			if (phase === "more" || queued) {
				rows.push(note(15, "The track follows the ridge for the last two kilometres."), ...steps(16),
					note(17, "The bridge is open and the path to the ford is closed."));
			}
			if (queued) {
				rows.push({ ...note(18, "Save the trail report.", true), turnId: "later" });
				turns.push({ id: "later", state: "queued", queuedPrompt: { messageId: "entry-18", sequence: 18, revision: 1 } });
			}
			for (const item of rows) {
				at.setMinutes(item.sequence < 3 ? 2 : 3 + Math.floor((item.sequence - 3) / 3));
				item.createdAt = at.toISOString();
			}
			if (scene === "grouped") {
				for (const item of rows) item.sequence += 8;
				rows[0] = { ...read(9, "trail.md"), id: "previous-command" };
				rows.unshift(...Array.from({ length: 8 }, (_, i) => ({
					...note(i + 1, "Earlier survey entry " + i), id: "earlier-" + i,
				})));
			}
			const page = rows.filter(r => !args.beforeSequence || r.sequence < args.beforeSequence).slice(-args.limit);
			reply({ status: 200, body: { sessionId: args.sessionId, conversationId: "checks", activeBranchId: scene, mobilePage: true,
				mode: "chat", harness: "codex", settings: {}, controller: "busy", usage: { contextUsed: 48000, contextWindow: 128000 },
				threadState: { waitingOn: resolved ? [] : ["waiting_on_" + kind] }, turns,
				messages: page.filter(r => r.kind === "message"), activities: page.filter(r => r.kind === "activity"),
				oldestSequence: page[0].sequence, latestSequence: rows.length, hasMoreBefore: page[0].sequence > 1 } });
			return true;
		}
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
	await checkRequests({ page, button, before, capture, back, size, sizes, pane, field, choose, line });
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

async function checkRequests({ page, button, before, capture, back, size, sizes, pane, field, choose, line }) {
	const reset = async scene => {
		await page.evaluate(value => {
			sessionStorage.clear();
			if (value) sessionStorage.requestScene = value;
		}, scene);
		await page.reload();
		await button(/River Atlas/).waitFor();
	};
	const draft = "Keep the old markers.";
	const checkDraft = async () => {
		assert.deepEqual(await field.evaluate(el => [el.value, el.selectionStart, el.selectionEnd, el === document.activeElement]),
			[draft, 5, 8, false]);
		assert.equal(await page.locator("dialog[open]").count(), 0);
		assert.deepEqual(await page.evaluate(() => window.calls.filter(op => /^(resolve|send|promote|interrupt)/.test(op))), []);
	};
	const task = button(/^Trail checks/).first();
	if (process.env.AO_CAPTURE && !before) await page.screencast.start({
		path: process.env.AO_CAPTURE + "/requests.webm", size: { width: 692, height: 758 },
	});
	for (const scene of ["approval", "answer", "unknown"]) {
		const label = scene === "unknown" ? "Waiting for input" : scene === "approval" ? "Approval needed" : "Answer needed";
		const cue = button(label);
		const action = button(scene === "approval" ? "Allow once" : "Choose answer");
		const record = async (state, width) => {
			await settle(page);
			await capture([before ? "before" : "after", scene, state, width].join("-"));
		};
		await size(...sizes[0]);
		await reset(scene);
		await button(/River Atlas/).tap();
		await task.tap();
		await field.fill(draft);
		await field.evaluate(el => { el.setSelectionRange(5, 8); el.blur(); });
		await button("Earlier messages").waitFor();
		for (const [width, height] of sizes) {
			await size(width, height);
			if (!before) {
				await line.getByText(label).waitFor();
				assert.equal(await line.count(), 1);
				assert.equal(await action.count(), 0);
				assert.equal(await page.locator(".chat-lattice").count(), 0);
				const box = await line.boundingBox();
				assert.equal(box.height, 48);
				assert.equal(box.y + box.height, (await page.locator(".reply").boundingBox()).y);
				assert.equal((await line.locator("svg").first().boundingBox()).x, width === 351 ? 17 : 22);
				if (scene === "unknown") {
					assert.equal(await cue.count(), 0);
					assert.equal(await line.locator("svg").count(), 1);
				} else await reach(cue);
			}
			await record("latest", width);
		}
		if (scene === "unknown") continue;
		if (before) {
			await button("Earlier messages").tap();
			await action.waitFor();
			await settle(page);
			await pane.evaluate(el => el.scrollTop = 0);
			await button("Jump to latest").waitFor();
		} else await cue.tap();
		await action.waitFor();
		await line.waitFor({ state: "hidden" });
		for (const [width, height] of sizes) {
			await size(width, height);
			await reach(action, button("Jump to latest"));
			await checkDraft();
			await record("card", width);
		}
		if (before) continue;
		await size(351, 398);
		await pane.locator(".request").evaluate(el => el.scrollIntoView({ block: "start" }));
		await settle(page);
		await checkDraft();
		assert.equal(await cue.count(), 0);
		await size(...sizes[0]);
		await back();
		await task.tap();
		await action.waitFor();
		await reach(action);
		await choose("more");
		await pane.getByText(/The bridge is open and/).waitFor();
		await reach(action);
		await button("Jump to latest").tap();
		await cue.waitFor();
		await choose("queued");
		await button(/^Show 1 queued/).waitFor();
		for (const [width, height] of sizes) {
			await size(width, height);
			const bar = await page.locator(".queued-replies").boundingBox();
			assert.equal(bar.y + bar.height, (await cue.boundingBox()).y);
			await reach(cue);
			await record("queued", width);
		}
		await size(...sizes[0]);
		await cue.tap();
		await cue.waitFor({ state: "hidden" });
		await reach(action);
		await checkDraft();
		if (scene === "approval") {
			await action.tap();
			await page.getByRole("dialog").waitFor();
		}
		await choose("resolved");
		await line.getByText("Working…").waitFor();
		await checkDraft();
		assert.equal(await action.count(), 0);
		assert.equal(await cue.count(), 0);
		await reach(button("Jump to latest"));
		for (const [width, height] of sizes) {
			await size(width, height);
			await record("resolved", width);
		}
	}
	if (!before) for (const reopen of [false, true]) {
		await size(...sizes[0]);
		await reset("grouped");
		await button(/River Atlas/).tap();
		await task.tap();
		await button("Answer needed").tap();
		await reach(button("Choose answer"));
		const group = pane.locator('[data-anchor="previous-command"]');
		const y = (await group.boundingBox()).y;
		assert.ok(await pane.evaluate(el => el.scrollTop > 350));
		if (reopen) {
			await back();
			await task.tap();
			await button("Choose answer").waitFor();
			await settle(page);
			await reach(button("Choose answer"));
			assert.ok(Math.abs((await group.boundingBox()).y - y) <= 1, "Restore the request after Back");
		}
		await choose("resolved");
		await line.getByText("Working…").waitFor();
		await settle(page);
		assert.match(await group.innerText(), /2 steps/);
		const after = (await group.boundingBox()).y;
		assert.ok(Math.abs(after - y) <= 1, `Resolution moved the group from ${y} to ${after} (reopened: ${reopen})`);
	}
	if (process.env.AO_CAPTURE && !before) await page.screencast.stop();
	await reset();
}
