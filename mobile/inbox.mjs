import { reach } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import { checkScan } from "./scan.mjs";
import assert from "node:assert/strict";

// Compose the real inspection fixtures with the existing Chat and Team ports.
// Suspended changes deliberately never enter the event stream.
export function inboxHost() {
	const updated = new Date(Date.now() + 10000).toISOString();
	const state = window.inbox = { calls: [], failed: false, accepted: false };
	window.inboxReply = (op, args, tasks, reply) => {
		state.calls.push(op);
		window.grow = () => {
			while (tasks.length < 10000) tasks.push({ ...tasks[0], id: "extra-" + tasks.length });
			return tasks.length;
		};
		const lead = tasks.find(t => t.id === "river-200");
		const question = tasks.find(t => t.id === "river-199");
		const project = lead.projectId;
		const task = (row, kind, ref, title) => ({ task: row.id, created: row.createdAt, agent: row.id, agentCreated: row.createdAt,
			chat: true, title, project, kind, ref });
		const gate = window.runLab.run.steps.find(s => s.control);
		const input = task(question, "user_input", "input", "Choose a creek crossing");
		const item = { id: "maps", title: "Retry interrupted downloads", projectId: project, laneId: "survey", state: "pending",
			phase: "pending", revision: 3, createdAt: lead.createdAt, error: "Launch failed", prompt: "Check downloads.", settings: {} };
		if (op === "getInbox") {
			if (state.failed && args.view === "attention") return reply({ status: 503, body: {} }), true;
			const activity = [
				{ ...task(question, "ci_passing", "checks", "Add elevation profiles"), prUrl: "https://github.com/example/river/pull/34", number: 34 },
				{ ...task(lead, "review_completed", "review", "Automatic review complete"), status: "unread" },
				{ ...task(question, "active", "fix", "Fix route export on older phones") },
				{ ...input, kind: "needs_input", ref: "resolved-notice", status: "unread" },
			].map(e => ({ ...e, updated }));
			const entries = [
				gate && { ...task(lead, "gate", gate.key, "Review offline storage limits"), evidence: gate.evidence,
					run: window.runLab.run.run, revision: gate.revision },
				!window.teamWrites.length && input, !window.teamWrites.length && input,
				state.replacement && task(question, "approval", "new-approval", "Another request"),
				{ ...task(question, "approval", "permit", "Verify trail markers"), agent: "field" },
				!state.accepted && { ...task(tasks[4], "planning", "result", "Compare tile providers"), revision: 8 },
				{ project, title: item.title, created: item.createdAt, kind: "item", ref: item.id, item: item.id, revision: 3 },
				task(tasks[6], "cost", tasks[6].id, "Photo storage audit"),
				state.held && { project, kind: "group_cost", group: "field", ref: "field", title: "Survey team", revision: 4 },
				{ ...task(lead, "cost", "cost", "API budget"), project: "lab-1" },
				state.multiple && { ...task(lead, "cost", "cost", "Survey budget"), project: "lab-2" },
			].filter(Boolean);
			reply({ status: 200, body: { entries: args.view === "attention" ? entries : [...activity, activity[0]], hasMore: false } });
			return true;
		}
		if (op === "getWorkQueueItem") {
			if (args.itemId !== item.id) throw new Error("Wrong queue item");
			reply({ status: 200, body: { item } });
			return true;
		}
		if (args.sessionId === question.id || args.sessionId === "field" || op === "listTaskGroupCosts") {
			const body = window.teamReply(op, args, question);
			if (op === "getSessionConversation" && args.sessionId === question.id && sessionStorage.resolvedQuestion) {
				const first = body.activities[0];
				Object.assign(first, { status: "resolved", revision: 2, detail: { action: "cancel" } });
				for (let i = 0; i < 25; i++) body.activities.push({
					kind: "activity", activityKind: "command", id: "later-" + i, sequence: ++body.latestSequence,
					turnId: first.turnId, revision: 1, status: "completed", summary: "Inspect track " + i,
					detail: { command: "cat track-" + i + ".txt" },
				});
			}
			if (body) return reply({ status: 200, body }), true;
		}
		if (op === "listSessions") {
			reply({ status: 200, body: { sessions: tasks.slice(0, 40) } });
			return true;
		}
		return false;
	};
}

