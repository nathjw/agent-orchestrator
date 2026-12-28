import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { toSessionActivity, toSessionStatus } from "../../packages/product-ui/src/session-models";
import { getAgentActivityView, getSessionStatusView } from "../../packages/product-ui/src/session-presentation";
import { HostError, type PairedClient, type Session } from "./client";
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
	const needs = !closed && ready && (row.taskCostLimitReached || row.status === "needs_input" ||
		activity.state === "waiting_input" || activity.state === "blocked");
	const label = archived(row) ? "Archived" : row.taskLifecycle === "completed" ? "Completed" :
		row.taskLifecycle === "on_hold" ? "On hold" : !ready ?
			(row.statusReadiness === "checking" ? "Checking…" : "Status unavailable") :
		row.taskCostLimitReached ? "Cost limit reached" : row.provisionState === "failed" ? "Setup failed" :
		row.provisionState === "provisioning" ? "Starting" : needs ? (row.status === "needs_input" ? status.label : activity.label) :
		row.hasActiveTaskAgent ? "Agent working" : row.displayStatus || status.label;
	const merged = row.prs.some(pr => pr.state === "merged");
	const working = ready && !closed && (activity.state === "active" || row.hasActiveTaskAgent);
	return { label, needs, closed, merged, tone: needs ? "attention" : merged ? "merged" : working ? "working" : "" };
}

export type Task = Extract<Detail, { kind: "task" }>;
type TaskTarget = Partial<Omit<Task, "kind" | "sessionId" | "instance" | "agent" | "agentInstance" | "orchestrator">>;

export const hasChatPin = (target: TaskTarget) => !!(target.conversationId || target.turnId || target.messageId);

export function taskRoute(lead: Session, target: TaskTarget = {}, child?: Session): Task {
	const row = child ?? lead;
	const tab = target.tab ?? (target.pr ? "Changes" : target.result ? "Results" :
		target.runId || target.stepId || target.version || target.evidence || target.gateRevision ? "Run" :
		hasChatPin(target) || row.mode === "chat" ? "Chat" : "Summary");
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
	if (hasChatPin(target) && tab !== "Chat") return false;
	if ((runId || stepId || version || evidence || gateRevision) && tab !== "Run") return false;
	if ((evidence || gateRevision) && !(runId && stepId && evidence && gateRevision && !version)) return false;
	if (result && (tab !== "Results" || row.taskType !== "planning" || row.taskParentId)) return false;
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
	latest.current = read;
	useEffect(() => {
		if (!client) return;
		const controller = new AbortController();
		const signal = controller.signal;
		let running = false;
		let pending = false;
		let timer: ReturnType<typeof setTimeout> | undefined;
		// Keep reading anchors and history for the same pairing. Reuse of a
		// paging cursor additionally requires the original live connection.
		let previous = matches ? snapshot.value : undefined;
		async function update() {
			if (!client || signal.aborted || client.signal.aborted) return;
			running = true;
			pending = false;
			set(old => ({ ...(old.project === project && old.key === key && old.handle === handle && old), handle, project, key, loading: true, error: undefined }));
			try {
				const value = await latest.current(client, signal, previous);
				if (signal.aborted || client.signal.aborted || client.continuity !== continuity) return;
				previous = value;
				set({ handle, project, key, continuity, value, synced: Date.now(), verifiedOn: client.signal });
			} catch (cause) {
				if (signal.aborted || client.signal.aborted || client.continuity !== continuity) return;
				const error = cause instanceof HostError ? cause : new HostError("read");
				if ([403, 404, 410].includes(error.status)) previous = undefined;
				const retained = previous;
				set(old => ({ handle, project, key, error, value: retained, synced: retained === undefined ? undefined : old.synced }));
			} finally {
				running = false;
				if (pending && !signal.aborted) schedule();
			}
		}
		function schedule() {
			if (running) pending = true;
			else timer ??= setTimeout(() => { timer = undefined; void update(); }, 600);
		}
		const unsubscribe = watch && client.subscribe(change => {
			if (hostWide || !change?.projectId || change.projectId === project && (!projectEventsOnly || !change.sessionId)) schedule();
		});
		void update();
		return () => { controller.abort(); clearTimeout(timer); if (unsubscribe) unsubscribe(); };
	}, [client, continuity, project, key, attempt, projectEventsOnly, epoch, watch, hostWide]);
	// Loading describes a read, never a mutation or an outstanding receipt.
	// Consumers keep those locks independently, even during passive refresh.
	const verified = matches && !!client && !client.signal.aborted && snapshot.verifiedOn === client.signal &&
		snapshot.continuity === continuity;
	return { ...(matches ? snapshot : {}), verified, refreshing: verified && !!snapshot.loading,
		refresh: () => retry(n => n + 1) };
}

export function valid(row: Session) {
	return row && typeof row.id === "string" && !!row.id && typeof row.createdAt === "string" &&
		!!row.createdAt && typeof row.updatedAt === "string" && typeof row.kind === "string" &&
		Array.isArray(row.prs) && row.prs.every(pr => pr && typeof pr.number === "number" && typeof pr.review === "string") &&
		(!row.artifactFiles || Array.isArray(row.artifactFiles) && row.artifactFiles.every(f => f && typeof f.size === "number"));
}

export interface Page { rows: Session[]; cursor: string; pages: number; version: number; generation: string; signal: AbortSignal }
export async function sessions(client: PairedClient, signal: AbortSignal, project: string,
	history: boolean, pages: number, previous?: Page, orchestrator = false): Promise<Page> {
	const rows = new Map<string, Session>();
	const cursors = new Set<string>();
	const { generation } = client.scope;
	const version = client.cacheVersion;
	// Load more can continue a settled snapshot. An invalidation or a fresh
	// connection requires new cursors even if the filter did not change.
	const append = previous?.signal === client.signal && previous.generation === generation && previous.version === version &&
		previous.pages < pages && previous.cursor;
	let cursor = append ? previous.cursor : "";
	let count = append ? previous.pages : 0;
	if (append) {
		cursors.add(cursor);
		for (const row of previous.rows) rows.set(instance(row), row);
	}
	// Cursor positions change with activity. Refresh the visible range from
	// the head, preserving relative order of rows the user is reading.
	do {
		const { body } = await client.read("listSessions", { project, active: !history, kind: orchestrator ? "orchestrator" : "worker",
			limit: orchestrator ? 1 : 40, cursor }, signal);
		if (!Array.isArray(body.sessions) || !body.sessions.every(valid)) throw new HostError("listSessions");
		for (const row of body.sessions) {
			if ((row.projectId ?? "") !== project || row.taskParentId || archived(row) !== history ||
				(row.kind === "orchestrator") !== orchestrator || (!project && row.mode !== "chat")) continue;
			rows.set(instance(row), row);
		}
		cursor = body.nextCursor ?? "";
		if (typeof cursor !== "string" || cursors.has(cursor)) throw new HostError("listSessions");
		cursors.add(cursor);
		count++;
	} while (cursor && count < pages);
	const ordered: Session[] = [];
	for (const old of previous?.rows ?? []) {
		const row = rows.get(instance(old));
		if (row) { ordered.push(row); rows.delete(instance(old)); }
	}
	return { rows: ordered.concat([...rows.values()]), cursor, pages: count, generation, version, signal: client.signal };
}
