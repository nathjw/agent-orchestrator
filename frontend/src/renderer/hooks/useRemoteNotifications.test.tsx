import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

const remotes = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(async () => undefined) }));
vi.mock("../lib/bridge", () => ({ aoBridge: { remotes, daemon: { onStatus: () => () => undefined } } }));

import { connectHost, connectedHosts, disconnectHost } from "../lib/host-clients";
import { useUiStore } from "../stores/ui-store";
import * as remoteSseProbe from "../lib/remote-sse-probe";
import { connectRemoteNotificationStreams, remoteNotificationsQueryKey, useRemoteNotificationHosts } from "./useRemoteNotifications";
import { createEventTransport } from "../lib/event-transport";
import { useRemoteWorkspaces } from "./useWorkspaceQuery";

function wrapper({ children }: { children: ReactNode }) {
	return <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{children}</QueryClientProvider>;
}

async function connect(hostId: string, port: number) {
	const url = `http://${hostId}:3001`;
	remotes.connect.mockResolvedValueOnce({ hostId, label: `Host ${hostId}`, url, base: `http://127.0.0.1:${port}` });
	await connectHost(url);
}

beforeEach(() => useUiStore.setState({ developerMode: true, remoteHosts: true }));

afterEach(async () => {
	useUiStore.setState({ developerMode: false, remoteHosts: false });
	for (const hostId of connectedHosts()) await disconnectHost(hostId);
	remotes.connect.mockReset();
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
	vi.restoreAllMocks();
});

it("keeps same-ID notifications and unread counts separate by host, then drops disconnected hosts", async () => {
	const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
		const url = new URL(input instanceof Request ? input.url : String(input));
		const hostId = url.port === "4101" ? "A" : "B";
		return new Response(JSON.stringify({
			notifications: [{ id: "same-id", title: `From ${hostId}`, status: "unread" }],
			unreadCount: hostId === "A" ? 2 : 3,
			unresolvedCount: 0,
		}), { status: 200, headers: { "content-type": "application/json" } });
	});
	vi.stubGlobal("fetch", fetchMock);
	await connect("A", 4101);
	await connect("B", 4102);

	const { result } = renderHook(() => useRemoteNotificationHosts("unread"), { wrapper });
	await waitFor(() => expect(result.current.totalUnreadCount).toBe(5));
	expect(result.current.hosts.map(({ hostId, label, data }) => [hostId, label, data?.notifications[0]?.title])).toEqual([
		["A", "Host A", "From A"],
		["B", "Host B", "From B"],
	]);
	expect(remoteNotificationsQueryKey("A", "unread")).not.toEqual(remoteNotificationsQueryKey("B", "unread"));
	expect(fetchMock.mock.calls.every(([input]) => {
		const url = new URL(input instanceof Request ? input.url : String(input));
		return url.searchParams.get("status") === "unread" && url.searchParams.get("limit") === "100";
	})).toBe(true);

	await act(async () => { await disconnectHost("B"); });
	await waitFor(() => expect(result.current.hosts.map((host) => host.hostId)).toEqual(["A"]));
	expect(result.current.totalUnreadCount).toBe(2);
});

it("does not fetch while disabled and reports a failed host without masking healthy hosts", async () => {
	const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
		const url = new URL(input instanceof Request ? input.url : String(input));
		if (url.port === "4102") return new Response('{"message":"offline"}', { status: 503, headers: { "content-type": "application/json" } });
		return new Response(JSON.stringify({ notifications: [], unreadCount: 4, unresolvedCount: 0 }), {
			status: 200, headers: { "content-type": "application/json" },
		});
	});
	vi.stubGlobal("fetch", fetchMock);
	await connect("A", 4101);
	await connect("B", 4102);

	const { result, rerender } = renderHook(({ enabled }) => useRemoteNotificationHosts("all", enabled), {
		initialProps: { enabled: false }, wrapper,
	});
	expect(fetchMock).not.toHaveBeenCalled();
	expect(result.current.totalUnreadCount).toBe(0);
	rerender({ enabled: true });
	await waitFor(() => expect(result.current.hosts[1]?.isError).toBe(true), { timeout: 3_000 });
	expect(result.current.hosts[0]?.data?.unreadCount).toBe(4);
	expect(result.current.hosts[1]?.data).toBeUndefined();
	expect(result.current.totalUnreadCount).toBe(0);
	expect(remoteNotificationsQueryKey("A", "all")).not.toEqual(remoteNotificationsQueryKey("A", "unread"));
});

