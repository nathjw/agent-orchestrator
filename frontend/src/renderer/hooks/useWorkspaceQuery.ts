import { useQueries, useQuery, useQueryClient, type Query, type QueryClient } from "@tanstack/react-query";
import { useRemoteUnpinStore, withRemoteUnpins } from "../stores/remote-unpin-store";
import { useCallback, useEffect, useMemo, useSyncExternalStore } from "react";
import { remoteEventsLive } from "../lib/remote-polling";
import { useStableArray } from "./useStable";
import type { components } from "../../api/schema";
import { apiClient, apiErrorCode } from "../lib/api-client";
import { toReviewerHarnessId } from "../lib/reviewer-harnesses";
import { aoBridge } from "../lib/bridge";
import { clientForHost } from "../lib/host-clients";
import { useConnectedHosts } from "./useHostConnection";
import { requestRemoteHostCheck } from "../lib/remote-hosts";
import { applyOptimisticSessionKills, optimisticSessionKillsVersion, subscribeOptimisticSessionKills } from "./optimistic-session-kills";
import { applyOptimisticProjectRemovals, optimisticProjectRemovalsVersion, subscribeOptimisticProjectRemovals } from "./optimistic-project-removals";
import {
	type PRState,
	type PullRequestFacts,
	type SessionArtifact,
	toAgentProvider,
	toProjectKind,
	toSessionActivity,
	toSessionStatus,
	newestActiveOrchestrator,
	workerSessions,
	type WorkspaceSession,
	type WorkspaceSummary,
	STANDALONE_PROJECT_KIND,
	STANDALONE_WORKSPACE_ID,
} from "../types/workspace";

function standaloneWorkspaceName(): string {
	return "Sessions";
}

function toPullRequestFacts(pr: components["schemas"]["SessionPRFacts"]): PullRequestFacts {
	return {
		url: pr.url,
		number: pr.number,
		state: pr.state as PRState,
		ci: pr.ci,
		review: pr.review,
		mergeability: pr.mergeability,
		reviewComments: pr.reviewComments,
		updatedAt: pr.updatedAt,
	};
}

function toSessionArtifact(artifact: components["schemas"]["SessionArtifact"]): SessionArtifact {
	return {
		...(artifact.id ? { id: artifact.id } : {}),
		kind: artifact.kind,
		name: artifact.name,
		path: artifact.path,
		previewUrl: artifact.previewUrl,
		rawUrl: artifact.rawUrl,
		inlineUrl: artifact.inlineUrl,
		size: artifact.size,
		updatedAt: artifact.updatedAt,
		registered: artifact.registered,
		sha256: artifact.sha256,
		...(artifact.previousPaths?.length ? { previousPaths: artifact.previousPaths } : {}),
	};
}

