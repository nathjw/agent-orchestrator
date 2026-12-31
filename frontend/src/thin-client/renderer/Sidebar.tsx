import { SessionContextMenuItems } from "../../renderer/components/SessionContextMenuItems";
import { ContextMenu, ContextMenuContent, ContextMenuTrigger } from "../../renderer/components/ui/context-menu";
import { taskTypeLabels } from "../../renderer/hooks/useTaskTypes";
import { TaskTypeBadge } from "../../renderer/components/TaskTypeBadge";
import { Package } from "../../renderer/components/app-icons";
import { useQueries } from "@tanstack/react-query";
import { isArchivedSession } from "../../renderer/lib/standalone-archive";
import { taskGroupsQuery } from "../../renderer/components/TaskGroups";
import { groupCostsQuery, GroupSpendLabel } from "../../renderer/components/TaskGroupSpend";
import { ProjectSessions } from "./project-sessions";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import {
	BookOpen,
	Check,
	Archive,
	Columns2,
	ChevronRight,
	LayoutDashboard,
	LoaderCircle,
	MoreVertical,
	Plus,
	Search,
	Server,
	Workflow,
	Zap,
	Settings,
	Square,
} from "../../renderer/components/app-icons";
import { AOMascot } from "../../renderer/components/AOMascot";
import { NavRowHighlight, NAV_ROW_HIGHLIGHT_HOST_CLASS } from "../../renderer/components/NavRowHighlight";
import { ProjectIcon } from "../../renderer/components/ProjectIcon";
import { ResizeHandle } from "../../renderer/components/ResizeHandle";
import { SidebarTopNavRow } from "../../renderer/components/SidebarNavigation";
import { SessionStatusDot } from "../../renderer/components/SidebarSessionStatus";
import { Button } from "../../renderer/components/ui/button";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuTrigger,
} from "../../renderer/components/ui/dropdown-menu";
import { Input } from "../../renderer/components/ui/input";
import {
	Sidebar as SidebarRoot,
	SidebarContent,
	SidebarFooter,
	SidebarHeader,
	SidebarMenu,
	SidebarMenuButton,
	SidebarMenuItem,
	SidebarMenuSub,
	SidebarMenuSubItem,
	SidebarTrigger,
	useSidebar,
} from "../../renderer/components/ui/sidebar";
import { remoteHostStatus, type RemoteHost } from "../../renderer/lib/remote-hosts";
import { useResizable } from "../../renderer/hooks/useResizable";
import { isLinuxPlatform, isMacPlatform } from "../../renderer/lib/platform";
import { getSessionRowIndicator, getSessionStatusDotView, getSessionStatusView } from "../../renderer/lib/session-presentation";
import { cn } from "../../renderer/lib/utils";
import { sessionReadKey, useSessionReadStore } from "../../renderer/stores/session-read-store";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";
import { useUiStore } from "../../renderer/stores/ui-store";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSession, type WorkspaceSummary } from "../../renderer/types/workspace";

export type ThinPanel = "hostSettings" | "archive" | "workflows";
type Props = {
	hosts: RemoteHost[];
	notifications?: ReactNode;
	workspaces: WorkspaceSummary[];
	failedHostIds: string[];
	hostId?: string;
	activeHostId?: string;
	revealHost?: { id: string };
	activeProjectId?: string;
	activeSessionId?: string;
	panel: ThinPanel | null;
	error: string;
	onHome: () => void;
	onSelectHost: (hostId: string) => void;
	onPanel: (panel: ThinPanel, hostId?: string) => void;
	settingsOpen: boolean;
	onSettings: () => void;
	onProject: (projectId: string, hostId: string, group?: string) => void;
	activeGroup?: string;
	activeQueue?: string;
	onQueue?: (projectId: string, hostId: string) => void;
	activeAutomations?: boolean;
	onAutomations: (hostId: string) => void;
	activeArtifacts?: string;
	onArtifacts?: (projectId: string, hostId: string) => void;
	onSession: (projectId: string, sessionId: string, hostId: string) => void;
	onNewSession: (projectId?: string, hostId?: string) => void;
	onProjectSettings: (projectId: string, hostId: string) => void;
	onMemories: (hostId: string, projectId?: string) => void;
	onArchiveProject: (projectId: string, hostId: string) => void;
	onSessionArchive: (projectId: string, hostId: string) => void;
	onArchiveCompleted: (projectId: string, hostId: string) => void;
	onRetry: () => void;
	onCreateProject: (hostId: string) => void;
};

