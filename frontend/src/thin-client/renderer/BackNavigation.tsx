import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { useRouter, type RouterHistory } from "@tanstack/react-router";
import { BackNavigationContext, isBackShortcut, useBackNavigation, type BackNavigation } from "../../renderer/lib/back-navigation";

function createBackNavigation(): BackNavigation {
	const layers: { dismiss: () => void; priority: number }[] = [];
	const listeners = new Set<() => void>();
	return {
		subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
		hasLayers: () => layers.length > 0,
		register(dismiss, priority) {
			const layer = { dismiss, priority };
			layers.push(layer);
			listeners.forEach((listener) => listener());
			return () => {
				layers.splice(layers.indexOf(layer), 1);
				listeners.forEach((listener) => listener());
			};
		},
		dismiss() {
			// Equal priorities use opening order; nested dialogs outrank parents
			// even when both mount in the same React commit.
			const top = layers.reduce<(typeof layers)[number] | undefined>((top, layer) =>
				!top || layer.priority >= top.priority ? layer : top, undefined);
			if (!top) return false;
			top.dismiss();
			return true;
		},
	};
}

// Expose one layer to the surrounding panel. Priorities within this page
// order its own controls and cannot outrank a dialog covering the panel.
export function BackNavigationScope({ children, priority }: { children: ReactNode; priority: number }) {
	const [local] = useState(createBackNavigation);
	const active = useSyncExternalStore(local.subscribe, local.hasLayers);
	useBackNavigation(active, local.dismiss, priority);
	return <BackNavigationContext.Provider value={local}>{children}</BackNavigationContext.Provider>;
}

/** Dismiss temporary screens before traversing route history, without ghost entries. */
export function ThinBackNavigation({ children }: { children: ReactNode }) {
	const { history }: { history: RouterHistory } = useRouter();
	const [navigation] = useState(createBackNavigation);
	useEffect(() => history.block({
		enableBeforeUnload: false,
		blockerFn: ({ action, currentLocation, nextLocation }) =>
			(action === "BACK" || (action === "GO" && nextLocation.state.__TSR_index < currentLocation.state.__TSR_index)) && navigation.dismiss(),
	}), [history, navigation]);
	useEffect(() => {
		// Cancel Chromium's default mouse navigation as well as the auxclick.
		// Handling it here also works before the first route has a Back entry.
		let pointerHandled = false;
		let interceptBack = false;
		const mouse = (event: MouseEvent) => {
			if (event.button !== 3) return;
			if (event.type === "pointerdown" || event.type === "mousedown") {
				interceptBack = navigation.hasLayers();
				pointerHandled = false;
			}
			// Leave ordinary Back/Forward to Chromium, including hash-link entries
			// that were created outside TanStack's indexed navigation.
			if (!interceptBack) return;
			event.preventDefault();
			event.stopPropagation();
			if (event.type !== "pointerup" && event.type !== "mouseup") return;
			if (event.type === "mouseup" && pointerHandled) return;
			pointerHandled = event.type === "pointerup";
			navigation.dismiss();
		};
		const key = (event: KeyboardEvent) => {
			if (event.defaultPrevented || event.isComposing || event.repeat) return;
			if (isBackShortcut(event) && navigation.dismiss()) event.preventDefault();
		};
		const mouseEvents = ["pointerdown", "pointerup", "mousedown", "mouseup", "auxclick"] as const;
		for (const type of mouseEvents) window.addEventListener(type, mouse, true);
		window.addEventListener("keydown", key);
		return () => {
			for (const type of mouseEvents) window.removeEventListener(type, mouse, true);
			window.removeEventListener("keydown", key);
		};
	}, [navigation]);
	return <BackNavigationContext.Provider value={navigation}>{children}</BackNavigationContext.Provider>;
}
