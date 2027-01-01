import { localExpiry } from "../../../../packages/product-ui/src/schedule-drafts";
import { ScheduleContext } from "../../../../packages/product-ui/src/ScheduleContext";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectHost, connectedHosts, connectionRevisionForHost, disconnectHost } from "../../renderer/lib/host-clients";
import { toggleModelFavorite } from "../../renderer/lib/model-favorites";
import { sessionNavigateTarget } from "../../renderer/lib/navigate-to-session";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { ShellProvider } from "../../renderer/lib/shell-context";
import type { Entry, Sample, Trigger } from "./automation-events";
import type { Automation, Capabilities, Run, RunDetail, Version } from "./automation-queries";
import { policies } from "./automation-draft";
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

async function setup(read: (url: URL, request: Request) => Response | Promise<Response>, capabilities?: (url: URL) => Response | Promise<Response>) {
	const calls: string[] = [];
	vi.stubGlobal("fetch", async (input: Request | string) => {
		const request = typeof input === "string" ? new Request(input) : input;
		calls.push(request.method + " " + request.url);
		const url = new URL(request.url);
		if (url.pathname === path + "/capabilities") return capabilities?.(url) ?? json({ code: "NOT_IMPLEMENTED" }, 404);
		if (url.pathname === "/api/v1/agents/readiness") return json({ agents: ["deepseek-harness", "codex", "claude-code"].map(id => ({
			id, label: id === "codex" ? "Codex" : id === "claude-code" ? "Claude Code" : "DeepSeek", installation: { state: "installed" }, authentication: { state: "authorized" }, effectiveReadiness: "ready",
		})) });
		if (url.pathname === "/api/v1/agents/chat/unavailable") return json({ agents: [] });
		if (url.pathname === "/api/v1/settings") return json({});
		return read(url, request);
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
	expect(new URL(calls[2].slice(4)).searchParams.get("cursor")).toBe("a+/=");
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
		"GET https://a.test/api/v1/automations/capabilities",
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
	await waitFor(() => expect(calls.length).toBe(3));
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
	expect(calls.length).toBe(3);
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

const codex = { harness: "codex", approvalModes: ["default", "accept-edits", "auto"], memoryStatus: "available", memoryScope: "host" };
const deepseek = { harness: "deepseek-harness", approvalModes: ["auto"], memoryStatus: "unconfigured" };
const capabilities: Capabilities = {
	standalone: true, worktree: true, preview: true, conditionalUpdates: true, agents: [deepseek],
	kinds: ["worker"], maxPreviewCount: 16, minimumIntervalSeconds: 60, timezoneFormat: "IANA",
	rruleInterval: true, rruleFrequencies: ["MINUTELY", "DAILY", "WEEKLY"], versions: true, runDetail: true, finiteRules: false,
	cron: { minute: "fixed", hour: "fixed", dayOfMonth: "*", month: "*", weekday: ["*", "number", "list", "range"], weekdayMin: 0, weekdayMax: 7 },
};
const standalone: Automation = {
	...morning, target: "standalone", projectId: "", approvalMode: "auto", harness: deepseek.harness,
	model: "demo", effort: "medium", timezone: "UTC", rrule: "DTSTART:20260825T090000Z\nRRULE:FREQ=DAILY;BYHOUR=9;BYMINUTE=0;BYSECOND=0",
};
const preview = {
	rrule: standalone.rrule, timezone: "UTC", anchor: "2026-08-25T09:00:00Z",
	nextRuns: Array.from({ length: 7 }, (_, i) => `2026-09-0${i + 1}T09:00:00Z`),
};
const button = (name: string) => screen.getByRole("button", { name });
const input = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

async function authoring(initial?: Automation, caps = capabilities, events?: (url: URL, request: Request) => Response | Promise<Response> | undefined) {
	const versions: Version[] = [];
	const writes: Record<string, unknown>[] = [];
	const previews: Record<string, unknown>[] = [];
	const server = {
		item: initial, caps,
		lanes: [{ id: "maintenance", name: "Maintenance", projectId: "demo", paused: true }],
		projectCaps: undefined as Capabilities | undefined,
		workerConfig: {} as { model?: string; effort?: string; permissions?: string },
		capabilitiesPending: undefined as Promise<void> | undefined,
		accounts: vi.fn(() => json({ accounts: [] })),
		models: vi.fn(async (agentId: string) => json({ agentId, models: [
			{ id: "demo", label: "Demo", isDefault: true, efforts: ["medium", "high"], defaultEffort: "medium" },
			{ id: "small", label: "Small" },
		] })),
		preview: vi.fn(async (body: Record<string, unknown>) => json(body.target === "worktree" ?
			{ ...preview, repositories: [{ remote: "origin", branch: "main", name: "__root__", relativePath: "." }] } : preview)),
		save: vi.fn(async (body: Record<string, unknown>) => {
			server.item = { ...(server.item ?? standalone), ...body, ...(body.revokeDraftGrant === true && { draftGrant: undefined }), ...((body.trigger as Trigger)?.kind === "event" && { rrule: "", timezone: "", nextRunAt: "0001-01-01T00:00:00Z" }), ...(body.target === "standalone" && { projectId: "" }), revision: (server.item?.revision ?? 0) + 1 };
			versions.unshift({ ...server.item, automationId: server.item.id, savedAt: server.item.updatedAt });
			return json({ automation: server.item });
		}),
	};
	const actions = await setup(async (url, request) => {
		expect(url.host).toBe("a.test");
		const response = events?.(url, request);
		if (response) return response;
		if (url.pathname === "/api/v1/agents/accounts") return server.accounts();
		if (url.pathname === "/api/v1/projects/demo/work-queue") return json({ queue: { projectId: "demo" }, lanes: server.lanes });
		if (url.pathname === "/api/v1/projects/demo/task-launch") return json({ defaults: {
			projectId: "demo", worker: url.searchParams.get("worker"), config: server.workerConfig,
		} });
		if (url.pathname.endsWith("/models")) return server.models(url.pathname.split("/")[4]);
		if (url.pathname.endsWith("/preview")) {
			const body = await request.json();
			previews.push(body);
			return server.preview(body);
		}
		if (request.method !== "GET") {
			expect(request.method).toBe(server.item ? "PATCH" : "POST");
			expect(url.pathname).toBe(path + (server.item ? "/" + server.item.id : ""));
			const body = await request.json();
			writes.push(body);
			return server.save(body);
		}
		if (url.pathname === path) return json({ automations: server.item ? [server.item] : [] });
		if (url.pathname.endsWith("/versions")) return json({ versions });
		if (url.pathname.endsWith("/runs/run-1")) return json({
			run: { ...server.item?.latestRun, automationId: server.item?.id },
			settings: versions.find(version => version.revision === server.item?.latestRun?.revision),
		});
		if (url.pathname.endsWith("/runs")) return json({ runs: server.item?.latestRun ? [{ ...server.item.latestRun, automationId: server.item.id }] : [] });
		return json({ automation: server.item });
	}, async url => { await server.capabilitiesPending; return json(url.searchParams.has("projectId") ? server.projectCaps ?? server.caps : server.caps); });
	await screen.findByText(initial ? "1 automation" : "No automations yet");
	if (initial) await actions.user.click(row(/Morning/));
	return { ...actions, server, writes, previews };
}

it("creates paused, enables and edits future runs while retaining held history and the original anchor", async () => {
	const { user, writes, previews, server } = await authoring();
	await user.click(button("New automation"));
	expect(screen.getByLabelText("Name")).toHaveFocus();
	expect(button("Create automation")).toBeDisabled();
	input("Name", "Digest");
	input("Instructions", "Write a summary");
	await user.click(screen.getByRole("switch", { name: "Keep paused" }));
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Write a summary");
	back();
	await screen.findByLabelText("Week from next occurrence");
	expect(screen.getByRole("complementary").querySelectorAll("time")).toHaveLength(3);
	expect(previews[0]).toMatchObject({ target: "standalone", approvalMode: "auto", count: 7, rrule: expect.stringMatching(/^FREQ=WEEKLY/) });
	await user.click(button("Create automation"));
	await screen.findByText("No upcoming runs");
	expect(writes[0]).toEqual({ target: "standalone", kind: "worker", displayName: "Digest", prompt: "Write a summary",
		enabled: false, accountId: "", harness: "deepseek-harness", model: "demo", effort: "medium", approvalMode: "auto", useMemories: false, memoryScope: "", timezone: "UTC",
		rrule: preview.rrule, requestId: expect.any(String) });
	await user.click(button("Resume"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Released scheduled runs can start immediately");
	const resume = within(screen.getByRole("dialog")).getByRole("button", { name: "Resume" });
	await waitFor(() => expect(resume).toBeEnabled());
	await user.click(resume);
	await screen.findByText("Next run");
	expect(writes[1]).toEqual({ enabled: true, expectedRevision: 1, requestId: expect.any(String) });
	server.item = { ...server.item!, latestRun: { ...completed, revision: 2 }, rrule: "DTSTART:20260825T090000Z\nRRULE:FREQ=YEARLY;BYMONTH=4;BYDAY=TU" };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	await screen.findByText(/Session ended · v2/);
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	expect(await screen.findByRole("button", { name: /Version 2.*Current/ })).toBeVisible();
	await user.click(button("Edit"));
	expect(screen.getByLabelText("RRULE")).toHaveValue(server.item.rrule);
	input("Instructions", "New instructions");
	await screen.findByText("Instructions updated");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).not.toHaveProperty("rrule");
	await user.click(button("Save changes"));
	await screen.findByText("New instructions");
	expect(writes[2]).toEqual({ prompt: "New instructions", expectedRevision: 2, requestId: expect.any(String) });
	await user.click(await screen.findByRole("button", { name: /Version 3.*Current/ }));
	const comparison = within(screen.getByRole("dialog"));
	expect(comparison.getByText("Write a summary")).toBeVisible();
	expect(comparison.getByText("New instructions")).toBeVisible();
	back();
	await user.click(screen.getByRole("tab", { name: "Overview" }));
	await user.click(await screen.findByText(/Session ended · v2/));
	await user.click(await screen.findByText("Exact settings · v2"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Write a summary");
	expect(screen.getByRole("dialog")).not.toHaveTextContent("New instructions");
	back();
	await user.click(button("Back to overview"));
	server.item = { ...server.item!, latestRun: { ...completed, revision: 2, held: true, status: "pending" } };
	await user.click(button("Pause"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Queued manual runs and retries can still start");
	await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Pause" }));
	await screen.findByText("Runs held");
	expect(writes[3]).toEqual({ enabled: false, expectedRevision: 3, requestId: expect.any(String) });
	expect(new Set(writes.map(w => w.requestId)).size).toBe(4);
});

it.each(["Save changes", "Check save"])("rebases only local edits after a revision conflict on %s", async action => {
	const { user, writes, server } = await authoring(standalone);
	await user.click(await screen.findByText("Edit"));
	input("Instructions", "My text");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	if (action === "Check save") {
		server.save.mockRejectedValueOnce(new TypeError("connection lost"));
		await user.click(button("Save changes"));
		await screen.findByText(/Save unconfirmed/);
		expect(screen.getByLabelText("Instructions")).toBeDisabled();
	}
	server.item = { ...standalone, displayName: "Changed name", prompt: "Other text", revision: 4 };
	server.save.mockResolvedValueOnce(json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409));
	await user.click(button(action));
	const dialog = within(await screen.findByRole("dialog"));
	if (action === "Check save") expect(writes[1]).toEqual(writes[0]);
	await dialog.findByText("Other text");
	expect(dialog.getByText("My text")).toBeVisible();
	await user.click(dialog.getByText("Keep editing"));
	expect(screen.getByLabelText("Instructions")).toBeEnabled();
	expect(screen.getByLabelText("Instructions")).toHaveValue("My text");
	expect(button("Save changes")).toBeDisabled();
	await user.click(button("Compare"));
	await user.click(button("Apply my edits to latest"));
	expect(screen.getByLabelText("Name")).toHaveValue("Changed name");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(writes).toHaveLength(action === "Check save" ? 2 : 1);
	await user.click(button("Save changes"));
	await screen.findByText("My text");
	expect(writes.at(-1)).toEqual({ prompt: "My text", expectedRevision: 4, requestId: expect.any(String) });
	expect(writes.at(-1)?.requestId).not.toBe(writes[0].requestId);
});

it("withholds stale and invalid previews, validates prompt bytes and asks before discarding", async () => {
	const { user, previews, server, writes } = await authoring();
	const late = Promise.withResolvers<Response>();
	server.preview.mockImplementationOnce(() => late.promise);
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Text");
	await waitFor(() => expect(previews).toHaveLength(1));
	await user.click(button("Repeat"));
	await user.click(await screen.findByRole("menuitem", { name: "Cron" }));
	input("Five-field cron", "5 10 * * 1");
	await screen.findByText("Edit equivalent RRULE");
	await act(async () => late.resolve(json({ ...preview, nextRuns: ["2030-01-02T10:00:00Z"] })));
	expect(screen.queryByText(/2030/)).toBeNull();
	expect(previews.at(-1)).toMatchObject({ cron: "5 10 * * 1" });
	server.preview.mockResolvedValueOnce(json({ message: "Fixed minute required", code: "INVALID_AUTOMATION_SCHEDULE" }, 400));
	input("Five-field cron", "*/5 * * * *");
	expect(button("Create automation")).toBeDisabled();
	expect(screen.queryByText("Edit equivalent RRULE")).toBeNull();
	await screen.findByText("Fixed minute required");
	expect(screen.getByRole("complementary").querySelector("time")).toBeNull();
	await user.click(button("Switch to interval"));
	input("Minutes", "0");
	expect(await screen.findByText(/whole number/)).toBeVisible();
	input("Minutes", "45");
	input("Instructions", "🙂".repeat(1025));
	await screen.findByText(/4100/);
	await waitFor(() => expect(previews.at(-1)).toMatchObject({ rrule: "FREQ=MINUTELY;INTERVAL=45" }));
	expect(button("Create automation")).toBeDisabled();
	back();
	await screen.findByText("Discard changes?");
	back();
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	expect(screen.getByLabelText("Minutes")).toHaveValue(45);
	await user.click(button("Cancel"));
	await user.click(button("Discard edits"));
	await waitFor(() => expect(button("New automation")).toHaveFocus());
	expect(writes).toHaveLength(0);
});

it("keeps missing policies explicit and preserves offline edits until the policy is available", async () => {
	const { user, server, disconnect, reconnect, writes } = await authoring({ ...standalone, approvalMode: "bypass-permissions", enabled: false });
	await screen.findByText(/saved approval policy is unavailable/);
	expect(button("Resume")).toBeDisabled();
	await user.click(button("Edit"));
	input("Instructions", "My draft");
	expect(button("Save changes")).toBeDisabled();
	await disconnect();
	expect(await screen.findByText(/Host offline/)).toBeVisible();
	expect(screen.getByLabelText("Instructions")).toHaveValue("My draft");
	expect(button("Save changes")).toBeDisabled();
	server.caps = { ...capabilities, agents: [{ ...deepseek, approvalModes: ["bypass-permissions"] }] };
	await reconnect();
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(screen.getByLabelText("Instructions")).toHaveValue("My draft");
	expect(writes).toHaveLength(0);
});

it("locks during save and recovers an uncertain create only with the identical request", async () => {
	const { user, writes, server } = await authoring();
	const late = Promise.withResolvers<Response>();
	server.save.mockImplementationOnce(() => late.promise)
		.mockResolvedValueOnce(json({ message: "Too many requests" }, 429));
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Text");
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.dblClick(button("Create automation"));
	expect(button("Saving…")).toBeDisabled();
	expect(screen.getByLabelText("Instructions")).toBeDisabled();
	back();
	expect(writes).toHaveLength(1);
	await act(async () => late.reject(new TypeError("connection lost")));
	await screen.findByText(/Save unconfirmed/);
	expect(screen.getByLabelText("Name")).toBeDisabled();
	expect(writes).toHaveLength(1);
	await user.click(button("Check save"));
	await screen.findByText(/Too many requests/);
	expect(screen.getByText(/Save unconfirmed/)).toBeVisible();
	expect(screen.getByLabelText("Instructions")).toBeDisabled();
	await user.click(button("Check save"));
	await screen.findByText("Next run");
	expect(writes).toEqual([writes[0], writes[0], writes[0]]);
});

it("respects capability limits and still allows a pause without a usable credential", async () => {
	const { server, user, writes, previews } = await authoring(standalone);
	server.caps = { ...capabilities, conditionalUpdates: false };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	await waitFor(() => expect(button("Edit")).toBeDisabled());
	expect(button("New automation")).toBeDisabled();
	expect(button("Pause")).toBeDisabled();
	server.caps = { ...capabilities, agents: [] };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	await screen.findByText("Host harness settings");
	expect(button("New automation")).toBeDisabled();
	const before = previews.length;
	await user.click(button("Pause"));
	await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Pause" }));
	await screen.findByText("No upcoming runs");
	expect(previews).toHaveLength(before);
	expect(button("Resume")).toBeDisabled();
	expect(writes[0]).toEqual({ expectedRevision: 1, enabled: false, requestId: expect.any(String) });
});

it("previews selected days and sends zone-only edits without replacing the stored rule", async () => {
	const { user, previews, writes, server } = await authoring(standalone);
	const moved = "DTSTART;TZID=Australia/Brisbane:20260825T090000\nRRULE:";
	server.preview.mockImplementation(async body => json({
		...preview, timezone: body.timezone ?? "UTC",
		rrule: body.rrule ?? (body.timezone ? moved + "FREQ=DAILY;BYHOUR=9;BYMINUTE=0;BYSECOND=0" : standalone.rrule),
	}));
	await user.click(await screen.findByText("Edit"));
	await user.click(button("Repeat"));
	await user.click(await screen.findByRole("menuitem", { name: "Selected days" }));
	await user.click(button("Monday"));
	input("At", "10:15");
	input("Time zone", "Australia/Brisbane");
	await waitFor(() => expect(previews.at(-1)).toMatchObject({
		automationId: standalone.id, timezone: "Australia/Brisbane",
		rrule: moved + "FREQ=WEEKLY;BYDAY=TU,WE,TH,FR;BYHOUR=10;BYMINUTE=15;BYSECOND=0",
	}));
	await user.click(button("Repeat"));
	await user.click(await screen.findByRole("menuitem", { name: "Daily" }));
	input("At", "09:00");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).not.toHaveProperty("rrule");
	await user.click(button("Save changes"));
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, timezone: "Australia/Brisbane" });
});

it("guards navigation to another host and restores focus after explicit discard", async () => {
	const { user, writes } = await authoring(standalone);
	await user.click(await screen.findByText("Edit"));
	input("Instructions", "Keep me");
	act(() => { void router.navigate({ to: "/host/$hostId/automations", params: { hostId: "b" } }); });
	await screen.findByText("Discard changes?");
	await user.click(button("Keep editing"));
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	expect(router.state.location.pathname).toBe("/host/a/automations");
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep me");
	back();
	await user.click(button("Discard edits"));
	await waitFor(() => expect(button("Edit")).toHaveFocus());
	expect(writes).toHaveLength(0);
});

it("leaves a concurrent schedule change intact when Advanced RRULE was only opened for inspection", async () => {
	const { user, writes, server } = await authoring(standalone);
	await user.click(await screen.findByText("Edit"));
	await user.click(button("Repeat"));
	await user.click(await screen.findByRole("menuitem", { name: "Advanced RRULE" }));
	expect(screen.getByLabelText("RRULE")).toHaveValue(standalone.rrule);
	expect(screen.getByText("No changes yet")).toBeVisible();
	input("Instructions", "Only my instructions");
	server.save.mockImplementationOnce(async () => {
		server.item = { ...standalone, revision: 2, rrule: standalone.rrule.replace("BYHOUR=9", "BYHOUR=11") };
		return json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409);
	});
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText(/Current on host · v2/);
	await user.click(button("Apply my edits to latest"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Only my instructions");
	expect(writes).toEqual([1, 2].map(expectedRevision => ({
		expectedRevision, requestId: expect.any(String), prompt: "Only my instructions",
	})));
	expect(server.item?.rrule).toContain("BYHOUR=11");
});

it("preserves a future DTSTART when editing a daily preset time", async () => {
	const rrule = standalone.rrule.replace("20260825", "20990401");
	const { user, writes, previews, server } = await authoring({ ...standalone, rrule });
	const replacement = rrule.replace("BYHOUR=9", "BYHOUR=10");
	server.preview.mockImplementation(async body => json({
		...preview, rrule: body.rrule ?? rrule, anchor: "2099-04-01T09:00:00Z",
		nextRuns: ["2099-04-01T10:00:00Z", "2099-04-02T10:00:00Z", "2099-04-03T10:00:00Z"],
	}));
	await user.click(await screen.findByText("Edit"));
	input("At", "10:00");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)?.rrule).toBe(replacement);
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ expectedRevision: 1, requestId: expect.any(String), rrule: replacement });
});

const saved: Version = {
	...standalone, automationId: standalone.id, savedAt: standalone.createdAt, prompt: "Original task", model: "original-model",
};
const edited = { ...standalone, enabled: false, revision: 2, prompt: "Today's prompt", effort: "high" };
const finished: RunDetail = {
	run: {
		...completed, automationId: standalone.id, revision: 1, attemptCount: 2, stage: "completed",
		startedAt: "2026-08-25T03:31:00Z", finishedAt: "2026-08-25T03:33:00Z",
		createdAt: completed.scheduledFor, updatedAt: "2026-08-25T03:33:00Z",
	},
	brief: '{"task":"Original task","trigger":{"runId":"run-1"}}',
	settings: saved,
	turn: {
		id: completed.id, turnId: "assigned-1", effectiveApprovalMode: "auto", sessionId: "worker", outcome: "completed", truncated: false, artifacts: [],
		startedAt: "2026-08-25T03:31:00Z", finishedAt: "2026-08-25T03:32:00Z",
		answer: "## Three findings\n\nReviewed **ten** articles.",
	},
};
const failed: RunDetail = {
	settings: saved,
	run: {
		...finished.run, id: "blocked", status: "failed", stage: "spawn", sessionId: undefined, startedAt: undefined,
		errorMessage: "Invalid account diagnostic",
	},
};
const cancelled: RunDetail = {
	settings: saved,
	run: { ...finished.run, id: "stopped", status: "failed", stage: "turn" },
	turn: { ...finished.turn!, id: "stopped", outcome: "cancelled", answer: undefined },
};
const legacy: RunDetail = {
	run: { ...finished.run, id: "old", revision: null, stage: undefined },
};

async function historyPage(records: RunDetail[], extra?: (url: URL) => Response | Promise<Response> | undefined, caps = capabilities) {
	const actions = await setup(url => {
		if (url.pathname.endsWith("/models")) return json({ agentId: deepseek.harness, models: [{ id: "demo", label: "Demo", efforts: ["medium", "high"] }] });
		const response = extra?.(url);
		if (response) return response;
		if (url.pathname === path) return json({ automations: [edited] });
		if (url.pathname === path + "/" + edited.id) return json({ automation: edited });
		if (url.pathname.endsWith("/runs")) return json({ runs: records.map(detail => detail.run) });
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", isTerminated: true } });
		const detail = records.find(d => url.pathname.endsWith("/runs/" + d.run.id));
		return detail ? json(detail) : json({ code: "NOT_IMPLEMENTED" }, 404);
	}, () => json(caps));
	await screen.findByText("1 automation");
	await actions.user.click(row(/Morning/));
	await screen.findByText(edited.prompt);
	return actions;
}

it("compares paged versions after an edit and keeps the original brief, schedule and agent on the run", async () => {
	const { user, calls } = await historyPage([finished], url => {
		if (url.pathname.endsWith("/versions")) return json(url.searchParams.has("cursor")
			? { versions: [saved] } : { versions: [{ ...saved, ...edited }], nextCursor: "earlier" });
		return undefined;
	}, { ...capabilities, conditionalUpdates: false });
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	await user.click(await screen.findByText("Load older versions"));
	await user.click(await screen.findByText(/Model, Reasoning effort, Instructions/));
	const comparison = within(await screen.findByRole("dialog"));
	expect(comparison.getByText("medium → high")).toBeVisible();
	expect(comparison.getByText("Original task")).toBeVisible();
	expect(comparison.getByText(edited.prompt)).toBeVisible();
	back();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	expect(await screen.findByText("Attempts · 2")).toBeVisible();
	expect(screen.getByText(/original-model/)).toBeVisible();
	expect(screen.getByText(/Scheduled · .*3:30:00/)).toBeVisible();
	expect(screen.getByText(/Start time · .*3:31:00/)).toBeVisible();
	expect(screen.getByText(/Finished · .*3:33:00/)).toBeVisible();
	const before = calls.length;
	await user.click(button("Exact settings · v1"));
	await user.click(screen.getByText("Frozen brief and trigger"));
	expect(screen.getByText(finished.brief!)).toBeVisible();
	expect(screen.queryByText(edited.prompt)).toBeNull();
	expect(calls.slice(before).every(call => call.endsWith("/worker"))).toBe(true);
	back();
	await waitFor(() => expect(button("Exact settings · v1")).toHaveFocus());
	back();
	await waitFor(() => expect(screen.getByRole("button", { name: /Three findings/ })).toHaveFocus());
});

it("finds the last finished answer past queued and running work and renders only registered, still present artifacts", async () => {
	const pending = { ...finished.run, status: "pending", id: "pending", sessionId: undefined };
	const current = { ...finished.run, status: "running", id: "live", stage: undefined };
	const file = { path: "report.md", id: "file-1" };
	const missing = { path: "gone.md", id: "file-2" };
	const record = { ...finished, turn: { ...finished.turn!, artifacts: [file, missing], truncated: true,
		answer: finished.turn!.answer + "\n\n[phantom](ao://sessions/demo/worker/artifacts/phantom.md)" } };
	const previewUrl = vi.spyOn(aoBridge.remotes, "previewUrl").mockResolvedValue("https://a.test/report.md");
	const { user, calls } = await historyPage([record], url => {
		if (url.pathname.endsWith("/runs") && !url.searchParams.has("cursor")) return json({ runs: [pending, current], nextCursor: "next" });
		if (url.pathname === "/report.md") return new Response("## Original file contents");
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", artifactFiles: [
			{ ...file, name: file.path, kind: "markdown", rawUrl: "http://host/report.md" },
			{ ...missing, id: "replacement", rawUrl: "http://host/gone.md" },
		] } });
		return undefined;
	});
	expect(await screen.findByRole("heading", { name: "Three findings" })).toBeVisible();
	expect(screen.getByText("ten").tagName).toBe("STRONG");
	expect(screen.getByText("1 queued")).toBeVisible();
	expect(screen.getByRole("button", { name: /Running/ })).toBeVisible();
	expect(screen.getByText(/only part of this answer/)).toBeVisible();
	expect(await screen.findByText(/gone.md is unavailable/)).toBeVisible();
	expect(screen.queryByRole("link", { name: "phantom" })).toBeNull();
	expect(screen.queryByRole("button", { name: "gone.md" })).toBeNull();
	const link = await screen.findByRole("button", { name: file.path });
	expect(previewUrl).toHaveBeenCalledExactlyOnceWith("a", "worker", "http://host/report.md");
	expect(calls.every(call => call.startsWith("GET https://a.test/"))).toBe(true);
	await user.click(link);
	expect(await screen.findByRole("dialog", { name: file.path })).toBeVisible();
	const contents = await screen.findByText("Original file contents");
	expect(contents).toBeVisible();
	const reader = within(screen.getByRole("dialog"));
	expect(reader.queryByRole("button", { name: "Add feedback" })).toBeNull();
	vi.spyOn(Range.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(40, 200, 120, 16));
	const range = document.createRange();
	range.selectNodeContents(contents);
	window.getSelection()?.removeAllRanges();
	window.getSelection()?.addRange(range);
	fireEvent.pointerUp(contents);
	await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
	window.getSelection()?.removeAllRanges();
	expect(screen.queryByLabelText("Feedback for report.md · selected text")).toBeNull();
	expect(reader.getByText(/Live file .*Automation revision 1/)).toBeVisible();
	back();
	await waitFor(() => expect(link).toHaveFocus());
});

