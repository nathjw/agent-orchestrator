import assert from "node:assert/strict";
import { checkDisclosure } from "./review-layout.mjs";
import { checkDialogAncestors, reach, settle } from "./screen-space.mjs";

const review = `**Boundary case covered.** Trails exactly at the distance limit stay in the results.

I checked the filter against three saved routes. The accessible path and the riverside path both end at 8 km. The ridge trail runs to 8.1 km.

- The two 8 km routes stay visible.
- The longer route drops out.
- Removing the filter restores all three routes.

The comparison uses the original distance in metres. Rounding happens only in the label, so switching units does not change which trails appear. The regression test also covers a route with an unknown length.`;

export function reviewerHost() {
	const sessionId = "river-199";
	const prUrl = "https://github.com/example/atlas/pull/34";
	const targetSha = "4a7cd623".repeat(5);
	const primary = { reviewId: "panel-a", harness: "codex", mode: "chat" };
	const supporting = { ...primary, reviewId: "panel-b", harness: "claude-code" };
	const at = "2026-11-01T22:35:00Z";
	const pass = { ...primary, id: "second", sessionId, createdAt: at, prUrl, targetSha,
		batchId: "batch", status: "complete", body: "Boundary case covered.", githubReviewId: "2", verdict: "approved" };
	const runs = [
		{ ...pass, id: "first", batchId: "", createdAt: "2026-11-01T08:00:00Z", targetSha: "26f93ace".repeat(5),
			body: "Include trails exactly at the distance limit.", verdict: "changes_requested", status: "delivered", deliveredAt: at },
		pass, { ...pass, ...supporting, id: "report", parentRunId: pass.id, body: "Distance tests passed.", githubReviewId: "" },
	];
	if (sessionStorage.cancelled) pass.status = "cancelled";
	window.editorLab = { selection: [{ name: "map.png", mimeType: "image/png", id: "map", bytes: 32 }] };
	window.panel = { reviewerSurface: primary, activeReviewers: [primary, supporting], runs,
		reviews: [{ prUrl, prNumber: 34, targetSha, status: "up_to_date" }] };
	window.reviewRequests = [];
	const decisions = new Set();
	const sent = new Map();
	let model = "river";
	function history(reviewId, before, host) {
		const turn = { id: "check", requestedAt: at, state: window.requestKind ? "running" : "completed", providerTurnId: "turn" };
		const user = { kind: "message", id: "ask", role: "user", origin: "human", sequence: 7, revision: 1,
			text: "Which case did you check most closely?", createdAt: at.replace("35", "36") };
		const reply = { ...user, id: "reply", role: "assistant", origin: "provider", turnId: turn.id,
			text: reviewId === "panel-a" ? "Changing the lead’s setting and saving the item must leave both reviewers unchanged." :
				"Checked the distance limit for " + reviewId + "." };
		const messages = [
			{ ...reply, sequence: 6, id: "start", createdAt: at, text: "The work item keeps separate permissions for the lead and each reviewer. I checked the saved values after reopening the item." },
			user, { ...reply, sequence: 8 },
		];
		const received = sent.get(host + "/" + reviewId);
		if (received) messages.push({ ...user, ...received, sequence: 10, id: "new" });
		const activities = Array.from({ length: 5 }, (_, i) => ({ kind: "activity", id: "step" + i,
			sequence: i + 1, turnId: turn.id, activityKind: "command", status: "completed",
			summary: "Reviewed the changes", detail: { command: "git diff", output: "Reviewed" } }));
		if (window.paged && !before) { messages.shift(); activities.splice(0); }
		if (before) messages.splice(1);
		const kind = window.requestKind;
		if (kind) activities.push({ kind: "activity", activityKind: kind, sequence: 9, turnId: turn.id, revision: 1,
			id: "gate", requestId: "0", status: decisions.has(kind) ? "resolved" : "pending", summary: "Check the trail",
			detail: kind === "approval" ? { method: "item/commandExecution/requestApproval", commandScopeComplete: true,
				rawCommand: "node verify.mjs", cwd: "/work", decisions: [{ id: "accept", kind: "allow_once" }, { id: "decline", kind: "reject_once" }] } :
				{ inputMode: "form", schema: { type: "object", properties: { path: { title: "Trail", type: "string" } }, required: ["path"] } } });
		if (host.startsWith("c")) messages[0].text = "Other paired host";
		return { sessionId, reviewBranchGuard: !window.legacy, reviewId: window.legacy ? undefined : reviewId, harness: runs.find(r => r.reviewId === reviewId).harness,
			activeBranchId: window.reviewerBranch ?? "panel:root", mode: "chat", controller: kind ? "busy" : "ready", conversationId: "conversation-" + reviewId,
			oldestSequence: activities[0]?.sequence ?? 7, latestSequence: 10, hasMoreBefore: window.paged && !before,
			usage: { contextUsed: 3100, contextWindow: 96000 },
			turns: [turn], messages, activities, capabilities: ["compaction", "images", "models", "steer", "interrupt",
				reviewId === supporting.reviewId ? "elicitation" : "user_input", ...window.withholdApprovals ? [] : ["approvals"]] };
	}
	window.reviewerReply = (op, args, tasks, reply, handle) => {
		window.reviewRequests.push({ op, args, handle });
		const task = tasks.find(t => t.id === sessionId);
		const respond = (body, status = 200) => { reply({ status, body }); return true; };
		if (op === "listReviews") return window.older ? respond({ code: "ROUTE_NOT_FOUND" }, 404) : respond(window.panel);
		if (op === "getReviewerConversation") {
			if (window.denied) return respond({}, 403);
			if (window.missing) return respond({ ...history(args.reviewId, null, handle), conversationId: "", controller: "stopped" });
			return respond(history(args.reviewId, args.beforeSequence, handle));
		}
		if (op === "interruptReviewerConversationTurn") { window.requestKind = ""; return respond({}, 204); }
		if (op === "listReviewerConversationModels") return respond({ selected: { model, reasoningEffort: "high" },
			models: [{ id: "river", efforts: ["high"] }, { id: "atlas", efforts: ["high"] }] });
		if (op === "setReviewerConversationSettings") { model = args.body.model; return respond(args.body); }
		if (op === "sendReviewerConversationMessage") {
			if (window.sendError === "timeout") return respond({}, 504);
			if (window.sendError === "changed") {
				// Rotate the pass after the bridge dispatched the upload, before recording it.
				const previous = runs[0];
				previous.status = "complete";
				previous.body = "Finished " + previous.id;
				const id = previous.id + "-next";
				runs.unshift({ ...previous, id, batchId: id, body: "", status: "running",
					createdAt: new Date(Date.parse(previous.createdAt) + 60000).toISOString() });
				return respond({ code: "CHAT_REVIEW_CHANGED" }, 409);
			}
			sent.set(handle + "/" + args.reviewId, { clientMessageId: args.clientMessageId, text: args.text });
			return window.loseReply ? respond({}, 504) : respond({ duplicate: false, state: "running", turnId: "new" }, 202);
		}
		if (op === "resolveReviewerConversationInput" || op === "resolveReviewerConversationApproval") {
			decisions.add(window.requestKind);
			return respond({}, 204);
		}
		if (op === "listCoordinationWork") return respond({ requests: [] });
		if (op === "listReports") return respond({ reports: [] });
		if (op === "listTaskAgents") return respond({ agents: [] });
		const handled = window.changesReply(op, args, tasks, reply);
		if (handled) return true;
		Object.assign(task, { harness: "codex", prs: [{ url: prUrl, number: 34, state: "merged", review: "approved" }] });
		if (window.dedicated) Object.assign(task, { taskType: "pr_review", prs: [] });
		if (op === "getSession" && args.sessionId === sessionId) return respond({ session: task });
		return false;
	};
}

