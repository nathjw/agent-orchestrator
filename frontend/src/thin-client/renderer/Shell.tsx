import { Outlet, useNavigate, useParams, useRouter, useRouterState } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ShellProvider, type ShellContextValue } from "../../renderer/lib/shell-context";
import { useRemoteWorkspaces, remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { clientForHost } from "../../renderer/lib/host-clients";
import { projectNavigateTarget, sessionNavigateTarget } from "../../renderer/lib/navigate-to-session";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { apiErrorCode } from "../../renderer/lib/api-client";
import { createEventTransport } from "../../renderer/lib/event-transport";
import { connectRemoteNotificationStreams } from "../../renderer/hooks/useRemoteNotifications";
import { useUiStore } from "../../renderer/stores/ui-store";
import { CreateProjectFlow, type CreateProjectInput } from "../../renderer/components/CreateProjectFlow";
import { ProjectSettingsForm } from "../../renderer/components/ProjectSettingsForm";
import { LocalHarnessContent } from "../../renderer/components/settings/harness/LocalHarnessContent";
import { Button } from "../../renderer/components/ui/button";
import { CenterPanelShell } from "../../renderer/components/CenterPanelShell";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { HostsForm } from "./HostsForm";
import { useHosts } from "./useHosts";

const noLocalExecution = async (): Promise<never> => {
	throw new Error("Choose a remote host. Local execution is unavailable in AO Remote.");
};

export function ThinShell() {
	const navigate = useNavigate();
	const router = useRouter();
	const queryClient = useQueryClient();
	const { hosts, listed, error, refresh } = useHosts();
	const { data: workspaces = [], failedHostIds } = useRemoteWorkspaces({
		cachedHostIds: hosts.map((host) => host.hostId),
	});
	const route = useParams({ strict: false }) as { hostId?: string; projectId?: string; sessionId?: string };
	const searchHost = useRouterState({ select: (state) => (state.location.search as { host?: string }).host });
	const [panel, setPanel] = useState<"hosts" | "agents" | "appearance" | null>(null);
	const [selectedHost, setSelectedHost] = useState("");
	const hostId = (route.hostId ?? searchHost ?? selectedHost) || hosts[0]?.hostId;
	const host = hosts.find((item) => item.hostId === hostId);
	const settings = useUiStore((state) => state.settingsModal);
	const newTask = useUiStore((state) => state.newTaskRequest);
	const [message, setMessage] = useState("");
	const theme = useUiStore((state) => state.themePreference);
	const setTheme = useUiStore((state) => state.setThemePreference);
	const closeSettings = useUiStore((state) => state.closeSettings);
	const globalToast = useUiStore((state) => state.globalToast);

	useEffect(() => {
		const transport = createEventTransport(queryClient).connect();
		const notifications = connectRemoteNotificationStreams(queryClient);
		return () => {
			transport();
			notifications();
		};
	}, [queryClient]);
	useEffect(() => {
		if (!newTask) return;
		const target = newTask.hostId ?? hostId;
		if (!target || !hosts.some((item) => item.hostId === target && item.status === "connected")) {
			setMessage("Connect to a remote host before starting a session.");
			return;
		}
		setPanel(null);
		closeSettings();
		void navigate({ to: "/new", search: { host: target, project: newTask.projectId ?? STANDALONE_WORKSPACE_ID } });
	}, [newTask?.nonce]);
	useEffect(() => {
		if (settings?.scope === "global")
			setPanel(settings.section === "remoteHosts" ? "hosts" : settings.section === "harness" ? "agents" : "appearance");
	}, [settings]);
	const newSession = (projectId = route.projectId ?? STANDALONE_WORKSPACE_ID, target = hostId) => {
		if (!target) {
			setPanel("hosts");
			return;
		}
		useUiStore.getState().requestNewTask(projectId, target);
	};
	const openProject = (projectId: string, target: string) => {
		setPanel(null);
		closeSettings();
		setSelectedHost(target);
		void navigate(projectNavigateTarget(projectId, target));
	};
	const openSession = (projectId: string, sessionId: string, target: string) => {
		setPanel(null);
		closeSettings();
		setSelectedHost(target);
		void navigate(sessionNavigateTarget(projectId, sessionId, target));
	};
	const createProject = async (input: CreateProjectInput) => {
		if (!hostId || host?.status !== "connected") throw new Error("Connect to this host before adding a project.");
		const client = clientForHost(hostId);
		const response = await client.POST("/api/v1/projects", {
			body: {
				path: input.path,
				asWorkspace: input.asWorkspace || undefined,
				clonePreparationId: input.clonePreparationId,
				config: {
					defaultBranch: input.defaultBranch,
					worker: { agent: input.workerAgent as never },
					orchestrator: { agent: input.orchestratorAgent as never },
					...(input.reviewerAgent ? { reviewers: [{ harness: input.reviewerAgent }] } : {}),
					trackerIntake: input.trackerIntake,
				},
			},
		});
		let projectId = response.data?.project.id;
		if (!projectId && apiErrorCode(response.error) === "PATH_ALREADY_REGISTERED" && input.clonePreparationId) {
			await queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(hostId) });
			projectId = workspaces.find((workspace) => workspace.hostId === hostId && workspace.path === input.path)?.id;
		}
		if (!projectId) throw apiErrorException(response.error, "Could not register the project on this host.");
		await queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(hostId) });
		openProject(projectId, hostId);
		// Registering a project succeeds independently of its orchestrator launch.
		void client
			.POST("/api/v1/orchestrators", { body: { projectId } })
			.then(async ({ data, error }) => {
				await queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(hostId) });
				if (error || !data?.orchestrator?.id)
					throw apiErrorException(error, "Project added; start its orchestrator from the board.");
				openSession(projectId, data.orchestrator.id, hostId);
			})
			.catch((cause) =>
				setMessage(cause instanceof Error ? cause.message : "Project added; orchestrator startup failed."),
			);
	};
	const shell: ShellContextValue = {
		// SessionView's remote branch owns its host status. This only reports that
		// the desktop shell has initialized; there is no local daemon port or PID.
		daemonStatus: { state: "ready" },
		workspaceStartupState: "ready",
		remoteHosts: hosts,
		retryRemoteHosts: () => void refresh(),
		createProject: noLocalExecution,
		cloneProject: noLocalExecution,
		initializeProjectRepository: noLocalExecution,
		openRemoteProjectSettings: (target, projectId) => useUiStore.getState().openProjectSettings(projectId, target),
	};
	const visiblePanel = panel ?? (listed && hosts.length === 0 ? "hosts" : null);
	return (
		<ShellProvider value={shell}>
			<div className="flex h-screen min-h-0 bg-background text-foreground">
				<aside className="flex w-64 shrink-0 flex-col gap-3 overflow-y-auto border-r border-border bg-sidebar p-3">
					<div className="flex items-center justify-between">
						<strong>AO Remote</strong>
						<Button
							size="sm"
							variant="quiet"
							onClick={() => {
								setPanel("hosts");
								closeSettings();
							}}
						>
							Hosts
						</Button>
					</div>
					<div className="flex flex-wrap gap-1">
						<Button
							size="sm"
							variant="quiet"
							onClick={() => {
								router.history.back();
							}}
						>
							Back
						</Button>
						<Button
							size="sm"
							variant="quiet"
							onClick={() => {
								setPanel("agents");
								closeSettings();
							}}
						>
							Agents
						</Button>
						<Button
							size="sm"
							variant="quiet"
							onClick={() => {
								setPanel("appearance");
								closeSettings();
							}}
						>
							Appearance
						</Button>
					</div>
					{hosts.map((item) => (
						<section key={item.hostId} className="flex flex-col gap-1">
							<button
								className="flex items-center justify-between rounded px-2 py-1 text-left text-sm font-semibold hover:bg-accent"
								onClick={() => {
									setSelectedHost(item.hostId);
									setPanel(null);
									closeSettings();
									void navigate({ to: "/" });
								}}
							>
								<span>{item.label}</span>
								<span className="text-xs text-muted-foreground">{item.status}</span>
							</button>
							{item.status !== "connected" && (
								<Button size="sm" variant="quiet" onClick={() => void refresh()}>
									Reconnect{item.failureReason ? ` · ${item.failureReason}` : ""}
								</Button>
							)}
							{failedHostIds.includes(item.hostId) && (
								<p className="text-xs text-destructive">Could not load this host.</p>
							)}
							{workspaces
								.filter((workspace) => workspace.hostId === item.hostId)
								.map((workspace) => (
									<div className="ml-1 border-l border-border pl-2" key={`${item.hostId}:${workspace.id}`}>
										<div className="flex items-center gap-1">
											<button
												className="min-w-0 flex-1 truncate py-1 text-left text-sm font-medium hover:underline"
												onClick={() => openProject(workspace.id, item.hostId)}
											>
												{workspace.name}
											</button>
											<button
												title="New remote session"
												disabled={item.status !== "connected"}
												onClick={() => newSession(workspace.id, item.hostId)}
											>
												+
											</button>
										</div>
										{workspace.sessions
											.filter((session) => !session.isTerminated)
											.map((session) => (
												<button
													className="block w-full truncate rounded px-2 py-1 text-left text-xs text-muted-foreground hover:bg-accent"
													key={session.id}
													onClick={() => openSession(workspace.id, session.id, item.hostId)}
												>
													{session.title}
												</button>
											))}
									</div>
								))}
							<Button
								variant="quiet"
								size="sm"
								disabled={item.status !== "connected"}
								onClick={() => newSession(STANDALONE_WORKSPACE_ID, item.hostId)}
							>
								New session on {item.label}
							</Button>
						</section>
					))}
					{hostId && (
						<CreateProjectFlow
							key={hostId}
							mode="choose"
							hostId={hostId}
							hostLabel={host?.label}
							connected={host?.status === "connected"}
							onCreateProject={createProject}
							onInitializeProject={async (path) => {
								const { error } = await clientForHost(hostId).POST("/api/v1/projects/initialize", { body: { path } });
								if (error) throw apiErrorException(error);
							}}
						>
							{({ choosePath, disabled }) => (
								<Button variant="quiet" disabled={disabled} onClick={choosePath}>
									Add project on {host?.label}
								</Button>
							)}
						</CreateProjectFlow>
					)}
					{error && (
						<p role="alert" className="text-xs text-destructive">
							{error}
						</p>
					)}
					<p className="mt-auto text-xs text-muted-foreground">Execution stays on your remote hosts.</p>
				</aside>
				<main className="relative flex min-h-0 min-w-0 flex-1 flex-col">
					{(message || globalToast) && (
						<div role="status" className="flex items-center justify-between border-b border-border p-2 text-sm">
							<span>{message || globalToast?.title}</span>
							<Button
								size="sm"
								variant="quiet"
								onClick={() => {
									setMessage("");
									useUiStore.getState().clearGlobalToast();
								}}
							>
								Dismiss
							</Button>
						</div>
					)}
					{visiblePanel && (
						<div className="absolute inset-0 z-20 overflow-y-auto bg-background">
							{hosts.length > 0 && (
								<Button
									className="m-3"
									size="sm"
									variant="quiet"
									onClick={() => {
										setPanel(null);
										closeSettings();
									}}
								>
									Back to sessions
								</Button>
							)}
							{visiblePanel === "hosts" ? (
								<HostsForm hosts={hosts} onSaved={() => void refresh()} />
							) : visiblePanel === "agents" ? (
								<div className="p-6">
									<h1 className="mb-4 text-xl font-semibold">Agents on {host?.label ?? "a remote host"}</h1>
									{host?.status === "connected" ? (
										<LocalHarnessContent key={hostId} hostId={hostId} search="" />
									) : (
										<p>Connect to a host first.</p>
									)}
								</div>
							) : (
								<div className="p-6">
									<h1 className="mb-4 text-xl font-semibold">Appearance</h1>
									<div className="flex gap-2">
										{(["system", "light", "dark"] as const).map((value) => (
											<Button
												key={value}
												variant={theme === value ? "primary" : "quiet"}
												onClick={() => setTheme(value)}
											>
												{value}
											</Button>
										))}
									</div>
								</div>
							)}
						</div>
					)}
					{settings?.scope === "project" && settings.hostId && (
						<div className="absolute inset-0 z-30 overflow-y-auto bg-background p-6">
							<Button className="mb-4" onClick={closeSettings}>
								Close project settings
							</Button>
							<ProjectSettingsForm
								projectId={settings.projectId}
								hostId={settings.hostId}
								section={settings.section === "agents" ? "agents" : "general"}
							/>
						</div>
					)}
					<CenterPanelShell titlebarAlign={false}>
						<Outlet />
					</CenterPanelShell>
				</main>
			</div>
		</ShellProvider>
	);
}
