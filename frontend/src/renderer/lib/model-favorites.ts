import { createStore, useStore, type StoreApi } from "zustand";
import { LOCAL_HOST } from "./hosts";

/** A model row starred in the agent picker, with its settings. */
export interface ModelFavorite {
	harness: string;
	/** The row in the agent's model list. */
	row: string;
	/** The model id to select. */
	model: string;
	label: string;
	effort?: string;
	effortLabel?: string;
	fast?: boolean;
	thinking?: boolean;
}

const STORAGE_KEY = "ao.chat.modelFavorites";

// Favorites belong to an explicit remote host, including same-machine daemons.
const storageKey = (hostId?: string) => hostId && hostId !== LOCAL_HOST ? `${STORAGE_KEY}.host.${hostId}` : undefined;

function readStored(key: string): ModelFavorite[] {
	try {
		const saved: unknown = JSON.parse(window.localStorage.getItem(key) ?? "[]");
		if (Array.isArray(saved)) {
			return saved.filter((entry) => [entry?.harness, entry?.row, entry?.model, entry?.label].every((field) => typeof field === "string"));
		}
	} catch {}
	return [];
}

const unavailableStore = createStore<{ favorites: ModelFavorite[] }>(() => ({ favorites: [] }));
const stores = new Map<string, StoreApi<{ favorites: ModelFavorite[] }>>();
function storeFor(key: string | undefined) {
	if (!key) return unavailableStore;
	let store = stores.get(key);
	if (!store) {
		store = createStore(() => ({ favorites: readStored(key) }));
		stores.set(key, store);
	}
	return store;
}

/** Adds the model to the favourites, or removes it if it is already one. */
export function toggleModelFavorite(favorite: ModelFavorite, hostId?: string) {
	const key = storageKey(hostId);
	if (!key) return;
	const store = storeFor(key);
	const current = store.getState().favorites;
	const kept = current.filter((entry) => entry.harness !== favorite.harness || entry.row !== favorite.row);
	const favorites = kept.length === current.length ? [...current, favorite] : kept;
	store.setState({ favorites });
	try {
		window.localStorage.setItem(key, JSON.stringify(favorites));
	} catch {
		// A full or blocked store only loses the favourite across restarts.
	}
}

/** The starred models, in the order they were starred. */
export function useModelFavorites(hostId?: string): ModelFavorite[] {
	return useStore(storeFor(storageKey(hostId)), (state) => state.favorites);
}
