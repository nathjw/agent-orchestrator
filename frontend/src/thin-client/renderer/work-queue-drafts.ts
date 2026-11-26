import { create } from "zustand";
import type { components } from "../../api/schema";

export type WorkQueueDraft = {
	requestId: string;
	prompt: string;
	laneId: string;
	settings: components["schemas"]["WorkQueueSettings"];
};

export const workQueueDraftKey = (hostId: string, projectId: string) => JSON.stringify([hostId, projectId]);

// Navigation may unmount the queue. Keep unsubmitted prompts in renderer memory,
// separate from daemon-owned items and without writing their contents to disk.
export const useWorkQueueDraftStore = create<{
	drafts: Record<string, WorkQueueDraft>;
	setDraft: (key: string, draft: WorkQueueDraft) => void;
	updateDraft: (key: string, update: (draft: WorkQueueDraft) => WorkQueueDraft) => void;
	clearDraft: (key: string, requestId?: string) => void;
}>((set) => ({
	drafts: {},
	setDraft: (key, draft) => set(state => ({ drafts: { ...state.drafts, [key]: draft } })),
	updateDraft: (key, update) => set(state => state.drafts[key]
		? { drafts: { ...state.drafts, [key]: update(state.drafts[key]) } }
		: state),
	clearDraft: (key, requestId) => set(state => {
		if (!state.drafts[key] || (requestId && state.drafts[key].requestId !== requestId)) return state;
		const drafts = { ...state.drafts };
		delete drafts[key];
		return { drafts };
	}),
}));
