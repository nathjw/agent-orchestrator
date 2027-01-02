import type { components, operations } from "../../frontend/src/api/schema";
import { unifiedRows, type DiffRow } from "../../packages/shared/files/diff-parser";
import { HostError, type PairedClient, type Session } from "./client";
import { instance, useLive } from "./discovery";

export function usePullRequests(client: PairedClient | undefined, lead: Session, epoch = 0) {
	return useLive(client, lead.projectId ?? "", instance(lead), async (api, signal) => {
		const { body } = await api.read("listSessionPRs", { sessionId: lead.id }, signal);
		if (body.sessionId !== lead.id || !Array.isArray(body.prs) || body.prs.some(p => !p?.url || !Number.isSafeInteger(p.number)))
			throw new HostError("listSessionPRs");
		return body;
	}, { epoch });
}

const commit = /^[a-f0-9]{40}([a-f0-9]{24})?$/;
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
		if (body.sessionId !== sessionId || !body.combinable || !body.baseSha || !commit.test(body.tipSha) ||
			!commit.test(body.baseSha) || !Array.isArray(body.files) || !body.summary) throw invalid;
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

type ChangeQuery = NonNullable<operations["getSessionWorkspaceFileRevision"]["parameters"]["query"]>;
export type ChangeSource = Readonly<{
	kind: "change"; handle: string; projectId: string; sessionId: string; createdAt: string;
	originalPath: string;
} & Required<Pick<ChangeQuery, "path" | "side" | "expectedEntryFingerprint" | "expectedFileFingerprint">> &
	(Required<Pick<ChangeQuery, "prNumber" | "sourceUrl" | "expectedTipSha" | "expectedBaseSha">> |
	{ workspaceVersion: string; expectedBaseSha?: string })>;

const digest = /^[a-f0-9]{64}$/;
function validPath(path: string) {
	return !!path && path.length <= 4096 && path.trim() === path && !/[\\:\x00-\x1f\x7f]/.test(path) &&
		path.split("/").every(part => part && part !== "." && part !== "..");
}

// The selected detail and its manifest row have different fingerprints.
// Keep the lookup path even when the suggested name comes from the old side.
export function changeDownloads(handle: string, lead: Pick<Session, "id" | "projectId" | "createdAt">,
	source: Source, pin: Revision, entry: FileSummary | undefined, file: FileDetail): ChangeSource[] {
	const projectId = lead.projectId === undefined ? "" : lead.projectId;
	// Status is relative to the base, but Git may also report a rename in the index.
	const renamed = file.status === "renamed" || (!source.url && file.status === "added" && !!file.previousPath);
	if (!handle || typeof projectId !== "string" || !lead.createdAt || !entry || entry.path !== file.path || !validPath(file.path) ||
		file.sessionId !== lead.id || entry.status !== file.status || !["modified", "added", "deleted", "renamed"].includes(file.status) ||
		entry.previousPath !== file.previousPath || (renamed ? !validPath(file.previousPath ?? "") : !!file.previousPath) ||
		!digest.test(entry.fileFingerprint) || !digest.test(file.fileFingerprint) || !!file.historical !== !!source.url ||
		(pin.base && file.compareBaseSha !== pin.base) || file.deleted !== (file.status === "deleted")) return [];
	const common = { kind: "change" as const, handle, projectId, sessionId: lead.id, createdAt: lead.createdAt,
		path: file.path, expectedEntryFingerprint: entry.fileFingerprint, expectedFileFingerprint: file.fileFingerprint };
	const result: ChangeSource[] = [];
	// A multi-repository manifest may have no single base across its files.
	const base = file.compareBaseSha || "";
	if (source.url ? !Number.isSafeInteger(source.number) || source.number < 1 || !commit.test(pin.head) || !commit.test(pin.base) ||
		pin.workspace !== undefined : source.number !== 0 || !digest.test(pin.workspace ?? "") || !!base && !commit.test(base)) return [];
	for (const side of ["after", "before"] as const) {
		if (side === "after" ? file.deleted : file.status === "added" || !commit.test(base)) continue;
		const originalPath = side === "before" && file.previousPath || file.path;
		result.push(source.url ? { ...common, side, originalPath, sourceUrl: source.url, prNumber: source.number,
			expectedTipSha: pin.head, expectedBaseSha: pin.base } : { ...common, side, originalPath,
			workspaceVersion: pin.workspace!, ...(side === "before" && { expectedBaseSha: base }) });
	}
	return result;
}
