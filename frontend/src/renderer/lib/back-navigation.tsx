import { createContext, useContext, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from "react";

export type BackNavigation = {
	register: (dismiss: () => void, priority: number) => () => void;
	dismiss: () => boolean;
	subscribe: (listener: () => void) => () => void;
	hasLayers: () => boolean;
};

export const BackNavigationContext = createContext<BackNavigation | null>(null);
const DialogDepth = createContext(0);
const noLayers = () => false;
const noSubscription = () => () => {};

export function useBackNavigationAction() {
	const navigation = useContext(BackNavigationContext);
	const canDismiss = useSyncExternalStore(navigation?.subscribe ?? noSubscription, navigation?.hasLayers ?? noLayers);
	return { canDismiss, dismiss: navigation?.dismiss };
}

/** Inert in the full desktop. The thin shell owns temporary-view navigation. */
export function useBackNavigation(active: boolean, dismiss: () => void, priority = 0) {
	const navigation = useContext(BackNavigationContext);
	const depth = useContext(DialogDepth);
	const latest = useRef(dismiss);
	useLayoutEffect(() => { latest.current = dismiss; });
	useLayoutEffect(() => {
		if (active) return navigation?.register(() => latest.current(), priority + depth);
		return undefined;
	}, [navigation, active, priority, depth]);
}

export function BackNavigationDialogScope({ children }: { children: ReactNode }) {
	const depth = useContext(DialogDepth);
	return <DialogDepth.Provider value={depth + 1}>{children}</DialogDepth.Provider>;
}
