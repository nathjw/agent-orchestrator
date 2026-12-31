import { RemoteHome } from "./RemoteHome";
import {
	createHashHistory,
	createRootRouteWithContext,
	createRoute,
	createRouter,
	Outlet,
	redirect,
	useNavigate,
} from "@tanstack/react-router";
import { useQuery, type QueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect } from "react";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { ThinShell } from "./Shell";
import { ThinBackNavigation } from "./BackNavigation";
import { AutomationLibrary, type AutomationViews } from "./AutomationLibrary";
import { ArtifactLibrary } from "./ArtifactLibrary";
import { recoveryScope } from "../../renderer/lib/workflow-recovery";
import { boardFilters } from "../../renderer/lib/board-filters";
import type { RelatedTask } from "../../renderer/components/TaskGroups";
import { WorkQueue } from "./WorkQueue";
import { useWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { LOCAL_HOST } from "../../renderer/lib/hosts";

const SessionView = lazy(() =>
	import("../../renderer/components/SessionView").then((module) => ({
		default: module.SessionView,
	})),
);
const SessionsBoard = lazy(() =>
	import("../../renderer/components/SessionsBoard").then((module) => ({
		default: module.SessionsBoard,
	})),
);
const NewChatPage = lazy(() =>
	import("../../renderer/components/NewChatPage").then((module) => ({
		default: module.NewChatPage,
	})),
);

const root = createRootRouteWithContext<{ queryClient: QueryClient; automationViews: AutomationViews }>()({
	component: () => (
		<TooltipProvider>
			<ThinBackNavigation><Outlet /></ThinBackNavigation>
		</TooltipProvider>
	),
});
const shell = createRoute({
	getParentRoute: () => root,
	id: "_shell",
	component: ThinShell,
});
const home = createRoute({
	getParentRoute: () => shell,
	path: "/",
	component: RemoteHome,
});
function relatedTask(search: Record<string, unknown>): RelatedTask | undefined {
 const value = search.related as Partial<RelatedTask> | undefined;
 if (!value || value.hostId !== search.host || value.projectId !== search.project ||
  typeof value.draftId !== "string" ||
  (value.sourceId === undefined ? !value.group : typeof value.sourceId !== "string" || !Number.isSafeInteger(value.sourceRevision)) ||
  (value.group !== undefined && (!value.group?.id || !Number.isSafeInteger(value.group.revision)))) return;
 return value as RelatedTask;
}

const newChat = createRoute({
	getParentRoute: () => shell,
	path: "/new",
	validateSearch: (search: Record<string, unknown>) => ({
		related: relatedTask(search),
		recovery: typeof search.recovery === "string" ? search.recovery : search.recovery === undefined ? undefined : "",
		host: typeof search.host === "string" ? search.host : "",
		project:
			typeof search.project === "string"
				? search.project
				: STANDALONE_WORKSPACE_ID,
	}),
	beforeLoad: ({ search }) => {
		if (!search.host) throw redirect({ to: "/" });
	},
	component: function NewRemoteChat() {
		const { host, project, related, recovery } = newChat.useSearch();
		const connection = useHostConnection(host);
		if (!connection.baseUrl)
			return (
				<p className="p-6">Connect to this host before starting a session.</p>
			);
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<NewChatPage
					related={related}
					recoveryId={related ? undefined : recovery}
					key={related?.draftId ?? (recovery === undefined ? host : recoveryScope(host, project, recovery))}
					hostId={host}
					projectId={project ?? STANDALONE_WORKSPACE_ID}
				/>
			</Suspense>
		);
	},
});

