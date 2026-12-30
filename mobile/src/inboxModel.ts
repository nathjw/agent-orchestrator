import { cancelled, type Summary } from "./queue";
import { useCallback, useRef, useState } from "react";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type PairedClient } from "./client";
import { useLive } from "./discovery";
import type { Detail, TaskTab } from "./Shell";

export type Entry = components["schemas"]["InboxEntry"];
export const labels: Record<Entry["kind"], string> = {
	gate: "Workflow decision", inspection: "Check original receipt", planning: "Review Planning result",
	approval: "Review tool request", user_input: "Answer question", waiting_input: "Input needed", blocked: "Agent blocked",
	setup: "Setup failed", recovery: "Recovery required", item: "Queue blocked", queue: "Check queue",
	cost: "Task budget stop", group_cost: "Group budget stop", merge: "Manual merge", review: "Review PR feedback",
	ci_pending: "Checks running", ci_failing: "Checks failing", ci_passing: "Checks passed",
	automation: "Automated instruction", active: "Working", idle: "Idle", exited: "Agent exited", needs_input: "Input requested",
	review_completed: "Review completed", review_changes_requested: "Review changes requested",
	pr_closed_unmerged: "PR closed", pr_merged: "PR merged", ready_to_merge: "Ready to merge",
	work_queue_start_failed: "Queue launch failed", work_queue_failed: "Queue failure",
};

// Describe the next step without inferring any permission to act. The
// destination rechecks the referenced version before offering controls.
export const nextStep: Partial<Record<Entry["kind"], string>> = {
	gate: "Review before the run continues", inspection: "Check whether the action ran",
	planning: "Accept or request changes", approval: "Allow or decline the tool",
	user_input: "The agent is waiting for your reply", waiting_input: "Check the conversation", blocked: "Check what’s missing",
	setup: "Inspect the setup error", recovery: "Check the interrupted operation",
	item: "Check what’s preventing progress", queue: "Review queue controls",
	cost: "Check the task limit", group_cost: "Group work is on hold. Review limits and release the group on Desktop.",
	merge: "Review before merging", review: "Check manual feedback",
};

export function inboxCount(query: InboxQuery, count: number) {
	if (!query.value) return query.loading && !query.error ? "…" : "?";
	return count + (query.value.more ? "+" : "") + (query.stale ? "?" : "");
}

export const entryKey = (e: Entry) => e.status ? JSON.stringify([e.project, "notice", e.ref]) :
	JSON.stringify([e.project, e.task, e.created, e.agent, e.agentCreated, e.kind, e.run, e.ref, e.evidence, e.revision]);

// The workspace already scopes marks to the host and project. Notification IDs
// survive edits and deletion of the destination. Other activity uses the
// owning session instance and source reference. Older hosts only supply updated.
export const readKey = (e: Entry) => e.status ? "notice:" + e.ref :
	JSON.stringify([e.kind, e.ref, e.agent, e.agentCreated]);

// Snapshot and event versions come from the same read transaction. The
// epoch prevents a recreated database from inheriting a prior boundary.
function snapshotVersion(snapshot: string | undefined, epoch: string) {
	if (typeof snapshot !== "string" || !/^[a-f0-9]{32}:(0|[1-9]\d*)$/.test(snapshot) ||
		!snapshot.startsWith(epoch + ":")) return -1;
	const version = Number(snapshot.slice(epoch.length + 1));
	return Number.isSafeInteger(version) && version >= 0 ? version : -1;
}

export function activityReads(seen: Record<string, string>, since: number | string | undefined, snapshot?: string) {
	const epoch = snapshot?.split(":")[0] ?? "";
	const through = snapshotVersion(seen.through, epoch);
	const joined = typeof since === "string" ? snapshotVersion(since, epoch) : -1;
	const unread = (e: Entry) => {
		const mark = seen[readKey(e)];
		if (!e.updated || e.status && e.status !== "unread") return false;
		if (!snapshot || e.activityVersion == null)
			return mark !== e.updated && (!!e.status || typeof since === "string" ||
				typeof since === "number" && Date.parse(e.updated) > since);
		if (e.activityVersion <= through || mark === eventVersion(e, epoch)) return false;
		// Keep pre-upgrade individual marks only for unmodified legacy facts.
		if (e.activityVersion === 0 && mark === e.updated) return false;
		if (e.status) return true;
		if (typeof since === "number" && e.activityVersion === 0) return Date.parse(e.updated) > since;
		return since !== undefined && e.activityVersion > joined;
	};
	return { unread, epoch, covered: !!snapshot && through >= snapshotVersion(snapshot, epoch) };
}

