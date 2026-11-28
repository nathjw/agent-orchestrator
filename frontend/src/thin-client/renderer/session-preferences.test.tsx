import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it } from "vitest";
import { readSessionDefaults, saveSessionDefaults, useSessionDefaults, useStarterPrompts, saveStarterPrompts, resetStarterPrompts, type SessionDefaults } from "./session-preferences";

const defaults: SessionDefaults = { harness: "opencode-v2", model: "local/deepseek", mode: "", effort: "80", approvalMode: "accept-edits" };
beforeEach(() => localStorage.clear());
afterEach(cleanup);

it("scopes session defaults by host and updates mounted readers when saved", () => {
	const { result } = renderHook(() => ({ a: useSessionDefaults("a"), b: useSessionDefaults("b") }));
	act(() => saveSessionDefaults("a", defaults));
	expect(result.current.a).toEqual(defaults);
	expect(result.current.b).toBeUndefined();
	expect(readSessionDefaults("a")).toEqual(defaults);
});

it("rejects unsupported harnesses, approval values and corrupt preferences", () => {
	for (const value of ["broken", JSON.stringify({ ...defaults, harness: "unknown-agent" }), JSON.stringify({ ...defaults, approvalMode: "invented" })]) {
		localStorage.setItem("ao.thin.session-defaults.a", value);
		expect(readSessionDefaults("a")).toBeUndefined();
	}
});

it("preserves explicit empty prompt lists, edits and reset without affecting session defaults", () => {
	saveSessionDefaults("a", defaults);
	const { result } = renderHook(useStarterPrompts);
	expect(result.current).toBeUndefined();
	act(() => saveStarterPrompts([]));
	expect(result.current).toEqual([]);
	act(() => saveStarterPrompts([{ label: "Investigate", prompt: "Trace the failure without editing files." }]));
	expect(result.current?.[0].label).toBe("Investigate");
	act(resetStarterPrompts);
	expect(result.current).toBeUndefined();
	expect(readSessionDefaults("a")).toEqual(defaults);
});
