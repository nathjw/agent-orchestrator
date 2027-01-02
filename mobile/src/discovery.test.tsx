import { Frame } from "./Header";
import { choose, header, menu, more, pull } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { delayed, full, phone } from "./test/setup";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { PairedClient, type Session } from "./client";
import { foreground } from "./foreground";
import type { NativePort } from "./bridge";
import type { Summary } from "./queue";
import { useInbox } from "./inboxModel";
import { ProjectHome } from "./ProjectHome";
import { Team } from "./Team";
import { readBudget } from "./taskState";
import { TaskControls } from "./TaskControls";
import { SettingSwitch } from "./SettingSwitch";
import { hasTaskSettings, TaskSettings } from "./TaskSettings";
import { canReply, useConversation } from "./conversation";
import { ReadingPane, Workspace } from "./Workspace";
import { instance, listRoute, presentation, sessions, supportsTarget, taskRoute, useLive, type Task } from "./discovery";
import { Destination, owningItem } from "./Destination";
import { Shell, restoreRoutes, type Detail, type Navigation, type Route } from "./Shell";

const button = (name: RegExp | string) => screen.getByRole("button", { name });
const back = () => act(() => { expect(window.aoBack?.()).toBe(true); });
const task: Session = { id: "same-1", projectId: "same", kind: "worker", mode: "chat", status: "idle", taskType: "planning",
	interactionState: "available", statusReadiness: "ready", displayName: "Site plan", harness: "codex", prs: [],
	createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
	activity: { state: "idle", lastActivityAt: "" }, autoInjectCI: false, autoInjectReview: false, autoReviewEnabled: false,
	chatProviderPreserved: false, displayStatus: "Idle", isPinned: false, isTerminated: false, kanbanColumn: "building",
	lastEventAt: "", needsResume: false, outputType: "none", terminateOnPrMerge: false, workspacePublished: false,
	taskEligibility: { autoFixCI: false, autoFixConflicts: false, autoFixReviewComments: false, autoMerge: false,
		implementationReview: false, requestedPrReview: false, requiresPr: false },
};
const project = { id: "same", name: "Atlas", path: "", folderMissing: false, sessionPrefix: "a", kind: "scratch" as const };

function paired(label = "Home", editor = false, saved = "", generation = "g", scheduled = false) {
	const host = { label, handle: label, status: "ONLINE" as const, address: "https://example.invalid" };
	const scope = { handle: label, generation };
	const data = { ...scope, projects: [project], synced: 100 };
	const inbox = { manual: false };
	const scheduleHost = { failPolicy: false, memory: "a".repeat(64), holdModels: false, deviceEmail: "" };
	const modes = ["default", "accept-edits", "auto"];
	const launch = { workersRequestReview: false, models: [
		{ id: "ridge", label: "Ridge", efforts: ["low", "xhigh"] },
		{ id: "retired", label: "Summit", unavailableReason: "Removed" },
	] };
	const calls: { id: string; op: string; args: Record<string, string>; reply: (body: object, status?: number, failure?: string) => void }[] = [];
	const acks = new Map<string, number>();
	const port = { onmessage: null, postMessage(raw: string) {
		const request = JSON.parse(raw);
		if (request.op === "checkpoint") { saved = request.workspace; return; }
		if (request.op === "cancel") return;
		if (request.op === "ack") { acks.set(request.id, request.args.index); return; }
		if (request.op === "getInbox" && !inbox.manual) {
			queueMicrotask(() => clientPort.onmessage?.(new MessageEvent("message", { data: JSON.stringify({
				...request, status: 200, body: { entries: [], hasMore: false },
			}) })));
			return;
		}
		const receiver = clientPort.onmessage!;
		if (scheduled) {
			const agent = scheduleHost.deviceEmail ? "codex" : "deepseek-harness";
			const ready = { agents: [{ id: agent, installation: { state: "installed" }, effectiveReadiness: "ready" }] };
			const body = ({
				listAutomationSources: { sources: [] },
				getStandaloneLaunch: { worker: request.args.worker, chatHarnesses: [agent],
					memories: { status: "available", source: "host", key: scheduleHost.memory } },
				getAgentReadiness: ready, ensureAgentReadiness: ready,
				getAgentModels: { agentId: agent, models: agent === "codex" ? [
					{ id: "large", label: "Large", isDefault: true, efforts: ["high"] }, { id: "small", label: "Small" },
					{ id: "worker", label: "Worker model", efforts: ["low", "high"] },
				] : [] },
				listAgentAccounts: { accounts: [
					{ provider: "codex", id: "device-codex", device: true, loggedIn: true, default: true, email: scheduleHost.deviceEmail },
					{ provider: "codex", id: "work", signedIn: true },
				] },
				listChatPermissionModes: { launchApprovalCheck: true, agents: [{ agent, modes: ["default", "auto", "bypass-permissions"] }] },
			} as Record<string, object>)[request.op];
			if (body && !(scheduleHost.holdModels && request.op === "getAgentModels")) {
				const status = scheduleHost.failPolicy && request.op === "listChatPermissionModes" ? 503 : 200;
				queueMicrotask(() => receiver(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status }) })));
				return;
			}
		}
		if (editor) {
			const definition={ref:"ao.implementation@1",taskType:"implementation",revision:0,published:true};
 const options: Record<string, object> = {
				getTaskLaunch: { defaults: { key: "launch", autoReview: false, workersRequestReview: launch.workersRequestReview,
					projectId: "same", worker: request.args.worker || "codex", config: {}, reviewers: [] },
					chatHarnesses: ["codex", "claude-code"], outputs: [] },
				getAgentReadiness: { agents: ["codex", "claude-code"].map(id => ({ id, installation: { state: "installed" }, authentication: { state: "configured" } })) },
				listChatPermissionModes: { agents: [{ agent: request.args.agents, modes }] },
				getAgentModels: { agentId: request.args.agent, models: launch.models }, listAgentAccounts: { accounts: [] },
				getTaskTypes: { types: [{ type: "implementation" }, { type: "planning" }] },
				previewWorkflow:{definition,readerKey:"checked",digest:"pin"},
 getWorkflowCatalogue: { definitions: [definition], launchInputs: true, launchChecks: true },
				listTaskGroups: { groups: [] }, listProjects: { projects: [project] },
			};
			const body = options[request.op];
			if (body) {
				queueMicrotask(() => receiver(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status: 200 }) })));
				return;
			}
		}
		calls.push({ ...request, reply(body, status = 200, failure?: string) {
			receiver(new MessageEvent("message", { data: JSON.stringify({ ...request, body, status, failure }) }));
		} });
	} };
	const clientPort: import("./bridge").NativePort = port;
	const client = new PairedClient(clientPort, scope, vi.fn());
	async function respond(op: string, body: object, status?: number) {
		const request = [...calls].reverse().find(call => call.op === op);
		expect(request, op).toBeDefined();
		await act(async () => request!.reply(body, status));
	}
	// Pause after the first native frame to exercise interaction during a read.
	function transfer(op: string, body: object) {
		const { id } = calls.findLast(call => call.op === op)!;
		const send = (frame: object) => clientPort.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ v: 1, ...scope, id, ...frame }),
		}));
		const text = JSON.stringify({ status: 200, requestId: "test", body });
		expect(new TextEncoder().encode(text).length).toBeGreaterThan(524288);
		send({ index: 0, chunk: text.slice(0, 32768) });
		return () => act(async () => {
			let index = 1;
			for (let offset = 32768; offset < text.length; offset += 32768) {
				expect(acks.get(id)).toBe(index - 1);
				send({ index: index++, chunk: text.slice(offset, offset + 32768) });
			}
			expect(acks.get(id)).toBe(index - 1);
			send({ chunks: index });
		});
	}
	const storage: import("./bridge").NativePort = { onmessage: null, postMessage(raw) {
		const { id, op, workspace } = JSON.parse(raw);
		saved = workspace;
		if (op === "commitCheckpoint") queueMicrotask(() => storage.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ v: 1, id, result: { error: "" } }),
		})));
	} };
	const view = (projects = data.projects, online = true, connection = client) =>
		<Workspace port={storage} handle={label} initial={saved}>
			<ProjectHome host={host} data={{ ...data, projects, generation: connection.scope.generation }} warning="" client={online ? connection : undefined}
				manage={vi.fn()} reconnect={vi.fn()} />
		</Workspace>;
	return { view, client, host, port, respond, transfer, calls, inbox, modes, launch, scheduleHost, saved: () => saved };
}

afterEach(() => vi.useRealTimers());
it.each(["Settings", "Published workflows"])("keeps one Back step when reopening %s", async name => {
	const { view, respond } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task] });
	menu(name);
	menu(name);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByRole("heading", { name })).toBeVisible();
	back();
	expect(button(/Site plan/)).toBeVisible();
});

it("isolates colliding projects and tasks, late replies, restored filters and reused session IDs", async () => {
	const a = paired(), b = paired("Office");
	const app = render(a.view());
	fireEvent.click(button(/Atlas/));
	await a.respond("listSessions", { sessions: [task] });
	header("Search");
	fireEvent.change(screen.getByLabelText("Search tasks"), { target: { value: "Site" } });
	fireEvent.click(button(/Site plan/));
	app.rerender(b.view());
	fireEvent.click(button(/Atlas/));
	header("Search");
	expect(screen.getByLabelText("Search tasks")).toHaveValue("");
	await b.respond("listSessions", { sessions: [{ ...task, displayName: "Office plan" }] });
	fireEvent.click(button(/Office plan/));
	await b.respond("getSession", { session: { ...task, displayName: "Office plan" } });
	await b.respond("listTaskAgents", { agents: [] });
	await a.respond("getSession", { session: task });
	expect(screen.queryByText("Site plan")).toBeNull();
	more("Task details");
	expect(screen.queryByLabelText(/Reference/)).toBeNull();
	more("Copy task reference");
	expect(screen.getByLabelText(/Reference/)).toHaveValue("Office / https://example.invalid / same / same-1 / Details / " + instance(task));
	back();
	app.rerender(a.view());
	await a.respond("getSession", { session: { ...task, createdAt: "2026-02-01T00:00:00Z" } });
	expect(screen.getByText(/no longer available/)).toBeVisible();
	expect(a.saved()).not.toContain("Office");
	back();
	expect(screen.getByLabelText("Search tasks")).toBeVisible();
	expect(screen.getByLabelText("Search tasks")).toHaveValue("Site");
});

it("shows duplicate IDs, keeps unique IDs accessible and resets a scoped search", async () => {
	const home = paired();
	render(home.view());
	fireEvent.click(button(/Atlas/));
	await home.respond("listSessions", { sessions: [task, { ...task, id: "same-2" },
		{ ...task, id: "same-3", displayName: "Review zoning rules", taskLifecycle: "completed" }], nextCursor: "more" });
	for (const id of ["same-1", "same-2"]) {
		const row = button(new RegExp("Site plan.*" + id));
		expect(row.querySelector(".row-id")).toBeNull();
		expect(row).toHaveTextContent(id);
	}
	expect(button(/Review zoning rules.*same-3/).querySelector(".row-id")).toHaveTextContent("same-3");
	header(/^Choose view/);
	expect(screen.getByText("3+ matching tasks")).toBeVisible();
	fireEvent.click(button("Active"));
	expect(screen.getByRole("heading", { name: "Active" })).toBeVisible();
	expect(screen.queryByText("Review zoning rules")).toBeNull();
	header("Search");
	fireEvent.change(screen.getByLabelText("Search tasks"), { target: { value: "SAME-2" } });
	expect(screen.getAllByText("Site plan")).toHaveLength(1);
	expect(button(/Site plan.*same-2/)).toBeVisible();
	back();
	expect(button("Clear filters")).toHaveTextContent("Active · SAME-2");
	fireEvent.click(button("Clear filters"));
	expect(screen.getAllByText("Site plan")).toHaveLength(2);
	expect(button(/Review zoning rules/)).toHaveTextContent("Completed");
	expect(home.calls.filter(c => c.op === "listSessions")).toHaveLength(1);
	expect(home.calls.some(c => c.op === "getSession")).toBe(false);
	home.client.close();
});

it.each(["open", "draft"])("pairs the task state with its %s PR ahead of a merged PR", async state => {
	const home = paired();
	render(home.view());
	fireEvent.click(button(/Atlas/));
	const merged = { number: 41, state: "merged", review: "approved" };
	const live = { number: 42, state, review: "none", ci: "failing" };
	await home.respond("listSessions", { sessions: [
		{ ...task, displayStatus: "Fixing CI failures", prs: [merged, live] },
		{ ...task, id: "same-2", displayName: "Two live PRs", prs: [live, merged, { ...live, number: 43 }] },
	] });
	const row = button(/Site plan/);
	expect(row).toHaveTextContent("Fixing CI failures · PR #42");
	expect(row.querySelector(".merged")).toBeNull();
	expect(button(/Two live PRs/)).toHaveTextContent("2 live PRs");
	home.client.close();
});

it("distinguishes file and PR reviews from a PR waiting for CI", async () => {
	const { view, respond, client } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	const review = { ...task, displayStatus: "Awaiting review" };
	await respond("listSessions", { sessions: [
		{ ...review, outputType: "artifact", artifactFiles: [{ path: "plan.md", size: 42 }] },
		{ ...review, id: "change", displayName: "Update map", prs: [{ number: 42, state: "open", review: "none" }] },
		{ ...task, id: "checks", displayName: "Export map", status: "pr_open", kanbanColumn: "validating",
			displayStatus: "Waiting for CI", prs: [{ number: 43, state: "open", review: "none", ci: "pending" }] },
	] });
	const files = button(/Site plan.*Awaiting review/);
	expect(files.querySelector("svg.lucide-git-pull-request")).toBeNull();
	expect(files.querySelector("svg.lucide-file-text")).toHaveAttribute("aria-hidden", "true");
	expect(button(/Update map.*Awaiting review.*PR #42/).querySelector("svg.lucide-git-pull-request")).toHaveAttribute("aria-hidden", "true");
	const checks = button(/Export map.*Waiting for CI.*PR #43/);
	expect(checks.querySelector("svg.lucide-clock")).toHaveAttribute("aria-hidden", "true");
	expect(checks.querySelector(".review, .attention")).toBeNull();
	client.close();
});

it("keeps one heading and the same task button across a page boundary within a bucket", async () => {
	const { view, respond, client, calls } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	const taskCounts = { active: 3, onHold: 0, completed: 2 };
	const done = { ...task, taskLifecycle: "completed", prs: [{ state: "merged", number: 84, review: "approved" }] };
	const rows = [
		{ ...task, id: "a", displayName: "Mapping", hasActiveTaskAgent: true },
		{ ...task, id: "b", displayName: "Survey", status: "needs_input" },
		{ ...task, id: "c", displayName: "Deferred", status: "needs_input", queueRequestResolved: true },
		done,
	];
	await respond("listSessions", { sessions: rows, taskCounts, nextCursor: "rest" });
	const first = button(/Site plan.*Completed.*Merged #84/);
	expect(first).toHaveAttribute("data-anchor", instance(task));
	expect(first.querySelector("strong")).toHaveAttribute("title", task.displayName);
	expect(first.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(2);
	expect(first.querySelector("svg.merged")).toBeInTheDocument();
	expect(button(/Mapping.*Agent working/).querySelector(".working .chat-lattice")).toBeInTheDocument();
	expect(button(/Survey/).querySelector("svg.attention")).toBeInTheDocument();
	expect(button(/Deferred.*Queue item cancelled/).querySelector("svg.attention")).toBeNull();
	fireEvent.click(button("Load more"));
	await respond("listSessions", { sessions: [{ ...done, id: "d", displayName: "Other maps",
		prs: [...done.prs, { ...done.prs[0], number: 85 }] }], taskCounts });
	expect(screen.getAllByRole("heading", { level: 2 }).map(el => el.textContent)).toEqual(["Active 3", "Completed 2"]);
	expect(button(/Site plan/)).toBe(first);
	expect(first.nextElementSibling).toBe(button(/Other maps.*2 PRs/));
	expect(first.nextElementSibling?.querySelector(".merged")).toBeNull();
	expect(calls.filter(c => c.op === "listSessions").map(c => c.args.cursor)).toEqual(["", "rest"]);
	expect(calls.some(c => c.op === "getSession")).toBe(false);
	client.close();
});

it("drops a cached manual merge when the session refresh succeeds but Inbox fails", async () => {
	vi.useFakeTimers();
	const home = paired();
	home.inbox.manual = true;
	render(home.view());
	fireEvent.click(button(/Atlas/));
	const pr = { number: 34, state: "open", url: "https://example.invalid/pull/34", review: "approved" };
	await home.respond("getInbox", { hasMore: false, entries: [{
		kind: "merge", task: task.id, created: task.createdAt, agent: task.id, agentCreated: task.createdAt,
		title: task.displayName, project: task.projectId, ref: pr.url, prUrl: pr.url, number: pr.number,
	}] });
	await home.respond("listSessions", { sessions: [{ ...task, prs: [pr] }] });
	expect(button(/Site plan/)).toHaveTextContent("Manual merge · PR #34");
	home.client.invalidate();
	await act(() => vi.advanceTimersByTimeAsync(600));
	await home.respond("getInbox", {}, 503);
	await home.respond("listSessions", { sessions: [{ ...task, displayStatus: "Merged", prs: [{ ...pr, state: "merged" }] }] });
	expect(button(/Site plan/)).toHaveTextContent("Merged · PR #34");
	expect(button(/Site plan/)).not.toHaveTextContent("Manual merge");
	home.client.invalidate();
	await act(() => vi.advanceTimersByTimeAsync(600));
	expect(button(/Site plan/)).not.toHaveTextContent("Manual merge");
	home.client.close();
});

it("scopes a late queue alert to the host, project, creation and resolved revision", async () => {
	const first = paired(), next = paired("Office");
	first.inbox.manual = next.inbox.manual = true;
	const hook = renderHook(client => useInbox(client), { initialProps: first.client });
	const late = { project: "same", item: "q", created: "2026-01-01T00:00:00Z", title: "Queue", kind: "item", ref: "q", revision: 2 };
	const other = { ...late, project: "other" };
	const replacement = { ...late, created: "2026-02-01T00:00:00Z" };
	act(() => hook.result.current.observeQueue([{ projectId: late.project, id: late.item, createdAt: late.created,
		revision: 3, state: "completed", outcome: "cancelled" } as Summary]));
	await first.respond("getInbox", { hasMore: false, entries: [late, other, replacement] });
	expect(hook.result.current.currentRows).toEqual([other, replacement]);
	hook.rerender(next.client);
	await next.respond("getInbox", { hasMore: false, entries: [late] });
	expect(hook.result.current.currentRows).toEqual([late]);
	first.client.close();
	next.client.close();
});

it("keeps last-known Inbox rows out of Tasks while the replacement connection is loading", async () => {
	const first = paired(), next = paired();
	first.inbox.manual = next.inbox.manual = true;
	const hook = renderHook(client => useInbox(client), { initialProps: first.client });
	const entry = { project: "same", title: "Check queue", kind: "queue", ref: "queue" };
	await first.respond("getInbox", { hasMore: false, entries: [entry] });
	expect(hook.result.current.currentRows).toEqual([entry]);
	hook.rerender(next.client);
	expect(hook.result.current.value?.rows).toEqual([entry]);
	expect(hook.result.current.currentRows).toBeUndefined();
	expect(hook.result.current.stale).toBe(true);
	await next.respond("getInbox", { hasMore: false, entries: [] });
	expect(hook.result.current.currentRows).toEqual([]);
	first.client.close();
	next.client.close();
});

it("distinguishes empty, stale, removed and access-denied data and follows a rename by ID", async () => {
	vi.useFakeTimers();
	const { client, respond, view } = paired();
	const app = render(view([]));
	expect(screen.getByText(/No active projects/)).toBeVisible();
	app.rerender(view());
	fireEvent.click(button(/Atlas/));
	expect(screen.queryByText("Loading tasks…")).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(220));
	expect(screen.getByText("Loading tasks…")).toBeVisible();
	await respond("listSessions", { sessions: [] });
	expect(screen.getByText(/No tasks/)).toBeVisible();
	expect(app.container.querySelector(".task-bucket")).toBeNull();
	async function refresh() {
		client.invalidate();
		await act(() => vi.advanceTimersByTimeAsync(600));
	}
	await refresh();
	await respond("listSessions", { sessions: [task] });
	const active = screen.getByRole("heading", { name: "Active 1" });
	app.rerender(view([{ ...project, name: "New name" }]));
	expect(button("Menu")).toHaveAccessibleDescription(/New name/);
	await refresh();
	await respond("listSessions", {}, 500);
	expect(screen.getByRole("alert")).toHaveTextContent("Last synced");
	expect(active).toBeVisible();
	expect(button(/Site plan/)).toBeVisible();
	app.rerender(view(undefined, false));
	expect(screen.getByText(/Last known data/)).toBeVisible();
	expect(screen.queryByRole("button", { name: "More" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Reconnect" })).toBeNull();
	app.rerender(view());
	await respond("listSessions", {}, 403);
	expect(screen.getByRole("alert")).toHaveTextContent("Access denied");
	expect(screen.queryByText("Site plan")).toBeNull();
	app.rerender(view([]));
	expect(screen.getByText(/removed or archived/)).toBeVisible();
	expect(screen.getByLabelText(/Reference/)).toHaveValue("Home / https://example.invalid / same");
});

it("marks only Project orchestrator current after resolving it from Queue", async () => {
	const { respond, view } = paired();
	const lead = { ...task, kind: "orchestrator" };
	render(view());
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	await respond("getProjectWorkQueue", queue);
	menu("Project orchestrator");
	await respond("listSessions", { sessions: [lead] });
	await respond("getSession", { session: lead });
	expect(button(/^Choose view · Project orchestrator · Chat/)).toBeVisible();
	header("More");
	expect(screen.queryByRole("button", { name: /Rename/ })).toBeNull();
	back();
	header("Menu");
	const drawer = within(screen.getByRole("dialog", { name: "Menu" }));
	expect(drawer.getAllByRole("button", { current: "page" })).toHaveLength(1);
	expect(drawer.getByRole("button", { name: "Project orchestrator" })).toHaveAttribute("aria-current", "page");
	back();
	back();
	expect(button(/^Choose view · Work queue/)).toBeVisible();
});

it.each(["switch host", "lose continuity", "unpair", "revision", "reset"])(
	"never carries Stop orchestrator consent across a change (%s)", async change => {
		const home = paired(), office = paired("Office");
		home.client.reconciled(0);
		office.client.reconciled(0);
		const session = { ...task, kind: "orchestrator", agentRevision: "a".repeat(64) };
		const app = render(home.view());
		fireEvent.click(button(/Atlas/));
		menu("Project orchestrator");
		await home.respond("listSessions", { sessions: [session] });
		await home.respond("getSession", { session });
		header("More");
		const verify = async (current = session) => {
			await home.respond("getSession", { session: current });
			await home.respond("listSessions", { sessions: [current] });
			await home.respond("listProjects", { projects: [project] });
			await home.respond("getSessionConversation", { sessionId: session.id, mode: "chat", conversationId: "chat",
				controller: "ready", turns: [], messages: [], activities: [] });
		};
		await verify();
		fireEvent.click(button("Stop orchestrator"));
		const dialog = screen.getByRole("dialog", { name: "Stop orchestrator?" });
		expect(dialog).toHaveTextContent("Stop only the orchestrator for Atlas.");
		expect(dialog).toHaveTextContent("Task agents and reviewers will keep running.");
		if (change === "switch host") app.rerender(office.view());
		else if (change === "lose continuity") act(() => home.client.loseContinuity());
		else if (change === "unpair") app.rerender(home.view(undefined, false));
		else {
			await act(async () => fireEvent.click(button("Stop orchestrator")));
			await verify(change === "revision" ? { ...session, agentRevision: "b".repeat(64) } : { ...session, id: "new" });
		}
		expect(dialog).not.toBeInTheDocument();
		expect([...home.calls, ...office.calls].every(c => /^(get|list)/.test(c.op))).toBe(true);
	});

it.each(["same Chat", "different instance", "Details"])("returns through the right history after two orchestrator lookups from %s", async previous => {
	const { respond, view, calls } = paired();
	const lead = { ...task, kind: "orchestrator" as const };
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task] });
	async function openLead(row: Session) {
		menu("Project orchestrator");
		await respond("listSessions", { sessions: [row] });
		await respond("getSession", { session: row });
		expect(button(/^Choose view · Project orchestrator · Chat/)).toBeVisible();
	}
	await openLead(lead);
	if (previous === "Details") choose("Details");
	await openLead(previous === "different instance" ? { ...lead, createdAt: "2026-02-01T00:00:00Z" } : lead);
	expect(calls.filter(c => c.op === "listSessions" && c.args.kind === "orchestrator")).toHaveLength(2);
	back();
	if (previous !== "same Chat") {
		await respond("getSession", { session: lead });
		if (previous === "different instance") expect(button(/^Choose view · Project orchestrator · Chat/)).toBeVisible();
		else {
			fireEvent.click(screen.getByText("Technical details"));
			expect(screen.getByText("Interface")).toBeVisible();
			back();
			await respond("getSession", { session: lead });
		}
		back();
	}
	expect(button(/Site plan/)).toBeVisible();
});

const chat: Session = { ...task, projectId: undefined, taskType: "implementation", displayName: "Hi" };

it.each(["Tasks", "General Chat"])("opens every row of oversized legacy %s pages and keeps the loaded list usable", async name => {
	const { view, respond, transfer, calls, client } = paired();
	const general = name === "General Chat";
	const artifactFiles = Array.from({ length: 1380 }, (_, i) => ({
		id: "file-" + i, name: "survey.html", path: "reports/" + i + "/survey.html", kind: "html", registered: true,
		sha256: "a".repeat(64), size: i, updatedAt: task.updatedAt, rawUrl: "https://example.invalid/" + "route/".repeat(36) + i,
	}));
	const first = { ...(general ? chat : task), id: "lead", displayName: "Morning", artifactFiles };
	const second = { ...first, id: "later", displayName: "Evening", taskLifecycle: "completed" };
	render(view(general ? [] : [project]));
	fireEvent.click(button(general ? "General Chat" : /Atlas/));
	if (!general) await respond("listTaskGroups", { groups: [] });
	const cursors = () => calls.filter(c => c.op === "listSessions").map(c => c.args.cursor);
	if (general) {
		// The first chat may be beyond the usual five-page sparse-filter lookahead.
		for (let i = 0; i < 6; i++) {
			await transfer("listSessions", { sessions: [{ ...task, artifactFiles }], nextCursor: "skip" + i })();
			expect(screen.queryByText("Start a conversation")).toBeNull();
		}
	}
	const finish = transfer("listSessions", { sessions: [first], nextCursor: "rest",
		taskCounts: { active: 1, onHold: 0, completed: 1 } });
	expect(screen.queryByText("Morning")).toBeNull();
	await finish();
	expect(screen.getByRole("heading", { name: general ? "Active 1+" : "Active 1" })).toBeVisible();
	const row = button(/^Morning/);
	fireEvent.click(button("Load more"));
	const later = transfer("listSessions", { sessions: [first, second] });
	expect(row).toBeEnabled();
	expect(button("Load more")).toBeDisabled();
	fireEvent.click(row);
	await later();
	for (const lead of [first, second]) {
		if (lead === second) fireEvent.click(button(/^Evening/));
		expect(calls.findLast(c => c.op === "getSession")?.args.sessionId).toBe(lead.id);
		await transfer("getSession", { session: lead })();
		await respond("listTaskAgents", { agents: [] });
		expect(screen.getByRole("heading", { name: lead.displayName, level: 1 })).toBeVisible();
		if (general) expect(button(new RegExp("^Choose view · " + lead.displayName + " · Chat"))).toBeVisible();
		else expect(button("Open Chat view")).toHaveAttribute("aria-current", "page");
		back();
		expect(button(new RegExp("^" + lead.displayName))).toHaveFocus();
	}
	expect(button(/^Morning/)).toBe(row);
	expect(screen.queryByText("Load more")).toBeNull();
	expect(document.querySelectorAll(".task-row")).toHaveLength(2);
	expect(screen.getByRole("heading", { name: "Completed 1" })).toBeVisible();
	expect(cursors()).toEqual(general ? ["", "skip0", "skip1", "skip2", "skip3", "skip4", "skip5", "rest"] : ["", "rest"]);
	expect(screen.queryByText("Retry")).toBeNull();
	choose("Archived");
	await transfer("listSessions", { sessions: [{ ...first, displayName: "Archived survey", isTerminated: true }] })();
	expect(button(/^Archived survey/)).toBeVisible();
	expect(cursors().at(-1)).toBe("");
	client.close();
});

it("waits a full interval after a slow legacy General Chat scan but still follows live changes", async () => {
	vi.useFakeTimers();
	const reads: { id: string; args: { cursor: string } }[] = [];
	const scope = { handle: "Lab", generation: "1" };
	let stream: string;
	function send(id: string, reply: object) {
		port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ v: 1, ...scope, id, ...reply }) }));
	}
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const request = JSON.parse(raw);
		if (request.op === "events") stream = request.id;
		if (request.op === "listSessions") reads.push(request);
		if (request.op === "listProjects") queueMicrotask(() => send(request.id, { status: 200, body: { projects: [project] } }));
	} };
	const lost = vi.fn();
	const client = foreground(port, scope, vi.fn(), lost);
	send(stream!, { event: { type: "cursor", seq: "0" } });
	await vi.advanceTimersByTimeAsync(500);
	const hook = renderHook(() => useLive(client, "", "current", (api, signal) => sessions(api, signal, "", false, 1)));
	async function advance(ms: number) {
		send(stream, { event: { type: "heartbeat" } });
		await act(() => vi.advanceTimersByTimeAsync(ms));
	}
	async function page(rows: Session[], nextCursor = "") {
		await act(async () => send(reads.at(-1)!.id, { status: 200, body: { sessions: rows, nextCursor } }));
	}
	// Four distinct project-only pages take 100s, crossing the 90s foreground tick.
	for (const cursor of ["a", "b", "c", ""]) {
		await advance(25000);
		await page([task], cursor);
	}
	expect(hook.result.current.value?.rows).toEqual([]);
	for (let i = 0; i < 3; i++) await advance(30000);
	expect(reads.map(read => read.args.cursor)).toEqual(["", "a", "b", "c"]);
	await advance(600);
	expect(reads).toHaveLength(5);
	expect(reads[4].args.cursor).toBe("");
	await page([task], "deep");
	expect(reads.at(-1)?.args.cursor).toBe("deep");
	send(stream!, { event: { type: "session_updated", projectId: "", sessionId: chat.id, seq: "1" } });
	await page([chat]);
	expect(hook.result.current.value?.rows).toEqual([chat]);
	await advance(600);
	expect(reads).toHaveLength(7);
	expect(reads.at(-1)?.args.cursor).toBe("");
	expect(lost).not.toHaveBeenCalled();
	hook.unmount();
	client.close();
	expect(vi.getTimerCount()).toBe(0);
});

