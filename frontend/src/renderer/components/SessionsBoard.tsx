import { TaskGroupSpend, useArchivedGroupSpend } from "./TaskGroupSpend";
import { BoardGroupFilter } from "./BoardGroupFilter";
import { groupRef, useTaskGroups } from "./TaskGroups";
import { boardLifecycle, inTaskGroup, type BoardFilters } from "../lib/board-filters";
import { taskTypeLabels, type TaskType } from "../hooks/useTaskTypes";
import { OrchestratorStartingChat } from "./chat/OrchestratorStartingChat";
import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	SessionsBoardGridView,
	chipTone,
	largestSession,
	type ChipTone,
} from "@aoagents/product-ui";
import { AlertTriangle, Archive, RotateCw } from "@/components/app-icons";
import {
	isScratchpadWorkspace,
	STANDALONE_WORKSPACE_ID,
	type WorkspaceSession,
	isOrchestratorSession,
	newestActiveOrchestrator,
	orchestratorHealth,
	workerSessions,
	hasConfiguredOrchestratorAgent,
} from "../types/workspace";
import { isArchivedSession } from "../lib/standalone-archive";
import {
	boardKanbanColumnOrder,
	getKanbanColumnView,
	type KanbanColumnView,
} from "../lib/session-presentation";
import { useSessionMenuAvailable } from "../hooks/useAppMenuCommand";
import { useSessionShortcut } from "../hooks/useAppShortcut";
import { useTerminateSession } from "../hooks/useTerminateSession";
import { useRemoteProjectQuery, useWorkspaceQuery, workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { ProjectBoardEmpty } from "./BoardEmptyStates";
import { ProjectImportOffer } from "./ProjectImportOffer";
import { PageTopbar, PageTopbarTitle } from "./PageTopbar";
import { restartProjectOrchestrator } from "../lib/restart-orchestrator";
import { usesPreviewWorkspaceData } from "../lib/preview-mode";
import { demoBoardSessions } from "../lib/demo-board-sessions";
import { useUiStore } from "../stores/ui-store";
import { useBoardViewStore } from "../stores/board-view-store";
import { DaemonStartupLoader } from "./DaemonStartupLoader";
import { useBoardPresentation } from "../hooks/useBoardPresentation";
import { useProjectOrchestratorAction } from "../hooks/useProjectOrchestratorAction";
import { openRemoteOrchestrator } from "../lib/remote-orchestrator";
import { labelForHost } from "../lib/host-clients";
import { HostOfflineStatus, hostOfflineReason } from "./HostOfflineStatus";
import { cn } from "../lib/utils";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { LOCAL_HOST, refKey, sessionUiKey } from "../lib/hosts";
import { useShellMaybe } from "../lib/shell-context";
import { sessionNavigateTarget } from "../lib/navigate-to-session";
import { ProjectTerminationFeedback } from "./SessionTopbarActions";
import { ProjectBoardActions } from "./ProjectBoardActions";
import { useDiagnosticsEnabled, usePressureState, useSessionMemory } from "../hooks/useSessionMemory";
import { AppMemoryIndicator, toSessionFacts } from "./SessionMemoryPanel";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import {
	BoardArchiveCard,
	BoardSessionCardAdapter,
	sessionsBoardLabels,
} from "./SessionsBoardAdapters";

type SessionsBoardProps = {
	/** When set, the board shows only this project's sessions. */
	projectId?: string;
	hostId?: string;
	filters?: BoardFilters;
	onFiltersChange?: (filters: BoardFilters) => void;
};

export function SessionsBoard({ projectId, hostId, filters: routeFilters, onFiltersChange }: SessionsBoardProps) {
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const shell = useShellMaybe();
	const connected = useConnectedHosts().includes(hostId ?? "");
	const hostOffline = Boolean(hostId) && !connected;
	const savedHost = hostId ? shell?.remoteHosts?.find((host) => host.hostId === hostId) : undefined;
	const hostLabel = hostId ? labelForHost(hostId) ?? savedHost?.label ?? hostId : undefined;
	const [localFilters, setLocalFilters] = useState<{scope: string; value: BoardFilters}>();
	const scopeKey = refKey({ host: hostId ?? LOCAL_HOST, id: projectId ?? "all" });
	const savedHideOnHold = useBoardViewStore((state) => state.hiddenOnHoldScopes.includes(scopeKey));
	const setHideOnHold = useBoardViewStore((state) => state.setHideOnHold);
	const showArchived = useBoardViewStore(state => state.showArchivedScopes.includes(scopeKey));
	const setShowArchived = useBoardViewStore(state => state.setShowArchived);
	const filters = routeFilters ?? (localFilters?.scope === scopeKey ? localFilters.value : {});
	// Visiting the held count temporarily reveals those cards. Returning to
	// the full group respects the saved project preference.
	const hideOnHold = savedHideOnHold && filters.lifecycle !== "on_hold";
	const changeFilters = (value: BoardFilters) => {
		if (onFiltersChange) onFiltersChange(value);
		else setLocalFilters({ scope: scopeKey, value });
	};
	// Remount the grid when changing filters so React detaches the outgoing
	// refs before Chromium clamps the offsets of newly shortened lanes.
	const gridKey = JSON.stringify([scopeKey, filters.group, filters.taskType, filters.lifecycle, hideOnHold]);
	// Reveal the new lane on narrow windows only on an explicit opt-in.
	const revealArchive = useRef(false);
	const archiveLane = useRef<HTMLDivElement | null>(null);
	const scrollRefs = useMemo(() => {
		const ref = (lane: string) => (node: HTMLDivElement | null) => {
			if (!node) return;
			const key = ["board-scroll", gridKey, lane];
			const axis = lane === "horizontal" ? "scrollLeft" : "scrollTop";
			node[axis] = queryClient.getQueryData<number>(key) ?? 0;
			if (lane === "archive") archiveLane.current = node;
			return () => {
				if (lane === "archive") archiveLane.current = null;
				queryClient.setQueryData(key, node[axis]);
			};
		};
		return Object.fromEntries(["horizontal", ...boardKanbanColumnOrder, "archive"].map(lane => [lane, ref(lane)]));
	}, [queryClient, gridKey]);
	// The route can clear the lifecycle in a separate commit. Wait for that
	// grid's refs to restore both axes before revealing the populated lane.
	useLayoutEffect(() => {
		if (!revealArchive.current || !showArchived || filters.lifecycle || !archiveLane.current) return;
		revealArchive.current = false;
		archiveLane.current.scrollIntoView({ block: "nearest", inline: "end" });
	}, [showArchived, filters.lifecycle]);
	const catalog = useTaskGroups(hostId ?? "", projectId ?? "", connected);
	const groups = catalog.data;
	const groupNames = new Map(groups?.map(group => [group.id, group.name]));
	const selectedGroup = groups?.find(group => group.id === filters.group);
	// Lanes follow the daemon's delivery order: building -> validating ->
	// in review -> ready. The middle two are one review-feedback loop, split by
	// whose turn it is.
	const columns: KanbanColumnView[] = boardKanbanColumnOrder.map((column) => getKanbanColumnView(column));
	if (showArchived) columns.push({
		...getKanbanColumnView("archive"), label: "Archived", titleClassName: "text-muted-foreground",
	});
	const localWorkspaceQuery = useWorkspaceQuery();
	const remoteProjectQuery = useRemoteProjectQuery(hostId ?? "", projectId ?? "");
	const all = localWorkspaceQuery.data ?? [];
	const workspaces = hostId
		? remoteProjectQuery.data ? [remoteProjectQuery.data] : []
		: projectId ? all.filter((candidate) => candidate.id === projectId) : all;
	const workspace = projectId ? workspaces[0] : undefined;
	// Board chrome stays route-oriented; project context remains in the sidebar.
	const boardLabel = "Board";
	const liveSessions = workspaces.flatMap(workspace => workerSessions(workspace.sessions))
		.filter(session => !session.taskParentId && (!session.needsResume || isArchivedSession(session)));
	const demoWorkspaceId = projectId ?? workspaces[0]?.id;
	const sessions = !hostId && usesPreviewWorkspaceData && demoWorkspaceId && liveSessions.length === 0
		? demoBoardSessions(demoWorkspaceId)
		: liveSessions;
	const orchestrator = projectId ? newestActiveOrchestrator(workspaces[0]?.sessions ?? []) : undefined;
	const defaultActions = useProjectOrchestratorAction({
		projectId,
		project: workspace,
		orchestrator,
		hostId,
	});
	const groupReady = selectedGroup && hostId && projectId && !catalog.isError;
	const projectActions = filters.group ? {
		...defaultActions,
		openNewTask: () => {
			if (!groupReady) return;
			useUiStore.getState().requestNewTask(projectId, hostId, {
				groupDraft: { group: groupRef(selectedGroup), draftId: crypto.randomUUID() },
			});
		},
	} : defaultActions;
	const { isProjectRestarting, isProvisioning } = projectActions;
	useSessionShortcut("open-orchestrator", () => {
		if (!projectId || projectId === STANDALONE_WORKSPACE_ID || isScratchpadWorkspace(workspace)) return;
		projectActions.openOrchestrator();
	}, Boolean(projectId) && !projectActions.isSpawning && !isProvisioning);
	useSessionMenuAvailable(
		"open-orchestrator",
		Boolean(projectId) && projectId !== STANDALONE_WORKSPACE_ID && !isScratchpadWorkspace(workspace) && !projectActions.isSpawning && !isProvisioning,
	);
	const setProjectRestarting = useUiStore((state) => state.setProjectRestarting);
	const setOrchestratorReplacementError = useUiStore((state) => state.setOrchestratorReplacementError);
	const setOrchestratorStartupError = useUiStore((state) => state.setOrchestratorStartupError);
	const health = workspace ? orchestratorHealth(workspace, isProjectRestarting) : { state: "ok" as const };
	const members = sessions.filter(session => inTaskGroup(session, filters.group));
	const archivedSessions = members.filter(isArchivedSession);
	const archivedCount = archivedSessions.length;
	const activeSessions = members.filter(session => !isArchivedSession(session));
	const selectedType = filters.taskType ?? "all";
	const matchesType = (session: WorkspaceSession) =>
		selectedType === "all" || (session.taskType ?? "implementation") === selectedType;
	const boardSessions = activeSessions.filter(session =>
		(!hideOnHold || session.taskLifecycle !== "on_hold") &&
		(!filters.lifecycle || boardLifecycle(session) === filters.lifecycle) &&
		matchesType(session),
	).map((session) =>
		session.status === "no_signal" || session.displayStatus === "No signal"
			? { ...session, kanbanColumn: "building" as const }
			: session,
	);
	// Archived tasks have their own lifecycle, outside the current group counts.
	if (showArchived && !filters.lifecycle) {
		for (const session of archivedSessions) {
			if (matchesType(session)) boardSessions.push({
				...session, kanbanColumn: "archive", displayStatus: "Terminated",
			});
		}
	}
	const archivedSpend = useArchivedGroupSpend(hostId, projectId, filters.group,
		connected && boardSessions.some(session => session.kanbanColumn === "archive"));
	const presentation = useBoardPresentation({
		projectId,
		isSuccess: localWorkspaceQuery.isSuccess,
		isError: localWorkspaceQuery.isError,
		hasProjects: workspaces.length > 0,
		hasWorkerSessions: liveSessions.length > 0,
	});
	const showStartup = !hostId && presentation.showStartup;
	const showProjectEmpty = filters.group !== undefined ? false : hostId
		? connected && remoteProjectQuery.isSuccess && Boolean(workspace) && liveSessions.length === 0
		: presentation.showProjectEmpty;
	// Memory and CPU monitoring is a developer tool: the light, the card chips
	// and the window behind them only exist with Diagnostics on in Developer mode.
	// They read this machine, so another machine's board shows none of them.
	const diagnostics = useDiagnosticsEnabled();
	// The light leads the board's actions, before the Task button, not in the archive bar.
	const memoryLight = diagnostics && !hostId ? <AppMemoryIndicator /> : null;
	// Per-session readings feed each card's resource chip. Chips are grey
	// unless the machine is tight and the card is part of the fix (idle, or
	// the single largest).
	const sessionMemory = useSessionMemory(projectId, !hostId).data;
	const memoryBySession = diagnostics ? sessionMemory : undefined;
	const pressure = usePressureState(!hostId);
	const chipToneOf = useMemo(() => {
		const now = Date.now();
		const facts = sessions
			.filter((session) => session.isTerminated !== true && !isOrchestratorSession(session))
			.map((session) => toSessionFacts(session, memoryBySession?.get(session.id), now));
		const largest = largestSession(facts);
		return (session: WorkspaceSession): ChipTone =>
			chipTone(pressure ?? "fine", facts.find((f) => f.id === session.id) ?? toSessionFacts(session, memoryBySession?.get(session.id), now), largest);
	}, [sessions, memoryBySession, pressure]);
	const hasArchive = archivedCount > 0;
	const terminateSession = useTerminateSession();
	const activeScopeRef = useRef(scopeKey);
	activeScopeRef.current = scopeKey;
	const openSession = useCallback((session: WorkspaceSession) => {
		void navigate(sessionNavigateTarget(session.workspaceId, session.id, hostId));
	}, [navigate, hostId]);
	const openSessionArtifact = useCallback((session: WorkspaceSession, path: string) => {
		useUiStore.getState().requestWorkspaceFileOpen(session.id, path, hostId, "artifact");
		openSession(session);
	}, [openSession, hostId]);
	const openSessionArtifacts = useCallback((session: WorkspaceSession) => {
		const uiKey = sessionUiKey(session.id, hostId);
		useUiStore.getState().initializeInspectorSession(uiKey, true);
		useUiStore.getState().setInspectorView(uiKey, "artifacts");
		useUiStore.getState().setInspectorOpen(true);
		openSession(session);
	}, [openSession, hostId]);

	const restartOrchestrator = async () => {
		if (!projectId || isProjectRestarting || isProvisioning) return;
		if (hostId) {
			if (!connected) return;
			setProjectRestarting(projectId, true, hostId);
			setOrchestratorStartupError(projectId, null, hostId);
			try {
				const sessionId = await openRemoteOrchestrator(hostId, projectId, orchestrator, undefined, true);
				await queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
				if (activeScopeRef.current === scopeKey) void navigate(sessionNavigateTarget(projectId, sessionId, hostId));
			} catch (error) {
				setOrchestratorStartupError(projectId, error instanceof Error ? error.message : "Could not spawn orchestrator", hostId);
			} finally {
				setProjectRestarting(projectId, false, hostId);
			}
			return;
		}
		await restartProjectOrchestrator({
			projectId,
			queryClient,
			navigate,
			setProjectRestarting,
			setOrchestratorReplacementError,
		});
	};

	const actions = projectId && (!hostId || connected) ? (
		<>
			<ProjectTerminationFeedback projectId={projectId} hostId={hostId} />
			{memoryLight}
			<ProjectBoardActions actions={projectActions} placement="header" quiet={showProjectEmpty}
				newTaskDisabled={Boolean(filters.group && !groupReady)} />
		</>
	) : hostOffline ? (
		<HostOfflineStatus host={savedHost} label={hostLabel ?? ""} updatedAt={workspace ? remoteProjectQuery.dataUpdatedAt : undefined} />
	) : memoryLight ?? undefined;

	if (projectId && (isProvisioning || projectActions.isSpawning)) {
		return <OrchestratorStartingChat
			harness={workspace?.orchestratorAgent ?? workspace?.sessions.find((session) => session.kind === "orchestrator")?.provider}
		/>;
	}

	const showGroupFilters = Boolean(hostId && projectId && workspace &&
		(groups || filters.group !== undefined || catalog.isLoading || catalog.isError));
	const archiveButton = hasArchive ? (
		<Button
			aria-haspopup="dialog"
			aria-label={`Archived sessions, ${archivedCount}`}
			data-testid="board-archive-button"
			// The shell's archive modal, the same one the sidebar and Cmd+K open.
			onClick={(event) => useUiStore.getState().openArchive({ projectId, hostId, group: filters.group, returnFocus: event.currentTarget })}
			// The xs button at 30px (no Button size is 30).
			className="h-7.5 gap-1 px-2 text-xs"
			size="none"
			type="button"
			variant="quiet"
		>
			<Archive className="size-icon-sm" aria-hidden="true" />
			Archived sessions
			<span className="tabular-nums text-passive">{archivedCount}</span>
		</Button>
	) : null;
	const taskFilters = <>
		<label className="flex shrink-0 cursor-pointer items-center gap-2 text-xs">
			<Checkbox checked={hideOnHold} onCheckedChange={checked => {
				if (checked && filters.lifecycle === "on_hold") changeFilters({ ...filters, lifecycle: undefined });
				setHideOnHold(scopeKey, checked === true);
			}} />
			Hide on-hold tasks
		</label>
		<label className="flex shrink-0 cursor-pointer items-center gap-2 text-xs">
			<Checkbox checked={showArchived} onCheckedChange={checked => {
				revealArchive.current = checked === true;
				if (checked && filters.lifecycle) changeFilters({ ...filters, lifecycle: undefined });
				setShowArchived(scopeKey, checked === true);
			}} />
			Show archived tasks
		</label>
		<select aria-label="Filter by task type" className="h-7 max-w-full rounded-md border border-border bg-background px-2 text-xs text-foreground" value={selectedType} onChange={event => changeFilters({ ...filters, taskType: event.target.value === "all" ? undefined : event.target.value as TaskType })}>
			<option value="all">All task types</option>
			{Object.entries(taskTypeLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
		</select>
	</>;

	return (
		<div className="relative flex h-full min-h-0 flex-col bg-background text-foreground" data-testid="board" data-host-id={hostId} data-project-id={projectId}>
			<PageTopbar
				lead={(
					<PageTopbarTitle
						data-testid="board-topbar-label"
					>
						{boardLabel}
						{hostLabel ? <span className="truncate text-muted-foreground"> · {hostLabel}</span> : null}
					</PageTopbarTitle>
				)}
				actions={<>
					{!showGroupFilters && taskFilters}
					{actions}
				</>}
			/>
			{showGroupFilters &&
				<BoardGroupFilter groups={groups} filters={filters} sessions={activeSessions}
					hasTasks={activeSessions.length > 0 || (showArchived && hasArchive)}
					empty={boardSessions.length === 0}
					loading={catalog.isLoading} failed={catalog.isError}
					retry={connected ? () => void catalog.refetch() : undefined}
					change={changeFilters} archive={archiveButton}
					spend={hostId && selectedGroup && <TaskGroupSpend hostId={hostId} group={selectedGroup} />}>
					{taskFilters}
				</BoardGroupFilter>}
			{connected && remoteProjectQuery.isPending && <p role="status" className="px-4 py-3 text-xs">Loading…</p>}
			{connected && remoteProjectQuery.isError ? <p role="alert" className="px-4 py-3 text-sm text-destructive">Could not load projects.</p> : null}
			{hostId && remoteProjectQuery.isSuccess && !workspace ? <p role="alert" className="px-4 py-3 text-sm text-destructive">Session not found. It may have been cleaned up — pick another from the sidebar.</p> : null}
			{hostId && projectId && connected && workspace && !orchestrator && !hasConfiguredOrchestratorAgent(workspace) ? (
				<div className="mx-3 my-3 flex items-center gap-3 rounded-md border border-border bg-surface px-3 py-2 text-xs text-muted-foreground">
					<span className="min-w-0 flex-1">{`Choose an orchestrator agent on ${labelForHost(hostId) ?? hostId} to start one.`}</span>
					<Button type="button" variant="ghost" size="xs" className="font-medium" onClick={() => shell?.openRemoteProjectSettings(hostId, projectId)}>Configure orchestrator agent</Button>
				</div>
			) : null}

			<div className={cn("min-h-0 flex-1 overflow-hidden", hostOffline && workspace && "opacity-75")} data-host-offline={hostOffline && workspace ? "" : undefined}>
				{projectId && health.state !== "ok" && (!hostId || connected && (health.state !== "missing" || hasConfiguredOrchestratorAgent(workspace))) ? (
					<div className="mx-3 my-3 flex items-center gap-3 rounded-md border border-border bg-surface px-3 py-2 text-xs text-muted-foreground">
						<AlertTriangle className="size-icon-base shrink-0 text-warning" aria-hidden="true" />
						<span className="min-w-0 flex-1">{health.message}</span>
						{health.state === "restart_needed" || health.state === "duplicates" ? (
							<Button type="button" size="sm" disabled={isProjectRestarting} onClick={() => void restartOrchestrator()} variant="primary">
								<RotateCw className="size-3.5" aria-hidden="true" />
								Restart
							</Button>
						) : null}
					</div>
				) : null}
			{workspace?.folderMissing ? (
				<div className="mx-3 my-3 flex items-center gap-3 rounded-md border border-border bg-surface px-3 py-2 text-xs text-muted-foreground">
					<AlertTriangle className="size-icon-base shrink-0 text-warning" aria-hidden="true" />
					<span className="min-w-0 flex-1">Folder missing</span>
				</div>
			) : null}
			{projectId && isProvisioning ? (
				<div
					className="mx-3 my-3 flex items-center gap-3 rounded-md border border-border bg-surface px-3 py-2 text-xs text-muted-foreground"
					role="status"
				>
					<span
						className="size-icon-base shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent"
						aria-hidden="true"
					/>
					<span className="min-w-0 flex-1">
						Setting up the project — starting the orchestrator…
					</span>
				</div>
			) : null}
				{!hostId && (presentation.workspaceStartupState === "error" || localWorkspaceQuery.isError) ? (
					<p className="py-10 text-center text-xs text-passive">Could not load sessions.</p>
				) : hostOffline && !workspace ? (
					<div className="flex h-full min-h-0 items-center justify-center overflow-y-auto" data-testid="board-host-offline-empty">
						<div className="flex w-full max-w-xl flex-col items-center px-4 pb-empty-offset-y text-center">
							<h2 className="text-subtitle font-semibold tracking-tight text-foreground">{hostLabel}</h2>
							<p className="mt-2 text-md-sm leading-relaxed text-muted-foreground">{hostOfflineReason(savedHost)}</p>
						</div>
					</div>
				) : hostId && !workspace ? null : showProjectEmpty ? (
					<ProjectBoardEmpty
						actions={<ProjectBoardActions actions={projectActions} placement="empty" />}
						offer={projectId && !hostId ? <ProjectImportOffer className="mt-8 w-full text-left" projectId={projectId} /> : null}
					/>
				) : (
					<SessionsBoardGridView
						columns={columns}
						scrollRefs={scrollRefs}
						key={gridKey}
						labels={sessionsBoardLabels}
						renderSessionCard={(session) => {
							const groupName = filters.group === undefined && session.taskGroupId ? groupNames.get(session.taskGroupId) : undefined;
							const onOpen = () => openSession(session);
							if (session.kanbanColumn === "archive") {
								return <BoardArchiveCard session={session} groupName={groupName} onOpen={onOpen} spend={archivedSpend(session.id)} />;
							}
							return <BoardSessionCardAdapter
								groupName={groupName}
								memory={memoryBySession?.get(session.id)}
								memoryTone={chipToneOf(session)}
								onOpen={onOpen}
								onOpenArtifact={(path) => openSessionArtifact(session, path)}
								onOpenArtifacts={() => openSessionArtifacts(session)}
								onTerminate={!hostId || connected ? ({ deleteArtifacts }) => terminateSession.mutate({ ...session, deleteArtifacts }) : undefined}
								session={session}
							/>;
						}}
						sessions={boardSessions}
					/>
				)}
			</div>

			{archiveButton && filters.group === undefined && (
				<div className="flex shrink-0 items-center border-t border-border p-1">{archiveButton}</div>
			)}
			{showStartup ? <DaemonStartupLoader /> : null}
		</div>
	);
}
