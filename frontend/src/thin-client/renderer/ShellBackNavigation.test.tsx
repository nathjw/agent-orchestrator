import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createHashHistory } from "@tanstack/react-router";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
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
import { readWorkItemDefaults, saveWorkItemDefaults } from "./work-item-defaults";

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), history: undefined as unknown as ReturnType<typeof createHashHistory> }));
vi.mock("@tanstack/react-router", async (original) => ({
	...await original<typeof import("@tanstack/react-router")>(),
	useNavigate: () => vi.fn(),
	useParams: () => ({ hostId: "host", projectId: "project" }),
	useRouter: () => ({ history: mocks.history }),
	useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({ location: { pathname: "/host/host/project/project/queue", search: {}, href: "/host/host/project/project/queue" } }),
	Outlet: () => <WorkQueue hostId="host" projectId="project" />,
}));
vi.mock("./useHosts", () => ({ useHosts: () => ({ hosts: [{ hostId: "host", label: "Fixture host", status: "connected" }], listed: true, error: "", refresh: vi.fn() }) }));
vi.mock("../../renderer/hooks/useHostConnection", () => ({ useHostConnection: () => ({ baseUrl: "http://fixture.localhost" }) }));
vi.mock("../../renderer/lib/host-clients", () => {
	const client = () => ({ GET: mocks.get, POST: mocks.post, PUT: mocks.put, DELETE: mocks.delete });
	return { clientForHost: client, clientForSessionHost: client };
});
vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({ useEnsureAgentReadiness: () => true, useAgentReadinessQuery: () => ({ data: { agents: [] } }) }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({ useRemoteWorkspaces: () => ({ data: [], failedHostIds: [] }), remoteWorkspaceQueryKey: (host: string) => ["workspaces", host] }));
vi.mock("../../renderer/lib/event-transport", () => ({ createEventTransport: () => ({ connect: () => vi.fn() }) }));
vi.mock("../../renderer/hooks/useRemoteNotifications", () => ({ connectRemoteNotificationStreams: () => vi.fn() }));
vi.mock("../../renderer/hooks/useRemoveProject", () => ({ useRemoveProject: () => vi.fn(), isRemoveTarget: vi.fn() }));
vi.mock("./Sidebar", () => ({ ThinSidebar: ({ onPanel }: { onPanel: (panel: ThinPanel, host: string) => void }) => <>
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
vi.mock("../../renderer/components/settings/ProjectAgentRoleControls", () => ({ AgentModelField: () => null }));
vi.mock("../../renderer/components/GeneralAgentPresetsEditor", () => ({ GeneralAgentPresetsEditor: () => null }));

const settings = { lead: { agent: "codex" }, reviewer: { harness: "codex" }, autoReview: false, autoMerge: false, mode: "chat" as const, taskAgents: [] };
const draftKey = JSON.stringify(["host", "project"]);
const originalClearDraft = useWorkQueueDraftStore.getState().clearDraft;
beforeEach(() => {
	vi.clearAllMocks();
	window.history.replaceState(null, "", "#/host/host/project/project/queue");
	mocks.history = createHashHistory();
	useWorkQueueDraftStore.setState({ drafts: {}, clearDraft: originalClearDraft });
	saveWorkItemDefaults("host", settings);
	mocks.get.mockImplementation(async (path: string) => ({ data: path.endsWith("/work-queue") ? {
		defaults: settings,
		queue: { projectId: "project", running: false, revision: 1 },
		lanes: [{ id: "lane", projectId: "project", name: "Main", position: 1024 }], items: [],
	} : path === "/api/v1/settings" ? { } : { projects: [] } }));
});
afterEach(() => {
	cleanup(); mocks.history.destroy(); vi.restoreAllMocks(); localStorage.clear();
	useWorkQueueDraftStore.setState({ drafts: {}, clearDraft: originalClearDraft });
	useUiStore.setState({ settingsModal: null });
});

it("saves edits before switching pages in the same host dialog", async () => {
	saveWorkItemDefaults("host", { ...settings, lead: { agent: "codex", agentConfig: { model: "fixture" } } });
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={cache}><TooltipProvider><ThinShell /></TooltipProvider></QueryClientProvider>);
	const user = userEvent.setup();
	await user.click(screen.getByRole("button", { name: "Host settings" }));
	const dialog = await screen.findByRole("dialog", { name: /Project defaults.*Fixture host/ });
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

it.each(["Archive", "Host settings"])("dismisses covering host %s before the queue draft and attachments", async (panel) => {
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
	const back = () => { fireEvent.mouseDown(window, { button: 3 }); fireEvent.mouseUp(window, { button: 3 }); };
	back();
	expect(screen.queryByRole("button", { name: "Back to sessions" })).toBeNull();
	expect(screen.getByRole("textbox", { name: "Work item prompt" })).toBe(prompt);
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
