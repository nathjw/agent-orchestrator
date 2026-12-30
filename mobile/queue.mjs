import { pull } from "./pull.mjs";
import assert from "node:assert/strict";
import { checkDialogAncestors, checkTextFit, settle } from "./screen-space.mjs";

// Isolated data port for the production bundle. No credentials or daemon.
export function queueHost({ editor, management }) {
	const projectId = "lab-0";
	const lanes = ["Build", "Research", "Design"].map((name, position) => ({
		id: "lane-" + position, name, projectId, position, createdAt: "2026-01-01T00:00:00Z", paused: position === 1, maxConcurrency: position ? 2 : 1,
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
	const lab = window.editorLab = { queue, defaults, proposal, items, lanes, laneWrites: [], writes: [], drafts, actions: [] };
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
		if (op === "getInbox" && lab.inbox) body = { entries: lab.inbox, hasMore: false };
		else if (op === "getProjectWorkQueue") body = { defaults, queue, items: items.slice(0, 1000).map(relations), lanes, hasMore: items.length > 1000 };
		else if (op === "downloadWorkQueueAttachment" && args.mimeType === "text/csv") {
			body = { kind: "text", text: "Location,Status,Notes\nNorth,Open,Use footbridge", truncated: false };
		} else if (op === "getWorkQueueItem") {
			const row = items.find(i => i.id === args.itemId);
			if (!row) { reply({ status: 404, body: { code: "WORK_ITEM_NOT_FOUND" } }); return true; }
			body = { item: drafts.has(row.id) ? relations(row) : { ...relations(row), settings: { ...defaults, taskType: row.taskType,
				workflowRef: row === active ? "field.research@2" : row.id === "tiles" ? "field.design@2" : undefined },
				prompt: "Check each crossing against the field notes. Flag seasonal closures and return a short report with the safest route.",
				attachments: row.attachments ?? [{ name: "Crossings.csv", bytes: 4532, mimeType: "text/csv", path: "attachment-" + "c".repeat(64) + ".csv" }],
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
			if (source && lab.fail === "revision") {
				source.revision++;
				source.prompt = "Changed before the host applied the edit";
			}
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
		} else if (["returnWorkQueueDraft", "moveWorkQueueItem", "cancelWorkQueueItem", "deleteWorkQueueItem", "retryWorkQueueItem"].includes(op)) {
			const item = items.find(i => i.id === args.itemId);
			const b = args.body ?? args;
			lab.actions.push({ op, ...args });
			const reject = () => { reply({ status: 409, body: {} }); return true; };
			if (!item || item.revision !== b.revision || lab.fail === "conflict") return reject();
			if (op === "retryWorkQueueItem") {
				if (!item.error || item.phase !== "stopping") return reject();
				Object.assign(item, { error: undefined, revision: item.revision + 1 });
			} else if (op === "cancelWorkQueueItem" && item.canCancelFollowup) {
				Object.assign(item, { canCancelFollowup: false, revision: item.revision + 1 });
			} else if (op === "cancelWorkQueueItem") {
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
			const created = { id: "added", createdAt: "2026-01-02T00:00:00Z", position: lanes.length, paused: false, projectId, ...args.body };
			lanes.push(created);
			body = { lane: created };
		} else if (op === "updateWorkQueueLane") {
			const { reviewed, ...changes } = args.body;
			lab.laneWrites.push(args);
			if (lab.fail === "oldHost") { reply({ status: 404, body: { code: "ROUTE_NOT_FOUND" } }); return true; }
			if (!lane || ["id", "projectId", "createdAt", "name", "maxConcurrency", "paused"].some(k => lane[k] !== reviewed[k])) {
				reply({ status: 409, body: { code: "WORK_QUEUE_LANE_CHANGED" } });
				return true;
			}
			Object.assign(lane, changes);
			if (lab.fail === "lost") { reply({ status: 504, body: {} }); return true; }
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
	await button("Menu").click();
	await button("Queue").click();
	const row = page.locator('[data-anchor="crossings"]');
	await row.waitFor();
	await checkBrowse({ page, button, before, capture, back });
	await page.reload();
	await row.waitFor();
	await checkLaneConflict({ page, button, before, capture, row });
	await cover();
	await page.reload();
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
	async function checkCounts(prefix) {
		await button(/^Choose view/).tap();
		const counts = page.getByText(prefix + "1 active · 3 pending · 1 draft", { exact: true });
		assert.ok(await counts.isVisible());
		await back();
	}
	await checkCounts("");
	await row.focus();
	await page.keyboard.press("Enter");
	await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
	await capture("queue-detail");
	await unfold();
	await capture("queue-expanded");
	await button("More").click();
	await button("Lead").click();
	await page.getByLabel(/^Message /).waitFor();
	await button(/^Choose view/).click();
	await button("Results").click();
	await button("More").click();
	await button(/View queue item/).click();
	await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
	await back();
	await button("More").click();
	await button(/View queue item/).waitFor();
	await back();
	await back();
	await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
	await button(/Verify trail permissions/).last().click();
	await page.getByText("Prerequisites", { exact: true }).waitFor();
	await back();
	await page.getByRole("heading", { name: "Survey creek crossings" }).waitFor();
	await back();
	await row.waitFor();
	assert.equal(await page.getByRole("heading", { name: "Lane overview" }).count(), 0);
	assert.equal((await page.locator(".master").boundingBox()).width, 920);
	await capture("queue-overview");
	await cover();
	await button("More").click();
	await button("Add lane").click();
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
	await page.getByText("Lane created", { exact: true }).waitFor();
	await editLane(button, "Checks");
	await label.fill("Verification");
	await limit.fill("4");
	await button("Save changes").click();
	await page.getByText("Lane changes saved", { exact: true }).waitFor();
	await button("Verification lane options").waitFor();
	await cover();
	const options = button("Verification lane options");
	await editLane(button, "Verification");
	await button("Pause lane").click();
	await page.getByText("Lane paused", { exact: true }).waitFor();
	await editLane(button, "Verification");
	await button("Resume lane").click();
	await page.getByText("Lane resumed", { exact: true }).waitFor();
	await editLane(button, "Verification");
	await button("Delete lane").click();
	await back();
	await button("Delete lane").click();
	await page.getByRole("dialog", { name: "Delete Verification?" }).getByRole("button", { name: "Delete lane" }).click();
	await options.waitFor({ state: "detached" });
	await page.getByText("Lane deleted", { exact: true }).waitFor();
	await button("Build lane options").click();
	await button("Edit lane").click();
	assert(await button("Delete lane").isDisabled());
	await capture("queue-lane");
	await page.keyboard.press("Escape");
	await button(/^Choose view/).click();
	await button("History").click();
	await button(/Publish route files/).waitFor();
	await capture("queue-history");
	const anchor = page.locator('[data-anchor="old-14"]');
	await anchor.evaluate(el => el.scrollIntoView({ block: "center" }));
	await page.waitForFunction(() => sessionStorage.view?.includes("old-"));
	const top = (await anchor.boundingBox()).y;
	await page.keyboard.press("Control+r");
	await unfold();
	await cover();
	await page.waitForFunction(y => Math.abs(document.querySelector('[data-anchor="old-14"]').getBoundingClientRect().y - y) < 3, top);
	await button("Search").click();
	assert(await page.locator(".queue-row").count() <= 30);
	await page.getByLabel("Search history").fill("959");
	await button(/Review survey 959/).click();
	await page.locator('.work-item [data-anchor="title"]').getByText("Completed", { exact: true }).waitFor();
	await button(/^Choose view · Work item .*Revision 3/).waitFor();
	assert.equal(await button("Save draft").count(), 0);
	await button("More").click();
	assert.equal(await button("Delete work item").count(), 0);
	await button("Cancel follow-up").click();
	await page.getByRole("dialog").getByText(/successful outcome stays recorded/).waitFor();
	await button("Go back").click();
	assert.deepEqual(await page.evaluate(() => window.editorLab.actions), []);
	await back();
	await button("Close search").click();
	await button(/^Choose view/).click();
	await button("All work").click();
	await button(/^Choose view/).click();
	await button(/Needs you/).click();
	await button(/Prerequisite cancelled/).click();
	await page.getByText("Prerequisites", { exact: true }).waitFor();
	await back();
	await button(/^Choose view/).click();
	await button("All work").click();
	await button("More").click();
	await button("Stop queue").click();
	await page.getByRole("dialog").getByText(/Review survey 959 · river-199/).waitFor();
	await checkDialogAncestors(page.getByRole("dialog"));
	await capture("queue-stop");
	await page.getByRole("dialog").getByRole("button", { name: "Stop queue" }).click();
	await page.getByText("Stopping", { exact: true }).first().waitFor();
	await button("More").click();
	assert(await button("Start queue").isDisabled());
	await back();
	await page.evaluate(() => { window.editorLab.items[0].error = "Stop failed: manual intervention"; });
	await pull(page, "queue");
	await page.locator("header").getByText("Restart blocked").waitFor();
	await button("More").click();
	assert.ok(await button("Start queue").isDisabled());
	await back();
	await page.evaluate(() => {
		delete window.editorLab.items[0].error;
		window.finishStop();
	});
	await pull(page, "queue");
	await page.getByText("Stop unconfirmed", { exact: true }).waitFor();
	await button("More").click();
	await button("Start queue").click();
	await page.getByRole("dialog").getByRole("button", { name: "Start queue" }).click();
	await button("More").click();
	await button("Stop queue").waitFor();
	await back();
	await page.evaluate(() => window.fillHistory());
	await pull(page, "queue");
	await checkCounts("Listed only · ");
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

async function editLane(button, name) {
	await button(name + " lane options").click();
	await button("Edit lane").click();
}

async function checkLaneConflict({ page, button, before, capture, row }) {
	const sizes = [[351, 758], [692, 716]];
	async function resize(width, height, scale = 1) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async scale => {
			window.aoWindow = { scale, ime: innerHeight <= 457 };
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, scale);
	}
	for (const size of sizes) {
		await resize(...size);
		console.log("Queue first item", size.join("×"), Math.round((await row.boundingBox()).y));
	}
	await button("1 empty lane").click();
	if (before) await page.getByRole("dialog").getByText("Design", { exact: true }).click();
	else await editLane(button, "Design");
	const sheet = page.getByRole("dialog", { name: "Edit lane" });
	const label = sheet.getByLabel("Lane name", { exact: true });
	await label.fill("Verification");
	await sheet.getByLabel("Max concurrency").fill("4");
	await page.evaluate(() => Object.assign(window.editorLab.lanes[2], { name: "Field design", maxConcurrency: 3, paused: true }));
	await button("Save changes").click();
	await sheet.getByText("Lane changed on the host").waitFor();
	const writes = () => page.evaluate(() => window.editorLab.laneWrites);
	const side = before ? "before" : "after";
	for (const size of [...sizes, [692, 457], [320, 275, 1.4]]) {
		await resize(...size);
		if (size[1] === 275) {
			await label.fill("Verification of survey notes and crossing condition");
			await label.press("End");
			await label.press("s");
			assert.match(await label.inputValue(), /conditions$/);
			const body = sheet.locator(".sheet-body");
			assert(await body.evaluate(el => el.scrollTop > 0));
			await body.evaluate(el => { el.scrollTop = 0; });
		}
		const metrics = await sheet.evaluate(el => {
			const body = el.querySelector(".sheet-body");
			const values = el.querySelector(".lane-values");
			const edges = [...el.querySelectorAll(".actions button")].map(button => {
				const r = button.getBoundingClientRect();
				const x = r.left + r.width / 2, y = r.top + r.height / 2;
				return [r.width, r.height, [[r.left + 2, y], [r.right - 2, y], [x, r.top + 2], [x, r.bottom - 2]]
					.every(([x, y]) => button.contains(document.elementFromPoint(x, y)))];
			});
			return { scroll: body.scrollWidth - body.clientWidth, edges, valuesBottom: values?.getBoundingClientRect().bottom,
				bodyBottom: body.getBoundingClientRect().bottom };
		});
		console.log(side, size.join("×"), metrics);
		if (!before) {
			assert.equal(metrics.scroll, 0);
			assert.equal(metrics.edges.length, 2);
			assert(metrics.edges.every(([w, h, hit]) => w >= 48 && h >= 48 && hit));
			if (size[1] > 457) assert(metrics.valuesBottom <= metrics.bodyBottom);
		}
		await capture(side + "-lane-" + size[0] + "x" + size[1]);
	}
	await resize(...sizes[0]);
	await label.fill("Verification");
	if (before) {
		await button("Reload host").click();
	} else {
		assert.equal((await writes()).length, 0);
		await button("Review again").click();
		assert.equal((await writes()).length, 0);
		assert.equal(await label.inputValue(), "Verification");
		await button("Save changes").click();
		await editLane(button, "Verification");
		assert.equal((await writes()).length, 1);
		assert.deepEqual((await writes())[0].body.reviewed, { id: "lane-2", projectId: "lab-0", createdAt: "2026-01-01T00:00:00Z",
			name: "Field design", maxConcurrency: 3, paused: true });
		await page.evaluate(() => { window.editorLab.lanes[2].maxConcurrency = 5; });
		await button("Resume lane").click();
		await button("Reload host").click();
		assert(await button("Resume lane").isEnabled());
		await page.evaluate(() => { window.editorLab.fail = "lost"; });
		await button("Resume lane").click();
		await sheet.getByText("The host now matches your change.").waitFor();
		await capture("lane-lost");
		await button("Reload host").click();
		assert.equal((await writes()).length, 2);
		await label.fill("Keep for another lane");
		await page.evaluate(() => { window.editorLab.lanes.pop(); });
		await button("Save changes").click();
		await sheet.getByText("Lane deleted on the host").waitFor();
		assert.equal(await label.inputValue(), "Keep for another lane");
		await label.selectText();
		assert(await label.evaluate(el => el.selectionEnd - el.selectionStart === el.value.length));
		await capture("lane-deleted");
		await button("Close Edit lane").click();
		await button("Discard").click();
		await editLane(button, "Build");
		await page.evaluate(() => { window.editorLab.fail = "oldHost"; });
		await button("Pause lane").click();
		await sheet.getByText(/Update AO on the host/).waitFor();
		assert(await button("Pause lane").isDisabled());
		await capture("lane-unsupported");
		assert.equal((await writes()).length, 3);
	}
	await button("Close Edit lane").click();
	if (before) await page.keyboard.press("Escape");
	await page.waitForFunction(() => !JSON.parse(sessionStorage.view).entries.some(([key, value]) =>
		key.includes('"lanes"') && value));
}

async function checkBrowse({ page, button, before, capture, back }) {
	const side = before ? "before" : "after";
	const mapTitle = "Cache offline map tiles for the northern and western trail networks";
	const lanes = page.locator(".queue-lane");
	const sizes = [[351, 758], [692, 716], [920, 716]];
	async function resize(width, height, scale = 1, hinge = null) {
		await page.setViewportSize({ width, height });
		await page.evaluate(async metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
			await document.fonts.ready;
			await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { scale, ime: height <= 457, hinge });
	}
	async function refresh() {
		await pull(page, "queue");
	}
	if (!before) {
		await checkUneven({ page, button, back, capture, refresh, resize });
		await page.reload();
		await button("Build lane options").waitFor();
	}
	async function measure(name, ids) {
		for (const [width, height] of sizes) {
			await resize(width, height);
			const boxes = await lanes.evaluateAll(nodes => nodes.flatMap(node => {
				const item = node.querySelector(".queue-row");
				if (!item) return [];
				const { top, left, right, width, bottom } = item.getBoundingClientRect();
				const hit = [left + 4, right - 4].every(x => [top + 4, bottom - 4].every(y =>
					item.contains(document.elementFromPoint(x, y))));
				return [{ id: item.dataset.anchor, left, top, width, hit }];
			}));
			console.log(side, name, width, boxes);
			assert.deepEqual(boxes.map(b => b.id), ids);
			if (!before) {
				assert.equal(await page.locator("header:visible").count(), 1);
				assert.equal(await lanes.count(), ids.length);
				assert.ok(boxes[0].top <= 120 && boxes[0].top >= 100 && boxes[0].hit);
				if (width === 920) {
					assert.ok(boxes.every(b => b.hit && b.top === boxes[0].top && b.width >= 416));
					assert.equal(boxes[1].left - boxes[0].left - boxes[0].width, 18);
				} else {
					const inset = width === 351 ? 13 : 19;
					assert.ok(boxes.every(b => b.hit && b.left === inset && b.width === width - 2 * inset));
					assert.ok(boxes[1].top > boxes[0].top);
					if (width === 692 && name === "queue") {
						for (const id of ["tiles", "licences"]) {
							const row = page.locator('.queue-row[data-anchor="' + id + '"]');
							const title = row.locator("strong");
							const lines = await checkTextFit(title, id === "tiles" ? 500 : 380);
							if (id === "tiles") assert.equal(await title.textContent(), mapTitle);
							else assert.equal(lines, 1);
							assert.ok(await row.evaluate(el => [...el.querySelectorAll("small")].every(node =>
								node.scrollWidth <= node.clientWidth && node.scrollHeight <= Math.ceil(parseFloat(getComputedStyle(node).lineHeight)))));
						}
						await button(/Compare winter crossing reports.*Requires Survey creek crossings.*Waiting for dependencies/).waitFor();
					}
				}
			}
			await capture(side + "-" + name + "-" + width);
		}
	}
	await page.evaluate(title => {
		const { items } = window.editorLab;
		Object.assign(items[1], { title, position: 2 });
		Object.assign(items[2], { title: "Compare winter crossing reports", taskType: "planning" });
		Object.assign(items[4], { title: "Validate trail licence terms", taskType: "planning", position: 2 });
	}, mapTitle);
	await refresh();
	await button(/Compare winter crossing reports/).waitFor();
	await measure("queue", ["crossings", "licences"]);
	await page.evaluate(() => {
		const { items, lanes } = window.editorLab;
		lanes.push({ ...lanes[0], id: "lane-3", name: "Field", position: 3 });
		items.splice(4, 1);
		for (const item of items.slice(1, 4)) Object.assign(item, { laneId: "lane-3", draft: true });
	});
	await refresh();
	await button("Field lane options").waitFor();
	await measure("distribution", ["crossings", "contrast"]);
	await resize(692, 716);
	if (!before) {
		await button("2 empty lanes").click();
		assert.equal(await page.locator(".empty-lanes .queue-bar").count(), 2);
		assert.equal(await page.locator("dialog").count(), 0);
		await capture("inline-lanes");
		await button("2 empty lanes").click();
		await button("Focus Build").focus();
		for (const next of ["Build lane options", /Survey creek crossings/, "Focus Field"]) {
			await page.keyboard.press("Tab");
			assert.ok(await button(next).evaluate(el => el === document.activeElement));
		}
		await page.keyboard.press("Enter");
		assert.equal(await lanes.count(), 1);
		assert.ok((await lanes.locator(".queue-row").first().boundingBox()).width >= 650);
		await capture("focused-lane");
		await back();
		await button(/^Choose view/).click();
		await page.getByRole("dialog").getByRole("button", { name: "Focus Research" }).click();
		await button("New draft").waitFor();
		await button("Show all work").click();
		await button("Search").click();
		const search = page.getByLabel("Search lanes");
		await search.fill("contrast");
		assert.equal(await lanes.count(), 1);
		assert.ok((await lanes.locator(".queue-row").boundingBox()).width >= 650);
		assert.equal(await button("More").count(), 0);
		await resize(692, 457);
		await capture("queue-search");
		await button("Close search").click();
		await button("Clear search · contrast").waitFor();
		await button("Search").click();
		assert.equal(await search.inputValue(), "contrast");
		await button("Clear search").click();
		assert.equal(await search.inputValue(), "");
		await page.keyboard.press("Escape");
		assert.ok(await button("Search").evaluate(el => el === document.activeElement));
	}
	await page.evaluate(() => {
		const { items, lanes } = window.editorLab;
		lanes[0].name = "Northern and western trail network coordination team";
		items[0].title = "Survey creek crossings and compare the northern and western maps with last season’s field reports";
		for (let i = 4; i < 16; i++) lanes.push({ ...lanes[0], id: "lane-" + i, name: "Team " + i, position: i });
		const draft = items[1];
		for (let i = 0; i < 160; i++) items.unshift({ ...draft, id: "extra-" + i, laneId: "lane-" + (i % 16),
			title: "Check survey " + i, position: i + 10 });
	});
	await resize(692, 716);
	await refresh();
	await button("Team 15 lane options").waitFor();
	await resize(320, 680, 1.4);
	await capture(side + "-queue-stress");
	if (before) return;
	assert.equal(await lanes.count(), 16);
	assert.ok(await page.locator(".reading:visible").evaluate(el => el.scrollWidth <= el.clientWidth));
	await page.getByText(/Showing the first 1000 items/).waitFor();
	await button("More").click();
	assert.ok(await button("Add lane").isDisabled());
	await page.getByText("Maximum of 16 lanes reached.").waitFor();
	await back();
	await resize(920, 780);
	await capture("queue-16");
	// In a grid the next lane can start above the previous lane's last
	// visible row. Keep the leading lane's item at the same reading offset.
	const anchor = page.locator('[data-anchor="extra-70"]');
	await anchor.evaluate(el => el.scrollIntoView({ block: "start" }));
	await settle(page);
	await page.waitForFunction(() => JSON.parse(sessionStorage.view).entries.some(([, v]) => v?.item === "extra-70"));
	const top = (await anchor.boundingBox()).y;
	await resize(351, 758);
	assert.ok(Math.abs((await anchor.boundingBox()).y - top) < 3);
	await resize(920, 780);
	assert.ok(Math.abs((await anchor.boundingBox()).y - top) < 3);
	await page.locator(".reading:visible").evaluate(el => { el.scrollTop = 0; });
	const names = await lanes.locator(".queue-bar [role=heading]").allTextContents();
	assert.deepEqual(names, await page.evaluate(() => window.editorLab.lanes.map(l => l.name)));
	for (const vertical of [true, false]) {
		await resize(692, 716, 1, { vertical, start: 280, end: 300 });
		const box = await page.locator(".master").boundingBox();
		assert.equal(vertical ? box.x : box.y, vertical ? 300 : 300 + (await page.locator('header:visible').boundingBox()).height);
	}
	await resize(692, 716);
	await page.evaluate(() => {
		const { items } = window.editorLab;
		items.splice(0, items.length, ...items.filter(i => i.laneId === "lane-0"));
	});
	await refresh();
	await button("15 empty lanes").waitFor();
	assert.ok((await lanes.boundingBox()).width >= 650);
	await page.evaluate(() => { window.editorLab.items.length = 0; });
	await refresh();
	await page.getByText("No work in these lanes.").waitFor();
	await button("Work item").waitFor();
	assert.equal(await page.locator(".empty-lanes .queue-bar").count(), 16);
	assert.equal(await lanes.count(), 0);
	await capture("empty-queue");
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.editorLab.writes, window.editorLab.laneWrites]), [[], [], []]);
}

async function checkUneven({ page, button, back, capture, refresh, resize }) {
	const lanes = page.locator(".queue-lane");
	const android = [
		"Protect large unsent drafts across reloads, folds and upgrades",
		"Save lane changes atomically and show conflicts with Desktop",
		"Serve a saved queue attachment for the exact reviewed item revision",
		"Open saved queue files from the brief, editor and review",
		"Replace stacked navigation with one adaptive header and a drawer",
		"Open tasks in context and put views, team and controls within reach",
		"Give Chat the screen and keep replies usable while agents work",
		"Fill the queue with work items and show lane management on demand",
		"Lead with the formatted brief and keep queue actions close",
		"Make Tasks and Inbox quick to scan, search and resume",
		"Make the queue editor a writing surface with a separate review",
		"Use the shared brief editor for task and workflow launch",
		"Keep workflow evidence beside decisions and lead with Planning results",
		"Give diffs and file previews the full reading area or a useful companion",
		"Simplify projects, host switching, preferences and workspace tools",
		"Enforce screen space, accessibility and fold continuity in PR checks",
	];
	await page.evaluate(titles => {
		const { items, lanes, proposal } = window.editorLab;
		items.length = 0;
		lanes[0].name = "Platform";
		Object.assign(lanes[1], { name: "Android", paused: false });
		const add = (laneId, id, title, position, extra) => items.push({
			...proposal, dependencies: [], raisedByAgent: undefined, laneId, id, title, promptPreview: title, position, ...extra,
		});
		add("lane-0", "verify", "Verify the latest desktop build", 1, { state: "in_progress", phase: "running",
			leadSessionId: "river-200", taskType: "planning", parallelisable: true, draft: false });
		titles.forEach((title, i) => add("lane-1", "android-" + i, title, i + 1, { draft: i >= 8 }));
		add("lane-2", "picker", "Review the new project picker", 1, { draft: true });
		add("lane-2", "theme", "Check light theme contrast", 2, { draft: true });
	}, android);
	for (const mirrored of [false, true]) {
		if (mirrored) await page.evaluate(() => {
			const { lanes } = window.editorLab;
			lanes[0].position = 1;
			lanes[1].position = 0;
		});
		await refresh();
		await lanes.first().getByText(mirrored ? "Android" : "Platform", { exact: true }).waitFor();
		for (const [width, height] of [[351, 758], [692, 716], [920, 716]]) {
			await resize(width, height);
			// Measure before any clicks, focus or Playwright scrolling.
			const bounds = await laneBounds(lanes, width === 920 ? 2 : 1);
			assert.deepEqual(bounds.map(lane => lane.name),
				mirrored ? ["Android", "Platform", "Design"] : ["Platform", "Android", "Design"]);
			const [platform, mobile, design] = mirrored ? [bounds[1], bounds[0], bounds[2]] : bounds;
			assert.deepEqual(platform.ids, ["verify"]);
			assert.deepEqual(mobile.ids, android.map((_, i) => "android-" + i));
			assert.deepEqual(design.ids, ["picker", "theme"]);
			assert.equal(await lanes.getByText("Awaiting host admission", { exact: true }).count(), 8);
			assert.equal(await page.locator("header:visible").count(), 1);
			assert.equal(bounds[0].top, 57);
			assert.ok(bounds[0].first <= 120 && bounds[0].hit);
			if (width < 920) {
				assert.ok(bounds.every(b => b.width === (width === 351 ? 325 : 654)));
			} else {
				assert.equal(design.left, platform.left);
				assert.equal(design.top, platform.bottom);
				assert.ok(design.bottom < mobile.bottom && design.bottom <= height);
				assert.ok(platform.hit && mobile.hit && design.hit);
			}
			console.log("Queue", width, bounds.map(({ left, top, width, bottom }) => ({ left, top, width, bottom })));
			await capture("after-" + (mirrored ? "16-1-2" : "1-16-2") + "-" + width);
		}
	}
	const row = id => page.locator('.queue-row[data-anchor="' + id + '"]');
	const focused = el => el.evaluate(node => node === document.activeElement);
	// A horizontal hinge shortens the pane without changing the column widths.
	const hinge = { vertical: false, start: 280, end: 300 };
	const nearBottom = row("android-5");
	await nearBottom.focus();
	const initial = await nearBottom.boundingBox();
	assert.ok(initial.y > 450 && initial.y + initial.height <= 716);
	await resize(920, 716, 1, hinge);
	const pane = await page.getByRole("region", { name: "Queue briefs" }).boundingBox();
	const folded = await nearBottom.boundingBox();
	console.log("Horizontal hinge", { initial, pane, folded });
	assert.ok(await focused(nearBottom));
	assert.ok(folded.y >= pane.y && folded.y + folded.height <= pane.y + pane.height, JSON.stringify({ initial, pane, folded }));
	await resize(920, 716);
	assert.equal((await nearBottom.boundingBox()).y, initial.y);
	// Once the reader scrolls past focus, preserve the ordinary reading offset.
	const reading = row("android-10");
	await reading.evaluate(el => {
		el.scrollIntoView({ block: "start" });
		el.closest(".reading").scrollTop += 20;
	});
	await settle(page);
	const offset = (await reading.boundingBox()).y - 54;
	await resize(920, 716, 1, hinge);
	assert.ok(await focused(nearBottom));
	assert.equal((await reading.boundingBox()).y - pane.y, offset);
	await resize(920, 716);
	await page.locator(".reading:visible").evaluate(el => { el.scrollTop = 0; });
	await settle(page);
	await button("Focus Design").click();
	assert.ok((await lanes.boundingBox()).width >= 650);
	await back();
	await button("Focus Android").waitFor();
	// Tab follows the host even when the next lane starts higher up.
	await row("android-15").focus();
	for (const name of ["Focus Platform", "Platform lane options", /Verify the latest desktop build/, "Focus Design",
		"Design lane options", /Review the new project picker/]) {
		await page.keyboard.press("Tab");
		assert.ok(await focused(button(name)), String(name));
	}
	const picker = row("picker");
	for (const size of [[351, 758], [692, 716], [920, 716]]) {
		await resize(...size);
		assert.ok(await focused(picker));
		const box = await picker.boundingBox();
		assert.ok(box.y >= 52 && box.y + box.height <= size[1], "Keep focused Design card visible");
	}
	const lower = row("android-10");
	await settle(page);
	const reads = await page.evaluate(() => window.calls.length);
	await lower.evaluate(el => el.scrollIntoView({ block: "center" }));
	await settle(page);
	assert.equal(await page.evaluate(() => window.calls.length), reads);
	const top = (await lower.boundingBox()).y;
	await lower.click();
	await button("Back to lanes").waitFor();
	await back();
	for (const size of [[920, 716], [351, 758], [692, 716], [920, 716]]) {
		await resize(...size);
		assert.ok(await focused(lower));
		assert.ok(Math.abs((await lower.boundingBox()).y - top) < 2);
	}
	// Insert above the saved row and grow the other column beyond it.
	await page.evaluate(() => {
		const { lanes, items } = window.editorLab;
		items.push({ ...items[1], id: "new", position: 0 });
		for (let i = 0; i < 32; i++) items.push({ ...items[1], laneId: "lane-0", id: "later-" + i, position: i + 2 });
		lanes.push({ ...lanes[2], name: "Checks", id: "checks", position: 3, paused: true });
		items.push({ ...items[1], laneId: "checks", id: "check" });
		window.change();
	});
	await button("Checks lane options").waitFor();
	await settle(page);
	assert.ok(await focused(lower));
	assert.ok(Math.abs((await lower.boundingBox()).y - top) < 2);
	await laneBounds(lanes, 2);
	async function checkSearchReturn(id) {
		const card = row(id);
		const start = (await card.boundingBox()).y;
		await button("Search").click();
		await page.getByLabel("Search lanes").fill(id);
		await settle(page);
		assert.equal(await lanes.count(), 1);
		assert.ok((await card.boundingBox()).width >= 650);
		await button("Clear search").click();
		await page.keyboard.press("Escape");
		await settle(page);
		assert.ok(Math.abs((await card.boundingBox()).y - start) < 2, "Restore " + id + " after search");
	}
	await checkSearchReturn("android-10");
	await button(/Show more/).click();
	await row("later-31").waitFor();
	await settle(page);
	await laneBounds(lanes, 2);
	// Clearing a search for row 31 must also reopen the second page.
	const paged = row("later-29");
	await paged.evaluate(el => el.scrollIntoView({ block: "center" }));
	await settle(page);
	await paged.focus();
	assert.equal(await paged.locator('[aria-label="Position 31"]').count(), 1);
	await checkSearchReturn("later-29");
	assert.equal(await paged.locator('[aria-label="Position 31"]').count(), 1);
	await resize(920, 716, 1, { vertical: true, start: 430, end: 450 });
	await laneBounds(lanes, 1);
	await resize(920, 716, 1.4);
	await laneBounds(lanes, 1);
	await resize(920, 716);
	// Equal-height groups must restart in the leading column.
	await page.evaluate(() => {
		const { items, lanes } = window.editorLab;
		const sample = items.find(item => item.id === "picker");
		items.splice(0, items.length, ...lanes.map(lane => ({
			...sample, laneId: lane.id, title: "Test " + lane.name, id: "tie-" + lane.id,
		})));
	});
	await refresh();
	await row("tie-checks").waitFor();
	await settle(page);
	const tied = await laneBounds(lanes, 2);
	assert.equal(tied[0].bottom, tied[1].bottom);
	assert.equal(tied[2].left, tied[0].left);
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.editorLab.writes, window.editorLab.laneWrites]), [[], [], []]);
	await page.locator(".reading:visible").evaluate(el => { el.scrollTop = 0; });
	await settle(page);
}

async function laneBounds(lanes, columns) {
	const bounds = await lanes.evaluateAll(nodes => nodes.map(node => {
		const { left, top, width, bottom, right } = node.getBoundingClientRect();
		const pane = node.closest(".reading");
		const buttons = [...node.querySelectorAll("button")];
		const rows = [...node.querySelectorAll(".queue-row")];
		const hit = buttons.slice(0, 4).every(button => {
			const r = button.getBoundingClientRect();
			return [r.left + 5, r.right - 5].every(x => [r.top + 5, r.bottom - 5].every(y =>
				button.contains(document.elementFromPoint(x, y))));
		});
		let end = node.querySelector(".queue-bar").getBoundingClientRect().bottom;
		const fits = left >= 0 && right <= innerWidth && pane.scrollWidth <= pane.clientWidth && buttons.every(button => {
			const r = button.getBoundingClientRect();
			return r.width >= 48 && r.height >= 48 && r.left >= left && r.right <= right;
		}) && rows.every(row => {
			const r = row.getBoundingClientRect(), start = end;
			end = r.bottom;
			return r.top >= start && end <= bottom;
		});
		return { name: node.querySelector("[role=heading]").textContent, left, top, width, bottom, hit, fits,
			first: rows[0].getBoundingClientRect().top, ids: rows.map(row => row.dataset.anchor) };
	}));
	const ends = Array(columns).fill(bounds[0].top);
	for (const lane of bounds) {
		assert.ok(lane.fits && lane.width >= (columns === 2 ? 416 : 310));
		const column = ends.indexOf(Math.min(...ends));
		assert.equal(lane.left, bounds[0].left + column * (bounds[0].width + 18));
		assert.equal(lane.top, ends[column]);
		ends[column] = lane.bottom;
	}
	return bounds;
}
