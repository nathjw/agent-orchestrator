import { automationHost, checkAutomations } from "./automations.mjs";
import { checkStates } from "./states.mjs";
import { checkRename, renameHost } from "./rename.mjs";
import { updateHost, checkUpdates } from "./daemon-updates.mjs";
import { archiveHost } from "./archive.mjs";
import { checkDetails, detailsHost } from "./details.mjs";
import { agentHost, checkAgents } from "./agents.mjs";
import { activityHost, checkActivity } from "./activity.mjs";
import { commandHost, checkCommands } from "./commands.mjs";
import { reviewerHost, checkReviewers, checkReviewerActions } from "./reviewers.mjs";
import { drawer } from "./screen-space.mjs";
import { checkHtmlRoutes, htmlHost } from "./html-routes.mjs";
import { checkTimes, timeHost } from "./times.mjs";
import { checkReadable } from "./readable-chat.mjs";
import { largeHost, checkLarge } from "./large-chat.mjs";
import { checkSteps, stepHost } from "./steps.mjs";
import { checkGeneral, generalHost } from "./general-chat.mjs";
import { checkProjects } from "./projects.mjs";
import { checkFeedback, feedbackRows, feedbackHost, feedbackBodies } from "./feedback.mjs";
import { checkDetail } from "./image-detail.mjs";
import { checkGestures } from "./gestures.mjs";
import { checkRefresh } from "./refresh.mjs";
import { checkBusy } from "./busy.mjs";
import { checkScreens } from "./screens.mjs";
import { checkScan } from "./scan.mjs";
import { checkMenus } from "./menus.mjs";
import { checkTaskRows, taskRowsHost } from "./task-rows.mjs";
import { checkNavigation } from "./navigation.mjs";
// Production bundle and bridge envelopes. No network, device data or host writes.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { changesHost, checkChanges } from "./changes.mjs";
import { checkImages, imageHost } from "./chat-images.mjs";
import { chatHost, checkChat, checkQueued } from "./chat.mjs";
import { finishHost, checkFinish } from "./finish.mjs";
import { checkSettings, settingsHost } from "./task-settings.mjs";
import { checkTeam, teamHost } from "./team.mjs";
import { launchHost, checkLaunch, checkMemories } from "./new-task.mjs";
import { checkQueueControls } from "./queue-controls.mjs";
import { checkManagement } from "./management.mjs";
import { checkDrafts, installDrafts } from "./drafts.mjs";
import { checkEditor } from "./editor.mjs";
import { checkWorkReview } from "./work-review.mjs";
import { checkEditorControls } from "./editor-controls.mjs";
import { checkQueue, queueHost } from "./queue.mjs";
import { checkAttention } from "./attention.mjs";
import { checkInbox, inboxHost } from "./inbox.mjs";
import { checkRun, runHost, inspections } from "./run.mjs";
import { checkSwitch } from "./switch.mjs";
import { checkResults, resultsHost } from "./results.mjs";
import { checkDownloads, checkFiles, checkHtml } from "./files.mjs";
import { checkSavedFiles, savedHost, savedSpec } from "./saved-files.mjs";
import { checkBudget } from "./performance.mjs";
import { chromium } from "playwright";

const commands = process.argv.includes("--commands");
const times = process.argv.includes("--times");
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 390, height: 810 }, hasTouch: true,
	...((times || commands || process.argv.includes("--activity") || process.argv.includes("--inbox")) && { locale: "en-AU" }),
	...(["--details", "--reviewers", "--feedback", "--large-chat", "--readable"].some(flag => process.argv.includes(flag)) &&
		{ locale: "en-AU", timezoneId: "Australia/Brisbane" }) });
