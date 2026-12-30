import { dispatchTouch, observeControl } from "./refresh.mjs";
import { reach, settle } from "./screen-space.mjs";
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
			if (sessionStorage.clamped) {
				const updates = JSON.parse(sessionStorage.clamped);
				const entries = args.view === "activity" ? updates : updates.slice(0, 2).map(e =>
					({ ...e, kind: "waiting_input", status: undefined, updated: undefined }));
				const activitySnapshot = "a".repeat(32) + ":" + Math.max(...updates.map(e => e.activityVersion));
				reply({ status: 200, body: { entries, hasMore: false, activitySnapshot } });
				return true;
			}
			if (sessionStorage.merges) {
				const titles = ["Update PR #470 and #471", "Update PR #470 and #471",
					"Check the new bridge and the northern approaches to the creek crossing in PR #472",
					"PR #473 · Check the new bridge and the northern approaches to the creek crossing"];
				const entries = titles.map((title, i) => {
					const number = 470 + i, prUrl = "https://github.com/example/river/pull/" + number;
					const entry = { ...task(lead, "merge", prUrl, title), number, prUrl };
					return args.view === "attention" ? entry : { ...entry, kind: "ci_pending", updated, status: "unread" };
				});
				reply({ status: 200, body: { entries, hasMore: false } });
				return true;
			}
			if (sessionStorage.timeline) {
				const entries = args.view === "attention" ? [] : JSON.parse(sessionStorage.timeline)[args.project];
				reply({ status: 200, body: { entries, hasMore: entries.length === 60 } });
				return true;
			}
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
	}
	await openInbox();
	await needs(6).waitFor();
	await checkScan({ page, button, before, capture }, "inbox");
	if (before) {
		await checkTimelines({ page, button, capture, before });
		return checkReadActions({ page, button, capture, before });
	}
	assert.equal(await page.locator(".inbox-day, .inbox-row time, .inbox-row .unread").count(), 0);
	assert.equal(await page.locator(".inbox-row .consequence").count(), 6);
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
	await button(/^Choose a creek crossing.*Input requested/).click();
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
	await settle();
	await button("More").tap();
	await button("Show list").tap();
	await settle();
	await capture("inbox-selected");
	const selected = page.locator('.inbox-row[aria-pressed="true"]');
	await reach(selected);
	assert.match(await selected.innerText(), /Review tool request/);
	assert.ok(await selected.evaluate(el => {
		const step = el.querySelector(".consequence");
		return step.getBoundingClientRect().top > el.querySelector(".task-status").getBoundingClientRect().top &&
			getComputedStyle(el).backgroundColor !== getComputedStyle(el.nextElementSibling).backgroundColor;
	}));
	await button("More").tap();
	await button("Hide list").tap();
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
	await button(/^Choose a creek crossing.*Input requested/).click();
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
	assert.equal(await stop.evaluate(el => el.matches("button") || !!el.querySelector("button,a,svg:last-child")), false);
	await stop.tap();
	await needs(6).waitFor();
	assert.equal((await calls()).includes("getTaskUsage"), false);
	await capture("inbox-group-stop");

	// A replacement can occupy the very same pixels between down and up.
	await cover();
	const withdrawn = button(/Another request/);
	await withdrawn.focus();
	await observeControl(withdrawn);
	await dispatchTouch(page, async () => {
		await page.evaluate(() => { window.inbox.replacement = false; window.ordered("lab-0"); });
		await withdrawn.waitFor({ state: "detached" });
	});
	await page.getByText(/That destination changed/).waitFor();
	await needs(5).waitFor();
	assert.deepEqual(await page.evaluate(() => window.teamWrites), ["resolveSessionConversationInput"]);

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
	await checkMergeRows({ page, button, capture, back });
	await checkTimelines({ page, button, capture, before });
	await checkReadActions({ page, button, capture, before });
}