// Keep upstream's remote URLs and lazily reuse its views. Local sessions,
// cloud and usage routes are absent from this application.
const project = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/project/$projectId",
	validateSearch: boardFilters,
	component: function RemoteBoard() {
		const { hostId, projectId } = project.useParams();
		const filters = project.useSearch();
		const navigate = project.useNavigate();
		return (
			<Suspense fallback={<p className="p-6">Loading project…</p>}>
				<SessionsBoard hostId={hostId} projectId={projectId} filters={filters}
					onFiltersChange={search => void navigate({ search, resetScroll: false })} />
			</Suspense>
		);
	},
});
const taskAgentSearch = (
	search: Record<string, unknown>,
): { agent?: string } => ({
	agent: typeof search.agent === "string" ? search.agent : undefined,
});
function RemoteTaskSession({
	hostId,
	projectId,
	sessionId,
	agent,
}: {
	hostId: string;
	projectId?: string;
	sessionId: string;
	agent?: string;
}) {
	const target = useWorkspaceSession(sessionId, hostId, false);
	const navigate = useNavigate();
	// Extra agents are deliberately absent from the sidebar/board list used by
	// useWorkspaceSession. Resolve an explicit link without adding them to it.
	const direct = useQuery({
		queryKey: ["thin-task-agent-link", hostId, sessionId],
		enabled: Boolean(hostId && hostId !== LOCAL_HOST && !target.data),
		retry: false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}",
				{ params: { path: { sessionId } } },
			);
			if (error) throw error;
			return data?.session ?? null;
		},
	});
	const parentId = target.data?.taskParentId ?? direct.data?.taskParentId;
	const workspaceId = target.data?.workspaceId ?? direct.data?.projectId;
	useEffect(() => {
		if (!parentId) return;
		void navigate(workspaceId && workspaceId !== STANDALONE_WORKSPACE_ID ? {
				to: "/host/$hostId/project/$projectId/session/$sessionId",
				params: { hostId, projectId: workspaceId, sessionId: parentId },
				search: { agent: sessionId },
				replace: true,
			} : {
				to: "/host/$hostId/session/$sessionId",
				params: { hostId, sessionId: parentId },
				search: { agent: sessionId },
				replace: true,
			});
	}, [parentId, workspaceId, hostId, sessionId, navigate]);
	if (parentId) return <p className="p-6">Opening task agent…</p>;
	return (
		<SessionView
			key={`${hostId}:${sessionId}`}
			hostId={hostId}
			projectId={projectId}
			sessionId={sessionId}
			initialTaskAgentId={agent}
		/>
	);
}
const session = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/session/$sessionId",
	validateSearch: taskAgentSearch,
	component: function RemoteSession() {
		const { hostId, sessionId } = session.useParams();
		const { agent } = session.useSearch() as { agent?: string };
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<RemoteTaskSession
					hostId={hostId}
					sessionId={sessionId}
					agent={agent}
				/>
			</Suspense>
		);
	},
});
const projectSession = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/project/$projectId/session/$sessionId",
	validateSearch: taskAgentSearch,
	component: function RemoteProjectSession() {
		const { hostId, projectId, sessionId } = projectSession.useParams();
		const { agent } = projectSession.useSearch() as { agent?: string };
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<RemoteTaskSession
					hostId={hostId}
					projectId={projectId}
					sessionId={sessionId}
					agent={agent}
				/>
			</Suspense>
		);
	},
});
const automations = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/automations",
	component: function HostAutomations() {
		const { hostId } = automations.useParams();
		const { automationViews } = automations.useRouteContext();
		return <AutomationLibrary key={hostId} hostId={hostId} views={automationViews} />;
	},
});
const artifactSearch = (search: Record<string, unknown>) => ({
	owner: typeof search.owner === "string" ? search.owner : undefined,
	path: typeof search.path === "string" ? search.path : undefined,
});
const artifacts = createRoute({getParentRoute:()=>shell,path:"/host/$hostId/artifacts",validateSearch:artifactSearch,component:function StandaloneArtifacts(){const {hostId}=artifacts.useParams();const selection=artifacts.useSearch() as ReturnType<typeof artifactSearch>;return <ArtifactLibrary key={hostId} hostId={hostId} {...selection}/>;}});
const projectArtifacts = createRoute({getParentRoute:()=>shell,path:"/host/$hostId/project/$projectId/artifacts",validateSearch:artifactSearch,component:function ProjectArtifacts(){const {hostId,projectId}=projectArtifacts.useParams();const selection=projectArtifacts.useSearch() as ReturnType<typeof artifactSearch>;return <ArtifactLibrary key={`${hostId}:${projectId}`} hostId={hostId} projectId={projectId} {...selection}/>;}});
const queue = createRoute({getParentRoute:()=>shell,path:"/host/$hostId/project/$projectId/queue",validateSearch:(search:Record<string,unknown>)=>({item:typeof search.item === "string" ? search.item : undefined}),component:function ProjectQueue(){const {hostId,projectId}=queue.useParams();const {item}=queue.useSearch();return <WorkQueue initialItemId={item} key={`${hostId}:${projectId}`} hostId={hostId} projectId={projectId}/>;}});
const routeTree = root.addChildren([
	shell.addChildren([home, newChat, project, session, projectSession, automations, artifacts, projectArtifacts, queue]),
]);

export function createThinRouter(queryClient: QueryClient) {
	return createRouter({
		routeTree,
		context: { queryClient, automationViews: new Map() },
		history: createHashHistory(),
		defaultPreload: "intent",
		defaultNotFoundComponent: () => (
			<p className="p-8">This page is unavailable in the remote-only client.</p>
		),
	});
}
