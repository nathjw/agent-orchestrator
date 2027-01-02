import { pull, touchDriver } from "./pull.mjs";
import { checkHeaderProgress, checkJump, drawer, reach, settle } from "./screen-space.mjs";
import { readerLayout } from "./reader-layout.mjs";
import assert from "node:assert/strict";

export function changesHost(sessionId = "river-199") {
	const url = "https://github.com/example/atlas/pull/";
	const base = "a".repeat(40);
	const head = "4a7cd623".repeat(5);
	const next = "7e9812ef".repeat(5);
	const old = "26f93ace".repeat(5);
	const at = "2026-11-01T08:00:00Z";
	const files = [
		{ path: "src/trails/filter.ts", status: "modified", additions: 3, deletions: 1 },
		{ path: "map.png", status: "added", binary: true, additions: 0, deletions: 0 },
		{ path: "old.ts", status: "deleted", additions: 0, deletions: 2 },
		{ path: "missing.ts", status: "modified", additions: 1, deletions: 0 },
		...Array.from({ length: 300 }, (_, i) => ({ path: "src/area" + i + ".ts", status: "renamed",
			previousPath: "src/path" + i + ".ts", additions: 5000, deletions: 0 })),
	];
	for (const file of files) file.fileFingerprint = "c".repeat(64);
	window.saves = [];
	window.aoDownloads = { postMessage(raw) {
		const { id, handle, op, source } = JSON.parse(raw);
		if (op === "cancel") return;
		window.saves.push(source);
		window.saved = (status, name) => this.onmessage?.({ data: JSON.stringify({ v: 1, id, handle, status, name }) });
	} };
	const checks = ["passed", "failed", "in_progress", "queued", "skipped", "cancelled"].map((status, i) =>
		({ name: ["Unit tests", "Layout", "Integration", "Accessibility", "Documentation", "Preview"][i], status }));
	const question = "How does the filter handle an empty list?";
	const commentUrl = url + "34#discussion_r1";
	const merged = !!sessionStorage.merged;
	const prs = (merged ? [34] : [34, 35]).map((number, i) => ({
		url: url + number, number, title: i ? "Route labels" : "Trail search filters", provider: "github", repo: "example/atlas",
		headSha: head, state: merged ? "merged" : "open", createdAt: at, stateChangedAt: merged ? "2026-11-03T08:00:00Z" : undefined,
		changedFiles: files.length, additions: 1500004, deletions: 3,
		sourceBranch: i ? "route-labels" : "trail-filters", targetBranch: i ? "trail-filters" : "main",
		ci: { state: "failing", checks }, ciObservedAt: at, reviewObservedAt: at, mergeability: { state: "blocked", reasons: [] },
		review: { decision: "approved", unresolvedThreadCount: 1, unresolvedBy: [{ reviewerId: "Ari", count: 2, links: [
			{ url: commentUrl, file: "src/trails/filter.ts", line: 27, body: question },
			{ file: "legacy.ts", line: 4, body: "Keep older trails searchable." },
		] }] },
		threads: [{ id: "unresolved", path: "src/trails/filter.ts", line: 27, resolved: false,
			comments: [{ author: "Ari", id: "one", url: commentUrl, body: question }] },
			{ id: "resolved", path: "old.ts", line: 2, resolved: true,
				comments: [{ author: "Ari", id: "two", body: "Remove unused label." }] }],
	}));
	const run = { sessionId, prUrl: url + 34, createdAt: at, targetSha: head, harness: "codex", verdict: "approved", status: "complete" };
	const runs = [
		{ sessionId, prUrl: url + 34, targetSha: head, id: "cancelled", status: "cancelled", harness: "codex", createdAt: "2026-11-03T08:00:00Z" },
		{ ...run, id: "first", targetSha: old, verdict: "changes_requested", status: "delivered", githubReviewId: "1",
			deliveredAt: at, body: "Include trails exactly at the distance limit." },
		{ ...run, id: "second", batchId: "batch", githubReviewId: "2", createdAt: "2026-11-02T08:00:00Z", body: "Boundary case covered." },
		{ ...run, id: "report", harness: "claude-code", parentRunId: "second", body: "Distance tests passed." },
	];
	window.observed = JSON.parse(sessionStorage.getItem("observed") || "[]");
	if (sessionStorage.getItem("advanced")) prs[0].headSha = next;
	window.advance = () => { sessionStorage.setItem("advanced", "yes"); prs[0].headSha = next; window.change(); };
	window.editWorkspace = () => { window.edited = true; window.change(); };
	window.changesReply = (op, args, tasks, reply) => {
		window.observed.push(op);
		sessionStorage.setItem("observed", JSON.stringify(window.observed));
		const task = tasks.find(t => t.id === sessionId);
		Object.assign(task, { autoReviewEnabled: !sessionStorage.reviewOff, status: "idle", activity: { state: "idle" }, branch: "trail-filters",
			taskLifecycle: merged ? "completed" : "open", taskGroupId: undefined, interactionState: window.readOnly ? "blocked" : "available",
			displayName: "Trail search filters", prs: prs.map(p => ({ number: p.number, url: p.url, state: p.state, ci: "failing", review: "approved" })) });
		const manifest = { sessionId, files, summary: { files: files.length, additions: 1500004, deletions: 3 }, truncated: true };
		let body;
		if (op === "listSessionPRs" && window.offlineProvider) {
			reply({ status: 503, body: { code: "SCM_UNAVAILABLE" } });
			return true;
		}
		if (op === "getInbox") body = { hasMore: false, entries: args.view === "attention" ? [] : [
			{ kind: "ci_failing", ref: prs[0].url, project: task.projectId, task: sessionId, agent: sessionId, created: at, agentCreated: at,
				title: prs[0].title, prUrl: prs[0].url, number: 34, updated: prs[0].headSha === next ? "2026-11-03T08:00:00Z" : at },
		] };
		else if (op === "listSessionPRs") body = { sessionId, prs, linkedPrs: [] };
		else if (op === "getPRStack") body = { stack: { number: 12, baseBranch: "main", open: true,
			layers: prs.map(p => ({ ...p, headBranch: p.sourceBranch })) } };
		else if (op === "getSessionWorkspaceManifest") body = { ...manifest, workspaceVersion: "d".repeat(64), compareBaseSha: base, truncated: false };
		else if (op === "getSessionWorkspaceCommitSelection") {
			const pr = prs.find(p => p.number === args.prNumber && p.url === args.sourceUrl);
			body = { ...manifest, combinable: true, tipSha: pr.headSha, baseSha: base };
		} else if (op === "getSessionWorkspaceFile") {
			const file = files.find(f => f.path === args.path);
			if (args.path === "missing.ts") { reply({ status: 404, body: { code: "FILE_UNAVAILABLE" } }); return true; }
			const large = file.status === "renamed";
			const diff = large ? "@@ -0,0 +1,5000 @@\n" + Array.from({ length: 5000 }, (_, i) => "+Route " + (i + 1)).join("\n") :
				file.binary ? "" : file.status === "deleted" ? "@@ -1,60 +0,0 @@\n-old\n-" + "code".repeat(80) + "\n-row".repeat(58) :
				"@@ -26,3 +26,5 @@ routes\n  const hits = trails.filter(trail => {\n-   return matches(trail, query)\n+   return matches(trail, query)\n+     && trail.km <= maxDistance\n+     && allowed.has(trail.difficulty)\n  })" +
				(args.expectedTipSha === next ? "\n+new revision" : "");
			body = { ...file, sessionId, diff: !args.prNumber && window.edited ? diff.replace("maxDistance", "limitInMile") : diff, diffTruncated: large, size: 234, historical: !!args.prNumber,
				deleted: file.status === "deleted", compareBaseSha: args.expectedBaseSha || base,
				fileFingerprint: args.expectedTipSha?.padEnd(64, "0") || (window.edited ? "e" : "f").repeat(64) };
		} else if (op === "listReviews") body = { runs, reviews: [{ prUrl: url + 34, targetSha: head, status: "needs_review" }] };
		else if (op === "listSessionConversationConfigOptions" && args.sessionId === sessionId) body = { options: [], approvalPolicy: {
			sessionId, harness: task.harness, conversationId: "field", providerBusy: !!window.busy,
			revision: "c".repeat(64), approvalMode: "auto", approvalModes: ["accept-edits", "auto", "bypass-permissions"],
		} };
		else if (op === "getSessionConversation") body = { sessionId, controller: window.busy ? "busy" : "ready", mode: "chat", conversationId: "field",
			activities: window.companionSteps ? [2, 3].map(sequence => ({
				kind: "activity", id: "work" + sequence, activityKind: "command", sequence, summary: "Inspect trail " + sequence,
				status: "completed", detail: { output: "Pass\n".repeat(180), outputBytes: 65703 },
			})) : [], capabilities: ["steer"], turns: window.busy ? [{ id: "live", state: "running", requestedAt: at }] : [],
			messages: [{ kind: "message", role: "assistant", id: "response", sequence: 1, revision: 1,
				text: (window.busy ? "The search matches the selected trail and season. ".repeat(50) + "\n\n" : "") +
					"Both filters are in place. I opened the pull request and sent it for review. [Field report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)" }] };
		else if (op === "applyTaskCommand") {
			window.holdWrite = args;
			reply({ status: 504, body: {} });
			return true;
		} else if (op === "getTaskWorkflow" && window.failCheck) {
			reply({ status: 503, body: {} });
			return true;
		} else if (op === "getTaskWorkflow") body = { task: { taskId: sessionId, revision: 1, epoch: 1, lifecycle: task.taskLifecycle } };
		else if (op === "getTaskCostLimit") body = { taskId: sessionId, revision: 1, reached: false, stopPending: false };
		else if (op === "getTaskAutoMerge") body = { taskId: sessionId, enabled: false, revision: 0, owner: "task", state: "off", reason: "" };
		else if (op === "setSessionAutoReview") {
			sessionStorage.reviewOff = "1";
			window.reviewWrite = args;
			body = { session: { ...task, autoReviewEnabled: false } };
		}
		else if (op === "openPullRequest") { window.pageArgs = args; body = {}; }
		else return false;
		reply({ status: 200, body });
		return true;
	};
}

