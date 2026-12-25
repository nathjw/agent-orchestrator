import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { Run } from "../lib/workflow-run";
import { useConnectedHosts } from "./useHostConnection";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";

export const taskWorkflowKey = (sessionId: string, hostId?: string) => ["task-workflow", hostId, sessionId];

/** Shared by cards and inspectors; retained history is readable after archive. */
export function useTaskWorkflow(sessionId: string, hostId?: string, live = true) {
	const hosts = useConnectedHosts();
	const connected = !hostId || hosts.includes(hostId);
	return useQuery({
		queryKey: taskWorkflowKey(sessionId, hostId),
		enabled: connected && live,
		refetchInterval: connected && live ? 5000 : false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/workflow", { params: { path: { sessionId } } },
			);
			if (error) throw apiErrorException(error);
			return data.task;
		},
	});
}

/** One observer owns both the compact and expanded inspector. */
export function useWorkflowRun(id: string, hostId?: string, enabled = true) {
	const hosts = useConnectedHosts();
	const connected = !hostId || hosts.includes(hostId);
	const cache = useQueryClient();
	const queryKey = ["workflow-run", hostId, id];
	const query = useQuery({
		queryKey,
		retry: false,
		staleTime: 0,
		enabled: enabled && connected,
		refetchInterval: enabled && connected ? 5000 : false,
		queryFn: async ({ signal }) => {
			const previous = cache.getQueryData<Run>(queryKey);
			const knownSnapshot = previous?.topology ? previous.snapshot : undefined;
			const path = { sessionId: id };
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/workflow/run",
				{ signal, params: knownSnapshot ? { path, query: { knownSnapshot } } : { path } },
			);
			if (error) throw apiErrorException(error);
			if (data.graphAvailable && !data.topology && knownSnapshot && data.snapshot === knownSnapshot &&
				data.run === previous?.run && data.epoch === previous.epoch) {
				return { ...data, topology: previous?.topology };
			}
			return data;
		},
	});
	return { query, connected };
}

// Retain the window being read when a poll advances the journal. Only
// the live response supplies pending work, permissions and current targets.
export type HistoryPage = { before: number; data: Run };
export function withHistory(live: Run, pages: HistoryPage[], reading?: Run) {
	const pinned = reading && reading !== live && live.truncated ? reading : undefined;
	if (!pages.length && !pinned) return { run: live };
	// A page reports the current run revision, even when its journal stops
	// much earlier. Its request cursor is the exclusive upper bound.
	const windows = [...pages];
	if (pinned) windows.push({ before: pinned.revision + 1, data: pinned });
	windows.sort((a, b) => b.before - a.before);
	let oldest = live.olderBefore ?? 0;
	let gapBefore: number | undefined;
	for (const { before, data } of windows) {
		if (before < oldest) gapBefore ??= oldest;
		oldest = Math.min(oldest, data.olderBefore ?? 0);
	}
	const sources = windows.reverse().map(page => page.data);
	sources.push(live);
	const steps = new Map<string, Run["steps"][number]>();
	const events = new Map<number, NonNullable<Run["events"]>[number]>();
	const groups = new Map<string, NonNullable<Run["groups"]>[number]>();
	const reviews = new Map<string, NonNullable<Run["reviews"]>[number]>();
	for (const source of sources) {
		for (const s of source.steps) {
			const key = s.effectKey ?? JSON.stringify([s.path, s.attempt, s.revision]);
			if (source !== live && !["settled", "retired", "superseded", "delivered", "cancelled"].includes(s.status)) continue;
			steps.set(key, s);
		}
		for (const event of source.events ?? []) events.set(event.revision, event);
		for (const group of source.groups ?? []) groups.set(group.id, group);
		for (const review of source.reviews ?? []) {
			// A historical match never establishes currency after a head change.
			if (source !== live && review.comparison === "matching") {
				const pr = live.pullRequests?.find(p => p.url === review.pr);
				const changed = (pr?.head && review.head && pr.head !== review.head) ||
					(pr?.base && review.base && pr.base !== review.base);
				reviews.set(review.id, { ...review, comparison: changed ? "superseded" : "unknown" });
			} else reviews.set(review.id, review);
		}
	}
	const byRevision = (a: { revision: number }, b: { revision: number }) => a.revision - b.revision;
	// Live inspection always includes open commands. A newly settled command
	// keeps its request revision and may immediately fall outside that window.
	// Refresh its original page once, even if the journal itself has no gaps.
	const refreshBefore = windows.find(({ data }) => data.revision < live.revision && data.steps.some(s =>
		s.effectKey && !steps.has(s.effectKey) && s.revision >= (data.olderBefore ?? 0)))?.before;
	const run: Run = { ...live, events: [...events.values()].sort(byRevision), steps: [...steps.values()].sort(byRevision),
		groups: [...groups.values()], reviews: [...reviews.values()], olderBefore: oldest || undefined };
	return { run, gapBefore, refreshBefore };
}
