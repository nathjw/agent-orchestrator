import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { UpdateStatus } from "../../frontend/src/api/daemon-updates";
import type { NativePort } from "./bridge";
import { PairedClient, type UpdateDecision } from "./client";
import { DaemonUpdateEntry, UpdateProvider } from "./DaemonUpdates";
import { HostScreen } from "./HostScreen";
import type { Host } from "./hosts";
import { useBack } from "./Surface";
import { menu } from "./test/navigation";

const host: Host = { label: "Linux lab", handle: "a".repeat(36), address: "https://lab.invalid", status: "ONLINE" };
const other: Host = { label: "Mac", handle: "b".repeat(36), address: "https://mac.invalid", status: "ONLINE" };
const current: UpdateStatus = { hostId: "daemon-A", installedTag: "v1.0.0", offeredTag: "", mode: "systemd", phase: "idle",
	checkedAt: 100_000, checkState: "idle", hostTime: 820_000, automatic: false, autoUpdateWhenIdle: false, finishedAt: 0 };
const offer: UpdateStatus = { ...current, offeredTag: "v2.0.0", forceToken: "same-version" };
const waiting: UpdateStatus = { ...offer, phase: "deferred", requestId: "waiting", waitingSince: 100_000,
	reason: "Job in progress", nextIdleRetryAt: 860_000 };
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const dialog = () => within(screen.getByRole("dialog"));
const click = async (name: string | RegExp) => act(async () => { fireEvent.click(button(name)); });
const advance = async (ms: number) => act(async () => vi.advanceTimersByTimeAsync(ms));
const back = async () => act(async () => { expect(window.aoBack?.()).toBe(true); });

afterEach(() => {
	delete window.aoData;
	vi.useRealTimers();
});

type Result = { status?: number; failure?: string; body?: object };
type Request = { op: string; args: UpdateDecision; handle: string; generation: string };
function fixture(initial: UpdateStatus) {
	vi.useFakeTimers();
	const requests: Request[] = [];
	const data = {
		status: initial,
		read: (): Result => ({ status: 200, body: data.status }),
		decide: (_decision: UpdateDecision): Result => ({ status: 200, body: data.status }),
		hold: false,
		holdPost: false,
		invalidProjects: false,
		release: () => {},
	};
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const { op, args } = request;
		requests.push(request);
		function reply(value: object) {
			queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...request, ...value }) })));
		}
		if (op === "events") reply({ event: { type: "cursor", seq: "0" } });
		if (op === "listProjects") reply(data.invalidProjects ? { failure: "MALFORMED" } : { status: 200, body: { projects: [{ id: "river", name: "River Atlas" }] } });
		if (op === "listSessions") reply({ status: 200, body: { sessions: [] } });
		if (op === "listTaskGroups") reply({ status: 200, body: { groups: [] } });
		if (op === "getInbox") reply({ status: 200, body: { entries: [], hasMore: false } });
		if (op === "requestDaemonUpdate") {
			const value = data.decide(args);
			if (data.holdPost) data.release = () => reply(value);
			else reply(value);
		}
		if (op === "getDaemonUpdate") {
			const value = data.read();
			if (data.hold) data.release = () => reply(value);
			else reply(value);
		}
	} };
	const reads = () => requests.filter(r => r.op === "getDaemonUpdate");
	const posts = () => requests.filter(r => r.op === "requestDaemonUpdate").map(r => r.args);
	return { port, requests, data, reads, posts };
}

function Pairing({ selected, client }: { selected: Host; client?: PairedClient }) {
	useBack(() => false);
	return <UpdateProvider host={selected} client={client} reconnect={() => {}}><DaemonUpdateEntry /></UpdateProvider>;
}

async function setup(initial = offer) {
	const f = fixture(initial);
	let generation = 0;
	const connect = (selected: Host) => {
		const next = new PairedClient(f.port, { handle: selected.handle, generation: String(++generation) }, () => next.close());
		next.reconciled(0);
		return next;
	};
	const client = connect(host);
	const app = render(<Pairing client={client} selected={host} />);
	const rebind = async (selected = host) => act(async () => {
		client.close();
		app.rerender(<Pairing client={connect(selected)} selected={selected} />);
	});
	await advance(0);
	await click(/^Daemon updates/);
	return { ...f, client, app, rebind };
}

