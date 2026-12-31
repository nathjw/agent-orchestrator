import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectHost, connectedHosts, connectionRevisionForHost, disconnectHost } from "../../renderer/lib/host-clients";
import { sessionNavigateTarget } from "../../renderer/lib/navigate-to-session";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { ShellProvider } from "../../renderer/lib/shell-context";
import type { Automation, Run } from "./automation-queries";
import { RemoteHomeContext } from "./RemoteHome";
import { useHosts } from "./useHosts";
import { createThinRouter } from "./router";

vi.mock("./Shell", async () => ({ ThinShell: (await import("@tanstack/react-router")).Outlet }));

vi.mock("../../renderer/components/SessionView", () => ({ SessionView: () => <p>Linked transcript</p> }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", async original => ({
	...await original<typeof import("../../renderer/hooks/useWorkspaceQuery")>(),
	useWorkspaceSession: () => ({ data: { id: "worker", workspaceId: "demo" } }),
}));

// Same project, prompt, time and zone as TestAutomationCreatePostsDaemonContract.
const morning: Automation = {
	id: "automation-1", projectId: "demo", revision: 1, displayName: "Morning", prompt: "Review",
	rrule: "DTSTART;TZID=Asia/Calcutta:20260825T090000\nRRULE:FREQ=DAILY;BYHOUR=9;BYMINUTE=0;BYSECOND=0",
	timezone: "Asia/Calcutta", nextRunAt: "2026-08-26T03:30:00Z", enabled: true, kind: "worker",
	templateId: "custom", useCase: "other", createdAt: "2026-08-25T03:30:00Z", updatedAt: "2026-08-25T03:30:00Z",
};
const completed: Run = { id: "run-1", sessionId: "worker", scheduledFor: "2026-08-25T03:30:00Z", status: "completed" };
const paused: Automation = {
	...morning, id: "paused", displayName: "Weekly", enabled: false, latestRun: completed,
	rrule: "FREQ=YEARLY;BYMONTH=4;BYDAY=TU", harness: "codex", model: "gpt-5", effort: "high",
};
const path = "/api/v1/automations";
const json = (body: unknown, status = 200) => Response.json(body, { status });
const list = () => within(screen.getByRole("region", { name: "Automation list" }));
const row = (name: RegExp) => list().getByRole("button", { name });
const back = () => fireEvent.keyDown(window, { key: "BrowserBack" });
let router: ReturnType<typeof createThinRouter>;
let cache: QueryClient;

afterEach(async () => {
	cleanup();
	router?.history.destroy();
	cache?.clear();
	for (const host of connectedHosts()) await disconnectHost(host);
	vi.useRealTimers();
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
});

async function setup(read: (url: URL) => Response | Promise<Response>) {
	const calls: string[] = [];
	vi.stubGlobal("fetch", async (request: Request) => {
		calls.push(request.method + " " + request.url);
		return read(new URL(request.url));
	});
	vi.spyOn(aoBridge.remotes, "connect").mockImplementation(async (url, id) => ({
		hostId: id!, url, base: url, label: id!,
	}));
	vi.spyOn(aoBridge.remotes, "disconnect").mockResolvedValue(undefined);
	const hosts: RemoteHost[] = [];
	for (const hostId of ["a", "b"]) {
		const url = "https://" + hostId + ".test";
		await connectHost(url, hostId);
		hosts.push({ hostId, url, status: "connected", label: "Host " + hostId, revision: connectionRevisionForHost(hostId) });
	}
	window.history.replaceState(null, "", "#/host/a/automations");
	cache = new QueryClient();
	router = createThinRouter(cache);
	const onSession = vi.fn();
	const home = {
		workspaces: hosts.map(({ hostId }) => ({ hostId, id: "demo", name: "Project " + hostId, path: "/demo", sessions: [] })),
		loaded: true, failed: false, onSession, onProject: vi.fn(), onNewSession: vi.fn(),
		onCreateProject: vi.fn(), onWorkflows: vi.fn(), onRetry: vi.fn(), onManage: vi.fn(),
	};
	const page = () => <QueryClientProvider client={cache}>
		<ShellProvider value={{ remoteHosts: hosts, daemonStatus: { state: "ready" }, workspaceStartupState: "ready", openRemoteProjectSettings: vi.fn() }}>
			<RemoteHomeContext.Provider value={home}><RouterProvider router={router} /></RemoteHomeContext.Provider>
		</ShellProvider>
	</QueryClientProvider>;
	const view = render(page());
	const disconnect = async (failureReason?: RemoteHost["failureReason"]) => {
		await act(async () => { await disconnectHost("a"); });
		hosts[0] = { ...hosts[0], status: "offline", failureReason };
		view.rerender(page());
	};
	const reconnect = async () => {
		await act(async () => { await connectHost(hosts[0].url, "a"); });
		hosts[0] = { ...hosts[0], status: "connected", failureReason: undefined, revision: connectionRevisionForHost("a") };
		view.rerender(page());
	};
	return { calls, onSession, disconnect, reconnect, user: userEvent.setup() };
}

