import { useQuery } from "@tanstack/react-query";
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
