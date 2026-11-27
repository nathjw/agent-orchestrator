import { useQuery, useQueryClient } from "@tanstack/react-query";
import { prStackQueryKey, prStackQueryOptions } from "../../renderer/hooks/usePRStack";
import type { SessionPRReference, SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prDisplayKey } from "../../renderer/lib/pr-display";
import type { PRStack, PRStackInfo } from "../../renderer/lib/pr-stack";

export type TaskPR = SessionPRSummary | SessionPRReference;
type StackRead = { data?: { stack?: PRStack }; dataUpdatedAt: number };
export const BOARD_STACK_REFRESH_MS = 5 * 60_000;

function taskPRsByURL(prs: TaskPR[]) {
	const linked = new Map<string, TaskPR>();
	for (const pr of prs) {
		const key = prDisplayKey(pr);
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
	// Several PRs can describe the same stack. Prefer its freshest snapshot.
	for (const read of [...reads].sort((a, b) => b.dataUpdatedAt - a.dataUpdatedAt)) {
		const stack = read.data?.stack;
		if (!stack?.layers.some((layer) => linked.has(prDisplayKey(layer)))) continue;
		if (!stacks.has(stack.url)) stacks.set(stack.url, stack);
	}
	const sortedStacks = [...stacks.values()].sort((a, b) => a.url.localeCompare(b.url));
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
		others: [...linked.values()].filter((pr) => !assigned.has(prDisplayKey(pr))),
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
		.sort((a, b) => prDisplayKey(a).localeCompare(prDisplayKey(b)));
	const query = useQuery({
		queryKey: ["task-pr-stacks", hostId ?? "local", ...tracked.map(prDisplayKey)],
		enabled: remote && enabled && tracked.length > 0,
		staleTime: refreshInterval,
		refetchInterval: refreshInterval,
		retry: false,
		queryFn: async ({ signal, queryKey }): Promise<{ reads: StackRead[]; unavailable: boolean }> => {
			const previousReads = [...(queryClient.getQueryData<{ reads: StackRead[] }>(queryKey)?.reads ?? [])]
				.sort((a, b) => b.dataUpdatedAt - a.dataUpdatedAt);
			const covered = new Set<string>();
			const reads: StackRead[] = [];
			let unavailable = false;
			for (const pr of tracked) {
				signal.throwIfAborted();
				if (covered.has(prDisplayKey(pr))) continue;
				const options = prStackQueryOptions(pr, hostId);
				let data: PRStackInfo | undefined;
				let retainedRead: StackRead | undefined;
				let readFailed = false;
				try {
					// One complete stack read covers every tracked layer it returns.
					// Shared PR-tab/action reads keep their existing cache and signal.
					data = await queryClient.fetchQuery(options);
				} catch {
					unavailable = true;
					readFailed = true;
					data = queryClient.getQueryData<PRStackInfo>(options.queryKey);
					if (!data) {
						// Unobserved per-PR entries may be collected while the task
						// remains visible. Its own last snapshot still covers the stack.
						retainedRead = previousReads.find((read) => read.data?.stack?.layers.some((layer) => prDisplayKey(layer) === prDisplayKey(pr)));
						data = retainedRead?.data;
					}
				}
				signal.throwIfAborted();
				const current = queryClient.getQueryState<PRStackInfo>(options.queryKey);
				if (!retainedRead && current?.data) data = current.data;
				let dataUpdatedAt = retainedRead?.dataUpdatedAt ?? current?.dataUpdatedAt ?? 0;
				const stackURL = data?.stack?.url;
				if (stackURL) {
					// A fresh cache hit for this layer can still be older than a
					// different member's complete observation of the same stack.
					for (const member of tracked) {
						const cached = queryClient.getQueryState<PRStackInfo>(prStackQueryKey(member.url, hostId));
						if (cached?.data?.stack?.url === stackURL && cached.dataUpdatedAt > dataUpdatedAt
							&& cached.data.stack.layers.some((layer) => prDisplayKey(layer) === prDisplayKey(member))) {
							data = cached.data;
							dataUpdatedAt = cached.dataUpdatedAt;
						}
					}
				}
				reads.push({ data, dataUpdatedAt });
				const layers = new Set(data?.stack?.layers.map(prDisplayKey));
				for (const member of tracked) {
					if (!layers.has(prDisplayKey(member))) continue;
					const memberKey = prStackQueryKey(member.url, hostId);
					const cached = queryClient.getQueryState<PRStackInfo>(memberKey);
					// A newer, different observation must be processed separately.
					if (cached?.data && cached.dataUpdatedAt > dataUpdatedAt) continue;
					covered.add(prDisplayKey(member));
					// Seed only tracked task PRs, retaining the observation time so
					// a cache hit cannot make old membership perpetually fresh.
					if (!readFailed && data && (!cached?.data || cached.dataUpdatedAt < dataUpdatedAt)) {
						queryClient.setQueryData(memberKey, data, { updatedAt: dataUpdatedAt });
					}
				}
			}
			return { reads, unavailable };
		},
	});
	return { ...groupTaskPRs(unique, query.data?.reads ?? []), unavailable: query.data?.unavailable ?? false };
}