export function toWorkspaceSession(
	session: components["schemas"]["ControllersSessionView"],
	project: Pick<WorkspaceSummary, "id" | "name">,
): WorkspaceSession {
	const statusReadiness = session.statusReadiness ?? "ready";
	const status = statusReadiness === "ready" ? toSessionStatus(session.status, session.isTerminated) : "unknown";
	const scmStatus = session.scmStatus ? toSessionStatus(session.scmStatus) : undefined;
	const activity = statusReadiness === "ready" ? toSessionActivity(session.activity) : undefined;
	return {
		id: session.id,
		workflowRef: session.workflowRef,
		taskType: session.taskType,
		taskLifecycle: session.taskLifecycle,
		taskOperationId: session.taskOperationId,
		taskGroupId: session.taskGroupId,
		taskGroupRevision: session.taskGroupRevision,
		taskParentId: session.taskParentId,
		hasActiveTaskAgent: session.hasActiveTaskAgent,
		forkSourceSessionId: session.forkSourceSessionId,
		taskAgentLocked: session.taskAgentLocked,
		taskAgentArchived: session.taskAgentArchived,
		taskAgentStopPending: session.taskAgentStopPending,
		taskCostLimitReached: session.taskCostLimitReached,
		terminalHandleId: session.terminalHandleId,
		terminalGeneration: session.terminalGeneration,
		workspaceId: project.id,
		workspaceName: project.name,
		title: session.kind === "orchestrator" ? "Orchestrator" : session.terminalTitle ?? session.displayName ?? session.issueId ?? session.id,
		issueId: session.issueId,
		provider: toAgentProvider(session.harness),
		reviewerHarness: toReviewerHarnessId(session.reviewerHarness),
		reviewerConfig: session.reviewerConfig
			? {
					model: session.reviewerConfig.model ?? undefined,
					mode: session.reviewerConfig.mode ?? undefined,
					effort: session.reviewerConfig.effort ?? undefined,
					permissions: session.reviewerConfig.permissions ?? undefined,
				}
			: undefined,
		autoReviewEnabled: session.autoReviewEnabled ?? false,
		kind: session.kind === "orchestrator" ? "orchestrator" : session.kind === "worker" ? "worker" : undefined,
		mode: session.mode === "chat" ? "chat" : "tui",
		branch: session.branch || undefined,
		status,
		scmStatus,
		kanbanColumn: session.kanbanColumn,
		displayStatus: session.displayStatus,
		statusReadiness,
		provisionState: session.provisionState,
		workspacePublished: session.workspacePublished,
		provisionError: session.provisionError || undefined,
		provisionSteps: session.provisionSteps?.map((step) => ({
			id: step.id,
			status: step.status,
			startedAt: step.startedAt ?? undefined,
			endedAt: step.endedAt ?? undefined,
		})),
		branchState: session.branchState,
		branchNaming: session.branchNaming,
		isTerminated: session.isTerminated,
		workspaceCleanup: session.workspaceCleanup,
		workspaceCleanupReportOnly: session.workspaceCleanupReportOnly,
		chatProviderPreserved: session.chatProviderPreserved,
		needsResume: session.needsResume,
		terminateOnPrMerge: session.terminateOnPrMerge ?? false,
		autoInjectReview: session.autoInjectReview,
		autoInjectCI: session.autoInjectCI ?? true,
		createdAt: session.createdAt,
		updatedAt: session.updatedAt,
		lastUserMessageAt: session.lastUserMessageAt ?? undefined,
		lastInteractionAt: session.lastInteractionAt ?? undefined,
		activity,
		isPinned: session.isPinned ?? false,
		pinnedAt: session.pinnedAt ?? undefined,
		prs: (session.prs ?? []).map(toPullRequestFacts),
		outputType: session.outputType,
		...(session.requestedOutput ? { requestedOutput: session.requestedOutput } : {}),
		artifactFiles: session.artifactFiles?.map(toSessionArtifact),
	};
}

export const workspaceQueryKey = ["workspaces"] as const;
export const remoteWorkspaceQueryKey = (hostId: string) => ["remote-workspaces", hostId] as const;
export const workspaceQueryKeyForHost = (hostId?: string) => hostId ? remoteWorkspaceQueryKey(hostId) : workspaceQueryKey;
export const remoteProjectsQueryKey = (hostId: string) => [...remoteWorkspaceQueryKey(hostId), "projects"] as const;
export const remoteSessionsQueryKey = (hostId: string) => [...remoteWorkspaceQueryKey(hostId), "sessions"] as const;
const lastRemoteHealthRecheck = new Map<string, number>();

function recheckRemoteHost(hostId: string, status?: number): void {
	// 530: Cloudflare answers for a fixed address whose machine is offline.
	if (status !== undefined && ![401, 403, 426, 502, 503, 504, 530].includes(status)) return;
	const now = Date.now();
	const last = lastRemoteHealthRecheck.get(hostId);
	if (last !== undefined && now >= last && now - last < 2_000) return;
	lastRemoteHealthRecheck.set(hostId, now);
	requestRemoteHostCheck(hostId);
}
export function workspaceStatusesChecking(workspaces: WorkspaceSummary[] | undefined): boolean {
	return (
		workspaces?.some((workspace) => workspace.sessions.some((session) => session.statusReadiness === "checking")) ??
		false
	);
}

async function fetchWorkspaces(): Promise<WorkspaceSummary[]> {
	return [];
}

