import { actionLayout } from "./action-layout.mjs";
import { archiveHost } from "./archive.mjs";
import { drawer, reach, settle } from "./screen-space.mjs";
import { pull } from "./pull.mjs";
import { tapDuringRefresh } from "./refresh.mjs";
import { checkDisclosure, reviewLayout } from "./review-layout.mjs";
import assert from "node:assert/strict";

// Production bundle with isolated data-port replies. No daemon or accounts.
const response = `**Regional pack** · 42 MB for the trial route. Coverage includes the ridge and both crossings.

I downloaded the pack on Wi-Fi, disconnected the phone and followed the saved route. Labels, contours and trail markers remained available at every zoom level.

- Cedar Ridge needs 42 MB.
- Lake Trail needs 36 MB.
- Both packs can be replaced independently.

The download can resume after a connection loss. Keep the previous pack available until the replacement is complete. The attached table lists the measurements for both routes.`;

export function resultsHost(direct) {
	const projectId = "lab-0", id = "river-200", title = "Compare tile providers";
	const base = { projectId, laneId: "research", revision: 2, position: 1, createdAt: "2026-01-01T00:00:00Z",
		state: "pending", phase: "pending", taskType: "planning", prompt: "Check colour contrast on the night map." };
	const origin = { ...base, id: "tiles", title, leadSessionId: id, state: "in_progress", phase: "running" };
	const proposal = { ...base, id: "contrast", title: "Tune map contrast", raisedByAgent: { name: "Lead", sessionId: id }, draft: true };
	const next = { ...base, id: "terms", title: "Validate trail licence terms", dependencies: [{ id: origin.id }] };
	const defaults = { taskType: "planning", mode: "chat", taskAgents: [], reviewer: { harness: "codex" },
		lead: { agent: "codex", agentConfig: { model: "atlas", permissions: "auto" } } };
	const file = { kind: "artifact", sessionId: "reader", projectId, reference: "coverage.csv", version: 2,
		artifactId: "saved", fingerprint: "2".repeat(64) };
	const result = { id: "report-2", taskId: id, epoch: 2, current: true, deliveredAt: "2026-12-23T00:00:00Z",
		summary: "Trial regional packs first. They work offline and can be updated independently.",
		references: [{ kind: "response", reference: "m1", projectId, sessionId: id, conversationId: "one", turnId: "t1",
			supporting: [file] }, { kind: "proposal", reference: proposal.id, projectId, sessionId: id }] };
	const task = { taskId: id, epoch: 2, revision: 9, lifecycle: "open", outputReady: true, workflowRun: "run",
		planningResults: [{ ...result, id: "report-1", epoch: 1, current: false, summary: "First survey", references: [file] }, result] };
	const lab = window.resultLab = { task, proposal, origin, next, writes: [], previews: [], syncs: 0 };
	const full = sessionStorage.longResponse;
	const policy = lab.policy = { taskId: id, enabled: false, revision: 0, state: "off", reason: "Daemon Auto Merge is off", owner: "task" };
	lab.convert = () => {
		lab.implementation = true;
		task.revision++;
		task.epoch++;
		task.outputReady = false;
		task.planningResults.forEach(r => { r.current = false; });
	};
	if (sessionStorage.getItem("cancelled")) {
		task.planningResults[0].references.push(result.references[1]);
		const entry = lab.leadFile = { id: "report", path: "trial.csv", size: 1842, sha256: "3".repeat(64) };
		result.references.push({ kind: "artifact", projectId, sessionId: id, artifactId: entry.id,
			reference: entry.path, version: 3, fingerprint: entry.sha256 });
		for (const item of [origin, proposal])
			Object.assign(item, { state: "completed", phase: "completed", draft: false, outcome: "cancelled" });
		lab.delayQueue = true;
	}
	window.resultsReply = (op, args, tasks, reply) => {
		const lead = { ...tasks.find(task => task.id === id), displayName: title, queueOwned: !direct, taskLifecycle: task.lifecycle,
			status: "idle", artifactFiles: [], workflowRef: "team.research@2" };
		if (direct) Object.assign(lead, { taskType: lab.implementation ? "implementation" : "planning",
			autoReviewEnabled: !!lab.review, workflowRef: lab.implementation ? "ao.implementation@1" : "ao.planning@1", ...lab.patch });
		if (lab.leadFile) lead.artifactFiles.push(lab.leadFile);
		const reader = { ...lead, id: "reader", kind: "task_agent", taskParentId: id, displayName: "Coverage researcher",
			taskAgentArchived: true, taskAgentLocked: !!lab.locked, artifactFiles: [{ path: file.reference, registered: true, size: 40, id: file.artifactId, sha256: "3".repeat(64) }] };
		if (lab.implementation && lab.failedRead === op) {
			reply({ status: 503, body: {} });
			return true;
		}
		let body;
		switch (op) {
			case "getInbox":
				lab.indexReads = (lab.indexReads ?? 0) + 1;
				body = { hasMore: false, entries: task.lifecycle === "open" && (!direct || lab.pin && !lab.implementation) ? [{ project: lead.projectId, task: id, agent: id, created: lead.createdAt,
					agentCreated: lead.createdAt, title: lead.displayName, kind: "planning", ref: result.id, revision: task.revision }] : [] };
				break;
			case "listProjects": lab.syncs++; return false;
			case "listSessions": body = { sessions: [lead] }; break;
			case "getSession":
				if (args.sessionId === "reader" && lab.failEarlier) { reply({ status: 503, body: {} }); return true; }
				if (args.sessionId === "reader" && lab.missing) { reply({ status: 404, body: { code: "MISSING" } }); return true; }
				body = { session: args.sessionId === id ? lead : reader }; break;
			case "listTaskAgents": body = { agents: [reader] }; break;
			case "getTaskWorkflow": body = { task }; break;
			case "getTaskCostLimit": body = { taskId: id, revision: 1, maxCostUsd: lab.limit, reached: false, stopPending: false }; break;
			case "getWorkflowRun": body = { run: task.workflowRun, epoch: task.epoch, currentEpoch: true,
				steps: lab.empty ? [{ name: "Reader", kind: "agent", received: true, receipt: "accepted", detail: JSON.stringify({ findings: [], gaps: ["No rural data"] }) }] : [] }; break;
			case "getSessionConversationSection": {
				const text = full.slice(args.offset, args.offset + 16384);
				body = { text, token: args.token, offset: args.offset, next: args.offset + text.length };
				break;
			}
			case "getSessionConversation": body = { sessionId: id, mobilePage: !!full || !!lab.partial, controller: "ready", mode: "chat", conversationId: "one",
				activities: [], turns: [{ id: "t1", state: "completed" }], messages: [{ kind: "message", role: "assistant",
					bodyRef: full ? { token: "b".repeat(64), format: "markdown", bytes: full.length, partial: false, truncated: false } :
						lab.partial ? { token: "a".repeat(64), format: "markdown", bytes: 40960 } : undefined,
					id: "m1", revision: lab.responseRevision ?? 1, turnId: "t1", sequence: 1, text: lab.response ?? "Regional pack · 42 MB for the trial route." }] }; break;
			case "getProjectWorkQueue": body = { defaults, hasMore: false, queue: { projectId, running: true, revision: 3 },
				lanes: [{ projectId, id: "research", name: "Research", paused: false, maxConcurrency: 1 }],
				items: direct ? [proposal] : [origin, proposal, next] }; break;
			case "getWorkQueueItem": body = { item: { ...proposal, settings: defaults } }; break;
			case "listSessionArtifactVersions":
				if (args.path !== "large.csv") return false;
				body = { path: args.path, versions: [3, 2].map(version => ({ version,
					size: version === 2 ? 60000000 : 40, fileFingerprint: String(version).repeat(64) })) };
				break;
			case "previewVersion":
				lab.previews.push(args);
				if (args.path === "coverage.png" || args.path === "coverage.pdf") {
					body = { kind: args.path.endsWith(".pdf") ? "pdf" : "image", pages: 1, frameOnly: false,
						src: "https://appassets.androidplatform.net/preview/" + "2".repeat(36) };
					break;
				}
				body = { kind: "text", text: "Region,Size,Offline\nCedar Ridge,42 MB,Yes\nLake Trail,36 MB,Yes".padEnd(args.size),
					size: args.size, offset: 0, next: args.size, truncated: false }; break;
			case "getTaskAutoMerge": body = policy; break;
			case "setSessionAutoReview":
				lab.writes.push({ op, args });
				lab.review = lead.autoReviewEnabled = args.enabled;
				body = { session: lead }; break;
			case "setTaskAutoMerge":
				lab.writes.push({ op, args });
				Object.assign(policy, { enabled: args.enabled, revision: policy.revision + 1, state: "pending", reason: "Waiting for tracked PRs" });
				body = policy; break;
			case "switchToImplementation":
				lab.writes.push({ op, args });
				if (lab.reject) {
					if (lab.reject === "TASK_CHANGED") task.revision++;
					reply({ status: 409, body: { code: lab.reject } });
					return true;
				}
				lab.convert();
				if (lab.lost) { reply({ status: 504, body: {} }); return true; }
				body = { task }; break;
			case "applyTaskCommand":
				lab.writes.push(args);
				if (lab.refuseAcceptance) { reply({ status: 403, body: {} }); return true; }
				if (lab.dropBefore) { lab.dropBefore = false; reply({ status: 504, body: {} }); return true; }
				task.revision++;
				task.lifecycle = "completed";
				task.completionReason = "accepted";
				if (lab.lost) { reply({ status: 504, body: {} }); return true; }
				body = { task }; break;
			default: return false;
		}
		if (op === "getProjectWorkQueue" && lab.delayQueue) {
			window.releaseQueue = () => { lab.delayQueue = false; reply({ status: 200, body }); };
		} else if (op === "previewVersion" && lab.delayPreview) {
			window.releasePreview = () => reply({ status: 200, body });
		} else reply({ status: 200, body });
		return true;
	};
}