it("uses Settings and selected details only, keeps edits separate and never persists review", async () => {
	const { port, posts, reads } = fixture(offer);
	window.aoData = port;
	const saved: string[] = [];
	const initial = { active: host.handle, hosts: [host, other], workspace: "" };
	const bootstrap: NativePort = { onmessage: null, postMessage(raw) {
		const { id, op, handle } = JSON.parse(raw);
		if (op === "reconnect" || op === "select") {
			const result = { ...initial, active: handle, error: "" };
			queueMicrotask(() => this.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ v: 1, id, result, generation: "c".repeat(36) }),
			})));
		} else saved.push(raw);
	} };
	render(<HostScreen port={bootstrap} initial={initial} />);
	await advance(0);
	await advance(500);
	await click(/River Atlas/);
	expect(reads()).toHaveLength(0);
	menu("Settings");
	await advance(0);
	expect(reads()).toHaveLength(1);
	await click(/^Daemon updates/);
	expect(reads()).toHaveLength(2);
	await click("Update now");
	await back();
	await back();
	await click(/^Manage hosts/);
	expect(reads()).toHaveLength(3);
	await click("Settings for Mac");
	expect(screen.queryByText("Daemon updates")).toBeNull();
	fireEvent.change(screen.getByLabelText("Host name"), { target: { value: "Unsaved" } });
	await advance(30_000);
	expect(reads()).toHaveLength(3);
	expect(saved.join("")).not.toMatch(/forceToken|same-version|daemon-A|Update now/);
	expect(posts()).toEqual([]);
});

it("checks once, waits for discovery and labels retained offers and absent checks honestly", async () => {
	const { data, reads, posts } = await setup({ ...current, checkedAt: 0 });
	expect(screen.getByText("No release check yet.")).toBeVisible();
	expect(posts()).toEqual([]);
	data.decide = () => ({ status: 200, body: { ...current, checkState: "checking" } });
	const check = button("Check for updates");
	await act(async () => { fireEvent.click(check); fireEvent.click(check); });
	expect(posts()).toEqual([{ action: "check", requestId: expect.any(String) }]);
	expect(dialog().getByRole("status")).toHaveTextContent("Checking for updates");
	expect(document.querySelectorAll(".daemon-state .chat-lattice-dot")).toHaveLength(16);
	data.status = { ...offer, checkError: "private detail" };
	await advance(2000);
	expect(screen.getByText("Last known v2.0.0")).toBeVisible();
	expect(document.body).not.toHaveTextContent("private detail");
	expect(dialog().getByRole("status")).toHaveTextContent("Couldn’t check");
	await back();
	const count = reads().length;
	await advance(60_000);
	expect(reads()).toHaveLength(count);
	expect(posts()).toHaveLength(1);
});

it("inspects work on demand and separates missing, old, empty and truncated observations", async () => {
	const { reads, posts, data } = await setup(waiting);
	expect(screen.getByText(/Waiting 12 min · Next check in 40 sec · Job in progress/)).toBeVisible();
	const details = document.querySelector("details")!;
	fireEvent.click(screen.getByText("Active work"));
	expect(screen.getByText(/Activity unknown/)).toBeVisible();
	await advance(0);
	expect(reads().at(-1)?.args).toEqual({ inspect: "1" });
	data.status = { ...waiting, idleCheckedAt: 1, blockers: [] };
	await advance(2000);
	expect(screen.getByText(/Last known activity/)).toBeVisible();
	expect(screen.getByText(/No blockers found/)).toBeVisible();
	data.status = { ...waiting, idleCheckedAt: 810_000, blockers: [
		{ kind: "task-agent", sessionId: "river-199", omitted: 4, evaluatedAt: 810_000 },
	] };
	await advance(2000);
	expect(details.open).toBe(true);
	expect(screen.getByText("Active work · 5")).toBeVisible();
	expect(screen.getByText(/Task agent · river-199 · 4 more omitted/)).toBeVisible();
	await click("Keep waiting");
	expect(posts()).toEqual([]);
});