it("rejects a looping legacy chat cursor without publishing a partial count or retrying", async () => {
	const { view, respond, calls, client } = paired();
	render(view([]));
	fireEvent.click(button("General Chat"));
	for (const nextCursor of ["a", "b", "a"]) await respond("listSessions", { sessions: [task], nextCursor });
	expect(screen.getByRole("alert")).toHaveTextContent("invalid data");
	expect(screen.queryByText("Start a conversation")).toBeNull();
	expect(calls.filter(c => c.op === "listSessions")).toHaveLength(3);
	client.close();
});

it("opens one standalone chat from the whole row and keeps its read state on Back", async () => {
	const { view, respond, client, calls } = paired();
	render(view([]));
	fireEvent.click(button("General Chat"));
	const hi = { ...chat, updatedAt: "2099-01-01T00:00:00Z" };
	await respond("listSessions", { sessions: [task, hi, ...[
		{ taskParentId: chat.id }, { mode: "tui" }, { kind: "orchestrator" }, { kind: "other" }, { isTerminated: true },
	].map((patch, i) => ({ ...hi, id: "skip-" + i, ...patch }))] });
	expect(calls.find(c => c.op === "listSessions")?.args).toEqual({ project: "", active: true, kind: "worker", limit: 40, cursor: "" });
	expect(screen.getByRole("heading", { name: "Active 1" })).toBeVisible();
	expect(screen.getByRole("region", { name: "General Chat" })).toBeVisible();
	header(/^Choose view/);
	expect(screen.getByText("1 matching chat")).toBeVisible();
	expect(screen.getByRole("group", { name: "Chat status" })).toBeVisible();
	expect(screen.queryByLabelText("Task type")).toBeNull();
	back();
	const row = button(/^Hi.*Idle.*Unread/);
	expect(row.querySelectorAll('svg[aria-hidden="true"]')).toHaveLength(2);
	expect(row).not.toHaveTextContent(/Implementation|PR #/);
	expect(calls.some(c => /listTaskGroups|getProjectWorkQueue|getSession/.test(c.op))).toBe(false);
	fireEvent.click(row);
	await respond("getSession", { session: hi });
	await respond("listTaskAgents", { agents: [] });
	expect(button(/^Choose view · Hi · Chat/)).toBeVisible();
	back();
	expect(button(/^Hi.*Idle/)).toBe(row);
	expect(row).toHaveFocus();
	expect(screen.queryByLabelText("Unread")).toBeNull();
	client.close();
});

it("coalesces partial chat pages, keeps duplicate IDs, and joins only current open requests", async () => {
	const home = paired();
	home.inbox.manual = true;
	render(home.view([]));
	fireEvent.click(button("General Chat"));
	const duplicate = "Compare the two mountain routes and identify every crossing after heavy rain";
	const waiting = { ...chat, status: "needs_input", activity: { state: "waiting_input" } };
	const completed = { ...waiting, id: "done", displayName: duplicate, taskLifecycle: "completed",
		prs: [{ number: 42, state: "merged", review: "approved" }] };
	const request = { kind: "user_input", chat: true, project: "", task: "ask", agent: "ask", ref: "message",
		title: "Question", created: chat.createdAt, agentCreated: chat.createdAt };
	await home.respond("getInbox", { hasMore: false, entries: [request,
		{ ...request, agent: "done", task: "done" }, { ...request, agent: "old", task: "old", kind: "blocked" },
		{ ...request, agent: chat.id, task: chat.id, project: "same" }] });
	const headings = () => screen.getAllByRole("heading", { level: 2 }).map(el => el.textContent);
	await home.respond("listSessions", { sessions: [completed, chat, { ...waiting, id: "held", displayName: "Later", taskLifecycle: "on_hold" }],
		taskCounts: { active: 99, onHold: 9, completed: 10 }, nextCursor: "rest" });
	expect(headings()).toEqual(["Active 1+", "On hold 1+", "Completed 1+"]);
	const done = button(/Compare.*Completed/);
	header(/^Choose view/);
	expect(screen.getByText("3+ matching chats")).toBeVisible();
	back();
	fireEvent.click(button("Load more"));
	await home.respond("listSessions", { sessions: [completed, { ...chat, id: "other", displayName: duplicate, taskLifecycle: "completed" },
		{ ...chat, id: "busy", displayName: "Mapping", status: "working", displayStatus: "Working" },
		{ ...waiting, id: "old", displayName: "Dropped", queueRequestResolved: true },
		{ ...chat, id: "ask", displayName: "Question" }] });
	expect(headings()).toEqual(["Active 4", "On hold 1", "Completed 2"]);
	const list = screen.getByRole("region", { name: "Chat list" });
	expect([...list.querySelectorAll("strong")].map(el => el.textContent)).toEqual(["Question", "Mapping", "Hi", "Dropped", "Later", duplicate, duplicate]);
	expect(list).not.toHaveTextContent(/Implementation|PR #|Merged|Queue/);
	expect(button(/Compare.*done/)).toBe(done);
	expect(done.nextElementSibling).toBe(button(/Compare.*other/));
	expect(done.querySelector(".row-id")).toBeNull();
	choose("Needs you");
	expect(button(/Question.*Answer question/)).toHaveAttribute("data-destination", expect.stringContaining("message"));
	expect(document.querySelectorAll(".task-row")).toHaveLength(1);
	choose("Archived");
	await home.respond("listSessions", { sessions: [{ ...waiting, id: "gone", isTerminated: true }, completed] });
	expect(button(/Hi.*Archived/)).toBeVisible();
	expect(home.calls.filter(c => c.op === "listSessions").map(c => [c.args.active, c.args.cursor]))
		.toEqual([[true, ""], [true, "rest"], [false, ""]]);
	expect(home.calls.some(c => /listTaskGroups|getProjectWorkQueue/.test(c.op))).toBe(false);
	home.client.close();
});

it("keeps creation, search, attention and refresh failures scoped to chats", async () => {
	const { view, respond, calls, client } = paired();
	render(view([]));
	fireEvent.click(button("General Chat"));
	await respond("listSessions", { sessions: [] });
	expect(screen.getByText("Start a conversation")).toBeVisible();
	choose("Needs you");
	expect(screen.getByText("No chats need your attention.")).toBeVisible();
	fireEvent.click(button("All chats"));
	header("Search");
	fireEvent.change(screen.getByLabelText("Search chats"), { target: { value: "idea" } });
	expect(screen.getByText("No matching chats.")).toBeVisible();
	back();
	fireEvent.click(button("Clear filters"));
	pull("chats");
	await waitFor(() => expect(calls.filter(c => c.op === "listSessions")).toHaveLength(2));
	await respond("listSessions", {}, 503);
	expect(screen.getByRole("alert")).toHaveTextContent("Couldn’t load chats.");
	expect(screen.queryByText("Start a conversation")).toBeNull();
	client.close();
});

it("opens the orchestrator from the drawer and returns through a standalone conversation to the original project", async () => {
	const { respond, view, calls } = paired();
	const lead = { ...task, kind: "orchestrator" };
	const general = { ...task, projectId: undefined, displayName: "Ideas" };
	render(view());
	fireEvent.click(button(/Atlas/));
	menu("Project orchestrator");
	expect(calls.at(-1)?.args.kind).toBe("orchestrator");
	await respond("listSessions", { sessions: [lead] });

	await respond("getSession", { session: lead });
	expect(button(/^Choose view · Project orchestrator · Chat/)).toBeVisible();
	choose("Details");
	expect(screen.getByRole("heading", { name: "Orchestrator" })).toBeVisible();
	expect(screen.queryByText("Task spend")).toBeNull();
	fireEvent.click(button("Technical details"));
	expect(screen.getByText("Interface")).toBeVisible();
	header(/^Choose view/);
	expect(screen.queryByRole("button", { name: "Run" })).toBeNull();
	back();
	back();
	back();
	menu("General Chat");
	await respond("listSessions", { sessions: [task, general, { ...general, id: "tui", mode: "tui", displayName: "Terminal" }] });
	expect(screen.queryByText("Site plan")).toBeNull();
	expect(screen.queryByText("Terminal")).toBeNull();
	fireEvent.click(button(/Ideas/));
	await respond("getSession", { session: general });
	await respond("listTaskAgents", { agents: [] });
	choose("Details");
	fireEvent.click(button("Technical details"));
	expect(screen.getByText("Interface")).toBeVisible();
	back();
	back();
	back();
	expect(screen.getByRole("heading", { name: "Tasks" })).toBeVisible();
	expect(button("Menu")).toHaveAccessibleDescription(/Atlas/);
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
	await respond("getSessionConversation", { sessionId: "child", mode: "chat", conversationId: "child-chat", controller: "ready",
		turns: [], activities: [], messages: [{ kind: "message", id: "msg-5", text: "Findings", role: "assistant" }] });
	expect(screen.getByRole("heading", { name: "Researcher" })).toBeVisible();
	header("More");
	expect(screen.queryByRole("button", { name: /Rename/ })).toBeNull();
	back();
	expect(screen.getByText("Findings").closest("article")).toHaveAttribute("data-anchor", "msg-5");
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

it.each([
	["chat", task, "Chat"],
	["completed", { ...task, taskLifecycle: "completed" }, "Chat"],
	["archived", { ...task, isTerminated: true }, "Chat"],
	["locked", { ...task, taskAgentLocked: true }, "Chat"],
	["terminal history", { ...task, mode: "tui", isTerminated: true }, "Details"],
] as const)("opens %s in %s", (_, row, tab) => {
	expect(taskRoute(row)).toMatchObject({ tab, agent: task.id, instance: instance(task) });
});

it("opens completed merges on Overview without overriding a decision or delivery", () => {
	const lead = { ...task, taskLifecycle: "completed", prs: [{ number: 34, url: "https://example.invalid/pull/34", state: "merged" }] } as Session;
	expect(listRoute(lead, false, false).tab).toBe("Overview");
	expect(listRoute(lead, true, false).tab).toBe("Run");
	expect(listRoute(lead, false, true).tab).toBe("Results");
	expect(listRoute({ ...lead, isTerminated: true }, false, false).tab).toBe("Chat");
});

it.each([
	[true, true, "Run"], [true, false, "Run"], [false, true, "Results"], [false, false, "Chat"],
] as const)("routes decision=%s delivery=%s to %s", (decision, delivered, tab) => {
	expect(listRoute(task, decision, delivered).tab).toBe(tab);
});

it.each([
	[{ turnId: "assigned" }, "Chat"], [{ messageId: "input" }, "Chat"],
	[{ tab: "Details" }, "Details"], [{ runId: "run", stepId: "step", version: "v2" }, "Run"],
	[{ runId: "run", stepId: "gate", evidence: "digest", gateRevision: 8 }, "Run"],
	[{ result: { id: "delivery", revision: 7 } }, "Results"],
	[{ pr: { number: 8, url: "https://example.invalid/pull/8", checks: true } }, "Changes"],
] as const)("preserves %j ahead of defaults", (pin, tab) => {
	const route = taskRoute(task, pin);
	expect(route).toMatchObject({ ...pin, tab });
	expect(supportsTarget(route, task)).toBe(true);
});

it.each([
	{ agentInstance: undefined }, { agentInstance: instance({ ...child, createdAt: "earlier" }) },
	{ instance: "" }, { instance: instance(second) },
])("refuses missing or replaced task/child instances %j", async patch => {
	const { host, port, client, respond, calls } = paired();
	const target: Task = { ...taskRoute(task, { turnId: "assigned" }, child), ...patch };
	expect(taskRoute(task, {}, child)).toMatchObject({ tab: "Chat", agent: child.id, agentInstance: instance(child) });
	render(<Workspace handle={host.handle} port={port}><Destination project="same" target={target}
		nav={{ route: { page: "Inbox", detail: target } } as Navigation} host={host} client={client} manage={vi.fn()} /></Workspace>);
	if (calls.some(c => c.op === "getSession")) await respond("getSession", { session: task });
	if (calls.some(c => c.op === "listTaskAgents")) await respond("listTaskAgents", { agents: [child] });
	expect(await screen.findByText(/no longer available/)).toBeVisible();
	expect(screen.getByLabelText<HTMLTextAreaElement>(/Reference/).value).toContain("assigned");
	expect(calls.some(c => c.op === "getSessionConversation")).toBe(false);
});

it.each([
	{ tab: "Chat", version: "v3" }, { tab: "Run", turnId: "t" }, { tab: "Run", evidence: "digest" },
	{ tab: "Details", messageId: "m" }, { tab: "Chat", result: { id: "r", revision: 4 } },
] as const)("does not discard changed target %j", pin => {
	expect(supportsTarget(taskRoute(task, pin), task)).toBe(false);
});

it("separates PR states and task and group limits, keeping stop instructions outside technical details", async () => {
	const { respond, view, calls, client } = paired();
	const lead = { ...task, taskLifecycle: "open", taskGroupId: "parks-group-123456789", workflowRef: "survey@3",
		branch: "feature/" + "crossing".repeat(20), model: "atlas", prs: [
			{ number: 21, state: "merged", review: "approved", ci: "passing" },
			{ number: 22, state: "open", review: "changes_requested", ci: "failing" },
			{ number: 23, state: "draft", review: "review_required", ci: "pending" },
		] };
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [lead] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: lead });
	await respond("listTaskAgents", { agents: [] });
	more("Task details");
	await respond("getSession", { session: lead });
	await respond("getTaskWorkflow", { task: { taskId: lead.id, lifecycle: "open", epoch: 1, revision: 2 } });
	await respond("getTaskCostLimit", { taskId: lead.id, revision: 2, reportedCostUsd: 0, maxCostUsd: 0,
		reached: false, stopPending: true, groupReached: true });
	await respond("listTaskGroups", { groups: [{ id: lead.taskGroupId, projectId: project.id, name: "Parks" }] });
	await respond("listTaskGroupCosts", { projectId: project.id, groups: [{ groupId: lead.taskGroupId, reached: true,
		reportedCostUsd: 10.123, maxCostUsd: 10, reportingTaskCount: 2, taskCount: 3, pendingStops: 2, resumeRequired: true }] });
	const pane = screen.getByRole("region", { name: "Task details" });
	const facts = within(pane);
	expect(facts.getAllByRole("term").map(term => term.textContent)).toEqual(["Status", "Agent", "Workflow", "Branch",
		"Pull request", "Pull request", "Pull request", "Updated", "Task spend", "Cost limit", "Group spend", "Cost limit"]);
	expect(facts.getByText(lead.branch)).toBeVisible();
	expect(facts.getByText("#21 · Merged")).toHaveClass("merged");
	expect(facts.getByText("Passing")).toHaveClass("ci-passing");
	expect(pane).toHaveTextContent("#21 · Merged · Approved · Passing");
	expect(pane).toHaveTextContent("#22 · Open · Changes requested · Failing");
	expect(pane).toHaveTextContent("#23 · Draft · Review required · Pending");
	expect(facts.getAllByText("$0.00 USD")).toHaveLength(2);
	expect(facts.getByText("Group · Parks")).toBeVisible();
	expect(facts.getByText("$10.123 USD")).toBeVisible();
	expect(facts.getByRole("progressbar", { name: "Parks budget used" })).toHaveValue(10);
	fireEvent.click(button("Technical details"));
	expect(facts.getByText(lead.taskGroupId)).toBeVisible();
	fireEvent.click(button("Technical details"));
	expect(facts.getByText(lead.taskGroupId)).not.toBeVisible();
	expect(facts.getByText(/2 of 3 tasks reporting · 2 stops pending · Group release required on Desktop/)).toBeVisible();
	expect(facts.getByText(/Group budget stop · Review limits on Desktop/)).toBeVisible();
	expect(facts.getByText(/Wait for the host to confirm/)).toBeVisible();
	header("More");
	expect(screen.queryByText("Put on hold")).toBeNull();
	expect(calls.some(c => c.op === "applyTaskCommand")).toBe(false);
	client.close();
});

async function openAgent() {
	const { respond, view } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task, second] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [child] });
	more("Task details");
	expect(button("Technical details")).toHaveAttribute("aria-expanded", "false");
	expect(screen.queryByRole("button", { name: /Research agent/ })).toBeNull();
	fireEvent.click(button("Technical details"));
	fireEvent.click(button(/Research agent/));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [child] });
	expect(screen.getByRole("heading", { name: "Research agent" })).toBeVisible();
	return respond;
}

it("opens terminal history with Desktop guidance and no chat or automatic reference field", async () => {
	const { view, respond, calls } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	const terminal = { ...task, mode: "tui" };
	await respond("listSessions", { sessions: [terminal] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: terminal });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByText(/Use Desktop to interact/)).toBeVisible();
	expect(screen.queryByLabelText(/Reference/)).toBeNull();
	expect(button("Open Overview view")).toHaveAttribute("aria-current", "page");
	expect(screen.queryByRole("button", { name: "Open Chat view" })).toBeNull();
	expect(calls.some(c => c.op === "getSessionConversation")).toBe(false);
});

it.each([task, second])("returns directly to the selected row after switching from an agent to $id and folding", async selected => {
	const width = window.innerWidth;
	try {
		window.innerWidth = 920;
		const respond = await openAgent();
		more("Show list");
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
	const chat = { sessionId: child.id, controller: "ready", mode: "chat", conversationId: "one", activities: [], messages: [], turns: [] };
	await respond("getSessionConversation", chat);
	pull("conversation");
	await respond("getSessionConversation", chat);
	await respond("getSession", { session: task });
	await respond("listTaskAgents", {}, 500);
	expect(screen.getByRole("heading", { name: "Research agent" })).toBeVisible();
	expect(screen.getByRole("alert")).toHaveTextContent("Last synced");
	pull("conversation");
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByText(/no longer available/)).toBeVisible();
	back();
	await respond("getSession", { session: task });
	await respond("listTaskAgents", {}, 500);
	expect(screen.getByRole("heading", { name: "Site plan" })).toBeVisible();
	expect(screen.getByText("Task agents unavailable.")).toBeVisible();
});

const draft = { projectId: "same", id: "brief", revision: 7, laneId: "lane", createdAt: "start",
	title: "Plan", prompt: "Original", draft: true, state: "pending", settings: { mode: "chat", autoReview: false,
		taskAgents: [], reviewer: { harness: "codex" }, lead: { agent: "codex", agentConfig: { model: "test", permissions: "auto" } } } };

const queue = { queue: { projectId: project.id, running: false, revision: 1 }, lanes: [{ projectId: project.id, id: "lane", name: "Main lane", paused: false, maxConcurrency: 2 }], items: [] };

it("restores a legacy task and appearance stack without an extra Back or a lost recipient", () => {
	const child = { ...task, id: "child", taskParentId: task.id };
	const chat = taskRoute(task, { messageId: "pinned" }, child);
	const details = taskRoute(task, { tab: "Details" }, child);
	const stack = JSON.parse(JSON.stringify([
		{ page: "Tasks", sourceAnchor: "selected" },
		{ page: "Tasks", detail: chat },
		{ page: "Tasks", detail: { ...details, tab: "Summary" } },
		{ page: "Tasks", detail: details },
		{ page: "Tasks", detail: { kind: "settings", page: "appearance" } },
	])) as Route[];
	expect(restoreRoutes(stack)).toEqual([
		stack[0], stack[1], stack[3], { page: "Tasks", detail: { kind: "settings", page: "preferences" } },
	]);
});

it("requires a single queue owner from the same project and task lifetime", () => {
	const owner = { ...draft, draft: false, state: "in_progress", leadSessionId: task.id, createdAt: task.createdAt };
	const find = (...items: object[]) => owningItem({ ...queue, items } as Parameters<typeof owningItem>[0], task);
	expect(find(owner)).toBe(owner);
	expect(find(owner, { ...owner, id: "other" })).toBeUndefined();
	for (const patch of [
		{ projectId: "wrong" }, { draft: true }, { leadSessionId: "", raisedByAgent: { sessionId: task.id } },
		{ completedAt: "2025-01-01T00:00:00Z" }, { createdAt: "2026-01-02T00:00:00Z" }, { createdAt: "invalid" },
	]) expect(find({ ...owner, ...patch })).toBeUndefined();
});

it.each([true, false])("resolves a queue link first from Chat and checks the session instance again (replaced %s)", async replaced => {
	const { view, client, respond, calls } = paired();
	client.reconciled(0);
	render(view());
	fireEvent.click(button(/Atlas/));
	const lead = { ...task, queueOwned: true };
	const owner = { ...draft, draft: false, state: "in_progress", leadSessionId: lead.id, createdAt: lead.createdAt };
	const read = () => respond("getProjectWorkQueue", { ...queue, items: [owner] });
	await respond("listSessions", { sessions: [lead] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: lead });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByRole("heading", { name: "Site plan", level: 1 })).toBeVisible();
	expect(button("Open Chat view")).toHaveAttribute("aria-current", "page");
	await respond("getSessionConversation", { sessionId: lead.id, mode: "chat", conversationId: "initial", controller: "ready",
		messages: [], turns: [], activities: [], settings: {}, hasMoreBefore: false });
	expect(calls.some(c => c.op === "getProjectWorkQueue")).toBe(false);
	fireEvent.click(button("More"));
	await respond("getTaskWorkflow", {}, 404);
	await respond("getTaskCostLimit", {}, 404);
	await waitFor(() => expect(calls.filter(c => c.op === "getProjectWorkQueue")).toHaveLength(1));
	await read();
	fireEvent.click(button(/^View queue item/));
	await waitFor(() => expect(calls.filter(c => c.op === "getProjectWorkQueue")).toHaveLength(2));
	await read();
	await respond("getSession", { session: replaced ? { ...lead, createdAt: "2026-03-01T00:00:00Z" } : lead });
	if (replaced) {
		expect(await screen.findByText(/linked work item changed/)).toBeVisible();
		expect(calls.some(c => c.op === "getWorkQueueItem")).toBe(false);
	} else {
		await respond("listTaskAgents", { agents: [] });
		await waitFor(() => expect(calls.find(c => c.op === "getWorkQueueItem")?.args.itemId).toBe(owner.id));
	}
});

async function openQueue(initial = "") {
	const api = paired("Home", true, initial);
	api.client.reconciled(0);
	const app = render(api.view());
	if (initial) {
		await screen.findByText("Brief not saved");
		fireEvent.click(button("Keep editing"));
	}
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	await api.respond("getProjectWorkQueue", { ...queue, defaults: draft.settings });
	fireEvent.click(button("Work item"));
	await waitFor(() => expect(button("Attach files")).toBeEnabled());
	return { ...api, app };
}

