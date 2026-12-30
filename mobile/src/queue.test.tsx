import { choose, header, menu, more, pull } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { marked } from "marked";
import { Markdown } from "./Markdown";
import { PairedClient } from "./client";
import { impact } from "./queueActions";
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
function fixture(initial?: string) {
	const snapshot = structuredClone(view);
	const project = { id: "lab", name: "River", kind: "scratch" as const, folderMissing: false, path: "", sessionPrefix: "lab" };
	const calls: string[] = [];
	const writes: unknown[] = [];
	const replies: ((body: unknown, status?: number | string) => void)[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op === "cancel" || msg.op === "checkpoint") return;
		calls.push(msg.op);
		if (msg.op === "setProjectWorkQueueRunning" || msg.op === "updateWorkQueueLane") writes.push(msg.args.body);
		replies.push((body, status = 200) => {
			const response = typeof status === "string" ? { failure: status } : { body, status };
			port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, ...response }) }));
		});
	} };
	const scope = { handle: "phone", generation: "one" };
	const client = new PairedClient(port, scope, vi.fn());
	client.reconciled(0);
	render(<Workspace port={port} handle={scope.handle} initial={initial}>
		<ProjectHome host={{ handle: scope.handle, label: "Home", address: "https://test.invalid", status: "ONLINE" }}
			client={client} warning="" data={{ ...scope, projects: [project], synced: 100 }} manage={vi.fn()} reconnect={vi.fn()} />
	</Workspace>);
	fireEvent.click(button(/River/));
	menu("Queue");
	async function reply(body: unknown = snapshot, status: number | string = 200, op = calls.at(-1)!) {
		await act(async () => replies[calls.lastIndexOf(op)](body, status));
	}
	return { calls, reply, snapshot, client, writes };
}

it("delays a cold queue, reports a failed read and keeps cached work through refresh", async () => {
	vi.useFakeTimers();
	try {
		const { reply } = fixture();
		expect(screen.queryByText(/Loading the work queue/)).toBeNull();
		await act(() => vi.advanceTimersByTimeAsync(250));
		expect(screen.getByText("Loading the work queue…")).toHaveClass("pane-state");
		expect(button("Search")).toBeEnabled();
		await reply({}, 503);
		expect(screen.getByText(/Couldn’t load the work queue/)).toBeVisible();
		expect(screen.queryByText(/No work|Loading the work queue/)).toBeNull();
		pull("queue");
		await reply();
		pull("queue");
		await act(() => vi.advanceTimersByTimeAsync(300));
		expect(button(/Collect samples/)).toBeVisible();
		expect(screen.queryByText(/Loading the work queue/)).toBeNull();
		await reply({}, 503);
		expect(button(/Collect samples/)).toBeVisible();
		expect(screen.getByText(/Last synced/)).toBeVisible();
	} finally { vi.useRealTimers(); }
});

it("keeps incomplete counts honest, including empty lanes, and exposes the first dependency in order", async () => {
	const { snapshot, reply, writes } = fixture();
	snapshot.hasMore = true;
	snapshot.lanes.push({ ...lane, id: "south", name: "South" });
	snapshot.items[0].dependencies = [{ ...active, title: "Route survey" }, { ...active, id: "another", title: "Second requirement" }];
	await reply();
	expect(button(/Collect samples/)).toHaveTextContent("Requires Route survey and 1 more");
	expect(button("1 lane without listed work")).toBeVisible();
	expect(screen.getByText(/Counts and search/)).toBeVisible();
	choose("Needs you (0 listed)");
	expect(screen.getByText("No item alerts.")).toBeVisible();
	choose("All work");
	expect(button("Focus Field")).toBeVisible();
	expect(writes).toEqual([]);
});

it("restores a lane draft without reopening the obsolete manager", async () => {
	const entries = [
		[JSON.stringify(["lab", null, null, "lanes", null, "manage"]), true],
		[JSON.stringify(["lab", null, null, "lanes", null, "lane"]), { name: "Phone notes", limit: "3" }],
	];
	const { reply, writes } = fixture(JSON.stringify({ v: 1, handle: "phone", entries }));
	await reply();
	expect(screen.getAllByRole("dialog")).toHaveLength(1);
	expect(screen.getByLabelText("Lane name")).toHaveValue("Phone notes");
	expect(screen.getByLabelText("Max concurrency")).toHaveValue("3");
	fireEvent.click(button("Close New lane"));
	fireEvent.click(button("Discard"));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(writes).toEqual([]);
});

it("keeps partial counts honest and refuses a replacement while an empty lane menu is open", async () => {
	const { snapshot, reply } = fixture();
	snapshot.hasMore = true;
	snapshot.lanes.push({ ...lane, id: "south", name: "South", maxConcurrency: 7 });
	await reply();
	const toggle = button("1 lane without listed work");
	expect(toggle).toHaveAttribute("aria-expanded", "false");
	fireEvent.click(toggle);
	expect(toggle).toHaveAttribute("aria-expanded", "true");
	expect(button("Focus South")).toHaveAccessibleDescription("0/7 active listed");
	pull("queue");
	fireEvent.click(button("South lane options"));
	snapshot.lanes[1].createdAt = "new";
	await reply();
	expect(button("Edit lane")).toBeDisabled();
	expect(button("New draft")).toBeDisabled();
	fireEvent.click(button("Close Lane options"));
	snapshot.items = [];
	pull("queue");
	await reply();
	expect(screen.getByText("No active or pending work listed.")).toBeVisible();
	expect(button("Focus Field")).toBeVisible();
	expect(button("Focus South")).toBeVisible();
	expect(screen.queryByText(/empty lane/)).toBeNull();
});

it("keeps a lane selection bound to its creation across refreshes and leaves a replacement alone", async () => {
	const { snapshot, reply, writes } = fixture();
	await reply();
	fireEvent.click(button("Focus Field"));
	snapshot.lanes[0].name = "Renamed";
	pull("queue");
	await reply();
	expect(button(/^Choose view · Renamed/)).toBeVisible();
	snapshot.lanes[0].createdAt = "tomorrow";
	pull("queue");
	await reply();
	expect(screen.queryByRole("button", { name: /Collect samples/ })).toBeNull();
	fireEvent.click(button(/Lane unavailable · Show all work/));
	expect(button(/Collect samples/)).toBeVisible();
	expect(writes).toEqual([]);
});

it("keeps old hosts browsable without falling back to any unguarded lane write", async () => {
	const { calls, reply, writes } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.change(screen.getByLabelText("Max concurrency"), { target: { value: "3" } });
	fireEvent.click(button("Save changes"));
	await reply();
	expect(calls.at(-1)).toBe("updateWorkQueueLane");
	await reply({ code: "ROUTE_NOT_FOUND" }, 404);
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	await reply();
	const sheet = within(screen.getByRole("dialog"));
	expect(sheet.getByText(/Update AO on the host to edit or pause/)).toBeVisible();
	expect(sheet.getByLabelText("Lane name")).toHaveValue("North");
	expect(sheet.getByLabelText("Max concurrency")).toHaveValue("3");
	expect(button("Save changes")).toBeDisabled();
	fireEvent.click(button("Close Edit lane"));
	fireEvent.click(button("Discard"));
	expect(button(/Collect samples/)).toBeEnabled();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	expect(button("Pause lane")).toBeDisabled();
	expect(calls.filter(op => op.includes("Lane"))).toEqual(["updateWorkQueueLane"]);
	expect(writes).toHaveLength(1);
});

