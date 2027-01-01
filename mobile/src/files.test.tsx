import { canDownload, Download, DownloadProvider, type DownloadSource } from "./Download";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { FileComposer } from "./Attachments";
import type { NativePort } from "./bridge";
import { PairedClient, type FileScope, type Session } from "./client";
import { artifactLink } from "../../packages/shared/artifacts/links";
import { ArtifactLinks, Evidence, artifactReference, type Artifact, useEvidence } from "./Evidence";
import { checkLimits, documents, submitFiles, type Selected, type Submission } from "./files";
import { full, phone } from "./test/setup";
import { Workspace } from "./Workspace";
import { Companion } from "./Shell";

const handle = "home";
const scope: FileScope = { project: "lab", owner: "agent", instance: JSON.stringify(["agent", "1"]),
	kind: "chat", draft: "reply", version: "1" };
const file = (id: string): Selected => ({ name: "a.md", bytes: 100, id, mimeType: "text/markdown" });
const address = { scope, handle };
const checkpoint = { postMessage: vi.fn((raw: string) => {
	const { op, id } = JSON.parse(raw);
	if (op === "commitCheckpoint") queueMicrotask(() => (checkpoint as NativePort).onmessage?.(new MessageEvent("message", {
		data: JSON.stringify({ v: 1, id, result: { error: "" } }),
	})));
}), onmessage: null };

function picker(batch: Selected[] | string) {
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		const result = msg.op === "pick" ? batch : msg.op === "check" ? file(msg.file) : "CANCELLED";
		queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, result }) })));
	} };
	window.aoDocuments = port;
}

function paired(reply: (op: string, args: Record<string, unknown>) => object, host = handle, generation = "1") {
	const calls: { op: string; args: Record<string, unknown> }[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op === "cancel") return;
		calls.push(msg);
		const data = JSON.stringify({ ...msg, status: 200, ...reply(msg.op, msg.args) });
		queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data })));
	} };
	const client = new PairedClient(port, { handle: host, generation }, vi.fn());
	client.reconciled(0);
	return { client, calls };
}

afterEach(() => { delete window.aoDocuments; delete window.aoDownloads; });

it("does not adopt a cancelled selection, including Back from DocumentsUI", async () => {
	picker("CANCELLED");
	await expect(documents(address, "pick")).rejects.toThrow("CANCELLED");
	const controller = new AbortController();
	picker([file("late")]);
	const result = documents(address, "pick", undefined, controller.signal);
	controller.abort();
	await expect(result).rejects.toThrow("CANCELLED");
});

it("counts retained references against both limits", () => {
	const old = { path: "previous", name: "old", bytes: 50 * 1048576, mimeType: "text/plain" };
	checkLimits([old, { ...file("new"), bytes: old.bytes }]);
	expect(() => checkLimits([old, { ...file("new"), bytes: old.bytes }, file("extra")])).toThrow("LIMIT");
	expect(() => checkLimits([old, ...Array.from({ length: 8 }, (_, i) => file(String(i)))])).toThrow("LIMIT");
});

it("blocks expired grants after recreation without losing the draft", async () => {
	const { client } = paired(() => ({}));
	picker([file("one")]);
	const view = (initial?: string) => <Workspace port={checkpoint} handle={handle} initial={initial}>
		<FileComposer client={client} {...address} /></Workspace>;
	const first = render(view());
	fireEvent.change(screen.getByRole("textbox"), { target: { value: "Still here" } });
	await waitFor(() => expect(screen.getByRole("button", { name: "Attach files" })).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
	await screen.findByText("a.md");
	const saved = checkpoint.postMessage.mock.calls.map(([raw]) => JSON.parse(raw)).at(-1)?.workspace;
	expect(JSON.stringify(phone.get(handle))).toContain("Still here");
	expect(JSON.stringify(phone.get(handle))).toContain("a.md");
	expect(JSON.stringify(phone.get(handle))).not.toContain("content://");
	first.unmount();
	delete window.aoDocuments;
	render(view(saved));
	expect(await screen.findByRole("alert")).toHaveTextContent("access expired");
	expect(screen.getByRole("textbox")).toHaveValue("Still here");
	expect(screen.getByRole("button", { name: "Send message" })).toBeDisabled();
});

function attachmentHost(paths: string[], bound?: boolean) {
	return paired((op, args) => {
		if (op === "getSession") return { body: { session: { id: "agent", projectId: "lab", createdAt: "1", mode: "chat",
			status: "idle", activity: { state: "idle" }, prs: [], interactionState: "available", statusReadiness: "ready" } } };
		if (op === "getSessionConversation") return { body: { sessionId: "agent", controller: "ready", messages: [], mode: "chat", conversationId: "one", turns: [], activities: [] } };
		if (op === "stageSessionAttachments") {
			const staged = bound ? (args.ids as string[]).map(id => ".ao/attachments/attachment-" + id + ".md") : paths;
			return { body: { sessionId: "agent", paths: staged, bound } };
		}
		return { status: 503, body: {} };
	});
}

it("does not reauthorize an attachment across a recovered stream gap", async () => {
	picker([file("one")]);
	const { client, calls } = attachmentHost([".ao/attachments/attachment-aa.md"]);
	const guard = client.guard(scope.project, [scope.owner]);
	client.loseContinuity();
	client.reconciled(client.continuity);
	const input = { ...address, files: [file("one")], prompt: "Read the map", requestId: "id" };
	await expect(submitFiles(client, input, vi.fn(), new AbortController().signal, guard))
		.rejects.toMatchObject({ operation: "stageSessionAttachments", failure: "STALE" });
	guard.dispose();
	expect(calls.some(call => /stageSessionAttachments|sendSessionConversationMessage/.test(call.op))).toBe(false);
});

it.each(["progress", "replacement lead", "other project", "locked", "closed", "file", "branch"])(
	"checks the child and its lead after upload and phone save (%s)", async change => {
		picker([file("one")]);
		const lead = { id: "lead", projectId: "lab", createdAt: "1", mode: "chat", status: "idle",
			activity: { state: "idle" }, prs: [], interactionState: "available", statusReadiness: "ready" } as unknown as Session;
		const child = { ...lead, id: scope.owner, taskParentId: lead.id };
		const chat = { sessionId: child.id, controller: "ready", messages: [], mode: "chat", conversationId: "one",
			activeBranchId: "first", turns: [], activities: [] };
		let parent = lead;
		let uploaded = false;
		let seq = 0;
		const event = () => client.invalidate({ type: "session_updated", projectId: "lab", sessionId: child.id, seq: String(++seq) });
		const path = ".ao/attachments/attachment-aa.md";
		const { client, calls } = paired((op, args) => {
			if (op === "getSession") {
				if (!seq) event();
				return { body: { session: args.sessionId === lead.id ? parent : child } };
			}
			if (op === "getSessionConversation") return { body: chat };
			if (op === "stageSessionAttachments") {
				uploaded = true;
				event();
				chat.controller = "busy";
				return { body: { sessionId: child.id, paths: [path] } };
			}
			return { body: { duplicate: false, state: "queued", turnId: "next" } };
		});
		const saved = vi.fn(async () => {
			expect(uploaded).toBe(true);
			event();
			if (change === "replacement lead") parent = { ...lead, createdAt: "2" };
			if (change === "other project") parent = { ...lead, projectId: "away" };
			if (change === "locked") parent = { ...lead, taskAgentLocked: true };
			if (change === "closed") Object.assign(chat, { threadState: { status: "closed" } });
			if (change === "file") delete window.aoDocuments;
			if (change === "branch") chat.activeBranchId = "replacement";
		});
		const staged = vi.fn();
		const guard = client.guard("lab", [child.id, lead.id]);
		const attempt = submitFiles(client, { ...address, lead, files: [file("one")], prompt: "Read", requestId: "unique",
			beforeDelivery: saved }, staged, new AbortController().signal, guard);
		if (change === "progress") await expect(attempt).resolves.toMatchObject({ queued: true, turnId: "next" });
		else await expect(attempt).rejects.toThrow();
		guard.dispose();
		expect(saved).toHaveBeenCalledTimes(1);
		expect(staged).toHaveBeenCalledWith([{ ...file("one"), staged: path }]);
		expect(calls.filter(c => c.op === "stageSessionAttachments")).toHaveLength(1);
		const writes = calls.filter(c => c.op === "sendSessionConversationMessage");
		expect(writes).toHaveLength(change === "progress" ? 1 : 0);
		if (writes.length) expect(writes[0].args).toMatchObject({ sessionId: child.id, clientMessageId: "unique", text: expect.stringContaining(path) });
	});

it.each([false, true])("keeps the delivery status through picker and validation errors (recreated %s)", async recreated => {
	const { client, calls } = attachmentHost([]);
	const view = (initial?: string) => <Workspace port={checkpoint} handle={handle} initial={initial}>
		<FileComposer client={client} {...address} /></Workspace>;
	const first = render(view());
	fireEvent.change(screen.getByRole("textbox"), { target: { value: "Check this route" } });
	const send = () => screen.getByRole("button", { name: /Send message/ });
	await waitFor(() => expect(send()).toBeEnabled());
	fireEvent.click(send());
	await screen.findByText(/Delivery uncertain/);
	if (recreated) {
		const saved = JSON.parse(checkpoint.postMessage.mock.calls.at(-1)![0]).workspace;
		first.unmount();
		render(view(saved));
	}
	const receipt = recreated ? /Previous attempt unconfirmed. Check the host/ : /Delivery uncertain/;
	expect(await screen.findByText(receipt)).toBeVisible();
	expect(send()).toHaveAttribute("aria-description", expect.stringMatching(receipt));
	expect(screen.getByRole("textbox")).toHaveValue("Check this route");
	picker("DENIED");
	await waitFor(() => expect(send()).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
	await screen.findByText(/SVG is unsupported/);
	expect(screen.getByRole("alert")).toHaveTextContent(receipt);
	fireEvent.change(screen.getByRole("textbox"), { target: { value: "x".repeat(102401) } });
	expect(screen.getByRole("alert")).toHaveTextContent("Shorten the message");
	expect(screen.getByRole("alert")).toHaveTextContent(receipt);
	expect(send()).toBeDisabled();
	expect(calls.filter(c => c.op === "sendSessionConversationMessage")).toHaveLength(1);
});

it.each(["draft", "checkpoint"])("reports what reached the host after a failed %s save", async stage => {
	picker([file("one")]);
	const { client, calls } = attachmentHost([".ao/attachments/attachment-aa.md"]);
	const storage: NativePort = { onmessage: null, postMessage(raw) {
		const { op, id } = JSON.parse(raw);
		if (op === "commitCheckpoint") queueMicrotask(() => storage.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ v: 1, id, result: { error: "STORAGE" } }),
		})));
	} };
	render(<Workspace port={storage} handle={handle}><FileComposer client={client} {...address} /></Workspace>);
	await waitFor(() => expect(screen.getByRole("button", { name: "Attach files" })).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
	await waitFor(() => expect(screen.getByRole("button", { name: "Send message" })).toBeEnabled());
	if (stage === "draft") full.add(handle);
	fireEvent.change(screen.getByLabelText("Message agent"), { target: { value: "Read the map" } });
	fireEvent.click(screen.getByRole("button", { name: "Send message" }));
	const status = await screen.findByText(/Delivery uncertain|Couldn’t save the (draft|request ID)/);
	expect(calls.filter(c => c.op === "stageSessionAttachments")).toHaveLength(stage === "draft" ? 0 : 1);
	expect(calls.some(c => c.op === "sendSessionConversationMessage")).toBe(false);
	expect(status).toHaveTextContent("Your message was not sent.");
	if (stage === "checkpoint") {
		expect(status).toHaveTextContent("Couldn’t save the request ID");
		expect(status).toHaveTextContent("a.md");
		expect(status).toHaveTextContent(/staged on the host/i);
	} else {
		expect(status).toHaveTextContent("Couldn’t save the draft");
		expect(status).not.toHaveTextContent(/staged/i);
	}
	expect(screen.getByLabelText("Message agent")).toHaveValue("Read the map");
});

