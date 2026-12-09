import type { QueryClient, QueryKey } from "@tanstack/react-query";

// A batch only defers event-driven list refreshes for its own client and host.
// Polling and explicit single-task actions retain their normal behavior.
const batches = new WeakMap<QueryClient, Map<string, WorkspaceRefreshBatch>>();

export type WorkspaceRefreshBatch = {
	hostId: string;
	beforeRefresh: (callback: () => void) => void;
	afterRefresh: (callback: () => void) => void;
	finish: () => Promise<void>;
};

export function workspaceRefreshDeferred(client: QueryClient, key: QueryKey): boolean {
	return key[0] === "remote-workspaces" && typeof key[1] === "string"
		&& batches.get(client)?.has(key[1]) === true;
}

export function beginWorkspaceRefreshBatch(client: QueryClient, hostId: string): WorkspaceRefreshBatch {
	let hosts = batches.get(client);
	if (!hosts) batches.set(client, hosts = new Map());
	if (hosts.has(hostId)) throw new Error("An archive batch is already running on this host.");
	const before: (() => void)[] = [];
	const callbacks: (() => void)[] = [];
	let finishing: Promise<void> | undefined;
	const batch: WorkspaceRefreshBatch = {
		hostId,
		beforeRefresh: (callback) => before.push(callback),
		afterRefresh: (callback) => callbacks.push(callback),
		finish: () => finishing ??= (async () => {
			// Release before fetching: events arriving during reconciliation must
			// still request a catch-up if the read predates them.
			hosts.delete(hostId);
			for (const callback of before) callback();
			try {
				await client.invalidateQueries({ queryKey: ["remote-workspaces", hostId] });
			} finally {
				for (const callback of callbacks) callback();
			}
		})(),
	};
	hosts.set(hostId, batch);
	return batch;
}