it("requires a queue snapshot to resume a phone draft offline", async () => {
	const { app, view, calls } = await openQueue();
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Draft on this phone" } });
	await act(async () => back());
	app.rerender(view(undefined, false));
	fireEvent.click(button(/Continue phone draft/));
	expect(screen.getByLabelText("Brief")).toHaveValue("Draft on this phone");
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Edited offline" } });
	await act(async () => back());
	expect(JSON.stringify(phone.get("Home"))).toContain("Edited offline");

	app.unmount();
	render(view(undefined, false));
	expect(await screen.findByText(/Reconnect to load the work queue/)).toBeVisible();
	expect(button(/Continue phone draft/)).toBeDisabled();
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("cancels a delayed Back when the empty editor gains a brief", async () => {
	let release!: () => void;
	delayed.set("Home", new Promise(resolve => { release = resolve; }));
	const { calls } = await openQueue();
	back();
	await act(async () => { fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Typed after Back" } }); });
	await act(async () => { delayed.delete("Home"); release(); });
	expect(screen.getByLabelText("Brief")).toHaveValue("Typed after Back");
	await act(async () => back());
	fireEvent.click(button("Work item"));
	expect(screen.getByLabelText("Brief")).toHaveValue("Typed after Back");
	expect(JSON.stringify(phone.get("Home"))).toContain("Typed after Back");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("copies and retries a second brief after a failed legacy migration", async () => {
	full.add("Home");
	const { calls, saved } = await openQueue(legacyEdit());
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Second brief" } });
	await act(async () => back());
	fireEvent.click(button("Select unsaved brief"));
	const copies = screen.getAllByLabelText("Unsaved text").map(el => (el as HTMLTextAreaElement).value);
	expect(copies).toContain("Earlier phone notes");
	expect(copies).toContain("Second brief");
	expect(saved()).toBe(legacyEdit());
	back();
	full.delete("Home");
	fireEvent.click(button("Retry save"));
	await waitFor(() => expect(screen.queryByText("Brief not saved")).toBeNull());
	expect(JSON.stringify(phone.get("Home"))).toContain("Earlier phone notes");
	expect(JSON.stringify(phone.get("Home"))).toContain("Second brief");
	expect(screen.getByLabelText("Brief")).toHaveValue("Second brief");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

function queueRow(title: RegExp, revision: number) {
	const row = button(title);
	expect(row).toHaveAttribute("data-revision", String(revision));
	return row;
}

async function editQueue(item = draft, { workersRequestReview = false } = {}) {
	const api = paired("Home", true);
	api.launch.workersRequestReview = workersRequestReview;
	api.client.reconciled(0);
	const app = render(api.view());
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	await api.respond("getProjectWorkQueue", { ...queue, items: [item] });
	fireEvent.click(queueRow(/Plan/, 7));
	await api.respond("getWorkQueueItem", { item });
	more("Edit work item");
	await waitFor(() => expect(button("Attach files")).toBeEnabled());
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Local edits" } });
	return { ...api, app };
}

function attach() {
	const file = { id: "one", name: "plan.md", mimeType: "text/markdown", bytes: 12 };
	const port: import("./bridge").NativePort = { onmessage: null, postMessage: vi.fn((raw: string) => {
		const msg = JSON.parse(raw);
		if (msg.op === "remove") return;
		const result = msg.op === "pick" ? [file] : file;
		port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, result }) }));
	}) };
	window.aoDocuments = port;
	fireEvent.click(button("Attach files"));
	return port;
}
afterEach(() => { delete window.aoDocuments; });

function legacyEdit(files: object[] = []) {
	const instance = JSON.stringify([draft.id, draft.createdAt]);
	const field = (key: string) => JSON.stringify([project.id, instance, draft.id, "queue/edit", "7", key]);
	return JSON.stringify({ v: 1, handle: "Home", entries: [
		[JSON.stringify([project.id, null, null, "queue-edit", null, "edits"]), [{ item: draft.id, instance, revision: "7" }]],
		[field("draft"), { text: "Earlier phone notes", start: 0, end: 0, direction: "none", top: 0 }],
		[field("title"), draft.title], [field("files"), files],
	] });
}

it("keeps a FileComposer text edit and its pointer across Back after upgrade", async () => {
	const { view, respond, calls } = paired("Home", true, legacyEdit());
	render(view());
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	await respond("getProjectWorkQueue", { ...queue, items: [draft] });
	fireEvent.click(queueRow(/Plan/, 7));
	await respond("getWorkQueueItem", { item: draft });
	for (let i = 0; i < 2; i++) {
		more("Continue phone edits");
		await waitFor(() => expect(button("Attach files")).toBeEnabled());
		expect(screen.getByLabelText("Brief")).toHaveValue("Earlier phone notes");
		back();
		await respond("getWorkQueueItem", { item: draft });
	}
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it.each(["deleted", "tui"])("recovers a %s legacy edit read-only and discards only on confirmation", async mode => {
	const selected = { id: "one", name: "plan.md", mimeType: "text/markdown", bytes: 12 };
	const remote = { path: "attachment-host", name: "host.md", mimeType: "text/markdown", bytes: 82 };
	const { view, respond, calls, saved } = paired("Home", true, legacyEdit([selected, remote]));
	const scope = { kind: "queue", project: project.id, owner: draft.id, instance: JSON.stringify([draft.id, draft.createdAt]),
		version: "7", draft: "edit" };
	const postMessage = vi.fn<(raw: string) => void>();
	window.aoDocuments = { onmessage: null, postMessage };
	render(view());
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	const live = { ...draft, settings: { ...draft.settings, mode: "tui" } };
	await respond("getProjectWorkQueue", mode === "deleted" ? queue : { ...queue, items: [live] });
	if (mode === "tui") {
		fireEvent.click(queueRow(/Plan/, 7));
		await respond("getWorkQueueItem", { item: live });
	}
	async function reopen() {
		if (mode === "deleted") {
			fireEvent.click(button(/Open phone copy.*brief/));
			expect(screen.queryByLabelText("Brief")).toBeNull();
			await respond("getWorkQueueItem", { code: "WORK_ITEM_NOT_FOUND" }, 404);
		} else {
			more("Continue phone edits");
			expect(screen.queryByText(/host item was deleted/)).toBeNull();
		}
		expect(screen.getByLabelText("Brief")).toHaveValue("Earlier phone notes");
		expect(screen.getByLabelText("Brief")).toHaveAttribute("readonly");
		expect(screen.getByLabelText("Title")).toHaveValue(draft.title);
		expect(screen.getByLabelText("Title")).toHaveAttribute("readonly");
		expect(screen.getByText(/host.md/)).toBeVisible();
		expect(screen.queryByRole("button", { name: /Save|Copy my edits|Attach files|Remove plan/ })).toBeNull();
	}
	await reopen();
	fireEvent.click(button(/Preview plan.md/));
	expect(calls.at(-1)).toMatchObject({ op: "previewLocal", args: { file: "one", scope } });
	await respond("previewLocal", { kind: "text", text: "File contents" });
	expect(screen.getByText("File contents")).toBeVisible();
	back();
	fireEvent.click(button("Discard"));
	back();
	back();
	expect(postMessage).not.toHaveBeenCalled();
	await reopen();
	fireEvent.click(button("Discard"));
	fireEvent.click(within(screen.getByRole("dialog", { name: "Discard phone copy?" })).getByText("Discard"));
	expect(postMessage).toHaveBeenCalledTimes(1);
	expect(JSON.parse(postMessage.mock.calls[0][0])).toMatchObject({ handle: "Home", op: "remove", file: "one", scope });
	expect(screen.queryByRole("button", { name: /Open phone copy/ })).toBeNull();
	if (mode === "tui") {
		header("More");
		expect(screen.queryByRole("button", { name: "Continue phone edits" })).toBeNull();
		fireEvent.click(button("Edit work item"));
		expect(screen.getByText(/Can’t safely edit/)).toBeVisible();
		expect(screen.queryByLabelText("Brief")).toBeNull();
		expect(screen.queryByRole("button", { name: "Discard" })).toBeNull();
	}
	expect(saved()).not.toContain("Earlier phone notes");
	expect(saved()).not.toContain("attachment-host");
	expect(calls.every(c => /^(get|list|previewLocal)/.test(c.op))).toBe(true);
});

it("disallows enabling unverified queue memories and explains Claude Code memory support", async () => {
	await editQueue();
	fireEvent.click(button(/^Codex · test/));
	expect(screen.getByLabelText("Use memories")).toBeDisabled();
	fireEvent.change(screen.getByLabelText("Lead agent"), { target: { value: "claude-code" } });
	expect(screen.queryByLabelText("Use memories")).toBeNull();
	expect(within(screen.getByRole("dialog", { name: "Settings" })).getByText(/Claude Code manages its own memories/)).toBeVisible();
});

it("allows a saved queue memory preference to be turned off without permitting a new opt-in", async () => {
	const item = { ...draft, settings: { ...draft.settings, useMemories: true } };
	const { calls, respond } = await editQueue(item);
	fireEvent.click(button(/^Codex · test/));
	const preference = screen.getByLabelText("Use memories");
	expect(preference).toBeChecked();
	fireEvent.click(preference);
	expect(preference).not.toBeChecked();
	expect(preference).toBeDisabled();
	back();
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body)
		.toMatchObject({ draft: true, settings: { useMemories: false } }));
});

it("shows a saved Claude Code flag as ignored in review and lets the user remove it", async () => {
	const lead = { ...draft.settings.lead, agent: "claude-code" };
	const item = { ...draft, settings: { ...draft.settings, lead, useMemories: true } };
	const { respond } = await editQueue(item);
	fireEvent.click(within(screen.getByRole("dialog", { name: "Edit work item" })).getByRole("button", { name: "Review" }));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	const approval = within(await screen.findByRole("dialog", { name: "Approve this work?" }));
	expect(approval.getByText(/Claude Code manages its own memories/)).toBeVisible();
	back();
	fireEvent.click(button(/^Claude Code · test/));
	const preference = screen.getByLabelText("Saved AO memory preference");
	expect(preference).toBeChecked();
	fireEvent.click(preference);
	expect(screen.queryByLabelText("Saved AO memory preference")).toBeNull();
});

it("keeps a missing model fixable after draft review while allowing an unapproved save", async () => {
	const { calls, respond } = await editQueue();
	const editor = within(screen.getByRole("dialog", { name: "Edit work item" }));
	expect(editor.getByRole("button", { name: "Save draft" })).toBeEnabled();
	fireEvent.click(editor.getByRole("button", { name: "Review" }));
	await respond("getProjectWorkQueue", { ...queue, items: [draft] });
	await respond("getWorkQueueItem", { item: draft });
	const approval = within(await screen.findByRole("dialog", { name: "Approve this work?" }));
	expect(approval.getByText(/^Model unavailable\./)).toBeVisible();
	expect(approval.getByRole("button", { name: "Mark pending" })).toBeDisabled();
	back();
	expect(button("Save draft")).toBeEnabled();
	fireEvent.click(button(/^Fix Agent .*Model unavailable/));
	expect(screen.getByLabelText("Model")).toHaveFocus();
	expect(screen.getByLabelText("Model")).toHaveValue("test");
	back();
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [draft] });
	await respond("getWorkQueueItem", { item: draft });
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body)
		.toMatchObject({ draft: true, settings: { lead: { agentConfig: { model: "test" } } } }));
});

const reviewerOverview = () => within(screen.getByRole("dialog", { name: "Settings" })).getByRole("button", { name: /^Reviewers/ });

it("keeps just automation for an empty roster until a reviewer is required", async () => {
	const item = { ...draft, settings: { ...draft.settings, reviewer: { harness: "" }, autoMerge: true } };
	await editQueue(item);
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/^Reviewers.*Auto Review off · Auto Merge on$/);
	fireEvent.click(overview);
	fireEvent.click(screen.getByLabelText(/Auto Review eligible/));
	expect(reviewerOverview()).toHaveAccessibleName(/Primary.*Not configured/);
	expect(button("Save draft")).toBeDisabled();
});

it("shows the lead review instruction without inventing slots for an empty roster", async () => {
	const item = { ...draft, settings: { ...draft.settings, taskType: "implementation", reviewer: { harness: "" }, autoMerge: true } };
	await editQueue(item, { workersRequestReview: true });
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/Auto Review off · Auto Merge on · Lead instructed to request PR reviews$/);
	expect(overview).not.toHaveTextContent(/Primary|Supporting|Not configured/);
});

it("keeps model labels scoped to the reviewer harness after closing its picker", async () => {
	const item = { ...draft, settings: { ...draft.settings, autoReview: true,
		reviewer: { harness: "claude-code", agentConfig: { model: "ridge" } } } };
	await editQueue(item);
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/Claude Code · ridge/);
	fireEvent.click(overview);
	await within(screen.getByLabelText("Primary reviewer model")).findByRole("option", { name: "Ridge" });
	back();
	expect(overview).toHaveAccessibleName(/Claude Code · Ridge.*Default effort · Read-only · Fixed by Claude Code/);
});

it.each(["implementation", "planning"])("shows the %s roster when the lead requests reviews with Auto Review off", async taskType => {
	const item = { ...draft, settings: { ...draft.settings, taskType, additionalReviewers: [{ harness: "claude-code" }] } };
	await editQueue(item, { workersRequestReview: true });
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/Auto Review off · Auto Merge off.*Primary.*Codex.*Supporting 1.*Claude Code/);
	if (taskType === "planning") {
		expect(overview).toHaveAccessibleName(/Primary.*Inactive.*Supporting 1.*Inactive/);
		expect(overview).not.toHaveTextContent("Lead instructed");
	} else {
		expect(overview).toHaveTextContent("Lead instructed to request PR reviews");
		expect(overview).not.toHaveTextContent("Inactive");
	}
});

it("distinguishes duplicate reviewer model labels after the picker loads", async () => {
	const reviewer = (model: string) => ({ harness: "opencode-v2", agentConfig: { model } });
	const item = { ...draft, settings: { ...draft.settings, autoReview: true,
		reviewer: reviewer("provider-a/flash"), additionalReviewers: [reviewer("provider-b/flash")] } };
	const { launch } = await editQueue(item);
	launch.models = ["provider-a/flash", "provider-b/flash"].map(id => ({ id, label: "Flash", efforts: [] }));
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/Primary.*provider-a\/flash.*Supporting 1.*provider-b\/flash/);
	fireEvent.click(overview);
	await within(screen.getByLabelText("Supporting reviewer 1 model")).findAllByRole("option", { name: /^Flash/ });
	back();
	expect(overview).toHaveAccessibleName(/Primary.*OpenCode · Flash \(provider-a\).*Supporting 1.*OpenCode · Flash \(provider-b\)/);
});

it("uses the latest reviewer catalogue after a settings refresh with the picker closed", async () => {
	const item = { ...draft, settings: { ...draft.settings, autoReview: true,
		reviewer: { harness: "codex", agentConfig: { model: "retired" } } } };
	const { launch, respond } = await editQueue(item);
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/Summit.*Model unavailable/);
	launch.models = [{ id: "retired", label: "Old peak", unavailableReason: "Removed" }];
	fireEvent.click(overview);
	await within(screen.getByLabelText("Primary reviewer model")).findByRole("option", { name: "Old peak" });
	back();
	expect(overview).toHaveAccessibleName(/Old peak.*Model unavailable/);
	launch.models = [{ id: "retired", label: "New peak", efforts: [] }];
	pull("settings");
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	expect(overview).toHaveAccessibleName(/Codex · New peak/);
	expect(overview).not.toHaveTextContent("Model unavailable");
});

it("previews unsaved reviewer settings on create and restores them from the phone draft", async () => {
	await openQueue();
	fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Explore" } });
	const overview = button(/^Reviewers/);
	expect(overview).toHaveAccessibleName(/^Reviewers.*Auto Review off · Auto Merge off.*Primary.*Codex · Provider default.*Inactive · Default effort · Read-only \(default\)/);
	fireEvent.click(overview);
	fireEvent.click(screen.getByLabelText(/Auto Review eligible/));
	fireEvent.click(button("Add supporting reviewer"));
	expect(reviewerOverview()).toHaveAccessibleName(/Supporting 1.*Not configured/);
	fireEvent.change(screen.getByLabelText("Supporting reviewer 1"), { target: { value: "codex" } });
	await within(screen.getByLabelText("Supporting reviewer 1 model")).findByRole("option", { name: "Ridge" });
	fireEvent.change(screen.getByLabelText("Supporting reviewer 1 model"), { target: { value: "ridge" } });
	fireEvent.change(screen.getByLabelText("Supporting reviewer 1 effort"), { target: { value: "xhigh" } });
	fireEvent.click(reviewerOverview());
	const expected = /^Reviewers.*Auto Review on · Auto Merge off.*Primary.*Codex · Provider default.*Default effort · Read-only \(default\).*Supporting 1.*Codex · Ridge.*Extra high · Read-only \(default\)$/;
	expect(reviewerOverview()).toHaveAttribute("aria-expanded", "false");
	expect(reviewerOverview()).toHaveAccessibleName(expected);
	back();
	await act(async () => back());
	fireEvent.click(button(/Continue phone draft/));
	await screen.findByRole("button", { name: expected });
});

it("matches Review for the edited item and leaves every saved reviewer unchanged after expansion", async () => {
	const item = { ...draft, settings: { ...draft.settings, autoReview: true, autoMerge: true, workflowRef: "ao.implementation@1",
		lead: { agent: "codex", agentConfig: { model: "ridge", permissions: "auto" } },
		reviewer: { harness: "codex", agentConfig: { model: "summit-v2", effort: "xhigh" } },
		additionalReviewers: [{ harness: "codex", agentConfig: { model: "valley", permissions: "accept-edits" } },
			{ harness: "claude-code", agentConfig: { model: "rain", effort: "medium", permissions: "auto" } }] } };
	const { calls, respond } = await editQueue(item);
	const overview = button(/^Reviewers/);
	const slots = [
		["Codex · summit-v2", "Extra high", "Read-only (default)"],
		["Codex · valley", "Default effort", "Accept edits"],
		["Claude Code · rain", "Medium", "Read-only · Fixed by Claude Code"],
	];
	expect(overview.querySelector("button, input, select, a, div")).toBeNull();
	expect(overview).toHaveAccessibleName(/^Reviewers.*Auto Review on · Auto Merge on.*Primary.*Supporting 1.*Supporting 2/);
	slots.forEach(([model, effort, policy], i) => {
		const row = within(overview).getByText(i ? "Supporting " + i : "Primary").parentElement!;
		expect(row).toHaveTextContent(model);
		expect(row).toHaveTextContent(effort + " · " + policy);
	});
	fireEvent.click(overview);
	back();
	const check = async () => {
		await respond("getProjectWorkQueue", { ...queue, items: [item] });
		await respond("getWorkQueueItem", { item });
	};
	fireEvent.click(button("Review"));
	await check();
	await respond("ensureAgentReadiness", { agents: ["codex", "claude-code"].map(id => ({
		id, installation: { state: "installed" }, authentication: { state: "configured" },
	})) });
	const review = within(await screen.findByRole("dialog", { name: "Approve this work?" }));
	slots.forEach(([model, effort, policy], i) => {
		const row = review.getByText(i ? "Supporting reviewer " + i : "Primary reviewer", { selector: ".execution-facts dt" }).parentElement!;
		expect(row).toHaveTextContent(model + " · " + effort);
		expect(row).toHaveTextContent(policy);
	});
	back();
	fireEvent.click(button("Save draft"));
	await check();
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body).toHaveProperty("settings", item.settings));
});

it("keeps unavailable models and invalid policies distinct from defaults in the overview", async () => {
	const item = { ...draft, settings: { ...draft.settings, autoMerge: true,
		reviewer: { harness: "codex", agentConfig: { model: "retired", permissions: "unknown" } },
		additionalReviewers: [{ harness: "claude-code", agentConfig: { mode: "custom" } }] } };
	await editQueue(item);
	expect(button(/^Reviewers/)).toHaveAccessibleName(/Auto Review off · Auto Merge on.*Primary.*Codex · Summit.*Inactive · Model unavailable · Default effort · Unsupported policy/);
	expect(button(/^Reviewers/)).toHaveAccessibleName(/Supporting 1.*Claude Code · custom · Model unavailable.*Inactive · Effort unavailable · Read-only · Fixed by Claude Code/);
});

it("restores read-only after switching a DeepSeek reviewer to Codex and keeps an omitted supporting policy", async () => {
	const item = { ...draft, settings: { ...draft.settings, workflowRef: "ao.implementation@1",
		reviewer: { harness: "deepseek-harness", agentConfig: { permissions: "default" } },
		additionalReviewers: [{ harness: "codex" }] } };
	const { calls, respond, modes } = await editQueue(item);
	modes.push("bypass-permissions");
	fireEvent.click(button(/^Reviewers/));
	fireEvent.click(button(/Saved reviewers/));
	fireEvent.change(screen.getByLabelText("Primary reviewer"), { target: { value: "codex" } });
	const primary = () => button(/Approval policy.*Primary reviewer/);
	expect(primary()).toHaveTextContent("Choose again");
	expect(reviewerOverview()).toHaveAccessibleName(/Primary.*Codex · Provider default.*Inactive · Default effort · Choose approval policy again/);
	for (const name of [/Read-only/, /^Auto/, /Bypass permissions/, /Read-only/]) {
		fireEvent.click(primary());
		fireEvent.click(await screen.findByRole("radio", { name }));
	}
	expect(primary()).toHaveTextContent("Read-only (default)");
	expect(reviewerOverview()).toHaveAccessibleName(/Primary.*Codex · Provider default.*Inactive · Default effort · Read-only \(default\)/);
	for (const role of [/Approval policy.*Primary reviewer/, /Approval policy.*Supporting reviewer/]) {
		const field = button(role);
		expect(field).toHaveAttribute("aria-haspopup", "dialog");
		expect(field).not.toHaveAttribute("aria-expanded");
		expect(field).toHaveAccessibleName(/Read-only/);
		fireEvent.click(field);
		const selected = await screen.findByRole("radio", { name: /Read-only/ });
		expect(selected).toBeChecked();
		expect(selected.closest("label")).not.toHaveClass("warning");
		back();
	}
	back();
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body).toHaveProperty("settings", {
		...item.settings, reviewer: { harness: "codex", agentConfig: { permissions: "default" } },
	}));
});

it.each([true, false])("checks only the surviving reviewer's own policy after removal (edited %s)", async edited => {
	const first = { harness: "codex", agentConfig: { model: "first", permissions: "bypass-permissions" } };
	const second = { harness: "codex", agentConfig: { model: "second", permissions: "auto" } };
	const item = { ...draft, settings: { ...draft.settings, additionalReviewers: [first, second] } };
	const { calls, respond, modes } = await editQueue(item);
	fireEvent.click(button(/^Reviewers/));
	fireEvent.click(button(/Saved reviewers/));
	if (edited) {
		modes.push("bypass-permissions");
		fireEvent.click(button(/Approval policy.*Supporting reviewer 2/));
		fireEvent.click(await screen.findByRole("radio", { name: /Bypass permissions/ }));
	}
	fireEvent.click(button("Remove reviewer 1"));
	const auto = screen.getByLabelText(/Auto Review eligible/);
	fireEvent.click(auto);
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.click(auto);
	back();
	modes.splice(0, modes.length, "accept-edits");
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	if (edited) {
		expect(await screen.findByRole("button", { name: /Fix Reviewers .*Supporting reviewer 1 · Policy unavailable/ })).toBeVisible();
		expect(calls.some(c => c.op === "editWorkQueueItem")).toBe(false);
	} else {
		await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body)
			.toHaveProperty("settings.additionalReviewers", [second]));
	}
});

it("edits a disabled reviewer without enabling automation and follows the row through removal", async () => {
	const first = { harness: "codex", agentConfig: { permissions: "auto", useMemories: false } };
	const second = { harness: "codex", agentConfig: { permissions: "auto", model: "saved", useMemories: true } };
	const item = { ...draft, settings: { ...draft.settings, additionalReviewers: [first, second] } };
	const { calls, respond } = await editQueue(item);
	fireEvent.click(button(/^Reviewers/));
	fireEvent.click(button(/Saved reviewers/));
	fireEvent.click(button(/Approval policy.*Supporting reviewer 2/));
	expect(await screen.findByRole("radio", { name: /Bypass permissions/ })).toBeDisabled();
	fireEvent.click(screen.getByRole("radio", { name: /Accept edits/ }));
	expect(screen.getByLabelText(/Auto Review eligible/)).not.toBeChecked();
	fireEvent.click(button("Remove reviewer 1"));
	expect(button(/Approval policy.*Supporting reviewer 1/)).toHaveTextContent("Accept edits");
	expect(reviewerOverview()).toHaveAccessibleName(/Supporting 1.*Codex · saved.*Inactive · Default effort · Accept edits$/);
	for (let n = 0; n < 2; n++) fireEvent.click(screen.getByLabelText(/Auto Review eligible/));
	back();
	expect(calls.some(c => c.op === "editWorkQueueItem")).toBe(false);
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body).toMatchObject({
		draft: true, settings: { ...draft.settings, additionalReviewers: [
			{ ...second, agentConfig: { ...second.agentConfig, permissions: "accept-edits" } },
		] },
	}));
});

it("keeps an unsupported lead choice until corrected and retains that phone edit on a promotion race", async () => {
	const item = { ...draft, settings: { ...draft.settings, lead: { agent: "codex", agentConfig: { model: "test", permissions: "old" } } } };
	const { calls, respond } = await editQueue(item);
	expect(button("Save draft")).toBeDisabled();
	fireEvent.click(button(/Fix Agent .*approval policy/));
	fireEvent.click(button(/Approval policy.*Lead/));
	expect(await screen.findByRole("radio", { name: /Accept edits/ })).not.toBeChecked();
	back();
	expect(button(/Approval policy.*Lead/)).toHaveTextContent("Unsupported policy");
	fireEvent.click(button(/Approval policy.*Lead/));
	fireEvent.click(await screen.findByRole("radio", { name: /Accept edits/ }));
	back();
	fireEvent.click(button("Save draft"));
	const advanced = { ...item, revision: 8, draft: false };
	await respond("getProjectWorkQueue", { ...queue, items: [advanced] });
	await respond("getWorkQueueItem", { item: advanced });
	expect(await screen.findByText(/already pending/)).toBeVisible();
	expect(screen.getByLabelText("Brief")).toHaveValue("Local edits");
	fireEvent.click(button(/^Codex · test/));
	expect(button(/Approval policy.*Lead/)).toHaveTextContent("Accept edits");
	expect(calls.some(c => c.op === "editWorkQueueItem")).toBe(false);
});

it("preserves both reviewers’ permissions and memory flags when switching harnesses and back", async () => {
	const primary = { permissions: "accept-edits", useMemories: false };
	const support = { permissions: "auto", useMemories: true };
	const item = { ...draft, settings: { ...draft.settings, autoReview: true,
		reviewer: { harness: "codex", agentConfig: { ...primary, model: "original", effort: "high" } },
		additionalReviewers: [{ harness: "claude-code", agentConfig: { ...support, model: "backup", effort: "low" } }] } };
	const { calls, respond } = await editQueue(item);
	fireEvent.click(button(/^Reviewers/));
	for (const [label, away, back] of [["Primary reviewer", "claude-code", "codex"], ["Supporting reviewer 1", "codex", "claude-code"]]) {
		fireEvent.change(screen.getByLabelText(label), { target: { value: away } });
		expect(screen.getByLabelText(label)).toHaveValue(away);
		fireEvent.change(screen.getByLabelText(label), { target: { value: back } });
	}
	back();
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [item] });
	await respond("getWorkQueueItem", { item });
	await waitFor(() => expect(calls.some(c => c.op === "editWorkQueueItem")).toBe(true));
	const body = calls.find(c => c.op === "editWorkQueueItem")!.args.body;
	expect(body).toHaveProperty("settings.reviewer", { harness: "codex", agentConfig: primary });
	expect(body).toHaveProperty("settings.additionalReviewers", [{ harness: "claude-code", agentConfig: support }]);
});

it.each(["disable", "planning"])("drops only blank supporting reviewers on %s", async mode => {
	const { calls, respond } = await editQueue();
	fireEvent.click(button(/^Reviewers/));
	const auto = screen.getByLabelText(/Auto Review eligible/);
	fireEvent.click(auto);
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.change(screen.getByLabelText("Supporting reviewer 1"), { target: { value: "codex" } });
	fireEvent.click(button("Add supporting reviewer"));
	expect(button("Save draft")).toBeDisabled();
	if (mode === "disable") fireEvent.click(auto);
	else {
		fireEvent.click(within(screen.getByRole("dialog", { name: "Settings" })).getByRole("button", { name: /^Implementation/ }));
		fireEvent.change(screen.getByLabelText("Task type"), { target: { value: "planning" } });
		fireEvent.click(reviewerOverview());
	}
	expect(screen.queryByLabelText("Supporting reviewer 2")).toBeNull();
	expect(reviewerOverview()).toHaveAccessibleName(/Auto Review off · Auto Merge off.*Primary.*Inactive.*Supporting 1.*Inactive · Default effort · Read-only \(default\)$/);
	expect(button("Save draft")).toBeEnabled();
	back();
	fireEvent.click(button("Save draft"));
	await respond("getProjectWorkQueue", { ...queue, items: [draft] });
	await respond("getWorkQueueItem", { item: draft });
	await waitFor(() => expect(calls.find(c => c.op === "editWorkQueueItem")?.args.body).toMatchObject({
		settings: { autoReview: false, additionalReviewers: [{ harness: "codex" }] },
	}));
});

