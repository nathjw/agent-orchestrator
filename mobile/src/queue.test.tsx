import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { PairedClient } from "./client";
import type { NativePort } from "./bridge";
import { Workspace } from "./Workspace";
import { ProjectHome } from "./ProjectHome";
import { attention, deletionBlock, describe, eligibility, laneError, queueState, type Lane, type Queue, type Summary } from "./queue";

const lane: Lane = { id: "field", name: "Field", position: 1, projectId: "lab", maxConcurrency: 1, paused: false, createdAt: "today" };
const row = { id: "first", laneId: lane.id, position: 2, title: "Collect samples", state: "pending", phase: "pending",
	projectId: "lab", revision: 4, createdAt: "today", promptPreview: "Go north" } as Summary;
const view = { queue: { running: true, revision: 3, projectId: "lab" }, lanes: [lane], items: [row], hasMore: false } as Queue;
const active: Summary = { ...row, id: "lead", leadSessionId: "lab-1", state: "in_progress", phase: "running", position: 3 };

it("keeps reservations ahead of pending items and drafts, even across a paused restart", () => {
	const paused = { ...lane, paused: true };
	const items = [row, active, { ...row, id: "draft", draft: true }];
	const running = queueState({ ...view, items, lanes: [paused] });
	expect(running.lanes[0].items[0]).toBe(active);
	expect(running).toMatchObject({ drafts: 1, pending: 1, alerts: [] });
	expect(describe(row, true, running.lanes[0]).reason).toBe("Lane paused");
	const full = queueState({ ...view, items }).lanes[0];
	expect(describe(row, true, full).reason).toMatch(/slots occupied/);
	expect(describe({ ...row, draft: true }, true, full).reason).toBeUndefined();
	expect(describe(row, false, full).reason).toMatch(/queue start/);
	const stopped = { ...view, queue: { ...view.queue, running: false } };
	expect(queueState({ ...stopped, items }).shutdown).toBe(true);
	expect(queueState({ ...stopped, items: [{ ...active, phase: "stopping", error: "Stop failed" }] }).label).toBe("Restart blocked");
	const parked = queueState({ ...stopped, items: [{ ...active, phase: "paused" }] });
	expect(parked.shutdown).toBe(false);
	expect(parked.active).toHaveLength(1);
});

it("keeps cancelled prerequisites visible while excluding ordinary waits and terminal items from retry", () => {
	const cancelled: Summary = { ...active, state: "completed", phase: "completed", laneId: "archive", outcome: "cancelled" };
	const link = { ...cancelled, title: "Layout" };
	const waiting = { ...row, dependencies: [link] };
	expect(attention(waiting)).toMatch(/cancelled/);
	expect(attention({ ...waiting, draft: true })).toBeUndefined();
	expect(attention({ ...waiting, dependencies: [{ ...link, outcome: undefined, state: "in_progress" }] })).toBeUndefined();
	expect(queueState({ ...view, items: [cancelled, waiting] }).history).toEqual([cancelled]);
	expect(eligibility({ ...cancelled, error: "cancelled" }).retry).toBe(false);
	expect(eligibility({ ...active, error: "automatic retry" }).retry).toBe(false);
	expect(eligibility({ ...active, phase: "blocked", leadSessionId: undefined, error: "replacement" }).retry).toBe(false);
	expect(eligibility({ ...active, phase: "stopping", error: "shutdown" }).retry).toBe(true);
	expect(eligibility({ ...row, error: "launch" }).retry).toBe(true);
});

it("enforces the daemon's name, capacity, lane count and deletion constraints", () => {
	for (const limit of ["", "-1", "0", "1e2", "0.5", "101"]) expect(laneError(view, "North", limit)).toBeTruthy();
	for (const name of ["", "fIELD", "A\u0001B", "A".repeat(61)]) expect(laneError(view, name, "1")).toBeTruthy();
	expect(laneError(view, "🌊".repeat(60), "100")).toBeUndefined();
	expect(laneError({ ...view, lanes: Array(16).fill(lane) }, "North", "1")).toMatch(/16/);
	expect(deletionBlock({ ...view, items: [] }, lane)).toMatch(/at least one/);
	const other = { ...lane, id: "other" };
	const two = { ...view, lanes: [lane, other] };
	expect(deletionBlock(two, lane)).toMatch(/finish/);
	expect(deletionBlock(two, other)).toBeUndefined();
});

const button = (name: string | RegExp) => screen.getByRole("button", { name });
function fixture() {
	const snapshot = structuredClone(view);
	const project = { id: "lab", name: "River", kind: "scratch" as const, folderMissing: false, path: "", sessionPrefix: "lab" };
	const calls: string[] = [];
	const writes: unknown[] = [];
	const replies: ((body: unknown, status?: number) => void)[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op === "cancel" || msg.op === "checkpoint") return;
		calls.push(msg.op);
		if (msg.op === "setProjectWorkQueueRunning") writes.push(msg.args.body);
		replies.push((body, status = 200) => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, body, status }) })));
	} };
	const scope = { handle: "phone", generation: "one" };
	const client = new PairedClient(port, scope, vi.fn());
	client.reconciled(0);
	render(<Workspace port={port} handle={scope.handle}>
		<ProjectHome host={{ handle: scope.handle, label: "Home", address: "https://test.invalid", status: "ONLINE" }}
			client={client} warning="" data={{ ...scope, projects: [project], synced: 100 }} manage={vi.fn()} reconnect={vi.fn()} />
	</Workspace>);
	fireEvent.click(button(/River/));
	fireEvent.click(button("Queue"));
	async function reply(body: unknown = snapshot, status = 200, op = calls.at(-1)!) {
		await act(async () => replies[calls.lastIndexOf(op)](body, status));
	}
	return { calls, reply, snapshot, client, writes };
}

