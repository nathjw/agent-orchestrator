import { chart } from "./image-detail.mjs";
// The same journey runs in Chromium and the instrumentation APK's offline WebView.
// No native bindings, network, accounts, or test hooks in the shipped entry.
import { readFile, writeFile, mkdir, cp } from "node:fs/promises";
import { join } from "node:path";
import { chromium } from "playwright";
import { launchHost } from "./new-task.mjs";
import { teamHost } from "./team.mjs";
import { runHost } from "./run.mjs";
import { changesHost } from "./changes.mjs";
import { queueHost } from "./queue.mjs";

function install(run) {
	const hosts = ["Linux", "Lab"].map((label, i) => ({
		label, handle: String(i).repeat(36), address: "https://lab" + i + ".invalid", status: "ONLINE",
	}));
	let active = hosts[0].handle;
	const workspaces = new Map();
	const drafts = new Map();
	window.aoDrafts = { postMessage(raw) {
		const { id, handle, changes } = JSON.parse(raw);
		if (!changes && window.unreadable && handle === hosts[1].handle) {
			return queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, error: "STORAGE" }) }));
		}
		const entries = drafts.get(handle) ?? {};
		drafts.set(handle, entries);
		for (const [key, value] of Object.entries(changes ?? {})) {
			if (value) entries[key] = value;
			else delete entries[key];
		}
		const data = JSON.stringify({ v: 1, id, handle, session: handle, ...(!changes && { entries, workspace: workspaces.get(handle) ?? "" }) });
		queueMicrotask(() => this.onmessage({ data }));
	} };
	const writes = window.writes = [];
	window.aoBootstrap = { postMessage(raw) {
		const { id, op, handle, workspace } = JSON.parse(raw);
		if (op === "select") active = handle;
		if (workspace) workspaces.set(handle, workspace);
		if (["checkpoint", "remember", "editor"].includes(op)) return;
		const result = op === "bootstrap" ? "started" : op === "ready" ? "ready" :
			{ hosts, active, error: "", workspace: workspaces.get(active) ?? "" };
		queueMicrotask(() => this.onmessage({ data: JSON.stringify({ v: 1, id, result, generation: "b".repeat(36) }) }));
	} };
	const file = { id: "one", name: "Survey.md", bytes: 12, mimeType: "text/markdown" };
	window.aoDocuments = { postMessage(raw) {
		const request = JSON.parse(raw);
		if (request.op === "remove") return;
		const result = request.op === "pick" ? [file] : file;
		queueMicrotask(() => this.onmessage({ data: JSON.stringify({ ...request, result }) }));
	} };
	const tasks = [{ id: "river-200", projectId: "lab-0", kind: "worker", mode: "chat", taskType: "implementation",
		displayName: "Trail search filters", taskLifecycle: "open", interactionState: "available", statusReadiness: "ready",
		harness: "codex", status: "idle", prs: [], createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-01T08:00:00Z" }];
	window.launchLab.design.ref = run.workflowRef;
	window.launchLab.autoReview = false;
	const sent = [];
	const general = new Map();
	window.aoData = { postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		if (op === "cancel") return;
		const reply = payload => queueMicrotask(() => this.onmessage?.({ data: JSON.stringify({ ...request, ...payload }) }));
		const ok = body => reply({ status: 200, body });
		if (op === "events") return reply({ event: { type: "cursor", seq: "0" } });
		if (!/^(list|get|preview|ensure)/.test(op)) writes.push(op);
		if (op === "listProjects") return ok({ projects: [{ id: "lab-1", name: "Hills" }, { id: "lab-0", name: "River Atlas" }] });
		if (op === "listTaskGroups") return ok({ groups: [] });
		const chat = general.get(request.handle);
		if (op === "listSessions" && args.project === "") return ok({ sessions: chat ? [chat.session] : [] });
		if (op === "getStandaloneReceipt") return ok({ ...args, projectId: "",
			sessionId: chat?.id === args.clientRequestId ? chat.session.id : "" });
		if (op === "spawnStandalone") {
			if (chat || request.handle !== hosts[0].handle || args.body.prompt !== "Linux idea" || args.scope.project ||
				!args.body.useMemories || args.body.expectedMemoryKey !== window.launchLab.memories.key) throw new Error("Wrong chat");
			general.set(request.handle, { id: args.body.clientRequestId, session: { id: "general-1", kind: "worker", mode: "chat",
				harness: args.body.harness, displayName: args.body.prompt, createdAt: "2026-11-01T08:00:00Z",
				updatedAt: "2026-11-01T08:00:00Z", prs: [], status: "idle", statusReadiness: "ready" } });
			return reply({ status: 504, body: {} });
		}
		if (chat && args.sessionId === chat.session.id) {
			if (op === "getSession") return ok({ session: chat.session });
			if (op === "listTaskAgents") return ok({ agents: [] });
			if (op === "getSessionConversation") return ok({ sessionId: chat.session.id, conversationId: "general", controller: "ready",
				mode: "chat", messages: [{ id: "idea", kind: "message", role: "user", text: "Linux idea", sequence: 1 }],
				turns: [], activities: [], latestSequence: 1 });
		}
		if (op === "listSessions") return ok({ sessions: args.project === "lab-0" && args.kind === "worker" ? tasks : [] });
		if (window.queueReply(op, args, reply)) return;
		if (window.launchReply(op, args, tasks, reply)) return;
		const lead = tasks[0];
		if (op === "stageSessionAttachments") return ok({ sessionId: lead.id, paths: [".ao/attachments/attachment-one.md"] });
		if (op === "sendSessionConversationMessage") {
			if (args.sessionId !== lead.id || !args.text.includes("attachment-one.md") || !args.clientMessageId)
				throw new Error("Wrong chat delivery");
			sent.push({ ...args, id: "accepted", sequence: 3, kind: "message", role: "user", origin: "human" });
			// Host committed the message, but the phone never received its acknowledgement.
			return reply({ status: 504, body: {} });
		}
		if (op === "getSessionConversation") {
			if (active === hosts[1].handle) return ok({ sessionId: lead.id, mode: "chat", controller: "ready",
				conversationId: lead.id + "-chat", messages: [], activities: [], turns: [] });
			const chat = window.teamReply(op, args, lead);
			chat.messages.push(...sent);
			chat.latestSequence += sent.length;
			if (!sent.length) { chat.turns = []; chat.controller = "ready"; chat.activities = []; }
			return ok(chat);
		}
		if (op === "resolveSessionConversationInput") return ok(window.teamReply(op, args, lead));
		if (op === "getSession") return ok({ session: lead });
		if (op === "getInbox" && active === hosts[1].handle) return ok({ entries: [
			{ project: "lab-0", kind: "queue", title: "Lab only", ref: "queue" },
		], hasMore: false });
		if (op === "getInbox" && !window.teamWrites.length) return ok({ entries: [], hasMore: false });
		if (window.runReply(op, args, tasks, reply)) return;
		if (window.changesReply(op, args, tasks, reply)) return;
		throw new Error("Unexpected operation " + op);
	} };
}