it("keeps an offline queue edit private while reconnecting", async () => {
	const api = await editQueue();
	api.app.rerender(api.view(undefined, false));
	expect(button("Save draft")).toBeDisabled();
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Offline notes" } });
	api.app.rerender(api.view());
	await api.respond("getProjectWorkQueue", { ...queue, items: [draft] });
	await api.respond("getWorkQueueItem", { item: draft });
	expect(screen.getByLabelText("Brief")).toHaveValue("Offline notes");
	expect(api.calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

async function orchestratorReplies(initial = "") {
	const api = paired("Home", true, initial);
	const { view, client, respond } = api;
	client.reconciled(0);
	render(view());
	fireEvent.click(button(/Atlas/));
	menu("Project orchestrator");
	const lead = { ...task, kind: "orchestrator" };
	await respond("listSessions", { sessions: [lead] });

	await respond("getSession", { session: lead });
	choose("Chat");
	await respond("getSessionConversation", { sessionId: task.id, mode: "chat", conversationId: "one",
		turns: [], activities: [], controller: "ready", latestSequence: 2,
		messages: ["Check access", "Review **the bridge** and the ford"].map((text, i) =>
			({ id: "m" + i, sequence: i + 1, revision: 1, kind: "message", role: "assistant", origin: "provider", text })) });
	return api;
}

async function captureOrchestrator(initial = "") {
	const api = await orchestratorReplies(initial);
	expect(screen.queryByRole("button", { name: "Work item" })).toBeNull();
	fireEvent.click(button(/Reply actions .*Check access/));
	expect(within(screen.getByRole("dialog", { name: "Reply actions" })).getByText("Check access")).toBeVisible();
	fireEvent.click(button("Create work item"));
	return api;
}

it("previews only the selected reply, cancels safely, then captures a passage even after focus clears selection", async () => {
	const { calls, respond } = await orchestratorReplies();
	const first = button(/Reply actions .*Check access/);
	const second = button(/Reply actions .*Review/);
	const selection = window.getSelection()!;
	function select() {
		const range = document.createRange();
		range.selectNodeContents(screen.getByText("the bridge"));
		selection.removeAllRanges();
		selection.addRange(range);
	}
	select();
	fireEvent.pointerDown(first);
	fireEvent.click(first);
	expect(screen.getByRole("dialog", { name: "Reply actions" })).toHaveTextContent("Check access");
	expect(screen.getByRole("dialog", { name: "Reply actions" })).not.toHaveTextContent("the bridge");
	back();
	expect(first).toHaveFocus();
	expect(calls.some(c => c.op === "getProjectWorkQueue")).toBe(false);
	expect(JSON.stringify(phone.get("Home"))).not.toContain("Check access");
	select();
	fireEvent.pointerDown(second);
	selection.removeAllRanges();
	fireEvent.click(second);
	expect(within(screen.getByRole("dialog", { name: "Reply actions" })).getByText("the bridge")).toBeVisible();
	fireEvent.click(button("Create work item"));
	await respond("getProjectWorkQueue", { ...queue, defaults: draft.settings });
	expect(screen.getByLabelText("Brief")).toHaveValue("the bridge");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("opens an existing orchestrator brief unchanged when a different reply is chosen", async () => {
	const key = JSON.stringify([project.id, project.id, project.id, "queue/orchestrator", "1", "draft"]);
	const initial = JSON.stringify({ v: 1, handle: "Home", entries: [
		[JSON.stringify([project.id, null, null, "queue-edit", null, "new"]), [{ draft: "orchestrator", lane: "" }]],
		[key, { text: "Earlier brief", start: 0, end: 0, direction: "none", top: 0 }],
	] });
	const { calls, respond } = await captureOrchestrator(initial);
	await respond("getProjectWorkQueue", { ...queue, defaults: draft.settings });
	expect(screen.getByLabelText("Brief")).toHaveValue("Earlier brief");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("recovers an orchestrator capture under TUI defaults without disturbing other phone copies", async () => {
	const { respond, calls, saved } = await captureOrchestrator(legacyEdit());
	const unsupported = { ...queue, defaults: { ...draft.settings, mode: "tui" } };
	await respond("getProjectWorkQueue", unsupported);
	expect(screen.getByLabelText("Brief")).toHaveValue("Check access");
	expect(screen.getByLabelText("Brief")).toHaveAttribute("readonly");
	expect(screen.queryByRole("button", { name: /Save|Attach files/ })).toBeNull();
	fireEvent.click(button("Discard"));
	back();
	back();
	menu("Queue");
	await respond("getProjectWorkQueue", unsupported);
	fireEvent.click(screen.getByText("Phone copies (2)"));
	fireEvent.click(button("Continue phone draft · Orchestrator"));
	expect(screen.getByLabelText("Brief")).toHaveValue("Check access");
	fireEvent.click(button("Discard"));
	fireEvent.click(within(screen.getByRole("dialog", { name: "Discard phone copy?" })).getByText("Discard"));
	expect(screen.queryByRole("button", { name: /Continue phone draft/ })).toBeNull();
	expect(button(/Open phone copy.*brief/)).toBeVisible();
	expect(saved()).not.toContain("Check access");
	await act(async () => {});
	expect(JSON.stringify(phone.get("Home"))).not.toContain("Check access");
	expect(JSON.stringify(phone.get("Home"))).toContain("Earlier phone notes");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it.each([false, true])("captures a private orchestrator brief with early Back = %s", async earlyBack => {
	const { respond, calls } = await captureOrchestrator();
	if (earlyBack) {
		await act(async () => back());
		menu("Queue");
	}
	await respond("getProjectWorkQueue", { ...queue, defaults: draft.settings });
	if (earlyBack) fireEvent.click(button("Continue phone draft · Orchestrator"));
	expect(screen.getByLabelText("Brief")).toHaveValue("Check access");
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("keeps a conflicted phone draft and files accessible across Back until explicit discard", async () => {
	const { client, respond, calls } = await editQueue();
	const port = attach();
	await screen.findByText("plan.md");
	const latest = { ...draft, title: "Remote title", prompt: "Remote edits", revision: 8 };
	vi.useFakeTimers();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("getProjectWorkQueue", { ...queue, items: [latest] });
	await respond("getWorkQueueItem", { item: latest });
	function checkRecovery() {
		expect(screen.getByLabelText("Brief")).toHaveValue("Local edits");
		expect(screen.getByLabelText("Title")).toHaveValue("Plan");
		expect(within(screen.getByRole("dialog")).getByText("Remote edits")).toBeVisible();
		expect(button(/Remove plan.md/)).toBeEnabled();
		expect(button("Save draft")).toBeDisabled();
	}
	checkRecovery();
	back();
	await respond("getWorkQueueItem", { item: latest });
	back();
	expect(screen.queryByRole("button", { name: /Open phone copy/ })).toBeNull();
	fireEvent.click(queueRow(/Remote title/, 8));
	await respond("getWorkQueueItem", { item: latest });
	more("Continue phone edits");
	checkRecovery();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("getWorkQueueItem", { item: { ...latest, revision: 9 } });
	checkRecovery();
	fireEvent.click(within(screen.getByRole("dialog", { name: "Edit work item" })).getByRole("button", { name: "More" }));
	fireEvent.click(button("Discard"));
	back();
	checkRecovery();
	fireEvent.click(within(screen.getByRole("dialog", { name: "Edit work item" })).getByRole("button", { name: "More" }));
	fireEvent.click(button("Discard"));
	fireEvent.click(within(screen.getByRole("dialog", { name: "Discard phone copy?" })).getByText("Discard"));
	expect(port.postMessage).toHaveBeenCalledWith(expect.stringContaining('"op":"remove"'));
	await respond("getWorkQueueItem", { item: { ...latest, revision: 9 } });
	expect(screen.queryByText("plan.md")).toBeNull();
	expect(screen.getByText("Remote edits")).toBeVisible();
	expect(calls.some(c => c.op === "editWorkQueueItem")).toBe(false);
});

it("recovers a deleted queue edit under the original file scope and releases it on discard", async () => {
	const { client, respond, calls } = await editQueue();
	const port = attach();
	await screen.findByText("plan.md");
	vi.useFakeTimers();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("getProjectWorkQueue", queue);
	await respond("getWorkQueueItem", { code: "WORK_ITEM_NOT_FOUND" }, 404);
	expect(screen.getByLabelText("Brief")).toHaveValue("Local edits");
	expect(screen.getByLabelText("Title")).toHaveValue("Plan");
	expect(within(screen.getByRole("dialog")).getByText(/deleted on the host/)).toBeVisible();
	expect(button("Copy my edits")).toBeEnabled();
	expect(screen.getByLabelText("Brief")).toBeEnabled();
	expect(button("Save draft")).toBeDisabled();
	expect(button(/Remove plan.md/)).toBeEnabled();
	expect(button("Attach files")).toBeEnabled();
	back();
	expect(screen.queryByRole("button", { name: /Plan/ })).toBeNull();
	fireEvent.click(button(/Open phone copy.*brief.*Revision 7/));
	expect(calls.at(-1)).toMatchObject({ op: "getWorkQueueItem", args: { projectId: project.id, itemId: draft.id } });
	expect(screen.queryByLabelText("Brief")).toBeNull();
	await respond("getWorkQueueItem", { code: "WORK_ITEM_NOT_FOUND" }, 404);
	expect(screen.getByLabelText("Brief")).toHaveValue("Local edits");
	expect(button("Save draft")).toBeDisabled();
	expect(button(/Remove plan.md/)).toBeEnabled();
	fireEvent.click(within(screen.getByRole("dialog", { name: "Edit work item" })).getByRole("button", { name: "More" }));
	fireEvent.click(button("Discard"));
	fireEvent.click(within(screen.getByRole("dialog", { name: "Discard phone copy?" })).getByText("Discard"));
	const messages = vi.mocked(port.postMessage).mock.calls.map(([raw]) => JSON.parse(raw));
	expect(messages.filter(m => m.op === "remove")).toEqual([expect.objectContaining({
		file: "one", scope: messages.find(m => m.op === "pick").scope,
	})]);
	expect(screen.queryByText("plan.md")).toBeNull();
	expect(screen.queryByLabelText("Brief")).toBeNull();
	header("More");
	expect(within(screen.getByRole("dialog", { name: "More" })).getByRole("button", { name: "Add lane" })).toBeVisible();
	back();
	expect(screen.queryByRole("button", { name: /Open phone copy/ })).toBeNull();
	expect(calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
});

it("keeps other missing phone copies when one is discarded", async () => {
	const { respond } = await editQueue();
	await act(async () => back());
	back();
	const second = { ...draft, id: "second", title: "Another" };
	pull("queue");
	await respond("getProjectWorkQueue", { ...queue, items: [draft, second] });
	fireEvent.click(queueRow(/Another/, 7));
	await respond("getWorkQueueItem", { item: second });
	more("Edit work item");
	await waitFor(() => expect(button("Attach files")).toBeEnabled());
	fireEvent.change(screen.getByLabelText("Brief"), { target: { value: "Second edit" } });
	await act(async () => back());
	back();
	pull("queue");
	await respond("getProjectWorkQueue", queue);
	fireEvent.click(screen.getByText("Phone copies (2)"));
	fireEvent.click(button(/Open phone copy.*second/));
	await respond("getWorkQueueItem", { code: "WORK_ITEM_NOT_FOUND" }, 404);
	expect(screen.getByLabelText("Brief")).toHaveValue("Second edit");
	fireEvent.click(within(screen.getByRole("dialog", { name: "Edit work item" })).getByRole("button", { name: "More" }));
	fireEvent.click(button("Discard"));
	fireEvent.click(within(screen.getByRole("dialog", { name: "Discard phone copy?" })).getByText("Discard"));
	expect(screen.getAllByRole("button", { name: /Open phone copy/ })).toHaveLength(1);
	fireEvent.click(button(/Open phone copy.*brief/));
	await respond("getWorkQueueItem", { code: "WORK_ITEM_NOT_FOUND" }, 404);
	expect(screen.getByLabelText("Brief")).toHaveValue("Local edits");
});

it("scopes missing queue edits by project and host and checks access again after restoration", async () => {
	const home = await editQueue();
	await act(async () => back());
	back();
	const elsewhere = { ...project, id: "other", name: "Other" };
	home.app.rerender(home.view([project, elsewhere]));
	header("Menu");
	fireEvent.click(button(/Switch project or host/));
	fireEvent.click(button(/Other/));
	menu("Queue");
	await home.respond("getProjectWorkQueue", { lanes: [], items: [] });
	expect(screen.queryByRole("button", { name: /Open phone copy/ })).toBeNull();
	header("Menu");
	fireEvent.click(button(/Switch project or host/));
	fireEvent.click(button(/^Atlas/));
	const office = paired("Office");
	home.app.rerender(office.view());
	fireEvent.click(button(/Atlas/));
	menu("Queue");
	await office.respond("getProjectWorkQueue", queue);
	expect(screen.queryByRole("button", { name: /Open phone copy/ })).toBeNull();
	home.app.rerender(home.view());
	await home.respond("getProjectWorkQueue", queue);
	fireEvent.click(button(/Open phone copy/));
	await home.respond("getWorkQueueItem", { code: "FORBIDDEN" }, 403);
	expect(screen.getByText("Access denied.")).toBeVisible();
	expect(screen.queryByLabelText("Brief")).toBeNull();
	expect(screen.queryByText("Discard phone copy")).toBeNull();
});

it("does not treat lost queue access as deletion", async () => {
	const { client, respond } = await editQueue();
	vi.useFakeTimers();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("getWorkQueueItem", { code: "FORBIDDEN" }, 403);
	expect(screen.getByText("Access denied.")).toBeVisible();
	expect(screen.queryByLabelText("Brief")).toBeNull();
	expect(screen.queryByText("Discard phone copy")).toBeNull();
});

it("advances to the saved revision and keeps the confirmation through the live refetch", async () => {
	const { respond, calls } = await editQueue();
	fireEvent.click(button("Save draft"));
	await vi.waitFor(() => expect(calls.filter(c => c.op === "getWorkQueueItem")).toHaveLength(2));
	await respond("getWorkQueueItem", { item: draft });
	await respond("getProjectWorkQueue", { ...queue, items: [draft] });
	const item = { ...draft, revision: 8, prompt: "Local edits" };
	vi.useFakeTimers();
	await respond("editWorkQueueItem", { item });
	await act(() => vi.advanceTimersByTimeAsync(600));
	expect(calls.filter(c => c.op === "getWorkQueueItem")).toHaveLength(3);
	await respond("getWorkQueueItem", { item });
	expect(screen.getByText(/Draft saved/)).toBeVisible();
	expect(button(/Choose view · Work item.*Revision 8/)).toBeVisible();
	expect(within(screen.getByRole("region", { name: "Work item" })).getByText("Draft")).toBeVisible();
	expect(screen.getByText("Local edits")).toBeVisible();
	expect(screen.queryByText(/revision is unavailable/)).toBeNull();
});

async function openChat() {
	const api = paired();
	const { view, respond, client } = api;
	client.reconciled(0);
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listTaskGroups", { groups: [] });
	await respond("listSessions", { sessions: [task] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: task });
	await respond("listTaskAgents", { agents: [] });
	return api;
}

const renameField = () => screen.getByRole<HTMLInputElement>("textbox", { name: "Name" });
function typeName(value: string) {
	fireEvent.change(renameField(), { target: { value } });
}

it("validates rename by trimmed code points, selects the title and cancels without writing", async () => {
	const { calls } = await openChat();
	header("More");
	expect(screen.queryByRole("button", { name: "Task settings" })).toBeNull();
	fireEvent.click(button("Rename task"));
	expect(renameField()).toHaveFocus();
	expect(renameField().selectionEnd).toBe("Site plan".length);
	for (const value of ["Site plan", "   ", " Site plan  ", "🌊".repeat(101)]) {
		typeName(value);
		expect(button("Save")).toBeDisabled();
		fireEvent.keyDown(renameField(), { key: "Enter" });
	}
	expect(screen.getByText("101 / 100")).toBeVisible();
	expect(screen.getByText(/Shorten the name/)).toBeVisible();
	expect(renameField().value).toBe("🌊".repeat(101));
	typeName("  " + "🌊".repeat(100) + " ");
	expect(button("Save")).toBeEnabled();
	expect(screen.getByText("100 / 100")).toBeVisible();
	fireEvent.click(button("Cancel"));
	more("Rename task");
	expect(renameField()).toHaveValue("Site plan");
	typeName("Another name");
	back();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(calls.filter(c => c.op === "renameSession")).toHaveLength(0);
});

it("refreshes both titles by instance when rename creates a duplicate", async () => {
	const { client, respond, calls } = await openChat();
	vi.useFakeTimers();
	more("Rename task");
	typeName("Second plan");
	fireEvent.click(button("Save"));
	await respond("getSession", { session: task });
	await respond("renameSession", { ok: true, sessionId: task.id, displayName: "Second plan" });
	const renamed = { ...task, displayName: "Second plan" };
	await respond("getSession", { session: renamed });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByRole("heading", { name: "Second plan", level: 1 })).toBeVisible();
	await act(async () => vi.advanceTimersByTimeAsync(600));
	await respond("listSessions", { sessions: [renamed, second] });
	back();
	expect(button(/Second plan.*same-1/)).toBeVisible();
	fireEvent.click(button(/Second plan.*same-2/));
	expect(calls.filter(c => c.op === "getSession").at(-1)?.args).toEqual({ sessionId: second.id });
	client.close();
});

it.each(["task", "chat"])("renames a completed %s from a message deep link without resuming it", async kind => {
	const { host, port, client, respond, calls } = paired();
	client.reconciled(0);
	const lead = { ...(kind === "task" ? task : chat), taskLifecycle: "completed" as const, displayName: undefined };
	const project = lead.projectId ?? "";
	const link = taskRoute(lead, { messageId: "pin" });
	render(<Workspace handle={host.handle} port={port}>
		<Shell host={host} project={{ id: project, label: project || "General Chat" }} screens={{ Inbox: {
			list: nav => <button onClick={() => nav.open(link)}>Open link</button>,
			detail: (target, nav) => <Destination project={project} target={target} nav={nav} host={host} client={client} manage={vi.fn()} />,
		} }} />
	</Workspace>);
	fireEvent.click(button("Open link"));
	await respond("getSession", { session: lead });
	await respond("listTaskAgents", { agents: [] });
	await respond("getSessionConversation", { sessionId: lead.id, mode: "chat", conversationId: "one", controller: "ready",
		turns: [], activities: [], messages: [{ kind: "message", id: "pin", role: "assistant", text: "Still here" }] });
	more("Rename " + kind);
	expect(renameField()).toHaveValue("");
	typeName("  New title  ");
	const save = button("Save");
	fireEvent.keyDown(renameField(), { key: "Enter" });
	expect(save).toBeDisabled();
	fireEvent.click(save);
	await respond("getSession", { session: lead });
	expect(calls.filter(c => c.op === "renameSession").map(c => c.args)).toEqual([
		{ sessionId: lead.id, body: { displayName: "New title" } },
	]);
	await respond("renameSession", { ok: true, sessionId: lead.id, displayName: "New title" });
	await respond("getSession", { session: { ...lead, displayName: "New title" } });
	await respond("listTaskAgents", { agents: [] });
	expect(screen.getByRole("heading", { name: "New title", level: 1 })).toBeVisible();
	expect(screen.getByText(/Completed · Read-only/)).toBeVisible();
	expect(screen.getByText("Still here")).toBeVisible();
	expect(screen.queryByLabelText(/^Message /)).toBeNull();
	expect(calls.some(c => /resume|Command|spawn|sendSession/i.test(c.op))).toBe(false);
});

it.each(["host", "generation", "instance", "project", "child"])("blocks a stale rename after a change of %s", async change => {
	const { client, respond, calls } = await openChat();
	more("Rename task");
	typeName("My edit");
	fireEvent.click(button("Save"));
	if (change === "host") act(() => client.close());
	if (change === "generation") act(() => client.loseContinuity());
	const session = change === "child" ? { ...task, taskParentId: "other" } :
		change === "project" ? { ...task, projectId: "other" } : change === "instance" ? { ...task, createdAt: "later" } : task;
	await respond("getSession", { session });
	expect(renameField()).toHaveValue("My edit");
	expect(calls.some(c => c.op === "renameSession")).toBe(false);
});

it("detects a competing rename even when only the line breaks changed", async () => {
	const { view, client, respond, calls } = paired();
	client.reconciled(0);
	const lead = { ...chat, displayName: "Compare the routes\r\nCheck access" };
	render(view([]));
	fireEvent.click(button("General Chat"));
	await respond("listSessions", { sessions: [lead] });
	fireEvent.click(button(/Compare the routes/));
	await respond("getSession", { session: lead });
	await respond("listTaskAgents", { agents: [] });
	more("Rename chat");
	const name = "Compare the routes Check access";
	expect(renameField()).toHaveValue(name);
	expect(screen.getByText(name.length + " / 100")).toBeVisible();
	expect(button("Save")).toBeDisabled();
	typeName(name + " tomorrow");
	fireEvent.click(button("Save"));
	await respond("getSession", { session: { ...lead, displayName: name } });
	expect(screen.getByText(/Name changed to/)).toBeVisible();
	expect(renameField()).toHaveValue(name + " tomorrow");
	expect(calls.some(c => c.op === "renameSession")).toBe(false);
});

it("requires another Save for a competing rename and keeps the edit on an old host", async () => {
	const { respond, calls } = await openChat();
	more("Rename task");
	typeName("Phone");
	fireEvent.click(button("Save"));
	const session = { ...task, displayName: "Desktop" };
	await respond("getSession", { session });
	expect(screen.getByText("Desktop")).toBeVisible();
	expect(calls.some(c => c.op === "renameSession")).toBe(false);
	await respond("getSession", { session });
	await respond("listTaskAgents", { agents: [] });
	fireEvent.click(button("Save"));
	await respond("getSession", { session });
	await respond("renameSession", {}, 405);
	expect(renameField()).toHaveValue("Phone");
	expect(button("Save")).toBeDisabled();
	expect(screen.getByText(/Update AO on the host to rename/)).toBeVisible();
});

it.each(["committed", "lost", "wrong target"])("rechecks an uncertain rename (%s) without replaying it", async scenario => {
	const { respond, calls } = await openChat();
	more("Rename task");
	typeName("Phone");
	fireEvent.click(button("Save"));
	await respond("getSession", { session: task });
	if (scenario === "wrong target") await respond("renameSession", { sessionId: "other", displayName: "Phone", ok: true });
	else await respond("renameSession", {}, 504);
	expect(calls.at(-1)?.op).toBe("getSession");
	if (scenario === "committed") {
		await respond("getSession", { session: { ...task, displayName: "Phone" } });
		expect(screen.queryByRole("dialog")).toBeNull();
	} else {
		await respond("getSession", {}, 503);
		expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
		fireEvent.click(button("Check name"));
		await respond("getSession", { session: task });
		expect(button("Save")).toBeEnabled();
		expect(renameField()).toHaveValue("Phone");
		expect(screen.getByText(/Save unconfirmed/)).toBeVisible();
	}
	expect(calls.filter(c => c.op === "renameSession")).toHaveLength(1);
});

it.each(["completed", "on_hold", "archived"])("keeps unsent text and removable files when Chat becomes %s", async taskLifecycle => {
	const { respond, calls, client } = await openChat();
	const chat = { sessionId: task.id, mode: "chat", conversationId: "one", turns: [], activities: [], controller: "ready", messages: [] };
	await respond("getSessionConversation", chat);
	fireEvent.change(screen.getByLabelText(/^Message /), { target: { value: "Unsent reply" } });
	const port = attach();
	await screen.findByText("plan.md");
	expect(button("Send message")).toBeEnabled();
	vi.useFakeTimers();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("listTaskGroups", { groups: [] });
	await respond("listSessions", { sessions: [] });
	await respond("getSession", { session: { ...task, taskLifecycle } });
	await respond("listTaskAgents", { agents: [] });
	await respond("getSessionConversation", chat);
	expect(document.querySelector(".reply")).toBeNull();
	fireEvent.click(button(/View phone copy/));
	const message = screen.getByLabelText("Select to copy");
	expect(message).toHaveValue("Unsent reply");
	expect(message).toHaveAttribute("readonly");
	expect(message).toBeEnabled();
	expect(screen.queryByRole("button", { name: "Send message" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Attach files" })).toBeNull();
	fireEvent.click(button(/Remove plan.md/));
	expect(port.postMessage).toHaveBeenCalledWith(expect.stringContaining('"op":"remove"'));
	expect(screen.queryByText("plan.md")).toBeNull();
	expect(message).toHaveValue("Unsent reply");
	fireEvent.click(button("Discard phone copy"));
	fireEvent.click(button("Discard"));
	expect(screen.queryByLabelText("Select to copy")).toBeNull();
	expect(screen.queryByLabelText(/^Message /)).toBeNull();
	expect(calls.some(c => /stageSessionAttachments|sendSessionConversationMessage/.test(c.op))).toBe(false);
});

it.each(["streaming", "replacement"])("rechecks before uploading a new attachment after %s during preflight", async change => {
	const { respond, calls, client } = await openChat();
	const chat = { sessionId: task.id, mode: "chat", conversationId: "one", turns: [], activities: [], controller: "ready", messages: [] };
	await respond("getSessionConversation", chat);
	attach();
	await screen.findByText("plan.md");
	fireEvent.click(button("Send message"));
	await vi.waitFor(() => expect(calls.at(-1)?.op).toBe("getSession"));
	act(() => client.invalidate({ type: "session_updated", seq: "1", sessionId: task.id, projectId: project.id }));
	await respond("getSession", { session: task });
	await respond("getSessionConversation", chat);
	expect(calls.at(-1)?.op).toBe("getSession");
	await respond("getSession", { session: task });
	await respond("getSessionConversation", change === "replacement" ? { ...chat, conversationId: "two" } : chat);
	const writes = () => calls.map(call => call.op).filter(op => /stageSessionAttachments|sendSessionConversationMessage/.test(op));
	if (change === "replacement") {
		expect(writes()).toEqual([]);
		expect(screen.getByText("plan.md")).toBeVisible();
		return;
	}
	expect(calls.at(-1)?.args).toMatchObject({ ids: ["one"], scope: { owner: task.id, project: project.id } });
	await respond("stageSessionAttachments", { sessionId: task.id, paths: [".ao/attachments/attachment-ab.md"] });
	await respond("getSession", { session: task });
	await respond("getSessionConversation", chat);
	expect(calls.at(-1)?.args.sessionId).toBe(task.id);
	expect(calls.at(-1)?.args.text).toContain(".ao/attachments/attachment-ab.md");
	await respond("sendSessionConversationMessage", { duplicate: false });
	expect(writes()).toEqual(["stageSessionAttachments", "sendSessionConversationMessage"]);
	expect(screen.getByRole("status")).toHaveTextContent("Message accepted");
});

it("sends an attachment to a hibernated controller while preserving the task lock", async () => {
	const { respond, calls } = await openChat();
	const chat = { sessionId: task.id, mode: "chat", conversationId: "one", turns: [], activities: [], controller: "hibernated", messages: [] };
	await respond("getSessionConversation", chat);
	attach();
	await screen.findByText("plan.md");
	expect(button("Send message")).toBeEnabled();
	fireEvent.click(button("Send message"));
	await vi.waitFor(() => expect(calls.at(-1)?.op).toBe("getSession"));
	await respond("getSession", { session: { ...task, taskAgentLocked: true } });
	expect(calls.some(c => c.op === "stageSessionAttachments")).toBe(false);
	fireEvent.click(button(/Retry · Send message/));
	await vi.waitFor(() => expect(calls.filter(c => c.op === "getSession")).toHaveLength(3));
	await respond("getSession", { session: task });
	await respond("getSessionConversation", chat);
	await respond("stageSessionAttachments", { sessionId: task.id, paths: [".ao/attachments/attachment-ab.md"] });
	await respond("getSession", { session: task });
	await respond("getSessionConversation", chat);
	expect(calls.at(-1)?.args.text).toContain(".ao/attachments/attachment-ab.md");
	await respond("sendSessionConversationMessage", { duplicate: false });
	expect(screen.getByRole("status")).toHaveTextContent("Message accepted");
});

it("limits delayed reads on live invalidation with a saved preview open in project Chat", async () => {
	const { respond, calls, client } = await openChat();
	const chat = { sessionId: task.id, mode: "chat", conversationId: "one", turns: [], activities: [], controller: "ready", messages: [
		{ kind: "message", id: "1", text: "ao://sessions/same/archived/artifacts/a.md" }] };
	await respond("getSessionConversation", chat);
	fireEvent.click(button(/archived · a.md/));
	const owner = { projectId: "same", id: "archived", createdAt: "one", artifactFiles: [{ path: "a.md" }] };
	const history = { path: "a.md", versions: [{ version: 2, fileFingerprint: "a".repeat(64), size: 10 }] };
	for (let i = 0; i < 2; i++) {
		await respond("getSession", { session: owner });
		await respond("listSessionArtifactVersions", history);
	}
	await respond("previewVersion", { kind: "text", text: "Pinned evidence", truncated: false });
	expect(screen.getByText("Pinned evidence")).toBeVisible();
	const start = calls.length;
	vi.useFakeTimers();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	expect(calls.length - start).toBe(4);
	const replies: Record<string, object> = { listTaskGroups: { groups: [] }, listSessions: { sessions: [task] },
		listTaskAgents: { agents: [] }, getSessionConversation: chat, listSessionArtifactVersions: history };
	for (let i = start; i < calls.length; i++) {
		expect(calls.length - i).toBeLessThanOrEqual(4);
		const call = calls[i];
		await act(async () => call.reply(call.op === "getSession" ?
			{ session: call.args.sessionId === task.id ? task : owner } : replies[call.op]));
	}
	expect(calls.slice(start).map(c => c.op).sort()).toEqual([...Object.keys(replies), "getSession", "getSession"].sort());
	expect(screen.getByText("Pinned evidence")).toBeVisible();
	expect(screen.queryByRole("alert")).toBeNull();
});

it("requires positive host input eligibility for an ordinary agent reply", () => {
	const child = { ...task, id: "field", taskParentId: task.id };
	expect(canReply(child)).toBe(true);
	for (const patch of [
		{ taskAgentArchived: true }, { taskAgentLocked: true }, { taskAgentStopPending: true },
		{ taskCostLimitReached: true }, { taskLifecycle: "on_hold" }, { taskOperationId: "stopping" },
		{ interactionState: "checkpoint" }, { interactionState: "workflow" },
		{ interactionState: "transition" }, { interactionState: "queue_hold" }, { interactionState: undefined },
	] as Partial<Session>[]) expect(canReply({ ...child, ...patch })).toBe(false);
});

it.each([undefined, null, 0, 12, -1, 0.5, "10", Number.MAX_SAFE_INTEGER + 1])(
	"validates a bridged task budget with maxCostUsd %s", async maxCostUsd => {
		const { client, respond } = paired();
		const read = readBudget(client, client.signal, task.id);
		const expected = maxCostUsd == null || maxCostUsd === 0 || maxCostUsd === 12 ?
			expect(read).resolves.toMatchObject({ maxCostUsd: maxCostUsd ?? null }) :
			expect(read).rejects.toMatchObject({ status: 409 });
		await Promise.all([expected, respond("getTaskCostLimit", {
			taskId: task.id, revision: 0, maxCostUsd, reached: false, stopPending: false,
		})]);
	});

it("rechecks the task revision, prevents offline holds and keeps incompatible host errors visible", async () => {
	const { client, port, calls, respond, host } = paired();
	const lead: Session = { ...task, taskLifecycle: "open" };
	const view = (online: boolean) => <Workspace port={port} handle="Home">
		<Frame host={host} project="p" search={vi.fn()}><ReadingPane scope={{ project: "p" }} label="details" refresh={() => {}}>
			<TaskControls client={online ? client : undefined} lead={lead} stale={false} />
		</ReadingPane></Frame>
	</Workspace>;
	const read = async (revision: number, reached = false) => {
		await respond("getSession", { session: lead });
		await respond("getTaskWorkflow", { task: { taskId: lead.id, lifecycle: "open", epoch: 1, revision } });
		await respond("getTaskCostLimit", { taskId: lead.id, revision: 0, reached, stopPending: false });
	};
	client.reconciled(0);
	const app = render(view(true));
	await read(1, true);
	expect(screen.getByText(/Task budget stop/)).toBeVisible();
	expect(screen.getByText("Not reported")).toBeVisible();
	expect(screen.getByText("Unlimited")).toBeVisible();
	expect(screen.queryByText("Put on hold")).toBeNull();
	pull("details");
	await read(1);
	function hold() {
		if (!screen.queryByRole("dialog")) header("More");
		fireEvent.click(button("Put on hold"));
	}
	hold();
	const dialog = screen.getByRole("dialog");
	expect(dialog).toHaveTextContent("lane slot");
	const confirm = within(dialog).getByRole("button", { name: "Put on hold" });
	act(() => client.invalidate({ projectId: "elsewhere", sessionId: "other", type: "session_updated", seq: "1" }));
	expect(screen.getByRole("dialog")).toBe(dialog);
	expect(confirm).toBeEnabled();
	act(() => client.loseContinuity());
	expect(confirm).toBeDisabled();
	fireEvent.click(confirm);
	expect(calls.some(c => c.op === "applyTaskCommand")).toBe(false);
	app.rerender(view(false));
	expect(screen.queryByRole("dialog")).toBeNull();
	header("More");
	expect(button("Put on hold")).toBeDisabled();
	hold();
	fireEvent.click(button("Close More"));
	client.reconciled(client.continuity);
	app.rerender(view(true));
	await read(1);
	hold();
	hold();
	await read(2);
	expect(screen.getByRole("alert")).toHaveTextContent("latest task state");
	expect(calls.filter(c => c.op === "applyTaskCommand")).toHaveLength(0);
	await read(2);
	hold();
	hold();
	await read(2);
	await respond("applyTaskCommand", {}, 501);
	await read(2);
	expect(screen.getByRole("alert")).toHaveTextContent("Put on hold unavailable");
	expect(calls.filter(c => c.op === "applyTaskCommand")).toHaveLength(1);
});

it.each([
	{ lifecycle: "open" }, { revision: 4 }, { revision: 5.5 }, { epoch: 2 },
	{ operation: { command: "hold", phase: "recovery_required" } },
])("keeps a hold unconfirmed for an incomplete command receipt %j", async patch => {
	const { client, port, respond, host } = paired();
	const lead: Session = { ...task, taskLifecycle: "open" };
	const workflow = { taskId: lead.id, lifecycle: "open", epoch: 1, revision: 4 };
	const read = async () => {
		await respond("getSession", { session: lead });
		await respond("getTaskWorkflow", { task: workflow });
		await respond("getTaskCostLimit", { taskId: lead.id, revision: 0, reached: false, stopPending: false });
	};
	client.reconciled(0);
	render(<Workspace port={port} handle="Home"><Frame host={host} project="p" search={vi.fn()}>
		<TaskControls client={client} lead={lead} stale={false} />
	</Frame></Workspace>);
	await read();
	more("Put on hold");
	fireEvent.click(button("Put on hold"));
	await read();
	await respond("applyTaskCommand", { task: { ...workflow, lifecycle: "on_hold", revision: 5, ...patch } });
	expect(screen.getByText("Request unconfirmed")).toBeVisible();
	await read();
	expect(button("Check status")).toBeEnabled();
});

it("keeps member identity, availability and assignment history separate on Team", async () => {
	const { client, respond, calls } = paired();
	const first = { ...task, id: "private-one", taskParentId: task.id, displayName: "Route map" };
	const second = { ...first, id: "private-two", displayName: "Trail access" };
	const terminal = { ...first, id: "private-three", mode: "tui" as const, displayName: "Codex" };
	const uuid = "21c13bee-777a-41e4-b935-c5bcd76fa369";
	const unnamed = { ...first, id: "private-four", terminalTitle: uuid, displayName: "private-four" };
	const open = vi.fn(), replace = vi.fn();
	const nav = { open, replace } as unknown as Navigation;
	const { container } = render(<Workspace handle="Home" port={{ postMessage: vi.fn(), onmessage: null }}>
		<Team handle="Home" lead={task} agents={[first, second, terminal, unnamed]} client={client} nav={nav} />
	</Workspace>);
	const request = { callerSessionId: task.id, targetSessionId: second.id, operation: "spawn", phase: "finished",
		outcome: "completed", turnId: uuid };
	// A host excerpt stops after 1,600 code points, even in the middle of a reply.
	const reply = "Older notes  \n\n```ts\nconst path = 'track';\n```\n\n" + "🌲 along the track ".repeat(100);
	const text = Array.from(reply).slice(0, 1600).join("") + "…";
	await respond("listCoordinationWork", { requests: [
		{ ...request, id: "latest", resultExcerpt: "Clear" },
		{ ...request, id: "old", turnId: "old-turn", resultExcerpt: text },
		{ ...request, id: "other", targetSessionId: first.id, turnId: "map-turn", resultExcerpt: "Mapped",
			artifacts: [{ href: "ao://sessions/same/private-one/artifacts/map.md" }, { href: "javascript:bad" }] },
		{ ...request, id: "term", targetSessionId: terminal.id },
		{ ...request, id: "missing", targetSessionId: unnamed.id, turnId: undefined },
		{ ...request, id: "unrelated", callerSessionId: "other", resultExcerpt: "Unrelated" },
	] });
	await respond("listReports", { reports: [] });
	expect(calls.map(c => c.op)).toEqual(["listCoordinationWork", "listReports"]);
	expect(container.textContent).not.toMatch(/private-|21c13bee|spawn|completed|Older notes|Unrelated|javascript/);
	expect(Array.from(container.querySelectorAll(".member-copy strong"), node => node.textContent))
		.toEqual(["Codex", "Route map", "Trail access", "Task agent 3", "Task agent 4"]);
	expect(screen.getAllByText("Idle")).toHaveLength(5);
	expect(screen.getAllByText("Response finished")).toHaveLength(4);
	expect(screen.getByText("Clear").closest("pre,code,textarea")).toBeNull();
	expect(button(/map.md/)).toBeVisible();
	expect(screen.getAllByRole("button", { name: /^View turn/ })).toHaveLength(2);
	fireEvent.click(button(/Task agent 3 · Codex · Idle · Open details/));
	expect(replace).toHaveBeenCalledWith(taskRoute(task, { tab: "Details" }, terminal));
	const latest = button("View turn · Trail access");
	fireEvent.click(latest);
	expect(open).toHaveBeenCalledWith(taskRoute(task, { turnId: uuid }, second), latest);
	fireEvent.click(button("Earlier assignments · 1 · Trail access"));
	const old = button("View turn · Trail access · Earlier assignment 1");
	fireEvent.click(old);
	expect(open).toHaveBeenCalledWith(taskRoute(task, { turnId: "old-turn" }, second), old);
	expect(screen.queryByRole("button", { name: "Read full response" })).toBeNull();
	fireEvent.click(button("Show excerpt"));
	expect(screen.getByText("Use View turn for the full response.")).toBeVisible();
	expect(container.querySelector("pre code")?.textContent).toBe("const path = 'track';");
	fireEvent.click(screen.getByText(/Excerpt text · select to copy/));
	expect(container.querySelector(".original-text")?.textContent).toBe(text);
});

it("shows real assignment states, reasons and only the available chat links", async () => {
	const { client, respond } = paired();
	const agent = { ...task, id: "member", taskParentId: task.id };
	const { container } = render(<Workspace handle="Home" port={{ postMessage: vi.fn(), onmessage: null }}>
		<Team handle="Home" lead={task} agents={[agent]} client={client} nav={{} as Navigation} />
	</Workspace>);
	await respond("listCoordinationWork", { requests: [
		{ phase: "pending", blockedReason: "Needs a decision", errorMessage: "Missing\n  approval" },
		{ phase: "pending" }, { phase: "dispatching" }, { phase: "running" },
		{ outcome: "failed" }, { outcome: "interrupted" }, { outcome: "cancelled" },
		{ outcome: "delivery_unknown" }, { phase: "unrecognised" }, { outcome: "completed", turnId: "terminal", targetMode: "tui" },
	].map((fields, i) => ({ callerSessionId: task.id, targetSessionId: agent.id, phase: "finished", id: String(i), ...fields })) });
	await respond("listReports", { reports: [] });
	expect(screen.getByText("Blocked")).toBeVisible();
	expect(screen.getByText("Needs a decision")).toBeVisible();
	expect(container.querySelector(".turn-error")?.textContent).toBe("Missing\n  approval");
	fireEvent.click(button(/Earlier assignments/));
	expect(Array.from(container.querySelectorAll(".turn-line small"), el => el.textContent)).toEqual([
		"Blocked", "Queued", "Starting", "In progress", "Response failed", "Response interrupted",
		"Response cancelled", "Response status unknown", "Response status unknown", "Response finished",
	]);
	expect(container.querySelectorAll(".turn-line .chat-lattice")).toHaveLength(0);
	expect(screen.queryByRole("button", { name: /View turn/ })).toBeNull();
});

it("removes answered request links when the roster becomes idle before the conversation refresh", async () => {
	vi.useFakeTimers();
	const { client, respond, calls } = paired();
	const agent: Session = { ...task, id: "member", taskParentId: task.id, status: "needs_input" };
	const port = { postMessage: vi.fn(), onmessage: null };
	const replace = vi.fn();
	const view = (row: Session) => <Workspace handle={client.scope.handle} port={port}>
		<Team handle={client.scope.handle} lead={task} agents={[row]} client={client} nav={{ replace } as unknown as Navigation} />
	</Workspace>;
	const app = render(view(agent));
	const pending = { mode: "chat", sessionId: agent.id, conversationId: "chat", messages: [], turns: [],
		activities: [{ id: "q", kind: "activity", activityKind: "user_input", status: "pending", summary: "Pick a route" },
			{ id: "permission", kind: "activity", activityKind: "approval", status: "pending", summary: "Check a map" }] };
	await respond("getSessionConversation", pending);
	await respond("listCoordinationWork", { requests: [] });
	await respond("listReports", { reports: [] });
	fireEvent.click(button(/Answer question/));
	expect(replace).toHaveBeenLastCalledWith(taskRoute(task, { messageId: "q", conversationId: "chat" }, agent));
	fireEvent.click(button(/Review permission/));
	expect(replace).toHaveBeenLastCalledWith(taskRoute(task, { messageId: "permission", conversationId: "chat" }, agent));
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	const reads = calls.filter(c => c.op === "getSessionConversation");
	expect(reads).toHaveLength(2);
	app.rerender(view({ ...agent, status: "idle" }));
	expect(screen.queryByText(/Answer question/)).toBeNull();
	expect(screen.queryByText(/pending requests/)).toBeNull();
	await act(async () => reads[1].reply(pending));
	expect(screen.queryByText(/Answer question/)).toBeNull();
	app.rerender(view(agent));
	await act(() => vi.advanceTimersByTimeAsync(220));
	expect(screen.getByText(/Loading pending requests/)).toBeVisible();
	expect(screen.getByText(/Loading pending requests/)).not.toHaveClass("pane-state");
	expect(screen.queryByText(/Answer question/)).toBeNull();
});

it("restores a legacy More detail on its own host with explicit panes and appearance preferences", async () => {
	const entry = (project: string, name: string, value: unknown) =>
		[JSON.stringify([project, null, null, null, null, name]), value];
	const initial = JSON.stringify({ v: 1, handle: "Home", entries: [
		entry("", "destination", { id: project.id }), entry("", "theme", "light"), entry("", "compact", true),
		entry(project.id, "collapsed", false),
		entry(project.id, "history", [{ page: "More" }, { page: "More", detail: taskRoute(task, { tab: "Details" }) }]),
	] });
	const { view, respond, saved } = paired("Home", false, initial);
	const width = window.innerWidth;
	try {
		window.innerWidth = 692;
		render(view());
		await respond("getSession", { session: task });
		await respond("listTaskAgents", { agents: [] });
		fireEvent.click(button("Technical details"));
		expect(screen.getByText("Interface")).toBeVisible();
		expect(screen.getByRole("region", { name: "Task list" })).toBeVisible();
		expect(document.documentElement.dataset).toMatchObject({ theme: "light", density: "compact" });
		more("Hide list");
		expect(screen.queryByRole("region", { name: "Task list" })).toBeNull();
		back();
		expect(screen.getByRole("heading", { name: "Tasks" })).toBeVisible();
		expect(saved()).not.toContain('"page":"More"');
	} finally {
		window.innerWidth = width;
	}
});

it("keeps a bookmarked task behind the project chooser and returns focus to Menu", async () => {
	const home = paired();
	const projects = [project, { ...project, name: "Atlas", id: "second", folderMissing: true }];
	render(home.view(projects));
	fireEvent.click(button("Atlas · same"));
	await home.respond("listSessions", { sessions: [task] });
	fireEvent.click(button(/Site plan/));
	await home.respond("getSession", { session: task });
	await home.respond("listTaskAgents", { agents: [] });
	more("Task details");
	menu(/Switch project or host/);
	expect(button(/Atlas · same/)).toHaveAttribute("aria-pressed", "true");
	header("Search");
	fireEvent.change(screen.getByLabelText("Search projects"), { target: { value: "SECOND" } });
	expect(button(/Atlas · second/)).toHaveTextContent("Folder missing");
	expect(screen.queryByRole("button", { name: "Atlas · same" })).toBeNull();
	back();
	expect(button(/Atlas · same/)).toHaveAttribute("aria-pressed", "true");
	back();
	fireEvent.click(button("Technical details"));
	expect(screen.getByText("Interface")).toBeVisible();
	expect(button("Menu")).toHaveFocus();
	menu("Settings");
	back();
	await home.respond("getSession", { session: task });
	await home.respond("listTaskAgents", { agents: [] });
	expect(button("Menu")).toHaveFocus();
	expect(button("Technical details")).toHaveAttribute("aria-expanded", "true");
	expect(screen.getByText("Interface")).toBeVisible();
});

it("opens a task budget stop from Inbox only for the pinned task instance", async () => {
	const home = paired();
	home.inbox.manual = true;
	render(home.view());
	const stop = { kind: "cost", project: project.id, task: task.id, agent: task.id, title: "Check options",
		created: task.createdAt, agentCreated: task.createdAt, ref: "limit" };
	await home.respond("getInbox", { entries: [stop, { ...stop, project: "other", title: "Other stop" }], hasMore: false });
	fireEvent.click(button(/Atlas.*1 request/));
	await home.respond("listSessions", { sessions: [task] });
	await home.respond("listTaskGroups", { groups: [] });
	menu(/^Inbox/);
	expect(home.calls.some(call => call.op === "getTaskUsage")).toBe(false);
	expect(screen.queryByText("Other stop")).toBeNull();
	fireEvent.click(button(/Check options.*Task budget stop/));
	expect(home.calls.at(-1)).toMatchObject({ op: "getSession", args: { sessionId: task.id } });
	await home.respond("getSession", { session: { ...task, createdAt: "2026-04-01T00:00:00Z" } });
	expect(screen.getByText(/no longer available/)).toBeVisible();
	back();
	expect(button(/Check options.*Task budget stop/)).toHaveFocus();
});

it("keeps a verified refresh distinct from failure, replacement and a different query", async () => {
	const first = paired(), next = paired();
	const hook = renderHook(({ client, key }) => useLive(client, "same", key,
		async (api, signal) => (await api.read("getSession", { sessionId: key }, signal)).body.session),
		{ initialProps: { client: first.client, key: task.id } });
	expect(hook.result.current).toMatchObject({ loading: true, verified: false, refreshing: false });
	await first.respond("getSession", { session: task });
	act(() => hook.result.current.refresh());
	expect(hook.result.current).toMatchObject({ value: task, loading: true, verified: true, refreshing: true });
	const delayed = first.calls.at(-1)!;
	hook.rerender({ client: next.client, key: task.id });
	await act(async () => delayed.reply({ session: { ...task, displayName: "Old reply" } }));
	expect(hook.result.current).toMatchObject({ value: task, loading: true, verified: false, refreshing: false });
	await next.respond("getSession", { session: task });
	act(() => hook.result.current.refresh());
	await next.respond("getSession", {}, 503);
	expect(hook.result.current).toMatchObject({ value: task, verified: false, error: { status: 503 } });
	act(() => hook.result.current.refresh());
	expect(hook.result.current.verified).toBe(false);
	await next.respond("getSession", {}, 403);
	expect(hook.result.current.value).toBeUndefined();
	act(() => hook.result.current.refresh());
	await next.respond("getSession", { session: task });
	hook.rerender({ client: next.client, key: "other" });
	expect(hook.result.current.value).toBeUndefined();
	expect(hook.result.current.verified).toBe(false);
	first.client.close();
	next.client.close();
});

it("restarts session pages from the head when an ordered event crossed the first page", async () => {
	const { client, calls, respond } = paired();
	client.reconciled(0);
	const read = sessions(client, client.signal, project.id, false, 1);
	client.invalidate({ type: "session_updated", seq: "1", sessionId: task.id, projectId: project.id });
	await respond("listSessions", { sessions: [task], nextCursor: "old" });
	const next = sessions(client, client.signal, project.id, false, 2, await read);
	expect(client.writable).toBe(true);
	expect(calls.at(-1)?.args.cursor).toBe("");
	await respond("listSessions", { sessions: [{ ...task, displayName: "Fresh" }], nextCursor: "new" });
	expect(calls.at(-1)?.args.cursor).toBe("new");
	await respond("listSessions", { sessions: [] });
	expect((await next).rows.map(row => row.displayName)).toEqual(["Fresh"]);
	client.close();
});

it.each(["unchanged", "epoch", "budget", "authority", "replacement", "lock"])(
	"checks the original task during a held status refresh (%s)", async change => {
	const { client, port, calls, respond, host } = paired();
	const lead: Session = { ...task, taskLifecycle: "on_hold", interactionState: "blocked" };
	const workflow = { taskId: lead.id, lifecycle: "on_hold", revision: 4, epoch: 1, executor: "worker" };
	const budget = { taskId: lead.id, reached: false, stopPending: false, maxCostUsd: 8, revision: 1 };
	client.reconciled(0);
	render(<Workspace port={port} handle="Home"><Frame host={host} project="p" search={vi.fn()}><TaskControls client={client} lead={lead} stale={false} /></Frame></Workspace>);
	await respond("getSession", { session: lead });
	await respond("getTaskWorkflow", { task: workflow });
	await respond("getTaskCostLimit", budget);
	more("Move to active");
	const dialog = screen.getByRole("dialog");
	const confirm = within(dialog).getByRole("button", { name: "Move to active" });
	confirm.focus();
	vi.useFakeTimers();
	const event = { projectId: "same", sessionId: lead.id, type: "session_updated", seq: "1" };
	act(() => { client.invalidate(event); vi.advanceTimersByTime(600); });
	const held = calls.at(-1)!;
	expect(held.op).toBe("getTaskCostLimit");
	await respond("getSession", { session: lead });
	await respond("getTaskWorkflow", { task: workflow });
	expect(confirm).toHaveFocus();
	expect(confirm).toBeEnabled();
	fireEvent.click(confirm);
	act(() => client.invalidate({ ...event, sessionId: "another", seq: "2" }));
	await respond("getSession", { session: { ...lead, updatedAt: "later", taskAgentLocked: change === "lock",
		createdAt: change === "replacement" ? "replacement" : lead.createdAt } });
	await respond("getTaskWorkflow", { task: { ...workflow, epoch: change === "epoch" ? 2 : 1,
		executor: change === "authority" ? "queue" : workflow.executor } });
	await respond("getTaskCostLimit", { ...budget, reportedCostUsd: 2, maxCostUsd: change === "budget" ? 6 : 8 });
	await act(async () => held.reply(budget));
	const writes = calls.filter(c => c.op === "applyTaskCommand");
	if (change === "unchanged") {
		expect(writes.map(c => c.args)).toEqual([{ sessionId: lead.id, expectedRevision: 4,
			command: "release_hold", requestId: expect.any(String) }]);
		await respond("applyTaskCommand", { task: { ...workflow, lifecycle: "open", revision: 5 } });
		header("More");
		expect(button("Move to active")).toBeDisabled();
	} else {
		expect(writes).toEqual([]);
		expect(screen.getByRole("alert")).toHaveTextContent("Nothing sent");
	}
});

it.each(["pull", "retry"])("restarts Tasks from the head on %s after Load more fails", async method => {
	const { view, respond, calls, client } = paired("Home", true);
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task], nextCursor: "old" });
	const cursors = () => calls.filter(c => c.op === "listSessions").map(c => c.args.cursor);
	fireEvent.click(button("Load more"));
	expect(cursors()).toEqual(["", "old"]);
	await respond("listSessions", {}, 503);
	expect(button(/Site plan/)).toBeVisible();
	if (method === "pull") pull("tasks");
	else fireEvent.click(button("Retry"));
	expect(cursors()).toEqual(["", "old", ""]);
	await respond("listSessions", { sessions: [{ ...task, displayName: "Changed title" }], nextCursor: "fresh" });
	expect(cursors()).toEqual(["", "old", "", "fresh"]);
	await respond("listSessions", { sessions: [{ ...task, id: "other", displayName: "Second page" }] });
	expect(button(/Changed title/)).toBeVisible();
	expect(button(/Second page/)).toBeVisible();
	expect(screen.queryByText("Site plan")).toBeNull();
	client.close();
});

it("extends the held task read once and abandons its cursor when switching to Archived", async () => {
	vi.useFakeTimers();
	const { view, client, respond, calls } = paired("Home", true);
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task], nextCursor: "old" });
	const more = button("Load more");
	more.focus();
	client.invalidate();
	await act(() => vi.advanceTimersByTimeAsync(600));
	expect(more).toHaveFocus();
	expect(more).toBeEnabled();
	fireEvent.click(more);
	fireEvent.click(more);
	await respond("listSessions", { sessions: [task], nextCursor: "fresh" });
	expect(calls.filter(c => c.op === "listSessions").map(c => c.args.cursor)).toEqual(["", "", "fresh"]);
	const late = calls.at(-1)!;
	choose("Archived");
	await respond("listSessions", { sessions: [{ ...task, isTerminated: true, displayName: "Old task" }] });
	await act(async () => late.reply({ sessions: [{ ...task, id: "other" }] }));
	expect(button(/Old task/)).toBeVisible();
	expect(screen.queryByText("Site plan")).toBeNull();
	client.close();
});

it("keeps Inbox windows separate when a tap crosses a page boundary during refresh", async () => {
	const home = paired();
	home.inbox.manual = true;
	const hook = renderHook(() => useInbox(home.client));
	const page = async (n: number) => {
		expect(home.calls.at(-1)?.args.page).toBe(n);
		await home.respond("getInbox", { hasMore: true, entries: [
			{ project: "same", title: "Check queue", kind: "queue", ref: "q" + n },
		] });
	};
	await page(1);
	for (const last of [2, 3]) {
		act(() => hook.result.current.more());
		for (let n = 1; n <= last; n++) await page(n);
	}
	for (const forward of [true, false]) {
		act(() => { void hook.result.current.refreshIfIdle(); });
		expect(hook.result.current.paging).toBeFalsy();
		const move = forward ? hook.result.current.more : hook.result.current.previous!;
		act(() => { move(); move(); });
		expect(hook.result.current.paging).toBe(true);
		await page(forward ? 1 : 4);
		if (forward) await page(4);
		else for (const n of [1, 2, 3]) await page(n);
		expect(hook.result.current.value?.rows.map(e => e.ref)).toEqual(forward ? ["q4"] : ["q1", "q2", "q3"]);
	}
	home.client.close();
});

const liveHead = { sessionId: task.id, conversationId: "field", mode: "chat", controller: "busy",
	messages: [], turns: [], activities: [], oldestSequence: 20, latestSequence: 30, hasMoreBefore: true };
const chatScope = { kind: "chat" as const, owner: task.id, project: "same", instance: instance(task), draft: "reply", version: "1" };

it.each(["poll", "history"])("does not restore a denied conversation from the competing read (%s denied)", async denied => {
	vi.useFakeTimers();
	const { client, respond, calls } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	await respond("getSessionConversation", liveHead);
	await act(() => vi.advanceTimersByTimeAsync(900));
	act(() => hook.result.current.earlier());
	expect(calls).toHaveLength(3);
	const [poll, history] = calls.slice(1);
	const [blocked, late] = denied === "poll" ? [poll, history] : [history, poll];
	await act(async () => blocked.reply({}, 403));
	await act(async () => late.reply(denied === "poll" ? { ...liveHead, oldestSequence: 8 } : liveHead));
	expect(hook.result.current.error?.status).toBe(403);
	expect(hook.result.current.value).toBeUndefined();
	expect(hook.result.current.verified).toBe(false);
	act(() => hook.result.current.refresh());
	await respond("getSessionConversation", liveHead);
	expect(hook.result.current.verified).toBe(true);
	client.close();
});

it.each(["poll", "history"])("rechecks an off-page departure during history merge (%s first)", async first => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	const prompt = { kind: "message", role: "user", text: "Cancelled on Desktop", id: "m", turnId: "q", sequence: 15, revision: 1 };
	const second = { ...prompt, text: "Queued", id: "m2", turnId: "q2", sequence: 14 };
	const messages = [second, prompt];
	const turns = messages.map(m => ({ id: m.turnId, state: "queued",
		queuedPrompt: { messageId: m.id, sequence: m.sequence, revision: 1 } }));
	const older = { ...liveHead, oldestSequence: 8, messages, turns };
	await respond("getSessionConversation", { ...liveHead, turns });
	await respond("getSessionConversation", older);
	expect(hook.result.current.value?.offPage).toEqual(messages);
	await act(() => vi.advanceTimersByTimeAsync(900));
	act(() => hook.result.current.earlier());
	const [poll, history] = calls.slice(2);
	if (first === "poll") await act(async () => poll.reply(liveHead));
	await act(async () => history.reply(older));
	if (first === "history") await act(async () => poll.reply(liveHead));
	expect(hook.result.current.value?.oldestSequence).toBe(8);
	expect(hook.result.current.value?.messages).toEqual([]);
	await act(() => vi.advanceTimersByTimeAsync(900));
	await respond("getSessionConversation", liveHead);
	expect(calls.at(-1)?.args.beforeSequence).toBe(16);
	const delivered = { ...second, text: "Delivered", revision: 2 };
	await respond("getSessionConversation", { ...liveHead, oldestSequence: 5, messages: [delivered] });
	expect(hook.result.current.loading).toBeFalsy();
	expect(hook.result.current.value?.messages).toEqual([delivered]);
	expect(hook.result.current.value?.pendingDepartures).toEqual([]);
	client.close();
});

const metadataLimit = { code: "CHAT_PAGE_METADATA_LIMIT" };
const pageLimits = [
	{ status: 0, body: {}, failure: "LIMIT" },
	{ status: 409, body: metadataLimit, failure: undefined },
];

it.each(pageLimits.flatMap(error => ["poll", "history"].map(first => ({ ...error, first }))))(
	"keeps a history limit ($status) separate from the live poll ($first first)", async ({ first, status, body, failure }) => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	await respond("getSessionConversation", liveHead);
	await act(() => vi.advanceTimersByTimeAsync(900));
	act(() => hook.result.current.earlier());
	const poll = calls[1];
	if (first === "poll") await act(async () => poll.reply(liveHead));
	for (const limit of [12, 4, 1]) {
		const page = calls.at(-1)!;
		expect(page.args).toMatchObject({ beforeSequence: 20, limit });
		await act(async () => page.reply(body, status, failure));
	}
	if (first === "history") await act(async () => poll.reply(liveHead));
	expect(hook.result.current.verified).toBe(true);
	expect(hook.result.current.error).toBeUndefined();
	expect(hook.result.current.pageError).toMatchObject({ status, body, failure });
	await act(() => vi.advanceTimersByTimeAsync(900));
	expect(calls).toHaveLength(6);
	await respond("getSessionConversation", liveHead);
	expect(hook.result.current.pageError).toMatchObject({ status, body, failure });
	act(() => hook.result.current.earlier());
	expect(calls[6].args.beforeSequence).toBe(20);
	await respond("getSessionConversation", { ...liveHead, oldestSequence: 8 });
	expect(hook.result.current.pageError).toBeUndefined();
	expect(hook.result.current.value?.oldestSequence).toBe(8);
	client.close();
});

it.each(pageLimits.flatMap(error => [false, true].map(review => ({ ...error, review }))))(
	"retries smaller pages for the same owner and cursor ($status, reviewer $review)", async ({ review, status, body, failure }) => {
	const { client, calls, respond } = paired();
	const reviewer = review ? { pin: "pass", reviewId: "review", sessionId: task.id, harness: "codex",
		name: "Codex", pr: "pr", role: "primary", reports: [], status: "running" } : undefined;
	const operation = review ? "getReviewerConversation" : "getSessionConversation";
	const rejectPage = () => act(async () => calls.at(-1)!.reply(body, status, failure));
	const head = { ...liveHead, mobilePage: true, reviewId: reviewer?.reviewId };
	const hook = renderHook(() => useConversation(client, reviewer ?
		{ ...chatScope, owner: reviewer.reviewId, kind: "review", reviewer } : chatScope));
	await rejectPage();
	await respond(operation, head);
	expect(calls.map(c => c.args.limit)).toEqual([12, 4]);
	act(() => hook.result.current.earlier());
	for (const limit of [12, 4, 1]) {
		expect(calls.at(-1)?.args).toEqual({ ...(review ? { reviewId: "review" } : { sessionId: task.id }), beforeSequence: 20, limit });
		await rejectPage();
	}
	expect(hook.result.current.historyLimited).toBe(true);
	expect(hook.result.current.verified).toBe(true);
	act(() => hook.result.current.earlier());
	await rejectPage();
	await respond(operation, { ...head, oldestSequence: 16 });
	expect(hook.result.current.value?.oldestSequence).toBe(16);
	expect(hook.result.current.historyLimited).toBe(false);
	expect(calls).toHaveLength(7);
	client.close();
});

it.each([[409, "CHAT_SECTION_CHANGED"], [409, "CHAT_REVIEW_CHANGED"], [403, metadataLimit.code], [404, metadataLimit.code]])(
	"does not treat %i %s as optional history", async (status, code) => {
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	await respond("getSessionConversation", liveHead);
	act(() => hook.result.current.earlier());
	await respond("getSessionConversation", { code }, status);
	expect(calls).toHaveLength(2);
	expect(hook.result.current.verified).toBe(false);
	expect(hook.result.current.historyLimited).toBe(false);
	expect(hook.result.current.error?.status).toBe(status);
	if (status !== 409) expect(hook.result.current.value).toBeUndefined();
	client.close();
});

it.each(["poll first", "retry first", "late limit"])("keeps only the missing prefix when a wider poll overlaps a history retry (%s)", async order => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	const page = (start: number, end: number, text: string) => ({ ...liveHead, mobilePage: true, oldestSequence: start,
		messages: Array.from({ length: end - start + 1 }, (_, i) => ({ kind: "message", id: String(start + i), sequence: start + i, text })) });
	await respond("getSessionConversation", page(20, 30, "initial"));
	act(() => hook.result.current.earlier());
	for (let i = 0; i < 3; i++) await respond("getSessionConversation", metadataLimit, 409);
	expect(hook.result.current.historyLimited).toBe(true);
	act(() => hook.result.current.earlier());
	const retry = calls.at(-1)!;
	expect(retry.args.beforeSequence).toBe(20);
	await act(() => vi.advanceTimersByTimeAsync(900));
	const poll = calls.at(-1)!;
	expect(poll.args.beforeSequence).toBeUndefined();
	const deliverRetry = () => act(async () => retry.reply(page(16, 19, "history")));
	if (order === "retry first") await deliverRetry();
	await act(async () => poll.reply(page(18, 30, "live")));
	expect(hook.result.current.historyLimited).toBe(false);
	if (order === "poll first") await deliverRetry();
	if (order === "late limit") {
		await act(async () => retry.reply(metadataLimit, 409));
		for (const limit of [4, 1]) {
			expect(calls.at(-1)?.args).toMatchObject({ beforeSequence: 20, limit });
			await respond("getSessionConversation", metadataLimit, 409);
		}
	}
	const start = order === "late limit" ? 18 : 16;
	const { value, verified, historyLimited } = hook.result.current;
	expect(verified).toBe(true);
	expect(historyLimited).toBe(false);
	expect(value?.oldestSequence).toBe(start);
	expect(value?.messages).toEqual([...page(start, 17, "history").messages, ...page(18, 30, "live").messages]);
	client.close();
});

it.each(["branch", "cursor", "connection"])("forgets a failed history boundary on a new %s", async change => {
	const { client, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	await respond("getSessionConversation", liveHead);
	act(() => hook.result.current.earlier());
	for (let i = 0; i < 3; i++) await respond("getSessionConversation", metadataLimit, 409);
	expect(hook.result.current.historyLimited).toBe(true);
	if (change === "connection") act(() => client.loseContinuity());
	else act(() => { void hook.result.current.refreshIfIdle(); });
	await respond("getSessionConversation", { ...liveHead, activeBranchId: change === "branch" ? "new" : undefined,
		oldestSequence: change === "cursor" ? 18 : 20 });
	expect(hook.result.current.verified).toBe(true);
	expect(hook.result.current.historyLimited).toBe(false);
	client.close();
});

it("cancels a shrinking history read when another host opens the same conversation", async () => {
	const home = paired(), other = paired("Other");
	const hook = renderHook(client => useConversation(client, chatScope), { initialProps: home.client });
	await home.respond("getSessionConversation", liveHead);
	act(() => hook.result.current.earlier());
	await home.respond("getSessionConversation", metadataLimit, 409);
	const late = home.calls.at(-1)!;
	expect(late.args.limit).toBe(4);
	hook.rerender(other.client);
	await other.respond("getSessionConversation", liveHead);
	await act(async () => late.reply(metadataLimit, 409));
	expect(home.calls).toHaveLength(3);
	expect(other.calls).toHaveLength(1);
	expect(hook.result.current.historyLimited).toBe(false);
	expect(hook.result.current.verified).toBe(true);
	home.client.close();
	other.client.close();
});

it("stops at an oversized burst gap and retries only its boundary without skipping or duplicating rows", async () => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	const page = (start: number, count: number) => ({ ...liveHead, mobilePage: true, oldestSequence: start, latestSequence: start + count - 1,
		messages: Array.from({ length: count }, (_, i) => ({ kind: "message", id: String(start + i), sequence: start + i, text: "Part" })) });
	const sendPage = (start: number, count: number) => respond("getSessionConversation", page(start, count));
	await sendPage(20, 11);
	await act(() => vi.advanceTimersByTimeAsync(900));
	await sendPage(38, 12);
	await sendPage(33, 5);
	for (const limit of [12, 4, 1]) {
		expect(calls.at(-1)?.args).toMatchObject({ beforeSequence: 33, limit });
		await respond("getSessionConversation", metadataLimit, 409);
	}
	expect(hook.result.current.verified).toBe(true);
	expect(hook.result.current.value?.messages[0].sequence).toBe(33);
	expect(hook.result.current.historyLimited).toBe(true);
	await act(() => vi.advanceTimersByTimeAsync(900));
	await sendPage(39, 12);
	expect(calls).toHaveLength(7);
	expect(hook.result.current.historyLimited).toBe(true);
	act(() => hook.result.current.earlier());
	expect(calls.at(-1)?.args).toMatchObject({ beforeSequence: 33, limit: 12 });
	await sendPage(21, 12);
	expect(hook.result.current.value?.messages.map(m => m.sequence)).toEqual(Array.from({ length: 30 }, (_, i) => i + 21));
	expect(hook.result.current.historyLimited).toBe(false);
	client.close();
});

const implementation: Session = { ...task, taskType: "implementation", taskLifecycle: "open", hasActiveTaskAgent: true,
	taskEligibility: { ...task.taskEligibility, implementationReview: true, autoMerge: true } };
const policy = { taskId: task.id, revision: 0, enabled: false, owner: "task", state: "off", reason: "" };
const setting = (name: string) => screen.getByRole("switch", { name });
async function settings(lead = implementation, merge = {}, review = {}) {
	const phone = paired();
	phone.client.reconciled(0, [project]);
	render(<TaskSettings lead={lead} row={lead} client={phone.client} open close={vi.fn()}
		stale={false} refreshTask={vi.fn()} />);
	await phone.respond("getSession", { session: { ...lead, ...review } });
	await phone.respond("getTaskAutoMerge", { ...policy, ...merge });
	return phone;
}

const roster = { reviewers: [
	{ id: "primary", harness: "codex", disabled: false, agentConfig: { model: "ridge", effort: "low", useMemories: true } },
	{ id: "additional-1", harness: "claude-code", disabled: false, agentConfig: { model: "ridge" } },
] };
const reviewerAgents = { agents: ["codex", "claude-code"].map(id => ({
	id, installation: { state: "installed" }, authentication: { state: "configured" },
})) };
const reviewerModels = { agentId: "codex", models: [{ id: "ridge", efforts: ["low", "high"] }] };
async function openReviewers() {
	const phone = await settings();
	fireEvent.click(button("Reviewers"));
	await phone.respond("getTaskReviewerSettings", { ...roster, mode: "native" });
	await phone.respond("getAgentReadiness", reviewerAgents);
	await phone.respond("getAgentModels", reviewerModels);
	return phone;
}

it.each(["panel", "reserved"])("explains and protects a %s workflow roster", async mode => {
	const { respond, calls } = await settings();
	fireEvent.click(button("Reviewers"));
	await respond("getTaskReviewerSettings", { ...roster, mode });
	expect(screen.getByText(mode === "panel" ? /workflow pins/i : /workflow review is running/i)).toBeVisible();
	expect(screen.getByText(/project worker permissions/i)).toHaveTextContent(/configured memories/);
	expect(screen.queryByRole("button", { name: "Add supporting reviewer" })).toBeNull();
	expect(screen.queryByRole("button", { name: "Apply" })).toBeNull();
	expect(screen.queryByLabelText("Primary reviewer model")).toBeNull();
	expect(calls.some(r => r.op.startsWith("set"))).toBe(false);
});

it("checks for a new workflow reservation before saving a reviewer edit", async () => {
	const { respond, calls } = await openReviewers();
	fireEvent.click(button(/^Supporting reviewer 1/));
	fireEvent.click(setting("Require supporting reviewer 1"));
	fireEvent.click(button("Apply"));
	await respond("getSession", { session: implementation });
	await respond("getTaskReviewerSettings", { ...roster, mode: "reserved" });
	expect(screen.getByText(/workflow review is running/i)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	expect(calls.some(r => r.op.startsWith("set"))).toBe(false);
});

it("applies one complete reviewer edit while Auto Review is off, preserving IDs and skipped slots", async () => {
	const { calls, respond } = await openReviewers();
	expect(button("Apply")).toBeDisabled();
	fireEvent.change(screen.getByLabelText("Primary reviewer effort"), { target: { value: "high" } });
	fireEvent.click(button(/^Supporting reviewer 1/));
	fireEvent.click(setting("Require supporting reviewer 1"));
	expect(screen.getByText(/releases the primary reviewer/)).toBeVisible();
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.change(screen.getByLabelText("Supporting reviewer 2"), { target: { value: "claude-code" } });
	const apply = button("Apply");
	act(() => { apply.click(); apply.click(); });
	await respond("getSession", { session: implementation });
	await respond("getAgentModels", reviewerModels);
	await respond("getTaskReviewerSettings", roster);
	const writes = calls.filter(r => r.op.startsWith("set"));
	expect(writes).toHaveLength(1);
	expect(writes[0]).toMatchObject({ op: "setTaskReviewerSettings", args: { sessionId: implementation.id, reviewers: [
		{ ...roster.reviewers[0], agentConfig: { ...roster.reviewers[0].agentConfig, effort: "high" } },
		{ ...roster.reviewers[1], disabled: true },
		{ id: expect.stringMatching(/^[0-9a-f-]{36}$/), harness: "claude-code", disabled: false, agentConfig: {} },
	] } });
	await respond("setTaskReviewerSettings", { reviewers: writes[0].args.reviewers });
	expect(screen.queryByRole("dialog", { name: "Reviewers" })).toBeNull();
	expect(setting("Auto Review")).toHaveAttribute("aria-checked", "false");
});

it("refuses to replace reviewers changed on desktop during an edit", async () => {
	const { calls, respond } = await openReviewers();
	fireEvent.click(button(/^Supporting reviewer 1/));
	fireEvent.click(setting("Require supporting reviewer 1"));
	fireEvent.click(button("Apply"));
	await respond("getSession", { session: implementation });
	const changed = { reviewers: [{ ...roster.reviewers[0], agentConfig: { model: "another" } }, roster.reviewers[1]] };
	await respond("getTaskReviewerSettings", changed);
	await respond("getTaskReviewerSettings", changed);
	await respond("getAgentReadiness", reviewerAgents);
	expect(screen.getByText(/Reviewers changed on the host/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
	expect(calls.some(r => r.op.startsWith("set"))).toBe(false);
});

it("rechecks reviewers after a lost reply without replaying the write", async () => {
	const { calls, respond } = await openReviewers();
	fireEvent.click(button(/^Supporting reviewer 1/));
	fireEvent.click(setting("Require supporting reviewer 1"));
	fireEvent.click(button("Apply"));
	await respond("getSession", { session: implementation });
	await respond("getTaskReviewerSettings", roster);
	await respond("setTaskReviewerSettings", {}, 502);
	expect(button("Apply")).toBeDisabled();
	await respond("getTaskReviewerSettings", { reviewers: [roster.reviewers[0], { ...roster.reviewers[1], disabled: true }] });
	await respond("getAgentReadiness", reviewerAgents);
	expect(screen.getByText("The host now shows your changes.")).toBeVisible();
	expect(screen.queryByText(/Save unconfirmed/)).toBeNull();
	expect(calls.filter(r => r.op.startsWith("set"))).toHaveLength(1);
});

it("rejects ambiguous reviewer identities before offering a replacement", async () => {
	const { respond } = await settings();
	fireEvent.click(button("Reviewers"));
	await respond("getTaskReviewerSettings", { reviewers: [roster.reviewers[0], roster.reviewers[0]] });
	expect(screen.getByText(/Couldn’t check the reviewers/)).toBeVisible();
	expect(button("Apply")).toBeDisabled();
});

it("discards a press when only the policy revision changes, then accepts a new activation", () => {
	const change = vi.fn();
	const toggle = (revision: number) => <SettingSwitch label="Auto Merge PRs" enabled revision={revision}
		disabled={false} help="Merge tracked PRs" change={change} />;
	const view = render(toggle(0));
	const control = setting("Auto Merge PRs");
	fireEvent.pointerDown(control);
	view.rerender(toggle(1));
	fireEvent.click(control);
	expect(change).not.toHaveBeenCalled();
	fireEvent.click(control);
	expect(change).toHaveBeenCalledExactlyOnceWith(false);
});

it("discards a held Space activation when Desktop changes Auto Review", () => {
	const change = vi.fn();
	const toggle = (enabled: boolean) => <SettingSwitch label="Auto Review" enabled={enabled}
		disabled={false} help="Review tracked PRs" change={change} />;
	const view = render(toggle(true));
	const control = setting("Auto Review");
	fireEvent.keyDown(control, { key: " " });
	view.rerender(toggle(false));
	fireEvent.keyUp(control, { key: " " });
	fireEvent.click(control);
	expect(change).not.toHaveBeenCalled();
});

it("uses Desktop’s legacy Implementation default and excludes other task types and orchestrators", async () => {
	const legacy = { ...implementation, taskType: undefined, taskEligibility: undefined } as unknown as Session;
	expect(hasTaskSettings({ lead: legacy, row: legacy })).toBe(true);
	for (const lead of [task, { ...task, taskType: "pr_review" as const }, { ...implementation, kind: "orchestrator" }])
		expect(hasTaskSettings({ lead, row: lead })).toBe(false);
	await settings(legacy);
	expect(setting("Auto Review")).toBeEnabled();
	expect(setting("Auto Merge PRs")).toBeEnabled();
});

it.each([{ taskId: "other" }, { enabled: null }, { owner: "unknown" }, { state: "unknown" },
	{ revision: undefined }, { revision: -1 }, { revision: 0.5 }, { revision: 2 ** 53 }])(
	"never treats a missing or mismatched setting as Off (%j)", async invalid => {
		const { calls } = await settings(implementation, invalid, { autoReviewEnabled: undefined });
		expect(screen.queryAllByRole("switch")).toHaveLength(0);
		expect(screen.getByText("Auto Merge unavailable")).toBeVisible();
		expect(screen.getByText("Auto Review unavailable")).toBeVisible();
		expect(calls.map(c => c.op).sort()).toEqual(["getSession", "getTaskAutoMerge"]);
	});

it.each(["completed", "on_hold", "archived"] as const)("keeps task-owned revocation available when %s", async taskLifecycle => {
	await settings({ ...implementation, taskLifecycle, interactionState: "blocked" }, { enabled: true, state: "blocked" });
	expect(setting("Auto Merge PRs")).toBeEnabled();
	expect(setting("Auto Review")).toBeDisabled();
});

it.each([
	{ taskOperationId: "active" }, { taskEligibility: task.taskEligibility }, { interactionState: undefined },
])("blocks ineligible task writes (%j)", async restriction => {
	const { calls } = await settings({ ...implementation, ...restriction }, { enabled: "taskOperationId" in restriction });
	for (const control of screen.getAllByRole("switch")) {
		expect(control).toBeDisabled();
		fireEvent.click(control);
	}
	expect(calls).toHaveLength(2);
});

it.each([{ createdAt: "2026-02-01T00:00:00Z" }, { taskOperationId: "op" }, { autoReviewEnabled: true }])(
	"rechecks session identity, permission and the reviewed value before sending (%j)", async change => {
		const { calls, respond } = await settings();
		fireEvent.click(setting("Auto Review"));
		await respond("getSession", { session: { ...implementation, ...change } });
		expect(screen.getByRole("alert")).toHaveTextContent("Nothing sent");
		expect(calls.some(c => c.op.startsWith("set"))).toBe(false);
	});

it("reads after an ambiguous Auto Review response and blocks duplicate taps until verified", async () => {
	const { calls, respond } = await settings();
	const toggle = setting("Auto Review");
	fireEvent.click(toggle);
	await respond("getSession", { session: implementation });
	await respond("setSessionAutoReview", { session: { ...implementation, id: "other", autoReviewEnabled: true } });
	expect(screen.getByRole("alert")).toHaveTextContent("Save unconfirmed");
	expect(toggle).toBeDisabled();
	fireEvent.click(toggle);
	await respond("getSession", { session: { ...implementation, autoReviewEnabled: true } });
	expect(toggle).toBeEnabled();
	expect(toggle).toHaveAttribute("aria-checked", "true");
	expect(calls.filter(c => c.op.startsWith("set")).map(c => c.args)).toEqual([{ sessionId: task.id, enabled: true }]);
});

it.each([
	{ createdAt: "new" }, { taskParentId: "root" }, { taskType: "implementation" },
	{ taskOperationId: "hold" }, { queueOwned: true }, { hasActiveTaskAgent: true },
	{ taskLifecycle: "on_hold" }, { taskCostLimitReached: true }, { provisionState: "provisioning" },
	{ workflow: { revision: 0 } }, { workflow: { revision: 1.5 } }, { workflow: { taskId: "other" } },
	{ workflow: { operation: { phase: "stopping" } } }, { budget: { groupResumeRequired: true } },
])("rechecks the confirmed Planning lead before switching %j", async ({ workflow, budget, ...patch }) => {
	const { view, respond, client, calls } = paired();
	client.reconciled(0);
	const lead = { ...task, taskLifecycle: "open" };
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [lead] });
	fireEvent.click(button(/Site plan/));
	await respond("getSession", { session: lead });
	await respond("listTaskAgents", { agents: [] });
	more("Task details");
	await respond("getSession", { session: lead });
	await respond("getTaskCostLimit", { taskId: lead.id, revision: 0, reached: false, stopPending: false });
	await respond("getTaskWorkflow", { task: { taskId: lead.id, revision: 8, epoch: 1, lifecycle: "open" } });
	more("Switch to Implementation");
	fireEvent.click(button("Switch to Implementation"));
	await respond("getSession", { session: { ...lead, ...patch } });
	await respond("listTaskAgents", { agents: [] });
	await respond("getTaskCostLimit", { taskId: lead.id, revision: 0, reached: false, stopPending: false, ...budget });
	await respond("getTaskWorkflow", { task: { taskId: lead.id, revision: 8, epoch: 1, lifecycle: "open", ...workflow } });
	expect(await screen.findByRole("alert")).toBeVisible();
	expect(calls.map(call => call.op).filter(op => !/^(get|list)/.test(op))).toEqual([]);
});

it("releases the pressed list order on activation before Back", async () => {
	const home = paired();
	const app = render(home.view());
	fireEvent.click(button(/Atlas/));
	const other = { ...task, id: "second", displayName: "Other plan" };
	const names = () => [...app.container.querySelectorAll(".task-row strong")].map(el => el.textContent);
	await home.respond("listSessions", { sessions: [task, other] });
	const reads = () => home.calls.filter(c => c.op === "listSessions").length;
	const before = reads();
	pull("tasks");
	await waitFor(() => expect(reads()).toBeGreaterThan(before));
	const row = button(/Site plan/);
	fireEvent.pointerDown(row, { pointerId: 1, isPrimary: true });
	await home.respond("listSessions", { sessions: [other, task], taskCounts: { active: 2, onHold: 0, completed: 0 } });
	expect(names()).toEqual(["Site plan", "Other plan"]);
	// The click can commit while the pointer release is still deferred.
	fireEvent.click(row);
	await home.respond("getSession", { session: task });
	back();
	expect(names()).toEqual(["Other plan", "Site plan"]);
	expect(button(/Site plan/)).toHaveFocus();
	home.client.close();
});

it("uses project task order on refresh and keeps genuine decisions above a resolved queue interruption", async () => {
	const home = paired();
	home.inbox.manual = true;
	const app = render(home.view());
	fireEvent.click(button(/Atlas/));
	const old = { ...task, status: "needs_input", queueRequestResolved: true };
	const active = { ...task, id: "lead", displayName: "Delegated", hasActiveTaskAgent: true };
	const done = { ...task, id: "done", displayName: "Finished", isPinned: true, taskLifecycle: "completed" };
	const held = { ...task, id: "park", displayName: "Parked", taskLifecycle: "on_hold" };
	const review = { ...task, id: "review", displayName: "Review", status: "review_pending" };
	const request = { task: task.id, created: task.createdAt, agent: task.id, agentCreated: task.createdAt, chat: true,
		project: task.projectId, title: task.displayName, ref: "tool", kind: "approval" };
	await home.respond("getInbox", { hasMore: false, entries: [{ ...request, kind: "blocked" }, request, request] });
	await home.respond("listSessions", { sessions: [done, held, old, review, active] });
	const names = () => [...app.container.querySelectorAll(".task-row strong")].map(el => el.textContent);
	expect(names()).toEqual(["Delegated", "Review", "Site plan", "Parked", "Finished"]);
	expect(home.calls.find(c => c.op === "listSessions")?.args).toMatchObject({ sort: "tasks", limit: 40 });
	expect(screen.getByRole("heading", { name: "Active 3" })).toBeVisible();
	expect(button(/Site plan/)).toHaveTextContent("Review tool request");
	expect(button(/Site plan/).querySelector("svg.attention")).toBeInTheDocument();
	fireEvent.click(button(/Delegated/));
	await home.respond("getSession", { session: active });
	back();
	expect(button(/Delegated/)).toHaveFocus();
	const reads = () => home.calls.filter(c => c.op === "listSessions").length;
	const before = reads();
	pull("tasks");
	await waitFor(() => expect(reads()).toBeGreaterThan(before));
	await home.respond("listSessions", { sessions: [{ ...done, taskLifecycle: "open", status: "working" }, active, review, old, held],
		taskCounts: { active: 4, onHold: 1, completed: 81 }, nextCursor: "tail" });
	expect(names()[0]).toBe("Finished");
	expect(screen.getByRole("heading", { name: "Active 4" })).toBeVisible();
	home.client.close();
});

it.each([
	{ active: { value: 1 }, onHold: 0, completed: 0 },
	{ active: 8, onHold: -1, completed: 0 },
	{ active: 8, onHold: 0, completed: 1.5 },
	{ active: 8, onHold: 0 },
])("keeps the loaded rows usable when task counts are malformed %j", async taskCounts => {
	const { client, view, respond } = paired();
	render(view());
	fireEvent.click(button(/Atlas/));
	await respond("listSessions", { sessions: [task], taskCounts });
	expect(screen.getByRole("heading", { name: "Active 1" })).toBeVisible();
	expect(button(/Site plan/)).toBeVisible();
	client.close();
});

const requestAgent = { ...task, id: "helper", createdAt: "2026-01-02T00:00:00Z", taskParentId: task.id };
const question = { task: task.id, created: task.createdAt, agent: requestAgent.id, agentCreated: requestAgent.createdAt,
	chat: true, project: task.projectId, title: task.displayName, kind: "user_input", ref: "crossing" };
const permission = { ...question, agent: task.id, agentCreated: task.createdAt, kind: "approval", ref: "verify" };

async function requestsInTasks(entries: object[]) {
	const home = paired();
	home.client.reconciled(0);
	home.inbox.manual = true;
	render(home.view());
	fireEvent.click(button(/Atlas/));
	await home.respond("listTaskGroups", { groups: [] });
	await home.respond("listSessions", { sessions: [task] });
	await home.respond("getInbox", { entries, hasMore: false });
	return home;
}

it.each([question, permission])("pins the first $kind in Tasks to its actual owner and earlier activity", async request => {
	const home = await requestsInTasks([{ ...request, created: requestAgent.createdAt }, { ...request, project: "other" },
		request, request === question ? permission : question]);
	const opener = button(request === question ? /Answer question/ : /Review tool request/);
	fireEvent.click(opener);
	await home.respond("getSession", { session: task });
	await home.respond("listTaskAgents", { agents: [requestAgent] });
	const conversation = { sessionId: request.agent, mode: "chat", conversationId: "branch", controller: "busy",
		turns: [{ id: "turn", state: "running" }], messages: [], activities: [] };
	await home.respond("getSessionConversation", { ...conversation, oldestSequence: 10, latestSequence: 10,
		hasMoreBefore: true, messages: [{ id: "latest", kind: "message", role: "assistant", text: "Latest update", sequence: 10 }] });
	expect(home.calls.filter(c => c.op === "getSessionConversation").map(c => c.args)).toEqual([
		{ sessionId: request.agent, limit: 12 }, { sessionId: request.agent, limit: 12, beforeSequence: 10 },
	]);
	await home.respond("getSessionConversation", { ...conversation, oldestSequence: 9, latestSequence: 9, activities: [
		{ kind: "activity", activityKind: request.kind, id: request.ref, requestId: "one", turnId: "turn", status: "pending",
			revision: 1, sequence: 9, summary: "Pinned decision" },
	] });
	expect(screen.getByText("Pinned decision").closest("[data-anchor]")).toHaveAttribute("data-anchor", request.ref);
	expect(opener).toHaveAttribute("aria-pressed", "true");
	back();
	expect(opener).toHaveFocus();
	expect(home.calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
	home.client.close();
});

it.each(["removed", "reused", "other parent"])("refuses the %s child instead of opening a different chat", async reason => {
	const home = await requestsInTasks([question]);
	fireEvent.click(button(/Answer question/));
	await home.respond("getSession", { session: task });
	await home.respond("listTaskAgents", { agents: reason === "removed" ? [] : [
		reason === "reused" ? { ...requestAgent, createdAt: task.createdAt } : { ...requestAgent, taskParentId: "other" },
	] });
	expect(screen.getByText(/task or agent is no longer available/)).toBeVisible();
	expect(home.calls.some(c => c.op.includes("Conversation"))).toBe(false);
	home.client.close();
});

it.each(["failed", "partial", "wrong kind"])("retires the action when Inbox and Chat disagree (%s)", async reason => {
	vi.useFakeTimers();
	const home = await requestsInTasks([permission]);
	fireEvent.click(button(/Review tool request/));
	await home.respond("getSession", { session: task });
	await home.respond("listTaskAgents", { agents: [] });
	await home.respond("getSessionConversation", { sessionId: task.id, mode: "chat", conversationId: "main", controller: "busy",
		turns: [{ id: "turn", state: "running" }], messages: [], latestSequence: 2, oldestSequence: 2, activities: [
			{ kind: "activity", activityKind: reason === "wrong kind" ? "user_input" : "approval", id: permission.ref,
				requestId: "req", turnId: "turn", status: "pending", revision: 1, sequence: 2, summary: "Review survey", detail: {
					commandScopeComplete: true, method: "item/commandExecution/requestApproval", rawCommand: "make check", cwd: "/lab",
					decisions: [{ id: "accept", kind: "allow_once" }, { id: "decline", kind: "reject_once" }],
				} },
		] });
	if (reason !== "wrong kind") {
		fireEvent.click(button("Allow once"));
		expect(screen.getByRole("dialog")).toBeVisible();
		async function refresh(seq: number) {
			home.client.invalidate({ seq: String(seq), projectId: "other", sessionId: "worker", type: "session_updated" });
			await act(() => vi.advanceTimersByTimeAsync(600));
			expect(home.calls.filter(c => c.op === "getInbox")).toHaveLength(seq + 1);
		}
		await refresh(1);
		await home.respond("getInbox", { entries: [], hasMore: false });
		expect(screen.getByText(/request is no longer open/)).toBeVisible();
		expect(screen.queryByRole("dialog")).toBeNull();
		// Leave the next busy Chat read pending while the host index refreshes.
		await refresh(2);
		expect(home.calls.filter(c => c.op === "getSessionConversation")).toHaveLength(2);
		await home.respond("getInbox", { entries: [{ ...permission, ref: "other" }], hasMore: true }, reason === "failed" ? 503 : 200);
		expect(screen.queryByRole("button", { name: "Allow once" })).toBeNull();
		expect(screen.getByText(/request is no longer open/)).toBeVisible();
		await refresh(3);
		await home.respond("getInbox", { entries: [permission], hasMore: true });
		expect(button("Allow once")).toBeEnabled();
	} else expect(screen.getByText(/request has changed/)).toBeVisible();
	expect(screen.queryByRole("dialog")).toBeNull();
	if (reason === "wrong kind") expect(screen.queryByRole("button", { name: "Allow once" })).toBeNull();
	expect(home.calls.every(c => /^(get|list)/.test(c.op))).toBe(true);
	home.client.close();
});

it("stitches a burst across a projected activity and a simultaneous earlier page without repeating a sequence", async () => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	const page = (start: number, count: number) => ({ ...liveHead, mobilePage: true, oldestSequence: start, latestSequence: start + count - 1,
		messages: Array.from({ length: count }, (_, i) => ({ kind: "message", id: String(start + i), sequence: start + i, text: "Part" })) });
	await respond("getSessionConversation", page(20, 11));
	act(() => hook.result.current.earlier());
	await act(() => vi.advanceTimersByTimeAsync(900));
	const [, history, poll] = calls;
	await act(async () => poll.reply(page(33, 12)));
	expect(calls[3].args.beforeSequence).toBe(33);
	await act(async () => history.reply(page(8, 12)));
	await act(async () => calls[3].reply({ ...page(31, 1), activities: [{ kind: "activity", id: "run", activityKind: "command", sequence: 32,
		bodyRef: { token: "b".repeat(64), format: "output", bytes: 900000 } }] }));
	const chat = hook.result.current.value!;
	expect([...chat.messages, ...chat.activities].map(m => m.sequence).sort((a, b) => a - b)).toEqual(Array.from({ length: 37 }, (_, i) => i + 8));
	expect(calls).toHaveLength(4);
	client.close();
});

it.each(pageLimits)("keeps an oversized refresh ($status) unverified until explicit recovery", async ({ status, body, failure }) => {
	vi.useFakeTimers();
	const { client, calls, respond } = paired();
	const hook = renderHook(() => useConversation(client, chatScope));
	await respond("getSessionConversation", liveHead);
	await act(() => vi.advanceTimersByTimeAsync(900));
	for (const limit of [12, 4, 1]) {
		expect(calls.at(-1)?.args.limit).toBe(limit);
		await act(async () => calls.at(-1)!.reply(body, status, failure));
	}
	act(() => client.invalidate());
	await act(() => vi.advanceTimersByTimeAsync(30000));
	expect(calls).toHaveLength(4);
	expect(hook.result.current.verified).toBe(false);
	expect(hook.result.current.value?.conversationId).toBe("field");
	act(() => hook.result.current.refresh());
	await respond("getSessionConversation", { ...liveHead, mobilePage: true });
	expect(hook.result.current.verified).toBe(true);
	client.close();
});

const schedule = {
	id: "morning", projectId: "same", displayName: "Morning survey", createdAt: task.createdAt, kind: "worker",
	prompt: "Review the map", enabled: true, timezone: "Australia/Brisbane", nextRunAt: task.updatedAt,
	rrule: "DTSTART;TZID=Australia/Brisbane:20260101T010000\nRRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;BYHOUR=8;BYMINUTE=30",
};
const occurrence = { id: "first", automationId: "morning", status: "completed", scheduledFor: task.createdAt, sessionId: task.id };

it("restarts schedule pagination on a new connection and discards retired cursors and late pages", async () => {
	const first = paired(), next = paired("Home", false, "", "new");
	const app = render(first.view());
	fireEvent.click(button(/Atlas/));
	menu("Automations");
	expect(await screen.findByText("Loading automations…")).toBeVisible();
	await first.respond("listAutomations", { automations: [schedule], nextCursor: "old" });
	fireEvent.click(button("Load more automations"));
	expect(first.calls.at(-1)?.args.cursor).toBe("old");
	app.rerender(first.view(undefined, true, next.client));
	const calls = () => next.calls.filter(c => c.op === "listAutomations").map(c => c.args.cursor);
	expect(calls()).toEqual([""]);
	await first.respond("listAutomations", { automations: [{ ...schedule, id: "removed", displayName: "Retired" }] });
	await next.respond("listAutomations", { automations: [schedule], nextCursor: "fresh" });
	expect(calls()).toEqual(["", "fresh"]);
	await next.respond("listAutomations", { automations: [{ ...schedule, id: "paused", enabled: false, displayName: "Weekend" }] });
	expect(screen.queryByText("Retired")).toBeNull();
	expect(button(/Weekend/)).toBeVisible();
	await act(async () => next.client.close());
	app.rerender(first.view(undefined, false));
	expect(screen.getByText(/Last known automations/)).toBeVisible();
});

it("distinguishes unsupported, empty, malformed and mismatched project schedules", async () => {
	const a = paired(), b = paired("Other");
	const app = render(a.view());
	fireEvent.click(button(/Atlas/));
	menu("Automations");
	await a.respond("listAutomations", {}, 501);
	expect(screen.getByText("Automations unavailable")).toBeVisible();
	app.rerender(b.view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await b.respond("listAutomations", { automations: [{ ...schedule, projectId: "a..b" }] });
	expect(screen.getByText(/invalid data/)).toBeVisible();
	fireEvent.click(button("Retry automations"));
	await b.respond("listAutomations", { automations: [] });
	expect(screen.getByText("No automations yet")).toBeVisible();
	fireEvent.change(screen.getByRole("combobox", { name: "Project" }), { target: { value: "same" } });
	expect(b.calls.at(-1)?.args).toEqual({ projectId: "same", cursor: "", limit: 25 });
	await b.respond("listAutomations", { automations: [{ ...schedule, projectId: "other" }] });
	expect(screen.getByText(/invalid data/)).toBeVisible();
	fireEvent.click(button("Retry automations"));
	await b.respond("listAutomations", { automations: [schedule], nextCursor: "../bad" });
	expect(screen.queryByText("Morning survey")).toBeNull();
	fireEvent.click(button("Retry automations"));
	await b.respond("listAutomations", { automations: [schedule] });
	fireEvent.click(button(/Morning survey/));
	await b.respond("getAutomation", { automation: { ...schedule, createdAt: "2026-01-02T00:00:00Z" } });
	expect(screen.getByText(/invalid data/)).toBeVisible();
	expect(screen.queryByText(schedule.prompt)).toBeNull();
});

it("keeps paused instructions on failed history and refuses a mismatched run or standalone session", async () => {
	const { view, respond, calls } = paired();
	render(view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	const paused = { ...schedule, enabled: false, rrule: "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29", latestRun: occurrence };
	await respond("listAutomations", { automations: [paused] });
	expect(calls.findLast(call => call.op === "listAutomations")?.args).toEqual({ limit: 25, cursor: "" });
	fireEvent.click(button(/Morning survey/));
	await respond("getAutomation", { automation: paused });
	expect(screen.getByText("No upcoming runs")).toBeVisible();
	expect(screen.getByText(paused.rrule + " · " + paused.timezone)).toBeVisible();
	fireEvent.click(button("All activity"));
	await respond("listAutomationRuns", {}, 503);
	fireEvent.click(button("Retry run history"));
	await respond("listAutomationRuns", { runs: [{ ...occurrence, automationId: "different" }] });
	expect(screen.getByText(/invalid data/)).toBeVisible();
	fireEvent.click(button("Overview"));
	expect(screen.getByText(schedule.prompt)).toBeVisible();
	fireEvent.click(button("Activity"));
	await respond("listAutomationRuns", { runs: [occurrence] });
	fireEvent.click(button(/Completed · Session ended/));
	await respond("getSession", { session: { ...task, projectId: "" } });
	expect(screen.getByText(/linked session is unavailable/)).toBeVisible();
	expect(screen.queryByText("Open linked session")).toBeNull();
	back();
	fireEvent.click(button(/Completed · Session ended/));
	await respond("getSession", { code: "SESSION_NOT_FOUND" }, 404);
	expect(screen.getByText(/linked session is unavailable/)).toBeVisible();
});

it("keeps an open run pinned across reconnect and declines a reused session ID", async () => {
	const a = paired(), b = paired("Home", false, "", "replacement");
	const app = render(a.view());
	fireEvent.click(button(/Atlas/));
	menu("Automations");
	const automation = { ...schedule, latestRun: occurrence };
	await a.respond("listAutomations", { automations: [automation] });
	fireEvent.click(button(/Morning survey/));
	await a.respond("getAutomation", { automation });
	fireEvent.click(button(/Completed · Session ended/));
	await a.respond("getSession", { session: task });
	expect(button(/Open linked session/)).toBeVisible();
	app.rerender(a.view(undefined, true, b.client));
	expect(screen.queryByText("Open linked session")).toBeNull();
	await b.respond("getAutomation", { automation });
	await b.respond("getSession", { session: { ...task, createdAt: "2026-01-02T00:00:00Z" } });
	expect(screen.queryByText("Open linked session")).toBeNull();
	expect(screen.getByText(/linked session is unavailable/)).toBeVisible();
});

it("reaches an empty automation library on a host with no projects", async () => {
	const { view, respond, calls } = paired();
	render(view([]));
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	expect(calls.findLast(call => call.op === "listAutomations")?.args).toEqual({ limit: 25, cursor: "" });
	await respond("listAutomations", { automations: [] });
	expect(screen.getByText("No automations yet")).toBeVisible();
});

it("keeps the latest matching run in an open sheet after disconnect without enabling its session", async () => {
	vi.useFakeTimers();
	const { view, respond, client } = paired();
	const app = render(view());
	fireEvent.click(button(/Atlas/));
	menu("Automations");
	const automation = { ...schedule, latestRun: { ...occurrence, status: "running" } };
	await respond("listAutomations", { automations: [automation] });
	fireEvent.click(button(/Morning survey/));
	await respond("getAutomation", { automation });
	fireEvent.click(button(/Running/));
	await respond("getSession", { session: task });
	const sheet = within(screen.getByRole("dialog", { name: /Automation run/ }));
	expect(sheet.getByText("Running")).toBeVisible();
	await act(async () => { client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await respond("getAutomation", { automation: { ...schedule, latestRun: { ...occurrence, finishedAt: "2026-01-01T00:02:00Z" } } });
	expect(sheet.getByText("Completed · Session ended")).toBeVisible();
	expect(sheet.getByText("Finished")).toBeVisible();
	expect(sheet.getByText("Open linked session")).toBeVisible();
	app.rerender(view(undefined, false));
	expect(sheet.getByText("Completed · Session ended")).toBeVisible();
	expect(sheet.getByText("Finished")).toBeVisible();
	expect(sheet.queryByText("Open linked session")).toBeNull();
});

it.each([
	{ scenario: "older released run", released: true, recoverable: true },
	{ scenario: "without run details", runDetail: false, recoverable: true },
	{ scenario: "cleared", checkpointGeneration: 4, recoverable: false },
	{ scenario: "renamed", checkpointName: "next.txt", recoverable: false },
	{ scenario: "saved", status: "saved", recoverable: false },
])("offers checkpoint recovery only for a matching failed save ($scenario)", async ({
	released, runDetail = true, checkpointName = "cursor.txt", checkpointGeneration = 3, status = "failed", recoverable,
}) => {
	const { view, respond } = paired("Home", false, "", "g", true);
	const failed = { ...occurrence, status: "failed", stage: "checkpoint-finalize", attemptCount: 1,
		checkpoint: { name: "cursor.txt", generation: 3, status } };
	const manual = { ...occurrence, id: "manual", source: "manual", attemptCount: 1,
		scheduledFor: "2026-01-01T00:05:00Z", finishedAt: "2026-01-01T00:06:00Z" };
	const runs = released ? [manual, { ...failed, releasedFrom: 1, finishedAt: "2026-01-01T00:08:00Z" }] : [failed];
	const row = { ...schedule, target: "standalone", projectId: "", revision: 1, checkpointName, checkpointGeneration, latestRun: runs[0] };
	render(view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await respond("listAutomations", { automations: [row] });
	fireEvent.click(button(/Morning survey/));
	await respond("getAutomation", { automation: row });
	await respond("getAutomationCapabilities", { runDetail, checkpointMaxBytes: 262144 });
	await respond("listAutomationRuns", { runs });
	expect(!!screen.queryByRole("button", { name: /^Review save/ })).toBe(recoverable);
});

it.each([["Completed", "All"], ["Manual", "Manual"], ["Outcome unknown", "Outcome unknown"]])(
	"restores the host-wide Runs filter %s as %s", async (savedFilter, selected) => {
		const key = JSON.stringify([project.id, null, null, "automation/feed", null, "status"]);
		const initial = JSON.stringify({ v: 1, handle: "Home", draftSchema: 2, entries: [[key, savedFilter]] });
		const { view, respond } = paired("Home", false, initial, "g", true);
		const run = { ...occurrence, source: "manual", attemptCount: 1 };
		render(view());
		fireEvent.click(button(/Atlas/));
		menu("Automations");
		await respond("getAutomationCapabilities", { runControls: true, runDetail: true });
		await respond("listAutomations", { automations: [schedule] });
		fireEvent.click(button("Runs"));
		await respond("listHostAutomationRuns", { runs: [run] });
		await respond("getAutomationRun", { run });
		expect(button(/Morning survey.*Outcome unknown/)).toBeVisible();
		fireEvent.click(button(selected === "All" ? "All runs" : selected));
		const sheet = within(screen.getByRole("dialog", { name: "Filter runs" }));
		expect(sheet.getByRole("button", { name: selected, pressed: true })).toBeVisible();
	},
);

it("resolves new Library and Runs outcomes while an automation is open beside the list", async () => {
	const width = window.innerWidth;
	try {
		window.innerWidth = 920;
		const { view, respond, calls } = paired("Home", false, "", "g", true);
		const caps = { runDetail: true, runControls: true };
		const run = { ...occurrence, revision: 1, attemptCount: 1 };
		const settings = { ...schedule, automationId: schedule.id, savedAt: schedule.createdAt, revision: 1, target: "project" };
		const detail = { run, settings, turn: { id: run.id, sessionId: run.sessionId, startedAt: run.scheduledFor,
			finishedAt: run.scheduledFor, outcome: "completed", truncated: false, artifacts: [] } };
		render(view());
		fireEvent.click(button(/Atlas/));
		menu("Automations");
		await respond("getAutomationCapabilities", caps);
		await respond("listAutomations", { automations: [schedule] });
		fireEvent.click(button(/Morning survey/));
		await respond("getAutomation", { automation: schedule });
		await respond("getAutomationCapabilities", caps);
		more("Show list");
		pull("Automation list");
		await respond("listAutomations", { automations: [{ ...schedule, latestRun: run }] });
		await respond("getAutomationRun", detail);
		expect(button(/Morning survey.*Succeeded/)).toBeVisible();
		fireEvent.click(button("Runs"));
		more("Hide list");
		await respond("listHostAutomationRuns", { runs: [run] });
		expect(calls.filter(c => c.op === "getAutomationRun")).toHaveLength(1);
		expect(screen.queryByText("Checking run outcomes…")).toBeNull();
		more("Show list");
		expect(screen.getByText("Checking run outcomes…")).toBeVisible();
		fireEvent.click(button("All runs"));
		fireEvent.click(button("Succeeded"));
		expect(calls.filter(c => c.op === "getAutomationRun")).toHaveLength(2);
		await respond("getAutomationRun", detail);
		expect(screen.queryByText("Checking run outcomes…")).toBeNull();
		expect(button(/Morning survey.*Succeeded/)).toBeVisible();
		expect(button("Overview")).toBeVisible();
	} finally {
		window.innerWidth = width;
	}
});

it("keeps a mixed page readable when one linked session ID exceeds the native route limit", async () => {
	const { view, respond, calls } = paired();
	const id = "a".repeat(127);
	const long = { ...occurrence, sessionId: id + "-1" };
	const automation = { ...schedule, projectId: id, latestRun: long };
	render(view([{ ...project, id }]));
	fireEvent.click(button(/Atlas/));
	menu("Automations");
	await respond("listAutomations", { automations: [automation, { ...schedule, id: "other", displayName: "Other survey" }] });
	expect(button(/Other survey/)).toBeVisible();
	fireEvent.click(button(/Morning survey/));
	await respond("getAutomation", { automation });
	fireEvent.click(button(/Completed · Session ended/));
	expect(screen.getByText(/can’t open this session ID/)).toBeVisible();
	back();
	fireEvent.click(button("Activity"));
	await respond("listAutomationRuns", { runs: [long, { ...occurrence, id: "second", status: "running" }] });
	fireEvent.click(button(/Completed · Session ended/));
	expect(screen.getByText(/can’t open this session ID/)).toBeVisible();
	expect(calls.filter(c => c.op === "getSession")).toHaveLength(0);
	back();
	fireEvent.click(button(/Running/));
	expect(calls.at(-1)?.args).toEqual({ sessionId: task.id });
	await respond("getSession", { session: { ...task, projectId: id } });
	expect(button(/Open linked session/)).toBeVisible();
});

it("keeps long project IDs readable and filters their automation pages locally", async () => {
	const { view, respond, calls } = paired();
	const id = "p".repeat(129);
	const paused = { ...schedule, id: "weekly", projectId: id, enabled: false, displayName: "Weekly digest" };
	const mixed = { automations: [schedule, paused] };
	render(view([project, { ...project, id, name: "Park" }]));
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await respond("listAutomations", mixed);
	expect(button(/Morning survey/)).toBeVisible();
	expect(button(/Weekly digest/)).toHaveTextContent("Park");

	const filter = screen.getByRole("combobox", { name: "Project" });
	fireEvent.change(filter, { target: { value: id } });
	expect(calls.at(-1)).toMatchObject({ op: "listAutomations", args: { cursor: "", limit: 25 } });
	expect(calls.at(-1)?.args).not.toHaveProperty("projectId");
	await respond("listAutomations", { ...mixed, nextCursor: "Mg" });
	expect(screen.queryByText("Morning survey")).toBeNull();
	expect(button(/Weekly digest/)).toBeVisible();
	fireEvent.click(button("Load more automations"));
	expect(calls.at(-1)?.args).toEqual({ cursor: "Mg", limit: 25 });
	await respond("listAutomations", { automations: [{ ...schedule, id: "other", displayName: "Other survey" }] });
	expect(screen.queryByText("Other survey")).toBeNull();
	fireEvent.click(button(/Weekly digest/));
	await respond("getAutomation", { automation: paused });
	expect(screen.getByText("No upcoming runs")).toBeVisible();
	expect(screen.getByText("No runs yet.")).toBeVisible();
	back();
	expect(filter).toHaveValue(id);
	expect(button(/Weekly digest/)).toHaveFocus();
});

const authoring = {
	standalone: true, preview: true, conditionalUpdates: true, kinds: ["worker"], timezoneFormat: "IANA",
	minimumIntervalSeconds: 60, maxPreviewCount: 3, rruleFrequencies: ["DAILY", "WEEKLY"],
	agents: [{ harness: "deepseek-harness", approvalModes: ["auto"], memoryStatus: "unconfigured" }],
};

const reviewCaps = { ...authoring, agents: [{ ...authoring.agents[0], approvalModes: ["auto", "bypass-permissions"],
	memoryStatus: "available", memoryScope: "host" }] };

async function saveSchedule(action: "Save changes" | "Create automation" = "Save changes") {
	fireEvent.click(button("Review"));
	const review = within(screen.getByRole("dialog", { name: action === "Save changes" ? /^Review changes/ : /^Review automation/ }));
	const save = review.getByRole("button", { name: action });
	expect(save).toBeEnabled();
	await act(async () => { fireEvent.click(save); });
}

async function openOverview({ markPending = false, failPolicy = false, deviceEmail = "", projectId = "", enabled = false,
	checkpoint = false, continueConversation = false, compactAfterSuccess = false, generation = 0 } = {}) {
	const api = paired("Home", false, "", "g", true);
	api.scheduleHost.failPolicy = failPolicy;
	api.scheduleHost.deviceEmail = deviceEmail;
	api.client.reconciled(0);
	const row = { ...schedule, templateId: "custom", target: projectId ? "worktree" : "standalone", projectId, enabled, revision: 1,
		...(markPending && { draftGrant: { markPending, projectId: project.id, laneId: "lane", maxDrafts: 2,
			hostId: "home", expiresAt: "2099-01-01T00:00:00Z", lead: { agent: "codex", agentConfig: { model: "demo", permissions: "default" } } } }),
		...(checkpoint && { checkpointName: "cursor.txt", checkpointGeneration: 3 }),
		...(generation && { checkpointGeneration: generation }), continueConversation, compactAfterSuccess,
		...(deviceEmail ? { harness: "codex", approvalMode: "default", useMemories: false, memoryScope: "" } :
			{ harness: "deepseek-harness", approvalMode: "bypass-permissions", useMemories: true, memoryScope: "host" }) };
	const profile = deviceEmail ? { ...authoring, agents: [
		{ harness: "codex", approvalModes: ["default"], memoryStatus: "available", memoryScope: "host" },
	] } : reviewCaps;
	const supported = { ...profile, ...(markPending && { draftGrantHostId: "home", worktree: true, workspaceProjects: { [project.id]: "Atlas" } }),
		agents: profile.agents.map(a => ({ ...a, continueConversation, compactAfterSuccess: continueConversation })) };
	const caps = projectId ? { ...supported, worktree: true, workspaceUpdates: true, workspaceProjects: { [projectId]: "Atlas" },
		agents: supported.agents.map(agent => ({ ...agent, memoryKey: api.scheduleHost.memory })) } : supported;
	const app = render(api.view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await api.respond("listAutomations", { automations: [row] });
	fireEvent.click(button(/Morning survey/));
	await api.respond("getAutomation", { automation: row });
	await api.respond("getAutomationCapabilities", caps);
	const preview = { ...row, anchor: task.createdAt, nextRuns: ["2099-01-01T00:00:00Z"] };
	return { ...api, row, app, caps, preview };
}

it("locks a lost update reopened through Setup and retries the exact original PATCH", async () => {
	const api = await openOverview({ deviceEmail: "First", projectId: "same" });
	vi.useFakeTimers();
	const launch = () => api.respond("getTaskLaunch", { defaults: { worker: "codex", projectId: "same", config: {} } });
	const writes = () => api.calls.filter(call => call.op === "updateAutomation").map(call => call.args);
	await launch();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	await launch();
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "Keep the original workspace" } });
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", { ...api.preview, repositories: [
		{ name: "__root__", relativePath: ".", remote: "origin", branch: "main" },
	] });
	await saveSchedule();
	await api.respond("getAutomationCapabilities", api.caps);
	await launch();
	const [original] = writes();
	expect(original.body).toMatchObject({ prompt: "Keep the original workspace", requestId: expect.any(String) });
	await api.respond("updateAutomation", {}, 504);
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	await launch();
	fireEvent.click(button("Check saved automation"));
	await api.respond("getAutomation", { automation: api.row });
	await launch();
	fireEvent.click(button("Setup"));
	fireEvent.click(button(/^Workspace/));
	await act(async () => {});
	await launch();
	expect(screen.queryByRole("dialog", { name: /^Workspace/ })).toBeNull();
	const editor = within(screen.getByRole("dialog", { name: "Edit automation" }));
	expect(editor.getByRole("button", { name: /^Workspace.*Private checkout/ })).toBeDisabled();
	expect(screen.getByLabelText("Instructions")).toHaveAttribute("readonly");
	expect(button("Retry save")).toBeEnabled();
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", api.caps);
	await launch();
	expect(writes()).toStrictEqual([original, original]);
});

it.each([["Effort", "high"], ["Model", "small"]])("keeps restored device login unconfirmed after changing %s", async (field, value) => {
	const api = await openOverview({ deviceEmail: "First" });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	expect(button("Review")).toBeEnabled();
	api.app.unmount();
	api.scheduleHost.deviceEmail = "Second";
	render(api.view());
	await api.respond("listAutomations", { automations: [api.row] });
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(button(/Confirm login .*Second/)).toBeVisible();
	fireEvent.click(button(/^Agent & permissions\s*Codex · Default · Second/));
	fireEvent.change(screen.getByLabelText(field), { target: { value } });
	back();
	await act(async () => {});
	await act(() => vi.advanceTimersByTimeAsync(300));
	expect(api.calls.filter(call => call.op === "previewAutomation")).toHaveLength(1);
	expect(button("Review")).toBeDisabled();
	expect(button(/Confirm login .*Second/)).toBeVisible();
	if (field === "Effort") fireEvent.click(button(/Confirm login .*Second/));
	else {
		fireEvent.click(button(/^Agent & permissions\s*Codex · Default · Second/));
		fireEvent.change(screen.getByLabelText("Account"), { target: { value: "work" } });
		back();
	}
	await act(async () => {});
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	expect(button("Review")).toBeEnabled();
	expect(JSON.stringify(phone.get("Home")) + api.saved()).not.toMatch(/First|Second/);
});

it.each(["b", "c"])("checks the confirmed folder against folder %s after saving at the same revision", async folder => {
	const api = await openOverview();
	vi.useFakeTimers();
	expect(button("Resume")).toBeEnabled();
	api.scheduleHost.memory = "b".repeat(64);
	pull("Schedule");
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(button("Resume")).toBeDisabled();
	expect(screen.getByText(/AO memories changed/)).toBeVisible();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/Confirm host memories/));
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	await api.respond("getAutomationCapabilities", api.caps);
	// The folder may change again while the host is returning its receipt.
	api.scheduleHost.memory = folder.repeat(64);
	await api.respond("updateAutomation", { automation: api.row });
	await api.respond("getAutomation", { automation: api.row });
	expect(screen.queryByRole("dialog", { name: "Edit automation" })).toBeNull();
	if (folder === "c") {
		expect(screen.getByText(/AO memories changed/)).toBeVisible();
		expect(button("Resume")).toBeDisabled();
		fireEvent.click(button("Setup"));
		expect(button("Preview full brief")).toBeDisabled();
		return;
	}
	expect(screen.queryByText(/AO memories changed/)).toBeNull();
	expect(button("Resume")).toBeEnabled();
	fireEvent.click(button("Setup"));
	expect(button("Preview full brief")).toBeEnabled();
});

it("schedule review retries a failed policy read on overview refresh", async () => {
	const api = await openOverview({ failPolicy: true });
	expect(screen.getByText(/Couldn’t confirm approval policies/)).toBeVisible();
	expect(button("Resume")).toBeDisabled();
	api.scheduleHost.failPolicy = false;
	pull("Schedule");
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", reviewCaps);
	expect(button("Resume")).toBeEnabled();
});

it("withholds Resume on Overview until the refreshed agent is verified", async () => {
	const api = await openOverview();
	vi.useFakeTimers();
	expect(button("Resume")).toBeEnabled();
	api.scheduleHost.holdModels = true;
	await act(async () => { api.client.invalidate("periodic"); await vi.advanceTimersByTimeAsync(600); });
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(button("Resume")).toBeDisabled();
	await api.respond("getAgentModels", { agentId: api.row.harness, models: [] });
	expect(button("Resume")).toBeEnabled();
});

it.each(["", "same"])("schedule review keeps the saved brief open during passive invalidation for workspace '%s'", async projectId => {
	const api = await openOverview({ projectId });
	vi.useFakeTimers();
	const launch = { defaults: { worker: api.row.harness, projectId, config: {} } };
	if (projectId) await api.respond("getTaskLaunch", launch);
	expect(button("Resume")).toBeEnabled();
	fireEvent.click(button("Setup"));
	const preview = button("Preview full brief");
	fireEvent.click(preview);
	await act(() => vi.advanceTimersByTimeAsync(300));
	const repositories = projectId ? [{ name: "__root__", relativePath: ".", remote: "origin", branch: "main" }] : undefined;
	await api.respond("previewAutomation", { ...api.preview, repositories });
	const brief = screen.getByText("Your instructions");
	api.scheduleHost.holdModels = true;
	await act(async () => { api.client.invalidate("periodic"); await vi.advanceTimersByTimeAsync(600); });
	expect(brief).toBeVisible();
	if (projectId) expect(screen.getByRole("dialog", { name: "Agent brief" })).toHaveTextContent("origin/main");
	expect(preview).toBeDisabled();
	await api.respond("getAutomation", { automation: api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	if (projectId) await api.respond("getTaskLaunch", launch);
	await api.respond("getAgentModels", { agentId: api.row.harness, models: [] });
	expect(brief).toBeVisible();
	expect(preview).toBeEnabled();
	back();
	fireEvent.click(button("Overview"));
	expect(button("Resume")).toBeEnabled();
});

it("schedule review compares a conflict with only policy and memories changed", async () => {
	const api = await openOverview();
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => { api.client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await api.respond("getAutomation", { automation: { ...api.row, revision: 2, approvalMode: "auto", useMemories: false, memoryScope: "" } });
	await api.respond("getAutomationCapabilities", reviewCaps);
	fireEvent.click(button(/Compare versions/));
	const panel = screen.getByRole("dialog", { name: "Automation changed" });
	expect(panel).toHaveTextContent(/Current on host.*Auto-approve.*Off.*Your edits.*Bypass permissions.*Host memories/);
	expect(within(panel).getByRole("button", { name: "Use my edits" })).toBeEnabled();
});

async function startSchedule(caps = authoring) {
	const api = paired("Home", false, "", "g", true);
	api.client.reconciled(0);
	const app = render(api.view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await api.respond("listAutomations", { automations: [] });
	await api.respond("getAutomationCapabilities", caps);
	vi.useFakeTimers();
	vi.setSystemTime(new Date("2026-12-16T22:29:55Z"));
	header("New automation");
	fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Digest" } });
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "Review the map" } });
	await act(async () => {});
	await act(() => vi.advanceTimersByTimeAsync(300));
	const previews = () => api.calls.filter(call => call.op === "previewAutomation");
	const writes = () => api.calls.filter(call => call.op === "createAutomation");
	const preview = { timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, anchor: "2026-12-16T22:30:00Z",
		rrule: "DTSTART:20261216T223000Z\nRRULE:FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;BYHOUR=8;BYMINUTE=30",
		nextRuns: ["2026-12-16T22:30:00Z", "2026-12-17T22:30:00Z"] };
	await api.respond("previewAutomation", preview);
	expect(button("Review")).toBeEnabled();
	return { ...api, app, previews, writes, preview };
}

it.each(["CANCELLED", "429", "revoked policy"])("recovers a lost schedule save after %s with exactly the original intent", async failure => {
	const { respond, writes, preview } = await startSchedule();
	const freshCapabilities = failure === "revoked policy" ? { ...authoring, agents: [] } : authoring;
	async function retry() {
		expect(button("Retry save")).toBeEnabled();
		await act(async () => { fireEvent.click(button("Retry save")); });
		await respond("getAutomationCapabilities", freshCapabilities);
	}
	async function refresh() {
		await respond("listAutomations", { automations: [] });
		await respond("getAutomationCapabilities", freshCapabilities);
	}
	await saveSchedule("Create automation");
	await respond("getAutomationCapabilities", authoring);
	const first = writes()[0].args;
	expect(first.body).toMatchObject({ requestId: expect.any(String), rrule: preview.rrule });
	await respond("createAutomation", {}, 504);
	await refresh();
	if (failure === "revoked policy") {
		expect(button("Retry save")).toBeDisabled();
		expect(writes()).toHaveLength(1);
		return;
	} else {
		await retry();
		await act(async () => writes()[1].reply({}, failure === "429" ? 429 : 0, failure === "429" ? undefined : failure));
		await refresh();
	}
	expect(screen.getByLabelText("Instructions")).toHaveAttribute("readonly");
	await retry();
	expect(writes()).toHaveLength(3);
	for (const request of writes()) expect(request.args).toEqual(first);
	await respond("createAutomation", { automation: { ...schedule, ...preview, displayName: "Digest", target: "standalone",
		harness: "deepseek-harness", approvalMode: "auto", accountId: undefined, model: undefined, effort: undefined,
		projectId: "", revision: 1, templateId: "custom" } }, 201);
	expect(screen.queryByText("Retry save")).toBeNull();
	expect(screen.queryByLabelText("Instructions")).toBeNull();
});

it("refreshes elapsed schedule previews with the reviewed anchor and withholds save until confirmed", async () => {
	const { previews, preview, respond } = await startSchedule();
	fireEvent.click(button(/Weekdays/));
	expect(screen.getByText("Upcoming runs")).toBeVisible();
	await act(() => vi.advanceTimersByTimeAsync(5500));
	expect(screen.queryByText("Upcoming runs")).toBeNull();
	back();
	expect(button("Review")).toBeDisabled();
	expect(previews()).toHaveLength(2);
	expect(previews()[1].args.body).toMatchObject({ rrule: preview.rrule });
	await respond("previewAutomation", { ...preview, nextRuns: preview.nextRuns.slice(1) });
	expect(button("Review")).toBeEnabled();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Review the map");
});

it("blocks creation if the preview expires during review and keeps the unsent draft on Back", async () => {
	const { respond, preview, writes } = await startSchedule();
	fireEvent.click(button("Review"));
	const create = button("Create automation");
	expect(create).toBeEnabled();
	await act(() => vi.advanceTimersByTimeAsync(5500));
	expect(create).toBeDisabled();
	fireEvent.click(create);
	expect(writes()).toHaveLength(0);
	await respond("previewAutomation", { ...preview, nextRuns: preview.nextRuns.slice(1) });
	expect(create).toBeEnabled();
	back();
	expect(screen.getByLabelText("Instructions")).toHaveValue("Review the map");
	expect(writes()).toHaveLength(0);
});

it("checks agent availability again before sending a fresh schedule", async () => {
	const { respond, writes } = await startSchedule();
	await saveSchedule("Create automation");
	const removed = { ...authoring, agents: [] };
	await respond("getAutomationCapabilities", removed); // preflight
	await respond("getAutomationCapabilities", removed); // refreshed settings
	expect(writes()).toHaveLength(0);
	expect(screen.getByLabelText("Instructions")).not.toHaveAttribute("readonly");
	expect(button("Review")).toBeDisabled();
});

it("stops refreshing when the host repeatedly returns an elapsed instant", async () => {
	const { previews, preview, respond } = await startSchedule();
	await act(() => vi.advanceTimersByTimeAsync(5000));
	await respond("previewAutomation", preview);
	await act(() => vi.advanceTimersByTimeAsync(5000));
	expect(previews()).toHaveLength(2);
	expect(button("Review")).toBeDisabled();
	expect(button(/Refresh the preview/)).toBeVisible();
});

it("drops obsolete editor selections and pending requests on recreation before opening a new schedule", async () => {
	const key = (field: string) => JSON.stringify(["", null, null, "automation/editor", null, field]);
	phone.set("Home", {
		[key("draft")]: JSON.stringify({ text: "Purged instructions" }),
		[key("title")]: JSON.stringify("Retired"),
		[key("settings")]: JSON.stringify({ pending: { requestId: "obsolete" } }),
	});
	const saved = JSON.stringify({ v: 1, handle: "Home", entries: [[key("writing"), true]] });
	const api = paired("Home", false, saved, "new", true);
	api.client.reconciled(0);
	render(api.view());
	fireEvent.click(button(/General Chat/));
	menu("Automations");
	await api.respond("listAutomations", { automations: [] });
	await api.respond("getAutomationCapabilities", authoring);
	expect(screen.queryByText("Retry save")).toBeNull();
	expect(phone.get("Home")).toEqual({});
	expect(api.saved()).not.toContain("automation/editor");
	expect(JSON.parse(api.saved()).draftSchema).toBe(2);
	header("New automation");
	expect(screen.getByLabelText("Instructions")).toHaveValue("");
	expect(screen.getByLabelText("Title")).toHaveValue("");
	expect(button("Review")).toBeDisabled();
	expect(api.calls.some(call => ["createAutomation", "updateAutomation"].includes(call.op))).toBe(false);
});

it.each(["Back", "interrupted", "recreated"])("schedule review checks memory consent after %s", async route => {
	const api = await startSchedule(reviewCaps);
	fireEvent.click(button(/^Agent & permissions/));
	fireEvent.click(screen.getByRole("switch", { name: "Use memories" }));
	back();
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	expect(button("Review")).toBeEnabled();
	if (route !== "Back") {
		await saveSchedule("Create automation");
		await api.respond("getAutomationCapabilities", reviewCaps);
		await api.respond("createAutomation", {}, 504);
		await api.respond("listAutomations", { automations: [] });
		await api.respond("getAutomationCapabilities", reviewCaps);
		expect(button("Retry save")).toBeEnabled();
	}
	expect(JSON.stringify(phone.get("Home")) + api.saved()).not.toContain(api.scheduleHost.memory);
	if (route === "recreated") {
		api.app.unmount();
		render(api.view());
		// The recreated editor can fill all four read slots before the list request starts.
		await api.respond("getAutomationCapabilities", reviewCaps);
		await api.respond("listAutomations", { automations: [] });
	} else {
		back();
		api.scheduleHost.memory = "b".repeat(64);
		header("Continue automation draft");
		await act(async () => {});
	}
	const action = button(route === "Back" ? "Review" : "Retry save");
	expect(action).toBeDisabled();
	fireEvent.click(button(/Confirm host memories/));
	if (route === "Back") {
		await act(() => vi.advanceTimersByTimeAsync(300));
		await api.respond("previewAutomation", api.preview);
	}
	expect(action).toBeEnabled();
	expect(JSON.stringify(phone.get("Home")) + api.saved()).not.toContain(api.scheduleHost.memory);
	if (route !== "Back") {
		await act(async () => { fireEvent.click(action); });
		await api.respond("getAutomationCapabilities", reviewCaps);
		expect(api.writes()[1].args).toEqual(api.writes()[0].args);
	}
});

it("pauses an archived workspace schedule without authorizing resume for the missing project", async () => {
	const api = await openOverview({ projectId: "same", enabled: true });
	api.client.reconciled(0, []);
	const writes = () => api.calls.filter(call => call.op === "updateAutomation");
	async function confirm(label: string) {
		if (label === "Pause") more(label);
		else fireEvent.click(button(label));
		const dialog = screen.getByRole("dialog", { name: label + " this automation?" });
		await act(async () => { fireEvent.click(within(dialog).getByRole("button", { name: label })); });
	}
	await confirm("Pause");
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toEqual({ expectedRevision: 1, enabled: false, requestId: expect.any(String) });
	const paused = { ...api.row, enabled: false, revision: 2 };
	await api.respond("updateAutomation", { automation: paused });
	await api.respond("getAutomation", { automation: paused });
	await api.respond("getAutomationCapabilities", api.caps);
	const launch = { defaults: { projectId: "same", worker: api.row.harness, config: {} } };
	await api.respond("getTaskLaunch", launch);
	await confirm("Resume");
	await api.respond("getAutomationCapabilities", api.caps);
	await api.respond("getTaskLaunch", launch);
	expect(writes()).toHaveLength(1);
	expect(screen.getByText(/Couldn’t verify the saved login/)).toBeVisible();
});

it.each([[false, false], [true, false], [false, true], [true, true]])("reviews inherited effort and retries a prompt-only project save with checkpoint=%s and continuation=%s", async (checkpoint, continueConversation) => {
	const api = await openOverview({ deviceEmail: "First", projectId: "same", checkpoint, continueConversation });
	if (continueConversation) {
		fireEvent.click(button("Setup"));
		expect(button(/^Run context.*Continue conversation/)).toBeVisible();
		expect(screen.queryByText("No shared history")).toBeNull();
		fireEvent.click(button("Overview"));
	}
	vi.useFakeTimers();
	const launch = (effort: string) => api.respond("getTaskLaunch", { defaults: {
		projectId: "same", worker: "codex", config: { model: "worker", effort },
	} });
	const writes = () => api.calls.filter(call => call.op === "updateAutomation");
	await launch("low");
	fireEvent.click(button("Edit"));
	await act(async () => {});
	await launch("low");
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "Keep my request" } });
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", { ...api.preview, repositories: [
		{ name: "__root__", relativePath: ".", remote: "origin", branch: "main" },
	] });
	expect(button("Review")).toBeEnabled();
	await saveSchedule();
	if (checkpoint || continueConversation) {
		const review = screen.getByRole("dialog", { name: "Keep checkpoint?" });
		if (checkpoint) expect(review).toHaveTextContent("Checkpoint cursor.txt (generation 3) will be kept");
		if (continueConversation) {
			expect(review).toHaveTextContent("reuse the conversation from the last successful run");
			expect(review).not.toHaveTextContent("Future runs start a new conversation");
		}
		expect(writes()).toHaveLength(0);
		await act(async () => { fireEvent.click(button("Keep checkpoint")); });
	}
	await api.respond("getAutomationCapabilities", api.caps);
	await launch("low");
	expect(writes()).toHaveLength(1);
	if (checkpoint || continueConversation) expect(writes()[0].args.body).toMatchObject({ prompt: "Keep my request", confirmCheckpointGeneration: checkpoint ? 3 : 0 });
	await api.respond("updateAutomation", {}, 504);
	await api.respond("getAutomation", { automation: checkpoint ? { ...api.row, checkpointGeneration: 4 } : api.row });
	await api.respond("getAutomationCapabilities", api.caps);
	await launch("high");
	expect(button("Retry save")).toBeDisabled();
	fireEvent.click(button(/Use these defaults.*Worker model.*High/));
	expect(screen.getByLabelText("Instructions")).toHaveAttribute("readonly");
	expect(button("Retry save")).toBeEnabled();
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", api.caps);
	await launch("high");
	expect(writes()).toHaveLength(2);
	expect(writes()[1].args).toEqual(writes()[0].args);
});