it.each([true, undefined])("reuses an uncertain send and rechecks edits and same-name selections (bound %s)", async bound => {
	picker([file("one"), file("two")]);
	const { client, calls } = attachmentHost([".ao/attachments/attachment-one.md", ".ao/attachments/attachment-two.md"], bound);
	render(<Workspace port={checkpoint} handle={handle}><FileComposer client={client} {...address} /></Workspace>);
	await waitFor(() => expect(screen.getByRole("button", { name: "Attach files" })).toBeEnabled());
	fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
	const send = () => screen.getByRole("button", { name: /Send message/ });
	async function submit() {
		await waitFor(() => expect(send()).toBeEnabled());
		fireEvent.click(send());
		expect(screen.queryByRole("button", { name: /Send message/ })).toBeNull();
		expect(screen.getByRole("button", { name: "Cancel submission" })).toBeEnabled();
		await screen.findByText(/Delivery uncertain/);
		expect(screen.queryByRole("button", { name: "Cancel submission" })).toBeNull();
		expect(send()).toHaveAccessibleName("Retry · Send message");
		expect(send()).toHaveAttribute("aria-busy", "false");
	}
	await submit();
	await submit();
	fireEvent.change(screen.getByLabelText("Message agent"), { target: { value: "Edited" } });
	await submit();
	fireEvent.click(screen.getByRole("button", { name: /2 files/ }));
	fireEvent.click(screen.getByRole("button", { name: /Remove a.md · 1 of 2/ }));
	fireEvent.click(screen.getByRole("button", { name: "Close Included in reply" }));
	await submit();
	const sends = calls.filter(c => c.op === "sendSessionConversationMessage").map(c => c.args);
	const stages = calls.filter(c => c.op === "stageSessionAttachments").map(c => c.args);
	expect(stages).toHaveLength(bound ? 3 : 1);
	expect(sends[1]).toEqual(sends[0]);
	expect(sends[2].clientMessageId).not.toBe(sends[0].clientMessageId);
	expect(sends[3].clientMessageId).not.toBe(sends[2].clientMessageId);
	if (bound) {
		expect(stages[1]).toMatchObject({ ids: ["one", "two"], body: { prompt: "Edited", clientMessageId: sends[2].clientMessageId } });
		expect(stages[2]).toMatchObject({ ids: ["two"], body: { prompt: "Edited", clientMessageId: sends[3].clientMessageId } });
	}
	expect(sends[3].text).toContain("attachment-two.md");
	expect(sends[3].text).not.toContain("attachment-one.md");
});

it("binds the full selection when adding to a legacy upload and refuses a downgraded receipt", async () => {
	picker([file("one"), file("two")]);
	const files = [{ ...file("one"), staged: ".ao/attachments/attachment-legacy.md" }, file("two")];
	const { client, calls } = attachmentHost([], true);
	const guard = client.guard(scope.project, [scope.owner]);
	const input = { ...address, files, prompt: "Read both", requestId: "initial" };
	await expect(submitFiles(client, input, vi.fn(), new AbortController().signal, guard)).rejects.toMatchObject({ status: 503 });
	expect(calls.find(c => c.op === "stageSessionAttachments")?.args.ids).toEqual(["one", "two"]);
	expect(files).toEqual(["one", "two"].map(id => ({ ...file(id), staged: ".ao/attachments/attachment-" + id + ".md", bound: "initial" })));
	guard.dispose();
	const old = attachmentHost([".ao/attachments/attachment-new.md", ".ao/attachments/attachment-old.md"]);
	const checked = old.client.guard(scope.project, [scope.owner]);
	await expect(submitFiles(old.client, { ...input, requestId: "edited", prompt: "Changed" }, vi.fn(),
		new AbortController().signal, checked)).rejects.toMatchObject({ operation: "stageSessionAttachments" });
	checked.dispose();
	expect(old.calls.some(c => c.op === "sendSessionConversationMessage")).toBe(false);
});

it("keeps queue writes and unreviewed direct launches out of Chat", async () => {
	picker([]);
	const { client, calls } = paired(op => {
		if (op === "listProjects") return { body: { projects: [{ id: "lab" }] } };
		if (op === "spawnSession") return { body: { session: { id: "lab-9", projectId: "lab" } } };
		return { body: { item: { id: "agent", projectId: "lab", revision: 2, draft: true, state: "pending" } } };
	});
	const input: Submission = { handle, scope: { ...scope, kind: "launch", owner: "lab" }, files: [file("chosen")],
		prompt: "Read", requestId: "id" };
	const signal = new AbortController().signal;
	await expect(submitFiles(client, input, vi.fn(), signal, client.guard("lab"))).rejects.toMatchObject({ status: 409 });
	expect(calls.some(call => call.op === "spawnSession")).toBe(false);
	await expect(submitFiles(client, { ...input, handle: "other" }, vi.fn(), signal, client.guard("lab"))).rejects.toMatchObject({ status: 409 });
	await expect(submitFiles(client, { ...input, scope: { ...scope, kind: "queue" } }, vi.fn(), signal, client.guard("lab")))
		.rejects.toMatchObject({ status: 409 });
	expect(calls.some(call => call.op === "editWorkQueueItem")).toBe(false);
});

it.each([
	["report(final)", "", ""],
	["plan.md", "[plan](", "):"],
	["report(final)", "[report](", ")."],
	["folder/a (b(c))", "(", "),"],
])("opens the exact artifact path %s inside %s…%s", (path, before, after) => {
	const open = vi.fn();
	const text = before + artifactLink("p", "s", path) + after;
	render(<ArtifactLinks handle={handle} text={text} open={open} />);
	fireEvent.click(screen.getByRole("button"));
	expect(open).toHaveBeenCalledWith({ handle, project: "p", sessionId: "s", path });
});

it("groups explicit links and reports by destination, qualifying only duplicate filenames", () => {
	const open = vi.fn();
	const href = artifactLink("lab", "lead", "notes/Map.html");
	render(<ArtifactLinks handle={handle} open={open} text={href + " and example.html"}
		reports={[{ reference: href }, { project: "lab", sessionId: "archived", reference: "notes/Map.html" },
			{ reference: artifactLink("second", "lead", "notes/Map.html") },
			{ reference: artifactLink("lab", "lead", "docs/Survey.html") },
			{ reference: "missing-owner.html" }, { reference: "https://example.invalid/file.html" }]} />);
	const rows = screen.getAllByRole("button");
	expect(rows.map(row => row.querySelector("bdi")?.textContent)).toEqual(["Map.html", "Map.html", "Map.html", "Survey.html"]);
	expect(rows.map(row => row.querySelector("small")?.textContent)).toEqual(["lab · lead", "lab · archived", "second · lead", undefined]);
	expect(rows[1]).toHaveAccessibleName("Preview HTML · archived · notes/Map.html · lab");
	expect(rows[3]).toHaveAccessibleName("Preview HTML · lead · docs/Survey.html");
	fireEvent.click(rows[1]);
	expect(open).toHaveBeenCalledWith({ handle, project: "lab", sessionId: "archived", path: "notes/Map.html" });
});

const link = "ao://sessions/lab/archived/artifacts/docs/a%20%23%252F.md";
function View({ client, target }: { client?: PairedClient; target: Artifact }) {
	const { open, viewer } = useEvidence({ project: "lab" }, client);
	return <><button onClick={() => open(target)}>Read</button>{viewer}</>;
}

