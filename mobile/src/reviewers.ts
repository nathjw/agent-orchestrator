import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type PairedClient, type Session } from "./client";
import { instance, useLive } from "./discovery";
import { rounds, short, type Review } from "./changeModel";

type Catalogue = components["schemas"]["ListReviewsResponse"];
type Surface = components["schemas"]["DomainReviewerSurface"];

export interface Reviewer {
	pin: string;
	reviewId: string;
	sessionId: string;
	name: string;
	harness: string;
	pr: string;
	round?: number;
	role: string;
	run?: Review;
	reports: Review[];
	status: string;
	unavailable?: string;
	readOnly?: string;
}
export type ReviewRound = { primary: Review; members: Reviewer[]; number: number };

export function reviewsApply(lead?: Session) {
	return !!lead?.projectId && lead.kind === "worker" && !lead.taskParentId &&
		(!!lead.prs.length || lead.taskType === "pr_review");
}

export function reviewContext(member: Reviewer) {
	return [member.pr, member.round && "Round " + member.round, member.role].filter(Boolean).join(" · ");
}

export function reviewTarget(member: Reviewer) {
	return [member.name, reviewContext(member), member.run && short(member.run.targetSha)].filter(Boolean).join(" · ");
}

// ReserveWorkflowPass records feedback against a review row without
// launching a native reviewer. Only native passes own chat destinations.
export const isWorkflowPass = (run?: Review) => run?.id.startsWith("workflow-");

function label(value: string) {
	return value.charAt(0).toUpperCase() + value.slice(1).replaceAll("_", " ");
}