it("compares both copies after a Desktop edit, requires deliberate review and one explicit save", async () => {
	const { calls, reply, snapshot, writes } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	const save = button("Save changes");
	act(() => { fireEvent.click(save); fireEvent.click(save); });
	expect(writes).toEqual([]);
	await reply();
	const { position: _, ...reviewed } = lane;
	expect(writes).toEqual([{ reviewed, name: "North", maxConcurrency: 1 }]);
	Object.assign(snapshot.lanes[0], { name: "South", maxConcurrency: 4, paused: true });
	await reply({ code: "WORK_QUEUE_LANE_CHANGED" }, 409);
	expect(button("Review again")).toBeDisabled();
	await reply();
	const sheet = within(screen.getByRole("dialog"));
	expect(sheet.getByLabelText("Lane name")).toHaveValue("North");
	expect(sheet.getByText("Lane changed on the host")).toBeVisible();
	expect(sheet.getByText("South")).toBeVisible();
	expect(sheet.getByText("Max 4 · Paused")).toBeVisible();
	fireEvent.click(button("Review again"));
	expect(writes).toHaveLength(1);
	expect(sheet.getByLabelText("Max concurrency")).toHaveValue("4");
	fireEvent.click(button("Save changes"));
	await reply();
	expect(writes[1]).toEqual({ reviewed: { ...reviewed, name: "South", maxConcurrency: 4, paused: true },
		name: "North", maxConcurrency: 4 });
	await reply({ ok: true });
	snapshot.lanes[0].name = "North";
	await reply();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls.filter(op => op.includes("Lane"))).toEqual(["updateWorkQueueLane", "updateWorkQueueLane"]);
});

it("refreshes a stale pause only by deliberate reload and never replays it", async () => {
	const { reply, snapshot, writes } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	fireEvent.click(button("Pause lane"));
	await reply();
	expect(writes[0]).toMatchObject({ reviewed: { paused: false, name: "Field" }, paused: true });
	snapshot.lanes[0].name = "South";
	await reply({ code: "WORK_QUEUE_LANE_CHANGED" }, 409);
	await reply();
	fireEvent.click(button("Reload host"));
	expect(screen.getByLabelText("Lane name")).toHaveValue("South");
	expect(button("Pause lane")).toBeEnabled();
	expect(writes).toHaveLength(1);
});

it.each([true, false])("keeps copyable input after deletion or replacement (removed=%s)", async removed => {
	const { reply, snapshot, writes } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.click(button("Save changes"));
	await reply();
	snapshot.items = [];
	snapshot.lanes = [{ ...lane, id: removed ? "other" : lane.id, createdAt: "tomorrow" }];
	await reply({ code: "WORK_QUEUE_LANE_CHANGED" }, 409);
	await reply();
	expect(screen.getByText("Lane deleted on the host")).toBeVisible();
	expect(screen.getByLabelText("Lane name")).toBeEnabled();
	expect(screen.getByLabelText("Lane name")).toHaveValue("North");
	expect(screen.queryByRole("button", { name: /Save changes|Review again|Reload host/ })).toBeNull();
	expect(writes).toHaveLength(1);
});

it("keeps the queue menu usable during manual refresh and blocks it on a failed read", async () => {
	const { reply, calls } = fixture();
	await reply();
	pull("queue");
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	header("More");
	const stop = button("Stop queue");
	expect(stop).toBeEnabled();
	await reply({}, 403);
	expect(stop.isConnected && !stop.hasAttribute("disabled")).toBe(false);
	expect(calls).not.toContain("setProjectWorkQueueRunning");
});

it.each([true, false])("shows a transition until the post-write snapshot for running=%s", async running => {
	const { snapshot, reply, writes } = fixture();
	snapshot.queue.running = running;
	await reply();
	const action = running ? "Stop queue" : "Start queue";
	const pending = running ? "Stopping" : "Starting";
	more(action);
	fireEvent.click(button(action));
	const header = within(screen.getByRole("banner"));
	expect(header.getByText(pending)).toBeVisible();
	await reply();
	await reply({ queue: { ...snapshot.queue, revision: 4, running: !running } }, 202);
	expect(header.getByText(pending)).toBeVisible();
	expect(screen.queryByText(/Queue (start|stop) requested/)).toBeNull();
	// Another device reversed it before the phone read the project.
	snapshot.queue.revision = 5;
	await reply();
	expect(header.getByText(running ? "Running" : "Stopped")).toBeVisible();
	expect(writes).toEqual([{ revision: 3, running: !running }]);
});

it("gates duplicate stops and lost replies until a verified read, never replays on refresh", async () => {
	const { calls, reply, snapshot } = fixture();
	snapshot.items.push(active);
	await reply();
	more("Stop queue");
	const stop = within(screen.getByRole("dialog")).getByRole("button", { name: "Stop queue" });
	act(() => { fireEvent.click(stop); fireEvent.click(stop); });
	await reply();
	expect(calls.at(-1)).toBe("setProjectWorkQueueRunning");
	await reply({}, 408);
	header("More");
	expect(button("Stop queue")).toBeDisabled();
	fireEvent.click(button("Close More"));
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	await reply({}, 503);
	header("More");
	expect(button("Stop queue")).toBeDisabled();
	fireEvent.click(button("Close More"));
	pull("queue");
	snapshot.queue.running = false;
	snapshot.items[1].phase = "stopping";
	await reply();
	header("More");
	expect(button("Start queue")).toBeDisabled();
	fireEvent.click(button("Close More"));
	snapshot.items[1].phase = "paused";
	pull("queue");
	await reply();
	header("More");
	expect(button("Start queue")).toBeEnabled();
	fireEvent.click(button("Close More"));
	expect(calls.filter(c => c === "setProjectWorkQueueRunning")).toHaveLength(1);
});

it("identifies an incompatible queue snapshot and refuses cross-project rows", async () => {
	const { reply } = fixture();
	await reply({ ...view, lanes: [{ ...lane, paused: undefined }] });
	expect(screen.getByRole("alert")).toHaveTextContent("Update AO");
	pull("queue");
	await reply({ ...view, items: [{ ...row, projectId: "other" }] });
	expect(screen.queryByText(row.title!)).toBeNull();
	header("More");
	expect(screen.queryByRole("button", { name: "Stop queue" })).toBeNull();
});

it.each([504, "INCOMPATIBLE"])("reconciles a lost combined reply (%s) and early invalidation without a second write", async failure => {
	const { calls, reply, snapshot, client, writes } = fixture();
	await reply();
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	fireEvent.change(screen.getByLabelText("Lane name"), { target: { value: "North" } });
	fireEvent.change(screen.getByLabelText("Max concurrency"), { target: { value: "2" } });
	fireEvent.click(button("Save changes"));
	await reply();
	act(() => client.invalidate());
	Object.assign(snapshot.lanes[0], { name: "North", maxConcurrency: 2 });
	await reply({}, failure);
	expect(calls.at(-1)).toBe("getProjectWorkQueue");
	await reply({}, 503);
	expect(button("Review again")).toBeDisabled();
	fireEvent.click(button("Retry lanes"));
	await reply();
	expect(client.laneUpdatesUnavailable).toBe(false);
	expect(screen.queryByText(/Update AO on the host/)).toBeNull();
	expect(screen.getByText("The host now matches your change.")).toBeVisible();
	fireEvent.click(button("Review again"));
	expect(button("Save changes")).toBeDisabled();
	expect(writes).toHaveLength(1);
});

it("refreshes the open item on an attachment conflict without a live update", async () => {
	const { calls, reply } = fixture();
	const item = { ...row, prompt: "Go north", attachments: [
		{ path: "attachment-" + "a".repeat(64) + ".md", name: "Map.md", mimeType: "text/markdown", bytes: 7 },
	] };
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	fireEvent.click(button(/Preview Map.md/));
	await reply({ code: "WORK_QUEUE_CHANGED" }, 409);
	expect(calls.at(-1)).toBe("getWorkQueueItem");
	await reply({ item: { ...item, revision: 5, prompt: "Go south" } });
	fireEvent.click(button("Close Map.md"));
	expect(screen.getByText("Go south")).toBeVisible();
	expect(calls.filter(op => op === "downloadWorkQueueAttachment")).toHaveLength(1);
});

it("follows the selected item through admission and refuses to retry a stale failure", async () => {
	const { calls, reply, snapshot } = fixture();
	const failed = { ...row, error: "Launch failed", prompt: "Go north" };
	snapshot.items = [failed];
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: failed });
	more("Retry");
	fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Retry" }));
	const admitted = { ...row, state: "in_progress", phase: "starting", revision: 5, prompt: "Go north" };
	await reply({ item: admitted });
	expect(calls).not.toContain("retryWorkQueueItem");
	expect(calls.slice(-2).sort()).toEqual(["getProjectWorkQueue", "getWorkQueueItem"]);
	await reply({ item: admitted }, 200, "getWorkQueueItem");
	expect(button(/Choose view · Work item.*Revision 5/)).toBeVisible();
	expect(screen.getByText("Starting")).toBeVisible();
	header("More");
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
	header("More");
	expect(button("Start queue")).toBeEnabled();
	fireEvent.click(button("Close More"));
});