function viewer(host: string, versions: number[], version = 2) {
	const target = artifactReference(host, link, version)!;
	const { client, calls } = paired((op, args) => {
		if (op === "getSession") return { body: { session: { projectId: "lab", id: "archived", createdAt: "one",
			isTerminated: true, taskParentId: "lead", artifactFiles: [{ path: target.path }] } } };
		if (op === "listSessionArtifactVersions") return { body: { path: target.path, versions: versions.map(v =>
			({ version: v, fileFingerprint: String(v).repeat(64), size: 10 })) } };
		return { body: { kind: "text", text: "# " + host + " v" + args.version +
			"\n<script>throw 1</script><svg onload=alert(1)></svg><img src='https://example.invalid'>[go](javascript:alert(1))", truncated: true } };
	}, host);
	return { client, calls, view: <Workspace handle={host} port={checkpoint}><View client={client} target={target} /></Workspace> };
}

it.each([100, 300])("shares one loading delay across a %i ms version lookup and preview download", async lookup => {
	vi.useFakeTimers();
	try {
		const { client, view } = viewer(handle, [2]);
		const read = client.read.bind(client);
		let versions: (() => void) | undefined;
		let preview: (() => void) | undefined;
		vi.spyOn(client, "read").mockImplementation(async (...args) => {
			if (args[0] === "listSessionArtifactVersions" && !versions)
				await new Promise<void>(resolve => { versions = resolve; });
			if (args[0] === "previewVersion")
				await new Promise<void>(resolve => { preview = resolve; });
			return read(...args);
		});
		const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
		render(view);
		fireEvent.click(screen.getByText("Read"));
		await tick(lookup);
		const status = screen.queryByText("Loading preview…");
		if (lookup < 200) expect(status).toBeNull();
		else expect(status).toBeVisible();
		await act(async () => versions!());
		expect(preview).toBeDefined();
		expect(screen.queryByText("Loading preview…")).toBe(status);
		if (lookup < 200) await tick(200 - lookup);
		expect(screen.getByText("Loading preview…")).toBeVisible();
		await act(async () => preview!());
		expect(screen.queryByText("Loading preview…")).toBeNull();
		expect(screen.getByText("home v2")).toBeVisible();
	} finally { vi.useRealTimers(); }
});

it("decodes once, keeps archived ownership, renders inert partial source and never reuses another host's bytes", async () => {
	expect(artifactReference(handle, link)?.path).toBe("docs/a #%2F.md");
	expect(artifactReference(handle, link + "/%2E%2E")).toBeUndefined();
	const a = viewer("home", [3, 2]);
	const b = viewer("office", [2]);
	const app = render(a.view);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText("home v2");
	expect(screen.getByRole("alert")).toHaveTextContent("Partial preview");
	expect(screen.getByRole("dialog").querySelector("script,img,a,iframe")).toBeNull();
	expect(a.calls.at(-1)?.args).toMatchObject({ version: 2, path: "docs/a #%2F.md", sessionId: "archived" });
	app.rerender(b.view);
	expect(screen.queryByText("home v2")).toBeNull();
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText("office v2");
	expect(screen.queryByText("home v2")).toBeNull();
});

it("does not substitute the latest bytes when an older version is gone", async () => {
	const { view, calls } = viewer("home", [3]);
	render(view);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText(/Version 2 is unavailable/);
	expect(calls.some(c => c.op === "previewVersion")).toBe(false);
});

it("accounts for UTF-8 Chat references before staging and checks the exact staged boundary", async () => {
	picker([file("one")]);
	const path = ".ao/attachments/attachment-aa.md";
	const { client, calls } = paired(op => {
		if (op === "getSession") return { body: { session: { id: "agent", projectId: "lab", createdAt: "1", mode: "chat",
			status: "idle", activity: { state: "idle" }, prs: [], interactionState: "available", statusReadiness: "ready" } } };
		if (op === "getSessionConversation") return { body: { sessionId: "agent", controller: "ready", messages: [], mode: "chat", conversationId: "one", turns: [], activities: [] } };
		if (op === "stageSessionAttachments") return { body: { sessionId: "agent", paths: [path] } };
		return { status: 503, body: {} };
	});
	render(<Workspace port={checkpoint} handle={handle}><FileComposer client={client} {...address} /></Workspace>);
	const enter = (value: string) => fireEvent.change(screen.getByLabelText("Message agent"), { target: { value } });
	const send = () => screen.getByRole("button", { name: /Send message/ });
	await waitFor(() => expect(screen.getByRole("button", { name: "Attach files" })).toBeEnabled());
	enter("é".repeat(51200));
	expect(send()).toBeEnabled();
	fireEvent.click(screen.getByRole("button", { name: "Attach files" }));
	await screen.findByText("a.md");
	expect(send()).toBeDisabled();
	expect(screen.getByRole("alert")).toHaveTextContent(/including file references/);
	expect(calls).toHaveLength(0);
	enter("Short");
	fireEvent.click(send());
	await screen.findByText(/Delivery uncertain/);
	const suffix = String(calls.at(-1)?.args.text).slice("Short".length);
	const exact = "é".repeat(50000) + "a".repeat(2400 - suffix.length);
	enter(exact + "x");
	expect(send()).toBeDisabled();
	enter(exact);
	expect(send()).toBeEnabled();
	fireEvent.click(send());
	await waitFor(() => expect(calls.filter(c => c.op === "sendSessionConversationMessage")).toHaveLength(2));
	expect(new TextEncoder().encode(String(calls.at(-1)?.args.text))).toHaveLength(102400);
});

const spec = { name: "Field report.md", path: "attachment-" + "a".repeat(64) + ".md", mimeType: "text/markdown", bytes: 70042 };
function QueuePreview({ client, files = [spec], revision = 3, selected = spec, refresh = () => {} }: {
	client?: PairedClient; files?: typeof spec[]; revision?: number; selected?: typeof spec; refresh?: () => void;
}) {
	const item = { id: "plan", projectId: "lab", revision, createdAt: "2026-01-01T00:00:00.000001Z", attachments: [selected] };
	const { openSaved, downloadSaved, viewer } = useEvidence({ project: "lab" }, client, false, { handle, revision, item, files, refresh });
	return <><button onClick={() => openSaved(selected)}>Read</button>{downloadSaved(selected)}{viewer}</>;
}

it.each([
	[{ status: 404, body: { code: "WORK_QUEUE_ATTACHMENT_NOT_FOUND" } }, /expired/],
	[{ status: 501 }, /Update AO/],
	[{ status: 0, failure: "DENIED" }, /Unsupported/],
	[{ status: 0, failure: "STALE" }, /changed/],
] as const)("explains saved attachment failures and rechecks only the pinned file %j", async (error, message) => {
	let first = true;
	const { client, calls } = paired(() => first ? error : { body: { kind: "text", truncated: true,
		text: "# Actual spec\n<script>throw 1</script>\n<img src='https://example.invalid'>[go](javascript:alert(1))" } });
	render(<Workspace handle={handle} port={checkpoint}><QueuePreview client={client} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	expect(await screen.findByRole("alert")).toHaveTextContent(message);
	first = false;
	fireEvent.click(screen.getByText("Retry preview"));
	await screen.findByText("Actual spec");
	expect(screen.getByRole("alert")).toHaveTextContent("96 KiB");
	expect(screen.getByRole("dialog").querySelector("script,img,a,iframe")).toBeNull();
	expect(calls.map(c => c.op)).toEqual(["downloadWorkQueueAttachment", "downloadWorkQueueAttachment"]);
	expect(calls[1].args).toEqual(calls[0].args);
});

it.each(["WORK_QUEUE_CHANGED", "WORK_QUEUE_ATTACHMENT_CHANGED"])(
	"retires the saved selection and refreshes on %s without waiting for an event", async code => {
		const refresh = vi.fn();
		const { client, calls } = paired(() => ({ status: 409, body: { code } }));
		const view = (revision: number) => <Workspace handle={handle} port={checkpoint}>
			<QueuePreview client={client} revision={revision} refresh={refresh} />
		</Workspace>;
		const app = render(view(3));
		fireEvent.click(screen.getByText("Read"));
		expect(await screen.findByRole("alert")).toHaveTextContent("changed");
		expect(screen.queryByText("Retry preview")).toBeNull();
		expect(refresh).toHaveBeenCalledTimes(1);
		// An integrity conflict can leave the item revision unchanged.
		const revision = code === "WORK_QUEUE_CHANGED" ? 4 : 3;
		app.rerender(view(revision));
		expect(screen.queryByText("Recheck preview")).toBeNull();
		expect(calls).toHaveLength(1);
		fireEvent.click(screen.getByRole("button", { name: "Close Field report.md" }));
		fireEvent.click(screen.getByText("Read"));
		await screen.findByRole("alert");
		expect(calls.map(c => c.args.revision)).toEqual([3, revision]);
	},
);

it("drops stale replies on removal, host change, item change and revocation", async () => {
	const messages: Record<string, unknown>[] = [];
	const port: NativePort = { onmessage: null, postMessage: raw => messages.push(JSON.parse(raw)) };
	const client = new PairedClient(port, { handle, generation: "one" }, vi.fn());
	const other = paired(() => ({}), "other");
	const view = (api: PairedClient, files = [spec], revision = 3) =>
		<Workspace handle={handle} port={checkpoint}><QueuePreview client={api} files={files} revision={revision} /></Workspace>;
	const app = render(view(client));
	fireEvent.click(screen.getByText("Read"));
	expect(messages[0].args).toEqual({ projectId: "lab", itemId: "plan", revision: 3, createdAt: "2026-01-01T00:00:00.000001Z",
		attachmentId: spec.path, name: spec.name, mimeType: spec.mimeType, bytes: spec.bytes, page: 1 });
	app.rerender(view(client, []));
	expect(messages[1]).toMatchObject({ op: "cancel", id: messages[0].id });
	await act(async () => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...messages[0], status: 200,
		body: { kind: "text", truncated: false, text: "Retired content" } }) })));
	expect(screen.queryByText("Retired content")).toBeNull();
	app.rerender(view(client, [spec], 4));
	expect(screen.getByRole("alert")).toHaveTextContent("changed");
	app.rerender(view(other.client));
	expect(screen.getByRole("status")).toHaveTextContent("Offline");
	expect(other.calls).toHaveLength(0);
	client.close();
	app.rerender(view(client));
	expect(screen.getByRole("status")).toHaveTextContent("Offline");
	const next = new PairedClient(port, { handle, generation: "two" }, vi.fn());
	app.rerender(view(next));
	expect(messages).toHaveLength(2);
	fireEvent.click(screen.getByText("Recheck preview"));
	expect(messages[2]).toMatchObject({ generation: "two", args: messages[0].args });
});

