import { Package } from "../../renderer/components/app-icons";
import { ProjectSessions } from "./project-sessions";
import { useEffect, useRef, useState, type ReactNode } from "react";
import {
	Bot,
	Archive,
	Columns2,
	ChevronDown,
	ChevronRight,
	MoreVertical,
	Paintbrush,
	Plus,
	Search,
	Server,
	Settings,
	Square,
} from "../../renderer/components/app-icons";
import { AOMascot } from "../../renderer/components/AOMascot";
import { NavRowHighlight, NAV_ROW_HIGHLIGHT_HOST_CLASS } from "../../renderer/components/NavRowHighlight";
import { ProjectIcon } from "../../renderer/components/ProjectIcon";
import { RemoteHostsSection } from "../../renderer/components/RemoteHostsSection";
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
} from "../../renderer/components/ui/sidebar";
import type { RemoteHost } from "../../renderer/hooks/useRemoteHosts";
import { useResizable } from "../../renderer/hooks/useResizable";
import { isLinuxPlatform, isMacPlatform } from "../../renderer/lib/platform";
import { getSessionRowIndicator } from "../../renderer/lib/session-presentation";
import { cn } from "../../renderer/lib/utils";
import { sessionReadKey, useSessionReadStore } from "../../renderer/stores/session-read-store";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";
import { STANDALONE_WORKSPACE_ID, type WorkspaceSession, type WorkspaceSummary } from "../../renderer/types/workspace";

export type ThinPanel = "hosts" | "harnesses" | "defaults" | "sessionDefaults" | "archive" | "appearance";
type Props = {
	hosts: RemoteHost[];
	workspaces: WorkspaceSummary[];
	failedHostIds: string[];
	hostId?: string;
	activeHostId?: string;
	activeProjectId?: string;
	activeSessionId?: string;
	panel: ThinPanel | null;
	error: string;
	onHome: () => void;
	onSelectHost: (hostId: string) => void;
	onPanel: (panel: ThinPanel) => void;
	onProject: (projectId: string, hostId: string) => void;
	activeQueue?: string;
	onQueue?: (projectId: string, hostId: string) => void;
	activeArtifacts?: string;
	onArtifacts?: (projectId: string, hostId: string) => void;
	onSession: (projectId: string, sessionId: string, hostId: string) => void;
	onNewSession: (projectId?: string, hostId?: string) => void;
	onProjectSettings: (projectId: string, hostId: string) => void;
	onArchiveProject: (projectId: string, hostId: string) => void;
	onSessionArchive: (projectId: string, hostId: string) => void;
	onRetry: () => void;
	createProjectAction: ReactNode;
};

const sectionClass =
	"flex h-8 w-full min-w-0 items-center gap-2 rounded-md px-2.5 text-sm font-medium text-muted-foreground [&_svg]:size-icon-md [&_svg]:shrink-0";
const standalone = (workspace: WorkspaceSummary) =>
	workspace.id === STANDALONE_WORKSPACE_ID || workspace.kind === "standalone";