it("keeps the completed answer and unchanged checkpoint clear after cancellation during compaction", async () => {
	const { user } = await historyPage([{
		...finished,
		settings: { ...saved, continueConversation: true, compactAfterSuccess: true },
		run: { ...finished.run, status: "cancelled", stage: "cancelled", stopRequested: true,
			checkpoint: { generation: 2, name: "cursor.txt", status: "failed", compaction: { status: "failed" } } },
	}]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /· Cancelled/ }));
	expect(await screen.findByText("Assigned turn · completed")).toBeVisible();
	expect(screen.getByText("Three findings")).toBeVisible();
	expect(screen.queryByText(/assigned turn was cancelled/)).toBeNull();
	expect(screen.getByText(/The checkpoint was not updated/)).toBeVisible();
});

it("separates launch failures, cancelled turns and legacy session endings without guessing missing fields", async () => {
	const { user, calls } = await historyPage([failed, cancelled, legacy, finished]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await screen.findByRole("button", { name: /assigned turn was cancelled/ });
	await user.click(button("Failed"));
	expect(screen.queryByText(/assigned turn was cancelled/)).toBeNull();
	await user.click(screen.getByRole("button", { name: /agent did not start/ }));
	expect(await screen.findByText("Launch blocked")).toBeVisible();
	expect(screen.queryByText(/Started|Start time|Effective agent|Succeeded|Open linked session/)).toBeNull();
	expect(screen.getByText("Invalid account diagnostic")).not.toBeVisible();
	await user.click(screen.getByText("Show diagnostics"));
	expect(screen.getByText("Invalid account diagnostic")).toBeVisible();
	back();
	await user.click(button("Cancelled"));
	await user.click(screen.getByRole("button", { name: /assigned turn was cancelled/ }));
	expect(await screen.findByText("Cancelled")).toBeVisible();
	expect(screen.queryByText("Succeeded")).toBeNull();
	back();
	await user.click(button("Completed"));
	await user.click(screen.getByRole("button", { name: /Session ended/ }));
	expect(await screen.findByText(/Original settings and brief unavailable/)).toBeVisible();
	expect(screen.getByText(/task outcome is unavailable/)).toBeVisible();
	expect(screen.queryByText(edited.prompt)).toBeNull();
	expect(screen.queryByText(/original-model|Succeeded/)).toBeNull();
	expect(calls.filter(call => call.endsWith("/" + edited.id))).toHaveLength(1);
	expect(calls.some(call => /preview|versions/.test(call))).toBe(false);
});

it("restores a filtered standalone run after a session visit and a refresh pushes the row onto another page", async () => {
	let shifted = false;
	const { user, onSession } = await historyPage([finished, failed], url => {
		if (shifted && url.pathname.endsWith("/runs") && !url.searchParams.has("cursor")) return json({ runs: [failed.run], nextCursor: "later" });
		return undefined;
	});
	onSession.mockImplementation((projectId, sessionId, hostId) => router.navigate(sessionNavigateTarget(projectId, sessionId, hostId)));
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(button("Succeeded"));
	const run = await screen.findByRole("button", { name: /Three findings/ });
	run.closest<HTMLElement>(".overflow-y-auto")!.scrollTop = 418;
	await user.click(run);
	await user.click(await screen.findByText("Open linked session"));
	await screen.findByText("Linked transcript");
	expect(router.history.location.pathname).toBe("/host/a/session/worker");
	shifted = true;
	await act(async () => { router.history.back(); });
	await waitFor(() => expect(screen.getByRole("button", { name: /Three findings/ })).toHaveFocus());
	expect(button("Succeeded")).toHaveAttribute("aria-pressed", "true");
	expect(document.activeElement?.closest(".overflow-y-auto")?.scrollTop).toBe(418);
});

it("does not request unsupported versions or run details", async () => {
	const { user, calls } = await historyPage([finished], undefined, { ...capabilities, versions: false, runDetail: false });
	expect(screen.queryByRole("tab", { name: "Versions" })).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Session ended/ }));
	expect(await screen.findByText("Open linked session")).toBeVisible();
	expect(calls.some(call => /versions|runs\//.test(call))).toBe(false);
});

it("rejects a different revision and ignores an inspector response after switching hosts", async () => {
	const late = Promise.withResolvers<Response>();
	const { user, calls } = await historyPage([finished, legacy], url => {
		if (url.pathname.endsWith("/runs/run-1")) return json({ ...finished, settings: { ...saved, revision: 2 } });
		if (url.pathname.endsWith("/runs/old")) return late.promise;
		return undefined;
	});
	await screen.findByText(/host returned a different run/);
	expect(screen.queryByText("Three findings")).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click((await screen.findAllByRole("button", { name: /Session ended/ })).at(-1)!);
	await waitFor(() => expect(calls.some(call => call.endsWith("/runs/old"))).toBe(true));
	await act(async () => { await router.navigate({ to: "/host/$hostId/automations", params: { hostId: "b" } }); });
	await screen.findByText("1 automation");
	await act(async () => { late.resolve(json({ ...legacy, brief: "Other host" })); });
	expect(screen.queryByText("Other host")).toBeNull();
	expect(calls.some(call => call.endsWith("/worker"))).toBe(false);
});

it("finds the original Overview row in Runs when another result finishes during inspection", async () => {
	const records = [finished];
	const { user } = await historyPage(records);
	await user.click(await screen.findByText("View run"));
	await screen.findByText("What happened");
	records.unshift(failed);
	back();
	await waitFor(() => expect(screen.getByRole("button", { name: /Three findings/ })).toHaveFocus());
	expect(screen.getByRole("tab", { name: "Runs" })).toHaveAttribute("aria-selected", "true");
});

it("keeps the answers, settings and outcomes of deleted sessions without looking up their former files or owners", async () => {
	const records = [finished, cancelled].map(detail => ({
		...detail, run: { ...detail.run, sessionId: undefined },
		turn: { ...detail.turn!, artifacts: [{ id: "retained", path: "report.md" }] },
	}));
	const { user, calls } = await historyPage(records);
	expect(await screen.findByRole("heading", { name: "Three findings" })).toBeVisible();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(button("Succeeded"));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	expect(await screen.findByText(/original-model/)).toBeVisible();
	expect(screen.getByText(/report.md is unavailable/)).toBeVisible();
	expect(screen.queryByRole("button", { name: "report.md" })).toBeNull();
	expect(screen.queryByText("Open linked session")).toBeNull();
	back();
	await user.click(button("Cancelled"));
	expect(await screen.findByRole("button", { name: /assigned turn was cancelled/ })).toBeVisible();
	expect(calls.some(call => call.includes("/sessions/"))).toBe(false);
});

it("accepts a deleted session between history and detail, but rejects conflicting turn ownership", async () => {
	const { user, calls } = await historyPage([finished, cancelled], url => {
		if (url.pathname.endsWith("/runs/run-1")) return json({ ...finished, run: { ...finished.run, sessionId: undefined } });
		if (url.pathname.endsWith("/runs/stopped")) return json({ ...cancelled, turn: { ...cancelled.turn, sessionId: "other" } });
		return undefined;
	});
	expect(await screen.findByRole("heading", { name: "Three findings" })).toBeVisible();
	await user.click(screen.getByText("View run"));
	expect(await screen.findByText("No linked session recorded.")).toBeVisible();
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /The run failed/ }));
	expect(await screen.findByText(/host returned a different run/)).toBeVisible();
	expect(screen.queryByText(/original-model|assigned turn was cancelled/)).toBeNull();
	expect(calls.some(call => call.includes("/sessions/"))).toBe(false);
});

it("retains history times, attempts and diagnostics when a run detail read fails", async () => {
	const { user } = await historyPage([failed], url =>
		url.pathname.endsWith("/runs/blocked") ? json({ message: "Detail read failed" }, 500) : undefined);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /agent did not start/ }));
	expect(await screen.findByText(/Detail read failed/)).toBeVisible();
	expect(screen.getByText(/Scheduled · .*3:30:00/)).toBeVisible();
	expect(screen.getByText(/Finished · .*3:33:00/)).toBeVisible();
	expect(screen.getByText("Attempts · 2")).toBeVisible();
	expect(screen.getByText("Launch blocked")).toBeVisible();
	await user.click(screen.getByText("Show diagnostics"));
	expect(screen.getByText("Invalid account diagnostic")).toBeVisible();
	expect(screen.queryByText(/Exact settings|original-model|Today's prompt/)).toBeNull();
});

it("shows the recorded timeline and diagnostics offline before a run has been inspected", async () => {
	const interrupted = {
		run: { ...legacy.run, status: "failed" as const, errorMessage: "Worker connection lost" },
	};
	const { user, disconnect, calls } = await historyPage([finished, interrupted]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await screen.findByRole("button", { name: /The run failed/ });
	await disconnect();
	await user.click(screen.getByRole("button", { name: /The run failed/ }));
	expect(screen.getByText("Reconnect to read run details.")).toBeVisible();
	expect(screen.getByText(/Start time · .*3:31:00/)).toBeVisible();
	expect(screen.getByText(/Finished · .*3:33:00/)).toBeVisible();
	await user.click(screen.getByText("Show diagnostics"));
	expect(screen.getByText("Worker connection lost")).toBeVisible();
	expect(screen.queryByText(/Exact settings|original-model|Today's prompt/)).toBeNull();
	expect(calls.some(call => call.endsWith("/runs/old"))).toBe(false);
});

it.each(["offline", "history error"])("keeps the list's latest failure inspectable without any history page (%s)", async scenario => {
	const latestRun: Run = {
		id: "blocked", revision: 1, stage: "spawn", status: "failed", scheduledFor: completed.scheduledFor,
		finishedAt: failed.run.finishedAt, errorMessage: "Account rejected at launch",
	};
	const item = { ...edited, latestRun };
	const { user, calls, disconnect } = await setup(url => {
		if (url.pathname === path) return json({ automations: [item] });
		if (url.pathname.endsWith("/models")) return json({ agentId: deepseek.harness });
		if (url.pathname.endsWith("/runs")) return json({ message: "History read failed" }, 500);
		if (url.pathname.endsWith("/runs/blocked")) return json({ message: "Detail unavailable" }, 500);
		return json({ automation: item });
	}, () => json(capabilities));
	await screen.findByText("1 automation");
	if (scenario === "offline") await disconnect();
	await user.click(row(/Morning/));
	if (scenario === "history error") {
		await screen.findByText(/History read failed/);
		await screen.findByText(/Could not check models/);
	}
	const failure = await screen.findByRole("button", { name: /agent did not start/ });
	expect(screen.getByText("Last finished")).toBeVisible();
	await user.click(failure);
	expect(screen.getByText("Attempts · Unavailable")).toBeVisible();
	expect(screen.getByText(/Finished · .*3:33:00/)).toBeVisible();
	await user.click(screen.getByText("Show diagnostics"));
	expect(screen.getByText(latestRun.errorMessage!)).toBeVisible();
	expect(screen.queryByText(edited.prompt)).toBeNull();
	back();
	await waitFor(() => expect(screen.getByRole("button", { name: /agent did not start/ })).toHaveFocus());
	if (scenario === "offline") expect(calls.some(call => call.includes("/runs"))).toBe(false);
});

it("keeps a cached pending summary separate from the unavailable last finished result", async () => {
	const latestRun: Run = { id: "queued", revision: 2, status: "pending", scheduledFor: completed.scheduledFor };
	const { user, disconnect } = await setup(() => json({ automations: [{ ...edited, latestRun }] }), () => json(capabilities));
	await screen.findByText("1 automation");
	await disconnect();
	await user.click(row(/Morning/));
	expect(await screen.findByRole("button", { name: /Queued for launch/ })).toBeVisible();
	expect(screen.getByText("Last finished run unavailable.")).toBeVisible();
	expect(screen.queryByText(/No finished runs yet|No runs recorded/)).toBeNull();
});

const picker = "Agent, model, effort and account";
const policy = "Approval policy";
const cliLogin = { id: "device-codex", provider: "codex", device: true, default: true, loggedIn: true, signedIn: false };
const account = { id: "work", email: "work@example.test", signedIn: true, provider: "codex", default: true };

it.each([
	["codex", ["default"]],
	["deepseek-harness", ["auto", "bypass-permissions"]],
	["claude-code", ["bypass-permissions"]],
	["opencode-v2", []],
	["unknown", []],
] as const)("limits stale %s offers to supported unattended modes", (harness, expected) => {
	const approvalModes = ["default", "accept-edits", "auto", "bypass-permissions"];
	expect(policies({ ...codex, harness, approvalModes })).toEqual(expected);
	expect(policies({ ...codex, harness, approvalModes: [] })).toEqual([]);
});

it("requires explicit Codex Full access on the default CLI login without a subscription and ignores obsolete local state", async () => {
	const old = JSON.stringify({ draft: { prompt: "Deleted schedule" }, pending: { body: { requestId: "deleted" } } });
	localStorage.setItem("ao.automation.draft", old);
	sessionStorage.setItem("ao.automation.pending", old);
	try {
		const { user, server, writes, previews } = await authoring(undefined, { ...capabilities, agents: [codex] });
		server.accounts.mockImplementation(() => json({ accounts: [cliLogin] }));
		await user.click(button("New automation"));
		expect(screen.getByLabelText("Instructions")).toHaveValue("");
		input("Name", "Digest");
		input("Instructions", "Keep the report");
		await screen.findByText(/Codex · .*Codex CLI login/);
		expect(button("Create automation")).toBeDisabled();
		expect(screen.getByLabelText("Use memories")).not.toBeChecked();
		expect(previews).toHaveLength(0);
		button(policy).focus();
		await user.keyboard("{Enter}");
		const full = await screen.findByRole("menuitem", { name: /Full access.*without asking/ });
		expect(screen.getAllByRole("menuitem")).toHaveLength(1);
		expect(screen.queryByText(/Approve for me|Ask for approval|Use agent permissions/)).toBeNull();
		full.focus();
		await user.keyboard("{Enter}");
		await waitFor(() => expect(button("Create automation")).toBeEnabled());
		expect(previews.at(-1)).toMatchObject({ harness: "codex", accountId: "", approvalMode: "default", useMemories: false });
		await user.click(screen.getByLabelText("Use memories"));
		await waitFor(() => expect(button("Create automation")).toBeEnabled());
		await user.click(button("Preview full brief"));
		const brief = screen.getByRole("dialog");
		for (const text of ["Host memories", "New conversation", "Full access", "No repository", "registered artifacts"]) expect(brief).toHaveTextContent(text);
		back();
		expect(writes).toHaveLength(0);
		await user.click(button("Create automation"));
		await screen.findByText("Next run");
		expect(writes).toHaveLength(1);
		expect(writes[0]).toMatchObject({ harness: "codex", accountId: "", approvalMode: "default", useMemories: true,
			memoryScope: "host", model: "demo", effort: "medium", prompt: "Keep the report" });
		expect(writes[0].requestId).not.toBe("deleted");
	} finally {
		localStorage.removeItem("ao.automation.draft");
		sessionStorage.removeItem("ao.automation.pending");
	}
});

it("keeps a removed account and missing model visible across reconnects until the operator chooses replacements", async () => {
	const { user, server, writes, reconnect, disconnect } = await authoring({
		...standalone, harness: "codex", accountId: "gone", model: "removed", approvalMode: "default", enabled: false,
	}, { ...capabilities, agents: [codex] });
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await screen.findByText(/This account is unavailable/);
	expect(button("Resume")).toBeDisabled();
	await user.click(button("Edit"));
	input("Instructions", "Keep this draft");
	await screen.findByText(/This account is unavailable/);
	expect(button("Save changes")).toBeDisabled();
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Account/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: account.email }));
	await user.keyboard("{Escape}");
	await screen.findByText(/This model is unavailable/);
	expect(button(policy)).toHaveTextContent("Choose a policy");
	await disconnect();
	await reconnect();
	await screen.findByText(/This model is unavailable/);
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep this draft");
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Model/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: /Small/ }));
	await user.keyboard("{Escape}");
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("No upcoming runs");
	expect(writes[0]).toMatchObject({ accountId: "work", model: "small", effort: "", approvalMode: "default", prompt: "Keep this draft" });
});

it("offers an eligible auto policy and explicit bypass, retains edits on lookup failure and rechecks changed project memories", async () => {
	const agent = { ...deepseek, memoryStatus: "available", memoryScope: "project", approvalModes: ["auto", "bypass-permissions", "accept-edits", "default"] };
	const { user, server, writes, calls, previews, disconnect, reconnect } = await authoring({
		...standalone, target: "worktree", projectId: "demo", useMemories: true, memoryScope: "project",
	}, { ...capabilities, agents: [agent] });
	await user.click(await screen.findByText("Edit"));
	input("Instructions", "New draft");
	await screen.findByText("Project memories");
	await user.click(button(policy));
	expect(screen.getAllByRole("menuitem")).toHaveLength(2);
	await user.click(screen.getByRole("menuitem", { name: /Bypass permissions.*filesystem confinement/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ target: "worktree", projectId: "demo", memoryScope: "project", approvalMode: "bypass-permissions" });
	expect(calls.some(call => call.endsWith("/capabilities?projectId=demo"))).toBe(true);
	await disconnect();
	server.models.mockRejectedValueOnce(new TypeError("lookup failed"));
	server.caps = { ...server.caps, agents: [{ ...agent, memoryScope: "host" }] };
	await reconnect();
	await screen.findByText(/Could not check models/);
	expect(button("Save changes")).toBeDisabled();
	await user.click(button("Refresh"));
	await screen.findByText(/memory source changed/);
	expect(screen.getByLabelText("Instructions")).toHaveValue("New draft");
	expect(button("Save changes")).toBeDisabled();
	await user.click(screen.getByLabelText("Use memories"));
	await user.click(screen.getByLabelText("Use memories"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ useMemories: true, memoryScope: "host", approvalMode: "bypass-permissions", prompt: "New draft" });
});

it("changes agents through the Chat picker, drops incompatible choices and explains unsupported memories and empty policies", async () => {
	const claude = { harness: "claude-code", approvalModes: ["auto", "accept-edits"], memoryStatus: "unsupported" };
	const { user, server, writes } = await authoring(undefined, { ...capabilities, agents: [deepseek, claude] });
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Keep this");
	await screen.findByText("DeepSeek · Default login");
	expect(screen.getByLabelText("Use memories")).toBeDisabled();
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Agent.*DeepSeek/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: "Claude Code" }));
	await user.keyboard("{Escape}");
	await screen.findByText(/No approval policy can run/);
	expect(screen.getByText(/Claude Code uses its own memories/)).toBeVisible();
	expect(button(policy)).toBeDisabled();
	expect(button("Create automation")).toBeDisabled();
	server.caps = { ...capabilities, agents: [{ ...claude, approvalModes: ["bypass-permissions"] }] };
	await user.click(button("Refresh"));
	await waitFor(() => expect(button(policy)).toBeEnabled());
	expect(button("Create automation")).toBeDisabled();
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Bypass permissions/ }));
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.click(button("Create automation"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ harness: "claude-code", accountId: "", useMemories: false, approvalMode: "bypass-permissions" });
});

