import { useCallback, useSyncExternalStore, type Dispatch, type SetStateAction } from "react";

const resets = new Set<() => void>();

/** Renderer-lifetime tab state. Call at module scope; keys must include host identity. */
export function createSessionTabState<T>(initial: T) {
	const values = new Map<string, T>();
	const listeners = new Set<() => void>();
	const notify = () => { for (const listener of listeners) listener(); };
	const subscribe = (listener: () => void) => {
		listeners.add(listener);
		return () => { listeners.delete(listener); };
	};
	resets.add(() => { values.clear(); notify(); });
	return function useSessionTabState(key = ""): [T, Dispatch<SetStateAction<T>>] {
		const read = useCallback(() => values.has(key) ? values.get(key)! : initial, [key]);
		const value = useSyncExternalStore(subscribe, read, () => initial);
		const set = useCallback<Dispatch<SetStateAction<T>>>((update) => {
			const current = values.has(key) ? values.get(key)! : initial;
			const next = typeof update === "function" ? (update as (value: T) => T)(current) : update;
			if (Object.is(current, next)) return;
			if (Object.is(next, initial)) values.delete(key);
			else values.set(key, next);
			notify();
		}, [key]);
		return [value, set];
	};
}

/** Test isolation: a renderer restart naturally discards these maps. */
export function resetSessionTabState() {
	for (const reset of resets) reset();
}
