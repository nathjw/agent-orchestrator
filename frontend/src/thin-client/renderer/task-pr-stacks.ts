import { useQueries } from "@tanstack/react-query";
import { prStackQueryOptions } from "../../renderer/hooks/usePRStack";
import type { SessionPRReference, SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prDisplayKey } from "../../renderer/lib/pr-display";
import type { PRStack } from "../../renderer/lib/pr-stack";

export type TaskPR = SessionPRSummary | SessionPRReference;
type StackRead = { data?: { stack?: PRStack }; dataUpdatedAt: number };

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

export function useTaskPRStacks(prs: TaskPR[], hostId?: string, enabled = true) {
	const remote = import.meta.env.VITE_AO_THIN_CLIENT === "1" && Boolean(hostId);
	const unique = [...taskPRsByURL(prs).values()];
	const reads = useQueries({
		// References alone confer no tracking authority; the stack read route
		// requires a tracked PR. They can still match layers returned for one.
		queries: remote ? unique.filter((pr) => "state" in pr).map((pr) => prStackQueryOptions(pr, hostId, enabled)) : [],
	});
	return { ...groupTaskPRs(unique, reads), unavailable: reads.some((read) => read.isError) };
}