it("follows opaque cursors, finds an existing CLI schedule by name or project and only reads", async () => {
	const { user, calls } = await setup(url => {
		if (url.pathname === path) return json(url.searchParams.has("cursor")
			? { automations: [morning] } : { automations: [paused], nextCursor: "a+/=" });
		return json({ automation: morning });
	});
	await screen.findByText("2 automations");
	expect(new URL(calls[1].slice(4)).searchParams.get("cursor")).toBe("a+/=");
	const input = screen.getByRole("searchbox");
	await user.type(input, "project B");
	expect(screen.getByText("No matches")).toBeVisible();
	await user.click(screen.getByText("Clear filters"));
	await user.type(input, "PROJECT A");
	await user.click(screen.getByRole("button", { name: "Active" }));
	expect(list().queryByText("Weekly")).toBeNull();
	await user.clear(input);
	await user.type(input, "morn");
	const pane = screen.getByRole("region", { name: "Automation list" }).parentElement!;
	pane.scrollTop = 342;
	await user.click(row(/Morning/));
	expect(await screen.findByText("Review")).toBeVisible();
	expect(screen.getByText(/26 Aug 2026.*9:00/)).toBeVisible();
	expect(screen.getAllByText("Asia/Calcutta").length).toBeGreaterThan(0);
	expect(screen.getByText("No runs recorded.")).toBeVisible();
	expect(screen.queryByRole("button", { name: /edit|pause|run now|delete/i })).toBeNull();
	await waitFor(() => expect(screen.getByLabelText("Back to automations")).toHaveFocus());
	back();
	await waitFor(() => expect(row(/Morning/)).toHaveFocus());
	expect(pane.scrollTop).toBe(342);
	expect(input).toHaveValue("morn");
	expect(screen.getByRole("button", { name: "Active" })).toHaveAttribute("aria-pressed", "true");
	expect(calls).toEqual([
		"GET https://a.test/api/v1/automations?limit=100",
		"GET https://a.test/api/v1/automations?cursor=a%2B%2F%3D&limit=100",
		"GET https://a.test/api/v1/automations/automation-1",
	]);
});

it("retains paused history, pages older failures and explains legacy completion without inferring an outcome", async () => {
	const { user, calls } = await setup(url => {
		if (url.pathname === path) return json({ automations: [paused, morning] });
		if (url.pathname.endsWith("/runs")) return json(url.searchParams.get("cursor") === "older"
			? { runs: [{ ...completed, automationId: paused.id, id: "failed", status: "failed", sessionId: undefined, errorMessage: "Could not launch" }] }
			: { runs: [{ ...completed, automationId: paused.id }], nextCursor: "older" });
		if (url.pathname.startsWith("/api/v1/sessions/")) return json({ code: "SESSION_NOT_FOUND" }, 404);
		return json({ automation: paused });
	});
	await screen.findByText("2 automations");
	await user.click(screen.getByRole("button", { name: "Paused" }));
	await user.click(row(/Weekly/));
	expect(await screen.findByText("No upcoming runs")).toBeVisible();
	expect(within(screen.getByRole("complementary")).getByText(paused.rrule)).toBeVisible();
	expect(screen.getByText("Codex · gpt-5 · high")).toBeVisible();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	const run = await screen.findByRole("button", { name: /Completed · Session ended/ });
	await user.click(run);
	const dialog = within(screen.getByRole("dialog"));
	expect(dialog.getByText(/task outcome and original settings are unavailable/)).toBeVisible();
	expect(await dialog.findByText(/no longer available on this host/)).toBeVisible();
	expect(screen.getByRole("dialog")).not.toHaveTextContent(/success|output|version|Invalid Date|1970/i);
	expect(dialog.queryByText("Open linked session")).toBeNull();
	back();
	await waitFor(() => expect(run).toHaveFocus());
	await user.click(screen.getByText("Load older runs"));
	await user.click(screen.getByRole("button", { name: "Failed" }));
	expect(screen.queryByText(/Session ended/)).toBeNull();
	await user.click(await screen.findByText(/Failed · Could not launch/));
	expect(screen.getByText("No linked session recorded.")).toBeVisible();
	expect(calls).toContain("GET https://a.test/api/v1/automations/paused/runs?cursor=older");
	expect(calls.every(call => call.startsWith("GET "))).toBe(true);
});

