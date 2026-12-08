import { create } from "zustand";

const STORAGE_KEY = "ao.board.hidden-on-hold-scopes";

function readHiddenScopes(): string[] {
	try {
		const saved: unknown = JSON.parse(window.localStorage.getItem(STORAGE_KEY) ?? "null");
		if (Array.isArray(saved)) return saved.filter((scope): scope is string => typeof scope === "string");
	} catch {}
	return [];
}

type BoardViewState = {
	hiddenOnHoldScopes: string[];
	setHideOnHold: (scope: string, hide: boolean) => void;
};

export const useBoardViewStore = create<BoardViewState>((set) => ({
	hiddenOnHoldScopes: readHiddenScopes(),
	setHideOnHold: (scope, hide) => set((state) => {
		const hiddenOnHoldScopes = state.hiddenOnHoldScopes.filter((saved) => saved !== scope);
		if (hide) hiddenOnHoldScopes.push(scope);
		try {
			window.localStorage.setItem(STORAGE_KEY, JSON.stringify(hiddenOnHoldScopes));
		} catch {}
		return { hiddenOnHoldScopes };
	}),
}));