it("freezes consent across identical refreshes, phase changes and unrelated activity, then withdraws it on replacement", async () => {
	const { client, data, posts } = await setup(waiting);
	await click("Update now");
	const review = screen.getByRole("heading", { name: "Update now?" });
	expect(review).toHaveFocus();
	expect(dialog().getByText(host.address)).toBeVisible();
	expect(dialog().getByText(host.label)).toBeVisible();
	expect(dialog().getByText(/Running agents, terminals and jobs may stop/)).toBeVisible();
	expect(dialog().getByText(/can’t cancel once it starts/)).toBeVisible();
	for (const phase of ["pending", "deferred", "preparing"] as const) {
		data.status = { ...waiting, phase, hostTime: 855_000, decisionAt: 854_000 };
		client.invalidate({ type: "session_updated", projectId: "river", sessionId: "river-42", seq: "42" });
		await advance(2000);
		expect(review).toHaveFocus();
	}
	data.status = { ...waiting, forceToken: "new-selection" };
	await advance(2000);
	expect(review).toHaveTextContent("Daemon updates");
	expect(dialog().getByRole("status")).toHaveTextContent("The update changed");
	await click("Update now");
	data.status = { ...data.status, requestId: "replacement" };
	await click("Update now"); // changed after review, before dispatch
	expect(dialog().getByRole("status")).toHaveTextContent("The update changed");
	expect(posts()).toEqual([]);
});

it("rechecks after an explicit conflict and requires new consent even if the tag is unchanged", async () => {
	const { data, posts } = await setup();
	data.decide = () => {
		data.status = { ...offer, forceToken: "replacement" };
		return { status: 409, body: {} };
	};
	await click("Update now");
	await click("Update now");
	expect(dialog().getByRole("status")).toHaveTextContent("The update changed");
	expect(posts()).toHaveLength(1);
	await click("Update now");
	await click("Update now");
	expect(posts()[1].requestId).not.toBe(posts()[0].requestId);
	expect(posts()[1]).toMatchObject({ action: "force", forceToken: "replacement" });
});

it("does not credit a previous wait that completes just as the escalation conflicts", async () => {
	const { data, posts } = await setup(waiting);
	data.decide = () => {
		data.status = { ...current, installedTag: waiting.offeredTag, lastTag: waiting.offeredTag,
			requestId: waiting.requestId, finishedAt: 820_000, lastResult: "ready" };
		return { status: 409, body: {} };
	};
	await click("Update now");
	await click("Update now");
	expect(posts()).toHaveLength(1);
	expect(dialog().getByRole("status")).toHaveTextContent("The update changed");
	expect(dialog().getByText("The host reports v2.0.0 running.")).toBeVisible();
	expect(screen.queryByText("Update verified")).toBeNull();
});

it.each([
	["conflict", "waiting", "v2.0.0"],
	["lost reply", "other-device", "v3.0.0"],
] as const)("shows the actual version without verifying a competing restart after %s", async (response, requestId, tag) => {
	const { data, posts, rebind } = await setup(waiting);
	data.decide = () => {
		data.status = { ...waiting, phase: "switching", requestId, offeredTag: tag, forceToken: undefined };
		return response === "conflict" ? { status: 409, body: {} } : { failure: "OFFLINE" };
	};
	await click("Update now");
	await click("Update now");
	if (response === "lost reply") await rebind();
	expect(dialog().getByRole("status")).toHaveTextContent("Restarting");
	expect(dialog().getByText(tag)).toBeVisible();
	await advance(2000);
	data.status = { ...current, installedTag: tag, lastTag: tag, requestId, finishedAt: 820_000, lastResult: "ready" };
	await advance(2000);
	expect(dialog().getByRole("status")).not.toHaveTextContent("Update verified");
	expect(dialog().getByText(tag)).toBeVisible();
	expect(button(/^Daemon updates/)).toHaveTextContent(tag + " installed");
	expect(posts()).toHaveLength(1);
});

