import { create } from "zustand";

const HOLD_KEY = "ao.board.hidden-on-hold-scopes";
const ARCHIVE_KEY = "ao.board.show-archived-scopes";

function readScopes(key: string): string[] {
	try {
		const saved: unknown = JSON.parse(window.localStorage.getItem(key) ?? "null");
		if (Array.isArray(saved)) return saved.filter((scope): scope is string => typeof scope === "string");
	} catch {}
	return [];
}

function updateScopes(key: string, scopes: string[], scope: string, enabled: boolean) {
	const next = scopes.filter(saved => saved !== scope);
	if (enabled) next.push(scope);
	try {
		window.localStorage.setItem(key, JSON.stringify(next));
	} catch {}
	return next;
}

type BoardViewState = {
	hiddenOnHoldScopes: string[];
	setHideOnHold: (scope: string, hide: boolean) => void;
	showArchivedScopes: string[];
	setShowArchived: (scope: string, show: boolean) => void;
};

export const useBoardViewStore = create<BoardViewState>((set) => ({
	hiddenOnHoldScopes: readScopes(HOLD_KEY),
	setHideOnHold: (scope, hide) => set(state => ({
		hiddenOnHoldScopes: updateScopes(HOLD_KEY, state.hiddenOnHoldScopes, scope, hide),
	})),
	showArchivedScopes: readScopes(ARCHIVE_KEY),
	setShowArchived: (scope, show) => set(state => ({
		showArchivedScopes: updateScopes(ARCHIVE_KEY, state.showArchivedScopes, scope, show),
	})),
}));