async function restoreResponse(page, button) {
	await page.evaluate(() => {
		sessionStorage.longResponse = Array.from({ length: 1000 }, (_, i) =>
			("Regional pack " + i).padEnd(80, "x") + "\n\n").join("");
	});
	await page.reload();
	await button("Read full response").click();
	const article = page.locator(".result-response article");
	await page.waitForFunction(() => {
		const body = document.querySelector(".result-response article");
		if (body.querySelector('[data-anchor$="-7"]')) return true;
		body.querySelector(".text-load:last-child")?.scrollIntoView();
	});
	const section = article.locator('[data-anchor$="-4"]');
	await section.evaluate(node => {
		node.scrollIntoView();
		node.closest(".reading").scrollTop += 85;
	});
	await settle(page);
	const position = () => article.evaluate(body => {
		const top = body.closest(".reading").getBoundingClientRect().top;
		const node = [...body.querySelectorAll("[data-anchor]")].find(node => node.getBoundingClientRect().bottom > top + .5);
		return [node.dataset.anchor, Math.round(node.getBoundingClientRect().top - top)];
	});
	const saved = await position();
	assert.match(saved[0], /-4$/);
	await page.waitForFunction(item => JSON.parse(sessionStorage.view).entries.some(([, anchor]) => anchor?.item === item), saved[0]);
	await page.reload();
	await button("Collapse response").waitFor();
	await article.locator("[data-anchor]").first().waitFor();
	await settle(page);
	assert.deepEqual(await position(), saved);
	await page.evaluate(() => delete sessionStorage.longResponse);
	await page.reload();
}