// One invalidation starts separate sidebar and detail queries synchronously.
// Share their transport work only until the next microtask. A later refresh
// (even while this read is in flight) may follow a mutation and needs fresh data.
function shareWorkspaceRead<T>(read: (hostId: string, client: ReturnType<typeof clientForHost>) => Promise<T>) {
	const reads = new WeakMap<ReturnType<typeof clientForHost>, Promise<T>>();
	return async (hostId: string) => {
		const client = clientForHost(hostId);
		const pending = reads.get(client);
		if (pending) return pending;
		const request = read(hostId, client);
		reads.set(client, request);
		queueMicrotask(() => reads.delete(client));
		return request;
	};
}

const fetchRemoteProjects = shareWorkspaceRead(async (hostId, client) => {
	const { data, error, response } = await client.GET("/api/v1/projects").catch((cause: unknown) => {
		recheckRemoteHost(hostId);
		throw cause;
	});
	if (error) {
		recheckRemoteHost(hostId, response.status);
		throw error;
	}
	return data?.projects ?? [];
});

const fetchRemoteSessions = shareWorkspaceRead(async (hostId, client) => {
	const { data, error, response } = await client.GET("/api/v1/sessions").catch((cause: unknown) => {
		recheckRemoteHost(hostId);
		throw cause;
	});
	if (error) {
		recheckRemoteHost(hostId, response.status);
		throw error;
	}
	return Promise.all((data?.sessions ?? []).map((session) => remoteSessionRow(hostId, session)));
});

type RemoteSession = components["schemas"]["ControllersSessionView"];

async function remoteSessionRow(hostId: string, session: RemoteSession): Promise<RemoteSession> {
	return {
		...session,
		artifactFiles: await Promise.all((session.artifactFiles ?? []).map(async (artifact) => ({
			...artifact,
			rawUrl: artifact.rawUrl ? await aoBridge.remotes.previewUrl(hostId, session.id, artifact.rawUrl) : undefined,
			// The remote daemon's inline origin is a localhost name, which here
			// would mean this computer. Use the isolated render proxy instead.
			inlineUrl: undefined,
		}))),
	};
}

// Only replace an existing lead. The list owns membership, ordering and the
// aggregate activity of child agents. A child, move or missing row needs a list.
export async function refreshRemoteSessionRow(
	cache: QueryClient, hostId: string, id: string, current: () => boolean,
): Promise<boolean> {
	const listKey = remoteSessionsQueryKey(hostId);
	const detailKey = remoteWorkspaceQueryKey(hostId);
	const list = cache.getQueryState<RemoteSession[]>(listKey);
	const detailState = cache.getQueryState<WorkspaceSummary[]>(detailKey);
	// A closed board can remain invalidated until its next mount. Leave that
	// entry stale without forcing full sidebar reads in the meantime.
	const detail = detailState?.isInvalidated && !cache.getQueryCache().find({ queryKey: detailKey, exact: true, type: "active" })
		? undefined : detailState;
	const previous = list?.data?.find((row) => row.id === id);
	if (!previous || !list?.data || list.isInvalidated || list.fetchStatus !== "idle"
		|| (detail && (detail.isInvalidated || detail.fetchStatus !== "idle"))) return false;
	const workspace = detail?.data?.find((project) => project.sessions.some((row) => row.id === id));
	if (detail && workspace?.id !== (previous.projectId || STANDALONE_WORKSPACE_ID)) return false;

	const client = clientForHost(hostId);
	const { data, error } = await client.GET("/api/v1/sessions/{sessionId}", { params: { path: { sessionId: id } } });
	const updated = data?.session;
	if (error || !updated || updated.id !== id || updated.taskParentId || updated.projectId !== previous.projectId
		|| updated.isTerminated !== previous.isTerminated) return false;
	const row = await remoteSessionRow(hostId, { ...updated, hasActiveTaskAgent: previous.hasActiveTaskAgent });
	// Never overwrite a mutation, a newer poll or a replacement host. Preserve
	// the full snapshots' age so a single edit cannot freshen unrelated rows.
	if (!current() || clientForHost(hostId) !== client || cache.getQueryState(listKey) !== list
		|| cache.getQueryState(detailKey) !== detailState) return false;
	cache.setQueryData(listKey, list.data.map((item) => item.id === id ? row : item), { updatedAt: list.dataUpdatedAt });
	if (detail?.data && workspace) {
		const replacement = { ...toWorkspaceSession(row, workspace), hostId };
		const next = detail.data.map((project) => project !== workspace ? project : {
			...project, sessions: project.sessions.map((item) => item.id === id ? replacement : item),
		});
		cache.setQueryData(detailKey, applyOptimisticSessionKills(next), { updatedAt: detail.dataUpdatedAt });
	}
	return true;
}

