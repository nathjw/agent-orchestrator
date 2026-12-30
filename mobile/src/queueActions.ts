import { HostError, StaleWrite, type PairedClient, type WriteGuard } from "./client";
import { deletionBlock, eligibility, laneError, laneState, queueState, readItem, readQueue, type Item, type Lane, type Queue, type Summary } from "./queue";

// Only a local bridge refusal can repeat the reads. A posted write, even
// one returning STALE, may already have taken effect on the host.
export async function withQueueGuard<T>(client: PairedClient, project: string, signal: AbortSignal,
	check: (guard: WriteGuard) => Promise<T>): Promise<T> {
	const continuity = client.continuity;
	for (let retry = 0; ; retry++) {
		if (signal.aborted || !client.writable || client.continuity !== continuity) throw new StaleWrite("queue");
		const guard = client.guard(project, []);
		try {
			if (!guard.current()) throw new HostError("queue", 403);
			return await check(guard);
		} catch (error) {
			if (!(error instanceof StaleWrite) || retry >= 2) throw error;
		} finally {
			guard.dispose();
		}
	}
}

export type RemoveItem = { kind: "remove"; item: Item; view: Queue };
export type DeletedItem = Pick<Item, "projectId" | "id" | "createdAt" | "revision"> & { continuity: number };

export type ItemChange =
	| { kind: "retry"; item: Item; view: Queue }
	| RemoveItem
	| { kind: "cancel"; item: Item; view: Queue }
	| { kind: "draft"; item: Item; view: Queue }
	| { kind: "move"; item: Item; laneId: string; beforeId?: string; afterId?: string; snapshot: string };

function scheduling(row: Summary) {
	return [row.id, row.createdAt, row.revision, row.laneId, row.position, row.state, row.phase, row.draft,
		row.parallelisable, row.dependencies, row.leadSessionId, row.cancelRequested, row.error];
}

function laneImpact(view: Queue, id: string) {
	const lane = view.lanes.find(l => l.id === id);
	return [view.queue.running, view.queue.error, lane, lane && laneState(view, lane).items.filter(i => !i.draft).map(scheduling)];
}

export function placement(view: Queue, item: Item, laneId: string) {
	const lane = view.lanes.find(l => l.id === laneId);
	const rows = lane ? laneState(view, lane).items : [];
	const pending = rows.filter(i => i.state === "pending");
	const index = pending.findIndex(i => sameItem(item, i));
	const partial = view.hasMore && !view.items.some(i => i.state === "completed");
	const snapshot = JSON.stringify([view.queue.running, view.queue.error, lane, partial, rows.map(scheduling),
		item.laneId !== laneId && laneImpact(view, item.laneId)]);
	return { lane, pending, index, partial, snapshot };
}

export function sameItem(item: Item, current?: Item | Summary | null) {
	return !!current && current.projectId === item.projectId && current.id === item.id && current.createdAt === item.createdAt &&
		current.revision === item.revision && current.state === item.state && current.laneId === item.laneId && !!current.draft === !!item.draft &&
		current.outcome === item.outcome && current.leadSessionId === item.leadSessionId && !!current.cancelRequested === !!item.cancelRequested &&
		current.position === item.position && current.phase === item.phase && current.error === item.error &&
		current.taskGroupId === item.taskGroupId && current.title === item.title &&
		JSON.stringify([current.dependencies, current.dependents]) === JSON.stringify([item.dependencies, item.dependents]);
}

// Activity timestamps change without affecting a reviewed brief. Include
// the original files even when the phone has removed one from its copy.
export function itemContent(item: Item) {
	return JSON.stringify([item.title, item.prompt, item.attachments, item.category, item.parallelisable, item.settings,
		item.taskGroupId, item.raisedByAgent, item.dependencyIds, item.laneId, item.position, item.orchestratorId]);
}

export function sameRequest(item: Item, current: Item) {
	return sameItem(item, current) && itemContent(item) === itemContent(current);
}

