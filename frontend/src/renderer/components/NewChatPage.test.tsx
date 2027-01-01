import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { purgeFileAttachments } from "../hooks/useFileAttachments";
import { chatDraftScopeKey, prepareChatComposerDelivery, readChatSessionDraft, writeChatComposerText } from "../lib/chat-drafts";
import { REPORT_PROBLEM_PROMPT } from "../lib/report-problem";
import type { ApprovalMode, ChatModel } from "../types/conversation";
import { rememberChatSettingsTemplate } from "../lib/chat-settings-template";
import type { AgentSwitchProps, PickerSource } from "./chat/AgentSwitchPicker";
import type { ChatWorkspaceProps } from "./chat/ChatWorkspace";
import { saveRunDraft } from "../lib/workflow-recovery";
import { TooltipProvider } from "./ui/tooltip";
import { ChatComposer } from "./chat/ChatComposer";
import { NewChatPage } from "./NewChatPage";
import { remoteProjectsQueryKey, remoteSessionsQueryKey, remoteWorkspaceQueryKey, useWorkspaceSession } from "../hooks/useWorkspaceQuery";
import { useUiStore } from "../stores/ui-store";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";

const h = vi.hoisted(() => ({
	navigate: vi.fn(),
	remoteGet: vi.fn(),
	launch: vi.fn(),
	launchFallback: vi.fn(),
	fallbackAction: undefined as string | undefined,
	error: undefined as string | undefined,
	status: undefined as string | undefined,
	errorAction: undefined as { label: string; onClick: () => void; input?: { label: string; value: string; onChange: (value: string) => void } } | undefined,
	replay: { workflowReaderKey: undefined as string | undefined, workflowRef: undefined as string | undefined, agent: "codex", model: "gpt-6", effort: "high", approvalMode: undefined as string | undefined, mode: undefined as string | undefined },
	workspace: undefined as ChatWorkspaceProps | undefined,
	harness: "codex",
	chatModels: [{ id: "gpt-6", displayName: "GPT-6", default: true }] as ChatModel[],
	model: "gpt-6",
	approvalMode: "auto" as ApprovalMode,
	approvalModes: undefined as ApprovalMode[] | undefined,
	modelWarning: undefined as string | undefined,
	modelWarningRetries: true,
	workspaces: [] as Array<Record<string, unknown>>,
	launchOptions: vi.fn(),
	panelValid: true,
	chooseTurnSettings: vi.fn(),
	submit: vi.fn(),
	recoveryControls: false,
	preparedSessionId: undefined as string | undefined,
}));

vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => h.navigate,
	useRouter: () => ({ preloadRoute: async () => undefined, history: { canGoBack: () => false, back: vi.fn() } }),
}));
// What the settings bar's agent and model picker is given; the picker is tested on its own.
const modelPicker = vi.hoisted(() => ({ current: undefined as PickerSource | undefined, agentSwitch: undefined as AgentSwitchProps | undefined }));
vi.mock("./chat/AgentSwitchPicker", async (original) => ({
	...await original<typeof import("./chat/AgentSwitchPicker")>(),
	AgentModelPicker: ({ current, agentSwitch }: { current: PickerSource; agentSwitch: AgentSwitchProps }) => {
		modelPicker.current = current;
		modelPicker.agentSwitch = agentSwitch;
		return null;
	},
}));
vi.mock("./chat/ChatWorkspace", () => ({
	ChatWorkspace: (props: ChatWorkspaceProps) => {
		h.workspace = props;
		if (h.preparedSessionId) return <><ChatComposer parkUnsentSends={props.parkUnsentSends} sendBlockedReason={props.sendBlockedReason} draftSessionId={props.uiSessionId} onSend={(text, files, id) => props.onSend!(text, files, id)}
			holdAttachments={props.holdAttachments} onStageAttachments={props.onStageAttachments} />{props.draftNotice}</>;
		const fields = typeof props.welcomeFields === "function" ? props.welcomeFields(h.submit) : props.welcomeFields;
		return <>{fields}{fields || h.recoveryControls ? props.composerTray : null}{props.draftNotice}</>;
	},
}));
vi.mock("./TaskComposer", () => ({
	useTaskLaunch: (options: unknown) => (h.launchOptions(options), {
		launch: h.launch,
		launchFallback: h.launchFallback,
		fallbackAction: h.fallbackAction,
		fallbackLabel: "Create as Terminal UI",
		error: h.error,
		status: h.status,
		errorAction: h.errorAction,
		submitMode: undefined,
		canSubmit: h.panelValid,
		workflowPreviewReady: h.panelValid,
		preparedSessionId: h.preparedSessionId,
		workflowControl: h.recoveryControls ? { value: { taskType: "planning", workflowRef: h.replay.workflowRef }, hostId: "box", projectId: "proj-1",
			onChange: vi.fn(), review: { worker: "codex", autoReview: false } } : undefined,
		canRetryPending: true,
		launchSnapshot: () => ({ ...h.replay }),
		effectiveInterface: "chat",
		refreshModels: async () => undefined,
		modelWarning: h.modelWarning,
		modelWarningRetries: h.modelWarningRetries,
		chatModels: h.chatModels,
		turnSettings: { model: h.model, reasoningEffort: "high", approvalMode: h.approvalMode },
		approvalModes: h.approvalModes,
		chooseTurnSettings: h.chooseTurnSettings,
		agent: { value: h.harness },
		model: {},
		effort: {},
		showEffort: false,
		renderAgentControl: () => null,
		renderModelControl: () => null,
		renderEffortControl: () => null,
	}),
}));
vi.mock("../lib/host-clients", async (original) => ({
	...await original<typeof import("../lib/host-clients")>(),
	clientForHost: () => ({ GET: h.remoteGet }),
	clientForSessionHost: () => ({ GET: h.remoteGet, POST: async () => ({ data: { paths: ["staged.pdf"] } }) }),
}));
vi.mock("../hooks/useWorkspaceQuery", async (original) => ({
	...await original<typeof import("../hooks/useWorkspaceQuery")>(),
	useWorkspaceQuery: () => ({ data: h.workspaces }),
	useRemoteWorkspaces: () => ({ data: [] }),
}));

const draftScope = { sessionId: "new-chat:local", incarnation: "new-chat:local" };

function readerConflict() {
	return Object.assign(new Error("Reader changed"), { name: "TaskCreateError", code: "TASK_CHANGED", status: 409 });
}

function renderPage() {
	const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const page = (projectId: string) => <QueryClientProvider client={queryClient}><NewChatPage projectId={projectId} /></QueryClientProvider>;
	const { rerender } = render(page("proj-1"));
	return Object.assign(queryClient, { showProject: (projectId: string) => rerender(page(projectId)), refresh: () => rerender(page("proj-1")) });
}

beforeEach(() => {
	window.localStorage.removeItem("ao.newTask.pendingLaunch.v1");
	useUiStore.setState({ chatSendKeyMode: "enter" });
	h.navigate.mockReset();
	h.launch.mockReset();
	h.panelValid = true;
	h.chooseTurnSettings.mockReset();
	h.launchFallback.mockReset();
	h.fallbackAction = undefined;
	h.error = undefined;
	h.status = undefined;
	h.errorAction = undefined;
	h.replay = { workflowReaderKey: undefined, workflowRef: undefined, agent: "codex", model: "gpt-6", effort: "high", approvalMode: undefined, mode: undefined };
	h.workspace = undefined;
	h.harness = "codex";
	h.chatModels = [{ id: "gpt-6", displayName: "GPT-6", default: true }];
	h.model = "gpt-6";
	modelPicker.current = undefined;
	modelPicker.agentSwitch = undefined;
	h.approvalMode = "auto";
	h.approvalModes = undefined;
	h.modelWarning = undefined;
	h.modelWarningRetries = true;
	h.recoveryControls = false;
	h.preparedSessionId = undefined;
	h.submit.mockReset();
	h.workspaces = [{ id: "proj-1", name: "Project", kind: "project", sessions: [] }];
	window.localStorage.clear();
});