const eventVersion = (e: Entry, epoch: string) =>
	epoch ? epoch + ":" + e.activityVersion + ":" + e.updated : e.updated!;

const windowPages = 3;
const maxMarks = windowPages * 60;
export function markRead(seen: Record<string, string>, events: Entry[], entry: Entry, epoch = "") {
	if (!entry.updated) return seen;
	const key = readKey(entry);
	const marks = new Map(Object.entries(seen));
	marks.delete(key);
	marks.delete("through");
	marks.set(key, eventVersion(entry, epoch));
	if (marks.size > maxMarks) {
		const visible = new Set(events.map(readKey));
		for (const id of marks.keys()) {
			if (!visible.has(id)) marks.delete(id);
			if (marks.size <= maxMarks) break;
		}
	}
	return { ...(seen.through && { through: seen.through }), ...Object.fromEntries([...marks].slice(-maxMarks)) };
}

export function destination(e: Entry): Detail | undefined {
	if (e.kind === "group_cost" && !e.task) return;
	if (e.item && e.revision && e.created) return { kind: "item", item: e.item, revision: String(e.revision), createdAt: e.created };
	if (e.kind === "queue") return { kind: "settings", page: "queue" };
	if (!e.task || !e.created || !e.agent || !e.agentCreated) return;
	const gate = e.kind === "gate" || e.kind === "inspection";
	const pr = e.prUrl && e.number ? { url: e.prUrl, number: e.number, checks: e.kind.startsWith("ci_") } : undefined;
	const tab: TaskTab = gate ? "Run" : e.kind === "planning" ? "Results" : pr ? "Changes" :
		["cost", "group_cost", "recovery"].includes(e.kind) ? "Details" : e.chat ? "Chat" : "Details";
	return { kind: "task", sessionId: e.task, instance: JSON.stringify([e.task, e.created]), agent: e.agent,
		agentInstance: e.agent !== e.task || e.agentCreated !== e.created ? JSON.stringify([e.agent, e.agentCreated]) : undefined, tab, pr,
		request: !e.status && (e.kind === "user_input" || e.kind === "approval") ? { kind: e.kind, key: entryKey(e) } : undefined,
		messageId: ["user_input", "approval", "automation"].includes(e.kind) ? e.ref : undefined,
		runId: e.run, gateRevision: gate ? e.revision : undefined, stepId: gate ? e.ref : undefined, evidence: e.evidence,
		result: e.kind === "planning" ? { id: e.ref, revision: e.revision! } : undefined };
}

function valid(entry: Entry, activity: boolean, project: string) {
	if (!entry || typeof entry.kind !== "string" || typeof entry.project !== "string" || typeof entry.title !== "string" || !entry.ref ||
		typeof entry.ref !== "string" || !Object.hasOwn(labels, entry.kind)) return false;
	if (entry.task && (typeof entry.task !== "string" || !entry.agent || typeof entry.agent !== "string" ||
		!entry.created || !entry.agentCreated || !Number.isFinite(Date.parse(entry.created)) || !Number.isFinite(Date.parse(entry.agentCreated)))) return false;
	if (activity) return entry.project === project && !!entry.updated && Number.isFinite(Date.parse(entry.updated));
	if (historical(entry)) return true;
	if (entry.kind === "group_cost") return typeof entry.group === "string" && !!entry.group;
	if (entry.kind === "item" && (!entry.item || !entry.created || !Number.isFinite(Date.parse(entry.created)) ||
		!Number.isSafeInteger(entry.revision) || entry.revision! < 1)) return false;
	if (["gate", "inspection"].includes(entry.kind) && (!entry.run || !entry.evidence || !entry.revision)) return false;
	if (entry.kind === "planning" && !entry.revision) return false;
	if (entry.kind === "approval" || entry.kind === "user_input") {
		const pin = destination(entry);
		return pin?.kind === "task" && pin.tab === "Chat" && !!pin.messageId;
	}
	if (["merge", "review"].includes(entry.kind) && (!entry.prUrl || !entry.number)) return false;
	return !!destination(entry);
}

// Work item revisions supersede one another only within a single creation.
// A notice in Activity is never a request, including a late failure notice.
const historical = (entry: Entry) => !!entry.status || !Object.hasOwn(nextStep, entry.kind);
const itemKey = (project: string, id: string, created: string) => JSON.stringify([project, id, created]);