it.each([true, false])("previews a renamed missing file with conversation available=%s", async valid => {
	const api = await openOverview({ deviceEmail: "First", checkpoint: true, continueConversation: true });
	vi.useFakeTimers();
	pull("Schedule");
	const checkpoint = { status: "missing", name: "cursor.txt", generation: 3,
		conversationInput: { runId: "one", sessionId: "s", turnId: "t", providerTurnId: "native", turnCount: 1, driver: "codex", accountId: "", model: "worker" } };
	const caps = { ...api.caps, checkpointMaxBytes: 262144 };
	await api.respond("getAutomation", { automation: { ...api.row, checkpoint } });
	await api.respond("getAutomationCapabilities", caps);
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Run context.*Continue conversation/));
	expect(button("Clear run context")).toBeVisible();
	fireEvent.change(screen.getByLabelText("Saved file name"), { target: { value: "replacement.txt" } });
	back();
	await act(() => vi.advanceTimersByTimeAsync(300));
	expect(api.calls.findLast(call => call.op === "previewAutomation")?.args.body).toMatchObject({ checkpointName: "replacement.txt" });
	if (!valid) {
		await api.respond("previewAutomation", { code: "CHECKPOINT_MISSING", message: "Saved turn missing." }, 409);
		expect(button("Review")).toBeDisabled();
		fireEvent.click(button(/^Run context.*Continue conversation/));
		expect(screen.getAllByText(/Saved turn missing/).length).toBeGreaterThan(0);
		expect(button("Clear run context")).toBeVisible();
		return;
	}
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	await act(async () => { fireEvent.click(button("Change file handoff")); });
	await api.respond("getAutomationCapabilities", caps);
	const patch = api.calls.find(call => call.op === "updateAutomation")?.args.body;
	expect(patch).toMatchObject({ checkpointName: "replacement.txt", confirmCheckpointGeneration: 3 });
	expect(patch).not.toHaveProperty("continueConversation");
});