it("uses host favourites, preserves a named login and ignores model reads from a prior connection", async () => {
	const favorite = { harness: "codex", row: "demo", model: "demo", label: "Favourite", effort: "high" };
	toggleModelFavorite(favorite, "a");
	try {
		const { user, server, disconnect, reconnect, writes } = await authoring(undefined, { ...capabilities, agents: [codex] });
		server.accounts.mockImplementation(() => json({ accounts: [account] }));
		await user.click(button("New automation"));
		input("Name", "Digest");
		input("Instructions", "Keep this");
		await screen.findByText("Codex · " + account.email);
		await user.click(button(picker));
		await user.click(await screen.findByText("Favourite"));
		await user.keyboard("{Escape}");
		await screen.findByText(/High effort/);
		await user.click(button(policy));
		await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
		await waitFor(() => expect(button("Create automation")).toBeEnabled());
		const stale = Promise.withResolvers<Response>();
		server.models.mockImplementationOnce(() => stale.promise);
		void cache.invalidateQueries({ queryKey: ["agent-models", "a", "codex", "automation"] });
		await waitFor(() => expect(button("Create automation")).toBeDisabled());
		await disconnect();
		server.accounts.mockImplementation(() => json({ accounts: [{ ...account, default: false }, { ...account, id: "other", email: "other@example.test" }] }));
		await reconnect();
		await waitFor(() => expect(button("Create automation")).toBeEnabled());
		await act(async () => stale.resolve(json({ agentId: "codex", models: [] })));
		await user.click(button("Create automation"));
		await screen.findByText("Next run");
		expect(writes[0]).toMatchObject({ accountId: "work", model: "demo", effort: "high" });
	} finally {
		toggleModelFavorite(favorite, "a");
	}
});

it("shows the assigned turn's failed human request and original policy after editing without offering approval", async () => {
	const reason = "Scheduled Chat unexpectedly requested human approval or input. The run was stopped.";
	const previous = { ...saved, approvalMode: "bypass-permissions", useMemories: true, memoryScope: "host" };
	const { user } = await historyPage([{
		...finished, settings: previous, run: { ...finished.run, status: "failed", stage: "turn" },
		turn: { ...finished.turn!, outcome: "failed", effectiveApprovalMode: "bypass-permissions", error: reason, answer: undefined },
	}], url => url.pathname.endsWith("/versions") ? json({ versions: [{ ...previous, ...edited, useMemories: false, memoryScope: "" }, previous] }) : undefined);
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested human approval/ }));
	expect(await screen.findByText("Failed")).toBeVisible();
	expect(screen.getByText(reason)).toBeVisible();
	expect(screen.getByText(/No approval is pending/)).toBeVisible();
	expect(screen.getByText("Host memories")).toBeVisible();
	expect(screen.getByText("Effective policy · Bypass permissions")).toBeVisible();
	expect(screen.queryByRole("button", { name: /approve|deny/i })).toBeNull();
	expect(screen.queryByText(/waiting/i)).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	await user.click(await screen.findByRole("button", { name: /Approval policy, AO memories, Memory source/ }));
	expect(screen.getByText("Bypass permissions → Auto-approve")).toBeVisible();
	expect(screen.getByText("host → None")).toBeVisible();
});

it.each([true, false])("filters assigned turns and opens the original project session and artifact after switching %s", async switched => {
	const item: Automation = switched ? edited : { ...edited, target: "worktree", projectId: "demo" };
	const file = { id: "registered", path: "worktree.md" };
	const previewUrl = vi.spyOn(aoBridge.remotes, "previewUrl").mockResolvedValue("https://a.test/worktree.md");
	const sha = "abc12345".repeat(5);
	const record = { ...finished, run: { ...finished.run, repositories: [{ name: "__root__", relativePath: ".", remote: "origin", branch: "release", sha }] },
		settings: { ...saved, target: "worktree", projectId: "demo", useMemories: true, memoryScope: "project" },
		turn: { ...finished.turn!, artifacts: [file] } };
	const { user, onSession } = await historyPage([finished], url => {
		if (url.pathname === path) return json({ automations: [item] });
		if (url.pathname === path + "/" + item.id) return json({ automation: item });
		if (url.pathname.endsWith("/runs/run-1")) return json(record);
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "demo", artifactFiles: [
			{ ...file, name: file.path, kind: "markdown", rawUrl: "http://host/worktree.md" },
		] } });
		if (url.pathname === "/worktree.md") return new Response("Project artifact");
		return undefined;
	});
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(button("Succeeded"));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	expect(await screen.findByText("Project memories")).toBeVisible();
	expect(screen.getByText(sha)).toBeVisible();
	await user.click(await screen.findByRole("button", { name: "worktree.md" }));
	expect(await screen.findByText("Project artifact")).toBeVisible();
	expect(previewUrl).toHaveBeenCalledWith("a", "worker", "http://host/worktree.md");
	await user.click(await within(screen.getByRole("dialog")).findByText("Open linked session"));
	expect(onSession).toHaveBeenCalledWith("demo", "worker", "a");
});

it("blocks replay of an interrupted create when the unattended policy disappears", async () => {
	const { user, server, writes, disconnect, reconnect } = await authoring();
	server.save.mockRejectedValueOnce(new TypeError("lost receipt"));
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Keep this draft");
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.click(button("Create automation"));
	await screen.findByText(/Save unconfirmed/);
	await disconnect();
	server.caps = { ...capabilities, agents: [{ ...deepseek, approvalModes: ["bypass-permissions"] }] };
	await reconnect();
	await screen.findByText(/saved approval policy is unavailable/);
	expect(button("Check save")).toBeDisabled();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep this draft");
	expect(writes).toHaveLength(1);
	server.caps = capabilities;
	await user.click(button("Refresh"));
	await waitFor(() => expect(button("Check save")).toBeEnabled());
	await user.click(button("Check save"));
	await screen.findByText("Next run");
	expect(writes[1]).toEqual(writes[0]);
});

it("requires a new account choice if a named default appears after a draft began without one", async () => {
	const { user, server, disconnect, reconnect, writes } = await authoring(undefined, { ...capabilities, agents: [codex] });
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Keep this draft");
	await screen.findByText("Codex · Default login");
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await disconnect();
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await reconnect();
	await screen.findByText(/default login changed/);
	expect(button("Create automation")).toBeDisabled();
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Account/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: account.email }));
	await user.keyboard("{Escape}");
	expect(button(policy)).toHaveTextContent("Choose a policy");
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep this draft");
	expect(writes).toHaveLength(0);
});

it.each(["switch agent", "replace pinned account", "interrupted save"])("blocks a new CLI choice if reconnect changes the default login during an edit (%s)", async scenario => {
	const pinned = scenario === "replace pinned account";
	const interrupted = scenario === "interrupted save";
	const personal = { ...account, id: "personal", email: "personal@example.test", default: false };
	const { user, server, disconnect, reconnect, previews, writes } = await authoring(pinned
		? { ...standalone, harness: "codex", accountId: personal.id, approvalMode: "default" }
		: standalone, { ...capabilities, agents: [deepseek, codex] });
	server.accounts.mockImplementation(() => json({ accounts: [cliLogin, personal] }));
	await user.click(button("Edit"));
	input("Instructions", "Keep this edit");
	await screen.findByText(pinned ? "Codex · " + personal.email : "DeepSeek · Default login");
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: pinned ? /Account/ : /Agent.*DeepSeek/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: pinned ? /Codex CLI login/ : "Codex" }));
	await user.keyboard("{Escape}");
	await screen.findByText(/Codex · .*Codex CLI login/);
	await waitFor(() => expect(button(policy)).toBeEnabled());
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ harness: "codex", accountId: "", approvalMode: "default" });
	if (interrupted) {
		server.save.mockRejectedValueOnce(new TypeError("lost receipt"));
		await user.click(button("Save changes"));
		await screen.findByText(/Save unconfirmed/);
	}
	await disconnect();
	const before = previews.length;
	server.accounts.mockImplementation(() => json({ accounts: [account, personal] }));
	await reconnect();
	await screen.findByText(/Codex · .*work@example.test/);
	await screen.findByText(/default login changed/);
	expect(button(interrupted ? "Check save" : "Save changes")).toBeDisabled();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep this edit");
	expect(previews).toHaveLength(before);
	expect(writes).toHaveLength(interrupted ? 1 : 0);
	if (interrupted) {
		server.accounts.mockImplementation(() => json({ accounts: [cliLogin, personal] }));
		await user.click(button("Refresh"));
		await waitFor(() => expect(button("Check save")).toBeEnabled());
		await user.click(button("Check save"));
		await screen.findByText("Next run");
		expect(writes[1]).toEqual(writes[0]);
		return;
	}
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Account/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: account.email }));
	await user.keyboard("{Escape}");
	expect(button(policy)).toHaveTextContent("Choose a policy");
	expect(button("Save changes")).toBeDisabled();
	await waitFor(() => expect(button(policy)).toBeEnabled());
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ harness: "codex", accountId: account.id, approvalMode: "default" });
});

it("keeps following the saved default login when editing the same agent", async () => {
	const { user, server, disconnect, reconnect, previews, writes } = await authoring({
		...standalone, harness: "codex", approvalMode: "default",
	}, { ...capabilities, agents: [codex] });
	server.accounts.mockImplementation(() => json({ accounts: [cliLogin] }));
	await user.click(button("Edit"));
	input("Instructions", "Keep this edit");
	await screen.findByText(/Codex · .*Codex CLI login/);
	await disconnect();
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await reconnect();
	await screen.findByText(/Codex · .*work@example.test/);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ harness: "codex", accountId: "" });
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, prompt: "Keep this edit" });
});

it("resumes with a logged-in default CLI device that cannot be pinned as a subscription", async () => {
	const { user, server, previews, writes } = await authoring({
		...standalone, enabled: false, harness: "codex", approvalMode: "default",
	}, { ...capabilities, agents: [codex] });
	server.accounts.mockImplementation(() => json({ accounts: [cliLogin] }));
	await act(async () => { await cache.invalidateQueries({ queryKey: ["agent-accounts"] }); });
	await screen.findByText(/Codex · .*Codex CLI login/);
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	await user.click(button("Resume"));
	const resume = within(screen.getByRole("dialog")).getByRole("button", { name: "Resume" });
	await waitFor(() => expect(resume).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ accountId: "", harness: "codex" });
	await user.click(resume);
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, enabled: true });
});

it("does not convert a pinned device account to the default CLI login when its subscription disappears", async () => {
	const { user, server, previews } = await authoring({
		...standalone, enabled: false, harness: "codex", accountId: cliLogin.id, approvalMode: "default",
	}, { ...capabilities, agents: [codex] });
	server.accounts.mockImplementation(() => json({ accounts: [cliLogin] }));
	await act(async () => { await cache.invalidateQueries({ queryKey: ["agent-accounts"] }); });
	await screen.findByText(/This account is unavailable/);
	expect(button("Resume")).toBeDisabled();
	await user.click(button("Edit"));
	await screen.findByText(/This account is unavailable/);
	expect(button("Save changes")).toBeDisabled();
	expect(previews).toHaveLength(0);
});

it("preserves the explicit account during a delayed capabilities refresh when switching agents", async () => {
	const { user, server, previews, writes } = await authoring(standalone, { ...capabilities, agents: [deepseek, codex] });
	const personal = { ...account, id: "personal", email: "personal@example.test", default: false };
	server.accounts.mockImplementation(() => json({ accounts: [account, personal] }));
	await user.click(button("Edit"));
	await screen.findByText("DeepSeek · Default login");
	await waitFor(() => expect(button(policy)).toBeEnabled());
	const delayed = Promise.withResolvers<void>();
	server.capabilitiesPending = delayed.promise;
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Agent.*DeepSeek/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: "Codex" }));
	await user.keyboard("{Escape}");
	await screen.findByText("Codex · " + account.email);
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Account/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: personal.email }));
	await user.keyboard("{Escape}");
	await screen.findByText("Codex · " + personal.email);
	expect(button(policy)).toBeDisabled();
	expect(button("Save changes")).toBeDisabled();
	server.capabilitiesPending = undefined;
	await act(async () => delayed.resolve());
	await waitFor(() => expect(button(policy)).toBeEnabled());
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ harness: "codex", accountId: personal.id });
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ harness: "codex", accountId: personal.id });
});

it("waits for the initial model catalog and applies the preferred model and effort once available", async () => {
	const { user, server, previews, writes } = await authoring();
	localStorage.setItem("ao.thin.session-defaults.a", JSON.stringify({
		harness: deepseek.harness, model: "preferred", effort: "high", mode: "", approvalMode: "auto",
	}));
	try {
		server.models.mockImplementationOnce(async agentId => json({ agentId, models: [], refreshState: "refreshing" }));
		await user.click(button("New automation"));
		input("Name", "Digest");
		input("Instructions", "Keep my choices");
		await waitFor(() => expect(cache.getQueriesData({ queryKey: ["agent-models", "a", deepseek.harness, "automation"] })[0]?.[1])
			.toMatchObject({ refreshState: "refreshing" }));
		await screen.findByText("Checking agent settings…");
		expect(button("Create automation")).toBeDisabled();
		expect(previews).toHaveLength(0);
		server.models.mockImplementation(async agentId => json({ agentId, models: [
			{ id: "demo", label: "Demo", isDefault: true },
			{ id: "preferred", label: "Preferred", efforts: ["medium", "high"], defaultEffort: "medium" },
		] }));
		await act(async () => { await cache.invalidateQueries({ queryKey: ["agent-models", "a", deepseek.harness, "automation"] }); });
		await waitFor(() => expect(button("Create automation")).toBeEnabled());
		expect(previews.at(-1)).toMatchObject({ model: "preferred", effort: "high" });
		await user.click(button("Create automation"));
		await screen.findByText("Next run");
		expect(writes[0]).toMatchObject({ model: "preferred", effort: "high" });
	} finally {
		localStorage.removeItem("ao.thin.session-defaults.a");
	}
});

it.each(["failed", "cancelled"] as const)("keeps a run live while cleaning up a %s assigned turn", async outcome => {
	const error = "Recorded turn reason";
	const { user } = await historyPage([{
		...finished, run: { ...finished.run, status: "running", stage: "cleanup", finishedAt: undefined },
		turn: { ...finished.turn!, outcome, error, answer: undefined },
	}]);
	await user.click(await screen.findByRole("button", { name: /Workspace cleanup.*Running/ }));
	await screen.findByText("Assigned turn · " + outcome);
	expect(screen.getByText("Running")).toBeVisible();
	expect(screen.getByText(error)).toBeVisible();
	expect(screen.queryByText(/^(Failed|Cancelled)$/)).toBeNull();
});

it.each(["provision", "cancelled"])("keeps the recorded reason in diagnostics for %s when absent from the summary", async scenario => {
	const error = "Original reason from the host";
	const provision = scenario === "provision";
	const { user } = await historyPage([{
		...finished, run: { ...finished.run, status: "failed", stage: provision ? "provision" : "turn", errorMessage: provision ? error : undefined },
		turn: { ...finished.turn!, outcome: provision ? "failed" : "cancelled", error, answer: undefined },
	}]);
	await user.click(await screen.findByRole("button", { name: provision ? /Worker setup failed/ : /assigned turn was cancelled/ }));
	await user.click(await screen.findByText("Show diagnostics"));
	expect(screen.getByText(error)).toBeVisible();
});

it.each(["standalone", "worktree"] as const)("opens, pauses and resumes %s event subscriptions without timer previews or edits", async target => {
	const item: Automation = {
		...standalone, target, projectId: target === "worktree" ? "demo" : "",
		rrule: "", timezone: "", nextRunAt: "0001-01-01T00:00:00Z",
		trigger: { kind: "event", source: "ao.run.created", scope: "host", match: "all",
			filters: [{ field: "source", operator: "equals", value: { text: "manual" } }] },
	};
	const { user, writes, previews } = await authoring(item);
	await waitFor(() => expect(button("Pause")).toBeEnabled());
	expect(screen.queryByText("Next run")).toBeNull();
	expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
	for (const action of ["Pause", "Resume"]) {
		await waitFor(() => expect(button(action)).toBeEnabled());
		await user.click(button(action));
		const dialog = await screen.findByRole("dialog");
		const confirm = within(dialog).getByRole("button", { name: action });
		await waitFor(() => expect(confirm).toBeEnabled());
		expect(dialog).toHaveTextContent("ao.run.created");
		await user.click(confirm);
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	}
	expect(writes).toEqual([
		{ enabled: false, expectedRevision: 1, requestId: expect.any(String) },
		{ enabled: true, expectedRevision: 2, requestId: expect.any(String) },
	]);
	expect(screen.getByText("Event source")).toBeVisible();
	expect(screen.getByText("ao.run.created")).toBeVisible();
	expect(screen.getByText("source equals manual")).toBeVisible();
	expect(document.querySelector('time[datetime^="0001"]')).toBeNull();
	await user.click(button("Preview full brief"));
	const brief = screen.getByRole("dialog");
	expect(brief).toHaveTextContent("matching event from ao.run.created as untrusted data");
	if (target === "worktree") expect(brief).toHaveTextContent("Branch details unavailable");
	expect(previews).toHaveLength(0);
	await user.click(button("Done"));
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	await user.click(await screen.findByRole("button", { name: /Version 2/ }));
	const saved = within(screen.getByRole("dialog"));
	expect(saved.getByText("Event trigger")).toBeInTheDocument();
	expect(saved.queryByText("Time zone")).toBeNull();
	expect(saved.queryByText("Schedule")).toBeNull();
});

