import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

// Exercise the production app against the same scoped bridge as --agents.
export async function checkStates({ page, button, before, capture, back, metrics }) {
	const field = page.locator(".reply textarea");
	const brief = page.locator(".writing-column textarea");
	const check = button("Check status");
	const sizes = [[351, 758], [692, 716]];
	const resize = async (width, height) => {
		await page.setViewportSize({ width, height });
		await metrics(false);
		await settle(page);
	};
	const start = async (scenario, long) => {
		await page.evaluate(wide => { sessionStorage.clear(); if (wide) sessionStorage.longProject = "1"; }, scenario === "stop" && long);
		await page.reload();
		await resize(...sizes[0]);
		await page.evaluate(({ scenario, long }) => {
			const { lead } = window.agents;
			if (long) lead.displayName = "Survey the northern crossings and verify every winter detour";
			if (scenario === "resume") Object.assign(lead, { status: "exited", activity: { state: "exited" } });
			const respond = window.agentReply;
			window.agentReply = (request, reply) => respond(request, response => {
				if (request.op === "getSessionConversation") {
					const chat = response.body;
					if (scenario === "resume") {
						const file = long ? "northern-crossings-winter-survey-and-access-notes.md" : "survey.md";
						chat.messages[0].turnId = "survey";
						chat.turns = [{ id: "survey", state: "completed", artifacts: { files: [{ path: file.replace(".md", ".html") }] } }];
						chat.messages[0].text = "The **northern footbridge** is open. The lower ford is still underwater.\n\n" +
							"[Read the survey](ao://sessions/lab-0/lead/artifacts/" + file + ")\n\n" +
							"**Route notes**\n\n- Follow the ridge to the old mill.\n- Cross at the marked bridge.\n- Rejoin the creek path after 400 m.";
					} else {
						chat.messages = [];
						chat.latestSequence = 0;
						if (scenario === "connecting") chat.controller = "connecting";
					}
				}
				reply(response);
			});
			if (scenario === "stop") window.agents.stopFailure = "lost";
		}, { scenario, long });
		await button(/River Atlas/).tap();
	};
	const shot = async (name, long, verify) => {
		for (const size of sizes) {
			await resize(...size);
			if (!before) await verify?.();
			await capture([before ? "before" : "after", name, long ? "long" : "short", size[0]].join("-"));
		}
	};
	const loading = async () => {
		const state = page.locator(".pane-state");
		assert.equal(await state.count(), 1);
		assert.equal(await state.locator(".chat-lattice-dot").count(), 16);
		const tile = await state.locator(":scope > span").boundingBox();
		const { width, height } = page.viewportSize();
		assert.ok(Math.abs(tile.x + tile.width / 2 - width / 2) < 2 && tile.y > height * .35 && tile.y < height * .5, JSON.stringify(tile));
		await reach(button("Menu"));
	};
	const geometry = async () => Promise.all([page.locator("header"), page.locator(".thread"), field,
		button("Attach files"), page.locator(".thread .action-row")].map(el => el.boundingBox()));

	for (const long of [false, true]) {
		await start("stop", long);
		await button("Menu").tap();
		await button("Project orchestrator").tap();
		await field.waitFor();
		await button("More").tap();
		const stop = long ? "Restart agent" : "Stop orchestrator";
		await button(stop).tap();
		await button(stop).tap();
		await check.waitFor();
		await page.getByText("Agent stopped").waitFor();
		await shot("01-stop", long, async () => {
			await reach(check);
			assert.equal(await page.locator(".request-notice").count(), 1);
			assert.equal(await page.locator(".chat-stopped").count(), 1);
			assert.equal(await page.getByText("No messages yet.").count(), 1);
		});
		if (!before) {
			if (!long) {
				// Recreate with the same pairing. A new passive snapshot cannot settle the lost write.
				await page.reload();
				await check.waitFor();
				assert.deepEqual(await page.evaluate(() => window.agents.writes), []);
			}
			await resize(300, 610);
			await page.evaluate(() => {
				document.documentElement.dataset.theme = "light";
				window.aoWindow = { scale: 1.5, ime: false };
				window.dispatchEvent(new Event("ao-window"));
			});
			await reach(check);
			assert.ok(await check.evaluate(el => el.scrollWidth <= el.clientWidth));
			await resize(692, 716);
			await metrics(false, { vertical: true, start: 330, end: 360 });
			await reach(check);
			await page.evaluate(() => { window.agents.orch.statusReadiness = "checking"; });
			await check.tap();
			await page.getByText(/Couldn’t verify this agent/).waitFor();
			await page.evaluate(() => { window.agents.orch.statusReadiness = "ready"; window.calls = []; });
			await check.tap();
			await page.getByText(/earlier request is unconfirmed/).waitFor();
			assert.deepEqual(await page.evaluate(() => window.calls), ["getSession"]);
			assert.equal(await page.evaluate(() => window.agents.writes.length), long ? 1 : 0);
			assert.equal(await page.locator(".header-success").count(), 0);
		}

		await start("queue", long);
		await page.evaluate(() => window.holdNext("getProjectWorkQueue"));
		await button("Menu").tap();
		await button("Queue").tap();
		await page.getByText(/Loading the work queue/).waitFor();
		if (long) {
			await button("Search").tap();
			await page.locator("header input").fill("Survey the northern crossing and its winter detours");
			await button("Close search").tap();
		}
		await shot("02-queue", long, loading);
		await page.evaluate(() => window.held.get("getProjectWorkQueue")());
		if (long) await button(/Clear search/).tap();
		const row = page.locator(".queue-row").first();
		await row.waitFor();
		await page.evaluate(() => { window.holdNext("getProjectWorkQueue"); window.ordered("lab-0"); });
		await page.waitForFunction(() => window.held.has("getProjectWorkQueue"));
		assert.ok(await row.isVisible());
		assert.equal(await page.locator(".pane-state").count(), 0);
		await page.evaluate(() => window.held.get("getProjectWorkQueue")());
		if (!before && long) {
			await button("Work item").tap();
			await focusField(brief, "box");
			await focusField(page.locator(".brief-title :is(input, textarea)"), "title");
		}

		await start("connecting", long);
		await button(/^(Creek survey|Survey the northern)/).tap();
		await page.getByText(/Connecting/).waitFor();
		await shot("03-connecting", long, loading);
		if (!before) assert.equal(await page.getByText(/Read-only|No messages yet/).count(), 0);

		await start("resume", long);
		await button(/^(Creek survey|Survey the northern)/).tap();
		await page.getByText("Agent stopped").waitFor();
		await button("More").tap();
		await button("Resume agent").tap();
		if (!before) await page.evaluate(() => {
			window.announcements = [];
			const live = document.querySelector(".workspace > .sr-only[aria-live]");
			new MutationObserver(() => {
				if (live.textContent) window.announcements.push(live.textContent);
			}).observe(live, { childList: true, characterData: true, subtree: true });
		});
		await button("Resume agent").tap();
		await field.waitFor();
		const confirmed = page.locator(before ? ".task-feedback" : ".header-success");
		await confirmed.getByText(/Agent resumed/).waitFor();
		const boxes = [];
		await shot("04-resume", long, async () => {
			await reach(button("Menu"), button("More"), button("Attach files"), field, page.locator(".thread .action-row"));
			assert.equal(await button("Dismiss").count(), 0);
			assert.equal(await button("Read the survey").count(), 1);
			boxes.push(await geometry());
		});
		if (!before) {
			await confirmed.waitFor({ state: "hidden", timeout: 5500 });
			assert.deepEqual(await page.evaluate(() => window.announcements), ["Agent resumed"]);
			for (const [i, size] of sizes.entries()) {
				await resize(...size);
				assert.deepEqual(await geometry(), boxes[i]);
				assert.equal(boxes[i][1].y, 54);
			}
			if (!long) await focusField(field, "chat");
		}

		await start("editor", long);
		if (!before && !long) {
			await button("Search").tap();
			await focusField(page.locator("header input"), "box");
			await button("Close search").tap();
		}
		await button("New task").tap();
		if (long) await page.locator(".brief-title :is(input, textarea)").fill("Check the northern crossing and record alternative routes");
		await brief.fill("Verify the bridge.");
		await shot("05-focus", long);
		if (!before && !long) {
			await focusField(brief, "brief");
			await focusField(page.locator(".brief-title :is(input, textarea)"), "title");
			await button(/^Settings ·/).tap();
			await focusField(page.getByLabel("Task type", { exact: true }), "box");
			await back();
		}
		await button("More").tap();
		await button("Discard").tap();
		await page.getByRole("dialog", { name: "Discard phone draft?" }).getByRole("button", { name: "Discard", exact: true }).tap();
	}

	async function focusField(target, kind) {
		for (const theme of ["dark", "light"]) {
			await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
			for (const ime of [false, true]) {
				await page.setViewportSize({ width: 351, height: ime ? 396 : 758 });
				await metrics(ime);
				await target.tap();
				await verify();
				if (await target.evaluate(el => el instanceof HTMLSelectElement)) await target.press("Enter");
				await target.press("Shift+Tab");
				await page.keyboard.press("Tab");
				await verify();
			}
		}
		await page.emulateMedia({ forcedColors: "active" });
		await verify();
		await page.emulateMedia({ forcedColors: "none" });
		await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
		await resize(...sizes[0]);
		async function verify() {
			assert.ok(await target.evaluate((el, kind) => {
				const style = getComputedStyle(el);
				const line = kind === "chat" ? getComputedStyle(el.closest(".reply-line"), "::after") :
					kind === "brief" ? getComputedStyle(el.closest(".writing-column").querySelector(".launch-files")) : style;
				return document.activeElement === el && style.outlineStyle === "none" && style.boxShadow === "none" &&
					(kind === "brief" ? line.borderTopColor : line.borderBottomColor) === style.caretColor &&
					(kind !== "title" || style.borderLeftWidth === "0px");
			}, kind), kind);
		}
	}
}
