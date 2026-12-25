import { matchesAppShortcut } from "../../shared/shortcuts";
import { isMacPlatform } from "./platform";
import { createContext, useContext, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from "react";

export function isBackShortcut(event: KeyboardEvent) {
	const chord = { key: event.key, code: event.code, ctrl: event.ctrlKey, meta: event.metaKey, shift: event.shiftKey, alt: event.altKey };
	const browserBack = chord.key === "BrowserBack" && !chord.ctrl && !chord.meta && !chord.shift && !chord.alt;
	return browserBack || matchesAppShortcut("history-back", chord, isMacPlatform());
}

export type BackNavigation = {
	register: (dismiss: () => void, priority: number) => () => void;
	dismiss: () => boolean;
	subscribe: (listener: () => void) => () => void;
	hasLayers: () => boolean;
};

export const BackNavigationContext = createContext<BackNavigation | null>(null);
const PriorityOffset = createContext(0);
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
	const depth = useContext(PriorityOffset);
	const latest = useRef(dismiss);
	useLayoutEffect(() => { latest.current = dismiss; });
	useLayoutEffect(() => {
		if (active) return navigation?.register(() => latest.current(), priority + depth);
		return undefined;
	}, [navigation, active, priority, depth]);
}

/** Keep an embedded page’s local dismissal order above its containing panel. */
export function BackNavigationScope({ children, offset }: { children: ReactNode; offset: number }) {
	const depth = useContext(PriorityOffset);
	return <PriorityOffset.Provider value={depth + offset}>{children}</PriorityOffset.Provider>;
}

export function BackNavigationDialogScope({ children }: { children: ReactNode }) {
	return <BackNavigationScope offset={1}>{children}</BackNavigationScope>;
}
