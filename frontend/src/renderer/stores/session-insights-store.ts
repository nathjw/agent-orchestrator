import { create } from "zustand";
export type SessionInsightsTarget = { hostId: string; sessionId: string; reviewId?: string; title?: string; view: "context" | "timeline" };
export const useSessionInsightsStore = create<{
	target?: SessionInsightsTarget;
	open: (target: SessionInsightsTarget) => void;
	close: () => void;
}>((set) => ({ open: (target) => set({ target }), close: () => set({ target: undefined }) }));
