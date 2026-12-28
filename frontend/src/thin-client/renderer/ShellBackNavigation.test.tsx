import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createHashHistory } from "@tanstack/react-router";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import * as attachmentHooks from "../../renderer/hooks/useFileAttachments";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ThinBackNavigation } from "./BackNavigation";
import { ThinShell } from "./Shell";
import type { ThinPanel } from "./Sidebar";
import { WorkQueue } from "./WorkQueue";
import { useWorkQueueDraftStore } from "./work-queue-drafts";
import { defaultStarterPrompts } from "./session-preferences";
import { readWorkItemDefaults, saveWorkItemDefaults } from "./work-item-defaults";

const mocks = vi.hoisted(() => ({ status: "connected", patch: vi.fn(), get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), history: undefined as unknown as ReturnType<typeof createHashHistory> }));
vi.mock("@tanstack/react-router", async (original) => ({
	...await original<typeof import("@tanstack/react-router")>(),
	useNavigate: () => vi.fn(),
	useParams: () => ({ hostId: "host", projectId: "project" }),
	useRouter: () => ({ history: mocks.history }),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({ location: { pathname: "/host/host/project/project/queue", search: {}, href: "/host/host/project/project/queue" } }),
	Outlet: () => <WorkQueue hostId="host" projectId="project" />,
}));
vi.mock("./useHosts", () => ({ useHosts: () => ({ hosts: [{ hostId: "host", label: "Fixture host", status: mocks.status }], listed: true, error: "", refresh: vi.fn() }) }));
vi.mock("../../renderer/hooks/useHostConnection", () => ({ useHostConnection: () => ({ baseUrl: mocks.status === "connected" ? "http://fixture.localhost" : undefined }) }));
vi.mock("../../renderer/lib/host-clients", () => {
	const client = () => ({ GET: mocks.get, PATCH: mocks.patch, POST: mocks.post, PUT: mocks.put, DELETE: mocks.delete });
	return { clientForHost: client, clientForSessionHost: client };
});
vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({ loadProjectAgentDefaults: async () => ({ workerAgent: "codex", orchestratorAgent: "codex" }), useEnsureAgentReadiness: () => true, useAgentReadinessQuery: () => ({ data: { agents: [] } }) }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({ useRemoteWorkspaces: () => ({ data: [{id:"project",hostId:"host",name:"Project"}], loadedProjectHostIds:["host"], failedHostIds: [] }), remoteWorkspaceQueryKey: (host: string) => ["workspaces", host] }));
vi.mock("../../renderer/lib/event-transport", () => ({ createEventTransport: () => ({ connect: () => vi.fn() }) }));
vi.mock("../../renderer/hooks/useRemoteNotifications", () => ({ connectRemoteNotificationStreams: () => vi.fn() }));
vi.mock("../../renderer/hooks/useRemoveProject", () => ({ useRemoveProject: () => vi.fn(), isRemoveTarget: vi.fn() }));
vi.mock("./Sidebar", () => ({ ThinSidebar: ({ onPanel, onSettings }: { onSettings: () => void; onPanel: (panel: ThinPanel, host: string) => void }) => <>
	<button onClick={onSettings}>Settings</button>
	<button onClick={() => onPanel("workflows", "host")}>Workflows</button>
	<button onClick={() => onPanel("archive", "host")}>Archive</button>
	<button onClick={() => onPanel("hostSettings", "host")}>Host settings</button>
</> }));
vi.mock("./Harnesses", () => ({ RemoteHarnesses: ({ hostId }: { hostId: string }) => <p>Harnesses for {hostId}</p> }));
vi.mock("./CollapsedSidebar", () => ({ CollapsedSidebar: () => null }));
vi.mock("./SessionInsights", () => ({ SessionInsights: () => null }));
vi.mock("./AgentStopDialog", () => ({ AgentStopDialog: () => null }));
vi.mock("../../renderer/components/TitlebarNav", () => ({ TitlebarNav: () => null }));
vi.mock("../../renderer/components/GlobalToast", () => ({ GlobalToast: () => null }));
vi.mock("../../renderer/components/ArchiveModalHost", () => ({ ArchiveModalHost: () => null }));
vi.mock("../../renderer/components/CenterPanelShell", () => ({ CenterPanelShell: ({ children }: { children: ReactNode }) => children }));
vi.mock("../../renderer/components/CreateProjectAgentSheet", () => ({ RequiredAgentField: ({ label, value }: { label: string; value: string }) => <span aria-label={label}>{value}</span> }));
vi.mock("../../renderer/components/settings/ProjectAgentRoleControls", () => ({ AgentModelField: () => null, InheritReviewerDefaults: ({ children }: { children: ReactNode }) => children }));
vi.mock("../../renderer/components/GeneralAgentPresetsEditor", () => ({ GeneralAgentPresetsEditor: () => null }));

