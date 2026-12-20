import { useState } from "react";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { components } from "../../api/schema";
import { aoBridge } from "../../renderer/lib/bridge";
import { connectedHosts, disconnectHost } from "../../renderer/lib/host-clients";
import { DaemonUpdateControls, DaemonUpdateNotice } from "./DaemonUpdate";
import { longWaitMs, type UpdateStatus } from "./daemon-updates";
import { requestRemoteHostsRefresh, useHosts } from "./useHosts";

type Decision = components["schemas"]["DaemonUpdateRequest"];
const alpha = { hostId: "a", url: "https://alpha.test", label: "Alpha" };
const beta = { hostId: "b", url: "https://beta.test", label: "Beta" };
let saved = [alpha, beta];
let status: Record<string, UpdateStatus>;
let decisions: Decision[];
let inspections: string[];
const navigation = { openSession: vi.fn(), openQueue: vi.fn() };
const respond = vi.fn<(hostId: string, body?: Decision) => Promise<Response>>();

beforeEach(() => {
	vi.useFakeTimers();
	localStorage.clear();
	saved = [alpha, beta];
	decisions = [];
	inspections = [];
	const defaults: UpdateStatus = {
		hostId: "a", installedTag: "v1.0.0", offeredTag: "v2.0.0", mode: "systemd",
		checkState: "idle", checkedAt: 123, finishedAt: 0, phase: "idle", automatic: false, autoUpdateWhenIdle: false,
	};
	status = {
		a: defaults,
		b: { ...defaults, hostId: "b", mode: "systemd", installedTag: "v3.0.0", offeredTag: "", autoUpdateWhenIdle: true },
	};
	vi.spyOn(aoBridge.remotes, "list").mockImplementation(async () => saved);
	vi.spyOn(aoBridge.remotes, "connect").mockImplementation(async (url, hostId) => ({
		...saved.find(host => host.hostId === hostId)!, url, base: `http://127.0.0.1:4011/${hostId}`,
	}));
	vi.spyOn(aoBridge.remotes, "disconnect").mockResolvedValue(undefined);
	respond.mockReset().mockImplementation(async (id, body) => {
		const current = status[id];
		if (body?.action === "apply") {
			current.phase = "pending";
			current.requestId = body.requestId;
		} else if (body) current.autoUpdateWhenIdle = body.action === "enable-auto";
		return Response.json(current);
	});
	// Use real typed host clients, with an in-memory daemon behind each proxy.
	vi.stubGlobal("fetch", async (request: Request) => {
		const [, id, ...path] = new URL(request.url).pathname.split("/");
		if (path.join("/") !== "api/v1/daemon-update") throw Error(request.url);
		const body = request.method === "POST" ? await request.json() as Decision : undefined;
		if (new URL(request.url).searchParams.get("inspect") === "1") inspections.push(id);
		if (body) decisions.push(body);
		return respond(id, body);
	});
});

afterEach(async () => {
	cleanup();
	for (const id of connectedHosts()) await disconnectHost(id);
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	vi.useRealTimers();
});

function Desktop() {
	const { hosts } = useHosts();
	const [selected, select] = useState("a");
	const host = hosts.find(item => item.hostId === selected);
	return <>
		{hosts.map(item => item.updates && <DaemonUpdateNotice key={item.hostId} host={item} updates={item.updates}
			onManage={() => select(item.hostId)} />)}
		<button onClick={() => select(selected === "a" ? "b" : "a")}>Switch host</button>
		<input aria-label="Draft" />
		{host?.updates && <DaemonUpdateControls host={host} updates={host.updates} navigation={navigation} />}
	</>;
}

const advance = async (ms = 0) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const refresh = async () => { act(requestRemoteHostsRefresh); await advance(); };
const controls = () => within(screen.getByRole("group", { name: /Daemon updates for/ }));
const notice = () => screen.getByRole("button", { name: "Manage" }).closest<HTMLElement>('[role="status"]')!;
const click = async (element: HTMLElement) => { fireEvent.click(element); await advance(); };
const apply = () => controls().getByRole("button", { name: "Update when idle" });
const swap = () => click(screen.getByRole("button", { name: "Switch host" }));

const interrupted = {
	mode: "systemd", phase: "idle", installedTag: "v0.1.2", lastTag: "v0.1.2", lastResult: "interrupted",
	offeredTag: "", finishedAt: 456, checkedAt: 0, checkState: "idle",
} as const;

it("offers updates on a managed Windows host and points to its local logs", async () => {
	Object.assign(status.a, { mode: "windows", lastResult: "rolled-back", lastTag: "v2.0.0" });
	render(<Desktop />);
	await advance();
	expect(controls().getByRole("status")).toHaveTextContent("data\\daemon.log");
	await click(apply());
	expect(decisions).toEqual([expect.objectContaining({ hostId: "a", action: "apply", offeredTag: "v2.0.0" })]);
});