export async function checkChanges({ page, button, before, capture, back, cover, unfold, metrics }) {
	const editor = page.getByRole("textbox", { name: /^Message / });
	const diff = page.getByRole("region", { name: "Unified diff" });
	const download = button("Download · filter.ts");
	const choose = button(/Choose changed file/);
	const source = button(/Choose comparison/);
	const firstFile = page.locator(".changed-row").first();
	const fileReads = () => page.evaluate(() => window.observed.filter(op => op === "getSessionWorkspaceFile").length);
	await button(/River Atlas/).press("Enter");
	if (!before) {
		await drawer(button);
		await button(/^Inbox/).click();
		await button(/^Choose view/).click();
		await button(/^Activity/).click();
		const checks = button(/Checks failing/);
		await checks.click();
		await page.getByText("in progress").waitFor();
		await button("More").tap();
		await button("Task settings").tap();
		await page.getByRole("switch", { name: "Auto Review", checked: true }).tap();
		await page.getByRole("switch", { name: "Auto Review", checked: false }).waitFor();
		assert.deepEqual(await page.evaluate(() => window.reviewWrite), { sessionId: "river-199", enabled: false });
		await back();
		await button("Comparison details").tap();
		await page.getByText("Auto Review · Off").waitFor();
		await back();
		await button("More").tap();
		await button("Copy task reference").tap();
		assert.match(await page.getByLabel(/Reference · select/).inputValue(), /Changes .*34 .*Checks/);
		await back();
		await button("Reviews").click();
		await source.click();
		await button(/2. #35/).click();
		await button(/Choose comparison.*#35 · Route labels/).waitFor();
		await button("Reviews").click();
		await page.reload();
		await button(/Choose comparison.*#35 · Route labels/).waitFor();
		assert.equal(await button("Reviews").getAttribute("aria-pressed"), "true");
		await back();
		await checks.click();
		await source.waitFor();
		assert.match(await source.getAttribute("aria-label"), /#34/);
		assert.equal(await button("Checks").getAttribute("aria-pressed"), "true");
		await page.getByText("in progress").waitFor();
		await page.evaluate(() => window.advance());
		await page.getByText(/New PR revision available/).waitFor();
		await page.reload();
		await button(/Load 7e9812ef/).waitFor();
		assert.match(await source.getAttribute("aria-label"), /4a7cd623/);
		await back();
		await checks.click();
		await source.waitFor();
		assert.match(await source.getAttribute("aria-label"), /7e9812ef/);
		await page.getByText("in progress").waitFor();
		await back();
		await drawer(button);
		await button("Tasks").click();
		await page.evaluate(() => { sessionStorage.removeItem("advanced"); sessionStorage.merged = "yes"; });
		await page.reload();
		const completed = button(/Trail search filters/);
		await completed.waitFor();
		await page.evaluate(() => window.holdNext("listSessionPRs"));
		await completed.tap();
		await checkHeaderProgress(page, "Loading pull request");
		await capture("loading-overview");
		assert.equal(await page.locator(".header-progress, .primary .chat-lattice").count(), 1);
		await page.evaluate(() => window.held.get("listSessionPRs")());
		await page.getByRole("heading", { name: "PR #34 merged" }).waitFor();
		await page.getByText(/Into main/).waitFor();
		assert.equal(await page.locator(".run-timeline details").count(), 3);
		await settle(page);
		await capture("completed-phone");
		await unfold();
		await button("Open Overview view").waitFor();
		await capture("completed-wide");
		await button("View changed files for PR #34").tap();
		await diff.waitFor();
		assert.equal(await button("Files").getAttribute("aria-pressed"), "true");
		await button("Checks").tap();
		await page.getByText(/Recorded snapshot · PR merged/).waitFor();
		await page.getByText(/In progress at last update/).waitFor();
		await capture("completed-checks");
		await back();
		await cover();
		await back();
		await page.evaluate(() => sessionStorage.removeItem("merged"));
		await page.reload();
	}
	await button(/Trail search filters/).press("Enter");
	await page.getByRole("region", { name: "Conversation" }).getByText(/Both filters are in place/).waitFor();
	await editor.fill("Please check the limit.");
	if (!before) {
		await button(/^Choose view/).tap();
		await button("Overview").tap();
		await button("View changed files for PR #34").waitFor();
		await settle(page);
		assert.equal(await page.locator(".task-rail").count(), 0);
		await capture("task-overview-phone");
		await unfold();
		await button("Open Overview view").waitFor();
		assert.equal(await button(/^Choose view/).count(), 0);
		await capture("task-overview-wide");
		await button("Checks").tap();
		await page.getByText("in progress").waitFor();
		assert.match(await source.getAttribute("aria-label"), /#34/);
		await back();
		await button("View changed files for PR #34").waitFor();
		await cover();
		await back();
		assert.equal(await editor.inputValue(), "Please check the limit.");
	}
	await button(/^Choose view/).click();
	const priorReads = !before && await fileReads();
	await button("Changes").click();
	if (!before) {
		await firstFile.waitFor();
		assert.equal(await diff.count(), 0);
		assert.equal(await fileReads(), priorReads);
		await capture("file-list");
		await firstFile.tap();
		await diff.waitFor();
		await button("Next file").tap();
		await page.getByText(/Binary image/).waitFor();
		await button("Previous file").tap();
		await download.waitFor();
		await back();
		await firstFile.tap();
	}
	await diff.waitFor();
	const lastSave = () => page.evaluate(() => window.saves.at(-1));
	const cancelSave = () => page.evaluate(() => window.saved("CANCELLED"));
	async function versions(pr) {
		for (const [theme, scale] of [["dark", 1], ["light", 1], ["dark", 1.5]]) {
			for (const [width, height] of [[351, 758], [692, 716]]) {
				await page.setViewportSize({ width, height });
				await page.evaluate(({ theme, scale }) => {
					document.documentElement.dataset.theme = theme;
					window.aoWindow = { scale, ime: false };
					window.dispatchEvent(new Event("ao-window"));
				}, { theme, scale });
				await settle(page);
				if (scale > 1) {
					await diff.evaluate(el => { el.scrollTop = el.scrollHeight; });
					await settle(page);
				}
				const id = [before ? "before" : "after", pr ? "pr" : "workspace", theme, scale, width].join("-");
				await capture(id);
				if (before) continue;
				await reach(download, button("Quote diff in Chat"));
				await download.tap();
				const after = button(pr ? /Download PR version.*4a7cd623/ : /Download working file/);
				const base = button(/Download base version.*aaaaaaaa/);
				await reach(after, base, button("Close filter.ts"));
				await capture(id + "-versions");
				await back();
			}
		}
		await metrics(false);
	}
	await versions(true);
	await source.click();
	await button(/Task workspace/).click();
	if (!before) await firstFile.tap();
	await diff.waitFor();
	await versions(false);
	await source.click();
	await button(before ? /#34 · Trail search filters/ : /PR #34/).click();
	await diff.waitFor();
	assert.equal(await lastSave(), undefined);
	if (!before) {
		await page.evaluate(() => { window.readOnly = true; window.change(); });
		await page.getByText(/Lead Chat unavailable/).waitFor();
		await download.tap();
		await button(/Download PR version/).tap();
		assert.equal((await lastSave()).side, "after");
		await cancelSave();
		await page.evaluate(() => { window.readOnly = false; window.change(); });
		await button("Quote diff in Chat").waitFor();
	}
	await readerLayout({ page, before, capture }, "patch", diff);
	if (!before) {
		assert.match(await choose.getAttribute("aria-label"), /1 of 304.*File list truncated by host/);
	}
	await cover();
	if (before) {
		await capture("before-changes-cover");
		await unfold();
		await capture("before-changes-expanded");
	}
	await diff.waitFor();
	await capture("changes-cover");
	await unfold();
	await page.evaluate(() => { window.busy = true; });
	if (!await button("Beside chat").isVisible()) await button("More").click();
	await button("Beside chat").click();
	await editor.waitFor();
	assert.equal(await editor.inputValue(), "Please check the limit.");
	await capture("changes-expanded");
	await page.setViewportSize({ width: 692, height: 716 });
	await metrics(false);
	await capture((before ? "before" : "after") + "-pair");
	if (!before) {
		await download.tap();
		await button(/Download base version/).tap();
		assert.equal((await lastSave()).expectedBaseSha, "a".repeat(40));
		await page.evaluate(() => window.saved("SAVED", "filter.ts"));
		await page.getByText("Base · aaaaaaaaa").waitFor();
		await button("Dismiss download status").tap();
		assert.equal(await editor.inputValue(), "Please check the limit.");
		const conversation = page.locator(".companion").getByRole("region", { name: "Conversation" });
		await checkJump(page, conversation, button);
		await page.evaluate(() => { window.companionSteps = true; window.burstEvents(); });
		const group = conversation.getByRole("button", { name: /^2 steps/ });
		await group.tap();
		await button(/^Inspect trail 2/).tap();
		await button(/65,703 bytes on host/).tap();
		await conversation.locator(".step-body pre").evaluate(el => el.scrollIntoView({ block: "center" }));
		await settle(page);
		await reach(group);
		assert.ok(Math.abs((await conversation.boundingBox()).y - (await group.boundingBox()).y) < 1);
		await capture("companion-steps");
		await group.tap();
		await reach(group);
		assert.equal(await group.getAttribute("aria-expanded"), "false");
		await page.evaluate(() => { window.companionSteps = false; window.burstEvents(); });
		await group.waitFor({ state: "detached" });
	}
	await unfold();
	await button("Field report").click();
	await page.getByText(/Revision 3/).waitFor();
	await page.getByRole("dialog", { name: before ? /File preview|Field report.md/ : /Field report.md/ }).waitFor();
	if (!before) {
		const reads = () => page.evaluate(() => window.calls.filter(op => op === "previewVersion"));
		const opened = await reads();
		for (const resize of [cover, unfold, cover]) {
			await resize();
			await metrics(false);
			const preview = page.getByRole("dialog", { name: /Field report.md/ });
			assert.ok(await preview.isVisible());
			assert.equal(await preview.getByText(/Offline/).count(), 0);
		}
		assert.deepEqual(await reads(), opened);
		await button("File actions").click();
		await back();
		await back();
		await choose.click();
		await page.getByRole("searchbox", { name: "Find changed file" }).waitFor();
		await firstFile.tap();
		await unfold();
		await editor.waitFor();
	} else await back();
	await page.getByText(/Revision 3/).waitFor({ state: "hidden" });
	assert.ok(await editor.isVisible() && await diff.isVisible());
	assert.equal(await editor.inputValue(), "Please check the limit.");
	await editor.focus();
	await editor.press("Shift+ArrowLeft");
	const selection = () => editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]);
	await page.setViewportSize({ width: 360, height: 275 });
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await page.waitForFunction(() => !document.querySelector(".dual") && document.querySelector(".ime"));
	await button("Queue message").waitFor();
	await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
	await capture((before ? "before" : "after") + "-companion-keyboard");
	if (before) return;
	for (const control of [editor, button("Queue message")]) {
		const bounds = await control.evaluate(el => {
			const box = el.getBoundingClientRect(), pane = el.closest(".reply").getBoundingClientRect();
			return { height: box.height, above: box.top - Math.max(0, pane.top), below: Math.min(innerHeight, pane.bottom) - box.bottom };
		});
		assert.ok(bounds.height >= 48 && bounds.above >= 0 && bounds.below >= 0, JSON.stringify(bounds));
	}
	assert.deepEqual(await selection(), [true, 22, 23]);
	await button("More").click();
	await button("Interrupt response").waitFor();
	await button(/Approval policy.*Auto-approve/).waitFor();
	assert.equal(await button("Steer current turn").count(), 0);
	await back();
	await editor.focus();
	await metrics(false);
	await cover();
	await button("Back to evidence").waitFor();
	// While the Activity is gone the host completes the turn and advances the PR.
	await page.evaluate(() => sessionStorage.setItem("advanced", "yes"));
	await page.reload();
	await button("Send message").waitFor();
	assert.equal(await editor.inputValue(), "Please check the limit.");
	assert.deepEqual(await selection(), [false, 22, 23]);
	await capture("reply-recreated");
	await back();
	await diff.waitFor();
	await button(/Load 7e9812ef/).waitFor();
	await download.waitFor();
	assert.match(await source.getAttribute("aria-label"), /4a7cd623/);
	await page.evaluate(() => sessionStorage.removeItem("advanced"));
	await page.reload();
	await diff.waitFor();
	assert.equal(await editor.isVisible(), false);
	await unfold();
	// Closing a focused companion may remove it without a blur target.
	await editor.focus();
	await page.keyboard.press("Escape");
	await button("More").click();
	await button("Beside chat").waitFor();
	await back();
	assert.equal(await editor.isVisible(), false);
	await cover();
	await page.waitForFunction(() => !document.querySelector(".dual"));
	await back();
	await firstFile.waitFor();
	await back();
	await editor.waitFor();
	assert.equal(await diff.isVisible(), false);
	assert.equal(await editor.inputValue(), "Please check the limit.");
	await capture("chat-after-split-dismissal");
	await button(/^Choose view/).click();
	await button("Changes").click();
	await unfold();
	await firstFile.tap();
	await diff.waitFor();
	await button("Checks").press("Enter");
	await page.getByText("in progress").waitFor();
	await page.getByText("cancelled").waitFor();
	await capture("changes-checks");
	await button("Reviews").click();
	await page.locator(".review-finding").filter({ hasText: "Supporting" }).getByText("Distance tests passed.").waitFor();
	await page.getByText("Publication and delivery").click();
	await page.getByText("Delivered to lead").waitFor();
	await page.getByText("Delivery to lead unconfirmed").first().waitFor();
	await page.getByText(/Round 1 · Previous revision/).waitFor();
	await page.getByText(/Unresolved · src/).waitFor();
	await capture("changes-reviews");
	await page.getByText("Cancelled · Publication unconfirmed").waitFor();
	await page.getByText("AO review · needs review").waitFor();
	await page.getByText(/legacy.ts 4 · Keep older trails searchable/).waitFor();
	assert.equal(await page.getByText(/How does the filter handle an empty list/).count(), 1);
	await button("Files").click();
	await source.click();
	await capture("changes-stack");
	await button(/2. #35/).click();
	await button(/Choose comparison.*#35 · Route labels/).waitFor();
	await source.click();
	await button(/1. #34/).click();
	await button("Comparison details").click();
	await button(/Open #34 outside/).click();
	assert.deepEqual(await page.evaluate(() => window.pageArgs), { url: "https://github.com/example/atlas/pull/34" });
	await back();
	await choose.click();
	await button(/map.png/).press("Enter");
	await page.getByText(/Binary image/).waitFor();
	await button("Download PR version · map.png").tap();
	assert.equal((await lastSave()).side, "after");
	await cancelSave();
	await choose.click();
	await button(/missing.ts/).click();
	await button("Retry patch").waitFor();
	await choose.click();
	await button(/old.ts/).click();
	await diff.getByText("old", { exact: true }).waitFor();
	await button("Wrap lines").click();
	await button("Full screen").click();
	await button("Download base version · old.ts").click();
	assert.equal((await lastSave()).side, "before");
	await page.locator("dialog .download-notice").waitFor();
	await cancelSave();
	const patch = diff.locator(".patch");
	const loaded = await fileReads();
	const touch = await touchDriver(page);
	const { x, y } = await diff.boundingBox();
	async function drag(dx, dy) {
		await touch("Start", [x + 170, y + 65]);
		for (const n of [1, 2, 3, 4]) await touch("Move", [x + 170 + n * dx, y + 65 + n * dy]);
		await touch("End");
	}
	await diff.evaluate(el => { el.scrollTop = 320; });
	assert.ok(await diff.evaluate(el => el.scrollTop > 0));
	await drag(0, 25);
	await diff.evaluate(el => { el.scrollTop = 0; });
	await drag(-30, 0);
	assert.ok(await patch.evaluate(el => el.scrollLeft > 0));
	await patch.evaluate(el => {
		el.scrollLeft = 0;
		window.getSelection().selectAllChildren(el);
	});
	await drag(0, 25);
	await page.evaluate(() => window.getSelection().removeAllRanges());
	assert.equal(await fileReads(), loaded);
	await pull(page, "patch");
	assert.equal(await fileReads(), loaded + 1);
	await back();
	await choose.click();
	await button("Next files").click();
	await button(/src\/area40.ts/).waitFor();
	await page.getByRole("searchbox", { name: "Find changed file" }).fill("path40.ts");
	await button(/src\/area40.ts/).click();
	assert.match(await choose.getAttribute("aria-label"), /from src\/path40.ts · 45 of 304/);
	await page.getByText(/Diff truncated/).waitFor();
	await capture("renamed-patch");
	const renamed = button("Download · area40.ts");
	await renamed.scrollIntoViewIfNeeded();
	const offset = await diff.evaluate(el => el.scrollTop);
	await renamed.click();
	await button(/Download base version.*path40.ts/).click();
	assert.equal((await lastSave()).originalPath, "src/path40.ts");
	await cancelSave();
	assert.equal(await diff.evaluate(el => el.scrollTop), offset);
	await button("Next").click();
	await diff.getByText("Route 120", { exact: true }).waitFor();
	await button("Full screen").click();
	await diff.evaluate(el => new Promise(resolve => {
		el.addEventListener("scroll", () => resolve(), { once: true });
		el.scrollTop = 580;
	}));
	const anchor = () => diff.evaluate(el => [...el.querySelectorAll("[data-anchor]")].find(r =>
		r.getBoundingClientRect().bottom > el.getBoundingClientRect().top + 2)?.textContent);
	const saved = await anchor();
	await cover();
	await page.reload();
	await diff.waitFor();
	assert.equal(await anchor(), saved);
	await back();
	await button("Full screen").waitFor();
	await button("Reviews").click();
	await button("Files").click();
	await diff.waitFor();
	assert.equal(await anchor(), saved);
	await choose.click();
	await page.getByRole("searchbox", { name: "Find changed file" }).fill("filter");
	await button(/src\/trails\/filter.ts/).click();
	const stackReads = () => page.evaluate(() => window.observed.filter(op => op === "getPRStack").length);
	const previous = await stackReads();
	const reads = await page.evaluate(() => window.observed.filter(op => op === "getSessionWorkspaceCommitSelection").length);
	await page.evaluate(() => window.change());
	await page.waitForFunction(n => window.observed.filter(op => op === "getSessionWorkspaceCommitSelection").length > n, reads);
	assert.equal(await stackReads(), previous);
	await pull(page, "comparison");
	await page.waitForFunction(n => window.observed.filter(op => op === "getPRStack").length > n, previous);
	assert.equal(await stackReads(), previous + 1);
	await page.evaluate(() => window.advance());
	await page.getByText(/New PR revision available/).waitFor();
	assert.equal(await diff.getByText("new revision").count(), 0);
	await capture("changes-new-head");
	assert.equal(await stackReads(), previous + 1);
	await diff.getByText(/trail.km/).evaluate(el => {
		const node = el.firstChild;
		window.getSelection().setBaseAndExtent(node, node.textContent.indexOf("trail"), node, node.length);
	});
	await download.tap();
	await unfold();
	await button(/Download PR version.*4a7cd623/).tap();
	assert.deepEqual(await lastSave(), { kind: "change", projectId: "lab-0", sessionId: "river-199",
		createdAt: "2026-11-01T08:00:00Z", path: "src/trails/filter.ts", originalPath: "src/trails/filter.ts",
		side: "after", expectedFileFingerprint: "4a7cd623".repeat(5).padEnd(64, "0"), expectedEntryFingerprint: "c".repeat(64),
		expectedBaseSha: "a".repeat(40), expectedTipSha: "4a7cd623".repeat(5), prNumber: 34,
		sourceUrl: "https://github.com/example/atlas/pull/34" });
	await cover();
	await cancelSave();
	await button("Quote selection in Chat").click();
	const text = await editor.inputValue();
	assert.match(text, /^Please check the limit\.\n\nPR #34/);
	assert.match(text, /4a7cd623.*\nsrc\/trails\/filter.ts · new 28\n> \+trail.km <= maxDistance/);
	await editor.press("Control+Home");
	for (let i = 0; i < 3; i++) await editor.press("ArrowRight");
	for (let i = 0; i < 3; i++) await editor.press("Shift+ArrowRight");
	await unfold();
	await cover();
	await page.reload();
	await editor.waitFor();
	assert.equal(await editor.inputValue(), text);
	assert.deepEqual(await editor.evaluate(el => [el.selectionStart, el.selectionEnd]), [3, 6]);
	await back();
	await button(/Load 7e9812ef/).click();
	await diff.getByText("new revision").waitFor();
	await page.evaluate(() => { window.aoWindow = { scale: 1.5, ime: false }; window.dispatchEvent(new Event("ao-window")); });
	await button("Full screen").press("Enter");
	await diff.waitFor();
	assert.ok(await diff.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
	assert.ok(await diff.locator(".patch").evaluate(el => {
		el.scrollLeft = 60;
		return el.scrollLeft > 0 && document.documentElement.scrollWidth <= innerWidth;
	}));
	await page.keyboard.press("Escape");
	await source.click();
	await button(/Task workspace/).click();
	if (!await diff.isVisible()) await firstFile.tap();
	await diff.waitFor();
	await download.tap();
	await button(/Download working file/).tap();
	assert.equal((await lastSave()).workspaceVersion, "d".repeat(64));
	await page.evaluate(() => { window.editWorkspace(); window.saved("STALE"); });
	await page.getByText(/Complete file unavailable/).waitFor();
	await button("Dismiss download status").tap();
	await button("Refresh file").waitFor();
	assert.equal(await download.count(), 0);
	await diff.getByText(/maxDistance/).waitFor();
	await button("Refresh file").click();
	await diff.getByText(/limitInMile/).waitFor();
	// Simulate a cache eviction. Recreation returns the original workspace
	// contents from the fixture, so the selected file must report a change.
	await page.evaluate(() => {
		const view = JSON.parse(sessionStorage.getItem("view"));
		view.entries = view.entries.filter(([key]) => !key.includes('"fingerprint"'));
		sessionStorage.setItem("view", JSON.stringify(view));
	});
	await page.reload();
	await page.getByText(/Earlier content unavailable/).waitFor();
	await button("Refresh file").click();
	await diff.getByText(/maxDistance/).waitFor();
	await page.evaluate(() => { window.offlineProvider = true; });
	await pull(page, "comparison");
	await page.getByText(/Couldn’t load pull requests/).waitFor();
	await diff.getByText(/maxDistance/).waitFor();
	await unfold();
	await button("More").click();
	await button("Beside chat").click();
	await editor.waitFor();
	await button("Quote diff in Chat").click();
	await page.waitForFunction(() => document.querySelector(".reply textarea")?.value.includes("Workspace · ffffffff"));
	assert.ok(await diff.isVisible() && await editor.evaluate(el => el === document.activeElement));
	await page.waitForFunction(() => {
		const field = document.querySelector(".reply textarea");
		return field.selectionStart === field.value.length && field.scrollTop > 0;
	});
	await capture("paired-quote");
	await back();
	await diff.waitFor();
	assert.equal(await editor.isVisible(), false);
	assert.equal(await page.evaluate(() => window.observed.filter(op => op === "setSessionAutoReview").length), 1);
	// Only the foreground chat menu reads policy. Changes menus must leave it alone.
	assert.equal(await page.evaluate(() => window.observed.filter(op => op === "listSessionConversationConfigOptions").length), 1);
	await page.setViewportSize({ width: 351, height: 758 });
	await button("More").tap();
	await button("Reply in Chat").tap();
	await editor.waitFor();
	assert.equal(await diff.isVisible(), false);
	await button("More").tap();
	await button("Put on hold").tap();
	await page.getByRole("dialog", { name: "Put on hold?" }).waitFor();
	await reach(button("Cancel"), button("Put on hold"));
	await button("Cancel").tap();
	await editor.tap();
	assert.ok(await editor.evaluate(el => el === document.activeElement));
	assert.equal(await page.evaluate(() => window.observed.includes("applyTaskCommand")), false);
	const allowed = ["getTaskCostLimit", "getTaskAutoMerge", "setSessionAutoReview", "getInbox", "listSessionArtifactVersions", "previewVersion", "listProjects", "listSessions", "listTaskGroups", "getSession", "listTaskAgents", "getSessionConversation", "getSessionMemoryContext",
		"listSessionConversationConfigOptions",
		"getProjectWorkQueue", "getTaskWorkflow", "listSessionPRs", "getPRStack", "getSessionWorkspaceManifest",
		"getSessionWorkspaceCommitSelection", "getSessionWorkspaceFile", "listReviews", "openPullRequest"];
	assert.deepEqual(await page.evaluate(ops => window.observed.filter(op => !ops.includes(op)), allowed), []);

	// Companion Chat stays in front through dispatch and a lost hold receipt.
	await button("More").tap();
	await button("Put on hold").tap();
	await page.evaluate(() => window.holdNext("applyTaskCommand"));
	await page.getByRole("dialog", { name: "Put on hold?" }).getByRole("button", { name: "Put on hold", exact: true }).tap();
	await page.waitForFunction(() => window.held.has("applyTaskCommand"));
	assert.equal(await page.evaluate(() => window.holdWrite.command), "hold");
	await page.getByText("Waiting for the host…", { exact: true }).waitFor();
	await page.evaluate(() => window.held.get("applyTaskCommand")());
	const warning = page.getByText(/Request unconfirmed/);
	await warning.waitFor();
	const check = button("Check status");
	await reach(check);
	for (const [width, height] of [[692, 716], [351, 758]]) {
		await page.setViewportSize({ width, height });
		await settle(page);
		await reach(check);
	}
	await page.evaluate(() => window.failCheck = true);
	await check.tap();
	await page.getByText(/Couldn’t verify task state/).waitFor();
	await page.evaluate(() => { window.failCheck = false; window.holdNext("getTaskWorkflow"); });
	await check.tap();
	await page.waitForFunction(() => window.held.has("getTaskWorkflow"));
	await settle(page);
	assert.ok(await warning.isVisible());
	assert.ok(await check.isDisabled());
	await page.evaluate(() => window.held.get("getTaskWorkflow")());
	await warning.waitFor({ state: "hidden" });
	await button("More").tap();
	await button("Put on hold").waitFor();
	assert.ok(await button("Put on hold").isEnabled());
	await back();
	assert.equal(await page.evaluate(() => window.observed.filter(op => op === "applyTaskCommand").length), 1);
	assert.ok(await editor.isVisible());
}