try {
	page.setDefaultTimeout(4500);
	const errors = [];
	page.on("pageerror", () => errors.push("Script error"));
	page.on("console", event => { if (event.type() === "error") errors.push("Console error"); });
	const origin = "https://appassets.androidplatform.net";
	const inbox = process.argv.includes("--inbox");
	if (inbox) await page.addInitScript(inboxHost);
	const mode = process.argv[2];
	const automations = mode === "--automations";
	if (automations) {
		await page.clock.setFixedTime(new Date("2026-12-16T22:29:00Z"));
		await page.addInitScript(automationHost);
	}
	const updates = mode === "--updates";
	if (updates) await page.addInitScript(updateHost);
	const details = mode === "--details";
	if (details) await page.addInitScript(detailsHost);
	const states = mode === "--states";
	const agents = states || mode === "--agents";
	if (agents) await page.addInitScript(agentHost);
	const reviewers = mode === "--reviewers";
	if (reviewers) await page.addInitScript(reviewerHost);
	const changes = reviewers || process.argv.includes("--changes");
	if (changes) await page.addInitScript(changesHost);
	const busy = process.argv.includes("--busy");
	const refresh = busy || process.argv.includes("--refresh");
	const screens = refresh || process.argv.includes("--screens");
	const menus = process.argv.includes("--menus");
	const navigation = process.argv.includes("--navigation");
	const budget = process.argv.includes("--budget");
	const queued = process.argv.includes("--queued");
	const feedback = process.argv.includes("--feedback");
	if (feedback) await page.addInitScript(feedbackHost, { rows: feedbackRows, bodies: feedbackBodies });
	const steps = process.argv.includes("--steps");
	if (steps) await page.addInitScript(stepHost);
	const device = times && await page.context().newCDPSession(page);
	if (device) {
		await device.send("Emulation.setTimezoneOverride", { timezoneId: "Australia/Brisbane" });
		await page.addInitScript(timeHost);
	}
	if (commands) await page.addInitScript(commandHost);
	const readable = mode === "--readable";
	const large = process.argv.includes("--large-chat");
	if (large) await page.addInitScript(largeHost);
	const activity = mode === "--activity";
	if (activity) await page.addInitScript(activityHost);
	const images = mode === "--chat-images";
	const rename = mode === "--rename";
	if (rename) await page.addInitScript(renameHost);
	const chat = rename || images || readable || activity || large || commands || times || steps || feedback || queued || screens || menus || navigation || budget || process.argv.includes("--chat");
	const settings = process.argv.includes("--task-settings");
	const team = settings || process.argv.includes("--team");
	if (team || inbox) await page.addInitScript(teamHost);
	if (settings) { await page.addInitScript(settingsHost); await page.addInitScript(finishHost); }
	const memories = process.argv.includes("--memories");
	const general = process.argv.includes("--general");
	if (general) await page.addInitScript(generalHost);
	const launch = general || memories || process.argv.includes("--launch");
	const run = process.argv.includes("--run");
	if (run || inbox) await page.addInitScript(runHost, await inspections());
	const switching = process.argv.includes("--switch");
	const results = switching || process.argv.includes("--results");
	if (results) await page.addInitScript(resultsHost, switching);
	const controls = mode === "--queue-controls";
	const management = mode === "--work-review" || controls || refresh || process.argv.includes("--management");
	const drafts = process.argv.includes("--drafts");
	const saved = process.argv.includes("--saved");
	if (saved) await page.addInitScript(savedHost, savedSpec);
	const editor = states || mode === "--editor-controls" || screens || menus || saved || drafts || management || process.argv.includes("--editor");
	const taskRows = mode === "--task-rows";
	if (taskRows) await page.addInitScript(taskRowsHost);
	const queue = taskRows || navigation || budget || editor || process.argv.includes("--queue");
	if (queue) await page.addInitScript(queueHost, { editor, management });
	const html = process.argv.includes("--html");
	const routes = process.argv.includes("--html-routes");
	if (routes) {
		await page.addInitScript(queueHost, { management: true });
		await page.addInitScript(htmlHost);
	}
	const gestures = process.argv.includes("--gestures");
	if (mode === "--files" || saved) await page.addInitScript(archiveHost);
	const downloads = mode === "--downloads";
	const files = automations || updates || downloads || details || agents || gestures || routes || html || inbox || changes || run || results || queue || team || chat || launch || process.argv.includes("--files");
	if (navigation || run || launch || editor || process.argv.includes("--files")) await page.addInitScript(launchHost);
	if (chat) await page.addInitScript(chatHost, screens);
	const before = process.argv.includes("--baseline");
	if (images) await page.addInitScript(imageHost, before);
	if (budget) await page.emulateMedia({ reducedMotion: "reduce" });
	const capture = async name => {
		if (process.env.AO_CAPTURE) await page.screenshot({ path: process.env.AO_CAPTURE + "/" + name + ".png" });
	};
	await page.route("**/*", async route => {
		const url = new URL(route.request().url());
		if (url.origin !== origin || !/^\/(index\.html|assets\/[\w.-]+)$/.test(url.pathname)) return route.abort();
		const file = new URL((before || process.argv.includes("--originals-base") ? "./.cache/base" : "./dist") + url.pathname, import.meta.url);
		await route.fulfill({
			body: await readFile(file),
			contentType: { html: "text/html", js: "text/javascript", css: "text/css", svg: "image/svg+xml" }[url.pathname.split(".").at(-1)],
			headers: { "Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'; form-action 'none'" },
		});
	});
	await page.addInitScript(({ files, gestures, map, screens, menus, html, busy, downloads, originals }) => {
		let handle = "a".repeat(36);
		const host = { handle, label: "Linux lab", status: sessionStorage.offline ? "OFFLINE" : "ONLINE", address: "https://lab.invalid" };
		window.replaceHost = () => {
			handle = host.handle = "c".repeat(36);
			host.label = "Replacement";
			window.savedGeneration = "d".repeat(36);
			sessionStorage.removeItem("view");
			window.dispatchEvent(new Event("ao-network"));
		};
		window.aoBootstrap = { postMessage(raw) {
			const { id, op, workspace } = JSON.parse(raw);
			if (op === "checkpoint") { sessionStorage.setItem("view", workspace); return; }
			if (op === "commitCheckpoint") {
				sessionStorage.setItem("view", workspace);
				const data = JSON.stringify({ v: 1, id, result: { error: "" } });
				return deliver(op, () => this.onmessage?.({ data }));
			}
			if (op === "remember") return;
			if (op === "reconnect") host.status = sessionStorage.offline || window.runLab?.offline ? "OFFLINE" : "ONLINE";
			if (window.updateLab?.host) Object.assign(host, window.updateLab.host);
			const result = op === "bootstrap" ? "started" : op === "ready" ? "ready" :
				{ hosts: window.updateLab ? [host, window.updateLab.other] : [host], active: handle, error: "", workspace: sessionStorage.getItem("view") ?? "" };
			const data = JSON.stringify({ v: 1, id, result, coldLaunch: (!!window.inbox || screens) && !sessionStorage.getItem("view"), generation: window.savedGeneration ?? "b".repeat(36) });
			queueMicrotask(() => this.onmessage({ data }));
		} };
		const projects = Array.from({ length: 60 }, (_, i) => ({ id: "lab-" + i, name: i === 0 ? "River Atlas" : "Project " + i }));
		if (sessionStorage.longProject) projects[0].name = "River Atlas · Winter access survey";
		if (sessionStorage.projects) projects[1].name = projects[2].name = "Trailhead";
		const titles = ["Survey creek crossings", "Add elevation profiles", "Review offline storage limits",
			"Fix route export on older phones", "Check trail access rules", "Improve contour labels"];
		const tasks = Array.from({ length: 163 }, (_, i) => ({
			id: "river-" + (200 - i), projectId: "lab-0", kind: "worker", mode: "chat", taskGroupId: i % 2 ? "map" : "park",
			taskType: i % 2 ? "implementation" : "planning", harness: i % 3 ? "claude-code" : "codex",
			interactionState: "available", statusReadiness: "ready", status: i === 0 ? "needs_input" : i % 3 === 1 ? "working" : "idle",
			activity: { state: i % 3 === 1 ? "active" : "idle" },
			createdAt: "2026-11-01T08:00:00Z", updatedAt: "2026-11-02T10:30:00Z",
			displayName: titles[i] ?? "Survey route " + i, prs: i === 1 ? [{ number: 34, state: "open", review: "none", ci: "passing" }] : [],
			workflowRef: i === 0 ? "Field research v2" : undefined,
		}));
		if (!files) {
			const offline = "Review offline storage limits for the northern walking tracks";
			["Survey creek crossings and flag missing footbridges after rain",
				"Add elevation profiles to the printable route summary",
				offline, "Fix route export on older phones with a slow connection",
				"Check trail access rules near the eastern park boundary",
				"Improve contour labels on high contrast walking maps",
				"Restore the selected campsite after switching map layers", offline]
				.forEach((name, i) => tasks[i].displayName = name);
			tasks[3].taskLifecycle = tasks[5].taskLifecycle = "completed";
			tasks[3].prs = [{ number: 38, state: "merged", review: "approved" }];
			tasks[6].taskLifecycle = "on_hold";
		}
		window.prepareTaskRows?.(tasks);
		if (menus) tasks[0].displayName = "Survey creek crossings and check the northern footbridge after heavy rain";
		if (window.feedbackRows) {
			tasks[3].taskLifecycle = "completed";
			Object.assign(tasks[0], { displayName: "Route export", status: "idle" });
		}
		if (screens) {
			tasks[0].status = "working";
			tasks[1].displayName = "Add elevation profiles to the printable route summary";
			tasks[2].displayName = "Review offline storage limits for the northern walking tracks";
			Object.assign(tasks[3], { taskLifecycle: "completed", status: "idle" });
		}
		const artifactSize = path => path === "comparisons.zip" ? 8912896 : 1842;
		const taskFile = (path, id) => ({ path, id, registered: true, size: artifactSize(path), sha256: "3".repeat(64) });
		if (files) tasks[0].artifactFiles = [{ path: "Field report.md", size: 1842, sha256: "3".repeat(64) }];
		if (window.automationReply) {
			tasks[0].taskType = "implementation";
			tasks[0].artifactFiles = [taskFile("Field report.md", "output")];
			tasks.push({ ...tasks[0], id: "digest-session", projectId: "", displayName: "Daily report",
				taskType: "planning", status: "idle", activity: { state: "idle" } });
		}
		if (downloads) {
			tasks[0].artifactFiles = ["Survey.html", "Review.md", "Cover.png", "Checks.pdf", "comparisons.zip", "Notes.txt", "Design.bin"]
				.map((path, i) => taskFile(path, "file-" + i));
		}
		if (downloads || originals || map || window.resultLab || window.savedGeneration || window.teamReply) {
			window.cancelledDownloads = [];
			window.aoDownloads = { postMessage(raw) {
				const { id, handle, op, source } = JSON.parse(raw);
				window.downloadSource = source;
				if (op === "cancel") return window.cancelledDownloads.push(handle);
				window.downloadReply = (status, name) => this.onmessage?.({ data: JSON.stringify({ v: 1, id, handle, status, name, progress: 42 }) });
			} };
		}
		if (html) tasks[0].artifactFiles.push({ path: "reports/Crossings.HTM", size: 1842,
			registered: true, id: "crossings", sha256: "3".repeat(64), kind: "file" },
			{ path: "Draft.html", size: 1842, id: "draft", sha256: "3".repeat(64), kind: "html" });
		if (gestures) {
			tasks.splice(11);
			for (const [index, task] of tasks.entries()) {
				task.status = index < 3 ? "working" : "idle";
				task.taskLifecycle = index < 3 ? "open" : index < 5 ? "on_hold" : "completed";
				task.prs = index < 5 ? [] : [{ number: 44 - index, state: "merged", review: "approved" }];
				if (index % 4 === 1) task.updatedAt = "2099-01-01T00:00:00Z";
			}
			tasks[0].artifactFiles.push({ path: "survey-inner.png", size: 1842, sha256: "3".repeat(64) });
			tasks[5].displayName = "Improve contour labels on high contrast walking maps";
		}
		if (map) tasks[0].artifactFiles.push(taskFile("comparisons.zip", "zip"),
			{ path: "Map.pdf", size: 1842, sha256: "3".repeat(64) },
			{ path: "reports/northern-footbridge-survey-notes.md", registered: true, id: "notes", size: 1842, sha256: "3".repeat(64) },
			...["Stations.gif", "Readings.ts", "Checks.pdf", "Survey.bin"].map((path, i) =>
				({ path, registered: true, id: "report-" + i, size: 1842, sha256: "3".repeat(64) })),
			{ path: "Uncaptured.bin", id: "pending", size: 64 * 1024 * 1024, registered: true });
		const selection = [
			{ name: "Field report.md", id: "one", mimeType: "text/markdown", bytes: 1842 },
			{ name: "Crossings.csv", id: "two", mimeType: "text/csv", bytes: 4532 },
		];
		window.aoDocuments = { postMessage(raw) {
			const request = JSON.parse(raw);
			if (request.op === "remove") return;
			const files = window.editorLab?.selection ?? selection;
			const result = request.op === "pick" ? files : files.find(f => f.id === request.file);
			deliver(request.op, () => this.onmessage({ data: JSON.stringify({ ...request, result }) }));
		} };
		const requests = tasks.slice(1, 6);
		const past = { ...tasks[0], id: "river-2", displayName: "Retire paper maps", isTerminated: true,
			status: "terminated", prs: [{ number: 7, state: "merged", review: "approved", ci: "passing" }] };
		let stream;
		const holds = new Set();
		window.held = new Map();
		window.holdNext = op => holds.add(op);
		function deliver(op, send) {
			if (!holds.delete(op)) return queueMicrotask(send);
			window.held.set(op, () => { window.held.delete(op); queueMicrotask(send); });
		}
		window.requests = [];
		window.aoData = { postMessage(raw) {
			const request = JSON.parse(raw);
			const { op, args } = request;
			if (op !== "cancel") (window.calls ??= []).push(op);
			window.requests.push({ op, args: busy ? args : undefined, handle: request.handle, generation: request.generation });
			const reply = payload => {
				const data = JSON.stringify({ ...request, ...payload });
				const key = busy && op === "getSessionConversation" && args.beforeSequence ? "history" :
					(busy || window.attentionReply) && op === "getInbox" ? args.view : op;
				deliver(key, () => this.onmessage?.({ data }));
			};
			if (op === "getDaemonUpdate" || op === "requestDaemonUpdate") {
				return reply(window.updateLab?.respond(op, args) ?? { status: 404, body: {} });
			}
			if (op === "openHtmlArtifact") {
				window.report = request;
				window.finishReport = failure => reply(failure === "VERSIONS" ? { status: 200, body: { versions: true } } : failure ? { failure } : { status: 200, body: { closed: true } });
				return;
			}
			if (op === "cancel") {
				if (request.id === window.report?.id) window.cancelledReport = true;
				if (request.id === stream) stream = undefined;
				return;
			}
			if (op === "events") {
				// The client catches synchronous port errors. Let Playwright record
				// the violation even if this connection is subsequently cancelled.
				if (stream) console.error("Duplicate event stream");
				stream = request.id;
				window.disconnect = () => { stream = undefined; reply({ failure: "OFFLINE" }); };
				let sequence = 0;
				window.burstEvents = () => {
					for (let i = 0; i < 100; i++) reply({ event: { type: "session_updated", projectId: "lab-0", seq: String(++sequence) } });
				};
				window.duplicate = () => reply({ event: { type: "session_updated", projectId: "lab-0", seq: "1" } });
				window.ordered = (projectId, sessionId = "", type = "session_updated") =>
					reply({ event: { type, projectId, sessionId, seq: String(++sequence) } });
				window.unrelated = () => window.ordered("lab-1", "other");
				if (busy) window.finishFirst = done => {
					tasks[0].taskLifecycle = done ? "completed" : "open";
					window.ordered("lab-0");
				};
				if (busy) window.removeFirst = () => { tasks.shift(); window.ordered("lab-0"); };
				window.change = () => {
					tasks[0].displayName = "A very long title " + "across many lines ".repeat(15);
					tasks[0].updatedAt = "2099-01-01T00:00:00Z";
					tasks.splice(0, 0, tasks.splice(15, 1)[0]);
					reply({ event: { type: "session_updated", projectId: "lab-0", seq: String(++sequence) } });
				};
				return reply({ event: { type: "cursor", seq: "0" } });
			}
			if (gestures || sessionStorage.projects) {
				if (op === "getInbox") return reply({ status: 200, body: { hasMore: false, entries: [
					{ kind: "queue", project: "lab-0", ref: "queue", title: "Check queue" },
				] } });
			}
			if (screens && op === "getInbox") {
				const row = busy ? requests[args.page - 1] : tasks[1];
				const entry = { task: row.id, agent: row.id, project: row.projectId, created: row.createdAt,
					agentCreated: row.createdAt, title: row.displayName, chat: true };
				const event = args.view === "attention" ? { kind: "approval", ref: "permit" } :
					{ kind: "needs_input", ref: "question", updated: row.updatedAt, status: "unread" };
				const entries = [{ ...entry, ...event }];
				const extra = busy && args.view === "attention" && window.extraRequests >= args.page;
				if (extra) {
					const added = requests[5 - args.page];
					entries.push({ ...entry, ...event, task: added.id, agent: added.id, title: added.displayName });
				}
				return reply({ status: 200, body: { hasMore: busy && args.page < 5 && !(extra && args.page === 2), entries } });
			}
			if (map && sessionStorage.readerText && (op === "listSessionArtifactVersions" || op === "previewVersion")) {
				const text = sessionStorage.readerText;
				const size = text.length;
				return reply({ status: 200, body: op === "previewVersion" ?
					{ kind: "text", text, size, offset: 0, next: size, truncated: false } :
					{ path: args.path, versions: [{ version: Number(sessionStorage.readerPin), size, fileFingerprint: "3".repeat(64) }] } });
			}
			if (map && op === "previewVersion") {
				if (args.path === "Survey.bin") return reply({ status: 0, failure: "PREVIEW_UNAVAILABLE" });
				if (args.path === "Readings.ts") return reply({ status: 200, body: {
					kind: "text", truncated: false, text: "export const readings = [\n" +
						Array.from({ length: 48 }, (_, i) => "  { station: " + i + ", depth: " + (i + 20) + " },").join("\n") + "\n];",
				} });
				if (args.path === "Stations.gif" || args.path === "Checks.pdf") {
					const pdf = args.path === "Checks.pdf";
					return reply({ status: 200, body: { kind: pdf ? "pdf" : "image", pages: pdf ? 2 : 1,
						document: pdf ? window.pdfDocument = crypto.randomUUID() : undefined, frameOnly: !pdf,
						src: "https://appassets.androidplatform.net/preview/" + crypto.randomUUID() } });
				}
			}
			if (window.archiveReply?.(op, args, reply)) return;
			if (window.detailsReply?.(op, args, reply)) return;
			if (window.agentReply?.(request, reply)) return;
			if (window.feedbackReply?.(op, args, reply)) return;
			if (window.largeReply?.(op, args, reply)) return;
			if (window.commandReply?.(op, args, tasks, reply)) return;
			if (window.reviewerReply?.(op, args, tasks, reply, request.handle)) return;
			if (window.finishReply?.(request, tasks, reply)) return;
			if (window.settingsReply?.(request, tasks[0], reply)) return;
			if (window.htmlReply?.(op, args, tasks, reply)) return;
			if (window.renameReply?.(op, args, reply)) return;
			if (window.automationReply?.(op, args, reply)) return;
			if (window.generalReply?.(op, args, reply)) return;
			if ((window.attentionReply ?? window.inboxReply)?.(op, args, tasks, reply)) return;
			if (window.changesReply?.(op, args, tasks, reply)) return;
			if (window.runReply?.(op, args, tasks, reply)) return;
			if (window.resultsReply?.(op, args, tasks, reply)) return;
			if (window.queueReply?.(op, args, reply)) return;
			if (window.launchReply?.(op, args, tasks, reply)) return;
			if (op === "getInbox") return reply({ status: 200, body: { entries: [], hasMore: false } });
			if (window.failReports && op === "listReports") return reply({ status: 503, body: {} });
			let body = window.teamReply?.(op, args, tasks[0]);
			if (body) return reply({ status: 200, body });
			if (op === "listProjects") body = { projects: sessionStorage.noProjects ? [] : projects };
			else if (op === "listTaskGroups") body = { groups: ["park", "map"].map((id, i) =>
				({ id, name: i ? "Maps" : "Parks", revision: 1, projectId: "lab-0" })) };
			else if (op === "listSessions") {
				const start = Number(args.cursor), end = start + (menus ? 3 : args.limit);
				body = args.kind === "orchestrator" ? { sessions: [] } : !args.active ? { sessions: [past] } :
					{ sessions: tasks.slice(start, end), nextCursor: end < tasks.length ? String(end) : "" };
				if (args.active && args.kind !== "orchestrator" && sessionStorage.delayTasks) {
					window.releaseTasks = () => reply({ status: 200, body });
					return;
				}
			} else if (op === "getSession") body = { session: [...tasks, past].find(row => row.id === args.sessionId) };
			else if (op === "listReviews") body = { runs: [], reviews: [], activeReviewers: [] };
			else if (op === "listTaskAgents") body = { agents: [] };
			else if (op === "getTaskWorkflow") body = { task: { taskId: tasks[0].id } };
			else if (op === "getSessionMemoryContext") body = { directory: "/lab/memories", workspacePath: "/lab" };
			else if (window.imageReply && ["getSessionConversation", "downloadConversationImage"].includes(op)) body = window.imageReply(op, args);
			else if (window.chatReply && (op.includes("Conversation") || op.endsWith("ProjectPermissions") || op === "stageSessionAttachments")) body = window.chatReply(op, args);
			else if (op === "listSessionConversationConfigOptions") body = { options: [] };
			else if (op === "getSessionConversation") body = { sessionId: args.sessionId, controller: "ready",
				mode: "chat", conversationId: "one", activities: [], turns: [],
				messages: args.sessionId === past.id ? [{ kind: "message", id: "old", role: "assistant", text: "The archive is complete." }] :
					gestures ? [{ kind: "message", id: "m1", role: "assistant", text:
					"The survey is ready for review.\n\n- The northern footbridge is open.\n- The lower ford was underwater.\n\n**Screenshots**\n\n[Unfolded](ao://sessions/lab-0/river-200/artifacts/survey-inner.png)" }] :
					map ? Array.from({ length: 20 }, (_, i) => ({ kind: "message", id: "note" + i, role: "assistant",
						text: i === 19 ? "[Compare layouts](ao://sessions/lab-0/river-200/artifacts/comparisons.zip)" :
							i === 18 ? "[Read the field report](ao://sessions/lab-0/river-200/artifacts/reports/northern-footbridge-survey-notes.md)" :
							"Survey note " + (i + 1) + " · Check the crossing and record any signs of flooding." })) :
					files ? [{ kind: "message", id: "m1", role: "assistant", text: "I found two crossings to check. Do you have the latest field notes?" }] : [] };
			else if (op === "getProjectWorkQueue") body = { queue: { projectId: "lab-0", running: false, revision: 1 }, defaults: { mode: "chat", autoReview: false, reviewer: { harness: "codex" }, taskAgents: [],
				lead: { agent: "codex", agentConfig: { model: "atlas", permissions: "auto" } } }, lanes: [{ id: "survey", projectId: "lab-0", name: "Survey", paused: false, maxConcurrency: 2 }], items: [] };
			else if (op === "listSessionArtifactVersions") body = { path: args.path,
				versions: [3, 2].map(version => ({ version, size: artifactSize(args.path), fileFingerprint: String(version).repeat(64) })) };
			else if (gestures && window.detail && op === "previewVersion") body = {
				kind: "image", pages: 1, src: "https://appassets.androidplatform.net/preview/" + crypto.randomUUID(),
				frameOnly: false, detail: window.detail,
			};
			else if (gestures && op === "imageRegion") {
				const src = "https://appassets.androidplatform.net/preview/" + crypto.randomUUID();
				window.regions.set(src, args);
				body = { src };
			}
			else if (gestures && op === "previewVersion") body = { kind: "image", pages: 1,
				src: "https://appassets.androidplatform.net/preview/" + String(args.version).repeat(36), frameOnly: false };
			else if (op === "previewVersion" && args.path === "Map.pdf") body = { kind: "pdf", pages: 1,
				src: "https://appassets.androidplatform.net/preview/" + "a".repeat(36), frameOnly: false };
			else if (map && op === "previewLocal") body = { kind: "text", truncated: false,
				text: "# Creek crossings\nRevision 3 · Northern track\n\nA `ford` and **bridge**.\n\n" +
				"<script>window.previewScript = true</script>\n\n![Map](https://invalid.example/map) [Go](https://invalid.example)\n\n" +
				"| Crossing | Notes |\n|---|---|\n| Ford | " + "wide".repeat(100) + " |\n\n```\n" + "code".repeat(80) + "\n```" };
			else if (op === "previewVersion" || op === "previewLocal") body = { kind: "text", truncated: false,
				text: "# Creek crossings\nRevision " + (args.version ?? 3) + " · Northern track\n\n" +
				"## Field notes\nThe northern footbridge is open. The lower ford was underwater during the survey.\n\n" +
				"## Suggested route\n- Follow the ridge to the old mill.\n- Cross the footbridge at the marked trail.\n- Rejoin the creek path after 400 m.\n\n" +
				"> Check the lower ford again after the wet season.\n\n" +
				Array.from({ length: 45 }, (_, i) => "## Waypoint " + (i + 1) + "\nDistance from the start · " + (i + 1) * 100 + " m\n").join("\n") };
			else throw new Error("Unexpected operation");
			reply({ status: 200, body });
		} };
	}, { files, gestures, screens, menus, html, busy, downloads, originals: images || saved || queued, map: process.argv.includes("--files") });
	const button = name => page.getByRole("button", { name, exact: typeof name === "string" });
	const metrics = (ime, hinge = null) => page.evaluate(async value => {
		window.aoWindow = value;
		window.dispatchEvent(new Event("ao-window"));
		await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
	}, { scale: 1, ime, hinge });
	const cover = () => page.setViewportSize({ width: 390, height: 810 });
	const unfold = () => page.setViewportSize({ width: 920, height: 780 });
	const back = async () => assert.equal(await page.evaluate(() => window.aoBack()), true);
	if (mode === "--screens") await page.addInitScript(() => {
		if (sessionStorage.view) return;
		addEventListener("DOMContentLoaded", () => {
			window.holdNext("listProjects");
			window.holdNext("getInbox");
			window.launchFrames = [];
			requestAnimationFrame(function sample() {
				if (!window.launchFrames) return;
				window.launchFrames.push([document.querySelector("header")?.innerText ?? "",
					document.activeElement.matches("input,textarea"), !!document.querySelector(".hosts,.catalog,.inbox-row")]);
				requestAnimationFrame(sample);
			});
		});
	});
	await installDrafts(page);
	await page.goto(origin + "/index.html");
	if (!screens && !inbox) await page.getByText("River Atlas", { exact: true }).waitFor();
	if (!files) {
		await page.evaluate(() => sessionStorage.projects = "1");
		await page.reload();
		await checkProjects({ page, button, back, before, capture });
	}
	if (automations) {
		await checkAutomations({ page, button, before, capture, back, unfold, metrics });
		assert.deepEqual(errors, []);
	} else if (updates) {
		await checkUpdates({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (downloads) {
		await checkDownloads({ page, button, before, capture });
		assert.deepEqual(errors, []);
	} else if (images) {
		await checkImages({page,button,back,before,capture});
		assert.deepEqual(errors, []);
	} else if (details) {
		await checkDetails({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (states) {
		await checkStates({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (agents) {
		await checkAgents({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (taskRows) {
		await checkTaskRows({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (gestures) {
		await checkGestures({ page, button, before, capture, back, metrics });
		if (!before) {
			await page.unroute("https://appassets.androidplatform.net/preview/**");
			await page.evaluate(() => sessionStorage.clear());
			await page.reload();
			await checkDetail({ page, button, back, capture });
		}
		assert.deepEqual(errors, []);
	} else if (readable) {
		await checkReadable({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (large) {
		await checkLarge({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (activity) {
		await checkActivity({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (steps || times) {
		await (times ? checkTimes : checkSteps)({ page, button, before, capture, back, device });
		assert.deepEqual(errors, []);
	} else if (feedback) {
		await checkFeedback({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (mode === "--work-review") {
		await checkWorkReview({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (mode === "--editor-controls") {
		await checkEditorControls({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (rename) {
		await checkRename({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (general) {
		await checkGeneral({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (memories) {
		await checkMemories({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (switching) {
		await checkSwitch({ page, button, before, capture, metrics, back });
		assert.deepEqual(errors, []);
	} else if (settings) {
		await checkFinish({ page, button, before, capture, metrics, back });
		await page.evaluate(() => sessionStorage.clear());
		await page.reload();
		await checkSettings({ page, button, before, capture, metrics, back });
		assert.deepEqual(errors, []);
	} else if (controls) {
		await checkQueueControls({ page, button, before, capture, back, metrics });
		assert.deepEqual(errors, []);
	} else if (refresh) {
		await (busy ? checkBusy : checkRefresh)({ page, button, before, capture, metrics, back });
		assert.deepEqual(errors, []);
	} else if (screens) {
		await checkScreens({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (menus) {
		await checkMenus({ page, button, before, capture, back });
		assert.deepEqual(errors, []);
	} else if (navigation || budget) {
		await (navigation ? checkNavigation : checkBudget)({ page, button, before, capture, back, cover, unfold });
		assert.deepEqual(errors, []);
	} else if (files) {
		await (commands ? checkCommands : reviewers ? checkReviewers : routes ? checkHtmlRoutes : html ? checkHtml : inbox ? checkInbox : changes ? checkChanges : run ? checkRun : results ? checkResults : management ? checkManagement : drafts ? checkDrafts : saved ? checkSavedFiles : editor ? checkEditor : queue ? checkQueue : launch ? checkLaunch : team ? checkTeam : queued ? checkQueued : chat ? checkChat : checkFiles)({ page, button, before, capture, back, cover, unfold, metrics });
		if (inbox) await checkAttention({ page, button, before, capture, back });
		if (!before && ["--changes", "--chat", "--team"].includes(mode)) {
			if (!changes) await page.addInitScript(changesHost);
			await page.addInitScript(reviewerHost);
			await page.evaluate(() => sessionStorage.clear());
			await page.reload();
			await checkReviewerActions({ page, button, back, mode });
		}
		assert.deepEqual(errors, []);
	} else if (before) {
		await button(/River Atlas/).click();
		await checkScan({ page, button, before, capture }, "tasks");
	} else {
		const projects = page.getByLabel("Search projects");
		assert.equal(await projects.count(), 0);
		await button("Search").click();
		assert.ok(await projects.evaluate(el => el === document.activeElement));
		await page.setViewportSize({ width: 390, height: 360 });
		await metrics(true);
		await projects.fill("lab-59");
		const catalog = await page.getByRole("region", { name: "Projects" }).boundingBox();
		assert.equal(catalog.y, (await page.locator("header").boundingBox()).height);
		assert.ok(catalog.y >= 48 && catalog.y <= 56);
		assert.equal(catalog.height + catalog.y, 360);
		const result = await button(/Project 59/).boundingBox();
		assert.ok(result.y >= 0 && result.y + result.height <= 360);
		await metrics(false);
		await cover();
		assert.equal(await page.locator(".task-row").count(), 1);
		await projects.fill("river");
		await button(/River Atlas/).press("Enter");
		const first = page.locator(".master").getByRole("button", { name: /Survey creek/ });
		await first.waitFor();
		await checkScan({ page, button, before, capture }, "tasks");
		await capture("tasks-cover");
		await first.tap();
		await page.getByRole("region", { name: "Conversation" }).getByText("No messages yet.", { exact: true }).waitFor();
		assert.equal(await page.getByRole("textbox", { name: /^Message / }).inputValue(), "");
		assert.ok(await button("Send message").isDisabled());
		await button(/^Choose view/).click();
		await button("Details").click();
		await page.getByText("Technical details").click();
		await page.getByText("Interface").waitFor();
		assert.equal(await page.getByLabel(/Reference · select/).count(), 0);
		await button("More").tap();
		await button("Copy task reference").tap();
		assert.match(await page.getByLabel(/Reference · select/).inputValue(), /river-200 \/ Details/);
		await back();
		await capture("summary-cover");
		await unfold();
		assert.equal(await page.locator(".master").isVisible(), false);
		await button("More").click();
		await button("Show list").click();
		await page.locator(".master").getByRole("button", { name: /Survey creek/ }).waitFor();
		await capture("tasks-expanded");
		await back();
		await back();
		assert.ok(await first.evaluate(el => el === document.activeElement));
		await drawer(button);
		await button(/Switch project or host · River Atlas · Linux lab · Verified/).click();
		await page.getByRole("heading", { name: "Projects & hosts" }).waitFor();
		assert.ok(await button(/River Atlas/).evaluate(el => el.getAttribute("aria-pressed") === "true"));
		await back();
		const list = page.getByRole("region", { name: "Task list" });
		const calls = await page.evaluate(() => window.calls.length);
		await list.evaluate(el => {
			const row = el.querySelectorAll("[data-anchor]")[11];
			el.scrollTop += row.getBoundingClientRect().top - el.getBoundingClientRect().top + 13;
		});
		await metrics(false);
		assert.equal(await page.evaluate(() => window.calls.length), calls);
		const position = () => list.evaluate(el => {
			const top = el.getBoundingClientRect().top;
			const first = [...el.querySelectorAll("[data-anchor]")].find(node => node.getBoundingClientRect().bottom > top);
			return [first.dataset.anchor, first.getBoundingClientRect().top - top];
		});
		const anchor = await position();
		const selected = list.getByRole("button", { name: /Survey route 12 / });
		await selected.tap();
		await page.getByRole("region", { name: "Conversation" }).waitFor();
		await back();
		await metrics(false);
		assert.deepEqual(await position(), anchor);
		assert.ok(await selected.evaluate(el => el === document.activeElement));
		// Recreate the WebView and go back before the task list has arrived.
		for (const moveFocus of [false, true]) {
			await selected.tap();
			await page.getByRole("region", { name: "Conversation" }).waitFor();
			await page.evaluate(() => sessionStorage.delayTasks = "1");
			await page.reload();
			await page.getByRole("region", { name: "Conversation" }).waitFor();
			await back();
			await list.waitFor();
			assert.equal(await selected.count(), 0);
			await page.waitForFunction(() => !!window.releaseTasks);
			if (moveFocus) await button("Menu").focus();
			await page.evaluate(() => { sessionStorage.removeItem("delayTasks"); window.releaseTasks(); });
			await selected.waitFor();
			await metrics(false);
			assert.deepEqual(await position(), anchor);
			assert.ok(await (moveFocus ? button("Menu") : selected).evaluate(el => el === document.activeElement));
		}
		await page.evaluate(() => window.change());
		await page.getByLabel("Unread").waitFor();
		const after = await position();
		assert.equal(after[0], anchor[0]);
		assert.ok(Math.abs(after[1] - anchor[1]) < 1); // scrollTop rounds to device pixels.
		await button("Load more").click();
		await button(/Survey route 79/).waitFor();
		await button("Search").click();
		const search = page.getByLabel("Search tasks");
		await search.fill("river-38");
		await button(/Survey route 162/).waitFor();
		await search.press("Home");
		await search.press("ArrowRight");
		await search.press("ArrowRight");
		for (let i = 0; i < 4; i++) await search.press("Shift+ArrowRight");
		await page.waitForFunction(() => sessionStorage.getItem("view")?.includes("[2,6]"));
		await cover();
		await page.reload();
		await button(/Survey route 162/).waitFor();
		assert.deepEqual(await search.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd]), [true, 2, 6]);
		const match = button(/Survey route 162 .*river-38/);
		await match.tap();
		await page.getByRole("region", { name: "Conversation" }).waitFor();
		await unfold();
		await back();
		assert.equal(await search.inputValue(), "river-38");
		assert.ok(await match.evaluate(el => document.activeElement === el));
		await button("Close search").click();
		await button("Clear filters").click();
		await button(/^Choose view/).click();
		await page.getByRole("group", { name: "Task status" }).waitFor();
		await page.getByRole("combobox", { name: "Group" }).selectOption("park");
		await page.getByRole("combobox", { name: "Task type" }).selectOption("planning");
		await button("Show tasks").click();
		await button(/^Choose view/).click();
		await button("Archived").click();
		await button(/Retire paper maps/).tap();
		await page.getByText("The archive is complete.").waitFor();
		assert.equal(await page.getByLabel(/^Message /).count(), 0);
		await button(/^Choose view/).click();
		await button("Changes").click();
		await page.getByText(/PR #7 · merged/).waitFor();
		await cover();
		await page.reload();
		await page.getByText(/PR #7 · merged/).waitFor();
		await back();
		await page.getByText("The archive is complete.").waitFor();
		await back();
		await button(/Retire paper maps/).waitFor();
		assert.ok(await button("Clear filters").evaluate(el => el.textContent.includes("Parks")));
		await page.evaluate(() => {
			window.aoWindow = { scale: 1.6, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		await button("Clear filters").click();
		await page.evaluate(() => window.change());
		await button(/A very long title/).click();
		await button(/^Choose view/).click();
		await button("Details").click();
		assert.equal(await button("Technical details").getAttribute("aria-expanded"), "true");
		await page.getByText("Interface").waitFor();
		assert.equal(await page.evaluate(() => document.body.scrollWidth <= innerWidth), true);
		await back();
		await drawer(button);
		await button("Settings").click();
		await page.getByRole("switch", { name: "Compact spacing" }).click();
		await back();
		assert.equal(await page.locator("html").getAttribute("data-density"), "normal");
		await drawer(button);
		await button("Tasks").click();
		await unfold();
		await metrics(false, { vertical: false, start: 370, end: 410 });
		await button(/A very long title/).click();
		await button(/^Choose view/).click();
		await button("Details").click();
		assert.equal(await button("Technical details").getAttribute("aria-expanded"), "true");
		await page.getByText("Interface").waitFor();
		await page.evaluate(() => window.disconnect());
		await page.getByText("Offline · Drafts only", { exact: true }).waitFor();
		const detail = await page.getByRole("region", { name: "Detail", exact: true }).boundingBox();
		const master = await page.getByRole("region", { name: "Tasks", exact: true }).boundingBox();
		assert.ok(detail.y + detail.height <= 370);
		assert.ok(master.y >= 410);
		assert.deepEqual(errors, []);
		console.log("Production discovery, paging, live anchors and fold recovery passed");
	}
} catch (error) {
	if (process.env.AO_CAPTURE) {
		const phase = process.argv.slice(2).find(arg => /^--[a-z]+$/.test(arg)) ?? "--discovery";
		await page.screenshot({ path: process.env.AO_CAPTURE + "/failure" + phase + ".png", timeout: 3000 }).catch(() => {});
	}
	throw error;
} finally {
	await browser.close();
}