it("keeps oversized saved files out of the transport", () => {
	const { client, calls } = paired(() => ({}));
	const big = { ...spec, bytes: 52428801 };
	render(<Workspace handle={handle} port={checkpoint}><QueuePreview client={client} files={[big]} selected={big} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	expect(screen.getByRole("alert")).toHaveTextContent("50 MiB");
	expect(calls).toHaveLength(0);
});

it("pages only through the selected queue PDF and refuses external raster URLs", async () => {
	const pdf = { ...spec, name: "maps.pdf", bytes: 52428799, mimeType: "application/pdf", path: spec.path.replace(".md", ".pdf") };
	const src = "https://appassets.androidplatform.net/preview/" + "a".repeat(36);
	const { client, calls } = paired((_, args) => ({ body: { kind: "pdf", pages: 2, document: "verified-pdf",
		src: args.page === 1 ? src : "https://example.invalid/maps.pdf" } }));
	render(<Workspace handle={handle} port={checkpoint}><QueuePreview client={client} files={[pdf]} selected={pdf} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	expect(await screen.findByRole("img")).toHaveAttribute("src", src);
	fireEvent.click(screen.getByText("Next"));
	await screen.findByRole("alert");
	expect(screen.queryByRole("img")).toBeNull();
	expect(calls.map(c => c.op)).toEqual(["downloadWorkQueueAttachment", "pdfPage"]);
	expect(calls[1].args).toEqual({ document: "verified-pdf", page: 2 });
});

it("rejects a historical checkpoint renamed to HTML before opening the live report", async () => {
	const { client, calls } = paired(() => ({ body: { session: { projectId: "lab", id: "archived", createdAt: "one",
		artifactFiles: [{ id: "cursor", path: "report.html", kind: "html" }] } } }));
	const target = { ...artifactReference(handle, link, 2)!, pinned: true, checkpoint: true,
		artifactId: "cursor", fingerprint: "2".repeat(64) };
	render(<Workspace handle={handle} port={checkpoint}><View client={client} target={target} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText(/saved version is unavailable/);
	expect(calls.map(c => c.op)).toEqual(["getSession"]);
});

it("keeps a delivered report pinned across reader modes without loading a replacement", async () => {
	const target = { ...artifactReference(handle, link, 2)!, pinned: true, instance: JSON.stringify(["archived", "one"]),
		fingerprint: "2".repeat(64) };
	const active = viewer(handle, [3, 2]);
	const view = (inline: boolean) => <Workspace handle={handle} port={checkpoint}>
		<Evidence target={target} client={active.client} inline={inline} select={vi.fn()} />
	</Workspace>;
	const app = render(view(false));
	await screen.findByText("home v2");
	expect(screen.getByRole("dialog")).toHaveAccessibleName("a #%2F.md");
	expect(screen.getByText(/A newer saved version is available/)).toHaveTextContent("Still showing v2");
	fireEvent.click(screen.getByRole("button", { name: "File actions" }));
	expect(screen.queryByText("Saved versions")).toBeNull();
	fireEvent.click(screen.getByText("File details"));
	expect(screen.getByText(/Delivered · Pinned/)).toHaveTextContent("v2 · Delivered · Pinned · 10 B");
	expect(screen.getByText(/lab \/ archived/)).toHaveTextContent("docs/a #%2F.md");
	fireEvent.click(screen.getByText("Back to actions"));
	fireEvent.click(screen.getByText("Copy partial preview"));
	const copy = screen.getByLabelText(/Select to copy · Partial preview/);
	expect(copy).toHaveValue("# home v2\n<script>throw 1</script><svg onload=alert(1)></svg><img src='https://example.invalid'>[go](javascript:alert(1))");
	fireEvent.click(screen.getByLabelText("Close Copy preview"));
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByText("View source"));
	for (const inline of [true, false, true]) {
		app.rerender(view(inline));
		expect(screen.getByText("# home v2")).toBeVisible();
		expect(screen.getByRole("region").querySelector("script,svg,img,a,iframe")).toBeNull();
	}
	expect(active.calls.map(call => call.op)).toEqual(["getSession", "listSessionArtifactVersions", "previewVersion"]);
	expect(active.calls.at(-1)?.args).toMatchObject({ version: 2, fingerprint: target.fingerprint });
});

it("resolves the same delivered version again when Task files omits its version", async () => {
	const delivered = { ...artifactReference(handle, link, 3)!, pinned: true, instance: JSON.stringify(["archived", "one"]),
		fingerprint: "3".repeat(64) };
	const { client, calls } = viewer(handle, [3, 2], 3);
	const select = vi.fn();
	const view = (target: Artifact) => <Workspace handle={handle} port={checkpoint}>
		<Evidence target={target} client={client} select={select} />
	</Workspace>;
	const app = render(view(delivered));
	await screen.findByText("home v3");
	app.rerender(view({ ...delivered, version: undefined, pinned: undefined }));
	expect(select).toHaveBeenCalledWith({ ...delivered, pinned: undefined });
	app.rerender(view(select.mock.calls[0][0]));
	await screen.findByText("home v3");
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByText("Saved versions"));
	expect(screen.getByRole("button", { name: /Version 3 Latest/ })).toHaveAttribute("aria-pressed", "true");
	expect(calls.filter(c => c.op === "listSessionArtifactVersions")).toHaveLength(1);
});

it("renders a local document safely at system scale and copies only its literal bytes", async () => {
	const text = "# Summary\n\n## Route\n\n- `ford`\n- **bridge**\n\n|Site|Level|\n|---|---|\n|Ford|High|\n\n" +
		"```html\n<script>throw 1</script>\n```\n\n[go](https://example.invalid) ![map](https://example.invalid/pic)";
	const { client, calls } = paired(() => ({ body: { kind: "text", text, truncated: false } }));
	const name = "Survey details ".repeat(8) + "notes.markdown";
	const zoom = JSON.stringify(["lab", "one", null, "preview", null, "zoom"]);
	const initial = JSON.stringify({ v: 1, handle, entries: [[zoom, 300]] });
	render(<Workspace handle={handle} port={checkpoint} initial={initial}>
		<Evidence target={{ handle, scope, file: "one", name, bytes: text.length }} client={client} inline select={vi.fn()} />
	</Workspace>);
	await screen.findByRole("heading", { level: 1, name: "Summary" });
	expect(screen.getByRole("heading", { level: 2, name: "Route" })).toBeVisible();
	expect(screen.getByRole("list").querySelector("code")).toHaveTextContent("ford");
	expect(screen.getByRole("table")).toHaveTextContent("FordHigh");
	expect(screen.getByRole("region").querySelector("pre code")).toHaveTextContent("<script>throw 1</script>");
	for (const action of ["Expand document", "Return to pane"]) {
		expect(screen.getByRole("heading", { name })).toHaveAttribute("title", name);
		expect(screen.getByRole("region").querySelector("img,script,a,button,iframe")).toBeNull();
		expect(screen.getByRole("article").style.fontSize).toBe("");
		expect(screen.queryByRole("button", { name: /zoom/i })).toBeNull();
		expect(document.querySelectorAll(".file-heading")).toHaveLength(1);
		fireEvent.click(screen.getByLabelText(action));
	}
	fireEvent.click(screen.getByLabelText("File actions"));
	expect(screen.queryByText("Saved versions")).toBeNull();
	fireEvent.click(screen.getByText("Copy"));
	expect(screen.getByLabelText("Select to copy")).toHaveValue(text);
	expect(calls.map(call => call.op)).toEqual(["previewLocal"]);
});

it("bounds sparse tables and keeps the literal fallback selectable", async () => {
	const text = "|x".repeat(200) + "|\n" + "|-".repeat(200) + "|\n" + "|x|\n".repeat(100);
	const { client } = paired(() => ({ body: { kind: "text", text, truncated: false } }));
	render(<Workspace handle={handle} port={checkpoint}><QueuePreview client={client} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	const content = await screen.findByRole("region");
	expect(content.querySelector(".literal")?.textContent).toBe(text);
	expect(content.querySelector("table")).toBeNull();
});

it("does not offer copy or quietly substitute a saved version when latest is missing", async () => {
	const { client, calls } = viewer(handle, [2]);
	const target = { ...artifactReference(handle, link)!, fingerprint: "3".repeat(64) };
	render(<Workspace handle={handle} port={checkpoint}><View client={client} target={target} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText(/This revision is unavailable/);
	fireEvent.click(screen.getByLabelText("File actions"));
	expect(screen.queryByText(/Copy|View source/)).toBeNull();
	fireEvent.click(screen.getByText("Saved versions"));
	fireEvent.click(screen.getByRole("button", { name: /^Version 2 / }));
	await screen.findByText("home v2");
	expect(calls.filter(call => call.op === "previewVersion").map(call => call.args.version)).toEqual([2]);
});

it("moves a single raster between a sheet, inline reader and companion portal", async () => {
	const src = "https://appassets.androidplatform.net/preview/" + "b".repeat(36);
	const { client, calls } = paired(() => ({ body: { kind: "image", src, pages: 1, frameOnly: false } }));
	const target = { handle, scope, file: "one", name: "Map.png" };
	const pane = document.createElement("div");
	const slot = { pane, split: true, show: vi.fn(), reply: vi.fn() };
	const view = (mode: string) => <Workspace handle={handle} port={checkpoint}>
		<Companion.Provider value={slot}>
			<Evidence target={target} client={client} select={vi.fn()} alongside={mode === "portal"} inline={mode === "inline"} />
		</Companion.Provider>
	</Workspace>;
	const app = render(view("sheet"));
	const image = await screen.findByRole("img");
	expect(image).toHaveAttribute("src", src);
	for (const mode of ["portal", "inline", "sheet"]) {
		app.rerender(view(mode));
		expect((mode === "portal" ? pane : document).querySelector("img")).toBe(image);
	}
	expect(calls.map(c => c.op)).toEqual(["previewLocal"]);
});

it("keeps saved HTML scoped to the owner and generation across reconnect, including standalone owners", async () => {
	const path = "lab #1/Bridge ?%23.HtM";
	const url = artifactLink("__standalone__", "child", path);
	const calls: Array<{ handle: string; generation: string; args: object; finish: () => void }> = [];
	function host(handle: string, generation: string, createdAt: string) {
		const fingerprint = (handle === "home" ? "a" : "b").repeat(64);
		const port: NativePort = { onmessage: null, postMessage(raw) {
			const request = JSON.parse(raw);
			const reply = (body: unknown) => queueMicrotask(() => port.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ ...request, status: 200, body }),
			})));
			if (request.op === "getSession") return reply({ session: { id: "child", createdAt, artifactFiles: [
				{ path, id: "stable", kind: "file", size: 10, registered: true, sha256: "2".repeat(64) },
			] } });
			if (request.op === "listSessionArtifactVersions") return reply({ path, versions: [
				{ version: 2, fileFingerprint: "2".repeat(64), size: 10 }, { version: 1, fileFingerprint: fingerprint, size: 8 },
			] });
			if (request.op === "cancel") return;
			calls.push({ ...request, finish: () => reply({ closed: true }) });
		} };
		const client = new PairedClient(port, { handle, generation }, vi.fn());
		const target = artifactReference(handle, url, 1)!;
		return <Workspace handle={handle} port={checkpoint}><View client={client} target={target} /></Workspace>;
	}
	const app = render(host("home", "1", "old"));
	fireEvent.click(screen.getByText("Read"));
	await waitFor(() => expect(calls).toHaveLength(1));
	app.rerender(host("home", "2", "old"));
	await waitFor(() => expect(calls).toHaveLength(2));
	for (const [index, call] of calls.entries()) expect(call).toMatchObject({ op: "openHtmlArtifact",
		handle: "home", generation: String(index + 1), args: { projectId: "", sessionId: "child", createdAt: "old",
			artifactId: "stable", path, version: 1, saved: true, size: 8, fingerprint: "a".repeat(64) } });
	await act(async () => calls[0].finish());
	expect(screen.getByRole("dialog")).toBeVisible();
	app.rerender(host("home", "3", "replacement"));
	await screen.findByText(/saved revision changed/);
	expect(calls).toHaveLength(2);
	app.rerender(host("office", "4", "other"));
	fireEvent.click(screen.getByText("Read"));
	await waitFor(() => expect(calls).toHaveLength(3));
	expect(calls[2]).toMatchObject({ op: "openHtmlArtifact", handle: "office", generation: "4",
		args: { path, sessionId: "child", version: 1, createdAt: "other", fingerprint: "b".repeat(64) } });
	await act(async () => calls[1].finish());
	expect(screen.getByRole("dialog")).toBeVisible();
	expect(document.querySelector("iframe, pre, .source")).toBeNull();
	await act(async () => calls[2].finish());
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["unregistered", "unsafe size", "changed size", "ambiguous", "empty", "renamed"])("fails closed for %s HTML", async problem => {
	const target = { ...artifactReference(handle, artifactLink("lab", "archived", "report.html"), 1)!, artifactId: "stable",
		size: problem === "changed size" ? 21810381 : undefined };
	const path = problem === "renamed" ? "report.txt" : target.path;
	const version = { version: 1, fileFingerprint: "1".repeat(64), size: problem === "unsafe size" ? Number.MAX_SAFE_INTEGER + 1 : problem === "empty" ? 0 : 12 };
	const { client, calls } = paired(op => {
		if (op === "getSession") return { body: { session: { projectId: "lab", id: "archived", createdAt: "one",
			artifactFiles: [{ path, id: "stable", registered: problem !== "unregistered" }] } } };
		if (op === "listSessionArtifactVersions") return { body: { path, versions: problem === "ambiguous" ? [version, version] : [version] } };
		return { body: { kind: "text", text: "<script>never display this</script>" } };
	});
	render(<Workspace handle={handle} port={checkpoint}><View client={client} target={target} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByRole("alert");
	expect(screen.getByText("Retry preview")).toBeVisible();
	expect(calls.every(({ op }) => ["getSession", "listSessionArtifactVersions"].includes(op))).toBe(true);
	expect(document.querySelector("iframe, .source")).toBeNull();
	expect(document.body).not.toHaveTextContent("never display this");
});

it.each([
	[2, "retry"], [3, "retry"], [2, "restore"], [3, "restore"],
] as const)("checks live v2 with v%d current after %s and requires a choice for saved access", async (newest, action) => {
	const path = "report.html";
	const target = artifactReference(handle, artifactLink("lab", "agent", path))!;
	let current = 2;
	let release: (() => void) | undefined;
	const opens: { version: number; saved?: boolean }[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		const reply = (body: object, failure?: string) => queueMicrotask(() => port.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ ...request, status: failure ? 409 : 200, body, failure }),
		})));
		if (request.op === "getSession") return reply({ session: { id: "agent", projectId: "lab", createdAt: "one",
			artifactFiles: [{ path, id: "report", registered: true, size: 12, sha256: String(current).repeat(64) }] } });
		if (request.op === "listSessionArtifactVersions") {
			const send = () => reply({ path, versions: [3, 2, 1].filter(v => v <= current).map(version =>
				({ version, fileFingerprint: String(version).repeat(64), size: 12 })) });
			if (opens.length) release = send;
			else send();
		}
		if (request.op === "openHtmlArtifact") {
			opens.push(request.args);
			if (opens.length === 1) current = newest;
			if (request.args.saved) reply({ closed: true });
			else reply({}, "STALE");
		}
	} };
	const client = new PairedClient(port, { handle, generation: "1" }, vi.fn());
	const view = (initial?: string) => <Workspace handle={handle} port={checkpoint} initial={initial}>
		<View client={client} target={target} /></Workspace>;
	const first = render(view());
	fireEvent.click(screen.getByText("Read"));
	const retry = await screen.findByText("Retry preview");
	if (action === "restore") {
		const saved = JSON.parse(checkpoint.postMessage.mock.calls.at(-1)![0]).workspace;
		expect(saved).toContain('"version":2');
		first.unmount();
		render(view(saved));
	} else fireEvent.click(retry);
	await waitFor(() => expect(release).toBeDefined());
	expect(opens.map(o => [o.version, o.saved])).toEqual([[2, undefined]]);
	await act(async () => release!());
	const liveAttempts = newest === 2 ? 2 : 1;
	expect(opens).toHaveLength(liveAttempts);
	expect(opens.every(o => o.version === 2 && !o.saved)).toBe(true);
	await screen.findByRole("button", { name: new RegExp("^Version " + newest + " · Current") });
	fireEvent.click(screen.getByText("Version 2"));
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	expect(opens).toHaveLength(liveAttempts + 1);
	expect(opens.at(-1)).toMatchObject({ version: 2, saved: true });
});

