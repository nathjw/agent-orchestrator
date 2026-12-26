import { createContext, useContext, useMemo, useState } from "react";
import { AOMascot } from "../../renderer/components/AOMascot";
import { ArrowRight, FolderPlus, LoaderCircle, MessageSquarePlus, Plus, Server, Settings, Workflow } from "../../renderer/components/app-icons";
import { PageTopbar, PageTopbarTitle } from "../../renderer/components/PageTopbar";
import { ProjectIcon } from "../../renderer/components/ProjectIcon";
import { Button } from "../../renderer/components/ui/button";
import { Pressable } from "../../renderer/components/ui/pressable";
import { formatTimeCompact } from "../../renderer/lib/format-time";
import { remoteHostStatus, type RemoteHost } from "../../renderer/lib/remote-hosts";
import { getSessionRowIndicator, getSessionStatusDotView, getSessionStatusView } from "../../renderer/lib/session-presentation";
import { isArchivedSession } from "../../renderer/lib/standalone-archive";
import { cn } from "../../renderer/lib/utils";
import { useUiStore } from "../../renderer/stores/ui-store";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSession, type WorkspaceSummary } from "../../renderer/types/workspace";

type HomeState = {
	host?: RemoteHost;
	workspaces: WorkspaceSummary[];
	loaded: boolean;
	failed: boolean;
	onProject: (projectId: string, hostId: string) => void;
	onSession: (projectId: string, sessionId: string, hostId: string) => void;
	onNewSession: (projectId: string, hostId: string) => void;
	onCreateProject: (hostId: string) => void;
	onWorkflows: (hostId: string) => void;
	onManage: (hostId: string) => void;
	onRetry: () => void;
};

// The shell already owns the host connections, workspace subscriptions and navigation guards.
export const RemoteHomeContext = createContext<HomeState | null>(null);

export function RemoteHome() {
	const home = useContext(RemoteHomeContext);
	const host = home?.host;
	if (!host) return <p role="status" className="p-6 text-sm text-muted-foreground">Loading hosts…</p>;
	const connected = host.status === "connected";
	const waiting = host.status === "connecting" || host.failureReason === "restart";
	return <>
		<PageTopbar
			lead={<>
				<PageTopbarTitle as="h1" icon={<Server className="size-4 shrink-0" />}>{host.label}</PageTopbarTitle>
				<span className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
					<span className={cn("size-1.5 rounded-full", connected ? "bg-status-ready" : "bg-muted-foreground")} />
					{remoteHostStatus(host)}
				</span>
			</>}
			actions={<Button variant="quiet" size="sm" onClick={() => home.onManage(host.hostId)}>
				<Settings /> Manage hosts
			</Button>}
		/>
		{connected && home.loaded && !home.failed ? (
			<HostWork key={host.hostId} home={home} hostId={host.hostId} />
		) : (
			<div role="status" className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-sm text-muted-foreground">
				{waiting || (connected && !home.failed) ? <>
					<LoaderCircle className="size-5 animate-spin motion-reduce:animate-none" />
					{connected ? "Loading projects and sessions…" : remoteHostStatus(host)}
				</> : <>
					{connected ? "Could not load projects and sessions." : "Reconnect to see projects and sessions on this host."}
					<Button variant="secondary" onClick={home.onRetry}>Retry</Button>
				</>}
			</div>
		)}
	</>;
}

const rowClass = "flex min-w-0 items-center gap-3 p-3 hover:bg-interactive-hover focus-visible:bg-interactive-hover";
const listClass = "overflow-hidden divide-y divide-border rounded-xl border border-border";
const pageSize = 8;

function activityTime(session: WorkspaceSession) {
	const activity = session.activity?.lastActivityAt;
	return activity && Number.isFinite(Date.parse(activity)) ? activity : session.updatedAt;
}

function hostWork(allWorkspaces: WorkspaceSummary[], hostId: string) {
	const workspaces = allWorkspaces.filter(workspace => workspace.hostId === hostId);
	const projects = workspaces.filter(workspace => workspace.id !== STANDALONE_WORKSPACE_ID && workspace.kind !== "standalone");
	const sessions = workspaces.flatMap(workspace => workspace.sessions
		.filter(session => !session.taskParentId && !isArchivedSession(session) && session.taskLifecycle !== "archived")
		.map(session => {
			const indicator = session.hasActiveTaskAgent ? "working" : getSessionRowIndicator(session);
			const attention = indicator === "attention" && (session.statusReadiness ?? "ready") === "ready" &&
				session.taskLifecycle !== "completed" && session.taskLifecycle !== "on_hold";
			return { workspace, session, working: indicator === "working", attention, time: activityTime(session) };
		})).sort((a, b) => Date.parse(b.time) - Date.parse(a.time));
	const attention = sessions.filter(row => row.attention);
	const recent = sessions.filter(row => !row.attention);
	return { projects, attention, recent };
}

