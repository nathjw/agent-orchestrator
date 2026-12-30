import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { full, phone, unreadable } from "./test/setup";
import { App } from "./App";
import { HostScreen } from "./HostScreen";
import type { NativePort } from "./bridge";
import { HostScopes, parseResult, type Host, type Snapshot } from "./hosts";

const lab: Host = { label: "Lab", handle: "a".repeat(36), address: "https://lab.invalid", status: "ONLINE" };
const other: Host = { label: "Home", handle: "b".repeat(36), address: "https://home.invalid", status: "ONLINE" };
const empty = { hosts: [], active: "" };
const one = { hosts: [lab], active: lab.handle };

function setup(initial: Snapshot = empty, view?: string) {
	const sent: Record<string, string>[] = [];
	const port: NativePort = { postMessage: data => sent.push(JSON.parse(data)), onmessage: null };
	const app = render(<HostScreen port={port} initial={initial} view={view} />);
	const latest = () => sent.filter(x => !["remember", "editor"].includes(x.op)).at(-1)!;
	const reply = async (snapshot: Snapshot, error = "") => act(async () => {
		port.onmessage!(new MessageEvent("message", { data: JSON.stringify({ v: 1, id: latest().id, result: { workspace: "", ...snapshot, error } }) }));
	});
	return { app, latest, reply, sent, port };
}

function fill(name: string, value: string) {
	fireEvent.change(screen.getByLabelText(name), { target: { value } });
}

const light = { theme: "light", density: "normal" };
const workspace = JSON.stringify({ v: 1, handle: lab.handle, entries: [
	[JSON.stringify(["", null, null, null, null, "theme"]), "light"],
	[JSON.stringify(["", null, null, null, null, "compact"]), false],
] });

it("keeps the native entry colours through a held bootstrap, failure, retry and reconnect", async () => {
	const root = document.documentElement;
	Object.assign(root.dataset, light);
	let request: { op: string; id: string };
	const port: NativePort = { onmessage: null, postMessage(raw) { request = JSON.parse(raw); } };
	const reply = async (op: string, result: unknown) => act(async () => {
		expect(request.op).toBe(op);
		port.onmessage!(new MessageEvent("message", { data: JSON.stringify({ v: 1, id: request.id, result, coldLaunch: true }) }));
	});
	window.aoData = { onmessage: null, postMessage() {} };
	const app = render(<App port={port} />);
	try {
		expect(screen.getByRole("status")).toHaveTextContent("Starting");
		expect(root.querySelectorAll(".startup .chat-lattice-dot")).toHaveLength(16);
		expect(root.dataset).toMatchObject(light);
		await reply("bootstrap", "unavailable");
		expect(screen.getByRole("alert")).toHaveTextContent("Couldn’t start AO");
		expect(root.dataset).toMatchObject(light);
		fireEvent.click(screen.getByText("Try again"));
		await reply("bootstrap", "started");
		await reply("ready", "ready");
		expect(root.dataset).toMatchObject(light);
		await reply("hosts", { ...one, workspace, error: "" });
		expect(screen.getByRole("status")).toHaveTextContent("Checking host");
		expect(root.dataset).toMatchObject(light);
		await reply("reconnect", { ...one, workspace, hosts: [{ ...lab, status: "OFFLINE" }], error: "OFFLINE" });
		expect(screen.getByText("Reconnect")).toBeVisible();
		expect(root.dataset).toMatchObject(light);
	} finally {
		app.unmount();
		delete window.aoData;
	}
});

