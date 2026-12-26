import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "./App";
import { request, type NativePort } from "./bridge";

function adapter() {
	const sent: { v: number; op: string; id: string }[] = [];
	const port: NativePort = { postMessage: data => sent.push(JSON.parse(data)), onmessage: null };
	const reply = (result: string, id = sent.at(-1)!.id) =>
		port.onmessage!(new MessageEvent("message", { data: JSON.stringify({ v: 1, id, result }) }));
	return { sent, port, reply };
}

afterEach(() => vi.useRealTimers());

it("renders the shared pairing entry only after a matching bootstrap reply", async () => {
	const { sent, port, reply } = adapter();
	render(<App port={port} />);
	expect(sent[0]).toEqual({ v: 1, op: "bootstrap", id: expect.any(String) });
	await act(async () => { reply("unpaired", "stale"); });
	expect(screen.getByRole("status")).toHaveTextContent("Starting");
	await act(async () => { reply("unpaired"); });
	expect(screen.getByRole("heading", { name: "Pair a host" })).toBeVisible();
	expect(screen.getByRole("status")).toHaveTextContent("Starting");
	for (const label of ["Address", "Host name", "Pairing code"]) {
		expect(screen.getByLabelText(label)).toBeDisabled();
	}
	expect(screen.getByRole("button", { name: "Pair host" })).toBeDisabled();
	expect(sent[1].op).toBe("ready");
	await act(async () => { reply("ready"); });
	expect(screen.getByRole("status")).toHaveTextContent("No host paired");
	expect(port.onmessage).toBeNull();
});

it("fails closed, allows retry and cancels on unmount", async () => {
	const { sent, port, reply } = adapter();
	const app = render(<App port={port} />);
	await act(async () => { reply("unexpected"); });
	expect(screen.getByRole("alert")).toHaveTextContent("Couldn’t start AO");
	fireEvent.click(screen.getByText("Try again"));
	expect(sent[1].id).not.toBe(sent[0].id);
	app.unmount();
	expect(sent[2]).toEqual({ ...sent[1], op: "cancel" });
	expect(port.onmessage).toBeNull();
});

it("bounds pending work and removes the listener on timeout", async () => {
	vi.useFakeTimers();
	const { sent, port } = adapter();
	const signal = new AbortController().signal;
	const pending = request(port, "bootstrap", signal);
	await expect(request(port, "bootstrap", signal)).rejects.toThrow("unavailable");
	vi.advanceTimersByTime(5000);
	await expect(pending).rejects.toThrow("Startup failed");
	expect(sent.at(-1)).toEqual({ ...sent[0], op: "cancel" });
	expect(port.onmessage).toBeNull();
});
