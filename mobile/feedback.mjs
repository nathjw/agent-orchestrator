import { drawer } from "./screen-space.mjs";
import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

const pr = "https://github.com/example/atlas/pull/84";
const comments = [
	{ path: "mobile/screens.mjs", line: 218, author: "casey", body: "Test a **saved revision** while a newer file exists.\nBack should return to `café.md`.", url: pr + "#discussion_r1", threadId: "PRRT_1", id: "PRRC_1" },
	{ author: "sam", body: "Keep [the guide](https://example.org/guide) available.\n\n[Unsafe](javascript:alert(1))", url: pr + "#discussion_r2", id: "PRRC_2" },
];
const reviews = [{ author: "lee", body: "Restore the selection after refresh.", url: pr + "#pullrequestreview-1", id: "PRR_1", commit: "abc123" }];
const review = "Orchestrator review feedback (v1):\n" + JSON.stringify({ pr, comments, reviews }) +
	"\n\nAddress the entire feedback set, including any feedback received while working. Reproduce required findings, fix them, run the affected checks, push, and reply to and resolve addressed threads with evidence. Before requesting another review, reconcile ALL outstanding actionable feedback on this PR; do not treat completion of one finding as completion of the review. The daemon blocks re-review while feedback remains outstanding. If a finding needs a human decision, report that blocker instead of resolving it without addressing it. Continue the authorized workflow; this message does not authorize merging.";
const logs = Array.from({ length: 40 }, (_, i) => "Reading saved revision " + (i + 1));
const ci = [
	'CI is failing on PR #84 "Restore the selected file" (route → main).', "",
	"Failed: Android · Browser checks (failed)", "Failure URL: https://github.com/example/atlas/actions/runs/1/job/2", "",
	"Log tail (last 41 lines):", "```", ...logs, "Expected revision 2. Received revision 3.", "```", "",
	"Failed: lint (failed)", "", "Log tail (last 2 lines):", "```", "Check the route", "Error: missing return type", "```", "",
	"Use the included log tail and failure URL first; fetch full CI logs only if you need additional context. Fix the issues and push again.",
	"PR: " + pr,
].join("\n");

export const feedbackRows = [
	{ kind: "activity", activityKind: "command", status: "completed", summary: "Inspect files" },
	{ kind: "activity", activityKind: "command", status: "completed", summary: "Read tests" },
	{ kind: "activity", activityKind: "system", status: "completed", summary: "Guidance", detail: { event: "steer", origin: "automation", text: review } },
	{ kind: "message", role: "user", origin: "automation", text: ci },
	{ kind: "message", role: "user", origin: "automation", text: "Orchestrator review feedback (v1):\n{broken" },
	{ kind: "message", role: "user", origin: "automation",
		text: "There are merge conflicts on PR #12345. Rebase onto the base branch and resolve them.\nPR: https://github.com/example/atlas/pull/12345" },
	{ kind: "message", role: "assistant", origin: "provider", text: "The report is ready.\n\n" + "The route is marked. ".repeat(90) },
].map((row, i) => ({ ...row, createdAt: new Date(Date.UTC(2026, 3, 1, 9, i)).toISOString(), id: "pr-" + i, sequence: i + 1, revision: 1 }));

export async function checkFeedback({ page, button, before, capture, back }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	await button(/River Atlas/).tap();
	await button(/Fix route export/).tap();
	const pane = page.getByRole("region", { name: "Conversation" });
	const batch = pane.locator('[data-anchor="pr-2"]');
	const checks = pane.locator('[data-anchor="pr-3"]');
	const log = checks.locator("summary").first();
	await batch.waitFor();
	assert.equal(await page.getByRole("textbox").count(), 0);
	const scroll = async target => {
		await target.evaluate(el => el.scrollIntoView({ block: "start" }));
		await settle(page);
	};
	const size = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500, hinge: null, hour24: false });
		await settle(page);
	};
	for (const [w, h] of [[351, 758], [692, 716]]) {
		await size(w, h);
		for (const [label, target] of [["review", batch], ["checks", checks]]) {
			await scroll(target);
			await capture((before ? "before-" : "after-") + label + "-" + w);
		}
		if (before) continue;
		assert.equal((await page.locator("header").first().boundingBox()).height, 54);
		assert.equal(await batch.locator("p").first().evaluate(el => getComputedStyle(el).fontSize), "16px");
		assert.doesNotMatch(await pane.innerText(), /feedback \(v1\)|PRRT_|PRRC_|Address the entire|Reading saved revision|Use the included/);
		assert.match(await pane.innerText(), /2 steps.*casey.*218.*café.md.*sam.*Changes requested.*lee.*CI failed.*Browser checks.*Expected revision 2.*lint/s);
		assert.equal(await pane.locator("a, img, details[open]").count(), 0);
		assert.equal(await button("Unsafe").count(), 0);
		assert.equal(await batch.getByRole("button", { name: "PR #84" }).count(), 1);
		await reach(log);
		assert.equal(await checks.locator("time, .time-button").count(), 0);
		await log.tap();
		await checks.locator("pre").waitFor();
		await capture("after-log-" + w);
		const top = () => checks.evaluate(el => Math.round(el.getBoundingClientRect().top));
		const position = await top();
		await page.evaluate(() => {
			window.feedbackRows.at(-1).text += " Updated report " + window.innerWidth + ".";
			window.feedbackRows.at(-1).revision++;
			window.burstEvents();
		});
		await pane.getByText("Updated report " + w + ".").waitFor();
		await settle(page);
		assert.equal(await top(), position);
		assert.match(await checks.locator("pre").innerText(), /Reading saved revision 40/);
		await log.focus();
		await page.keyboard.press("Enter");
		await checks.locator("pre").waitFor({ state: "detached" });
		await page.mouse.move(w / 2, h / 2);
		await page.mouse.wheel(0, -300);
		await page.waitForFunction(y => document.querySelector('[data-anchor="pr-3"]').getBoundingClientRect().top > y, position + 10);
		await scroll(batch);
		for (const [target, url] of [
			[button("PR #84").first(), pr],
			[button("Comment 1 by casey"), comments[0].url],
			[button("the guide"), "https://example.org/guide"],
			[button("Review by lee"), reviews[0].url],
		]) {
			await reach(target);
			await target.tap();
			assert.equal(await page.getByLabel("Select to copy").inputValue(), url);
			await back();
		}
		console.log(w, "px completed Chat: 52px header, 16px prose, 48px targets, refresh drift 0px");
	}
	if (before) return;
	await drawer(button);
	await button("Settings").tap();
	await page.getByLabel("Light").check();
	await back();
	for (const [w, h] of [[351, 425], [692, 457]]) {
		await size(w, h, 1.4);
		const conflict = pane.locator('[data-anchor="pr-5"]');
		await conflict.getByText("Merge conflicts").waitFor();
		for (const event of [checks, conflict]) {
			await scroll(event);
			const line = event.locator(".pr-line").first();
			await reach(line.getByRole("button", { name: /^PR #/ }));
			assert.equal(await line.locator(".time-button").count(), 0);
			assert.ok(await line.evaluate(el => el.scrollWidth <= el.clientWidth));
			assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth));
		}
		await capture("after-conflict-" + w);
		await scroll(log);
		await reach(log);
		await log.tap();
		await checks.locator("pre").waitFor();
		assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth));
		await capture("after-large-" + w);
		await log.tap();
	}
	const original = pane.getByText(/Show original/);
	await scroll(original);
	await original.tap();
	assert.equal(await pane.locator(".pr-original pre").innerText(), feedbackRows[4].text);
	assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
}