it.each(["Start queue", "Retry queue"])("rechecks %s when Desktop moves the only pending item out of a paused lane", async action => {
	const { snapshot, reply, writes } = fixture();
	snapshot.queue.running = action === "Retry queue";
	if (snapshot.queue.running) snapshot.queue.error = "Admission paused";
	snapshot.lanes[0].paused = true;
	snapshot.lanes.push({ ...lane, id: "open", name: "Open" });
	await reply();
	function confirmAction() {
		fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: action }));
	}
	if (action === "Retry queue") fireEvent.click(button(action));
	else more(action);
	if (action === "Retry queue") expect(screen.getByRole("dialog")).toHaveTextContent(/can start eligible work/i);
	snapshot.items[0].laneId = "open";
	snapshot.items[0].revision++;
	confirmAction();
	await reply();
	expect(writes).toEqual([]);
	await reply();
	expect(screen.getByText(/queue changed/i)).toBeVisible();
	if (action === "Retry queue") fireEvent.click(button(action));
	else more(action);
	confirmAction();
	await reply();
	expect(writes).toEqual([{ running: true, revision: 3 }]);
});

it("invalidates reviewed starts on capacity or pending identity, revision or assignment changes", () => {
	const stopped = { ...view, queue: { ...view.queue, running: false } };
	for (const edit of [{ id: "replacement" }, { revision: 5 }, { laneId: "moved" }]) {
		expect(impact({ ...stopped, items: [{ ...row, ...edit }] })).not.toEqual(impact(stopped));
	}
	expect(impact({ ...stopped, lanes: [{ ...lane, maxConcurrency: 2 }] })).not.toEqual(impact(stopped));
});

const followup: Summary = { ...active, title: "Released brief", autoMerge: true, canCancelFollowup: true,
	state: "completed", phase: "completed", outcome: "completed" };

it("reviews follow-up leads separately from lane slots and rejects a stale stop after ownership changes", async () => {
	const { snapshot, reply, writes } = fixture();
	snapshot.items = [{ ...followup }];
	await reply();
	expect(queueState(snapshot).lanes[0].active).toHaveLength(0);
	more("Stop queue");
	const dialog = screen.getByRole("dialog");
	expect(dialog).toHaveTextContent(/0 active.*1 follow-up/);
	expect(dialog).toHaveTextContent(/Released brief · lab-1/);
	snapshot.items[0].canCancelFollowup = false;
	fireEvent.click(within(dialog).getByRole("button", { name: "Stop queue" }));
	await reply();
	expect(writes).toEqual([]);
});

it("distinguishes unconfirmed follow-up shutdown from a failed stop without occupying a lane", async () => {
	const { snapshot, reply } = fixture();
	snapshot.queue.running = false;
	snapshot.items = [{ ...followup }];
	await reply();
	expect(screen.getByText("Stop unconfirmed")).toBeVisible();
	header("More");
	expect(button("Start queue")).toBeEnabled();
	fireEvent.click(button("Close More"));
	more("Start queue");
	expect(screen.getByRole("dialog")).toHaveTextContent(/Released brief · lab-1/);
	fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
	snapshot.items[0].error = "Manual intervention required: Follow-up stop failed: timeout";
	pull("queue");
	await reply();
	expect(screen.getByText("Restart blocked")).toBeVisible();
	header("More");
	expect(button("Start queue")).toBeDisabled();
	fireEvent.click(button("Close More"));
	expect(screen.getByText(/Follow-up stop failed/)).toBeVisible();
	expect(queueState(snapshot).alerts).toEqual(snapshot.items);
	expect(eligibility(snapshot.items[0]).retry).toBe(false);
});

it("shows shutdown backoff without offering recovery until the daemon exhausts retries", () => {
	for (const attempt of [1, 2]) {
		const stopping: Summary = { ...active, phase: "stopping", error: "Retrying shutdown operation (" + attempt + "/3): timeout" };
		const status = queueState({ ...view, queue: { ...view.queue, running: false }, items: [stopping] });
		expect(status.alerts).toEqual([]);
		expect(status.label).toBe("Stopping");
		expect(describe(stopping, false)).toMatchObject({ phase: "Stopping", reason: stopping.error });
		expect(eligibility(stopping).retry).toBe(false);
		const manual = "Manual intervention required: task request interrupted.";
		const fenced = { ...stopping, error: manual + "\nStop failed: " + stopping.error };
		expect(attention(fenced)).toBe(manual);
		expect(eligibility(fenced).retry).toBe(false);
		expect(describe(fenced, false).reason).toBe(fenced.error);
	}
	const failed: Summary = { ...active, phase: "stopping", error: "Manual intervention required: shutdown operation failed after three attempts. timeout" };
	const status = queueState({ ...view, queue: { ...view.queue, running: false }, items: [failed] });
	expect(status.alerts).toEqual([failed]);
	expect(status.label).toBe("Restart blocked");
	expect(eligibility(failed).retry).toBe(true);
});

it("explains a serial wait in a mixed lane even with a free slot", () => {
	const parallel = { ...active, id: "parallel", parallelisable: true };
	const group = queueState({ ...view, items: [active, parallel, row], lanes: [{ ...lane, maxConcurrency: 3 }] }).lanes[0];
	expect(describe(row, true, group).reason).toBe("Waiting for serial work");
	expect(describe({ ...row, parallelisable: true }, true, group).reason).toBe("Awaiting host admission");
});

it("keeps shutdown unconfirmed when truncated history has no visible follow-up owner", async () => {
	const { reply, snapshot } = fixture();
	snapshot.queue.running = false;
	snapshot.hasMore = true;
	snapshot.items = [{ ...followup, canCancelFollowup: false }];
	await reply();
	expect(screen.getByText("Stop unconfirmed")).toBeVisible();
	expect(screen.getByText(/can’t confirm whether unlisted follow-up teams stopped/i)).toBeVisible();
	header("More");
	expect(button("Start queue")).toBeEnabled();
	fireEvent.click(button("Close More"));
	more("Start queue");
	expect(screen.getByRole("dialog")).toHaveTextContent(/unlisted follow-up teams may be affected/i);
});

it.each(["Stop queue", "Retry queue"])("warns and invalidates %s when the host snapshot becomes complete", async action => {
	const { reply, snapshot, writes } = fixture();
	snapshot.hasMore = true;
	if (action === "Retry queue") snapshot.queue.error = "Admission paused";
	await reply();
	if (action === "Retry queue") fireEvent.click(button(action));
	else more(action);
	const dialog = screen.getByRole("dialog");
	expect(dialog).toHaveTextContent(/unlisted follow-up teams may be affected/i);
	snapshot.hasMore = false;
	fireEvent.click(within(dialog).getByRole("button", { name: action }));
	await reply();
	expect(writes).toEqual([]);
});

it("requires a new confirmation if the latest snapshot is truncated", async () => {
	const { reply, snapshot, writes } = fixture();
	snapshot.queue.running = false;
	await reply();
	more("Start queue");
	snapshot.hasMore = true;
	fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Start queue" }));
	await reply();
	expect(writes).toEqual([]);
});

it("checks the whole position again when the scheduler admits the neighbour during a move", async () => {
	const { snapshot, reply, calls } = fixture();
	const item = { ...row, prompt: "Go north" };
	const neighbour = { ...row, id: "second", title: "Second", position: 3 };
	snapshot.items.push(neighbour);
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Move down");
	expect(screen.getByRole("dialog")).toHaveTextContent(/may start immediately/);
	fireEvent.click(button("Move item"));
	await reply({ item });
	snapshot.items[1] = { ...neighbour, state: "in_progress", revision: 5 };
	await reply();
	expect(calls).not.toContain("moveWorkQueueItem");
	expect(screen.getAllByText(/order changed/).length).toBeGreaterThan(0);
});

