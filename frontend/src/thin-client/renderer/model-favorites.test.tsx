import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ModelFavorite } from "../../renderer/lib/model-favorites";

const key = "ao.chat.modelFavorites";
const favorite: ModelFavorite = { harness: "codex", row: "model", model: "model", label: "Model", effort: "high", effortLabel: "High", fast: true };

beforeEach(() => {
	vi.resetModules();
	localStorage.clear();
});
afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
});

it("keeps the same model's settings and removals independent for simultaneous host readers", async () => {
	const { toggleModelFavorite, useModelFavorites } = await import("../../renderer/lib/model-favorites");
	const other = { ...favorite, effort: "low", effortLabel: "Low", fast: false };
	const { result } = renderHook(() => ({ a: useModelFavorites("host-a"), b: useModelFavorites("host-b"), anotherA: useModelFavorites("host-a") }));
	act(() => toggleModelFavorite(favorite, "host-a"));
	expect(result.current.a).toEqual([favorite]);
	expect(result.current.anotherA).toEqual([favorite]);
	expect(result.current.b).toEqual([]);
	act(() => toggleModelFavorite(other, "host-b"));
	act(() => toggleModelFavorite(favorite, "host-a"));
	expect(result.current.a).toEqual([]);
	expect(result.current.anotherA).toEqual([]);
	expect(result.current.b).toEqual([other]);
	expect(JSON.parse(localStorage.getItem(`${key}.host.host-a`)!)).toEqual([]);
	expect(JSON.parse(localStorage.getItem(`${key}.host.host-b`)!)).toEqual([other]);
});

it("changes subscriptions immediately when the same mounted picker changes hosts", async () => {
	const { toggleModelFavorite, useModelFavorites } = await import("../../renderer/lib/model-favorites");
	toggleModelFavorite(favorite, "host-a");
	const { result, rerender } = renderHook(({ hostId }) => useModelFavorites(hostId), { initialProps: { hostId: "host-a" } });
	expect(result.current).toEqual([favorite]);
	rerender({ hostId: "host-b" });
	expect(result.current).toEqual([]);
	act(() => toggleModelFavorite({ ...favorite, row: "another-model" }, "host-a"));
	expect(result.current).toEqual([]);
	rerender({ hostId: "host-a" });
	expect(result.current).toHaveLength(2);
});

it("restores each host's model and settings after a desktop restart", async () => {
	let favorites = await import("../../renderer/lib/model-favorites");
	favorites.toggleModelFavorite(favorite, "host-a");
	const other = { ...favorite, harness: "opencode-v2", thinking: true, effort: "80" };
	favorites.toggleModelFavorite(other, "host-b");
	vi.resetModules();
	favorites = await import("../../renderer/lib/model-favorites");
	const { result } = renderHook(() => ({ a: favorites.useModelFavorites("host-a"), b: favorites.useModelFavorites("host-b") }));
	expect(result.current).toEqual({ a: [favorite], b: [other] });
});

it("preserves the legacy local list without assigning it to any remote host", async () => {
	localStorage.setItem(key, JSON.stringify([favorite]));
	const { toggleModelFavorite, useModelFavorites } = await import("../../renderer/lib/model-favorites");
	const { result } = renderHook(() => ({ local: useModelFavorites(), explicitLocal: useModelFavorites("local"), a: useModelFavorites("host-a"), b: useModelFavorites("host-b") }));
	expect(result.current).toEqual({ local: [favorite], explicitLocal: [favorite], a: [], b: [] });
	act(() => toggleModelFavorite(favorite, "host-a"));
	expect(localStorage.getItem(key)).toBe(JSON.stringify([favorite]));
});

it.each(["broken JSON", "{}", '[null, {"harness":"codex"}]'])("ignores invalid saved host favourites: %s", async (stored) => {
	localStorage.setItem(`${key}.host.host-a`, stored);
	localStorage.setItem(`${key}.host.host-b`, JSON.stringify([favorite]));
	const { useModelFavorites } = await import("../../renderer/lib/model-favorites");
	const { result } = renderHook(() => ({ a: useModelFavorites("host-a"), b: useModelFavorites("host-b") }));
	expect(result.current).toEqual({ a: [], b: [favorite] });
});

it("keeps host favourites usable in memory when persistence is blocked", async () => {
	vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
	vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("full"); });
	const { toggleModelFavorite, useModelFavorites } = await import("../../renderer/lib/model-favorites");
	const { result } = renderHook(() => ({ a: useModelFavorites("host-a"), b: useModelFavorites("host-b") }));
	act(() => toggleModelFavorite(favorite, "host-a"));
	expect(result.current).toEqual({ a: [favorite], b: [] });
});
