import {
	createHashHistory,
	createRootRouteWithContext,
	createRoute,
	createRouter,
	Outlet,
	redirect,
} from "@tanstack/react-router";
import type { QueryClient } from "@tanstack/react-query";
import { lazy, Suspense } from "react";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { ThinShell } from "./Shell";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";

const SessionView = lazy(() =>
	import("../../renderer/components/SessionView").then((module) => ({ default: module.SessionView })),
);
const SessionsBoard = lazy(() =>
	import("../../renderer/components/SessionsBoard").then((module) => ({ default: module.SessionsBoard })),
);
const NewChatPage = lazy(() =>
	import("../../renderer/components/NewChatPage").then((module) => ({ default: module.NewChatPage })),
);

const root = createRootRouteWithContext<{ queryClient: QueryClient }>()({
	component: () => (
		<TooltipProvider>
			<Outlet />
		</TooltipProvider>
	),
});
const shell = createRoute({ getParentRoute: () => root, id: "_shell", component: ThinShell });
const home = createRoute({
	getParentRoute: () => shell,
	path: "/",
	component: () => (
		<div className="p-8">
			<h1 className="text-2xl font-semibold">Your remote agents</h1>
			<p className="mt-3 text-muted-foreground">
				Choose a project or session in the sidebar, or add a remote host to get started.
			</p>
		</div>
	),
});
const newChat = createRoute({
	getParentRoute: () => shell,
	path: "/new",
	validateSearch: (search: Record<string, unknown>) => ({
		host: typeof search.host === "string" ? search.host : "",
		project: typeof search.project === "string" ? search.project : STANDALONE_WORKSPACE_ID,
	}),
	beforeLoad: ({ search }) => {
		if (!search.host) throw redirect({ to: "/" });
	},
	component: function NewRemoteChat() {
		const { host, project } = newChat.useSearch();
		const connection = useHostConnection(host);
		if (!connection.baseUrl) return <p className="p-6">Connect to this host before starting a session.</p>;
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<NewChatPage key={host} hostId={host} projectId={project ?? STANDALONE_WORKSPACE_ID} />
			</Suspense>
		);
	},
});

// Keep upstream's remote URLs and lazily reuse its views. Local sessions,
// cloud, usage and automation routes are absent from this application.
const project = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/project/$projectId",
	component: function RemoteBoard() {
		const { hostId, projectId } = project.useParams();
		return (
			<Suspense fallback={<p className="p-6">Loading project…</p>}>
				<SessionsBoard hostId={hostId} projectId={projectId} />
			</Suspense>
		);
	},
});
const session = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/session/$sessionId",
	component: function RemoteSession() {
		const { hostId, sessionId } = session.useParams();
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<SessionView key={`${hostId}:${sessionId}`} hostId={hostId} sessionId={sessionId} />
			</Suspense>
		);
	},
});
const projectSession = createRoute({
	getParentRoute: () => shell,
	path: "/host/$hostId/project/$projectId/session/$sessionId",
	component: function RemoteProjectSession() {
		const { hostId, projectId, sessionId } = projectSession.useParams();
		return (
			<Suspense fallback={<p className="p-6">Loading session…</p>}>
				<SessionView key={`${hostId}:${sessionId}`} hostId={hostId} projectId={projectId} sessionId={sessionId} />
			</Suspense>
		);
	},
});
const routeTree = root.addChildren([shell.addChildren([home, newChat, project, session, projectSession])]);

export function createThinRouter(queryClient: QueryClient) {
	return createRouter({
		routeTree,
		context: { queryClient },
		history: createHashHistory(),
		defaultPreload: "intent",
		defaultNotFoundComponent: () => <p className="p-8">This page is unavailable in the remote-only client.</p>,
	});
}