export async function checkInbox({ page, button, before, capture, back, cover, unfold }) {
	const needs = n => page.locator("header").getByText("Needs you · " + n, { exact: true });
	const calls = () => page.evaluate(() => window.inbox.calls);
	const openInbox = async () => {
		await button(/^Choose view · Tasks/).waitFor();
		await button("Menu").tap();
		await button(/^Inbox · 6 open/).tap();
	};
	if (!before) {
		await page.locator('header [aria-description^="Inbox · 6 open"]').waitFor();
		await page.locator(".master .task-row").first().waitFor();
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await page.setViewportSize({ width, height });
			await capture("launch-requests-" + width);
		}
		await cover();
		await openInbox();
	}
	await needs(6).waitFor();
	await checkScan({ page, button, before, capture }, "inbox");
	if (before) return;
	await button(/^Choose view/).click();
	await button("Activity · 4 unread").waitFor();
	await back();
	const startup = await calls();
	assert.deepEqual(startup.sort(), ["getInbox", "getInbox", "listProjects", "listSessions", "listTaskGroups"]);
	await capture("inbox-cover");
	const channel = page.locator(".inbox-announce");
	assert.equal(await channel.getAttribute("aria-live"), "polite");
	await channel.evaluate(el => {
		window.speech = [];
		new MutationObserver(() => window.speech.push(el.textContent)).observe(el, { childList: true, characterData: true, subtree: true });
	});
	assert.equal(await page.evaluate(() => window.grow()), 10000);
	await page.evaluate(() => { window.duplicate(); window.duplicate(); });
	await page.waitForFunction(() => window.inbox.calls.filter(op => op === "getInbox").length === 4);
	assert.deepEqual((await calls()).slice(startup.length).sort(), ["getInbox", "getInbox", "listProjects"]);
	assert.deepEqual(await page.evaluate(() => window.speech), []);
	await button(/^Choose view/).click();
	await button("Activity · 4 unread").press("Enter");
	await capture("inbox-activity");
	await button(/Input requested/).click();
	await page.getByText("Which crossing should I mark?").waitFor();
	await back();
	await button(/^Choose view/).click();
	await button("Activity · 3 unread").waitFor();
	await button("Needs you · 6").click();
	const tool = button(/Review tool request/);
	await page.setViewportSize({ width: 351, height: 360 });
	const requests = page.getByRole("region", { name: "Needs you" });
	// Let the viewport resize and the scroll event reach the anchor store
	// before opening the detail, which hides the list.
	const settle = () => page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	await settle();
	await requests.evaluate(el => el.scrollTop = 114);
	await settle();
	assert.equal(await requests.evaluate(el => el.scrollTop), 114);
	await tool.press("Enter");
	await page.getByText("node verify.mjs markers.json").waitFor();
	assert.match(await button(/^Choose view/).getAttribute("aria-label"), /Chat · Child · field/);
	await unfold();
	await page.setViewportSize({ width: 351, height: 360 });
	await back();
	await page.waitForFunction(() => document.querySelector('.master .reading').scrollTop === 114);
	assert.ok(await tool.evaluate(el => el === document.activeElement));
	await cover();
	await button(/Queue blocked/).click();
	await page.getByText("Launch failed", { exact: true }).waitFor();
	await back();
	await button(/Workflow decision/).press("Enter");
	await unfold();
	const notes = page.getByLabel(/Decision notes/);
	await notes.waitFor();
	await capture("inbox-expanded");
	await notes.fill("Keep this note");
	await notes.evaluate(el => el.setSelectionRange(2, 6));
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.3, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	assert.deepEqual(await notes.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 2, 6]);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
	await page.evaluate(() => {
		window.inbox.accepted = true;
		window.runLab.run = window.runLab.inspections["draft-three"];
		window.dispatchEvent(new Event("ao-network"));
	});
	await page.locator('header [aria-description^="Inbox · 5 open"]').waitFor();
	await page.getByText(/decision is no longer available/).waitFor();
	const gate = await page.evaluate(() => window.runLab.inspections["draft-two"].steps.find(s => s.control));
	assert.ok((await page.getByLabel(/Reference · select/).inputValue()).includes(gate.evidence));
	assert.equal(await page.getByLabel("Phone notes · select to copy").inputValue(), "Keep this note");
	assert.equal(await page.evaluate(() => window.speech.filter(text => text.startsWith("5 open")).length), 1);
	await back();
	await cover();
	await page.evaluate(() => {
		window.inbox.failed = true;
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await pull(page, "Inbox");
	await page.getByText(/Couldn’t load human requests/).waitFor();
	await needs("5?").waitFor();
	assert.equal(await page.getByText("All caught up").count(), 0);
	await page.evaluate(() => window.inbox.failed = false);
	await pull(page, "Inbox");
	await needs(5).waitFor();
	await button(/Answer question/).click();
	await button("Choose answer").click();
	await page.getByRole("radio", { name: "Footbridge" }).check();
	await button("Review answer").click();
	await button("Send answer").dblclick();
	await button("Question · Resolved").waitFor();
	await back();
	await needs(4).waitFor();
	assert.deepEqual(await page.evaluate(() => [window.teamWrites, window.runLab.writes]), [["resolveSessionConversationInput"], []]);
	await button("Project 1 · 1 open").click();
	await needs(1).waitFor();
	await button(/API budget/).waitFor();
	await back();
	await needs(4).waitFor();
	assert.ok(await button("Project 1 · 1 open").evaluate(el => el === document.activeElement));
	// Reopen the old notice after answering. The newer approval is unrelated
	// and outside this transcript page. It must not become the message target.
	await page.evaluate(() => window.inbox.replacement = true);
	await pull(page, "Inbox");
	await button(/Another request/).tap();
	// The status describes the missing link. Only the recovery reference
	// identifies the exact approval, including after returning from Chat.
	const missing = page.getByRole("status").filter({ hasText: "The linked message isn’t in this page." });
	async function checkMissingApproval() {
		await missing.waitFor();
		assert.doesNotMatch(await missing.innerText(), /new-approval/);
		assert.match(await page.getByLabel(/Reference · select/).inputValue(), /new-approval/);
	}
	await checkMissingApproval();
	assert.equal(await page.getByRole("textbox", { name: /^Message / }).count(), 0);
	const thread = page.getByRole("region", { name: "Conversation" });
	for (const view of ["Team", "Chat"]) {
		assert.equal(await thread.count(), 0);
		await button(/^Choose view/).tap();
		await button(view).tap();
		if (view === "Team") await button(/^Lead .*Open conversation/).tap();
		await thread.getByText("Both routes are mapped.").waitFor();
		await back();
		await checkMissingApproval();
	}
	assert.equal(await thread.count(), 0);
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput"]);
	await back();
	await button(/^Choose view/).click();
	await button("Activity · 3 unread").click();
	await button(/Input requested/).click();
	await button("Question · Resolved").waitFor();
	assert.equal(await missing.count(), 0);
	assert.equal(await page.getByLabel(/Reference · select/).count(), 0);
	await back();
	// The same project is reachable from Views and from a group below the fold.
	await page.evaluate(() => window.inbox.multiple = true);
	await page.setViewportSize({ width: 351, height: 360 });
	await pull(page, "Inbox");
	await button(/^Choose view/).click();
	await button("Needs you · 5").click();
	const group = requests.locator(".other-projects");
	await group.waitFor();
	await requests.evaluate(el => el.scrollTop = 0);
	await settle();
	assert.ok(await requests.evaluate(el => el.scrollHeight > el.clientHeight));
	const project = button("Project 1 · 1 open");
	await button(/^Choose view/).click();
	await project.click();
	await needs(1).waitFor();
	await back();
	await needs(5).waitFor();
	assert.equal(await group.evaluate(el => el.open), false);
	assert.equal(await requests.evaluate(el => el.scrollTop), 0);
	assert.ok(await page.evaluate(() => document.activeElement.matches("header .context, .master, .master .reading")));
	await group.locator("summary").click();
	await project.scrollIntoViewIfNeeded();
	await settle();
	await project.click();
	await needs(1).waitFor();
	await back();
	await needs(5).waitFor();
	await settle();
	assert.ok(await group.evaluate(el => el.open));
	assert.ok(await project.evaluate(el => {
		const box = el.getBoundingClientRect();
		return el === document.activeElement && box.top >= 52 && box.bottom <= innerHeight;
	}));
	assert.equal((await calls()).filter(op => op === "listSessions").length, 1);

	await page.evaluate(() => window.inbox.held = true);
	await requests.evaluate(el => el.scrollTop = 0);
	await pull(page, "Inbox");
	await needs(6).waitFor();
	const stop = requests.locator(".inbox-row").filter({ hasText: "Group budget stop" });
	assert.match(await stop.innerText(), /Survey team.*on hold.*Desktop/s);
	assert.equal(await stop.evaluate(el => el.matches("button") || !!el.querySelector("button,a,svg")), false);
	await stop.tap();
	await needs(6).waitFor();
	assert.equal((await calls()).includes("getTaskUsage"), false);
	await capture("inbox-group-stop");

	// The Inbox pin resolves to the first step of a new group while the app is closed.
	await page.evaluate(() => sessionStorage.removeItem("view"));
	await page.setViewportSize({ width: 351, height: 758 });
	await page.reload();
	await openInbox();
	await button(/Answer question/).tap();
	await page.getByText("Which crossing should I mark?").waitFor();
	await page.evaluate(() => sessionStorage.resolvedQuestion = "yes");
	await page.reload();
	const question = button("Question · Resolved");
	await question.waitFor();
	await settle();
	const heading = thread.locator(".step-group > button").first();
	const headerBox = await heading.boundingBox();
	const questionBox = await question.boundingBox();
	assert.ok(await thread.evaluate(el => el.scrollTop > 0 && el.scrollHeight > 2 * el.clientHeight));
	assert.ok(questionBox.y >= headerBox.y + headerBox.height - 1, "Pinned question is below the sticky group heading");
	await reach(question);
}
