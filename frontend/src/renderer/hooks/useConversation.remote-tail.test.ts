import { QueryClient, type InfiniteData } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ConversationItem, ConversationSnapshot, ConversationTurn } from "../types/conversation";

const { getMock, baseUrlMock } = vi.hoisted(() => ({ getMock: vi.fn(), baseUrlMock: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ baseUrlForHost: baseUrlMock, clientForSessionHost: () => ({ GET: getMock }) }));

import { conversationQueryOptions, conversationQueryKey, mergeConversationPages, mergeRemoteConversationTail, refreshRemoteConversation, remoteConversationFloor } from "./useConversation";

const turn = (id: string, state: ConversationTurn["state"], extra: Partial<ConversationTurn> = {}): ConversationTurn =>
	({ id, state, requestedAt: `2026-11-03T00:00:0${id.slice(-1)}Z`, ...extra });
const message = (id: string, turnId: string, sequence: number, text = id): ConversationItem =>
	({ kind: "message", id, turnId, sequence, revision: 1, role: "user", origin: "human", text, content: [], createdAt: "" }) as unknown as ConversationItem;
const tool = (id: string, turnId: string, sequence: number, status = "completed"): ConversationItem =>
	({ kind: "activity", id, turnId, sequence, revision: 1, activityKind: "command", status, summary: id, createdAt: "" }) as unknown as ConversationItem;
const plan = (id: string, turnId: string, sequence: number, spansTurns = true): ConversationItem =>
	({ kind: "activity", id, turnId, sequence, revision: 1, activityKind: "plan", status: "completed", summary: id, createdAt: "", detail: { spansTurns } }) as ConversationItem;
const page = (turns: ConversationTurn[], items: ConversationItem[], extra: Partial<ConversationSnapshot> = {}): ConversationSnapshot =>
	({
		conversationId: "c1", sessionId: "s1", harness: "codex", mode: "chat", controller: { state: "busy" },
		turns, items, latestSequence: Math.max(0, ...items.map((item) => item.sequence)),
		oldestSequence: items[0]?.sequence ?? 1, hasMoreBefore: false, settings: {}, activeBranchId: "b1", nativeForkAvailableAfterSequence: 0, ...extra,
	}) as ConversationSnapshot;

// t1 settled at 1-3; t2 running at 4-6 with a running tool at 5.
const prior = page(
	[turn("t1", "completed"), turn("t2", "running")],
	[message("m1", "t1", 1), tool("a1", "t1", 2), message("r1", "t1", 3), message("m2", "t2", 4), tool("a2", "t2", 5, "running"), message("r2", "t2", 6, "partial")],
	{ hasMoreBefore: true, oldestSequence: 1 },
);

