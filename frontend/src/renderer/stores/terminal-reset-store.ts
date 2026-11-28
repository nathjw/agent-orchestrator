import { create } from "zustand";

// A changed daemon terminal generation invalidates the cached terminal and mux.
// This reset nonce is transient; the daemon remains the generation authority.
type TerminalResetState = {
	nonces: Record<string, number>;
	advanceEpoch: (sessionId: string) => void;
};

export const useTerminalResetStore = create<TerminalResetState>((set) => ({
	nonces: {},
	advanceEpoch: (sessionId) =>
		set((state) => ({
			nonces: { ...state.nonces, [sessionId]: (state.nonces[sessionId] ?? 0) + 1 },
		})),
}));

/**
 * Reads a session's current terminal-reset nonce without a React subscription,
 * for hook-free callers (e.g. deriving a cache key inside a memo). Returns 0
 * when the session has never been reset.
 */
export function terminalResetNonce(sessionId?: string): number {
	if (!sessionId) return 0;
	return useTerminalResetStore.getState().nonces[sessionId] ?? 0;
}