it("isolates the same automation and run IDs on two hosts and opens the verified owning session", async () => {
	const { user, calls, onSession } = await setup(url => {
		const item = { ...morning, prompt: url.hostname, latestRun: completed };
		if (url.pathname === path) return json({ automations: [item] });
		if (url.pathname.endsWith("/runs")) return json({ runs: [{ ...completed, automationId: item.id, errorMessage: url.hostname }] });
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "demo", isTerminated: true } });
		return json({ automation: item });
	});
	for (const id of ["a", "b"]) {
		if (id === "b") await act(async () => { await router.navigate({ to: "/host/$hostId/automations", params: { hostId: id } }); });
		await screen.findByText("1 automation");
		await user.click(row(/Morning/));
		expect(await screen.findByText(id + ".test")).toBeVisible();
		await user.click(screen.getByRole("tab", { name: "Runs" }));
		const run = await screen.findByRole("button", { name: /Session ended/ });
		expect(run).toHaveTextContent(id + ".test");
		await user.click(run);
		await user.click(await screen.findByText("Open linked session"));
		expect(onSession).toHaveBeenLastCalledWith("demo", "worker", id);
		expect(calls.at(-1)).toBe("GET https://" + id + ".test/api/v1/sessions/worker");
		await user.click(screen.getByText("Done"));
	}
});

it.each(["cached", "shifted", "missing"])("restores runs after visiting a session with a %s target", async scenario => {
	const evict = scenario !== "cached";
	const reload = Promise.withResolvers<Response>();
	let returning = false;
	const { user, onSession, calls } = await setup(url => {
		if (url.pathname === path) return json({ automations: [paused, morning] });
		if (url.pathname.endsWith("/runs")) {
			if (!url.searchParams.has("cursor")) return json({
				runs: [{ ...completed, automationId: paused.id, id: "newer", status: "running" }], nextCursor: "older",
			});
			if (returning && evict) {
				if (url.searchParams.get("cursor") === "shifted") return reload.promise;
				return json({
					runs: [{ ...completed, automationId: paused.id, id: "inserted", scheduledFor: "2026-08-26T03:30:00Z" }],
					nextCursor: "shifted",
				});
			}
			return json({ runs: [{ ...completed, automationId: paused.id }] });
		}
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "demo" } });
		return json({ automation: paused });
	});
	onSession.mockImplementation((projectId, sessionId, hostId) => router.navigate(sessionNavigateTarget(projectId, sessionId, hostId)));
	await screen.findByText("2 automations");
	await user.type(screen.getByRole("searchbox"), "wee");
	await user.click(screen.getByRole("button", { name: "Paused" }));
	screen.getByRole("region", { name: "Automation list" }).parentElement!.scrollTop = 275;
	await user.click(row(/Weekly/));
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: "Completed" }));
	await user.click(await screen.findByText("Load older runs"));
	const run = await screen.findByRole("button", { name: /Session ended/ });
	run.closest<HTMLElement>(".overflow-y-auto")!.scrollTop = 385;
	await user.click(run);
	const open = await screen.findByText("Open linked session");
	if (evict) vi.useFakeTimers();
	await act(async () => { fireEvent.click(open); });
	if (evict) {
		await act(async () => { await vi.advanceTimersByTimeAsync(6 * 60_000); });
		vi.useRealTimers();
		expect(cache.getQueryCache().findAll({ queryKey: ["automations"] })).toHaveLength(0);
	}
	await screen.findByText("Linked transcript");
	expect(router.history.location.pathname).toBe("/host/a/project/demo/session/worker");
	returning = true;
	const reveal = vi.spyOn(Element.prototype, "scrollIntoView");
	await act(async () => { router.history.back(); });
	if (evict) {
		await screen.findByRole("tab", { name: "Runs", selected: true });
		await waitFor(() => expect(calls).toContainEqual(expect.stringContaining("cursor=shifted")));
		reload.resolve(json(scenario === "missing" ? {
			runs: [{ ...completed, automationId: paused.id, id: "past", scheduledFor: "2026-08-24T03:30:00Z" }],
			nextCursor: "past-target",
		} : { runs: [{ ...completed, automationId: paused.id }] }));
	}
	if (scenario === "missing") {
		await waitFor(() => expect(screen.getByLabelText("Back to automations")).toHaveFocus());
		expect(calls.some(call => call.includes("cursor=past-target"))).toBe(false);
		return;
	}
	await waitFor(() => expect(screen.getByRole("button", { name: /25 Aug.*Session ended/ })).toHaveFocus());
	if (evict) expect(reveal.mock.contexts).toContain(document.activeElement);
	expect(document.activeElement?.closest(".overflow-y-auto")?.scrollTop).toBe(385);
	expect(screen.getByRole("button", { name: "Completed" })).toHaveAttribute("aria-pressed", "true");
	back();
	await waitFor(() => expect(row(/Weekly/)).toHaveFocus());
	expect(screen.getByRole("region", { name: "Automation list" }).parentElement!.scrollTop).toBe(275);
	expect(screen.getByRole("button", { name: "Paused" })).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByRole("searchbox")).toHaveValue("wee");
});

