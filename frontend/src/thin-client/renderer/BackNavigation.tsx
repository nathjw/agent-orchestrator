import { useEffect, useState, type ReactNode } from "react";
import { useRouter, type RouterHistory } from "@tanstack/react-router";
import { BackNavigationContext, type BackNavigation } from "../../renderer/lib/back-navigation";
import { isMacPlatform } from "../../renderer/lib/platform";
import { matchesAppShortcut } from "../../shared/shortcuts";

/** Dismiss temporary screens before traversing route history, without ghost entries. */
export function ThinBackNavigation({ children }: { children: ReactNode }) {
	const { history }: { history: RouterHistory } = useRouter();
	const [navigation] = useState<BackNavigation>(() => {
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
	});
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
			const chord = { key: event.key, code: event.code, ctrl: event.ctrlKey, meta: event.metaKey, shift: event.shiftKey, alt: event.altKey };
			const browserBack = chord.key === "BrowserBack" && !chord.ctrl && !chord.meta && !chord.shift && !chord.alt;
			const back = browserBack || matchesAppShortcut("history-back", chord, isMacPlatform());
			if (back && navigation.dismiss()) event.preventDefault();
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
