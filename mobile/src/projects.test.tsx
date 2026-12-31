import { header } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { HostScreen } from "./HostScreen";
import { messages } from "./hosts";
import type { NativePort } from "./bridge";

afterEach(() => {
	delete window.aoData;
	delete window.aoDocuments;
	vi.useRealTimers();
	vi.restoreAllMocks();
});

function setup(coldLaunch = false, editor?: string, view?: string, status: "ONLINE" | "OFFLINE" = "ONLINE") {
	vi.useFakeTimers();
	const host = { handle: "a".repeat(36), label: "Lab", status, address: "https://lab.invalid" };
	const initial = { active: host.handle, hosts: [host], workspace: "" };
	const control: { id: string; op: string; view?: string }[] = [];
	const operations: { id: string; op: string }[] = [];
	const port: NativePort = { onmessage: null, postMessage: data => control.push(JSON.parse(data)) };
	const api: NativePort = { onmessage: null, postMessage: data => operations.push(JSON.parse(data)) };
	window.aoData = api;
	const app = render(<HostScreen initial={{ ...initial, editor }} port={port} coldLaunch={coldLaunch} view={view} />);
	const probes = () => control.filter(c => c.op === "reconnect" || c.op === "hosts");
	async function respond(receiver: NativePort, value: object) {
		await act(async () => {
			receiver.onmessage!(new MessageEvent("message", { data: JSON.stringify({ v: 1, ...value }) }));
		});
	}
	async function connected(label: string, hosts = initial.hosts) {
		await respond(port, { id: probes().at(-1)!.id, generation: String(probes().length).repeat(36),
			result: { ...initial, hosts, error: "" } });
		expect(operations.at(-1)?.op).toBe("events");
		await respond(api, { ...operations.at(-1), event: { type: "cursor", seq: "0" } });
		await act(() => vi.advanceTimersByTimeAsync(500));
		expect(operations.at(-1)?.op).toBe("listProjects");
		await respond(api, { ...operations.at(-1), status: 200, body: { projects: [{ name: label, id: "same" }] } });
		await respond(api, { ...operations.at(-1), status: 200, body: { entries: [], hasMore: false } });
	}
	return { host, initial, port, api, app, probes, respond, connected, operations, control };
}

it("keeps deliberate host management on recreation until Back returns to the workspace", async () => {
	const original = setup();
	await original.connected("First");
	header("Manage hosts");
	const view = original.control.findLast(c => c.op === "remember")?.view;
	expect(view).toBeTruthy();
	original.app.unmount();
	const restored = setup(false, undefined, view);
	await restored.connected("First");
	expect(screen.getByLabelText("Settings for Lab")).toBeVisible();
	act(() => { window.aoBack?.(); });
	expect(screen.getByText("First")).toBeVisible();
	expect(restored.control.findLast(c => c.op === "remember")?.view).toBe("");
});

it("keeps a saved host edit on cold launch without opening the keyboard", async () => {
	const editor = JSON.stringify({ page: "a".repeat(36), label: "Unsent", address: "lab.invalid", field: "label" });
	const { connected, operations } = setup(true, editor);
	const field = screen.getByLabelText("Host name");
	expect(field).not.toHaveFocus();
	await connected("First");
	expect(field).toHaveValue("Unsent");
	expect(screen.queryByLabelText("Task list")).toBeNull();
	expect(operations.map(op => op.op)).not.toContain("listSessions");
});