function toRemoteWorkspaces(
	hostId: string,
	remoteProjects: Awaited<ReturnType<typeof fetchRemoteProjects>>,
	sessions: Awaited<ReturnType<typeof fetchRemoteSessions>>,
): WorkspaceSummary[] {
	const projects: WorkspaceSummary[] = remoteProjects.map((project) => ({
		hostId,
		id: project.id,
		name: project.name,
		kind: toProjectKind(project.kind),
		path: project.path,
		folderMissing: project.folderMissing,
		autoSpawnPauses: project.autoSpawnPauses,
		orchestratorAgent: project.orchestratorAgent ? toAgentProvider(project.orchestratorAgent) : undefined,
		sessions: sessions.filter((session) => session.projectId === project.id).map((session) => ({
			...toWorkspaceSession(session, project),
			hostId,
		})),
	}));
	const standalone = sessions.filter((session) => !session.projectId).map((session) => ({
		...toWorkspaceSession(session, { id: STANDALONE_WORKSPACE_ID, name: standaloneWorkspaceName() }),
		hostId,
	}));
	if (standalone.length > 0) projects.push({
		hostId,
		id: STANDALONE_WORKSPACE_ID,
		name: standaloneWorkspaceName(),
		kind: STANDALONE_PROJECT_KIND,
		path: "Not attached to a project",
		sessions: standalone,
	});
	const kept = applyOptimisticProjectRemovals(projects);
	return applyOptimisticSessionKills(kept) ?? kept;
}

async function fetchRemoteWorkspaces(hostId: string): Promise<WorkspaceSummary[]> {
	const [projects, sessions] = await Promise.all([fetchRemoteProjects(hostId), fetchRemoteSessions(hostId)]);
	return toRemoteWorkspaces(hostId, projects, sessions);
}

// An unscoped workspace has no daemon. Shared views observe an empty list
// until they have an explicit connected host.
export const workspaceQueryOptions = {
	queryKey: workspaceQueryKey,
	queryFn: fetchWorkspaces,
	retry: false,
	staleTime: 10_000,
};

export const workspaceRefetchInterval = (query: Query<WorkspaceSummary[]>) =>
	workspaceStatusesChecking(query.state.data) ? 300 : 15_000;

/**
 * Drives the workspace poll from one place. Mounted once by the shell; it never
 * re-renders its host (notifyOnChangeProps: []), it only keeps the timer.
 */
export function useWorkspacePolling(enabled = true) {
	useQuery({ ...workspaceQueryOptions, refetchInterval: workspaceRefetchInterval, notifyOnChangeProps: [], enabled });
}

type WorkspaceSubscriptionOptions = {
	subscribed?: boolean;
	enabled?: boolean;
};

