import { disconnected, linearBaseline, linearCoverage, linearPollStatus, linearSource, linearTitle } from "../../../../packages/product-ui/src/linear-source";
import { useLinearPicker } from "../../../../packages/product-ui/src/LinearPicker";
import { connectedHost } from "../../renderer/lib/host-clients";
import { workflowLabel } from "../../../../packages/product-ui/src/WorkflowPicker";
import { EventSources } from "../../../../packages/product-ui/src/EventSources";
import { healthLabel, openingFor, workflowSource } from "../../../../packages/product-ui/src/workflow-source";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { Checks } from "./AutomationChecks";
import { EventCard, SavedEventTest, PollStatus } from "./AutomationEvents";
import { subscription, supportedSource, eventTrigger, timerTrigger } from "./automation-events";
import { conversationIssue, supportsContext } from "../../../../packages/product-ui/src/schedule-conversation";
import { ProposalNavigation } from "./AutomationReceipts";
import { ScheduleContext } from "../../../../packages/product-ui/src/ScheduleContext";
import { pinLabel, saveFailed, supportsFile } from "../../../../packages/product-ui/src/schedule-file";
import { AutomationFile } from "./AutomationFile";
import { projectChoices, workspaceIssue } from "../../../../packages/product-ui/src/schedule-workspace";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { useQueries } from "@tanstack/react-query";
import { useRouterState } from "@tanstack/react-router";
import { useContext, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react";
import {
	AlertTriangle, ArrowLeft, Bot, CalendarClock, ChevronDown, ChevronRight, CircleAlert, Clock, History,
	Pause, Pencil, Plus, Search, Zap,
} from "../../renderer/components/app-icons";
import { noDragStyle, PageTopbar, PageTopbarTitle } from "../../renderer/components/PageTopbar";
import { formatDuration } from "../../renderer/components/SessionMemoryPanel";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { Input } from "../../renderer/components/ui/input";
import { Pressable } from "../../renderer/components/ui/pressable";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../renderer/components/ui/tabs";
import { agentLabel } from "../../renderer/lib/agent-options";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import { remoteHostStatus, type RemoteHost } from "../../renderer/lib/remote-hosts";
import { useShell } from "../../renderer/lib/shell-context";
import { cn } from "../../renderer/lib/utils";
import { useUiStore } from "../../renderer/stores/ui-store";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import {
	checkEventSource, discoverLinear, ConversationError, MissingAutomation, runDetailOptions, terminal, UnsupportedRead, useAutomation, useAutomationCapabilities, useAutomationPreview, useAutomationRejected, useConversationSource, useAutomationRuns, useAutomations, useEventSources, type Automation, type Capabilities, type HistoryRun, type RunDetail, type Run,
} from "./automation-queries";
import { canToggle, editable, previewInput, startEditing, supported, type Editing } from "./automation-draft";
import { AutomationControls } from "./AutomationControls";
import { AutomationEditor } from "./AutomationEditor";
import { useAutomationAgent } from "./useAutomationAgent";
import { AgentSummary, modelSummary } from "./AutomationAgent";
import { Upcoming, WeekStrip } from "./AutomationSchedule";
import { launchFailed, LinkedSession, outcome, RunButton, RunRecord } from "./AutomationRun";
import { Versions } from "./AutomationVersions";
import { RemoteHomeContext } from "./RemoteHome";
import { emptyClass, eventFilters, eventSummary, Filters, Loading, ReadError, rowClass, schedule, time, timestamp } from "./AutomationShared";

const status = (item: Automation) => item.archivedAt ? "Archived" : item.enabled ? "Active" : "Paused";
const result = (run: Run) => run.held ? "Held" : run.status === "completed" ? "Completed · Session ended"
	: run.status.slice(0, 1).toUpperCase() + run.status.slice(1);

type View = {
	section?: "Archive" | "All runs" | "Event sources";
	feedFilter?: string;
	search: string;
	projectId?: string;
	filter: "All" | "Active" | "Paused";
	id?: string;
	tab: string;
	pages: number;
	runs: "All" | "Completed" | "Failed" | "Succeeded" | "Cancelled" | "Skipped";
};
type RunTarget = Pick<Run, "id" | "scheduledFor"> & { offset?: number };
type Position = { top: number; check?: number; focus?: string; run?: RunTarget };
type Snapshot = { edit?: Editing; view: View; list: Position; detail: Position; rail: number };

// One lightweight snapshot per browser history slot. Verify the entry key
// because a new navigation can reuse an index after Back.
export type AutomationViews = Map<number, { key: string; snapshot: Snapshot }>;

export function AutomationLibrary({ hostId, views }: { hostId: string; views: AutomationViews }) {
	const { remoteHosts, retryRemoteHosts } = useShell();
	const host = remoteHosts?.find(h => h.hostId === hostId);
	const home = useContext(RemoteHomeContext);
	const rejected = useAutomationRejected(host);
	const entry = useRouterState({ select: state => state.location.state });
	if (!host || !home) return <p role="status" className="p-6">Host unavailable.</p>;
	if (rejected) {
		return <ReadError error={new Error("Password rejected. Pair this device again to view automations.")} retry={() => retryRemoteHosts?.()} />;
	}
	if (host.failureReason === "incompatible") {
		return <ReadError error={new UnsupportedRead("This host is incompatible. Reconnect after updating the daemon.")} retry={() => retryRemoteHosts?.()} />;
	}
	const projects = new Map(home.workspaces.filter(w => w.hostId === hostId).map(w => [w.id, w.name]));
	const key = JSON.stringify(["chat", hostId, host.url, entry.__TSR_key]);
	const saved = views.get(entry.__TSR_index);
	return <ProposalNavigation host={host} key={key}><Library host={host} initial={saved?.key === key ? saved.snapshot : undefined}
		save={snapshot => views.set(entry.__TSR_index, { key, snapshot })}
		project={item => item.target === "standalone" ? "No repository" : projects.get(item.projectId) ?? item.projectId} reconnect={retryRemoteHosts}
		openSession={home.onSession} /></ProposalNavigation>;
}

type LibraryProps = {
	host: RemoteHost;
	initial?: Snapshot;
	save: (snapshot: Snapshot) => void;
	project: (item: Automation) => string;
	reconnect?: () => void;
	openSession: (projectId: string, sessionId: string, hostId: string) => void;
};

function Library({ host, initial: saved, save, project, reconnect, openSession }: LibraryProps) {
	const [edit, setEdit] = useState(saved?.edit);
	const editing = !!edit && !edit.toggle;
	const [view, setView] = useState<View>(saved?.view ?? { search: "", filter: "All", tab: "Overview", runs: "All", pages: 1 });
	const query = useAutomations(host, view.section === "Archive");
	const sourcesView = view.section === "Event sources";
	const listed = query.data?.find(item => item.id === view.id);
	const direct = useAutomation(host, view.id ?? "", !!view.id && !listed);
	const active = direct.data && (!listed || direct.data.revision > listed.revision) ? direct.data : listed;
	const projectId = edit ? edit.draft.projectId : active?.target === "worktree" ? active.projectId : undefined;
	const capabilities = useAutomationCapabilities(host, projectId || undefined);
	const caps = capabilities.data;
	const sources = useEventSources(host, !!caps && !!query.data && !editing);
	const canWrite = host.status === "connected" && supported(caps) && !capabilities.error && !query.error && !!query.data;
	const newButton = useRef<HTMLButtonElement>(null);
	const restore = useRef<"new" | "edit" | undefined>(undefined);
	const railTop = useRef(saved?.rail ?? 0);
	const [waitingForRuns, setWaitingForRuns] = useState(!!saved?.view.id && (saved.view.tab === "Runs" || saved.view.tab === "Checks" || !!saved.detail.run));

	const list = useRef<Position>({ top: 0, ...saved?.list });
	const detail = useRef<Position>({ top: 0, ...saved?.detail });
	const pane = useRef<HTMLDivElement>(null);
	const rail = useRef<HTMLElement>(null);
	const search = useRef<HTMLInputElement>(null);
	const back = useRef<HTMLButtonElement>(null);
	const update = (patch: Partial<View>) => {
		setWaitingForRuns(false);
		setView(current => ({ ...current, ...patch }));
	};
	const [selectedRun, setSelectedRun] = useState<HistoryRun>();
	const inspect = (run: HistoryRun) => {
		const root = pane.current;
		const row = Array.from(root?.querySelectorAll<HTMLElement>("[data-row]") ?? [])
			.find(node => node.dataset.row === "run-" + run.id);
		const offset = root && row ? row.getBoundingClientRect().top - root.getBoundingClientRect().top : undefined;
		detail.current = { top: root?.scrollTop ?? 0, check: Number(row?.dataset.check) || undefined, run: { id: run.id, scheduledFor: run.scheduledFor, offset } };
		setSelectedRun(run);
	};
	const leave = () => {
		if (!view.id) return update({ section: undefined });
		if (!selectedRun || view.section === "All runs" && view.tab !== "Checks") {
			setSelectedRun(undefined);
			return update({ id: undefined });
		}
		setSelectedRun(undefined);
		setWaitingForRuns(true);
	};
	useBackNavigation(!!(view.id || view.section) && !edit, leave);
	const select = (id: string, fromRail: boolean) => {
		if (id === view.id) return;
		setSelectedRun(undefined);
		if (!view.id) list.current = { top: pane.current?.scrollTop ?? 0, focus: (fromRail ? "rail-" : "list-") + id };
		detail.current = { top: 0 };
		update({ id, tab: "Overview", runs: "All", pages: 1 });
	};
	const linked = (item: Automation, run: Run) => {
		if (!run.sessionId) return;
		if (detail.current.run?.id !== run.id) detail.current.run = { id: run.id, scheduledFor: run.scheduledFor };
		openSession(item.projectId || STANDALONE_WORKSPACE_ID, run.sessionId, host.hostId);
	};
	const remember = useEffectEvent(() => {
		const position = view.id ? detail.current : list.current;
		if (!selectedRun) position.top = pane.current?.scrollTop ?? position.top;
		save({ view, edit, list: list.current, detail: detail.current, rail: rail.current?.scrollTop ?? railTop.current });
	});
	useLayoutEffect(() => () => remember(), []);
	const waitingForList = !!saved && query.isPending && host.status === "connected";
	useLayoutEffect(() => {
		if (!waitingForList && rail.current) rail.current.scrollTop = railTop.current;
	}, [editing, waitingForList]);
	useLayoutEffect(() => {
		if (editing || waitingForList || waitingForRuns) return;
		if (selectedRun) {
			if (pane.current) pane.current.scrollTop = 0;
			pane.current?.querySelector<HTMLButtonElement>("[data-run-back]")?.focus();
			return;
		}
		const position = view.id ? detail.current : list.current;
		if (pane.current) pane.current.scrollTop = position.top;
		const frame = requestAnimationFrame(() => {
			const root = position.focus?.startsWith("rail-") ? rail.current : pane.current;
			const focus = position.run ? "run-" + position.run.id : position.focus;
			const row = focus && Array.from(root?.querySelectorAll<HTMLElement>("[data-row]") ?? [])
				.find(node => node.dataset.row === focus);
			const trigger = restore.current === "new" ? newButton.current
				: restore.current === "edit" ? pane.current?.querySelector<HTMLButtonElement>("[data-edit]") : undefined;
			restore.current = undefined;
			const disclosure = row && row.closest("details");
			if (disclosure) disclosure.open = true;
			((!trigger?.disabled && trigger) || row || (view.id || sourcesView ? back.current : search.current))?.focus({ preventScroll: true });
			if (!trigger && row && (position.run || position.focus?.startsWith("task-"))) {
				if (root && position.run?.offset !== undefined) {
					root.scrollTop += row.getBoundingClientRect().top - root.getBoundingClientRect().top - position.run.offset;
				}
				row.scrollIntoView({ block: "nearest" });
			}
		});
		return () => cancelAnimationFrame(frame);
	}, [editing, view.id, view.section, waitingForList, waitingForRuns, selectedRun]);

	const openEditor = (item?: Automation, toggle = false) => {
		if (!canWrite || !caps) return;
		const position = view.id ? detail.current : list.current;
		if (!toggle || !item?.enabled) void capabilities.refetch();
		if (!selectedRun) position.top = pane.current?.scrollTop ?? 0;
		railTop.current = rail.current?.scrollTop ?? 0;
		setEdit(startEditing(caps, item, toggle, view.projectId ?? ""));
	};
	const recheckCapabilities = async () => (await capabilities.refetch({ throwOnError: true })).data;
	const editor = edit && <AutomationEditor host={host} checkingCapabilities={capabilities.isFetching} caps={canWrite ? caps : undefined} reconnect={reconnect} edit={edit} setEdit={setEdit}
		recheckCapabilities={recheckCapabilities}
		refresh={() => { void capabilities.refetch(); void query.refetch(); }}
		close={item => {
			setEdit(undefined);
			if (edit.toggle) return;
			restore.current = edit.base ? "edit" : "new";
			if (item && view.projectId !== undefined && view.projectId !== item.projectId) update({ projectId: undefined });
			if (item && view.tab === "Checks" && !eventTrigger(item.trigger)) update({ tab: "Overview" });
			if (item && item.id !== view.id) {
				setSelectedRun(undefined);
				detail.current = { top: 0 };
				restore.current = undefined;
				update({ section: undefined, id: item.id, tab: "Overview", runs: "All", pages: 1 });
			}
		}} />;
	if (editing) return editor;
	const term = view.search.trim().toLocaleLowerCase();
	const connected = host.status === "connected";
	const unsupported = connected && query.error instanceof UnsupportedRead;
	const rows = unsupported ? [] : (query.data ?? []).filter(item => (view.projectId === undefined || item.projectId === view.projectId) && (view.filter === "All" || status(item) === view.filter) &&
		[item.displayName, item.projectId, project(item)].some(text => text.toLocaleLowerCase().includes(term)));
	const selected = active;
	const controls = caps?.runControls === true && caps.runDetail;
	const sections: ("Automations" | NonNullable<View["section"]>)[] = ["Automations"];
	if (controls) sections.push("All runs", "Archive");
	if (sources.data || sourcesView) sections.push("Event sources");
	const section = (section?: View["section"]) => {
		setSelectedRun(undefined);
		list.current = { top: 0 };
		update({ section, id: undefined, search: "", filter: "All", projectId: undefined });
	};
	return <>
		<PageTopbar lead={<>
			{(view.id || view.section) && <Button ref={back} style={noDragStyle} variant="quiet" size="icon-sm" aria-label={selectedRun ? "Close run inspector" : "Back to automations"} onClick={leave}><ArrowLeft /></Button>}
			<PageTopbarTitle icon={<Zap className="size-4" />}>Automations</PageTopbarTitle>
			<span className="truncate text-xs text-muted-foreground">/ {host.label}</span>
		</>} actions={<Button ref={newButton} disabled={!canWrite || !caps?.agents?.length}
			onClick={() => openEditor()}><Plus />New automation</Button>} />
		{editor}
		<div className="@container flex min-h-0 flex-1 text-sm">
			<div className="flex min-h-0 w-full flex-col @2xl:flex-row">
				<div className={cn("flex min-h-0 shrink-0 flex-col border-b bg-sidebar p-3 @2xl:w-56 @2xl:border-r @2xl:border-b-0",
					view.id && "@max-2xl:hidden")}>
					{sections.length > 1 && <div className="mb-2 flex flex-wrap gap-1">
						{sections.map(name => <Button key={name} variant="quiet" aria-label={name === "Archive" ? "Archived automations" : undefined}
							aria-pressed={name === (view.section ?? "Automations")} onClick={() => section(name === "Automations" ? undefined : name)}>{name}</Button>)}
					</div>}
					{!sourcesView && view.section !== "All runs" && <><label className="relative">
						<Search className="absolute top-2 left-2 size-4 text-muted-foreground" />
						<Input ref={search} type="search" className="pl-8" placeholder="Find automations" aria-label="Find automations by name or project"
							value={view.search} onChange={e => update({ search: e.target.value })} />
					</label>
					{(!!projectChoices(caps).length || view.projectId !== undefined) && <SettingsOptionMenu aria-label="Filter by workspace" value={view.projectId ?? "*"}
						triggerClassName="mt-2 w-full justify-between" onChange={value => {
							setSelectedRun(undefined);
							update({ projectId: value === "*" ? undefined : value, id: undefined });
						}}
						options={[{ value: "*", label: "All workspaces" }, ...(caps?.standalone ? [{ value: "", label: "No repository" }] : []), ...projectChoices(caps)]} />}
					<nav ref={rail} aria-label="Automation schedules" className="hidden min-h-0 overflow-y-auto @2xl:block">
						{(["Active", "Paused", "Archived"] as const).map(group => {
							const items = rows.filter(item => status(item) === group);
							return items.length > 0 && <section key={group}>
								<h2 className="mt-5 mb-1 px-2 text-xs text-muted-foreground">{group}</h2>
								{items.map(item => <ScheduleRow key={item.id} item={item} active={view.id === item.id} onClick={() => select(item.id, true)} />)}
							</section>;
						})}
					</nav></>}
				</div>
				<div ref={pane} className="min-w-0 flex-1 space-y-4 overflow-y-auto p-5 @2xl:p-6 [overflow-wrap:anywhere]">
					{!connected && <div role="status" className="flex flex-wrap items-center gap-2 rounded-lg bg-warning/10 p-3 text-warning">
						<AlertTriangle className="size-4" />
						{host.status === "connecting" ? "Connecting…" : host.failureReason ? remoteHostStatus(host) : "Host offline."}
						{query.data && " Showing last known data. Times may have changed."}
						{host.status === "offline" && <Button variant="quiet" onClick={reconnect}>Reconnect</Button>}
					</div>}
					{connected && query.error && <ReadError error={query.error} retry={() => void query.refetch()} cached={!!query.data && !unsupported} />}
					{connected && !unsupported && query.data && !capabilities.isPending && (!canWrite || !caps?.agents?.length) &&
						<div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
							{!canWrite ? "Automation editing unavailable on this host." : "No Chat agents available on this host."}
							{canWrite && <Button variant="secondary" onClick={() => useUiStore.getState().openGlobalSettings("harness", {
								hostId: host.hostId, preserveProject: true,
							})}>Host harness settings</Button>}
							<Button variant="quiet" onClick={() => void capabilities.refetch()}>Refresh availability</Button>
						</div>}
					{!unsupported && (view.id ? <Detail key={view.id} host={host} id={view.id} fallback={selected} caps={caps} canWrite={canWrite} openEditor={openEditor}
						recheckCapabilities={recheckCapabilities} loadingCaps={connected && capabilities.isPending} selectedRun={selectedRun} inspect={inspect} close={leave}
						project={project} view={view} update={patch => {
							if (patch.tab || patch.runs) {
								setSelectedRun(undefined);
								detail.current = { top: 0 };
							}
							update(patch);
						}} checkTarget={waitingForRuns ? detail.current.check : undefined} openTask={(projectId, taskId, check) => {
							detail.current = { top: pane.current?.scrollTop ?? 0, check, focus: "task-" + check };
							openSession(projectId, taskId, host.hostId);
						}} linked={linked} target={waitingForRuns ? detail.current.run : undefined} seekHistory={() => {
							setView(current => ({ ...current, tab: "Runs", runs: "All" }));
						}} runsReady={pages => {
							setWaitingForRuns(false);
							if (pages > view.pages) update({ pages });
						}} /> : sourcesView ? <>
						<h1 className="border-b pb-2 text-xl font-semibold">Event sources</h1>
						<Button variant="quiet" disabled={!connected || sources.isFetching} onClick={() => { void sources.refetch(); void query.refetch(); }}>Refresh connections</Button>
						{sources.error && <ReadError error={sources.error} cached={!!sources.data} retry={() => void sources.refetch()} />}
						{sources.data && <EventSources owner={connectedHost(host.hostId)} key={JSON.stringify([host.hostId, host.url, host.revision, connected])}
							entries={sources.data} items={query.data ?? []} current={connected && !sources.error && !query.error && !!query.data}
							refresh={() => void sources.refetch()} check={(source, scope, gaps) => checkEventSource(host, source, scope, gaps)}
							consumer={item => <Button key={item.id} variant="quiet" data-row={"list-" + item.id} onClick={() => select(item.id, false)}>
								{item.displayName} · {status(item)}<ChevronRight /></Button>}
							button={(label, click, disabled) => <Button variant="quiet" disabled={disabled} onClick={click}>{label}</Button>}
							confirm={(description, cancel, proceed, disabled) => <ConfirmDialog open title="Resume from now?" description={description}
								confirmLabel="Resume from now" confirmDisabled={disabled} onOpenChange={open => { if (!open) cancel(); }} onConfirm={proceed} />} />}
					</> : view.section === "All runs" ? controls && <HostRuns host={host} items={query.data ?? []}
						filter={view.feedFilter ?? "All"} change={feedFilter => update({ feedFilter })} open={(id, run) => {
							list.current = { top: pane.current?.scrollTop ?? 0, focus: (run ? "feed-" + run.id : "definition-" + id) };
							detail.current = { top: 0 };
							setSelectedRun(run);
							update({ id, tab: run ? "Runs" : "Overview", pages: 1, runs: "All" });
						}} /> : <>
						<h1 className="border-b pb-2 text-xl font-semibold">{view.section ?? "Automations"}</h1>
						{connected && query.isPending && <Loading label="automations" />}
						{query.data && (query.data.length === 0 ? <div className={emptyClass}>
							<CalendarClock /><strong className="text-foreground">{view.section ? "No archived automations" : "No automations yet"}</strong>
							{!view.section && "Schedules created on this host will appear here."}
						</div> : <>
							{!view.section && <Filters choices={["All", "Active", "Paused"]} value={view.filter} change={filter => update({ filter })} />}
							{rows.length ? <section aria-label="Automation list">
								<h2 className="mb-2 font-semibold">{rows.length} automation{rows.length === 1 ? "" : "s"}</h2>
								<div className="divide-y">{rows.map(item => <ScheduleRow key={item.id} item={item}
									project={project(item)} onClick={() => select(item.id, false)} />)}</div>
							</section> : <div className={emptyClass}>
								<Search /><strong className="text-foreground">No matches</strong>Try another name or clear the filters.
								<Button onClick={() => { update({ search: "", filter: "All", projectId: undefined }); search.current?.focus(); }}>Clear filters</Button>
							</div>}
						</>)}
					</>)}
				</div>
			</div>
		</div>
	</>;
}

function ScheduleRow({ item, project, active, onClick }: {
	item: Automation; project?: string; active?: boolean; onClick: () => void;
}) {
	const event = item.trigger?.kind === "event" ? item.trigger : undefined;
	const Icon = !item.enabled ? Pause : event ? Zap : CalendarClock;
	const summary = openingFor(event?.source)?.title ?? (event?.source === linearSource ? linearTitle : event?.source === workflowSource ? "GitHub · Workflow completed" : eventTrigger(event) ? "Event trigger · " + event?.scope : event ? eventSummary(event)
		: timerTrigger(item.trigger) ? schedule(item.rrule) : "Unknown trigger");
	return <Pressable data-row={(project ? "list-" : "rail-") + item.id} className={cn(rowClass, active && "bg-interactive-active")}
		aria-current={active ? "page" : undefined} onClick={onClick}>
		<Icon className="size-4 shrink-0 text-muted-foreground" />
		<span className="min-w-0 flex-1">
			<span className="block truncate font-medium">{item.displayName}</span>
			<span className="block truncate text-xs text-muted-foreground">{project && project + " · "}{summary}</span>
		</span>
		{project && <span className="text-xs text-muted-foreground">{status(item)}</span>}
	</Pressable>;
}

type DetailProps = {
	host: RemoteHost;
	id: string;
	fallback?: Automation;
	caps?: Capabilities;
	canWrite: boolean;
	loadingCaps: boolean;
	recheckCapabilities: () => Promise<Capabilities | undefined>;
	selectedRun?: HistoryRun;
	inspect: (run: HistoryRun) => void;
	close: () => void;
	openEditor: (item: Automation, toggle?: boolean) => void;
	project: LibraryProps["project"];
	view: View;
	update: (patch: Partial<View>) => void;
	checkTarget?: number;
	openTask: (projectId: string, taskId: string, check: number) => void;
	linked: (item: Automation, run: Run) => void;
	target?: RunTarget;
	runsReady: (pages: number) => void;
	seekHistory: () => void;
};

function Detail({
	host, id, fallback, caps, canWrite, loadingCaps, recheckCapabilities, selectedRun, inspect, close, openEditor, project,
	view, update, linked, openTask, checkTarget, target, runsReady, seekHistory,
}: DetailProps) {
	const query = useAutomation(host, id);
	const connected = host.status === "connected";
	const item = fallback && query.data && fallback.revision > query.data.revision ? fallback : query.data ?? fallback;
	const timer = timerTrigger(item?.trigger);
	const knownEvent = eventTrigger(item?.trigger);
	const catalog = useEventSources(host, knownEvent);
	const entry = supportedSource(item?.trigger, catalog.data);
	const event = item?.trigger?.kind === "event" ? item.trigger : undefined;
	const isLinear = event?.source === linearSource;
	const linear = useLinearPicker(connected && !catalog.error && !query.error ? JSON.stringify([host.hostId, host.url, host.revision, item?.revision]) : "",
		catalog.data ?? [], isLinear ? subscription(event) : undefined, (body, signal) => discoverLinear(host, body, signal));
	const scheduled = !!item && (timer || !!event) && canToggle(item);
	const selection = useAutomationAgent(host, scheduled ? caps : undefined, item);
	const source = useConversationSource(host, item, !!caps?.runDetail && !selectedRun);
	const savedPreview = useAutomationPreview(host, scheduled && timer && caps && item && canWrite && selection.valid && !selectedRun &&
		(view.tab === "Overview" || view.tab === "Run context") && (item.enabled || item.projectId || item.checkpointName || item.continueConversation) ? previewInput(startEditing(caps, item), caps) : undefined, item);
	if (connected && query.error && (!item || query.error instanceof UnsupportedRead || query.error instanceof MissingAutomation)) {
		return <ReadError error={query.error} retry={() => void query.refetch()} />;
	}
	if (!item) return connected ? <Loading label="automation" /> : <p>Reconnect to see this automation.</p>;
	const runProps = { host, item, linked, inspect: caps?.runDetail ? inspect : undefined };
	const chat = scheduled || item.archivedAt && canToggle({ ...item, archivedAt: undefined });
	const showContext = chat && (supportsContext(caps) || !!item.checkpointName || !!item.continueConversation);
	const tabs = ["Overview", "Runs", ...(knownEvent ? ["Checks"] : []), ...(showContext ? ["Run context"] : []), ...(caps?.versions ? ["Versions"] : [])];
	const tab = tabs.includes(view.tab) ? view.tab : "Overview";
	const canEdit = canWrite && (item.target === "worktree" ? !!caps?.worktree : !!caps?.standalone) && item === query.data && !query.error;
	const stale = !connected || !!query.error || item !== query.data || !!catalog.error || !entry || !!entry.health.resyncRequired;
	const checking = connected && (catalog.isPending || query.isPending || !!isLinear && linear.loading);
	const unavailableLinear = isLinear && (!linear.ready || item.enabled && !!entry?.health.failure);
	const allowEdit = editable(item) && (!knownEvent || !stale);
	const card = knownEvent && event && <EventCard linearSummary={linear.summary} workflow={workflowLabel(connectedHost(host.hostId), event.scope)}
		resource={entry?.source.resource} trigger={event} enabled={item.enabled && !item.archivedAt}
		status={item.archivedAt || !item.enabled ? "Paused" : checking ? "Checking source…" : stale || unavailableLinear ? "Source unavailable" :
			isLinear && entry ? linearPollStatus(entry.health) : entry?.source.resource ? healthLabel(entry.health, entry.source.id) : "Listening"} />;
	const eventTools = knownEvent && event && <>
		{checking ? <Loading label="source" /> : <PollStatus item={item} entry={entry} stale={stale} />}
		{isLinear && <>
			<p className="text-xs text-muted-foreground">{linearBaseline} {entry?.source.coverage || linearCoverage}</p>
			{!checking && (linear.error || !entry) && <p role="alert" className="text-warning">{linear.error || disconnected}</p>}
			{linear.continueSearch && <Button variant="quiet" onClick={linear.continueSearch}>Continue checking Linear</Button>}
			{allowEdit && canEdit && <Button variant="quiet" onClick={() => openEditor(item)}>Review team and label</Button>}
		</>}
		{!checking && (stale || unavailableLinear) && connected && <Button variant="quiet" onClick={() => { linear.refresh(); void catalog.refetch(); void query.refetch(); }}>Check connection</Button>}
		{!stale && !unavailableLinear && entry && <SavedEventTest host={host} source={entry.source} item={item} />}
	</>;
	const unavailable = selection.problem || (savedPreview.error instanceof ConversationError && savedPreview.error.message) || (caps && conversationIssue(selection.choice, item, item)) || (caps && workspaceIssue(caps, item.projectId, item.projectId));
	const controls = caps && (caps.runControls && caps.runDetail || supportsContext(caps)) && chat && {
		host, item, caps, selection, inspect, recheckCapabilities, sourceUnavailable: isLinear && (stale || unavailableLinear), enabled: connected && canWrite && item === query.data && !query.error && !query.isFetching,
		edit: canEdit && allowEdit ? () => openEditor(item) : undefined,
	};
	return <>
		{connected && query.error && <ReadError error={query.error} retry={() => void query.refetch()} cached />}
		<div className="flex flex-wrap items-start gap-2">
			<div className="min-w-0 flex-1">
				<h1 className="flex flex-wrap items-center gap-2 text-xl font-semibold">
					{item.displayName}
					<span className={cn("rounded-full px-2 py-1 text-xs font-medium", item.enabled ? "bg-success/10 text-success" : "bg-muted text-muted-foreground")}>
						{status(item)}
					</span>
				</h1>
				<p className="mt-1 text-xs text-muted-foreground">{project(item)} · {host.label}{!scheduled && " · Read only"}</p>
			</div>
			{controls && caps?.runControls && caps.runDetail && !selectedRun && <AutomationControls {...controls} />}
			{scheduled && <>
				<Button variant="secondary" disabled={!canEdit || (!item.enabled && (knownEvent && (stale || unavailableLinear) || !selection.ready || !!(controls && item.latestRun?.held)))}
					onClick={() => openEditor(item, true)}>{item.enabled ? "Pause" : "Resume"}</Button>
				{editable(item) && <Button data-edit variant="secondary" disabled={!canEdit || !allowEdit} onClick={() => openEditor(item)}><Pencil />Edit</Button>}
			</>}
		</div>
		{item.archivedAt && <p>No triggers are active. Restore paused to review this automation.</p>}
		{scheduled && canEdit && unavailable && <p className="text-warning">{unavailable} {controls && controls.edit && <Button variant="quiet" onClick={controls.edit}>Edit definition</Button>} <Button variant="quiet" onClick={() => { selection.refresh(); void selection.refreshCapabilities(); }}>Refresh settings</Button></p>}
		<Tabs value={tab} onValueChange={tab => update({ tab })}>
			<div className="mb-5 overflow-x-auto border-b">
				<TabsList aria-label="Automation details" className="gap-4 rounded-none bg-transparent p-0">
					{tabs.map(tab => <TabsTrigger key={tab} value={tab}
						className="rounded-none border-0 border-b-2 px-0 data-[state=active]:border-foreground data-[state=active]:bg-transparent dark:data-[state=active]:border-foreground dark:data-[state=active]:bg-transparent">{tab}</TabsTrigger>)}
				</TabsList>
			</div>
			{selectedRun ? <TabsContent value={tab} className="space-y-4">
				<Button data-run-back variant="quiet" onClick={close}><ArrowLeft />Back to {view.section === "All runs" && tab !== "Checks" ? "all runs" : tab.toLowerCase()}</Button>
				{caps?.runDetail ? <RunRecord host={host} draftHostId={caps.draftGrantHostId} item={item} linked={linked} run={selectedRun}
					controls={controls ? (detail, current) => <AutomationControls key={detail.run.id} {...controls} detail={detail} enabled={controls.enabled && current} /> : undefined}
					openOriginal={inspect} />
					: <p>Run details unavailable on this host.</p>}
			</TabsContent> : <div className="grid gap-6 @4xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
				<div className="min-w-0">
					<TabsContent value="Overview" className="space-y-4">
						{knownEvent && event ? <>
							{card}
							{eventTools}
						</> : event ? <div className="space-y-2 rounded-xl border bg-muted/50 p-4">
							<span className="flex items-center gap-2"><Zap className="size-4" />Event source</span>
							<p className="select-text text-xl font-semibold">{event.source}</p>
							<p className="text-xs text-muted-foreground">Scope · {event.scope}</p>
							{!!event.filters?.length && <div className="border-t pt-2">
								<p className="text-xs text-muted-foreground">{event.match === "any" ? "Match any filter" : "Match all filters"}</p>
								{eventFilters(event).map((filter, i) => <p className="select-text whitespace-pre-wrap" key={i}>{filter}</p>)}
							</div>}
						</div> : !timer ? <p role="alert">Unknown trigger · {item.trigger?.kind}. Editing unavailable.</p> :
						<div className="space-y-2 rounded-xl border bg-muted/50 p-4">
							<span className="flex items-center gap-2">{item.enabled ? <><CalendarClock className="size-4" />Next run</> : <><Pause className="size-4" />Paused</>}</span>
							<p className="text-xl font-semibold">{item.enabled
								? <time dateTime={item.nextRunAt} title={item.nextRunAt}>{time(item.nextRunAt, item.timezone, scheduled)}</time>
								: "No upcoming runs"}</p>
							<p className="text-xs text-muted-foreground">{item.timezone}</p>
							{scheduled && item.enabled && caps && canEdit && selection.valid && <SavedPreview item={item} preview={savedPreview} />}
						</div>}
						{caps?.runDetail || scheduled || target
							? <OverviewRuns {...runProps} target={target} runsReady={runsReady} seekHistory={seekHistory} loadingCaps={loadingCaps} />
							: <><h2 className="font-semibold">Latest run</h2>
								{item.latestRun ? <RunRow key={item.latestRun.id} {...runProps} run={item.latestRun} /> : <p className="text-muted-foreground">No runs recorded.</p>}</>}
						<Button variant="quiet" onClick={() => update({ tab: "Runs" })}><History />View run history</Button>
					</TabsContent>
					{knownEvent && <TabsContent value="Checks" className="space-y-3">
						{isLinear && card}
						<h2 className="font-semibold">Recent checks</h2>
						{eventTools}
						<Checks {...runProps} versions={!!caps?.versions} ready={runsReady} target={checkTarget} openTask={openTask} />
					</TabsContent>}
					{showContext && <TabsContent value="Run context" className="space-y-4">
						<ContextPanel receipt={source.data} {...runProps} limit={caps?.checkpointMaxBytes} runsReady={runsReady} target={target}
							actions={(run, current) => controls && <AutomationControls {...controls} context checkpointRun={run}
								enabled={controls.enabled && current} />} />
					</TabsContent>}
					<TabsContent value="Runs">
						{!loadingCaps && <HistoryList {...runProps} view={view} update={update} target={target} runsReady={runsReady} />}
					</TabsContent>
					{caps?.versions && <TabsContent value="Versions"><Versions host={host} item={item} entries={connected && !catalog.error ? catalog.data : undefined} /></TabsContent>}
				</div>
				<aside className="min-w-0 space-y-4 border-t pt-5 @4xl:border-t-0 @4xl:border-l @4xl:pt-0 @4xl:pl-6">
					<h2 className="font-semibold">Agent instructions</h2>
					<p className="select-text border-b pb-4 whitespace-pre-wrap">{item.prompt}</p>
					{scheduled ? <AgentSummary source={source.data} agent={item} modelLabel={modelSummary(selection)} projectId={item.projectId} repositories={savedPreview.isError ? undefined : savedPreview.data?.repositories} instructions={savedPreview.data?.workerInstructions} account={selection.accountLabel} /> : <div className="flex items-start gap-2"><Bot className="size-4 shrink-0" />
						<div>
							<p className="font-medium">{[item.harness && agentLabel(item.harness), item.model, item.effort, item.mode].filter(Boolean).join(" · ") || "Project defaults"}</p>
							<p className="text-xs text-muted-foreground">{item.kind === "worker" ? "Project worker" : "Orchestrator"}</p>
						</div>
					</div>}
					{timer && <div className="flex items-start gap-2"><CalendarClock className="size-4 shrink-0" />
						<div>
							<p className="select-text whitespace-pre-wrap">{schedule(item.rrule)}</p>
							<p className="text-xs text-muted-foreground">{item.timezone}</p>
						</div>
					</div>}
				</aside>
			</div>}
		</Tabs>
	</>;
}

function SavedPreview({ item, preview }: { item: Automation; preview: ReturnType<typeof useAutomationPreview> }) {
	if (preview.error) return <p className="text-xs text-warning">Schedule preview unavailable. Showing the last recorded next run.</p>;
	if (!preview.data) return null;
	return <>
		<Upcoming preview={preview.data} skipFirst={timestamp(item.nextRunAt) === timestamp(preview.data.nextRuns[0])} />
		<WeekStrip preview={preview.data} />
	</>;
}

type RunProps = { host: RemoteHost; item: Automation; linked: DetailProps["linked"]; inspect?: DetailProps["inspect"] };

function ContextPanel({ host, item, inspect, limit, target, runsReady, actions, receipt }: RunProps & Pick<DetailProps, "target" | "runsReady"> & {
	receipt?: Run | null; limit?: number; actions: (run: RunDetail["run"] | undefined, current: boolean) => React.ReactNode;
}) {
	const history = useAutomationRuns(host, item.id);
	const rows = history.data?.pages.flatMap(page => page.runs) ?? [];
	const ready = useEffectEvent(runsReady);
	useEffect(() => {
		if (target && !history.isFetching) ready(0);
	}, [target, history.isFetching]);
	const current = !history.isFetching && !history.isError;
	return <>
		{history.error && <ReadError error={history.error} cached={!!history.data} retry={() => void history.refetch()} />}
		<ScheduleContext receipt={receipt} item={item} rows={rows} limit={limit}
			reader={pin => supportsFile({ checkpointMaxBytes: limit })
				? <AutomationFile key={JSON.stringify([host.hostId, host.revision, item.id, item.checkpointGeneration, pin])}
					host={host} project={item.projectId} pin={pin} current={{ automationId: item.id, generation: item.checkpointGeneration ?? 0 }} />
				: <p>{pinLabel(pin)} · Preview unavailable</p>}
			view={row => inspect && <Button data-row={"run-" + row.id} variant="ghost" onClick={() => inspect(row)}>
				<History />View run {row.id} · {time(row.scheduledFor, item.timezone, true)}</Button>}
			retry={run => actions(run, current)} reset={actions(undefined, true)} />
		{history.hasNextPage && <Button variant="quiet" disabled={history.isFetching} onClick={() => void history.fetchNextPage()}>Load older runs</Button>}
	</>;
}

function OverviewRuns(props: RunProps & Pick<DetailProps, "target" | "runsReady" | "seekHistory" | "loadingCaps">) {
	const { host, item, inspect } = props;
	const history = useAutomationRuns(host, item.id);
	const unavailable = !history.data && (host.status !== "connected" || history.isError);
	const fallback = unavailable ? item.latestRun : undefined;
	const records = history.data?.pages.flatMap(page => page.runs) ?? [];
	const runs = [...new Map(records.map(run => [run.id, run])).values()];
	const finished = runs.find(terminal);
	const current = runs.filter(run => run.status === "running" || run.status === "spawning");
	const queued = runs.filter(run => run.status === "pending" && !run.held);
	const held = runs.filter(run => run.held);
	const { hasNextPage, isFetching, isError, fetchNextPage } = history;
	// A backlog can fill the first page. Keep looking for the last result.
	useEffect(() => {
		if (host.status === "connected" && !finished && hasNextPage && !isFetching && !isError) void fetchNextPage();
	}, [host.status, finished, hasNextPage, isFetching, isError, fetchNextPage]);
	// A newer result may have displaced the overview row while a reader was
	// open. In that case use the same history cursor search as Back from Runs.
	const restore = useEffectEvent(() => {
		const id = props.target?.id;
		if (id && history.data && finished?.id !== id && !runs.some(run => run.id === id && !terminal(run))) {
			props.seekHistory();
		} else {
			props.runsReady(0);
		}
	});
	useEffect(() => {
		if (!props.target || props.loadingCaps) return;
		if (host.status === "connected" && !isError && (isFetching || (!finished && hasNextPage))) return;
		restore();
	}, [props.target, props.loadingCaps, host.status, isError, isFetching, finished, hasNextPage]);
	const row = (run: HistoryRun) => inspect ? <RunButton key={run.id} run={run} inspect={inspect} />
		: <RunRow key={run.id} {...props} run={run} />;
	return <>
		{host.status === "connected" && history.error && <ReadError error={history.error} cached={!!history.data || !!fallback} retry={() => void history.refetch()} />}
		{fallback && !terminal(fallback) && row(fallback)}
		{current.map(row)}
		{queued.length > 0 && <details>
			<summary className="cursor-pointer font-semibold">{queued.length} queued</summary>
			{queued.map(row)}
		</details>}
		{held.length > 0 && <details open className="space-y-2 rounded-lg bg-warning/10 p-3">
			<summary className="cursor-pointer font-semibold">Runs held</summary>
			<p>Release or skip these runs before resuming.</p>
			{held.map(row)}
		</details>}
		<h2 className="border-t pt-4 font-semibold">Last finished</h2>
		{finished ? inspect ? <RunRecord key={finished.id} {...props} run={finished} /> : row(finished)
			: fallback && terminal(fallback) ? row(fallback)
			: unavailable ? <p className="text-muted-foreground">Last finished run unavailable.</p>
			: history.data && !hasNextPage ? <p className="text-muted-foreground">{runs.length ? "No finished runs yet." : "No runs recorded."}</p>
			: isFetching && <p role="status">Checking run history…</p>}
	</>;
}

function HistoryList({ view, update, target, runsReady, ...props }: RunProps & Pick<DetailProps, "view" | "update" | "target" | "runsReady">) {
	const query = useAutomationRuns(props.host, props.item.id, props.inspect ? 10 : undefined);
	const online = props.host.status === "connected";
	const filter = view.runs;
	const records = query.data?.pages.flatMap(page => page.runs) ?? [];
	const pages = query.data?.pages.length ?? 0;
	const unique = [...new Map(records.map(run => [run.id, run])).values()];
	// Both kinds of scheduled Chat workers carry assigned turns.
	const assigned = props.inspect && (props.item.target === "standalone" || props.item.target === "worktree");
	const finished = assigned
		? unique.filter(run => terminal(run) && run.revision) : [];
	const receipts = useQueries({ queries: finished.map(run => runDetailOptions(props.host, props.item, run)) });
	const details = new Map(finished.map((run, i) => [run.id, receipts[i].data]));
	const reading = receipts.some(receipt => receipt.isFetching);
	// New occurrences can push the selected run past the old offset. Follow fresh
	// cursors until its ID appears or the newest-first history passes its time.
	const oldest = records.at(-1);
	const seeking = target && oldest && !records.some(run => run.id === target.id)
		&& !(timestamp(oldest.scheduledFor) < timestamp(target.scheduledFor));
	const more = query.hasNextPage && (pages < view.pages || seeking);
	const { fetchNextPage, isFetching, isPending, isError } = query;
	const ready = useEffectEvent(runsReady);
	useEffect(() => {
		if (online && !isError && (isPending || more || (target && (isFetching || reading)))) {
			if (more && !isFetching) void fetchNextPage();
			return;
		}
		ready(pages);
	}, [online, isError, isPending, pages, more, target, isFetching, reading, fetchNextPage]);
	const choices: View["runs"][] = assigned ? ["All", "Succeeded", "Failed", "Cancelled", "Skipped", "Completed"] : ["All", "Completed", "Failed"];
	const runs = unique.filter(run => !choices.includes(filter) || filter === "All" || filter === "Failed" && saveFailed(run) || outcome(run, details.get(run.id)) === filter);
	return <div className="space-y-3">
		<Filters choices={choices} value={choices.includes(filter) ? filter : "All"} change={runs => update({ runs })} />
		{online && query.isPending && <Loading label="runs" />}
		{!online && !query.data && <p>Reconnect to see run history.</p>}
		{reading && <p className="sr-only" role="status">Checking results…</p>}
		{receipts.some(receipt => receipt.isError) && <p className="text-warning">Some results are unavailable. Showing recorded run states.</p>}
		{query.data && !reading && !runs.length && <p className="text-muted-foreground">{records.length ? "No matches in loaded runs." : "No runs recorded."}</p>}
		<div className="divide-y">{runs.map(run => props.inspect
			? <RunButton key={run.id} run={run} detail={details.get(run.id)} inspect={props.inspect} />
			: <RunRow key={run.id} {...props} run={run} />)}</div>
		{online && query.error && <ReadError error={query.error} cached={!!query.data}
			retry={() => query.isFetchNextPageError ? void query.fetchNextPage() : void query.refetch()} />}
		{online && query.hasNextPage && !query.error && <Button variant="quiet" disabled={query.isFetching}
			onClick={() => update({ pages: pages + 1 })}><ChevronDown />{query.isFetchingNextPage ? "Loading…" : "Load older runs"}</Button>}
	</div>;
}

function RunRow({ run, ...props }: RunProps & { run: Run }) {
	const [open, setOpen] = useState(false);
	const duration = launchFailed(run) ? NaN : timestamp(run.finishedAt) - timestamp(run.startedAt);
	const failed = run.status === "failed";
	const Icon = failed ? CircleAlert : Clock;
	return <Dialog open={open} onOpenChange={setOpen}>
		<DialogTrigger asChild>
			<Pressable data-row={"run-" + run.id} className={rowClass}>
				<Icon className={cn("size-4 shrink-0", failed ? "text-destructive" : "text-muted-foreground")} />
				<span className="min-w-0 flex-1">
					<span className="block font-medium">{time(run.scheduledFor, "UTC", true)}</span>
					<span className="block truncate text-xs text-muted-foreground">{result(run)}{run.revision && " · v" + run.revision}{run.errorMessage && " · " + run.errorMessage}</span>
				</span>
				{duration >= 0 && <span className="text-xs text-muted-foreground">{formatDuration(duration)}</span>}
			</Pressable>
		</DialogTrigger>
		{open && <DialogContent className={settingsDialogContentClass} showCloseButton={false}>
			<DialogTitle className={cn(settingsDialogHeaderClass, "break-all")}>Run {run.id}</DialogTitle>
			<div className={cn(settingsDialogBodyClass, "[overflow-wrap:anywhere]")}>
				<DialogDescription>{result(run)}</DialogDescription>
				{run.revision ? <strong>Saved configuration v{run.revision}</strong> : <strong>Original settings unavailable</strong>}
				<p>Scheduled for {time(run.scheduledFor, "UTC", true)}</p>
				{!launchFailed(run) && run.startedAt && Number.isFinite(timestamp(run.startedAt)) && <p>Started {time(run.startedAt, "UTC", true)}</p>}
				{run.finishedAt && Number.isFinite(timestamp(run.finishedAt)) && <p>Ended {time(run.finishedAt, "UTC", true)}</p>}
				{launchFailed(run) && <p className="text-destructive">Launch blocked</p>}
				{run.errorMessage && <details><summary className="cursor-pointer">Show diagnostics</summary>
					<p className="select-text whitespace-pre-wrap">{run.errorMessage}</p></details>}
				{run.status === "completed" && <p className="rounded-lg bg-muted p-3">
					{run.revision ? "This host recorded the session ending. This summary does not show the task outcome."
						: "This host recorded the session ending. The task outcome and original settings are unavailable."}
				</p>}
				{!run.sessionId ? <p>No linked session recorded.</p> : props.host.status !== "connected"
					? <p>Reconnect to open the linked session.</p>
					: <LinkedSession {...props} sessionId={run.sessionId} open={() => props.linked(props.item, run)} />}
			</div>
			<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
		</DialogContent>}
	</Dialog>;
}

function HostRuns({ host, items, filter, change, open }: {
	host: RemoteHost; items: Automation[]; filter: string; change: (value: string) => void;
	open: (id: string, run?: HistoryRun) => void;
}) {
	const query = useAutomationRuns(host, undefined, 25);
	const rows = [...new Map(query.data?.pages.flatMap(page => page.runs).map(run => [run.id, run])).values()];
	const visible = rows.filter(run => filter === "All" || filter === "Failed" && saveFailed(run) || filter === outcome(run) || filter === "Manual" && run.source === "manual");
	return <>
		<h1 className="text-xl font-semibold">All runs</h1>
		<Filters choices={["All", "Completed", "Failed", "Manual", "Running", "Queued", "Launching", "Held", "Cancelled", "Skipped"]}
			value={filter} change={change} />
		{query.isPending && <Loading label="runs" />}
		{query.error && <ReadError error={query.error} retry={() => void query.refetch()} />}
		{query.data && !visible.length && <p>No matches in loaded runs.</p>}
		<div className="divide-y">{visible.map(run => {
			const name = items.find(item => item.id === run.automationId)?.displayName ?? run.automationId;
			return <div key={run.id} className="flex flex-wrap items-center gap-2 py-2">
				<Button variant="quiet" data-row={"definition-" + run.automationId} onClick={() => open(run.automationId)}>{name}</Button>
				<Pressable className={cn(rowClass, "flex-1")} data-row={"feed-" + run.id} onClick={() => open(run.automationId, run)}>
					<Clock className="size-4 shrink-0" />
					<span>{outcome(run)} · {run.source || "Scheduled"} · {time(run.scheduledFor, "UTC", true)}
						<small className="block text-muted-foreground">{run.id}</small></span>
				</Pressable>
			</div>;
		})}</div>
		{query.hasNextPage && <Button variant="quiet" disabled={query.isFetching} onClick={() => void query.fetchNextPage()}>Load older runs</Button>}
	</>;
}
