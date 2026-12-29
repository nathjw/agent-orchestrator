import type { components } from "../../frontend/src/api/schema";
import { unifiedRows, type DiffRow } from "../../packages/shared/files/diff-parser";
import { HostError, type PairedClient } from "./client";

type Schema = components["schemas"];
export type PR = Schema["SessionPRSummary"];
export type Review = Schema["ReviewRun"];
export type FileSummary = Schema["WorkspaceFileSummary"];
export type FileDetail = Schema["WorkspaceFileResponse"];
export type Source = { url: string; number: number };
export type Revision = { head: string; base: string; workspace?: string };
export type Manifest = Revision & {
	files: FileSummary[]; summary: Schema["WorkspaceSummary"]; truncated: boolean;
	stale?: boolean; degraded?: boolean; fallback?: boolean;
};
export const short = (value?: string) => value?.slice(0, 9) || "unknown";
export const same = (a: Revision, b: Revision) =>
	a.head === b.head && a.base === b.base && a.workspace === b.workspace;

export async function manifest(api: PairedClient, signal: AbortSignal, sessionId: string,
	source: Source, head?: string): Promise<Manifest> {
	const invalid = new HostError("manifest");
	if (source.url) {
		const { body } = await api.read("getSessionWorkspaceCommitSelection",
			{ sessionId, prNumber: source.number, sourceUrl: source.url }, signal);
		const sha = /^[a-f0-9]{40}([a-f0-9]{24})?$/;
		if (body.sessionId !== sessionId || !body.combinable || !body.baseSha || !sha.test(body.tipSha) ||
			!sha.test(body.baseSha) || !Array.isArray(body.files) || !body.summary) throw invalid;
		return { ...body, head: body.tipSha, base: body.baseSha };
	}
	const { body } = await api.read("getSessionWorkspaceManifest", { sessionId }, signal);
	if (body.sessionId !== sessionId || !body.workspaceVersion || !Array.isArray(body.files) || !body.summary) throw invalid;
	return { ...body, head: head || "", base: body.compareBaseSha || "", workspace: body.workspaceVersion,
		fallback: body.compareMode === "head_fallback", stale: body.stale || body.refreshing };
}

export async function readFile(api: PairedClient, signal: AbortSignal, sessionId: string, source: Source,
	revision: Revision, path: string) {
	const { body } = await api.read("getSessionWorkspaceFile", source.url ?
		{ sessionId, path, prNumber: source.number, sourceUrl: source.url, expectedTipSha: revision.head, expectedBaseSha: revision.base } :
		{ sessionId, path }, signal);
	if (body.sessionId !== sessionId || body.path !== path || !body.fileFingerprint || typeof body.diff !== "string" ||
		source.url && (!body.historical || body.compareBaseSha !== revision.base || body.status === "unmodified"))
		throw new HostError("getSessionWorkspaceFile", 409);
	return body;
}

