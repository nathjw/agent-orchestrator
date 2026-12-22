import { afterEach, describe, expect, it, vi } from "vitest";
import { purgeRetiredStorage } from "./purge-retired-storage";

const retired = [
	"ao.taskComposer.preferences.v1",
	"ao.chat.modelFavorites", "ao.clone.lastDestinationParent", "ao.import.lastRemoteUrl",
	'ao.agentModels.v1:["box","codex"]:""',
	'ao.agentModels.v1:["local","codex"]:"@cred:openai_api_key"',
	'ao.agentModels.v1:["box","opencode-v2"]:"old-project"',
	"ao.cloudPreparedSessions.v1",
	"ao.cloudShellTerminals",
	"ao.cloudNotifications.cleared:https://cloud.test:org:user",
	"ao.cloud.files.diffStyle",
	"ao.cloud.files.viewed.session.repo.commit",
	"cloud-chat-settings:org:session:codex",
	"cloud-chat-native:org:session:codex",
	"cloud-chat-approval:org:project:codex",
];

afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); sessionStorage.clear(); });

describe("retired browser data purge", () => {
	it.each(["localStorage", "sessionStorage"] as const)("deletes retired %s entries and preserves current preferences", (name) => {
		const storage = window[name];
		for (const key of retired) storage.setItem(key, "malformed old data");
		const retained = ['ao.agentModels.v2:["box","codex"]', "ao.chat.modelFavorites.host.host-a", "ao.chat.modelFavorites.host.host-b", "ao.thin.chat-width.v1", "ao.sidebar.remote-unpins", "theme", "unrelated", "cloud-chat-settings-other"];
		for (const key of retained) storage.setItem(key, "keep");
		purgeRetiredStorage(storage);
		purgeRetiredStorage(storage);
		for (const key of retired) expect(storage.getItem(key)).toBeNull();
		for (const key of retained) expect(storage.getItem(key)).toBe("keep");
		expect(storage.length).toBe(retained.length);
	});

	it("purges unopened retired drafts while retaining current drafts and ownership leases", () => {
		const saved = new Map([
			["ao.chat.draft:old-1", JSON.stringify({ schemaVersion: 1 })],
			["ao.chat.draft:old-2", JSON.stringify({ schemaVersion: 2, composer: { delivery: { clientMessageId: "old-send" } } })],
			["ao.chat.draft:current", JSON.stringify({ schemaVersion: 3 })],
			["ao.chat.draft:future", JSON.stringify({ schemaVersion: 4 })],
			["ao.chat.draft.active:old-2", JSON.stringify({ schemaVersion: 1, incarnation: "current" })],
		]);
		for (const [key, value] of saved) localStorage.setItem(key, value);
		purgeRetiredStorage(localStorage);
		purgeRetiredStorage(localStorage);
		expect(localStorage.getItem("ao.chat.draft:old-1")).toBeNull();
		expect(localStorage.getItem("ao.chat.draft:old-2")).toBeNull();
		for (const key of ["ao.chat.draft:current", "ao.chat.draft:future", "ao.chat.draft.active:old-2"]) {
			expect(localStorage.getItem(key)).toBe(saved.get(key));
		}
	});

	it("purges both stores when the renderer startup module loads", async () => {
		localStorage.setItem(retired[0], "old");
		sessionStorage.setItem(retired[1], "old");
		vi.resetModules();
		await import("./purge-retired-storage");
		expect(localStorage.length).toBe(0);
		expect(sessionStorage.length).toBe(0);
	});

	it("continues startup and cleans session storage when local storage is unavailable", async () => {
		sessionStorage.setItem(retired[0], "old");
		vi.spyOn(window, "localStorage", "get").mockImplementation(() => { throw new DOMException("blocked", "SecurityError"); });
		vi.resetModules();
		await expect(import("./purge-retired-storage")).resolves.toBeDefined();
		expect(sessionStorage.length).toBe(0);
	});
});
