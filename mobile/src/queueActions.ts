import { HostError, type PairedClient } from "./client";
import { deletionBlock, eligibility, laneError, laneState, queueState, readItem, readQueue, type Item, type Lane, type Queue } from "./queue";

export type ItemChange =
	| { kind: "remove"; item: Item }
	| { kind: "cancel"; item: Item }
	| { kind: "draft"; item: Item }
	| { kind: "move"; item: Item; laneId: string; beforeId?: string; afterId?: string; snapshot: string };

export function placement(view: Queue, item: Item, laneId: string) {
	const lane = view.lanes.find(l => l.id === laneId);
	const rows = lane ? laneState(view, lane).items : [];
	const pending = rows.filter(i => i.state === "pending");
	const index = pending.findIndex(i => i.id === item.id);
	const partial = view.hasMore && !view.items.some(i => i.state === "completed");
	const snapshot = JSON.stringify([view.queue.running, view.queue.revision, lane, partial,
		rows.map(i => [i.id, i.revision, i.position, i.state, i.draft, i.dependencies])]);
	return { lane, pending, index, partial, snapshot };
}

export function sameItem(item: Item, current?: Item | null) {
	return !!current && current.id === item.id && current.createdAt === item.createdAt && current.revision === item.revision &&
		current.state === item.state && current.laneId === item.laneId && !!current.draft === !!item.draft &&
		current.leadSessionId === item.leadSessionId && !!current.cancelRequested === !!item.cancelRequested;
}

export type QueueChange =
	| ItemChange
	| { kind: "save"; lane?: Lane; name: string; limit: string }
	| { kind: "pause"; lane: Lane }
	| { kind: "delete"; lane: Lane }
	| { kind: "toggle"; view: Queue; retry?: boolean }
	| { kind: "retry"; id: string; revision: number };

export function sameLane(current: Lane | undefined, original: Lane) {
	return current?.id === original.id && current.name === original.name &&
		current.maxConcurrency === original.maxConcurrency && current.paused === original.paused;
}

function requestedRunning(view: Queue, retry = false) {
	return retry ? view.queue.running : !view.queue.running;
}

export function impact(view: Queue, retry = false) {
	const { active, shutdown, pending, followups } = queueState(view);
	// Desktop can change admission without advancing the queue revision.
	// Retrying a running queue clears its error and can admit new work.
	const candidates = requestedRunning(view, retry) && view.items.filter(i => i.state === "pending")
		.map(i => [i.id, i.revision, i.laneId, i.draft]);
	return JSON.stringify([view.queue.revision, view.queue.running, view.queue.error, view.hasMore, shutdown, pending,
		active.map(i => [i.id, i.leadSessionId, i.cancelRequested]),
		followups.map(i => [i.id, i.revision, i.leadSessionId, i.cancelRequested, i.error]),
		candidates, view.lanes.map(l => [l.id, l.paused, l.maxConcurrency])]);
}

class Changed extends Error {}
export interface Outcome { ok: boolean; message: string; unsupported?: string }

function failure(error: unknown, operation: string) {
	if (error instanceof Changed) return error.message || "The queue changed. Review the latest values.";
	if (error instanceof HostError) {
		if (error.unsupported) return "Update AO on the host to use " + error.operation + ".";
		if (error.body?.code === "WORK_QUEUE_ITEM_REQUIRED") return "Remove the links in Dependent work before deleting this item.";
		if (error.body?.code === "WORK_ITEM_NOT_FOUND") return "This item was deleted on the host.";
		if (error.operation === "moveWorkQueueItem" && error.body?.code === "INVALID_JSON")
			return "Update AO on the host to support guarded Move down.";
		if (error.body?.code === "WORK_QUEUE_LANE_NAME_TAKEN") return "That lane name is already in use.";
		if (error.body?.code === "WORK_QUEUE_REPLACEMENT_REQUIRED") return "This launch needs replacement. Review it on Desktop.";
		if (error.body?.code === "WORK_QUEUE_DELIVERY_UNKNOWN") return "Delivery is uncertain. Verify the original receipt on Desktop.";
		if (error.status === 409 || error.failure === "STALE") return "The host state changed. Review before trying again.";
		if (error.status >= 400 && error.status < 500 && error.status !== 408) return operation + " was rejected by the host.";
	}
	return operation + " could not be confirmed. Check the latest host state.";
}

