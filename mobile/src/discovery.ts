import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { toSessionActivity, toSessionStatus } from "../../packages/product-ui/src/session-models";
import { getAgentActivityView, getSessionStatusView } from "../../packages/product-ui/src/session-presentation";
import { conversationPageLimit, HostError, idleRefreshMs, type PairedClient, type Session, type TaskCounts } from "./client";
import type { Detail } from "./Shell";

const offline = () => () => {};
export function useWriteState(client?: PairedClient) {
	return useSyncExternalStore(client?.observeReadiness ?? offline, () =>
		!client || client.signal.aborted ? "offline" : client.writable ? "ready" : "reconciling");
}

export const instance = (row: Session) => JSON.stringify([row.id, row.createdAt]);
export const title = (row: Session) => row.kind === "orchestrator" ? "Project orchestrator" :
	row.terminalTitle || row.displayName || row.issueId || row.id;
export const agent = (row: Session) => getAgentIdentity(row.harness ?? "").label;
export const types = { implementation: "Implementation", planning: "Planning", pr_review: "PR review" };
export function duplicateTitles(titles: string[]) {
	const seen = new Set<string>();
	const duplicates = new Set<string>();
	for (const name of titles) {
		if (seen.has(name)) duplicates.add(name);
		seen.add(name);
	}
	return duplicates;
}

export const archived = (row: Session) => row.isTerminated || row.kanbanColumn === "archive" ||
	row.taskLifecycle === "archived" || row.status === "terminated" || !!row.taskAgentArchived;

export function presentation(row: Session) {
	const ready = row.statusReadiness === "ready";
	const activity = getAgentActivityView(toSessionActivity(row.activity));
	const status = getSessionStatusView(toSessionStatus(row.status, row.isTerminated));
	const closed = archived(row) || row.taskLifecycle === "completed" || row.taskLifecycle === "on_hold";
	const needs = !closed && ready && (row.taskCostLimitReached || !row.queueRequestResolved &&
		(row.provisionState === "failed" || row.status === "needs_input" ||
			activity.state === "waiting_input" || activity.state === "blocked"));
	const label = archived(row) ? "Archived" : row.taskLifecycle === "completed" ? "Completed" :
		row.taskLifecycle === "on_hold" ? "On hold" : !ready ?
			(row.statusReadiness === "checking" ? "Checking…" : "Status unavailable") :
		row.taskCostLimitReached ? "Cost limit reached" : row.queueRequestResolved ? "Queue item cancelled" :
		row.provisionState === "failed" ? "Setup failed" :
		row.provisionState === "provisioning" ? "Starting" : needs ? (row.status === "needs_input" ? status.label : activity.label) :
		row.hasActiveTaskAgent ? "Agent working" : row.displayStatus || status.label;
	const merged = row.prs.some(pr => pr.state === "merged");
	const working = ready && !closed && (row.status === "working" || activity.state === "active" || row.hasActiveTaskAgent);
	return { label, needs, closed, merged, tone: needs ? "attention" : working ? "working" : merged ? "merged" : "" };
}

export type Task = Extract<Detail, { kind: "task" }>;
type TaskTarget = Partial<Omit<Task, "kind" | "sessionId" | "instance" | "agent" | "agentInstance" | "orchestrator">>;

export const hasChatPin = (target: TaskTarget) => !!(target.reviewer || target.conversationId || target.turnId || target.messageId);

export function taskRoute(lead: Session, target: TaskTarget = {}, child?: Session): Task {
	const row = child ?? lead;
	const tab = target.tab ?? (target.pr ? "Changes" : target.result ? "Results" :
		target.runId || target.stepId || target.version || target.evidence || target.gateRevision ? "Run" :
		hasChatPin(target) || row.mode === "chat" ? "Chat" : "Details");
	return { ...target, kind: "task", sessionId: lead.id, instance: instance(lead), agent: row.id,
		agentInstance: child && instance(child), orchestrator: lead.kind === "orchestrator" || undefined, tab };
}

export function listRoute(row: Session, decision: boolean, delivered: boolean) {
	return taskRoute(row, decision ? { tab: "Run" } : delivered ? { tab: "Results" } : undefined);
}