// The first request covers all projects, including projects without a loaded
// session page. Only an explicit request for more can extend the window.
export function useInbox(client?: PairedClient, project?: string) {
	const activity = project !== undefined;
	const [resolved, remember] = useState<{ handle: string; items: Map<string, number> }>();
	const handle = client?.scope.handle;
	const observeQueue = useCallback((items: Summary[]) => {
		if (!handle) return;
		const proofs = items.filter(cancelled).map(i => [itemKey(i.projectId, i.id, i.createdAt), i.revision] as const);
		if (!proofs.length) return;
		remember(old => {
			const known = new Map(old?.handle === handle ? old.items : []);
			for (const [key, revision] of proofs) known.set(key, Math.max(known.get(key) ?? 0, revision));
			return { handle, items: new Map([...known].slice(-1000)) };
		});
	}, [handle]);
	// Cap automatic refresh even after paging deeply through history.
	const [pages, set] = useState(1);
	const requested = useRef(1);
	const start = (end: number) => end - (end - 1) % windowPages;
	const query = useLive(client, project ?? "", JSON.stringify(["inbox", project]), async (api, signal) => {
		const rows = new Map<string, Entry>();
		let more = true;
		let snapshot: string | undefined;
		let mixed = false;
		let first = start(requested.current);
		let page = first;
		// Read the requested extent after each reply. A window change
		// discards the old range, never mixing pages from two windows.
		while (more && page <= requested.current) {
			const { body } = await api.read("getInbox", { view: activity ? "activity" : "attention", project: project ?? "", page }, signal);
			if (!Array.isArray(body?.entries) || typeof body.hasMore !== "boolean" ||
				!body.entries.every(e => valid(e, activity, project ?? "")))
				throw new HostError("getInbox", 0, undefined, undefined, "INCOMPATIBLE");
			if (first !== start(requested.current)) {
				rows.clear();
				first = page = start(requested.current);
				continue;
			}
			if (activity) {
				const point = body.activitySnapshot;
				const epoch = typeof point === "string" ? point.split(":")[0] : "";
				const version = snapshotVersion(point, epoch);
				const invalid = point === undefined ? body.entries.some(e => e.activityVersion != null) :
					version < 0 || body.entries.some(e => e.activityVersion == null ||
						!Number.isSafeInteger(e.activityVersion) || e.activityVersion < 0 || e.activityVersion > version);
				if (invalid || page !== first && epoch !== (snapshot?.split(":")[0] ?? ""))
					throw new HostError("getInbox", 0, undefined, undefined, "INCOMPATIBLE");
				// Offset pages read during a change can miss rows. Count them
				// conservatively but retain the newest verified project boundary.
				mixed = page !== first && (mixed || point !== snapshot);
				if (page === first || version > snapshotVersion(snapshot, epoch)) snapshot = point;
			}
			page++;
			for (const entry of body.entries) {
				if (!activity && historical(entry)) continue;
				if (!activity && entry.kind === "item" && entry.item && entry.created) {
					const key = itemKey(entry.project, entry.item, entry.created);
					if ((rows.get(key)?.revision ?? 0) > entry.revision!) continue;
					rows.set(key, entry);
				} else rows.set(entryKey(entry), entry);
			}
			more = body.hasMore;
		}
		return { rows: [...rows.values()], snapshot, partial: mixed || more || first > 1, more: more && page <= 1000, pages: requested.current, first };
	}, { hostWide: !activity });
	const first = query.value?.first ?? 1;
	const paging = query.loading && pages !== query.value?.pages;
	function move(to: number) {
		if (!query.verified || paging) return;
		requested.current = to;
		set(to);
		query.refreshIfIdle();
	}
	// A passive read retains the verified window. A later or partial window
	// can prove a request exists, but cannot prove its absence.
	const current = query.verified;
	const complete = current && first === 1 && !paging && query.value?.more === false;
	const value = !activity && query.value && resolved && (!handle || resolved.handle === handle) ?
		{ ...query.value, rows: query.value.rows.filter(e => e.kind !== "item" || !e.item || !e.created || !e.revision ||
			(resolved.items.get(itemKey(e.project, e.item, e.created)) ?? 0) < e.revision) } : query.value;
	return { ...query, value, observeQueue, paging, complete, currentRows: current ? value?.rows : undefined, stale: !current || first > 1,
		previous: first > 1 ? () => move(first - 1) : undefined, more: () => { if (query.value?.more) move(query.value.pages + 1); } };
}

export type InboxQuery = ReturnType<typeof useInbox>;