function HostWork({ home, hostId }: { home: HomeState; hostId: string }) {
	const pending = useUiStore(state => state.projectCreationPending);
	const [limit, setLimit] = useState(pageSize);
	const { projects, attention, recent } = useMemo(() => hostWork(home.workspaces, hostId), [home.workspaces, hostId]);
	const renderSession = ({ session, workspace, working, time }: typeof recent[number]) => (
		<Pressable key={session.id} className={cn(rowClass, "w-full")}
			onClick={() => home.onSession(workspace.id, session.id, hostId)}>
			{working ? <LoaderCircle className="size-3 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none" /> :
				<span className={cn("mx-0.5 size-2 shrink-0 rounded-full", getSessionStatusDotView(session).className)} />}
			<span className="min-w-0 flex-1">
				<span className="block truncate font-medium" title={session.title}>{session.title}</span>
				<span className="mt-0.5 flex gap-1 text-xs text-muted-foreground">
					<span className="truncate">{workspace.id === STANDALONE_WORKSPACE_ID ? "General session" : workspace.name}</span>
					<span className="shrink-0">·</span>
					<span className="truncate">{working ? "Working" : session.displayStatus || getSessionStatusView(session.status).label}</span>
				</span>
			</span>
			<time className="shrink-0 text-xs text-muted-foreground" dateTime={time}>{formatTimeCompact(time)}</time>
		</Pressable>
	);
	const newSession = <Button size="sm" onClick={() => home.onNewSession(STANDALONE_WORKSPACE_ID, hostId)}>
		<MessageSquarePlus /> New session
	</Button>;
	const addProject = <Button size="sm" variant="secondary" disabled={pending} onClick={() => home.onCreateProject(hostId)}>
		<FolderPlus /> Add project
	</Button>;
	if (!projects.length && !attention.length && !recent.length) return (
		<div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
			<AOMascot className="size-12" />
			<h2 className="text-lg font-semibold">Start your first session</h2>
			<p className="max-w-sm text-sm text-muted-foreground">Start a general session or add a project to work in a Git repository on this host.</p>
			<div className="mt-2 flex flex-wrap justify-center gap-2">{newSession}{addProject}</div>
		</div>
	);
	return <div className="@container min-h-0 flex-1 overflow-y-auto">
		<div className="mx-auto grid max-w-5xl gap-6 p-4 text-sm @3xl:grid-cols-[minmax(0,1fr)_minmax(18rem,35%)] @3xl:p-8">
			<div className="min-w-0 space-y-6">
				{attention.length > 0 && <section>
					<div className="mb-3 flex flex-wrap items-center justify-between gap-2">
						<h2 className="font-semibold">Needs attention ({attention.length})</h2>
						{newSession}
					</div>
					<div className={listClass}>{attention.map(renderSession)}</div>
				</section>}
				{(recent.length > 0 || !attention.length) && <section>
					<div className="mb-3 flex flex-wrap items-center justify-between gap-2">
						<h2 className="font-semibold">Recent sessions</h2>
						{!attention.length && newSession}
					</div>
					{recent.length ? <div className={listClass}>{recent.slice(0, limit).map(renderSession)}</div> :
						<p className="text-muted-foreground">Start a session or choose a project to create a task.</p>}
					{recent.length > limit && <Button size="sm" variant="quiet" className="mt-2" onClick={() => setLimit(limit + pageSize)}>Show more sessions</Button>}
				</section>}
			</div>
			<section className="min-w-0">
				<div className="mb-3 flex flex-wrap items-center justify-between gap-2">
					<h2 className="font-semibold">Projects ({projects.length})</h2>
					{addProject}
				</div>
				{projects.length ? <div className={listClass}>{projects.map(project => (
					<div key={project.id} className="flex items-center gap-1 pr-2">
						<Pressable className={cn(rowClass, "flex-1")} aria-label={`Open board for ${project.name}`}
							onClick={() => home.onProject(project.id, hostId)}>
							<ProjectIcon name={project.name} seed={project.path || project.id} expanded={false} className="size-6" />
							<span className="truncate font-medium" title={project.name}>{project.name}</span>
						</Pressable>
						<Button size="icon-sm" variant="quiet" aria-label={`New task in ${project.name}`} title="New task"
							onClick={() => home.onNewSession(project.id, hostId)}><Plus /></Button>
					</div>
				))}</div> : <p className="text-muted-foreground">Add a Git repository to start a project.</p>}
				{projects.length > 0 && (
					<Pressable className={cn(rowClass, "mt-4 w-full rounded-xl border border-border bg-surface focus-visible:border-logo-accent")}
						onClick={() => home.onWorkflows(hostId)}>
						<Workflow aria-hidden="true" className="size-5 shrink-0 text-logo-accent" />
						<span>
							<span className="block font-semibold">Explore workflows</span>
							<span className="mt-1 block text-xs text-muted-foreground">
								Use a template or build your own steps for planning, coding and review.
							</span>
						</span>
						<ArrowRight aria-hidden="true" className="ml-auto size-4 shrink-0 text-muted-foreground" />
					</Pressable>
				)}
			</section>
		</div>
	</div>;
}