it("retains a partial save, reloads the lane and gates missing host operations", async () => {
	const { calls, reply, snapshot } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.change(screen.getByLabelText("Max concurrency"), { target: { value: "3" } });
	fireEvent.click(button("Save changes"));
	await reply();
	expect(calls.at(-1)).toBe("renameWorkQueueLane");
	snapshot.lanes[0].name = "North";
	await reply({ ok: true });
	await reply();
	expect(calls.at(-1)).toBe("setWorkQueueLaneConcurrency");
	await reply({ code: "ROUTE_NOT_FOUND" }, 404);
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	await reply();
	const sheet = within(screen.getByRole("dialog"));
	expect(sheet.getByText(/Renamed to.*Concurrency was not confirmed.*setWorkQueueLaneConcurrency/)).toBeVisible();
	expect(sheet.getByText(/Host · North · Max 1/)).toBeVisible();
	expect(sheet.getByLabelText("Max concurrency")).toHaveValue("3");
	expect(button("Save changes")).toBeDisabled();
});

it("rejects a Desktop edit between opening and saving without overwriting either copy", async () => {
	const { calls, reply, snapshot } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.click(button("Save changes"));
	snapshot.lanes[0].name = "South";
	await reply();
	await reply();
	expect(screen.getByLabelText("Lane name")).toHaveValue("North");
	expect(screen.getByText(/Host · South/)).toBeVisible();
	expect(calls).not.toContain("renameWorkQueueLane");
	fireEvent.click(button("Reload host values"));
	expect(screen.getByLabelText("Lane name")).toHaveValue("South");
});

it("gates duplicate stops and lost replies until a verified read, never replays on refresh", async () => {
	const { calls, reply, snapshot } = fixture();
	snapshot.items.push(active);
	await reply();
	fireEvent.click(button("Stop queue"));
	const stop = within(screen.getByRole("dialog")).getByRole("button", { name: "Stop queue" });
	act(() => { fireEvent.click(stop); fireEvent.click(stop); });
	await reply();
	expect(calls.at(-1)).toBe("setProjectWorkQueueRunning");
	await reply({}, 408);
	expect(button("Stop queue")).toBeDisabled();
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	await reply({}, 503);
	expect(button("Stop queue")).toBeDisabled();
	fireEvent.click(button("Refresh queue"));
	snapshot.queue.running = false;
	snapshot.items[1].phase = "stopping";
	await reply();
	expect(button("Start queue")).toBeDisabled();
	snapshot.items[1].phase = "paused";
	fireEvent.click(button("Refresh queue"));
	await reply();
	expect(button("Start queue")).toBeEnabled();
	expect(calls.filter(c => c === "setProjectWorkQueueRunning")).toHaveLength(1);
});

it("identifies an incompatible queue snapshot and refuses cross-project rows", async () => {
	const { reply } = fixture();
	await reply({ ...view, lanes: [{ ...lane, paused: undefined }] });
	expect(screen.getByRole("alert")).toHaveTextContent("Update AO");
	fireEvent.click(button("Refresh queue"));
	await reply({ ...view, items: [{ ...row, projectId: "other" }] });
	expect(screen.queryByText(row.title!)).toBeNull();
	expect(screen.queryByRole("button", { name: "Stop queue" })).toBeNull();
});

it("checks renamed values again after an early change event before sending the second write", async () => {
	const { calls, reply, snapshot, client } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.change(screen.getByLabelText("Max concurrency"), { target: { value: "2" } });
	fireEvent.click(button("Save changes"));
	await reply();
	act(() => client.invalidate());
	await reply({ ok: true });
	expect(calls.at(-1)).toBe("renameWorkQueueLane");
	await act(async () => client.reconciled(client.version));
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	snapshot.lanes[0].name = "North";
	snapshot.lanes[0].maxConcurrency = 4;
	await reply();
	await reply();
	expect(calls).not.toContain("setWorkQueueLaneConcurrency");
	expect(screen.getByText(/Host · North · Max 4/)).toBeVisible();
	expect(button("Save changes")).toBeDisabled();
});

it("follows the selected item through admission and refuses to retry a stale failure", async () => {
	const { calls, reply, snapshot } = fixture();
	const failed = { ...row, error: "Launch failed", prompt: "Go north" };
	snapshot.items = [failed];
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: failed });
	fireEvent.click(button("Retry"));
	fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Retry" }));
	const admitted = { ...row, state: "in_progress", phase: "starting", revision: 5, prompt: "Go north" };
	await reply({ item: admitted });
	expect(calls).not.toContain("retryWorkQueueItem");
	expect(calls.slice(-2).sort()).toEqual(["getProjectWorkQueue", "getWorkQueueItem"]);
	await reply({ item: admitted }, 200, "getWorkQueueItem");
	expect(screen.getByText("Starting · Revision 5")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
});

it("retries a queue error with the reviewed intent and revision, without starting a stopped queue", async () => {
	const { reply, snapshot, writes } = fixture();
	snapshot.queue.running = false;
	snapshot.queue.error = "Shutdown notice failed";
	await reply();
	fireEvent.click(button("Retry queue"));
	fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Retry queue" }));
	await reply();
	expect(writes).toEqual([{ running: false, revision: 3 }]);
	delete snapshot.queue.error;
	snapshot.queue.revision++;
	await reply({ queue: snapshot.queue }, 202);
	await reply();
	expect(screen.queryByRole("button", { name: "Retry queue" })).toBeNull();
	expect(button("Start queue")).toBeEnabled();
});