// Same ordered feed on the cover and unfolded, including repeated titles,
// timestamps and owners. Switch projects through the actual drawer.
async function checkTimelines({ page, button, before, capture }) {
	const at = (day, hour, minute) => new Date(Date.UTC(2026, 11, day, hour, minute, 19)).toISOString();
	const chatTimes = ["12-30T08:11", "11-28T08:12", "11-28T00:50", "11-27T19:02", "11-26T23:24", "11-26T23:21", "11-26T23:21"];
	const repeated = "can you iterate over the way you can run shell based tasks so I can see how the harness ui renders them";
	const chat = ["Hi", "hi", "hi", "hi", repeated, repeated, "run a short 15 second foreground shell and background shell - i'm testing how it renders in this web"]
		.map((title, i) => {
			const id = "standalone-" + (7 - i);
			const updated = "2026-" + chatTimes[i] + ":19Z";
			return { project: "", ref: id, title, task: id, agent: id, chat: true, created: updated, agentCreated: updated,
				kind: i ? "exited" : "idle", updated, status: i ? "read" : "unread" };
		});
	const rows = [
		["Review found changes for PR #470", "review_changes_requested", 45, 470],
		["fix(android): open title menus on the left (UX 70)", "ci_pending", 45, 470],
		["feat(android): give Markdown room to read (UX 73)", "ci_pending", 45, 471],
		["AO for Android", "idle", 44],
		["feat(android): navigate to outstanding requests from chat (UX 63)", "ci_pending", 43, 469],
		["code-93", "idle", 42], ["code-93", "automation", 42],
		["Android UX 73 · Expand Markdown with one compact file bar and no zoom controls", "idle", 42],
		["code-93", "automation", 42],
		["Android UX 70 · Open every title menu below the left side of its header", "idle", 42],
		["Review complete for PR #469", "review_completed", 42, 469],
		["code-93", "automation", 38],
	];
	const project = Array.from({ length: 60 }, (_, i) => {
		const [title, kind, minute, number] = rows[i] ?? ["Survey note " + i, "active", 37];
		const id = title === "code-93" ? title : "code-" + (300 + i);
		return { ...chat[0], title, project: "lab-0", ref: "notice-" + i, task: id, agent: id, kind, number, updated: at(30, 10, minute) };
	});
	const shared = "Review the trail map and verify the coordinates of every creek crossing ".repeat(3).trim();
	for (const [i, agent] of ["field", "survey"].entries())
		Object.assign(project[12 + i], { title: shared, task: "river-200", agent });
	const device = await page.context().newCDPSession(page);
	const zone = timezoneId => device.send("Emulation.setTimezoneOverride", { timezoneId });
	await zone("UTC");
	await page.clock.setFixedTime(new Date(at(30, 11, 0)));
	await page.evaluate(data => {
		sessionStorage.clear();
		sessionStorage.timeline = JSON.stringify(data);
	}, { "lab-0": project, "": chat });
	await page.reload();
	await button(/^Choose view · Tasks/).waitFor();
	const open = async label => {
		await button("Menu").tap();
		await button(/^Inbox ·/).tap();
		await button(/^Choose view · Needs you/).tap();
		await button(label).tap();
		await settle(page);
	};
	await open("Activity · 60+ unread");
	await checkScan({ page, button, before, capture }, "project-activity");
	await page.setViewportSize({ width: 351, height: 758 });
	await page.evaluate(() => {
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await settle(page);
	if (!before) {
		for (const agent of ["field", "survey"]) {
			const row = button(new RegExp("^" + shared + ".*" + agent));
			assert.ok(await row.locator("strong").evaluate(el => el.clientHeight === 40 && el.scrollHeight > el.clientHeight));
			assert.match(await row.locator("small").innerText(), new RegExp("Working · " + agent));
		}
	}
	await button("Menu").tap();
	await button("General Chat").tap();
	await open("Activity · 1 unread");
	await checkScan({ page, button, before, capture }, "chat-activity");
	if (!before) {
		const days = page.locator(".inbox-day");
		assert.deepEqual(await days.allInnerTexts(), ["Today", "28 Nov", "27 Nov", "26 Nov"]);
		const events = page.locator(".inbox-row");
		for (let i = 1; i <= 5; i++) assert.match(await events.nth(i).innerText(), new RegExp("standalone-" + (7 - i)));
		assert.equal(await events.locator(".unread").count(), 1);
		assert.equal(await events.locator("svg:last-child").count(), 6);
		await page.evaluate(() => {
			window.aoWindow = { scale: 1, ime: false, hour24: true };
			window.dispatchEvent(new Event("ao-window"));
		});
		await settle(page);
		assert.equal(await events.first().locator("time").innerText(), "08:11");
		await zone("Asia/Tokyo");
		await page.evaluate(() => window.dispatchEvent(new Event("ao-window")));
		await settle(page);
		assert.equal(await events.first().locator("time").innerText(), "17:11");
		assert.deepEqual(await days.allInnerTexts(), ["Today", "28 Nov", "27 Nov"]);
		await page.setViewportSize({ width: 351, height: 758 });
		await settle(page);
		await page.evaluate(() => document.documentElement.dataset.theme = "light");
		await capture("chat-activity-light");
	}
	await zone("");
	await device.detach();
	await page.clock.setSystemTime(new Date());
}


// Reflow the same row instances across the two-line clamp, then use the
// real appearance preference to compare both Inbox modes at both widths.
async function checkMergeRows({ page, button, capture, back }) {
	await page.evaluate(() => { sessionStorage.clear(); sessionStorage.merges = "1"; });
	await page.reload();
	await button(/^Choose view · Tasks/).waitFor();
	await button("Menu").tap();
	await button(/^Inbox · 4 open/).tap();
	const heights = {};
	const rows = page.locator(".inbox-row");
	for (const spacing of ["compact", "normal"]) {
		if (spacing === "normal") {
			await button("Menu").tap();
			await button("Settings").tap();
			await page.getByRole("switch", { name: "Compact spacing" }).tap();
			await back();
		}
		for (const mode of ["Needs you", "Activity"]) {
			await button(/^Choose view/).tap();
			await button(mode === "Activity" ? "Activity · 4 unread" : "Needs you · 4").tap();
			await rows.last().waitFor();
			for (const [width, height] of [[351, 758], [692, 716]]) {
				await page.setViewportSize({ width, height });
				await settle(page);
				const key = mode + "-" + width;
				const metrics = await rows.evaluateAll(nodes => nodes.map(el => {
					const title = el.querySelector("strong");
					return { height: el.getBoundingClientRect().height, clipped: title.scrollHeight > title.clientHeight,
						target: el.querySelector("small").innerText.match(/#\d+/)?.[0] };
				}));
				console.log(spacing, key, metrics[0].height, metrics.map(row => row.target));
				await capture("inbox-pr-" + spacing + "-" + key);
				assert.ok(metrics.every(row => row.height >= 48));
				assert.equal(metrics[2].clipped, width === 351);
				assert.equal(metrics[3].clipped, width === 351);
				assert.deepEqual(metrics.map(row => row.target), ["#470", "#471", width === 351 ? "#472" : undefined, undefined]);
				if (spacing === "compact") heights[key] = metrics[0].height;
				else assert.ok(metrics[0].height > heights[key]);
			}
		}
	}
}

async function checkReadActions({ page, button, capture, before }) {
	const repeated = "Verify the saved reviewer settings for Android work item approval when the selected project has two reviewers using different models for ";
	const updates = [
		[repeated + "planning", "review_completed"], [repeated + "implementation", "review_completed"],
		["Preserve the selected project", "ci_passing"], ["Reopen a completed task", "idle"],
		["Compare saved versions", "automation"], ["Keep search in the title menu", "pr_merged"],
		["Add reviewer access", "exited"], ["Preview large files", "ci_failing"],
		["Switch to the active conversation", "active"], ["Inspect run progress", "review_completed"],
		["Expand the image preview", "ci_passing"],
	].map(([title, kind], i) => {
		const id = "code-" + (314 + i);
		const at = new Date(Date.UTC(2026, 11, 30, 7, 47 - Math.max(0, i - 1))).toISOString();
		return { project: "lab-0", task: id, created: at, agent: id, agentCreated: at, kind, title, ref: String(i),
			status: "unread", updated: at, activityVersion: i + 1 };
	});
	await page.clock.setFixedTime(new Date("2026-12-30T08:00:00Z"));
	await page.evaluate(updates => {
		sessionStorage.clear();
		sessionStorage.clamped = JSON.stringify(updates);
	}, updates);
	await page.reload();
	await button(/^Choose view · Tasks/).waitFor();
	await button("Menu").tap();
	await button(/^Inbox · 2 open/).tap();
	const rows = page.locator(".inbox-row");
	const dots = button(/^Mark as read ·/);
	const all = button("Mark all as read");
	const views = button(/^Choose view/);
	const sizes = [[351, 758], [692, 716]];
	async function compare(state) {
		for (const [width, height] of sizes) {
			for (const [theme, scale] of [["dark", 1], ["light", 1], ["dark", 1.5]]) {
				await page.setViewportSize({ width, height });
				await page.evaluate(({ theme, scale }) => {
					window.aoWindow = { scale, ime: false };
					window.dispatchEvent(new Event("ao-window"));
					document.documentElement.dataset.theme = theme;
				}, { theme, scale });
				await settle(page);
				await capture([before ? "before" : "after", state, width, theme, scale].join("-"));
				if (before) continue;
				const metrics = await rows.evaluateAll(rows => rows.map(row => {
					const title = row.querySelector("strong");
					const meta = row.querySelector("small").cloneNode(true);
					meta.querySelector(".row-id")?.remove();
					return { clipped: title.scrollHeight > title.clientHeight + 1, meta: meta.textContent,
						fits: row.clientWidth >= row.scrollWidth && row.offsetHeight >= 48 };
				}));
				assert.ok(metrics.every(row => row.fits));
				// Both endings wrap as whole words. A narrower system font
				// can expose "planning" in the unfolded request column.
				const ambiguous = metrics[0].clipped && metrics[1].clipped;
				for (let i = 0; i < 2; i++) {
					if (scale > 1 || state !== "needs" || width === 351)
						assert.equal(metrics[i].clipped, scale === 1);
					assert.equal(metrics[i].meta.includes(updates[i].task), ambiguous);
				}
				for (const row of metrics.slice(2)) assert.doesNotMatch(row.meta, /code-/);
				if (state !== "needs" && state !== "all") {
					await reach(all, dots.first());
					assert.ok(await dots.evaluateAll(nodes => nodes.every(el => el.offsetWidth === 48 && el.offsetHeight >= 48 &&
						el.previousElementSibling.matches("button") && el.previousElementSibling.offsetHeight >= 48)));
				} else assert.equal(await all.count(), 0);
			}
		}
		await page.setViewportSize({ width: 351, height: 758 });
		await page.evaluate(() => {
			document.documentElement.dataset.theme = "dark";
			window.aoWindow = { scale: 1, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		await settle(page);
	}
	await compare("needs");
	await views.tap();
	await button("Activity · 11 unread").tap();
	await compare("initial");
	if (!before) {
		// Refresh between pointer down and Chromium's synthesized click. A
		// revised notice can keep both the original DOM button and timestamp.
		assert.equal(await dots.count(), 11);
		const original = updates[2];
		const replace = async entry => {
			updates[2] = entry;
			await page.evaluate(updates => {
				sessionStorage.clamped = JSON.stringify(updates);
				window.ordered("lab-0");
			}, updates);
			await rows.nth(2).getByText(entry.title, { exact: true }).waitFor();
			await settle(page);
		};
		const changedTap = async (selector, entry) => {
			await observeControl(rows.nth(2).locator(selector));
			await dispatchTouch(page, () => replace(entry));
			assert.ok(await page.getByRole("region", { name: "Activity" }).isVisible());
			assert.equal(await dots.count(), entry.status === "read" ? 10 : 11);
			assert.equal(await rows.nth(2).locator(".inbox-mark").count(), entry.status === "read" ? 0 : 1);
		};
		await changedTap(".inbox-mark", { ...original, activityVersion: 12, title: "Revised check" });
		// The original dot still exists one row down. Don't forward the click.
		const revised = updates[2];
		const fourth = updates[3];
		updates[3] = revised;
		await changedTap(".inbox-mark", fourth);
		updates[3] = fourth;
		await changedTap(".inbox-mark", { ...revised, status: "read", title: "Already read" });
		await replace({ ...revised, task: undefined, agent: undefined, title: "Deleted task" });
		await changedTap(".inbox-open", { ...original, activityVersion: 13 });
		await dots.first().tap();
		await button(/^Choose view · Activity · 10 unread/).waitFor();
		assert.equal(await dots.count(), 10);
		assert.equal(await rows.first().locator("button > svg:last-child").count(), 1);
	}
	await compare("one");
	if (!before) {
		const pane = page.getByRole("region", { name: "Activity" });
		await page.setViewportSize({ width: 351, height: 410 });
		await pane.evaluate(el => el.scrollTop = 116);
		await settle(page);
		await all.press("Enter");
		await button(/^Choose view · Activity · 0 unread/).waitFor();
		await settle(page);
		assert.equal(await pane.evaluate(el => el.scrollTop), 116);
		assert.equal(await rows.count(), 11);
		assert.equal(await dots.count(), 0);
		await pane.evaluate(el => el.scrollTop = 0);
		await settle(page);
	}
	await compare("all");
	await views.tap();
	await button("Needs you · 2").tap();
	assert.equal(await rows.count(), 2);
	await page.evaluate(() => sessionStorage.clear());
	await page.clock.setSystemTime(new Date());
}
