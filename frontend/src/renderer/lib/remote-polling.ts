import type { QueryClient } from "@tanstack/react-query";

// Only a delivered SSE frame proves this client's connection to this host is live.
// The transport invalidates the affected queries on every transition, causing
// React Query to recompute their intervals even if their data hasn't changed.
const liveHosts = new WeakMap<QueryClient, Set<string>>();

export function setRemoteEventsLive(client: QueryClient, hostId: string, live: boolean) {
	if (!live) {
		liveHosts.get(client)?.delete(hostId);
		return;
	}
	let hosts = liveHosts.get(client);
	if (!hosts) liveHosts.set(client, hosts = new Set());
	hosts.add(hostId);
}

export function remoteEventsLive(client: QueryClient, hostId?: string) {
	return Boolean(hostId && liveHosts.get(client)?.has(hostId));
}

export function taskPollInterval(client: QueryClient, hostId?: string, fallback = 2_000) {
	return remoteEventsLive(client, hostId) ? 30_000 : fallback;
}