const settings = { lead: { agent: "codex" }, reviewer: { harness: "codex" }, autoReview: false, autoMerge: false, mode: "chat" as const, taskAgents: [] };
const draftKey = JSON.stringify(["host", "project"]);
const originalClearDraft = useWorkQueueDraftStore.getState().clearDraft;
beforeEach(() => {
	vi.clearAllMocks();
	mocks.status = "connected";
	window.history.replaceState(null, "", "#/host/host/project/project/queue");
	mocks.history = createHashHistory();
	useWorkQueueDraftStore.setState({ drafts: {}, clearDraft: originalClearDraft });
	saveWorkItemDefaults("host", settings);
	mocks.get.mockImplementation(async (path: string) => ({ data: path.endsWith("/work-queue") ? {
		defaults: settings,
		queue: { projectId: "project", running: false, revision: 1 },
		lanes: [{ id: "lane", projectId: "project", name: "Main", maxConcurrency: 2, position: 1024 }], items: [],
	} : path.endsWith("/task-types") ? { types: [{ type: "implementation", workflowRefs: ["ao.implementation@1"] }] }
		: path.endsWith("/workflows") ? { definitions: [{ ref: "ao.implementation@1", published: true, taskType: "implementation", source: "{}" }], examples: [] }
		: path === "/api/v1/settings" ? { defaultSessionMode: "chat", promptGuidanceDefaults: {} } : { projects: [] } }));
});
afterEach(() => {
	cleanup(); mocks.history.destroy(); vi.restoreAllMocks(); localStorage.clear();
	useWorkQueueDraftStore.setState({ drafts: {}, clearDraft: originalClearDraft });
	useUiStore.setState({ settingsModal: null });
});

async function openHostSettings() {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const shell = () => <QueryClientProvider client={cache}><TooltipProvider><ThinBackNavigation><ThinShell /></ThinBackNavigation></TooltipProvider></QueryClientProvider>;
	const view = render(shell());
	const user = userEvent.setup();
	await user.click(screen.getByRole("button", { name: "Host settings" }));
	const dialog = await screen.findByRole("dialog", { name: /Project defaults.*Fixture host/ });
	return { user, dialog, refresh: () => view.rerender(shell()) };
}

it("groups host defaults by role and keeps starter prompts separate from the agent form", async () => {
	const { user, dialog } = await openHostSettings();
	const host = within(dialog);
	for (const role of ["Worker", "Orchestrator agent", "Reviewer"]) {
		const group = within(await host.findByRole("group", { name: role }));
		expect(group.getByRole("button", { name: role + " approval" })).toBeVisible();
	}

	await user.click(host.getByRole("button", { name: "Work item defaults" }));
	expect(await host.findByRole("heading", { name: "Task defaults" })).toBeVisible();
	const lead = within(host.getByRole("group", { name: "Lead" }));
	expect(lead.getByRole("button", { name: "Lead approval" })).toBeVisible();
	expect(lead.getByRole("checkbox", { name: "Use memories" })).toBeVisible();
	expect(host.getByRole("button", { name: "Save defaults" })).toBeDisabled();

	await user.click(host.getByRole("button", { name: "Session defaults" }));
	expect(host.getByRole("group", { name: "Worker" })).toBeVisible();
	expect(host.queryByRole("group", { name: "Reviewer" })).toBeNull();
	expect(host.getByRole("textbox", { name: "Memory folder on this host" })).toBeVisible();
	const prompts = within(host.getByRole("region", { name: "Starter prompts" }));
	await user.click(prompts.getByRole("button", { name: "Remove starter prompt 1" }));
	expect(prompts.getByRole("textbox", { name: "Starter prompt 1 label" })).toHaveValue(defaultStarterPrompts[1].label);
	await user.click(prompts.getByRole("button", { name: "Restore default prompts" }));
	expect(prompts.getByRole("textbox", { name: "Starter prompt 1 label" })).toHaveValue(defaultStarterPrompts[0].label);
	expect(mocks.put).not.toHaveBeenCalled();
});