it("keeps cached results when disconnected and rejects a late response from the old proxy", async () => {
	const late = Promise.withResolvers<Response>();
	const { user, disconnect, calls } = await setup(url => url.pathname === path ? json({ automations: [morning] }) : late.promise);
	await screen.findByText("1 automation");
	await user.click(row(/Morning/));
	await waitFor(() => expect(calls.length).toBe(2));
	await disconnect();
	await act(async () => { late.resolve(json({ automation: { ...morning, prompt: "Stale reply" } })); });
	expect(await screen.findByText(/Host offline.*last known/)).toBeVisible();
	expect(screen.getByText("Review")).toBeVisible();
	expect(screen.queryByText("Stale reply")).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	expect(screen.getByText("Reconnect to see run history.")).toBeVisible();
	back();
	expect(row(/Morning/)).toBeVisible();
	await user.click(row(/Morning/));
	expect(screen.getByText("Review")).toBeVisible();
	expect(calls.length).toBe(2);
});

it("distinguishes first load, unsupported hosts, request failures and empty results", async () => {
	const first = Promise.withResolvers<Response>();
	let count = 0;
	const { user } = await setup(() => [first.promise, json({ message: "Read failed" }, 500), json({ automations: [] })][count++]);
	expect(await screen.findByText("Loading automations…")).toBeVisible();
	first.resolve(json({ code: "NOT_IMPLEMENTED" }, 501));
	expect(await screen.findByText("Automations unavailable")).toBeVisible();
	expect(screen.queryByText("No automations yet")).toBeNull();
	await user.click(screen.getByText("Try again"));
	expect(await screen.findByText("Read failed")).toBeVisible();
	await user.click(screen.getByText("Try again"));
	expect(await screen.findByText("No automations yet")).toBeVisible();
});

it("labels stale reads, shows only recorded times and rejects a session from another project", async () => {
	const item = {
		...morning, nextRunAt: "0001-01-01T00:00:00Z",
		latestRun: { ...completed, startedAt: null, finishedAt: "not-a-date" },
	};
	let failed = false;
	const { user } = await setup(url => {
		if (url.pathname === path) return json({ automations: [item] });
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "other" } });
		return failed ? json({ message: "Refresh failed" }, 500) : json({ automation: item });
	});
	await screen.findByText("1 automation");
	await user.click(row(/Morning/));
	expect(await screen.findByText("Time unavailable")).toBeVisible();
	await waitFor(() => expect(cache.isFetching()).toBe(0));
	failed = true;
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a", "https://a.test", connectionRevisionForHost("a"), item.id] }); });
	expect(await screen.findByRole("alert")).toHaveTextContent(/Refresh failed.*last known/);
	expect(screen.getByText("Review")).toBeVisible();
	await user.click(screen.getByRole("button", { name: /Session ended/ }));
	expect(await screen.findByText(/no longer available on this host/)).toBeVisible();
	expect(screen.queryByText("Open linked session")).toBeNull();
	expect(screen.getByRole("dialog")).not.toHaveTextContent(/Started |Ended |Invalid Date|1970|0001/);
});

it("retains rejection across failed probes while the automation route is unmounted", async () => {
	const host = { hostId: "test", label: "Test", url: "https://test.example" };
	vi.spyOn(aoBridge.remotes, "list").mockResolvedValue([host]);
	const connect = vi.spyOn(aoBridge.remotes, "connect").mockResolvedValue({ ...host, base: host.url });
	vi.spyOn(aoBridge.remotes, "disconnect").mockResolvedValue(undefined);
	const { result } = renderHook(useHosts);
	await waitFor(() => expect(result.current.hosts[0]?.status).toBe("connected"));
	const revision = result.current.hosts[0].revision!;
	for (const error of ["unauthorized", "timeout"]) {
		connect.mockRejectedValueOnce(new Error(error));
		await act(async () => { await result.current.refresh(); });
		expect(result.current.hosts[0]).toMatchObject({ status: "offline", revision, failureReason: "unauthorized" });
	}
	await act(async () => { await result.current.refresh(); });
	expect(result.current.hosts[0].failureReason).toBeUndefined();
	expect(result.current.hosts[0].revision).toBeGreaterThan(revision);
});

