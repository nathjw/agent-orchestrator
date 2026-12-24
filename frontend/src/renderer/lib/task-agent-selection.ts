import { createSessionTabState } from "./session-tab-state";

export const useSelectedAgent = createSessionTabState<string | undefined>(undefined);
export const useArchivedAgents = createSessionTabState(false);

// Address the child session, including its host, independently of the lead tab.
export const useAgentTurn = createSessionTabState<string | undefined>(undefined);