export function canCancelFollowup(item: Item, view: Queue) {
	return item.state === "completed" && view.items.some(i => sameItem(item, i) && i.canCancelFollowup);
}

export type QueueChange =
	| ItemChange
	| { kind: "create"; name: string; limit: string }
	| { kind: "save"; lane: Lane; view: Queue; name: string; limit: string }
	| { kind: "pause"; lane: Lane; view: Queue }
	| { kind: "delete"; lane: Lane }
	| { kind: "toggle"; view: Queue; retry?: boolean };

export function sameLane(current: Lane | undefined, original: Lane) {
	return current?.id === original.id && current.projectId === original.projectId &&
		current.createdAt === original.createdAt && current.name === original.name &&
		current.maxConcurrency === original.maxConcurrency && current.paused === original.paused;
}

function requestedRunning(view: Queue, retry = false) {
	return retry ? view.queue.running : !view.queue.running;
}

export function impact(view: Queue, retry = false) {
	const { active, shutdown, pending, followups } = queueState(view);
	// Desktop can change admission without advancing the queue revision.
	// Retrying a running queue clears its error and can admit new work.
	const candidates = requestedRunning(view, retry) && view.items.filter(i => eligibility(i).executable).map(scheduling);
	return JSON.stringify([view.queue.revision, view.queue.running, view.queue.error, view.hasMore, shutdown, pending,
		active.map(scheduling), followups.map(scheduling),
		candidates, view.lanes.map(l => [l.id, l.createdAt, l.paused, l.maxConcurrency])]);
}

class Changed extends Error {}
type LaneEdit = Pick<Lane, "name" | "maxConcurrency"> | Pick<Lane, "paused">;

export interface Outcome {
	ok: boolean;
	message: string;
	unsupported?: string;
	createdLane?: Lane;
	movedTo?: Lane;
	removed?: DeletedItem;
	laneReview?: { uncertain: boolean; edit: LaneEdit };
}

function failure(error: unknown, operation: string) {
	if (error instanceof StaleWrite) return "Couldn’t verify the queue. Nothing sent. Refresh and check again.";
	if (error instanceof Changed) return error.message || "The queue changed. Review the latest values.";
	if (error instanceof HostError) {
		if (error.unsupported) return "Update AO on the host to use " + error.operation + ".";
		if (error.body?.code === "WORK_QUEUE_ITEM_REQUIRED") return "Remove the links in Dependent work before deleting this item.";
		if (error.body?.code === "WORK_ITEM_NOT_FOUND") return "This item was deleted on the host.";
		if (error.operation === "moveWorkQueueItem" && error.body?.code === "INVALID_JSON")
			return "Update AO on the host to support guarded Move down.";
		if (error.body?.code === "PROJECT_ARCHIVED") return "Restore this project before changing its queue.";
		if (error.body?.code === "WORK_QUEUE_LANE_NAME_TAKEN") return "That lane name is already in use.";
		if (error.body?.code === "WORK_QUEUE_REPLACEMENT_REQUIRED") return "This launch needs replacement. Review it on Desktop.";
		if (error.body?.code === "WORK_QUEUE_DELIVERY_UNKNOWN") return "Delivery is uncertain. Verify the original receipt on Desktop.";
		if (error.status === 409 || error.failure === "STALE") return "The host state changed. Review before trying again.";
		if (error.status >= 400 && error.status < 500 && error.status !== 408) return operation + " was rejected by the host.";
	}
	return operation + " could not be confirmed. Check the latest host state.";
}

