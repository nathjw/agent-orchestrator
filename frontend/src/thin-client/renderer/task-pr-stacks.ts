import { useQuery, useQueryClient } from "@tanstack/react-query";
import { prStackQueryKey, prStackQueryOptions } from "../../renderer/hooks/usePRStack";
import type { SessionPRReference, SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prBrowserUrl, prDisplayKey } from "../../renderer/lib/pr-display";
import type { PRStack, PRStackInfo } from "../../renderer/lib/pr-stack";

export type TaskPR = SessionPRSummary | SessionPRReference;
type StackRead = { sourceKey: string; data?: PRStackInfo; dataUpdatedAt: number };
export const BOARD_STACK_REFRESH_MS = 5 * 60_000;

export function taskPRKey(pr: TaskPR) {
	return prDisplayKey({ url: "state" in pr ? prBrowserUrl(pr) : pr.url, number: pr.number });
}

function newestObservations(reads: StackRead[]) {
	const newest = new Map<string, StackRead>();
	for (const read of [...reads].sort((a, b) => b.dataUpdatedAt - a.dataUpdatedAt)) {
		if (!read.data) continue;
		// A complete stack observes every layer; an empty result observes only
		// its source PR. Failed reads without data cannot remove membership.
		const keys = read.data.stack ? read.data.stack.layers.map(prDisplayKey) : [read.sourceKey];
		for (const key of keys) if (!newest.has(key)) newest.set(key, read);
	}
	return newest;
}

function taskPRsByURL(prs: TaskPR[]) {
	const linked = new Map<string, TaskPR>();
	const summaries = new Map(prs.flatMap((pr) => "state" in pr ? [[pr.url, pr] as const] : []));
	for (const pr of prs) {
		const key = taskPRKey("state" in pr ? pr : summaries.get(pr.url) ?? pr);
		if (!linked.has(key) || "state" in pr) linked.set(key, pr);
	}
	return linked;
}

/** Preserve the provider's layer order, including dependencies outside this task. */
export function groupTaskPRs(prs: TaskPR[], reads: StackRead[]) {
	const linked = taskPRsByURL(prs);
	const assigned = new Set<string>();
	const ordered = new Map<string, TaskPR>();
	const stacks = new Map<string, PRStack>();
	const observations = newestObservations(reads);
	// Several PRs can describe the same stack. Prefer its freshest snapshot.
	for (const read of [...reads].sort((a, b) => b.dataUpdatedAt - a.dataUpdatedAt)) {
		const stack = read.data?.stack;
		if (!stack) continue;
		if (!stacks.has(stack.url)) stacks.set(stack.url, stack);
	}
	const sortedStacks = [...stacks.values()]
		.map((stack) => ({ ...stack, layers: stack.layers.filter((layer) => observations.get(prDisplayKey(layer))?.data?.stack?.url === stack.url) }))
		.filter((stack) => stack.layers.some((layer) => linked.has(prDisplayKey(layer))))
		.sort((a, b) => a.url.localeCompare(b.url));
	for (const stack of sortedStacks) {
		for (const layer of stack.layers) {
			const key = prDisplayKey(layer);
			assigned.add(key);
			const pr = linked.get(key);
			if (pr) ordered.set(key, pr);
		}
	}
	for (const [key, pr] of linked) ordered.set(key, pr);
	return {
		linked,
		stacks: sortedStacks,
		others: [...linked.values()].filter((pr) => !assigned.has(taskPRKey(pr))),
		ordered: [...ordered.values()],
	};
}

export type TaskPRGroups = ReturnType<typeof groupTaskPRs>;

