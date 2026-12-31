import { Startup } from "./Startup";
import { AutomationList } from "./Automations";
import { CloudOff, Check, Folders, Settings, Workflow } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { Inbox, type InboxSource } from "./Inbox";
import { inboxCount, useInbox } from "./inboxModel";
import { QueueList } from "./QueueList";
import { QueueProvider } from "./useQueue";
import { BotIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { Connection, Frame, ScreenHeader } from "./Header";
import { Shell, type Navigation, type Detail, type Route } from "./Shell";
import { useBack } from "./Surface";
import { ReadingPane, useClearView, useLeaveGuard, useView } from "./Workspace";
import { sessions, taskRoute, useLive } from "./discovery";
import { QueryState, TaskList } from "./TaskList";
import { Projects, projectNames, useProjectSearch } from "./Projects";
import { Destination } from "./Destination";
import type { PairedClient } from "./client";
import type { SnapshotData } from "./foreground";
import { useLocalClock } from "./ChatTime";
import type { Host } from "./hosts";

interface Props {
	cold?: boolean;
	background?: boolean;
	checking?: boolean;
	offline?: boolean;
	started?: () => void;
	host: Host;
	data: SnapshotData;
	client?: PairedClient;
	manage: (source: "settings" | "projects", restore?: () => void) => void;
	reconnect: () => void;
	warning: string;
}

function ProjectTools({ project, nav, general, projects, current }: {
	project: string; nav: Navigation; general: () => void; projects: () => void; current?: string;
}) {
	const guard = useLeaveGuard();
	function link(page: string, label: string, icon: React.ReactNode) {
		return <button className="ghost" aria-current={current === page ? "page" : undefined}
			onClick={() => nav.open({ kind: "settings", page })}>{icon}{label}{current === page && <Check className="selected-mark" />}</button>;
	}
	return <>
		{project && <div className="project-tools">
			{link("orchestrator", "Project orchestrator", <BotIcon />)}
			<button className="ghost" onClick={() => guard ? guard(general) : general()}><MessageSquareIcon />General Chat</button>
			{link("workflows", "Published workflows", <Workflow />)}
		</div>}
		<div className="project-tools">
			<button className="ghost" onClick={() => guard ? guard(projects) : projects()}><Folders />Projects &amp; hosts</button>
			{link("preferences", "Settings", <Settings />)}
		</div>
	</>;
}

// Opening the drawer must not subscribe to another list or fetch a project lead.
function Orchestrator({ project, client, nav }: { project: string; client?: PairedClient; nav: Navigation }) {
	const lead = useLive(project ? client : undefined, project, "orchestrator", (api, signal) =>
		sessions(api, signal, project, false, 1, undefined, true));
	const row = lead.value?.rows[0];
	useLayoutEffect(() => { if (row) nav.replace(taskRoute(row)); }, [row]);
	return <ReadingPane scope={{ project, form: "orchestrator" }} label="Project orchestrator" refresh={lead.refreshIfIdle}>
		<ScreenHeader title="Project orchestrator" />
		<QueryState query={lead} pane name="the project orchestrator" />
		{lead.verified && !row && <p>No active project orchestrator. Start one on Desktop.</p>}
	</ReadingPane>;
}

function Offline({ synced, warning, reconnect, checking }: Pick<Props, "warning" | "reconnect" | "checking"> & { synced: number }) {
	const { date, clock, full } = useLocalClock();
	const day = date.format(synced);
	return <div className="offline">
		<CloudOff aria-hidden />
		<div role="status">
			<strong>{warning || "Offline · Drafts only"}</strong>
			<small>Last synced <time dateTime={new Date(synced).toISOString()} aria-label={full.format(synced)}>
				{day !== date.format(Date.now()) && day + " "}{clock.format(synced)}
			</time></small>
		</div>
		<button className="ghost" disabled={checking} onClick={reconnect}>Reconnect</button>
	</div>;
}

export function ProjectHome({ host, data, client, manage, reconnect, warning, cold, started, background, checking, offline }: Props) {
	// Undefined is the chooser. The daemon uses the empty project for standalone sessions.
	const [destination, save] = useView<{ id: string; from?: string; inboxSource?: InboxSource } | undefined>({ project: "" }, "destination", undefined);
	const [lastProject, rememberProject] = useView({ project: "" }, "last-project", "");
	const [, generalHistory] = useView<Route[]>({ project: "" }, "history", []);
	const [, generalSearch] = useView({ project: "", form: "Tasks" }, "searching", false);
	const [switching, show] = useView({ project: "" }, "switch-project", false);
	const id = destination?.id;
	// Project links remount the whole Shell. Restore the opener once on
	// explicit Back, never in response to later Inbox updates.
	const returnMenu = useRef(false);
	const returning = useRef<{ project: string; source: InboxSource } | undefined>(undefined);
	useLayoutEffect(() => {
		if (returnMenu.current) {
			returnMenu.current = false;
			document.querySelector<HTMLElement>("header [aria-label=Menu]")?.focus({ preventScroll: true });
		}
		const opener = returning.current;
		returning.current = undefined;
		if (!opener) return;
		const pane = document.querySelector<HTMLElement>('.master[aria-label="Inbox"]');
		if (opener.source === "views") {
			pane?.focus({ preventScroll: true });
			return;
		}
		const link = Array.from(pane?.querySelectorAll<HTMLElement>(".inbox-other") ?? [])
			.find(node => node.dataset.project === opener.project);
		const group = link?.closest("details");
		if (group) group.open = true;
		(link ?? pane)?.focus({ preventScroll: true });
		link?.scrollIntoView?.({ block: "nearest" });
	}, [id]);
	const active = data.projects.filter(p => !p.archivedAt);
	const name = projectNames(active);
	const current = active.find(p => p.id === id);
	const search = useProjectSearch();
	const label = id === "" ? "General Chat" : current && name(current);
	const live = client?.scope.generation === data.generation && client.scope.handle === host.handle ? client : undefined;
	const phase = offline || host.status === "OFFLINE" || warning ? "offline" : checking ? "checking" : !live ? "stale" : undefined;
	const displayHost: Host = phase && host.status === "ONLINE" ?
		{ ...host, status: phase === "offline" ? "OFFLINE" : "STALE" } : host;
	const [editor, setEditor] = useState(false);
	const [launch, launching] = useState(!!cold);
	const inbox = useInbox(live);
	const entries = inbox.value?.rows ?? [];
	const own = entries.filter(e => e.project === id);
	const counts = new Map<string, number>();
	for (const e of entries) counts.set(e.project, (counts.get(e.project) ?? 0) + 1);
	const other = [...counts].filter(([key]) => key !== id).map(([key, count]) => {
		const match = active.find(p => p.id === key);
		return { id: key, count: inboxCount(inbox, count), label: match ? name(match) : key || "General Chat" };
	});
	// Only the paired workspace and the host's ordered catalog decide a cold
	// launch. Attention can arrive before or after the first page of tasks.
	// Back to the chooser clears the route, but keeps this pairing's last project.
	useLayoutEffect(() => {
		if (current) rememberProject(current.id);
	}, [current?.id]);
	const previous = (id === "" ? destination?.from : id) ?? lastProject;
	const initial = active.find(p => p.id === previous)?.id ?? active[0]?.id ?? "";
	const [, history] = useView<Route[]>({ project: initial }, "history", []);
	const clear = useClearView();
	useLayoutEffect(() => {
		if (!launch) return;
		history([{ page: "Tasks" }]);
		clear({ project: initial, form: "Tasks" }, "searching");
		clear({ project: initial, form: "tasks" }, "filters");
		clear({ project: initial, form: "current" }, "pages");
		clear({ project: initial, form: "current" }, "anchor");
		closeProjects();
		save({ id: initial });
		launching(false);
		started?.();
	}, [launch]);
	const landing = id === undefined || !label;
	useBack(() => { if (!search.open) return false; search.show(false); return true; }, landing);
	const refresh = () => live ? Promise.all([live.refreshProjects?.(), inbox.refreshIfIdle()]) : reconnect();
	if (launch) return <Startup stage="Opening tasks…" />;
	function closeProjects() {
		search.show(false);
		show(false);
	}
	function openGeneral() {
		closeProjects();
		generalHistory([{ page: "Tasks" }]);
		generalSearch(false);
		if (id !== "") save({ id: "", from: current?.id });
	}
	const projects = <Projects counts={counts} inbox={inbox} host={displayHost} active={active} name={name} search={search}
		selected={id} missing={!!id && !current} refresh={refresh}
		manage={() => {
			// Returning to this pairing later should resume the work underneath.
			// Only Back from host management reopens the temporary chooser.
			closeProjects();
			manage("projects", switching ? () => show(true) : undefined);
		}}
		choose={next => {
			if (next === "") return openGeneral();
			closeProjects();
			if (next !== id) save({ id: next });
		}} />;
	const banner = phase === "offline" && <Offline synced={data.synced} warning={warning} checking={checking} reconnect={reconnect} />;
	if (landing) return <Connection value={{ phase, background }}>
		<Frame hideMore host={displayHost} project="Projects & hosts" searching={search.open} search={search.show}>
			<div className="workspace">{banner}{projects}</div>
		</Frame>
	</Connection>;
	const names = new Map(active.map(p => [p.id, name(p)]));
	names.set("", "General Chat");
	const detail = (target: Detail, nav: Navigation) => {
		if (target.kind === "settings" && target.page === "orchestrator")
			return <Orchestrator project={id} nav={nav} client={live} />;
		const owner = nav.automation?.projectId ?? id;
		const content = <Destination key={target.kind} project={owner} projectLabel={names.get(owner) ?? owner} host={displayHost} client={live}
			target={target} nav={nav} manage={() => manage("settings")} inbox={inbox} />;
		return owner === id ? content :
			<QueueProvider key={owner} project={owner} client={live} observe={inbox.observeQueue}>{content}</QueueProvider>;
	};
	const switchProject = () => show(true);
	return <Connection value={{ phase, background, editor, setEditor, banner }}><QueueProvider key={id} project={id} client={live} observe={inbox.observeQueue}>
		<Shell host={displayHost} client={live} attentionCount={inbox.value ? own.length : undefined} otherCount={entries.length - own.length}
			incomplete={inbox.stale} checkingInbox={phase === "checking" || !!live && !inbox.verified && !inbox.error}
			partial={inbox.value?.more} project={{ id, label }} banner={!editor && banner} switchContext={switchProject}
			chooser={switching ? { content: projects, close: closeProjects, search: search.show, searching: search.open } : undefined}
			onExit={() => {
				if (destination?.inboxSource) returning.current = { project: id, source: destination.inboxSource };
				else if (destination?.from !== undefined) returnMenu.current = true;
				save(destination?.from !== undefined ? { id: destination.from } : undefined);
				return true;
			}}
			tools={(nav, tool) => <ProjectTools project={id} nav={nav} current={tool} general={openGeneral} projects={switchProject} />}
			screens={{
				Inbox: { list: nav => <Inbox project={id} client={live} nav={nav} attention={inbox}
					other={other} switchProject={(next, inboxSource) => save({ id: next, from: id, inboxSource })} />, detail },
				Tasks: { list: nav => <TaskList attention={inbox} nav={nav} project={id} client={live} />, detail },
				Queue: id ? { list: nav => <QueueList nav={nav} />, detail } : undefined,
				Automations: { list: nav => <AutomationList project={id} host={displayHost} names={names} client={live} nav={nav} reconnect={reconnect} />, detail },
			}} />
	</QueueProvider></Connection>;
}