// A rename can deliver its own invalidation before the HTTP response.
// Let foreground reconciliation settle on this same connection before
// checking the renamed lane. Never replay a write or wait across reconnect.
async function afterRename(client: PairedClient, project: string, signal: AbortSignal) {
	if (!client.writable && !signal.aborted && !client.signal.aborted) {
		await new Promise<void>(resolve => {
			const done = () => {
				clearTimeout(timer);
				unsubscribe();
				signal.removeEventListener("abort", done);
				resolve();
			};
			const timer = setTimeout(done, 3000);
			const unsubscribe = client.observeReadiness(done);
			signal.addEventListener("abort", done, { once: true });
		});
	}
	if (!client.writable || signal.aborted) throw new Changed();
	const version = client.version;
	return { version, view: await readQueue(client, project, signal) };
}

// The lane endpoints have no revision argument. Compare the reviewed fields
// immediately before each write, including between rename and concurrency.
export async function applyChange(client: PairedClient, projectId: string, change: QueueChange,
	signal: AbortSignal): Promise<Outcome> {
	let step = "Queue refresh";
	let saved = "";
	let version = client.version;
	try {
		if (!client.writable || signal.aborted) throw new Changed("Reconnect and refresh before changing the queue.");
		if ("item" in change) {
			const itemId = change.item.id;
			const item = await readItem(client, projectId, itemId, signal);
			if (!item) throw new Changed("This item was deleted on the host.");
			if (!sameItem(change.item, item)) throw new Changed(item.state === "in_progress" ? "Work was admitted or changed. Check the lead and status." :
				item.state === "completed" ? "Work finished. History retained." : "The item changed. Review the latest revision.");
			const path = { projectId, itemId };
			const revision = item.revision;
			if (change.kind === "cancel") {
				if (item.state === "completed") {
					const view = await readQueue(client, projectId, signal);
					if (!view.items.some(i => i.id === item.id && i.revision === revision && i.canCancelFollowup)) throw new Changed();
				} else if (item.state !== "in_progress" || item.cancelRequested) throw new Changed();
				step = "Cancellation";
				if (!(await client.write("cancelWorkQueueItem", { ...path, body: { revision } }, version, signal)).body.ok) throw new Error();
				return { ok: true, message: "Cancellation requested. Check the host for confirmation." };
			}
			if (!eligibility(item).editable) throw new Changed();
			if (change.kind === "remove") {
				if (item.dependents?.length) throw new Changed("Remove the links in Dependent work before deleting this item.");
				step = "Deletion";
				if (!(await client.write("deleteWorkQueueItem", { ...path, revision }, version, signal)).body.ok) throw new Error();
				return { ok: true, message: "Work item deleted." };
			}
			if (change.kind === "draft") {
				if (item.draft) throw new Changed();
				step = "Return to draft";
				// Omitted settings, group, links and attachments stay with this host item.
				const { body } = await client.write("returnWorkQueueDraft", { ...path, body: {
					revision, draft: true, title: item.title ?? "", prompt: item.prompt, laneId: item.laneId,
				} }, version, signal);
				if (body.item?.id !== itemId || !body.item.draft || body.item.revision <= revision) throw new Error();
				return { ok: true, message: "Returned to draft." };
			}
			const { laneId, beforeId, afterId } = change;
			const view = await readQueue(client, projectId, signal);
			const target = placement(view, item, laneId);
			if (!target.lane || change.snapshot !== target.snapshot ||
				JSON.stringify(change.item.dependencies) !== JSON.stringify(item.dependencies) ||
				beforeId && !target.pending.some(i => i.id === beforeId && i.id !== itemId))
				throw new Changed("The lane or order changed. Choose a position again.");
			step = "Move";
			if (!(await client.write("moveWorkQueueItem", { ...path, body: { laneId, revision, beforeId, afterId } }, version, signal)).body.ok)
				throw new Error();
			return { ok: true, message: "Moved to " + target.lane.name + "." };
		}
		if (change.kind === "retry") {
			const item = await readItem(client, projectId, change.id, signal);
			if (!item || item.revision !== change.revision || !eligibility(item).retry) throw new Changed();
			step = "Retry";
			const { body } = await client.write("retryWorkQueueItem", {
				projectId, itemId: item.id, body: { revision: item.revision },
			}, version, signal);
			if (!body.ok) throw new Error();
			return { ok: true, message: "Retry requested. Check the host status below." };
		}
		const view = await readQueue(client, projectId, signal);
		if (change.kind === "toggle") {
			if (impact(view, change.retry) !== impact(change.view, change.retry) || queueState(view).shutdown) throw new Changed();
			if (change.retry && !view.queue.error) throw new Changed();
			const running = requestedRunning(view, change.retry);
			step = change.retry ? "Queue retry" : running ? "Queue start" : "Queue stop";
			const { body } = await client.write("setProjectWorkQueueRunning", {
				projectId, body: { running, revision: view.queue.revision },
			}, version, signal);
			if (body.queue?.projectId !== projectId || body.queue.running !== running) throw new Error();
			return { ok: true, message: step + " requested." };
		}
		const { lane } = change;
		if (lane && !sameLane(view.lanes.find(l => l.id === lane.id), lane)) throw new Changed();
		if (change.kind === "delete" || change.kind === "pause") {
			const target = { projectId, laneId: change.lane.id };
			if (change.kind === "delete") {
				const reason = deletionBlock(view, change.lane);
				if (reason) throw new Changed(reason);
				step = "Lane deletion";
				if (!(await client.write("deleteWorkQueueLane", target, version, signal)).body.ok) throw new Error();
				return { ok: true, message: "Lane deleted. History retained." };
			}
			const paused = !change.lane.paused;
			step = paused ? "Lane pause" : "Lane resume";
			if (!(await client.write("setWorkQueueLanePaused", { ...target, body: { paused } }, version, signal)).body.ok)
				throw new Error();
			return { ok: true, message: paused ? "Lane paused. Active work continues." : "Lane resumed." };
		}
		const { name, limit } = change;
		const maxConcurrency = Number(limit);
		const error = laneError(view, name, limit, lane?.id);
		if (error) throw new Changed(error);
		if (!lane) {
			step = "Lane creation";
			const { body } = await client.write("createWorkQueueLane", { projectId, body: { name, maxConcurrency } }, version, signal);
			if (body.lane?.projectId !== projectId || body.lane.name !== name || body.lane.maxConcurrency !== maxConcurrency)
				throw new Error();
			return { ok: true, message: "Created " + name + " · Max " + maxConcurrency };
		}
		const path = { projectId, laneId: lane.id };
		if (lane.name !== name) {
			step = "Rename";
			if (!(await client.write("renameWorkQueueLane", { ...path, body: { name } }, version, signal)).body.ok)
				throw new Error();
			saved = "Renamed to “" + name + "”. ";
		}
		if (maxConcurrency !== lane.maxConcurrency) {
			step = "Concurrency change";
			if (saved) {
				const fresh = await afterRename(client, projectId, signal);
				version = fresh.version;
				if (!sameLane(fresh.view.lanes.find(l => l.id === lane.id), { ...lane, name })) throw new Changed();
			}
			if (!(await client.write("setWorkQueueLaneConcurrency", { ...path, body: { maxConcurrency } }, version, signal)).body.ok)
				throw new Error();
			saved += "Max concurrency set to " + limit + ".";
		}
		return { ok: true, message: saved };
	} catch (error) {
		return { ok: false, message: saved + (saved ? "Concurrency was not confirmed. " : "") + failure(error, step),
			unsupported: error instanceof HostError && error.unsupported ? error.operation : undefined };
	}
}
