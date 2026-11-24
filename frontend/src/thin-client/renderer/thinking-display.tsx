import { useSyncExternalStore } from "react";

// One reader preference for this desktop profile, shared across hosts and chats.
export const THINKING_DISPLAY_KEY = "ao.thin.keep-thinking-collapsed";
const changed = "ao:thin-thinking-display";
function read() {
	try {
		return localStorage.getItem(THINKING_DISPLAY_KEY) === "true";
	} catch {
		return false;
	}
}
function subscribe(listener: () => void) {
	window.addEventListener(changed, listener);
	window.addEventListener("storage", listener);
	return () => {
		window.removeEventListener(changed, listener);
		window.removeEventListener("storage", listener);
	};
}
function setKeepCollapsed(value: boolean) {
	localStorage.setItem(THINKING_DISPLAY_KEY, String(value));
	window.dispatchEvent(new Event(changed));
}
export function useKeepThinkingCollapsed() {
	return [useSyncExternalStore(subscribe, read, () => false), setKeepCollapsed] as const;
}
export function ThinkingDisplayToggle() {
	const [keepCollapsed, setKeepCollapsed] = useKeepThinkingCollapsed();
	return (
		<label
			className="mx-2 inline-flex cursor-pointer items-center gap-1.5 whitespace-nowrap text-caption text-muted-foreground"
			title="Keep streamed thinking collapsed in every chat. Saved for this desktop. You can still expand any thought yourself. This does not change model effort."
		>
			<input
				type="checkbox"
				checked={keepCollapsed}
				onChange={(event) => setKeepCollapsed(event.target.checked)}
				className="size-3 accent-primary"
			/>
			Keep thinking collapsed
		</label>
	);
}