it.each([
	["TLS", /certificate/],
	["LOCKED", /temporarily locked/],
	["MALFORMED", /daemon version/],
] as const)("offers a manual reconnect after a forced restart stops at %s", async (status, message) => {
	const { port, data, posts, reads } = fixture(waiting);
	window.aoData = port;
	const initial = { active: host.handle, hosts: [host], workspace: "" };
	const connections = ["ONLINE", status === "MALFORMED" ? "ONLINE" : status, "ONLINE"];
	const bootstrap: NativePort = { onmessage: null, postMessage(raw) {
		const { id, op } = JSON.parse(raw);
		if (op !== "reconnect") return;
		const next = connections.shift();
		data.invalidProjects = status === "MALFORMED" && connections.length === 1;
		const result = { ...initial, hosts: [{ ...host, status: next }], error: next === "ONLINE" ? "" : next };
		const generation = next === "ONLINE" ? (connections.length ? "c" : "d").repeat(36) : undefined;
		queueMicrotask(() => this.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ v: 1, id, result, generation }) })));
	} };
	render(<HostScreen port={bootstrap} initial={initial} />);
	await advance(0);
	await advance(500);
	await click(/River Atlas/);
	menu("Settings");
	await advance(0);
	await click(/^Daemon updates/);
	data.decide = decision => ({ status: 200, body: { ...waiting, phase: "switching", forced: true,
		requestId: decision.requestId, forceToken: undefined } });
	await click("Update now");
	await click("Update now");
	expect(dialog().getByRole("status")).toHaveTextContent("Restarting");
	await act(async () => { window.dispatchEvent(new Event("ao-network")); });
	await advance(30_000);
	expect(connections).toEqual(["ONLINE"]);
	expect(dialog().getByRole("status")).toHaveTextContent("Reconnect failed");
	expect(dialog().getByText(message)).toBeVisible();
	expect(dialog().getByText("v2.0.0")).toBeVisible();
	expect(document.querySelector(".daemon-state .busy-icon")).toBeNull();
	data.status = { ...current, installedTag: "v2.0.0", lastTag: "v2.0.0", requestId: posts()[0].requestId,
		finishedAt: 820_000, lastResult: "ready" };
	await act(async () => { fireEvent.click(dialog().getByRole("button", { name: "Reconnect" })); });
	await advance(0);
	await advance(500);
	expect(reads().at(-1)?.generation).toBe("d".repeat(36));
	expect(dialog().getByRole("status")).toHaveTextContent("Update verified");
	expect(posts()).toHaveLength(1);
});

it.each([
	["Update available", "v3.0.0"],
	["Up to date", ""],
])("shows %s for a new successful check after a failed installation", async (title, tag) => {
	const failed: UpdateStatus = { ...offer, lastResult: "verification-failed", lastTag: offer.offeredTag, finishedAt: 700_000 };
	const { data, posts } = await setup(failed);
	expect(dialog().getByRole("status")).toHaveTextContent("Update failed verification");
	data.decide = () => ({ status: 200, body: { ...failed, checkState: "checking" } });
	await click("Check again");
	data.status = { ...failed, checkedAt: 820_000, offeredTag: tag, forceToken: tag ? "next" : undefined };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent(title);
	expect(dialog().getByText(/Checked just now/)).toBeVisible();
	expect(dialog().getByText(/v2.0.0 failed verification/)).toBeVisible();
	if (tag) expect(dialog().getByText(tag)).toBeVisible();
	else expect(screen.queryByText("Update now")).toBeNull();
	expect(posts().map(p => p.action)).toEqual(["check"]);
});

it("keeps actions unavailable on a host that only supports status", async () => {
	const { data, posts } = await setup(offer);
	data.decide = () => ({ status: 405, body: {} });
	await click("Check again");
	await back();
	await click(/^Daemon updates/);
	expect(dialog().getByRole("status")).toHaveTextContent("Updates unavailable");
	expect(screen.queryByText("Update now")).toBeNull();
	expect(posts()).toHaveLength(1);
});

