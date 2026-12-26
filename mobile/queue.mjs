import assert from "node:assert/strict";

// Isolated data port for the production bundle. No credentials or daemon.
export function queueHost({ editor, management }) {
	const projectId = "lab-0";
	const lanes = ["Build", "Research", "Design"].map((name, position) => ({
		id: "lane-" + position, name, projectId, position, paused: position === 1, maxConcurrency: position ? 2 : 1,
	}));
	const queue = { projectId, running: true, revision: 1 };
	const make = (id, title, extra = {}) => ({
		id, title, projectId, revision: 3, laneId: "lane-0", position: 1, createdAt: "2026-01-01T00:00:00Z",
		taskType: "implementation", category: "feature", state: "pending", phase: "pending", promptPreview: title, ...extra,
	});
	const active = make("crossings", "Survey creek crossings", { leadSessionId: "river-200", category: "chore",
		parallelisable: true, state: "in_progress", phase: "running", taskType: "planning" });
	const waiting = make("licences", "Verify trail permissions", { laneId: "lane-1", dependencies: [active] });
	const cancelled = make("export", "Publish route files", { state: "completed", phase: "completed", outcome: "cancelled", laneId: "archive" });
	const items = [active, make("tiles", "Cache offline map tiles"), waiting, make("contrast", "Improve contour contrast", { draft: true }),
		make("labels", "Localise map labels", { laneId: "lane-1", dependencies: [cancelled] }), cancelled,
		...Array.from({ length: management ? 0 : 960 }, (_, i) => make("old-" + i, "Review survey " + i, {
			state: "completed", phase: "completed", outcome: "completed", laneId: "archive", promptPreview: "Trail notes ".repeat(32),
			...(i === 959 ? { autoMerge: true, canCancelFollowup: true, leadSessionId: "river-199" } : {}),
		}))];
	window.fillHistory = () => {
		queue.error = "Queue needs attention";
		queue.revision++;
		items.splice(6, 0, ...Array.from({ length: 35 }, (_, i) => ({
			...items[6], id: "recent-" + i, title: "New survey " + i,
		})));
	};
	const defaults = { taskType: "implementation", autoReview: true, mode: "chat", taskAgents: [], reviewer: { harness: "codex" },
		lead: { agent: "codex", agentConfig: { model: "atlas", effort: "high", permissions: "auto" } }, maxCostUsd: 25 };
	const drafts = new Map();
	const proposal = items.find(r => r.id === "contrast");
	proposal.raisedByAgent = { name: "Project orchestrator", sessionId: "lab-1" };
	proposal.dependencies = [cancelled];
	if (editor) waiting.dependencies.push(proposal);
	const lab = window.editorLab = { defaults, proposal, items, writes: [], drafts, actions: [] };
	const link = ({ id, title, state, laneId, draft, outcome }) => ({ id, title, state, laneId, draft, outcome });
	function relations(row) {
		const dependencies = row.dependencyIds?.map(id => link(items.find(i => i.id === id))) ?? row.dependencies?.map(link);
		const dependents = items.filter(i => i.dependencyIds?.includes(row.id) || !i.dependencyIds && i.dependencies?.some(d => d.id === row.id)).map(link);
		return { ...row, dependencies, dependents };
	}
	window.queueReply = (op, args, reply) => {
		let body = { ok: true };
		const lane = lanes.find(l => l.id === args.laneId);
		if (op === "getProjectWorkQueue" && lab.delayMove && lab.actions.some(a => a.op === "moveWorkQueueItem")) {
			lab.release = () => {
				lab.delayMove = false;
				window.queueReply(op, args, reply);
			};
			return true;
		}
		if (op === "getProjectWorkQueue") body = { defaults, queue, items: items.slice(0, 1000).map(relations), lanes, hasMore: items.length > 1000 };
		else if (op === "getWorkQueueItem") {
			const row = items.find(i => i.id === args.itemId);
			if (!row) { reply({ status: 404, body: { code: "WORK_ITEM_NOT_FOUND" } }); return true; }
			body = { item: drafts.has(row.id) ? relations(row) : { ...relations(row), settings: { ...defaults, taskType: row.taskType,
				workflowRef: row === active ? "field.research@2" : row.id === "tiles" ? "field.design@2" : undefined },
				prompt: "Check each crossing against the field notes. Flag seasonal closures and return a short report with the safest route.",
				attachments: [{ name: "Crossings.csv", bytes: 4532, mimeType: "text/csv", path: "crossings" }],
				...(row.prompt && { prompt: row.prompt }) } };
		} else if (op === "createFileDraft" || op === "createPendingItem" || op === "editWorkQueueItem") {
			lab.writes.push(args);
			const b = args.body, id = b.clientRequestId ? "wq-" + b.clientRequestId : args.scope.owner;
			if (lab.fail === "oldHost") { reply({ status: 400, body: { code: "INVALID_JSON" } }); return true; }
			if (lab.fail === "readers") {
				window.launchLab.readerKey = "c".repeat(64);
				reply({ status: 409, body: { code: "WORKFLOW_READERS_CHANGED" } });
				return true;
			}
			if (lab.retired === id) { reply({ status: 409, body: { code: "WORK_QUEUE_ITEM_RETIRED" } }); return true; }
			const source = items.find(r => r.id === id);
			if (source && b.revision !== source.revision) { reply({ status: 409, body: {} }); return true; }
			const attachments = [...args.retained.map(ref => source?.attachments?.find(f => f.path === ref.path) ??
				{ ...ref, name: "Crossings.csv", mimeType: "text/csv" }),
				...args.ids.map(path => ({ name: path === "one" ? "Field report.md" : "Crossings.csv", path, bytes: 42, mimeType: "text/plain" }))];
			const item = make(id, b.title, { ...source, ...b, attachments, revision: (b.revision ?? 0) + 1,
				position: source?.position ?? items.length + 1 });
			if (lab.fail !== "upload") {
				drafts.set(id, item);
				const old = items.find(r => r.id === id);
				if (old) Object.assign(old, item);
				else items.unshift(item);
			}
			if (lab.fail === "delete") {
				lab.retired = id;
				drafts.delete(id);
				items.splice(items.findIndex(i => i.id === id), 1);
			}
			if (lab.fail) { reply({ status: 504, body: {} }); return true; }
			body = { item };
		} else if (["returnWorkQueueDraft", "moveWorkQueueItem", "cancelWorkQueueItem", "deleteWorkQueueItem"].includes(op)) {
			const item = items.find(i => i.id === args.itemId);
			const b = args.body ?? args;
			lab.actions.push({ op, ...args });
			const reject = () => { reply({ status: 409, body: {} }); return true; };
			if (!item || item.revision !== b.revision) return reject();
			if (op === "cancelWorkQueueItem") {
				if (item.state !== "in_progress") return reject();
				Object.assign(item, { cancelRequested: true, phase: "stopping", revision: item.revision + 1 });
			} else if (item.state !== "pending") return reject();
			else if (op === "deleteWorkQueueItem") {
				if (relations(item).dependents.length) return reject();
				items.splice(items.indexOf(item), 1);
			} else if (op === "returnWorkQueueDraft") {
				Object.assign(item, { draft: true, revision: item.revision + 1 });
			} else {
				const rows = items.filter(i => i.laneId === b.laneId && i.state === "pending" && i !== item)
					.sort((a, b) => a.position - b.position || a.id.localeCompare(b.id));
				const index = b.beforeId ? rows.findIndex(i => i.id === b.beforeId) : rows.length;
				if (index < 0 || b.afterId && rows[index - 1]?.id !== b.afterId) return reject();
				rows.splice(index, 0, item);
				rows.forEach((i, position) => Object.assign(i, { position, revision: i.revision + 1, laneId: b.laneId }));
			}
			if (op === "returnWorkQueueDraft") body = { item };
			if (lab.fail === "action") { reply({ status: 504, body: {} }); return true; }
		} else if (op === "createWorkQueueLane") {
			const created = { id: "added", position: 4, paused: false, projectId, ...args.body };
			lanes.push(created);
			body = { lane: created };
		} else if (["renameWorkQueueLane", "setWorkQueueLaneConcurrency", "setWorkQueueLanePaused"].includes(op)) {
			Object.assign(lane, args.body);
		} else if (op === "deleteWorkQueueLane") lanes.splice(lanes.indexOf(lane), 1);
		else if (op === "setProjectWorkQueueRunning") {
			queue.revision++;
			queue.running = args.body.running;
			active.phase = queue.running ? "running" : "stopping";
			body = { queue };
		} else return false;
		window.finishStop = () => { active.phase = "paused"; };
		reply({ status: 200, body });
		return true;
	};
}

