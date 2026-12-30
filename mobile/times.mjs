import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export function timeHost() {
	const at = seconds => new Date(Date.UTC(2025, 11, 31, 13, 59, seconds)).toISOString();
	const message = (id, second, text, human = false) => ({
		id, kind: "message", createdAt: at(second), role: human ? "user" : "assistant",
		origin: human ? "human" : "provider", text, revision: 1,
	});
	const step = (id, second, summary) => ({ id, kind: "activity", createdAt: at(second),
		activityKind: "command", summary, revision: 1, status: "completed", detail: { output: "Checked" } });
	const live = { ...message("live", 96, "Checking the route…"), streaming: true, turnId: "active",
		senderDisplayName: "Northern survey · " + "FieldResearch".repeat(6) };
	const rows = [
		message("earlier", -10, "The path crosses the ford. ".repeat(45)),
		message("ask", 40, "Is it open?", true),
		{ ...message("answer", 42, "The **north bridge** is open."), turnId: "report" },
		step("one", 43, "Check route"), step("two", 53, "Read signs"), step("three", 60, "Verify trail"),
		{ ...step("thought", 61, "Reasoning"), activityKind: "reasoning", detail: { text: "Looking at the crossing." } },
		{ ...step("plan", 90, "Plan"), activityKind: "plan" },
		{ ...message("bad", 92, "Missing time"), createdAt: "invalid" },
		message("follow", 93, "Check the approach.", true),
		live,
		{ ...step("recovery", 97, "DSH integration recovered; continuing the same conversation"), activityKind: "system", detail: {} },
		{ ...message("waiting", 99, "Inspect the gates.", true), turnId: "queue" },
	].map((row, i) => Object.assign(row, { sequence: i + 1 }));
	window.updateTimePage = () => {
		live.text = "The route is clear. ".repeat(120);
		live.revision++;
		window.burstEvents();
	};
	window.timePage = args => {
		const start = args.beforeSequence ? 0 : 1;
		const page = start ? rows.slice(start) : rows.slice(0, 2);
		return { sessionId: args.sessionId, conversationId: "times", mode: "chat", controller: "busy",
			capabilities: ["steer"], turns: [
				{ id: "report", state: "completed", requestedAt: at(40), startedAt: at(41), completedAt: at(48) },
				{ id: "active", state: "running", requestedAt: at(93), startedAt: at(94), providerTurnId: "provider" },
				{ id: "queue", state: "queued", requestedAt: at(98), queuedPrompt: { messageId: "waiting", revision: 1, sequence: rows.length } },
			], messages: page.filter(m => m.kind === "message"), activities: page.filter(m => m.kind === "activity"),
			oldestSequence: start + 1, latestSequence: rows.length, hasMoreBefore: !!start };
	};
}

