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

const largeReview = "Orchestrator review feedback (v1):\n" + JSON.stringify({ pr, comments: Array.from({ length: 118 }, (_, i) => ({
	path: ["mobile/Export.ts", "mobile/Export.test.ts"][i] ?? "mobile/Route.ts", line: [218, 54][i] ?? i + 1,
	author: ["casey", "sam"][i] ?? "lee", url: pr + "#discussion_r" + (i + 1), threadId: "PRRT_" + i, id: "PRRC_" + i,
	body: ["Keep the **last good file** if the transfer stops. Write to a temporary file first.",
		"Cover the retry with a saved route and an interrupted connection.", undefined,
		"Check route export when a map update interrupts the transfer. See details [View report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)"][i] ??
		(i === 2 ? "Check the route export" : "Check route export") +
		" and keep the last known good file if the map connection changes before the export can be verified. Include coverage for case " + (i + 1) + ".",
})), reviews: [] }) + review.slice(review.indexOf("\n\nAddress"));
const largeChecks = [
	'CI is failing on PR #84 "Protect saved routes" (route → main).', "",
	"Failed: Android export (failed)", "Failure URL: https://github.com/example/atlas/actions/runs/1/job/2", "",
	"Log tail (last 871 lines):", "```", ...Array.from({ length: 870 }, (_, i) => "Running Android export integration test · case " + (i + 1)),
	"Expected the saved route. Received an empty file.", "```", "",
	"Failed: Type check (failed)", "", "Log tail (last 2 lines):", "```", "Checking source files", "Error: missing return type in Export.ts", "```", "",
	ci.slice(ci.indexOf("Use the included")),
].join("\n");
const damaged = 'Orchestrator review feedback (v1):\n{"pr":"' + pr + '","comments":[{"body":"' +
	"Inspect the exported file. ".repeat(1400) + "[guide](https://example.org)";

export const feedbackBodies = [largeReview, largeChecks, damaged];

export function feedbackHost({ rows, bodies }) {
	window.feedbackRows = rows;
	window.feedbackReads = [];
	window.scenario = 0;
	const encoder = new TextEncoder();
	const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });
	const bytes = bodies.map(body => encoder.encode(body));
	function part(data, start, length) {
		let end = Math.min(start + length, data.length);
		while ((data[end] & 192) === 128) end--;
		return decoder.decode(data.slice(start, end));
	}
	window.feedbackReply = (op, args, reply) => {
		if (args?.sessionId !== "river-200") return false;
		const i = window.scenario;
		const token = (i + 1).toString().repeat(64);
		if (op === "getSessionConversationSection") {
			if (args.sequence !== 5 || args.token !== token) throw Error("Unexpected section");
			window.feedbackReads.push([i, args.offset]);
			const text = part(bytes[i], args.offset, 16384);
			return reply({ status: 200, body: { token, text, offset: args.offset, next: args.offset + encoder.encode(text).length } }), true;
		}
		if (op !== "getSessionConversation") return false;
		const row = sequence => ({ sequence, revision: 1, id: "export-" + sequence, createdAt: "2026-11-01T09:02:00+10:00" });
		const messages = [
			{ ...row(1), kind: "message", role: "user", origin: "human", text: "How is the export fix going?" },
			{ ...row(2), kind: "message", role: "assistant", origin: "provider", text: "The patch is on PR #84. I’ll check the feedback before making the next change." },
		];
		const activities = [3, 4].map(n => ({ ...row(n), kind: "activity", activityKind: "command", status: "completed",
			summary: "Read", detail: { command: "cat route-" + n + ".json" } }));
		const entry = { ...row(5), revision: i + 1, bodyRef: { format: "markdown", token, bytes: bytes[i].length, partial: false, truncated: false } };
		const text = part(bytes[i], 0, 320);
		if (i === 1) activities.push({ ...entry, kind: "activity", activityKind: "system", status: "completed",
			summary: "Guidance", detail: { event: "steer", origin: "automation", text } });
		else messages.push({ ...entry, kind: "message", role: "user", origin: "automation", text });
		return reply({ status: 200, body: { sessionId: args.sessionId, mobilePage: true, conversationId: "export", activeBranchId: "main",
			usage: { contextUsed: 48000, contextWindow: 128000 }, mode: "chat", controller: "ready", turns: [],
			oldestSequence: 1, latestSequence: 5, hasMoreBefore: false, messages, activities } }), true;
	};
}