it("switches the signed-in Codex schedule both ways, reviewing memory and preserving its policy", async () => {
	const caps = { ...capabilities, agents: [{ ...codex, memoryKey: "host" }], workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const identity = { harness: "codex", accountId: account.id, model: "demo", effort: "high", approvalMode: "default", useMemories: true };
	const { user, server, writes, previews } = await authoring({ ...standalone, ...identity, memoryScope: "host", checkpointName: "state.md", checkpointGeneration: 3 }, caps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	server.projectCaps = { ...caps, agents: [{ ...codex, memoryKey: "folder", memoryScope: "project" }] };
	await user.click(button("Edit"));
	await user.click(button("Project"));
	expect(button("Save changes")).toBeDisabled();
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await user.click(await screen.findByRole("button", { name: "Confirm project memories" }));
	await screen.findByText("origin/main");
	expect(previews.at(-1)).toMatchObject({ ...identity, target: "worktree", projectId: "demo", memoryScope: "project" });
	await user.click(button("Save changes"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Checkpoint state.md (generation 3) will start empty");
	expect(screen.getByRole("dialog")).toHaveTextContent("Queued runs using the previous checkpoint will fail before a worker starts.");
	expect(writes).toHaveLength(0);
	back();
	await waitFor(() => expect(button("Save changes")).toHaveFocus());
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ ...identity, confirmCheckpointGeneration: 3, expectedRevision: 1, target: "worktree", projectId: "demo", memoryScope: "project" });
	await user.click(button("Edit"));
	await user.click(button("No repository"));
	await user.click(await screen.findByRole("button", { name: "Confirm host memories" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText("Next run");
	expect(writes[1]).toMatchObject({ ...identity, expectedRevision: 2, target: "standalone", memoryScope: "host" });
	expect(writes[1]).not.toHaveProperty("projectId");
});

it("drops slow branch previews on another project selection and blocks an archived project", async () => {
	const caps = { ...capabilities, workspaceUpdates: true, workspaceProjects: { old: "Old", demo: "Demo" } };
	const { user, server, previews } = await authoring(standalone, caps);
	const late = Promise.withResolvers<Response>();
	const root = { name: "__root__", relativePath: ".", remote: "origin", branch: "release" };
	server.preview.mockImplementation(async body => body.projectId === "old" ? late.promise :
		json({ ...preview, repositories: [root, { name: "lib", relativePath: "lib", remote: "upstream", branch: "trunk" }] }));
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Old · old/ }));
	await waitFor(() => expect(previews.at(-1)?.projectId).toBe("old"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await screen.findByText("upstream/trunk");
	await act(async () => late.resolve(json({ ...preview, repositories: [{ ...root, branch: "stale" }] })));
	expect(screen.queryByText("origin/stale")).toBeNull();
	expect(screen.getByText("origin/release")).toBeVisible();
	server.caps = { ...caps, workspaceProjects: {} };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	expect(button("Save changes")).toBeDisabled();
	expect(screen.getAllByText(/missing, archived/).length).toBeGreaterThan(0);
});

it("explains checkout failure using the original project after a switch to No repository", async () => {
	const { user } = await historyPage([{
		...failed, settings: { ...saved, target: "worktree", projectId: "demo" },
		run: { ...failed.run, stage: "provision", errorMessage: "Cannot fetch origin/main" },
	}]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Worker setup failed/ }));
	expect(await screen.findByText(/Workspace or agent setup failed/)).toBeVisible();
	await user.click(screen.getByText("Show diagnostics"));
	expect(screen.getByText("Cannot fetch origin/main")).toBeVisible();
});

it("starts a new schedule in the filtered project with the ordinary agent", async () => {
	const { user, writes } = await authoring(undefined, { ...capabilities, workspaceProjects: { demo: "Demo" }, workspaceUpdates: true });
	await waitFor(() => expect(screen.getByLabelText("Find automations by name or project")).toHaveFocus());
	await user.click(button("Filter by workspace"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await user.click(button("New automation"));
	input("Name", "Morning");
	input("Instructions", "Report changes");
	await screen.findByText("origin/main");
	await user.click(button("Create automation"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ target: "worktree", projectId: "demo", harness: deepseek.harness, kind: "worker" });
});

it("clears an incompatible approval policy on switch and never selects bypass automatically", async () => {
	const caps = { ...capabilities, workspaceProjects: { demo: "Demo" }, workspaceUpdates: true };
	const { user, server, previews } = await authoring(standalone, caps);
	server.projectCaps = { ...caps, agents: [{ ...deepseek, approvalModes: ["accept-edits", "bypass-permissions"] }] };
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await waitFor(() => expect(button(policy)).toHaveTextContent("Choose a policy"));
	expect(button("Save changes")).toBeDisabled();
	expect(previews.some(p => p.target === "worktree")).toBe(false);
	await user.click(button(policy));
	expect(screen.getAllByRole("menuitem")).toHaveLength(1);
	await user.click(screen.getByRole("menuitem", { name: /Bypass permissions/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ target: "worktree", approvalMode: "bypass-permissions" });
});

it("rechecks the destination folder while confirming a switch even if the memory scope stays project", async () => {
	const caps = { ...capabilities, agents: [{ ...codex, memoryKey: "host" }], workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const { user, server, writes } = await authoring({ ...standalone, harness: "codex", approvalMode: "default",
		accountId: account.id, useMemories: true, memoryScope: "host" }, caps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	const project = (memoryKey: string) => ({ ...caps, agents: [{ ...codex, memoryScope: "project", memoryKey }] });
	server.projectCaps = project("original");
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await user.click(await screen.findByRole("button", { name: "Confirm project memories" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	server.projectCaps = project("replacement");
	await user.click(button("Change workspace"));
	const review = await screen.findByRole("button", { name: "Confirm project memories" });
	expect(writes).toHaveLength(0);
	expect(button("Save changes")).toBeDisabled();
	await user.click(review);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await waitFor(() => expect(writes).toHaveLength(1));
});

it("reconfirms the rotated memory key after a restart without unlocking or rewriting a pending save", async () => {
	const caps = { ...capabilities, agents: [{ ...codex, memoryKey: "first" }] };
	const { user, server, writes, disconnect, reconnect } = await authoring({ ...standalone, harness: "codex",
		approvalMode: "default", accountId: account.id, useMemories: true, memoryScope: "host" }, caps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	input("Instructions", "Keep the original request");
	server.save.mockRejectedValueOnce(new TypeError("lost receipt"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText(/Save unconfirmed/);
	await disconnect();
	server.caps = { ...caps, agents: [{ ...codex, memoryKey: "rotated" }] };
	await reconnect();
	const review = await screen.findByRole("button", { name: "Confirm host memories" });
	expect(button("Check save")).toBeDisabled();
	await waitFor(() => expect(review).toBeEnabled());
	await user.click(review);
	expect(screen.getByLabelText("Instructions")).toBeDisabled();
	await waitFor(() => expect(button("Check save")).toBeEnabled());
	await user.click(button("Check save"));
	await screen.findByText("Next run");
	expect(writes).toHaveLength(2);
	expect(writes[1]).toEqual(writes[0]);
});

it("reviews the retained checkpoint after another client makes the same workspace move", async () => {
	const caps = { ...capabilities, workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const initial = { ...standalone, checkpointName: "cursor.txt", checkpointGeneration: 3 };
	const { user, server, writes } = await authoring(initial, caps);
	await user.click(button("Edit"));
	input("Instructions", "Check updated files");
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	server.save.mockImplementationOnce(async () => {
		server.item = { ...initial, revision: 2, projectId: "demo", target: "worktree", checkpointGeneration: 4 };
		return json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409);
	});
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText(/Current on host · v2/);
	await user.click(button("Apply my edits to latest"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	const review = screen.getByRole("dialog");
	expect(review).toHaveTextContent("Checkpoint cursor.txt (generation 4) will be kept");
	expect(review).not.toHaveTextContent("start empty");
	expect(writes).toHaveLength(1);
	server.save.mockRejectedValueOnce(new TypeError("lost receipt"));
	await user.click(button("Keep checkpoint"));
	await screen.findByText(/Save unconfirmed/);
	expect(writes[1]).toEqual({ prompt: "Check updated files", confirmCheckpointGeneration: 4, expectedRevision: 2, requestId: expect.any(String) });
	await user.click(button("Check save"));
	await screen.findByText("Next run");
	expect(writes[2]).toEqual(writes[1]);
});

it("keeps a concurrent policy reduction when rebasing a workspace-only change", async () => {
	const caps = { ...capabilities, agents: [{ ...deepseek, approvalModes: ["auto", "bypass-permissions"] }],
		workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const { user, server, writes } = await authoring({ ...standalone, approvalMode: "bypass-permissions" }, caps);
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	server.save.mockImplementationOnce(async () => {
		server.item = { ...standalone, revision: 2, approvalMode: "auto" };
		return json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409);
	});
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText(/Current on host · v2/);
	await user.click(button("Apply my edits to latest"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText("Next run");
	expect(writes.at(-1)).toMatchObject({ expectedRevision: 2, projectId: "demo", approvalMode: "auto" });
});

async function moveToWorkerProject(effort: string) {
	const caps = { ...capabilities, agents: [codex], workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const identity = { harness: "codex", accountId: account.id, model: "", effort: "", approvalMode: "default" };
	const { user, server, writes, previews } = await authoring({ ...standalone, ...identity }, caps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	server.models.mockImplementation(async agentId => json({ agentId, models: [
		{ id: "demo", label: "Demo", isDefault: true, efforts: ["medium"], defaultEffort: "medium" },
		{ id: "worker", label: "Worker model", efforts: ["low", "high"], defaultEffort: "low" },
	] }));
	server.workerConfig = { model: "worker", effort, permissions: "bypass-permissions" };
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	return { user, server, writes, previews, identity };
}

it.each(["favorite", "effort"] as const)("saves the inherited worker model only for an explicit model choice (%s)", async pick => {
	const favorite = { harness: "codex", row: "worker", model: "worker", label: "Worker favorite", effort: "high" };
	toggleModelFavorite(favorite, "a");
	try {
		const { user, writes, identity } = await moveToWorkerProject("low");
		expect(button(picker)).toHaveTextContent(/Worker model.*Low/);
		await user.click(button(picker));
		if (pick === "favorite") {
			await user.click(await screen.findByText("Worker favorite"));
			await user.keyboard("{Escape}");
			await user.click(button(policy));
			await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
		} else {
			await user.click(await screen.findByRole("menuitem", { name: /Effort.*Low/ }));
			await user.click(await screen.findByRole("menuitemradio", { name: "High" }));
			await user.keyboard("{Escape}");
		}
		await waitFor(() => expect(button("Save changes")).toBeEnabled());
		await user.click(button("Save changes"));
		expect(screen.getByRole("dialog")).toHaveTextContent(/Worker model.*High/);
		await user.click(button("Change workspace"));
		await screen.findByText("Next run");
		expect(writes[0]).toMatchObject({ ...identity, model: pick === "favorite" ? "worker" : "", effort: "high" });
	} finally {
		toggleModelFavorite(favorite, "a");
	}
});

it("reviews the inherited project worker model and effort when moving a phone schedule", async () => {
	const { user, server, writes, previews, identity } = await moveToWorkerProject("high");
	expect(button(picker)).toHaveTextContent(/Worker model.*High/);
	expect(previews.at(-1)).toMatchObject({ ...identity, projectId: "demo" });
	await user.click(button("Save changes"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/Worker model.*High/);
	server.workerConfig.effort = "low";
	await user.click(button("Change workspace"));
	await waitFor(() => expect(button(picker)).toHaveTextContent(/Worker model.*Low/));
	expect(writes).toHaveLength(0);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/Worker model.*Low/);
	await user.click(button("Change workspace"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject({ ...identity, projectId: "demo" });
});

it.each([
	[{ model: "missing" }, /This model is unavailable/],
	[{ model: "demo", effort: "low" }, /effort is unavailable/],
] as const)("blocks a project with unsupported inherited settings %j", async (config, problem) => {
	const caps = { ...capabilities, workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const { user, server, previews } = await authoring({ ...standalone, model: "", effort: "" }, caps);
	server.workerConfig = config;
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await screen.findByText(problem);
	expect(button("Save changes")).toBeDisabled();
	expect(previews.some(p => p.projectId === "demo")).toBe(false);
});

const pendingGrant = { markPending: true, hostId: "host", projectId: "demo", laneId: "maintenance", maxDrafts: 2,
	expiresAt: "2030-01-01T00:00:00Z", lead: { agent: "codex", agentConfig: { model: "demo", permissions: "default" } } };
const draftSupport = { draftGrantHostId: "host", workspaceProjects: { demo: "Demo" } };
const grantPreview = { ...preview, workerInstructions: "Use ao work-queue mark-pending", draftOnlyInstructions: "Leave drafts for human review." };

it("keeps the pickup warning and full brief when Cron resolves to the saved daily timer", async () => {
	const { user, server, previews, writes } = await authoring({ ...standalone, draftGrant: pendingGrant }, { ...capabilities, ...draftSupport });
	server.preview.mockImplementation(async body => json(body.cron === "0 10 * * *" ?
		{ ...preview, rrule: standalone.rrule.replace("BYHOUR=9", "BYHOUR=10"), workerInstructions: grantPreview.draftOnlyInstructions } :
		grantPreview));
	await user.click(await screen.findByText("Edit"));
	await user.click(button("Repeat"));
	await user.click(await screen.findByRole("menuitem", { name: "Cron" }));
	const summary = screen.getByRole("complementary");
	for (const [cron, equivalent] of [["0 10 * * *", false], ["0 9 * * *", true]] as const) {
		input("Five-field cron", cron);
		await waitFor(() => expect(button("Save changes")).toBeEnabled());
		expect(previews.at(-1)).toMatchObject({ cron });
		expect(summary).toHaveTextContent(equivalent ? "pick them up immediately" : "Drafts only");
		await user.click(button("Preview full brief"));
		const brief = screen.getByRole("dialog");
		expect(brief).toHaveTextContent(equivalent ? "ao work-queue mark-pending" : "Leave drafts for human review");
		back();
	}
	await user.click(button("Save changes"));
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, rrule: standalone.rrule });
});

it.each(["Instructions", "Time zone"])("shows the effective Pending permission when editing %s", async field => {
	const { user, server, writes } = await authoring({ ...standalone, harness: "codex", approvalMode: "default",
		continueConversation: true, draftGrant: pendingGrant }, { ...continuationCaps, ...draftSupport });
	server.preview.mockImplementation(async body => json(body.timezone ? { ...preview, timezone: body.timezone,
		workerInstructions: grantPreview.draftOnlyInstructions } : grantPreview));
	await user.click(await screen.findByText("Edit"));
	const summary = screen.getByRole("complementary");
	await screen.findByLabelText("Week from next occurrence");
	expect(summary).toHaveTextContent("pick them up immediately");
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent("ao work-queue mark-pending");
	back();
	input(field, field === "Instructions" ? "Read today's changes" : "Australia/Brisbane");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(summary).toHaveTextContent("Drafts only");
	expect(summary).not.toHaveTextContent("pick them up immediately");
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Leave drafts for human review");
	expect(screen.getByRole("dialog")).not.toHaveTextContent("mark-pending");
	back();
	if (field === "Instructions") {
		await user.click(button("Save changes"));
		expect(screen.getByRole("dialog")).toHaveTextContent("Drafts only");
		await user.click(button("Keep checkpoint"));
		await waitFor(() => expect(writes).toHaveLength(1));
		expect(writes[0]).not.toHaveProperty("draftGrant");
	} else {
		input(field, "UTC");
		await waitFor(() => expect(summary).toHaveTextContent("pick them up immediately"));
	}
});

it.each(["prompt", "memories", "workspace", "chat and file"])("reviews continued chat before a %s edit", async edit => {
	const caps = { ...capabilities, agents: [{ ...codex, continueConversation: true }], workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
	const initial = { ...standalone, harness: "codex", approvalMode: "default", continueConversation: true,
		useMemories: edit === "memories", memoryScope: edit === "memories" ? "host" : "",
		...(edit === "chat and file" && { checkpointName: "state.md" }),
		...(edit !== "prompt" && { checkpointGeneration: 5 }) };
	const { user, writes } = await authoring(initial, caps);
	expect(await screen.findByText("Continue conversation")).toBeVisible();
	expect(screen.queryByText(/No previous chat/)).toBeNull();
	await user.click(button("Edit"));
	if (edit === "workspace") {
		await user.click(button("Project"));
		await user.click(button("Choose project"));
		await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
		await screen.findByText("origin/main");
	} else if (edit === "memories") {
		await user.click(screen.getByLabelText("Use memories"));
	} else {
		input("Instructions", "Check updated files");
	}
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	const review = screen.getByRole("dialog");
	expect(writes).toHaveLength(0);
	expect(review).toHaveTextContent(edit === "workspace" ? "clears the retained conversation" : "reuse the conversation from the last successful run");
	expect(review).not.toHaveTextContent("Future runs start a new conversation");
	if (edit === "chat and file") expect(review).toHaveTextContent("state.md");
	if (edit === "memories") expect(review).toHaveTextContent("already in the conversation");
	await user.click(button(edit === "workspace" ? "Change workspace" : "Keep checkpoint"));
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toMatchObject({ expectedRevision: 1, confirmCheckpointGeneration: edit === "prompt" ? 0 : 5 });
	if (edit === "workspace") expect(writes[0]).toMatchObject({ target: "worktree", projectId: "demo" });
	else if (edit === "memories") expect(writes[0]).toMatchObject({ useMemories: false, memoryScope: "" });
	else expect(writes[0]).toMatchObject({ prompt: "Check updated files" });
});

async function invocationLibrary(accountId = "work", { file = false, checkpointPreview, automationOrigin, markPendingOverride, manual = markPendingOverride !== undefined, ...overrides }: Partial<Automation> & {
	file?: boolean;
	automationOrigin?: boolean;
	manual?: boolean;
	markPendingOverride?: boolean;
	checkpointPreview?: () => Promise<Response>;
} = {}) {
	const item = { ...standalone, enabled: false, revision: 3, harness: "codex", approvalMode: "default", accountId, useMemories: true, memoryScope: "host", ...overrides };
	const support = { ...capabilities, ...draftSupport, markPending: true, agents: [{ ...codex, memoryKey: "a".repeat(64) }], runControls: true };
	const login = { ...account, id: accountId || "device-codex", device: true, loggedIn: true, orgId: "lab" };
	const fresh = { ...login };
	const saved = { ...item, automationId: item.id, savedAt: item.createdAt };
	const old = manual ? { ...saved } :
		{ ...saved, effort: "high", revision: 1, useMemories: false, memoryScope: "" };
	const run = { id: "original", automationId: item.id, status: "failed" as const, scheduledFor: item.createdAt,
		attemptCount: 1, sessionId: "worker", revision: old.revision };
	const original: RunDetail = { settings: old,
		run: { ...run, createdAt: item.createdAt, updatedAt: item.createdAt,
			...(manual && { markPendingOverride, source: "manual" }),
			...(automationOrigin && { source: "event", automationOrigin }) },
		turn: { id: run.id, sessionId: "worker", turnId: "turn-1", outcome: "failed", truncated: false, artifacts: [],
			startedAt: item.createdAt, finishedAt: item.updatedAt, error: "Scheduled Chat unexpectedly requested human approval or input." } };
	const history = [original];
	if (file) {
		const pin = { name: "state.json", runId: "prior", sessionId: "previous", artifactId: "pin", version: 2,
			size: 14, sha256: "a".repeat(64) };
		const head = { name: pin.name, generation: 3, status: "ready" as const, inputs: [pin] };
		Object.assign(support, { checkpointMaxBytes: 262144 });
		Object.assign(support.agents[0], { continueConversation: true, compactAfterSuccess: true });
		const retained = { checkpointName: pin.name, continueConversation: true, compactAfterSuccess: true };
		Object.assign(item, retained, { checkpoint: head, checkpointGeneration: 3 });
		Object.assign(old, retained, { useMemories: true, memoryScope: "host" });
		Object.assign(original.run, { stage: "checkpoint-finalize", checkpoint: { ...head, status: "failed", compaction: { status: "compacted" } } });
		Object.assign(original.turn!, { outcome: "completed", error: undefined, answer: "Work done" });
	}
	const writes: { path: string; body: Record<string, unknown> }[] = [];
	const { user } = await setup(async (url, request) => {
		expect(url.host).toBe("a.test");
		if (url.pathname === "/api/v1/agents/accounts") {
			if (url.searchParams.get("refresh") === "true") Object.assign(login, fresh);
			return json({ accounts: [login] });
		}
		if (url.pathname.endsWith("/models")) return json({ agentId: "codex", models: [{ id: "demo", label: "Demo", efforts: ["high", "medium"] }] });
		if (url.pathname.endsWith("/preview")) return json(preview);
		if (url.pathname === "/api/v1/projects/demo/work-queue") return json({ queue: { projectId: "demo" },
			lanes: [{ id: "maintenance", projectId: "demo", name: "Maintenance", paused: false }] });
		if (file && url.pathname === path + "/" + item.id + "/checkpoint/state.json") return checkpointPreview?.() ?? json({}, 404);
		if (url.pathname.endsWith("/worker")) return json({ session: { id: "worker", projectId: "", isTerminated: true } });
		if (request.method === "POST") {
			const body = await request.json();
			writes.push({ path: url.pathname, body });
			if (file && url.pathname.endsWith("/reset-checkpoint")) {
				Object.assign(item, { checkpointGeneration: 5, checkpoint: { name: "state.json", generation: 5, status: "empty" } });
				return json({ automation: item });
			}
			if (file && url.pathname.endsWith("/retry-finalization")) {
				Object.assign(original.run, { status: "completed", stage: "completed" });
				const ref = { runId: run.id, turnId: "turn-1", sessionId: run.sessionId, turnCount: 2,
					driver: "codex", providerTurnId: "native", accountId, model: "demo" };
				Object.assign(original.run.checkpoint!, { status: "saved", conversationOutput: ref });
				Object.assign(item, { checkpointGeneration: 4, checkpoint: { name: "state.json", inputs: original.run.checkpoint!.inputs,
					conversationInput: ref, generation: 4, status: "ready" } });
				return json({ run: original.run });
			}
			if (url.pathname.endsWith("/run-now")) {
				if (writes.length > 1) return json({}, 403);
				history.unshift({ run: { ...original.run, id: "manual", status: "pending", attemptCount: 0, markPendingOverride: body.markPendingOverride,
					sessionId: undefined, source: "manual", revision: 3, requestId: body.requestId }, settings: saved });
				return json({}, 503);
			}
			if (url.pathname.endsWith("/stop")) {
				history[0].run.stopRequested = true;
				return json({}, 503);
			}
			if (url.pathname.endsWith("/retry")) {
				const retry: RunDetail = { run: { ...original.run, id: "again", revision: 3, retryOf: "original", source: "retry",
					sessionId: undefined, requestId: body.requestId, status: "pending", attemptCount: 0, retryContext: {
						originalRevision: run.revision, originalScheduledFor: run.scheduledFor, originalRunId: run.id, priorStatus: "failed",
						priorEffects: "Effects may persist.", priorArtifactCount: 0, changedFields: ["useMemories", "effort"],
					} }, settings: saved };
				history.unshift(retry);
				return json(retry);
			}
			if (url.pathname.endsWith("/archive") || url.pathname.endsWith("/restore")) {
				Object.assign(item, { revision: item.revision + 1, archivedAt: url.pathname.endsWith("/archive") ? item.createdAt : null });
				return json({ automation: item });
			}
			return json({}, 409);
		}
		if (url.pathname === path) return json({ automations: url.searchParams.has("archived") === !!item.archivedAt ? [item] : [] });
		if (url.pathname.endsWith("/runs")) return json({ runs: history.map(row => row.run) });
		if (url.pathname.includes("/runs/")) return json(history.find(row => url.pathname.endsWith("/" + row.run.id)));
		return json({ automation: item });
	}, () => json(support));
	await screen.findByText("1 automation");
	await user.click(row(/Morning/));
	await waitFor(() => expect(button("Run now")).toBeEnabled());
	return { user, item, writes, history, support, fresh };
}

const dialogAction = (name: string) => within(screen.getByRole("dialog")).getByRole("button", { name });

it.each([false, true])("discloses markPending=%s for a manual event launch and full brief", async markPending => {
	const permission = markPending ? "May mark its own unchanged drafts pending" : "Drafts only";
	const { user } = await invocationLibrary("work", {
		file: true, enabled: true, rrule: "", timezone: "",
		trigger: { kind: "event", source: "ao.task.completed", scope: "lab-0", match: "all", permission: "automation.task-completions.read", filters: [] },
		draftGrant: { ...pendingGrant, markPending },
	});
	await user.click(button("Run now"));
	const modal = screen.getByRole("dialog");
	expect(modal).toHaveTextContent("Manual input · No event is supplied");
	expect(modal).toHaveTextContent("Full access");
	expect(modal).toHaveTextContent("Host memories");
	expect(modal).toHaveTextContent(permission);
	expect(modal).toHaveTextContent(/2 drafts.*demo.*maintenance/);
	expect(modal.textContent?.includes("pick them up immediately")).toBe(markPending);
	expect(modal).not.toHaveTextContent("No work items");
	await user.click(within(modal).getByRole("button", { name: "Preview full brief" }));
	const brief = screen.getAllByRole("dialog").at(-1)!;
	expect(brief).toHaveTextContent(permission);
	expect(brief).toHaveTextContent("no event input");
	expect(brief).not.toHaveTextContent("matching event");
	expect(brief).toHaveTextContent("read the last successful version of state.json");
	expect(brief).not.toHaveTextContent("Work items, automatic publishing");
});

it("checks lost manual and stop replies by request and attempt without re-dispatch or a schedule edit", async () => {
	const { user, writes } = await invocationLibrary();
	await user.click(button("Run now"));
	const modal = screen.getByRole("dialog");
	expect(modal).toHaveTextContent("Stays paused");
	expect(modal).toHaveTextContent("No work items");
	expect(modal).toHaveTextContent("work@example.test");
	expect(modal).toHaveTextContent("Full access");
	expect(modal).toHaveTextContent("Host memories");
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	const submit = dialogAction("Run now");
	act(() => { submit.click(); submit.click(); });
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	await user.click(dialogAction("Check status"));
	await screen.findByText("Run manual");
	expect(writes).toEqual([{ path: path + "/automation-1/run-now", body: { requestId: expect.any(String), expectedRevision: 3 } }]);
	await user.click(await screen.findByRole("button", { name: "Stop run" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("manual · Attempt 0");
	await user.keyboard("{Escape}");
	expect(writes).toHaveLength(1);
	await user.click(button("Stop run"));
	await user.click(dialogAction("Stop run"));
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	await user.click(dialogAction("Check status"));
	await screen.findByText(/Stop requested. Waiting/);
	expect(writes).toHaveLength(2);
	expect(writes[1]).toEqual({ path: path + "/automation-1/runs/manual/stop", body: { expectedAttempt: 0, expectedRevision: 3, requestId: expect.any(String) } });
});

it.each([false, true])("discloses the current markPending=%s grant when confirming a retry", async markPending => {
	const { user } = await invocationLibrary("work", {
		enabled: true,
		draftGrant: { ...pendingGrant, markPending },
	});
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	await screen.findByText(/No approval is pending/);
	await user.click(button("Retry run"));
	const modal = screen.getByRole("dialog");
	expect(modal).toHaveTextContent(markPending ? "May mark its own unchanged drafts pending" : "Drafts only");
	expect(modal.textContent?.includes("pick them up immediately")).toBe(markPending);
});

it("limits an automation-originated retry while allowing Run now on the same event schedule", async () => {
	const { user } = await invocationLibrary("work", {
		automationOrigin: true, enabled: true, draftGrant: pendingGrant, rrule: "", timezone: "",
		trigger: { kind: "event", source: "ao.run.created", scope: "host", match: "all", filters: [] },
	});
	await user.click(button("Run now"));
	expect(screen.getByRole("dialog")).toHaveTextContent("pick them up immediately");
	await user.click(dialogAction("Cancel"));
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	await screen.findByText(/No approval is pending/);
	await user.click(button("Retry run"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Drafts only");
	expect(screen.getByRole("dialog")).not.toHaveTextContent("pick them up immediately");
	expect(screen.getByRole("dialog")).not.toHaveTextContent("Work items ·");
});

it("shows no draft access for a paused manual run and no permission change on its same-revision retry", async () => {
	const { user } = await invocationLibrary("work", { enabled: false, draftGrant: grant, manual: true });
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	await screen.findByText(/No approval is pending/);
	await user.click(button("Exact settings · v3"));
	expect.soft(screen.getByRole("dialog")).toHaveTextContent("No work items");
	expect.soft(screen.getByRole("dialog")).not.toHaveTextContent("Drafts only");
	back();
	await user.click(button("Retry run"));
	const retry = screen.getByRole("dialog");
	expect(retry).toHaveTextContent("Original trigger · v3");
	expect(retry).toHaveTextContent("No work items");
	expect(retry).not.toHaveTextContent("Work items ·");
});

it("shows Pending restored on retry when the original manual run opted out on the same revision", async () => {
	const { user } = await invocationLibrary("work", { enabled: true, draftGrant: pendingGrant, markPendingOverride: false });
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	await screen.findByText(/No approval is pending/);
	await user.click(button("Retry run"));
	const modal = screen.getByRole("dialog");
	expect(modal).toHaveTextContent(/Work items · Drafts only.*→ Drafts and Pending/);
	expect(modal).toHaveTextContent("pick them up immediately");
});

it("compares the original turn, keeps its history and opens it from a retry", async () => {
	const { user, writes } = await invocationLibrary();
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	await screen.findByText(/No approval is pending/);
	await user.click(button("Retry run"));
	expect(screen.getByRole("dialog")).toHaveTextContent("AO memories · Off → Host");
	expect(screen.getByRole("dialog")).toHaveTextContent("Effort · high → medium");
	expect(screen.getByRole("dialog")).toHaveTextContent("Previous effects");
	await waitFor(() => expect(dialogAction("Retry run")).toBeEnabled());
	await user.click(dialogAction("Retry run"));
	await user.click(await screen.findByRole("button", { name: "Original run · original" }));
	await screen.findByText("turn-1");
	expect(writes).toEqual([{ path: path + "/automation-1/runs/original/retry", body: { expectedRevision: 3, expectedAttempt: 1, requestId: expect.any(String) } }]);
});

it("invalidates a stale confirmation and browses archived, restored and host-wide runs", async () => {
	const { user, item, writes } = await invocationLibrary();
	await user.click(button("Run now"));
	item.revision++;
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	expect(dialogAction("Run now")).toBeDisabled();
	await user.keyboard("{Escape}");
	await user.click(button("Archive"));
	await user.click(dialogAction("Archive"));
	await screen.findByText("Archived");
	await user.click(button("Back to automations"));
	await user.click(button("Archived automations"));
	await screen.findByRole("region", { name: "Automation list" });
	await user.click(row(/Morning/));
	await user.click(await screen.findByRole("button", { name: "Restore paused" }));
	await user.click(dialogAction("Restore paused"));
	await screen.findByText("No upcoming runs");
	expect(writes.map(w => w.path)).toEqual([path + "/automation-1/archive", path + "/automation-1/restore"]);
	await user.click(button("All runs"));
	await user.click(button("Failed"));
	await user.click(await screen.findByRole("button", { name: /Failed.*original/ }));
	await screen.findByText("Run original");
	back();
	await waitFor(() => expect(button("Failed")).toHaveAttribute("aria-pressed", "true"));
});

it("blocks both launch actions for an interactive saved policy and keeps the edit link", async () => {
	const { user, item, writes } = await invocationLibrary();
	item.approvalMode = "accept-edits";
	item.revision++;
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	await waitFor(() => expect(button("Edit definition")).toBeEnabled());
	expect(button("Run now")).toBeDisabled();
	await user.click(await screen.findByRole("button", { name: /unexpectedly requested/ }));
	expect(await screen.findByRole("button", { name: "Retry run" })).toBeDisabled();
	expect(writes).toEqual([]);
});

it.each(["email", "orgId"] as const)("requires another review when fresh device %s changes on confirmation", async field => {
	const { user, fresh, writes } = await invocationLibrary();
	await user.click(button("Run now"));
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	fresh[field] = "changed";
	await user.click(dialogAction("Run now"));
	await screen.findByText(/Could not verify the reviewed login/);
	expect(dialogAction("Run now")).toBeDisabled();
	expect(writes).toEqual([]);
	await user.keyboard("{Escape}");
	await waitFor(() => expect(button("Run now")).toBeEnabled());
	await user.click(button("Run now"));
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	expect(screen.getByRole("dialog")).toHaveTextContent(fresh.email + " · " + fresh.orgId);
});

it.each(["rotated", "missing"])("blocks a %s memory key within the same scope on confirmation", async change => {
	const { user, support, writes } = await invocationLibrary();
	await user.click(button("Run now"));
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	support.agents[0].memoryKey = change === "rotated" ? "b".repeat(64) : "";
	await user.click(dialogAction("Run now"));
	await screen.findByText(/Could not verify the reviewed memory/);
	expect(writes).toEqual([]);
});

it("retains the original request after a proxy rejects redelivery", async () => {
	const { user, history, writes } = await invocationLibrary();
	await user.click(button("Run now"));
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	await user.click(dialogAction("Run now"));
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	const committed = history.shift()!;
	await user.click(dialogAction("Check status"));
	await user.click(await screen.findByRole("button", { name: "Review same request" }));
	await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
	await user.click(dialogAction("Run now"));
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	expect(writes).toEqual([writes[0], writes[0]]);
	expect(screen.getByRole("dialog")).toHaveTextContent(String(writes[0].body.requestId));
	history.unshift(committed);
	await user.click(dialogAction("Check status"));
	await screen.findByText("Run manual");
	expect(writes).toHaveLength(2);
});

it("blocks a cached default identity on failed refresh and accepts a limits-only timeout", async () => {
	const { user, fresh, writes } = await invocationLibrary("");
	for (const problemSource of ["identity", undefined, "limits"]) {
		await waitFor(() => expect(button("Run now")).toBeEnabled());
		await user.click(button("Run now"));
		await waitFor(() => expect(dialogAction("Run now")).toBeEnabled());
		Object.assign(fresh, { problem: "context deadline exceeded", problemKind: "slow", problemSource });
		await user.click(dialogAction("Run now"));
		if (problemSource === "limits") break;
		await screen.findByText(/Could not verify the reviewed login/);
		expect(writes).toEqual([]);
		await user.keyboard("{Escape}");
	}
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	await user.click(dialogAction("Check status"));
	await screen.findByText("Run manual");
	expect(writes).toHaveLength(1);
});

it.each([true, false])("edits only the saved file with AO memories %s", async useMemories => {
	const identity = { harness: "codex", accountId: account.id, model: "demo", effort: "high",
		approvalMode: "default", useMemories, memoryScope: useMemories ? "host" : "" };
	const { user, server, previews, writes } = await authoring({ ...standalone, ...identity },
		{ ...capabilities, checkpointMaxBytes: 262144, agents: [{ ...codex, memoryKey: "host" }] });
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	const toggle = screen.getByRole("switch", { name: "Pass a saved file" });
	expect(toggle).not.toBeChecked();
	await user.click(toggle);
	input("Saved file name", "../triage.json");
	expect(button("Save changes")).toBeDisabled();
	expect(screen.getByText(/plain file name/)).toBeVisible();
	input("Saved file name", "triage.json");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ ...identity, checkpointName: "triage.json" });
	expect(screen.getByText(/No checkpoint yet/)).toBeVisible();
	await user.click(button("Save changes"));
	await user.click(button("Change file handoff"));
	await screen.findByText("Next run");
	expect(writes).toEqual([{ checkpointName: "triage.json", confirmCheckpointGeneration: 0, expectedRevision: 1, requestId: expect.any(String) }]);
	expect(server.item).toMatchObject(identity);
	await user.click(button("Edit"));
	await user.click(screen.getByRole("switch", { name: "Pass a saved file" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ ...identity, checkpointName: "" });
	await user.click(button("Save changes"));
	expect(screen.getByRole("dialog")).toHaveTextContent("will be cleared");
	await user.click(button("Change file handoff"));
	await waitFor(() => expect(writes[1]).toMatchObject({ checkpointName: "", expectedRevision: 2 }));
	expect(server.item).toMatchObject(identity);
});

it("leaves old hosts editable without sending a handoff field", async () => {
	const { user, previews } = await authoring(standalone);
	await user.click(button("Edit"));
	expect(screen.getByRole("switch", { name: "Pass a saved file" })).toBeDisabled();
	expect(button("Continue")).toBeDisabled();
	expect(button("New conversation")).toHaveAttribute("aria-pressed", "true");
	await waitFor(() => expect(previews.length).toBeGreaterThan(0));
	expect(previews.at(-1)).not.toHaveProperty("checkpointName");
});

it("opens the original input version and restores focus on Back without treating it as a live report", async () => {
	const pin = { name: "state.md", runId: "previous", sessionId: "prior-owner", artifactId: "cursor",
		size: 21, sha256: "b".repeat(64), version: 2 };
	const record: RunDetail = { ...finished, run: { ...finished.run,
		checkpoint: { name: pin.name, generation: 2, status: "unchanged", inputs: [pin] } } };
	const preview = vi.spyOn(aoBridge.remotes, "previewUrl").mockResolvedValue("https://a.test/state.md");
	const { user } = await historyPage([record], url => {
		if (url.pathname.endsWith("/prior-owner")) return json({ session: { id: "prior-owner", artifactFiles: [
			{ id: "cursor", path: "state.md", name: "state.md", kind: "markdown", rawUrl: "http://host/state.md" },
		] } });
		if (url.pathname.endsWith("/prior-owner/artifact-versions"))
			return json({ versions: [{ version: 2, fileFingerprint: pin.sha256 }] });
		if (url.pathname === "/state.md" && url.searchParams.get("artifactVersion") === "2") return new Response("## Pinned state");
		return undefined;
	});
	const link = await screen.findByRole("button", { name: /state.md · v2/ });
	await user.click(link);
	expect(await screen.findByText("Pinned state")).toBeVisible();
	expect(preview).toHaveBeenCalledWith("a", "prior-owner", "http://host/state.md");
	back();
	await waitFor(() => expect(link).toHaveFocus());
});

it("retries only finalization and fences a clear without editing shared AO memories", async () => {
	const { user, writes, item } = await invocationLibrary("work", { file: true });
	await user.click(screen.getByRole("tab", { name: "Run context" }));
	expect(await screen.findByText("Work finished · Save failed")).toBeVisible();
	expect(screen.getByRole("button", { name: /state.json · v2 .*Run prior/ })).toBeVisible();
	await user.click(button("Retry save only"));
	await user.click(dialogAction("Retry save only"));
	await screen.findByText(/Output · File unchanged/);
	expect(screen.getByText(/Conversation compacted · Checkpoint saved/)).toBeVisible();
	expect(item).toMatchObject({ approvalMode: "default", useMemories: true, compactAfterSuccess: true });
	expect(writes[0]).toEqual({ path: path + "/" + item.id + "/runs/original/retry-finalization",
		body: { expectedAttempt: 1, expectedGeneration: 3, expectedRevision: 3, requestId: expect.any(String) } });
	back();
	const clear = await screen.findByRole("button", { name: "Clear run context" });
	await waitFor(() => expect(clear).toBeEnabled());
	await user.click(clear);
	expect(screen.getByRole("dialog")).toHaveTextContent("Active runs cannot restore cleared state");
	await user.click(dialogAction("Clear run context"));
	await waitFor(() => expect(writes).toHaveLength(2));
	expect(writes[1]).toEqual({ path: path + "/" + item.id + "/reset-checkpoint",
		body: { expectedGeneration: 4, expectedRevision: 3, requestId: expect.any(String) } });
	await waitFor(() => expect(screen.getAllByText(/No checkpoint yet/).length).toBeGreaterThan(0));
	expect(screen.getByText(/Host memories/)).toBeVisible();
	expect(item).toMatchObject({ approvalMode: "default", useMemories: true, continueConversation: true, compactAfterSuccess: true });
});

it("reads the selected checkpoint after the owner is gone and rejects a different head during preview", async () => {
	let reply!: (response: Response) => void;
	const preview = vi.fn(() => new Promise<Response>(resolve => { reply = resolve; }));
	const { user, item } = await invocationLibrary("work", { file: true, checkpointPreview: preview });
	await user.click(screen.getByRole("tab", { name: "Run context" }));
	const link = await screen.findByRole("button", { name: /state.json · v2 .*Run prior/ });
	await user.click(link);
	await waitFor(() => expect(preview).toHaveBeenCalledTimes(1));
	reply(json({ checkpoint: item.checkpoint, text: "retained bytes" }));
	expect(await screen.findByText("retained bytes")).toBeVisible();
	back();
	await waitFor(() => expect(link).toHaveFocus());
	await user.click(link);
	await waitFor(() => expect(preview).toHaveBeenCalledTimes(2));
	reply(json({ checkpoint: { ...item.checkpoint, generation: 4 }, text: "different head" }));
	expect(await screen.findByText(/selection changed/i)).toBeVisible();
	expect(screen.queryByText("different head")).toBeNull();
	expect(screen.queryByText("retained bytes")).toBeNull();
});

it("rejects historical checkpoint HTML renames even when the prior version is still listed", async () => {
	const pin = { name: "state.md", runId: "previous", sessionId: "prior-owner", artifactId: "cursor",
		size: 21, sha256: "b".repeat(64), version: 2 };
	const record: RunDetail = { ...finished, run: { ...finished.run,
		checkpoint: { name: pin.name, generation: 2, status: "unchanged", inputs: [pin] } } };
	vi.spyOn(aoBridge.remotes, "previewUrl").mockResolvedValue("https://a.test/report.html");
	const { user } = await historyPage([record], url => {
		if (url.pathname.endsWith("/prior-owner")) return json({ session: { id: "prior-owner", artifactFiles: [
			{ id: "cursor", path: "report.html", name: "report.html", kind: "html", rawUrl: "http://host/report.html" },
		] } });
		if (url.pathname.endsWith("/prior-owner/artifact-versions"))
			return json({ versions: [{ version: 3, fileFingerprint: "c".repeat(64) }, { version: 2, fileFingerprint: pin.sha256 }] });
		return undefined;
	});
	await user.click(await screen.findByRole("button", { name: /state.md · v2/ }));
	expect(await screen.findByText(/renamed to HTML/)).toBeVisible();
	expect(document.querySelector("iframe")).toBeNull();
});

it("orders checkpoint commits by generation and finds a held run that failed to save after a manual run", () => {
	const manifest = { name: "state.md", generation: 4, status: "ready" };
	const item = { checkpointName: manifest.name, checkpointGeneration: 4, checkpoint: manifest };
	const rows = [
		{ id: "manual", status: "completed", checkpoint: { ...manifest, generation: 2, status: "saved" } },
		{ id: "released", status: "completed", checkpoint: { ...manifest, generation: 3, status: "unchanged" } },
		{ id: "held", status: "failed", stage: "checkpoint-finalize", checkpoint: { ...manifest, status: "failed" } },
	];
	render(<ScheduleContext item={item} rows={rows} view={() => null} reader={() => null} retry={run => "Retry " + run.id} />);
	expect(screen.getByText("Latest successful run · released")).toBeVisible();
	expect(screen.getByText("Retry held")).toBeVisible();
});

const continuationCaps = { ...capabilities, checkpointMaxBytes: 262144,
	agents: [{ ...codex, continueConversation: true, compactAfterSuccess: true, memoryKey: "host" }] };

it("checks the original device login before replaying a lost conversation create", async () => {
	const { user, server, writes } = await authoring(undefined, continuationCaps);
	const login = { ...account, ...cliLogin, signedIn: true };
	server.accounts.mockImplementation(() => json({ accounts: [login] }));
	server.save.mockRejectedValueOnce(new TypeError("POST lost"));
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Keep this draft");
	await waitFor(() => expect(button(policy)).toBeEnabled());
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	await user.click(button("Continue"));
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.click(button("Create automation"));
	await screen.findByText(/Save unconfirmed/);
	expect(writes[0]).toMatchObject({ accountId: login.id, continueConversation: true });
	server.accounts.mockImplementation(() => json({ accounts: [{ ...login, email: "someone-else@example.test" }] }));
	for (let i = 0; i < 2; i++) {
		await user.click(button("Check save"));
		await screen.findByText(/login changed/);
		expect(writes).toHaveLength(1);
	}
	server.accounts.mockImplementation(() => json({ accounts: [login] }));
	await user.click(button("Check save"));
	await screen.findByText("Next run");
	expect(writes[1]).toEqual(writes[0]);
});

const retained: Automation = { ...standalone, harness: "codex", approvalMode: "default", continueConversation: true,
	checkpointName: "state.md", checkpointGeneration: 2, checkpoint: { generation: 2, name: "state.md", status: "missing",
		conversationInput: { runId: "run-1", sessionId: "first", turnId: "turn", providerTurnId: "native", turnCount: 2, driver: "codex", model: "demo", accountId: "" } } };

it.each([true, false])("checks the conversation when dropping a missing file (conversation available=%s)", async valid => {
	const { user, server, writes, previews } = await authoring(retained, continuationCaps);
	server.preview.mockImplementation(async () => valid ? json(preview) : json({ code: "CHECKPOINT_MISSING", message: "Saved turn missing." }, 409));
	await user.click(button("Edit"));
	await user.click(screen.getByRole("switch", { name: "Pass a saved file" }));
	await waitFor(() => expect(previews.at(-1)).toMatchObject({ checkpointName: "" }));
	if (!valid) {
		await screen.findByText("Saved turn missing.");
		expect(button("Save changes")).toBeDisabled();
		expect(button("Clear run context")).toBeVisible();
		return;
	}
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Change file handoff"));
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, checkpointName: "", confirmCheckpointGeneration: 2 });
	expect(server.item?.continueConversation).toBe(true);
});

it.each(["continuation", "compaction"])("does not offer reset for unavailable %s", async feature => {
	const { user, server } = await authoring({ ...retained, checkpoint: undefined, compactAfterSuccess: true },
		feature === "continuation" ? { ...continuationCaps, agents: [{ ...codex, continuationUnavailable: "Driver unsupported." }] } : continuationCaps);
	server.preview.mockImplementation(async () => json({ code: "COMPACTION_UNAVAILABLE", message: "Compaction unsupported." }, 400));
	await user.click(button("Edit"));
	await screen.findByText(feature === "continuation" ? "Driver unsupported." : "Compaction unsupported.");
	expect(screen.queryByRole("button", { name: "Clear run context" })).toBeNull();
	expect(screen.queryByText(/explicitly clear run context/)).toBeNull();
	expect(screen.getByText(feature === "continuation" ? /choose New conversation/i : /turn off Compact after each run/i)).toBeVisible();
	expect(button("Choose compatible agent")).toBeVisible();
});

it.each([false, true])("changes conversation policy independently of a saved file (file=%s)", async file => {
	const identity = { harness: "codex", accountId: account.id, approvalMode: "default", useMemories: file, memoryScope: file ? "host" : "" };
	const { user, server, writes, previews } = await authoring({ ...standalone, ...identity,
		...(file && { checkpointName: "triage.json", checkpointGeneration: 3 }) }, continuationCaps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	if (!file) expect(screen.getByText(/Clean start/)).toBeVisible();
	await user.click(button("Continue"));
	const compact = screen.getByRole("switch", { name: "Compact after each run" });
	expect(compact).not.toBeChecked();
	expect(screen.getByText(/First run ·/)).toBeVisible();
	await user.click(compact);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ ...identity, continueConversation: true, compactAfterSuccess: true });
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Compact after each run is on");
	expect(screen.getByRole("dialog")).toHaveTextContent(file ? "Host memories" : "AO memories off");
	await user.click(button("Done"));
	await user.click(button("Save changes"));
	await user.click(button("Change conversation"));
	await screen.findByText("Next run");
	expect(server.item).toMatchObject(identity);
	expect(writes[0]).toEqual({ continueConversation: true, compactAfterSuccess: true, confirmCheckpointGeneration: file ? 3 : 0,
		requestId: expect.any(String), expectedRevision: 1 });
	await user.click(button("Edit"));
	await user.click(button("New conversation"));
	expect(screen.queryByRole("switch", { name: "Compact after each run" })).toBeNull();
	expect(screen.getByRole("switch", { name: "Pass a saved file" })).toHaveAttribute("aria-checked", String(file));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Change conversation"));
	await screen.findByText("Next run");
	expect(writes[1]).toMatchObject({ continueConversation: false, compactAfterSuccess: false });
	expect(writes[1]).not.toHaveProperty("checkpointName");
	expect(server.item).toMatchObject(identity);
});

it.each([false, true])("retries a compaction-only edit after a newer model saves a turn (previously on=%s)", async on => {
	const initial = { ...standalone, harness: "codex", approvalMode: "default", accountId: account.id,
		continueConversation: true, compactAfterSuccess: on, draftGrant: pendingGrant };
	const { user, server, writes } = await authoring(initial, { ...continuationCaps, ...draftSupport });
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	expect(screen.getByRole("complementary")).toHaveTextContent("pick them up immediately");
	await user.click(screen.getByRole("switch", { name: "Compact after each run" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(screen.getByRole("complementary")).toHaveTextContent("Drafts only");
	server.save.mockRejectedValueOnce(new TypeError("PATCH lost"));
	await user.click(button("Save changes"));
	if (on) {
		expect(screen.getByRole("dialog", { name: "Turn off compaction?" })).toHaveTextContent(/queued runs.*fail before a worker starts/i);
		expect(writes).toHaveLength(0);
		await user.click(button("Turn off compaction"));
	}
	await screen.findByText(/Save unconfirmed/);
	expect(writes[0]).toEqual({ expectedRevision: 1, requestId: expect.any(String), compactAfterSuccess: !on });
	server.item = { ...initial, revision: 2, model: "small", effort: "", checkpointGeneration: 1,
		checkpoint: { generation: 1, name: "", status: "ready", conversationInput: { runId: "first", sessionId: "session",
			turnId: "turn", providerTurnId: "native", turnCount: 1, driver: "codex", model: "small", accountId: account.id } } };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	await screen.findByText(/Run first · 1 turn/);
	await waitFor(() => expect(button("Check save")).toBeEnabled());
	server.save.mockResolvedValueOnce(json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409));
	await user.click(button("Check save"));
	await screen.findByRole("dialog", { name: "Automation changed" });
	expect(writes).toEqual([writes[0], writes[0]]);
	expect(button("Apply my edits to latest")).toBeEnabled();
});

it("recovers a pending model edit when the first conversation turn arrives before Check save", async () => {
	const initial = { ...standalone, harness: "codex", accountId: account.id, approvalMode: "default", continueConversation: true };
	const { user, server, writes } = await authoring(initial, continuationCaps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	await waitFor(() => expect(button(picker)).toBeEnabled());
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Model/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: /Small/ }));
	await user.keyboard("{Escape}");
	await user.click(button(policy));
	await user.click(await screen.findByRole("menuitem", { name: /Full access/ }));
	input("Instructions", "Keep these edits");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	server.save.mockRejectedValueOnce(new TypeError("PATCH lost"));
	await user.click(button("Save changes"));
	await user.click(button("Keep checkpoint"));
	await screen.findByText(/Save unconfirmed/);
	expect(writes[0]).toMatchObject({ model: "small", confirmCheckpointGeneration: 0 });
	server.item = { ...initial, checkpointGeneration: 1, checkpoint: { generation: 1, name: "", status: "ready",
		conversationInput: { runId: "first", sessionId: "session", turnId: "turn", providerTurnId: "native",
			turnCount: 1, driver: "codex", model: "demo", accountId: account.id } } };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	await screen.findByText(/Run first · 1 turn/);
	await waitFor(() => expect(button("Check save")).toBeEnabled());
	server.accounts.mockImplementationOnce(() => json({ accounts: [{ ...account, email: "other@example.test" }] }));
	await user.click(button("Check save"));
	await screen.findByText(/Restore the reviewed login/);
	expect(writes).toHaveLength(1);
	server.save.mockResolvedValueOnce(json({ code: "CONVERSATION_INCOMPATIBLE", message: "Saved turn requires Demo." }, 409));
	await user.click(button("Check save"));
	await screen.findByText("Saved turn requires Demo.");
	expect(writes).toEqual([writes[0], writes[0]]);
	expect(screen.queryByText(/Save unconfirmed/)).toBeNull();
	expect(screen.getByLabelText("Instructions")).toBeEnabled();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep these edits");
	expect(button("Save changes")).toBeDisabled();
	expect(button("Choose compatible agent")).toBeEnabled();
});

it("keeps incompatible edits blocked until the shared picker restores a compatible model or context is cleared", async () => {
	const ref = { runId: "run-1", sessionId: "first", turnId: "turn", providerTurnId: "native", turnCount: 2,
		driver: "codex", model: "demo", accountId: account.id };
	const { user, server, writes } = await authoring({ ...standalone, harness: "codex", accountId: account.id, approvalMode: "default",
		continueConversation: true, checkpointGeneration: 2, checkpoint: { generation: 2, name: "", status: "ready", conversationInput: ref },
		latestRun: { ...completed, id: "run-1", checkpoint: { generation: 1, name: "", status: "saved", conversationOutput: ref,
			compaction: { status: "compacted" } } } }, continuationCaps);
	server.accounts.mockImplementation(() => json({ accounts: [account] }));
	await user.click(button("Edit"));
	await screen.findByText(/Compacted conversation · Run run-1/);
	await waitFor(() => expect(button(picker)).toBeEnabled());
	await user.click(button(picker));
	await user.click(await screen.findByRole("menuitem", { name: /Model/ }));
	fireEvent.click(await screen.findByRole("menuitemradio", { name: /Small/ }));
	await user.keyboard("{Escape}");
	await screen.findByText(/won’t switch to a new conversation/);
	expect(button("Save changes")).toBeDisabled();
	expect(button("Continue")).toHaveAttribute("aria-pressed", "true");
	expect(button("Clear run context")).toBeVisible();
	await user.click(button("Choose compatible agent"));
	expect(await screen.findByRole("menuitem", { name: /Model/ })).toBeVisible();
	expect(writes).toHaveLength(0);
});

it("allows a new conversation when continuation or compaction is unsupported", async () => {
	const { user, server } = await authoring({ ...standalone, harness: "codex", approvalMode: "default" },
		{ ...capabilities, agents: [{ ...codex, continueConversation: true, compactionUnavailable: "Host cannot compact." }] });
	await user.click(button("Edit"));
	await user.click(button("Continue"));
	expect(screen.getByRole("switch", { name: "Compact after each run" })).toBeDisabled();
	expect(screen.getByText("Host cannot compact.")).toBeVisible();
	server.preview.mockImplementation(async () => json({ code: "CONTINUATION_UNAVAILABLE", message: "Verified login required." }, 400));
	await screen.findByText("Verified login required.");
	expect(button("Save changes")).toBeDisabled();
	server.preview.mockImplementation(async () => json(preview));
	await user.click(button("New conversation"));
	input("Instructions", "Run fresh");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
});

it.each(["compacting", "compacted"] as const)("shows %s evidence in the inspector and frozen brief", async status => {
	const record: RunDetail = { ...finished, settings: { ...saved, continueConversation: true, compactAfterSuccess: true },
		run: { ...finished.run, stage: status, status: status === "compacting" ? "running" : "completed",
			checkpoint: { generation: 2, name: "", status: status === "compacting" ? "ready" : "saved", compaction: { status } } } };
	const { user } = await historyPage([record]);
	const message = status === "compacting" ? /Compacting conversation/ : /Conversation compacted/;
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: status === "compacting" ? /Running/ : /Three findings/ }));
	await screen.findByText(message);
	await user.click(screen.getByRole("button", { name: /Exact settings/ }));
	expect(screen.getByRole("dialog")).toHaveTextContent(message);
	expect(screen.getByRole("dialog")).toHaveTextContent("Compact after each runOn");
});

it("requires another review when a run advances the generation during confirmation", async () => {
	const initial = { ...standalone, harness: "codex", approvalMode: "default", continueConversation: true,
		checkpointGeneration: 3, checkpoint: { generation: 3, name: "", status: "empty" as const } };
	const { user, server, writes } = await authoring(initial, continuationCaps);
	await user.click(button("Edit"));
	input("Instructions", "Check the latest report");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	expect(button("Keep checkpoint")).toBeEnabled();
	server.item = { ...initial, checkpointGeneration: 4, checkpoint: { ...initial.checkpoint, generation: 4 } };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations", "a"] }); });
	await screen.findByText(/Close and review the latest checkpoint/);
	expect(button("Keep checkpoint")).toBeDisabled();
	expect(writes).toHaveLength(0);
});

const trigger: Trigger = {
	kind: "event", source: "ao.task.completed", permission: "automation.task-completions.read", scope: "demo", match: "all",
	filters: [{ field: "taskType", operator: "equals", value: { text: "implementation" } }],
};
const subscription: Automation = { ...standalone, trigger, revision: 3, rrule: "", timezone: "", nextRunAt: "0001-01-01T00:00:00Z" };
const root: Sample = {
	id: "worker:1", occurredAt: completed.scheduledFor,
	fields: {
		taskId: { text: "worker" }, taskType: { text: "implementation" }, taskLink: { text: "ao://sessions/demo/worker" },
		projectId: { text: "demo" }, outcome: { text: "completed" }, automationOrigin: { boolean: false }, epoch: { integer: 1 },
	},
};
const examples = [
	root, { ...root, id: "cancel", fields: { outcome: { text: "cancelled" } } },
	{ ...root, id: "empty", fields: { taskType: { text: "" } } }, { ...root, id: "missing", fields: null },
];
const decisions = [
	{ matched: true, reason: "matched" }, { matched: false, reason: "required" },
	{ matched: false, reason: "filter" }, { matched: false, reason: "filter" },
];
const taskEntry: Entry = {
	health: { checkedAt: completed.scheduledFor, nextPollAt: morning.nextRunAt, more: false, gaps: 0 },
	source: {
		id: "ao.task.completed", scope: "demo", permission: trigger.permission, examples,
		fields: [
			{ name: "taskType", type: "text", operators: ["equals", "differs", "contains"] },
			{ name: "epoch", type: "integer", operators: ["equals"] },
			{ name: "automationOrigin", type: "boolean", operators: ["equals", "differs"] },
		],
	},
};
const sourceList = () => json({ sources: [taskEntry, { ...taskEntry, source: { ...taskEntry.source, scope: "other" } }] });
async function choose(user: ReturnType<typeof userEvent.setup>, name: string, option: string) {
	await user.click(button(name));
	await user.click(await screen.findByRole("menuitem", { name: option }));
}

it("previews draft-only access when the event changes and restores pending access on revert", async () => {
	const { user } = await authoring({ ...subscription, draftGrant: pendingGrant }, grantCaps, url => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/events/preview")) return json({ decisions });
		return undefined;
	});
	await screen.findByText("Listening");
	await user.click(button("Edit"));
	const summary = screen.getByRole("complementary");
	expect(summary).toHaveTextContent("pick them up immediately");
	input("Value", "planning");
	expect(summary).toHaveTextContent("Drafts only");
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Drafts only");
	await user.click(button("Done"));
	input("Value", "implementation");
	expect(summary).toHaveTextContent("pick them up immediately");
	await choose(user, "Source project", "other");
	expect(summary).toHaveTextContent("Drafts only");
});

it("keeps timer and event drafts independent of the agent, memory and target and sends only the selected trigger", async () => {
	const agent = { ...deepseek, memoryStatus: "available", memoryScope: "host", memoryKey: "home" };
	const { user, writes, calls } = await authoring({ ...standalone, useMemories: true, memoryScope: "host" },
		{ ...capabilities, agents: [agent], versions: false, runDetail: false }, url => {
			if (url.pathname.endsWith("/sources")) return sourceList();
			if (url.pathname.endsWith("/events/preview")) return json({ decisions });
			return undefined;
		});
	await user.click(button("Edit"));
	input("At", "14:30");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "AO · Task completed");
	await choose(user, "Source project", "other");
	await user.click(button("Match any"));
	await user.click(button("Add filter"));
	expect(button("Save changes")).toBeDisabled();
	expect(screen.queryByText("Test filters")).toBeNull();
	await choose(user, "Field", "Epoch");
	await user.click(button("Condition"));
	expect(screen.queryByRole("menuitem", { name: "Contains" })).toBeNull();
	await user.keyboard("{Escape}");
	input("Value", "9007199254740993");
	expect(button("Save changes")).toBeDisabled();
	await choose(user, "Field", "Automation origin");
	await choose(user, "Value", "false");
	await user.click(button("Remove filter"));
	expect(button("Add filter")).toHaveFocus();
	expect(button("Match all")).toHaveAttribute("aria-pressed", "true");
	await user.click(button("Add filter"));
	input("Value", "implementation");
	await choose(user, "Trigger", "Schedule");
	expect(screen.getByLabelText("At")).toHaveValue("14:30");
	await choose(user, "Trigger", "AO · Task completed");
	expect(button("Source project")).toHaveTextContent("other");
	expect(screen.getByLabelText("Value")).toHaveValue("implementation");
	await choose(user, "Source project", "demo");
	expect(screen.getByRole("complementary")).toHaveTextContent("Host memories");
	await screen.findByText("1 of 4 examples matched.");
	await user.click(button("Save changes"));
	await screen.findByText("Listening");
	expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 1, trigger }]);
	expect(calls.filter(call => call.includes("capabilities?projectId"))).toHaveLength(0);
	expect(screen.queryByRole("tab", { name: "Run context" })).toBeNull();
	expect(screen.getByRole("tab", { name: "Checks" })).toBeVisible();
	await user.click(button("Edit"));
	await choose(user, "Trigger", "Schedule");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[1]).toMatchObject({ expectedRevision: 2, trigger: { kind: "timer" }, timezone: expect.any(String), rrule: preview.rrule });
});

it("tests only catalog examples, ignores late decisions and explains cancellations and absent or empty facts", async () => {
	const late = Promise.withResolvers<Response>();
	const bodies: unknown[] = [];
	const { user, writes, previews, calls } = await authoring(subscription, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/events/preview")) return request.json().then(body => {
			bodies.push(body);
			return bodies.length === 1 ? late.promise : json({ decisions });
		});
		return undefined;
	});
	await screen.findByText("Listening");
	await user.click(button("Edit"));
	await waitFor(() => expect(bodies).toHaveLength(1));
	input("Value", "planning");
	await user.click(button("Test filters"));
	const modal = within(screen.getByRole("dialog"));
	expect(await modal.findByText(/Would run/)).toBeVisible();
	await act(async () => late.resolve(json({ decisions: decisions.map(() => decisions[1]) })));
	expect(modal.getByText(/poll position will stay unchanged/)).toBeVisible();
	expect(modal.getByText(/Task was cancelled/)).toBeVisible();
	expect(modal.getByText("Empty")).toBeVisible();
	expect(modal.getAllByText("Missing").length).toBeGreaterThan(0);
	expect(modal.getByText(/Would run/)).toBeVisible();
	expect(bodies[0]).toEqual({ automationId: subscription.id, samples: examples, trigger });
	expect(bodies[1]).toMatchObject({ trigger: { filters: [{ value: { text: "planning" } }] } });
	await user.keyboard("{Escape}");
	await waitFor(() => expect(button("Test filters")).toHaveFocus());
	expect(previews).toHaveLength(0);
	expect(writes).toHaveLength(0);
	expect(calls.filter(call => call.startsWith("POST"))).toEqual(Array(2).fill("POST https://a.test" + path + "/events/preview"));
});

it("shows committed evidence and restores Checks focus after a run and the source task", async () => {
	let shifted = false;
	const check = { reason: "matched", runId: "run-1", event: root, eventId: root.id, stream: "ao.task.completed@demo",
		sequence: 2, revision: 2, checkedAt: completed.scheduledFor };
	const { user, onSession, disconnect } = await authoring(subscription, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/checks") && shifted && !url.searchParams.has("cursor")) return json({
			checks: [{ ...check, sequence: 3, runId: undefined, eventId: "new", event: undefined, reason: "filter" }], nextCursor: "older",
		});
		if (url.pathname.endsWith("/checks")) return json({ checks: [check, {
			...check, reason: "origin", sequence: 1, runId: undefined, event: undefined, eventId: "skip",
		}] });
		if (url.pathname.endsWith("/versions")) return json({ versions: [{ ...subscription, automationId: subscription.id, revision: 2,
			trigger: { ...trigger, filters: [{ field: "epoch", operator: "equals", value: { integer: 1 } }] } }] });
		if (url.pathname.endsWith("/runs/run-1")) return json({ run: {
			...completed, automationId: subscription.id, source: "event", revision: 2, sessionId: undefined, attemptCount: 1,
		} });
		if (url.pathname.endsWith("/sessions/worker")) return json({ session: { id: "worker", projectId: "demo" } });
		return undefined;
	});
	onSession.mockImplementation((projectId, sessionId, hostId) => router.navigate(sessionNavigateTarget(projectId, sessionId, hostId)));
	await screen.findByText("Listening");
	expect(screen.getByText(/Every 15 seconds/)).toBeVisible();
	expect(screen.getByText(/Last check ·/)).toBeVisible();
	expect(screen.getByText(/Next check ·/)).toBeVisible();
	expect(screen.queryByText("Next run")).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	await user.click(await screen.findByText("Matched · v2"));
	expect((await screen.findAllByText("epoch equals 1"))[0]).toBeVisible();
	expect(screen.getByText("Skipped · Automation origin excluded · v2")).toBeVisible();
	await user.click(button("View run run-1"));
	await screen.findByText("Run run-1");
	back();
	await waitFor(() => expect(button("View run run-1")).toHaveFocus());
	await user.click(button("View source task"));
	await screen.findByText("Linked transcript");
	expect(onSession).toHaveBeenCalledWith("demo", "worker", "a");
	shifted = true;
	await act(async () => { router.history.back(); });
	await waitFor(() => expect(button("View source task")).toHaveFocus());
	expect(screen.getByRole("tab", { name: "Checks", selected: true })).toBeVisible();
	await disconnect();
	expect(await screen.findByText(/Last known checks may be stale/)).toBeVisible();
	expect(screen.queryByText("Test filters")).toBeNull();
	expect(button("View source task")).toBeDisabled();
});

it("keeps paused and missing sources distinct from empty checks and protects unknown triggers", async () => {
	let old = false;
	const { user, server, previews, writes } = await authoring({ ...subscription, enabled: false }, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return old ? json({ code: "NOT_IMPLEMENTED" }, 404) : sourceList();
		if (url.pathname.endsWith("/checks")) return json({ checks: [] });
		return undefined;
	});
	await screen.findByText(/Polling paused/);
	expect(screen.queryByText(/Next check/)).toBeNull();
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	expect(await screen.findByText("No events checked yet")).toBeVisible();
	old = true;
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	expect(await screen.findByText(/Source unavailable/)).toBeVisible();
	expect(button("Edit")).toBeDisabled();
	expect(screen.queryByText("Test filters")).toBeNull();
	server.item = { ...subscription, revision: 4, trigger: { kind: "future" } as unknown as Trigger };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	expect(await screen.findByText(/Unknown trigger · future/)).toBeVisible();
	expect(screen.queryByText("Next run")).toBeNull();
	expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
	expect(writes).toHaveLength(0);
	expect(previews).toHaveLength(0);
});

it("creates a task subscription with typed any filters after a failed preview, without a timer or a matching sample", async () => {
	let failed = true;
	const { user, writes } = await authoring(undefined, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/events/preview")) return failed ? json({ code: "UNAVAILABLE" }, 503) :
			json({ decisions: decisions.map(() => decisions[2]) });
		return undefined;
	});
	await user.click(button("New automation"));
	input("Name", "Digest");
	input("Instructions", "Review the completed task.");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "AO · Task completed");
	await choose(user, "Source project", "demo");
	await user.click(button("Match any"));
	expect(button("Create automation")).toBeDisabled();
	await user.click(button("Add filter"));
	await choose(user, "Field", "Epoch");
	input("Value", "5");
	await user.click(button("Add filter"));
	await user.click(screen.getAllByRole("button", { name: "Field" })[1]);
	await user.click(await screen.findByRole("menuitem", { name: "Automation origin" }));
	await choose(user, "Value", "false");
	await screen.findByText("Preview unavailable.");
	expect(button("Create automation")).toBeDisabled();
	await user.click(button("Test filters"));
	failed = false;
	await user.click(button("Retry preview"));
	expect(await within(screen.getByRole("dialog")).findByText(/No examples matched/)).toBeVisible();
	await user.click(button("Done"));
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.click(button("Create automation"));
	await screen.findByText("Listening");
	expect(writes[0]).toMatchObject({ target: "standalone", harness: deepseek.harness, approvalMode: "auto", useMemories: false,
		trigger: { ...trigger, match: "any", filters: [
			{ field: "epoch", operator: "equals", value: { integer: 5 } },
			{ field: "automationOrigin", operator: "equals", value: { boolean: false } },
		] },
	});
	for (const key of ["rrule", "cron", "timezone", "projectId"]) expect(writes[0]).not.toHaveProperty(key);
});

it("edits only the read scope on a project worker and tests saved samples without launching a run", async () => {
	const item: Automation = { ...subscription, target: "worktree", projectId: "demo", useMemories: true, memoryScope: "project" };
	const caps = { ...capabilities, workspaceProjects: { demo: "Target" },
		agents: [{ ...deepseek, memoryStatus: "available", memoryScope: "project", memoryKey: "folder" }] };
	const { user, writes, previews, calls } = await authoring(item, caps, url => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/events/preview")) return json({ decisions });
		return undefined;
	});
	await screen.findByText("Listening");
	await user.click(button("Test filters"));
	expect(await screen.findByText("1 of 4 examples matched.")).toBeVisible();
	await user.click(button("Done"));
	expect(writes).toHaveLength(0);
	await user.click(button("Edit"));
	await choose(user, "Source project", "other");
	await screen.findByText("1 of 4 examples matched.");
	expect(screen.getByRole("complementary")).toHaveTextContent("Project memories");
	await user.click(button("Save changes"));
	await screen.findByText("Listening");
	expect(writes).toEqual([{ trigger: { ...trigger, scope: "other" }, expectedRevision: 3, requestId: expect.any(String) }]);
	expect(calls.some(call => call.includes("projectId=other"))).toBe(false);
	expect(previews).toHaveLength(0);
});

it("can resume and edit the only paused subscriber when its last poll failed", async () => {
	const { user, writes } = await authoring({ ...subscription, enabled: false }, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [{ ...taskEntry, health: { ...taskEntry.health, failure: "read_failed" } }] });
		if (url.pathname.endsWith("/events/preview")) return json({ decisions });
		return undefined;
	});
	await screen.findByText(/Check failed · read_failed/);
	expect(screen.queryByText(/Source unavailable/)).toBeNull();
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	expect(button("Edit")).toBeEnabled();
	await user.click(button("Resume"));
	await waitFor(() => expect(dialogAction("Resume")).toBeEnabled());
	await user.click(dialogAction("Resume"));
	await screen.findByText("Listening");
	expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 3, enabled: true }]);
	await user.click(button("Edit"));
	expect(await screen.findByText(/Check failed · read_failed/)).toBeVisible();
	input("Value", "planning");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Listening");
	expect(writes[1]).toMatchObject({ trigger: { scope: "demo", filters: [{ value: { text: "planning" } }] } });
});