describe("remote conversation tail", () => {
	it("puts the floor under the newest turn, open turns and unsettled activities", () => {
		expect(remoteConversationFloor(prior)).toBe(3);
		const idle = page([turn("t1", "completed"), turn("t2", "completed")], [message("m1", "t1", 1), tool("x", "t1", 2, "running"), message("m2", "t2", 3)]);
		expect(remoteConversationFloor(idle)).toBe(1);
		expect(remoteConversationFloor(page([], []))).toBe(0);
	});

	it("protects the newest turn with rows when a later turn shows none", () => {
		// An undone or cancelled turn stays last in turns with its rows hidden.
		const undone = page(
			[turn("t1", "completed"), turn("t2", "completed"), turn("t3", "completed", { rolledBack: true })],
			[message("m1", "t1", 1), message("m2", "t2", 2), message("r2", "t2", 3)],
		);
		expect(remoteConversationFloor(undone)).toBe(1);
		// A second undo from another client allocates no sequence, so its tail is empty.
		const tail = page(undone.turns.slice(2), [], { latestSequence: 3, oldestSequence: 2 });
		expect(mergeRemoteConversationTail(undone, tail, 1)?.items.map((item) => item.id)).toEqual(["m1"]);
	});

	it("replaces the rows above the floor and keeps the rows below it", () => {
		const tail = page([turn("t2", "running")], [message("m2", "t2", 4), tool("a2", "t2", 5, "completed"), message("r2", "t2", 6, "partial and more"), tool("a3", "t2", 7)], { controller: { state: "busy" }, oldestSequence: 4 });
		const merged = mergeRemoteConversationTail(prior, tail, 3)!;
		expect(merged.items.map((item) => item.id)).toEqual(["m1", "a1", "r1", "m2", "a2", "r2", "a3"]);
		expect(merged.items.find((item) => item.id === "r2")).toMatchObject({ text: "partial and more" });
		expect(merged.turns.map((entry) => entry.id)).toEqual(["t1", "t2"]);
		// The cursor for older pages stays where the live page had it.
		expect(merged).toMatchObject({ oldestSequence: 1, hasMoreBefore: true, latestSequence: 7 });
	});

	it("refuses a tail when a turn changed, history was taken back, the branch moved or rows are missing", () => {
		const settled = page([turn("t2", "completed")], [message("m2", "t2", 4)]);
		expect(mergeRemoteConversationTail(prior, settled, 3)).toBeUndefined();
		const started = page([turn("t2", "running"), turn("t3", "queued")], [message("m2", "t2", 4)]);
		expect(mergeRemoteConversationTail(prior, started, 3)).toBeUndefined();
		const undone = page([turn("t2", "running", { rolledBack: true })], []);
		expect(mergeRemoteConversationTail(prior, undone, 3)).toBeUndefined();
		expect(mergeRemoteConversationTail(prior, page([turn("t2", "running")], [], { activeBranchId: "b2" }), 3)).toBeUndefined();
		expect(mergeRemoteConversationTail(prior, page([turn("t2", "running")], [], { hasMoreBefore: true }), 3)).toBeUndefined();
	});

	it("refuses a tail that brings a new copy of a list kept across turns", () => {
		// The daemon marks t1's copy superseded, and that row is below the floor.
		const listed = page([turn("t1", "completed"), turn("t2", "running")], [message("m1", "t1", 1), plan("p1", "t1", 2), message("m2", "t2", 3)]);
		const floor = remoteConversationFloor(listed);
		expect(floor).toBe(2);
		const newCopy = page([turn("t2", "running")], [message("m2", "t2", 3), plan("p2", "t2", 4)], { oldestSequence: 3 });
		expect(mergeRemoteConversationTail(listed, newCopy, floor)).toBeUndefined();

		// The whole page now holds that copy, and later revisions rewrite the same row.
		const reread = page(listed.turns, [...listed.items, plan("p2", "t2", 4)]);
		const revised = page([turn("t2", "running")], [message("m2", "t2", 3), plan("p2", "t2", 4), tool("a1", "t2", 5)], { oldestSequence: 3 });
		expect(mergeRemoteConversationTail(reread, revised, floor)?.items.map((item) => item.id)).toEqual(["m1", "p1", "m2", "p2", "a1"]);

		// A list that belongs to one turn supersedes nothing.
		const ownList = page([turn("t2", "running")], [message("m2", "t2", 3), plan("p3", "t2", 4, false)], { oldestSequence: 3 });
		expect(mergeRemoteConversationTail(listed, ownList, floor)?.items.map((item) => item.id)).toEqual(["m1", "p1", "m2", "p3"]);
	});
});

const wire = (snapshot: Partial<Record<string, unknown>>) => ({
	data: { conversationId: "c1", sessionId: "s1", mode: "chat", controller: "busy", latestSequence: 6, activeBranchId: "b1", turns: [], messages: [], activities: [], ...snapshot },
});
const wireTurn = (id: string, state: string) => ({ id, state, requestedAt: `2026-11-03T00:00:0${id.slice(-1)}Z` });
const wireMessage = (id: string, turnId: string, sequence: number, text = id) => ({ kind: "message", id, turnId, sequence, revision: 1, role: "user", origin: "human", text, createdAt: "" });