export async function checkReviewers({ page, button, before, back, capture }) {
	const phase = before ? "before" : "after";
	await page.emulateMedia({ reducedMotion: "reduce" });
	async function record(name) {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await settle(page);
			await capture([phase, name, width].join("-"));
			if (name === "15-reviews") console.log("Review height", width,
				await page.locator(before ? "button.member-row" : ".review-finding").first().evaluate(el => el.offsetHeight));
			if (!before) {
				const report = await page.evaluate(() => {
					const pane = document.querySelector(".primary .reading");
					const copy = document.querySelector(".member-row .member-copy");
					return { copy: copy?.offsetHeight, clipped: copy && copy.scrollHeight > copy.clientHeight, overflow: pane.scrollWidth > pane.clientWidth, header: document.querySelector("header").offsetHeight,
						row: document.querySelector(".member-row")?.offsetHeight, reply: document.querySelector(".reply-line")?.offsetHeight };
				});
				console.log(name, width, report);
				assert.ok(!report.overflow && report.header >= 53 && report.header <= 55);
				if (name === "16-reviewer") {
					assert.equal(report.reply, 52);
					assert.equal(await page.locator(".byline time").count(), 2);
				} else {
					// The cancellation note can wrap at the cover width with wider
					// system fonts. Retain both the minimum and the padding budget.
					const wraps = name === "15-reviews" && width === 351 && report.copy > 40;
					assert.ok(!report.clipped && report.row >= 62 && report.row <= (wraps ? Math.min(83, report.copy + 23) : 64));
					assert.ok(report.row >= report.copy + 21);
				}
			}
		}
	}
	await button(/River Atlas/).click();
	await button(/Trail search filters/).click();
	const editor = page.locator(".reply textarea");
	await editor.fill("Keep this lead reply");
	await button(/^Choose view/).click();
	if (!before) await page.waitForFunction(() => document.querySelector('button[aria-label="Team"]')?.ariaDescription === "3");
	await button("Team").click();
	await page.locator(".team-member").waitFor();
	await record("14-team");
	if (before) await record("16-reviewer");
	else {
		assert.equal(await page.evaluate(() => window.calls.includes("getReviewerConversation")), false);
		const open = button(/Codex.*Primary reviewer/);
		await button(/Earlier rounds/).click();
		await page.getByText(/Primary reviewer · Round 1/).waitFor();
		await button(/Earlier rounds/).click();
		await open.click();
		await page.getByText(/Changing the lead/).waitFor();
		await record("16-reviewer");
		await back();
		await open.waitFor();
		assert.ok(await open.evaluate(e => e === document.activeElement));
	}
	await back();
	assert.equal(await editor.inputValue(), "Keep this lead reply");
	await page.evaluate(text => {
		const { runs } = window.panel;
		runs[1].body = text;
		runs.push({ ...runs[1], id: "cancelled", status: "cancelled", reviewId: "abandoned",
			body: "", batchId: "", verdict: "", githubReviewId: "", createdAt: "2026-11-03T08:00:00Z" });
	}, review);
	await button(/^Choose view/).click();
	await button("Changes").click();
	await button("Reviews").click();
	await page.getByText(/Boundary case covered/).waitFor();
	await record("15-reviews");
	if (!before) {
		const header = button("Codex Primary Approved");
		const second = button("Claude Code Supporting Approved");
		const block = page.locator(".review-finding").filter({ has: header });
		const collapse = block.getByRole("button", { name: "Collapse review" });
		assert.equal(await button("Read full review").count(), 1);
		assert.equal(await button(/Cancelled/).count(), 0);
		assert.match(await header.getAttribute("aria-description"), /#34 · Round 2 · Primary/);
		await checkDisclosure({ page, capture, kind: "review", name: "15-reviews", text: review, block, header, height: 145,
			next: [second, button("Codex Primary Changes requested"), page.locator(".publication summary")],
			context: page.getByText("Round 1 · Previous revision") });
		await collapse.focus();
		await page.setViewportSize({ width: 351, height: 758 });
		const cancelled = page.locator(".cancelled-review .member-row");
		await cancelled.locator("small").evaluate(note => note.style.letterSpacing = "1px");
		await settle(page);
		assert.ok(await cancelled.evaluate(row => {
			const copy = row.querySelector(".member-copy");
			return copy.offsetHeight > 40 && row.offsetHeight >= copy.offsetHeight + 21 &&
				row.offsetHeight <= copy.offsetHeight + 23 && copy.scrollHeight === copy.clientHeight;
		}));
		await page.evaluate(() => {
			const { runs } = window.panel;
			runs.push({ ...runs[1], id: "draft", parentRunId: "second", batchId: "internal",
				createdAt: "2026-11-01T22:35:00.001Z", verdict: "changes_requested",
				body: "Check southern tracks.\n\n[Map](https://example.org/trails) · [Bad](javascript:alert(1))\n\n" +
					"[Field report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)\n\n<img src=x>" });
			window.burstEvents();
		});
		await page.getByText(/Independent draft · changes requested/).waitFor();
		await page.getByText("Check southern tracks.").waitFor();
		assert.ok(await collapse.evaluate(el => document.activeElement === el));
		const draft = page.locator(".vote").filter({ hasText: "Independent draft" });
		await draft.getByRole("button", { name: "Read full review" }).press("Enter");
		assert.equal(await button("Collapse review").count(), 2);
		assert.equal(await draft.locator("img, a").count(), 0);
		assert.equal(await draft.locator(".document-link").count(), 2);
		const reads = () => page.evaluate(() => window.reviewRequests.filter(r => r.op === "getReviewerConversation").length);
		const count = await reads();
		await button("Map").tap();
		assert.equal(await page.getByLabel("Address · select to copy").inputValue(), "https://example.org/trails");
		await checkDialogAncestors(page.getByRole("dialog", { name: "Link destination" }));
		await back();
		await button("Field report").tap();
		const file = page.getByRole("dialog", { name: /Field report.md/ });
		await file.getByText(/Revision 3/).waitFor();
		await checkDialogAncestors(file);
		await back();
		assert.equal(await reads(), count);
		await draft.getByRole("button", { name: "Collapse review" }).click();
		// A second Claude slot must have its own disclosure and chat even
		// though both supporting reviewers share the same harness.
		await page.evaluate(() => {
			const { runs, activeReviewers } = window.panel;
			const other = { ...activeReviewers[1], reviewId: "panel-c" };
			activeReviewers.push(other);
			runs.push({ ...runs[2], ...other, id: "other", body: runs[1].body });
			window.burstEvents();
		});
		const other = button("Claude Code 2 Supporting Approved");
		await other.waitFor();
		const slot = page.locator(".review-finding").filter({ has: other });
		await page.locator(".publication summary").tap();
		await page.getByText("Delivered to lead").waitFor();
		await slot.getByRole("button", { name: "Read full review" }).tap();
		await other.tap();
		await page.getByText(/distance limit for panel-c/).waitFor();
		await back();
		await page.getByText("Delivered to lead").waitFor();
		await page.locator(".publication summary").tap();
		await slot.getByRole("button", { name: "Collapse review" }).click();
		await header.click();
		await page.getByText(/Changing the lead/).waitFor();
		await back();
		await collapse.waitFor();
		await settle(page);
		assert.ok(await header.evaluate(el => document.activeElement === el));
		await reach(header);
		assert.equal(await button("Collapse review").count(), 1);
		await page.evaluate(() => {
			window.aoWindow = { scale: 1.45, ime: false };
			window.dispatchEvent(new Event("ao-window"));
			document.documentElement.dataset.theme = "light";
		});
		await page.setViewportSize({ width: 320, height: 670 });
		await settle(page);
		assert.ok(await page.locator(".primary .reading").evaluate(e => e.scrollWidth <= e.clientWidth));
		assert.ok(await page.locator(".member-row").evaluateAll(rows => rows.every(e =>
			e.getBoundingClientRect().height >= 48 && e.getBoundingClientRect().right <= 320)));

		// Exercise keyboard collapse after the active reader has scrolled away.
		await collapse.focus();
		await collapse.evaluate(el => { el.closest(".reading").scrollTop += 640; });
		await settle(page);
		await page.keyboard.press("Enter");
		await settle(page);
		await reach(block.getByRole("button", { name: "Read full review" }));
		await page.evaluate(() => {
			window.panel.runs[1].status = "running";
			window.burstEvents();
		});
		await button(/Codex.*Primary.*Reviewing/).click();
		await editor.fill("Keep the southern tracks");
		await button("Attach images").click();
		await button(/1 file · map.png/).waitFor();
		await page.evaluate(() => {
			sessionStorage.cancelled = "yes";
			window.panel.runs[1].status = "cancelled";
			window.burstEvents();
		});
		const copy = button(/View phone copy/);
		await copy.waitFor();
		assert.equal(await editor.count(), 0);
		assert.equal(await button(/Send message|Queue message/).count(), 0);
		await settle(page);
		await page.reload();
		await copy.click();
		assert.equal(await page.getByLabel("Select to copy").inputValue(), "Keep the southern tracks");
		await page.getByText("map.png", { exact: true }).first().waitFor();
		await back();
		await back();
		await page.locator(".cancelled-review").waitFor();
		await copy.waitFor();
		await page.evaluate(() => {
			const { runs } = window.panel;
			runs.push({ ...runs[1], id: "workflow-42", batchId: "workflow", createdAt: "2026-11-05T12:00:00Z",
				status: "complete", body: "Workflow evidence" });
			window.burstEvents();
		});
		await page.getByText("Workflow evidence", { exact: true }).waitFor();
		assert.equal(await button(/Workflow evidence/).count(), 0);
		await button(/^Choose view/).click();
		await button("Team").click();
		await copy.click();
		assert.equal(await page.getByLabel("Select to copy").inputValue(), "Keep the southern tracks");
		await button("Discard phone copy").click();
		await button("Discard").click();
		await copy.waitFor({ state: "detached" });
		assert.ok(await page.evaluate(() => window.reviewRequests.every(r => /^(list|get)/.test(r.op))));
	}
}

