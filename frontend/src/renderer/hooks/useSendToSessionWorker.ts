import { apiErrorException } from "../lib/api-error-exception";
import type { WorkspaceSession } from "../types/workspace";
import { clientForSessionHost } from "../lib/host-clients";

/** Sends a chat message or terminal input through the session daemon. */
export function useSendToSessionWorker(session: WorkspaceSession, hostId?: string) {
	return async (message: string, fallbackError: string) => {
		if (session.mode === "chat") {
			const { error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/conversation/messages", {
				params: { path: { sessionId: session.id } },
				body: { text: message, clientMessageId: crypto.randomUUID() },
			});
			if (error) throw apiErrorException(error, fallbackError);
			return;
		}
		const { error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/send", {
			params: { path: { sessionId: session.id } },
			body: { message, userAuthored: true },
		});
		if (error) throw apiErrorException(error, fallbackError);
	};
}