it("shows discovery status instead of an interrupted attempt already installed on first connection", async () => {
	Object.assign(status.a, interrupted);
	Object.assign(status.b, interrupted, { installedTag: "v0.1.1" });
	render(<Desktop />);
	await advance();
	expect(screen.getByRole("group")).toHaveTextContent("Daemon v0.1.2");
	expect(controls().getByRole("status")).toHaveTextContent(/^Waiting for the next release check\.$/);
	expect(controls().getByRole("switch")).not.toBeChecked();
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	await swap();
	expect(controls().getByRole("status")).toHaveTextContent(/v0.1.2 was interrupted.*daemon service journal/);
	expect(controls().getByRole("switch")).toBeChecked();
	await swap();
	status.a.checkedAt = 789;
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent(/^Up to date\./);
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	expect(decisions).toEqual([]);
});

it("retires a deferred request on reconnect without announcing success or losing later release information", async () => {
	saved = [alpha];
	Object.assign(status.a, { mode: "systemd", installedTag: "v0.1.1", offeredTag: "v0.1.2", phase: "deferred", requestId: "manual" });
	render(<Desktop />);
	await advance();
	expect(notice()).toHaveTextContent("Waiting for idle to install v0.1.2");
	vi.mocked(aoBridge.remotes.connect).mockRejectedValueOnce(Error("offline"));
	await advance(15_000);
	expect(notice()).toHaveTextContent("Host offline");
	Object.assign(status.a, interrupted);
	await advance(15_000);
	expect(controls().getByRole("status")).toHaveTextContent(/^Waiting for the next release check\.$/);
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	status.a.checkedAt = 789;
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent(/^Up to date\./);
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	status.a.offeredTag = "v0.1.3";
	await advance(30_000);
	expect(notice()).toHaveTextContent(/^Alpha · Daemon v0.1.3 available\./);
	expect(controls().getByRole("status")).toHaveTextContent(/^Daemon v0.1.3 available\.$/);
	expect(apply()).toBeEnabled();
	Object.assign(status.a, { offeredTag: "", checkError: "Daemon release check failed" });
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent(/^Release status unavailable\.$/);
	expect(controls().getByText("Daemon release check failed")).toBeVisible();
	expect(notice()).toHaveTextContent(/^Alpha · Release status unavailable\./);
	expect(decisions).toEqual([]);
});

it("requires a fresh matching host and version to quiet a previously announced interruption", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	Object.assign(status.a, interrupted, { installedTag: "v0.1.1" });
	await advance(30_000);
	expect(notice()).toHaveTextContent("Update v0.1.2 was interrupted");
	respond.mockResolvedValueOnce(Response.json({ ...status.a, ...interrupted, hostId: "b" }));
	await advance(30_000);
	expect(notice()).toHaveTextContent("Host identity changed");
	expect(screen.getByRole("group")).toHaveTextContent("Last seen v0.1.1");
	status.a.installedTag = "";
	await advance(15_000);
	expect(notice()).toHaveTextContent("Update v0.1.2 was interrupted");
	status.a.installedTag = "v0.1.2";
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	// Discovery before the interruption doesn't establish current availability.
	Object.assign(status.a, { mode: "systemd", checkedAt: 123 });
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent(/^Waiting for the next release check\.$/);
	expect(screen.queryByRole("button", { name: "Manage" })).toBeNull();
	expect(decisions).toEqual([]);
});

it("keeps a conflicting expected target across refreshes even if the reported interrupted tag is installed", async () => {
	status.a.phase = "deferred";
	render(<Desktop />);
	await advance();
	Object.assign(status.a, interrupted);
	await advance(2_000);
	expect(notice()).toHaveTextContent("was interrupted");
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent("was interrupted");
});

it.each([
	["rolled-back", "rolled back"], ["verification-failed", "failed verification"], ["recovery-required", "requires recovery"],
] as const)("retains %s warnings even when the installed version matches", async (lastResult, message) => {
	render(<Desktop />);
	await advance();
	Object.assign(status.a, interrupted, { lastResult });
	await advance(30_000);
	expect(notice()).toHaveTextContent(message);
	expect(controls().getByRole("status")).toHaveTextContent(message);
});