const sectionClass =
	"flex h-8 w-full min-w-0 items-center gap-2 rounded-md px-2.5 text-sm font-medium text-muted-foreground [&_svg]:size-icon-md [&_svg]:shrink-0";
const standalone = (workspace: WorkspaceSummary) =>
	workspace.id === STANDALONE_WORKSPACE_ID || workspace.kind === "standalone";
const collapsedStorageKey = "ao.thin.sidebar.collapsed.v1";

function readCollapsed(): ReadonlySet<string> {
	try {
		const saved: unknown = JSON.parse(localStorage.getItem(collapsedStorageKey) ?? "[]");
		return new Set(Array.isArray(saved) ? saved.filter((key): key is string => typeof key === "string") : []);
	} catch {
		return new Set();
	}
}

/** Reuse upstream presentation; every action is supplied by the remote-only shell. */
export function ThinSidebar(props: Props) {
	const { hosts, hostId, activeHostId, activeProjectId, activeSessionId, panel } = props;
	const { setOpenMobile } = useSidebar();
	const projectCreationPending = useUiStore((state) => state.projectCreationPending);
	const scope = useRef<HTMLDivElement>(null);
	const resize = useResizable({
		cssVar: "--ao-sidebar-w",
		storageKey: "ao.thin.sidebar.width",
		defaultWidth: 240,
		min: 220,
		max: 420,
		edge: "right",
		getCssTargets: () => [
			scope.current,
			scope.current?.querySelector<HTMLElement>('[data-slot="sidebar-container"]') ?? null,
		],
	});
	const [collapsed, setCollapsed] = useState(readCollapsed);
	useEffect(() => {
		try {
			localStorage.setItem(collapsedStorageKey, JSON.stringify([...collapsed]));
		} catch {
			// Keep navigation usable when desktop preference storage is unavailable.
		}
	}, [collapsed]);
	const [searchOpen, setSearchOpen] = useState(false);
	const [search, setSearch] = useState("");
	const query = search.trim().toLocaleLowerCase();
	const content = useRef<HTMLDivElement>(null);
	const beforeSearch = useRef<number | undefined>(undefined);
	const searching = Boolean(query);
	useLayoutEffect(() => {
		if (!content.current || beforeSearch.current === undefined) return;
		content.current.scrollTop = searching ? 0 : beforeSearch.current;
		if (!searching) beforeSearch.current = undefined;
	}, [searching]);
	// Never let an unscoped workspace become a local navigation target.
	const workspaces = props.workspaces.filter(
		(workspace) =>
			workspace.hostId &&
			hosts.some((item) => item.hostId === workspace.hostId && item.failureReason !== "unauthorized"),
	);
	// Membership is projected on roots. Only subscribe to the catalog for
	// projects that need names, including while a project is folded.
	const grouped = workspaces.filter(workspace => !standalone(workspace) &&
		workspace.sessions.some(row => row.taskGroupId && !row.taskParentId && !isArchivedSession(row)));
	const catalogs = useQueries({ queries: grouped.map(workspace =>
		taskGroupsQuery(workspace.hostId!, workspace.id, hosts.some(host =>
			host.hostId === workspace.hostId && host.status === "connected"))) });
	const costs = useQueries({ queries: grouped.map(workspace =>
		groupCostsQuery(workspace.hostId!, workspace.id, hosts.some(host =>
			host.hostId === workspace.hostId && host.status === "connected"))) });
	const names = new Map(grouped.map((workspace, index) => [
		JSON.stringify([workspace.hostId, workspace.id]), {
			costs: costs[index],
			byId: new Map(catalogs[index]?.data?.map(group => [group.id, group.name])),
			fallback: (catalogs[index]?.isLoading ? "Loading…" : "Group unavailable"),
		},
	]));
	const filtered = workspaces.flatMap((workspace) => {
		if (!query || workspace.name.toLocaleLowerCase().includes(query)) return [workspace];
		const catalog = names.get(JSON.stringify([workspace.hostId, workspace.id]));
		const sessions = workspace.sessions.filter(session => !session.taskParentId && !isArchivedSession(session) && (
			session.title.toLocaleLowerCase().includes(query) ||
			(session.taskGroupId && catalog?.byId.get(session.taskGroupId)?.toLocaleLowerCase().includes(query))
		));
		return sessions.length ? [{ ...workspace, sessions }] : [];
	});
	const activeWorkspace = workspaces.find(
		(item) =>
			item.hostId === activeHostId &&
			(activeProjectId ? item.id === activeProjectId : item.sessions.some((session) => session.id === activeSessionId)),
	);
	const activeWorkspaceKey = activeWorkspace ? JSON.stringify([activeWorkspace.hostId, activeWorkspace.id]) : undefined;
	const activeSection = (activeProjectId && activeProjectId !== STANDALONE_WORKSPACE_ID) || (activeWorkspace && !standalone(activeWorkspace))
		? "projects" : "sessions";
	const navigationKey = JSON.stringify([activeHostId, activeProjectId, activeSessionId, props.activeArtifacts, props.activeQueue, props.activeGroup]);
	const [revealed, setRevealed] = useState<ReadonlySet<string>>(new Set());
	const previousNavigation = useRef(navigationKey);
	useLayoutEffect(() => {
		// Reveal only on route changes, without rewriting saved preferences.
		if (previousNavigation.current === navigationKey) return;
		previousNavigation.current = navigationKey;
		const next = new Set<string>();
		if (activeHostId) {
			next.add(`host:${activeHostId}`);
			if (activeSection === "sessions") next.add(`sessions:${activeHostId}`);
			if (activeWorkspaceKey) next.add(activeWorkspaceKey);
			if (activeProjectId) next.add(JSON.stringify([activeHostId, activeProjectId]));
		}
		setRevealed(next);
	}, [navigationKey, activeHostId, activeProjectId, activeWorkspaceKey, activeSection]);
	const lastReveal = useRef<typeof props.revealHost>(undefined);
	useLayoutEffect(() => {
		const target = props.revealHost;
		if (!target || target === lastReveal.current || target.id !== hostId || activeHostId) return;
		const row = Array.from(content.current?.querySelectorAll<HTMLElement>("[data-host-id]") ?? [])
			.find(node => node.dataset.hostId === target.id);
		if (!row) return;
		lastReveal.current = target;
		setRevealed(new Set(["host:" + target.id]));
		row.scrollIntoView({ block: "nearest" });
	}, [props.revealHost, hostId, activeHostId, hosts]);
	const isOpen = (key: string) => searching || revealed.has(key) || !collapsed.has(key);
	const renderSession = (workspace: WorkspaceSummary, session: WorkspaceSession, children?: ReactNode) => (
		<RemoteSessionRow
			key={session.id}
			session={{ ...session, hostId: workspace.hostId }}
			active={!panel && activeHostId === workspace.hostId && (!activeProjectId || workspace.id === activeProjectId) && activeSessionId === session.id}
			onOpen={() => props.onSession(workspace.id, session.id, workspace.hostId!)}
			children={children}
		/>
	);
	const renderProject = (item: RemoteHost, workspace: WorkspaceSummary) => {
		const key = JSON.stringify([item.hostId, workspace.id]);
		const expanded = isOpen(key);
		const catalog = names.get(key);
		const boardActive =
			!panel && activeHostId === item.hostId && activeProjectId === workspace.id &&
			!activeSessionId && !props.activeQueue && !props.activeArtifacts;
		return (
			<SidebarMenuItem key={key}>
				<div className="group/project relative flex items-center" data-project-drag-row="">
					<SidebarMenuButton
						aria-label={workspace.name}
						className={cn(
							NAV_ROW_HIGHLIGHT_HOST_CLASS,
							"h-8 cursor-default gap-2 rounded-lg pl-9 pr-16 text-sm font-medium text-muted-foreground",
						)}
					>
						<span className="relative z-[1] min-w-0 flex-1 truncate" data-project-label="">
							{workspace.name}
						</span>
					</SidebarMenuButton>
					<button
						type="button"
						aria-label={`Toggle ${workspace.name} on ${item.label}`}
						aria-expanded={expanded}
						className="absolute inset-y-0 left-0 z-10 flex w-9 items-center justify-center rounded-md text-muted-foreground"
						data-project-folder=""
						onClick={() => toggle(key)}
					>
						<ProjectIcon
							name={workspace.name}
							seed={workspace.path || workspace.id}
							expanded={expanded}
							className="size-icon-md group-hover/project:hidden"
						/>
						<ChevronRight
							className={cn("hidden size-icon-md group-hover/project:block", expanded && "rotate-90")}
						/>
					</button>
					<div className="absolute inset-y-0 right-1 flex items-center gap-0.5">
						<Button
							size="icon-xs"
							variant="quiet"
							className="sidebar-icon-action [&_svg]:size-icon-md"
							aria-label={`New session in ${workspace.name} on ${item.label}`}
							disabled={item.status !== "connected"}
							onClick={() => props.onNewSession(workspace.id, item.hostId)}
						>
							<Plus aria-hidden="true" />
						</Button>
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<Button
									size="icon-xs"
									variant="quiet"
									className="sidebar-icon-action [&_svg]:size-icon-md"
									aria-label={`Actions for ${workspace.name} on ${item.label}`}
								>
									<MoreVertical aria-hidden="true" />
								</Button>
							</DropdownMenuTrigger>
							<DropdownMenuContent side="right" align="start">
								<DropdownMenuItem
									disabled={item.status !== "connected"}
									onSelect={() => props.onProjectSettings(workspace.id, item.hostId)}
								>
									<Settings aria-hidden="true" />
									Project settings
								</DropdownMenuItem>
								<DropdownMenuItem disabled={item.status !== "connected"} onSelect={() => props.onMemories(item.hostId, workspace.id)}><BookOpen aria-hidden="true" />Manage memories</DropdownMenuItem>
								<DropdownMenuItem disabled={item.status !== "connected"} onSelect={() => props.onSessionArchive(workspace.id, item.hostId)}><Archive aria-hidden="true" />Archived sessions</DropdownMenuItem>
								<DropdownMenuItem disabled={item.status !== "connected"} onSelect={() => useAgentStopStore.getState().request({ scope: "project", hostId: item.hostId, projectId: workspace.id, label: workspace.name })}><Square aria-hidden="true" />Stop all project agents</DropdownMenuItem>
								<DropdownMenuItem disabled={item.status !== "connected"}
									onSelect={() => props.onArchiveProject(workspace.id, item.hostId)}>
									<Archive aria-hidden="true" />
									Archive {workspace.kind === "workspace" ? "workspace" : "project"}
								</DropdownMenuItem>
							</DropdownMenuContent>
						</DropdownMenu>
					</div>
				</div>
				{expanded && (
					<SidebarMenuSub className="mx-0 ml-4 border-0 px-0">
						<SidebarMenuSubItem>
							<button
								type="button"
								aria-label={`Board in ${workspace.name} on ${item.label}`}
								disabled={item.status !== "connected"}
								onClick={() => props.onProject(workspace.id, item.hostId)}
								aria-current={boardActive && !props.activeGroup ? "page" : undefined}
								className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS,
									"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm disabled:opacity-50",
									boardActive && !props.activeGroup ? "text-foreground" : "text-muted-foreground hover:text-foreground")}
							>
								<NavRowHighlight active={boardActive && !props.activeGroup} />
								<span className="relative z-[1] inline-flex w-5 shrink-0 justify-center"><LayoutDashboard aria-hidden="true" className="size-icon-md" /></span>
								<span className="relative z-[1]">Board</span>
							</button>
						</SidebarMenuSubItem>
						<ProjectSessions scope={key} choices={collapsed} toggle={toggle}
							names={catalog?.byId} groupFallback={catalog?.fallback}
							spend={catalog && item.status === "connected" ? id =>
								<GroupSpendLabel compact loading={catalog.costs.isLoading}
									cost={catalog.costs.isError ? undefined : catalog.costs.data?.get(id)} /> : undefined}
							activeGroup={boardActive ? props.activeGroup : undefined}
							onGroup={item.status === "connected" ? (id) => props.onProject(workspace.id, item.hostId, id) : undefined}
							queueItem={<SidebarMenuSubItem><button type="button" aria-label={`Work queue in ${workspace.name} on ${item.label}`} disabled={item.status!=="connected"} onClick={()=>props.onQueue?.(workspace.id,item.hostId)} aria-current={props.activeQueue===workspace.id&&activeHostId===item.hostId?"page":undefined} className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS,"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm disabled:opacity-50",props.activeQueue===workspace.id&&activeHostId===item.hostId?"text-foreground":"text-muted-foreground hover:text-foreground")}><NavRowHighlight active={props.activeQueue===workspace.id&&activeHostId===item.hostId}/><span className="relative z-[1] inline-flex w-5 shrink-0 justify-center"><Columns2 className="size-icon-md"/></span><span className="relative z-[1]">Work queue</span></button></SidebarMenuSubItem>} artifactsItem={<SidebarMenuSubItem><ArtifactNavRow active={props.activeArtifacts===workspace.id && activeHostId===item.hostId} onOpen={() => props.onArtifacts?.(workspace.id,item.hostId)} disabled={item.status!=="connected"} label={`Artifacts in ${workspace.name} on ${item.label}`} /></SidebarMenuSubItem>} sessions={workspace.sessions} searching={Boolean(query)}
							selectedId={workspace.hostId === activeHostId && (!activeProjectId || workspace.id === activeProjectId) ? activeSessionId : undefined}
							completedActions={<DropdownMenu>
								<DropdownMenuTrigger asChild>
									<Button size="icon-xs" variant="quiet"
										className="sidebar-icon-action shrink-0 [&_svg]:size-icon-md"
										aria-label={`Completed task actions in ${workspace.name} on ${item.label}`}>
										<MoreVertical aria-hidden="true" />
									</Button>
								</DropdownMenuTrigger>
								<DropdownMenuContent side="right" align="start">
									<DropdownMenuItem disabled={item.status !== "connected"}
										onSelect={() => props.onArchiveCompleted(workspace.id, item.hostId)}>
										<Archive aria-hidden="true" />Archive all completed tasks
									</DropdownMenuItem>
								</DropdownMenuContent>
							</DropdownMenu>}
							renderSession={(session, children) => renderSession(workspace, session, children)} />
					</SidebarMenuSub>
				)}
			</SidebarMenuItem>
		);
	};
	const toggle = (key: string) => {
		if (searching) return;
		if (revealed.has(key)) {
			setRevealed(previous => {
				const next = new Set(previous);
				next.delete(key);
				return next;
			});
			if (collapsed.has(key)) return;
		}
		setCollapsed((previous) => {
			const next = new Set(previous);
			next.has(key) ? next.delete(key) : next.add(key);
			return next;
		});
	};
	return (
		<div ref={scope} className="contents">
			<SidebarRoot
				aria-label="Navigation"
				role="complementary"
				collapsible="offcanvas"
				className={cn("sidebar-focusless border-transparent", (isMacPlatform() || isLinuxPlatform()) && "pt-toolbar")}
			>
				<SidebarHeader className="gap-1 px-2 pb-3 pt-2">
					{!isMacPlatform() && !isLinuxPlatform() && (
						<div className="mb-2 flex items-center gap-1 px-1">
							<SidebarTrigger />
							<button
								type="button"
								data-sidebar-brand=""
								className="flex min-w-0 items-center gap-1.5 text-base font-semibold"
								onClick={props.onHome}
							>
								<AOMascot className="size-5.5 shrink-0" />
								<span className="truncate">Agent Orchestrator</span>
							</button>
						</div>
					)}
					<SidebarMenu>
						<SidebarMenuItem>
							{props.notifications}
						</SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Search aria-hidden="true" />}
								label="Search"
								active={searchOpen}
								onClick={() => {
									setSearchOpen((value) => !value);
									setSearch("");
								}}
							/>
						</SidebarMenuItem>
					</SidebarMenu>
					{searchOpen && (
						<Input
							autoFocus
							aria-label="Search projects and sessions"
							placeholder="Search projects and sessions"
							value={search}
							onChange={(event) => {
								if (!searching && event.target.value.trim()) beforeSearch.current = content.current?.scrollTop;
								setSearch(event.target.value);
							}}
							onKeyDown={(event) => {
								if (event.key === "Escape") {
									setSearch("");
									setSearchOpen(false);
								}
							}}
						/>
					)}
				</SidebarHeader>
				<SidebarContent ref={content} className="scrollbar-none gap-3 px-2">
					{hosts.map((item) => {
						const hostWorkspaces = filtered.filter((workspace) => workspace.hostId === item.hostId);
						const projects = hostWorkspaces.filter((workspace) => !standalone(workspace));
						const scratchpads = hostWorkspaces.filter(standalone);
						const expanded = isOpen(`host:${item.hostId}`);
						const hasProjects = workspaces.some((workspace) => workspace.hostId === item.hostId && !standalone(workspace));
						const sessionsOpen = isOpen(`sessions:${item.hostId}`);
						const status = remoteHostStatus(item);
						return (
							<section key={item.hostId} aria-label={item.label} data-host-id={item.hostId}>
								<div className="relative flex items-center">
									<button type="button" aria-label={`Toggle ${item.label}`} aria-expanded={expanded}
										className="absolute inset-y-0 left-0 z-10 flex w-8 items-center justify-center rounded-md text-muted-foreground hover:text-foreground"
										onClick={() => toggle(`host:${item.hostId}`)}>
										<ChevronRight aria-hidden="true" className={cn("size-icon-md", expanded && "rotate-90")} />
									</button>
									<SidebarMenuButton aria-label={item.label} isActive={hostId === item.hostId}
										className="h-9 gap-2 rounded-lg pl-8 pr-9 text-sm font-semibold [&_svg]:size-icon-md"
										onClick={() => props.onSelectHost(item.hostId)}>
										<Server aria-hidden="true" />
										<span className="min-w-0 flex-1 truncate">{item.label}</span>
										<span role="img" aria-label={status} title={status} className={cn("size-1.5 shrink-0 rounded-full",
											item.status === "connected" ? "bg-status-ready" : item.status === "connecting" ? "animate-pulse bg-muted-foreground" : "bg-muted-foreground")} />
									</SidebarMenuButton>
									<div className="absolute inset-y-0 right-1 flex items-center">
										<DropdownMenu>
											<DropdownMenuTrigger asChild>
												<Button size="icon-xs" variant="quiet"
													className="sidebar-icon-action [&_svg]:size-icon-md"
													aria-label={`Host settings for ${item.label}`}>
													<MoreVertical aria-hidden="true" />
												</Button>
											</DropdownMenuTrigger>
											<DropdownMenuContent side="right" align="start" aria-label={`Settings for ${item.label}`}
												className={panel === "workflows" ? "data-[state=closed]:animate-none!" : undefined}>
												<DropdownMenuItem disabled={item.status !== "connected" || projectCreationPending} onSelect={() => props.onCreateProject(item.hostId)}>
													<Plus aria-hidden="true" />New project
												</DropdownMenuItem>
												<DropdownMenuItem onSelect={() => props.onPanel("hostSettings", item.hostId)}>
													<Settings aria-hidden="true" />Host settings
												</DropdownMenuItem>
												<DropdownMenuItem disabled={item.status !== "connected"} onSelect={() => props.onMemories(item.hostId)}><BookOpen aria-hidden="true" />Manage memories</DropdownMenuItem>
												<DropdownMenuItem onSelect={() => {
													setOpenMobile(false);
													props.onPanel("workflows", item.hostId);
												}}>
													<Workflow aria-hidden="true" />Workflows
												</DropdownMenuItem>
												<DropdownMenuItem aria-current={props.activeAutomations && activeHostId === item.hostId ? "page" : undefined}
													onSelect={() => {
														setOpenMobile(false);
														props.onAutomations(item.hostId);
													}}>
													<Zap aria-hidden="true" />Automations
													{props.activeAutomations && activeHostId === item.hostId && <Check className="ml-auto" aria-hidden="true" />}
												</DropdownMenuItem>
												<DropdownMenuItem onSelect={() => props.onPanel("archive", item.hostId)}>
													<Archive aria-hidden="true" />Archive
												</DropdownMenuItem>
											</DropdownMenuContent>
										</DropdownMenu>
									</div>
								</div>
								<div hidden={!expanded} className="ml-3 border-l border-sidebar-border pl-1">
									{item.failureReason !== "restart" && (item.status !== "connected" || props.failedHostIds.includes(item.hostId)) && (
										<Button variant="quiet" className="h-auto w-full justify-start whitespace-normal px-2.5 py-1.5 text-left text-xs text-muted-foreground"
											aria-label={`Retry ${item.label}`} disabled={item.status === "connecting"} onClick={props.onRetry}>
											{item.status === "connected" ? "Could not load projects and sessions. Retry" : `${status}${item.status === "offline" ? " · Retry" : ""}`}
										</Button>
									)}
									<section aria-label={`Sessions on ${item.label}`}>
										<div className="flex items-center pr-1">
											<button type="button" className={sectionClass} aria-expanded={sessionsOpen}
												onClick={() => toggle(`sessions:${item.hostId}`)}>
												<ChevronRight aria-hidden="true" className={cn(sessionsOpen && "rotate-90")} />Sessions
											</button>
											<Button size="icon-xs" variant="quiet" className="sidebar-icon-action shrink-0 [&_svg]:size-icon-md"
												aria-label={`New general session on ${item.label}`} disabled={item.status !== "connected"}
												onClick={() => props.onNewSession(STANDALONE_WORKSPACE_ID, item.hostId)}><Plus aria-hidden="true" /></Button>
										</div>
										<div hidden={!sessionsOpen}>
											<SidebarMenu className="pl-4">
												<SidebarMenuItem><SidebarMenuSub className="mx-0 border-0 px-0"><SidebarMenuSubItem>
													<ArtifactNavRow active={props.activeArtifacts === STANDALONE_WORKSPACE_ID && activeHostId === item.hostId}
														onOpen={() => props.onArtifacts?.(STANDALONE_WORKSPACE_ID, item.hostId)} disabled={item.status !== "connected"} label={`Standalone artifacts on ${item.label}`} />
												</SidebarMenuSubItem></SidebarMenuSub></SidebarMenuItem>
												{scratchpads.map((workspace) => <SidebarMenuItem key={workspace.id}>
													<SidebarMenuSub className="mx-0 border-0 px-0"><ProjectSessions scope={JSON.stringify([item.hostId, workspace.id])} choices={collapsed} toggle={toggle}
                                                        sessions={workspace.sessions} searching={Boolean(query)}
                                                        selectedId={workspace.hostId === activeHostId && (!activeProjectId || workspace.id === activeProjectId) ? activeSessionId : undefined}
                                                        renderSession={(session, children) => renderSession(workspace, session, children)}
                                                    /></SidebarMenuSub>
												</SidebarMenuItem>)}
											</SidebarMenu>
										</div>
									</section>
									<SidebarMenu className="gap-0.5">
										{projects.map((workspace) => renderProject(item, workspace))}
										{!hasProjects && <SidebarMenuItem>
											<SidebarMenuButton className={sectionClass} aria-label={`Add project on ${item.label}`}
												disabled={item.status !== "connected" || projectCreationPending} onClick={() => props.onCreateProject(item.hostId)}>
												<Plus aria-hidden="true" />Add project
											</SidebarMenuButton>
										</SidebarMenuItem>}
										{query && hasProjects && projects.length === 0 && <li className="px-2.5 py-2 text-xs text-passive">
											No matching projects or sessions
										</li>}
									</SidebarMenu>
								</div>
							</section>
						);
					})}
					{props.error && (
						<p role="alert" className="px-2.5 text-xs text-destructive">
							{props.error}
						</p>
					)}
				</SidebarContent>
				<SidebarFooter className="gap-0.5 px-2 pb-3 pt-2">
					<SidebarMenu className="gap-0.5">
						<SidebarMenuItem>
							<SidebarTopNavRow
									icon={<Settings aria-hidden="true" />}
									label="Settings"
									active={props.settingsOpen}
									onClick={props.onSettings}
							/>
						</SidebarMenuItem>
					</SidebarMenu>
				</SidebarFooter>
				<ResizeHandle
					side="right"
					onPointerDown={resize.onPointerDown}
					onDoubleClick={resize.onDoubleClick}
					className="group-data-[state=collapsed]:hidden"
				/>
			</SidebarRoot>
		</div>
	);
}