it("opens without a picker, retains the project through probes and retries, then drops it on identity failure", async () => {
	const { host, initial, port, api, probes, respond, operations, connected } = setup(true);
	expect(screen.getByRole("status")).toHaveTextContent("Checking host");
	expect(screen.queryByRole("banner")).toBeNull();
	await connected("First");
	const list = screen.getByLabelText("Task list");
	expect(list).toBeVisible();
	const retry = () => screen.queryByRole("button", { name: "Reconnect" });
	fireEvent(window, new Event("ao-background"));
	expect(screen.getByRole("banner")).not.toHaveTextContent(/Reconnecting|\?/);
	await act(() => vi.advanceTimersByTimeAsync(200));
	expect(screen.getByRole("banner")).toHaveTextContent("Reconnecting · Drafts only");
	expect(screen.getByRole("banner")).not.toHaveTextContent("?");
	expect(retry()).toBeNull();
	fireEvent(window, new Event("ao-network"));
	expect(retry()).toBeNull();
	const probe = async (status: string) => respond(port, { id: probes().at(-1)!.id, generation: "b".repeat(36),
		result: { ...initial, hosts: [{ ...host, status }], error: status === "ONLINE" ? "" : status } });
	await probe("OFFLINE");
	const row = screen.getByText("Offline · Drafts only");
	expect(row).toBeVisible();
	expect(document.querySelector("time")).toHaveAttribute("aria-label", expect.stringMatching(/GMT/));
	fireEvent.click(retry()!);
	fireEvent.click(retry()!);
	expect(probes()).toHaveLength(3);
	await probe("ONLINE");
	expect(retry()).toBeDisabled();
	expect(row).toBeVisible();
	await respond(api, { ...operations.at(-1), event: { type: "cursor", seq: "2" } });
	await act(() => vi.advanceTimersByTimeAsync(500));
	expect(retry()).toBeDisabled();
	await respond(api, { ...operations.at(-1), status: 200, body: { projects: [{ name: "Changed", id: "same" }] } });
	expect(row).not.toBeInTheDocument();
	expect(retry()).toBeNull();
	expect(list).toBeVisible();
	fireEvent(window, new Event("ao-network"));
	await probe("IDENTITY");
	expect(list).not.toBeInTheDocument();
	expect(screen.getByText(/Host identity couldn’t be verified/)).toBeVisible();
});

it.each(["ONLINE", "OFFLINE"])("checks new task files on return with the %s host probe still pending", async status => {
	const { host, initial, port, probes, respond, connected } = setup(true);
	await connected("First");
	header("New task");
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Compare routes" } });
	if (status === "OFFLINE") {
		fireEvent(window, new Event("ao-network"));
		await respond(port, { id: probes().at(-1)!.id, result: { ...initial, hosts: [{ ...host, status }], error: status } });
		expect(screen.getByText("Offline · Drafts only")).toBeVisible();
	}

	const file = { id: "local", name: "map.jpg", mimeType: "image/jpeg", bytes: 120 };
	const requests: { id: string; op: string; file?: string }[] = [];
	const documents: NativePort = { onmessage: null, postMessage: raw => requests.push(JSON.parse(raw)) };
	window.aoDocuments = documents;
	const attach = () => screen.getByRole("button", { name: "Attach files" });
	const previous = probes().length;
	fireEvent.click(attach());
	expect(requests[0].op).toBe("pick");
	fireEvent(window, new Event("ao-background"));
	const finishPick = () => respond(documents, { ...requests[0], result: [file] });
	if (status === "ONLINE") {
		fireEvent(window, new Event("ao-network"));
		await finishPick();
	} else {
		// The import can finish before the WebView becomes visible again.
		const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
		await finishPick();
		fireEvent(window, new Event("ao-network"));
		expect(requests).toHaveLength(1);
		hidden.mockReturnValue(false);
		fireEvent(document, new Event("visibilitychange"));
	}
	expect(probes()).toHaveLength(previous + 1);
	expect(requests[1]).toMatchObject({ op: "check", file: file.id });
	expect(attach()).toBeDisabled();
	await respond(documents, { ...requests[1], result: file });
	expect(attach()).toBeEnabled();
	expect(screen.getByRole("button", { name: "Review & start" })).toBeDisabled();
	expect(document.querySelector(".editor-notices")).toBeEmptyDOMElement();
});

it("exposes recovery after a hidden mount resumes with the same offline status", async () => {
	const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
	const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
	const { port, initial, probes, respond } = setup(false, undefined, undefined, "OFFLINE");
	expect(probes()).toHaveLength(0);
	visibility.mockReturnValue("visible");
	hidden.mockReturnValue(false);
	fireEvent(document, new Event("visibilitychange"));
	expect(probes()).toHaveLength(1);
	expect(screen.getByRole("status")).toHaveTextContent("Checking host");
	await respond(port, { id: probes()[0].id, result: { ...initial, error: "OFFLINE" } });
	expect(screen.getByRole("button", { name: "Reconnect" })).toBeEnabled();
	expect(screen.getByLabelText("Settings for Lab")).toBeEnabled();
	expect(screen.getByText("Pair another host")).toBeEnabled();
	expect(probes()).toHaveLength(1);
});

