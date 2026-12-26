import assert from "node:assert/strict";

export function changesHost() {
	const sessionId = "river-199";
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
	const checks = ["passed", "failed", "in_progress", "queued", "skipped", "cancelled"].map((status, i) =>
		({ name: ["Unit tests", "Layout", "Integration", "Accessibility", "Documentation", "Preview"][i], status }));
	const prs = [34, 35].map((number, i) => ({
		url: url + number, number, title: i ? "Route labels" : "Trail search filters", provider: "github", repo: "example/atlas",
		headSha: head, state: "open", sourceBranch: i ? "route-labels" : "trail-filters", targetBranch: i ? "trail-filters" : "main",
		ci: { state: "failing", checks }, ciObservedAt: at, reviewObservedAt: at, mergeability: { state: "blocked", reasons: [] },
		review: { decision: "approved", unresolvedThreadCount: 1, unresolvedBy: [] },
		threads: [{ id: "unresolved", path: "src/trails/filter.ts", line: 27, resolved: false,
			comments: [{ author: "Ari", id: "one", body: "How does the filter handle an empty list?" }] }],
	}));
	const run = { sessionId, prUrl: url + 34, createdAt: at, targetSha: head, harness: "codex", verdict: "approved", status: "complete" };
	const runs = [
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
		Object.assign(task, { status: "idle", activity: { state: "idle" }, branch: "trail-filters",
			displayName: "Trail search filters", prs: prs.map(p => ({ number: p.number, url: p.url, state: "open", ci: "failing", review: "approved" })) });
		const manifest = { sessionId, files, summary: { files: files.length, additions: 1500004, deletions: 3 }, truncated: true };
		let body;
		if (op === "listSessionPRs" && window.offlineProvider) {
			reply({ status: 503, body: { code: "SCM_UNAVAILABLE" } });
			return true;
		}
		if (op === "listSessionPRs") body = { sessionId, prs, linkedPrs: [] };
		else if (op === "getPRStack") body = { stack: { number: 12, baseBranch: "main", open: true,
			layers: prs.map(p => ({ ...p, headBranch: p.sourceBranch })) } };
		else if (op === "getSessionWorkspaceManifest") body = { ...manifest, workspaceVersion: "workspace", truncated: false };
		else if (op === "getSessionWorkspaceCommitSelection") {
			const pr = prs.find(p => p.number === args.prNumber && p.url === args.sourceUrl);
			body = { ...manifest, combinable: true, tipSha: pr.headSha, baseSha: base };
		} else if (op === "getSessionWorkspaceFile") {
			const file = files.find(f => f.path === args.path);
			if (args.path === "missing.ts") { reply({ status: 404, body: { code: "FILE_UNAVAILABLE" } }); return true; }
			const large = file.status === "renamed";
			const diff = large ? "@@ -0,0 +1,5000 @@\n" + Array.from({ length: 5000 }, (_, i) => "+Route " + (i + 1)).join("\n") :
				file.binary ? "" : file.status === "deleted" ? "@@ -1,2 +0,0 @@\n-old\n-code" :
				"@@ -26,3 +26,5 @@ routes\n  const hits = trails.filter(trail => {\n-   return matches(trail, query)\n+   return matches(trail, query)\n+     && trail.km <= maxDistance\n+     && allowed.has(trail.difficulty)\n  })" +
				(args.expectedTipSha === next ? "\n+new revision" : "");
			body = { ...file, sessionId, diff: !args.prNumber && window.edited ? diff.replace("maxDistance", "limitInMile") : diff, diffTruncated: large, size: 234, historical: !!args.prNumber,
				compareBaseSha: args.expectedBaseSha, fileFingerprint: args.expectedTipSha || (window.edited ? "edit" : "work") };
		} else if (op === "listReviews") body = { runs, reviews: [] };
		else if (op === "getSessionConversation") body = { sessionId, controller: "ready", mode: "chat", conversationId: "field",
			activities: [], turns: [], messages: [{ kind: "message", role: "assistant", id: "response", sequence: 1, revision: 1,
				text: "Both filters are in place. I opened the pull request and sent it for review." }] };
		else if (op === "openPullRequest") { window.pageArgs = args; body = {}; }
		else return false;
		reply({ status: 200, body });
		return true;
	};
}