function archiveBody(archive: string) {
	return { kind: "archive", archive, entries: [
		{ id: "b", name: "empty", kind: "folder", bytes: 0 },
		{ id: "a", name: "北", kind: "folder", bytes: 0 },
		{ id: "note", parent: "a", name: "Review.md", kind: "markdown", bytes: 600 },
		{ id: "js", parent: "a", name: "source.ts", kind: "text", bytes: 220 },
		{ id: "html", name: "map.html", kind: "html", bytes: 400 },
		{ id: "locked", name: "locked.pdf", kind: "encrypted", bytes: 800 },
		{ id: "zip", name: "more.zip", kind: "nested", bytes: 99 },
		{ id: "error", name: "corrupt.txt", kind: "text", bytes: 90 },
	] };
}

it("browses a saved queue ZIP without authorizing HTML, nested or encrypted members and retires it on edit", async () => {
	const bundle = { ...spec, mimeType: "application/zip", name: "bundle.zip", path: spec.path.slice(0, -2) + "zip" };
	const { client, calls } = paired((op, args) => op === "downloadWorkQueueAttachment" ? { body: archiveBody("verified") } :
		args.entry === "error" ? { failure: "MALFORMED", status: 0 } :
		{ body: { kind: "text", truncated: false, text: args.entry === "note" ? "# Review heading" : "const count = 1;" } });
	const view = (revision: number) => <Workspace handle={handle} port={checkpoint}>
		<QueuePreview client={client} files={[bundle]} selected={bundle} revision={revision} />
	</Workspace>;
	const app = render(view(3));
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText("6 entries");
	for (const [name, reason] of [["map.html", /separately registered/], ["locked.pdf", /encrypted/], ["more.zip", /Archives inside/]] as const) {
		fireEvent.click(screen.getByText(name));
		expect(screen.getByRole("status")).toHaveTextContent(reason);
	}
	expect(calls.map(call => call.op)).toEqual(["downloadWorkQueueAttachment"]);
	expect(calls[0].args).toMatchObject({ itemId: "plan", attachmentId: bundle.path, revision: 3, name: bundle.name });
	const cancel = () => fireEvent(screen.getByRole("dialog"), new Event("cancel", { cancelable: true }));
	fireEvent.click(screen.getByText("empty"));
	expect(screen.getByText("Empty folder")).toBeVisible();
	cancel();
	fireEvent.click(screen.getByText("corrupt.txt"));
	expect(await screen.findByRole("alert")).toHaveTextContent("damaged");
	expect(screen.queryByText("Retry preview")).toBeNull();
	cancel();
	fireEvent.click(screen.getByText("北"));
	fireEvent.click(screen.getByText("Review.md"));
	await screen.findByRole("heading", { name: "Review heading" });
	expect(calls.at(-1)).toMatchObject({ op: "previewMember", args: { archive: "verified", entry: "note", page: 1 } });
	cancel();
	expect(screen.getByRole("button", { name: /Review.md/ })).toHaveFocus();
	fireEvent.click(screen.getByText("source.ts"));
	expect((await screen.findByText("const count = 1;")).closest(".source")).toBeTruthy();
	app.rerender(view(4));
	await screen.findByText(/The item or saved file changed/);
	expect(screen.queryByText("const count = 1;")).toBeNull();
	expect(calls.filter(c => c.op === "downloadWorkQueueAttachment")).toHaveLength(1);
});