export function useRemoteWorkspaces(options: WorkspaceSubscriptionOptions & {
	/** Saved hosts whose last lists show while they connect or are offline; only connected hosts are read. */
	cachedHostIds?: string[];
} = {}) {
	const connected = useConnectedHosts();
	const cache = useQueryClient();
	const cachedHostIds = options.cachedHostIds;
	const hostIds = useStableArray(cachedHostIds?.length ? [...new Set([...connected, ...cachedHostIds])] : connected);
	const projects = useQueries({
		queries: hostIds.map((hostId) => ({
			queryKey: remoteProjectsQueryKey(hostId),
			queryFn: () => fetchRemoteProjects(hostId),
			enabled: connected.includes(hostId),
			retry: 1,
			refetchInterval: 15_000,
			subscribed: options.subscribed,
		})),
	});
	const sessions = useQueries({
		queries: hostIds.map((hostId) => ({
			queryKey: remoteSessionsQueryKey(hostId),
			queryFn: () => fetchRemoteSessions(hostId),
			enabled: connected.includes(hostId),
			retry: 1,
			// The live transport owns a periodic full reconciliation, independent
			// of per-row updates that reset React Query's observer timers.
			refetchInterval: () => remoteEventsLive(cache, hostId) ? false : 15_000,
			subscribed: options.subscribed,
		})),
	});
	// Pins removed here that the host has not confirmed yet (it may be offline).
	const unpins = useRemoteUnpinStore((state) => state.unpins);
	const live = (predicate: (index: number) => boolean) => hostIds.filter((hostId, index) => connected.includes(hostId) && predicate(index));
	// Every render of the shell would otherwise hand out new lists, which
	// re-renders the sidebar and its rows even with no remote hosts. Rebuild
	// them only when something the mapping reads changed: a host's data, a
	// pending unpin, an in-flight kill or
	// project removal (a remote row hides at once).

	const killVersion = useSyncExternalStore(subscribeOptimisticSessionKills, optimisticSessionKillsVersion);
	const removalVersion = useSyncExternalStore(subscribeOptimisticProjectRemovals, optimisticProjectRemovalsVersion);
	const dataInputs = useStableArray([
		hostIds,
		unpins,

		killVersion,
		removalVersion,
		...projects.map((query) => query.data),
		...sessions.map((query) => query.data),
	]);
	const data = useMemo(
		() => hostIds.flatMap((hostId, index) => projects[index]?.data
			? toRemoteWorkspaces(hostId, projects[index].data, sessions[index]?.data ?? []).map((workspace) => withRemoteUnpins(workspace, unpins))
			: []),
		// dataInputs holds every value read here, including the ones the mapping
		// reads outside React (in-flight kills and removals).
		// eslint-disable-next-line react-hooks/exhaustive-deps
		[dataInputs],
	);
	const loadedProjectHostIds = useStableArray(live((index) => projects[index]?.data !== undefined));
	const loadedSessionHostIds = useStableArray(live((index) => sessions[index]?.data !== undefined));
	const failedHostIds = useStableArray(live((index) => Boolean(projects[index]?.isError || sessions[index]?.isError)));
	return {
		data,
		loadedProjectHostIds,
		loadedSessionHostIds,
		failedHostIds,
		refetch: () => Promise.all([...projects, ...sessions].map((query) => query.refetch())),
	};
}

/** A host-qualified project detail query for the board. It shares the remote
 * session query's key, so session mutations refresh both detail surfaces. */
export function useRemoteProjectQuery(hostId: string, projectId: string) {
	const unpins = useRemoteUnpinStore((state) => state.unpins);
	const select = useCallback((workspaces: WorkspaceSummary[]) => {
		const workspace = workspaces.find((candidate) => candidate.id === projectId);
		return workspace && withRemoteUnpins(workspace, unpins);
	}, [projectId, unpins]);
	return useQuery({
		queryKey: remoteWorkspaceQueryKey(hostId),
		queryFn: () => fetchRemoteWorkspaces(hostId),
		select,
		enabled: Boolean(hostId && projectId),
		retry: 1,
	});
}

/** Every project on one remote host, from the same cache as the board's
 * project query. The archive modal reads it, only while it is open. */
export function useRemoteHostWorkspacesQuery(hostId: string, options: WorkspaceSubscriptionOptions & { refetchOnMount?: boolean | "always" } = {}) {
	return useQuery({
		queryKey: remoteWorkspaceQueryKey(hostId),
		queryFn: () => fetchRemoteWorkspaces(hostId),
		enabled: Boolean(hostId) && options.enabled !== false,
		subscribed: options.subscribed,
		...(options.refetchOnMount !== undefined ? { refetchOnMount: options.refetchOnMount } : {}),
		retry: 1,
	});
}

