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
	async function connected(label: string) {
		await respond(port, { id: probes().at(-1)!.id, generation: String(probes().length).repeat(36),
			result: { ...initial, error: "" } });
		expect(operations.at(-1)?.op).toBe("events");
		await respond(api, { ...operations.at(-1), event: { type: "cursor", seq: "0" } });
		await act(() => vi.advanceTimersByTimeAsync(500));
		expect(operations.at(-1)?.op).toBe("listProjects");
		await respond(api, { ...operations.at(-1), status: 200, body: { projects: [{ name: label, id: "same" }] } });
	}
	return { host, initial, port, api, app, probes, respond, connected, operations, control };
}

it("keeps a revocation storage warning after a successful in-memory host refresh", async () => {
	const { host, initial, port, api, probes, respond, connected, operations } = setup();
	await connected("First");
	await respond(api, { ...operations.at(-2), failure: "STORAGE" });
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
	expect(screen.getByText(/Last synced/)).toBeVisible();
	await act(() => vi.advanceTimersByTimeAsync(40000));
	expect(screen.getByText(/Last known data/)).toBeVisible();
	expect(api.onmessage).toBeNull();
	expect(probes()).toHaveLength(1);
	await act(() => vi.advanceTimersByTimeAsync(5000));
	expect(probes()).toHaveLength(2);
	await connected("Second");
	expect(screen.queryByText("First")).toBeNull();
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
	await respond(api, { ...operations.at(-2), status: 401, body: { code: "DEVICE_REVOKED" } });
	expect(probes().at(-1)?.op).toBe("hosts");
	await respond(port, { id: probes().at(-1)!.id,
		result: { ...initial, hosts: [{ ...host, status: "REVOKED" }], error: "" } });
	await act(() => vi.advanceTimersByTimeAsync(120000));
	expect(probes()).toHaveLength(5);
	expect(api.onmessage).toBeNull();
	app.unmount();
});
