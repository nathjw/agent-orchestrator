import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { useUiStore } from "../../renderer/stores/ui-store";
import { aoBridge } from "../../renderer/lib/bridge";
import { ThinShell } from "./Shell";
import { saveWorkItemDefaults, readWorkItemDefaults } from "./work-item-defaults";
import type { WorkspaceSummary } from "../../renderer/types/workspace";

const defaultsMocks = vi.hoisted(() => ({get:vi.fn(),post:vi.fn(),put:vi.fn(),navigate:vi.fn(),host:vi.fn(),workspaces:[] as WorkspaceSummary[]}));
vi.mock("../../renderer/lib/host-clients", () => {
	const client = (host: string) => { defaultsMocks.host(host); return { GET: defaultsMocks.get, POST: defaultsMocks.post, PUT: defaultsMocks.put }; };
	return { clientForHost: client, clientForSessionHost: client };
});
vi.mock("../../renderer/lib/remote-orchestrator",()=>({openRemoteOrchestrator:()=>new Promise(()=>{})}));

// Keep the real shell, Settings dialog and modal store. Replace remote I/O and
// presentation unrelated to the footer transition with deterministic fixtures.
vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => defaultsMocks.navigate,
	useParams: () => ({ hostId: "host-a", projectId: "project-a" }),
	useRouter: () => ({ history: { push: vi.fn() } }),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({
		location: { pathname: "/host/host-a/project/project-a", search: {}, href: "/host/host-a/project/project-a" },
	}),
	Outlet: () => <p>Project board</p>,
}));
vi.mock("./useHosts", () => ({ useHosts: () => ({
	hosts: [
		{ hostId: "host-a", label: "Host A", url: "https://a.test", status: "connected" },
		{ hostId: "host-b", label: "Host B", url: "https://b.test", status: "connected" },
	],
	listed: true, error: "", refresh: vi.fn(),
}) }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({
	useRemoteWorkspaces: () => ({ data: defaultsMocks.workspaces, failedHostIds: [] }),
	remoteWorkspaceQueryKey: (hostId: string) => ["workspaces", hostId],
	remoteSessionsQueryKey: (hostId: string) => ["workspaces", hostId, "sessions"],
	useRemoteHostWorkspacesQuery: (hostId: string) => ({ data: defaultsMocks.workspaces.filter((item) => item.hostId === hostId), isPending: false, isFetching: false, isError: false, refetch: vi.fn() }),
}));
vi.mock("../../renderer/lib/event-transport", () => ({ createEventTransport: () => ({ connect: () => vi.fn() }) }));
vi.mock("../../renderer/hooks/useRemoteNotifications", () => ({ connectRemoteNotificationStreams: () => vi.fn() }));
vi.mock("../../renderer/hooks/useRemoveProject", () => ({ useRemoveProject: () => vi.fn(), isRemoveTarget: vi.fn() }));
vi.mock("./Sidebar", () => ({
	// Deliberately leave these triggers enabled: the Shell guard must also
	// reject stale/programmatic callbacks, independently of the real sidebar.
	ThinSidebar: ({ onSettings, onCreateProject, onArchiveCompleted }: { onSettings: () => void; onCreateProject: (hostId: string) => void; onArchiveCompleted: (projectId: string, hostId: string) => void }) => <>
		<button onClick={onSettings}>Settings</button>
		<button onClick={() => onCreateProject("host-a")}>New project on Host A</button>
		<button onClick={() => onCreateProject("host-b")}>New project on Host B</button>
		<button onClick={() => onCreateProject("host-b")}>Add project on Host B</button>
		<button onClick={() => onArchiveCompleted("shared-project", "host-b")}>Archive completed on Host B</button>
	</>,
}));
vi.mock("./ProjectSettings", () => ({
	RemoteProjectSettings: ({ covered }: { covered: boolean }) => <input aria-label="Project draft" hidden={covered} defaultValue="Original project" />,
}));
vi.mock("./Harnesses", () => ({ RemoteHarnesses: () => <p>Harness recovery</p> }));
vi.mock("./CollapsedSidebar", () => ({ CollapsedSidebar: () => null }));
vi.mock("./SessionInsights", () => ({ SessionInsights: () => null }));
vi.mock("./AgentStopDialog", () => ({ AgentStopDialog: () => null }));
vi.mock("../../renderer/components/TitlebarNav", () => ({ TitlebarNav: () => null }));
vi.mock("../../renderer/components/GlobalToast", () => ({ GlobalToast: () => null }));
vi.mock("../../renderer/components/ArchiveModalHost", () => ({ ArchiveModalHost: () => null }));
vi.mock("../../renderer/components/CenterPanelShell", () => ({ CenterPanelShell: ({ children }: { children: ReactNode }) => children }));

vi.mock("../../renderer/components/CreateProjectFlow", async () => {
	const { useState } = await import("react");
	const { usePreparedClone } = await import("../../renderer/hooks/usePreparedClone");
	return { CreateProjectFlow: ({ hostId, hostLabel, onCreateProject }: {
		hostId: string; hostLabel: string;
		onCreateProject: (input: { path: string; clonePreparationId?: string; defaultBranch?: string; asWorkspace?: boolean; workspaceRepoNames?: string[]; workerAgent: string; orchestratorAgent: string }) => Promise<void>;
	}) => {
		// Keep the real clone hook and its unmount cleanup; replace only the
		// source/setup presentation. Match the real sheet's pending null state.
		const clone = usePreparedClone(hostId);
		const [pending, setPending] = useState(false);
		const [error, setError] = useState("");
		const [closed, setClosed] = useState(false);
		const submit = async () => {
			setPending(true);
			useUiStore.getState().setProjectCreationPending(true);
			try {
				const input = { remoteUrl: "https://github.com/fixture/project.git", destinationParent: "/clones" };
				if (!clone.current()) {
					await clone.checkDestination(input, new AbortController().signal);
					await clone.prepare(input.remoteUrl, input.destinationParent);
				}
				const prepared = clone.current()!;
				await onCreateProject({ path: prepared.path, clonePreparationId: prepared.preparationId, workerAgent: "codex", orchestratorAgent: "codex" });
			} catch (err) {
				setError((err as Error).message);
			} finally {
				useUiStore.getState().setProjectCreationPending(false);
				setPending(false);
			}
		};
		return pending || closed ? null : <section aria-label={`Setup on ${hostLabel}`}>
			{error && <p role="alert">{error}</p>}
			<button onClick={() => void onCreateProject({ path: "/remote/project", workerAgent: "codex", orchestratorAgent: "codex", defaultBranch: "main" })}>Create on {hostId}</button>
			<button onClick={() => void onCreateProject({ path: "/remote/workspace", asWorkspace: true, workspaceRepoNames: ["api"], workerAgent: "codex", orchestratorAgent: "codex" })}>Create selected workspace</button>
			<button onClick={() => void submit()}>{error ? "Retry project setup" : "Create cloned project"}</button>
			{error && <button onClick={() => void clone.cleanup().then(() => setClosed(true))}>Keep checkout and close</button>}
		</section>;
	} };
});

beforeEach(() => { vi.resetAllMocks(); defaultsMocks.workspaces = []; defaultsMocks.get.mockImplementation(async (path: string) => ({ data: path.endsWith("/task-agents") ? { agents: [] } : { } })); });
afterEach(() => { cleanup(); localStorage.clear(); vi.clearAllMocks(); useUiStore.setState({ settingsModal: null, projectCreationPending: false, newTaskRequest: null }); });

it("opens the full completed task count for the menu's project and host", async () => {
	defaultsMocks.workspaces = ["host-a", "host-b"].map((hostId) => ({
		id: "shared-project", name: `Project on ${hostId}`, hostId, path: "/project",
		sessions: (hostId === "host-b" ? ["done-one", "done-two"] : ["other-host"]).map((id) => ({
			id, title: id, hostId, workspaceId: "shared-project", workspaceName: "Project",
			provider: "codex", taskLifecycle: "completed", status: "merged", statusReadiness: "ready", activity: { state: "idle", lastActivityAt: "" },
			prs: [], updatedAt: "2026-11-29T00:00:00Z",
		})),
	}));
	const client = new QueryClient();
	client.setQueryData(["workspaces", "host-b"], defaultsMocks.workspaces.filter((item) => item.hostId === "host-b"));
	render(<QueryClientProvider client={client}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	await userEvent.click(screen.getByRole("button", { name: "Archive completed on Host B" }));
	await waitFor(() => expect(screen.getByRole("dialog", { name: "Archive all completed tasks?" })).toHaveTextContent("Archive 2 completed tasks in Project on host-b on Host B?"));
	expect(defaultsMocks.post).not.toHaveBeenCalled();
	await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(screen.queryByRole("dialog", { name: "Archive all completed tasks?" })).not.toBeInTheDocument();
});

it("shares saved chat width with portaled documents and updates it from Settings", async () => {
	localStorage.setItem("ao.thin.chat-width.v1", "normal");
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const view = render(<QueryClientProvider client={client}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	const width = () => document.documentElement.style.getPropertyValue("--ao-chat-max-width");
	expect(width()).toBe("48rem");
	const user = userEvent.setup();
	await user.click(screen.getByRole("button", { name: "Settings" }));
	await user.click(screen.getByRole("button", { name: "Chat width" }));
	await user.click(screen.getByRole("menuitem", { name: /^Wide$/ }));
	expect(width()).toBe("64rem");
	await user.click(screen.getByRole("button", { name: "Chat width" }));
	await user.click(screen.getByRole("menuitem", { name: "Full width" }));
	expect(width()).toBe("none");
	view.unmount();
	expect(width()).toBe("");
});

it("returns from the host Harnesses dialog to the covered project draft", async () => {
	useUiStore.getState().openProjectSettings("project-a", "host-a");
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	const user = userEvent.setup();
	const draft = screen.getByLabelText("Project draft");
	await user.clear(draft);
	await user.type(draft, "Unsaved project draft");
	act(() => useUiStore.getState().openGlobalSettings("harness", { hostId: "host-a", preserveProject: true }));
	expect(await screen.findByText("Harness recovery")).toBeVisible();
	expect(draft).not.toBeVisible();
	expect(screen.getByRole("dialog", { name: /Harnesses.*Host A/ })).toBeVisible();
	expect(screen.getByRole("button", { name: "Harnesses" })).toHaveAttribute("aria-current", "page");
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	expect(useUiStore.getState().settingsModal).toMatchObject({ scope: "project", projectId: "project-a", hostId: "host-a" });
	expect(screen.getByLabelText("Project draft")).toBe(draft);
	expect(draft).toBeVisible();
	expect(draft).toHaveValue("Unsaved project draft");
});


it("copies only the selected host's work-item template into a new project's config",async()=>{
 const defaults={lead:{agent:"codex",agentConfig:{model:"model-a",permissions:"auto"}},reviewer:{harness:"codex"},mode:"tui" as const,taskAgents:[],autoReview:false,autoMerge:false};
 saveWorkItemDefaults("host-a",defaults);saveWorkItemDefaults("host-b",{...defaults,autoMerge:true});
 defaultsMocks.get.mockResolvedValue({data:{}});defaultsMocks.post.mockResolvedValue({data:{project:{id:"new-project"}}});
 render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><TooltipProvider><ThinShell/></TooltipProvider></QueryClientProvider>);
 await userEvent.setup().click(screen.getByRole("button", { name: "New project on Host A" }));
 await userEvent.setup().click(screen.getByRole("button",{name:"Create on host-a"}));
 await waitFor(()=>expect(defaultsMocks.post).toHaveBeenCalledWith("/api/v1/projects",expect.objectContaining({body:expect.objectContaining({config:expect.objectContaining({workQueueDefaults:defaults})})})));
 expect(defaultsMocks.host.mock.calls.every(([host])=>host==="host-a")).toBe(true);
 saveWorkItemDefaults("host-a",{...defaults,autoMerge:true});
 expect(defaultsMocks.post.mock.calls[0][1].body.config.workQueueDefaults.autoMerge).toBe(false);
 expect(readWorkItemDefaults("host-b")?.autoMerge).toBe(true);
});

it.each(["New project on Host B", "Add project on Host B"])("retains a pending host A clone and its recovery when %s is requested", async (entry) => {
	let failRegistration!: (error: Error) => void;
	const pending = new Promise<never>((_resolve, reject) => { failRegistration = reject; });
	let registrations = 0;
	defaultsMocks.post.mockImplementation((path: string) => {
		if (path === "/api/v1/projects/clone/check") return { data: { remoteUrl: "https://github.com/fixture/project.git", path: "/clones/project", exists: false, canUseExisting: false } };
		if (path === "/api/v1/projects/clone/prepare/stream") return { data: new Response(`data: ${JSON.stringify({ result: { path: "/clones/project", preparationId: "prepared-a", remoteUrl: "https://github.com/fixture/project.git" } })}\n\n`).body };
		if (path === "/api/v1/projects") return ++registrations === 1 ? pending : Promise.reject(new Error("Registration needs attention"));
		return {};
	});
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	const user = userEvent.setup();
	await user.click(screen.getByRole("button", { name: "New project on Host A" }));
	await user.click(screen.getByRole("button", { name: "Create cloned project" }));
	await waitFor(() => expect(registrations).toBe(1));
	expect(useUiStore.getState().projectCreationPending).toBe(true);
	await user.click(screen.getByRole("button", { name: entry }));
	expect(screen.queryByRole("region", { name: "Setup on Host B" })).not.toBeInTheDocument();
	await act(async () => failRegistration(new Error("Registration needs attention")));
	expect(await screen.findByRole("alert")).toHaveTextContent("Registration needs attention");
	expect(screen.getByRole("region", { name: "Setup on Host A" })).toBeVisible();
	expect(useUiStore.getState().projectCreationPending).toBe(false);
	await user.click(screen.getByRole("button", { name: "Retry project setup" }));
	await waitFor(() => expect(registrations).toBe(2));
	expect(await screen.findByRole("button", { name: "Keep checkout and close" })).toBeVisible();
	expect(defaultsMocks.post.mock.calls.filter(([path]) => path === "/api/v1/projects/clone/prepare/stream")).toHaveLength(1);
	await user.click(screen.getByRole("button", { name: "Keep checkout and close" }));
	await waitFor(() => expect(defaultsMocks.post).toHaveBeenCalledWith("/api/v1/projects/clone/cleanup", {
		body: { path: "/clones/project", preparationId: "prepared-a", keepCheckout: true },
	}));
	await user.click(screen.getByRole("button", { name: entry }));
	expect(screen.getByRole("region", { name: "Setup on Host B" })).toBeVisible();
});


it("sends the selected workspace repositories to the chosen host", async () => {
	const user = userEvent.setup();
	defaultsMocks.post.mockResolvedValue({ data: { project: { id: "workspace" } } });
	render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	await user.click(screen.getByRole("button", { name: "New project on Host B" }));
	await user.click(screen.getByRole("button", { name: "Create selected workspace" }));
	await waitFor(() => expect(defaultsMocks.post).toHaveBeenCalledWith("/api/v1/projects", expect.objectContaining({ body: expect.objectContaining({
		path: "/remote/workspace", asWorkspace: true, workspaceRepoNames: ["api"],
	}) })));
	expect(defaultsMocks.host.mock.calls.every(([host]) => host === "host-b")).toBe(true);
});

it("prepares disabled project models before opening the requested group draft on its own host", async () => {
	const config = {
		worker: { agent: "codex", agentConfig: { model: "disabled" } },
		reviewers: [{ harness: "codex", agentConfig: { model: "disabled" } }],
	};
	defaultsMocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/projects/{id}") return { data: { project: { config } } };
		if (path === "/api/v1/settings") return { data: { harnessDefaults: { codex: { disabledModels: ["disabled"] } } } };
		if (path.endsWith("/models")) return { data: { models: [
			{ id: "disabled", label: "Disabled", isDefault: true }, { id: "enabled", label: "Enabled" },
		] } };
		return { data: { agents: [] } };
	});
	const save = Promise.withResolvers<{ data: object }>();
	defaultsMocks.put.mockReturnValue(save.promise);
	render(<QueryClientProvider client={new QueryClient()}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	const groupDraft = { draftId: "board-draft", group: { id: "csv", revision: 4 } };
	act(() => useUiStore.getState().requestNewTask("project-b", "host-b", { groupDraft }));
	await waitFor(() => expect(defaultsMocks.put).toHaveBeenCalledWith("/api/v1/projects/{id}/config", {
		params: { path: { id: "project-b" } },
		body: { config: {
			worker: { agent: "codex", agentConfig: { model: "enabled" } },
			reviewers: [{ harness: "codex", agentConfig: { model: "enabled" } }],
		} },
	}));
	expect(defaultsMocks.host).toHaveBeenCalledWith("host-b");
	expect(defaultsMocks.navigate).not.toHaveBeenCalled();
	save.resolve({ data: {} });
	await waitFor(() => expect(defaultsMocks.navigate).toHaveBeenCalledWith({
		to: "/new", search: { host: "host-b", project: "project-b", related: {
			hostId: "host-b", projectId: "project-b", ...groupDraft,
		} },
	}));
});

it("selects the linked host through normal shell navigation and reports rejected links", async () => {
	const subscription = vi.spyOn(aoBridge.remotes,"onSandboxHost").mockImplementation(() => () => {});
	try {
		render(<QueryClientProvider client={new QueryClient()}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
		const receive = subscription.mock.calls.at(-1)![0];
		act(() => receive({error:"Pairing code rejected"}));
		expect(screen.getByRole("alert")).toHaveTextContent("Pairing code rejected");
		act(() => receive({hostId:"host-b"}));
		expect(defaultsMocks.navigate).toHaveBeenCalledWith({to:"/", search:{}});
		expect(screen.queryByText("Pairing code rejected")).not.toBeInTheDocument();
	} finally { subscription.mockRestore(); }
});