it("shows the destination, requires fresh HTTP consent and leaves all code entry to Android", async () => {
	const { latest, reply, sent } = setup();
	fill("Host name", "Lab");
	fill("Address", "lab.invalid:3011");
	expect(screen.getByText("http://lab.invalid:3011")).toBeVisible();
	const button = screen.getByRole("button", { name: /Continue/ });
	expect(button).toBeDisabled();
	fireEvent.click(button);
	expect(latest()).toBeUndefined();
	fireEvent.click(screen.getByRole("checkbox"));
	expect(button).toBeEnabled();
	fill("Address", "lab.invalid:3012");
	expect(screen.getByRole("checkbox")).not.toBeChecked();
	expect(button).toBeDisabled();
	fireEvent.click(screen.getByRole("checkbox"));
	fireEvent.click(button);
	expect(latest()).toEqual({ v: 1, id: expect.any(String), op: "pair", label: "Lab", address: "lab.invalid:3012", trusted: true });
	expect(document.querySelector('[type="password"]')).toBeNull();
	expect(button).toBeDisabled();
	await reply(empty, "DENIED");
	expect(screen.getByRole("alert")).toHaveTextContent("Access denied");
	fireEvent.click(button);
	await reply(empty, "INVALID_CODE");
	expect(screen.getByRole("alert")).toHaveTextContent("already used");
	fireEvent.click(button);
	await reply({ ...one, hosts: [{ ...lab, status: "OFFLINE" }] }, "OFFLINE");
	expect(screen.getByRole("status")).toHaveTextContent("Pairing saved");
	fireEvent.click(screen.getByRole("button", { name: "Reconnect" }));
	expect(latest().op).toBe("reconnect");
	await reply(one);
	expect(sent.filter(x => x.op === "pair")).toHaveLength(3);
});

it("restores editing position and reacts to Back without sending on recreation or refresh", async () => {
	const { sent, app, reply } = setup(one);
	fireEvent.click(screen.getByRole("button", { name: "Settings for Lab" }));
	fill("Host name", "Working copy");
	const name = screen.getByLabelText("Host name") as HTMLInputElement;
	name.focus();
	name.setSelectionRange(2, 5);
	fireEvent(document, new Event("selectionchange"));
	await reply(one);
	expect(name).toHaveFocus();
	const saved = sent.filter(x => x.op === "remember").at(-1)!.view;
	app.unmount();
	const restored = setup(one, saved);
	const input = screen.getByLabelText("Host name") as HTMLInputElement;
	expect(input).toHaveFocus();
	expect(input).toHaveValue("Working copy");
	expect([input.selectionStart, input.selectionEnd]).toEqual([2, 5]);
	await restored.reply(one);
	fireEvent.click(screen.getByText("Forget host"));
	act(() => { expect(window.aoBack?.()).toBe(true); });
	expect(screen.getByLabelText("Host name")).toHaveValue("Working copy");
	fireEvent.keyDown(window, { key: "Escape" });
	expect(screen.getByRole("dialog")).toHaveAccessibleName("Discard changes?");
	fireEvent.click(screen.getByText("Discard"));
	expect(screen.queryByLabelText("Host name")).toBeNull();
	expect(restored.sent.filter(x => !["remember", "editor"].includes(x.op)).map(x => x.op)).toEqual(["reconnect"]);
});

it("allows edits during reconnect and unlocks the submitted draft after a failed save", async () => {
	const { latest, reply, sent } = setup(one);
	fireEvent.click(screen.getByRole("button", { name: "Settings for Lab" }));
	expect(latest().op).toBe("reconnect");
	const name = screen.getByLabelText("Host name");
	expect(name).toBeEnabled();
	fill("Address", "new.invalid:3011");
	expect(sent.filter(x => x.op === "editor").at(-1)?.view).toContain("new.invalid:3011");
	await reply(one);
	const trust = screen.getByRole("checkbox");
	fireEvent.click(trust);
	fireEvent.click(screen.getByText("Save changes"));
	expect(latest().op).toBe("save");
	expect(name).toBeDisabled();
	expect(trust).toBeDisabled();
	await reply(one, "OFFLINE");
	expect(screen.getByLabelText("Address")).toHaveValue("new.invalid:3011");
	expect(name).toBeEnabled();
	expect(trust).toBeEnabled();
	fill("Host name", "Retry");
	expect(sent.filter(x => x.op === "editor").at(-1)?.view).toContain("Retry");
});

