import { useSyncExternalStore } from "react";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";

const key = "ao.thin.chat-width.v1";
const changed = "ao:thin-chat-width";
export const chatWidths = [
	{ value: "normal", label: "Normal", maxWidth: "48rem" },
	{ value: "wide", label: "Wide", maxWidth: "64rem" },
	{ value: "wider", label: "Wider", maxWidth: "80rem" },
	{ value: "full", label: "Full width", maxWidth: "none" },
] as const;
function current() {
	try { return chatWidths.find((width) => width.value === localStorage.getItem(key)) ?? chatWidths[0]; }
	catch { return chatWidths[0]; }
}
function subscribe(listener: () => void) {
	window.addEventListener(changed, listener);
	window.addEventListener("storage", listener);
	return () => { window.removeEventListener(changed, listener); window.removeEventListener("storage", listener); };
}
export function useChatWidth() { return useSyncExternalStore(subscribe, current, () => chatWidths[0]); }
export function ChatWidthPicker() {
	const width = useChatWidth();
	return <SettingsOptionMenu aria-label="Chat width" value={width.value} options={[...chatWidths]}
		onChange={(value) => { localStorage.setItem(key, value); window.dispatchEvent(new Event(changed)); }} />;
}