it("returns to the first PDF page after a denied ZIP member page without downloading the archive again", async () => {
	const bundle = { ...spec, mimeType: "application/zip", name: "bundle.zip", path: spec.path.slice(0, -2) + "zip" };
	const { client, calls } = paired((op, args) => op === "downloadWorkQueueAttachment" ? { body: {
		kind: "archive", archive: "verified", entries: [{ id: "map", name: "Map.pdf", kind: "pdf", bytes: 800 }],
	} } : args.page === 2 ? { status: 0, failure: "DENIED" } : { body: {
		kind: "pdf", document: "member", pages: 2, src: "https://appassets.androidplatform.net/preview/" + crypto.randomUUID(),
	} });
	render(<Workspace handle={handle} port={checkpoint}><QueuePreview client={client} files={[bundle]} selected={bundle} /></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	fireEvent.click(await screen.findByText("Map.pdf"));
	await screen.findByRole("img", { name: "Map.pdf · Page 1" });
	fireEvent.click(screen.getByText("Next"));
	expect(await screen.findByRole("alert")).toHaveTextContent("Preview unavailable for page 2.");
	fireEvent.click(screen.getByRole("button", { name: "Return to page 1" }));
	await screen.findByRole("img", { name: "Map.pdf · Page 1" });
	fireEvent.click(screen.getByRole("button", { name: "Back to bundle.zip" }));
	fireEvent.click(screen.getByText("Map.pdf"));
	await screen.findByRole("img", { name: "Map.pdf · Page 1" });
	expect(calls.map(c => c.op)).toEqual(["downloadWorkQueueAttachment", "previewMember", "pdfPage", "pdfPage", "previewMember"]);
	expect(calls.slice(2, 4).map(c => c.args)).toEqual([2, 1].map(page => ({ document: "member", page })));
});

it.each(["host", "version"])("cancels a pending ZIP member and releases the old snapshot after changing %s", async change => {
	const sent: { id: string; op: string; handle: string; args: Record<string, unknown> }[] = [];
	let late: () => void;
	function connect(handle: string) {
		const port: NativePort = { onmessage: null, postMessage(raw) {
			const request = JSON.parse(raw);
			const { op, args } = request;
			sent.push(request);
			const reply = (body: object) => port.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ ...request, status: 200, body }),
			}));
			if (op === "previewMember") {
				late = () => reply({ kind: "text", text: "# Obsolete", truncated: false });
				return;
			}
			if (op === "cancel") return;
			queueMicrotask(() => reply(op === "getSession" ? { session: { id: "archived", projectId: "lab", createdAt: "one",
				artifactFiles: [{ path: "saved.zip", id: "bundle" }] } } :
				op === "listSessionArtifactVersions" ? { path: "saved.zip", versions: [2, 1].map(version =>
					({ version, fileFingerprint: String(version).repeat(64), size: 400 })) } :
				archiveBody(handle + args.version)));
		} };
		const client = new PairedClient(port, { handle, generation: "one" }, vi.fn());
		client.reconciled(0);
		return client;
	}
	const first = connect(handle);
	const view = (client: PairedClient, version: number) => <Workspace handle={client.scope.handle} port={checkpoint}>
		<Evidence client={client} select={vi.fn()} target={{ handle: client.scope.handle, project: "lab", sessionId: "archived",
			artifactId: "bundle", path: "saved.zip", instance: JSON.stringify(["archived", "one"]), version, fingerprint: String(version).repeat(64) }} />
	</Workspace>;
	const app = render(view(first, 1));
	fireEvent.click(await screen.findByText("北"));
	fireEvent.click(screen.getByText("Review.md"));
	await waitFor(() => expect(sent.at(-1)?.op).toBe("previewMember"));
	const owned = sent.filter(r => ["previewVersion", "previewMember"].includes(r.op));
	expect(owned[0].args).toMatchObject({ version: 1, fingerprint: "1".repeat(64) });
	expect(owned[1].args).toEqual({ archive: "home1", entry: "note", page: 1 });
	app.rerender(change === "host" ? view(connect("other"), 1) : view(first, 2));
	await screen.findByText("6 entries");
	await act(async () => { late(); });
	expect(screen.queryByText("Obsolete")).toBeNull();
	for (const { id } of owned) expect(sent).toContainEqual(expect.objectContaining({ op: "cancel", id, handle }));
	expect(sent.filter(r => r.op === "previewMember")).toHaveLength(1);
	expect(sent.filter(r => r.op === "previewVersion")).toHaveLength(2);
});

it.each(["MALFORMED", "LIMIT"])("does not offer a retry on a permanent ZIP failure %s", async failure => {
	const { client } = paired(() => ({ status: 0, failure }));
	render(<Workspace handle={handle} port={checkpoint}>
		<Evidence client={client} target={{ handle, scope, file: "zip", name: "sample.zip" }} select={vi.fn()} />
	</Workspace>);
	expect(await screen.findByRole("alert")).toHaveTextContent(/ZIP/);
	expect(screen.queryByText("Retry preview")).toBeNull();
});

const original: DownloadSource = { kind: "artifact", handle, projectId: "", sessionId: "chat",
	createdAt: "2026-08-01T00:00:00Z", path: "plans/Design.bin", artifactId: "design",
	fingerprint: "e".repeat(64), size: 18_200_000 };

function downloads() {
	const sent: { id: string; source: DownloadSource; op: string; generation: string }[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) { sent.push(JSON.parse(raw)); } };
	window.aoDownloads = port;
	function reply(id: string, status: string, name?: string) {
		const data = JSON.stringify({ v: 1, handle, id, status, name, progress: 42 });
		act(() => port.onmessage?.(new MessageEvent("message", { data })));
	}
	return { sent, reply };
}

it("pins once on Download, keeps ownership through the chooser and retries the same version", async () => {
	const { sent, reply } = downloads();
	const { client, calls } = paired(() => ({ body: { path: original.path, versions: [
		{ version: 3, size: original.size, fileFingerprint: original.fingerprint },
	] } }));
	const view = (api?: PairedClient) => <DownloadProvider client={api}><Download source={original} /></DownloadProvider>;
	const { rerender } = render(view(client));
	const button = screen.getByRole("button", { name: "Download plans/Design.bin" });
	fireEvent.click(button);
	fireEvent.click(button);
	await waitFor(() => expect(sent).toHaveLength(1));
	expect(calls.map(c => c.op)).toEqual(["listSessionArtifactVersions"]);
	const { handle: _, ...pin } = original;
	expect(sent[0].source).toEqual({ ...pin, version: 3 });
	client.close();
	rerender(view());
	reply(sent[0].id, "SAVING");
	expect(screen.getByRole("progressbar")).toHaveValue(42);
	reply(sent[0].id, "ERROR");
	expect(screen.getByText("Choose another location.")).toBeVisible();
	const next = paired(() => { throw new Error("Must not resolve latest on Retry"); }).client;
	rerender(view(next));
	fireEvent.click(screen.getByRole("button", { name: "Retry" }));
	expect(sent[1].source).toEqual(sent[0].source);
	reply(sent[1].id, "INTERRUPTED");
	expect(screen.getByText("Transfer interrupted. Try again.")).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Retry" }));
	expect(sent[2].source).toEqual(sent[0].source);
	reply(sent[0].id, "SAVED", "late.bin");
	expect(screen.getByRole("status")).toHaveTextContent("Saving Design.bin");
	vi.useFakeTimers();
	try {
		reply(sent[2].id, "SAVED", "Design (1).bin");
		expect(screen.getByRole("status")).toHaveTextContent("Saved Design (1).bin");
		act(() => vi.advanceTimersByTime(4000));
		expect(screen.queryByRole("status")).toBeNull();
	} finally { vi.useRealTimers(); }
});

it("refuses a changed pin, cancels quietly and drops late saves after a pairing switch", async () => {
	const { sent, reply } = downloads();
	const { client } = paired(() => ({ body: { path: original.path, versions: [
		{ version: 4, size: original.size, fileFingerprint: "f".repeat(64) },
	] } }));
	const view = (version?: number, key = handle) => <DownloadProvider key={key} client={client}>
		<Download source={{ ...original, version }} /></DownloadProvider>;
	const { rerender } = render(view());
	const tap = () => fireEvent.click(screen.getByRole("button", { name: /^Download/ }));
	tap();
	await screen.findByText("Select the file again.");
	expect(sent).toHaveLength(0);
	rerender(view(2));
	tap();
	reply(sent[0].id, "CANCELLED");
	expect(screen.queryByRole("status")).toBeNull();
	tap();
	fireEvent.click(screen.getByRole("button", { name: "Cancel download of Design.bin" }));
	tap();
	rerender(view(2, "new-host"));
	reply(sent[3].id, "SAVED", "wrong.bin");
	expect(sent.map(s => s.op)).toEqual(["save", "save", "cancel", "save", "cancel"]);
	expect(screen.queryByRole("status")).toBeNull();
});