it("can subscribe to a verified source whose last poll failed", async () => {
	const { user, writes } = await authoring(undefined, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [{ ...taskEntry, health: { ...taskEntry.health, failure: "read_failed" } }] });
		if (url.pathname.endsWith("/events/preview")) return json({ decisions });
		return undefined;
	});
	await user.click(button("New automation"));
	input("Name", "Replacement");
	input("Instructions", "Check completions");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "AO · Task completed");
	await choose(user, "Source project", "demo");
	await waitFor(() => expect(button("Create automation")).toBeEnabled());
	await user.click(button("Create automation"));
	await screen.findByText("Listening");
	expect(writes[0]).toMatchObject({ trigger: { ...trigger, filters: [] } });
});

it.each(["archived", "__standalone__"])("verifies the source workspace before leaving Checks for a task in %s", async project => {
	const event = { ...root, fields: { ...root.fields, projectId: { text: project }, taskLink: { text: "ao://sessions/" + project + "/worker" } } };
	const { user, onSession, calls } = await authoring(subscription, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return sourceList();
		if (url.pathname.endsWith("/checks")) return json({ checks: [{ sequence: 1, reason: "filter", eventId: event.id, event,
			revision: 1, stream: "ao.task.completed@" + project, checkedAt: completed.scheduledFor }] });
		if (url.pathname.endsWith("/sessions/worker")) return json({ session: { id: "worker", projectId: project === "archived" ? project : "" } });
		if (url.pathname.endsWith("/projects/archived")) return json({ projects: [{ id: "archived" }] });
		return undefined;
	});
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	await user.click(await screen.findByText("Skipped · Filters did not match · v1"));
	await user.click(button("View source task"));
	if (project === "archived") {
		expect(await screen.findByText(/Restore the archived project/)).toBeVisible();
		expect(onSession).not.toHaveBeenCalled();
		expect(screen.getByRole("tab", { name: "Checks", selected: true })).toBeVisible();
	} else {
		await waitFor(() => expect(onSession).toHaveBeenCalledWith(project, "worker", "a"));
		expect(calls.some(call => call.endsWith("/projects/archived"))).toBe(false);
	}
	expect(calls).toContain("GET https://a.test/api/v1/sessions/worker");
});

