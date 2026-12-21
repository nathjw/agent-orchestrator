import { useSyncExternalStore } from "react";

const key = "ao.thin.chat-width.v1";
const changed = "ao:thin-chat-width";
const defaultWidth = { value: "wider", label: "Wider", maxWidth: "80rem" } as const;
export const chatWidths = [
	{ value: "normal", label: "Normal", maxWidth: "48rem" },
	{ value: "wide", label: "Wide", maxWidth: "64rem" },
	defaultWidth,
	{ value: "full", label: "Full width", maxWidth: "none" },
] as const;

function current() {
	try {
		const saved = localStorage.getItem(key);
		return chatWidths.find((width) => width.value === saved) ?? defaultWidth;
	} catch {
		return defaultWidth;
	}
}

function subscribe(listener: () => void) {
	window.addEventListener(changed, listener);
	window.addEventListener("storage", listener);
	return () => { window.removeEventListener(changed, listener); window.removeEventListener("storage", listener); };
}

export function useChatWidth() {
	return useSyncExternalStore(subscribe, current, () => defaultWidth);
}

export function setChatWidth(value: typeof chatWidths[number]["value"]) {
	localStorage.setItem(key, value);
	window.dispatchEvent(new Event(changed));
}