it("keeps decisions, offers, idle policies and progress on their own hosts across navigation", async () => {
	render(<Desktop />);
	await advance();
	expect(respond).toHaveBeenCalledTimes(2);
	expect(screen.getAllByRole("status")[0]).toHaveTextContent("Alpha · Daemon v2.0.0 available");
	expect(controls().getByRole("switch")).not.toBeChecked();
	await click(apply());
	expect(decisions).toEqual([{ hostId: "a", action: "apply", offeredTag: "v2.0.0", requestId: expect.any(String) }]);
	expect(controls().getByRole("status")).toHaveTextContent("Preparing to install");
	await swap();
	expect(screen.getByRole("group")).toHaveTextContent("Daemon v3.0.0");
	expect(controls().getByRole("switch")).toBeChecked();
	await click(controls().getByRole("switch"));
	expect(decisions[1]).toMatchObject({ hostId: "b", offeredTag: "", action: "disable-auto" });
	expect(decisions[1].requestId).not.toBe(decisions[0].requestId);
	status.a.phase = "deferred";
	status.a.reason = "Busy terminal";
	await advance(2_000);
	expect(screen.getByText(/Busy terminal/).closest('[role="status"]')).toHaveTextContent("Alpha");
	status.a.phase = "preparing";
	await advance(2_000);
	expect(screen.getByText(/Downloading and verifying/)).toBeVisible();
	await swap();
	expect(controls().getByRole("switch")).not.toBeChecked();
	expect(decisions).toHaveLength(2);
});

it("observes automatic updates, initial discovery, recovery and rollback without submitting an apply", async () => {
	Object.assign(status.a, { mode: "systemd", checkedAt: 0, offeredTag: "" });
	render(<Desktop />);
	await advance();
	expect(screen.getByText(/Waiting for the first release check/)).toBeVisible();
	await click(controls().getByRole("switch"));
	expect(decisions[0]).toMatchObject({ action: "enable-auto", hostId: "a", offeredTag: "" });
	expect(controls().getByRole("switch")).toBeChecked();
	Object.assign(status.a, { checkedAt: 456, automatic: true, offeredTag: "v2.0.0", phase: "pending", requestId: "auto" });
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent("Preparing to install");
	Object.assign(status.a, { phase: "switching", reason: "Recovery required. Dispatch paused." });
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent(/Recovery required.*daemon service journal/);
	expect(controls().getByRole("switch")).toBeDisabled();
	Object.assign(status.a, { phase: "idle", lastResult: "rolled-back", lastTag: "v2.0.0", finishedAt: 890 });
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent(/rolled back.*service journal/);
	expect(apply()).toBeEnabled();
	expect(decisions).toHaveLength(1);
});

it("distinguishes an outage from a requested restart and only verifies the expected running tag on the saved identity", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	const draft = screen.getByLabelText("Draft");
	fireEvent.change(draft, { target: { value: "unsent" } });
	const connect = vi.mocked(aoBridge.remotes.connect);
	connect.mockRejectedValueOnce(Error("offline"));
	await advance(15_000);
	expect(controls().getByRole("status")).toHaveTextContent("Host offline");
	expect(apply()).toBeDisabled();
	await advance(15_000);
	await click(apply());
	status.a.phase = "switching";
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent("Restart requested");
	connect.mockRejectedValueOnce(Error("offline"));
	await advance(13_000);
	expect(controls().getByRole("status")).toHaveTextContent("Reconnecting after requested restart");
	connect.mockResolvedValueOnce({ ...beta, url: alpha.url, base: "http://127.0.0.1:4011/b" });
	await advance(15_000);
	expect(connectedHosts()).toEqual([]);
	expect(controls().getByRole("status")).toHaveTextContent("identity changed");
	Object.assign(status.a, { phase: "idle", lastResult: "ready", lastTag: "v2.0.0", offeredTag: "", finishedAt: 500 });
	await advance(15_000);
	expect(controls().getByRole("status")).toHaveTextContent("Could not verify v2.0.0");
	status.a.installedTag = "v2.0.0";
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent("Verified daemon v2.0.0 is running");
	expect(connect).toHaveBeenLastCalledWith(alpha.url, alpha.hostId);
	expect(screen.getByLabelText("Draft")).toBe(draft);
	expect(draft).toHaveValue("unsent");
	expect(decisions).toHaveLength(1);
});

it("rejects duplicate decisions, reuses an uncertain request ID and refreshes a conflict before retry", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	const lost = Promise.withResolvers<Response>();
	respond.mockReturnValueOnce(lost.promise);
	await click(apply());
	expect(apply()).toBeDisabled();
	await click(apply());
	expect(decisions).toHaveLength(1);
	lost.reject(Error("network"));
	await advance();
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(controls().getByRole("alert")).toHaveTextContent("unconfirmed");
	expect(notice()).toHaveTextContent("Daemon v2.0.0 available");
	expect(controls().getByRole("switch")).toBeDisabled();
	respond.mockResolvedValueOnce(Response.json({}, { status: 409 }));
	status.a.offeredTag = "v2.1.0";
	await click(apply());
	await advance(10);
	expect(decisions[1]).toEqual(decisions[0]);
	expect(controls().getByRole("alert")).toHaveTextContent("Request rejected");
	expect(controls().getByRole("status")).toHaveTextContent("v2.1.0");
	expect(notice()).toHaveTextContent("Request rejected");
	expect(notice()).toHaveTextContent("Daemon v2.1.0 available");
	await click(within(notice()).getByRole("button", { name: "Update when idle" }));
	expect(decisions[2].requestId).not.toBe(decisions[1].requestId);
	expect(decisions[2].offeredTag).toBe("v2.1.0");
});