async function journey(ref) {
	const frame = () => new Promise(done => requestAnimationFrame(done));
	async function wait(step, predicate) {
		window.phase = step;
		for (;;) {
			await frame();
			const result = predicate();
			if (result) return result;
		}
	}
	const visible = selector => [...document.querySelectorAll(selector)].filter(e => e.getClientRects().length);
	async function click(name, selector = "button") {
		const el = await wait(name, () => visible(selector).find(e => !e.disabled &&
			[e.innerText.trim().replace(/\s+/g, " "), e.getAttribute("aria-label")].some(s => s === name || s?.startsWith(name + " ") || s?.endsWith(" · " + name))));
		el.scrollIntoView({ block: "center" });
		el.focus();
		el.click();
	}
	async function fill(selector, text) {
		const el = await wait(selector, () => visible(selector).find(e => !e.disabled));
		el.focus();
		Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value").set.call(el, text);
		el.dispatchEvent(new Event(el.tagName === "SELECT" ? "change" : "input", { bubbles: true }));
		await frame();
		return el;
	}
	const content = text => wait(text, () => document.body.innerText.includes(text));
	const editor = ".reply textarea";
	const expanded = innerWidth >= 660;
	await click("Hills", ".projects button");
	await click("Menu");
	await click("Switch project or host");
	await click("River Atlas", ".projects button");
	await click("Menu");
	await click("Published workflows");
	await click("Use " + ref);
	await fill(".draft textarea", "Review the route filter");
	await click("Settings");
	await click("Codex", ".brief-settings .setting-summary");
	await click("Approval policy", ".setting-fields button");
	await click("Ask for approval", ".policy-options label");
	await click("Review", ".brief-settings .setting-summary");
	await click("Auto Review", '[role="switch"][aria-checked="false"]');
	await click("Auto Merge PRs", '[role="switch"][aria-checked="false"]');
	await click("Close Settings");
	await click("Review & start");
	const consent = await wait("consent", () => document.querySelector("dialog input[type=checkbox]"));
	consent.click();
	await click("Start task");
	await fill(editor, "Use the survey");
	await click("Attach files");
	await content("Survey.md");
	const launch = window.launchLab.writes[0].body;
	if (launch.approvalMode !== "accept-edits" || launch.expectedApprovalMode !== launch.approvalMode) throw new Error("Wrong lead policy");
	if (launch.workflowRef !== ref) throw new Error("Wrong version");
	if (!launch.autoReview || !launch.autoMerge || !launch.workflowPublisher) throw new Error("Wrong PR settings");
	if (!launch.useMemories || launch.expectedMemoryKey !== window.launchLab.memories.key) throw new Error("Wrong lead memory choice");
	await click("Send message");
	await wait("receipt", () => visible(editor).some(e => !e.value) && document.querySelector('[data-anchor="accepted"]'));
	await click("Choose answer");
	await click("Footbridge", "label");
	await click("Review answer");
	await click("Send answer");
	await content("Question · Resolved");
	if (expanded) await click("Overview", ".task-rail button");
	else {
		await click("Choose view");
		await click("Overview");
	}
	await wait("one gate", () => document.querySelector('header button[aria-description^="Inbox · 1 open"]'));
	if (!expanded) await click("Draft 1 → 2");
	await fill('[aria-label="Compare pinned drafts"]', "Previous");
	await content("first version");
	await fill('[aria-label="Compare pinned drafts"]', "Changes");
	await content("Previous decision · revise");
	if (!expanded) await click("Close Pinned evidence");
	await click("approve", ".run-choices button");
	await click("Review decision");
	await content("Passes this file to the lead for implementation.");
	await click("Confirm decision");
	await wait("resolved", () => document.querySelector('header button[aria-description^="Inbox · 0 open"]'));
	await content("Decision recorded");
	if (!document.querySelector(".task-rail")) await click("Choose view");
	await click("Changes", '.task-rail button, [aria-label="Task view"] button');
	if (!expanded) await click("filter.ts", ".changed-row");
	await content("maxDistance");
	if (expanded) {
		await click("More");
		await click("Beside chat");
	}
	await click("Quote diff in Chat");
	await wait("quoted revision", () => visible(editor).some(e => e.value.includes("4a7cd623") && e.value.includes("maxDistance")));
	await click("Menu");
	await click("Queue", "nav button");
	await click("Improve contour contrast", '[data-anchor="contrast"] strong');
	await click("More");
	await click("Move to lane or position");
	await fill("dialog select", "lane-1");
	await click("Move item");
	await content("Item moved");
	await click("More");
	await click("Review");
	await click("Mark pending");
	await content("Pending item saved");
	await click("Back to lanes");
	await click("More");
	await click("Add lane");
	await fill("dialog input", "Field");
	await click("Create lane");
	await click("Field lane options");
	await click("Edit lane");
	await click("Pause lane");
	await content("Lane paused");
	await click("More");
	await click("Stop queue");
	await click("Stop queue", "dialog button");
	await content("Stopping");
	async function idea() {
		await click("Menu");
		await click("General Chat");
		await click("New chat", "header button");
		return wait("first message", () => visible(".new-chat textarea")[0]);
	}
	await idea();
	await fill(editor, "Linux idea");
	await click("Back");
	window.aoBack();
	await click("Menu");
	await click("Switch project or host");
	await click("Manage hosts");
	await click("Lab", ".host");
	await click("River Atlas", ".projects button");
	await click("Trail search filters", '.task-row[data-anchor*="lab-task"]');
	await wait("Lab Inbox", () => document.querySelector('header button[aria-description^="Inbox · 1 open"]'));
	await wait("isolated draft", () => visible(editor).some(e => !e.value));
	if ((await idea()).value) throw new Error("Wrong host draft");
	await fill(editor, "Lab idea");
	await click("Back");
	window.aoBack();
	await click("Menu");
	await click("Switch project or host");
	await click("Manage hosts");
	await click("Linux", ".host");
	await click("Menu");
	await click("Tasks", "nav button");
	await click("Trail search filters", '.task-row[data-anchor*="lab-task"]');
	await wait("reopened conversation", () => visible('[aria-label="Conversation"] [data-anchor="accepted"]').length === 1);
	await wait("Linux Inbox", () => document.querySelector('header button[aria-description^="Inbox · 0 open"]'));
	await wait("original draft", () => visible(editor).some(e => e.value.includes("4a7cd623")));
	// A failed open on Lab must not lock the user out of Linux.
	window.unreadable = true;
	await click("Menu");
	await click("Switch project or host");
	await click("Manage hosts");
	await click("Lab", ".host");
	await content("Couldn’t open phone drafts for Lab");
	await click("Linux", ".host");
	await wait("intact draft after failed switch", () => visible(editor).some(e => e.value.includes("4a7cd623")));
	if ((await idea()).value !== "Linux idea") throw new Error("Missing first message");
	await click("Send message");
	await wait("standalone receipt", () => visible('[data-anchor="idea"]').length === 1);
	await click("Back");
	await wait("updated list", () => visible('.task-row[data-anchor*="general-1"]').length === 1);
	window.aoBack();
	await wait("restore original", () => visible(editor).some(e => e.value.includes("4a7cd623")));
	const expected = ["spawnSession", "stageSessionAttachments", "sendSessionConversationMessage",
		"resolveSessionConversationInput", "decideWorkflowGate", "moveWorkQueueItem", "editWorkQueueItem",
		"createWorkQueueLane", "updateWorkQueueLane", "setProjectWorkQueueRunning", "spawnStandalone"];
	if (String(window.writes) !== String(expected)) throw new Error("Unexpected commands");
	window.phase = "passed";
}