export async function checkTimes({ page, button, before, capture, back, device }) {
	const size = async (width, height, scale = 1, hour24 = true) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500, hour24 });
		await settle(page);
	};
	await size(351, 758);
	await button(/River Atlas/).tap();
	await button(/Survey creek/).tap();
	const pane = page.getByRole("region", { name: "Conversation" });
	const row = id => pane.locator('[data-anchor="' + id + '"]');
	const time = id => row(id).locator(".time-button");
	const group = button(/^5 steps/);
	const queue = button(/^Show 1 queued/);
	await row("live").waitFor();
	const prefix = before ? "before-times-" : "after-times-";
	for (const [width, height] of [[351, 758], [692, 716]]) {
		await size(width, height);
		await pane.evaluate(el => el.scrollTop = 0);
		await settle(page);
		await capture(prefix + width);
		const heights = await Promise.all([pane, row("follow"), row("answer"), group, queue].map(async node => (await node.boundingBox()).height));
		console.log("Chat, human, agent, steps, queue heights", width, heights);
		if (!before) {
			const slot = await page.locator(".chat-work").boundingBox();
			assert.equal(slot.height, 29);
			assert.ok(heights[0] + slot.height >= height - 162 && heights[1] <= 48 && heights[2] <= 64);
			assert.deepEqual(heights.slice(3), [48, 48]);
			await reach(time("ask"), time("answer"), button("Quote").first(), group, queue, button("Steer"));
			assert.equal(await row("follow").locator(".byline").count(), 0);
			assert.equal(await time("bad").count(), 0);
			assert.deepEqual(await pane.locator(".day").allTextContents(), ["1 Jan 2026"]);
			assert.equal(await time("ask").innerText(), "23:59");
			assert.equal(await time("answer").innerText(), "23:59");
			const offsets = await row("answer").locator(".byline").evaluate(line => {
				function baseline(node) {
					const mark = document.createElement("span");
					mark.style.display = "inline-block";
					node.append(mark);
					const y = mark.getBoundingClientRect().bottom;
					mark.remove();
					return y;
				}
				const center = node => node.getBoundingClientRect().top + node.getBoundingClientRect().height / 2;
				return [baseline(line.querySelector("strong")) - baseline(line.querySelector("time")),
					center(line.querySelector("svg")) - center(line.querySelector(".ghost svg"))];
			});
			assert.ok(offsets.every(n => Math.abs(n) <= 1), JSON.stringify(offsets));
			assert.equal(await row("plan").locator("time").count(), 0);
			assert.equal(await time("follow").innerText(), "00:00");
		}
	}
	await size(351, 758);
	await group.press("Enter");
	await settle(page);
	await capture(prefix + "steps");
	if (!before) {
		assert.equal(await pane.locator(".step-group time, .step-group .time-button, .step-group .exact").count(), 0);
		assert.equal(await pane.locator(".step-group .step").count(), 5);
		const quiet = row("two").locator(".step-title");
		await reach(quiet);
		await quiet.tap();
		await row("two").getByRole("button", { name: "Read full output" }).click();
		assert.equal(await row("two").locator("pre").innerText(), "Checked");
		assert.equal(await pane.locator(".step-group time, .step-group .exact").count(), 0);
		await capture(prefix + "quiet");
	}
	await group.tap();
	await queue.tap();
	await settle(page);
	await capture(prefix + "queue");
	if (!before) assert.match(await page.locator("dialog").innerText(), /Queued 00:00/);
	await back();
	if (before) return;
	await time("ask").tap();
	await page.getByRole("dialog", { name: "Local time" }).getByText(/Recorded .*23:59:40/).waitFor();
	await page.keyboard.press("Escape");
	await time("answer").press("Enter");
	const dialog = page.getByRole("dialog", { name: "Local time" });
	assert.match(await dialog.innerText(), /Sent .*23:59:42.*Turn started .*23:59:41.*Turn ended .*23:59:48/s);
	await capture(prefix + "detail");
	await back();
	assert.ok(await time("answer").evaluate(el => el === document.activeElement));
	const stamp = () => time("live").locator("time").getAttribute("datetime");
	const original = await stamp();
	await button("Earlier messages").tap();
	await row("earlier").waitFor();
	assert.equal(await row("ask").count(), 1);
	assert.equal(await time("ask").innerText(), "23:59");
	await row("answer").evaluate(el => el.scrollIntoView({ block: "center" }));
	await page.mouse.move(100, 240);
	await page.mouse.wheel(0, -80);
	await button("Jump to latest").waitFor();
	await settle(page);
	const anchor = (await row("answer").boundingBox()).y;
	await page.evaluate(() => window.updateTimePage());
	await row("live").getByText(/route is clear/).waitFor();
	await settle(page);
	assert.equal(await stamp(), original);
	assert.ok(Math.abs((await row("answer").boundingBox()).y - anchor) < 1);
	// Resume in a different zone. The instant and reading anchor survive
	// even though both local dates now belong to the same day.
	await device.send("Emulation.setTimezoneOverride", { timezoneId: "UTC" });
	// Settings can pause a still-visible split-screen activity. Only the
	// native onResume window event fires and the clock preference is unchanged.
	await page.evaluate(() => window.dispatchEvent(new Event("ao-window")));
	await settle(page);
	assert.equal(await time("live").innerText(), "14:00");
	assert.equal(await stamp(), original);
	assert.deepEqual(await pane.locator(".day").allTextContents(), []);
	assert.ok(Math.abs((await row("answer").boundingBox()).y - anchor) < 1);
	await device.send("Emulation.setTimezoneOverride", { timezoneId: "Australia/Brisbane" });
	await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
	await settle(page);
	assert.equal(await time("live").innerText(), "00:00");
	await device.send("Emulation.setTimezoneOverride", { timezoneId: "Australia/Adelaide" });
	await page.evaluate(() => window.dispatchEvent(new Event("languagechange")));
	await settle(page);
	assert.equal(await time("live").innerText(), "00:30");
	await device.send("Emulation.setTimezoneOverride", { timezoneId: "Australia/Brisbane" });
	await page.evaluate(() => window.dispatchEvent(new Event("ao-window")));
	await settle(page);
	assert.equal(await time("live").innerText(), "00:00");
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	await page.emulateMedia({ reducedMotion: "reduce" });
	for (const [w, h] of [[351, 471], [692, 425], [351, 275]]) {
		await size(w, h, 1.4, false);
		assert.equal(await stamp(), original);
		assert.match(await time("live").innerText(), /12:00\s*am/i);
		await time("live").evaluate(el => el.scrollIntoView({ block: "center" }));
		await settle(page);
		await reach(time("live"), queue, button("Steer"));
		const target = await time("live").boundingBox();
		const reading = await pane.boundingBox();
		assert.ok(target.y >= reading.y && target.y + target.height <= reading.y + reading.height,
			JSON.stringify({ w, h, target, reading }));
		assert.ok(await pane.evaluate(el => el.scrollWidth === el.clientWidth));
		await capture(prefix + h);
	}
	await size(351, 758);
	await button("Jump to latest").tap();
	await settle(page);
	assert.ok(await pane.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight < 2));
	await size(351, 425, 1.4, false);
	const notice = row("recovery");
	await notice.evaluate(el => el.scrollIntoView({ block: "start" }));
	await settle(page);
	assert.match(await notice.innerText(), /DSH integration recovered.*continuing/);
	assert.equal(await notice.locator("time, .time-button").count(), 0);
	await capture(prefix + "recovery");
	console.log("Local dates, queued and active turns, step cadence, disclosure, Back, revision and reading anchor passed");
}