it.each([
	["disable-auto", true, "disable"],
	["enable-auto", false, "enable"],
] as const)("retries a lost %s policy change through the switch without installing the offer", async (action, enabled, verb) => {
	saved = [alpha];
	status.a.autoUpdateWhenIdle = enabled;
	render(<Desktop />);
	await advance();
	respond.mockRejectedValueOnce(Error("network"));
	await click(controls().getByRole("switch"));
	await advance(15_000);
	expect(decisions).toEqual([{ hostId: "a", action, offeredTag: "v2.0.0", requestId: expect.any(String) }]);
	expect(notice()).toHaveTextContent(`Request to ${verb} auto-update unconfirmed`);
	expect(notice()).toHaveTextContent("Use the switch in Manage to retry");
	expect(controls().getByRole("alert")).toHaveTextContent(`Request to ${verb} auto-update unconfirmed`);
	expect(screen.queryByRole("button", { name: "Update when idle" })).toBeNull();
	await click(within(notice()).getByRole("button", { name: "Manage" }));
	await click(controls().getByRole("switch"));
	expect(decisions).toEqual([decisions[0], decisions[0]]);
	expect(controls().getByRole("switch")).toHaveAttribute("aria-checked", String(!enabled));
	expect(controls().queryByRole("alert")).toBeNull();
	expect(apply()).toBeEnabled();
});

it("ignores late reads across a decision, a replaced address and removal, and deduplicates a dismissed offer", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	await click(screen.getByLabelText(/Dismiss daemon update/));
	await advance(30_000);
	expect(screen.queryByLabelText(/Dismiss daemon update/)).toBeNull();
	status.a.offeredTag = "v2.1.0";
	await advance(30_000);
	expect(screen.getByLabelText(/Dismiss daemon update/)).toBeVisible();
	const stale = Promise.withResolvers<Response>();
	respond.mockReturnValueOnce(stale.promise);
	await advance(30_000);
	await click(apply());
	stale.resolve(Response.json({ ...status.a, phase: "idle" }));
	await advance();
	expect(controls().getByRole("status")).toHaveTextContent("Preparing to install");
	const previous = Promise.withResolvers<Response>();
	respond.mockReturnValueOnce(previous.promise);
	await advance(2_000);
	saved = [{ ...alpha, url: "https://changed.test" }];
	await refresh();
	previous.resolve(Response.json({ ...status.a, phase: "idle", offeredTag: "v9.0.0" }));
	await advance();
	expect(screen.queryByText(/v9.0.0/)).toBeNull();
	saved = [];
	await refresh();
	const count = respond.mock.calls.length;
	await advance(30_000);
	expect(respond).toHaveBeenCalledTimes(count);
	expect(screen.queryByRole("group")).toBeNull();
});

it.each([
	[403, "paired device"], [404, "Update status unavailable"], [426, "Incompatible API"], [503, "service unavailable"],
] as const)("handles HTTP %i without enabling controls or blocking the other host", async (code, message) => {
	respond.mockResolvedValueOnce(Response.json({}, { status: code }));
	render(<Desktop />);
	await advance();
	expect(controls().getByRole("status")).toHaveTextContent(message);
	expect(controls().queryByRole("switch")).toBeNull();
	await swap();
	expect(controls().getByRole("switch")).toBeEnabled();
	expect(decisions).toEqual([]);
});

it("never verifies a different release even if the daemon reports it as ready", async () => {
	saved = [alpha];
	status.a.phase = "switching";
	render(<Desktop />);
	await advance();
	Object.assign(status.a, {
		phase: "idle", installedTag: "v3.0.0", offeredTag: "", lastTag: "v3.0.0", lastResult: "ready", finishedAt: 456,
	});
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent("Could not verify v2.0.0. Running v3.0.0");
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent("Could not verify v2.0.0");
});

it("disables both controls after an authorization change during a request", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	respond.mockResolvedValueOnce(Response.json({}, { status: 403 }));
	await click(apply());
	expect(apply()).toBeDisabled();
	expect(controls().getByRole("switch")).toBeDisabled();
	expect(screen.getAllByRole("status")[0]).toHaveTextContent(/Alpha.*paired device/);
});

it("fails closed on mismatched or unknown status and never offers a source update", async () => {
	saved = [alpha];
	respond.mockResolvedValueOnce(Response.json(status.b));
	render(<Desktop />);
	await advance();
	expect(controls().getByRole("status")).toHaveTextContent("identity changed");
	respond.mockResolvedValueOnce(Response.json({ ...status.a, phase: "future" }));
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(controls().getByRole("status")).toHaveTextContent("Incompatible API");
	status.a.mode = "pinned";
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(controls().getByRole("status")).toHaveTextContent("Pinned installation");
	expect(screen.queryByRole("switch")).toBeNull();
	expect(screen.queryByText("Update when idle")).toBeNull();
});