it("offers a compaction policy change without a reset for an unsupported schedule preview", async () => {
	const api = await openOverview({ deviceEmail: "First", continueConversation: true });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Run context.*Continue conversation/));
	fireEvent.click(screen.getByRole("switch", { name: "Compact after each run" }));
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", { code: "COMPACTION_UNAVAILABLE", message: "Agent cannot compact." }, 400);
	expect(screen.getByText(/turn off Compact after each run/)).toBeVisible();
	expect(screen.queryByRole("button", { name: "Clear run context" })).toBeNull();
	expect(screen.queryByText(/explicitly clear run context/)).toBeNull();
});

it.each([false, true])("recovers a compaction-only schedule receipt after a newer model saves a turn (previously on=%s)", async on => {
	const api = await openOverview({ deviceEmail: "First", continueConversation: true, compactAfterSuccess: on });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Run context.*Continue conversation/));
	fireEvent.click(screen.getByRole("switch", { name: "Compact after each run" }));
	back();
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	const writes = () => api.calls.filter(call => call.op === "updateAutomation");
	if (on) {
		expect(screen.getByRole("dialog", { name: "Turn off compaction?" })).toHaveTextContent(/queued runs.*fail before a worker starts/i);
		expect(writes()).toHaveLength(0);
		await act(async () => { fireEvent.click(button("Turn off compaction")); });
	}
	await api.respond("getAutomationCapabilities", api.caps);
	expect(writes()[0].args.body).toMatchObject({ expectedRevision: 1, requestId: expect.any(String), compactAfterSuccess: !on });
	expect(writes()[0].args.body).not.toHaveProperty("confirmCheckpointGeneration");
	expect(writes()[0].args.body).not.toHaveProperty("continueConversation");
	await api.respond("updateAutomation", {}, 504);
	const receipt = { ...api.row, revision: 2, compactAfterSuccess: !on };
	const latest = { ...receipt, revision: 3, model: "small", checkpointGeneration: 1,
		checkpoint: { generation: 1, name: "", status: "ready", conversationInput: { runId: "first", sessionId: "session",
			turnId: "turn", providerTurnId: "native", turnCount: 1, driver: "codex", model: "small", accountId: "" } } };
	await api.respond("getAutomation", { automation: latest });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(button("Retry save")).toBeEnabled();
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(writes()).toHaveLength(2);
	expect(writes()[1].args).toEqual(writes()[0].args);
	await api.respond("updateAutomation", { automation: receipt });
	expect(screen.queryByText("Retry save")).toBeNull();
	await api.respond("getAutomation", { automation: latest });
	expect(button("Edit")).toBeVisible();
});

