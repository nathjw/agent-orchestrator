import assert from "node:assert/strict";
import { checkChatEdge, reach, settle } from "./screen-space.mjs";

export function activityHost() {
	const scene = sessionStorage.requestScene;
	let phase = "working", revision = 1;
	window.setPhase = value => { phase = value; revision++; window.burstEvents(); };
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
		if (scene && scene !== "edge") {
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
			note(2, "I’ll compare the trail map with the latest river report and check which crossings are open. " +
				"The river is still rising after the storm. The latest ranger report lists fallen branches on the west bank, " +
				"so I’ll check the route along the ridge and the path through the forest as well. " +
				"Both tracks lead back to the picnic area. The short one crosses the creek twice. " +
				"The longer one follows the contour and joins the main trail at the top of the hill."),
			{ ...note(8, "The lower ford is closed. I’ll check the northern approach for a safe detour. " +
				"The footbridge is still open. There’s a second crossing near the trailhead and I’ll check that one too."),
				revision, streaming: phase === "writing" }];
		const activities = [read(3, "trail.md"), read(4, "map.md"),
			{ ...read(5, ""), status: "failed", detail: { command: "npm test", exitCode: 1 } },
			read(6, "forecast.md"), read(7, "river.md"), read(9, "bridge.md"),
			{ ...row(10), revision, kind: "activity", activityKind: "reasoning", summary: "Reasoning",
				status: phase === "thinking" ? "running" : "completed", detail: { text: "Checking signs." } },
			{ ...read(11, "signs.md"), revision, status: phase === "tool" ? "running" : "completed" },
			read(12, "detour.md")];
		if (scene === "edge") {
			messages.push(note(14, "Is the footbridge signposted?", true),
				note(15, "There’s a sign at the junction with the ridge path. Follow the blue markers until you reach the old mill. " +
					"From there the trail runs along the bank and crosses the river above the bend."),
				note(16, "Where should we stop for lunch?", true),
				note(17, "The picnic area is just past the bridge. There are tables under the trees and a tap beside the shelter. " +
					"The return trail starts at the far end of the clearing and climbs back up to the ridge."),
				note(18, "How long is the walk?", true), note(19, "Allow three hours for the full loop."));
			const kind = { reviewing: "auto_review", finished: "auto_review", file: "file_change", map: "mcp_tool" }[phase];
			if (kind) activities.push({ ...row(20), revision, kind: "activity", activityKind: kind,
				summary: "Check route", status: phase === "finished" ? "completed" : "running" });
		} else if (phase === "compacting" || phase === "finished") {
			const done = phase === "finished";
			activities.push({ ...row(13), kind: "activity", activityKind: "system", revision,
				status: done ? "completed" : "running", summary: done ? "Compacted the conversation history" : "Compacting conversation history",
				detail: { event: done ? "compaction" : "compaction.started" } });
		}
		if (phase === "stream") messages.push({ ...note(14, "The bridge is open. ".repeat(120)), streaming: true });
		reply({ status: 200, body: { sessionId: args.sessionId, conversationId: "field", activeBranchId: window.nextBranch ? "next" : "field:root",
			harness: "codex", mode: "chat", settings: {}, controller: turn.state === "completed" ? "ready" : "busy",
			usage: { contextUsed: phase === "finished" ? 16000 : 98000, contextWindow: 128000 },
			threadState: { waitingOn: phase === "waiting" ? ["waiting_on_user_input"] : [] },
			turns: [turn], messages, activities, latestSequence: Math.max(13, messages.at(-1).sequence, activities.at(-1).sequence),
			oldestSequence: 1, hasMoreBefore: false } });
		return true;
	};
}