it("separates status reads from fresh checks and isolates checks across hosts", async () => {
	status.a.mode = "launchd";
	status.a.checkState = status.b.checkState = "idle";
	respond.mockImplementation(async (id, body) => {
		if (body) {
			expect(body).toMatchObject({ action: "check", offeredTag: "", hostId: id });
			status[id].checkState = "checking";
		}
		return Response.json(status[id]);
	});
	render(<Desktop />);
	await advance();
	const check = () => controls().getByRole("button", { name: "Check for updates now" });
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(decisions).toHaveLength(0);
	await click(check());
	expect(controls().getByRole("status")).toHaveTextContent("Checking for updates");
	expect(check()).toBeDisabled();
	await swap();
	expect(check()).toBeEnabled();
	await click(check());
	expect(controls().getByRole("status")).toHaveTextContent("Checking for updates");
	expect(controls().getByRole("switch")).toBeChecked();
	expect(check()).toBeDisabled();
	Object.assign(status.a, { checkState: "idle", offeredTag: "", nextCheckAt: 5000 });
	Object.assign(status.b, { checkState: "idle", checkError: "Daemon release check failed", nextCheckAt: 7000 });
	await advance(2000);
	expect(controls().getByText(/Next retry/)).toBeVisible();
	expect(controls().getByText(/Daemon release check failed/)).toBeVisible();
	await swap();
	expect(controls().getByRole("status")).toHaveTextContent("Up to date");
	expect(controls().getByText(/Next check/)).toBeVisible();
	expect(decisions.map(body => body.hostId)).toEqual(["a", "b"]);
});


it("shows a previous rollback and recovery advice alongside a failed check on first connection", async () => {
	Object.assign(status.a, {
		lastTag: "v2.0.0", lastResult: "rolled-back", finishedAt: 456,
		checkState: "idle", checkError: "Check GitHub access on the host.",
	});
	render(<Desktop />);
	await advance();
	expect(controls().getByRole("status")).toHaveTextContent(/v2.0.0 rolled back.*service journal.*Last offered v2.0.0/);
	expect(controls().getByText(/Check GitHub access/)).toBeVisible();
	expect(apply()).toBeEnabled();
	expect(decisions).toHaveLength(0);
});

it("inspects concurrent blockers on the managed host and separates the last decision from a later snapshot", async () => {
	const checkedAt = Date.parse("2026-12-15T09:39:56+10:00");
	const decisionAt = checkedAt + 60_000;
	const evaluatedAt = Date.parse("2026-12-15T10:10:58+10:00");
	const hostTime = evaluatedAt + 1_000;
	const projectId = "default";
	Object.assign(status.b, { checkedAt, decisionAt, hostTime, waitingSince: checkedAt + 10_000, idleCheckedAt: evaluatedAt,
		requestId: "manual", offeredTag: "v3.1.0", phase: "deferred", reason: "Provider busy or activity unknown",
		blockers: [
			{ kind: "reviewer", reviewId: "rev", harness: "deepseek-harness", projectId, sessionId: "default-82",
				sessionState: "exited", terminated: true, lifecycle: "archived", reviewerState: "active", evaluatedAt },
			...Array.from({ length: 7 }, (_, i) => ({ kind: "queue-attention", projectId, sessionId: "default-47", terminated: true,
				id: `notice-${i}`, state: "running", turnId: `turn-${i}`, turnState: "completed", itemId: "wq-default-54", itemState: "cancelled", evaluatedAt })),
			{ kind: "provider", probe: "unsupported", harness: "opencode-v2", projectId, sessionId: "default-120", evaluatedAt },
		],
	});
	render(<Desktop />);
	await advance();
	expect(controls().queryByText(/Queue attention/)).toBeNull();
	const banner = screen.getByText(/Last decision/).closest<HTMLElement>('[role="status"]')!;
	expect(banner).not.toHaveTextContent("default-82");
	await click(within(banner).getByRole("button", { name: "Manage" }));
	expect(inspections).toEqual(["b"]);
	const panel = screen.getByRole("group", { name: "Daemon updates for Beta" });
	expect(panel).toHaveTextContent("Waiting 30 min");
	expect(panel).toHaveTextContent("No new install decision for 30 min");
	expect(panel).toHaveTextContent("Blockers at idle check · 9");
	expect(panel).toHaveTextContent("default-82 · exited · terminated · archived");
	expect(panel).toHaveTextContent("Queue attention · running · × 7");
	expect(panel).toHaveTextContent("Chat turns · completed");
	expect(panel).toHaveTextContent("wq-default-54 · cancelled");
	expect(panel).toHaveTextContent("Idle check unsupported");
	for (const [label, time] of [["Release discovered", checkedAt], ["Install decision", decisionAt], ["Idle check", evaluatedAt]] as const) {
		expect(panel).toHaveTextContent(`${label} · ${new Date(time).toLocaleString("en", {
			month: "short", day: "numeric", year: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short",
		}).replaceAll(/\s/g, " ")}`);
	}
	await click(controls().getByText(/Queue attention/));
	expect(controls().getAllByText(/notice-\d · Turn turn-/)).toHaveLength(7);
	await click(controls().getByRole("button", { name: "Open queue" }));
	expect(navigation.openQueue).toHaveBeenCalledWith(projectId, "b");
	await click(controls().getByText("Reviewer"));
	await click(controls().getByRole("button", { name: "Open archived session" }));
	expect(navigation.openSession).toHaveBeenCalledWith(projectId, "default-82", "b");
	Object.assign(status.b, { blockers: [], idleCheckedAt: hostTime });
	await click(controls().getByRole("button", { name: "Refresh status" }));
	expect(inspections).toEqual(["b", "b"]);
	expect(panel).toHaveTextContent("No blockers found at this check");
	expect(panel).toHaveTextContent("next daemon retry");
	expect(panel).not.toHaveTextContent("default-82");
	expect(decisions).toHaveLength(0);
});

