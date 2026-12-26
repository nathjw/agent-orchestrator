import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { PairedClient, type Session } from "./client";
import { ProjectHome } from "./ProjectHome";
import { Workspace } from "./Workspace";
import { presentation, taskRoute } from "./discovery";
import { Destination } from "./Destination";
import { Shell, type Detail } from "./Shell";

const button = (name: RegExp | string) => screen.getByRole("button", { name });
const back = () => act(() => { expect(window.aoBack?.()).toBe(true); });
const task: Session = { id: "same-1", projectId: "same", kind: "worker", mode: "chat", status: "idle", taskType: "planning",
	statusReadiness: "ready", displayName: "Site plan", harness: "codex", prs: [],
	createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
	activity: { state: "idle", lastActivityAt: "" }, autoInjectCI: false, autoInjectReview: false, autoReviewEnabled: false,
	chatProviderPreserved: false, displayStatus: "Idle", isPinned: false, isTerminated: false, kanbanColumn: "building",
	lastEventAt: "", needsResume: false, outputType: "none", terminateOnPrMerge: false, workspacePublished: false,
	taskEligibility: { autoFixCI: false, autoFixConflicts: false, autoFixReviewComments: false, autoMerge: false,
		implementationReview: false, requestedPrReview: false, requiresPr: false },
};
const project = { id: "same", name: "Atlas", path: "", folderMissing: false, sessionPrefix: "a", kind: "scratch" as const };

function paired(label = "Home") {
	const host = { label, handle: label, status: "ONLINE" as const, address: "https://example.invalid" };
	const scope = { handle: label, generation: "g" };
	const data = { ...scope, projects: [project], synced: 100 };
	const calls: { op: string; args: Record<string, string>; reply: (body: object, status?: number) => void }[] = [];
	let saved = "";
	const port = { onmessage: null, postMessage(raw: string) {
		const request = JSON.parse(raw);
		if (request.op === "checkpoint") { saved = request.workspace; return; }
		if (request.op === "cancel") return;
		const receiver = clientPort.onmessage!;
		calls.push({ ...request, reply(body, status = 200) {
			receiver(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status }) }));
		} });
	} };
	const clientPort: import("./bridge").NativePort = port;
	const client = new PairedClient(clientPort, scope, vi.fn());
	async function respond(op: string, body: object, status?: number) {
		const request = [...calls].reverse().find(call => call.op === op);
		expect(request, op).toBeDefined();
		await act(async () => request!.reply(body, status));
	}
	const view = (projects = data.projects, online = true) =>
		<Workspace port={port} handle={label} initial={saved}>
			<ProjectHome host={host} data={{ ...data, projects }} warning="" client={online ? client : undefined}
				manage={vi.fn()} reconnect={vi.fn()} />
		</Workspace>;
	return { view, client, host, port, respond, calls, saved: () => saved };
}

afterEach(() => vi.useRealTimers());
it("isolates colliding projects and tasks, late replies, restored filters and reused session IDs", async () => {
	const a = paired(), b = paired("Office");
	const app = render(a.view());
	fireEvent.click(button(/Atlas/));
	await a.respond("listSessions", { sessions: [task] });
	fireEvent.change(screen.getByLabelText("Search tasks"), { target: { value: "Site" } });
	fireEvent.click(button(/Site plan/));
	app.rerender(b.view());
	fireEvent.click(button(/Atlas/));
	expect(screen.getByLabelText("Search tasks")).toHaveValue("");
	await b.respond("listSessions", { sessions: [{ ...task, displayName: "Office plan" }] });
	fireEvent.click(button(/Office plan/));
	await b.respond("getSession", { session: { ...task, displayName: "Office plan" } });
	await b.respond("listTaskAgents", { agents: [] });
	await a.respond("getSession", { session: task });
	expect(screen.queryByText("Site plan")).toBeNull();
	expect(screen.getByLabelText(/Reference/)).toHaveValue("Office / https://example.invalid / same / same-1 / Summary");
	app.rerender(a.view());
	expect(screen.getByLabelText("Search tasks")).toHaveValue("Site");
	await a.respond("getSession", { session: { ...task, createdAt: "2026-02-01T00:00:00Z" } });
	expect(screen.getByText(/no longer available/)).toBeVisible();
	expect(a.saved()).not.toContain("Office");
	back();
	expect(screen.getByLabelText("Search tasks")).toBeVisible();
});

it("distinguishes empty, stale, removed and access-denied data and follows a rename by ID", async () => {
	vi.useFakeTimers();
	const { client, respond, view } = paired();
	const app = render(view([]));
	expect(screen.getByText(/No active projects/)).toBeVisible();
	app.rerender(view());
	fireEvent.click(button(/Atlas/));
	expect(screen.getByText("Loading tasks…")).toBeVisible();
	await respond("listSessions", { sessions: [] });
	expect(screen.getByText(/No tasks/)).toBeVisible();
	async function refresh() {
		client.invalidate();
		await act(() => vi.advanceTimersByTimeAsync(600));
	}
	await refresh();
	await respond("listSessions", { sessions: [task] });
	app.rerender(view([{ ...project, name: "New name" }]));
	expect(screen.getByText("New name")).toBeVisible();
	await refresh();
	await respond("listSessions", {}, 500);
	expect(screen.getByRole("alert")).toHaveTextContent("Last synced");
	expect(button(/Site plan/)).toBeVisible();
	app.rerender(view(undefined, false));
	expect(screen.getByText(/Last known data/)).toBeVisible();
	expect(button("Refresh tasks")).toBeDisabled();
	app.rerender(view());
	await respond("listSessions", {}, 403);
	expect(screen.getByRole("alert")).toHaveTextContent("Access denied");
	expect(screen.queryByText("Site plan")).toBeNull();
	app.rerender(view([]));
	expect(screen.getByText(/removed or archived/)).toBeVisible();
	expect(screen.getByLabelText(/Reference/)).toHaveValue("Home / https://example.invalid / same");
});