it("restores only fresh status on recreation during review", async () => {
	const { app, client, data, posts, reads } = await setup(offer);
	await click("Update now");
	app.unmount();
	data.status = { ...current, installedTag: "v2.0.0", lastTag: "v2.0.0", lastResult: "ready", finishedAt: 820_000 };
	render(<Pairing selected={host} client={client} />);
	await advance(0);
	expect(reads()).toHaveLength(3);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(button(/^Daemon updates/)).toHaveTextContent("v2.0.0 installed");
	await click(/^Daemon updates/);
	expect(dialog().getByRole("status")).toHaveTextContent("Running v2.0.0");
	expect(posts()).toHaveLength(0);
});

it("resists tap-through, double submission and Back during preflight", async () => {
	const { data, posts } = await setup();
	await click("Update now");
	fireEvent.click(button("Update now"), { detail: 1 });
	expect(posts()).toEqual([]);
	data.hold = true;
	await click("Update now");
	await back();
	await act(async () => data.release());
	expect(posts()).toEqual([]);
	data.hold = false;
	await click("Update now");
	const force = button("Update now");
	await act(async () => { fireEvent.click(force); fireEvent.click(force); });
	expect(posts()).toHaveLength(1);
});

it("reconciles an unanswered escalation against the previous wait and retries only the identical reviewed body", async () => {
	const { data, client, posts, rebind } = await setup(waiting);
	data.decide = () => ({ failure: "OFFLINE" });
	await click("Update now");
	await click("Update now");
	expect(client.signal.aborted).toBe(true);
	expect(dialog().getByRole("status")).toHaveTextContent("Request unconfirmed");
	await rebind();
	expect(dialog().getByRole("status")).toHaveTextContent("No restart confirmed");
	await advance(4000);
	expect(posts()).toHaveLength(1);
	expect(posts()[0]).toEqual({ action: "force", offeredTag: "v2.0.0", requestId: expect.any(String), forceToken: waiting.forceToken });
	expect(posts()[0].requestId).not.toBe("waiting");
	await click("Update now");
	await click("Cancel");
	await click("Update now");
	await click("Update now");
	expect(posts()[1]).toEqual(posts()[0]);
});

it("keeps a dispatched intent through close, lost reply and a new generation, without replay", async () => {
	const { data, posts, rebind } = await setup(waiting);
	data.decide = decision => {
		data.status = { ...waiting, phase: "switching", requestId: decision.requestId, forced: true, forceToken: undefined };
		return { failure: "OFFLINE" };
	};
	await click("Update now");
	await click("Update now");
	await back();
	await rebind();
	await click(/^Daemon updates/);
	expect(dialog().getByRole("status")).toHaveTextContent("Restarting");
	expect(dialog().getByText("v2.0.0")).toBeVisible();
	expect(screen.queryByText("Update verified")).toBeNull();
	data.status = { ...current, requestId: posts()[0].requestId, finishedAt: 821_000, lastResult: "ready",
		installedTag: "v2.0.0", lastTag: "v2.0.0" };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent("Update verified");
	await click("Done");
	expect(button(/Daemon updates/)).toHaveTextContent("v2.0.0 installed");
	expect(posts()).toHaveLength(1);
});