it("labels stale idle snapshots, hides links offline and rechecks after reconnect", async () => {
	saved = [alpha];
	const now = Date.now();
	Object.assign(status.a, { phase: "deferred", waitingSince: now - 600_000, decisionAt: now - 400_000,
		nextIdleRetryAt: now - 340_000, hostTime: now, idleCheckedAt: now - 400_000, requestId: "request",
		blockers: [{ kind: "provider", probe: "missing-owner", sessionId: "worker", evaluatedAt: now - 400_000, omitted: 20 }] });
	render(<Desktop />);
	await advance();
	expect(controls().getByText(/Last known findings/)).toBeVisible();
	expect(controls().getByText(/Expected idle retry/)).toBeVisible();
	expect(controls().getByText(/20 more omitted/)).toBeVisible();
	await click(controls().getByText(/Expected Chat controller missing/));
	expect(controls().getByRole("button", { name: "Open session" })).toBeVisible();
	vi.mocked(aoBridge.remotes.connect).mockRejectedValueOnce(Error("offline"));
	await advance(15_000);
	expect(controls().queryByRole("button", { name: "Open session" })).toBeNull();
	expect(controls().getByText(/Reconnect to refresh/)).toBeVisible();
	Object.assign(status.a, { blockers: [], idleCheckedAt: now });
	await advance(15_000);
	expect(controls().getByText(/No blockers found/)).toBeVisible();
	expect(inspections).toEqual(["a", "a"]);
	expect(decisions).toHaveLength(0);
});

const force = () => controls().getByRole("button", { name: "Update now" });
const confirmForce = () => within(screen.getByRole("dialog")).getByRole("button", { name: "Update now" });

it.each(["idle", "pending", "deferred", "preparing"] as const)("confirms only the displayed host and version for %s updates", async phase => {
	saved = [alpha];
	Object.assign(status.a, { phase, mode: "systemd", forceToken: "offered", automatic: phase === "pending",
		autoUpdateWhenIdle: true, requestId: phase === "idle" ? undefined : "existing" });
	render(<Desktop />);
	await advance();
	await click(within(notice()).getByRole("button", { name: "Update now" }));
	const modal = screen.getByRole("dialog", { name: "Update now on Alpha?" });
	expect(modal).toHaveTextContent(/v2.0.0.*Alpha.*alpha.test.*agents, terminals and jobs.*Unsaved work/);
	await click(within(modal).getByRole("button", { name: "Cancel" }));
	expect(decisions).toEqual([]);
	expect(status.a.phase).toBe(phase);
	await click(force());
	respond.mockImplementationOnce(async (id, body) => {
		Object.assign(status[id], { phase: "pending", automatic: false, requestId: body!.requestId, forced: true, forceToken: undefined });
		return Response.json(status[id]);
	});
	const submit = confirmForce();
	fireEvent.click(submit);
	fireEvent.click(submit);
	await advance();
	expect(decisions).toEqual([{ hostId: "a", offeredTag: "v2.0.0", action: "force", requestId: expect.any(String), forceToken: "offered" }]);
	expect(controls().getByRole("switch")).toBeChecked();
	expect(controls().getByRole("status")).toHaveTextContent(/without waiting for idle/);
	expect(screen.queryByRole("button", { name: "Update now" })).toBeNull();
	status.a.phase = "preparing";
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent("Downloading and verifying");
	Object.assign(status.a, { phase: "idle", forced: false, lastResult: "failed", lastTag: "v2.0.0", finishedAt: 800,
		lastFailure: "Release metadata changed. Check for updates again." });
	await advance(2_000);
	expect(controls().getByRole("status")).toHaveTextContent(/Release metadata changed/);
});

