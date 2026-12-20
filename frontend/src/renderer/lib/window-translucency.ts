import { aoBridge } from "./bridge";
import { isMacPlatform } from "./platform";

export const developerModeStorageKey = "ao.developerMode";
export const windowTranslucencyStorageKey = "ao.windowTranslucency";

/** Transparent surfaces require native vibrancy behind them. */
export function readStoredWindowTranslucency(): boolean {
	if (typeof window === "undefined" || !window.localStorage || !isMacPlatform()) return false;
	// Check the preload directly. The shared bridge supplies a no-op fallback
	// for the opaque thin window, including when restoring an old preference.
	if (typeof window.ao?.theme?.setWindowTranslucent !== "function") return false;
	return window.localStorage.getItem(windowTranslucencyStorageKey) !== "false";
}

/**
 * Marks the document for the translucent styles (styles.css, "macOS window
 * transparency") and asks main for the native vibrancy behind them. Each new
 * document synchronizes the native window with its saved preference.
 */
export function applyWindowTranslucency(enabled: boolean): void {
	if (typeof document === "undefined") return;
	if (enabled) document.documentElement.dataset.windowTranslucent = "true";
	else delete document.documentElement.dataset.windowTranslucent;
	void aoBridge.theme?.setWindowTranslucent(enabled)?.catch(() => undefined);
}