it("hides cached schedules, instructions and the open run when the host rejects the device", async () => {
	const { user, disconnect } = await setup(url => {
		if (url.pathname === path) return json({ automations: [paused, morning] });
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "demo" } });
		return json({ automation: paused });
	});
	await screen.findByText("2 automations");
	await user.click(row(/Weekly/));
	await user.click(await screen.findByRole("button", { name: /Session ended/ }));
	await screen.findByText("Open linked session");
	await disconnect("unauthorized");
	expect(screen.getByText(/Password rejected/)).toBeVisible();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByText("Review")).toBeNull();
	expect(screen.queryByText("Morning")).toBeNull();
	expect(screen.queryByText(/Session ended/)).toBeNull();
	await disconnect();
	expect(screen.queryByText("Review")).toBeNull();
	await act(async () => { await router.navigate({ to: "/host/$hostId/automations", params: { hostId: "b" } }); });
	await screen.findByText("2 automations");
	await act(async () => { await router.navigate({ to: "/host/$hostId/automations", params: { hostId: "a" } }); });
	expect(screen.getByText(/Password rejected/)).toBeVisible();
	expect(screen.queryByText("Morning")).toBeNull();
});

it.each(["list", "detail", "runs"])("blocks the connection after a 401 from the %s reader until a successful reconnect", async reader => {
	let rejected = false;
	const { user, disconnect, reconnect } = await setup(url => {
		const source = url.pathname === path ? "list" : url.pathname.endsWith("/runs") ? "runs" : "detail";
		if (rejected && reader === source) return json({ code: "DEVICE_REVOKED", message: "Revoked" }, 401);
		if (source === "list") return json({ automations: [paused, morning] });
		if (source === "runs") return json({ runs: [{ ...completed, automationId: paused.id }] });
		return json({ automation: paused });
	});
	await screen.findByText("2 automations");
	await user.click(row(/Weekly/));
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await screen.findByText(/Session ended/);
	rejected = true;
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	expect(await screen.findByText(/Password rejected/)).toBeVisible();
	expect(screen.queryByText("Review")).toBeNull();
	expect(screen.queryByText(/Session ended/)).toBeNull();
	await disconnect();
	expect(screen.queryByText("Morning")).toBeNull();
	rejected = false;
	await reconnect();
	expect(await screen.findByText(/Session ended/)).toBeVisible();
});

it("closes the Overview dialog when a newer run replaces the selected occurrence", async () => {
	let latestRun = completed;
	const { user, calls } = await setup(url => {
		if (url.pathname === path) return json({ automations: [paused] });
		if (url.pathname.startsWith("/api/v1/sessions/")) return json({ session: { id: url.pathname.split("/").pop(), projectId: "demo" } });
		return json({ automation: { ...paused, latestRun } });
	});
	await screen.findByText("1 automation");
	await user.click(row(/Weekly/));
	await user.click(await screen.findByRole("button", { name: /Session ended/ }));
	await screen.findByText("Open linked session");
	latestRun = { ...completed, id: "run-2", sessionId: "second", status: "running" };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	await screen.findAllByText("Running");
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls.some(call => call.endsWith("/second"))).toBe(false);
	await user.click(screen.getByText("Running"));
	expect(await screen.findByText("Open linked session")).toBeVisible();
	expect(screen.getByRole("dialog")).toHaveAccessibleName("Run run-2");
});

it("explains why a verified terminated session in an archived project cannot open", async () => {
	const item = { ...paused, projectId: "archived" };
	const { user, onSession } = await setup(url => {
		if (url.pathname === path) return json({ automations: [item] });
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "archived", isTerminated: true } });
		if (url.pathname === "/api/v1/projects/archived") return json({ projects: [{ id: "archived" }] });
		return json({ automation: item });
	});
	await screen.findByText("1 automation");
	await user.click(row(/Weekly/));
	await user.click(await screen.findByRole("button", { name: /Session ended/ }));
	expect(await screen.findByText(/Restore the archived project/)).toBeVisible();
	expect(screen.queryByText("Open linked session")).toBeNull();
	expect(screen.getByRole("dialog")).toHaveTextContent("Session ended");
	expect(onSession).not.toHaveBeenCalled();
});
