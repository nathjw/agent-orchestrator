import type { components } from "../../frontend/src/api/schema";
import { orderedQueueItems, workQueuePhase } from "../../packages/product-ui/src/queue-presentation";
import { HostError, type PairedClient } from "./client";

type Schema = components["schemas"];
export type Lane = Schema["WorkQueueLane"];
export type Item = Schema["WorkQueueItem"];
export type Summary = Schema["WorkQueueItemSummary"];
export type Queue = Schema["WorkQueueResponse"];

// The item DTO carries the scheduler diagnostic but no retry counter.
// A separate manual reason can precede the current stop diagnostic.
function retryingShutdown(item: Summary | Item) {
	return item.phase === "stopping" && /^Retrying shutdown operation \([12]\/3\)(?::|$)/.test(
		item.error?.split("\nStop failed: ").at(-1) ?? "");
}

export function eligibility(item: Summary | Item) {
	const cleanup = item.phase === "stopping" || item.phase === "blocked" && item.cancelRequested;
	const pending = item.state === "pending";
	return {
		revision: item.revision, editable: pending, executable: pending && !item.draft,
		retry: !!item.error && !item.draft && !retryingShutdown(item) && (pending || item.state === "in_progress" &&
			(cleanup || item.phase === "blocked" && !!item.leadSessionId)),
	};
}

export function leadMemories(settings: Item["settings"]) {
	if (settings.lead?.agent === "claude-code") return "Claude Code manages its own memories";
	return settings.useMemories ? "Memories requested" : "Memories off";
}

export function itemTitle(item: Summary | Item) {
	return item.title || ("promptPreview" in item ? item.promptPreview : item.prompt)?.slice(0, 100) || item.id;
}

export const cancelled = (item: Summary | Item) => item.state === "completed" && item.outcome === "cancelled";

export function attention(item: Summary | Item) {
	// Shutdown intentionally preserves the previous diagnostic for History.
	// A requested stop and a failed follow-up are still live.
	if (cancelled(item) || item.draft) return undefined;
	if (item.state === "completed") {
		// Older hosts omit the failure marker. Cancellation of a follow-up
		// retires its action only after confirmed shutdown.
		const failed = "followupFailed" in item ? item.followupFailed :
			item.error?.startsWith("Manual intervention required: Follow-up ") &&
			(!item.cancelRequested || "canCancelFollowup" in item && item.canCancelFollowup);
		return failed ? item.error : undefined;
	}
	// Running/starting diagnostics can describe automatic recovery.
	if (item.state === "in_progress" && ["starting", "running"].includes(item.phase)) return undefined;
	if (retryingShutdown(item)) {
		const reason = item.error?.split("\nStop failed: ")[0];
		return reason?.startsWith("Manual intervention required: ") ? reason : undefined;
	}
	if (item.error || item.phase === "blocked") return item.error || "Host blocked this item";
	if (eligibility(item).executable && item.dependencies?.some(d => d.outcome === "cancelled"))
		return "Prerequisite cancelled. Update dependencies to start.";
	return undefined;
}

export function laneState(view: Queue, lane: Lane) {
	const items = orderedQueueItems(view.items, lane.id).filter(i => i.state !== "completed");
	const active = items.filter(i => i.state === "in_progress");
	return { lane, items, active, drafts: items.filter(i => i.draft).length };
}

export function queueState(view: Queue) {
	const titles = new Set<string>();
	const duplicates = new Set<string>();
	for (const item of view.items) {
		const title = itemTitle(item);
		if (titles.has(title)) duplicates.add(title);
		titles.add(title);
	}
	const active = view.items.filter(i => i.state === "in_progress");
	// An owner can retain its team through a confirmed pause. The queue
	// snapshot exposes no pause receipt and can omit older owners entirely.
	const followups = view.items.filter(i => i.state === "completed" && i.canCancelFollowup);
	const followupFailure = view.queue.running ? undefined :
		followups.find(i => !cancelled(i) && /Follow-up (stop|delivery|cancel) failed:/.test(i.error ?? ""));
	const stopping = !view.queue.running && active.some(i => i.phase !== "paused" || i.cancelRequested);
	const shutdown = stopping || !!followupFailure;
	const blocked = !!followupFailure || stopping && active.some(i => i.error && i.phase !== "paused" && !retryingShutdown(i));
	return {
		duplicates, active, shutdown, stopping, followups, followupFailure,
		label: view.queue.running ? "Running" : blocked ? "Restart blocked" : stopping ? "Stopping" :
			followups.length || view.hasMore ? "Stop unconfirmed" : "Stopped",
		pending: view.items.filter(i => eligibility(i).executable).length,
		drafts: view.items.filter(i => i.state === "pending" && i.draft).length,
		alerts: view.items.filter(attention),
		history: view.items.filter(i => i.state === "completed"),
		lanes: view.lanes.map(lane => laneState(view, lane)),
	};
}