describe("refreshRemoteConversation", () => {
	let client: QueryClient;
	const key = conversationQueryKey("s1", "box");
	beforeEach(() => {
		getMock.mockReset();
		baseUrlMock.mockReset().mockReturnValue("http://host");
		client = new QueryClient();
		client.setQueryData<InfiniteData<ConversationSnapshot>>(key, { pages: [prior, page([], [])], pageParams: [undefined, 1] });
	});


 it("carries message and activity presentation from the owning host response", async () => {
  const presentation = {version:1,direction:"incoming",metadata:{version:1,sourceKind:"agent_progress",intent:"progress",emitter:{kind:"session",sessionId:"sender"}},source:{kind:"conversation_activity",id:"progress"},text:{kind:"conversation_activity",id:"progress",field:"detail.text"},delivery:{state:"recorded",recordedAt:"2026-11-29T01:00:00Z"}};
  getMock.mockResolvedValue(wire({messages:[{...wireMessage("m","t1",1),presentation:{...presentation,direction:"incoming",delivery:{state:"queued"}}}],activities:[{kind:"activity",id:"progress",sequence:2,revision:1,activityKind:"system",status:"completed",summary:"Progress",createdAt:"",presentation}]}));
  const fresh = new QueryClient();
  const data = await fresh.fetchInfiniteQuery({...conversationQueryOptions("s1","box"),retry:false});
  expect(data.pages[0].items[0].presentation?.delivery.state).toBe("queued");
  expect(data.pages[0].items[1].presentation).toEqual(presentation);
 });
 it.each([{pageParam:undefined,cleared:true},{pageParam:1,cleared:false}])("clears stale refresh failures only for a successful live-page query %j",async ({pageParam,cleared})=>{
  const fresh=new QueryClient();const errorKey=["remote-conversation-refresh-error","box","s1"];
  fresh.setQueryData(errorKey,true);getMock.mockResolvedValue(wire({}));
  await fresh.fetchInfiniteQuery({...conversationQueryOptions("s1","box"),initialPageParam:pageParam,retry:false});
  expect(fresh.getQueryData(errorKey)).toBe(!cleared);
 });
 it("keeps a real refresh failure when the handoff's live read also fails",async()=>{
  const fresh=new QueryClient();const errorKey=["remote-conversation-refresh-error","box","s1"];
  fresh.setQueryData(errorKey,true);getMock.mockResolvedValue({error:{code:"INTERNAL",message:"Unavailable"}});
  await expect(fresh.fetchInfiniteQuery({...conversationQueryOptions("s1","box"),retry:false})).rejects.toBeTruthy();
  expect(fresh.getQueryData(errorKey)).toBe(true);
 });

	it("reports a failed read only from a host that answered", async () => {
		const failed = () => client.getQueryData(["remote-conversation-refresh-error", "box", "s1"]);
		getMock.mockResolvedValue({ error: { code: "UPSTREAM_UNAVAILABLE" } });
		await expect(refreshRemoteConversation(client, "s1", "box")).rejects.toBeTruthy();
		expect(failed()).toBeUndefined();

		getMock.mockResolvedValue({ error: { code: "INTERNAL" } });
		baseUrlMock.mockReturnValue(undefined);
		await expect(refreshRemoteConversation(client, "s1", "box")).rejects.toBeTruthy();
		expect(failed()).toBeUndefined();

		baseUrlMock.mockReturnValue("http://host");
		await expect(refreshRemoteConversation(client, "s1", "box")).rejects.toBeTruthy();
		expect(failed()).toBe(true);
	});

	it("reads only the tail and merges it into the live page", async () => {
		getMock.mockResolvedValueOnce(wire({ afterSequence: 3, oldestSequence: 4, turns: [wireTurn("t2", "running")], messages: [wireMessage("m2", "t2", 4), wireMessage("r2", "t2", 6, "more")] }));
		await refreshRemoteConversation(client, "s1", "box");
		expect(getMock).toHaveBeenCalledOnce();
		expect(getMock.mock.calls[0][1].params.query).toEqual({ afterSequence: 3, limit: 30, outputLimit: 512 });
		const live = client.getQueryData<InfiniteData<ConversationSnapshot>>(key)!;
		expect(live.pages).toHaveLength(2);
		expect(live.pages[0].items.map((item) => item.id)).toEqual(["m1", "a1", "r1", "m2", "r2"]);
	});

	it("reads the whole live page when the tail cannot be merged", async () => {
		getMock
			.mockResolvedValueOnce(wire({ afterSequence: 3, turns: [wireTurn("t2", "completed")], messages: [wireMessage("m2", "t2", 4)] }))
			.mockResolvedValueOnce(wire({ oldestSequence: 4, turns: [wireTurn("t2", "completed")], messages: [wireMessage("m2", "t2", 4)] }));
		await refreshRemoteConversation(client, "s1", "box");
		expect(getMock).toHaveBeenCalledTimes(2);
		expect(getMock.mock.calls[1][1].params.query).toEqual({ beforeSequence: undefined, limit: 30, outputLimit: 512 });
	});

	it("starts over from the new page when it does not reach the cached one", async () => {
		const newest = { hasMoreBefore: true, oldestSequence: 200, latestSequence: 201, turns: [wireTurn("t9", "completed")], messages: [wireMessage("n1", "t9", 200), wireMessage("n2", "t9", 201)] };
		getMock.mockResolvedValueOnce(wire({ afterSequence: 3, ...newest })).mockResolvedValueOnce(wire(newest));
		await refreshRemoteConversation(client, "s1", "box");
		const data = client.getQueryData<InfiniteData<ConversationSnapshot>>(key)!;
		expect(data.pageParams).toEqual([undefined]);
		expect(data.pages[0].items.map((item) => item.id)).toEqual(["n1", "n2"]);
		expect(data.pages[0]).toMatchObject({ oldestSequence: 200, hasMoreBefore: true });
	});

	it("keeps the rows that slid out of a new page that still reaches the cached one", async () => {
		const newest = { hasMoreBefore: true, oldestSequence: 7, latestSequence: 8, turns: [wireTurn("t3", "completed")], messages: [wireMessage("n1", "t3", 7), wireMessage("n2", "t3", 8)] };
		getMock.mockResolvedValueOnce(wire({ afterSequence: 3, ...newest })).mockResolvedValueOnce(wire(newest));
		await refreshRemoteConversation(client, "s1", "box");
		const data = client.getQueryData<InfiniteData<ConversationSnapshot>>(key)!;
		expect(data.pages).toHaveLength(2);
		expect(data.pages[0].items.map((item) => item.id)).toEqual(["m1", "a1", "r1", "m2", "a2", "r2", "n1", "n2"]);
	});

	it.each([true, false])("replaces cached history when a reset clears the requested floor (hasMoreBefore=%s)", async hasMoreBefore => {
		getMock.mockResolvedValueOnce(wire({
			oldestSequence: 6, latestSequence: 6, hasMoreBefore,
			turns: [wireTurn("t3", "completed")], messages: [wireMessage("m3", "t3", 6)],
		}));
		await refreshRemoteConversation(client, "s1", "box");
		expect(getMock).toHaveBeenCalledOnce();
		expect(getMock.mock.calls[0][1].params.query.afterSequence).toBe(3);
		const data = client.getQueryData<InfiniteData<ConversationSnapshot>>(key)!;
		expect(data.pageParams).toEqual([undefined]);
		expect(data.pages).toHaveLength(1);
		expect(data.pages[0].items.map(item => item.id)).toEqual(["m3"]);
		expect(data.pages[0].hasMoreBefore).toBe(hasMoreBefore);
	});

	it("rejects a different explicit cursor without replacing the live page", async () => {
		const before = client.getQueryData(key);
		getMock.mockResolvedValueOnce(wire({ afterSequence: 2, oldestSequence: 4, turns: [wireTurn("t2", "completed")], messages: [wireMessage("m2", "t2", 4)] }));
		await expect(refreshRemoteConversation(client, "s1", "box")).rejects.toThrow("cursor mismatch");
		expect(getMock).toHaveBeenCalledOnce();
		expect(client.getQueryData(key)).toBe(before);
	});
});