it("opens the orchestrator from More and returns through a standalone conversation to the original project", async () => {
	const { respond, view, calls } = paired();
	const lead = { ...task, kind: "orchestrator" };
	const general = { ...task, projectId: undefined, displayName: "Ideas" };
	render(view());
	fireEvent.click(button(/Atlas/));
	fireEvent.click(button("More"));
	expect(calls.at(-1)?.args.kind).toBe("orchestrator");
	await respond("listSessions", { sessions: [lead] });
	fireEvent.click(button("Project orchestrator"));
	await respond("getSession", { session: lead });
	expect(screen.getByText("Interface")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Run" })).toBeNull();
	back();
	fireEvent.click(button("General Chat"));
	await respond("listSessions", { sessions: [task, general, { ...general, id: "tui", mode: "tui", displayName: "Terminal" }] });
	expect(screen.queryByText("Site plan")).toBeNull();
	expect(screen.queryByText("Terminal")).toBeNull();
	fireEvent.click(button(/Ideas/));
	await respond("getSession", { session: general });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByText("Interface")).toBeVisible();
	back();
	back();
	expect(screen.getByText("Workspace")).toBeVisible();
	expect(screen.getByText("Atlas")).toBeVisible();
});

it("resolves an agent and a source message from another screen, and refuses a different queue revision", async () => {
	const { host, port, client, respond } = paired();
	const child = { ...task, id: "child", taskParentId: task.id, displayName: "Researcher" };
	const links: Detail[] = [taskRoute(task, { tab: "Chat", messageId: "msg-5" }, child),
		{ kind: "item", item: "abc", revision: "7" }];
	render(<Workspace handle={host.handle} port={port}>
		<Shell host={host} project={{ id: "same", label: "Atlas" }} screens={{ Inbox: {
			list: nav => links.map(link => <button key={link.kind} onClick={() => nav.open(link)}>{link.kind}</button>),
			detail: (target, nav) => <Destination project="same" target={target} nav={nav} host={host} client={client} manage={vi.fn()} />,
		} }} />
	</Workspace>);
	fireEvent.click(button("task"));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [child] });
	expect(screen.getByText("Researcher")).toBeVisible();
	expect(screen.getByLabelText(/Reference/)).toHaveValue("Home / https://example.invalid / same / same-1 / child / Chat / msg-5");
	back();
	fireEvent.click(button("item"));
	await respond("getWorkQueueItem", { item: { projectId: "same", id: "abc", revision: 8, title: "Replacement" } });
	expect(screen.getByText(/revision is unavailable/)).toBeVisible();
	expect(screen.queryByText("Replacement")).toBeNull();
	back();
	expect(button("task")).toBeVisible();
});

it("separates human input from routine automation, unknown activity and closed work", () => {
	const needs = { ...task, status: "needs_input" as const };
	expect(presentation(needs).needs).toBe(true);
	expect(presentation({ ...needs, statusReadiness: "checking" })).toMatchObject({ needs: false, label: "Checking…" });
	expect(presentation({ ...needs, taskLifecycle: "completed" }).needs).toBe(false);
	expect(presentation({ ...needs, taskLifecycle: "on_hold" }).label).toBe("On hold");
	expect(presentation({ ...task, status: "ci_failed", displayStatus: "Fixing CI failures" }).needs).toBe(false);
	expect(presentation({ ...task, hasActiveTaskAgent: true }).label).toBe("Agent working");
});

const child = { ...task, id: "research", taskParentId: task.id, displayName: "Research agent" };
const second = { ...task, id: "same-2", displayName: "Second plan" };

async function openAgent() {
	const { respond, view } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task, second] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [child] });
	fireEvent.click(button(/Research agent/));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [child] });
	expect(screen.getByRole("heading", { name: "Research agent" })).toBeVisible();
	return respond;
}

it.each([task, second])("returns directly to the selected row after switching from an agent to $id and folding", async selected => {
	const width = window.innerWidth;
	try {
		window.innerWidth = 920;
		const respond = await openAgent();
		const row = button(new RegExp(selected.displayName!));
		row.focus();
		fireEvent.click(row);
		await respond("getSession", { session: selected });
		await respond("listTaskAgents", { agents: [] });
		window.innerWidth = 390;
		fireEvent(window, new Event("resize"));
		expect(row).not.toBeVisible();
		back();
		expect(row).toBeVisible();
		expect(row).toHaveFocus();
	} finally {
		window.innerWidth = width;
	}
});

it("retains a child after a roster error, drops it after confirmed absence and tolerates a partial parent", async () => {
	const respond = await openAgent();
	fireEvent.click(button("Refresh details"));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", {}, 500);
	expect(screen.getByRole("heading", { name: "Research agent" })).toBeVisible();
	expect(screen.getByRole("alert")).toHaveTextContent("Last synced");
	fireEvent.click(button("Refresh details"));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByText(/no longer available/)).toBeVisible();
	back();
	await respond("getSession", { session: task });
	await respond("listTaskAgents", {}, 500);
	expect(screen.getByRole("heading", { name: "Site plan" })).toBeVisible();
	expect(screen.getByText("Task agents unavailable.")).toBeVisible();
});
