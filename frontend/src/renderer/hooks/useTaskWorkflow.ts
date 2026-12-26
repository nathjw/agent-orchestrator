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

export { withHistory, type HistoryPage } from "../lib/workflow-history";