// A restored or external link can outlive its destination. Never discard
// an incompatible pin and open the latest conversation or review instead.
export function supportsTarget(target: Task, row: Session) {
	const { tab, runId, stepId, version, evidence, gateRevision, result, pr } = target;
	if (target.reviewer !== undefined && (!target.reviewer || row.taskParentId || target.conversationId || target.turnId || target.messageId)) return false;
	if (hasChatPin(target) && tab !== "Chat") return false;
	if ((runId || stepId || version || evidence || gateRevision) && tab !== "Run") return false;
	if ((evidence || gateRevision) && !(runId && stepId && evidence && gateRevision && !version)) return false;
	if (result && (tab !== "Results" || row.taskType !== "planning" && row.taskType !== "implementation" || row.taskParentId)) return false;
	return !pr || tab === "Changes";
}

export interface Query<T> {
	value?: T;
	synced?: number;
	loading?: boolean;
	error?: HostError;
}

// Keep the last snapshot visible during recovery. Only a mounted reader on
// the current connection can publish, even when the response raced cancel.
export function useLive<T>(client: PairedClient | undefined, project: string, key: string,
	read: (client: PairedClient, signal: AbortSignal, previous?: T) => Promise<T>,
	{ projectEventsOnly = false, epoch = 0, watch = true, hostWide = false }: { hostWide?: boolean; projectEventsOnly?: boolean; epoch?: number; watch?: boolean } = {}) {
	// The last successful connection survives an in-flight refresh but is
	// cleared on failure, even if we keep the snapshot for offline reading.
	const continuity = useSyncExternalStore(client?.observeReadiness ?? offline, () => client?.signal.aborted ? undefined : client?.continuity);
	const [snapshot, set] = useState<Query<T> & {
		project: string; key: string; handle?: string; verifiedOn?: AbortSignal; continuity?: number;
	}>({ project, key });
	const handle = client?.scope.handle;
	const matches = snapshot.project === project && snapshot.key === key && (!client || snapshot.handle === handle);
	const [attempt, retry] = useState(0);
	const latest = useRef(read);
	const request = useRef<(fromHead?: boolean) => Promise<void>>(undefined);
	type Prepend = (current: T) => T;
	type PageRead = {
		// Start and report failures only at the requested boundary. A wider
		// refresh can still use the non-overlapping part of a pending page.
		matches: (current: T) => boolean;
		overlaps: (current: T) => boolean;
		read: (api: PairedClient, signal: AbortSignal) => Promise<Prepend>;
	};
	const page = useRef<(request: PageRead) => void>(undefined);
	const [prepending, setPrepending] = useState(false);
	const [failedPage, setFailedPage] = useState<{ error: HostError; matches: PageRead["matches"] }>();
	latest.current = read;
	useEffect(() => {
		if (!client) return;
		const controller = new AbortController();
		const signal = controller.signal;
		let running: Promise<void> | undefined;
		let pending = false;
		let missedPoll = false;
		let deferredPoll: ReturnType<typeof setTimeout> | undefined;
		let limited = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		// Keep reading anchors and history for the same pairing. Reuse of a
		// paging cursor additionally requires the original live connection.
		let previous = matches ? snapshot.value : undefined;
		const active = () => !signal.aborted && !client.signal.aborted && client.continuity === continuity;
		// A cursor read can finish on either side of a live snapshot. Apply
		// it immediately and replay just its prefix on an overlapping head.
		const prefixes: Prepend[] = [];
		let readingPage: (PageRead & { controller: AbortController }) | undefined;
		setPrepending(false);
		setFailedPage(undefined);
		function cancelPage() {
			readingPage?.controller.abort();
			readingPage = undefined;
			setPrepending(false);
		}
		page.current = async request => {
			if (readingPage || previous === undefined || !active() || !request.matches(previous)) return;
			const pageController = new AbortController();
			readingPage = { ...request, controller: pageController };
			setPrepending(true);
			try {
				const prepend = await request.read(client, pageController.signal);
				if (!active() || pageController.signal.aborted || previous === undefined) return;
				const value = prepend(previous);
				if (running) prefixes.push(prepend);
				previous = value;
				setFailedPage(undefined);
				set(old => ({ ...old, value }));
			} catch (cause) {
				if (!active() || pageController.signal.aborted) return;
				const error = cause instanceof HostError ? cause : new HostError("read");
				if ([403, 404, 410].includes(error.status)) {
					controller.abort();
					set({ handle, project, key, error });
					setPrepending(false);
				} else if (conversationPageLimit(error)) {
					// A response size limit says nothing about the live connection.
					if (previous !== undefined && request.matches(previous)) setFailedPage({ error, matches: request.matches });
				} else set(old => ({ ...old, error, verifiedOn: undefined }));
			} finally {
				if (active() && !pageController.signal.aborted) {
					readingPage = undefined;
					setPrepending(false);
				}
			}
		};
		async function update(fromHead = false) {
			if (!client || signal.aborted || client.signal.aborted) return;
			pending = false;
			missedPoll = false;
			clearTimeout(deferredPoll);
			deferredPoll = undefined;
			limited = false;
			set(old => ({ ...(old.project === project && old.key === key && old.handle === handle && old), handle, project, key, loading: true, error: undefined }));
			try {
				const head = await latest.current(client, signal, fromHead ? undefined : previous);
				if (!active()) return;
				const value = prefixes.reduce<T>((current, prepend) => prepend(current), head);
				if (readingPage && !readingPage.overlaps(value)) cancelPage();
				previous = value;
				setFailedPage(failure => failure?.matches(value) ? failure : undefined);
				set({ handle, project, key, continuity, value, synced: Date.now(), verifiedOn: client.signal });
			} catch (cause) {
				if (!active()) return;
				const error = cause instanceof HostError ? cause : new HostError("read");
				if ([403, 404, 410].includes(error.status)) {
					previous = undefined;
					if (readingPage) cancelPage();
				}
				// An exhausted head read needs an explicit retry or a new connection.
				limited = conversationPageLimit(error);
				const retained = previous;
				set(old => ({ handle, project, key, error, value: retained, synced: retained === undefined ? undefined : old.synced }));
			} finally {
				running = undefined;
				prefixes.length = 0;
				if (pending && active()) schedule();
				else if (missedPoll && active()) deferredPoll = setTimeout(schedule, idleRefreshMs);
			}
		}
		function schedule() {
			if (limited) return;
			if (running) pending = true;
			else timer ??= setTimeout(() => { timer = undefined; running = update(); }, 600);
		}
		// A manual refresh can share the current read. Mutation recovery still
		// uses refresh() below to invalidate an older in-flight response.
		request.current = fromHead => {
			if (running) return running;
			clearTimeout(timer);
			timer = undefined;
			return running = update(fromHead);
		};
		const unsubscribe = watch && client.subscribe((change, reason) => {
			// A legacy chat scan can span several quiet ticks. Give it a full
			// interval after it settles. Live changes still queue a follow-up.
			if (reason === "periodic") {
				if (running) missedPoll = true;
				if (running || deferredPoll) return;
			}
			if (hostWide || !change?.projectId || change.projectId === project && (!projectEventsOnly || !change.sessionId)) schedule();
		});
		running = update();
		return () => {
			request.current = page.current = undefined;
			controller.abort();
			readingPage?.controller.abort();
			clearTimeout(timer);
			clearTimeout(deferredPoll);
			if (unsubscribe) unsubscribe();
		};
	}, [client, continuity, project, key, attempt, projectEventsOnly, epoch, watch, hostWide]);
	// Loading describes a read, never a mutation or an outstanding receipt.
	// Consumers keep those locks independently, even during passive refresh.
	const verified = matches && !!client && !client.signal.aborted && snapshot.verifiedOn === client.signal &&
		snapshot.continuity === continuity;
	return { ...(matches ? snapshot : {}), verified, refreshing: verified && !!snapshot.loading,
		pageError: verified ? failedPage?.error : undefined, prepending,
		prepend: (readPage: PageRead) => { if (verified) page.current?.(readPage); },
		refreshIfIdle: () => request.current?.(), refreshFromHead: () => request.current?.(true),
		refresh: () => retry(n => n + 1) };
}