export async function checkResults({ page, button, before, capture, back, cover, unfold }) {
	const accept = button("Review acceptance");
	async function menuAction(action) {
		await button("More").click();
		await action.click();
	}
	async function unavailable(...actions) {
		for (const action of actions) assert.equal(await action.count(), 0);
		await button("More").click();
		await button("Copy task reference").waitFor();
		for (const action of actions) assert.equal(await action.count(), 0);
		await back();
	}
	const confirm = button("Accept result");
	const detail = page.getByRole("region", { name: "Task details" });
	const evidence = button(/coverage.csv · v2/).first();
	const proposal = button(/Tune map contrast.*Separate approval required/);
	async function checkHistory() {
		await page.evaluate(() => {
			const lab = window.resultLab;
			lab.empty = true;
			delete lab.response;
			window.aoWindow = { scale: 1, ime: false };
			window.dispatchEvent(new Event("ao-window"));
			Object.assign(lab.task, { lifecycle: "open", completionReason: "", revision: 13, epoch: 3, outputReady: false });
			lab.task.planningResults[1].current = false;
		});
		await pull(page, "results");
		await page.getByText("No current delivery").waitFor();
		await page.getByText(/Gap · No rural data/).waitFor();
		const history = page.getByRole("region", { name: "Previous delivery" });
		const toggles = history.locator("button[aria-expanded]").filter({ hasText: /evidence/ });
		await actionLayout({ page, capture, before }, "history", toggles, 2);
		await toggles.first().press("Enter");
		await evidence.waitFor();
		await actionLayout({ page, capture, before }, "expanded", toggles, 2);
		if (before) return;
		assert.equal(await toggles.first().getAttribute("aria-expanded"), "true");
		assert.equal(await toggles.last().getAttribute("aria-expanded"), "false");
		await toggles.last().tap();
		await history.last().getByRole("button", { name: /coverage.csv/ }).waitFor();
		assert.equal(await toggles.first().getAttribute("aria-expanded"), "true");
		await toggles.last().press("Enter");
		assert.ok(await toggles.last().evaluate(el => el === document.activeElement && el.ariaExpanded === "false"));
		assert.equal(await history.last().getByRole("button", { name: /coverage.csv/ }).count(), 0);
		await evidence.waitFor();
	}
	await button(/River Atlas/).press("Enter");
	if (!before) {
		await drawer(button);
		await button(/^Inbox ·/).click();
		await button(/Review Planning result/).click();
		await evidence.waitFor();
		await restoreResponse(page, button);
		await evidence.waitFor();
		await page.evaluate(() => {
			window.resultLab.task.planningResults[1].references[0].supporting[0].reference = "coverage.md";
		});
		await pull(page, "results");
		await unfold();
		await button(/coverage.md · v2/).first().tap();
		await page.getByText(/Cedar Ridge,42 MB/).waitFor();
		// A pinned delivery moves from the companion to a modal on fold.
		// Open attributes alone cannot detect a hidden menu behind the reader.
		await button("File actions").tap();
		await page.setViewportSize({ width: 351, height: 758 });
		await settle(page);
		await capture("folded-markdown-actions");
		await reach(button("Download"), button("Copy"), button("View source"), button(/^File details.*v2.*Pinned/));
		await button("Download").tap();
		const source = await page.evaluate(() => window.downloadSource);
		assert.equal(source.sessionId, "reader");
		assert.equal(source.version, 2);
		assert.equal(source.fingerprint, "2".repeat(64));
		assert.equal(source.path, "coverage.md");
		await page.evaluate(() => window.downloadReply("CANCELLED"));
		assert.equal(await page.locator("dialog.files[open]").count(), 0);
		await reach(button("File actions"), button("Close coverage.md"));
		assert.ok(await button("File actions").evaluate(el => document.activeElement === el));
		await page.getByText(/Still showing v2/).waitFor();
		await unfold();
		await button("Expand document").tap();
		await button("File actions").tap();
		await button(/^File details.*v2.*Pinned/).tap();
		await button("Beside chat").tap();
		await settle(page);
		assert.equal(await page.locator("dialog.markdown[open]").count(), 0);
		const composer = page.getByRole("textbox", { name: /^Message / });
		await composer.fill("Verify the delivered coverage.");
		assert.ok(await composer.evaluate(el => document.activeElement === el));
		await page.getByText(/Still showing v2/).waitFor();
		assert.deepEqual(await page.evaluate(() => window.resultLab.previews.map(p => [p.path, p.version, p.fingerprint])),
			[["coverage.md", 2, "2".repeat(64)]]);
		await capture("paired-markdown");
		await composer.fill("");
		await button("Close coverage.md").tap();
		// The expanded image remains open as File actions closes across a fold.
		await page.evaluate(() => {
			window.resultLab.task.planningResults[1].references[0].supporting[0].reference = "coverage.png";
		});
		await pull(page, "results");
		const png = await page.screenshot();
		await page.route("https://appassets.androidplatform.net/preview/**", route =>
			route.fulfill({ contentType: "image/png", body: png }), { times: 2 });
		await button(/coverage.png · v2/).first().tap();
		await page.locator(".beside-reader img.page-image").evaluate(img => img.decode());
		await button("Expand image").tap();
		await page.setViewportSize({ width: 351, height: 758 });
		await settle(page);
		await button("File actions").tap();
		const information = button("File information");
		await reach(information);
		await back();
		assert.equal(await page.locator("dialog.files[open]").count(), 0);
		await reach(button("File actions"), button("Exit full screen"));
		await button("File actions").tap();
		await information.tap();
		await page.getByRole("dialog", { name: "File information" }).waitFor();
		await back();
		await button("File actions").tap();
		await button("Reply in Chat").tap();
		await settle(page);
		assert.equal(await page.locator("dialog.media[open]").count(), 0);
		await composer.fill("Check the image.");
		await composer.fill("");
		await button("Back to evidence").tap();
		await button("Close coverage.png").tap();

		await page.evaluate(() => {
			window.resultLab.task.planningResults[1].references[0].supporting[0].reference = "coverage.pdf";
		});
		await pull(page, "results");
		await unfold();
		await button(/coverage.pdf · v2/).first().tap();
		await button("Expand PDF").tap();
		const pdfMenu = page.getByRole("dialog", { name: "coverage.pdf" }).getByLabel("File actions");
		await pdfMenu.tap();
		await button("Download").tap();
		await page.evaluate(() => window.downloadReply("CANCELLED"));
		await pdfMenu.tap();
		await button(/^File details/).tap();
		await button("Beside chat").tap();
		await settle(page);
		assert.equal(await page.locator("dialog.media[open]").count(), 0);
		await composer.fill("Check the PDF.");
		await composer.fill("");
		await button("Close coverage.pdf").tap();
		await cover();
		// The delivery can be saved but cannot be verified for acceptance here.
		await page.evaluate(() => {
			window.resultLab.task.planningResults[1].references[0].supporting[0].reference = "large.csv";
		});
		await pull(page, "results");
		await page.getByText("File too large. Review on Desktop.").first().waitFor();
		await button("More").tap();
		assert.ok(await accept.isDisabled());
		await back();
		await button(/large.csv · v2/).first().tap();
		await button("Download").tap();
		assert.equal(await page.evaluate(() => window.downloadSource.size), 60000000);
		await page.evaluate(() => window.downloadReply("CANCELLED"));
		await button("Close large.csv").tap();

		// A pinned archive can replace Results beside Chat, or move from
		// the companion pane into a modal with its File actions still open.
		await page.evaluate(archiveHost);
		await page.evaluate(() => {
			window.resultLab.task.planningResults[1].references[0].supporting[0].reference = "comparisons.zip";
		});
		await pull(page, "results");
		await page.setViewportSize({ width: 692, height: 716 });
		const zip = button(/comparisons\.zip · v2/).first();
		await zip.tap();
		await button("File actions").tap();
		await button("Beside chat").tap();
		await settle(page);
		await composer.waitFor();
		await capture("zip-results-paired");
		assert.equal(await detail.isVisible(), false);
		await button(/^Screens folder/).tap();
		assert.equal(await detail.isVisible(), false);
		await button("Back to comparisons.zip").tap();
		assert.equal(await detail.isVisible(), false);
		await button("Close comparisons.zip").tap();
		await detail.waitFor();
		await zip.tap();
		await button("File actions").tap();
		await page.setViewportSize({ width: 351, height: 758 });
		await settle(page);
		await capture("zip-folded-actions");
		const downloadZip = button("Download ZIP · comparisons.zip");
		await reach(downloadZip, button("Reply in Chat"), button("File details"));
		await back();
		await reach(button("File actions"), button("Close comparisons.zip"));
		assert.ok(await button("File actions").evaluate(el => document.activeElement === el));
		await button("File actions").tap();
		await downloadZip.tap();
		const zipSource = await page.evaluate(() => window.downloadSource);
		assert.equal(zipSource.kind, "archive");
		assert.equal(zipSource.archive, await page.evaluate(() => window.snapshot.archive));
		assert.equal(zipSource.entry, undefined);
		assert.equal(zipSource.original.sessionId, "reader");
		assert.equal(zipSource.original.path, "comparisons.zip");
		assert.equal(zipSource.original.version, 2);
		assert.equal(zipSource.original.fingerprint, "2".repeat(64));
		await page.evaluate(() => window.downloadReply("CANCELLED"));
		await button("Close comparisons.zip").tap();
		await detail.waitFor();
		assert.deepEqual(await page.evaluate(() => window.archiveCalls.map(p => [p.path, p.version])),
			[["comparisons.zip", 2], ["comparisons.zip", 2]]);
		await cover();
		await page.reload();
		await evidence.waitFor();
		await page.evaluate(() => { window.resultLab.partial = true; window.resultLab.response = "First check passed. ".repeat(16); });
		await pull(page, "results");
		await page.getByText(/Response evidence is incomplete/).waitFor();
		await button("Returned response").waitFor();
		assert.equal(await button("Read full response").count(), 0);
		await button("More").click();
		assert.ok(await accept.isDisabled());
		await back();
		assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
		await page.evaluate(() => { window.resultLab.partial = false; delete window.resultLab.response; });
		await pull(page, "results");
		await page.getByText(/Response evidence is incomplete/).waitFor({ state: "hidden" });
		// Accept directly from the Inbox pin. Only the acceptance revision advances.
		const changed = page.getByText(/The linked delivery changed/);
		await button("More").click();
		assert.equal(await button("Mark complete").count(), 0);
		await tapDuringRefresh(page, accept, ["getProjectWorkQueue"]);
		await tapDuringRefresh(page, confirm, ["listSessionArtifactVersions", "getTaskWorkflow"], "getTaskCostLimit");
		await page.getByText("Accepted", { exact: true }).waitFor();
		assert.equal(await changed.count(), 0);
		await evidence.waitFor();
		assert.match(await evidence.innerText(), /Supporting evidence/);
		await page.getByText("Regional pack · 42 MB for the trial route.").waitFor();
		assert.equal(await button("Read full response").count(), 0);
		await unavailable(accept, button("Request changes in Chat"));
		// A single long token overflows on the cover only. A replacement
		// revision of the same message must not inherit the open disclosure.
		await page.setViewportSize({ width: 351, height: 758 });
		await page.evaluate(() => { window.resultLab.responseRevision = 7; window.resultLab.response = "x".repeat(105); });
		await pull(page, "results");
		const read = button("Read full response");
		await read.waitFor();
		await page.setViewportSize({ width: 692, height: 716 });
		await read.waitFor({ state: "hidden" });
		await page.setViewportSize({ width: 351, height: 758 });
		await read.click();
		await button("Collapse response").waitFor();
		await page.evaluate(() => { window.resultLab.responseRevision = 8; window.resultLab.response = "y".repeat(105); });
		await pull(page, "results");
		await read.waitFor();
		assert.equal(await page.locator(".excerpt").textContent(), "y".repeat(105));
		assert.equal(await page.evaluate(() => window.resultLab.writes.length), 1);
		await page.evaluate(() => {
			const task = window.resultLab.task;
			task.revision++;
			task.planningResults.push({ ...task.planningResults[1], id: "replacement" });
		});
		await pull(page, "results");
		await changed.waitFor();
		assert.equal(await evidence.count(), 0);
		await back();
		await page.reload();
		// A delivery can advance after opening the pinned Inbox request.
		await button(/Review Planning result/).click();
		await menuAction(accept);
		await page.evaluate(() => { window.resultLab.task.revision++; window.change(); });
		await confirm.waitFor({ state: "hidden" });
		await changed.waitFor();
		assert.match(await page.getByLabel(/Reference · select/).inputValue(), /report-2 .*9/);
		await unavailable(accept);
		await button(/^Choose view/).click();
		await button("Results").click();
		assert.equal(await changed.count(), 0);
		await menuAction(accept);
		await page.getByText(/Task revision 10$/).waitFor();
		await page.getByRole("dialog").getByText("Delivery report-2").waitFor();
		await back();
		assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
		await back();
		await button(/Review Planning result/).waitFor();
		await drawer(button);
		await button("Tasks").click();
		await button(/^Choose view/).click();
		await button("Needs you").click();
	}
	// Match the revision reached through the Inbox change above.
	if (before) await page.evaluate(() => window.resultLab.task.revision++);
	await page.evaluate(text => window.resultLab.response = text, response);
	await button(/Compare tile providers/).tap();
	if (before && !await accept.count()) {
		await button(/^Choose view/).click();
		await button("Results").click();
	}
	await evidence.waitFor();
	await page.getByText(/Regional pack/).first().waitFor();
	const recommendation = page.locator(".delivery").first().getByText(/^Trial regional/);
	await reviewLayout({ page, before, capture }, "results", recommendation);
	if (!before) {
		const header = button("Returned response");
		const collapse = button("Collapse response");
		const block = page.locator(".result-response");
		await checkDisclosure({ page, capture, kind: "response", name: "results", text: response, block, header, height: 137,
			next: [evidence, proposal, button(/Source agent · Coverage researcher/)],
			context: page.getByText("Review acceptance in the task menu.") });
		await collapse.focus();
		await page.evaluate(() => window.burstEvents());
		for (const [width, height] of [[758, 351], [320, 405], [351, 758]]) {
			await page.setViewportSize({ width, height });
			await page.evaluate(narrow => {
				window.aoWindow = { scale: narrow ? 1.45 : 1, ime: narrow };
				window.dispatchEvent(new Event("ao-window"));
				document.documentElement.dataset.theme = narrow ? "light" : "dark";
			}, width === 320);
			await settle(page);
			assert.ok(await collapse.evaluate(el => document.activeElement === el));
			assert.ok(await detail.evaluate(el => el.scrollWidth <= el.clientWidth));
			await reach(collapse);
		}
		await pull(page, "results");
		await header.press("Enter");
		await page.getByRole("region", { name: "Conversation" }).getByText(/Both packs can be replaced/).waitFor();
		await back();
		await collapse.waitFor();
		await settle(page);
		assert.ok(await header.evaluate(el => document.activeElement === el));
		// Reuse the same message in a different delivery. Inspection must
		// preserve its caption, source and independent expansion on Back.
		await page.evaluate(() => {
			const [previous, current] = window.resultLab.task.planningResults;
			previous.references = [{ ...current.references[0], caption: "Field survey", supporting: [] }];
			window.change();
		});
		await button("Inspect evidence").click();
		const earlier = page.getByRole("region", { name: "Previous delivery" });
		await earlier.getByText("Field survey").waitFor();
		await earlier.getByRole("button", { name: "Read full response" }).waitFor();
		await earlier.getByRole("button", { name: "Returned response" }).click();
		await page.getByRole("region", { name: "Conversation" }).getByText(/Both packs can be replaced/).waitFor();
		await back();
		await earlier.getByText("Field survey").waitFor();
		await settle(page);
		assert.ok(await earlier.getByRole("button", { name: "Returned response" }).evaluate(el => el === document.activeElement));
		await button("Hide evidence").click();
		await detail.evaluate(el => { el.scrollTop = 0; });
		await settle(page);
		await collapse.press("Enter");
		await settle(page);
		await reach(button("Read full response"), proposal);
		assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
		const restricted = button("Switch to Implementation");
		assert.equal(await restricted.count(), 0);
		await button("More").click();
		assert.ok(await restricted.isDisabled());
		await back();
	}
	await menuAction(accept);
	await capture((before ? "before" : "after") + "-confirm-results");
	await back();
	if (before) return checkHistory();
	await detail.evaluate(el => { el.scrollTop = 0; });
	await cover();
	await capture("results-cover");
	await unfold();
	await capture("results-overview");
	await cover();
	await evidence.press("Enter");
	await page.getByText("Cedar Ridge,42 MB,Yes").waitFor();
	await unfold();
	await page.getByRole("region", { name: "Alongside" }).getByText(/Cedar Ridge/).waitFor();
	await capture("results-expanded");
	await back();
	await page.setViewportSize({ width: 351, height: 758 });
	await evidence.tap();
	await button("File actions").tap();
	await button(/^File details/).tap();
	await button("Reply in Chat").tap();
	await button("Back to evidence").waitFor();
	assert.equal(await detail.isVisible(), false);
	await menuAction(accept);
	await page.getByRole("dialog", { name: "Accept this Planning result?" }).waitFor();
	await reach(button("Cancel"), confirm);
	assert.ok(await confirm.evaluate(el => {
		const style = getComputedStyle(el);
		return style.backgroundColor !== getComputedStyle(el.previousElementSibling).backgroundColor &&
			style.backgroundColor !== "rgba(0, 0, 0, 0)" && Number(style.fontWeight) >= 600;
	}));
	await button("Cancel").tap();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
	await menuAction(accept);
	await page.evaluate(() => window.resultLab.refuseAcceptance = true);
	await confirm.tap();
	await confirm.waitFor({ state: "hidden" });
	const refusal = page.getByText("Access denied. Check this pairing on the host.");
	await refusal.waitFor();
	await menuAction(accept);
	await button("Cancel").tap();
	assert.deepEqual(await page.evaluate(() => window.resultLab.writes.map(w => [w.command, w.reason])), [["complete", "accepted"]]);
	await back();
	await page.getByText("Cedar Ridge,42 MB,Yes").waitFor();
	assert.ok(await refusal.isVisible());
	await back();
	await page.reload();
	await detail.waitFor();
	await cover();
	await button("Returned response").click();
	await page.getByRole("region", { name: "Conversation" }).getByText(/Regional pack/).waitFor();
	await button("More").tap();
	await button("Copy task reference").tap();
	assert.match(await page.getByLabel(/Reference · select/).inputValue(), /Chat .*m1 .*t1 .*one/);
	await back();
	await back();
	await button(/Source agent/).click();
	await page.getByRole("heading", { name: "Coverage researcher" }).waitFor();
	await page.getByText("Technical details").click();
	await page.getByText("Interface").waitFor();
	await back();
	await proposal.focus();
	await capture("results-proposal");
	const top = await detail.evaluate(e => e.scrollTop);
	const anchor = await proposal.getAttribute("data-anchor");
	const destination = await proposal.getAttribute("data-destination");
	await proposal.press("Enter");
	await page.getByRole("heading", { name: "Tune map contrast" }).waitFor();
	await button("More").click();
	await button("Edit work item").waitFor();
	await back();
	// Refresh the same draft after an edit while its brief is open.
	await page.evaluate(() => { window.resultLab.proposal.revision++; window.ordered("lab-0"); });
	await button(/^Choose view · Work item .*Revision 3/).waitFor();
	await back();
	await page.getByText("Review acceptance in the task menu.").waitFor();
	await page.waitForFunction(top => Math.abs(document.querySelector('[aria-label="Task details"]').scrollTop - top) < 2, top);
	assert.ok(await proposal.evaluate(b => b === document.activeElement));
	assert.equal(await proposal.getAttribute("data-anchor"), anchor);
	assert.notEqual(await proposal.getAttribute("data-destination"), destination);
	await menuAction(button("Request changes in Chat"));
	const input = page.getByRole("textbox", { name: /^Message / });
	assert.match(await input.inputValue(), /report-2[\s\S]+Please revise/);
	await input.fill("Keep this phone draft");
	await input.press("Control+Home");
	await input.press("ArrowRight");
	await input.press("ArrowRight");
	for (let i = 0; i < 4; i++) await input.press("Shift+ArrowRight");
	const draft = () => input.evaluate(e => [e.value, e.selectionStart, e.selectionEnd, e === document.activeElement]);
	await unfold();
	assert.deepEqual(await draft(), ["Keep this phone draft", 2, 6, true]);
	await page.reload();
	await input.waitFor();
	assert.deepEqual(await draft(), ["Keep this phone draft", 2, 6, false]);
	await back();
	await menuAction(button("Quote in Chat"));
	assert.match(await input.inputValue(), /Keep this phone draft[\s\S]+Trial regional/);
	assert.ok(await input.evaluate(e => e === document.activeElement));
	await back();
	await menuAction(accept);
	await page.getByText(/Validate trail licence terms/).waitFor();
	const dialog = page.getByRole("dialog");
	for (const text of [/stops the team/, /release its queue slot/, /May become eligible next/, /separate approval in Queue/, /Delivery report-2/])
		await dialog.getByText(text).waitFor();
	await capture("results-confirm");
	assert.ok(await page.getByRole("heading", { name: "Accept this Planning result?" }).evaluate(h => h === document.activeElement));
	await page.keyboard.press("Tab");
	assert.ok(await button("Close Accept this Planning result?").evaluate(b => b === document.activeElement));
	await back();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.5 };
		window.dispatchEvent(new Event("ao-window"));
	});
	await cover();
	await menuAction(accept);
	assert.ok(await confirm.evaluate(e => e.getBoundingClientRect().height >= 48 && e.getBoundingClientRect().right <= innerWidth));
	await page.keyboard.press("Escape");
	await menuAction(accept);
	await page.evaluate(() => { window.resultLab.locked = true; window.change(); });
	await confirm.waitFor({ state: "hidden" });
	await page.getByText(/Agents are locked/).waitFor();
	await button("More").click();
	assert.ok(await accept.isDisabled());
	await back();
	await page.evaluate(() => { window.resultLab.locked = false; window.resultLab.missing = true; });
	await pull(page, "results");
	await page.getByText(/Original evidence unavailable/).waitFor();
	await button("More").click();
	assert.ok(await accept.isDisabled());
	await back();
	await page.evaluate(() => { window.resultLab.missing = false; });
	await pull(page, "results");
	await menuAction(accept);
	await page.evaluate(() => { window.resultLab.task.revision++; window.resultLab.task.lifecycle = "on_hold"; });
	await confirm.click();
	await page.getByText("On hold", { exact: true }).first().waitFor();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);
	await page.evaluate(() => {
		const lab = window.resultLab;
		lab.task.lifecycle = "open";
		lab.task.revision++;
		lab.dropBefore = true;
	});
	await pull(page, "results");
	await menuAction(accept);
	await page.evaluate(() => window.holdNext("previewVersion"));
	await confirm.click();
	await page.waitForFunction(() => window.held.has("previewVersion"));
	await button("Close").click();
	await page.getByRole("dialog").waitFor({ state: "hidden" });
	await page.evaluate(() => window.held.get("previewVersion")());
	await page.waitForFunction(() => window.resultLab.writes.length === 1);
	await button("More").click();
	await button("Review acceptance again").waitFor();
	await button("Review acceptance again").click();
	await page.evaluate(() => {
		window.resultLab.lost = true;
	});
	await confirm.click();
	await page.getByText("Accepted", { exact: true }).waitFor();
	const lab = await page.evaluate(() => window.resultLab);
	assert.equal(lab.writes.length, 2);
	assert.deepEqual(lab.writes[0], lab.writes[1]);
	assert.deepEqual(lab.writes[0], { sessionId: "river-200", command: "complete", reason: "accepted",
		expectedRevision: 11, requestId: lab.writes[0].requestId });
	assert.ok(lab.writes[0].requestId);
	assert.ok(lab.previews.every(p => p.version === 2 && p.sessionId === "reader" && p.fingerprint === "2".repeat(64)));
	assert.ok(lab.proposal.draft);
	assert.equal(lab.next.state, "pending");
	await button("More").click();
	await button(/View queue item.*Working/).waitFor();
	await back();
	await checkHistory();
	await unavailable(accept);
	await page.evaluate(() => {
		const lab = window.resultLab;
		lab.empty = false;
		lab.lost = false;
		Object.assign(lab.task, { revision: 14, outputReady: true });
		lab.task.planningResults.push({ ...lab.task.planningResults[1], id: "new", epoch: 3, current: true });
	});
	await pull(page, "results");
	await menuAction(accept);
	await page.evaluate(() => {
		const lab = window.resultLab;
		lab.task.revision++;
		lab.task.planningResults[2].id = "replacement";
	});
	await confirm.click();
	await page.getByText(/Task revision or workflow changed/).waitFor();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 2);
	await menuAction(accept);
	await page.getByRole("dialog").getByText("Delivery replacement").waitFor();
	await page.evaluate(() => { window.resultLab.limit = 8; });
	await confirm.click();
	await page.getByText(/Budget changed/).waitFor();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 2);
	await menuAction(accept);
	await confirm.evaluate(button => { button.click(); button.click(); });
	await page.getByText("Accepted", { exact: true }).waitFor();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 3);
	await unfold();
	await page.evaluate(() => { window.aoWindow = { scale: 1 }; window.dispatchEvent(new Event("ao-window")); });
	await button("More").click();
	await button("Show list").click();
	await page.getByText(before ? "No matching tasks." : "You’re all caught up").waitFor();
	// Hold the byte download open while a different project invalidates
	// the foreground connection. The second case changes reviewed work.
	for (const changed of [false, true]) {
		await page.reload();
		await menuAction(accept);
		await page.evaluate(() => { window.resultLab.delayPreview = true; });
		await confirm.click();
		await page.waitForFunction(() => !!window.releasePreview);
		if (changed) {
			await page.evaluate(() => { window.resultLab.proposal.revision++; });
		} else {
			const syncs = await page.evaluate(() => { window.unrelated(); return window.resultLab.syncs; });
			await page.waitForFunction(n => window.resultLab.syncs > n, syncs);
		}
		await page.evaluate(() => window.releasePreview());
		await page.getByRole("dialog").waitFor({ state: "hidden" });
		if (changed) {
			await page.getByText(/evidence or queue changed/).waitFor();
			await unavailable(button("Review acceptance again"));
		} else await page.getByText("Accepted", { exact: true }).waitFor();
		assert.equal(await page.evaluate(() => window.resultLab.writes.length), changed ? 0 : 1);
	}
	// An expanded earlier delivery can recover without a new task or queue revision.
	const previous = page.getByRole("region", { name: "Previous delivery" });
	const oldFile = previous.getByRole("button", { name: /coverage.csv/ });
	await page.evaluate(() => { window.resultLab.failEarlier = true; });
	await previous.getByRole("button", { name: "Inspect evidence" }).click();
	await previous.getByText(/Original evidence unavailable/).waitFor();
	await page.evaluate(() => { window.resultLab.failEarlier = false; });
	await pull(page, "results");
	await oldFile.waitFor();
	await previous.getByRole("button", { name: "Hide evidence" }).waitFor();
	assert.equal(await page.evaluate(() => window.resultLab.writes.length), 0);

	// Restore an expanded earlier card before the queue is available.
	await page.evaluate(() => sessionStorage.setItem("cancelled", "true"));
	await page.reload();
	await oldFile.waitFor();
	assert.equal(await previous.getByRole("alert").count(), 0);
	await page.evaluate(() => window.releaseQueue());
	const oldProposal = previous.getByRole("button", { name: /Tune map contrast/ });
	await oldProposal.waitFor();
	await oldFile.waitFor();
	await button("More").click();
	assert.match(await button(/View queue item/).innerText(), /Cancelled$/);
	await back();
	assert.match(await oldProposal.innerText(), /Cancelled$/);
	assert.equal(await previous.getByRole("alert").count(), 0);
	// Open a delivered lead file, then select its unversioned Task files
	// entry while the exact same version is still visible alongside.
	await button(/trial.csv · v3/).click();
	await page.getByRole("region", { name: "Alongside" }).getByText(/Cedar Ridge/).waitFor();
	await button(/trial.csv.*Saved versions/).click();
	const report = page.getByRole("dialog", { name: /trial.csv.*Saved · v3/ });
	await report.getByText(/Cedar Ridge/).waitFor();
	await report.getByRole("button", { name: "File actions" }).click();
	await button(/^Saved versions/).click();
	assert.equal(await button(/^Version 3 /).getAttribute("aria-pressed"), "true");
	await back();
	console.log("Planning history, evidence, proposal, draft, resize, Back, conflict and lost receipts passed");
}