it("disables item writes offline and refuses deletion when the host admitted it first", async () => {
	const { reply, calls, client } = fixture();
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: { ...row, prompt: "Go north" } });
	act(() => client.loseContinuity());
	header("More");
	for (const action of ["Return to draft", "Move to lane or position", "Delete work item"]) expect(button(action)).toBeDisabled();
	act(() => client.reconciled(client.continuity));
	expect(button("Delete work item")).toBeDisabled();
	await reply(undefined, 200, "getProjectWorkQueue");
	await reply({ item: { ...row, prompt: "Go north" } }, 200, "getWorkQueueItem");
	fireEvent.click(button("Delete work item"));
	expect(screen.getByRole("dialog")).toHaveTextContent(row.title!);
	fireEvent.click(button("Delete item"));
	await reply({ item: { ...row, revision: 5, state: "in_progress", phase: "starting" } });
	expect(calls).not.toContain("deleteWorkQueueItem");
	expect(screen.getAllByText(/admitted or changed/).length).toBeGreaterThan(0);
});

it.each(["queue", "item"])("reconciles a lost cancellation receipt with the %s response first", async first => {
	const { snapshot, reply, calls } = fixture();
	const running = { ...active, prompt: "Go north" };
	snapshot.items = [running];
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: running });
	more("Cancel work");
	const dialog = within(screen.getByRole("dialog"));
	expect(dialog.getByText(/task agents and reviewers/)).toBeVisible();
	const confirm = dialog.getByRole("button", { name: "Cancel work" });
	fireEvent.click(confirm);
	fireEvent.click(confirm);
	await reply({ item: running });
	await reply();
	await reply({}, 504);
	const stopping = { ...running, cancelRequested: true, phase: "stopping" as const, revision: 5 };
	snapshot.items = [stopping];
	const list = () => reply(snapshot, 200, "getProjectWorkQueue");
	const detail = () => reply({ item: stopping }, 200, "getWorkQueueItem");
	if (first === "queue") {
		await list();
		header("More");
		expect(button("Cancel work")).toBeDisabled();
		fireEvent.click(button("Close More"));
		await detail();
	} else {
		await detail();
		await list();
	}
	expect(screen.getByText(/Stopping the team/)).toBeVisible();
	header("More");
	expect(screen.queryByRole("button", { name: "Cancel work" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Delete work item" })).toBeNull();
	expect(calls.filter(op => op === "cancelWorkQueueItem")).toHaveLength(1);
});

it("reads inert Markdown and exposes the exact source, including whitespace and unsupported content", async () => {
	const { reply, calls } = fixture();
	const prompt = [
		"## Plan", "", "One  **crossing**\nsecond line", "", "- first", "- second", "",
		"~~~sh", "  echo '<b>test</b>'", "~~~", "",
		"| Route | Status |", "| --- | --- |", "| North | Open |", "",
		"<img src=x onerror=alert(1)>", "", "![remote](https://invalid.test/a.png)",
		"https://invalid.test/auto <https://invalid.test/auto> [unsafe](javascript:alert(1))",
		"[Map](https://invalid.test/explicit)  ", "",
	].join("\n");
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: { ...row, prompt } });
	const article = screen.getByRole("article");
	expect(article.querySelector("strong")?.textContent).toBe("crossing");
	expect(article.querySelector("pre code")?.textContent).toBe("  echo '<b>test</b>'");
	expect(article.querySelectorAll("li")).toHaveLength(2);
	expect(article.querySelector("td")).toHaveTextContent("North");
	expect(article.querySelector("a, img, script, b")).toBeNull();
	expect(within(article).getAllByRole("button")).toHaveLength(1);
	const count = calls.length;
	fireEvent.click(button("Map"));
	expect(screen.getByLabelText(/Address · select/)).toHaveValue("https://invalid.test/explicit");
	fireEvent.click(button("Close Link destination"));
	more("View source");
	expect(screen.getByRole("dialog").querySelector(".literal")?.textContent).toBe(prompt);
	expect(calls).toHaveLength(count);
});

it("keeps oversized text intact and distinguishes duplicate titles on both surfaces", async () => {
	const { snapshot, reply } = fixture();
	snapshot.items.push({ ...row, id: "second" });
	await reply();
	expect(button(/Collect samples.*second/)).toBeVisible();
	fireEvent.click(button(/Collect samples.*first/));
	const prompt = "**start**" + "x".repeat(102400) + "\nend";
	await reply({ item: { ...row, prompt } });
	const pane = within(screen.getByRole("region", { name: "Work item" }));
	expect(pane.getByRole("article").textContent).toBe(prompt);
	expect(pane.getByText(/Serial · first/)).toBeVisible();
});

it("declines a delete without a request and rechecks a newly linked dependent before any write", async () => {
	const { reply, calls } = fixture();
	const item = { ...row, prompt: "Keep this" };
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	const count = calls.length;
	more("Delete work item");
	expect(screen.getByRole("dialog")).toHaveTextContent(/Collect samples · Revision 4.*cannot be undone/);
	fireEvent.click(button("Cancel"));
	expect(calls).toHaveLength(count);
	more("Delete work item");
	fireEvent.click(button("Delete item"));
	await reply({ item: { ...item, dependents: [{ ...row, id: "two" }] } });
	expect(calls).not.toContain("deleteWorkQueueItem");
	expect(within(screen.getByRole("region", { name: "Work item" })).getByText(/Remove the links in Dependent work/)).toBeVisible();
});

it.each([{ createdAt: "replacement" }, { error: "Different failure" }, { dependencies: [active] }])(
	"refuses a same-revision retry after a change to the reviewed operation %j", async patch => {
		const { reply, calls } = fixture();
		const failed = { ...row, prompt: "Check crossing", error: "Launch failed" };
		await reply();
		fireEvent.click(button(/Collect samples/));
		await reply({ item: failed });
		more("Retry");
		fireEvent.click(button("Retry"));
		await reply({ item: { ...failed, ...patch } });
		expect(calls).not.toContain("retryWorkQueueItem");
		expect(within(screen.getByRole("region", { name: "Work item" })).getByText(/item changed. Review the latest revision/)).toBeVisible();
	});

it.each([404, 409, 504, 200])("never treats a failed or malformed delete response (%i) as success", async status => {
	const { reply, calls } = fixture();
	const item = { ...row, prompt: "Keep this" };
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Delete work item");
	fireEvent.click(button("Delete item"));
	await reply({ item });
	await reply();
	await reply(status === 200 ? { ok: "true" } : { code: "WORK_ITEM_NOT_FOUND" }, status, "deleteWorkQueueItem");
	expect(screen.queryByText("Work item deleted")).toBeNull();
	expect(screen.getByRole("region", { name: "Work item" })).toBeVisible();
	expect(calls.filter(op => op === "deleteWorkQueueItem")).toHaveLength(1);
});

it.each([{ revision: 5 }, { createdAt: "tomorrow" }])("keeps the detail when a list refresh supersedes a pending delete %j", async patch => {
	const { reply, snapshot, calls } = fixture();
	const item = { ...row, prompt: "Keep this" };
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Delete work item");
	fireEvent.click(button("Delete item"));
	await reply({ item });
	await reply();
	pull("item");
	snapshot.items = [{ ...row, ...patch }];
	await reply(snapshot, 200, "getProjectWorkQueue");
	await reply({ ok: true }, 200, "deleteWorkQueueItem");
	expect(screen.queryByText("Work item deleted")).toBeNull();
	expect(screen.getByRole("region", { name: "Work item" })).toBeVisible();
	expect(calls.filter(op => op === "deleteWorkQueueItem")).toHaveLength(1);
});

it("never substitutes a replacement for the selected row", async () => {
	const { reply } = fixture();
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item: { ...row, createdAt: "tomorrow", prompt: "Replacement content" } });
	expect(screen.getByText(/host replaced this item/)).toBeVisible();
	expect(screen.queryByText("Replacement content")).toBeNull();
	header("More");
	expect(screen.queryByRole("button", { name: "Edit work item" })).toBeNull();
});