export function useWorkspaceQuery(options: WorkspaceSubscriptionOptions = {}) {
	return useQuery({ ...workspaceQueryOptions, subscribed: options.subscribed, enabled: options.enabled });
}

function remoteSessionQueryOptions(queryClient: QueryClient, hostId: string, sessionId: string) {
	return {
		queryKey: remoteWorkspaceQueryKey(hostId),
		queryFn: () => fetchRemoteWorkspaces(hostId),
		// A cached session is useful even offline. Its absence from the sidebar
		// is inconclusive, especially just after a successful launch.
		initialData: () => {
			const projects = queryClient.getQueryData<Awaited<ReturnType<typeof fetchRemoteProjects>>>(remoteProjectsQueryKey(hostId));
			const sessions = queryClient.getQueryData<Awaited<ReturnType<typeof fetchRemoteSessions>>>(remoteSessionsQueryKey(hostId));
			if (!hostId || !projects || !sessions?.some((session) => session.id === sessionId)) return undefined;
			return toRemoteWorkspaces(hostId, projects, sessions);
		},
		initialDataUpdatedAt: () => queryClient.getQueryState(remoteSessionsQueryKey(hostId))?.dataUpdatedAt,
	};
}

export function prepareCreatedRemoteSession(queryClient: QueryClient, hostId: string, sessionId: string) {
	const options = remoteSessionQueryOptions(queryClient, hostId, sessionId);
	// Invalidation leaves inactive board snapshots in place. Reuse the refreshed
	// sidebar or wait for the session page's own read while the prompt is visible.
	queryClient.removeQueries({ queryKey: options.queryKey, exact: true, type: "inactive" });
	return queryClient.prefetchQuery(options);
}

/**
 * Subscribe a detail surface to one session instead of the complete workspace
 * tree. TanStack Query applies structural sharing to the selected value, so an
 * activity update elsewhere no longer redraws the open session workspace.
 */
export function useWorkspaceSession(sessionId: string, hostId?: string, localLookupEnabled = true) {
	const queryClient = useQueryClient();
	const selectRemoteSession = useMemo(
		() => (workspaces: WorkspaceSummary[]) => workspaces.flatMap((workspace) => workspace.sessions).find((session) => session.id === sessionId),
		[sessionId],
	);
	const remote = useQuery({
		...remoteSessionQueryOptions(queryClient, hostId ?? "", sessionId),
		select: selectRemoteSession,
		enabled: Boolean(hostId && sessionId),
	});
	const selectLocalSession = useMemo(
		() => (workspaces: WorkspaceSummary[]) =>
			workspaces.flatMap((workspace) => workspace.sessions).find((session) => session.id === sessionId),
		[sessionId],
	);
	const local = useQuery({ ...workspaceQueryOptions, select: selectLocalSession, enabled: localLookupEnabled && !hostId });
	const localWorkspaces = useQuery({ ...workspaceQueryOptions, subscribed: false, enabled: localLookupEnabled && Boolean(sessionId) && !hostId });
	const direct = useQuery({
		queryKey: ["session", sessionId],
		enabled: localLookupEnabled && Boolean(sessionId) && !hostId && local.data === undefined,
		retry: (attempt, error) => apiErrorCode(error) === "SESSION_NOT_FOUND" && attempt < 4,
		retryDelay: 250,
		queryFn: async () => {
			const { data, error } = await apiClient.GET("/api/v1/sessions/{sessionId}", {
				params: { path: { sessionId } },
			});
			if (error) throw error;
			const session = data?.session;
			if (!session) return undefined;
			const project = session.projectId
				? (localWorkspaces.data?.find((workspace) => workspace.id === session.projectId) ??
					({ id: session.projectId, name: "" } satisfies Pick<WorkspaceSummary, "id" | "name">))
				: ({
						id: STANDALONE_WORKSPACE_ID,
						name: standaloneWorkspaceName(),
					} satisfies Pick<WorkspaceSummary, "id" | "name">);
			return toWorkspaceSession(session, project);
		},
	});
	const resolvedDirectSession = useMemo(() => {
		if (!direct.data) return undefined;
		const workspace = localWorkspaces.data?.find((candidate) => candidate.id === direct.data?.workspaceId);
		if (!workspace || direct.data.workspaceName === workspace.name) return direct.data;
		return { ...direct.data, workspaceName: workspace.name };
	}, [direct.data, localWorkspaces.data]);
	useEffect(() => {
		if (hostId || !localLookupEnabled) return;
		if (!resolvedDirectSession) return;
		queryClient.setQueryData<WorkspaceSummary[]>(workspaceQueryKey, (current) => {
			if (!current) return current;
			let changed = false;
			const next = current.map((workspace) => {
				if (workspace.id !== resolvedDirectSession.workspaceId) return workspace;
				if (workspace.sessions.some((session) => session.id === resolvedDirectSession.id)) return workspace;
				changed = true;
				return {
					...workspace,
					sessions: [...workspace.sessions, resolvedDirectSession],
				};
			});
			return changed ? next : current;
		});
	}, [queryClient, resolvedDirectSession, hostId, localLookupEnabled]);
	if (hostId) return remote;
	return {
		...local,
		data: local.data ?? resolvedDirectSession,
		isLoading: local.isLoading || direct.isLoading,
	};
}