export function valid(row: Session) {
	return row && typeof row.id === "string" && !!row.id && typeof row.createdAt === "string" &&
		!!row.createdAt && typeof row.updatedAt === "string" && typeof row.kind === "string" &&
		Array.isArray(row.prs) && row.prs.every(pr => pr && typeof pr.number === "number" && typeof pr.review === "string") &&
		(!row.artifactFiles || Array.isArray(row.artifactFiles) && row.artifactFiles.every(f => f && typeof f.size === "number"));
}

// Older daemons ignore sort. Group the pages they supplied without walking
// ahead or disturbing their pin, update time and ID order within a bucket.
function fallbackRank(row: Session) {
	if (row.taskLifecycle === "completed") return 4;
	if (row.taskLifecycle === "on_hold") return 3;
	if (row.statusReadiness !== "ready") return 2;
	if (row.hasActiveTaskAgent || row.provisionState === "provisioning" ||
		row.status === "working" || row.activity?.state === "active") return 0;
	if (presentation(row).needs || row.status === "review_pending" || row.kanbanColumn === "needs_review" ||
		row.outputType === "artifact" || row.prs.some(pr => pr.state === "open")) return 1;
	return 2;
}

export interface Page {
	counts?: TaskCounts; rows: Session[]; cursor: string; pages: number; version: number; generation: string; signal: AbortSignal;
	scope: string; cursors: ReadonlySet<string>;
}
export async function sessions(client: PairedClient, signal: AbortSignal, project: string,
	history: boolean, pages: number | (() => number), previous?: Page, orchestrator = false): Promise<Page> {
	// A tap during a live read can extend that very walk. Always continue
	// from its own cursor, even if a new event has queued another refresh.
	const limit = () => typeof pages === "number" ? pages : pages();
	const rows = new Map<string, Session>();
	const scope = JSON.stringify([client.scope.handle, project, history, orchestrator]);
	const prior = previous?.scope === scope ? previous : undefined;
	const { generation } = client.scope;
	const version = client.cacheVersion;
	// Load more can continue a settled snapshot. An invalidation or a fresh
	// connection requires new cursors even if the filter did not change.
	const append = prior?.signal === client.signal && prior.generation === generation && prior.version === version &&
		prior.pages < limit() && prior.cursor ? prior : undefined;
	let cursor = append?.cursor ?? "";
	let count = append?.pages ?? 0;
	const cursors = new Set(append?.cursors);
	for (const row of append?.rows ?? []) rows.set(instance(row), row);
	const tasks = !!project && !history && !orchestrator;
	let counts = append?.counts;
	// Cursor positions change with activity. Refresh the visible range from the head.
	do {
		const { body } = await client.read("listSessions", { project, active: !history, kind: orchestrator ? "orchestrator" : "worker",
			limit: orchestrator ? 1 : 40, cursor, ...(tasks && { sort: "tasks" }) }, signal);
		if (!count && tasks) {
			const totals = body.taskCounts;
			counts = totals && [totals.active, totals.onHold, totals.completed].every(n => Number.isSafeInteger(n) && n >= 0)
				? totals : undefined;
		}
		if (!Array.isArray(body.sessions) || !body.sessions.every(valid)) throw new HostError("listSessions", 0, undefined, undefined, "MALFORMED");
		const before = rows.size;
		for (const row of body.sessions) {
			if ((row.projectId ?? "") !== project || row.taskParentId || archived(row) !== history ||
				(row.kind === "orchestrator") !== orchestrator || (!project && (row.kind !== "worker" || row.mode !== "chat"))) continue;
			// Hosts predating compact lists send the entire inventory. Validate
			// it above, but only keep it on the separate detail read.
			rows.set(instance(row), row.artifactFiles ? { ...row, artifactFiles: undefined } : row);
		}
		cursor = body.nextCursor ?? "";
		if (typeof cursor !== "string" || !/^[A-Za-z0-9_-]{0,1024}$/.test(cursor) || cursors.has(cursor))
			throw new HostError("listSessions", 0, undefined, undefined, "MALFORMED");
		cursors.add(cursor);
		// An older daemon ignores standaloneChat. Skip unrelated worker
		// pages without consuming the requested chat page or filter lookahead.
		if (project || rows.size > before || !cursor) count++;
	} while (cursor && count < limit());
	const page = { scope, cursors, cursor, pages: count, generation, version, signal: client.signal };
	if (tasks) {
		const ordered = [...rows.values()];
		if (!counts) ordered.sort((a, b) => fallbackRank(a) - fallbackRank(b));
		return { ...page, rows: ordered, counts };
	}
	const ordered: Session[] = [];
	for (const old of prior?.rows ?? []) {
		const row = rows.get(instance(old));
		if (row) { ordered.push(row); rows.delete(instance(old)); }
	}
	return { ...page, rows: ordered.concat([...rows.values()]) };
}