it("allows discarding an offline prompt draft and cancels the abandoned navigation", async () => {
	const { user, refresh } = await openHostSettings();
	const field = await screen.findByRole("textbox", { name: "Code review" });
	await user.type(field, "Keep me");
	mocks.status = "offline";
	refresh();
	await user.click(screen.getByRole("button", { name: "Session defaults" }));
	await user.click(await screen.findByRole("button", { name: "Keep editing" }));
	expect(field).toHaveValue("Keep me");
	await user.keyboard("{Escape}");
	await user.click(await screen.findByRole("button", { name: "Discard changes" }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(mocks.put).not.toHaveBeenCalled();
});

it.each(["Discard changes", "Keep editing"])("pauses guidance autosave across reconnect until %s", async (choice) => {
	mocks.put.mockResolvedValue({ data: {} });
	const { user, refresh } = await openHostSettings();
	await user.type(await screen.findByRole("textbox", { name: "Code review" }), "New guidance");
	mocks.status = "offline";
	refresh();
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	await screen.findByRole("dialog", { name: "Discard unsaved changes?" });
	mocks.status = "connected";
	refresh();
	// Stay in the confirmation longer than the editor's 650 ms autosave delay.
	await act(async () => { await new Promise(resolve => setTimeout(resolve, 800)); });
	expect(mocks.put).not.toHaveBeenCalled();
	await user.click(screen.getByRole("button", { name: choice }));
	if (choice === "Discard changes") {
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(mocks.put).not.toHaveBeenCalled();
	} else {
		await waitFor(() => expect(mocks.put).toHaveBeenCalledWith("/api/v1/settings/prompt-guidance", {
			body: { promptGuidance: { review: "New guidance" } },
		}), { timeout: 2000 });
		expect(screen.getByRole("textbox", { name: "Code review" })).toHaveValue("New guidance");
	}
});

it("keeps an incomplete work item draft through disconnect during confirmation", async () => {
	saveWorkItemDefaults("host", { ...settings, lead: { agent: "codex", agentConfig: {} } });
	const { user, refresh } = await openHostSettings();
	await user.click(screen.getByRole("button", { name: "Work item defaults" }));
	await user.selectOptions(await screen.findByRole("combobox", { name: "Lead interface" }), "tui");
	await user.click(screen.getByRole("button", { name: "Harnesses" }));
	await screen.findByRole("dialog", { name: "Discard unsaved changes?" });
	mocks.status = "offline";
	refresh();
	await user.click(screen.getByRole("button", { name: "Keep editing" }));
	expect(screen.getByText("Connect to this host to edit defaults.")).toBeVisible();
	mocks.status = "connected";
	refresh();
	expect(await screen.findByRole("combobox", { name: "Lead interface" })).toHaveValue("tui");
	expect(readWorkItemDefaults("host")?.mode).toBe("chat");
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	await user.click(await screen.findByRole("button", { name: "Discard changes" }));
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("cancels Back after a failed save so retrying keeps the draft open", async () => {
	mocks.put.mockResolvedValueOnce({ error: { message: "Unable to save guidance" } }).mockResolvedValueOnce({ data: {} });
	const { user } = await openHostSettings();
	await user.type(await screen.findByRole("textbox", { name: "Code review" }), "Edit");
	fireEvent.mouseDown(window, { button: 3 });
	fireEvent.mouseUp(window, { button: 3 });
	await user.click(await screen.findByRole("button", { name: "Keep editing" }));
	await user.click(screen.getByRole("button", { name: "Retry" }));
	await waitFor(() => expect(screen.queryByText("Unable to save guidance")).toBeNull());
	expect(mocks.put).toHaveBeenCalledTimes(2);
	expect(screen.getByRole("textbox", { name: "Code review" })).toHaveValue("Edit");
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("asks before leaving an incomplete lead configuration by navigation or Manage agents", async () => {
	saveWorkItemDefaults("host", { ...settings, lead: { agent: "codex", agentConfig: {} } });
	const { user } = await openHostSettings();
	await user.click(screen.getByRole("button", { name: "Work item defaults" }));
	const picker = await screen.findByRole("combobox", { name: "Lead interface" });
	await user.selectOptions(picker, "tui");
	expect(screen.getByRole("button", { name: "Save defaults" })).toBeDisabled();
	await user.click(screen.getByRole("button", { name: "Harnesses" }));
	await user.click(await screen.findByRole("button", { name: "Keep editing" }));
	expect(picker).toHaveValue("tui");
	act(() => useUiStore.getState().openGlobalSettings("harness", { hostId: "host", focusAgentId: "codex" }));
	await user.click(await screen.findByRole("button", { name: "Discard changes" }));
	expect(await screen.findByText("Harnesses for host")).toBeVisible();
	expect(readWorkItemDefaults("host")?.mode).toBe("chat");
});

it("keeps the interface picker disabled across pages and surfaces a late PATCH rejection", async () => {
	const patch = Promise.withResolvers<never>();
	mocks.patch.mockReturnValueOnce(patch.promise);
	const { user } = await openHostSettings();
	const picker = () => screen.getByRole("button", { name: "Default session interface" });
	await waitFor(() => expect(picker()).toBeEnabled());
	await user.click(picker());
	await user.click(await screen.findByRole("menuitem", { name: "Terminal UI" }));
	await user.click(screen.getByRole("button", { name: "Session defaults" }));
	expect(picker()).toBeDisabled();
	patch.reject(new Error("Interface change failed"));
	expect(await screen.findByText("Interface change failed")).toBeVisible();
	expect(picker()).toBeEnabled();
	expect(picker()).toHaveTextContent("Chat UI");
	expect(mocks.patch).toHaveBeenCalledTimes(1);
});

it("saves edits before switching pages in the same host dialog", async () => {
	saveWorkItemDefaults("host", { ...settings, lead: { agent: "codex", agentConfig: { model: "fixture" } } });
	const { user, dialog } = await openHostSettings();
	expect(screen.getByRole("button", { name: "Project defaults" })).toHaveAttribute("aria-current", "page");
	await user.click(screen.getByRole("button", { name: "Work item defaults" }));
	await user.selectOptions(await screen.findByRole("combobox", { name: "Lead interface" }), "tui");
	await user.click(screen.getByRole("button", { name: "Harnesses" }));
	expect(await screen.findByText("Harnesses for host")).toBeVisible();
	expect(readWorkItemDefaults("host")?.mode).toBe("tui");
	expect(screen.getByRole("dialog", { name: /Harnesses.*Fixture host/ })).toBe(dialog);
	await user.click(screen.getByRole("button", { name: "Session defaults" }));
	expect(screen.getByRole("dialog", { name: /Session defaults.*Fixture host/ })).toBe(dialog);
	await user.keyboard("{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["Archive", "Host settings", "Workflows"])("dismisses covering host %s before the queue draft and attachments", async (panel) => {
	const clear = vi.spyOn(useWorkQueueDraftStore.getState(), "clearDraft");
	const purge = vi.spyOn(attachmentHooks, "purgeFileAttachments");
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	render(<QueryClientProvider client={cache}><TooltipProvider><ThinBackNavigation><ThinShell /></ThinBackNavigation></TooltipProvider></QueryClientProvider>);
	const user = userEvent.setup();
	await user.click(await screen.findByRole("button", { name: "Work item" }));
	const prompt = screen.getByRole("textbox", { name: "Work item prompt" });
	await user.type(prompt, "Keep this covered queue draft");
	await user.upload(screen.getByLabelText("Work item attachments"), new File(["spec"], "spec.txt", { type: "text/plain" }));
	await screen.findByRole("button", { name: "Remove spec.txt" });
	const draft = useWorkQueueDraftStore.getState().drafts[draftKey];
	clear.mockClear(); purge.mockClear();
	await user.click(screen.getByRole("button", { name: panel }));
	if (panel === "Host settings") {
		await user.click(await screen.findByRole("button", { name: "Work item defaults" }));
		expect(await screen.findByRole("dialog", { name: /Work item defaults.*Fixture host/ })).toBeVisible();
	} else expect(await screen.findByRole("heading", { name: panel })).toBeVisible();
	if (panel === "Workflows") expect(prompt.closest("[inert]")).not.toBeNull();
	const back = () => { fireEvent.mouseDown(window, { button: 3 }); fireEvent.mouseUp(window, { button: 3 }); };
	back();
	expect(screen.queryByRole("button", { name: "Back to sessions" })).toBeNull();
	expect(screen.getByRole("textbox", { name: "Work item prompt" })).toBe(prompt);
	expect(prompt.closest("[inert]")).toBeNull();
	expect(prompt).toHaveValue("Keep this covered queue draft");
	expect(screen.getByRole("button", { name: "Remove spec.txt" })).toBeVisible();
	expect(useWorkQueueDraftStore.getState().drafts[draftKey]).toEqual(draft);
	expect(clear).not.toHaveBeenCalled(); expect(purge).not.toHaveBeenCalled();
	expect(mocks.delete).not.toHaveBeenCalled(); expect(mocks.post).not.toHaveBeenCalled();
	expect(mocks.history.location.href).toBe("/host/host/project/project/queue");
	// Once uncovered, the next Back is an intentional editor close.
	back();
	expect(screen.queryByRole("dialog", { name: "New work item" })).toBeNull();
	expect(clear).toHaveBeenCalledTimes(1); expect(purge).toHaveBeenCalledTimes(1);
	expect(useWorkQueueDraftStore.getState().drafts[draftKey]).toBeUndefined();
	expect(mocks.delete).not.toHaveBeenCalled();
});

async function embeddedQueue({ draft = false, loading = false } = {}) {
	const ref = "team.build@1";
	const source = JSON.stringify({ id: ref, steps: [{ end: {} }] });
	const item = { id: "saved", state: "pending", prompt: "Saved prompt", laneId: "lane", settings, revision: 1 };
	const pending = Promise.withResolvers<void>();
	const get = mocks.get.getMockImplementation()!;
	mocks.get.mockImplementation(async (path: string) => {
		if (path.endsWith("/workflows")) return { data: {
			examples: [], contracts: [], calls: { [ref]: {} }, templates: [],
			definitions: [{ ref, source, document: source, published: true, taskType: "implementation", revision: 1 }],
		} };
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "implementation" }] } };
		if (path.endsWith("/items/{itemId}")) {
			if (loading) await pending.promise;
			return { data: { item } };
		}
		return get(path);
	});
	mocks.post.mockResolvedValue({ data: { items: [{ kind: "Queue item", id: item.id, title: "Linked item", root: ref }] } });
	const purge = vi.spyOn(attachmentHooks, "purgeFileAttachments");
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={cache}><TooltipProvider><ThinBackNavigation><ThinShell /></ThinBackNavigation></TooltipProvider></QueryClientProvider>);
	const user = userEvent.setup();
	const create = await screen.findByRole("button", { name: "Work item" });
	if (draft) {
		await user.click(create);
		await user.type(screen.getByRole("textbox", { name: "Work item prompt" }), "Unrelated draft");
		await user.upload(screen.getByLabelText("Work item attachments"), new File(["spec"], "original.txt", { type: "text/plain" }));
		await screen.findByRole("button", { name: "Remove original.txt" });
	}
	const original = useWorkQueueDraftStore.getState().drafts[draftKey];
	await user.click(screen.getByRole("button", { name: "Workflows" }));
	const library = within(await screen.findByRole("region", { name: "Workflows" }));
	await user.click(await library.findByRole("button", { name: /Build.*Published/ }));
	await user.click(library.getByRole("button", { name: "Connections" }));
	await user.click(await library.findByRole("button", { name: "Open queue item" }));
	await library.findByRole("region", { name: "Project work queue" });
	if (!loading) await library.findByRole("dialog", { name: "Work item" });
	return { user, library, pending, purge, original };
}

it("closes Settings before the edited work item in workflow activity", async () => {
	const { user, library, purge } = await embeddedQueue();
	const prompt = library.getByRole("textbox", { name: "Work item prompt" });
	await user.type(prompt, " with edits");
	await user.upload(library.getByLabelText("Work item attachments"), new File(["changes"], "pending.txt", { type: "text/plain" }));
	await library.findByRole("button", { name: "Remove pending.txt" });
	await user.click(screen.getByRole("button", { name: "Settings" }));
	const settingsDialog = await screen.findByRole("dialog", { name: /Appearance/ });
	fireEvent.keyDown(window, { key: "BrowserBack" });
	await waitFor(() => expect(settingsDialog).not.toBeInTheDocument());
	expect(library.getByRole("textbox", { name: "Work item prompt" })).toHaveValue("Saved prompt with edits");
	expect(library.getByRole("button", { name: "Remove pending.txt" })).toBeVisible();
	expect(purge).not.toHaveBeenCalled();
});

it.each([true, false])("preserves the covered queue draft on Back from a linked item (loading %s)", async loading => {
	const { user, library, pending, purge, original } = await embeddedQueue({ draft: true, loading });
	if (!loading) fireEvent.keyDown(window, { key: "BrowserBack" });
	expect(library.queryByRole("dialog", { name: "New work item" })).toBeNull();
	expect(library.getByRole("button", { name: "Work item" })).toBeDisabled();
	expect(library.getByRole("button", { name: "Add work" })).toBeDisabled();
	await user.click(library.getByRole("button", { name: "Back to workflow" }));
	await act(async () => pending.resolve());
	expect(useWorkQueueDraftStore.getState().drafts[draftKey]).toEqual(original);
	expect(purge).not.toHaveBeenCalledWith(JSON.stringify(["queue", "host", "project", original.requestId]));
	expect(library.getByRole("button", { name: "Connections" })).toBeVisible();
	await user.click(library.getByRole("button", { name: "Back to workflows" }));
	await user.click(library.getByRole("button", { name: "Back to workspace" }));
	expect(screen.getByRole("textbox", { name: "Work item prompt" })).toHaveValue("Unrelated draft");
	expect(screen.getByRole("button", { name: "Remove original.txt" })).toBeVisible();
});