it.each([
	{ op: "pair", error: "CANCELLED" },
	{ op: "pair", error: "ADDRESS" },
	{ op: "pair", error: "LABEL" },
	{ op: "pair", error: "TRUST" },
	{ op: "save", error: "LABEL" },
] as const)("returns to the cached offline workspace after $op reports $error without a snapshot", async ({ op, error }) => {
	const { host, initial, connected, port, api, respond, probes, control, operations } = setup();
	await connected("First");
	fireEvent(window, new Event("ao-network"));
	await respond(port, { id: probes().at(-1)!.id, result: { ...initial, hosts: [{ ...host, status: "OFFLINE" }], error: "OFFLINE" } });
	expect(screen.getByText("Offline · Drafts only")).toBeVisible();
	const reads = operations.length;
	header("Manage hosts");
	fireEvent.click(op === "pair" ? screen.getByText("Pair another host") : screen.getByLabelText("Settings for Lab"));
	fireEvent.change(screen.getByLabelText("Host name"), { target: { value: error === "LABEL" ? "Other\tHost" : "Other" } });
	const address = error === "ADDRESS" ? "https://" : error === "TRUST" ? "http://other.invalid" : "https://other.invalid";
	fireEvent.change(screen.getByLabelText("Address"), { target: { value: address } });
	if (error === "TRUST") fireEvent.click(screen.getByRole("checkbox"));
	fireEvent.click(screen.getByText(op === "pair" ? "Continue to pairing code" : "Save changes"));
	await respond(port, { id: control.findLast(c => c.op === op)!.id, result: { error } });
	if (error === "CANCELLED") expect(screen.queryByRole("alert")).toBeNull();
	else expect(screen.getByRole("alert")).toHaveTextContent(messages[error]);
	act(() => { window.aoBack?.(); });
	fireEvent.click(screen.getByRole("button", { name: "Discard" }));
	header("Return to workspace");
	expect(screen.getByText("First")).toBeVisible();
	expect(screen.getByText("Offline · Drafts only")).toBeVisible();
	fireEvent.click(screen.getByText("First"));
	header("New task");
	expect(screen.getByLabelText("Review & start")).toBeDisabled();
	expect(api.onmessage).toBeNull();
	expect(operations).toHaveLength(reads);
});

it("recovers from a first feed that never sends a cursor", async () => {
	const { initial, port, probes, respond } = setup(true);
	await respond(port, { id: probes()[0].id, generation: "b".repeat(36), result: { ...initial, error: "" } });
	expect(screen.getByRole("status")).toHaveTextContent("Loading projects");
	expect(screen.queryByRole("banner")).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(40000));
	expect(screen.getByText("Live updates unavailable.")).toBeVisible();
	expect(screen.getByRole("button", { name: "Reconnect" })).toBeEnabled();
});

it("leaves a malformed project snapshot for manual reconnect and shows the reason", async () => {
	const { initial, port, api, probes, respond, connected, operations } = setup();
	await respond(port, { id: probes()[0].id, generation: "1".repeat(36), result: { ...initial, error: "" } });
	await respond(api, { ...operations.at(-1), event: { type: "cursor", seq: "0" } });
	await act(() => vi.advanceTimersByTimeAsync(500));
	expect(operations.at(-1)?.op).toBe("listProjects");
	await respond(api, { ...operations.at(-1), failure: "MALFORMED" });
	expect(api.onmessage).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(120000));
	expect(probes()).toHaveLength(1);
	fireEvent(window, new Event("ao-network"));
	expect(probes()).toHaveLength(1);
	expect(screen.getByText("The host returned invalid data.")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Reconnect" }));
	expect(probes()).toHaveLength(2);
	await connected("Recovered");
	expect(screen.getByText("Recovered")).toBeVisible();
	expect(screen.queryByText(/invalid data/)).toBeNull();
});