it("does not guess a final neighbour in a partial lane or move past a replaced target", async () => {
	const { reply, snapshot, calls } = fixture();
	const item = { ...row, prompt: "Collect" };
	const next = { ...row, id: "second", position: 3, title: "Second" };
	snapshot.items.push(next);
	snapshot.hasMore = true;
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	header("More");
	expect(button("Move down")).toBeDisabled();
	expect(button("Move down")).toHaveAccessibleDescription(/Position unavailable/);
	fireEvent.click(button("Move to lane or position"));
	fireEvent.change(screen.getByLabelText("Place before"), { target: { value: "second" } });
	fireEvent.click(button("Move item"));
	await reply({ item });
	snapshot.items[1].createdAt = "tomorrow";
	await reply();
	expect(calls).not.toContain("moveWorkQueueItem");
	expect(within(screen.getByRole("region", { name: "Work item" })).getByText(/order changed/)).toBeVisible();
});

it("rechecks follow-up ownership and leaves completed history intact", async () => {
	const { snapshot, reply, calls } = fixture();
	snapshot.items = [{ ...followup }];
	await reply();
	choose("History");
	fireEvent.click(button(/Released brief/));
	const item = { ...followup, prompt: "Recorded outcome" };
	await reply({ item });
	header("More");
	expect(screen.queryByRole("button", { name: "Delete work item" })).toBeNull();
	fireEvent.click(button("Cancel follow-up"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/successful outcome stays recorded/);
	fireEvent.click(button("Cancel follow-up"));
	await reply({ item });
	snapshot.items[0].canCancelFollowup = false;
	await reply();
	expect(calls).not.toContain("cancelWorkQueueItem");
	expect(screen.getByText("Recorded outcome")).toBeVisible();
});

it("rejects sparse expansion before lexing and counts padded cells and rows alongside inline tokens", () => {
	const table = (rows: number) => ["|cell".repeat(100) + "|", "|---".repeat(100) + "|", ...Array(rows).fill("|x|")].join("\n");
	const lex = vi.spyOn(marked, "lexer");
	try {
		const { container, rerender } = render(<Markdown text={table(1000)} open={vi.fn()} explicitLinks />);
		expect(lex).not.toHaveBeenCalled();
		expect(container.querySelector(".literal")?.textContent).toBe(table(1000));
		// The cell estimate fits. Rows, header cells and text together exceed the budget.
		rerender(<Markdown text={table(117)} open={vi.fn()} explicitLinks />);
		expect(lex).toHaveBeenCalledOnce();
		expect(container.querySelector(".literal")?.textContent).toBe(table(117));
		rerender(<Markdown text={table(1)} open={vi.fn()} explicitLinks />);
		expect(container.querySelectorAll("td")).toHaveLength(100);
	} finally {
		lex.mockRestore();
	}
});

it("keeps Review and an open More action through separate queue and item reads", async () => {
	const { snapshot, client, reply, calls } = fixture();
	const item = { ...row, draft: true, prompt: "Go north" };
	snapshot.items = [item];
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	header("More");
	const review = button("Review");
	const move = button("Move to lane or position");
	move.focus();
	vi.useFakeTimers();
	try {
		act(() => client.invalidate({ projectId: "lab", type: "queue", sessionId: "", seq: "1" }));
		for (const ms of [1, 499, 100]) {
			await act(async () => vi.advanceTimersByTime(ms));
			expect(review).toBeEnabled();
			expect(move).toBeEnabled();
			expect(move).toHaveFocus();
		}
		expect(calls.slice(-2).sort()).toEqual(["getProjectWorkQueue", "getWorkQueueItem"]);
		await reply(snapshot, 200, "getProjectWorkQueue");
		expect(button("Move to lane or position")).toBe(move);
		expect(move).toBeEnabled();
		fireEvent.click(move);
		await reply({ item }, 200, "getWorkQueueItem");
		expect(button("Move item")).toBeEnabled();
		expect(calls).not.toContain("moveWorkQueueItem");
	} finally { vi.useRealTimers(); }
});

it("rechecks a lane reordering during a move and never writes to the old position", async () => {
	const { snapshot, client, reply, calls } = fixture();
	const item = { ...row, prompt: "Go north" };
	snapshot.items.push({ ...row, id: "two", title: "Second", position: 3 });
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Move down");
	fireEvent.click(button("Move item"));
	await reply({ item });
	act(() => client.invalidate({ projectId: "lab", type: "queue", sessionId: "", seq: "1" }));
	await reply();
	expect(calls.at(-1)).toBe("getWorkQueueItem");
	await reply({ item });
	snapshot.items[1].position = 1;
	await reply();
	expect(calls).not.toContain("moveWorkQueueItem");
	expect(screen.getAllByText(/order changed/).length).toBeGreaterThan(0);
});

it("keeps lane input during a refresh and rejects a changed run state before resuming", async () => {
	const { snapshot, reply, writes } = fixture();
	snapshot.lanes[0].paused = true;
	await reply();
	pull("queue");
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	const resume = button("Resume lane");
	expect(resume).toBeEnabled();
	fireEvent.click(resume);
	snapshot.queue.running = false;
	await reply();
	expect(writes).toEqual([]);
	expect(screen.getAllByText(/Check the lane before saving/).length).toBeGreaterThan(0);
});

it.each(["other project", "item changed", "gap"])("checks queued deletion at the last bridge slot (%s)", async scenario => {
	const { snapshot, client, reply, calls } = fixture();
	if (calls.includes("getInbox")) await reply({ entries: [], hasMore: false }, 200, "getInbox");
	const item = { ...row, prompt: "Keep my notes", dependencies: [{ ...active, title: "Prerequisite" }] };
	snapshot.items = [item];
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Delete work item");
	fireEvent.click(button("Delete item"));
	await reply({ item });
	const occupied = Promise.allSettled(Array.from({ length: 4 }, () => client.read("listProjects", {})));
	await reply(snapshot, 200, "getProjectWorkQueue");
	expect(calls.filter(op => op === "listProjects")).toHaveLength(4);
	expect(calls).not.toContain("deleteWorkQueueItem");
	expect(button(/Prerequisite.*lead/)).toBeEnabled();
	act(() => {
		if (scenario === "gap") client.loseContinuity();
		else client.invalidate({ projectId: scenario === "other project" ? "elsewhere" : "lab", type: "queue", sessionId: "", seq: "2" });
	});
	await reply({}, 200, "listProjects");
	if (scenario === "item changed") {
		expect(calls.at(-1)).toBe("getWorkQueueItem");
		await reply({ item: { ...item, revision: 5, prompt: "Host edit" } });
	}
	expect(calls.filter(op => op === "deleteWorkQueueItem")).toHaveLength(scenario === "other project" ? 1 : 0);
	await act(async () => { client.close(); await occupied; });
});

const interrupted = ["Improve the inspector panel", "Clearer task inspector"].map((title, index): Summary & { title: string } => ({
	...active, title, id: "closed-" + index, leadSessionId: "code-" + (167 - index),
	createdAt: "2026-01-01T00:00:00Z", state: "completed", phase: "completed", outcome: "cancelled",
	cancelRequested: true, error: "Manual intervention required: task request interrupted.",
}));

it("retains the two cancelled interruptions in History and counts the live dependent and failed stops once", () => {
	const dependent = { ...row, dependencies: interrupted };
	const stopping: Summary = { ...active, cancelRequested: true, phase: "stopping" };
	const failed = { ...stopping, id: "failed", error: "Manual intervention required: shutdown operation failed after three attempts." };
	const follow = { ...followup, id: "follow", cancelRequested: true, error: "Manual intervention required: Follow-up stop failed: timeout" };
	const settled = { ...follow, id: "settled", canCancelFollowup: false };
	const state = queueState({ ...view, items: [...interrupted, dependent, stopping, failed, follow, settled] });
	expect(state.history).toEqual([...interrupted, follow, settled]);
	expect(state.alerts).toEqual([dependent, failed, follow]);
	expect(describe(dependent, true)).toMatchObject({ phase: "Blocked", issue: expect.stringMatching(/Prerequisite cancelled/) });
	expect(describe(interrupted[0], false)).toMatchObject({ phase: "Cancelled", reason: interrupted[0].error, issue: undefined });
	expect(describe(stopping, false).phase).toBe("Cancelling");
});

it("counts the locally prepended blocker, rejects late requests for its cancelled prerequisites and requires complete data", async () => {
	const { snapshot, reply, client } = fixture();
	const queued = { ...row, createdAt: "2026-01-02T00:00:00Z", dependencies: interrupted };
	snapshot.items = [...interrupted, queued];
	await reply();
	menu("Tasks");
	await reply({ sessions: [] }, 200, "listSessions");
	choose("Needs you");
	await reply(snapshot, 200, "getProjectWorkQueue");
	const entries = interrupted.map(i => ({ kind: "item", title: i.title, item: i.id, project: i.projectId,
		created: i.createdAt, ref: i.id, revision: i.revision - 1 }));
	const live = { kind: "item", title: queued.title, project: queued.projectId, ref: queued.id,
		item: queued.id, created: queued.createdAt, revision: queued.revision };
	await reply({ entries: [...entries, live, live], hasMore: false }, 200, "getInbox");
	expect(button(/Collect samples/)).toHaveTextContent("Blocked");
	expect(button("Menu")).toHaveAttribute("aria-description", expect.stringContaining("1 open"));
	header(/^Choose view/);
	expect(screen.getByText("1 matching tasks · Needs you")).toBeVisible();
	fireEvent.click(button("Close Views"));
	snapshot.items = interrupted;
	snapshot.hasMore = true;
	menu("Queue");
	pull("queue");
	await reply(snapshot, 200, "getProjectWorkQueue");
	menu("Tasks");
	await reply(snapshot, 200, "getProjectWorkQueue");
	expect(screen.getByText(/Partial queue/)).toBeVisible();
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	client.close();
});

it("offers All tasks only after the cancelled items, task list and Inbox have all been verified", async () => {
	const { reply, snapshot, client } = fixture();
	snapshot.items = interrupted;
	await reply();
	menu("Tasks");
	choose("Needs you");
	await reply(snapshot, 200, "getProjectWorkQueue");
	await reply({ sessions: [] }, 200, "listSessions");
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	await reply({ entries: [], hasMore: false }, 200, "getInbox");
	expect(screen.getByText("You’re all caught up")).toBeVisible();
	expect(screen.queryByText(/Manual intervention required/)).toBeNull();
	fireEvent.click(button("All tasks"));
	expect(button(/^Choose view · Tasks/)).toBeVisible();
	menu("Queue");
	choose("History");
	for (const item of interrupted) expect(button(new RegExp(item.title))).toHaveTextContent("Cancelled");
	client.close();
});

it("requires a fresh queue confirmation after leaving Needs you with no other readers", async () => {
	const { reply, snapshot, calls, client } = fixture();
	snapshot.items = [];
	await reply();
	menu("Tasks");
	choose("Needs you");
	await reply(snapshot, 200, "getProjectWorkQueue");
	await reply({ groups: [] }, 200, "listTaskGroups");
	await reply({ sessions: [] }, 200, "listSessions");
	await reply({ entries: [], hasMore: false }, 200, "getInbox");
	fireEvent.click(button("All tasks"));
	const before = calls.length;
	snapshot.items = [{ ...active, phase: "stopping", cancelRequested: true }];
	choose("Needs you");
	expect(calls.slice(before)).toEqual(["getProjectWorkQueue"]);
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	expect(screen.queryByRole("button", { name: "All tasks" })).toBeNull();
	await reply();
	expect(screen.getByText(/Stop unconfirmed/)).toBeVisible();
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	client.close();
});

it.each([true, false])("joins a blocked lead only to its actual assignment (same instance %s)", async same => {
	const { reply, snapshot, client } = fixture();
	const item: Summary = { ...active, createdAt: "2026-01-01T00:00:00Z", phase: "blocked", error: "Check queue" };
	snapshot.items = [item];
	await reply();
	menu("Tasks");
	choose("Needs you");
	await reply(snapshot, 200, "getProjectWorkQueue");
	const lead = { id: item.leadSessionId, projectId: item.projectId, kind: "worker", displayName: "Check map",
		statusReadiness: "ready", status: "needs_input", prs: [], updatedAt: "2026-01-04T00:00:00Z",
		createdAt: "2026-01-02T00:00:00Z", queueBlockerId: same ? item.id : undefined };
	await reply({ sessions: [lead] }, 200, "listSessions");
	await reply({ entries: [{ kind: "item", title: item.title, project: item.projectId, ref: item.id,
		item: item.id, created: item.createdAt, revision: item.revision }], hasMore: false }, 200, "getInbox");
	expect(!!screen.queryByText("Check map")).toBe(!same);
	expect(button(/Collect samples/)).toBeVisible();
	header(/^Choose view/);
	expect(screen.getByText((same ? 1 : 2) + " matching tasks · Needs you")).toBeVisible();
	client.close();
});

it("shows failed follow-up cleanup in the open item until the host confirms it", async () => {
	const { snapshot, reply } = fixture();
	const error = "Manual intervention required: Follow-up stop failed: timeout";
	const failed = { ...followup, cancelRequested: true, error, followupFailed: true };
	snapshot.items = [failed];
	await reply();
	choose("History");
	fireEvent.click(button(/Released brief/));
	const item = { ...failed, canCancelFollowup: undefined, followupFailed: undefined, prompt: "Recorded outcome" };
	await reply({ item }, 200, "getWorkQueueItem");
	const detail = within(screen.getByRole("region", { name: "Work item" }));
	expect(detail.getByText(error)).toBeVisible();
	const settled = { ...item, revision: item.revision + 1 };
	pull("item");
	// The older summary cannot reattach its failure to the new detail revision.
	await reply({ item: settled }, 200, "getWorkQueueItem");
	expect(detail.getByText(error)).not.toBeVisible();
	snapshot.items = [settled];
	await reply(snapshot, 200, "getProjectWorkQueue");
	expect(detail.getByText(error)).not.toBeVisible();
	fireEvent.click(detail.getByText("Execution details"));
	expect(detail.getByText(error)).toBeVisible();
});

it.each(["empty", "blocker"])("retains the verified %s through passive and pulled reads in opposite orders", async scenario => {
	vi.useFakeTimers();
	try {
		const { client, snapshot, calls, reply, writes } = fixture();
		const blocked = scenario === "blocker";
		const item: Summary = { ...active, createdAt: "2026-01-01T00:00:00Z", phase: "blocked", error: "Check queue" };
		const lead = { id: item.leadSessionId, projectId: item.projectId, kind: "worker", displayName: "Check map",
			statusReadiness: "ready", status: blocked ? "needs_input" : "idle", prs: [], updatedAt: "2026-01-04T00:00:00Z",
			createdAt: "2026-01-02T00:00:00Z", queueBlockerId: blocked ? item.id : undefined };
		const alert = { kind: "item", title: item.title, project: item.projectId, ref: item.id,
			item: item.id, created: item.createdAt, revision: item.revision };
		const entries = blocked ? [alert] : [];
		snapshot.items = blocked ? [...interrupted, item] : interrupted;
		await reply();
		menu("Tasks");
		choose("Needs you");
		const results = {
			listTaskGroups: { groups: [] }, listSessions: { sessions: [lead] },
			getProjectWorkQueue: snapshot, getInbox: { entries, hasMore: false },
		};
		const order = Object.keys(results) as (keyof typeof results)[];
		for (const op of order) await reply(results[op], 200, op);
		const opener = button(blocked ? /Collect samples/ : "All tasks");
		opener.focus();
		const check = () => {
			expect(opener).toHaveFocus();
			expect(opener).toBeEnabled();
			expect(document.querySelectorAll(".task-row")).toHaveLength(blocked ? 1 : 0);
			expect(screen.queryByText("Check map")).toBeNull();
			expect(!!screen.queryByText("No tasks need your attention.")).toBe(!blocked);
		};
		for (const passive of [true, false]) {
			const start = calls.length;
			if (passive) {
				client.invalidate();
				client.invalidate();
				await act(() => vi.advanceTimersByTimeAsync(600));
			} else pull("tasks");
			check();
			for (const op of passive ? order : order.toReversed()) {
				await reply(results[op], 200, op);
				check();
			}
			expect(calls.slice(start).sort()).toEqual([...order].sort());
		}
		if (blocked) {
			const request = { task: lead.id, created: lead.createdAt, agent: "child", agentCreated: lead.createdAt,
				kind: "user_input", title: lead.displayName, project: lead.projectId, chat: true, ref: "question" };
			pull("tasks");
			await reply({ entries: [...entries, request], hasMore: false }, 200, "getInbox");
			expect(button(/Answer question/)).toBeVisible();
			expect(document.querySelectorAll(".task-row")).toHaveLength(2);
			for (const op of order.slice(0, 3)) await reply(results[op], 200, op);
			pull("tasks");
			await reply(results.getInbox, 200, "getInbox");
			check();
			await reply({ sessions: [{ ...lead, taskCostLimitReached: true }] }, 200, "listSessions");
			expect(button(/Cost limit reached/)).toBeVisible();
		} else {
			pull("tasks");
			await reply({ sessions: [{ ...lead, statusReadiness: "checking" }] }, 200, "listSessions");
			expect(opener).not.toBeInTheDocument();
			expect(screen.getByText(/statuses are unconfirmed/)).toBeVisible();
		}
		expect(writes).toEqual([]);
		client.close();
	} finally { vi.useRealTimers(); }
});

it.each(["stop", "task", "signal", "partial", "failure"])("withholds All tasks until the host confirms the %s state", async reason => {
	const { client, snapshot, reply } = fixture();
	snapshot.items = reason === "stop" ? [{ ...active, phase: "stopping", cancelRequested: true }] : interrupted;
	await reply();
	menu("Tasks");
	choose("Needs you");
	await reply({ groups: [] }, 200, "listTaskGroups");
	await reply(snapshot, 200, "getProjectWorkQueue");
	const lead = { id: "lab-1", projectId: "lab", kind: "worker", displayName: "Collect samples", statusReadiness: "ready",
		updatedAt: "2026-01-04T00:00:00Z", createdAt: "2026-01-02T00:00:00Z", prs: [], status: "idle" };
	await reply({ sessions: [{ ...lead, taskOperationId: reason === "task" ? "hold" : undefined,
		status: reason === "signal" ? "no_signal" : "idle" }] }, 200, "listSessions");
	await reply({ entries: [], hasMore: reason === "partial" }, reason === "failure" ? 503 : 200, "getInbox");
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	snapshot.items = interrupted;
	pull("tasks");
	await reply(snapshot, 200, "getProjectWorkQueue");
	await reply({ sessions: [lead] }, 200, "listSessions");
	if (reason === "failure" || reason === "partial") expect(screen.queryByText("You’re all caught up")).toBeNull();
	await reply({ entries: [], hasMore: false }, 200, "getInbox");
	expect(button("All tasks")).toBeEnabled();
	act(() => client.loseContinuity());
	expect(screen.queryByText("You’re all caught up")).toBeNull();
	client.close();
});

const receipt = () => document.querySelector(".queue-notice");
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

async function changeAdmission({ reply, snapshot }: ReturnType<typeof fixture>) {
	const current = snapshot.lanes[0];
	fireEvent.click(button("Field lane options"));
	fireEvent.click(button("Edit lane"));
	const submit = button(current.paused ? "Resume lane" : "Pause lane");
	act(() => { fireEvent.click(submit); fireEvent.click(submit); });
	await reply();
	expect(receipt()).toBeNull();
	current.paused = !current.paused;
	await reply({ ok: true });
	await reply();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(receipt()).toHaveTextContent(current.paused ? /^Lane paused$/ : /^Lane resumed$/);
}

it("expires only the latest acknowledgement across refresh, resize and a second write", async () => {
	vi.useFakeTimers();
	try {
		const queue = fixture();
		queue.snapshot.items = [];
		await queue.reply();
		await changeAdmission(queue);
		await advance(1800);
		await changeAdmission(queue);
		const notice = receipt();
		expect(notice).toHaveAttribute("role", "status");
		const focus = button("Field lane options");
		focus.focus();
		act(() => queue.client.invalidate());
		await advance(600);
		await queue.reply(queue.snapshot, 200, "getProjectWorkQueue");
		fireEvent(window, new Event("resize"));
		fireEvent(document, new Event("visibilitychange"));
		await advance(2799);
		expect(receipt()).toBe(notice);
		await advance(1);
		expect(receipt()).toBeNull();
		expect(focus).toHaveFocus();
		expect(queue.writes).toHaveLength(2);
	} finally { vi.useRealTimers(); }
});

it.each(["resume", "replacement", "disconnect", "project chooser", "detail"])(
	"retires the local pause on %s without reviving it on return", async reason => {
		const queue = fixture();
		const { snapshot, reply, client } = queue;
		snapshot.lanes[0].maxConcurrency = 2;
		snapshot.items.push({ ...active, title: "Survey", parallelisable: true });
		await reply();
		await changeAdmission(queue);
		expect(button(/Collect samples/)).toHaveTextContent("Lane paused");
		if (reason === "disconnect") {
			act(() => client.loseContinuity());
			expect(receipt()).toBeNull();
			act(() => { client.reconciled(client.continuity); });
		} else if (reason === "project chooser" || reason === "detail") {
			if (reason === "detail") fireEvent.click(button(/Collect samples/));
			else menu("Projects & hosts");
			expect(receipt()).toBeNull();
			header(reason === "detail" ? "Back to lanes" : "Back");
		} else {
			if (reason === "replacement") snapshot.lanes[0].createdAt = "tomorrow";
			else snapshot.lanes[0].paused = false;
			pull("queue");
			await reply();
			if (reason === "resume") {
				expect(button("Focus Field")).toHaveTextContent("1/2 active");
				expect(button(/Collect samples/)).toHaveTextContent("Awaiting host admission");
			}
		}
		expect(receipt()).toBeNull();
		snapshot.lanes[0] = { ...lane, paused: true };
		pull("queue");
		await reply(snapshot, 200, "getProjectWorkQueue");
		expect(receipt()).toBeNull();
		expect(queue.writes).toHaveLength(1);
	});

it.each(["detail", "list", "late", "malformed", "lost"])(
	"accepts only the reviewed draft receipt on the initiating visit (%s)", async scenario => {
		vi.useFakeTimers();
		try {
			const { calls, snapshot, reply } = fixture();
			const item = { ...row, prompt: "Check the track" };
			const draft = { ...item, draft: true, revision: 5 };
			await reply();
			fireEvent.click(button(/Collect samples/));
			await reply({ item });
			more("Return to draft");
			fireEvent.click(button("Return to draft"));
			await reply({ item });
			await reply();
			expect(calls.at(-1)).toBe("returnWorkQueueDraft");
			if (scenario === "late") {
				header("Back to lanes");
				fireEvent.click(button(/Collect samples/));
			}
			const failed = scenario === "malformed" || scenario === "lost";
			await reply({ item: scenario === "malformed" ? { ...draft, createdAt: "tomorrow" } : draft },
				scenario === "lost" ? 504 : 200, "returnWorkQueueDraft");
			snapshot.items = [draft];
			await reply(snapshot, 200, "getProjectWorkQueue");
			await reply({ item: draft }, 200, "getWorkQueueItem");
			const detail = within(screen.getByRole("region", { name: "Work item" }));
			expect(detail.getByText("Draft")).toBeVisible();
			if (failed) {
				expect(receipt()).toBeNull();
				await advance(4000);
				expect(detail.getByRole("alert")).toHaveTextContent("could not be confirmed");
				expect(button("Dismiss result")).toBeEnabled();
			} else if (scenario !== "late") {
				expect(screen.getByText("Returned to draft")).toBe(receipt());
				expect(document.querySelector(".item-feedback")).toBeNull();
				pull("item");
				if (scenario === "detail") await reply({ item: { ...item, revision: 6 } }, 200, "getWorkQueueItem");
				else await reply({ ...snapshot, items: [{ ...draft, createdAt: "tomorrow" }] }, 200, "getProjectWorkQueue");
			}
			expect(receipt()).toBeNull();
			expect(calls.filter(c => c === "returnWorkQueueDraft")).toHaveLength(1);
		} finally { vi.useRealTimers(); }
	});

it("expires a confirmed pause without releasing the outstanding verification lock", async () => {
	vi.useFakeTimers();
	try {
		const { writes, reply, snapshot } = fixture();
		await reply();
		fireEvent.click(button("Field lane options"));
		fireEvent.click(button("Edit lane"));
		fireEvent.click(button("Pause lane"));
		await reply();
		await reply({ ok: true });
		expect(receipt()).toHaveTextContent("Lane paused");
		await advance(3500);
		expect(receipt()).toBeNull();
		header("More");
		expect(button("Stop queue")).toBeDisabled();
		snapshot.lanes[0].paused = true;
		await reply(snapshot, 200, "getProjectWorkQueue");
		expect(button("Stop queue")).toBeEnabled();
		expect(receipt()).toBeNull();
		expect(writes).toHaveLength(1);
	} finally { vi.useRealTimers(); }
});

it("retires the pause notice when focusing another lane and returning before expiry", async () => {
	vi.useFakeTimers();
	try {
		const queue = fixture();
		queue.snapshot.lanes.push({ ...lane, id: "survey", name: "Survey" });
		queue.snapshot.items.push({ ...row, id: "other", laneId: "survey", title: "Survey bridges" });
		await queue.reply();
		await changeAdmission(queue);
		fireEvent.click(button("Focus Survey"));
		expect(button("Show all work")).toHaveTextContent("0/1 active");
		expect(receipt()).toBeNull();
		fireEvent.click(button("Show all work"));
		expect(button("Focus Field")).toHaveTextContent("Paused");
		expect(receipt()).toBeNull();
		fireEvent.click(button("Focus Field"));
		expect(receipt()).toBeNull();
		expect(queue.writes).toHaveLength(1);
	} finally { vi.useRealTimers(); }
});

it("returns to the adjacent row without announcing a delete acknowledged after a stream gap", async () => {
	const { snapshot, reply, calls, client } = fixture();
	const item = { ...row, prompt: "Check the track" };
	const next = { ...row, id: "next", position: 3, title: "Survey bridges" };
	snapshot.items.push(next);
	await reply();
	fireEvent.click(button(/Collect samples/));
	await reply({ item });
	more("Delete work item");
	fireEvent.click(button("Delete item"));
	await reply({ item });
	await reply();
	expect(calls.at(-1)).toBe("deleteWorkQueueItem");

	act(() => client.loseContinuity());
	snapshot.items = [next];
	await reply(snapshot, 200, "getProjectWorkQueue");
	await reply({ code: "WORK_ITEM_NOT_FOUND" }, 404, "getWorkQueueItem");
	act(() => { client.reconciled(client.continuity); });
	expect(client.writable).toBe(true);
	await reply({ ok: true }, 200, "deleteWorkQueueItem");
	expect(receipt()).toBeNull();
	await reply(snapshot, 200, "getProjectWorkQueue");
	expect(button(/^Choose view · Work queue/)).toBeVisible();
	expect(button(/Survey bridges/)).toHaveFocus();
	expect(receipt()).toBeNull();
	expect(calls.filter(c => c === "deleteWorkQueueItem")).toHaveLength(1);
});

it.each([true, false])("reads execution facts only from the saved item, including history (draft %s)", async draft => {
	const { snapshot, reply, writes } = fixture();
	const id = "work-" + "x".repeat(96);
	const saved = { ...row, draft, id, ...(!draft && { state: "completed" as const, phase: "completed" as const,
		laneId: "retired-lane", completedAt: "2026-08-02T04:00:00Z" }) };
	snapshot.items = [saved];
	Object.assign(snapshot, { defaults: { lead: { agent: "codex", agentConfig: { model: "unrelated" } } } });
	await reply();
	if (!draft) choose("History");
	fireEvent.click(button(/Collect samples/));
	const item = { ...saved, prompt: "Record measurements", category: "bug", taskGroupId: "field-group",
		raisedByAgent: { name: "lab-1", sessionId: draft ? "lab-1" : "lab-2" },
		settings: { mode: "chat", taskType: "implementation", workflowRef: "lab.field@2", workflowSnapshot: "pinned",
			workflowPublisher: { id: 42, login: "publisher" }, useMemories: true, autoReview: true, autoMerge: false,
			lead: { agent: "codex", agentConfig: { model: "survey", effort: "high", permissions: "auto" } },
			taskAgents: [{ name: "Mapper", harness: "codex", useMemories: true,
				agentConfig: { model: "map", effort: "low", permissions: "accept-edits" } }],
			reviewer: { harness: "codex", agentConfig: { model: "first-model", effort: "xhigh", permissions: "bypass-permissions" } },
			additionalReviewers: [{ harness: "claude-code", agentConfig: { model: "second-model", effort: "medium" } },
				{ harness: "codex", agentConfig: { model: "third-model", effort: "low" } }] } };
	await reply({ item }, 200, "getWorkQueueItem");
	const pane = screen.getByRole("region", { name: "Work item" });
	const detail = within(pane);
	const execution = detail.getByRole("button", { name: "Execution details" });
	expect(execution).toHaveAttribute("aria-expanded", "false");
	fireEvent.click(execution);
	expect(detail.getByText((draft ? "Field" : "History") + " · Revision 4")).toBeVisible();
	for (const text of ["Bug", "lab.field@2 · Pinned", "@publisher", "Codex · survey · High", "Unlimited · Whole task",
		"Agent · Mapper", "Codex · map · Low", "On demand · Accept edits · Memories requested",
		"Codex · first-model · Extra high", "Bypass permissions", "Claude Code · second-model · Medium",
		"Read-only · Fixed by Claude Code", "Codex · third-model · Low", "Read-only (default)"])
		expect(detail.getByText(text)).toBeVisible();
	expect(pane).not.toHaveTextContent("unrelated");
	expect(detail.getByText(id)).not.toBeVisible();
	fireEvent.click(button("Technical details"));
	expect(detail.getByText(id)).toBeVisible();
	expect(detail.getByText(saved.laneId)).toBeVisible();
	expect(detail.getByText(draft ? "lab-1" : "lab-1 · lab-2")).toBeVisible();
	expect(detail.getByText("field-group")).toBeVisible();
	if (!draft) {
		expect(detail.getByText("Finished")).toBeVisible();
		expect(detail.getByText("2026-08-02T04:00:00Z")).toBeVisible();
	}
	fireEvent.click(execution);
	expect(detail.getByText(id)).not.toBeVisible();
	fireEvent.click(execution);
	pull("item");
	await reply({ item }, 200, "getWorkQueueItem");
	await reply(snapshot, 200, "getProjectWorkQueue");
	expect(detail.getByText(id)).toBeVisible();
	expect(writes).toEqual([]);
});

it("identifies an old item without attributing current defaults or automation to it", async () => {
	const { reply } = fixture();
	await reply({ ...view, defaults: { autoReview: true, reviewer: { harness: "codex" } } });
	fireEvent.click(button(/Collect samples/));
	await reply({ item: { ...row, prompt: "Read the notes" } }, 200, "getWorkQueueItem");
	fireEvent.click(button("Execution details"));
	const pane = screen.getByRole("region", { name: "Work item" });
	expect(within(pane).getByText("Saved settings unavailable")).toBeVisible();
	expect(pane).toHaveTextContent("Field · Revision 4");
	expect(pane).toHaveTextContent(row.id);
	expect(pane).not.toHaveTextContent(/Codex|Auto Review|Unlimited/);
});

it.each(["implementation", "planning"])("describes saved %s reviewers with Auto Review off using only saved facts", async taskType => {
	const { calls, reply } = fixture();
	await reply({ ...view, defaults: { autoReview: true, reviewer: { harness: "claude-code" } } });
	fireEvent.click(button(/Collect samples/));
	await reply({ item: { ...row, prompt: "Read the notes", settings: { taskType, mode: "chat", autoReview: false,
		lead: { agent: "codex", agentConfig: { permissions: "auto" } }, taskAgents: [],
		reviewer: { harness: "codex", agentConfig: { model: "saved-model", effort: "high" } },
		additionalReviewers: [{ harness: "codex" }] } } }, 200, "getWorkQueueItem");
	fireEvent.click(button("Execution details"));
	const pane = screen.getByRole("region", { name: "Work item" });
	expect(pane).toHaveTextContent("Auto ReviewOff");
	expect(pane).toHaveTextContent("Codex · saved-model · High");
	expect(pane).toHaveTextContent("Codex · Model unavailable · Effort unavailable");
	expect(pane).not.toHaveTextContent(/Claude Code|Request PR reviews/);
	expect(within(pane).queryAllByText(/Inactive/)).toHaveLength(taskType === "planning" ? 2 : 0);
	expect(calls).not.toContain("getTaskLaunch");
});