export async function checkQueue({ page, button, before, back, capture, cover, unfold }) {
	await button(/River Atlas/).click();
	await button("Queue").click();
	const row = page.locator('[data-anchor="crossings"]');
	await row.waitFor();
	if (before) {
		await capture("before-queue-cover");
		await row.click();
		await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
		await unfold();
		await capture("before-queue-expanded");
		return;
	}
	await capture("queue-cover");
	await row.focus();
	await page.keyboard.press("Enter");
	await button(/Open lead task/).waitFor();
	await capture("queue-detail");
	await unfold();
	await capture("queue-expanded");
	await button(/Open lead task/).click();
	await page.getByLabel("Message", { exact: true }).waitFor();
	await button("Results").click();
	await button(/View queue item/).click();
	await button(/Open lead task/).waitFor();
	await back();
	await button(/View queue item/).waitFor();
	await back();
	await button(/Open lead task/).waitFor();
	await button(/Verify trail permissions/).last().click();
	await page.getByText("Prerequisites", { exact: true }).waitFor();
	await back();
	await button(/Open lead task/).waitFor();
	await back();
	await page.getByRole("heading", { name: "Lane overview" }).waitFor();
	await capture("queue-overview");
	await cover();
	await button("Manage lanes").click();
	await page.getByRole("dialog").getByRole("button", { name: "New lane" }).click();
	const label = page.getByLabel("Lane name", { exact: true });
	await label.fill("Checks");
	await label.press("Home");
	await label.press("ArrowRight");
	for (let i = 0; i < 3; i++) await label.press("Shift+ArrowRight");
	await page.waitForFunction(() => sessionStorage.view?.includes("[1,4]"));
	await unfold();
	await page.reload();
	await label.waitFor();
	assert.equal(await label.inputValue(), "Checks");
	assert.deepEqual(await label.evaluate(el => [document.activeElement === el, el.selectionStart, el.selectionEnd]), [true, 1, 4]);
	const limit = page.getByLabel("Max concurrency", { exact: true });
	await limit.fill("101");
	assert(await button("Create lane").isDisabled());
	await limit.fill("3");
	await button("Create lane").click();
	await page.getByRole("dialog").getByText("Checks", { exact: true }).click();
	await label.fill("Verification");
	await limit.fill("4");
	await button("Save changes").click();
	await page.getByRole("dialog").getByText("Verification", { exact: true }).waitFor();
	await back();
	await cover();
	const options = button("Verification lane options");
	await options.click();
	await button("Pause lane").click();
	await options.click();
	await button("Resume lane").click();
	await options.click();
	await button("Delete lane").click();
	await back();
	await button("Delete lane").click();
	await page.getByRole("dialog", { name: "Delete Verification?" }).getByRole("button", { name: "Delete lane" }).click();
	await options.waitFor({ state: "detached" });
	await button("Build lane options").click();
	assert(await button("Delete lane").isDisabled());
	await capture("queue-lane");
	await page.keyboard.press("Escape");
	await button("History").click();
	await button(/Publish route files/).waitFor();
	await capture("queue-history");
	const anchor = page.locator('[data-anchor="old-14"]');
	await anchor.evaluate(el => el.scrollIntoView({ block: "center" }));
	await page.waitForFunction(() => sessionStorage.view?.includes("old-"));
	const top = (await anchor.boundingBox()).y;
	await button("Refresh queue").click();
	await unfold();
	await cover();
	await page.waitForFunction(y => Math.abs(document.querySelector('[data-anchor="old-14"]').getBoundingClientRect().y - y) < 3, top);
	await page.getByLabel("Search history").scrollIntoViewIfNeeded();
	assert(await page.locator(".queue-row").count() <= 30);
	await page.getByLabel("Search history").fill("959");
	await button(/Review survey 959/).click();
	await page.getByText("Completed · Revision 3").waitFor();
	assert.equal(await button("Save draft").count(), 0);
	await back();
	await button("Lanes").click();
	await button(/Needs you/).click();
	await button(/Prerequisite cancelled/).click();
	await page.getByText("Prerequisites", { exact: true }).waitFor();
	await back();
	await button("Lanes").click();
	await button("Stop queue").click();
	await page.getByRole("dialog").getByText(/Review survey 959 · river-199/).waitFor();
	await capture("queue-stop");
	await page.getByRole("dialog").getByRole("button", { name: "Stop queue" }).click();
	await page.getByText("Stopping", { exact: true }).first().waitFor();
	assert(await button("Start queue").isDisabled());
	await page.evaluate(() => window.finishStop());
	await button("Refresh queue").click();
	await page.getByText("Stop unconfirmed", { exact: true }).waitFor();
	await button("Start queue").click();
	await page.getByRole("dialog").getByRole("button", { name: "Start queue" }).click();
	await button("Stop queue").waitFor();
	await page.evaluate(() => window.fillHistory());
	await button("Refresh queue").click();
	await button("Retry queue").click();
	const retry = page.getByRole("dialog");
	await retry.getByText(/Unlisted follow-up teams may be affected/).waitFor();
	assert.match(await retry.innerText(), /can start eligible work/);
	await capture("queue-retry");
	await back();
	await page.evaluate(() => { window.aoWindow = { scale: 1.5, ime: false }; window.dispatchEvent(new Event("ao-window")); });
	await page.waitForFunction(() => document.documentElement.style.fontSize === "150%");
	assert.equal(await page.locator(".master").evaluate(el => el.scrollWidth > el.clientWidth), false);
	assert(await button("Research lane options").evaluate(el => el.offsetHeight >= 48));
	console.log("Queue navigation, history, CRUD, draft recreation, keyboard, Back and shutdown passed");
}
