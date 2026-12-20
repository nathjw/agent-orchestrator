import {
	interfaceTransitionIsActive,
	type SessionInterfaceTransition,
	useSessionInterfaceTransitionStatus,
} from "./useSessionInterfaceTransition";
import { sessionAgentExited, sessionIsActive, type WorkspaceSession } from "../types/workspace";
import { apiErrorCode, apiErrorMessage } from "../lib/api-client";
import { clientForSessionHost } from "../lib/host-clients";

const resumesInFlight = new Map<string, Promise<void>>();

export function resumeAgentErrorMessage(error: unknown, status?: number): string {
	switch (apiErrorCode(error)) {
		case "AGENT_NOT_EXITED": return "The agent is already running. Refresh the session.";
		case "AGENT_RESUME_IN_PROGRESS": return "The agent is already resuming. Wait for the session to refresh.";
		case "CHAT_RESUME_FAILED": return "The saved conversation could not resume. Your Orchestrator history is available. Check the agent and try again.";
		case "CHAT_AUTH_REQUIRED":
		case "AGENT_AUTH_REQUIRED": return "The agent needs sign-in. Open Harness Settings, sign in, then try again.";
		default: return apiErrorMessage(error, `Failed to resume agent (${status ?? "unknown"})`);
	}
}

/** A failed resume as a thrown Error that keeps the API error code. */
export function resumeAgentError(error: unknown, status?: number): Error {
	return Object.assign(new Error(resumeAgentErrorMessage(error, status)), { code: apiErrorCode(error) });
}

/** A failed resume says another app still holds the chat. */
export function resumeOpenElsewhere(error: unknown): boolean {
	return apiErrorCode(error) === "SESSION_OPEN_ELSEWHERE";
}

/**
 * Resume a local session's stopped agent, sharing one request per session.
 * Hovering a session starts it early; opening the session then joins the same
 * request instead of being refused as a second resume.
 */
export function resumeAgentOnOpen(sessionId: string): Promise<void> {
	return resumeOnce(sessionId, async () => {
		const { error, response } = await clientForSessionHost().POST("/api/v1/sessions/{sessionId}/resume-agent", {
			params: { path: { sessionId } },
		});
		if (error) throw resumeAgentError(error, response.status);
	});
}

/** Run one resume per local session; later callers join the request in flight. */
export function resumeOnce(sessionId: string, run: () => Promise<void>): Promise<void> {
	const existing = resumesInFlight.get(sessionId);
	if (existing) return existing;
	const request = run().finally(() => resumesInFlight.delete(sessionId));
	resumesInFlight.set(sessionId, request);
	return request;
}

export function canResumeAgent(
	session: WorkspaceSession | undefined,
	transition?: SessionInterfaceTransition,
): boolean {
	return Boolean(
		session && !session.taskCostLimitReached && session.taskLifecycle !== "on_hold" && !session.taskOperationId &&
			(session.needsResume && sessionIsActive(session) || sessionAgentExited(session)) &&
			!interfaceTransitionIsActive(transition),
	);
}

/** Opening history must not implicitly reopen accepted work. */
export function canResumeAgentOnOpen(
	session: WorkspaceSession | undefined,
	transition?: SessionInterfaceTransition,
): boolean {
	return session?.taskLifecycle !== "completed" && canResumeAgent(session, transition);
}

export function useCanResumeAgent(session: WorkspaceSession | undefined, hostId?: string): boolean {
	const baseEligible = canResumeAgent(session);
	const interfaceTransition = useSessionInterfaceTransitionStatus(baseEligible ? session?.id : undefined, hostId);
	return Boolean(
		baseEligible &&
			!interfaceTransition.isLoading &&
			!interfaceTransition.statusError &&
			!interfaceTransitionIsActive(interfaceTransition.transition),
	);
}
