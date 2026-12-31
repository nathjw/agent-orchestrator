import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

const error = "The queue changed. Refresh and try again. (WORK_QUEUE_CHANGED) [request ao-cli/811c5593ca15c0641f694f28968aeedf]";
const code = "AO records all six PRs as merged with passing CI. The local `origin/main` stops at UX60, so I’m reviewing UX61 from its final PR commit. " +
	"The queue returned `" + error + "` and `Only this item’s orchestrator can supervise its lead (WORK_QUEUE_SCOPE)`. I recovered the original briefs and results from the six worker sessions.";
const emoji = ":robot: All six checks passed. :white_check_mark:\n\nThe release notes are ready for review. Use `:robot:` to mark the automated comments.\n\n" +
	'~~~js\nconst label = ":robot:"\nconst status = ":white_check_mark:"\n~~~\n\nUnrecognised names stay intact, like :river_atlas:.';

function conversation({ scene, text }) {
	const rows = [];
	const add = (time, entry) => rows.push({ id: "r" + rows.length, sequence: rows.length + 1, revision: 1,
		createdAt: "2026-12-" + time + ":00+10:00", turnId: "chat", ...entry });
	const message = (time, text, human = false) => add(time, { kind: "message", text,
		role: human ? "user" : "assistant", origin: human ? "human" : "provider" });
	const step = (activityKind, summary, detail = {}) => add("30T08:11", { kind: "activity", activityKind, status: "completed", summary, detail });
	if (scene === "goal") {
		message("29T23:08", "Hi", true);
		message("29T23:08", "Hi Nathan! What can I help you with?");
		message("30T08:11", ".", true);
		for (const goal of [{ objective: "Respond" }, null]) step("system", "Goal updated", { event: "goal.updated", goal });
		step("reasoning", "Thought");
		message("30T08:11", "I’m here whenever you’re ready.");
	} else if (scene === "code") {
		step("reasoning", "Thought");
		message("30T08:45", text);
		step("command", "Ran unzip", { command: "unzip report.zip" });
		message("30T08:46", "The implementation screens are close to the designs. The queue and task list now look consistent, and the New task editor keeps the writing area clear. I’m checking where the example data might hide problems, especially long replies, real PR feedback and approvals during live updates.");
	} else {
		message("30T08:44", "How do the release notes look?", true);
		message("30T08:45", text);
	}
	const live = scene === "code";
	window.stepPage = ({ sessionId }) => ({ sessionId, conversationId: scene, mode: "chat", controller: live ? "busy" : "ready",
		usage: { contextUsed: 129700, contextWindow: 258400 }, turns: [{ id: "chat", state: live ? "running" : "completed" }],
		messages: rows.filter(r => r.kind === "message"), activities: rows.filter(r => r.kind === "activity"),
		oldestSequence: 1, latestSequence: rows.length, hasMoreBefore: false });
}

async function measure(pane, literal) {
	const metrics = await pane.locator("p code").filter({ hasText: literal }).evaluate(el => {
		const font = getComputedStyle(el), body = getComputedStyle(el.parentElement);
		const canvas = document.createElement("canvas").getContext("2d");
		canvas.font = font.fontSize + " " + font.fontFamily;
		const bounds = el.closest("article").getBoundingClientRect();
		const rects = [...el.getClientRects()];
		return { code: parseFloat(font.fontSize), body: parseFloat(body.fontSize),
			fixed: canvas.measureText("iiii").width === canvas.measureText("WWWW").width,
			lines: rects.length, fits: rects.every(r => r.left >= bounds.left - 1 && r.right <= bounds.right + 1),
			rhythm: rects.length > 1 && Math.abs(rects[1].top - rects[0].top - parseFloat(body.lineHeight)) < 1 };
	});
	assert.ok(metrics.code >= .88 * metrics.body - .01 && metrics.code <= .95 * metrics.body && metrics.fixed &&
		metrics.lines > 1 && metrics.fits && metrics.rhythm, JSON.stringify(metrics));
	assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth && document.documentElement.scrollWidth <= innerWidth));
	return metrics;
}

