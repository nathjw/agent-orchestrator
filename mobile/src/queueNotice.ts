import type { Item, Lane, Queue, Summary } from "./queue";
import type { DeletedItem, QueueChange, RemoveItem } from "./queueActions";

type Change = Exclude<QueueChange, RemoveItem | { kind: "toggle" }> | { kind: "remove"; item: DeletedItem };

export interface Receipt {
	change: Change;
	message: string;
	destination?: Lane;
}

export function receiptLane({ change, destination }: Receipt) {
	if ("item" in change) return undefined;
	return change.kind === "create" ? destination : change.lane;
}

// The detail and the summary can arrive in either order. Check only facts
// asserted by the receipt, not incidental changes to the rest of the queue.
export function matchesItem({ change }: Receipt, row: Summary | Item | null, fresh: boolean) {
	if (!("item" in change)) return true;
	if (!row || row.id !== change.item.id || row.createdAt !== change.item.createdAt) return false;
	// A cached revision can still describe the state before the write.
	if (!fresh && row.revision <= change.item.revision) return true;
	switch (change.kind) {
		case "draft": return row.state === "pending" && !!row.draft;
		case "move": return row.laneId === change.laneId;
		case "retry": return !row.draft && row.state !== "completed";
		case "cancel": return change.item.state === "completed" ? row.state === "completed" :
			row.state === "in_progress" && !!row.cancelRequested;
		case "remove": return false;
	}
}

export function matchesQueue(receipt: Receipt, view: Queue, fresh: boolean) {
	const { change, destination } = receipt;
	if ("item" in change) {
		const row = view.items.find(i => i.id === change.item.id);
		if (change.kind === "remove") return !row;
		if (change.kind === "move") {
			const lane = view.lanes.find(l => l.id === change.laneId);
			if (!lane || lane.createdAt !== destination?.createdAt) return false;
			if (fresh && row?.state === "pending") {
				const neighbour = (id?: string) => view.items.find(i => i.id === id && i.laneId === lane.id && i.state === "pending");
				const before = neighbour(change.beforeId);
				const after = neighbour(change.afterId);
				if (before && row.position >= before.position || after && row.position <= after.position) return false;
			}
		}
		return row ? matchesItem(receipt, row, fresh) : view.hasMore;
	}
	const original = receiptLane(receipt);
	const current = view.lanes.find(l => l.id === original?.id);
	if (!fresh) return !current ? change.kind === "create" || change.kind === "delete" : current.createdAt === original?.createdAt;
	if (change.kind === "delete") return !current;
	if (!current || current.createdAt !== original?.createdAt) return false;
	if (change.kind === "pause") return current.paused !== change.lane.paused;
	return current.name === change.name && current.maxConcurrency === Number(change.limit);
}
