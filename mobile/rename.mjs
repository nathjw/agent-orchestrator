import assert from "node:assert/strict";
import { settle } from "./screen-space.mjs";

export function renameHost() {
	window.prepareTaskRows = tasks => {
		const task = tasks[0];
		Object.assign(task, { displayName: sessionStorage[task.id] ?? "Map storage", taskGroupId: undefined,
			status: "idle", taskType: "implementation", taskLifecycle: "open", workflowRef: undefined });
		const chat = { ...task, id: "chat-1", projectId: undefined, displayName: sessionStorage["chat-1"] ?? "Trip ideas" };
		tasks.splice(7);
		tasks[3].taskLifecycle = tasks[5].taskLifecycle = "completed";
		tasks[6].taskLifecycle = "on_hold";
		window.renames = [];
		window.renameReply = (op, args, reply) => {
			const ok = body => { reply({ status: 200, body }); return true; };
			if (op === "listSessions" && !args.project) return ok({ sessions: [chat] });
			const row = [task, chat].find(r => r.id === args.sessionId);
			if (!row) return false;
			if (op === "getSession") return ok({ session: row });
			if (op === "getSessionConversation" && !window.running) {
				const conversation = window.chatReply(op, args);
				const texts = row === chat ? ["Any plans for Saturday?", "The riverside trail is open. There’s a short loop and a longer route to the lookout.",
					"Let’s keep the afternoon free.", "The short loop takes about 90 minutes. I can put together a morning itinerary."] :
					["Can you review offline storage?", "I’ve traced the two places where we cache map tiles. The trail index uses a separate store.",
						"What should we check first?", "Start with the cache expiry test. Then check that switching projects keeps downloaded maps separate."];
				return ok({ ...conversation, turns: [], controller: "ready", oldestSequence: 1, latestSequence: 4, hasMoreBefore: false,
					messages: texts.map((text, i) => ({ ...conversation.messages[i], text, sequence: i + 1 })) });
			}
			if (op === "getTaskWorkflow") return ok({ task: { taskId: row.id, lifecycle: "open", revision: 1, epoch: 1 } });
			if (op === "getTaskCostLimit") return ok({ taskId: row.id, revision: 1, reached: false, stopPending: false });
			if (op === "renameSession") {
				window.renames.push(args);
				sessionStorage[row.id] = row.displayName = args.body.displayName;
				return ok({ ok: true, sessionId: row.id, displayName: row.displayName });
			}
			return false;
		};
	};
}