// A review owns one thread, possibly across passes or several PRs in a
// batch. Bind navigation and phone state to the particular pass as well.
export function catalogue(lead: Session, data: Catalogue) {
	const surfaces = new Map<string, Surface>();
	const conflicts = new Set<string>();
	for (const s of [data.reviewerSurface, ...data.activeReviewers ?? []]) {
		if (!s?.reviewId) continue;
		const old = surfaces.get(s.reviewId);
		if (old && (old.harness !== s.harness || old.mode !== s.mode)) conflicts.add(s.reviewId);
		surfaces.set(s.reviewId, s);
	}
	const runs = new Map<string, Review>();
	for (const r of [...data.runs, ...data.reviews.flatMap(p => [p.latestRun, p.previousRun])]) {
		if (!r?.id || r.sessionId !== lead.id || !r.prUrl || !r.harness || !r.createdAt) continue;
		if (Date.parse(r.createdAt) < Date.parse(lead.createdAt)) continue;
		if (!runs.has(r.id)) runs.set(r.id, r);
	}
	const all = [...runs.values()];
	const roots = all.filter(r => !r.parentRunId);
	const ids = new Set(all.filter(r => !isWorkflowPass(r)).map(r => r.reviewId).filter(Boolean));
	const members = new Map<string, Reviewer>();
	const groups = new Map<string, ReviewRound[]>();
	const unmatched: Reviewer[] = [];
	function member(id: string, harness: string, run?: Review, round?: number, primary?: Review, superseded = false): Reviewer {
		const surface = surfaces.get(id);
		const state = data.reviews.find(p => p.prUrl === run?.prUrl);
		const number = lead.prs.find(p => p.url === run?.prUrl)?.number || state?.prNumber;
		const pr = number ? "#" + number : run?.prUrl ?? "";
		const role = run ? run.parentRunId ? "Supporting" : "Primary" : "";
		const pin = JSON.stringify([id, harness, run?.id, run?.createdAt, run?.prUrl, run?.targetSha, run?.batchId, run?.parentRunId]);
		const invalid = conflicts.has(id) || surface && surface.harness !== harness;
		const unavailable = isWorkflowPass(primary) || isWorkflowPass(run) ? "Workflow review" :
			invalid ? "Reviewer identity changed" : !id ? "No recorded conversation" :
			surface?.mode === "tui" ? "Terminal only · Use Desktop" : surface && surface.mode !== "chat" ? "Unsupported interface" :
			run?.status === "cancelled" || primary?.status === "cancelled" ? "Cancelled" : undefined;
		// A panel's draft reports have their own batch and later timestamps.
		// Only another parent round can supersede the shared controller.
		const laterPass = primary && roots.some(other => other.id !== primary.id && other.reviewId === primary.reviewId &&
			(!primary.batchId || other.batchId !== primary.batchId) && Date.parse(other.createdAt) >= Date.parse(primary.createdAt));
		const stale = state?.targetSha && state.targetSha !== run?.targetSha;
		const readOnly = unavailable || (!run || !round || !run.targetSha ? "Review revision unverified" :
			laterPass ? "Superseded review · Shared reviewer history" :
			superseded || stale ? "Superseded review" : !surface ? "Historical review" :
			surface.controllerError ? "Reviewer unavailable" :
			!["running", "complete", "delivered"].includes(run.status) ? "Review " + run.status : undefined);
		const status = !run ? "Awaiting round" : run.status === "running" ? "Reviewing" :
			label((["complete", "delivered"].includes(run.status) && run.verdict) || run.status || "unknown");
		const result: Reviewer = { reports: [], pin, sessionId: lead.id, reviewId: id, name: getAgentIdentity(harness).label || harness,
			harness, pr, role, round, status, run, unavailable, readOnly };
		members.set(pin, result);
		return result;
	}
	const joined = new Set<string>();
	for (const url of new Set(all.map(r => r.prUrl))) {
		const passes = rounds(all, url);
		if (!passes.length) continue;
		let newer = false;
		const used = new Set<string>();
		groups.set(url, passes.map(({ primary, supporting }, index) => {
			const number = passes.length - index;
			const rows: Reviewer[] = [];
			for (const r of [primary, ...supporting]) {
				joined.add(r.id);
				const owner = r.reviewId && rows.find(row => row.reviewId === r.reviewId);
				if (owner) {
					owner.reports.push(r);
					continue;
				}
				rows.push(member(r.reviewId, r.harness, r, number, primary, used.has(r.reviewId) || newer && r.status !== "running"));
				used.add(r.reviewId);
			}
			if (primary.status !== "cancelled") newer = true;
			return { primary, number, members: rows };
		}));
	}
	for (const r of all) if (!joined.has(r.id)) unmatched.push(member(r.reviewId, r.harness, r));
	for (const s of surfaces.values()) if (!all.some(r => r.reviewId === s.reviewId)) {
		ids.add(s.reviewId);
		unmatched.push(member(s.reviewId, s.harness));
	}
	// Same-harness panel slots are separate even if the provider labels match.
	for (const rows of [unmatched, ...[...groups.values()].flat().map(p => p.members)]) {
		const names = new Map<string, Reviewer[]>();
		for (const row of rows) {
			const matches = names.get(row.name) ?? [];
			matches.push(row);
			names.set(row.name, matches);
		}
		for (const matches of names.values()) if (matches.length > 1) {
			matches.sort((a, b) => a.role.localeCompare(b.role) || a.reviewId.localeCompare(b.reviewId));
			matches.forEach((row, i) => row.name += " " + (i + 1));
		}
	}
	return { groups, members, unmatched, count: ids.size, states: data.reviews };
}

export async function readReviews(api: PairedClient, lead: Session, signal: AbortSignal) {
	const { body } = await api.read("listReviews", { sessionId: lead.id }, signal);
	if (!Array.isArray(body?.runs) || !Array.isArray(body.reviews) ||
		body.activeReviewers != null && !Array.isArray(body.activeReviewers)) throw new HostError("listReviews");
	return catalogue(lead, body);
}

export function useReviews(client: PairedClient | undefined, lead?: Session, epoch = 0) {
	return useLive(lead && client, lead?.projectId ?? "", lead ? instance(lead) : "",
		(api, signal) => readReviews(api, lead!, signal), { epoch });
}