export function useTaskPRStacks(prs: TaskPR[], hostId?: string, enabled = true, refreshInterval = 60_000) {
	const queryClient = useQueryClient();
	const remote = import.meta.env.VITE_AO_THIN_CLIENT === "1" && Boolean(hostId);
	const unique = [...taskPRsByURL(prs).values()];
	// References can match returned layers, but cannot initiate a tracked read.
	const tracked = unique.filter((pr): pr is SessionPRSummary => "state" in pr && pr.provider === "github" && Boolean(pr.url))
		.sort((a, b) => taskPRKey(a).localeCompare(taskPRKey(b)));
	const query = useQuery({
		queryKey: ["task-pr-stacks", hostId ?? "local", ...tracked.map(taskPRKey)],
		enabled: remote && enabled && tracked.length > 0,
		staleTime: refreshInterval,
		refetchInterval: refreshInterval,
		retry: false,
		queryFn: async ({ signal, queryKey }): Promise<{ reads: StackRead[]; unavailable: boolean }> => {
			const previous = newestObservations(queryClient.getQueryData<{ reads: StackRead[] }>(queryKey)?.reads ?? []);
			const covered = new Set<string>();
			const reads: StackRead[] = [];
			let unavailable = false;
			for (const pr of tracked) {
				signal.throwIfAborted();
				if (covered.has(taskPRKey(pr))) continue;
				const options = prStackQueryOptions(pr, hostId);
				let data: PRStackInfo | undefined;
				let readFailed = false;
				try {
					// One complete stack read covers every tracked layer it returns.
					// Shared PR-tab/action reads keep their existing cache and signal.
					data = await queryClient.fetchQuery(options);
				} catch {
					unavailable = true;
					readFailed = true;
				}
				signal.throwIfAborted();
				const current = queryClient.getQueryState<PRStackInfo>(options.queryKey);
				let observation: StackRead = { sourceKey: taskPRKey(pr), data: current?.data ?? data, dataUpdatedAt: current?.dataUpdatedAt ?? 0 };
				// The observed task retains successful empty results too, even if
				// unobserved per-PR entries are collected before a failed refresh.
				const prior = previous.get(taskPRKey(pr));
				if (prior && (!observation.data || prior.dataUpdatedAt > observation.dataUpdatedAt)) observation = prior;
				const stackURL = observation.data?.stack?.url;
				if (stackURL) {
					// A fresh cache hit for this layer can still be older than a
					// different member's complete observation of the same stack.
					for (const member of tracked) {
						const cached = queryClient.getQueryState<PRStackInfo>(prStackQueryKey(member.url, hostId));
						if (cached?.data?.stack?.url === stackURL && cached.dataUpdatedAt > observation.dataUpdatedAt
							&& cached.data.stack.layers.some((layer) => prDisplayKey(layer) === taskPRKey(member))) {
							observation = { sourceKey: taskPRKey(member), data: cached.data, dataUpdatedAt: cached.dataUpdatedAt };
						}
					}
				}
				reads.push(observation);
				const { data: observedData, dataUpdatedAt } = observation;
				const layers = new Set(observedData?.stack?.layers.map(prDisplayKey));
				for (const member of tracked) {
					if (!layers.has(taskPRKey(member))) continue;
					const memberKey = prStackQueryKey(member.url, hostId);
					const cached = queryClient.getQueryState<PRStackInfo>(memberKey);
					// A newer, different observation must be processed separately.
					if ((cached?.data && cached.dataUpdatedAt > dataUpdatedAt) || (previous.get(taskPRKey(member))?.dataUpdatedAt ?? 0) > dataUpdatedAt) continue;
					covered.add(taskPRKey(member));
					// Seed only tracked task PRs, retaining the observation time so
					// a cache hit cannot make old membership perpetually fresh.
					if (!readFailed && observedData && (!cached?.data || cached.dataUpdatedAt < dataUpdatedAt)) {
						queryClient.setQueryData(memberKey, observedData, { updatedAt: dataUpdatedAt });
					}
				}
			}
			return { reads, unavailable };
		},
	});
	return { ...groupTaskPRs(unique, query.data?.reads ?? []), unavailable: query.data?.unavailable ?? false };
}