it.each(["retry", "event"] as const)("separates retained input from the saved definition after a source change for %s", async source => {
	const detail: RunDetail = {
		...finished,
		run: { ...finished.run, source, revision: 2, ...(source === "retry" ? { retryOf: "original" } : { releasedFrom: 1 }) },
		settings: { ...saved, revision: 2, trigger: { ...trigger, scope: "project-b" }, rrule: "", timezone: "" },
		brief: JSON.stringify({ trigger: { automationId: saved.automationId, runId: completed.id, source, revision: 2,
			event: { ...root, source: trigger.source, scope: "project-a" } } }),
	};
	const { user } = await historyPage([detail]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	expect(await screen.findByText(/Event input · ao.task.completed · project-a/)).toBeVisible();
	expect(screen.getByText(/Saved definition · v2 · ao.task.completed · project-b/)).toBeVisible();
	await user.click(button("Exact settings · v2"));
	const dialog = within(screen.getByRole("dialog"));
	expect(dialog.getByText(/Event input · ao.task.completed · project-a/)).toBeVisible();
	expect(dialog.queryByText("Schedule trigger")).toBeNull();
	expect(dialog.getByText(source === "retry" ? "Retry trigger" : "Released trigger")).toBeVisible();
});

it.each([undefined, "invalid JSON", JSON.stringify({ trigger: { runId: "other", event: { source: trigger.source, scope: "wrong", id: "wrong" } } })])(
	"keeps unknown retry input neutral for unavailable or unrelated briefs (%s)", async brief => {
	const { user } = await historyPage([{ ...finished, run: { ...finished.run, source: "retry", retryOf: "original" },
		brief, settings: { ...saved, trigger, rrule: "", timezone: "" } }]);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	expect(await screen.findByText("Retry input unavailable")).toBeVisible();
	expect(screen.getByText(/Saved definition · v1 · ao.task.completed · demo/)).toBeVisible();
});

const grantCaps = { ...capabilities, draftGrantHostId: "host", workspaceUpdates: true, workspaceProjects: { demo: "Demo" } };
const grant = { hostId: "host", projectId: "demo", laneId: "maintenance", maxDrafts: 3, expiresAt: "2099-01-01T00:00:00Z",
	lead: { agent: deepseek.harness, agentConfig: { model: "demo", permissions: "default", effort: "medium" } } };

const pendingToggle = () => screen.getByRole("switch", { name: "Move own drafts to Pending" });

it("reviews a saved Pending grant, cancels with Back, then revokes without changing tool approval", async () => {
	const { user, server, previews, writes } = await authoring({ ...standalone, draftGrant: grant }, { ...grantCaps, markPending: true });
	await user.click(button("Edit"));
	await waitFor(() => expect(pendingToggle()).toBeEnabled());
	expect(pendingToggle()).not.toBeChecked();
	await user.click(pendingToggle());
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(previews.at(-1)).toMatchObject({ draftGrant: { ...grant, markPending: true }, approvalMode: standalone.approvalMode });
	await user.click(button("Save changes"));
	const dialog = screen.getByRole("dialog");
	expect(dialog).toHaveTextContent(/Tool approval policy.*Planning.*Auto Merge off.*without asking you again/);
	back();
	expect(writes).toHaveLength(0);
	await waitFor(() => expect(button("Save changes")).toHaveFocus());
	await user.click(button("Save changes"));
	await user.click(button("Allow and save"));
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, draftGrant: { ...grant, markPending: true } });
	await user.click(button("Edit"));
	await user.click(pendingToggle());
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[1]).toMatchObject({ draftGrant: grant });
	expect(writes[1].draftGrant).not.toHaveProperty("markPending");
	expect(server.item?.approvalMode).toBe(standalone.approvalMode);
});