it("recovers a pending model edit when the first conversation turn arrives before Retry save", async () => {
	const api = await openOverview({ deviceEmail: "First", continueConversation: true });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Agent & permissions\s*Codex · Default · First/));
	fireEvent.change(screen.getByLabelText("Model"), { target: { value: "small" } });
	back();
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "Keep these edits" } });
	await act(async () => {});
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	await act(async () => { fireEvent.click(button("Keep checkpoint")); });
	await api.respond("getAutomationCapabilities", api.caps);
	const writes = () => api.calls.filter(call => call.op === "updateAutomation");
	expect(writes()[0].args.body).toMatchObject({ model: "small", confirmCheckpointGeneration: 0 });
	await api.respond("updateAutomation", {}, 504);
	const latest = { ...api.row, checkpointGeneration: 1, checkpoint: { generation: 1, name: "", status: "ready",
		conversationInput: { runId: "first", sessionId: "session", turnId: "turn", providerTurnId: "native",
			turnCount: 1, driver: "codex", model: "large", accountId: "" } } };
	await api.respond("getAutomation", { automation: latest });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(button("Retry save")).toBeEnabled();
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", { ...api.caps, agents: api.caps.agents.map(a => ({ ...a, continueConversation: false })) });
	expect(writes()).toHaveLength(1);
	await api.respond("getAutomation", { automation: latest });
	await api.respond("getAutomationCapabilities", api.caps);
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(writes()).toHaveLength(2);
	expect(writes()[1].args).toEqual(writes()[0].args);
	await api.respond("updateAutomation", { code: "CONVERSATION_INCOMPATIBLE", message: "Saved turn requires Large." }, 409);
	await api.respond("getAutomation", { automation: latest });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(screen.queryByText("Retry save")).toBeNull();
	expect(screen.getByLabelText("Instructions")).not.toHaveAttribute("readonly");
	expect(screen.getByLabelText("Instructions")).toHaveValue("Keep these edits");
	expect(button("Review")).toBeDisabled();
	fireEvent.click(button(/^Run context.*Continue conversation/));
	expect(button("Choose compatible agent")).toBeEnabled();
});

