import { UnpairedHostView } from "@aoagents/product-ui";
import { boardFilters } from "../../renderer/lib/board-filters";
import { MemoryManager } from "../../renderer/components/MemoryManager";
import { useMemoryEditorStore } from "../../renderer/stores/memory-editor-store";
import { OrchestratorResetDialog } from "./OrchestratorContext";
import { CollapsedSidebar } from "./CollapsedSidebar";
import { ThinNotifications } from "./NotificationNavigation";
import { WorkflowLibrary } from "./WorkflowLibrary";
import { Archive } from "./Archive";
import { ArchiveModalHost } from "../../renderer/components/ArchiveModalHost";
import { useChatWidth } from "./chat-width";
import { Outlet, useNavigate, useParams, useRouterState, useRouter } from "@tanstack/react-router";
import { aoBridge } from "../../renderer/lib/bridge";
import { useEffect, useEffectEvent, useRef, useState, type CSSProperties } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ShellProvider, type ShellContextValue } from "../../renderer/lib/shell-context";
import { useRemoteWorkspaces, remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { clientForHost } from "../../renderer/lib/host-clients";
import { projectNavigateTarget, sessionNavigateTarget } from "../../renderer/lib/navigate-to-session";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { apiErrorCode } from "../../renderer/lib/api-client";
import { createEventTransport } from "../../renderer/lib/event-transport";
import { connectRemoteNotificationStreams } from "../../renderer/hooks/useRemoteNotifications";
import { sidebarIsVisible, useUiStore } from "../../renderer/stores/ui-store";
import { CreateProjectFlow, type CreateProjectInput } from "../../renderer/components/CreateProjectFlow";
import { RemoteProjectSettings } from "./ProjectSettings";
import { HostSettings } from "./HostSettings";
import {
	readProjectDefaults,
	defaultsConfig,
	resolveRemoteModels,
	prepareRemoteProjectModels,
} from "./project-defaults";
import type { ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { openRemoteOrchestrator } from "../../renderer/lib/remote-orchestrator";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { Button } from "../../renderer/components/ui/button";
import { CenterPanelShell } from "../../renderer/components/CenterPanelShell";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { ThinSettings } from "./Settings";
import { HostEditor } from "./HostsForm";
import { DaemonUpdateNotice } from "./DaemonUpdate";
import { RemoteHomeContext } from "./RemoteHome";
import { useHosts } from "./useHosts";
import { ThinSidebar, type ThinPanel } from "./Sidebar";
import { SessionInsights } from "./SessionInsights";
import { useSessionInsightsStore } from "../../renderer/stores/session-insights-store";
import { AgentStopDialog } from "./AgentStopDialog";
import { ClientUpdateDialog, restartHost } from "./ClientUpdateDialog";
import { SidebarProvider } from "../../renderer/components/ui/sidebar";
import { TitlebarNav } from "../../renderer/components/TitlebarNav";
import { useRemoveProject, isRemoveTarget } from "../../renderer/hooks/useRemoveProject";
import { GlobalToast } from "../../renderer/components/GlobalToast";
import { ProjectArchive } from "./ProjectArchive";
import { ArchiveCompletedTasks } from "./ArchiveCompletedTasks";
import { readWorkItemDefaults } from "./work-item-defaults";
import { useBackNavigation } from "../../renderer/lib/back-navigation";


export function ThinShell() {
	const chatWidth = useChatWidth();
	const [managedHost, setManagedHost] = useState<string>();
	// Expanded previews render in portals outside main; share the saved width
	// with those documents as well as the conversation and composer.
	useEffect(() => {
		const root = document.documentElement;
		root.style.setProperty("--ao-chat-max-width", chatWidth.maxWidth);
		return () => { root.style.removeProperty("--ao-chat-max-width"); };
	}, [chatWidth.maxWidth]);
	const navigate = useNavigate();
	const queryClient = useQueryClient();
 const thinRouter=useRouter();
	const { hosts, listed, error, refresh } = useHosts();
	const { data: workspaces = [], failedHostIds, loadedProjectHostIds, loadedSessionHostIds } = useRemoteWorkspaces({
		cachedHostIds: hosts.map((host) => host.hostId),
	});
	const route = useParams({ strict: false }) as { hostId?: string; projectId?: string; sessionId?: string };
	const automationsRoute = useRouterState({ select: state => state.location.pathname === `/host/${encodeURIComponent(route.hostId ?? "")}/automations` });
	const queueRoute=useRouterState({select:state=>state.location.pathname.endsWith("/queue")});
 const artifactRoute=useRouterState({select:state=>state.location.pathname.endsWith("/artifacts")});
	const filters = useRouterState({ select: state => boardFilters(state.location.search) });
	const searchHost = useRouterState({ select: (state) => (state.location.search as { host?: string }).host });
	const inspectionLocation = useRouterState({ select: (state) => state.location.href });
	const searchProject = useRouterState({ select: (state) => (state.location.search as { project?: string }).project });
	const [panel, setPanel] = useState<ThinPanel | null>(null);
	const [examplesProject, setExamplesProject] = useState<string>();
	const [panelHostId, setPanelHostId] = useState<string>();
	const [selectedHost, setSelectedHost] = useState(restartHost);
	const [projectCreation, setProjectCreation] = useState<{ hostId: string; signal: number }>();
	const creationHost = hosts.find((item) => item.hostId === projectCreation?.hostId);
	const creationDefaults = creationHost ? readProjectDefaults(creationHost.hostId) : undefined;
	const settings = useUiStore((state) => state.settingsModal);
	// A host menu overrides the underlying route only while its panel is open.
	const hostId =
		((settings?.scope === "global" ? settings.hostId : undefined) ?? (panel ? panelHostId : undefined) ?? route.hostId ?? searchHost ?? selectedHost) ||
		hosts[0]?.hostId;
	const sidebarOpen = useUiStore(sidebarIsVisible);
	const host = hosts.find((item) => item.hostId === hostId);
	const projectSettings = settings?.scope === "project" ? settings : settings?.returnTo;
	const projectSettingsHost = projectSettings?.hostId ?? route.hostId;
	const newTask = useUiStore((state) => state.newTaskRequest);
	const [message, setMessage] = useState("");
	const [defaultsSave, setDefaultsSave] = useState<ProjectSettingsSaveState>({ phase: "idle" });
	const pendingDefaultsNavigation = useRef<(() => void) | undefined>(undefined);
	const [discardDefaults, setDiscardDefaults] = useState<{ proceed: () => void }>();
	const cannotSaveDefaults = host?.status !== "connected" || defaultsSave.unsaveable || defaultsSave.phase === "failed";
	const closeSettings = useUiStore((state) => state.closeSettings);
	const [revealHost, setRevealHost] = useState<{id: string}>();
	const [archiveTarget, setArchiveTarget] = useState<{ projectId: string; hostId: string }>();
	const [archiveCompletedTarget, setArchiveCompletedTarget] = useState<{ projectId: string; hostId: string }>();
	const archiveCompletedWorkspace = archiveCompletedTarget && workspaces.find((item) =>
		item.id === archiveCompletedTarget.projectId && item.hostId === archiveCompletedTarget.hostId);
	const archiveWorkspace = archiveTarget && workspaces.find((item) => isRemoveTarget(item, archiveTarget.projectId, archiveTarget.hostId));
	const removeProject = useRemoveProject({
		findWorkspace: (projectId, target) => workspaces.find((item) => Boolean(target) && isRemoveTarget(item, projectId, target)),
		isViewing: (workspace) => route.hostId === workspace.hostId && (
			route.projectId === workspace.id || workspace.sessions.some((session) => session.id === route.sessionId)
		),
	});
	const afterDefaultsSaved = (action: () => void) => {
		useSessionInsightsStore.getState().close();
		pendingDefaultsNavigation.current = undefined;
		if (!defaultsSave.dirty && !defaultsSave.requestPending) {
			action();
		} else if (cannotSaveDefaults) {
			setDiscardDefaults({ proceed: action });
		} else {
			pendingDefaultsNavigation.current = action;
			if (!defaultsSave.requestPending)
				(document.getElementById("project-settings-form") as HTMLFormElement | null)?.requestSubmit();
		}
	};
	useEffect(() => {
		const proceed = pendingDefaultsNavigation.current;
		if (!proceed) return;
		if (cannotSaveDefaults) {
			// Never resume a failed navigation on a later, unrelated autosave.
			pendingDefaultsNavigation.current = undefined;
			setDiscardDefaults({ proceed });
		} else if (defaultsSave.phase === "saved" && !defaultsSave.dirty) {
			pendingDefaultsNavigation.current = undefined;
			proceed();
		}
	}, [defaultsSave, cannotSaveDefaults]);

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
		let cancelled = false;
		afterDefaultsSaved(() => {
			if (cancelled) return;
			setPanel(null);
			closeSettings();
			void (async () => {
				const projectId = newTask.projectId ?? STANDALONE_WORKSPACE_ID;
				if (projectId !== STANDALONE_WORKSPACE_ID) await prepareRemoteProjectModels(target, projectId);
				if (cancelled) return;
				const related = newTask.groupDraft && { ...newTask.groupDraft, hostId: target, projectId };
				void navigate({ to: "/new", search: { host: target, project: projectId, related, recovery: newTask.recovery?.draftId } });
			})().catch((error) => {
				if (!cancelled) setMessage(error instanceof Error ? error.message : "Could not prepare the remote session.");
			});
		});
		return () => {
			cancelled = true;
		};
	}, [newTask?.nonce]);
	const selectHost = (target: string, reveal = false) => afterDefaultsSaved(() => {
		setSelectedHost(target);
		setPanel(null);
		closeSettings();
		if (reveal) {
			setRevealHost({id: target});
			if (!sidebarOpen) useUiStore.getState().toggleSidebar();
		}
		void navigate({ to: "/", search: {} });
	});
	const opened = useEffectEvent((result: { hostId: string } | { error: string }) => {
		if ("error" in result) return setMessage(result.error);
		setMessage("");
		void refresh();
		selectHost(result.hostId, true);
	});
	useEffect(() => aoBridge.remotes.onSandboxHost(result => opened(result)), []);

	const harnessRequest = settings?.scope === "global" && settings.section === "harness" ? settings : undefined;
	const newSession = (projectId = route.projectId ?? STANDALONE_WORKSPACE_ID, target = hostId) =>
		afterDefaultsSaved(() => {
			if (!target) {
				useUiStore.getState().openGlobalSettings("remoteHosts");
				return;
			}
			useUiStore.getState().requestNewTask(projectId, target);
		});
	const openProject = (projectId: string, target: string, group?: string) =>
		afterDefaultsSaved(() => {
			setPanel(null);
			closeSettings();
			setSelectedHost(target);
			const sameBoard = route.hostId === target && route.projectId === projectId && !route.sessionId;
			void navigate({ ...projectNavigateTarget(projectId, target), search: {
				group, taskType: sameBoard ? filters.taskType : undefined,
			} });
		});
	const openSession = (projectId: string, sessionId: string, target: string) =>
		afterDefaultsSaved(() => {
			setPanel(null);
			closeSettings();
			setSelectedHost(target);
			void navigate(sessionNavigateTarget(projectId, sessionId, target));
		});
	const openQueue = (projectId: string, target: string) =>
		afterDefaultsSaved(() => {
			setPanel(null);
			closeSettings();
			setSelectedHost(target);
			thinRouter.history.push(`/host/${encodeURIComponent(target)}/project/${encodeURIComponent(projectId)}/queue`);
		});
	const startProject = (target: string) => {
		// Setup hides its sheet while submitting; retain its retry and clone state.
		if (useUiStore.getState().projectCreationPending) return;
		setProjectCreation((previous) => ({ hostId: target, signal: (previous?.signal ?? 0) + 1 }));
	};
	const createProject = async (input: CreateProjectInput, hostId: string) => {
		const host = hosts.find((item) => item.hostId === hostId);
		const defaults = readProjectDefaults(hostId);
		if (!hostId || host?.status !== "connected") throw new Error("Connect to this host before adding a project.");
		const client = clientForHost(hostId);
		const preset = defaults ? defaultsConfig(defaults) : undefined;
		const reviewer = input.reviewerAgent ?? defaults?.reviewerHarness;
		const config = await resolveRemoteModels(hostId, {
			worker: {
				agent: input.workerAgent,
				...(defaults?.workerAgent === input.workerAgent ? { agentConfig: preset?.worker?.agentConfig } : {}),
			},
			orchestrator: {
				agent: input.orchestratorAgent,
				...(defaults?.orchestratorAgent === input.orchestratorAgent
					? { agentConfig: preset?.orchestrator?.agentConfig }
					: {}),
			},
			...(reviewer
				? {
						reviewers: [
							{
								harness: reviewer,
								...(defaults?.reviewerHarness === reviewer ? { agentConfig: preset?.reviewers?.[0]?.agentConfig } : {}),
							},
						],
					}
				: {}),
			...(preset ? { autoReview: preset.autoReview, workersRequestReview: preset.workersRequestReview, additionalReviewers: preset.additionalReviewers } : {}),
			trackerIntake: input.trackerIntake,
			workQueueDefaults: readWorkItemDefaults(hostId),
		});
		const response = await client.POST("/api/v1/projects", {
			body: {
				path: input.path,
				asWorkspace: input.asWorkspace || undefined,
				workspaceRepoNames: input.workspaceRepoNames,
				clonePreparationId: input.clonePreparationId,
				config,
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
		void openRemoteOrchestrator(hostId, projectId)
			.then(async (sessionId) => {
				await queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(hostId) });
				openSession(projectId, sessionId, hostId);
			})
			.catch((cause) =>
				setMessage(cause instanceof Error ? cause.message : "Project added; orchestrator startup failed."),
			);
	};
	const openPanel = (target: ThinPanel, targetHostId?: string, examplesProjectId?: string) =>
		afterDefaultsSaved(() => {
			setExamplesProject(examplesProjectId);
			setPanelHostId(targetHostId);
			if (targetHostId && target !== "workflows") setSelectedHost(targetHostId);
			setPanel(target);
			closeSettings();
		});
	const shell: ShellContextValue = {
		// SessionView's remote branch owns its host status. This only reports that
		// the desktop shell has initialized; there is no local daemon port or PID.
		daemonStatus: { state: "ready" },
		workspaceStartupState: "ready",
		remoteHosts: hosts,
		retryRemoteHosts: () => void refresh(),
		openWorkflowExamples: panel === "workflows" ? undefined : (target, projectId) => openPanel("workflows", target, projectId),
		openRemoteProjectSettings: (target, projectId) => useUiStore.getState().openProjectSettings(projectId, target),
	};
	const homeHost = (panel === "workflows"
		? hosts.find((item) => item.hostId === (route.hostId ?? searchHost ?? selectedHost))
		: host) ?? hosts[0];
	const manageHost = (target: string) => afterDefaultsSaved(() => {
		setManagedHost(target);
		useUiStore.getState().openGlobalSettings("remoteHosts", { preserveProject: true });
	});
	const visiblePanel = harnessRequest ? "hostSettings" : panel;
	const workflowsOpen = visiblePanel === "workflows";
	const workflowHost = hosts.find((item) => item.hostId === panelHostId);
	// Host panels cover the mounted route, including its queue editors. Dismiss
	// the panel first, while dialogs opened above it retain their precedence.
	useBackNavigation(visiblePanel === "archive" || workflowsOpen, () => afterDefaultsSaved(() => { setPanel(null); closeSettings(); }), 80);
	const globalSettingsOpen = settings?.scope === "global" && settings.section !== "harness";
	useEffect(() => {
		if (!globalSettingsOpen) setManagedHost(undefined);
	}, [globalSettingsOpen]);
	return (
		<><AgentStopDialog /><OrchestratorResetDialog />
		<ShellProvider value={shell}>
			<SidebarProvider
				open={sidebarOpen}
				onOpenChange={(open) => {
					if (open !== sidebarOpen) useUiStore.getState().toggleSidebar();
				}}
				className="h-screen min-h-0 bg-sidebar text-foreground"
				style={{ "--ao-sidebar-collapsed-width": "56px" } as CSSProperties}
			>
				<div hidden={!sidebarOpen} className={sidebarOpen ? "contents" : undefined}><TitlebarNav /></div>
				<CollapsedSidebar expanded={sidebarOpen} notifications={!sidebarOpen ? <ThinNotifications compact onOpenSession={openSession} onOpenQueue={openQueue} /> : null} />
				<ThinSidebar
					notifications={sidebarOpen ? <ThinNotifications onOpenSession={openSession} onOpenQueue={openQueue} /> : null}
					hosts={hosts}
					workspaces={workspaces}
					failedHostIds={failedHostIds}
					hostId={hostId}
					activeHostId={route.hostId}
					activeProjectId={route.projectId}
					activeSessionId={route.sessionId}
					activeGroup={filters.group}
 activeArtifacts={artifactRoute && !panel && !settings ? route.projectId ?? STANDALONE_WORKSPACE_ID : undefined}
					panel={visiblePanel}
					settingsOpen={globalSettingsOpen}
					onSettings={() => afterDefaultsSaved(() => useUiStore.getState().openGlobalSettings("general", { preserveProject: true }))}
					error={error}
					onHome={() =>
						afterDefaultsSaved(() => {
							setPanel(null);
							closeSettings();
							void navigate({ to: "/", search: {} });
						})
					}
					onSelectHost={selectHost}
					revealHost={revealHost}
					onPanel={openPanel}
					activeAutomations={automationsRoute && !panel && !settings}
					onAutomations={target => afterDefaultsSaved(() => {
						setPanel(null);
						closeSettings();
						void navigate({ to: "/host/$hostId/automations", params: { hostId: target } });
					})}
					onProject={openProject}
					onSession={openSession}
 activeQueue={!panel && queueRoute ? route.projectId : undefined}
 onQueue={openQueue}
 onArtifacts={(projectId,target)=>afterDefaultsSaved(()=>{setPanel(null);closeSettings();setSelectedHost(target);thinRouter.history.push(projectId===STANDALONE_WORKSPACE_ID?`/host/${encodeURIComponent(target)}/artifacts`:`/host/${encodeURIComponent(target)}/project/${encodeURIComponent(projectId)}/artifacts`);})}
					onNewSession={newSession}
					onProjectSettings={(projectId, target) => useUiStore.getState().openProjectSettings(projectId, target)}
					onMemories={(hostId, projectId) => useMemoryEditorStore.getState().open({ hostId, projectId })}
					onArchiveProject={(projectId, target) => afterDefaultsSaved(() => setArchiveTarget({ projectId, hostId: target }))}
					onSessionArchive={(projectId, target) => afterDefaultsSaved(() => useUiStore.getState().openArchive({ projectId, hostId: target }))}
					onArchiveCompleted={(projectId, target) => afterDefaultsSaved(() => setArchiveCompletedTarget({ projectId, hostId: target }))}
					onRetry={() => void refresh()}
					onCreateProject={startProject}
				/>
				<main className="relative flex min-h-0 min-w-0 flex-1 flex-col">
 <SessionInsights navigationKey={`${inspectionLocation}|${visiblePanel ?? ""}|${settings?.scope ?? ""}|${settings?.scope === "global" ? settings.section ?? "" : ""}`} />
					{workflowsOpen && panelHostId && (
						<WorkflowLibrary examplesProject={examplesProject}
							key={panelHostId}
							onOpenSession={openSession}
							hostId={panelHostId}
							host={workflowHost}
							workspaces={workspaces}
							preferredProject={(route.hostId || searchHost) === panelHostId ? route.projectId ?? searchProject : undefined}
							loaded={!!loadedProjectHostIds?.includes(panelHostId)}
							failed={failedHostIds.includes(panelHostId)}
							onRetry={() => {
								void refresh();
								void queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(panelHostId) });
							}}
							onClose={() => setPanel(null)}
						/>
					)}
					<div className="contents" inert={workflowsOpen}>
					<div className="max-h-[25vh] shrink-0 overflow-y-auto" hidden={globalSettingsOpen}>
						{hosts.map(item => item.updates && (
							<DaemonUpdateNotice key={item.hostId} host={item} updates={item.updates}
								onManage={() => manageHost(item.hostId)} />
						))}
					</div>
					{message && (
						<div role="alert" className="flex items-center justify-between border-b border-destructive/40 bg-destructive/10 p-3 text-sm">
							<span>{message}</span>
							<Button
								size="sm"
								variant="quiet"
								onClick={() => {
									setMessage("");
								}}
							>
								Dismiss
							</Button>
						</div>
					)}
					{visiblePanel === "archive" && (
						<div className="absolute inset-0 z-20 overflow-y-auto bg-background">
							<Button
								className="m-3"
								size="sm"
								variant="quiet"
								onClick={() =>
									afterDefaultsSaved(() => {
										setPanel(null);
										closeSettings();
									})
								}
							>
								Back to sessions
							</Button>
							{hostId ? <Archive key={hostId} hostId={hostId} hostLabel={host?.label ?? hostId} connected={host?.status === "connected"} /> : <p className="p-6">Connect to a host first.</p>}
						</div>
					)}
					{visiblePanel === "hostSettings" && hostId && (
						<HostSettings
							key={hostId}
							hostId={hostId}
							hostLabel={host?.label ?? hostId}
							connected={host?.status === "connected"}
							afterSaved={afterDefaultsSaved}
							confirmingDiscard={Boolean(discardDefaults)}
							saveState={defaultsSave}
							onSaveState={setDefaultsSave}
							harnessRequest={harnessRequest}
							close={() => afterDefaultsSaved(() => {
								setDefaultsSave({ phase: "idle" });
								setPanel(null);
								closeSettings();
							})}
						/>
					)}
					{discardDefaults && (
						<ConfirmDialog
							open
							title="Discard unsaved changes?"
							description={host?.status !== "connected"
								? "The host is disconnected. Keep editing to retain your changes until it reconnects."
								: defaultsSave.error || (defaultsSave.unsaveable
									? "These settings are incomplete. Keep editing to finish them."
									: "Your changes have not been saved. Keep editing to resume saving.")}
							confirmLabel="Discard changes"
							cancelLabel="Keep editing"
							destructive
							onOpenChange={(open) => { if (!open) setDiscardDefaults(undefined); }}
							onConfirm={() => {
								setDiscardDefaults(undefined);
								setDefaultsSave({ phase: "idle" });
								discardDefaults.proceed();
							}}
						/>
					)}
					{listed && hosts.length === 0 ? (
						<div className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
							<UnpairedHostView model={{
								title: "Connect to a remote host",
								description: "Add a host in Settings to see your projects and sessions.",
							}}>
								<HostEditor onSaved={() => void refresh()}><Button>Add remote host</Button></HostEditor>
							</UnpairedHostView>
						</div>
					) : (
						<CenterPanelShell notifications={Boolean(route.projectId || route.sessionId)}>
							<RemoteHomeContext.Provider value={{
								host: homeHost, workspaces,
								loaded: Boolean(homeHost && loadedProjectHostIds?.includes(homeHost.hostId) && loadedSessionHostIds?.includes(homeHost.hostId)),
								failed: Boolean(homeHost && failedHostIds.includes(homeHost.hostId)),
								onProject: openProject, onSession: openSession, onNewSession: newSession,
								onCreateProject: startProject, onManage: manageHost,
								onWorkflows: target => openPanel("workflows", target),
								onRetry: () => {
									if (homeHost?.status === "connected") {
										void queryClient.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(homeHost.hostId) });
									} else void refresh();
								},
							}}>
								<Outlet />
							</RemoteHomeContext.Provider>
						</CenterPanelShell>
					)}
					</div>
				</main>
				{creationHost && <CreateProjectFlow
					key={creationHost.hostId}
					initialOpen
					openSignal={projectCreation?.signal}
					agentDefaults={creationDefaults ? {
						workerAgent: creationDefaults.workerAgent,
						orchestratorAgent: creationDefaults.orchestratorAgent,
						reviewerAgent: creationDefaults.reviewerHarness,
					} : undefined}
					hostId={creationHost.hostId}
					hostLabel={creationHost.label}
					connected={creationHost.status === "connected"}
					onCreateProject={(input) => createProject(input, creationHost.hostId)}
					onInitializeProject={async (path) => {
						const { error } = await clientForHost(creationHost.hostId).POST("/api/v1/projects/initialize", { body: { path } });
						if (error) throw apiErrorException(error);
					}}
				/>}
				<MemoryManager />
				<ThinSettings hosts={managedHost ? hosts.toSorted((a, b) => Number(b.hostId === managedHost) - Number(a.hostId === managedHost)) : hosts}
					navigation={{ openSession, openQueue }} onSaved={() => void refresh()} />
				<GlobalToast />
				<ClientUpdateDialog hostId={hostId} dirty={Boolean(defaultsSave.dirty || defaultsSave.requestPending)} />
				<ArchiveModalHost />
				{archiveCompletedTarget && <ArchiveCompletedTasks
					workspace={archiveCompletedWorkspace}
					hostId={archiveCompletedTarget.hostId}
					hostLabel={hosts.find((item) => item.hostId === archiveCompletedTarget.hostId)?.label ?? archiveCompletedTarget.hostId}
					connected={hosts.some((item) => item.hostId === archiveCompletedTarget.hostId && item.status === "connected")}
					onClose={() => setArchiveCompletedTarget(undefined)}
				/>}
				{archiveWorkspace && archiveTarget && <ProjectArchive
					workspace={archiveWorkspace}
					hostLabel={hosts.find((item) => item.hostId === archiveTarget.hostId)?.label ?? archiveTarget.hostId}
					onClose={() => setArchiveTarget(undefined)}
					onConfirm={() => removeProject(archiveWorkspace.id, archiveTarget.hostId)}
				/>}
				{projectSettings && projectSettingsHost && (
					<RemoteProjectSettings
						key={`${projectSettingsHost}:${projectSettings.projectId}`}
						projectId={projectSettings.projectId}
						hostId={projectSettingsHost}
						section={projectSettings.section === "agents" ? "agents" : "general"}
						covered={settings?.scope === "global"}
					/>
				)}
			</SidebarProvider>
		</ShellProvider>
		</>
	);
}
