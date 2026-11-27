import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ThinShell } from "./Shell";
import { saveWorkItemDefaults, readWorkItemDefaults } from "./work-item-defaults";

const defaultsMocks = vi.hoisted(() => ({get:vi.fn(),post:vi.fn(),host:vi.fn()}));
vi.mock("../../renderer/lib/host-clients",()=>({clientForHost:(host:string)=>{defaultsMocks.host(host);return {GET:defaultsMocks.get,POST:defaultsMocks.post};}}));
vi.mock("../../renderer/lib/remote-orchestrator",()=>({openRemoteOrchestrator:()=>new Promise(()=>{})}));
vi.mock("../../renderer/components/CreateProjectFlow",()=>({CreateProjectFlow:({hostId,onCreateProject}:{hostId:string;onCreateProject:(input:unknown)=>Promise<void>})=><button onClick={()=>void onCreateProject({path:"/remote/project",workerAgent:"codex",orchestratorAgent:"codex",defaultBranch:"main"})}>Create on {hostId}</button>}));

// Keep the real shell, Settings dialog and modal store. Replace remote I/O and
// presentation unrelated to the footer transition with deterministic fixtures.
vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => vi.fn(),
	useParams: () => ({ hostId: "host-a", projectId: "project-a" }),
	useRouter: () => ({ history: { push: vi.fn() } }),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({
		location: { pathname: "/host/host-a/project/project-a", search: {}, href: "/host/host-a/project/project-a" },
	}),
	Outlet: () => <p>Project board</p>,
}));
vi.mock("./useHosts", () => ({ useHosts: () => ({
	hosts: [{ hostId: "host-a", label: "Host A", url: "https://a.test", status: "connected" }],
	listed: true, error: "", refresh: vi.fn(),
}) }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({
	useRemoteWorkspaces: () => ({ data: [], failedHostIds: [] }),
	remoteWorkspaceQueryKey: (hostId: string) => ["workspaces", hostId],
}));
vi.mock("../../renderer/lib/event-transport", () => ({ createEventTransport: () => ({ connect: () => vi.fn() }) }));
vi.mock("../../renderer/hooks/useRemoteNotifications", () => ({ connectRemoteNotificationStreams: () => vi.fn() }));
vi.mock("../../renderer/hooks/useCloudCp", () => ({ useCloudCp: () => ({}) }));
vi.mock("../../renderer/hooks/useRemoveProject", () => ({ useRemoveProject: () => vi.fn(), isRemoveTarget: vi.fn() }));
vi.mock("./Sidebar", () => ({
	ThinSidebar: ({ onSettings,createProjectAction }: { onSettings: () => void; createProjectAction:(host:unknown)=>ReactNode }) => <><button onClick={onSettings}>Settings</button>{createProjectAction({hostId:"host-a",label:"Host A",status:"connected"})}</>,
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

afterEach(() => { cleanup(); localStorage.clear();vi.clearAllMocks();useUiStore.setState({ settingsModal: null }); });

it("preserves a covered project draft when opening the Settings footer from Harnesses recovery", async () => {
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
	await user.click(screen.getByRole("button", { name: "Settings" }));
	expect(screen.getByRole("dialog", { name: "Appearance" })).toBeVisible();
	expect(screen.getByLabelText("Project draft")).toBe(draft);
	await user.click(screen.getByRole("button", { name: "Remote hosts" }));
	await user.click(screen.getByRole("button", { name: "Close settings" }));
	expect(useUiStore.getState().settingsModal).toMatchObject({ scope: "project", projectId: "project-a", hostId: "host-a" });
	expect(screen.getByLabelText("Project draft")).toBe(draft);
	expect(draft).toBeVisible();
	expect(draft).toHaveValue("Unsaved project draft");
});


it("copies only the selected host's work-item template into a new project's config",async()=>{
 const defaults={lead:{agent:"codex",agentConfig:{model:"model-a",permissions:"auto"}},reviewer:{harness:"codex"},mode:"tui" as const,taskAgents:[],autoReview:false,autoMerge:false};
 saveWorkItemDefaults("host-a",defaults);saveWorkItemDefaults("host-b",{...defaults,autoMerge:true});
 defaultsMocks.get.mockResolvedValue({data:{workQueueDefaultsSupported:true}});defaultsMocks.post.mockResolvedValue({data:{project:{id:"new-project"}}});
 render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><TooltipProvider><ThinShell/></TooltipProvider></QueryClientProvider>);
 await userEvent.setup().click(screen.getByRole("button",{name:"Create on host-a"}));
 await waitFor(()=>expect(defaultsMocks.post).toHaveBeenCalledWith("/api/v1/projects",expect.objectContaining({body:expect.objectContaining({config:expect.objectContaining({workQueueDefaults:defaults})})})));
 expect(defaultsMocks.host.mock.calls.every(([host])=>host==="host-a")).toBe(true);
 saveWorkItemDefaults("host-a",{...defaults,autoMerge:true});
 expect(defaultsMocks.post.mock.calls[0][1].body.config.workQueueDefaults.autoMerge).toBe(false);
 expect(readWorkItemDefaults("host-b")?.autoMerge).toBe(true);
});
