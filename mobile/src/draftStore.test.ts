import { expect, it, vi } from "vitest";
import { DraftStore } from "./draftStore";
import type { DraftSession } from "./draftBridge";

const west = JSON.stringify(["river", "river", "river", "queue/new", "1", "draft"]);
const east = west.replace("new", "lane-0");
const chat = JSON.stringify(["river", "task", "lead", "chat/reply", "conversation", "draft"]);
const draft = (text: string) => ({ text, start: 3, end: 9, direction: "backward", top: 16 });

function device() {
	const records: Record<string, string> = {};
	const jobs: { changes: Record<string, string>; migration: string; resolve: () => void; reject: () => void }[] = [];
	const session: DraftSession = { workspace: "", entries: records, write(changes, migration) {
		return new Promise((resolve, reject) => jobs.push({ changes, migration, resolve, reject }));
	} };
	const store = new DraftStore(session, () => "navigation", vi.fn());
	return { jobs, store };
}

it("writes only changed fields and ignores late success, failure and delete replies", async () => {
	const { jobs, store } = device();
	store.set(west, draft("Bridge clearance at berth 1. ".repeat(2440)));
	store.set(east, draft("Bridge clearance at berth 2. ".repeat(2440)));
	await Promise.resolve();
	store.set(chat, draft("Check access"));
	await Promise.resolve();
	expect(Object.keys(jobs[1].changes)).toEqual([chat]);
	store.set(west, undefined);
	await Promise.resolve();
	expect(jobs[2].changes).toEqual({ [west]: "" });
	store.set(west, draft("Replacement"));
	await Promise.resolve();
	jobs[3].resolve();
	jobs[2].reject();
	jobs[0].resolve();
	jobs[1].resolve();
	await store.durable();
	expect(store.values.get(west)).toEqual(draft("Replacement"));
	expect(store.values.size).toBe(3);
	expect(store.warning).toBeUndefined();
});

it("keeps the newest failed edit available to copy while a stale save finishes", async () => {
	const { jobs, store } = device();
	store.set(chat, draft("Older"));
	await Promise.resolve();
	store.set(chat, draft("Latest"));
	await Promise.resolve();
	jobs[1].reject();
	jobs[0].resolve();
	await expect(store.durable()).rejects.toThrow();
	expect(store.unsaved).toEqual(["Latest"]);
	store.dismiss();
	const leave = vi.fn();
	store.guard(leave);
	expect(leave).not.toHaveBeenCalled();
	expect(store.warning?.leave).toBe(leave);
	const retry = store.retry();
	expect(Object.keys(jobs[2].changes)).toEqual([chat]);
	jobs[2].resolve();
	expect(await retry).toBe(true);
	expect(leave).not.toHaveBeenCalled();
	expect(store.warning).toBeUndefined();
});

it("holds legacy checkpoints until the entire migration and concurrent edits are durable", async () => {
	const { jobs, store } = device();
	store.migrate(new Map([[west, draft("Earlier")], [chat, draft("Message")]]));
	await Promise.resolve();
	store.set(west, draft("During migration"));
	jobs[0].reject();
	await expect(store.durable()).rejects.toThrow();
	expect(store.legacy).toBe(true);
	const retry = store.retry();
	expect(jobs[1].migration).toBe("navigation");
	expect(JSON.parse(jobs[1].changes[west])).toEqual(draft("During migration"));
	expect(JSON.parse(jobs[1].changes[chat])).toEqual(draft("Message"));
	store.set(chat, draft("Another edit"));
	jobs[1].resolve();
	await vi.waitFor(() => expect(jobs).toHaveLength(3));
	expect(jobs[2].migration).toBe("");
	jobs[2].resolve();
	expect(await retry).toBe(true);
	expect(store.legacy).toBe(false);
});

it("schedules the next edit after migration fails and keeps both copies available immediately", async () => {
	const { jobs, store } = device();
	store.migrate(new Map([[west, draft("First")]]));
	await Promise.resolve();
	jobs[0].reject();
	await expect(store.durable()).rejects.toThrow();
	store.dismiss();
	store.set(east, draft("Second"));
	expect(store.unsaved).toEqual(["First", "Second"]);
	await Promise.resolve();
	expect(jobs).toHaveLength(2);
	expect(jobs[1].changes).toEqual({ [west]: JSON.stringify(draft("First")), [east]: JSON.stringify(draft("Second")) });
	// User actions remain blocked until the new phone copy is confirmed.
	await expect(store.durable()).rejects.toThrow();
	jobs[1].resolve();
	await Promise.resolve();
	await store.durable();
	expect(store.legacy).toBe(false);
	expect(store.unsaved).toEqual([]);
});

it("ignores a late open from a detached pairing", async () => {
	const { connectDrafts } = await vi.importActual<typeof import("./draftBridge")>("./draftBridge");
	const ready = vi.fn(), fail = vi.fn();
	const requests: { handle: string; id: string }[] = [];
	window.aoDrafts = { onmessage: null, postMessage: raw => requests.push(JSON.parse(raw)) };
	try {
		connectDrafts("first", ready, fail)();
		connectDrafts("second", ready, fail);
		for (const { id, handle } of requests.reverse()) {
			window.aoDrafts.onmessage?.(new MessageEvent("message", { data: JSON.stringify({
				v: 1, handle, id, workspace: "", entries: { [chat]: JSON.stringify(draft(handle)) }, session: handle,
			}) }));
		}
		await vi.waitFor(() => expect(ready).toHaveBeenCalledTimes(1));
		expect(JSON.parse(ready.mock.calls[0][0].entries[chat])).toEqual(draft("second"));
		expect(fail).not.toHaveBeenCalled();
	} finally { delete window.aoDrafts; }
});

it("purges retired automation text, selections and interrupted writes before opening a paired workspace", async () => {
	const write = vi.fn().mockResolvedValue(undefined);
	const old = ["settings", "draft", "title", "Title-range"].map(field =>
		JSON.stringify(["", "removed", null, "automation/editor", "time", field]));
	const entries = Object.fromEntries(old.map(key => [key, JSON.stringify({ pending: { requestId: "old" } })]));
	const current = JSON.stringify(["", null, null, "automation/chat", null, "draft"]);
	entries[current] = JSON.stringify(draft("ordinary"));
	const store = new DraftStore({ workspace: "", entries, write }, () => "", vi.fn());
	expect([...store.values]).toEqual([[current, draft("ordinary")]]);
	await store.durable();
	expect(write).toHaveBeenCalledWith(Object.fromEntries(old.map(key => [key, ""])), "");
});
