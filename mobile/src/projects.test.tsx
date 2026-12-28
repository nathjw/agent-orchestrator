import { header, more } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { HostScreen } from "./HostScreen";
import type { NativePort } from "./bridge";

afterEach(() => {
	delete window.aoData;
	vi.useRealTimers();
});

function setup() {
	vi.useFakeTimers();
	const host = { handle: "a".repeat(36), label: "Lab", status: "ONLINE" as const, address: "https://lab.invalid" };
	const initial = { active: host.handle, hosts: [host], workspace: "" };
	const control: { id: string; op: string }[] = [];
	const operations: { id: string; op: string }[] = [];
	const port: NativePort = { onmessage: null, postMessage: data => control.push(JSON.parse(data)) };
	const api: NativePort = { onmessage: null, postMessage: data => operations.push(JSON.parse(data)) };
	window.aoData = api;
	const app = render(<HostScreen initial={initial} port={port} />);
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
	expect(screen.getByText(/Last known data/)).toBeVisible();
	expect(api.onmessage).toBeNull();
	expect(probes()).toHaveLength(1);
	await act(() => vi.advanceTimersByTimeAsync(5000));
	expect(probes()).toHaveLength(2);
	await connected("Second");
	expect(screen.queryByText("First")).toBeNull();
	more("Manage hosts");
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
	more("Manage hosts");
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