it("keeps an uncertain escalation distinct from the waiting request and verifies a lost success on reconnect", async () => {
	saved = [alpha];
	Object.assign(status.a, { phase: "deferred", requestId: "old", forceToken: "waiting" });
	render(<Desktop />);
	await advance();
	await click(force());
	respond.mockRejectedValueOnce(Error("network"));
	await click(confirmForce());
	await advance(15_000);
	expect(controls().getByRole("alert")).toHaveTextContent("Force request unconfirmed");
	await click(force());
	respond.mockImplementationOnce(async (id, body) => {
		Object.assign(status[id], { requestId: body!.requestId, forced: true, forceToken: undefined, phase: "switching" });
		throw Error("lost after commit");
	});
	await click(confirmForce());
	expect(decisions).toEqual([decisions[0], decisions[0]]);
	await advance(15_000);
	expect(controls().queryByRole("alert")).toBeNull();
	expect(controls().getByRole("status")).toHaveTextContent("Restart requested");
	vi.mocked(aoBridge.remotes.connect).mockRejectedValueOnce(Error("offline"));
	await advance(15_000);
	Object.assign(status.a, { forced: false, phase: "idle", finishedAt: 700, lastTag: "v2.0.0", lastResult: "ready", offeredTag: "" });
	await advance(15_000);
	expect(controls().getByRole("status")).toHaveTextContent("Could not verify v2.0.0");
	status.a.installedTag = "v2.0.0";
	await advance(30_000);
	expect(controls().getByRole("status")).toHaveTextContent("Verified daemon v2.0.0 is running");
	expect(decisions).toHaveLength(2);
});

it("withdraws stale confirmations and offers no override for pinned hosts or missing confirmation tokens", async () => {
	saved = [alpha];
	render(<Desktop />);
	await advance();
	expect(screen.queryByRole("button", { name: "Update now" })).toBeNull();
	status.a.forceToken = "first";
	await advance(30_000);
	await click(force());
	status.a.forceToken = "replacement";
	await advance(30_000);
	expect(screen.queryByRole("dialog")).toBeNull();
	await click(force());
	status.a.mode = "pinned";
	await advance(30_000);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.queryByRole("button", { name: "Update now" })).toBeNull();
	expect(decisions).toEqual([]);
});

const minute = 60_000;
const start = Date.parse("2026-12-15T09:00:00+10:00");
const waiting = {
	requestId: "ordinary", forceToken: "waiting", phase: "deferred", waitingSince: start,
	hostTime: start + 15 * minute, decisionAt: start + 14 * minute, reason: "Review in progress",
} as const;
const keep = () => screen.queryByRole("button", { name: "Keep waiting" });
const forceFromNotice = () => within(notice()).getByRole("button", { name: "Update now" });

it("counts idle retries and changing blockers on the host clock across the 15 minute boundary", async () => {
	saved = [alpha];
	vi.setSystemTime(start + 24 * 60 * minute);
	Object.assign(status.a, waiting, { mode: "systemd", automatic: true, autoUpdateWhenIdle: true,
		decisionAt: start, hostTime: start + 5 * minute });
	render(<Desktop />);
	await advance();
	expect(keep()).toBeNull();
	expect(notice()).toHaveTextContent("Review in progress");
	Object.assign(status.a, { decisionAt: start + 14 * minute, hostTime: start + 15 * minute - 1, reason: "Job in progress" });
	await advance(2_000);
	expect(keep()).toBeNull();
	await click(screen.getByLabelText(/Dismiss daemon update/));
	status.a.hostTime = start + 15 * minute;
	await advance(2_000);
	expect(notice()).toHaveTextContent(/Alpha.*v2.0.0.*15 min.*Job in progress.*interrupt work/);
	expect(notice()).not.toHaveTextContent("scheduled task");
	const prompt = keep();
	expect(prompt).toBeVisible();
	Object.assign(status.a, { decisionAt: start + 15 * minute, hostTime: start + 16 * minute, reason: "Busy terminal" });
	await advance(2_000);
	expect(keep()).toBe(prompt);
	expect(notice()).toHaveTextContent(/16 min.*Busy terminal/);
	await click(forceFromNotice());
	await click(screen.getByRole("button", { name: "Cancel" }));
	expect(keep()).toBeVisible();
	expect(decisions).toEqual([]);
	await click(forceFromNotice());
	respond.mockImplementationOnce(async (id, body) => Response.json({
		...status[id], requestId: body!.requestId, forced: true, phase: "pending", forceToken: undefined,
	}));
	await click(confirmForce());
	expect(decisions).toEqual([{ hostId: "a", action: "force", offeredTag: "v2.0.0",
		forceToken: "waiting", requestId: expect.any(String) }]);
	expect(keep()).toBeNull();
	expect(controls().getByRole("switch")).toBeChecked();
});