/** Reuse upstream presentation; every action is supplied by the remote-only shell. */
export function ThinSidebar(props: Props) {
	const { hosts, hostId, activeHostId, activeProjectId, activeSessionId, panel } = props;
	const host = hosts.find((item) => item.hostId === hostId);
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
	const [projectsOpen, setProjectsOpen] = useState(true);
	const [sessionsOpen, setSessionsOpen] = useState(true);
	const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
	const [searchOpen, setSearchOpen] = useState(false);
	const [search, setSearch] = useState("");
	const query = search.trim().toLocaleLowerCase();
	// Never let an unscoped workspace become a local navigation target.
	const workspaces = props.workspaces.filter(
		(workspace) =>
			workspace.hostId &&
			hosts.some((item) => item.hostId === workspace.hostId && item.failureReason !== "unauthorized"),
	);
	const filtered = workspaces.flatMap((workspace) => {
		if (!query || workspace.name.toLocaleLowerCase().includes(query)) return [workspace];
		const sessions = workspace.sessions.filter((session) => session.title.toLocaleLowerCase().includes(query));
		return sessions.length ? [{ ...workspace, sessions }] : [];
	});
	const projects = filtered.filter((workspace) => !standalone(workspace));
	const scratchpads = filtered.filter(standalone);
	useEffect(() => {
		const workspace = workspaces.find(
			(item) =>
				item.hostId === activeHostId &&
				(item.id === activeProjectId || item.sessions.some((session) => session.id === activeSessionId)),
		);
		if (!workspace) return;
		setCollapsed((previous) => {
			const next = new Set(previous);
			next.delete(`${workspace.hostId}:${workspace.id}`);
			return next;
		});
	}, [activeHostId, activeProjectId, activeSessionId]);
	const renderSession = (workspace: WorkspaceSummary, session: WorkspaceSession) => (
		<RemoteSessionRow
			key={session.id}
			session={session}
			active={!panel && activeHostId === workspace.hostId && activeSessionId === session.id}
			onOpen={() => props.onSession(workspace.id, session.id, workspace.hostId!)}
		/>
	);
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
								className="flex items-center gap-1.5 text-base font-semibold"
								onClick={props.onHome}
							>
								<AOMascot className="size-5.5" />
								Orchestrator
							</button>
						</div>
					)}
					<SidebarMenu>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Plus aria-hidden="true" />}
								label="New session"
								disabled={host?.status !== "connected"}
								onClick={() => props.onNewSession(STANDALONE_WORKSPACE_ID, hostId)}
							/>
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
							onChange={(event) => setSearch(event.target.value)}
							onKeyDown={(event) => {
								if (event.key === "Escape") {
									setSearch("");
									setSearchOpen(false);
								}
							}}
						/>
					)}
				</SidebarHeader>
				<SidebarContent className="scrollbar-none gap-3 px-2">
					{hosts.length > 0 && (
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<SidebarMenuButton
									aria-label="Choose remote host"
									className="h-8 gap-2 rounded-lg px-2.5 text-sm text-muted-foreground [&_svg]:size-icon-md"
								>
									<Server aria-hidden="true" />
									<span className="min-w-0 flex-1 truncate">{host?.label ?? "Choose host"}</span>
									<span
										aria-label={host?.status}
										className={cn(
											"size-1.5 shrink-0 rounded-full",
											host?.status === "connected" ? "bg-status-ready" : "bg-muted-foreground",
										)}
									/>
									<ChevronDown aria-hidden="true" />
								</SidebarMenuButton>
							</DropdownMenuTrigger>
							<DropdownMenuContent align="start" className="min-w-52">
								{hosts.map((item) => (
									<DropdownMenuItem key={item.hostId} onSelect={() => props.onSelectHost(item.hostId)}>
										{item.label}
										<span className="ml-auto text-xs text-muted-foreground">{item.status}</span>
									</DropdownMenuItem>
								))}
							</DropdownMenuContent>
						</DropdownMenu>
					)}
					{(host || scratchpads.length > 0) && (
						<section aria-label="Sessions">
							<div className="flex items-center pr-1">
							<button
								type="button"
								className={sectionClass}
								aria-expanded={sessionsOpen}
								onClick={() => setSessionsOpen(!sessionsOpen)}
							>
								<ChevronRight className={cn(sessionsOpen && "rotate-90")} />
								Sessions
							</button>
							<Button
								size="icon-xs" variant="quiet"
								className="sidebar-icon-action shrink-0 [&_svg]:size-icon-md"
								aria-label={`New general session on ${host?.label ?? "selected host"}`}
								disabled={!host || host.status !== "connected"}
								onClick={() => { if (host) props.onNewSession(STANDALONE_WORKSPACE_ID, host.hostId); }}
							><Plus aria-hidden="true" /></Button>
							</div>
							{sessionsOpen && (
								<SidebarMenu>
									{host && <SidebarMenuItem><SidebarMenuSub className="mx-0 border-0 px-0"><SidebarMenuSubItem><ArtifactNavRow active={props.activeArtifacts===STANDALONE_WORKSPACE_ID && activeHostId===host.hostId} onOpen={() => props.onArtifacts?.(STANDALONE_WORKSPACE_ID,host.hostId)} disabled={host.status!=="connected"} label={`Standalone artifacts on ${host.label}`} /></SidebarMenuSubItem></SidebarMenuSub></SidebarMenuItem>}
									{scratchpads.map((workspace) => (
										<SidebarMenuItem key={`${workspace.hostId}:${workspace.id}`}>
											<SidebarMenuSub className="mx-0 border-0 px-0">
												{workspace.sessions
													.filter((session) => !session.isTerminated)
													.map((session) => renderSession(workspace, session))}
											</SidebarMenuSub>
										</SidebarMenuItem>
									))}
								</SidebarMenu>
							)}
						</section>
					)}
					<section aria-label="Projects" className="min-h-0">
						<div className="flex items-center pr-1">
							<button
								type="button"
								className={sectionClass}
								aria-expanded={projectsOpen}
								onClick={() => setProjectsOpen(!projectsOpen)}
							>
								<ChevronRight className={cn(projectsOpen && "rotate-90")} />
								Projects
							</button>
							{props.createProjectAction}
						</div>
						{projectsOpen && (
							<SidebarMenu className="gap-0.5">
								<RemoteHostsSection
									hosts={hosts}
									workspaces={projects}
									failedHostIds={props.failedHostIds}
									onRetry={props.onRetry}
									renderProject={(item, workspace) => {
										const key = `${item.hostId}:${workspace.id}`;
										const expanded = query ? true : !collapsed.has(key);
										const active =
											!panel && activeHostId === item.hostId && activeProjectId === workspace.id && !activeSessionId;
										return (
											<SidebarMenuItem key={key}>
												<div className="group/project relative flex items-center" data-project-drag-row="">
													<SidebarMenuButton
														aria-label={workspace.name}
														aria-current={active ? "page" : undefined}
														isActive={active}
														className={cn(
															NAV_ROW_HIGHLIGHT_HOST_CLASS,
															"h-8 gap-2 rounded-lg pl-9 pr-16 text-sm font-medium text-muted-foreground hover:text-foreground",
														)}
														onClick={() => props.onProject(workspace.id, item.hostId)}
													>
														<NavRowHighlight active={active} />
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
														onClick={() =>
															setCollapsed((previous) => {
																const next = new Set(previous);
																next.has(key) ? next.delete(key) : next.add(key);
																return next;
															})
														}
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
												{hosts.length > 1 && <p className="truncate pl-9 text-2xs text-passive">{item.label}</p>}
												{expanded && (
													<SidebarMenuSub className="mx-0 ml-4 border-0 px-0">
														<ProjectSessions queueItem={<SidebarMenuSubItem><button type="button" aria-label={`Work queue in ${workspace.name} on ${item.label}`} disabled={item.status!=="connected"} onClick={()=>props.onQueue?.(workspace.id,item.hostId)} aria-current={props.activeQueue===workspace.id&&activeHostId===item.hostId?"page":undefined} className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS,"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm disabled:opacity-50",props.activeQueue===workspace.id&&activeHostId===item.hostId?"text-foreground":"text-muted-foreground hover:text-foreground")}><NavRowHighlight active={props.activeQueue===workspace.id&&activeHostId===item.hostId}/><span className="relative z-[1] inline-flex w-5 shrink-0 justify-center"><Columns2 className="size-icon-md"/></span><span className="relative z-[1]">Work queue</span></button></SidebarMenuSubItem>} artifactsItem={<SidebarMenuSubItem><ArtifactNavRow active={props.activeArtifacts===workspace.id && activeHostId===item.hostId} onOpen={() => props.onArtifacts?.(workspace.id,item.hostId)} disabled={item.status!=="connected"} label={`Artifacts in ${workspace.name} on ${item.label}`} /></SidebarMenuSubItem>} sessions={workspace.sessions} searching={Boolean(query)}
															selectedId={workspace.hostId === activeHostId ? activeSessionId : undefined}
															renderSession={(session) => renderSession(workspace, session)} />
													</SidebarMenuSub>
												)}
											</SidebarMenuItem>
										);
									}}
								/>
								{projects.length === 0 && (
									<li className="px-2.5 py-2 text-xs text-passive">
										{query ? "No matching projects or sessions" : "Your remote projects appear here"}
									</li>
								)}
							</SidebarMenu>
						)}
					</section>
					{props.error && (
						<p role="alert" className="px-2.5 text-xs text-destructive">
							{props.error}
						</p>
					)}
				</SidebarContent>
				<SidebarFooter className="gap-0.5 px-2 pb-3 pt-2">
					<SidebarMenu className="gap-0.5">
						<SidebarMenuItem><SidebarTopNavRow icon={<Archive aria-hidden="true" />} label="Archive" active={panel === "archive"} onClick={() => props.onPanel("archive")} /></SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Server aria-hidden="true" />}
								label="Remote hosts"
								active={panel === "hosts"}
								onClick={() => props.onPanel("hosts")}
							/>
						</SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Bot aria-hidden="true" />}
								label="Harnesses"
								active={panel === "harnesses"}
								onClick={() => props.onPanel("harnesses")}
							/>
						</SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Settings aria-hidden="true" />}
								label="Project defaults"
								active={panel === "defaults"}
								onClick={() => props.onPanel("defaults")}
							/>
						</SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow icon={<Settings aria-hidden="true" />} label="Session defaults"
								active={panel === "sessionDefaults"} onClick={() => props.onPanel("sessionDefaults")} />
						</SidebarMenuItem>
						<SidebarMenuItem>
							<SidebarTopNavRow
								icon={<Paintbrush aria-hidden="true" />}
								label="Appearance"
								active={panel === "appearance"}
								onClick={() => props.onPanel("appearance")}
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
}: {
	session: WorkspaceSession;
	active: boolean;
	onOpen: () => void;
}) {
	const markRead = useSessionReadStore((state) => state.markRead);
	const indicator = getSessionRowIndicator(session);
	const orchestrator = session.kind === "orchestrator";
	useEffect(() => {
		const updated = Date.parse(session.updatedAt);
		if (active && Number.isFinite(updated)) markRead(sessionReadKey(session), updated);
	}, [session, active, markRead]);
	return (
		<SidebarMenuSubItem>
			<button
				type="button"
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
				) : <SessionStatusDot session={session} indicator={indicator} />}
				<span
					className={cn(
						"relative z-[1] min-w-0 flex-1 truncate",
						indicator === "working" && !active && "chat-working-shimmer",
					)}
				>
					{session.title}
				</span>
				{orchestrator && indicator && <SessionStatusDot session={session} indicator={indicator} />}
			</button>
		</SidebarMenuSubItem>
	);
}

function ArtifactNavRow({ active, disabled, label, onOpen }: { active: boolean; disabled: boolean; label: string; onOpen: () => void }) {
 return <button type="button" aria-label={label} aria-current={active ? "page" : undefined} disabled={disabled} onClick={onOpen}
  className={cn(NAV_ROW_HIGHLIGHT_HOST_CLASS,"flex h-8 w-full items-center gap-1.5 rounded-lg px-1.5 text-left text-sm disabled:opacity-50",active ? "text-foreground" : "text-muted-foreground hover:text-foreground")}>
  <NavRowHighlight active={active}/><span className="relative z-[1] inline-flex w-5 shrink-0 items-center justify-center"><Package aria-hidden="true" className="size-icon-md"/></span><span className="relative z-[1] truncate">Artifacts</span>
 </button>;
}
