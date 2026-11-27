import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ThinShell } from "./Shell";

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
	ThinSidebar: ({ onSettings }: { onSettings: () => void }) => <button onClick={onSettings}>Settings</button>,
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

afterEach(() => { cleanup(); useUiStore.setState({ settingsModal: null }); });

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
