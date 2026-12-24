import type { PanelUndo } from "../../renderer/components/TaskWorkflowFields";
import type { FileAttachment } from "../../renderer/hooks/useFileAttachments";
import { create } from "zustand";
import type { components } from "../../api/schema";

export type WorkQueueDraft = {
	requestId: string;
	panelUndo?: PanelUndo;
	taskGroup?: components["schemas"]["TaskGroupRef"];
	title?: string;
	category?: components["schemas"]["WorkQueueItem"]["category"];
	isDraft?: boolean;
	dependencyIds?: string[];
	prompt: string;
	parallelisable?: boolean;
	attachments?: FileAttachment[];
	laneId: string;
	settings: components["schemas"]["WorkQueueSettings"];
	submitting?: boolean;
	error?: string;
};

export const workQueueDraftKey = (hostId: string, projectId: string) => JSON.stringify([hostId, projectId]);

// Navigation may unmount the queue. Keep unsubmitted prompts in renderer memory,
// separate from daemon-owned items and without writing their contents to disk.
export const useWorkQueueDraftStore = create<{
	drafts: Record<string, WorkQueueDraft>;
	setDraft: (key: string, draft: WorkQueueDraft) => void;
	updateDraft: (key: string, update: (draft: WorkQueueDraft) => WorkQueueDraft) => void;
	setSubmission: (key: string, requestId: string, submitting: boolean, error?: string) => void;
	clearDraft: (key: string, requestId?: string) => void;
}>((set) => ({
	drafts: {},
	setDraft: (key, draft) => set(state => ({ drafts: { ...state.drafts, [key]: draft } })),
	updateDraft: (key, update) => set(state => state.drafts[key] && !state.drafts[key].submitting
		? { drafts: { ...state.drafts, [key]: update(state.drafts[key]) } }
		: state),
	setSubmission: (key, requestId, submitting, error = "") => set(state => {
		const draft = state.drafts[key];
		if (!draft || draft.requestId !== requestId) return state;
		return { drafts: { ...state.drafts, [key]: { ...draft, submitting, error } } };
	}),
	clearDraft: (key, requestId) => set(state => {
		if (!state.drafts[key] || (requestId ? state.drafts[key].requestId !== requestId : state.drafts[key].submitting)) return state;
		const drafts = { ...state.drafts };
		delete drafts[key];
		return { drafts };
	}),
}));