it("does not count stale unread data after a host goes offline", async () => {
	let offline = false;
	vi.stubGlobal("fetch", vi.fn(async () => new Response(
		offline ? '{"message":"offline"}' : '{"notifications":[],"unreadCount":4,"unresolvedCount":0}',
		{ status: offline ? 503 : 200, headers: { "content-type": "application/json" } },
	)));
	await connect("A", 4101);
	const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const { result } = renderHook(() => useRemoteNotificationHosts("unread"), {
		wrapper: ({ children }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
	});
	await waitFor(() => expect(result.current.totalUnreadCount).toBe(4));

	offline = true;
	await act(async () => { await queryClient.invalidateQueries({ queryKey: remoteNotificationsQueryKey("A", "unread") }); });
	await waitFor(() => expect(result.current.hosts[0]?.isError).toBe(true), { timeout: 3_000 });
	expect(result.current.hosts[0]?.data).toBeUndefined();
	expect(result.current.totalUnreadCount).toBe(0);
});


function notice(id: string, type = "pr_merged") {
 return { id, type, title: id, status: "unread", target: {kind:"session",sessionId:"same-session"}, sessionId:"same-session",projectId:"same-project",body:"",prUrl:"",createdAt:"2026-11-27T00:00:00Z" };
}

it.each(["needs_input", "ready_to_merge", "review_changes_requested", "pr_merged"])("loads thin unread page two for %s without mixing hosts or trusting a partial cache", async (type) => {
 vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
 const recent = Array.from({length:100},(_,i)=>notice(`routine-${i}`));
 let resolved = false;
 const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
  const url=new URL(input instanceof Request ? input.url : String(input));
  const next=url.searchParams.get("cursor");
  const response=url.port === "4102" ? {notifications:[notice("same-id")],unreadCount:1,unresolvedCount:0}
   : next ? {notifications:[{...notice("same-id",type),...(resolved ? {resolvedAt:"2026-11-27T01:00:00Z"} : {})}],unreadCount:101,unresolvedCount:0}
   : {notifications:recent,nextCursor:"older-A",unreadCount:101,unresolvedCount:0};
  return new Response(JSON.stringify(response),{status:200,headers:{"content-type":"application/json"}});
 });
 vi.stubGlobal("fetch",fetchMock);
 await connect("A",4101);await connect("B",4102);
 const client=new QueryClient({defaultOptions:{queries:{retry:false,gcTime:0}}});
 client.setQueryData(remoteNotificationsQueryKey("A","unread"),{notifications:recent,nextCursor:"older-A",unreadCount:101,unresolvedCount:0});
 const {result}=renderHook(()=>useRemoteNotificationHosts("unread"),{wrapper:({children})=><QueryClientProvider client={client}>{children}</QueryClientProvider>});
 await waitFor(()=>expect(result.current.hosts[0]?.unreadHistory).toHaveLength(101));
 expect(result.current.totalUnreadCount).toBe(102);
 expect(result.current.hosts[0]?.unreadHistory?.at(-1)?.type).toBe(type);
 expect(result.current.hosts[0]?.data?.notifications).toEqual(recent);
 expect(result.current.hosts[0]?.data?.nextCursor).toBe("older-A");
 expect(result.current.hosts[1]?.data?.notifications).toEqual([notice("same-id")]);
 expect(fetchMock.mock.calls.some(([input])=>new URL(input instanceof Request ? input.url : String(input)).searchParams.get("cursor")==="older-A")).toBe(true);
 resolved=true;
 await act(async()=>{await client.invalidateQueries({queryKey:remoteNotificationsQueryKey("A","unread")});});
 await waitFor(()=>expect(result.current.hosts[0]?.unreadHistory?.at(-1)?.resolvedAt).toBeTruthy());
 client.clear();
});

it.each(["unavailable", "repeated cursor"])("reports thin unread history as failed when page two is %s", async (failure) => {
 vi.stubEnv("VITE_AO_THIN_CLIENT","1");
 vi.stubGlobal("fetch",vi.fn(async(input:RequestInfo|URL)=>{
  const url=new URL(input instanceof Request?input.url:String(input));
  const next=url.searchParams.get("cursor");
  if(url.port==="4101"&&next&&failure==="unavailable") return new Response('{"message":"history unavailable"}',{status:503,headers:{"content-type":"application/json"}});
  return new Response(JSON.stringify({notifications:[notice("same-id")],unreadCount:1,unresolvedCount:0,...(url.port==="4101"?{nextCursor:"repeat"}:{})}),{status:200,headers:{"content-type":"application/json"}});
 }));
 await connect("A",4101);await connect("B",4102);
 const {result}=renderHook(()=>useRemoteNotificationHosts("unread"),{wrapper});
 await waitFor(()=>expect(result.current.hosts[0]?.isError).toBe(true),{timeout:3000});
 expect(result.current.hosts[0]?.data).toBeUndefined();
 expect(result.current.hosts[1]?.data?.notifications).toEqual([notice("same-id")]);
 expect(result.current.totalUnreadCount).toBe(1);
});