describe("NewChatPage", () => {
	it("opens the actual eligible workflow picker when the question needs re-entry", async () => {
		h.recoveryControls = true;
		h.remoteGet.mockImplementation(async (path: string) => ({ data: path.endsWith("/task-types") ?
			{ types: [{ type: "planning" }] } : { definitions: [{ ref: "team.compare@2", taskType: "planning", published: true }] } }));
		saveRunDraft("box", "proj-1", { draftId: "another", missing: true });
		render(<QueryClientProvider client={new QueryClient()}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId="another" />
		</QueryClientProvider>);
		const dialog = await screen.findByRole("dialog", { name: "Workflow choices" });
		expect(dialog).toHaveTextContent("Compare");
		expect(screen.getByText(/The original question is unavailable/)).toBeVisible();
		expect(h.launch).not.toHaveBeenCalled();
	});

	it("enters the recovered Planning composer without submitting or replacing the host draft", async () => {
		h.recoveryControls = true;
		h.replay.workflowRef = "team.compare@2";
		h.remoteGet.mockImplementation(async (path: string) => ({ data: path.endsWith("/task-types") ?
			{ types: [{ type: "planning" }] } : { definitions: [{ ref: "team.compare@2", taskType: "planning", published: true, requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:1} } }] } }));
		const scope = "new-chat:" + JSON.stringify(["box", "proj-1", "recovery", "specific"]);
		writeChatComposerText(scope, "What about foldable phones?");
		writeChatComposerText("new-chat:box", "Do not replace");
		saveRunDraft("box", "proj-1", { draftId: "specific", ref: "team.compare@2", missing: false });
		render(<QueryClientProvider client={new QueryClient()}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId="specific" />
		</QueryClientProvider>);
		expect(h.launchOptions).toHaveBeenCalledWith(expect.objectContaining({
			initialWorkflow: { taskType: "planning", workflowRef: "team.compare@2" },
		}));
		expect(h.workspace!.uiSessionId).toBe(scope);
		expect(readChatSessionDraft(scope).composer.text).toBe("What about foldable phones?");
		expect(readChatSessionDraft("new-chat:box").composer.text).toBe("Do not replace");
		expect(h.launch).not.toHaveBeenCalled();
		expect(await screen.findByText(/Attach your documents before sending/)).toBeVisible();
	});

	it.each(["reload", "Back"])("keeps an edited recovery draft addressable after %s", async navigation => {
		const draft = { draftId: "restore-" + navigation, ref: "team.compare@2", missing: false };
		const scope = "new-chat:" + JSON.stringify(["box", "proj-1", "recovery", draft.draftId]);
		saveRunDraft("box", "proj-1", draft);
		useUiStore.getState().requestNewTask("proj-1", "box", { recovery: draft });
		writeChatComposerText("new-chat:box", "Ordinary draft");
		const renderRoute = () => render(<QueryClientProvider client={new QueryClient()}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId={draft.draftId} />
		</QueryClientProvider>);
		const view = renderRoute();
		const text = "Edited question";
		const id = "pending-" + navigation;
		writeChatComposerText(scope, text);
		prepareChatComposerDelivery({ sessionId: scope, incarnation: scope }, { kind: "send", clientMessageId: id, requestText: text, composerText: text, attachments: [] });
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch")).mockResolvedValueOnce("next");
		const send = () => Promise.resolve(h.workspace!.onSend!(text, undefined, id));
		await act(async () => { await expect(send()).rejects.toThrow("Failed to fetch"); });
		view.unmount();
		if (navigation === "reload") useUiStore.setState({ newTaskRequest: null });
		else useUiStore.getState().requestNewTask("proj-1", "box");
		renderRoute();
		expect(h.workspace!.uiSessionId).toBe(scope);
		expect(h.launchOptions).toHaveBeenLastCalledWith(expect.objectContaining({
			initialWorkflow: { taskType: "planning", workflowRef: draft.ref },
		}));
		expect(readChatSessionDraft(scope).composer.delivery?.clientMessageId).toBe(id);
		expect(h.launch).toHaveBeenCalledTimes(1);
		await act(async () => { await send(); });
		expect(h.launch.mock.calls[1][1]).toMatchObject({ retryPending: true, clientRequestId: id });
		expect(readChatSessionDraft("new-chat:box").composer.text).toBe("Ordinary draft");
	});

	it("blocks unavailable recovery metadata instead of opening the ordinary draft", () => {
		const draft = { draftId: "missing", ref: "team.compare@2", missing: false };
		saveRunDraft("other-host", "proj-1", draft);
		saveRunDraft("box", "other-project", draft);
		render(<QueryClientProvider client={new QueryClient()}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId="missing" />
		</QueryClientProvider>);
		expect(screen.getByRole("alert")).toHaveTextContent("recovery draft is unavailable");
		expect(h.workspace).toBeUndefined();
	});

	it("keeps the host composer separate from the exact library selection across Back", () => {
		const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		const renderDraft = () => render(<QueryClientProvider client={cache}>
			<NewChatPage hostId="box" projectId="proj-1" workflow={{ ref: "team.design@9", type: "planning", onCreated: vi.fn() }} />
		</QueryClientProvider>);
		writeChatComposerText("new-chat:box", "Do not replace");
		const view = renderDraft();
		expect(h.launchOptions).toHaveBeenCalledWith(expect.objectContaining({
			hostId: "box", projectId: "proj-1", initialWorkflow: { taskType: "planning", workflowRef: "team.design@9" },
		}));
		const scope = h.workspace!.uiSessionId!;
		expect(scope).not.toBe("new-chat:box");
		writeChatComposerText(scope, "A different unsent task");
		view.unmount();
		renderDraft();
		expect(readChatSessionDraft(h.workspace!.uiSessionId!).composer.text).toBe("A different unsent task");
		expect(readChatSessionDraft("new-chat:box").composer.text).toBe("Do not replace");
		expect(h.launch).not.toHaveBeenCalled();
	});

	it.each(["current", "lagging", "failed"])("opens a new task with a cached board and a %s sidebar refresh", async (refresh) => {
		const queryClient = new QueryClient({ defaultOptions: { queries: { staleTime: 10_000, retry: false } } });
		const projects = [{ id: "proj-1", name: "Project" }];
		const sessions = [{ id: "sess-1", projectId: "proj-1", harness: "codex", mode: "chat", status: "working" }];
		queryClient.setQueryData(remoteWorkspaceQueryKey("asb"), h.workspaces);
		queryClient.setQueryData(remoteProjectsQueryKey("asb"), projects);
		const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
		const sidebar = vi.fn(async () => {
			if (refresh === "failed") throw new Error("Sidebar unavailable");
			return refresh === "current" ? sessions : [];
		});
		renderHook(() => useQuery({ queryKey: remoteSessionsQueryKey("asb"), initialData: [], queryFn: sidebar }), { wrapper });
		const detail = Promise.withResolvers<{ data: { sessions: typeof sessions } }>();
		h.remoteGet.mockReset().mockImplementation(async (path: string) =>
			path === "/api/v1/projects" ? { data: { projects } } : detail.promise);
		h.launch.mockResolvedValue("sess-1");
		render(<NewChatPage projectId="proj-1" hostId="asb" />, { wrapper });

		let sent!: Promise<unknown>;
		act(() => { sent = Promise.resolve(h.workspace?.onSend?.("Fix the build")); });
		await waitFor(() => expect(sidebar).toHaveBeenCalledOnce());
		if (refresh !== "current") {
			await waitFor(() => expect(h.remoteGet).toHaveBeenCalledWith("/api/v1/sessions"));
			expect(h.navigate).not.toHaveBeenCalled();
			expect(h.workspace?.localEchos).toMatchObject([{ text: "Fix the build" }]);
		}
		await act(async () => {
			detail.resolve({ data: { sessions } });
			await sent;
		});
		await waitFor(() => expect(h.navigate).toHaveBeenCalledWith(expect.objectContaining({
			params: { hostId: "asb", projectId: "proj-1", sessionId: "sess-1" },
		})));

		const { result } = renderHook(() => useWorkspaceSession("sess-1", "asb", false), { wrapper });
		if (refresh === "current") expect(h.remoteGet).not.toHaveBeenCalled();
		expect(result.current.data).toMatchObject({ hostId: "asb", id: "sess-1", workspaceId: "proj-1" });
	});

	it.each(["proj-1", STANDALONE_WORKSPACE_ID])("starts an extra agent in %s through the same chat page with its name and a fixed parent", async (projectId) => {
		h.launch.mockResolvedValue("proj-2");
		const onCreated = vi.fn();
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		render(<QueryClientProvider client={queryClient}><NewChatPage projectId={projectId} hostId="asb" taskAgent={{ parentId: "task-1", onCreated, onCancel: vi.fn() }} /></QueryClientProvider>);
		expect(h.workspace?.uiSessionId).toBe("new-chat:asb:task-agent:task-1");
		render(<QueryClientProvider client={queryClient}>{h.workspace?.draftSettings}</QueryClientProvider>);
		expect(modelPicker.agentSwitch).toMatchObject({ projectId, hostId: "asb" });
		fireEvent.change(screen.getByLabelText("Agent name"), { target: { value: "Second review" } });
		expect(h.launchOptions).toHaveBeenLastCalledWith({ projectId, hostId: "asb", taskParentId: "task-1", taskAgentName: "Second review" });
		await act(async () => { await h.workspace!.onSend!("Review cancellation"); });
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("proj-2"));
		expect(h.navigate).not.toHaveBeenCalled();
	});
	it("requires an agent name and can explicitly start an empty conversation", async () => {
		h.launch.mockResolvedValue("proj-2");
		const onCreated = vi.fn();
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		render(<QueryClientProvider client={queryClient}><NewChatPage projectId="proj-1" hostId="asb" taskAgent={{ parentId: "task-1", onCreated, onCancel: vi.fn() }} /></QueryClientProvider>);
		await act(async () => { await expect(h.workspace!.onSend!("Review")).rejects.toMatchObject({ code: "TASK_CREATE_FAILED" }); });
		expect(h.launch).not.toHaveBeenCalled();
		fireEvent.change(screen.getByLabelText("Agent name"), { target: { value: "Next round" } });
		fireEvent.click(screen.getByRole("button", { name: "Start empty" }));
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("proj-2"));
		expect(h.launch).toHaveBeenCalledWith("", expect.objectContaining({ clientRequestId: expect.any(String) }));
	});

	it.each([
		{ mode: "enter" as const, plainEnter: true },
		{ mode: "mod-enter" as const, plainEnter: false },
	])("submits from the agent name field on the configured send key ($mode)", ({ mode, plainEnter }) => {
		useUiStore.setState({ chatSendKeyMode: mode });
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		render(<QueryClientProvider client={queryClient}><NewChatPage projectId="proj-1" hostId="asb" taskAgent={{ parentId: "task-1", onCreated: vi.fn(), onCancel: vi.fn() }} /></QueryClientProvider>);
		const input = screen.getByRole("textbox", { name: "Agent name" });
		fireEvent.change(input, { target: { value: "Second review" } });

		fireEvent.keyDown(input, { key: "Enter" });
		expect(h.submit).toHaveBeenCalledTimes(plainEnter ? 1 : 0);

		// The composer's modifier send key works in both modes.
		fireEvent.keyDown(input, { key: "Enter", metaKey: true });
		fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
		expect(h.submit).toHaveBeenCalledTimes((plainEnter ? 1 : 0) + 2);

		// Shift, Alt, and input-method Enters stay in the field, as do other keys.
		fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
		fireEvent.keyDown(input, { key: "Enter", altKey: true });
		fireEvent.keyDown(input, { key: "Enter", altKey: true, metaKey: true });
		fireEvent.keyDown(input, { key: "Enter", isComposing: true });
		fireEvent.keyDown(input, { key: "Enter", keyCode: 229 });
		fireEvent.keyDown(input, { key: "a" });
		expect(h.submit).toHaveBeenCalledTimes((plainEnter ? 1 : 0) + 2);
	});

	it.each(["", "   "])("validates the agent name %j before delivery and clears the error after correction", async (name) => {
		h.launch.mockResolvedValue("agent-2");
		const onCreated = vi.fn();
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		render(<QueryClientProvider client={queryClient}><NewChatPage projectId="proj-1" hostId="asb" taskAgent={{ parentId: "task-1", onCreated, onCancel: vi.fn() }} /></QueryClientProvider>);
		const input = screen.getByRole("textbox", { name: "Agent name" });
		expect(input).toBeRequired();
		expect(screen.queryByRole("alert")).toBeNull();
		fireEvent.change(input, { target: { value: name } });
		act(() => { expect(h.workspace!.validateSend!()).toBe(false); });
		expect(input).toHaveFocus();
		expect(input).toHaveAttribute("aria-invalid", "true");
		expect(input).toHaveAccessibleDescription("Agent name is required. Enter a name to continue.");
		expect(screen.getByRole("alert")).toHaveTextContent("Agent name is required.");
		expect(h.launch).not.toHaveBeenCalled();
		expect(window.localStorage.getItem("ao.newTask.pendingLaunch.v1")).toBeNull();
		fireEvent.change(input, { target: { value: "Review" } });
		expect(screen.queryByRole("alert")).toBeNull();
		expect(input).toHaveAttribute("aria-invalid", "false");
		act(() => { expect(h.workspace!.validateSend!()).toBe(true); });
		await act(async () => { await h.workspace!.onSend!("Review cancellation"); });
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("agent-2"));
	});

	it("offers Retry beside a model notice only when reading the list again can clear it", () => {
		h.modelWarning = "Couldn't load models for Codex.";
		renderPage();
		expect(screen.getByText("Couldn't load models for Codex.")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
		cleanup();
		h.modelWarning = "This project's model is unavailable. Choose another model.";
		h.modelWarningRetries = false;
		renderPage();
		expect(screen.getByText(/model is unavailable/)).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
	});
	it("shows a confirmed branch choice as status before the next send", () => {
		h.status = "Branch fix/login selected for your next task.";
		renderPage();
		expect(screen.getByRole("status").textContent).toContain("fix/login");
		expect(screen.queryByRole("alert")).toBeNull();
	});
	it("creates the session on first send and hands its brief to the session chat", async () => {
		let resolve!: (sessionId: string) => void;
		h.launch.mockReturnValue(new Promise<string>((done) => { resolve = done; }));
		const queryClient = renderPage();
		expect(h.workspace?.draftSettings).toBeTruthy();

		let sent!: Promise<unknown>;
		act(() => { sent = Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")); });
		// While the session is created the brief is already the user's turn; only the
		// project picker leaves, and the agent, model, and effort hold still.
		expect(h.workspace?.localEchos).toEqual([expect.objectContaining({ clientMessageId: "cid-1", text: "Fix the build" })]);
		expect(h.workspace?.draftSettings).toEqual(expect.objectContaining({ props: expect.objectContaining({
			harness: "codex",
			settings: { model: "gpt-6", reasoningEffort: "high", approvalMode: "auto" },
		}) }));
		expect(h.workspace?.openingStartedAt).toEqual(expect.any(String));
		await waitFor(() => expect(h.launch).toHaveBeenCalledWith("Fix the build", {
			clientRequestId: "cid-1",
			retryPending: false,
			replay: { agent: "codex", model: "gpt-6", effort: "high", approvalMode: undefined, mode: undefined },
		}));

		await act(async () => {
			resolve("sess-1");
			await sent;
		});
		expect(queryClient.getQueryData(["session-launch-settings", "sess-1"])).toEqual(expect.objectContaining({
			harness: "codex",
			settings: { model: "gpt-6", reasoningEffort: "high", approvalMode: "auto" },
		}));
		expect(queryClient.getQueryData(["session-opening-started", "sess-1"])).toEqual(expect.any(String));
		expect(queryClient.getQueryData(["conversation-local-echos"])).toEqual({
			"sess-1": [expect.objectContaining({ clientMessageId: "cid-1", text: "Fix the build", opening: true })],
		});
		await waitFor(() => expect(h.navigate).toHaveBeenCalledWith({
			to: "/projects/$projectId/sessions/$sessionId",
			params: { projectId: "proj-1", sessionId: "sess-1" },
			replace: true,
		}));
	});

	it("keeps the tray available when Enter arrives during a fresh panel preview", async () => {
		h.panelValid = false;
		const page = renderPage();
		const send = () => Promise.resolve(h.workspace!.onSend!("Keep my brief", undefined, "fresh-send"));
		await act(async () => {
			await expect(send()).rejects.toMatchObject({
				code: "TASK_CREATE_FAILED",
				message: expect.stringMatching(/workflow preview/i),
			});
		});
		expect(h.workspace!.localEchos).toBeUndefined();
		expect(h.workspace!.composerTray).toBeTruthy();
		expect(h.launch).not.toHaveBeenCalled();
		expect(window.localStorage.getItem("ao.newTask.pendingLaunch.v1")).toBeNull();
		h.panelValid = true;
		h.launch.mockResolvedValueOnce("session");
		page.refresh();
		await act(async () => { await send(); });
		expect(h.launch).toHaveBeenCalledWith("Keep my brief", expect.objectContaining({ retryPending: false }));
	});

	it.each(["committed", "empty", "wrong project", "wrong request", "offline"])("checks a pre-upgrade workflow receipt before retry (%s)", async outcome => {
		const id = "before-upgrade";
		const text = "Compare sources";
		const ref = "team.study@2";
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: id, requestText: text, composerText: text, attachments: [] });
		const journal = "ao.newTask.pendingLaunch.v1";
		localStorage.setItem(journal, JSON.stringify({ local: {
			clientMessageId: id, projectId: "proj-1", replay: { ...h.replay, taskType: "planning", workflowRef: ref },
			settings: {}, documents: outcome === "committed" ? [{ name: "lost.txt", digest: "missing" }] : [],
		} }));
		h.remoteGet.mockResolvedValue(outcome === "offline" ? { error: { message: "Offline" } } : {
			data: { clientRequestId: outcome === "wrong request" ? "other" : id, projectId: outcome === "wrong project" ? "other" : "proj-1", sessionId: outcome === "committed" ? "existing" : "" },
		});
		const page = renderPage();
		const retry = () => Promise.resolve(h.workspace!.onSend!(text, undefined, id));
		expect(h.workspace!.sendBlockedReason).toBeUndefined();
		await act(async () => { await retry().catch(() => undefined); });
		expect(h.remoteGet).toHaveBeenCalledWith("/api/v1/projects/{projectId}/task-receipts/{clientRequestId}",
			expect.objectContaining({ params: { path: { projectId: "proj-1", clientRequestId: id } } }));
		expect(h.launch).not.toHaveBeenCalled();
		if (outcome === "committed") {
			await waitFor(() => expect(h.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { projectId: "proj-1", sessionId: "existing" } })));
			expect(JSON.parse(localStorage.getItem(journal)!).local).toBeUndefined();
			return;
		}
		expect(h.navigate).not.toHaveBeenCalled();
		expect(JSON.parse(localStorage.getItem(journal)!).local.clientMessageId).toBe(id);
		if (outcome !== "empty") {
			expect(screen.getByRole("alert")).toHaveTextContent(/receipt/i);
			return;
		}
		expect(screen.getByRole("status")).toHaveTextContent(/Review.*team.study@2/);
		expect(h.workspace!.sendBlockedReason).toBeDefined();
		h.replay = { ...h.replay, workflowRef: ref, workflowReaderKey: "reviewed" };
		h.launch.mockResolvedValueOnce("new");
		page.refresh();
		expect(h.workspace!.sendBlockedReason).toBeUndefined();
		await act(async () => { await retry(); });
		expect(h.launch).toHaveBeenCalledExactlyOnceWith(text, expect.objectContaining({
			clientRequestId: id, replay: expect.objectContaining({ workflowRef: ref, workflowReaderKey: "reviewed" }),
		}));
	});

	it.each(["empty", "committed", "offline"])("reconciles a lost workflow send when the retry gets TASK_CHANGED (%s receipt)", async outcome => {
		const id = "reader-retry";
		const text = "Compare sources";
		const files = [{ name: "notes.txt", mimeType: "text/plain", data: btoa("Notes") }];
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: id, requestText: text, composerText: text, attachments: [] });
		h.replay = { ...h.replay, workflowRef: "team.study@2", workflowReaderKey: "A" };
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch")).mockRejectedValueOnce(readerConflict()).mockResolvedValueOnce("accepted");
		h.remoteGet.mockReset().mockResolvedValue({ data: { projectId: "proj-1", clientRequestId: id, sessionId: outcome === "committed" ? "existing" : "" } });
		if (outcome === "offline") h.remoteGet.mockRejectedValueOnce(new TypeError("Offline"));
		const page = renderPage();
		const retry = () => Promise.resolve(h.workspace!.onSend!(text, undefined, id));
		await act(async () => { await expect(h.workspace!.onSend!(text, files, id)).rejects.toThrow("Failed to fetch"); });
		h.replay = { ...h.replay, workflowReaderKey: "B" };
		h.panelValid = false;
		page.refresh();
		await act(async () => { await retry().catch(() => undefined); });
		expect(h.launch.mock.calls[1][1]).toMatchObject({ clientRequestId: id, attachments: files, replay: { workflowReaderKey: "A" } });
		expect(h.remoteGet).toHaveBeenCalledWith("/api/v1/projects/{projectId}/task-receipts/{clientRequestId}",
			expect.objectContaining({ params: { path: { projectId: "proj-1", clientRequestId: id } } }));
		if (outcome === "committed") {
			await waitFor(() => expect(h.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { projectId: "proj-1", sessionId: "existing" } })));
			expect(h.launch).toHaveBeenCalledTimes(2);
		} else {
			if (outcome === "offline") {
				expect(screen.getByRole("alert")).toHaveTextContent(/receipt/i);
				await act(async () => { await expect(retry()).rejects.toThrow("Review workflow"); });
			}
			expect(screen.getByRole("status")).toHaveTextContent(/Review.*team.study@2/);
			expect(h.workspace!.sendBlockedReason).toBeDefined();
			h.panelValid = true;
			page.refresh();
			expect(h.workspace!.sendBlockedReason).toBeUndefined();
			expect(h.launch).toHaveBeenCalledTimes(2);
			await act(async () => { await retry(); });
			expect(h.launch.mock.calls[2]).toEqual([text, { clientRequestId: id, attachments: files, retryPending: true, replay: h.replay }]);
		}
		expect(JSON.parse(localStorage.getItem("ao.newTask.pendingLaunch.v1")!).local).toBeUndefined();
	});

	it("retries a lost launch with the original panel and ID when the frozen preview fails", async () => {
		const id = "panel-retry";
		const text = "Review this change";
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: id, requestText: text, composerText: text, attachments: [] });
		const selection = {
			...h.replay, mode: "chat", approvalMode: "auto",
			workflowRef: "team.design-first@2", workflowReaderKey: "readers", workflowPanelKey: "original",
			workflowPublisher: { id: 7, login: "owner" },
		};
		const initial = h.replay;
		h.replay = selection;
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch")).mockResolvedValueOnce("session");
		const page = renderPage();
		const send = () => Promise.resolve(h.workspace!.onSend!(text, undefined, id));
		await act(async () => { await expect(send()).rejects.toThrow("Failed to fetch"); });
		h.replay = initial;
		h.panelValid = false;
		page.refresh();
		await act(async () => { await send(); });
		expect(h.launch).toHaveBeenCalledTimes(2);
		expect(h.launch.mock.calls[1][1]).toMatchObject({ retryPending: true, clientRequestId: id, replay: selection });
	});

	it("retries an unanswered Terminal launch with its original interface and approvals", async () => {
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: "terminal-retry", requestText: "Start in Terminal", composerText: "Start in Terminal", attachments: [] });
		h.replay = { ...h.replay, mode: "tui", approvalMode: "bypass-permissions" };
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch")).mockResolvedValueOnce("terminal-session");
		const page = renderPage();
		await act(async () => { await Promise.resolve(h.workspace?.onSend?.("Start in Terminal", undefined, "terminal-retry")).catch(() => undefined); });
		h.replay = { ...h.replay, mode: "chat", approvalMode: "auto" };
		page.refresh();
		await act(async () => { await h.workspace?.onSend?.("Start in Terminal", undefined, "terminal-retry"); });
		for (const [, options] of h.launch.mock.calls) expect(options).toMatchObject({ clientRequestId: "terminal-retry", replay: { mode: "tui", approvalMode: "bypass-permissions" } });
		expect(page.getQueryData(["conversation-local-echos"])).toBeUndefined();
		await waitFor(() => expect(h.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { projectId: "proj-1", sessionId: "terminal-session" } })));
	});

	it("sends recovered documents as launch attachments after workspace preparation", async () => {
		h.preparedSessionId = "prepared";
		h.launch.mockResolvedValue("next");
		const cache = new QueryClient();
		const scope = JSON.stringify(["box", "proj-1", "recovery", "pdf"]);
		cache.setQueryData(["new-chat-files", scope, "prepared"], { paths: ["README"], truncated: false });
		writeChatComposerText("new-chat:" + scope, "Question");
		saveRunDraft("box", "proj-1", { draftId: "pdf", ref: "team.compare@2", missing: false });
		render(<QueryClientProvider client={cache}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId="pdf" />
		</QueryClientProvider>, { wrapper: TooltipProvider });
		expect(h.workspace?.filePaths).toEqual(["README"]);
		const user = userEvent.setup();
		const data = "%PDF-1.4\nsource material";
		await user.upload(document.querySelector<HTMLInputElement>('input[type="file"]')!, new File([data], "source.pdf", { type: "application/pdf" }));
		await screen.findByLabelText("Remove source.pdf");
		await user.click(screen.getByRole("button", { name: "Send message" }));
		await waitFor(() => expect(h.launch).toHaveBeenCalledWith("Question", expect.objectContaining({
			attachments: [expect.objectContaining({ name: "source.pdf", mimeType: "application/pdf", data: btoa(data) })],
		})));
	});

	it.each(["reordered", "separate", "ordinary workflow", "pre-upgrade", "pre-upgrade conflict"])("requires the original documents after a lost launch response and a renderer reload (%s files)", async selection => {
		h.preparedSessionId = "prepared";
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch"));
		if (selection === "pre-upgrade conflict") h.launch.mockImplementationOnce(async () => {
			h.replay.workflowReaderKey = "updated";
			throw readerConflict();
		});
		h.launch.mockResolvedValueOnce("next");
		const legacy = selection.startsWith("pre-upgrade");
		const ordinary = selection === "ordinary workflow" || legacy;
		if (ordinary) {
			h.recoveryControls = true;
			h.replay.workflowRef = "team.optional-files@1";
			h.replay.workflowReaderKey = "readers";
		}
		const key = ordinary ? "box" : JSON.stringify(["box", "proj-1", "recovery", "lost"]);
		const scope = "new-chat:" + key;
		const open = () => {
			const cache = new QueryClient();
			cache.setQueryData(["new-chat-files", key, "prepared"], { paths: ["README"], truncated: false });
			return render(<QueryClientProvider client={cache}>
				<NewChatPage hostId="box" projectId="proj-1" recoveryId={ordinary ? undefined : "lost"} />
			</QueryClientProvider>, { wrapper: TooltipProvider });
		};
		writeChatComposerText(scope, "Question");
		if (!ordinary) saveRunDraft("box", "proj-1", { draftId: "lost", ref: "team.compare@2", missing: false });
		const page = open();
		const user = userEvent.setup();
		const pdf = (content: string) => new File([content], "source.pdf", { type: "application/pdf" });
		const data = "%PDF-1.4\nsource material";
		const notes = new File(["Notes"], "notes.txt", { type: "text/plain" });
		await user.upload(document.querySelector<HTMLInputElement>('input[type="file"]')!, [pdf(data), notes]);
		await screen.findByLabelText("Remove source.pdf");
		await user.click(screen.getByRole("button", { name: "Send message" }));
		const retry = () => screen.getByRole("button", { name: "Retry message safely" });
		await waitFor(() => expect(retry()).toBeEnabled());
		expect(h.launch).toHaveBeenCalledTimes(1);
		const original = h.launch.mock.calls[0][1];
		expect(original.attachments).toHaveLength(2);
		expect(JSON.stringify(localStorage)).not.toContain(btoa(data));
		page.unmount();
		if (ordinary) {
			// Only the persisted request knows the selected workflow after reload.
			h.replay.workflowRef = undefined;
			h.recoveryControls = false;
		}
		purgeFileAttachments(chatDraftScopeKey({ sessionId: scope, incarnation: scope }));
		if (legacy) {
			const journal = "ao.newTask.pendingLaunch.v1";
			const saved = JSON.parse(localStorage.getItem(journal)!);
			delete saved[key].replay.workflowReaderKey;
			localStorage.setItem(journal, JSON.stringify(saved));
			h.remoteGet.mockReset().mockImplementation(async (path: string) => path.endsWith("/task-receipts/{clientRequestId}") ?
				{ data: { projectId: "proj-1", clientRequestId: original.clientRequestId, sessionId: "" } } : { data: {} });
			open();
			await user.click(retry());
			await screen.findByLabelText("Reattach documents");
			h.replay.workflowRef = original.replay.workflowRef;
		} else open();
		expect(retry()).toBeDisabled();
		const reattach = () => screen.getByLabelText("Reattach documents");
		await user.upload(reattach(), [pdf(data + "!"), notes]);
		await screen.findByText(/don’t match/);
		expect(retry()).toBeDisabled();
		expect(h.launch).toHaveBeenCalledTimes(1);
		if (selection === "separate") {
			await user.upload(reattach(), notes);
			await waitFor(() => expect(reattach()).toBeEnabled());
			expect(retry()).toBeDisabled();
			await user.upload(reattach(), pdf(data));
		} else {
			await user.upload(reattach(), [notes, pdf(data)]);
		}
		await waitFor(() => expect(retry()).toBeEnabled());
		expect(h.launch).toHaveBeenCalledTimes(1);
		await user.click(retry());
		await waitFor(() => expect(h.launch).toHaveBeenCalledTimes(2));
		expect(h.launch.mock.calls[1]).toEqual(["Question", { ...original, retryPending: true }]);
		if (selection === "pre-upgrade conflict") {
			await screen.findByText(/No task was recorded/);
			await user.click(retry());
			await waitFor(() => expect(h.launch.mock.calls[2]).toEqual(["Question", {
				...original, replay: { ...original.replay, workflowReaderKey: "updated" }, retryPending: true,
			}]));
		}
		expect(JSON.parse(localStorage.getItem("ao.newTask.pendingLaunch.v1")!)[key]).toBeUndefined();
	});

	it("blocks an older recovery delivery whose upload cannot be verified", async () => {
		const key = JSON.stringify(["box", "proj-1", "recovery", "old"]);
		const scope = "new-chat:" + key;
		saveRunDraft("box", "proj-1", { draftId: "old", ref: "team.compare@2", missing: false });
		prepareChatComposerDelivery(scope, { kind: "send", clientMessageId: "old", requestText: "Question", composerText: "Question", attachments: [] });
		localStorage.setItem("ao.newTask.pendingLaunch.v1", JSON.stringify({
			[key]: { clientMessageId: "old", projectId: "proj-1", replay: h.replay },
		}));
		render(<QueryClientProvider client={new QueryClient()}>
			<NewChatPage hostId="box" projectId="proj-1" recoveryId="old" />
		</QueryClientProvider>);
		expect(screen.getByRole("alert")).toHaveTextContent("original launch details are unavailable");
		await expect(h.workspace!.onSend!("Question", undefined, "old")).rejects.toThrow("original launch details");
		expect(h.launch).not.toHaveBeenCalled();
	});

	it("takes attachments before a workspace exists and uploads them with the task", async () => {
		h.launch.mockResolvedValue("sess-1");
		renderPage();
		expect(h.workspace?.holdAttachments).toBe(true);
		const files = [{ mimeType: "image/png", data: "iVBORw==", name: "shot.png" }];

		await act(async () => { await h.workspace?.onSend?.("What is this?", files, "cid-1"); });

		expect(h.launch).toHaveBeenCalledWith("What is this?", expect.objectContaining({ clientRequestId: "cid-1", attachments: files }));
	});

	it("takes the session's top bar from the send until the page returns the brief or closes", async () => {
		useUiStore.setState({ newChatSending: false });
		let refuse!: (error: unknown) => void;
		h.launch.mockReturnValueOnce(new Promise<string>((_, fail) => { refuse = fail; }));
		renderPage();
		expect(useUiStore.getState().newChatSending).toBe(false);

		let sent!: Promise<unknown>;
		act(() => { sent = Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch(() => undefined); });
		// Set before the first message paints, so it lands where the session shows it.
		expect(useUiStore.getState().newChatSending).toBe(true);
		await waitFor(() => expect(h.launch).toHaveBeenCalled());
		await act(async () => {
			refuse(Object.assign(new Error("Agent is not installed"), { name: "TaskCreateError", code: "AGENT_NOT_INSTALLED" }));
			await sent;
		});
		expect(useUiStore.getState().newChatSending).toBe(false);

		// Leaving mid-send gives the bar back too.
		h.launch.mockReturnValueOnce(new Promise<string>(() => undefined));
		act(() => { void Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-2")).catch(() => undefined); });
		expect(useUiStore.getState().newChatSending).toBe(true);
		cleanup();
		expect(useUiStore.getState().newChatSending).toBe(false);
	});

	it("returns a refused brief to the composer and restores the selectors", async () => {
		h.launch.mockRejectedValue(Object.assign(new Error("Agent is not installed"), { name: "TaskCreateError", code: "AGENT_NOT_INSTALLED" }));
		renderPage();
		let outcome: unknown;
		await act(async () => {
			outcome = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		expect(outcome).toMatchObject({ message: "Agent is not installed", code: "TASK_CREATE_FAILED" });
		expect(h.workspace?.localEchos).toBeUndefined();
		expect(h.workspace?.draftSettings).toBeTruthy();
		expect(h.navigate).not.toHaveBeenCalled();
	});

	it("clears a typed model refusal so the next send uses the reviewed choice", async () => {
		h.launch.mockRejectedValueOnce(Object.assign(new Error("Review the agent default and start again"), { name: "TaskCreateError", code: "UNSUPPORTED_MODEL" }))
			.mockResolvedValueOnce("sess-2");
		renderPage();
		let refusal: unknown;
		await act(async () => {
			refusal = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		expect(refusal).toMatchObject({ code: "TASK_CREATE_FAILED" });
		expect(JSON.parse(window.localStorage.getItem("ao.newTask.pendingLaunch.v1") ?? "{}")).toEqual({});
		h.replay = { ...h.replay, model: "agent-default" };
		await act(async () => { await h.workspace?.onSend?.("Fix the build", undefined, "cid-2"); });
		expect(h.launch).toHaveBeenNthCalledWith(2, "Fix the build", expect.objectContaining({
			clientRequestId: "cid-2",
			replay: expect.objectContaining({ model: "agent-default" }),
		}));
	});

	it("shows the new branch input after a primary send conflict", async () => {
		h.launch.mockRejectedValue(new Error("Branch is in use"));
		const page = renderPage();
		await act(async () => {
			await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch(() => undefined);
		});
		const chooseBranch = vi.fn();
		h.error = "That branch is open in another worktree.";
		h.errorAction = {
			label: "Choose new branch",
			onClick: chooseBranch,
			input: {
				label: "New branch name",
				value: "",
				onChange: (value) => {
					if (h.errorAction?.input) h.errorAction.input.value = value;
					page.refresh();
				},
			},
		};
		act(() => page.refresh());
		expect(screen.getByRole("alert")).toHaveTextContent(h.error);
		const button = screen.getByRole("button", { name: "Choose new branch" });
		expect(button).toBeDisabled();
		fireEvent.change(screen.getByRole("textbox", { name: "New branch name" }), { target: { value: "fix/new-branch" } });
		expect(button).toBeEnabled();
		fireEvent.click(button);
		expect(chooseBranch).toHaveBeenCalledOnce();
	});

	it("shows the install action after a primary send reports a missing agent", async () => {
		h.launch.mockRejectedValue(new Error("Agent binary not found"));
		const page = renderPage();
		await act(async () => {
			await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch(() => undefined);
		});
		const openSettings = vi.fn();
		h.error = "This agent is not installed.";
		h.errorAction = { label: "Open Agent Harnesses", onClick: openSettings };
		act(() => page.refresh());
		expect(screen.getByRole("alert")).toHaveTextContent(h.error);
		fireEvent.click(screen.getByRole("button", { name: "Open Agent Harnesses" }));
		expect(openSettings).toHaveBeenCalledOnce();
	});

	it("leaves a lost response uncertain so the composer retries with the same request id", async () => {
		h.launch.mockRejectedValue(new TypeError("Failed to fetch"));
		renderPage();
		let outcome: unknown;
		await act(async () => {
			outcome = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		expect(outcome).toBeInstanceOf(TypeError);
		expect(outcome).not.toHaveProperty("code");
		expect(h.navigate).not.toHaveBeenCalled();
	});

	// Launch errors carry the daemon's HTTP status.
	const createError = (message: string, status: number, code?: string) =>
		Object.assign(new Error(message), { name: "TaskCreateError", status, ...(code ? { code } : {}) });

	it.each([
		{ status: 500, code: "internal_error" },
		{ status: 502, code: undefined },
		{ status: 503, code: "unavailable" },
		{ status: 504, code: undefined },
		{ status: 429, code: "rate_limited" },
		{ status: 429, code: undefined },
	])("leaves a $status ($code) answer to a create uncertain, so the composer retries it with the same request id", async ({ status, code }) => {
		// The composer holds the send while it is in flight, as it does in the app.
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: "cid-1", requestText: "Fix the build", composerText: "Fix the build", attachments: [] });
		h.launch.mockRejectedValue(createError("The daemon could not finish the request.", status, code));
		renderPage();
		let outcome: unknown;
		await act(async () => {
			outcome = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		// The error itself, not a final refusal: the composer keeps the send and offers "Retry message safely".
		expect(outcome).toMatchObject({ status });
		expect(outcome).not.toMatchObject({ code: "TASK_CREATE_FAILED" });
		expect(JSON.parse(window.localStorage.getItem("ao.newTask.pendingLaunch.v1") ?? "{}").local).toMatchObject({ clientMessageId: "cid-1" });
		expect(h.navigate).not.toHaveBeenCalled();
	});

	it.each([
		{ status: 422, code: "validation_error", message: "The brief is too long." },
		{ status: 409, code: "WORKFLOW_AGENT_UNAVAILABLE", message: "Impact analyst is unavailable." },
	])("keeps a $status $code refusal final, with its own message", async ({ status, code, message }) => {
		h.launch.mockRejectedValue(createError(message, status, code));
		renderPage();
		let outcome: unknown;
		await act(async () => {
			outcome = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		expect(outcome).toMatchObject({ message, code: "TASK_CREATE_FAILED" });
		expect(JSON.parse(localStorage.getItem("ao.newTask.pendingLaunch.v1") ?? "{}").local).toBeUndefined();
	});

	it("becomes a fresh new chat when it moved to another project during the hand-off", async () => {
		let resolve!: (sessionId: string) => void;
		h.launch.mockReturnValue(new Promise<string>((done) => { resolve = done; }));
		const page = renderPage();
		let sent!: Promise<unknown>;
		act(() => { sent = Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")); });
		await waitFor(() => expect(h.launch).toHaveBeenCalled());
		// The session exists; before the page hands over, a new task opens for another project.
		await act(async () => {
			resolve("sess-1");
			page.showProject("proj-2");
			await sent;
		});
		await waitFor(() => expect(h.workspace?.localEchos).toBeUndefined());
		expect(h.navigate).not.toHaveBeenCalledWith(expect.objectContaining({ params: expect.objectContaining({ sessionId: "sess-1" }) }));
		expect(h.workspace?.busy).toBe(false);
	});

	it("starts the fallback once when its button is clicked twice", async () => {
		h.fallbackAction = "tui";
		h.launchFallback.mockReturnValue(new Promise<string>(() => undefined));
		writeChatComposerText(draftScope, "Fix the build");
		renderPage();
		const button = screen.getByRole("button", { name: "Create as Terminal UI" });
		act(() => {
			fireEvent.click(button);
			fireEvent.click(button);
		});
		expect(h.launchFallback).toHaveBeenCalledTimes(1);
	});

	it.each(["tui", "bypass-permissions"])("passes the current held files to the %s fallback and waits for preparation", async (fallback) => {
		h.fallbackAction = fallback;
		h.launchFallback.mockResolvedValue("fallback-session");
		writeChatComposerText(draftScope, "Read the attached file");
		renderPage();
		const files = [{ mimeType: "text/plain", data: btoa("hello"), name: "notes.txt" }];
		const removedFile = { mimeType: "image/png", data: "iVBORw==", name: "removed.png" };
		act(() => h.workspace?.onHeldAttachmentsChange?.([...files, removedFile], true, ["first","removed"]));
		const button = screen.getByRole("button", { name: "Create as Terminal UI" });
		expect(button).toBeDisabled();

		act(() => h.workspace?.onHeldAttachmentsChange?.(files, false, ["first"]));
		await act(async () => fireEvent.click(button));
		expect(h.launchFallback).toHaveBeenCalledWith("Read the attached file", expect.any(String), files);
	});

	it("releases an initial group preflight refusal but pins an earlier lost POST", async () => {
		const text = "Review the API";
		const send = () => Promise.resolve(h.workspace!.onSend!(text, undefined, "cid-1"));
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: "cid-1", requestText: text, composerText: text, attachments: [] });
		const refusal = Object.assign(new Error("Couldn’t check groups"), { name: "TaskCreateError", code: "TASK_GROUP_UNAVAILABLE" });
		h.launch.mockRejectedValueOnce(refusal).mockRejectedValueOnce(new TypeError("lost POST")).mockRejectedValueOnce(refusal);
		renderPage();
		await act(async () => { await expect(send()).rejects.toMatchObject({ code: "TASK_CREATE_FAILED" }); });
		const pending = () => JSON.parse(window.localStorage.getItem("ao.newTask.pendingLaunch.v1") ?? "{}").local;
		expect(pending()).toBeUndefined();
		expect(h.launch.mock.calls[0][1].retryPending).toBe(false);
		await act(async () => { await expect(send()).rejects.toThrow("lost POST"); });
		const saved = pending();
		expect(saved).toMatchObject({ clientMessageId: "cid-1" });
		await act(async () => { await expect(send()).rejects.toThrow("Couldn’t check groups"); });
		expect(h.launch.mock.calls[2][1]).toMatchObject({ retryPending: true, replay: saved.replay });
		expect(pending()).toEqual(saved);
	});

	it("keeps a refused retry on its project and shows why", async () => {
		prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: "cid-1", requestText: "Fix the build", composerText: "Fix the build", attachments: [] });
		h.launch.mockRejectedValueOnce(new TypeError("Failed to fetch"));
		renderPage();
		await act(async () => {
			await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch(() => undefined);
		});
		h.launch.mockRejectedValueOnce(Object.assign(new Error("Claude Code needs you to sign in again."), { name: "TaskCreateError", code: "AGENT_AUTH_REQUIRED" }));
		let outcome: unknown;
		await act(async () => {
			outcome = await Promise.resolve(h.workspace?.onSend?.("Fix the build", undefined, "cid-1")).catch((error: unknown) => error);
		});
		// The composer still holds the first attempt, whose outcome is unknown.
		expect(outcome).toMatchObject({ code: "AGENT_AUTH_REQUIRED" });
		expect(JSON.parse(window.localStorage.getItem("ao.newTask.pendingLaunch.v1") ?? "{}").local).toMatchObject({ clientMessageId: "cid-1", projectId: "proj-1" });
		expect(screen.getByRole("alert")).toHaveTextContent("Claude Code needs you to sign in again.");
	});
});

describe("New chat opened from Report a problem", () => {
	const saveSend = (projectId: string) => window.localStorage.setItem("ao.newTask.pendingLaunch.v1", JSON.stringify({
		local: { clientMessageId: "cid-1", projectId, replay: {}, settings: {} },
	}));
	const renderReport = (projectId: string, report: boolean) => {
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		const page = (id: string) => <QueryClientProvider client={queryClient}><NewChatPage projectId={id} report={report} /></QueryClientProvider>;
		const { rerender } = render(page(projectId));
		return { queryClient, refresh: () => rerender(page(projectId)) };
	};
	const picker = (queryClient: QueryClient) => {
		render(<QueryClientProvider client={queryClient}>{h.workspace?.composerTray}</QueryClientProvider>);
		return screen.getByRole("button", { name: /^Project: / });
	};
	beforeEach(() => prepareChatComposerDelivery(draftScope, { kind: "send", clientMessageId: "cid-1", requestText: "Fix the build", composerText: "Fix the build", attachments: [] }));

	it.each([
		{ report: true, heading: "What went wrong?" },
		{ report: false, heading: undefined },
	])("overrides the welcome heading only for report mode (report: $report)", ({ report, heading }) => {
		renderReport(STANDALONE_WORKSPACE_ID, report);
		expect(h.workspace?.welcomeHeading).toBe(heading);
	});

	it("stays on Scratchpad with the project picker locked", () => {
		const { queryClient } = renderReport(STANDALONE_WORKSPACE_ID, true);
		expect(picker(queryClient)).toBeDisabled();
		expect(h.navigate).not.toHaveBeenCalled();
	});

	it("leaves the project picker open on a normal new chat", () => {
		const { queryClient } = renderReport(STANDALONE_WORKSPACE_ID, false);
		expect(picker(queryClient)).toBeEnabled();
	});

	it("follows a saved send to its project, still as a report", () => {
		saveSend("proj-1");
		renderReport(STANDALONE_WORKSPACE_ID, true);
		expect(h.navigate).toHaveBeenCalledWith({ to: "/new", search: { project: "proj-1", host: undefined, report: true }, replace: true });
	});

	it("waits for a saved send on its project, then returns to Scratchpad", () => {
		saveSend("proj-1");
		const { refresh } = renderReport("proj-1", true);
		expect(h.navigate).not.toHaveBeenCalled();
		window.localStorage.removeItem("ao.newTask.pendingLaunch.v1");
		refresh();
		expect(h.navigate).toHaveBeenCalledWith({ to: "/new", search: { host: undefined, report: true }, replace: true });
	});

	it("leaves a normal new chat on its project", () => {
		renderReport("proj-1", false);
		expect(h.navigate).not.toHaveBeenCalled();
	});

	it.each([
		{ report: false, left: "keep this" },
		{ report: true, left: `${REPORT_PROBLEM_PROMPT}\n\nkeep this` },
	])("takes the report prompt out only for a normal new chat (report: $report)", ({ report, left }) => {
		window.localStorage.clear();
		writeChatComposerText(draftScope, `${REPORT_PROBLEM_PROMPT}\n\nkeep this`);
		renderReport(STANDALONE_WORKSPACE_ID, report);
		expect(readChatSessionDraft(draftScope).composer.text).toBe(left);
	});
});

describe("New Chat permission menu capabilities", () => {
	it.each([false, true])("offers only DeepSeek's default with saved template %s", async (saved) => {
		h.harness = "deepseek-harness";
		h.approvalMode = "default";
		h.approvalModes = ["default"];
		if (saved) rememberChatSettingsTemplate("deepseek-harness", undefined, { options: [
			{ id: "model", name: "Model", category: "model", type: "select", currentValue: "gpt-6", choices: [{ value: "gpt-6", name: "GPT-6" }] },
			{ id: "mode", name: "Mode", category: "mode", type: "select", currentValue: "auto", choices: [
				{ value: "default", name: "Default", permissionMode: "default" },
				{ value: "auto", name: "Auto", permissionMode: "auto" },
				{ value: "bypass", name: "Bypass", permissionMode: "bypass-permissions" },
			] },
		] });
		const queryClient = renderPage();
		render(<QueryClientProvider client={queryClient}>{h.workspace?.draftSettings}</QueryClientProvider>);
		await userEvent.click(screen.getByRole("button", { name: saved ? "Mode" : "Approval policy for the next turn" }));
		expect(screen.getAllByRole("menuitemradio")).toHaveLength(1);
		expect(screen.getByRole("menuitemradio")).toHaveTextContent("Use agent permissions");
		expect(screen.queryByRole("menuitemradio", { name: /Auto-approve/ })).toBeNull();
		expect(screen.queryByRole("menuitemradio", { name: /Bypass/ })).toBeNull();
	});
	it("does not advertise generic permissions before capability discovery", () => {
		h.harness = "deepseek-harness";
		h.approvalModes = [];
		const queryClient = renderPage();
		render(<QueryClientProvider client={queryClient}>{h.workspace?.draftSettings}</QueryClientProvider>);
		expect(screen.queryByRole("button", { name: "Approval policy for the next turn" })).toBeNull();
		expect(screen.queryByText("Auto-approve")).toBeNull();
	});
});

describe("New Chat model menu", () => {
	const teamA = '["litellm","team-a/flash"]';
	const teamB = '["litellm","team-b/flash"]';

	function renderDeepSeekMenu(offered: string[], saved: string[]) {
		h.harness = "deepseek-harness";
		h.chatModels = offered.map(id => ({ id, displayName: "Flash", default: id === teamA }));
		h.model = teamA;
		rememberChatSettingsTemplate(h.harness, undefined, { options: [
			{ id: "model", name: "Model", category: "model", type: "select", currentValue: teamB,
				choices: saved.map(value => ({ value, name: "Flash" })) },
		] });
		const queryClient = renderPage();
		render(<QueryClientProvider client={queryClient}>{h.workspace?.draftSettings}</QueryClientProvider>);
	}

	it.each([teamB, "flash"])("rejects a stale template choice %s even when an offered route shares its name", (stale) => {
		renderDeepSeekMenu([teamA], [stale, teamA]);
		expect(modelPicker.current?.models.map(model => model.id)).toEqual([teamA]);
		expect(modelPicker.current?.modelId).toBe(teamA);
		modelPicker.current?.onPickModel?.(stale);
		expect(h.chooseTurnSettings).not.toHaveBeenCalled();
		modelPicker.current?.onPickModel?.(teamA);
		expect(h.chooseTurnSettings).toHaveBeenCalledWith(expect.objectContaining({ model: teamA }));
	});

	it("falls back to the live catalog when a template lacks a same-name route", () => {
		renderDeepSeekMenu([teamA, teamB], [teamB]);
		expect(modelPicker.current?.models.map(model => model.id)).toEqual([teamA, teamB]);
		expect(modelPicker.current?.modelLabel).toBe("Flash (LiteLLM · team-a)");
		modelPicker.current?.onPickModel?.(teamB);
		expect(h.chooseTurnSettings).toHaveBeenCalledWith(expect.objectContaining({ model: teamB, approvalMode: "auto" }), "model");
	});

	// This computer's Claude Code defaults to Fable, so its saved bar describes its
	// Default row as Fable 5.2 beside a Fable 5.2 row of its own.
	const rememberLocalClaudeBar = () => rememberChatSettingsTemplate("claude-code", undefined, { options: [
		{ id: "model", name: "Model", category: "model", type: "select", currentValue: "default", choices: [
			{ value: "default", name: "Default (recommended)", description: "Fable 5.2" },
			{ value: "sonnet", name: "Sonnet 5.5" },
			{ value: "fable", name: "Fable 5.2" },
			{ value: "opus", name: "Opus 5.5" },
		] },
	] });
	const catalog: ChatModel[] = [
		{ id: "sonnet", displayName: "Sonnet 5.5", default: true },
		{ id: "fable", displayName: "Fable 5.2", default: false },
		{ id: "opus", displayName: "Opus 5.5", default: false },
	];

	it("keeps the model this computer's agent defaults to in a local task's menu", () => {
		h.harness = "claude-code";
		h.chatModels = catalog;
		h.model = "sonnet";
		rememberLocalClaudeBar();
		const queryClient = renderPage();
		render(<QueryClientProvider client={queryClient}>{h.workspace?.draftSettings}</QueryClientProvider>);
		// Drawn from the agent's saved controls, which a new task can start with.
		expect(h.workspace?.draftSettings).toEqual(expect.objectContaining({ props: { children: expect.objectContaining({
			props: expect.objectContaining({ configOptions: [expect.objectContaining({ id: "model", currentValue: "sonnet" })] }),
		}) } }));
		expect(modelPicker.current?.models.map((model) => [model.id, model.label])).toEqual([
			["sonnet", "Sonnet 5.5"], ["fable", "Fable 5.2"], ["opus", "Opus 5.5"],
		]);
	});
});