it.each([
	["wrong version", { installedTag: "v1.0.0" }, "Couldn’t verify"],
	["wrong tag", { lastTag: "v3.0.0" }, "Couldn’t verify"],
	["old result", { finishedAt: 90_000 }, "Couldn’t verify"],
	["different decision", { requestId: "other" }, "Couldn’t verify"],
	["rollback", { installedTag: "v1.0.0", lastResult: "rolled-back" }, "Update rolled back"],
	["verification", { lastResult: "verification-failed" }, "failed verification"],
	["recovery", { lastResult: "recovery-required" }, "Recovery required"],
	["interrupted but installed", { lastResult: "interrupted" }, "Running v2.0.0"],
] as const)("never claims success for %s", async (_, patch, message) => {
	const { data, posts } = await setup({ ...offer, finishedAt: 90_000, lastTag: "v2.0.0", lastResult: "ready" });
	data.decide = decision => ({ status: 200, body: { ...data.status, requestId: decision.requestId, forced: true, phase: "switching" } });
	await click("Update now");
	await click("Update now");
	data.status = { ...current, requestId: posts()[0].requestId, finishedAt: 821_000, lastResult: "ready",
		installedTag: "v2.0.0", lastTag: "v2.0.0", ...patch };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent(message);
	expect(screen.queryByText("Update verified")).toBeNull();
});

it("follows independent auto policy without forcing or submitting a second check", async () => {
	const { data, posts } = await setup(current);
	data.decide = () => ({ status: 200, body: { ...current, checkState: "checking" } });
	await click("Check for updates");
	data.status = { ...waiting, automatic: true, autoUpdateWhenIdle: true };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent("Waiting for idle");
	expect(button("Update now")).toBeEnabled();
	data.status = { ...current, requestId: waiting.requestId, installedTag: waiting.offeredTag,
		lastResult: "ready", lastTag: waiting.offeredTag, finishedAt: 820_000 };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent("Running v2.0.0");
	expect(posts().map(d => d.action)).toEqual(["check"]);
});

it.each([
	["pinned", { mode: "pinned" }],
	["unmanaged", { mode: "source" }],
	["switching", { phase: "switching", requestId: "switch" }],
	["forced", { phase: "pending", forced: true, requestId: "force" }],
	["malformed", { checkedAt: "recently" }],
	["no token", { forceToken: undefined }],
	["bad token", { forceToken: " " }],
	["missing identity", { hostId: "" }],
])("hides force when %s", async (label, fields) => {
	const { posts } = await setup({ ...offer, ...fields } as UpdateStatus);
	expect(screen.queryByText("Update now")).toBeNull();
	if (label === "pinned") {
		expect(screen.getByText("Managed on the host")).toBeVisible();
		expect(screen.queryByText("Check for updates")).toBeNull();
	}
	expect(posts()).toEqual([]);
});

it("retires a review on readiness loss and a delayed decision on switch without acting on B", async () => {
	const { client, data, rebind, posts } = await setup();
	await click("Update now");
	await act(async () => { client.loseContinuity(); client.reconciled(client.continuity); });
	expect(screen.queryByText("Update now?")).toBeNull();
	await click("Update now");
	data.hold = true;
	await click("Update now");
	const late = data.release;
	data.hold = false;
	data.status = { ...current, hostId: "daemon-B", mode: "pinned" };
	await rebind(other);
	await act(async () => late());
	expect(screen.queryByRole("dialog")).toBeNull();
	await click(/^Daemon updates/);
	expect(dialog().getByText("Mac")).toBeVisible();
	expect(posts()).toEqual([]);
});

it.each([
	[{ status: 404, body: {} }, "Updates unavailable"],
	[{ status: 503, body: {} }, "Update service unavailable"],
	[{ status: 403, body: {} }, "Access lost"],
	[{ status: 200, body: { ...offer, hostId: "daemon-B" } }, "Host identity changed"],
])("withdraws confirmation on host error %#", async (response, message) => {
	const { data, posts } = await setup();
	await click("Update now");
	data.read = () => response;
	await advance(15000);
	expect(dialog().getByRole("status")).toHaveTextContent(message);
	expect(screen.queryByText("Update now")).toBeNull();
	expect(posts()).toEqual([]);
});

it("uses one live region and does not announce clock ticks or identical observations again", async () => {
	const { data } = await setup(waiting);
	const live = dialog().getByRole("status");
	const changes: string[] = [];
	const observer = new MutationObserver(() => changes.push(live.textContent ?? ""));
	observer.observe(live, { characterData: true, childList: true, subtree: true });
	data.status = { ...waiting, hostTime: 850_000 };
	await advance(4000);
	expect(changes).toEqual([]);
	data.status = { ...waiting, phase: "preparing" };
	await advance(4000);
	expect(changes).toEqual(["Preparing the update… · v2.0.0"]);
	expect(button("Update now")).toBeEnabled();
	observer.disconnect();
});