const out = new URL("./.cache/workday/", import.meta.url);
const run = JSON.parse(await readFile(join(process.env.AO_WORKFLOW_TEST_INSPECTIONS, "draft-two.json")));
await mkdir(out, { recursive: true });
await cp(new URL("./dist/", import.meta.url), out, { recursive: true });
const index = new URL("index.html", out);
await writeFile(index, (await readFile(index, "utf8")).replace("<head>", '<head><script src="/workday.js"></script>'));
await writeFile(new URL("workday.js", out), `
window.addEventListener("error", () => window.failed = true);
const run = ${JSON.stringify(run)};
(${launchHost})();
(${teamHost})();
(${runHost})({"draft-two":run},"lab-task");
(${changesHost})("lab-task");
(${queueHost})({editor:true,management:true});
(${install})(run);
window.addEventListener("load", () => (${journey})(run.workflowRef).catch(() => window.failed = true));`);

const browser = await chromium.launch();
try {
	const targets = await browser.newPage();
	for (const size of [[2248, 2480], [3600, 2400]]) {
		await targets.evaluate(chart, size);
		const png = await targets.evaluate(() => window.chart.toDataURL().split(",")[1]);
		await writeFile(new URL("../chart-" + size[0] + ".png", out), Buffer.from(png, "base64"));
	}
	await targets.close();
	for (const width of [390, 920]) {
		const page = await browser.newPage({ viewport: { width, height: 800 }, hasTouch: true, reducedMotion: "reduce" });
		const origin = "https://appassets.androidplatform.net";
		await page.route("**/*", route => {
			const url = new URL(route.request().url());
			return url.origin === origin ? route.fulfill({ path: new URL("." + url.pathname, out).pathname,
				headers: { "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'" } }) : route.abort();
		});
		try {
			await page.goto(origin + "/index.html");
			await page.waitForFunction(() => window.failed || window.phase === "passed", null, { timeout: 35000 });
			if (await page.evaluate(() => window.failed)) throw new Error("Script failure");
			console.log("Workday passed at", width);
		} catch (error) {
			console.log(await page.evaluate(() => [window.phase, window.writes]));
			if (process.env.AO_CAPTURE) await page.screenshot({ path: join(process.env.AO_CAPTURE, "workday-" + width + ".png") });
			throw error;
		}
		await page.close();
	}
} finally { await browser.close(); }
