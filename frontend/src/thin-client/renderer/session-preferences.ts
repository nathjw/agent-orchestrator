import { useMemo, useSyncExternalStore } from "react";
import { AGENT_OPTIONS } from "../../renderer/lib/agent-options";
import type { ApprovalMode } from "../../renderer/types/conversation";

export type SessionDefaults = { harness: string; model: string; mode: string; effort: string; approvalMode: ApprovalMode };
export type StarterPrompt = { label: string; prompt: string };
export const defaultStarterPrompts: StarterPrompt[] = [
	{ label: "Review my changes", prompt: "Review my recent changes for bugs" },
	{ label: "Add tests", prompt: "Add tests for the code I am working on" },
	{ label: "Trace a request", prompt: "Walk me through how a request flows through this code" },
	{ label: "Simplify my code", prompt: "Clean up and simplify the code I am working on" },
];

const changed = "ao:thin-session-preferences";
const sessionKey = (hostId: string) => `ao.thin.session-defaults.${hostId}`;
const promptsKey = "ao.thin.starter-prompts.v1";
function raw(key: string): string | null {
	try { return key ? localStorage.getItem(key) : null; } catch { return null; }
}
function subscribe(listener: () => void) {
	window.addEventListener(changed, listener);
	window.addEventListener("storage", listener);
	return () => { window.removeEventListener(changed, listener); window.removeEventListener("storage", listener); };
}
function write(key: string, value: unknown) {
	localStorage.setItem(key, JSON.stringify(value));
	window.dispatchEvent(new Event(changed));
}
function parseDefaults(value: string | null): SessionDefaults | undefined {
	try {
		const item = JSON.parse(value ?? "null");
		if (!item || !AGENT_OPTIONS.some((agent) => agent === item.harness)) return;
		if (!["default", "accept-edits", "auto", "bypass-permissions"].includes(item.approvalMode)) return;
		if (![item.model, item.mode, item.effort].every((entry) => typeof entry === "string" && entry.length <= 512)) return;
		return { harness: item.harness, model: item.model, mode: item.mode, effort: item.effort, approvalMode: item.approvalMode };
	} catch { return; }
}
export function readSessionDefaults(hostId: string) { return parseDefaults(raw(sessionKey(hostId))); }
export function useSessionDefaults(hostId?: string) {
	const value = useSyncExternalStore(subscribe, () => raw(hostId ? sessionKey(hostId) : ""), () => null);
	return useMemo(() => parseDefaults(value), [value]);
}
export function saveSessionDefaults(hostId: string, value: SessionDefaults) { write(sessionKey(hostId), value); }
export function useStarterPrompts(): StarterPrompt[] | undefined {
	const value = useSyncExternalStore(subscribe, () => raw(promptsKey), () => null);
	return useMemo(() => {
		try {
			const parsed = JSON.parse(value ?? "null");
			if (!Array.isArray(parsed) || parsed.length > 12) return;
			return parsed.filter((item) => item && typeof item.label === "string" && item.label.length <= 120 && typeof item.prompt === "string" && item.prompt.length <= 8000) as StarterPrompt[];
		} catch { return; }
	}, [value]);
}
export function saveStarterPrompts(value: StarterPrompt[]) { write(promptsKey, value); }
export function resetStarterPrompts() { localStorage.removeItem(promptsKey); window.dispatchEvent(new Event(changed)); }
