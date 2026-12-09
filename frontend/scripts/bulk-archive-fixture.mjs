import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";

// Disposable HTTP/SSE fixture: no daemon storage, harness or worktree is touched.
export function bulkArchiveFixture() {
	const at = "2026-12-09T03:55:00Z";
	const rows = Array.from({ length: 25 }, (_, i) => ({
		id: `archive-${i}`, displayName: `Completed task ${i + 1}`, projectId: "smoke-project",
		harness: "codex", kind: "worker", mode: "chat", status: "idle", statusReadiness: "ready",
		taskLifecycle: "completed", activity: { state: "idle" }, createdAt: at, updatedAt: at,
		prs: [], artifactFiles: [],
	}));
	const streams = new Set();
	const responses = [];
	const reads = [];
	return {
		rows, responses, reads,
		async handle(req, res, path, send) {
			if (path === "/api/v1/events") {
				res.writeHead(200, { "content-type": "text/event-stream" });
				res.write("event: cursor\ndata: 0\n\n");
				streams.add(res);
				req.on("close", () => streams.delete(res));
				return true;
			}
			if (req.method === "GET" && path === "/api/v1/sessions") {
				reads.push(performance.now());
				const snapshot = structuredClone(rows);
				await new Promise((resolve) => setTimeout(resolve, 750));
				send({ sessions: snapshot });
				return true;
			}
			const match = path.match(/^\/api\/v1\/sessions\/(archive-\d+)\/archive-completed$/);
			if (req.method === "POST" && match) {
				let body = "";
				for await (const chunk of req) body += chunk;
				assert.equal(JSON.parse(body).projectId, "smoke-project");
				const row = rows.find(({ id }) => id === match[1]);
				assert.equal(row.taskLifecycle, "completed");
				await new Promise((resolve) => setTimeout(resolve, 14));
				Object.assign(row, { taskLifecycle: "archived", isTerminated: true });
				for (const stream of streams) stream.write(`event: session_updated\ndata: ${JSON.stringify({ type: "session_updated", sessionId: row.id, payload: { isTerminated: true } })}\n\n`);
				responses.push(performance.now());
				send({ ok: true });
				return true;
			}
			return false;
		},
	};
}

export async function verifyBulkArchive({ page, expect, evidence, fixture, baseline }) {
	await page.evaluate(() => { window.location.hash = "/host/smoke-asb/project/smoke-project"; });
	await expect(page.getByTestId("board")).toBeVisible();
	await page.getByRole("button", { name: "Completed task actions in Smoke project on ASB smoke" }).click();
	await page.getByRole("menuitem", { name: "Archive all completed tasks" }).click();
	const dialog = page.getByRole("dialog", { name: "Archive all completed tasks?" });
	await expect(dialog).toContainText("Archive 25 completed tasks");
	await page.screenshot({ path: join(evidence, "bulk-archive-confirm.png") });
	const start = performance.now();
	await dialog.getByRole("button", { name: "Archive all completed tasks", exact: true }).click();
	await expect(dialog).toBeHidden({ timeout: 90_000 });
	const end = performance.now();
	assert.equal(fixture.responses.length, 25);
	assert.ok(fixture.rows.every((row) => row.isTerminated));
	const result = {
		baseline, tasks: 25, archiveDelayMs: 14, listDelayMs: 750,
		firstToLastArchiveMs: Math.round(fixture.responses.at(-1) - fixture.responses[0]),
		clickThroughReconciliationMs: Math.round(end - start),
		sessionListRequestsDuringBatch: fixture.reads.filter((at) => at >= start && at <= end).length,
		sessionListRequestsBetweenArchiveResponses: fixture.reads.filter((at) => at >= fixture.responses[0] && at <= fixture.responses.at(-1)).length,
	};
	if (!baseline) assert.ok(result.sessionListRequestsDuringBatch <= 4, JSON.stringify(result));
	await writeFile(join(evidence, "bulk-archive-results.json"), JSON.stringify(result, null, 2));
	await page.screenshot({ path: join(evidence, "bulk-archive-complete.png") });
	console.log(JSON.stringify(result));
}