export async function checkChanges({ page, button, before, capture, back, cover, unfold }) {
	const editor = page.getByRole("textbox", { name: "Message", exact: true });
	const diff = page.getByRole("region", { name: "Unified diff" });
	const choose = button(/Choose changed file/);
	const source = button(/Choose comparison and inspect PR details/);
	await button(/River Atlas/).press("Enter");
	await button(/Trail search filters/).press("Enter");
	await button("Chat").click();
	await editor.fill("Please check the limit.");
	await button("Changes").click();
	if (before) {
		await capture("before-changes-cover");
		await unfold();
		await capture("before-changes-expanded");
		return;
	}
	await diff.waitFor();
	await capture("changes-cover");
	await unfold();
	await button("Beside chat").click();
	await editor.waitFor();
	assert.equal(await editor.inputValue(), "Please check the limit.");
	await capture("changes-expanded");
	await editor.focus();
	await editor.press("Shift+ArrowLeft");
	await cover();
	await page.waitForFunction(() => !document.querySelector(".dual"));
	await button("Send message").waitFor();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 22, 23]);
	await back();
	await unfold();
	await diff.waitFor();
	await button("Checks").press("Enter");
	await page.getByText("in progress").waitFor();
	await page.getByText("cancelled").waitFor();
	await capture("changes-checks");
	await button("Reviews").click();
	await page.getByText(/Supporting · claude-code/).waitFor();
	await page.getByText("Delivered to lead").waitFor();
	await page.getByText(/Unresolved · src/).waitFor();
	await capture("changes-reviews");
	await button("Files").click();
	await source.click();
	await capture("changes-stack");
	await button(/2. #35/).click();
	await page.getByText("#35 · Route labels").waitFor();
	await source.click();
	await button(/1. #34/).click();
	await source.click();
	await button(/Open #34 outside/).click();
	assert.deepEqual(await page.evaluate(() => window.pageArgs), { url: "https://github.com/example/atlas/pull/34" });
	await back();
	await choose.click();
	await button(/map.png/).press("Enter");
	await page.getByText(/Binary image/).waitFor();
	await choose.click();
	await button(/missing.ts/).click();
	await button("Retry patch").waitFor();
	await choose.click();
	await button(/old.ts/).click();
	await diff.getByText("old", { exact: true }).waitFor();
	await choose.click();
	await button("Next").click();
	await button(/src\/area40.ts/).click();
	await page.getByText(/Diff truncated/).waitFor();
	await button("Next").click();
	await diff.getByText("Route 120", { exact: true }).waitFor();
	await button("Full screen").click();
	await diff.evaluate(el => { el.scrollTop = 580; });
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
	await page.evaluate(() => window.advance());
	await page.getByText(/New PR revision available/).waitFor();
	assert.equal(await diff.getByText("new revision").count(), 0);
	await capture("changes-new-head");
	await diff.getByText(/trail.km/).evaluate(el => {
		const node = el.firstChild;
		window.getSelection().setBaseAndExtent(node, node.textContent.indexOf("trail"), node, node.length);
	});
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
	await page.keyboard.press("Escape");
	await source.click();
	await button(/Task workspace/).click();
	await diff.waitFor();
	await page.evaluate(() => window.editWorkspace());
	await button("Refresh file").waitFor();
	await diff.getByText(/maxDistance/).waitFor();
	await button("Refresh file").click();
	await diff.getByText(/limitInMile/).waitFor();
	await page.evaluate(() => { window.offlineProvider = true; });
	await button("Refresh").last().click();
	await page.getByText(/Couldn’t load pull requests/).waitFor();
	await diff.getByText(/limitInMile/).waitFor();
	const allowed = ["listProjects", "listSessions", "listTaskGroups", "getSession", "listTaskAgents", "getSessionConversation",
		"getProjectWorkQueue", "getTaskWorkflow", "listSessionPRs", "getPRStack", "getSessionWorkspaceManifest",
		"getSessionWorkspaceCommitSelection", "getSessionWorkspaceFile", "listReviews", "openPullRequest"];
	assert.deepEqual(await page.evaluate(ops => window.observed.filter(op => !ops.includes(op)), allowed), []);
}