it.each(["queued", "unconfirmed"] as const)("keeps %s message facts inside the refreshed tail after their source turn settles", state => {
	const source = message("source", "t1", 2);
	source.presentation = { version: 1, direction: "incoming", metadata: { version: 1, sourceKind: "agent_message", intent: "guidance", emitter: { kind: "session" } }, source: { kind: "conversation_message", id: "source" }, text: { kind: "conversation_message", id: "source", field: "text" }, delivery: { state } };
	const outgoing = tool("outgoing", "t1", 3);
	outgoing.presentation = { ...source.presentation!, direction: "outgoing", source: { kind: "conversation_activity", id: "outgoing" }, delivery: { state: "unconfirmed" } };
	const history = page([turn("t1", "completed"), turn("t2", "running")], [source, outgoing, message("new", "t2", 20)]);
	expect(remoteConversationFloor(history)).toBe(1);
	const receipt = page(history.turns, [{ ...source, revision: 2, presentation: { ...source.presentation!, delivery: { state: "processed", processedAt: "2026-11-29T01:02:00Z" } } }, { ...outgoing, revision: 2, presentation: { ...outgoing.presentation!, delivery: { state: "sent", sentAt: "2026-11-29T01:01:00Z" } } }, message("new", "t2", 20)]);
	const merged = mergeRemoteConversationTail(history, receipt, remoteConversationFloor(history))!;
	expect(merged.items.map(item => item.presentation?.delivery.state)).toEqual(["processed", "sent", undefined]);
	expect(remoteConversationFloor(merged)).toBe(19);
});