function RemoteSessionRow({
	session,
	active,
	onOpen,
	children,
}: {
	children?: ReactNode;
	session: WorkspaceSession;
	active: boolean;
	onOpen: () => void;
}) {
	const markRead = useSessionReadStore((state) => state.markRead);
	const row = useRef<HTMLButtonElement>(null);
	// Follow a deliberate selection or move, without jumping during ordinary
	// activity updates while someone is reading a different part of the list.
	useLayoutEffect(() => {
		if (active) row.current?.scrollIntoView?.({ block: "nearest" });
	}, [active, session.taskGroupId, session.taskLifecycle]);
	const indicator = session.hasActiveTaskAgent ? "working" : getSessionRowIndicator(session);
	const dot = getSessionStatusDotView(session);
	const orchestrator = session.kind === "orchestrator";
	useEffect(() => {
		const updated = Date.parse(session.updatedAt);
		if (active && Number.isFinite(updated)) markRead(sessionReadKey(session), updated);
	}, [session, active, markRead]);
	return (
		<SidebarMenuSubItem>
			<ContextMenu>
			<ContextMenuTrigger asChild>
			<button
				type="button"
				ref={row}
				aria-label={session.title}
                title={session.title}
                aria-description={orchestrator ? undefined : `Task type: ${taskTypeLabels[session.taskType ?? "implementation"]}`}
                aria-current={active ? "page" : undefined}
				onClick={onOpen}
				className={cn(
					NAV_ROW_HIGHLIGHT_HOST_CLASS,
					"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm",
					active || indicator === "attention" ? "text-foreground" : "text-muted-foreground hover:text-foreground",
				)}
			>
				<NavRowHighlight active={active} />
				{orchestrator ? (
					<span className="relative z-[1] inline-flex w-5 shrink-0 items-center justify-center" data-orchestrator-icon>
						<AOMascot className="size-4" />
					</span>
				) : (
					<span aria-hidden="true" title={session.displayStatus ?? getSessionStatusView(session.status).label}
						className="relative z-[1] inline-flex w-5 shrink-0 items-center justify-center">
						{indicator === "working" ? (
							<LoaderCircle data-session-status={session.status} data-session-spinner=""
								className="size-3 animate-spin text-muted-foreground motion-reduce:animate-none" />
						) : (
							<span data-session-status={session.status} className={cn("size-2 rounded-full", dot.className)} />
						)}
					</span>
				)}
				<span
					className={cn(
						"relative z-[1] min-w-0 flex-1 truncate",
						indicator === "working" && !active && "chat-working-shimmer",
					)}
				>
					{session.title}
				</span>
				{!orchestrator ? <TaskTypeBadge type={session.taskType} compact /> : null}
				{orchestrator && indicator && <SessionStatusDot session={session} indicator={indicator} />}
			</button>
			</ContextMenuTrigger>
			<ContextMenuContent><SessionContextMenuItems session={session} /></ContextMenuContent>
			</ContextMenu>
			{children}
		</SidebarMenuSubItem>
	);
}

function ArtifactNavRow({ active, disabled, label, onOpen }: { active: boolean; disabled: boolean; label: string; onOpen: () => void }) {
 return <button type="button" aria-label={label} aria-current={active ? "page" : undefined} disabled={disabled} onClick={onOpen}
  className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS,"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm disabled:opacity-50",active ? "text-foreground" : "text-muted-foreground hover:text-foreground")}>
  <NavRowHighlight active={active}/><span className="relative z-[1] inline-flex w-5 shrink-0 items-center justify-center"><Package aria-hidden="true" className="size-icon-md"/></span><span className="relative z-[1] truncate">Artifacts</span>
 </button>;
}