it.each(["complete", "expired", "removed"])("binds saved continuation to the selected revision when %s", async state => {
	const messages: { op: string; id: string; args: object }[] = [];
	const port: NativePort = { onmessage: null, postMessage: raw => messages.push(JSON.parse(raw)) };
	const client = new PairedClient(port, { handle, generation: "one" }, vi.fn());
	const prefix = "a".repeat(98304);
	const tail = "\r\n\r\n# Last crossing";
	const selected = { ...spec, bytes: prefix.length + tail.length };
	const view = (files: typeof spec[]) => <Workspace handle={handle} port={checkpoint}>
		<QueuePreview client={client} files={files} selected={selected} />
	</Workspace>;
	const app = render(view([selected]));
	fireEvent.click(screen.getByText("Read"));
	const base = { kind: "text", size: selected.bytes, textSource: "saved-token" };
	const respond = async (n: number, body: object, stale = false) => act(async () => {
		port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...messages[n],
			...stale ? { status: 0, failure: "STALE" } : { status: 200, body: { ...base, ...body } } }) }));
	});
	await respond(0, { text: prefix, offset: 0, next: prefix.length, truncated: true });
	expect(screen.queryByRole("alert")).toBeNull();
	for (let i = 0; i < 8 && messages.length === 1; i++) {
		expect(screen.queryByText("End of file")).toBeNull();
		await act(async () => fireEvent.click(screen.getByText("Load more")));
	}
	expect(messages[1]).toMatchObject({ op: "previewText", args: { textSource: "saved-token", offset: prefix.length } });
	if (state === "removed") {
		app.rerender(view([]));
		expect(messages.slice(2).map(m => m.id).sort()).toEqual(messages.slice(0, 2).map(m => m.id).sort());
	}
	await respond(1, { offset: prefix.length, text: tail, next: selected.bytes, truncated: false }, state === "expired");
	if (state === "complete") {
		for (let i = 0; i < 2 && screen.queryByText("Load more"); i++)
			await act(async () => fireEvent.click(screen.getByText("Load more")));
		expect(screen.getAllByText("Last crossing")).toHaveLength(1);
		expect(screen.getByText("End of file")).toBeVisible();
	} else {
		expect(screen.queryByText("End of file")).toBeNull();
		expect(screen.queryByText("Last crossing")).toBeNull();
		expect(screen.getByRole("alert")).toHaveTextContent(/expired|changed/);
	}
});

function readerFile(preview: object, registered = true) {
	const target = artifactReference(handle, link, 2)!;
	const { client, calls } = paired(op => {
		if (op === "getSession") return { body: { session: { projectId: "lab", id: "archived", createdAt: "2026-01-01T00:00:00Z",
			artifactFiles: [{ id: "a", registered, path: target.path, sha256: "3".repeat(64) }] } } };
		if (op === "listSessionArtifactVersions") return { body: { path: target.path, versions: [3, 2, 1].map(v =>
			({ version: v, fileFingerprint: String(v).repeat(64), size: v * 100000 })) } };
		return preview;
	});
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		<View client={client} target={target} />
	</DownloadProvider></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	return calls;
}

it("saves an older version separately and keeps the partial Markdown source checked", async () => {
	const { sent, reply } = downloads();
	const calls = readerFile({ body: { kind: "text", truncated: true, text: "# First section" } });
	await screen.findByText("First section");
	const actions = () => fireEvent.click(screen.getByLabelText("File actions"));
	actions();
	fireEvent.click(screen.getByText("View source"));
	actions();
	fireEvent.click(screen.getByText("Saved versions"));
	fireEvent.click(screen.getByLabelText("Download version 1"));
	expect(sent[0].source).toEqual({ kind: "artifact", projectId: "lab", sessionId: "archived", artifactId: "a",
		createdAt: "2026-01-01T00:00:00Z", path: "docs/a #%2F.md", fingerprint: "1".repeat(64), version: 1, size: 100000 });
	reply(sent[0].id, "CANCELLED");
	expect(screen.getByText("# First section")).toBeVisible();
	actions();
	fireEvent.click(screen.getByText("Saved versions"));
	expect(screen.getByRole("button", { name: /^Version 2 / })).toHaveAttribute("aria-pressed", "true");
	fireEvent.click(screen.getByText("Back to actions"));
	fireEvent.click(screen.getByText("Download"));
	expect(sent[1].source).toMatchObject({ version: 2, size: 200000, fingerprint: "2".repeat(64) });
	expect(calls.filter(c => c.op === "previewVersion")).toHaveLength(1);
});

it.each(["DENIED", "MALFORMED", "STALE", "REVOKED", "PREVIEW_UNAVAILABLE"])("only offers verified fallback for %s", async failure => {
	const { sent } = downloads();
	readerFile({ status: 0, failure });
	if (failure === "PREVIEW_UNAVAILABLE") {
		await screen.findByText("Preview unavailable");
		fireEvent.click(screen.getByText("Download"));
		expect(sent[0].source).toMatchObject({ version: 2 });
		return;
	}
	await screen.findByRole("alert");
	fireEvent.click(screen.getByLabelText("File actions"));
	expect(screen.queryByText("Download")).toBeNull();
	fireEvent.click(screen.getByText("Saved versions"));
	expect(screen.queryByRole("button", { name: /Download/ })).toBeNull();
});

it("never derives download authority from an unregistered preview", async () => {
	readerFile({ status: 0, failure: "PREVIEW_UNAVAILABLE" }, false);
	await screen.findByRole("alert");
	fireEvent.click(screen.getByLabelText("File actions"));
	expect(screen.queryByText("Download")).toBeNull();
});

it("uses the prompt token and original metadata, never the still raster", async () => {
	const { sent } = downloads();
	const prompt = { sessionId: "child", sequence: 8, token: "a".repeat(64), name: "Animation.gif", mimeType: "image/gif",
		bytes: 100000, identity: "attachment-" + "c".repeat(64) + ".gif" };
	const { client } = paired(() => ({ body: { kind: "image", frameOnly: true, pages: 1,
		src: "https://appassets.androidplatform.net/preview/" + "b".repeat(36) } }));
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		<Evidence target={{ prompt, handle, project: "lab" }} client={client} select={vi.fn()} />
	</DownloadProvider></Workspace>);
	await screen.findByText(/Still preview/);
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByText("Download"));
	expect(sent[0].source).toEqual({ kind: "prompt", ...prompt });
});

it("rechecks the same saved attachment after the chooser rotates the connection", async () => {
	const { sent, reply } = downloads();
	const body = { kind: "text", text: "# Survey", truncated: false };
	const one = paired(() => ({ body })).client;
	const two = paired(() => ({ body }), handle, "two");
	const view = (client?: PairedClient) => <Workspace handle={handle} port={checkpoint}>
		<DownloadProvider client={client}><QueuePreview client={client} /></DownloadProvider>
	</Workspace>;
	const app = render(view(one));
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText("Survey");
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByText("Download"));
	app.rerender(view());
	reply(sent[0].id, "CANCELLED");
	app.rerender(view(two.client));
	await screen.findByText("Survey");
	expect(two.calls).toHaveLength(1);
	expect(two.calls[0].args).toMatchObject({ attachmentId: spec.path, revision: 3, itemId: "plan" });
});

function readerSession(name: string, generation: string, preview: (op: string, args: Record<string, unknown>) => object) {
	return paired((op, args) => {
		if (op === "getSession") return { body: { session: { id: "archived", projectId: "lab", createdAt: "one",
			artifactFiles: [{ path: name, registered: true, id: "file", sha256: "2".repeat(64) }] } } };
		if (op === "listSessionArtifactVersions") return { body: { path: name, versions: [2, 1].map(version =>
			({ version, size: spec.bytes, fileFingerprint: String(version).repeat(64) })) } };
		return preview(op, args);
	}, handle, generation);
}

it.each(["artifact", "queue"])("retains PDF recovery and original download after a page 2 memory limit in %s", async kind => {
	const pdf = { ...spec, name: "maps.pdf", mimeType: "application/pdf", path: spec.path.replace(".md", ".pdf") };
	const { sent, reply } = downloads();
	const { client, calls } = readerSession(pdf.name, "one", (_, args) => args.page === 2 ?
		{ status: 0, failure: "PREVIEW_UNAVAILABLE" } : { body: { kind: "pdf", pages: 2, document: "verified-pdf",
			src: "https://appassets.androidplatform.net/preview/" + "a".repeat(36) } });
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		{kind === "queue" ? <QueuePreview client={client} files={[pdf]} selected={pdf} /> :
			<View client={client} target={{ handle, project: "lab", sessionId: "archived", path: pdf.name }} />}
	</DownloadProvider></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	fireEvent.click(await screen.findByText("Next"));
	fireEvent.click(await screen.findByText("Download"));
	expect(sent[0].source).toMatchObject(kind === "queue" ? { kind, revision: 3 } : { kind, version: 2 });
	reply(sent[0].id, "CANCELLED");
	fireEvent.click(screen.getByText("Retry preview"));
	fireEvent.click(await screen.findByText("Return to page 1"));
	await screen.findByText("Page 1 of 2");
	expect(calls.filter(c => c.op === "pdfPage").map(c => c.args)).toEqual(
		[2, 2, 1].map(page => ({ document: "verified-pdf", page })));
});