// Describe recorded facts only. The daemon decides which eligible item runs next.
export function describe(item: Summary | Item, running: boolean, group?: ReturnType<typeof laneState>, compact = false) {
	const issue = attention(item);
	const phase = item.state === "pending" && issue && !item.error ? "Blocked" :
		item.state === "completed" && item.outcome !== "cancelled" ? "Completed" :
		workQueuePhase({ ...item, error: issue && item.error }, running);
	let reason = item.error || issue;
	if (!reason && eligibility(item).executable) {
		const waiting = item.dependencies?.filter(d => d.state !== "completed" || d.outcome !== "completed");
		if (waiting?.length) {
			const names = waiting.map(d => d.title || d.id);
			reason = "Requires " + (compact && names.length > 1 ? names[0] + " and " + (names.length - 1) + " more" : names.join(", "));
		} else if (!running) reason = "Waiting for queue start";
		else if (group?.lane.paused) reason = "Lane paused";
		else if (group && group.active.length >= group.lane.maxConcurrency) reason = "All lane slots occupied";
		else if (!item.parallelisable && group?.active.some(i => !i.parallelisable))
			reason = "Waiting for serial work";
		else reason = "Awaiting host admission";
	}
	return { phase, reason, issue };
}

export function deletionBlock(view: Queue, lane: Lane) {
	if (view.lanes.length === 1) return "Keep at least one lane.";
	if (view.hasMore && !view.items.some(i => i.state === "completed")) return "The partial queue can’t confirm this lane is empty.";
	if (laneState(view, lane).items.length) return "Move or finish all work, including drafts, before deleting this lane.";
	return undefined;
}

export function laneError(view: Queue, name: string, limit: string, id?: string) {
	if (!name || [...name].length > 60 || /[\u0000-\u001f\u007f-\u009f]/u.test(name))
		return "Use 1–60 characters without control characters.";
	if (!/^\d+$/.test(limit) || Number(limit) < 1 || Number(limit) > 100)
		return "Use a whole number from 1 to 100.";
	if (!id && view.lanes.length >= 16) return "This project already has 16 lanes.";
	// The store uses SQLite NOCASE (ASCII).
	const fold = (value: string) => value.replace(/[A-Z]/g, c => c.toLowerCase());
	if (view.lanes.some(l => l.id !== id && fold(l.name) === fold(name))) return "That lane name is already in use.";
	return undefined;
}

export async function readQueue(client: PairedClient, projectId: string, signal?: AbortSignal) {
	const { body } = await client.read("getProjectWorkQueue", { projectId }, signal);
	if (body.queue?.projectId !== projectId || !Number.isSafeInteger(body.queue.revision) || body.queue.revision < 1 ||
		typeof body.queue.running !== "boolean" || !Array.isArray(body.lanes) || !Array.isArray(body.items) ||
		!body.lanes.every(l => l.projectId === projectId && l.id && typeof l.name === "string" && typeof l.paused === "boolean" &&
			Number.isInteger(l.maxConcurrency) && l.maxConcurrency > 0 && l.maxConcurrency <= 100) ||
		!body.items.every(i => i.projectId === projectId && i.id && Number.isSafeInteger(i.revision) &&
			(i.title === undefined || typeof i.title === "string") && ["pending", "in_progress", "completed"].includes(i.state) &&
			(i.state === "completed" || body.lanes.some(l => l.id === i.laneId)) &&
			(!i.dependencies || Array.isArray(i.dependencies)) && (!i.dependents || Array.isArray(i.dependents))))
		throw new HostError("getProjectWorkQueue", 0, undefined, undefined, "INCOMPATIBLE");
	body.lanes.sort((a, b) => a.position - b.position);
	return body;
}

export async function readItem(client: PairedClient, projectId: string, itemId: string, signal?: AbortSignal) {
	try {
		const { body: { item } } = await client.read("getWorkQueueItem", { projectId, itemId }, signal);
		if (item.id !== itemId || item.projectId !== projectId || !Number.isSafeInteger(item.revision))
			throw new HostError("getWorkQueueItem", 404);
		return item;
	} catch (error) {
		if (error instanceof HostError && error.status === 404 && error.body?.code === "WORK_ITEM_NOT_FOUND") return null;
		throw error;
	}
}
