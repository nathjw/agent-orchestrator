import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { refKey } from "../lib/hosts";

const storageKey = "ao.board.hidden-on-hold-scopes";
const scope = refKey({ host: "box-a", id: "shared" });
const otherScope = refKey({ host: "box-b", id: "shared" });

beforeEach(() => {
	window.localStorage.removeItem(storageKey);
	window.localStorage.removeItem("ao.board.show-archived-scopes");
	vi.resetModules();
});

afterEach(() => vi.restoreAllMocks());

it("restores each board's choice after a fresh store load, including unchecking", async () => {
	let { useBoardViewStore } = await import("./board-view-store");
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([]);
	useBoardViewStore.getState().setHideOnHold(scope, true);
	useBoardViewStore.getState().setHideOnHold(otherScope, true);
	vi.resetModules();
	({ useBoardViewStore } = await import("./board-view-store"));
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([scope, otherScope]);
	useBoardViewStore.getState().setHideOnHold(scope, false);
	vi.resetModules();
	({ useBoardViewStore } = await import("./board-view-store"));
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([otherScope]);
});

it.each(["invalid json", "null", "{}", '[false, 42]'])("ignores invalid saved preferences: %s", async (saved) => {
	window.localStorage.setItem(storageKey, saved);
	const { useBoardViewStore } = await import("./board-view-store");
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([]);
});

it("keeps the toggle usable when storage is unavailable", async () => {
	vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("Unavailable"); });
	vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("Unavailable"); });
	const { useBoardViewStore } = await import("./board-view-store");
	useBoardViewStore.getState().setHideOnHold(scope, true);
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([scope]);
	useBoardViewStore.getState().setHideOnHold(scope, false);
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([]);
});

it("opts in to archived tasks per board independently of hiding held tasks", async () => {
	let { useBoardViewStore } = await import("./board-view-store");
	expect(useBoardViewStore.getState().showArchivedScopes).toEqual([]);
	useBoardViewStore.getState().setShowArchived(scope, true);
	useBoardViewStore.getState().setHideOnHold(otherScope, true);
	vi.resetModules();
	({ useBoardViewStore } = await import("./board-view-store"));
	expect(useBoardViewStore.getState().showArchivedScopes).toEqual([scope]);
	useBoardViewStore.getState().setShowArchived(scope, false);
	vi.resetModules();
	({ useBoardViewStore } = await import("./board-view-store"));
	expect(useBoardViewStore.getState().showArchivedScopes).toEqual([]);
	expect(useBoardViewStore.getState().hiddenOnHoldScopes).toEqual([otherScope]);
});