async function checkProjected({ page, button, before, capture, back }) {
	await button(/Route export/).tap();
	const pane = page.getByRole("region", { name: "Conversation" });
	const entry = pane.locator('[data-anchor="export-5"]');
	const field = page.getByRole("textbox");
	const position = () => entry.evaluate(el => el.getBoundingClientRect().top);
	const show = async name => {
		await settle(page);
		assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
			[...document.querySelectorAll(".sheet-body, .reading")].every(el => el.scrollWidth <= el.clientWidth)));
		await capture((before ? "before-" : "after-") + name + "-" + page.viewportSize().width);
	};
	for (const [i, name] of ["batch", "failures", "damaged"].entries()) {
		if (i) await page.evaluate(value => { window.scenario = value; window.burstEvents(); }, i);
		await entry.getByText((before ? [/feedback \(v1\)/, /CI is failing/, /Inspect the exported/] :
			[/View all 118 comments/, /CI failed/, /Couldn’t format/])[i]).first().waitFor();
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await show(name);
			if (before) continue;
			assert.doesNotMatch(await entry.innerText(), /Guidance|automation|feedback \(v1\)|Address the entire|Use the included|Running Android/);
			if (i === 0) {
				await field.fill("Keep this draft");
				await field.evaluate(el => el.setSelectionRange(2, 6));
				const action = button("View all 118 comments");
				await reach(action);
				const anchor = await position();
				await action.tap();
				const reader = page.getByRole("dialog", { name: "PR #84 · Review comments" });
				await reader.getByText("1–3 of 118").waitFor();
				await show("comments");
				await button("Next comments").tap();
				await reader.getByText("4–6 of 118").waitFor();
				if (width === 692) {
					await page.setViewportSize({ width: 920, height: 780 });
					await settle(page);
					const report = reader.getByRole("button", { name: "View report" });
					await report.tap();
					await page.getByText(/Revision 3/).first().waitFor();
					await settle(page);
					await capture("split-artifact");
					const preview = page.getByRole("dialog", { name: /Field report.md/ });
					await preview.getByText(/Revision 3/).waitFor();
					await reach(button("Close Field report.md"));
					await back();
					await reader.getByText("4–6 of 118").waitFor();
					await reach(report);
					await page.setViewportSize({ width, height });
				}
				await button("Previous comments").tap();
				await reader.getByText("1–3 of 118").waitFor();
				if (width === 351) {
					for (let start = 4; start <= 118; start += 3) {
						await button("Next comments").focus();
						await page.keyboard.press("Enter");
						await reader.getByText(start + "–" + Math.min(start + 2, 118) + " of 118").waitFor();
					}
					await reader.getByText(/Include coverage for case 118/).waitFor();
					assert.equal(await button("Next comments").count(), 0);
					await back();
				} else await page.keyboard.press("Escape");
				await settle(page);
				assert.equal(await position(), anchor);
				assert.equal(await field.inputValue(), "Keep this draft");
				assert.deepEqual(await field.evaluate(el => [el.selectionStart, el.selectionEnd]), [2, 6]);
				await field.fill("");
				await field.blur();
			} else if (i === 1) {
				const toggle = entry.locator("summary").first();
				await reach(toggle);
				await toggle.tap();
				const output = entry.locator("pre");
				await output.waitFor();
				await settle(page);
				assert.ok(await entry.evaluate(el => el.getBoundingClientRect().bottom <= el.closest(".reading").getBoundingClientRect().bottom));
				assert.ok(await output.evaluate(el => el.scrollTop > 0 && el.scrollHeight - el.scrollTop - el.clientHeight < 2));
				assert.equal((await output.innerText()).split("\n").length, 200);
				await show("tail");
				await toggle.focus();
				await page.keyboard.press("Enter");
				await output.waitFor({ state: "detached" });
				await toggle.blur();
			} else {
				await button("Show original").tap();
				await show("original");
				assert.ok(await page.locator("dialog pre").evaluate(el => el.scrollWidth <= el.clientWidth));
				const reader = page.getByRole("dialog");
				assert.equal(await reader.locator("pre").innerText(), damaged.slice(0, 320));
				await button("Load more").tap();
				await page.waitForFunction(() => document.querySelector("dialog pre")?.textContent.length > 320);
				assert.equal(await reader.locator("a, .document-link, img").count(), 0);
				await button("Return to conversation").tap();
			}
		}
	}
	const reads = await page.evaluate(() => window.feedbackReads);
	assert.equal(reads.length, before ? 0 : feedbackBodies.reduce((n, body) => n + Math.ceil(Buffer.byteLength(body) / 16384), 2));
	console.log("Projected review, CI and damaged feedback", feedbackBodies.map(body => Buffer.byteLength(body)), reads.length, "section reads");
	await back();
}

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
	await checkProjected({ page, button, before, capture, back });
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
		assert.match(await pane.innerText(), /2 steps.*casey.*218.*café.md.*sam.*View all 3 findings.*CI failed.*Browser checks.*Expected revision 2.*lint/s);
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
			if (url === reviews[0].url) await button("View all 3 findings").tap();
			await reach(target);
			await target.tap();
			assert.equal(await page.getByLabel("Select to copy").inputValue(), url);
			await back();
			if (url === reviews[0].url) { await button("Return to conversation").waitFor(); await back(); }
		}
		console.log(w, "px completed Chat: 54px header, 16px prose, 48px targets, refresh drift 0px");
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
	assert.equal(await page.locator(".pr-original pre").innerText(), feedbackRows[4].text);
	assert.deepEqual(await page.evaluate(() => window.chatWrites), []);
}
