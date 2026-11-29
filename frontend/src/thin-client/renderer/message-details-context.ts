import { createContext } from "react";

/** Local to the owning Chat; survives row remounts, never host/session navigation. */
export const MessageDetailsContext = createContext<Map<string, boolean> | undefined>(undefined);