it.each(["Settings for Lab", "Pair another host"])("locks %s only until a delayed selection fails", async opener => {
	const two = { ...one, hosts: [lab, other] };
	const { latest, reply } = setup(two);
	await reply(two);
	fireEvent.click(screen.getByRole("button", { name: opener }));
	const name = screen.getByLabelText("Host name");
	const address = screen.getByLabelText("Address");
	expect(name).toBeEnabled();
	fireEvent.click(screen.getByRole("button", { name: /Home Verified/ }));
	expect(latest()).toMatchObject({ op: "select", handle: other.handle });
	expect(name).toBeDisabled();
	expect(address).toBeDisabled();
	await reply(two, "STORAGE");
	expect(name).toBeEnabled();
	expect(address).toBeEnabled();
	fill("Host name", "Still editing");
	expect(name).toHaveValue("Still editing");
});

it("can switch away from unreadable phone drafts without checkpointing over them", async () => {
	const two = { hosts: [lab, other], active: lab.handle, workspace };
	unreadable.add(lab.handle);
	const { sent, reply, latest } = setup(two);
	await reply(two);
	expect(document.documentElement.dataset).toMatchObject(light);
	expect(screen.getByText(/Couldn’t open phone drafts/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Retry" }));
	expect(screen.getByText(/Couldn’t open phone drafts/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: /Home Verified/ }));
	expect(latest()).toMatchObject({ op: "select", handle: other.handle });
	await reply({ ...two, active: other.handle });
	expect(screen.queryByText(/Couldn’t open phone drafts/)).toBeNull();
	expect(screen.getByRole("button", { name: /Home Selected/ })).toBeVisible();
	expect(phone.has(other.handle)).toBe(true);
	expect(document.documentElement.dataset).toMatchObject({ theme: "dark", density: "compact" });
	expect(sent.some(c => c.handle === lab.handle && ["checkpoint", "commitCheckpoint"].includes(c.op))).toBe(false);
});

it("keeps the pairing active until a failed migration is retried or loss is confirmed", async () => {
	const key = JSON.stringify(["park", "task", "lead", "chat/reply", "1", "draft"]);
	const workspace = JSON.stringify({ v: 1, handle: lab.handle, entries: [[key, { text: "Check river" }]] });
	full.add(lab.handle);
	const two = { hosts: [lab, other], active: lab.handle, workspace };
	const { sent, reply } = setup(two);
	await reply(two);
	await screen.findByText("Brief not saved");
	fireEvent.click(screen.getByText("Keep editing"));
	fireEvent.click(screen.getByRole("button", { name: /Home Verified/ }));
	fireEvent.click(screen.getByText("Leave without saving…"));
	expect(sent.some(c => c.op === "select" || c.op === "checkpoint")).toBe(false);
	fireEvent.click(screen.getByRole("button", { name: "Leave without saving" }));
	expect(sent.filter(c => c.op === "select")).toHaveLength(1);
});

it("switches, renames, handles revoked access and forgets the last host while reconnecting", async () => {
	const two = { hosts: [lab, other], active: lab.handle };
	const { latest, reply, sent } = setup(two);
	await reply(two);
	fireEvent.click(screen.getByRole("button", { name: /Home Verified/ }));
	expect(latest()).toMatchObject({ op: "select", handle: other.handle });
	await reply({ ...two, active: other.handle });
	fireEvent.click(screen.getByRole("button", { name: "Settings for Home" }));
	fill("Host name", "New");
	fireEvent.click(screen.getByText("Save changes"));
	expect(latest()).toMatchObject({ op: "save", label: "New" });
	await reply({ hosts: [lab, { ...other, label: "New" }], active: other.handle });
	fireEvent.click(screen.getByText("Reconnect"));
	await reply({ hosts: [lab, { ...other, label: "New", status: "REVOKED" }], active: other.handle }, "REVOKED");
	expect(screen.getByRole("alert")).toHaveTextContent("revoked");
	for (const [label, next] of [["New", one], ["Lab", empty]] as const) {
		fireEvent.click(screen.getByRole("button", { name: "Settings for " + label }));
		if (label === "Lab") fireEvent.click(screen.getByText("Reconnect to saved address"));
		fireEvent.click(screen.getByText("Forget host"));
		expect(screen.getByText(/won’t revoke/)).toBeVisible();
		fireEvent.click(screen.getByText("Forget on this phone"));
		expect(latest().op).toBe("forget");
		await reply(next);
	}
	expect(sent.some(x => x.op === "cancel")).toBe(true);
	expect(screen.getByLabelText("Host name")).toHaveValue("");
});

it("keeps same-ID projects isolated and invalidates scopes on revocation and removal", () => {
	const scopes = new HostScopes();
	scopes.sync({ ...one, hosts: [lab, other] });
	const first = scopes.get(lab.handle)!;
	const second = scopes.get(other.handle)!;
	for (const [scope, text] of [[first, "one"], [second, "two"]] as const) {
		scope.drafts.set("project", text);
		scope.cache.set("project", text);
	}
	scopes.sync(one);
	expect(second.signal.aborted).toBe(true);
	expect(second.cache.size + second.drafts.size).toBe(0);
	expect(first.drafts.get("project")).toBe("one");
	scopes.sync({ ...one, hosts: [{ ...lab, status: "REVOKED" }] });
	expect(first.signal.aborted).toBe(true);
	expect(scopes.get(lab.handle)).toBeUndefined();
});

it("rejects unexpected metadata and status strings", () => {
	for (const extra of [{ token: "fixture" }, { status: "unexpected" }]) {
		expect(() => parseResult({ ...one, error: "", hosts: [{ ...lab, ...extra }] })).toThrow();
	}
});

it("accepts a corrected host label after native validation without restarting", async () => {
	const { latest, reply } = setup();
	fill("Host name", "Home\tLab");
	fill("Address", lab.address);
	const button = screen.getByRole("button", { name: /Continue/ });
	fireEvent.click(button);
	await reply(empty, "LABEL");
	expect(screen.getByRole("alert")).toHaveTextContent("host name");
	expect(button).toBeEnabled();
	fill("Host name", "Lab");
	fireEvent.click(button);
	expect(latest()).toMatchObject({ op: "pair", label: "Lab" });
	await reply(one);
	expect(screen.getByText("Phone paired and verified.")).toBeVisible();
});

it("releases pairing when a malformed envelope is rejected without an ID", async () => {
	const { port } = setup();
	fill("Host name", "Lab");
	fill("Address", lab.address);
	const button = screen.getByRole("button", { name: /Continue/ });
	fireEvent.click(button);
	await act(async () => { port.onmessage!(new MessageEvent("message", { data: '{"v":1,"error":"invalid"}' })); });
	expect(button).toBeEnabled();
	expect(port.onmessage).toBeNull();
});

it.each(["lost", "malformed"])("warns in the picker when a host switch reply is %s", async failure => {
	const two = { ...one, hosts: [lab, other] };
	const { latest, reply, port } = setup(two);
	await reply(two);
	const home = screen.getByRole("button", { name: /Home Verified/ });
	vi.useFakeTimers();
	try {
		fireEvent.click(home);
		expect(latest()).toMatchObject({ op: "select", handle: other.handle });
		await act(async () => {
			if (failure === "lost") await vi.advanceTimersByTimeAsync(35000);
			else port.onmessage!(new MessageEvent("message", { data: JSON.stringify({ v: 1, id: latest().id, result: {} }) }));
		});
	} finally {
		vi.useRealTimers();
	}
	expect(screen.getByRole("alert")).toHaveTextContent("Connection interrupted");
	expect(screen.getByRole("button", { name: /Lab Selected/ })).toHaveAttribute("aria-pressed", "true");
	expect(home).toBeEnabled();
	fireEvent(document, new Event("visibilitychange"));
	expect(latest()).toMatchObject({ op: "reconnect", handle: lab.handle });
	const theme = JSON.stringify(["", null, null, null, null, "theme"]);
	const workspace = JSON.stringify({ v: 1, handle: other.handle, entries: [[theme, "light"]] });
	await reply({ ...two, active: other.handle, workspace });
	expect(document.documentElement.dataset.theme).toBe("light");
	expect(screen.getByRole("button", { name: /Home Selected/ })).toHaveAttribute("aria-pressed", "true");
	expect(screen.queryByRole("alert")).toBeNull();
});

it("keeps a delayed reconnect error out of another host’s settings", async () => {
	const two = { ...one, hosts: [lab, other] };
	const { reply, latest } = setup(two);
	await reply(two);
	fireEvent.click(screen.getByText("Reconnect"));
	expect(latest()).toMatchObject({ op: "reconnect", handle: lab.handle });
	fireEvent.click(screen.getByRole("button", { name: "Settings for Home" }));
	await reply({ ...two, hosts: [{ ...lab, status: "REVOKED" }, other] }, "REVOKED");
	expect(screen.getByLabelText("Host name")).toHaveValue("Home");
	expect(screen.queryByRole("alert")).toBeNull();
	expect(screen.queryByText(/This phone was revoked/)).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Close" }));
	expect(screen.getByText(/This phone was revoked/)).toBeVisible();
});

it("surfaces a storage failure on a refresh that also revoked the device", async () => {
	const { reply } = setup(one);
	await reply({ ...one, hosts: [{ ...lab, status: "REVOKED" }] }, "STORAGE");
	expect(screen.getByRole("alert")).toHaveTextContent("Secure storage");
	expect(screen.getByText(/Selected · Revoked/)).toBeVisible();
	expect(screen.queryByText("Reconnect")).toBeNull();
});

it("clears an obsolete reconnect alert after refresh but preserves host form validation", async () => {
	const { reply } = setup(one);
	await reply(one);
	fireEvent.click(screen.getByRole("button", { name: "Settings for Lab" }));
	fireEvent.click(screen.getByText("Reconnect to saved address"));
	await reply({ ...one, hosts: [{ ...lab, status: "OFFLINE" }] }, "OFFLINE");
	expect(screen.getByRole("alert")).toHaveTextContent("Host unreachable");
	fireEvent(document, new Event("visibilitychange"));
	await reply(one);
	expect(screen.queryByRole("alert")).toBeNull();

	fill("Host name", "My\tLab");
	fireEvent.click(screen.getByText("Save changes"));
	await reply(one, "LABEL");
	fireEvent(document, new Event("visibilitychange"));
	await reply(one);
	expect(screen.getByRole("alert")).toHaveTextContent("host name");
});

it("rejects a host snapshot with a missing workspace instead of allowing an empty checkpoint", () => {
	expect(() => parseResult({ ...one, error: "" })).toThrow();
});

it("distinguishes equal host labels and returns to the opener without switching after a cancelled edit", async () => {
	const two = { ...one, hosts: [lab, { ...other, label: lab.label }] };
	const { sent, reply } = setup(two);
	await reply(two);
	const settings = () => screen.getByRole("button", { name: "Settings for Lab · " + other.address });
	expect(screen.getByRole("button", { name: /Selected · Verified/ })).toHaveTextContent(lab.address);
	fireEvent.click(settings());
	expect(screen.getByLabelText("Address")).toHaveValue(other.address);
	fill("Host name", "Unsaved");
	expect(document.querySelector(".list")).toHaveAttribute("inert");
	act(() => { window.aoBack?.(); });
	fireEvent.click(screen.getByText("Keep editing"));
	expect(screen.getByLabelText("Host name")).toHaveValue("Unsaved");
	act(() => { window.aoBack?.(); });
	fireEvent.click(screen.getByText("Discard"));
	expect(settings()).toHaveFocus();
	expect(screen.getByRole("button", { pressed: true })).toHaveTextContent(lab.address);
	expect(sent.filter(c => ["select", "pair", "save", "forget"].includes(c.op))).toHaveLength(0);
});