it.each(["artifact", "queue"])("restores a nested %s ZIP folder against fresh entries after picker cancellation", async kind => {
	const zip = { ...spec, name: "sample.zip", mimeType: "application/zip", path: spec.path.replace(".md", ".zip") };
	const { sent, reply } = downloads();
	const connect = (id: string) => readerSession(zip.name, id, op => op === "previewMember" ?
		{ body: { kind: "text", text: "Fresh member", truncated: false } } :
		{ body: { kind: "archive", archive: id, entries: [
			{ kind: "folder", name: "Inner", id: id + "-other", bytes: 0 },
			{ kind: "folder", name: "Outer", id: id + "-a", bytes: 0 },
			{ kind: "folder", name: "Inner", id: id + "-b", parent: id + "-a", bytes: 0 },
			{ kind: "text", name: "file.txt", exportable: true, id: id + "-c", parent: id + "-b", bytes: 12 },
		] } });
	const one = connect("one"), two = connect("two");
	const view = (client?: PairedClient) => <Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		{kind === "queue" ? <QueuePreview client={client} files={[zip]} selected={zip} /> :
			<View client={client} target={{ handle, project: "lab", sessionId: "archived", path: zip.name }} />}
	</DownloadProvider></Workspace>;
	const app = render(view(one.client));
	fireEvent.click(screen.getByText("Read"));
	fireEvent.click(await screen.findByText("Outer"));
	fireEvent.click(screen.getByText("Inner"));
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByText("Download ZIP"));
	expect(sent[0].source).toMatchObject({ kind: "archive", archive: "one", bytes: spec.bytes, name: zip.name, original: { kind } });
	expect(sent[0].source).not.toHaveProperty("entry");
	app.rerender(view());
	reply(sent[0].id, "CANCELLED");
	app.rerender(view(two.client));
	fireEvent.click(await screen.findByText("file.txt"));
	await screen.findByText("Fresh member");
	expect(two.calls.at(-1)?.args).toEqual({ archive: "two", entry: "two-c", page: 1 });
	fireEvent.click(screen.getByLabelText("File actions"));
	fireEvent.click(screen.getByLabelText("Download file · file.txt"));
	expect(sent[1].source).toMatchObject({ kind: "archive", archive: "two", entry: "two-c", name: "file.txt", bytes: 12 });
	app.rerender(view());
	reply(sent[1].id, "SAVED", "file.txt");
	const three = connect("three");
	app.rerender(view(three.client));
	await screen.findByText("Fresh member");
	expect(three.calls.at(-1)?.args).toEqual({ archive: "three", entry: "three-c", page: 1 });
	fireEvent.click(screen.getByLabelText("Back to Inner"));
	fireEvent.click(screen.getByLabelText("Back to Outer"));
	expect(screen.getByLabelText("Back to sample.zip")).toBeVisible();
});

it.each(["RENDER_FAILED", "MALFORMED", "STALE", "DENIED"])("allows an intact PDF member only on renderer failure (%s)", async failure => {
	const { sent } = downloads();
	const { client } = readerSession("survey.zip", "one", op => op === "previewMember" ? { status: 0, failure } :
		{ body: { kind: "archive", archive: "snapshot", entries: [
			{ id: "atlas", kind: "pdf", name: "Atlas.pdf", bytes: 32000, exportable: true },
		] } });
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		<View client={client} target={{ handle, project: "lab", sessionId: "archived", path: "survey.zip" }} />
	</DownloadProvider></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	fireEvent.click(await screen.findByText("Atlas.pdf"));
	await screen.findByRole("alert");
	fireEvent.click(screen.getByLabelText("File actions"));
	if (failure === "RENDER_FAILED") {
		fireEvent.click(screen.getByLabelText("Download file · Atlas.pdf"));
		expect(sent[0].source).toMatchObject({ kind: "archive", archive: "snapshot", entry: "atlas", name: "Atlas.pdf", bytes: 32000 });
	} else expect(screen.queryByLabelText(/^Download file/)).toBeNull();
});

it("offers only safe inert bytes from a reviewed ZIP and isolates a corrupt entry", async () => {
	const zip = { ...spec, name: "sample.zip", mimeType: "application/zip", path: spec.path.replace(".md", ".zip") };
	const { sent, reply } = downloads();
	const { client, calls } = paired(() => ({ body: { kind: "archive", archive: "snapshot", entries: [
		{ id: "zero", kind: "unsupported", name: "empty.bin", bytes: 0, exportable: true },
		{ id: "other", kind: "unsupported", name: "method.bin", bytes: 20, exportable: false },
		{ id: "secret", kind: "encrypted", name: "locked.txt", bytes: 20, exportable: false },
		{ id: "big", kind: "limit", name: "bomb.txt", bytes: 10000000, exportable: false },
		{ id: "nested", kind: "nested", name: "more.zip", bytes: 300, exportable: true },
		{ id: "site", kind: "html", name: "map.html", bytes: 400, exportable: true },
	] } }));
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		<QueuePreview client={client} files={[zip]} selected={zip} />
	</DownloadProvider></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	await screen.findByText("6 files");
	for (const name of ["method.bin", "locked.txt", "bomb.txt"]) {
		fireEvent.click(screen.getByText(name));
		expect(screen.queryByLabelText(/^Download file/)).toBeNull();
	}
	for (const [name, entry] of [["more.zip", "nested"], ["map.html", "site"], ["empty.bin", "zero"]]) {
		fireEvent.click(screen.getByText(name));
		fireEvent.click(screen.getByLabelText("Download file · " + name));
		const request = sent.at(-1)!;
		expect(request.source).toMatchObject({ kind: "archive", archive: "snapshot", entry, name,
			original: { kind: "queue", attachmentId: zip.path, revision: 3 } });
		reply(request.id, entry === "nested" ? "DAMAGED" : "CANCELLED");
		if (entry === "nested") {
			expect(screen.getByRole("alert")).toHaveTextContent("damaged");
			expect(screen.queryByLabelText(/^Download file/)).toBeNull();
		}
	}
	expect(calls.map(call => call.op)).toEqual(["downloadWorkQueueAttachment"]);
});

it("keeps the original file fallback for a ZIP that cannot be indexed", async () => {
	const { sent } = downloads();
	const { client } = readerSession("review.zip", "one", () => ({ failure: "MALFORMED", status: 0 }));
	render(<Workspace handle={handle} port={checkpoint}><DownloadProvider client={client}>
		<View client={client} target={{ handle, project: "lab", sessionId: "archived", path: "review.zip" }} />
	</DownloadProvider></Workspace>);
	fireEvent.click(screen.getByText("Read"));
	fireEvent.click(await screen.findByText("Download"));
	expect(sent[0].source).toMatchObject({ kind: "artifact", version: 2, path: "review.zip" });
});

it("keeps a saved queue pin through offline picker return and refuses a changed revision", () => {
	const { sent, reply } = downloads();
	const { client, calls } = paired(() => { throw new Error("Unexpected preview or write"); });
	const refresh = vi.fn();
	const view = (api?: PairedClient, revision = 3) => <Workspace handle={handle} port={checkpoint}>
		<DownloadProvider client={api}><QueuePreview client={api} revision={revision} refresh={refresh} /></DownloadProvider>
	</Workspace>;
	const app = render(view(client));
	fireEvent.click(screen.getByRole("button", { name: "Download Field report.md" }));
	const pin = { kind: "queue", projectId: "lab", itemId: "plan", createdAt: "2026-01-01T00:00:00.000001Z",
		revision: 3, attachmentId: spec.path, name: spec.name, bytes: spec.bytes, mimeType: spec.mimeType };
	expect(sent[0].source).toEqual(pin);
	app.rerender(view());
	reply(sent[0].id, "OFFLINE");
	expect(screen.getByText("Retry")).toBeDisabled();
	app.rerender(view(client, 4));
	fireEvent.click(screen.getByText("Retry"));
	expect(sent[1].source).toEqual(pin);
	reply(sent[1].id, "STALE");
	expect(screen.getByText(/review the latest saved files/)).toBeVisible();
	expect(refresh).toHaveBeenCalledTimes(1);
	expect(calls).toHaveLength(0);
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("never sends an original pin to a different host", () => {
	const { sent } = downloads();
	const { client } = paired(() => { throw new Error("Unexpected host read"); });
	render(<DownloadProvider client={client}><Download source={{ kind: "prompt", handle: "other",
		sessionId: "one", sequence: 1, token: "d".repeat(64), identity: spec.path, name: spec.name,
		bytes: spec.bytes, mimeType: spec.mimeType }} /></DownloadProvider>);
	fireEvent.click(screen.getByRole("button", { name: /^Download/ }));
	expect(screen.getByText("Check the host connection.")).toBeVisible();
	expect(sent).toHaveLength(0);
});

it("saves a large queue file with the exact empty MIME field and no preview", () => {
	const { sent } = downloads();
	const { client, calls } = paired(() => { throw new Error("Unexpected preview or write"); });
	const file = { ...spec, name: "large.txt", mimeType: "", bytes: 16 * 1048576 + 1 };
	render(<Workspace handle={handle} port={checkpoint}>
		<DownloadProvider client={client}><QueuePreview client={client} files={[file]} selected={file} /></DownloadProvider>
	</Workspace>);
	fireEvent.click(screen.getByRole("button", { name: "Download large.txt" }));
	expect(sent[0].source).toMatchObject({ kind: "queue", mimeType: "", name: file.name, bytes: file.bytes });
	for (const mimeType of [undefined, null, 0]) {
		expect(canDownload({ ...sent[0].source, mimeType } as unknown as DownloadSource)).toBe(false);
	}
	expect(calls).toHaveLength(0);
});

it("explains when an older host cannot serve a large saved binary", () => {
	const { sent, reply } = downloads();
	const { client, calls } = paired(() => { throw new Error("Unexpected preview or write"); });
	const file = { ...spec, name: "data.bin", mimeType: "application/octet-stream", bytes: 17 * 1048576 };
	render(<Workspace handle={handle} port={checkpoint}>
		<DownloadProvider client={client}><QueuePreview client={client} files={[file]} selected={file} /></DownloadProvider>
	</Workspace>);
	fireEvent.click(screen.getByRole("button", { name: "Download data.bin" }));
	reply(sent[0].id, "UPDATE_HOST");
	expect(screen.getByRole("status")).toHaveTextContent("Update AO on the host to download this file.");
	expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	fireEvent.click(screen.getByRole("button", { name: "Dismiss download status" }));
	expect(screen.queryByRole("status")).toBeNull();
	expect(calls).toHaveLength(0);
});