it("keeps colliding session and message IDs isolated during a host reconnect and branch switch", async () => {
	getMock.mockReset(); baseUrlMock.mockReturnValue("http://host");
	const client = new QueryClient();
	const a = conversationQueryKey("s1", "host-a"), b = conversationQueryKey("s1", "host-b");
	const original = { pages: [prior], pageParams: [undefined] };
	client.setQueryData(a, original); client.setQueryData(b, original);
	getMock.mockResolvedValue(wire({ afterSequence: 3, activeBranchId: "b2", messages: [wireMessage("m1", "t1", 1, "Host B branch")], latestSequence: 7 }));
	await refreshRemoteConversation(client, "s1", "host-b");
	expect(client.getQueryData(a)).toEqual(original);
	const updated = client.getQueryData<InfiniteData<ConversationSnapshot>>(b)!;
	expect(updated.pages).toHaveLength(1);
	expect(updated.pages[0].items.map(item => item.kind === "message" && item.text)).toEqual(["Host B branch"]);
	getMock.mockRejectedValue(new Error("host disconnected"));
	await expect(refreshRemoteConversation(client, "s1", "host-b")).rejects.toThrow("host disconnected");
	expect(client.getQueryData(a)).toEqual(original);
	expect(client.getQueryData(b)).toEqual(updated);
	client.clear();
});