it("never overlaps a slow poll or cancels an already dispatched POST when closing the sheet", async () => {
	const { requests, data, reads, posts } = await setup(waiting);
	data.hold = true;
	await advance(8000);
	expect(reads()).toHaveLength(3); // entry, open and one outstanding poll
	await act(async () => data.release());
	data.hold = false;
	data.holdPost = true;
	data.decide = decision => {
		data.status = { ...waiting, requestId: decision.requestId, phase: "preparing", forced: true, forceToken: undefined };
		return { status: 200, body: data.status };
	};
	await click("Update now");
	await click("Update now");
	await back();
	await advance(3000);
	expect(requests.filter(r => r.op === "cancel")).toHaveLength(0);
	await click(/^Daemon updates/);
	expect(reads()).toHaveLength(4);
	await act(async () => data.release());
	expect(reads()).toHaveLength(5);
	expect(posts()).toHaveLength(1);
	expect(dialog().getByRole("status")).toHaveTextContent("Preparing");
});

it("does not send a decision if the check races a policy update or discovery resumes during review", async () => {
	const { data, posts } = await setup(offer);
	data.status = { ...offer, checkState: "checking" };
	await click("Update now");
	await click("Update now");
	expect(button("Update now")).toBeDisabled();
	await back();
	data.status = offer;
	await advance(2000);
	data.status = { ...waiting, automatic: true };
	await click("Check again");
	expect(dialog().getByRole("status")).toHaveTextContent("Waiting for idle");
	expect(posts()).toHaveLength(0);
});

it("forgets unresolved consent when a same-tag replacement arrives after a lost reply", async () => {
	const { data, posts, rebind } = await setup();
	data.decide = () => ({ failure: "OFFLINE" });
	await click("Update now");
	await click("Update now");
	data.status = { ...offer, forceToken: "other-selection" };
	await rebind();
	expect(dialog().getByRole("status")).toHaveTextContent("The update changed");
	await click("Update now");
	await click("Update now");
	expect(posts()[1]).toMatchObject({ forceToken: "other-selection" });
	expect(posts()[1].requestId).not.toBe(posts()[0].requestId);
});

it("does not follow a substituted target or credit a historical ready result", async () => {
	const { data, posts } = await setup(offer);
	data.decide = decision => ({ status: 200, body: { ...waiting, requestId: decision.requestId, forced: true, phase: "preparing" } });
	await click("Update now");
	await click("Update now");
	data.status = { ...waiting, phase: "switching", offeredTag: "v3.0.0", requestId: posts()[0].requestId };
	await advance(2000);
	data.status = { ...current, requestId: posts()[0].requestId, finishedAt: 822_000, lastResult: "ready",
		installedTag: "v3.0.0", lastTag: "v3.0.0" };
	await advance(2000);
	expect(dialog().getByRole("status")).toHaveTextContent("Couldn’t verify");
	expect(screen.getByText(/Expected v2.0.0. Running v3.0.0/)).toBeVisible();
});

it("does not replay or keep review when the saved address or label changes, or access is revoked", async () => {
	const { app, client, posts } = await setup();
	for (const selected of [{ ...host, label: "Different lab" }, { ...host, address: "https://other.invalid" }]) {
		await click("Update now");
		await act(async () => app.rerender(<Pairing selected={selected} client={client} />));
		expect(screen.queryByRole("dialog")).toBeNull();
		await click(/^Daemon updates/);
	}
	await click("Update now");
	await act(async () => app.rerender(<Pairing selected={{ ...host, status: "REVOKED" }} />));
	await click(/^Daemon updates/);
	expect(dialog().getByRole("status")).toHaveTextContent("Access lost");
	expect(posts()).toEqual([]);
});