it("requires reapproval when the same grant covers new instructions", async () => {
	const { user, writes } = await authoring({ ...standalone, draftGrant: pendingGrant }, { ...grantCaps, markPending: true });
	await user.click(button("Edit"));
	input("Instructions", "Review revised instructions");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	expect(button("Allow and save")).toBeEnabled();
	await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
	expect(writes).toHaveLength(0);
	await user.click(button("Save changes"));
	await user.click(button("Allow and save"));
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0]).toMatchObject({ prompt: "Review revised instructions", draftGrant: pendingGrant });
	expect(writes[0]).not.toHaveProperty("approvalMode");
});

it.each([false, true])("shows and saves the edited destination if the host loses Pending support (existing grant %s)", async existing => {
	const { user, server, previews, writes } = await authoring({ ...standalone, draftGrant: existing ? pendingGrant : undefined }, { ...grantCaps, markPending: true });
	server.lanes.push({ id: "other", name: "Other", projectId: "demo", paused: false });
	await user.click(button("Edit"));
	if (!existing) {
		await user.click(screen.getByRole("switch", { name: "Create work items" }));
		await user.click(button("Destination project"));
		await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	}
	await waitFor(() => expect(button("Destination lane")).toBeEnabled());
	await user.click(button("Destination lane"));
	await user.click(await screen.findByRole("menuitem", { name: "Other" }));
	expect(pendingToggle()).not.toBeChecked();
	await user.click(pendingToggle());
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Other (other)");
	server.caps = { ...grantCaps, markPending: false };
	await user.click(button("Allow and save"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	expect(writes).toHaveLength(0);
	expect(pendingToggle()).toBeDisabled();
	expect(pendingToggle()).not.toBeChecked();
	expect(button("Destination lane")).toHaveTextContent("Other");
	const summary = screen.getByRole("complementary");
	expect(summary).toHaveTextContent(/Drafts only.*Project demo · Lane other/);
	expect(summary).not.toHaveTextContent("pick them up immediately");
	const expected = previews.at(-1)?.draftGrant;
	expect(expected).toMatchObject({ projectId: "demo", laneId: "other" });
	expect(expected).not.toHaveProperty("markPending");
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0].draftGrant).toEqual(expected);
});

it.each([true, false])("overrides Pending for one run with saved markPending=%s", async markPending => {
	const { user, writes, item } = await invocationLibrary("work", { enabled: true, draftGrant: { ...pendingGrant, markPending } });
	await user.click(button("Run now"));
	await waitFor(() => expect(pendingToggle()).toBeEnabled());
	expect(pendingToggle().getAttribute("aria-checked")).toBe(String(markPending));
	await user.click(pendingToggle());
	const dialog = screen.getByRole("dialog");
	expect(dialog.textContent?.includes("without asking you again")).toBe(!markPending);
	const run = within(dialog).getByRole("button", { name: "Run now" });
	await waitFor(() => expect(run).toBeEnabled());
	await user.click(run);
	await waitFor(() => expect(writes).toHaveLength(1));
	expect(writes[0].body).toEqual({ requestId: expect.any(String), expectedRevision: 3, markPendingOverride: !markPending });
	expect(item.draftGrant?.markPending).toBe(markPending);
	await waitFor(() => expect(dialogAction("Check status")).toBeEnabled());
	await user.click(dialogAction("Check status"));
	await screen.findByText("Run manual");
	expect(writes).toHaveLength(1);
});

it("opts in separately, checks the reviewed lane and revokes draft creation without changing the scheduled worker", async () => {
	const { user, previews, writes, server } = await authoring({ ...standalone, effort: "" }, grantCaps);
	await user.click(button("Edit"));
	const toggle = () => screen.getByRole("switch", { name: "Create work items" });
	expect(toggle()).not.toBeChecked();
	await user.click(toggle());
	expect(button("Save changes")).toBeDisabled();
	await user.click(button("Destination project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	await waitFor(() => expect(button("Destination lane")).toBeEnabled());
	await user.click(button("Destination lane"));
	await user.click(await screen.findByRole("menuitem", { name: /Maintenance · Paused/ }));
	await screen.findByText(/This lane is paused/);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	const expected = { ...grant, maxDrafts: 1, expiresAt: expect.any(String) };
	expect(previews.at(-1)).toMatchObject({ draftGrant: expected, target: "standalone", approvalMode: "auto", harness: deepseek.harness });
	expect(previews.at(-1)).not.toHaveProperty("projectId");
	await user.click(button("Preview full brief"));
	expect(screen.getByRole("dialog")).toHaveTextContent(/Drafts only.*Planning.*human approval/);
	back();
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0]).toEqual({ requestId: expect.any(String), expectedRevision: 1, draftGrant: expected });
	await user.click(button("Edit"));
	await user.click(button("Project"));
	expect(toggle()).not.toBeChecked();
	await user.click(button("No repository"));
	expect(toggle()).not.toBeChecked();
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await waitFor(() => expect(previews.at(-1)).toMatchObject({ revokeDraftGrant: true }));
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(server.item?.draftGrant).toBeUndefined();
	expect(writes[1]).toEqual({ requestId: expect.any(String), expectedRevision: 2, revokeDraftGrant: true });
});

it("limits an edited Pending grant to drafts in the preview, brief and saved request", async () => {
	const { user, previews, writes } = await authoring({ ...standalone, draftGrant: pendingGrant }, grantCaps);
	await user.click(button("Edit"));
	input("Drafts per run including retries", "3");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	const { markPending: _, ...drafts } = pendingGrant;
	const expected = { ...drafts, maxDrafts: 3 };
	expect(previews.at(-1)?.draftGrant).toEqual(expected);
	await user.click(button("Preview full brief"));
	const brief = screen.getByRole("dialog");
	expect(brief).toHaveTextContent(/Drafts only.*3 drafts.*human approval/);
	expect(brief).not.toHaveTextContent("pick them up immediately");
	back();
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[0].draftGrant).toEqual(expected);
});

it("fixes the project owner and blocks invalid lanes or archived draft destinations", async () => {
	const { user, server } = await authoring({ ...standalone, target: "worktree", projectId: "demo",
		draftGrant: { ...grant, laneId: "gone" } }, grantCaps);
	await user.click(button("Edit"));
	expect(screen.queryByRole("button", { name: "Destination project" })).toBeNull();
	await screen.findByText(/This lane is no longer available/);
	input("Name", "Rename");
	expect(button("Save changes")).toBeDisabled();
	server.caps = { ...grantCaps, workspaceProjects: {} };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["automations"] }); });
	await screen.findByText(/Destination project is archived/);
	expect(button("Save changes")).toBeDisabled();
});

it.each([true, false])("separates manual run permissions from the saved draft-only version (enabled=%s)", async enabled => {
	const version = { ...saved, enabled, draftGrant: grant };
	const { user } = await historyPage([{ ...finished, settings: version,
		run: { ...finished.run, source: "manual", markPendingOverride: enabled ? true : undefined } }],
		url => url.pathname.endsWith("/versions") ? json({ versions: [version] }) : undefined);
	await user.click(screen.getByRole("tab", { name: "Runs" }));
	await user.click(await screen.findByRole("button", { name: /Three findings/ }));
	await user.click(await screen.findByText("Exact settings · v1"));
	const brief = screen.getByRole("dialog");
	expect(brief).toHaveTextContent(enabled ? "pick them up immediately" : "No work items");
	expect(brief).not.toHaveTextContent("Drafts await human approval");
	back();
	back();
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	await user.click(await screen.findByRole("button", { name: /Version 1/ }));
	expect(screen.getByRole("dialog")).toHaveTextContent("Drafts await human approval");
	expect(screen.getByRole("dialog")).not.toHaveTextContent("pick them up immediately");
});

it("compares draft grants by value across a rename and a real permission change", async () => {
	const initial = { ...saved, draftGrant: grant };
	const renamed = { ...initial, revision: 2, displayName: "Renamed", draftGrant: structuredClone(grant) };
	const updated = { ...renamed, revision: 3, draftGrant: { ...grant, markPending: true } };
	const { user } = await historyPage([finished], url => url.pathname.endsWith("/versions") ?
		json({ versions: [updated, renamed, initial] }) : undefined);
	await user.click(screen.getByRole("tab", { name: "Versions" }));
	const titleOnly = await screen.findByRole("button", { name: /Version 2/ });
	expect(titleOnly).toHaveTextContent("Name");
	expect(titleOnly).not.toHaveTextContent("Draft creation");
	await user.click(screen.getByRole("button", { name: /Version 3.*Draft creation/ }));
	expect(screen.getByRole("dialog")).toHaveTextContent(/Drafts only.*→ May mark its own unchanged drafts pending/);
});

it("keeps original draft receipts on a failed run and distinguishes changed, deleted and denied items", async () => {
	const drafts = ["changed", "deleted", "denied", "refused"].map(itemId => ({
		markedPendingAt: itemId === "changed" ? completed.scheduledFor : undefined,
		changedDraftRefusedAt: itemId === "deleted" || itemId === "refused" ? completed.scheduledFor : undefined,
		automationId: standalone.id, revision: 1, originalRunId: finished.run.id, runId: finished.run.id, sessionId: "worker",
		hostId: "host", projectId: "demo", laneId: "maintenance", itemId, itemRevision: 1, createdAt: completed.scheduledFor, requestId: itemId, link: "/ignored",
	}));
	const settings = { lead: grant.lead, taskAgents: [], mode: "chat", taskType: "planning", autoReview: false };
	const { user, calls } = await historyPage([{ ...finished, drafts, settings: { ...saved, draftGrant: { ...grant, markPending: true } },
		run: { ...finished.run, status: "failed" }, turn: { ...finished.turn!, outcome: "failed", error: "Failed after proposals" } }], url => {
		if (url.pathname.endsWith("/work-queue")) return json({ queue: { projectId: "demo", running: false, revision: 1 },
			lanes: [{ id: "moved", name: "Maintenance", maxConcurrency: 2, projectId: "demo", paused: false }], items: [], defaults: settings });
		if (url.pathname.endsWith("/changed")) return json({ item: { projectId: "demo", id: "changed", revision: 3, title: "Updated",
			settings, prompt: "Review the proposed fix", phase: "pending", state: "pending", laneId: "moved", createdAt: completed.scheduledFor, raisedByAgent: { sessionId: "worker", runId: finished.run.id } } });
		if (url.pathname.endsWith("/refused")) return json({ item: { projectId: "demo", id: "refused", title: "Edited draft",
			revision: 2, draft: true, state: "pending", laneId: "maintenance", createdAt: completed.scheduledFor,
			raisedByAgent: { sessionId: "worker", runId: finished.run.id } } });
		if (url.pathname.endsWith("/deleted")) return json({ code: "WORK_ITEM_NOT_FOUND" }, 404);
		if (url.pathname.endsWith("/denied")) return json({ code: "FORBIDDEN", message: "Access denied" }, 403);
		return undefined;
	}, grantCaps);
	await user.click(await screen.findByRole("button", { name: /Failed after proposals/ }));
	await screen.findByText("4 drafts created");
	const deleted = (await screen.findByText(/since been deleted/)).parentElement!;
	const refusal = within(deleted).getByRole("note");
	expect(refusal).toHaveTextContent(/Approval refused/);
	expect(refusal).toHaveTextContent(new Date(completed.scheduledFor).toLocaleString());
	expect(deleted).not.toHaveTextContent(/needs to approve|Waiting for human approval/);
	expect(await screen.findByRole("button", { name: /Edited draft.*Waiting for human approval/ })).toBeVisible();
	await screen.findByText(/The queue is stopped/);
	await screen.findByText(/Approved by run/);
	expect(await screen.findByText(/Now · Pending · v3 · Lane moved/)).toBeVisible();
	expect(await screen.findByText(/since been deleted/)).toBeVisible();
	expect(await screen.findByText(/Access denied/)).toBeVisible();
	expect(screen.getAllByText("Open work item")).toHaveLength(2);
	expect(calls.some(call => call.includes("/ignored"))).toBe(false);
	const link = screen.getByRole("button", { name: /Updated.*Open work item/ });
	await user.click(link);
	await screen.findByRole("dialog", { name: "Work item" });
	back();
	await waitFor(() => expect(link).toHaveFocus());
	await user.click(link);
	await screen.findByRole("dialog", { name: "Work item" });
	await act(async () => { await router.navigate({ to: "/host/$hostId/automations", params: { hostId: "b" } }); });
	await screen.findByText("1 automation");
	expect(screen.queryByText("Open work item")).toBeNull();
	expect(screen.queryByRole("dialog", { name: "Work item" })).toBeNull();
	expect(calls.some(call => call.includes("b.test/api/v1/projects/demo/work-queue"))).toBe(false);
});

it("rechecks the saved lane before dispatch and preserves the edits on denial", async () => {
	const { user, server, writes } = await authoring({ ...standalone, draftGrant: grant }, grantCaps);
	await user.click(button("Edit"));
	const limit = await screen.findByLabelText("Drafts per run including retries");
	fireEvent.change(limit, { target: { value: "2" } });
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	const prior = server.lanes;
	server.lanes = [];
	await user.click(button("Save changes"));
	await screen.findByText(/This lane is no longer available/);
	expect(writes).toEqual([]);
	server.lanes = prior;
	await user.click(button("Refresh lanes"));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	server.save.mockResolvedValueOnce(json({ code: "FORBIDDEN", message: "Draft permission denied" }, 403));
	await user.click(button("Save changes"));
	await screen.findByText(/Draft permission denied/);
	expect(writes).toHaveLength(1);
	expect(limit).toHaveValue(2);
	expect(server.item?.draftGrant?.maxDrafts).toBe(3);
});

it("can revoke alone when the saved login is gone, without bypassing checks on other edits", async () => {
	const { user, writes } = await authoring({ ...standalone, accountId: "lost", draftGrant: grant },
		{ ...grantCaps, agents: [{ ...deepseek, unavailable: "Login missing" }] });
	await user.click(button("Edit"));
	await user.click(screen.getByRole("switch", { name: "Create work items" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	input("Name", "Another edit");
	expect(button("Save changes")).toBeDisabled();
	input("Name", standalone.displayName);
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 1, revokeDraftGrant: true }]);
});

it("sends an identical grant in preview and PATCH after reselecting the lane in the new workspace", async () => {
	const saved = { ...grant, maxDrafts: 1, expiresAt: "2099-01-01T00:00:00.000Z" };
	const { user, previews, writes } = await authoring({ ...standalone, draftGrant: saved }, grantCaps);
	await user.click(button("Edit"));
	await user.click(button("Project"));
	await user.click(button("Choose project"));
	await user.click(await screen.findByRole("menuitem", { name: /Demo · demo/ }));
	const toggle = screen.getByRole("switch", { name: "Create work items" });
	expect(toggle).not.toBeChecked();
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(toggle);
	await waitFor(() => expect(button("Destination lane")).toBeEnabled());
	await user.click(button("Destination lane"));
	await user.click(await screen.findByRole("menuitem", { name: /Maintenance · Paused/ }));
	input("Expires (local time)", localExpiry(saved.expiresAt));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	const expected = { target: "worktree", projectId: "demo", draftGrant: saved };
	expect(previews.at(-1)).toMatchObject(expected);
	await user.click(button("Save changes"));
	await user.click(button("Change workspace"));
	await screen.findByText("Next run");
	expect(writes[0]).toMatchObject(expected);
});

it("keeps the latest workspace grant in a title-only PATCH after a concurrent move", async () => {
	const { user, server, writes } = await authoring(standalone, grantCaps);
	await user.click(button("Edit"));
	input("Name", "Renamed");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	server.item = { ...standalone, projectId: "demo", target: "worktree", revision: 2, draftGrant: grant };
	server.save.mockResolvedValueOnce(json({ code: "AUTOMATION_REVISION_CONFLICT", message: "Changed" }, 409));
	await user.click(button("Save changes"));
	await user.click(await screen.findByRole("button", { name: "Apply my edits to latest" }));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[1]).toEqual({ displayName: "Renamed", requestId: expect.any(String), expectedRevision: 2 });
	expect(server.item.draftGrant).toEqual(grant);
});

it.each([true, false])("reconciles an expired Pending grant after a lost reply (committed %s)", async committed => {
	const { user, server, writes } = await authoring({ ...standalone, draftGrant: grant }, { ...grantCaps, markPending: true });
	const save = server.save.getMockImplementation()!;
	server.save.mockImplementationOnce(async body => {
		if (committed) await save(body);
		throw new TypeError("lost reply");
	}).mockImplementationOnce(async () => committed ? json({ automation: server.item }) :
		json({ code: "INVALID_DRAFT_GRANT", message: "Host rejected the expired grant" }, 400));
	await user.click(button("Edit"));
	const now = Date.now;
	const expiry = "Expires (local time)";
	input(expiry, localExpiry(new Date(now() + 5 * 60_000).toISOString()));
	await waitFor(() => expect(pendingToggle()).toBeEnabled());
	await user.click(pendingToggle());
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await user.click(button("Allow and save"));
	await screen.findByText(/Save unconfirmed/);
	vi.spyOn(Date, "now").mockImplementation(() => now() + 10 * 60_000);
	await waitFor(() => expect(button("Check save")).toBeEnabled());
	await user.click(button("Check save"));
	expect(writes).toHaveLength(1);
	expect(writes[0]).toMatchObject({ draftGrant: { markPending: true } });
	await user.click(button("Allow and save"));
	await waitFor(() => expect(writes).toEqual([writes[0], writes[0]]));
	if (committed) await screen.findByText("Next run");
	else {
		await screen.findByText(/Host rejected the expired grant/);
		expect(screen.getByLabelText(expiry)).toBeEnabled();
		expect(button("Save changes")).toBeDisabled();
	}
	expect(screen.queryByText(/Save unconfirmed/)).toBeNull();
});

it("unlocks an expired draft grant only after a definitive Check save rejection", async () => {
	const { user, server, writes } = await authoring({ ...standalone, draftGrant: grant }, grantCaps);
	server.save.mockRejectedValueOnce(new TypeError("connection lost"))
		.mockResolvedValueOnce(json({ code: "INVALID_DRAFT_GRANT", message: "Rate limited" }, 429))
		.mockResolvedValueOnce(json({ code: "INVALID_DRAFT_GRANT", message: "Host rejected the expired grant" }, 400));
	await user.click(button("Edit"));
	const expiry = "Expires (local time)";
	const prompt = "Keep this edit while renewing access";
	const now = Date.now;
	const short = localExpiry(new Date(now() + 5 * 60_000).toISOString());
	input("Instructions", prompt);
	input(expiry, short);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText(/Save unconfirmed/);
	vi.spyOn(Date, "now").mockImplementation(() => now() + 10 * 60_000);
	await user.click(button("Check save"));
	await screen.findByText(/Rate limited/);
	expect(screen.getByLabelText(expiry)).toBeDisabled();
	expect(screen.getByText(/Save unconfirmed/)).toBeVisible();
	await user.click(button("Check save"));
	await screen.findByText(/Host rejected the expired grant/);
	expect(writes).toEqual([writes[0], writes[0], writes[0]]);
	expect(screen.queryByText(/Save unconfirmed/)).toBeNull();
	expect(screen.getByLabelText("Instructions")).toHaveValue(prompt);
	expect(screen.getByLabelText(expiry)).toBeEnabled();
	expect(button("Save changes")).toBeDisabled();
	const renewed = localExpiry(new Date(now() + 60 * 60_000).toISOString());
	input(expiry, renewed);
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await screen.findByText("Next run");
	expect(writes[3]).toEqual({ requestId: expect.any(String), expectedRevision: 1, prompt,
		draftGrant: { ...grant, expiresAt: new Date(renewed).toISOString() } });
	expect(writes[3].requestId).not.toBe(writes[0].requestId);
});

const rootScope = "a".repeat(64);
const workflowId = "9007199254740993";
const workflowScope = rootScope + "." + workflowId;
const workflowHealth = { succeededAt: morning.createdAt, checkedAt: morning.createdAt, more: false, gaps: 0 };
const workflowSamples = ["failure", "success"].map((conclusion, i) => ({
	id: "123/" + (i + 1), occurredAt: morning.createdAt,
	fields: { runId: { text: "123" }, attempt: { integer: i + 1 }, workflowId: { text: "1" }, conclusion: { text: conclusion },
		branch: { text: "main" }, event: { text: "push" }, runLink: { text: "https://github.com/org/app/actions/runs/123/attempts/" + (i + 1) } },
}));
const githubRoot: Entry = {
	health: { gaps: 0, more: false },
	source: { id: "github.workflow.completed", permission: "automation.github-actions.read", resource: "org/app",
		scope: rootScope, discoverWorkflows: true, examples: workflowSamples,
		fields: ["conclusion", "branch", "event", "runLink"].map(name => ({ name, type: "text", operators: ["equals", "differs"] })) },
};
const githubChild: Entry = { health: workflowHealth, source: { ...githubRoot.source, scope: workflowScope, workflowId, discoverWorkflows: false } };
const githubTrigger: Trigger = { kind: "event", source: githubRoot.source.id, permission: githubRoot.source.permission, scope: workflowScope,
	match: "all", filters: [{ field: "conclusion", operator: "equals", value: { text: "failure" } }] };

const githubDecisions = [{ reason: "matched", matched: true }, { reason: "filter", matched: false }];
function githubDiscovery(url: URL, request: Request) {
	if (url.pathname.endsWith("/events/preview")) return json({ decisions: githubDecisions });
	if (url.pathname.endsWith("/sources")) return json({ sources: [githubRoot] });
	if (url.pathname.endsWith("/workflows")) return request.json().then(body => {
		expect(body.scope).toBe(rootScope);
		if (body.kind === "repositories") return json({ health: workflowHealth, repositories: [{ id: "42", scope: rootScope, name: "org/app" }] });
		return json({ health: workflowHealth, repository: "org/app", repositoryId: "42",
			workflows: [{ id: workflowId, scope: workflowScope, name: "Build", path: "build.yml" }] });
	});
	return undefined;
}

it("can resume and edit a paused GitHub workflow with only its repository in the catalog", async () => {
	const { user, writes } = await authoring({ ...subscription, enabled: false, trigger: githubTrigger }, capabilities, githubDiscovery);
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	expect(button("Edit")).toBeEnabled();
	await user.click(button("Resume"));
	await waitFor(() => expect(dialogAction("Resume")).toBeEnabled());
	await user.click(dialogAction("Resume"));
	await waitFor(() => expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 3, enabled: true }]));
	await screen.findByRole("button", { name: "Pause" });
	await user.click(button("Edit"));
	await waitFor(() => expect(button("Workflow")).toHaveTextContent("Build · build.yml"));
	await choose(user, "Value", "success");
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await waitFor(() => expect(writes[1]).toMatchObject({ trigger: { scope: workflowScope, filters: [{ value: { text: "success" } }] } }));
});