it("keeps Continue with a compaction edit when another client switches the schedule to New conversation", async () => {
	const api = await openOverview({ deviceEmail: "First", continueConversation: true, generation: 3 });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Run context.*Continue conversation/));
	fireEvent.click(screen.getByRole("switch", { name: "Compact after each run" }));
	back();
	const preview = () => api.calls.findLast(call => call.op === "previewAutomation")?.args.body;
	await act(() => vi.advanceTimersByTimeAsync(300));
	expect(preview()).toMatchObject({ compactAfterSuccess: true });
	expect(preview()).not.toHaveProperty("continueConversation");
	await api.respond("previewAutomation", api.preview);
	await act(async () => { api.client.invalidate(); await vi.advanceTimersByTimeAsync(600); });
	await api.respond("getAutomation", { automation: { ...api.row, revision: 2, continueConversation: false, checkpointGeneration: 4 } });
	await api.respond("getAutomationCapabilities", api.caps);
	fireEvent.click(button(/Compare versions/));
	const panel = screen.getByRole("dialog", { name: "Automation changed" });
	expect(panel).toHaveTextContent(/Current on host.*New conversation.*Your edits.*Continue conversation · Compact after each run on/);
	fireEvent.click(button("Use my edits"));
	await act(() => vi.advanceTimersByTimeAsync(300));
	expect(preview()).toMatchObject({ continueConversation: true, compactAfterSuccess: true });
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	expect(screen.getByRole("dialog", { name: "Change conversation?" })).toHaveTextContent("Compact after each run on");
	expect(api.calls.some(call => call.op === "updateAutomation")).toBe(false);
	await act(async () => { fireEvent.click(button("Change conversation")); });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(api.calls.find(call => call.op === "updateAutomation")?.args.body).toMatchObject({
		expectedRevision: 2, confirmCheckpointGeneration: 4, continueConversation: true, compactAfterSuccess: true,
	});
});

it("accepts the original schedule receipt after a later compaction edit", async () => {
	const api = await openOverview({ continueConversation: true, deviceEmail: "First" });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	const receipt = { ...api.row, displayName: "New title", revision: 2 };
	fireEvent.change(screen.getByLabelText("Title"), { target: { value: receipt.displayName } });
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	await api.respond("getAutomationCapabilities", api.caps);
	await api.respond("updateAutomation", {}, 504);
	const latest = { ...receipt, compactAfterSuccess: true, revision: 3 };
	await api.respond("getAutomation", { automation: latest });
	await api.respond("getAutomationCapabilities", api.caps);
	await act(async () => { fireEvent.click(button("Retry save")); });
	await api.respond("getAutomationCapabilities", api.caps);
	const writes = api.calls.filter(call => call.op === "updateAutomation");
	expect(writes).toHaveLength(2);
	expect(writes[0].args.body).not.toHaveProperty("continueConversation");
	expect(writes[0].args.body).not.toHaveProperty("compactAfterSuccess");
	expect(writes[1].args).toEqual(writes[0].args);
	await api.respond("updateAutomation", { automation: receipt });
	expect(screen.queryByText("Retry save")).toBeNull();
	await api.respond("getAutomation", { automation: latest });
	expect(button("Edit")).toBeVisible();
});

it("shows draft-only access in the timer brief and checkpoint confirmation after editing only the prompt", async () => {
	const api = await openOverview({ deviceEmail: "First", enabled: true, checkpoint: true, markPending: true });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	await api.respond("getProjectWorkQueue", queue);
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", { ...api.preview,
		workerInstructions: "Use ao work-queue mark-pending", draftOnlyInstructions: "Leave drafts for human review." });
	const editor = within(screen.getByRole("dialog", { name: "Edit automation" }));
	expect(screen.getByText(/pick them up immediately/, { selector: "small" })).toBeVisible();
	fireEvent.change(screen.getByLabelText("Instructions"), { target: { value: "New instructions" } });
	await act(async () => {});
	expect(screen.getByText(/Drafts only.*2 drafts/, { selector: "small" })).toBeVisible();
	fireEvent.click(editor.getByRole("button", { name: "More" }));
	fireEvent.click(button("Preview full brief"));
	const brief = screen.getByRole("dialog", { name: "Agent brief" });
	expect(brief).toHaveTextContent("Leave drafts for human review");
	expect(brief).not.toHaveTextContent("mark-pending");
	back();
	await saveSchedule();
	const review = screen.getByRole("dialog", { name: "Keep checkpoint?" });
	expect(review).toHaveTextContent("Drafts only");
	expect(review).not.toHaveTextContent("pick them up immediately");
});

it("reviews a memory-only change with a conversation checkpoint", async () => {
	const api = await openOverview({ continueConversation: true, generation: 6 });
	vi.useFakeTimers();
	fireEvent.click(button("Edit"));
	await act(async () => {});
	fireEvent.click(button(/^Agent & permissions/));
	fireEvent.click(screen.getByRole("switch", { name: "Use memories" }));
	back();
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	expect(screen.getByRole("dialog", { name: "Keep checkpoint?" })).toHaveTextContent("already in the conversation");
	await act(async () => { fireEvent.click(button("Keep checkpoint")); });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(api.calls.find(call => call.op === "updateAutomation")?.args.body)
		.toMatchObject({ useMemories: false, memoryScope: "", confirmCheckpointGeneration: 6 });
});

it("clears the conversation checkpoint on a confirmed workspace move", async () => {
	const api = await openOverview({ deviceEmail: "First", projectId: "same", continueConversation: true });
	vi.useFakeTimers();
	const launch = { defaults: { projectId: "same", worker: "codex", config: {} } };
	await api.respond("getTaskLaunch", launch);
	fireEvent.click(button("Edit"));
	await act(async () => {});
	await api.respond("getTaskLaunch", launch);
	fireEvent.click(button(/^Workspace\s*same · Private checkout/));
	fireEvent.click(button("No repository"));
	back();
	await api.respond("getAutomationCapabilities", api.caps);
	await act(() => vi.advanceTimersByTimeAsync(300));
	await api.respond("previewAutomation", api.preview);
	await saveSchedule();
	const review = screen.getByRole("dialog", { name: "Change workspace?" });
	expect(review).toHaveTextContent("clears the retained conversation");
	await act(async () => { fireEvent.click(button("Change workspace")); });
	await api.respond("getAutomationCapabilities", api.caps);
	expect(api.calls.find(call => call.op === "updateAutomation")?.args.body)
		.toMatchObject({ target: "standalone", confirmCheckpointGeneration: 0 });
});