export async function checkActivity({ page, button, before, capture, back }) {
	const pane = page.getByRole("region", { name: "Conversation" });
	const field = page.locator(".reply textarea");
	const line = page.locator(".chat-work");
	const icon = line.locator("svg, .busy-icon");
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
				assert.deepEqual(box, { x: 10, y: 56, width: Math.min(width - 20, 352), height: 206 });
				const rows = menu.locator(".panel-list button");
				assert.deepEqual(await rows.allTextContents(), ["Overview", "Chat", "Changes", "Team1"]);
				await reach(...await rows.all());
				continue;
			}
			await reach(field, button("Attach files"), button(state === "finished" ? "Send message" : "Queue message"));
			const reading = await pane.boundingBox();
			const composer = await page.locator(".reply").boundingBox();
			const active = state !== "finished";
			assert.equal(await icon.count(), Number(active));
			assert.equal(composer.y - reading.y - reading.height, active ? 29 : 0);
			if (active) {
				const bounds = await icon.boundingBox();
				assert.ok(Math.abs(bounds.x + bounds.width / 2 - (width === 351 ? 25 : 64 + 30)) < 1);
				assert.equal((await line.boundingBox()).y + 29, composer.y);
			}
		}
	};
	if (!before) await checkEdge({ page, button, capture, size, sizes, pane, choose, line });
	await checkRequests({ page, button, before, capture, back, size, sizes, pane, field, choose, line });
	await size(...sizes[0]);
	await button(/River Atlas/).tap();
	await button(/^Trail survey/).first().tap();
	await field.waitFor();
	await record("working");
	if (!before) {
		await size(692, 1100);
		assert.ok(await pane.evaluate(el => el.scrollHeight === el.clientHeight));
		await checkChatEdge(pane, false);
	}
	const phases = [
		["working", "Working…"], ["thinking", "Thinking…"], ["tool", "Running command…"],
		["writing", "Writing…"], ["compacting", "Compacting…"], ["waiting", "Waiting for input"],
	];
	const anchor = pane.locator('[data-anchor="entry-8"]');
	const group = pane.locator('[data-start="entry-9"] > button');
	const geometry = async () => {
		await settle(page);
		const [answer, step, viewport, slot, composer] = await Promise.all(
			[anchor, group, pane, line, page.locator(".reply")].map(el => el.boundingBox()));
		assert.equal(await page.locator(".chat > [aria-live=polite]").count(), 1);
		assert.equal(await pane.locator("[aria-live], .chat-lattice").count(), 0);
		assert.equal(await line.evaluate(el => el === window.statusSlot), true);
		assert.equal(await group.innerText(), historyTitle);
		assert.ok(Math.abs(slot.y + slot.height - composer.y) <= 1);
		assert.ok(Math.abs(viewport.y + viewport.height - slot.y) <= 1);
		const label = await line.locator(":scope > span:last-child").boundingBox();
		return [answer.y + answer.height, step.y, viewport.height, slot.y, slot.height, composer.y, label.x, label.y];
	};
	const historyTitle = await group.innerText();
	if (before) {
		await choose("thinking");
		await group.getByText("Thinking").waitFor();
		await record("thinking");
		await choose("compacting");
		await line.getByText("Compacting conversation…").waitFor();
		await record("compacting");
		return;
	}
	await size(320, 680);
	assert.ok((await pane.boundingBox()).height >= 680 * .8);
	await reach(field, button("Queue message"));
	await line.evaluate(el => {
		window.statusSlot = el;
		window.changes = 0;
		new MutationObserver(() => window.changes++).observe(el, { childList: true, characterData: true, subtree: true });
	});
	const refresh = async () => {
		const reads = await page.evaluate(() => window.calls.filter(op => op === "getSessionConversation").length);
		await page.evaluate(() => window.burstEvents());
		await page.waitForFunction(n => window.calls.filter(op => op === "getSessionConversation").length > n, reads);
		await settle(page);
	};
	await refresh();
	assert.equal(await page.evaluate(() => window.changes), 0);
	const grid = line.locator(".chat-lattice");
	assert.deepEqual(await grid.evaluate(el => [el.offsetWidth, el.offsetHeight, ...Array.from(el.children,
		dot => dot.dataset.trailStep === undefined ? null : Number(dot.dataset.trailStep))]),
		[13, 13, 0, 1, 2, 3, 11, null, null, 4, 10, null, null, 5, 9, 8, 7, 6]);
	const trail = grid.locator("[data-trail-step]");
	assert.deepEqual(await trail.evaluateAll(dots => dots.map(dot => {
		const [animation] = dot.getAnimations();
		return [Number(dot.dataset.trailStep), animation.effect.getTiming().duration, animation.effect.getTiming().delay];
	}).sort(([a], [b]) => a - b)), Array.from({ length: 12 }, (_, i) => [i, 1200, i * 100 - 1200]));
	await page.emulateMedia({ reducedMotion: "reduce" });
	assert.equal(await icon.evaluate(el => el.getAnimations({ subtree: true }).length), 0);
	assert.ok(await trail.evaluateAll(dots => dots.every(dot => getComputedStyle(dot).opacity === "0.45")));
	await capture("reduced-motion");
	await page.emulateMedia({ reducedMotion: "no-preference" });
	for (const [width, height, scale] of [...sizes, [351, 398, 1.4]]) {
		await size(width, height, scale);
		const base = await geometry();
		let drift = 0;
		for (let pass = 0; pass < 2; pass++) for (const [phase, label] of phases) {
			await choose(phase);
			await line.getByText(label, { exact: true }).waitFor();
			const current = await geometry();
			drift = Math.max(drift, ...current.map((v, i) => Math.abs(v - base[i])));
			assert.ok(drift <= 1, phase + " drift: " + JSON.stringify({ base, current }));
			if (!pass) await capture(["after", phase, width, height].join("-"));
		}
		console.log("Progress", width, height, "slot", base[4], "max drift", drift);
	}
	await size(...sizes[0]);
	await choose("compacting");
	await line.getByText("Compacting…").waitFor();
	await record("compacting");
	assert.doesNotMatch(await pane.innerText(), /Update · Running|Compacting conversation/);
	await choose("finished");
	await page.getByText("16k / 128k").waitFor();
	await record("finished");
	await size(...sizes[0]);
	await views.tap();
	await menu.waitFor();
	await record("views");
	if (before) return;
	await size(740, 716, 1, { vertical: true, start: 331, end: 360 });
	assert.equal((await menu.locator(".sheet-content").boundingBox()).x, 370);
	await reach(button(/^Team/));
	await capture("views-hinge");
	await size(351, 252, 1.4);
	await button(/^Team/).scrollIntoViewIfNeeded();
	await reach(button(/^Team/));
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
	await size(...sizes[0]);
	await views.tap();
	await record("views", "light");
	await size(...sizes[0]);
	await page.touchscreen.tap(20, 24);
	await menu.waitFor({ state: "hidden" });
	assert.ok(await views.evaluate(el => document.activeElement === el));
	// Use a fresh turn on a fresh branch, reusing the activity IDs.
	await page.evaluate(() => window.nextBranch = true);
	await choose("working");
	await line.getByText("Working…").waitFor();
	await record("working", "light");
	await choose("compacting");
	await line.getByText("Compacting…").waitFor();
	await record("compacting", "light");
	await choose("tool");
	await line.getByText("Running command…").waitFor();
	await size(...sizes[0]);
	await group.tap();
	const live = pane.locator('[data-anchor="entry-11"]');
	await live.evaluate(el => el.scrollIntoView({ block: "center" }));
	await settle(page);
	const visible = await line.boundingBox();
	assert.ok((await live.boundingBox()).y < visible.y);
	await pane.evaluate(el => el.scrollTop = 0);
	await reach(button("Jump to latest"));
	assert.ok((await live.boundingBox()).y >= visible.y);
	assert.deepEqual(await line.boundingBox(), visible);
	await refresh();
	assert.equal(await pane.evaluate(el => el.scrollTop), 0);
	await button("Jump to latest").tap();
	await settle(page);
	assert.deepEqual(await line.boundingBox(), visible);
	await group.tap();
	await choose("stream");
	await line.getByText("Writing…").waitFor();
	const stream = pane.locator('[data-anchor="entry-14"]');
	await stream.evaluate(el => el.scrollIntoView({ block: "start" }));
	await reach(button("Jump to latest"));
	await checkChatEdge(pane, true);
	const top = await pane.evaluate(el => el.scrollTop);
	await refresh();
	assert.equal(await pane.evaluate(el => el.scrollTop), top);
	await button("Jump to latest").tap();
	await line.getByText("Writing…").waitFor();
	await size(351, 380, 1.4);
	await reach(field, button("Attach files"), button("Queue message"));
	await capture("light-regular-large");
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	assert.equal(await icon.count(), 0);
	assert.equal(await line.count(), 0);
	console.log("Chat activity passed across revisions, hidden steps, streaming, host loss, folds and reduced motion");
}

