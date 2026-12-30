import { expect, it, vi } from "vitest";
import { parseUnifiedDiff } from "../../packages/shared/files/diff-parser";
import { changeDownloads, checkRows, diffPage, manifest, providerPage, prStatus, quoteDiff, readFile, rounds, same, unthreadedFindings,
	type FileDetail, type FileSummary, type PR, type Review } from "./changeModel";
import type { PairedClient } from "./client";

const source = { url: "https://github.com/example/atlas/pull/2", number: 2 };
const revision = { head: "b".repeat(40), base: "a".repeat(40) };
const pr = { ...source, provider: "github", headSha: revision.head, state: "open",
	ci: { state: "passing", checks: [{ name: "Unit", status: "passed" }] },
	review: { decision: "approved", unresolvedThreadCount: 0, hasUnresolvedHumanComments: false },
	mergeability: { state: "mergeable" } } as PR;

it("requires distinct host readiness and provider merge facts, including after a newer approval", () => {
	expect(prStatus(pr, false)).toBe("Open");
	expect(prStatus(pr, true)).toBe("Ready to merge");
	expect(prStatus({ ...pr, review: { ...pr.review, unresolvedThreadCount: undefined } }, true)).toBe("Open");
	expect(prStatus({ ...pr, state: "closed" }, true)).toBe("Closed without merge");
	expect(prStatus({ ...pr, state: "merged" }, false)).toBe("Merged");
	expect(prStatus({ ...pr, threads: [{ id: "old", resolved: false, comments: [] }] }, true)).toBe("Open");
	const mixed: PR = { ...pr, ci: { ...pr.ci, checks: [...pr.ci.checks, { name: "Docs", status: "queued" }],
		failingChecks: [{ name: "Build", status: "cancelled", conclusion: "cancelled" }] } };
	expect(checkRows(mixed).map(c => c.status)).toEqual(["passed", "queued", "cancelled"]);
	expect(prStatus(mixed, true)).toBe("Open");
});

it("keeps unmatched findings and only consumes each thread comment once without URLs", () => {
	const comment = { id: "old", author: "Ari", body: "Check this", isBot: false };
	const thread = { id: "one", path: "a.ts", line: 3, comments: [comment], resolved: true };
	const link = { file: "a.ts", line: 3, body: comment.body, autoInjectReview: false };
	const group = { reviewerId: "Ari", count: 1, links: [link] };
	const review = { ...pr.review, unresolvedBy: [group] };
	expect(unthreadedFindings({ ...pr, threads: [thread], review })).toEqual([group]);
	const threads = [{ ...thread, resolved: false }];
	expect(unthreadedFindings({ ...pr, threads, review })).toEqual([]);
	expect(unthreadedFindings({ ...pr, threads, review: { ...review,
		unresolvedBy: [{ ...group, count: 2, links: [link, link] }] } })).toEqual([group]);
});

it("correlates supporting reports across a multi-PR batch without moving them to another head", () => {
	const primary = { id: "one", batchId: "shared", targetSha: "head", prUrl: source.url, createdAt: "2026-10-01" } as Review;
	const sibling = { ...primary, id: "two", prUrl: "other" };
	const supporting = { ...primary, id: "three", parentRunId: sibling.id, batchId: "separate" };
	const older = { ...primary, id: "old", batchId: "prior", targetSha: "old", createdAt: "2026-08-01" };
	expect(rounds([older, sibling, primary, supporting, { ...supporting, targetSha: "old" }, { ...supporting, prUrl: "other" }],
		source.url)).toEqual([{ primary, supporting: [supporting] }, { primary: older, supporting: [] }]);
});

it("preserves actual hunk numbers, rename provenance and partial selected text without copying gutters", () => {
	const patch = "--- a/old\r\n+++ b/new\r\n@@ -9,2 +21,2 @@\r\n--- old\r\n+++ new\r\n tail\r\n@@ -50 +62 @@\r\n-extra";
	const { rows } = diffPage(patch, 0);
	expect(rows.map(r => [r.oldNo, r.newNo])).toEqual([[null, null], [9, null], [null, 21], [10, 22], [null, null], [50, null]]);
	expect(parseUnifiedDiff(patch).map(r => r.text)).toEqual(rows.map(r => r.text));
	const text = quoteDiff(rows, { first: 1, last: 2, start: 3, end: 5 },
		{ previousPath: "old", path: "new" } as FileDetail, source, revision);
	expect(text).toContain(revision.base + "…" + revision.head + "\nold → new · old 9, new 21\n> -old\n> +++ ne");
});

it("bounds the visible page and flags an oversized line", () => {
	const patch = "@@ -0,0 +1,50001 @@\n+" + "a".repeat(80000) + "\n" + "+ok\n".repeat(50000);
	expect(diffPage(patch, 0).clipped).toBe(true);
	const { rows, pages } = diffPage(patch, 416);
	expect(pages).toBe(417);
	expect(rows.at(-1)?.newNo).toBe(50001);
});