export function providerPage(pr: Pick<PR, "url" | "number" | "provider" | "htmlUrl">) {
	const url = pr.htmlUrl || pr.url;
	const pattern = pr.provider === "github" ? /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/(\d+)$/ :
		/^https:\/\/gitlab\.com\/(?:[\w.-]+\/){2,}-\/merge_requests\/(\d+)$/;
	if (pattern.exec(url)?.[1] === String(pr.number) && !/\/\.{1,2}\//.test(url)) return url;
	return undefined;
}

export function checkRows(pr: PR) {
	const rows = pr.ci?.checks ?? [];
	return [...rows, ...(pr.ci?.failingChecks ?? []).filter(f =>
		!rows.some(r => f.name === r.name && r.status === f.status))];
}

export function prStatus(pr: PR, ready: boolean) {
	if (pr.state === "merged") return "Merged";
	if (pr.state === "closed") return "Closed without merge";
	if (pr.state === "draft") return "Draft";
	if (ready && pr.state === "open" && pr.headSha && pr.mergeability?.state === "mergeable" && pr.ci?.state === "passing" &&
		(pr.review?.decision === "approved" || pr.review?.decision === "none") && !pr.review.hasUnresolvedHumanComments &&
		pr.review.unresolvedThreadCount === 0 && !pr.review.unresolvedBy?.length &&
		!pr.threads?.some(t => !t.resolved) && checkRows(pr).every(c => ["passed", "skipped"].includes(c.status)))
		return "Ready to merge";
	return "Open";
}

// Reviewer summaries also include legacy comments without thread IDs.
// Match individual comments, never an entire reviewer or review ID.
export function unthreadedFindings(pr: PR) {
	const represented = new Map<string, number>();
	function key(url: string | undefined, author: string, file?: string, line?: number, body?: string) {
		return url || JSON.stringify([author.trim() || "unknown", file, line, body]);
	}
	for (const thread of pr.threads ?? []) {
		for (const comment of thread.comments ?? []) {
			if (comment.isBot || thread.resolved && !comment.url) continue;
			const id = key(comment.url, comment.author, thread.path, thread.line, comment.body);
			represented.set(id, (represented.get(id) ?? 0) + 1);
		}
	}
	return (pr.review.unresolvedBy ?? []).flatMap(group => {
		const links = (group.links ?? []).filter(link => {
			const id = key(link.url, group.reviewerId, link.file, link.line, link.body);
			const count = represented.get(id);
			if (!count) return true;
			represented.set(id, count - 1);
			return false;
		});
		const count = links.length + Math.max(0, group.count - (group.links?.length ?? 0));
		return count ? [{ ...group, count, links }] : [];
	});
}

// A supporting run points to the first primary of the batch, possibly a sibling PR.
export function rounds(runs: Review[], url: string) {
	const roots = runs.filter(r => !r.parentRunId);
	return roots.filter(r => r.prUrl === url).sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt)).map(primary => {
		const parents = new Set(roots.filter(r => r.id === primary.id || primary.batchId && r.batchId === primary.batchId).map(r => r.id));
		return { primary, supporting: runs.filter(r => r.prUrl === url && r.parentRunId &&
			parents.has(r.parentRunId) && r.targetSha === primary.targetSha) };
	});
}

export const pageSize = 120;
export function diffPage(diff: string, page: number) {
	const rows: DiffRow[] = [];
	let clipped = false;
	let count = 0;
	for (const row of unifiedRows(diff)) {
		if (count >= page * pageSize && rows.length < pageSize) {
			// Minified files can contain megabytes on one line. Bound the
			// rendered and quotable excerpt as well as the number of nodes.
			if (lineText(row).length > 4096) {
				clipped = true;
				rows.push({ ...row, text: lineText(row).slice(0, 4096), section: undefined });
			} else rows.push(row);
		}
		count++;
	}
	return { rows, clipped, pages: Math.ceil(count / pageSize) };
}

export type Selection = { first: number; last: number; start: number; end: number };
export const lineText = (row: DiffRow) => row.text + (row.section ? " " + row.section : "");
export function quoteDiff(rows: DiffRow[], range: Selection, file: FileDetail, source: Source, revision: Revision) {
	const lines = rows.slice(range.first, range.last + 1);
	const text = lines.map((row, i) => {
		const content = lineText(row).slice(i === 0 ? range.start : 0, i === lines.length - 1 ? range.end : undefined);
		const marker = row.kind === "add" ? "+" : row.kind === "del" ? "-" : " ";
		return "> " + marker + content;
	}).join("\n");
	const numbers = (side: "newNo" | "oldNo") => {
		const nums = lines.flatMap(row => row[side] === null ? [] : [row[side]]);
		return nums.length ? (side === "newNo" ? "new " : "old ") + nums[0] + (nums.length > 1 ? "–" + nums.at(-1) : "") : "";
	};
	const where = [numbers("oldNo"), numbers("newNo")].filter(Boolean).join(", ") || lines[0]?.text || "Hunk";
	const context = source.url ? "PR #" + source.number + " · " + source.url + " · " + revision.base + "…" + revision.head :
		"Workspace · " + file.fileFingerprint + (revision.head ? " · HEAD " + revision.head : "");
	return context + "\n" + (file.previousPath ? file.previousPath + " → " : "") + file.path + " · " + where + "\n" + text + "\n\n";
}