it.each([
	{ split: false, windowLimit: 100, removed: false, branchChanged: false, offset: 0 },
	{ split: false, windowLimit: 100, removed: false, branchChanged: false, offset: 100 },
	{ split: true, windowLimit: 1, removed: false, branchChanged: false },
	{ split: true, windowLimit: 100, removed: true, branchChanged: false },
	{ split: true, windowLimit: 100, removed: false, branchChanged: true },
])("reconciles omitted unresolved windows and resumes one tail read: %j", async ({ split, windowLimit, removed, branchChanged, offset = 0 }) => {
	getMock.mockReset(); baseUrlMock.mockReturnValue("http://host");
	const client = new QueryClient(); const key = conversationQueryKey("s1", "box");
	const metadata = { version: 1, sourceKind: "agent_message", intent: "guidance", emitter: { kind: "session" } };
	const pending = { version: 1, direction: "incoming" as const, metadata, source: { kind: "conversation_message" as const, id: "m2" }, text: { kind: "conversation_message" as const, id: "m2", field: "text" }, delivery: { state: "unconfirmed" as const } };
	let messages = Array.from({ length: 100 }, (_, index) => ({ ...wireMessage(`m${index + 1}`, `t${index + 1}`, index + 1 + offset), ...([1, 59].includes(index) ? { presentation: { ...pending, source: { ...pending.source, id: `m${index + 1}` }, text: { ...pending.text, id: `m${index + 1}` }, delivery: { state: "processed", queuedAt: "2026-11-29T01:00:00Z", processedAt: "2026-11-29T01:01:00Z" } } } : {}) }));
	const cached = page(messages.map(row => turn(row.turnId, "completed")), messages.map(row => ({ ...message(row.id, row.turnId, row.sequence), ...(["m2", "m60"].includes(row.id) ? { presentation: { ...pending, source: { ...pending.source, id: row.id }, text: { ...pending.text, id: row.id } } } : {}) })));
	const initial = split ? { pages: [
		{ ...cached, items: cached.items.filter(row => row.sequence >= 71 + offset), oldestSequence: 71 + offset, hasMoreBefore: true },
		{ ...cached, items: cached.items.filter(row => row.sequence < 71 + offset) },
	], pageParams: [undefined, 71] } : { pages: [cached], pageParams: [undefined] };
	client.setQueryData(key, initial);
	if (removed) messages = messages.filter(row => row.id !== "m2");
	getMock.mockImplementation(async (_path, { params: { query } }) => {
		if (query.afterSequence === 0) return { error: { code: "CONVERSATION_CURSOR_INVALID", message: "afterSequence must be positive" } };
		const matching = messages.filter(row => row.sequence > (query.afterSequence ?? 0) && row.sequence < (query.beforeSequence ?? Infinity));
		const rows = matching.slice(-Math.min(query.limit, query.beforeSequence ? windowLimit : query.limit));
		return wire({ activeBranchId: branchChanged && query.beforeSequence ? "b2" : "b1", latestSequence: 100 + offset, afterSequence: query.afterSequence ?? 0, oldestSequence: rows[0]?.sequence ?? 0, hasMoreBefore: matching.length > rows.length, messages: rows, turns: rows.map(row => wireTurn(row.turnId, "completed")) });
	});
	if (branchChanged) {
		await expect(refreshRemoteConversation(client, "s1", "box")).rejects.toThrow("Conversation history changed");
		expect(client.getQueryData(key)).toEqual(initial);
		client.clear(); return;
	}
	await refreshRemoteConversation(client, "s1", "box");
	const refreshed = mergeConversationPages(client.getQueryData<InfiniteData<ConversationSnapshot>>(key)!.pages)!;
	if (removed) expect(refreshed.items.find(row => row.id === "m2")).toBeUndefined();
	else expect(refreshed.items.find(row => row.id === "m2")?.presentation?.delivery).toMatchObject({ state: "processed", processedAt: "2026-11-29T01:01:00Z" });
	expect(refreshed.items.find(row => row.id === "m60")?.presentation?.delivery.state).toBe("processed");
	expect(new Set(refreshed.items.map(row => row.id)).size).toBe(removed ? 99 : 100);
	expect(getMock.mock.calls.filter(([, { params: { query } }]) => query.beforeSequence === undefined)).toHaveLength(1);
	expect(getMock.mock.calls.filter(([, { params: { query } }]) => query.beforeSequence !== undefined)).toHaveLength(windowLimit === 1 ? 2 : 1);
	getMock.mockClear();
	await refreshRemoteConversation(client, "s1", "box");
	expect(getMock).toHaveBeenCalledOnce();
	expect(getMock.mock.calls[0][1].params.query.afterSequence).toBe(99 + offset);
	client.clear();
});