it("rejects missing pins and a mutable file returned for a pinned PR comparison", async () => {
	const read = vi.fn();
	const api = { read } as unknown as PairedClient;
	const signal = new AbortController().signal;
	read.mockResolvedValueOnce({ body: { sessionId: "task", combinable: true, files: [], summary: {}, tipSha: revision.head } });
	await expect(manifest(api, signal, "task", source)).rejects.toThrow();
	const data = { sessionId: "task", path: "a.ts", diff: "", fileFingerprint: "version", compareBaseSha: revision.base };
	for (const patch of [{ historical: false }, { historical: true, compareBaseSha: "other" }, { historical: true, path: "b" }]) {
		read.mockResolvedValueOnce({ body: { ...data, ...patch } });
		await expect(readFile(api, signal, "task", source, revision, data.path)).rejects.toThrow();
	}
	expect(read).toHaveBeenLastCalledWith("getSessionWorkspaceFile", { sessionId: "task", path: data.path, prNumber: 2,
		sourceUrl: source.url, expectedTipSha: revision.head, expectedBaseSha: revision.base }, signal);
	expect(same(revision, { ...revision, base: "changed" })).toBe(false);
});

it("never passes a navigation query, user info or another provider to the native opener", () => {
	expect(providerPage(pr)).toBe(pr.url);
	for (const htmlUrl of [pr.url + "?auth=test", pr.url + "#login", "file:///note", pr.url.replace("github", "x@github"),
		pr.url.replace("github.com", "github.com.example"), pr.url.replace("/2", "/3")])
		expect(providerPage({ ...pr, htmlUrl })).toBeUndefined();
});

it("pins only the selected manifest entry and maps the original name for each available side", () => {
	const owner = { id: "task", projectId: "p", createdAt: "2026-01-01T00:00:00Z" };
	const entry = { path: "dir/new.ts", previousPath: "before/old.ts", status: "renamed", fileFingerprint: "f".repeat(64) } as FileSummary;
	const file = { ...entry, fileFingerprint: "e".repeat(64), historical: true, sessionId: owner.id,
		compareBaseSha: revision.base, deleted: false, diffTruncated: true, contentTruncated: true } as FileDetail;
	const sides = changeDownloads("phone", owner, source, revision, entry, file);
	expect(sides.map(s => [s.side, s.originalPath])).toEqual([["after", entry.path], ["before", entry.previousPath]]);
	for (const side of sides) {
		expect(side).toMatchObject({ path: entry.path, expectedTipSha: revision.head, expectedBaseSha: revision.base,
			expectedEntryFingerprint: entry.fileFingerprint, expectedFileFingerprint: file.fileFingerprint });
		expect(side).not.toHaveProperty("diff");
	}
	for (const bad of [{ historical: false }, { sessionId: "wrong" }, { previousPath: "other" },
		{ compareBaseSha: revision.head }, { fileFingerprint: "?" }, { path: "../other" }, { deleted: true }]) {
		expect(changeDownloads("phone", owner, source, revision, entry, { ...file, ...bad })).toEqual([]);
	}
	for (const pin of [{ ...revision, head: "HEAD" }, { ...revision, base: "" }])
		expect(changeDownloads("phone", owner, source, pin, entry, file)).toEqual([]);
	expect(changeDownloads("phone", owner, source, revision, undefined, file)).toEqual([]);
	const workspace = { number: 0, url: "" };
	for (const status of ["added", "deleted"] as const) {
		const selected = { ...entry, status, previousPath: undefined };
		const live = { ...file, ...selected, historical: false, deleted: status === "deleted" };
		const saved = changeDownloads("phone", owner, workspace, { ...revision, workspace: "d".repeat(64) }, selected, live);
		expect(saved).toHaveLength(1);
		expect(saved[0]).toMatchObject({ side: live.deleted ? "before" : "after", workspaceVersion: "d".repeat(64) });
		expect(changeDownloads("phone", owner, workspace, revision, selected, live)).toEqual([]);
	}
});

it("keeps standalone and index-renamed additions on the working side and pins a deleted child's own HEAD", () => {
	const owner = { id: "chat", createdAt: "2026-01-01T00:00:00Z" };
	const workspace = { number: 0, url: "" };
	const pin = { base: "", head: "", workspace: "d".repeat(64) };
	const added = { path: "b.txt", status: "added", fileFingerprint: "e".repeat(64) } as FileSummary;
	function targets(entry: FileSummary, projectId?: string, previousPath = entry.previousPath) {
		const file = { ...entry, sessionId: owner.id, previousPath, deleted: entry.status === "deleted",
			compareMode: "head_fallback", compareBaseSha: entry.status === "deleted" ? revision.head : undefined,
			fileFingerprint: "f".repeat(64) } as FileDetail;
		return changeDownloads("phone", { ...owner, projectId }, workspace, pin, entry, file);
	}
	expect(targets(added)).toEqual([expect.objectContaining({ projectId: "", side: "after", originalPath: "b.txt" })]);
	const renamed = { ...added, previousPath: "a.txt" };
	expect(targets(renamed, "lab")).toEqual([expect.objectContaining({ projectId: "lab", side: "after", originalPath: "b.txt" })]);
	expect(targets(renamed, "lab", "other.txt")).toEqual([]);
	expect(targets({ ...renamed, previousPath: "../unsafe" }, "lab")).toEqual([]);
	const deleted = { ...added, path: "alpha/service.go", status: "deleted" as const };
	expect(targets(deleted, "lab")).toEqual([
		expect.objectContaining({ side: "before", originalPath: "alpha/service.go", expectedBaseSha: revision.head }),
	]);
	const unresolved = { ...deleted, sessionId: owner.id, deleted: true, compareMode: "head_fallback" } as FileDetail;
	expect(changeDownloads("phone", owner, workspace, { ...pin, head: revision.head }, deleted, unresolved)).toEqual([]);
});