async function updateLane(client: PairedClient, lane: Lane, edit: LaneEdit,
	guard: WriteGuard, signal: AbortSignal): Promise<Outcome> {
	const { id, projectId, createdAt, name, maxConcurrency, paused } = lane;
	const reviewed = { id, projectId, createdAt, name, maxConcurrency, paused };
	try {
		const { body } = await client.write("updateWorkQueueLane", {
			projectId, laneId: id, body: { reviewed, ...edit },
		}, guard, signal);
		if (body.ok !== true) throw new Error();
		return { ok: true, message: "paused" in edit ?
			(edit.paused ? "Lane paused" : "Lane resumed") : "Lane changes saved" };
	} catch (error) {
		if (error instanceof StaleWrite) throw error;
		if (error instanceof HostError && error.unsupported)
			return { ok: false, message: "Update AO on the host to edit or pause lanes safely." };
		const conflict = error instanceof HostError && error.body?.code === "WORK_QUEUE_LANE_CHANGED";
		if (!conflict && error instanceof HostError && error.status >= 400 && error.status < 500 && error.status !== 408)
			return { ok: false, message: failure(error, "Lane update") };
		return { ok: false, message: conflict ? "Lane changed on the host" : "Lane update could not be confirmed.",
			laneReview: { uncertain: !conflict, edit } };
	}
}

