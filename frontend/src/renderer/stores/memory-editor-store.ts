import { create } from "zustand";

export type MemoryEditorTarget = { hostId: string; projectId?: string };
// The shell owns the editor so closing its launching settings panel cannot drop a draft.
export const useMemoryEditorStore = create<{
 target: MemoryEditorTarget | null;
 open: (target: MemoryEditorTarget) => void;
 close: () => void;
}>((set) => ({
 target: null,
 open: (target) => set((state) => state.target ? state : { target }),
 close: () => set({ target: null }),
}));
