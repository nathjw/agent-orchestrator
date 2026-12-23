import { createSessionTabState } from "./session-tab-state";

export const useSelectedAgent = createSessionTabState<string | undefined>(undefined);
export const useArchivedAgents = createSessionTabState(false);