export async function checkReadable({ page, button, before, capture, back }) {
	const sizes = [[351, 758], [692, 716]];
	async function resize(width, height, scale = 1) {
		await page.setViewportSize({ width, height });
		await page.evaluate(scale => {
			window.aoWindow = { scale, ime: false, hour24: false };
			window.dispatchEvent(new Event("ao-window"));
		}, scale);
		await settle(page);
	}
	await resize(...sizes[0]);
	await button(/River Atlas/).tap();
	const pane = page.getByRole("region", { name: "Conversation" });
	for (const [scene, text] of Object.entries({ code, emoji, goal: "" })) {
		await page.evaluate(conversation, { scene, text });
		await button(/Survey creek/).tap();
		await pane.locator(".message-text").first().waitFor();
		if (scene === "code") await button(/1 step.*Thought/).tap();
		for (const [width, height] of sizes) {
			await resize(width, height);
			await pane.evaluate(el => { el.scrollTop = 0; });
			await settle(page);
			await capture((before ? "before-" : "after-") + scene + "-" + width);
			if (before) continue;
			if (scene === "code") console.log(width, await measure(pane, error));
			if (scene === "goal") {
				assert.doesNotMatch(await pane.innerText(), /Goal updated|Completed/);
				assert.equal(await pane.locator(".day").count(), 1);
				await reach(button(/1 step.*Thought/));
			}
			if (scene === "emoji") {
				assert.match(await pane.innerText(), /🤖 All six checks passed. ✅/);
				assert.equal(await pane.locator("p code").innerText(), ":robot:");
				assert.ok((await pane.locator("pre").innerText()).includes('":white_check_mark:"'));
				const clipboard = await pane.locator(".message-text").last().evaluate(el => {
					const range = document.createRange();
					range.selectNodeContents(el);
					getSelection().removeAllRanges();
					getSelection().addRange(range);
					const expected = getSelection().toString().replace("🤖", ":robot:").replace("✅", ":white_check_mark:");
					let copied;
					window.addEventListener("copy", event => {
						copied = event.clipboardData.getData("text/plain");
						event.preventDefault();
					}, { once: true });
					document.execCommand("copy");
					getSelection().removeAllRanges();
					return { copied, expected };
				});
				assert.equal(clipboard.copied, clipboard.expected);
			}
		}
		await back();
	}
	if (before) return;
	const hash = "0123456789abcdef".repeat(16);
	const block = "# Show help\n  /opt/ao/releases/" + hash + "/bin/ao --help";
	await page.evaluate(conversation, { scene: "long", text: "Stored `" + hash + "`.\n\n~~~sh\n" + block + "\n~~~\n\n| Revision |\n|---|\n| `" + hash + "` |" });
	await button(/Survey creek/).tap();
	const pre = pane.locator("pre");
	await pre.waitFor();
	await page.evaluate(() => { document.documentElement.dataset.theme = "light"; });
	for (const size of sizes) {
		await resize(...size, 1.4);
		const table = await pane.locator(".table-scroll").evaluate(el => {
			const code = el.querySelector("td code");
			el.scrollLeft = 100;
			return { lines: code.getClientRects().length, scrolled: el.scrollLeft > 0 };
		});
		assert.deepEqual(table, { lines: 1, scrolled: true });
		const metrics = await measure(pane, hash);
		assert.ok(metrics.body > 20);
		assert.ok(await pre.evaluate(el => el.scrollWidth <= el.clientWidth));
	}
	await pane.getByRole("button", { name: "Quote", exact: true }).focus();
	await page.keyboard.press("Tab");
	assert.ok(await pre.evaluate(el => el === document.activeElement));
	await pre.locator("code").evaluate(el => getSelection().selectAllChildren(el));
	await page.keyboard.press("Control+c");
	const editor = page.getByRole("textbox", { name: /^Message / });
	await editor.press("Control+v");
	assert.equal(await editor.inputValue(), block);
	await back();
	await button(/Survey creek/).waitFor();
}