async function checkEdge({ page, button, capture, size, sizes, pane, choose, line }) {
	await page.evaluate(() => sessionStorage.requestScene = "edge");
	await page.reload();
	await size(...sizes[0]);
	await button(/River Atlas/).tap();
	await button(/^Trail checks/).first().tap();
	const jump = button("Jump to latest");
	const text = pane.locator('[data-anchor="entry-17"] p');
	const tail = pane.getByText("Allow three hours for the full loop.");
	await tail.waitFor();
	await checkChatEdge(pane, false);
	async function history(name, width, height, scale, hinge) {
		await size(width, height, scale, hinge);
		// Clip the second line at its midpoint, independent of wrapping and font scale.
		await text.evaluate(el => {
			const reader = el.closest(".reading");
			reader.scrollTop += el.getBoundingClientRect().top + parseFloat(getComputedStyle(el).lineHeight) * 1.5 -
				reader.getBoundingClientRect().bottom;
		});
		await jump.waitFor();
		await settle(page);
		await reach(jump);
		await checkChatEdge(pane, true);
		await capture("edge-" + name + "-" + width);
		if (name === "working" && width === 351) {
			const box = await text.boundingBox();
			await page.mouse.dblclick(box.x + 8, box.y + 12);
			assert.equal(await page.evaluate(() => getSelection().toString().trim()), "The");
			await page.evaluate(() => getSelection().removeAllRanges());
		}
	}
	await page.emulateMedia({ reducedMotion: "reduce" });
	for (const [phase, label] of [["working", "Working…"], ["thinking", "Thinking…"], ["reviewing", "Reviewing…"]]) {
		await choose(phase);
		await line.getByText(label).waitFor();
		for (const dimensions of sizes) await history(phase, ...dimensions);
	}
	await choose("finished");
	await page.getByText("16k / 128k").waitFor();
	await line.waitFor({ state: "hidden" });
	await reach(jump);
	await checkChatEdge(pane, false);
	await capture("edge-idle");
	await page.evaluate(() => window.nextBranch = true);
	await choose("thinking");
	await line.getByText("Thinking…").waitFor();
	await page.evaluate(() => document.documentElement.dataset.theme = "light");
	for (const dimensions of sizes) await history("light", ...dimensions);
	for (const dimensions of sizes) await history("large", ...dimensions, 1.4);
	await history("keyboard", 351, 398, 1.4);
	await history("split", 920, 716);
	await history("fold", 740, 716, 1, { vertical: true, start: 331, end: 360 });
	for (const [phase, label] of [["tool", "Running command…"], ["map", "Using tool…"], ["file", "Editing files…"]]) {
		await choose(phase);
		await line.getByText(label).waitFor();
		await checkChatEdge(pane, true);
	}
	await jump.tap();
	await settle(page);
	await checkChatEdge(pane, false);
	assert.ok(await pane.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight < 2));
	const last = await tail.boundingBox();
	assert.ok(last.y + last.height <= (await line.boundingBox()).y);
	await capture("edge-latest");
	await page.emulateMedia({ reducedMotion: "no-preference" });
	await page.evaluate(() => sessionStorage.clear());
	await page.reload();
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
				assert.equal(await line.locator(".chat-lattice").count(), 0);
				const box = await line.boundingBox();
				assert.equal(box.height, scene === "unknown" ? 29 : 48);
				assert.equal(box.y + box.height, (await page.locator(".reply").boundingBox()).y);
				assert.equal((await line.locator("svg").first().boundingBox()).x, width === 351 ? 17 : 64 + 22);
				if (scene === "unknown") {
					assert.equal(await cue.count(), 0);
					assert.equal(await line.locator("svg").count(), 1);
				} else await reach(cue);
			}
			await record("latest", width);
		}
		if (!before && scene === "approval") {
			await size(280, 680, 2);
			const bounds = await cue.evaluate(el => {
				const range = document.createRange();
				range.selectNodeContents(el.childNodes[1]);
				const label = range.getBoundingClientRect();
				const button = el.getBoundingClientRect();
				return { top: label.top, bottom: label.bottom, height: button.height,
					start: button.top, end: button.bottom };
			});
			const viewport = await pane.boundingBox();
			const composer = await page.locator(".reply").boundingBox();
			await record("large-text", 280);
			assert.ok(bounds.height >= 48 && bounds.start <= bounds.top && bounds.bottom <= bounds.end, JSON.stringify(bounds));
			assert.ok(viewport.y + viewport.height <= bounds.start && bounds.end <= composer.y);
			await reach(cue);
			await size(...sizes[0]);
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
		if (!before) await line.getByText("Waiting for input").waitFor();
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
		await pane.evaluate(el => el.scrollTop -= 40);
		await button("Jump to latest").waitFor();
		await reach(cue);
		await checkChatEdge(pane, true);
		await capture("edge-" + scene);
		await button("Jump to latest").tap();
		await checkChatEdge(pane, false);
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