it.each([["all","1"],["unread","0"]] as const)("keeps %s first-page-only outside thin unread mode (%s)", async(status,thin)=>{
 vi.stubEnv("VITE_AO_THIN_CLIENT",thin);
 const fetchMock=vi.fn(async()=>new Response(JSON.stringify({notifications:[notice("first")],nextCursor:"older",unreadCount:2,unresolvedCount:0}),{status:200,headers:{"content-type":"application/json"}}));
 vi.stubGlobal("fetch",fetchMock);await connect("A",4101);
 const {result}=renderHook(()=>useRemoteNotificationHosts(status),{wrapper});
 await waitFor(()=>expect(result.current.hosts[0]?.data).toBeDefined());
 expect(fetchMock).toHaveBeenCalledTimes(1);
 expect(result.current.hosts[0]?.data?.nextCursor).toBe("older");
});


it("recovers a failed complete unread snapshot while SSE stays live and all contains only read rows", async () => {
 vi.stubEnv("VITE_AO_THIN_CLIENT","1");
 let unavailable=true;
 const recent=Array.from({length:100},(_,i)=>({...notice(`recent-${i}`),status:"read"}));
 const unread=Array.from({length:100},(_,i)=>notice(`older-${i}`));
 const fetchMock=vi.fn(async(input:RequestInfo|URL)=>{
  const url=new URL(input instanceof Request?input.url:String(input));
  const all=url.searchParams.get("status")==="all";
  const cursor=url.searchParams.get("cursor");
  if(!all&&cursor&&unavailable)return new Response('{"message":"temporary unread failure"}',{status:503,headers:{"content-type":"application/json"}});
  return new Response(JSON.stringify({notifications:all?recent:cursor?[notice("urgent","needs_input")]:unread,unreadCount:101,unresolvedCount:1,...(!all&&!cursor?{nextCursor:"older"}:{})}),{status:200,headers:{"content-type":"application/json"}});
 });
 vi.stubGlobal("fetch",fetchMock);
 vi.spyOn(remoteSseProbe,"probeRemoteSse").mockImplementation((_url,_names,_event,verified)=>{verified();return()=>undefined;});
 await connect("A",4101);
 const client=new QueryClient({defaultOptions:{queries:{retry:false,gcTime:0}}});
 const stop=connectRemoteNotificationStreams(client);
 const view=renderHook(()=>({unread:useRemoteNotificationHosts("unread"),all:useRemoteNotificationHosts("all")}),{wrapper:({children})=><QueryClientProvider client={client}>{children}</QueryClientProvider>});
 try {
  await waitFor(()=>expect(view.result.current.unread.hosts[0]?.isError).toBe(true),{timeout:3000});
  expect(view.result.current.all.hosts[0]?.data?.notifications).toEqual(recent);
  expect(view.result.current.unread.totalUnreadCount).toBe(0);
  unavailable=false;
  await waitFor(()=>expect(view.result.current.unread.totalUnreadCount).toBe(101),{timeout:5000});
  expect(view.result.current.unread.hosts[0]?.unreadHistory?.at(-1)?.type).toBe("needs_input");
  expect(view.result.current.all.hosts[0]?.data?.notifications).toEqual(recent);
  expect(fetchMock.mock.calls.every(([input])=>!(input instanceof Request)||input.method==="GET")).toBe(true);
  const successfulCalls=fetchMock.mock.calls.length;
  await act(async()=>{await new Promise(resolve=>setTimeout(resolve,2100));});
  expect(fetchMock).toHaveBeenCalledTimes(successfulCalls);
 }finally{view.unmount();stop();client.clear();}
});