it("remembers Keep waiting per host and request across retries, reconnect and desktop restart", async () => {
	Object.assign(status.a, waiting, { automatic: true, autoUpdateWhenIdle: true });
	Object.assign(status.b, waiting, { offeredTag: "v4.0.0", phase: "pending", decisionAt: undefined, reason: undefined });
	const desktop = render(<Desktop />);
	await advance();
	const prompts = screen.getAllByRole("button", { name: "Keep waiting" });
	expect(prompts).toHaveLength(2);
	await click(prompts[0]);
	expect(notice()).toHaveTextContent(/Beta.*v4.0.0.*Check the daemon service journal/);
	expect(force()).toBeEnabled();
	expect(controls().getByRole("switch")).toBeChecked();
	Object.assign(status.a, { phase: "preparing", forceToken: undefined });
	await advance(2_000);
	Object.assign(status.a, { phase: "deferred", reason: "Job in progress", forceToken: "retry" });
	await advance(2_000);
	expect(keep()).toBe(prompts[1]);
	vi.mocked(aoBridge.remotes.connect).mockRejectedValueOnce(Error("offline"));
	await advance(15_000);
	await advance(15_000);
	expect(keep()).toBe(prompts[1]);
	desktop.unmount();
	status.a.hostTime = start + 45 * minute;
	status.b.hostTime = start + 65 * minute;
	render(<Desktop />);
	await advance();
	expect(notice()).toHaveTextContent(/Beta.*1 h 5 min/);
	await click(keep()!);
	Object.assign(status.a, { requestId: "next", forceToken: "replacement", waitingSince: start + 45 * minute });
	await advance(2_000);
	expect(keep()).toBeNull();
	cleanup();
	status.a.hostTime = start + 60 * minute;
	render(<Desktop />);
	await advance();
	expect(notice()).toHaveTextContent(/Alpha.*v2.0.0.*15 min/);
	expect(keep()).toBeVisible();
	expect(decisions).toEqual([]);
});

it("withdraws the prompt and confirmation on stale data, replacement and completion", async () => {
	saved = [alpha];
	Object.assign(status.a, waiting);
	render(<Desktop />);
	await advance();
	await click(forceFromNotice());
	respond.mockRejectedValueOnce(Error("network"));
	await advance(2_000);
	expect(keep()).toBeNull();
	expect(screen.queryByRole("dialog")).toBeNull();
	await click(controls().getByRole("button", { name: "Refresh status" }));
	vi.mocked(aoBridge.remotes.connect).mockRejectedValueOnce(Error("offline"));
	await advance(13_000);
	expect(keep()).toBeNull();
	await advance(15_000);
	await click(forceFromNotice());
	Object.assign(status.a, { requestId: "next", forceToken: "new" });
	await advance(2_000);
	expect(screen.queryByRole("dialog")).toBeNull();
	await click(forceFromNotice());
	Object.assign(status.a, { phase: "idle", lastTag: "v2.0.0", installedTag: "v2.0.0",
		lastResult: "ready", finishedAt: waiting.hostTime, offeredTag: "", forceToken: undefined });
	await advance(2_000);
	expect(keep()).toBeNull();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(notice()).toHaveTextContent("Verified daemon v2.0.0");
	expect(decisions).toEqual([]);
});

it("only prompts for timed, force-capable waits and resumes the same clock after staging", () => {
	const request: UpdateStatus = { ...status.a, ...waiting };
	const excluded: Partial<UpdateStatus>[] = [
		{ phase: "idle" }, { phase: "idle", lastResult: "failed" }, { phase: "idle", lastResult: "cancelled" },
		{ phase: "switching", reason: "Recovery required" }, { phase: "preparing" }, { mode: "pinned" },
		{ phase: "pending", forced: true }, { forceToken: undefined }, { requestId: undefined }, { offeredTag: "" },
		{ waitingSince: undefined }, { waitingSince: 0 }, { hostTime: undefined }, { hostTime: start - 1 },
		{ decisionAt: waiting.hostTime + 1 },
	];
	for (const change of excluded) expect(longWaitMs({ ...request, ...change }), JSON.stringify(change)).toBeUndefined();
	expect(longWaitMs({ ...request, forceToken: "retry", hostTime: start + 16 * minute })).toBe(16 * minute);
});

it("cancels the displayed request during staging", async () => {
	saved = [alpha];
	Object.assign(status.a, { phase: "preparing", forceToken: "token", canCancel: true, requestId: "existing" });
	render(<Desktop />);
	await advance();
	await click(controls().getByRole("button", { name: "Cancel update" }));
	expect(decisions).toEqual([{ hostId: "a", offeredTag: "v2.0.0", action: "cancel", requestId: expect.any(String), forceToken: "token" }]);
});