export async function applyChange(client: PairedClient, projectId: string, change: QueueChange,
	signal: AbortSignal): Promise<Outcome> {
	let step = "Queue refresh";
	try {
		return await withQueueGuard(client, projectId, signal, checked);
	} catch (error) {
		return { ok: false, message: failure(error, step),
			unsupported: error instanceof HostError && error.unsupported ? error.operation : undefined };
	}
	async function checked(guard: WriteGuard): Promise<Outcome> {
		step = "Queue refresh";
		if ("item" in change) {
			const itemId = change.item.id;
			const item = await readItem(client, projectId, itemId, signal);
			if (!item) throw new Changed("This item was deleted on the host.");
			if (change.kind === "remove" && item.dependents?.length)
				throw new Changed("Remove the links in Dependent work before deleting this item.");
			if (!sameRequest(change.item, item)) throw new Changed(item.state === "in_progress" ? "Work was admitted or changed. Check the lead and status." :
				item.state === "completed" ? "Work finished. History retained." : "The item changed. Review the latest revision.");
			const view = await readQueue(client, projectId, signal);
			const summary = view.items.find(i => i.id === itemId);
			if (summary ? !sameItem(item, summary) : !view.hasMore) throw new Changed("The item changed. Review the latest revision.");
			if (change.kind !== "move" && !item.draft && item.state !== "completed") {
				const lane = change.view.lanes.find(l => l.id === item.laneId);
				if (!lane || !sameLane(view.lanes.find(l => l.id === lane.id), lane) ||
					view.queue.running !== change.view.queue.running || view.queue.error !== change.view.queue.error)
					throw new Changed("The queue or lane changed. Review the current status.");
			}
			const path = { projectId, itemId };
			const revision = item.revision;
			if (change.kind === "retry") {
				if (!eligibility(item).retry) throw new Changed();
				step = "Retry";
				if ((await client.write("retryWorkQueueItem", { ...path, body: { revision } }, guard, signal)).body.ok !== true) throw new Error();
				return { ok: true, message: "Retry requested" };
			}
			if (change.kind === "cancel") {
				if (item.state === "completed") {
					if (!canCancelFollowup(item, view)) throw new Changed();
				} else if (item.state !== "in_progress" || item.cancelRequested) throw new Changed();
				step = "Cancellation";
				if ((await client.write("cancelWorkQueueItem", { ...path, body: { revision } }, guard, signal)).body.ok !== true) throw new Error();
				return { ok: true, message: "Cancellation requested" };
			}
			if (!eligibility(item).editable) throw new Changed();
			if (change.kind === "remove") {
				step = "Deletion";
				if ((await client.write("deleteWorkQueueItem", { ...path, revision }, guard, signal)).body.ok !== true) throw new Error();
				return { ok: true, message: "Work item deleted.",
					removed: { projectId, id: itemId, createdAt: item.createdAt, revision, continuity: guard.continuity } };
			}
			if (change.kind === "draft") {
				if (item.draft) throw new Changed();
				step = "Return to draft";
				// Omitted settings, group, links and attachments stay with this host item.
				const { body } = await client.write("returnWorkQueueDraft", { ...path, body: {
					revision, draft: true, title: item.title ?? "", prompt: item.prompt, laneId: item.laneId,
				} }, guard, signal);
				if (body.item?.id !== itemId || body.item.projectId !== projectId || body.item.createdAt !== item.createdAt ||
					body.item.draft !== true || !Number.isSafeInteger(body.item.revision) || body.item.revision <= revision) throw new Error();
				return { ok: true, message: "Returned to draft" };
			}
			const { laneId, beforeId, afterId } = change;
			const target = placement(view, item, laneId);
			const neighbour = target.index + 1;
			if (!target.lane || change.snapshot !== target.snapshot ||
				afterId && (target.index < 0 || target.pending[neighbour]?.id !== afterId ||
					target.pending[neighbour + 1]?.id !== beforeId || target.partial && !beforeId) ||
				beforeId && !target.pending.some(i => i.id === beforeId && i.id !== itemId))
				throw new Changed("The lane or order changed. Choose a position again.");
			step = "Move";
			if ((await client.write("moveWorkQueueItem", { ...path, body: { laneId, revision, beforeId, afterId } }, guard, signal)).body.ok !== true)
				throw new Error();
			return { ok: true, message: "Item moved", movedTo: target.lane };
		}
		const view = await readQueue(client, projectId, signal);
		if (change.kind === "pause" || change.kind === "save") {
			const lane = change.lane;
			if (!lane.createdAt || !sameLane(view.lanes.find(l => l.id === lane.id), lane)) throw new Changed("Lane changed on the host.");
			const edit = change.kind === "pause" ? { paused: !lane.paused } : { name: change.name, maxConcurrency: Number(change.limit) };
			if ((change.kind === "pause" || Number(change.limit) !== lane.maxConcurrency) &&
				JSON.stringify(laneImpact(change.view, lane.id)) !== JSON.stringify(laneImpact(view, lane.id)))
				throw new Changed("The queue or work in this lane changed. Check the lane before saving.");
			if (change.kind === "save") {
				const error = laneError(view, change.name, change.limit, lane.id);
				if (error) throw new Changed(error);
			}
			return updateLane(client, lane, edit, guard, signal);
		}
		if (change.kind === "toggle") {
			if (impact(view, change.retry) !== impact(change.view, change.retry) || queueState(view).shutdown) throw new Changed();
			if (change.retry && !view.queue.error) throw new Changed();
			const running = requestedRunning(view, change.retry);
			step = change.retry ? "Queue retry" : running ? "Queue start" : "Queue stop";
			const { body } = await client.write("setProjectWorkQueueRunning", {
				projectId, body: { running, revision: view.queue.revision },
			}, guard, signal);
			if (body.queue?.projectId !== projectId || body.queue.running !== running) throw new Error();
			return { ok: true, message: step + " requested." };
		}
		if (change.kind === "delete") {
			const lane = change.lane;
			if (!lane.createdAt || !sameLane(view.lanes.find(l => l.id === lane.id), lane)) throw new Changed();
			const reason = deletionBlock(view, lane);
			if (reason) throw new Changed(reason);
			step = "Lane deletion";
			if ((await client.write("deleteWorkQueueLane", { projectId, laneId: lane.id }, guard, signal)).body.ok !== true) throw new Error();
			return { ok: true, message: "Lane deleted" };
		}
		const { name, limit } = change;
		const maxConcurrency = Number(limit);
		const error = laneError(view, name, limit);
		if (error) throw new Changed(error);
		step = "Lane creation";
		const { body } = await client.write("createWorkQueueLane", { projectId, body: { name, maxConcurrency } }, guard, signal);
		if (body.lane?.projectId !== projectId || !body.lane.id || !body.lane.createdAt || body.lane.name !== name || body.lane.maxConcurrency !== maxConcurrency)
			throw new Error();
		return { ok: true, createdLane: body.lane, message: "Lane created" };
	}
}