it.each(["pr_updated", "review_run_updated", "session_updated"])("refreshes saved review eligibility after %s while both mounted streams stay healthy", async (dependency) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	class Source {
		static instances: Source[] = [];
		handlers = new Map<string, (event: Event) => void>();
		onmessage = null;
		onerror = null;
		constructor(readonly url: string) { Source.instances.push(this); }
		addEventListener(name: string, listener: (event: Event) => void) { this.handlers.set(name, listener); }
		emit(name: string, data: unknown = {}) { this.handlers.get(name)?.(new MessageEvent(name, { data: JSON.stringify(data) })); }
		close() {}
	}
	vi.stubGlobal("EventSource", Source);
	let feedback = true;
	let savedEligibility = true;
	const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
		const url = new URL(input instanceof Request ? input.url : String(input));
		const host = url.port === "4101" ? "A" : "B";
		let data: unknown;
		if (url.pathname.endsWith("/projects")) data = { projects: [{ id: "same-project", name: "Project", path: "/project" }] };
		else if (url.pathname.endsWith("/sessions")) data = { sessions: [{
			id: "same-session", projectId: "same-project", kind: "worker", mode: "chat", harness: "codex", prs: [],
			status: "idle", statusReadiness: "ready", activity: { state: "idle" }, autoInjectReview: host === "B" || feedback,
		}] };
		else data = { notifications: [
			{ ...notice("same-id", "review_changes_requested"), reviewAutoInject: host === "B" || savedEligibility },
			{ ...notice("automatic-control", "review_changes_requested"), reviewAutoInject: true },
		], unreadCount: 2, unresolvedCount: 0 };
		return new Response(JSON.stringify(data), { status: 200, headers: { "content-type": "application/json" } });
	});
	vi.stubGlobal("fetch", fetchMock);
	await connect("A", 4101); await connect("B", 4102);
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	const stopEvents = createEventTransport(client).connect();
	const stopNotifications = connectRemoteNotificationStreams(client);
	for (const source of Source.instances) source.emit(source.url.includes("/notifications/") ? "ready" : "cursor");
	const view = renderHook(() => ({ unread: useRemoteNotificationHosts("unread"), all: useRemoteNotificationHosts("all"), workspaces: useRemoteWorkspaces() }), {
		wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
	});
	const events = Source.instances.find((source) => source.url.includes(":4101/api/v1/events"))!;
	const items = () => view.result.current.unread.hosts[0]?.unreadHistory;
	const policy = () => view.result.current.workspaces.data.find((workspace) => workspace.hostId === "A")?.sessions[0]?.autoInjectReview;
	const requestsToB = () => fetchMock.mock.calls.filter(([input]) => new URL(input instanceof Request ? input.url : String(input)).port === "4102").length;
	try {
		await waitFor(() => expect(items()?.map((item) => item.reviewAutoInject)).toEqual([true, true]));
		await waitFor(() => expect(policy()).toBe(true));
		await waitFor(() => expect(client.isFetching()).toBe(0));
		const bCalls = requestsToB();
		feedback = false;
		act(() => events.emit("session_updated", { type: "session_updated", sessionId: "same-session", payload: { autoInjectReview: false } }));
		await waitFor(() => expect(policy()).toBe(false));
		await waitFor(() => expect(client.isFetching()).toBe(0));
		// Delayed provider rows preserve OFF even though the original run was ON.
		savedEligibility = false;
		act(() => events.emit(dependency, { type: dependency, sessionId: "same-session", payload: { autoInjectReview: false } }));
		await waitFor(() => expect(items()?.map((item) => item.reviewAutoInject)).toEqual([false, true]));
		await waitFor(() => expect(client.isFetching()).toBe(0));
		feedback = true;
		act(() => events.emit("session_updated", { type: "session_updated", sessionId: "same-session", payload: { autoInjectReview: true } }));
		await waitFor(() => expect(policy()).toBe(true));
		await waitFor(() => expect(items()?.map((item) => item.reviewAutoInject)).toEqual([false, true]));
		expect(view.result.current.all.hosts[0]?.data?.notifications[0]?.reviewAutoInject).toBe(false);
		await waitFor(() => expect(client.isFetching()).toBe(0));
		expect(items()?.map((item) => item.reviewAutoInject)).toEqual([false, true]);
		expect(view.result.current.unread.hosts[1]?.unreadHistory?.map((item) => item.reviewAutoInject)).toEqual([true, true]);
		expect(requestsToB()).toBe(bCalls);
		const calls = fetchMock.mock.calls.length;
		await act(async () => { await new Promise((resolve) => setTimeout(resolve, 2100)); });
		expect(fetchMock).toHaveBeenCalledTimes(calls);
		// No notification event or page/query remount is needed to correct the cache.
	} finally { view.unmount(); stopNotifications(); stopEvents(); client.clear(); }
});
