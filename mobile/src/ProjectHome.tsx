import { useLayoutEffect, useRef, useState } from "react";
import { Inbox, type InboxSource } from "./Inbox";
import { inboxCount, useInbox, type InboxQuery } from "./inboxModel";
import { QueueList } from "./QueueList";
import { QueueProvider } from "./useQueue";
import { BotIcon, ChevronIcon, FileTextIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { Frame, ScreenHeader } from "./Header";
import { Shell, type Navigation, type Detail, type Route } from "./Shell";
import { Sheet, useBack } from "./Surface";
import { ReadingPane, useLeaveGuard, useView } from "./Workspace";
import { sessions, taskRoute, useLive } from "./discovery";
import { QueryState, TaskList } from "./TaskList";
import { Reference } from "./Reference";
import { Destination } from "./Destination";
import type { PairedClient } from "./client";
import type { SnapshotData } from "./foreground";
import type { Host } from "./hosts";

interface Props {
	cold?: boolean;
	started?: () => void;
	host: Host;
	data: SnapshotData;
	client?: PairedClient;
	manage: () => void;
	reconnect: () => void;
	warning: string;
}

function ProjectTools({ project, nav, general }: {
	project: string; nav: Navigation; general: () => void;
}) {
	const guard = useLeaveGuard();
	return <>
		{project && <>
			<button className="ghost" onClick={() => nav.open({ kind: "settings", page: "orchestrator" })}>
				<BotIcon />Project orchestrator</button>
			<button className="ghost" onClick={() => guard ? guard(general) : general()}><MessageSquareIcon />General Chat</button>
			<button className="ghost" onClick={() => nav.open({ kind: "settings", page: "workflows" })}>
				<FileTextIcon />Published workflows</button>
			<button className="ghost" onClick={() => nav.open({ kind: "settings", page: "usage" })}>Usage &amp; limits</button>
		</>}
		<button className="ghost" onClick={() => nav.open({ kind: "settings", page: "preferences" })}>Settings</button>
	</>;
}

// Opening the drawer must not subscribe to another list or fetch a project lead.
function Orchestrator({ project, client, nav }: { project: string; client?: PairedClient; nav: Navigation }) {
	const lead = useLive(project ? client : undefined, project, "orchestrator", (api, signal) =>
		sessions(api, signal, project, false, 1, undefined, true));
	const row = lead.value?.rows[0];
	useLayoutEffect(() => { if (row) nav.replace(taskRoute(row)); }, [row]);
	return <ReadingPane scope={{ project, form: "orchestrator" }} label="Project orchestrator">
		<ScreenHeader title="Project orchestrator" />
		<QueryState query={lead} name="the project orchestrator" />
		{!client && <p>Reconnect to check the project orchestrator.</p>}
		{lead.value && !row && <p>No active project orchestrator. Start one on Desktop.</p>}
	</ReadingPane>;
}

function Projects({ host, data, selected, choose, manage, refresh, inbox }: Pick<Props, "data" | "host" | "manage"> & {
	inbox: InboxQuery; selected?: string; choose: (project: string) => void; refresh: () => void;
}) {
	const [search, set] = useView({ project: "" }, "project-search", "");
	function attention(id: string) {
		const count = inbox.value?.rows.filter(e => e.project === id).length;
		return count ? <span className="task-status attention"> · {inboxCount(inbox, count)} open</span> : null;
	}
	const active = data.projects.filter(p => !p.archivedAt);
	const matches = active.filter(p => (p.name + " " + p.id).toLowerCase().includes(search.trim().toLowerCase()));
	return <div className="projects">
		<div className="bar"><strong>{host.label}</strong><button className="ghost" onClick={manage}>Manage hosts</button></div>
		<small>{host.address} · Last synced {new Date(data.synced).toLocaleString()}</small>
		<div className="task-tools">
			<input type="search" maxLength={160} placeholder="Find project by name or ID" aria-label="Search projects"
				autoComplete="off" value={search} onChange={e => set(e.target.value)} />
			<button onClick={refresh} className="secondary">Refresh</button>
		</div>
		{!search && <button className="secondary" onClick={() => choose("")}><MessageSquareIcon />General Chat{attention("")}</button>}
		{!matches.length && <p role="status">{active.length ? "No matching projects." : "No active projects on this host."}</p>}
		{matches.map(p => <button key={p.id} data-anchor={p.id} className="task-row" aria-pressed={p.id === selected} onClick={() => { set(undefined); choose(p.id); }}>
			<span><strong>{p.name || p.id}</strong><small>{p.id}{attention(p.id)}{p.folderMissing ? " · Folder missing" : ""}</small></span>
			<ChevronIcon direction="right" />
		</button>)}
	</div>;
}

export function ProjectHome({ host, data, client, manage, reconnect, warning, cold, started }: Props) {
	// Undefined is the chooser. The daemon uses the empty project for standalone sessions.
	const [destination, save] = useView<{ id: string; from?: string; inboxSource?: InboxSource } | undefined>({ project: "" }, "destination", undefined);
	const [switching, show] = useView({ project: "" }, "switch-project", false);
	const id = destination?.id;
	// Project links remount the whole Shell. Restore the opener once on
	// explicit Back, never in response to later Inbox updates.
	const returning = useRef<{ project: string; source: InboxSource } | undefined>(undefined);
	useLayoutEffect(() => {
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
	const current = data.projects.find(p => p.id === id && !p.archivedAt);
	const label = id === "" ? "General Chat" : current?.name || current?.id;
	const live = client?.scope.generation === data.generation && client.scope.handle === host.handle ? client : undefined;
	const [launch, launching] = useState(!!cold);
	const inbox = useInbox(live);
	const entries = inbox.value?.rows ?? [];
	const own = entries.filter(e => e.project === id);
	const counts = new Map<string, number>();
	for (const e of entries) if (e.project !== id) counts.set(e.project, (counts.get(e.project) ?? 0) + 1);
	const other = Array.from(counts, ([key, count]) => ({ id: key, count: inboxCount(inbox, count),
		label: key ? data.projects.find(p => p.id === key && !p.archivedAt)?.name || key : "General Chat" }));
	const first = (label && own[0] || undefined) ?? entries.find(e => !e.project || data.projects.some(p => !p.archivedAt && p.id === e.project));
	const initial = first?.project ?? (label ? id : data.projects.find(p => !p.archivedAt)?.id) ?? "";
	const [, history] = useView<Route[]>({ project: initial }, "history", []);
	const [, activity] = useView({ project: initial, form: "inbox" }, "activity", false);
	useLayoutEffect(() => {
		if (!launch || live && !inbox.value && !inbox.error) return;
		history([{ page: first || inbox.value?.more ? "Inbox" : "Tasks" }]);
		if (first || inbox.value?.more) activity(false);
		show(false);
		save({ id: initial });
		launching(false);
		started?.();
	}, [launch, live, inbox.value, inbox.error]);
	const landing = id === undefined || !label;
	useBack(() => false, landing);
	const refresh = () => live ? live.invalidate() : reconnect();
	if (launch) return <Frame host={host}><main className="startup"><p role="status">Checking Inbox…</p></main></Frame>;
	const projects = <Projects inbox={inbox} host={host} data={data} manage={() => { show(false); manage(); }} selected={id} refresh={refresh}
		choose={next => { show(false); save({ id: next }); }} />;
	const banner = (!live || warning) && <div className="offline" role="status">
		<span>{warning} Last known data · {new Date(data.synced).toLocaleString()}</span>
		<button className="ghost" onClick={reconnect}>Reconnect</button>
	</div>;
	if (landing) return <Frame host={host} project="Projects">
		<main className="catalog">
			<ReadingPane scope={{ project: "", form: "projects" }} label="Projects">
				{banner}
				{id && <Reference host={host} project={id} reason="This project was removed or archived. Choose another project." />}
				{projects}
			</ReadingPane>
		</main>
	</Frame>;
	const detail = (target: Detail, nav: Navigation) =>
		target.kind === "settings" && target.page === "orchestrator" ? <Orchestrator project={id} nav={nav} client={live} /> :
		<Destination key={target.kind} project={id} projectLabel={label} host={host} client={live} target={target} nav={nav} manage={manage} />;
	const switchProject = () => show(true);
	return <>
		<QueueProvider key={id} project={id} client={live}>
			<Shell host={host} attentionCount={inbox.value ? own.length : undefined} otherCount={entries.length - own.length}
				incomplete={inbox.stale} partial={inbox.value?.more} project={{ id, label }} banner={banner} switchContext={switchProject}
				onExit={() => {
					if (destination?.inboxSource) returning.current = { project: id, source: destination.inboxSource };
					save(destination?.from !== undefined ? { id: destination.from } : undefined);
					return true;
				}}
				tools={nav => <ProjectTools project={id} nav={nav} general={() => save({ id: "", from: id })} />}
				screens={{
					Inbox: { list: nav => <Inbox project={id} client={live} nav={nav} attention={inbox}
						other={other} switchProject={(next, inboxSource) => save({ id: next, from: id, inboxSource })} />, detail },
					Tasks: { list: nav => <TaskList attention={inbox} nav={nav} project={id} client={live} />, detail },
					Queue: id ? { list: nav => <QueueList nav={nav} />, detail } : undefined,
				}} />
		</QueueProvider>
		{switching && <Sheet title="Projects & hosts" close={() => show(false)}>{projects}</Sheet>}
	</>;
}
