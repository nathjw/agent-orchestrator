import type { RunDraft } from "../stores/ui-store";

// The composer and pending launch already use this scope. Keep the routing
// metadata separate from the question, documents and delivery state.
export function recoveryScope(hostId: string, projectId: string, draftId: string) {
	return JSON.stringify([hostId, projectId, "recovery", draftId]);
}

const prefix = "ao.workflowRecovery.v1:";

export function saveRunDraft(hostId: string, projectId: string, draft: RunDraft) {
	try {
		localStorage.setItem(prefix + recoveryScope(hostId, projectId, draft.draftId), JSON.stringify(draft));
		return true;
	} catch {
		return false;
	}
}

export function readRunDraft(hostId: string, projectId: string, draftId: string): RunDraft | undefined {
	try {
		const data = JSON.parse(localStorage.getItem(prefix + recoveryScope(hostId, projectId, draftId)) ?? "null");
		if (draftId && data?.draftId === draftId && typeof data.missing === "boolean" &&
			(data.ref === undefined || (typeof data.ref === "string" && data.ref.trim()))) {
			return { draftId, ref: data.ref, missing: data.missing };
		}
	} catch {
		// Storage may be unavailable or the record damaged. Never substitute another draft.
	}
	return undefined;
}