// Run these against fresh ports after the corresponding lead/child journeys.
export async function checkReviewerActions({ page, button, back, mode }) {
	const editor = page.locator(".reply textarea");
	const primary = button(/Codex.*Primary reviewer/);
	const supporting = button(/Claude Code.*Supporting reviewer/);
	const operations = () => page.evaluate(() => window.reviewRequests.filter(r => /^(send|set|resolve|change|resume|steer|interrupt|stage|promote|switch|apply)/.test(r.op)));
	async function open() {
		await button(/River Atlas/).click();
		await button(/Trail search filters/).click();
		await button(/^Choose view/).click();
		await button("Team").click();
	}
	if (mode === "--team") await page.evaluate(() => {
		window.dedicated = true;
		const { runs, activeReviewers } = window.panel;
		for (const id of ["panel-c", "panel-d"]) {
			const other = { ...activeReviewers[1], reviewId: id };
			activeReviewers.push(other);
			runs.push({ ...runs[2], ...other, id });
		}
		activeReviewers[1].mode = "tui";
	});
	await open();
	await primary.waitFor();
	assert.ok(!(await page.evaluate(() => window.calls.includes("getReviewerConversation"))));
	if (mode === "--team") {
		await page.getByText(/Terminal only/).waitFor();
		assert.equal(await button(/Claude Code 1/).count(), 0);
		await button(/Claude Code 3/).click();
		await page.getByText(/distance limit for panel-d/).waitFor();
		await back();
		await page.evaluate(() => window.missing = true);
		await button(/Claude Code 2/).click();
		await page.getByText(/No saved conversation/).waitFor();
		await back();
		await page.evaluate(() => { window.missing = false; window.requestKind = "approval"; window.legacy = true; });
		await primary.click();
		await page.getByText(/doesn’t offer verified reviewer responses/).waitFor();
		assert.equal(await button("Deny").count(), 0);
		await back();
		await page.evaluate(() => { window.denied = true; });
		await primary.click();
		await page.getByText(/Access denied/).waitFor();
		assert.equal(await editor.count(), 0);
		await back();
		await page.evaluate(() => { window.older = true; window.burstEvents(); });
		await page.getByText(/Update AO on the host to load reviewers/).waitFor();
		assert.deepEqual(await operations(), []);
		return;
	}
	if (mode === "--changes") {
		await primary.click();
		await editor.fill("Draft pinned to round two");
		await editor.evaluate(e => e.setSelectionRange(7, 7));
		for (const [width, height, scale, ime] of [[320, 670, 1, false], [351, 405, 1.4, true], [692, 716, 1, false], [920, 740, 1, false]]) {
			await page.setViewportSize({ width, height });
			await page.evaluate(({ scale, ime }) => {
				window.aoWindow = { scale, ime, hinge: null };
				window.dispatchEvent(new Event("ao-window"));
				window.ordered("lab-0");
			}, { scale, ime });
			await settle(page);
			assert.equal(await editor.evaluate(e => e.selectionStart), 7);
			assert.ok(await editor.evaluate(e => e === document.activeElement));
			assert.ok(await page.locator(".primary .reading").evaluate(e => e.scrollWidth <= e.clientWidth));
		}
		await page.reload();
		await editor.waitFor();
		assert.equal(await editor.inputValue(), "Draft pinned to round two");
		await back();
		await primary.waitFor();
		await button(/^Choose view/).click();
		await button("Changes").click();
		await button("Reviews").click();
		const old = button("Codex Primary Changes requested");
		const selected = button("Codex Primary Approved");
		await page.evaluate(text => {
			for (const run of window.panel.runs.filter(r => r.reviewId === "panel-a")) run.body = text;
			window.burstEvents();
		}, review);
		await page.locator(".review-finding").filter({ has: old }).getByRole("button", { name: "Read full review" }).click();
		await old.click();
		await page.getByText(/Read-only · Superseded review/).waitFor();
		await button("More").click();
		assert.equal(await button(/Rename|Restart agent|Resume agent|Stop all agents|Reset orchestrator/).count(), 0);
		await back();
		assert.equal(await editor.count(), 0);
		await back();
		await page.locator(".review-finding").filter({ has: old }).getByRole("button", { name: "Collapse review" }).waitFor();
		await page.locator(".review-finding").filter({ has: selected }).getByRole("button", { name: "Read full review" }).waitFor();
		await selected.click();
		await editor.waitFor();
		assert.equal(await editor.inputValue(), "Draft pinned to round two");
		await button("Attach images").click();
		await button(/1 file · map.png/).waitFor();
		assert.equal(await button(/View phone copy/).count(), 0);
		// Race a new pass with dispatch, before the client sees an event.
		await page.evaluate(() => {
			const { runs } = window.panel;
			runs.unshift({ ...runs[1], id: "new", createdAt: "2026-11-04T10:00:00Z", status: "running", batchId: "new", body: "" });
		});
		await button("Send message").click();
		await page.getByText(/Read-only · Superseded review/).waitFor();
		await button(/View phone copy/).click();
		assert.equal(await page.getByLabel("Select to copy").inputValue(), "Draft pinned to round two");
		await back();
		await back();
		await selected.waitFor();
		await page.waitForFunction(() => document.activeElement?.closest(".review-finding")?.innerText.includes("Boundary case"));
		// The panel restarts the same primary on a fresh provider branch.
		await page.evaluate(() => { window.reviewerBranch = "next"; });
		await selected.click();
		await page.getByText(/Changing the lead/).waitFor();
		await page.getByText(/Read-only · Superseded review/).waitFor();
		assert.equal(await editor.count(), 0);
		await button(/View phone copy/).click();
		assert.equal(await page.getByLabel("Select to copy").inputValue(), "Draft pinned to round two");
		await page.getByText("map.png", { exact: true }).first().waitFor();
		await back();
		await back();
		await button(/Codex.*Reviewing/).click();
		await editor.waitFor();
		assert.equal(await editor.inputValue(), "");
		assert.equal(await button(/View phone copy|map.png/).count(), 0);
		assert.deepEqual(await operations(), []);
		for (const retry of [false, true]) {
			const run = retry ? "new-next" : "new";
			const draft = "Keep the map for " + run;
			await editor.fill(draft);
			await button("Attach images").click();
			await button(/1 file · map.png/).waitFor();
			if (retry) {
				await page.evaluate(() => { window.sendError = "timeout"; });
				await button("Send message").click();
				await page.getByText(/Delivery uncertain/).first().waitFor();
			}
			await page.evaluate(() => { window.sendError = "changed"; });
			await button(retry ? "Retry · Send message" : "Send message").click();
			await page.getByText(/Read-only · Superseded review/).waitFor();
			await back();
			await page.locator(".review-finding").filter({ has: page.getByText("Finished " + run, { exact: true }) })
				.getByRole("button", { name: /Codex.*Primary/ }).click();
			const copy = button(/View phone copy/);
			await copy.waitFor();
			assert.match(await copy.innerText(), retry ? /Unconfirmed delivery/ : /Unsent draft/);
			await copy.click();
			assert.equal(await page.getByLabel("Select to copy").inputValue(), draft);
			await page.getByText("map.png", { exact: true }).first().waitFor();
			await back();
			await back();
			await button(/Codex.*Reviewing/).click();
			await editor.waitFor();
			assert.equal(await editor.inputValue(), "");
			assert.equal(await button(/View phone copy|map.png/).count(), 0);
		}
		const writes = await operations();
		assert.deepEqual(writes.map(r => r.args.expectedRunId), ["new", "new-next", "new-next"]);
		assert.ok(writes.every(r => r.op === "sendReviewerConversationMessage" && r.args.reviewId === "panel-a"));
		assert.deepEqual(writes.map(r => r.args.images.ids), [["map"], ["map"], ["map"]]);
		assert.equal(writes[1].args.clientMessageId, writes[2].args.clientMessageId);
		return;
	}
	await page.evaluate(() => { window.paged = true; window.loseReply = true; });
	await supporting.click();
	await button("Earlier messages").click();
	await page.getByText(/separate permissions/).waitFor();
	assert.equal(await page.locator(".chat-context").innerText(), "3.1k / 96k");
	await editor.fill("/compact");
	await editor.press("Control+Enter");
	assert.equal(await page.locator(".slash-picker").count(), 0);
	assert.ok(await button("Compact conversation").isDisabled());
	assert.ok(!await page.evaluate(() => window.calls.some(op => /^(compact|send|stage|listSessionConversationSkills)/.test(op))));
	await editor.fill("Can you verify the limit?");
	await button("Send message").click();
	await page.getByText("Can you verify the limit?", { exact: true }).first().waitFor();
	await page.waitForFunction(() => document.querySelector(".reply textarea")?.value === "");
	await page.evaluate(() => { window.paged = false; window.requestKind = "user_input"; window.burstEvents(); });
	await button("Choose answer").click();
	await page.getByRole("textbox", { name: /Trail/ }).fill("North");
	await button("Review answer").click();
	await button("Send answer").click();
	await page.waitForFunction(() => window.reviewRequests.some(r => r.op === "resolveReviewerConversationInput"));
	await page.evaluate(() => { window.requestKind = "approval"; window.withholdApprovals = true; window.burstEvents(); });
	await page.getByText(/doesn’t offer verified reviewer responses/).waitFor();
	assert.equal(await button("Deny").count(), 0);
	await page.evaluate(() => { window.withholdApprovals = false; window.burstEvents(); });
	await button("Deny").click();
	await page.getByRole("dialog").getByRole("button", { name: "Deny", exact: true }).click();
	await page.waitForFunction(() => window.reviewRequests.some(r => r.op === "resolveReviewerConversationApproval"));
	await button("Queue message").waitFor();
	await button("More").click();
	await button("Interrupt response").click();
	await button("Interrupt").click();
	await button("Send message").waitFor();
	await button("More").click();
	assert.equal(await button(/rename|permissions|policy|resume|steer/i).count(), 0);
	await button(/Model & effort/).click();
	await page.getByRole("combobox", { name: "Model", exact: true }).selectOption("atlas");
	await button("Apply").click();
	await page.waitForFunction(() => window.reviewRequests.some(r => r.op === "setReviewerConversationSettings"));
	const writes = await operations();
	assert.deepEqual(writes.map(r => r.op), ["sendReviewerConversationMessage", "resolveReviewerConversationInput",
		"resolveReviewerConversationApproval", "interruptReviewerConversationTurn", "setReviewerConversationSettings"]);
	assert.ok(writes.every(r => r.args.reviewId === "panel-b" && !r.args.sessionId && !r.args.body?.approvalMode));
	for (const { args } of [writes[0], writes[3], writes[4]]) {
		assert.equal(args.expectedRunId, "report");
		assert.equal(args.expectedConversationId, "conversation-panel-b");
		assert.equal(args.expectedActiveBranchId, "panel:root");
	}
	assert.equal(writes[3].args.expectedTurnId, "check");
	assert.equal(writes[3].args.expectedProviderTurnId, "turn");
	assert.equal(writes[0].args.text, "Can you verify the limit?");
	assert.deepEqual(writes[1].args.content, { path: "North" });
	assert.deepEqual(writes[1].args.expected, { conversationId: "conversation-panel-b", activityId: "gate", revision: 1 });
	assert.equal(writes[2].args.decisionId, "decline");
	assert.deepEqual(writes[4].args.body, { model: "atlas", reasoningEffort: "high" });
	await editor.fill("Only on Linux");
	await page.evaluate(() => { sessionStorage.offline = "yes"; window.disconnect(); });
	await page.getByText(/Offline/i).first().waitFor();
	await page.getByText(/distance limit for panel-b/).waitFor();
	assert.ok(await button("Send message").isDisabled());
	await page.evaluate(() => { delete sessionStorage.offline; window.replaceHost(); });
	await open();
	await supporting.click();
	await page.getByText("Other paired host").waitFor();
	assert.equal(await page.getByText("Can you verify the limit?", { exact: true }).count(), 0);
	assert.equal(await editor.inputValue(), "");
	assert.deepEqual(await operations(), writes);
}