/**
 * The kind of project a remote session belongs to. It reads the same host list
 * as useWorkspaceSession, from the same moment, so it adds no request.
 */
export function useRemoteSessionProjectKind(sessionId: string, hostId?: string): WorkspaceSummary["kind"] {
	const selectKind = useMemo(
		() => (workspaces: WorkspaceSummary[]) => workspaces.find((workspace) => workspace.sessions.some((session) => session.id === sessionId))?.kind,
		[sessionId],
	);
	return useQuery({
		queryKey: remoteWorkspaceQueryKey(hostId ?? ""),
		queryFn: () => fetchRemoteWorkspaces(hostId ?? ""),
		select: selectKind,
		enabled: Boolean(hostId && sessionId),
	}).data;
}

export type WorkspaceScope = {
	project?: Pick<WorkspaceSummary, "id" | "kind" | "name" | "orchestratorAgent">;
	hasWorkerSessions: boolean;
	session?: WorkspaceSession;
	orchestrator?: WorkspaceSession;
};

function selectWorkspaceScope(
	workspaces: WorkspaceSummary[],
	projectId: string | undefined,
	sessionId: string | undefined,
): WorkspaceScope {
	const session = sessionId
		? workspaces.flatMap((workspace) => workspace.sessions).find((candidate) => candidate.id === sessionId)
		: undefined;
	const resolvedProjectId = session?.workspaceId ?? projectId;
	const workspace = resolvedProjectId ? workspaces.find((candidate) => candidate.id === resolvedProjectId) : undefined;
	// Do not carry the project's complete sessions array into shell chrome. With
	// React Query's structural sharing, this small metadata projection retains
	// its identity when another session in the same project streams an update.
	const project = workspace
		? {
				id: workspace.id,
				kind: workspace.kind,
				name: workspace.name,
				orchestratorAgent: workspace.orchestratorAgent,
			}
		: undefined;
	return {
		project,
		session,
		hasWorkerSessions: workspace ? workerSessions(workspace.sessions).length > 0 : false,
		orchestrator: workspace ? newestActiveOrchestrator(workspace.sessions) : undefined,
	};
}

/**
 * Subscribe shell chrome to just the routed project and session. This avoids
 * redrawing the topbar for streamed activity from every other project.
 */
export function useWorkspaceScope(projectId?: string, sessionId?: string, hostId?: string) {
	const selectLocalScope = useMemo(
		() => (workspaces: WorkspaceSummary[]) => selectWorkspaceScope(workspaces, projectId, sessionId),
		[projectId, sessionId],
	);
	const local = useQuery({ ...workspaceQueryOptions, select: selectLocalScope, enabled: !hostId });
	const remote = useQuery({ queryKey: remoteWorkspaceQueryKey(hostId ?? ""), queryFn: () => fetchRemoteWorkspaces(hostId ?? ""), select: selectLocalScope, enabled: Boolean(hostId) });
	return hostId ? remote : local;
}
