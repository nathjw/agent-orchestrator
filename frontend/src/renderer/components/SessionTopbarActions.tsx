import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { useNavigate, useParams } from "@tanstack/react-router";
import { ChevronDown, Code2, Play, Plus } from "@/components/app-icons";
import { useState, type ReactNode } from "react";
import { useProjectOrchestratorAction } from "../hooks/useProjectOrchestratorAction";
import { useOrchestratorReplyState } from "../stores/orchestrator-reply-store";
import {
	isOrchestratorSession,
	resolveNextNavigationAfterSessionKill,
	canArchiveWorkerSession,
	sessionCueTargetAvailable,
	isScratchpadWorkspace,
	STANDALONE_WORKSPACE_ID,
	toProjectKind,
	type WorkspaceSession,
	type WorkspaceSummary,
} from "../types/workspace";
import { useWorkspaceScope, workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { projectNavigateTarget, sessionNavigateTarget } from "../lib/navigate-to-session";
import {
	clearTerminateSessionState,
	useProjectTerminateSessionStates,
	useTerminateSession,
	useTerminateSessionState,
} from "../hooks/useTerminateSession";
import { useSessionMenuAvailable } from "../hooks/useAppMenuCommand";
import { useSessionShortcut } from "../hooks/useAppShortcut";
import { noDragStyle, PageTopbarActions } from "./PageTopbar";
import { Button, GHOST_PILL_CLASS } from "./ui/button";
import { TopbarActionError } from "./TopbarActionError";
import { SessionArchiveDialog, type SessionArchiveChoice } from "./SessionArchiveDialog";
import { TopbarOpenEditorButton } from "./TopbarOpenEditorButton";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";
import { CueRunMenu } from "./chat/CueRunMenu";

// Session controls hosted by the tab strip; project navigation lives in the sidebar.
type SessionTopbarRoute = { hostId?: string; projectId?: string; sessionId?: string };
type SessionTopbarActionsProps = {
	sessionAction?: ReactNode;
	compactActions?: boolean;
	startingOrchestrator?: boolean;
	/** The session this cluster belongs to. A session view passes its own so a
	 *  switch still rendering in the background never pairs the old view with
	 *  the new route's actions. Defaults to the route. */
	route?: SessionTopbarRoute;
};

export function SessionTopbarActions({
	sessionAction,
	compactActions = false,
	startingOrchestrator = false,
	route,
}: SessionTopbarActionsProps = {}) {
	const { t } = useTranslation();
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const routeParams = useParams({ strict: false }) as SessionTopbarRoute;
	const params = route ?? routeParams;
	const hostId = params.hostId;
	const currentSessionId = startingOrchestrator ? undefined : params.sessionId;
	const workspaceQuery = useWorkspaceScope(params.projectId, params.sessionId, hostId);
	const workspaceScope = workspaceQuery.data;
	const session = startingOrchestrator ? undefined : workspaceScope?.session;
	const isOrchestrator = startingOrchestrator || (session ? isOrchestratorSession(session) : false);
	// The session's workspace wins over the route param so the cross-project
	// /sessions/$sessionId route still resolves its project.
	const projectId = session?.workspaceId ?? params.projectId;
	const project = workspaceScope?.project;
	const supportsLocalCues = Boolean(!hostId && project && toProjectKind(project.kind));
	const orchestrator = workspaceScope?.orchestrator;
	// A scratchpad session has no orchestrator or board.
	const supportsProjectActions = !isScratchpadWorkspace(project) && projectId !== STANDALONE_WORKSPACE_ID;
	const projectActions = useProjectOrchestratorAction({
		projectId: supportsProjectActions ? projectId : undefined,
		project: supportsProjectActions ? project : undefined,
		orchestrator: supportsProjectActions ? orchestrator : undefined,
		sessionId: currentSessionId,
		hostId,
	});
	const { isSpawning, isProjectRestarting, isProvisioning, openNewTask, openOrchestrator } = projectActions;
	// The board still shows unread replies. Keep observing and acknowledging
	// them when this session is viewed, even without a header navigation button.
	useOrchestratorReplyState({
		projectId: supportsProjectActions ? projectId : undefined,
		hostId,
		orchestrator: supportsProjectActions ? orchestrator : undefined,
		viewing: Boolean(session && isOrchestrator),
	});
	// Keep the project orchestrator shortcut available from a session.
	useSessionShortcut("open-orchestrator", () => {
		if (!supportsProjectActions || startingOrchestrator) return;
		openOrchestrator();
	});
	useSessionMenuAvailable("open-orchestrator", !isOrchestrator && supportsProjectActions && !isSpawning && !isProjectRestarting && !isProvisioning);
	const archiveTarget = !isOrchestrator && session && canArchiveWorkerSession(session) ? session : undefined;

	return (
		<PageTopbarActions
			data-compact-actions={compactActions ? "true" : "false"}
			data-testid="workspace-topbar-actions"
		>
			{isOrchestrator ? <ProjectTerminationFeedback projectId={projectId} hostId={hostId} /> : null}
			{sessionAction ? (
				<div className="inline-flex shrink-0 items-center" style={noDragStyle}>
					{sessionAction}
				</div>
			) : null}
			{/* The session's own controls take their space while it starts, so the
			    cluster keeps its width and nothing slides when the session lands.
			    Each placeholder follows its real control's rule below: no editor on
			    a remote host, no cues on a remote host. */}
			{startingOrchestrator && !hostId ? (
				<>
					<div aria-hidden="true" className={`${GHOST_PILL_CLASS} inline-flex items-center gap-0 rounded-md before:hidden`} style={noDragStyle}>
						<Button type="button" size="icon-sm" variant="quiet" className="before:hidden" aria-label={t("editor.chooseEditor")} disabled tabIndex={-1}>
							<Code2 className="size-icon-md" aria-hidden="true" />
						</Button>
						<Button type="button" size="icon-sm" variant="quiet" className="before:hidden" aria-label={t("editor.openOptionsAria")} disabled tabIndex={-1}>
							<ChevronDown className="size-icon-sm" aria-hidden="true" />
						</Button>
					</div>
					<span className="inline-flex" style={noDragStyle}>
						<Button type="button" size="icon-sm" variant="quiet" aria-label={t("cues.run")} data-priority="secondary" disabled tabIndex={-1}>
							<Play className="size-icon-md" aria-hidden="true" />
						</Button>
					</span>
				</>
			) : null}
			{session && !hostId ? (
				// Keyed per session so a stale launch error does not carry over
				// when switching sessions.
				<TopbarOpenEditorButton
					key={`open-workspace-${session.id}`}
					sessionId={session.id}
					projectId={session.workspaceId}
					sessionCreatedAt={session.createdAt}
					sessionTerminated={session.isTerminated}
					style={noDragStyle}
				/>
			) : null}
			{/* Cues run from the topbar into the selected session. */}
			{session && (supportsLocalCues) ? (
				<span className="inline-flex" style={noDragStyle}>
					<CueRunMenu
						projectId={session.workspaceId}
						sessionId={session.id}
						disabled={!sessionCueTargetAvailable(session)}
					/>
				</span>
			) : null}
			{archiveTarget ? (
				<SessionArchiveShortcut
					key={archiveTarget.id}
					session={archiveTarget}
					orchestratorId={orchestrator?.id}
					onKilled={(workspaceId) => {
						const workspaces = queryClient.getQueryData<WorkspaceSummary[]>(workspaceQueryKeyForHost(hostId)) ?? [];
						const fullWorkspace = workspaces.find((w: WorkspaceSummary) => w.id === workspaceId);
						const nextRoute = resolveNextNavigationAfterSessionKill(fullWorkspace, archiveTarget.id);
						if (nextRoute.target === "session") {
							void navigate(sessionNavigateTarget(workspaceId, nextRoute.sessionId, hostId));
							return;
						}
						if (workspaceId === STANDALONE_WORKSPACE_ID || (workspaceId === project?.id && isScratchpadWorkspace(project))) {
							void navigate({ to: "/" });
							return;
						}
						void navigate(projectNavigateTarget(workspaceId, hostId));
					}}
				/>
			) : null}
			{isOrchestrator ? (
				<Tooltip>
					<TooltipTrigger asChild>
						<span className="inline-flex" style={noDragStyle}>
							<Button type="button" size="sm"
								aria-label={t("shell.newTask")}
								data-priority="primary"
								disabled={startingOrchestrator || isProjectRestarting || isProvisioning}
								onClick={() => {
									openNewTask();
								}}
								variant="primary"
							>
								<Plus className="size-icon-md" aria-hidden="true" />
								<span data-compact-label>{t("newTask.task")}</span>
							</Button>
						</span>
					</TooltipTrigger>
					<TooltipContent shortcut="new-session" side="bottom">{t("shell.newTask")}</TooltipContent>
				</Tooltip>
			) : null}
			{/* Separates the session's actions from the inspector and global
			    controls that follow in the same row. */}
			{session || startingOrchestrator ? <span aria-hidden="true" className="topbar-divider" data-testid="session-actions-divider" /> : null}
		</PageTopbarActions>
	);
}

// The archive confirmation behind ⌘⇧A. The visible Archive controls live in the
// inspector's Summary and the sidebar's session menu; the top bar keeps only
// the shortcut. Confirming closes the dialog and returns to the project's
// orchestrator while the daemon finishes, where ProjectTerminationFeedback
// reports progress. Mutation-cache state is filtered by worker ID so rapid
// route switches never carry another worker's error into the current topbar.
export function SessionArchiveShortcut({
	session,
	orchestratorId,
	onKilled,
}: {
	session: WorkspaceSession;
	orchestratorId?: string;
	onKilled: (workspaceId: string, orchestratorId?: string) => void;
}) {
	const [confirmOpen, setConfirmOpen] = useState(false);
	const queryClient = useQueryClient();
	const kill = useTerminateSession();
	const { error, isPending } = useTerminateSessionState(session.id, session.hostId);

	const confirmKill = ({ deleteArtifacts }: SessionArchiveChoice) => {
		setConfirmOpen(false);
		kill.mutate({ ...session, deleteArtifacts });
		onKilled(session.workspaceId, orchestratorId);
	};
	useSessionShortcut("archive-session", () => {
		if (isPending) return;
		clearTerminateSessionState(queryClient, session.id, session.hostId);
		setConfirmOpen(true);
	});
	useSessionMenuAvailable("archive-session", !isPending);

	return (
		<>
			<SessionArchiveDialog onConfirm={confirmKill} onOpenChange={setConfirmOpen} open={confirmOpen} session={session} />
			{error ? <TopbarActionError style={noDragStyle}>{error}</TopbarActionError> : null}
		</>
	);
}

export function ProjectTerminationFeedback({ projectId, hostId }: { projectId: string | undefined; hostId?: string }) {
	const { t } = useTranslation();
	const states = useProjectTerminateSessionStates(projectId, hostId);
	if (states.length === 0) return null;

	return (
		<div aria-label={t("shell.sessionTerminationStatus")} className="flex max-w-content-max items-center gap-2">
			{states.map((state) =>
				state.error ? (
					<TopbarActionError className="max-w-48 truncate" key={state.session.id} title={`${state.session.title}: ${state.error}`}>
						{state.error}
					</TopbarActionError>
				) : (
					<span
						className="max-w-40 truncate text-caption text-muted-foreground"
						key={state.session.id}
						role="status"
						title={t(state.cleanupPending ? "shell.workspaceCleanupPending" : "shell.archivingNamed", { title: state.session.title })}
					>
						{t(state.cleanupPending ? "shell.workspaceCleanupPending" : "shell.archivingNamed", { title: state.session.title })}
					</span>
				),
			)}
		</div>
	);
}