export async function checkRename({ page, button, before, capture, back }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	const sizes = [[351, 758], [692, 716]];
	const resize = async (width, height, theme = "dark", scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(({ theme, scale, ime }) => {
			document.documentElement.dataset.theme = theme;
			window.aoWindow = { ime, scale };
			window.dispatchEvent(new Event("ao-window"));
		}, { theme, scale, ime: height < 500 });
		await settle(page);
	};
	const field = page.getByRole("textbox", { name: "Name", exact: true });
	const reply = page.locator(".reply textarea");
	const row = name => page.locator(".session-row").filter({ hasText: name });
	const check = async width => {
		const box = await page.locator("dialog[open] .sheet-content").boundingBox();
		assert.equal(box.y + box.height, page.viewportSize().height);
		assert.ok(Math.abs(2 * box.x + box.width - width) < 1);
		assert.ok(await page.locator("dialog[open] :is(input,button)").evaluateAll(nodes => nodes.every(el => {
			const r = el.getBoundingClientRect();
			return r.width >= 48 && r.height >= 48 && r.top >= 0 && r.bottom <= innerHeight && el.scrollWidth <= el.clientWidth;
		})));
	};
	for (const [kind, from, to, sessionId] of [
		["task", "Map storage", "Audit map tile expiry", "river-200"],
		["chat", "Trip ideas", "Saturday by the river", "chat-1"],
	]) {
		const shots = async stage => {
			for (const [theme, scale] of [["dark", 1], ["light", 1], ["dark", 1.5]]) {
				for (const [width, height] of sizes) {
					await resize(width, height, theme, scale);
					if (stage === "edit" && !before) await check(width);
					await capture([before ? "before" : "after", kind, stage, theme, scale, width].join("-"));
				}
			}
			await resize(...sizes[0]);
		};
		await resize(...sizes[0]);
		await button(kind === "task" ? /River Atlas/ : "General Chat").tap();
		await row(from).tap();
		await reply.waitFor();
		await button("More").tap();
		await button("Task settings").waitFor();
		await shots("menu");
		if (before) {
			await back();
			await shots("edit");
		} else {
			const rename = button("Rename " + kind);
			assert.ok(await rename.evaluate(el => el.offsetHeight >= 48 && el.nextElementSibling.textContent === "Task settings"));
			await rename.tap();
			assert.equal(await field.inputValue(), from);
			assert.equal(await field.evaluate(el => el.value.slice(el.selectionStart, el.selectionEnd)), from);
			assert.ok(await button("Save").isDisabled());
			await page.keyboard.type(to);
			await shots("edit");
			await resize(351, 380);
			await check(351);
			await capture(kind + "-ime");
			await resize(692, 716);
			await page.evaluate(() => {
				window.aoWindow = { scale: 1, ime: false, hinge: { vertical: true, start: 330, end: 360 } };
				window.dispatchEvent(new Event("ao-window"));
			});
			await settle(page);
			assert.ok((await page.locator("dialog[open] .sheet-content").boundingBox()).x >= 360);
			assert.equal(await field.inputValue(), to);
			await resize(...sizes[0]);
			if (kind === "task") await button("Save").tap();
			else await field.press("Enter");
			await page.getByRole("heading", { name: to }).waitFor();
			assert.ok(await button("More").evaluate(el => document.activeElement === el));
			assert.deepEqual(await page.evaluate(() => window.renames.at(-1)), { sessionId, body: { displayName: to } });
		}
		await shots("title");
		await back();
		await row(before ? from : to).waitFor();
		await shots("list");
		if (!before) {
			await page.evaluate(() => { window.running = true; });
			await button("Search").tap();
			await page.getByRole("searchbox").fill(to);
			await row(to).tap();
			await reply.fill("Keep my route");
			await button("Attach files").tap();
			await button(/^2 files/).waitFor();
			await button("More").tap();
			await button("Rename " + kind).tap();
			await field.fill("Discard this");
			await page.touchscreen.tap(20, 70);
			assert.equal(await page.evaluate(() => window.renames.length), 1);
			await button("More").tap();
			await button("Rename " + kind).tap();
			assert.equal(await field.inputValue(), to);
			await field.fill("New route");
			await page.evaluate(id => { window.burst(); window.ordered(id === "chat-1" ? "" : "lab-0", id); }, sessionId);
			await page.getByText(/Checking the signs… 0 1 2/).waitFor();
			assert.equal(await field.inputValue(), "New route");
			await button("Save").tap();
			await page.getByRole("heading", { name: "New route" }).waitFor();
			assert.equal(await reply.inputValue(), "Keep my route");
			await button(/^2 files/).waitFor();
			await button("Queue message").waitFor();
			assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
			await back();
			await page.getByText("No matching " + kind + "s.").waitFor();
			await page.getByRole("searchbox").fill("New route");
			await row("New route").tap();
			await page.reload();
			await page.getByRole("heading", { name: "New route" }).waitFor();
			await button("More").tap();
			await button("Rename " + kind).tap();
			await field.fill("Wrong host");
			await page.evaluate(() => window.holdNext("getSession"));
			await button("Save").tap();
			await page.waitForFunction(() => window.held.has("getSession"));
			await page.evaluate(() => window.replaceHost());
			await button(/River Atlas/).waitFor();
			await page.evaluate(() => window.held.get("getSession")());
			await settle(page);
			assert.deepEqual(await page.evaluate(() => window.renames), []);
			assert.equal(await field.count(), 0);
		}
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
	}
	if (!before) {
		await page.evaluate(() => { sessionStorage["chat-1"] = "Compare the routes\nCheck access"; });
		await page.reload();
		await button("General Chat").tap();
		await row("Compare the routes").tap();
		await button("More").tap();
		await button("Rename chat").tap();
		const name = "Compare the routes Check access";
		await capture("rename-multiline");
		assert.equal(await field.inputValue(), name);
		assert.equal(await page.locator(".rename-session small").textContent(), name.length + " / 100");
		assert.ok(await button("Save").isDisabled());
		await field.press("End");
		await page.keyboard.type(" tomorrow");
		await button("Save").tap();
		await page.getByRole("heading", { name: name + " tomorrow" }).waitFor();
		assert.deepEqual(await page.evaluate(() => window.renames), [
			{ sessionId: "chat-1", body: { displayName: name + " tomorrow" } },
		]);
	}
	console.log("Rename menus, folds, saving, search, reopen and active conversation passed");
}