it("binds a verified GitHub workflow to a standalone target and previews the host's failure match and successful skip", async () => {
	let samples: Sample[] = [];
	const { user, writes } = await authoring(undefined, capabilities, (url, request) => {
		if (url.pathname.endsWith("/events/preview")) return request.json().then(body => {
			samples = body.samples;
			return json({ decisions: githubDecisions });
		});
		return githubDiscovery(url, request);
	});
	await user.click(button("New automation"));
	input("Name", "Build follow-up");
	input("Instructions", "Investigate this failure.");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "GitHub · Workflow completed");
	await screen.findByRole("button", { name: "Repository" });
	await choose(user, "Repository", "org/app");
	await screen.findByRole("button", { name: "Workflow" });
	await choose(user, "Workflow", "Build · build.yml");
	await user.click(button("Add filter"));
	await choose(user, "Value", "failure");
	await user.click(button("Test filters"));
	const modal = within(screen.getByRole("dialog"));
	await modal.findByText(/Would run/);
	expect(modal.getByText(/Skipped/)).toBeVisible();
	expect(modal.getByText("success")).toBeVisible();
	expect(samples.map(s => s.fields?.workflowId.text)).toEqual([workflowId, workflowId]);
	await user.click(button("Done"));
	await user.click(button("Create automation"));
	await waitFor(() => expect(writes[0]).toMatchObject({ target: "standalone", trigger: githubTrigger }));
	expect(writes[0]).not.toHaveProperty("rrule");
});

it("requires explicit gap review, sends the reviewed count and disables source actions after disconnect", async () => {
	const resyncs: unknown[] = [];
	const { user, disconnect } = await authoring({ ...subscription, trigger: githubTrigger }, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [githubRoot,
			{ ...githubChild, health: { ...workflowHealth, gaps: 3, resyncRequired: !resyncs.length } }] });
		if (url.pathname.endsWith("/resync")) return request.json().then(body => { resyncs.push(body); return json({ ...workflowHealth, gaps: 3 }); });
		return undefined;
	});
	await user.click(await screen.findByRole("button", { name: "Event sources" }));
	await user.click(button("Review resync"));
	expect(screen.getByRole("dialog")).toHaveTextContent("Missed events will not be replayed");
	await user.keyboard("{Escape}");
	expect(resyncs).toHaveLength(0);
	await user.click(button("Review resync"));
	await user.click(button("Resume from now"));
	await screen.findByText(/Resync accepted/);
	await screen.findByText("Awaiting a successful check");
	expect(resyncs).toEqual([{ source: githubTrigger.source, scope: workflowScope, expectedGaps: 3 }]);
	await disconnect();
	for (const b of screen.getAllByRole("button", { name: "Check access" })) expect(b).toBeDisabled();
});

it("authors a merge rule and distinguishes provider confirmation from observation in preview and Checks", async () => {
	const scope = "github.com/acme/widgets";
	const source = "ao.pr.merged";
	const permission = "automation.pr-merges.read";
	const samples = ["ao", "external", "ao", "unknown"].map((text, i) => ({
		id: "merge-" + i, occurredAt: root.occurredAt, fields: {
			repository: { text: scope }, prNumber: { integer: 431 + i }, attribution: { text },
			targetBranch: { text: i === 2 ? "release" : "main" }, stackLayer: { integer: 2 },
			mergeCommit: { text: "a".repeat(40) }, prLink: { text: "https://" + scope + "/pull/" + (431 + i) },
		},
	}));
	const entry = { health: taskEntry.health, source: { id: source, permission, scope, examples: samples,
		fields: [{ name: "targetBranch", type: "text", operators: ["equals", "differs"] }] } };
	const saved = { ...subscription, trigger: { ...trigger, source, scope, permission,
		filters: [{ field: "targetBranch", operator: "equals" as const, value: { text: "main" } }] } };
	const { user } = await authoring(saved, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [taskEntry, entry] });
		if (url.pathname.endsWith("/events/preview")) return json({ decisions: [...decisions.slice(0, 3), { reason: "uncertain", matched: false }] });
		if (url.pathname.endsWith("/checks")) return json({ checks: [0, 3].map(i => ({
			stream: source + "@" + scope, reason: i ? "uncertain" : "matched", event: samples[i], eventId: samples[i].id,
			revision: saved.revision, sequence: 5 - i, checkedAt: root.occurredAt,
		})) });
		return undefined;
	});
	await screen.findByText("When AO merges a PR");
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	expect(await screen.findByText("Merged")).toHaveClass("text-status-merged");
	expect(screen.getByText(/AO merge confirmed · Commit aaaaaaa · Stack layer 2/)).toBeVisible();
	expect(screen.getByText(/Merge attribution uncertain. No run started/)).toBeVisible();
	await user.click(screen.getByText("PR #431 · main"));
	expect(button("View merged PR")).toBeVisible();
	await user.click(button("Edit"));
	expect(button("Repository")).toHaveTextContent(scope);
	await choose(user, "Trigger", "AO · Task completed");
	await choose(user, "Trigger", "AO · PR merged by AO");
	await choose(user, "Repository", scope);
	await user.click(button("Add filter"));
	expect(button("Field")).toHaveTextContent("Target branch");
	input("Value", "main");
	await user.click(await screen.findByRole("button", { name: "Test filters" }));
	expect(await screen.findByText("Would run · Target main")).toBeVisible();
	expect(screen.getByText("Skipped · AO observed this merge")).toBeVisible();
	expect(screen.getByText("Skipped · Target release")).toBeVisible();
	await user.click(button("Done"));
	await waitFor(() => expect(button("Test filters")).toHaveFocus());
});

const linearId = (i: number) => "11111111-1111-4111-8111-11111111111" + i;
const linearRoot: Entry = {
	health: { gaps: 0, more: false },
	source: { id: "linear.issue.label.added", permission: "automation.linear.read", resource: linearId(0),
		scope: rootScope, discoverLinear: true,
		fields: ["labelId", "teamId", "statusId", "priority", "issueId", "issueKey"].map(name =>
			({ name, type: name === "priority" ? "integer" : "text", operators: ["equals", "differs"] })) },
};
const labelScope = rootScope + "." + linearId(3);
const linearTrigger: Trigger = { kind: "event", source: linearRoot.source.id, permission: linearRoot.source.permission,
	scope: labelScope, match: "all", filters: [
		{ field: "teamId", operator: "equals", value: { text: linearId(1) } },
		{ field: "priority", operator: "equals", value: { integer: 1 } },
		{ field: "statusId", operator: "equals", value: { text: linearId(4) } },
	] };
const linearPage = { workspaceName: "Engineering", workspaceId: linearId(0), health: workflowHealth };
const labels = [2, 3].map(i => ({ id: linearId(i), name: "Ready", scope: rootScope + "." + linearId(i), teamId: linearId(1) }));
function linearDiscovery(url: URL, request: Request, issue?: string) {
	if (url.pathname.endsWith("/sources")) return json({ sources: [linearRoot] });
	if (url.pathname.endsWith("/linear")) return request.json().then(body => {
		expect(body.scope).toBe(rootScope);
		if (issue === "access") return json({ health: { ...workflowHealth, failure: "access_revoked" } });
		if (body.kind === "teams") return json({ ...linearPage, choices: issue === "team" ? [] :
			[{ id: linearId(1), name: "ENG" }, { id: linearId(5), name: "OPS" }] });
		if (body.kind === "statuses") return json({ ...linearPage, choices: issue === "status" ? [] : [{ name: "Backlog", id: linearId(4), teamId: linearId(1) }] });
		return json({ ...linearPage, choices: issue === "label" ? labels.slice(0, 1) : labels });
	});
	if (url.pathname.endsWith("/events/preview")) return request.json().then(({ samples }) => {
		expect(samples[0].fields.labelId.text).toBe(linearId(3));
		expect(samples[2].fields.labelId).toBeUndefined();
		expect(samples[0].fields.issueId).toEqual(samples[3].fields.issueId);
		expect(samples[0].id).not.toBe(samples[3].id);
		return json({ decisions: ["matched", "filter", "required", "matched", "filter"].slice(0, samples.length).map(reason => ({ reason, matched: reason === "matched" })) });
	});
	return undefined;
}

it("previews Linear additions, retained labels and re-adds, then saves only the selected IDs", async () => {
	const { user, writes } = await authoring(undefined, capabilities, linearDiscovery);
	await user.click(button("New automation"));
	input("Name", "Urgent intake");
	input("Instructions", "Triage.");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "Linear · Label added");
	await screen.findByRole("button", { name: "Team" });
	await choose(user, "Team", "ENG");
	await choose(user, "Label", "Ready · " + linearId(3).slice(-8));
	await choose(user, "Priority", "Urgent");
	await choose(user, "Status", "Backlog");
	await user.click(button("Test filters"));
	const modal = within(screen.getByRole("dialog"));
	await modal.findByText(/Would run · Label added/);
	expect(modal.getByText(/Skipped · Label already present/)).toBeVisible();
	expect(modal.getByText(/Would run · Re-added/)).toBeVisible();
	expect(modal.getByText(/Skipped · Priority is Medium/)).toBeVisible();
	expect(modal.getByText(/Skipped · Different status/)).toBeVisible();
	expect(writes).toHaveLength(0);
	await user.keyboard("{Escape}");
	await waitFor(() => expect(button("Test filters")).toHaveFocus());
	await user.click(button("Create automation"));
	await waitFor(() => expect(writes[0]).toMatchObject({ trigger: linearTrigger }));
});

it.each([["access", /reconnect the workspace/], ["team", /Team unavailable/], ["label", /Label no longer visible/],
	["status", /Status unavailable/]] as const)("preserves the saved rule when Linear reports %s", async (issue, message) => {
	const { writes, user } = await authoring({ ...subscription, enabled: false, trigger: linearTrigger }, capabilities,
		(url, req) => linearDiscovery(url, req, issue));
	await screen.findByText(message);
	expect(button("Resume")).toBeDisabled();
	await user.click(button("Review team and label"));
	await screen.findByText(message);
	expect(button("Save changes")).toBeDisabled();
	expect(writes).toHaveLength(0);
});

it("drops a late Linear label page after switching teams", async () => {
	let release: (() => void) | undefined;
	let hold = true;
	const { user, writes } = await authoring(undefined, capabilities, (url, request) => {
		if (url.pathname.endsWith("/linear")) return request.clone().json().then(body => {
			if (body.kind === "labels" && hold) return new Promise<Response>(resolve => {
				hold = false;
				release = () => resolve(json({ ...linearPage, choices: labels }));
			});
			return linearDiscovery(url, request)!;
		});
		return linearDiscovery(url, request);
	});
	await user.click(button("New automation"));
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "Linear · Label added");
	await screen.findByRole("button", { name: "Team" });
	await choose(user, "Team", "ENG");
	await waitFor(() => expect(release).toBeDefined());
	await choose(user, "Team", "OPS");
	await act(async () => release!());
	await screen.findByText(/Label no longer visible/);
	expect(button("Label")).toHaveTextContent("Choose label");
	expect(button("Create automation")).toBeDisabled();
	expect(writes).toHaveLength(0);
});

it("shows the Linear baseline and opens a confirmed event run with the original issue and filter revision", async () => {
	const event = { id: linearId(8) + "/" + linearId(9), occurredAt: completed.scheduledFor, fields: {
		issueKey: { text: "ENG-324" }, issueId: { text: linearId(8) }, teamId: { text: linearId(1) },
		labelId: { text: linearId(3) }, statusId: { text: linearId(4) }, priority: { integer: 1 },
	} };
	const run = { ...completed, automationId: subscription.id, source: "event", revision: 2, sessionId: undefined, attemptCount: 1 };
	const saved = { ...subscription, trigger: linearTrigger };
	const { user } = await authoring(saved, capabilities, (url, request) => {
		if (url.pathname.endsWith("/checks")) return json({ checks: [{ sequence: 1, reason: "matched", event, eventId: event.id,
			stream: linearRoot.source.id + "@" + labelScope, checkedAt: completed.scheduledFor, revision: 2, runId: run.id }] });
		if (url.pathname.endsWith("/versions")) return json({ versions: [{ ...saved, automationId: saved.id, revision: 2 }] });
		if (url.pathname.endsWith("/runs/run-1")) return json({ run, brief: JSON.stringify({ trigger: {
			runId: run.id, automationId: subscription.id, revision: 2, event: { ...event, source: linearRoot.source.id, scope: labelScope },
		} }) });
		return linearDiscovery(url, request);
	});
	await screen.findByText("Awaiting baseline");
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	await user.click(await screen.findByText("ENG-324 · Label added · Urgent"));
	await screen.findByText("Filter revision 2");
	await user.click(button("View run run-1"));
	await screen.findByText("Run run-1");
	await user.click(await screen.findByText("View ENG-324 · Issue evidence"));
	expect(screen.getByText("History entry · " + linearId(9))).toBeVisible();
	back();
	await waitFor(() => expect(button("View run run-1")).toHaveFocus());
});

it("requires confirmation before resyncing only the affected Linear label", async () => {
	const resyncs: unknown[] = [];
	const { user } = await authoring({ ...subscription, trigger: linearTrigger }, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [linearRoot, {
			source: { ...linearRoot.source, discoverLinear: false, labelId: linearId(3), scope: labelScope },
			health: { ...workflowHealth, gaps: 2, resyncRequired: !resyncs.length },
		}] });
		if (url.pathname.endsWith("/resync")) return request.json().then(body => {
			resyncs.push(body);
			return json({ gaps: 2, more: false });
		});
		return linearDiscovery(url, request);
	});
	await screen.findByText(/Coverage lost/);
	await user.click(button("Event sources"));
	await user.click(await screen.findByRole("button", { name: "Review resync" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("All automations using this label");
	await user.keyboard("{Escape}");
	expect(resyncs).toHaveLength(0);
	await user.click(button("Review resync"));
	await user.click(button("Resume from now"));
	await screen.findByText(/Resync accepted/);
	await screen.findByText("Awaiting baseline");
	expect(screen.queryByText("Last source poll succeeded")).toBeNull();
	expect(resyncs).toEqual([{ source: linearTrigger.source, scope: labelScope, expectedGaps: 2 }]);
});

it("opens, previews and resumes a Linear label with priority and status but no team filter", async () => {
	const trigger = { ...linearTrigger, filters: linearTrigger.filters!.slice(1) };
	const { user, writes } = await authoring({ ...subscription, enabled: false, trigger }, capabilities, linearDiscovery);
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	await user.click(button("Test filters"));
	await screen.findByText(/Would run · Label added/);
	await user.click(button("Done"));
	await user.click(button("Resume"));
	await waitFor(() => expect(dialogAction("Resume")).toBeEnabled());
	await user.click(dialogAction("Resume"));
	await waitFor(() => expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 3, enabled: true }]));
	await screen.findByRole("button", { name: "Pause" });
	await user.click(button("Edit"));
	await waitFor(() => expect(button("Status")).toHaveTextContent("Backlog"));
	expect(button("Team")).toHaveTextContent("Any team");
	await choose(user, "Team", "ENG");
	await waitFor(() => expect(button("Status")).toHaveTextContent("Backlog"));
	expect(button("Priority")).toHaveTextContent("Urgent");
	expect(button("Label")).toHaveTextContent(linearId(3).slice(-8));
	await waitFor(() => expect(button("Save changes")).toBeEnabled());
	await user.click(button("Save changes"));
	await waitFor(() => expect(writes[1]).toMatchObject({ trigger: linearTrigger }));
});

it("continues Linear label discovery on page six in both details and Resume", async () => {
	const { user, writes } = await authoring({ ...subscription, enabled: false, trigger: linearTrigger }, capabilities, (url, request) => {
		if (url.pathname.endsWith("/linear")) return request.clone().json().then(body => {
			if (body.kind !== "labels") return linearDiscovery(url, request)!;
			const page = Number(body.after ?? "1");
			return json({ ...linearPage, ...(page < 6 ? { nextCursor: String(page + 1) } : { choices: labels }) });
		});
		return linearDiscovery(url, request);
	});
	await user.click(await screen.findByRole("button", { name: "Continue checking Linear" }));
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	await user.click(button("Resume"));
	const dialog = within(screen.getByRole("dialog"));
	await user.click(await dialog.findByRole("button", { name: "Continue checking Linear" }));
	await waitFor(() => expect(dialogAction("Resume")).toBeEnabled());
	await user.click(dialogAction("Resume"));
	await waitFor(() => expect(writes).toEqual([{ requestId: expect.any(String), expectedRevision: 3, enabled: true }]));
});

it("keeps the Linear first poll in progress after a successful partial page", async () => {
	const { user } = await authoring({ ...subscription, trigger: linearTrigger }, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [linearRoot, {
			source: { ...linearRoot.source, discoverLinear: false, labelId: linearId(3), scope: labelScope },
			health: { ...workflowHealth, more: true, nextPollAt: morning.nextRunAt },
		}] });
		return linearDiscovery(url, request);
	});
	await screen.findByText("Checking more events");
	expect(screen.queryByText("Listening")).toBeNull();
	await user.click(button("Event sources"));
	await screen.findByText("Checking more events");
});

it("reports only the last Linear source poll when resuming without another check", async () => {
	// The stream keeps its previous timestamps when a subscription starts a new baseline.
	const health = { ...workflowHealth, nextPollAt: morning.nextRunAt };
	const { user } = await authoring({ ...subscription, enabled: false, trigger: linearTrigger }, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [linearRoot, {
			source: { ...linearRoot.source, discoverLinear: false, labelId: linearId(3), scope: labelScope }, health,
		}] });
		return linearDiscovery(url, request);
	});
	await waitFor(() => expect(button("Resume")).toBeEnabled());
	await user.click(button("Resume"));
	await waitFor(() => expect(dialogAction("Resume")).toBeEnabled());
	expect(screen.getByRole("dialog")).toHaveTextContent(/skips all label additions found in its first full scan/);
	await user.click(dialogAction("Resume"));
	await screen.findByRole("button", { name: "Pause" });
	await screen.findByText("Last source poll succeeded");
	expect(screen.queryByText("Listening")).toBeNull();
	expect(screen.getByText(/Each new or resumed automation.*skips.*first full scan/)).toBeVisible();
	await user.click(screen.getByRole("tab", { name: "Checks" }));
	await screen.findByText("Last source poll succeeded");
	expect(screen.queryByText("Listening")).toBeNull();
});

it("switches GitHub opening kinds at a verified repository without carrying filters or reading workflows", async () => {
	const sources: Entry[] = [githubRoot, ...[false, true].map((pull): Entry => ({
		health: workflowHealth,
		source: { id: pull ? "github.pull_request.opened" : "github.issue.opened", scope: rootScope, resource: "org/app",
			permission: pull ? "automation.github-pulls.read" : "automation.github-issues.read",
			fields: [...(pull ? ["baseBranch", "draft"] : ["label"]), "authorType", "kind", "action"].map(name =>
				({ name, type: name === "draft" ? "boolean" : "text", operators: ["equals", "differs"] })),
			examples: [false, true].map((draft, i) => ({ id: (42 + i) + "/opened", occurredAt: morning.createdAt,
				fields: { kind: { text: pull ? "pull_request" : "issue" }, number: { integer: 42 + i },
					...(pull ? { draft: { boolean: draft }, baseBranch: { text: "main" } } : { label: { text: "bug" } }) } })),
		},
	}))];
	const reads: string[] = [];
	const { user, writes } = await authoring(undefined, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources });
		if (url.pathname.endsWith("/workflows")) void request.clone().json().then(body => reads.push(body.kind));
		return githubDiscovery(url, request);
	});
	await user.click(button("New automation"));
	input("Name", "Review openings");
	input("Instructions", "Review new items.");
	await screen.findByRole("button", { name: "Trigger" });
	await choose(user, "Trigger", "GitHub · Issue opened");
	await screen.findByRole("button", { name: "Repository" });
	await choose(user, "Repository", "org/app");
	await user.click(button("Add filter"));
	expect(button("Field")).toHaveTextContent("Label");
	input("Value", "bug");
	await user.click(button("Field"));
	expect(screen.queryByRole("menuitem", { name: "Base branch" })).toBeNull();
	expect(screen.queryByRole("menuitem", { name: "State" })).toBeNull();
	await user.keyboard("{Escape}");
	await choose(user, "Trigger", "GitHub · PR opened");
	await user.click(await screen.findByRole("button", { name: "Add filter" }));
	expect(button("Field")).toHaveTextContent("Base branch");
	expect(screen.queryByDisplayValue("bug")).toBeNull();
	expect(screen.queryByRole("button", { name: "Workflow" })).toBeNull();
	await user.click(button("Field"));
	expect(screen.queryByRole("menuitem", { name: "Label" })).toBeNull();
	await user.click(screen.getByRole("menuitem", { name: "State" }));
	await choose(user, "Value", "Ready");
	await user.click(button("Test filters"));
	await within(screen.getByRole("dialog")).findByText("PR #42 · main");
	await user.keyboard("{Escape}");
	await waitFor(() => expect(button("Test filters")).toHaveFocus());
	await user.click(button("Create automation"));
	await waitFor(() => expect(writes[0]).toMatchObject({ trigger: { source: "github.pull_request.opened", scope: rootScope,
		permission: "automation.github-pulls.read", match: "all", filters: [{ field: "draft", operator: "equals", value: { boolean: false } }] } }));
	expect(reads).toEqual(["repositories", "repositories"]);
});

function issueEntry(scope: string, resource: string): Entry {
	return { health: workflowHealth, source: { id: "github.issue.opened", permission: "automation.github-issues.read", scope, resource,
		fields: [{ name: "label", type: "text", operators: ["equals"] }] } };
}

it("can resync a GitHub opening gap with zero consumers", async () => {
	const resyncs: unknown[] = [];
	const issue = issueEntry(rootScope, "org/app");
	const { user } = await authoring(undefined, capabilities, (url, request) => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [githubRoot,
			{ ...issue, health: { ...workflowHealth, gaps: 4, resyncRequired: !resyncs.length } }] });
		if (url.pathname.endsWith("/resync")) return request.json().then(body => {
			resyncs.push(body);
			return json({ ...workflowHealth, gaps: 4 });
		});
		return undefined;
	});
	await user.click(await screen.findByRole("button", { name: "Event sources" }));
	await user.click(await screen.findByRole("button", { name: "Review resync" }));
	expect(screen.getByRole("dialog")).toHaveTextContent("0 automations affected");
	await user.click(button("Resume from now"));
	await waitFor(() => expect(resyncs).toEqual([{ source: issue.source.id, scope: rootScope, expectedGaps: 4 }]));
	await waitFor(() => expect(screen.queryByText("GitHub · Issue opened · org/app")).toBeNull());
});

it("distinguishes GitHub opening repositories with identical filters in edits and versions", async () => {
	const other = "b".repeat(64);
	const entries = [issueEntry(rootScope, "org/app"), issueEntry(other, "org/web")];
	const repositories = entries.map(({ source }, i) => ({ id: String(i + 1), scope: source.scope, name: source.resource }));
	const initial = { ...subscription, trigger: { ...githubTrigger, scope: rootScope, source: entries[0].source.id,
		permission: entries[0].source.permission, filters: [{ field: "label", operator: "equals" as const, value: { text: "bug" } }] } };
	const { user } = await authoring(initial, capabilities, url => {
		if (url.pathname.endsWith("/sources")) return json({ sources: [...entries, ...entries.map(({ source }) => ({
			...githubRoot, source: { ...githubRoot.source, resource: source.resource, scope: source.scope },
		}))] });
		if (url.pathname.endsWith("/workflows")) return json({ health: workflowHealth, repositories });
		if (url.pathname.endsWith("/versions")) return json({ versions: [other, rootScope].map((scope, i) => ({
			...initial, revision: 4 - i, automationId: initial.id, savedAt: initial.updatedAt, trigger: { ...initial.trigger, scope },
		})) });
		return undefined;
	});
	await user.click(await screen.findByRole("tab", { name: "Versions" }));
	await user.click(await screen.findByRole("button", { name: /Version 4/ }));
	expect(screen.getByRole("dialog")).toHaveTextContent(/org\/app.*→.*org\/web/);
	await user.click(button("Done"));
	await user.click(button("Edit"));
	await screen.findByRole("button", { name: "Repository" });
	await choose(user, "Repository", "org/web");
	expect(screen.getByRole("complementary")).toHaveTextContent(/org\/app.*→.*org\/web/);
});
