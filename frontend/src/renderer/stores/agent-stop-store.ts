import { create } from "zustand";

export type AgentStopTarget = {
	hostId: string;
	scope: "agent" | "task" | "project" | "host";
	sessionId?: string;
	projectId?: string;
	label: string;
};

// The dialog lives outside menus so a menu closing cannot discard its result.
export const useAgentStopStore = create<{
	target?: AgentStopTarget;
	request: (target: AgentStopTarget) => void;
	close: () => void;
}>((set) => ({ request: (target) => set({ target }), close: () => set({ target: undefined }) }));