it("keeps the last good projects visible with the malformed refresh reason", async () => {
	const { api, probes, respond, connected, operations } = setup();
	await connected("First");
	await respond(api, { ...operations.find(op => op.op === "events"),
		event: { type: "project_updated", seq: "1", projectId: "same", sessionId: "" } });
	await act(() => vi.advanceTimersByTimeAsync(500));
	await respond(api, { ...operations.findLast(op => op.op === "listProjects"), failure: "MALFORMED" });
	await act(() => vi.advanceTimersByTimeAsync(120000));
	expect(probes()).toHaveLength(1);
	expect(screen.getByText("First")).toBeVisible();
	expect(screen.getByText("The host returned invalid data.")).toBeVisible();
	expect(screen.getByText(/Last synced/)).toBeVisible();
	expect(screen.getByRole("button", { name: "Reconnect" })).toBeEnabled();
});

it.each([{ failure: "IDENTITY" }, { status: 421, body: {} }])("keeps live identity failure %j in host settings", async failure => {
	const { host, api, respond, connected, operations } = setup();
	const other = { ...host, label: "Office", address: "https://office.invalid", handle: "b".repeat(36) };
	await connected("First", [host, other]);
	await respond(api, { ...operations.findLast(op => op.op === "events"), ...failure });
	const reason = "Host identity changed. Verify the address.";
	expect(screen.getByText(reason)).toBeVisible();
	fireEvent.click(screen.getByLabelText("Settings for Lab"));
	expect(screen.getByRole("banner")).toHaveTextContent("Check connection");
	expect(screen.getByText(reason)).toBeVisible();
	expect(screen.queryByText("Verified", { selector: "p" })).toBeNull();
	header("Close");
	fireEvent.click(screen.getByLabelText("Settings for Office"));
	expect(screen.getByRole("banner")).toHaveTextContent("OfficeVerified");
	expect(screen.getByText("Verified", { selector: "p" })).toBeVisible();
	expect(screen.queryByText(reason)).toBeNull();
});

it("keeps a revocation storage warning after a successful in-memory host refresh", async () => {
	const { host, initial, port, api, probes, respond, connected, operations } = setup();
	await connected("First");
	await respond(api, { ...operations.findLast(op => op.op === "events"), failure: "STORAGE" });
	expect(probes().at(-1)?.op).toBe("hosts");
	await respond(port, { id: probes().at(-1)!.id,
		result: { ...initial, hosts: [{ ...host, status: "REVOKED" }], error: "" } });
	expect(screen.getByText(/Selected · Revoked/)).toBeVisible();
	expect(screen.queryByText("First")).toBeNull();
	expect(screen.getByRole("alert")).toHaveTextContent(/Secure storage.*drafts may return after restart/);
});

it("displays live projects, protects offline edits and rechecks on network change, silence, foreground and revocation", async () => {
	const { host, initial, port, api, app, probes, respond, connected, operations, control } = setup();
	await connected("First");
	expect(screen.getByText("First")).toBeVisible();
	expect(screen.queryByText(/Last synced/)).toBeNull();
	expect(screen.queryByRole("searchbox")).toBeNull();
	header("Search");
	fireEvent.change(screen.getByLabelText("Search projects"), { target: { value: "SAME" } });
	expect(screen.getByText("First")).toBeVisible();
	fireEvent.change(screen.getByLabelText("Search projects"), { target: { value: "unmatched" } });
	expect(screen.getByText("No matching projects.")).toBeVisible();
	act(() => { window.aoBack?.(); });
	expect(screen.getByRole("button", { name: "Search" })).toHaveFocus();
	expect(screen.getByText("First")).toBeVisible();
	await act(() => vi.advanceTimersByTimeAsync(40000));
	expect(screen.getByText(/Offline · Drafts only/)).toBeVisible();
	expect(api.onmessage).toBeNull();
	expect(probes()).toHaveLength(1);
	await act(() => vi.advanceTimersByTimeAsync(5000));
	expect(probes()).toHaveLength(2);
	await connected("Second");
	expect(screen.queryByText("First")).toBeNull();
	header("Manage hosts");
	expect(screen.getByText(/Last synced/)).toBeVisible();
	fireEvent.click(screen.getByLabelText("Settings for Lab"));
	fireEvent.change(screen.getByLabelText("Host name"), { target: { value: "Unsent" } });
	fireEvent(window, new Event("ao-background"));
	expect(api.onmessage).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(120000));
	expect(probes()).toHaveLength(2);
	fireEvent(window, new Event("ao-network"));
	await connected("Third");
	expect(screen.getByLabelText("Host name")).toHaveValue("Unsent");
	expect(control.some(command => command.op === "save")).toBe(false);
	fireEvent(window, new Event("ao-network"));
	await connected("Fourth");
	await respond(api, { ...operations.findLast(op => op.op === "events"), status: 401, body: { code: "DEVICE_REVOKED" } });
	expect(probes().at(-1)?.op).toBe("hosts");
	await respond(port, { id: probes().at(-1)!.id,
		result: { ...initial, hosts: [{ ...host, status: "REVOKED" }], error: "" } });
	await act(() => vi.advanceTimersByTimeAsync(120000));
	expect(probes()).toHaveLength(5);
	expect(api.onmessage).toBeNull();
	app.unmount();
});

it("retires the previous pairing before opening an identically named project through Manage hosts", async () => {
	const { api, port, control, host, initial, probes, respond, operations } = setup();
	const other = { ...host, label: "Office", address: "https://office.invalid", handle: "b".repeat(36) };
	const snapshot = { ...initial, hosts: [host, other], error: "" };
	async function catalog(id: string, active: string, generation: string) {
		await respond(port, { id, generation, result: { ...snapshot, active } });
		await respond(api, { ...operations.at(-1), event: { type: "cursor", seq: "0" } });
		await act(() => vi.advanceTimersByTimeAsync(500));
		await respond(api, { ...operations.at(-1), status: 200, body: { projects: [{ name: "Atlas", id: "same" }] } });
		fireEvent.click(screen.getByRole("button", { name: /Atlas/ }));
	}
	await catalog(probes()[0].id, host.handle, "1".repeat(36));
	const old = operations.find(op => op.op === "listSessions")!;
	header("Search");
	fireEvent.change(screen.getByLabelText("Search tasks"), { target: { value: "Unsent" } });
	header("Close search");
	header("Menu");
	const switcher = screen.getByRole("button", { name: /Switch project or host · Atlas · Lab · Verified/ });
	expect(switcher).toHaveFocus();
	fireEvent.click(switcher);
	header("Manage hosts");
	expect(screen.getByText(/Last synced/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: /Office Verified/ }));
	expect(api.onmessage).toBeNull();
	await catalog(control.find(op => op.op === "select")!.id, other.handle, "2".repeat(36));
	header("Search");
	expect(screen.getByLabelText("Search tasks")).toHaveValue("");
	header("Close search");
	header("Menu");
	expect(screen.getByRole("button", { name: /Switch project or host/ })).toHaveTextContent("Office");
	await respond(api, { ...old, status: 403 });
	expect(screen.queryByText(/Access denied/)).toBeNull();
	expect(operations.at(-1)).toMatchObject({ op: "listSessions", handle: other.handle });
});

it("surfaces a download revocation write failure even during picker reconnect", async () => {
	const { host, initial, port, probes, respond, connected } = setup();
	await connected("First");
	fireEvent(window, new Event("ao-background"));
	fireEvent(window, new Event("ao-network"));
	const reconnect = probes().at(-1)!;
	expect(reconnect.op).toBe("reconnect");
	fireEvent(window, new Event("ao-revocation-storage-failure"));
	const revoked = { ...initial, hosts: [{ ...host, status: "REVOKED" }] };
	await respond(port, { id: reconnect.id, result: { ...revoked, error: "REVOKED" } });
	const refresh = probes().at(-1)!;
	expect(refresh.op).toBe("hosts");
	await respond(port, { id: refresh.id, result: { ...revoked, error: "" } });
	expect(screen.getByText(/old pairing and drafts may return after restart/)).toBeVisible();
	expect(screen.queryByText("First")).toBeNull();
});
