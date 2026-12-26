import { QueueList, LaneOverview } from "./QueueList";
import { QueueProvider } from "./useQueue";
import { BotIcon, ChevronIcon, FileTextIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { Frame, Shell, type Navigation, type Detail } from "./Shell";
import { Sheet, useBack } from "./Surface";
import { ReadingPane, useView } from "./Workspace";
import { sessions, taskRoute, useLive } from "./discovery";
import { QueryState, TaskList } from "./TaskList";
import { Destination, Reference } from "./Destination";
import type { PairedClient } from "./client";
import type { SnapshotData } from "./foreground";
import type { Host } from "./hosts";

interface Props {
	host: Host;
	data: SnapshotData;
	client?: PairedClient;
	manage: () => void;
	reconnect: () => void;
	warning: string;
}

function More({ project, client, nav, switchProject, general }: {
	project: string; client?: PairedClient; nav: Navigation; switchProject: () => void; general: () => void;
}) {
	const lead = useLive(project ? client : undefined, project, "orchestrator", (api, signal) =>
		sessions(api, signal, project, false, 1, undefined, true));
	const row = lead.value?.rows[0];
	return <ReadingPane scope={{ project, form: "more" }} label="Workspace">
		<section>
			<h1>Workspace</h1>
			<button className="secondary" onClick={switchProject}>Projects &amp; hosts</button>
			{project && <>
				<QueryState query={lead} name="the project orchestrator" />
				{row && <button className="secondary" onClick={() => nav.open(taskRoute(row))}>
					<BotIcon />Project orchestrator</button>}
				{lead.value && !row && <p>No active project orchestrator. Start one on Desktop.</p>}
				<button className="secondary" onClick={() => nav.open({ kind: "settings", page: "workflows" })}>
					<FileTextIcon />Published workflows</button>
				<button className="secondary" onClick={() => nav.open({ kind: "settings", page: "usage" })}>Usage &amp; limits</button>
				<button className="secondary" onClick={general}><MessageSquareIcon />General Chat</button>
			</>}
			<button className="secondary" onClick={() => nav.open({ kind: "settings", page: "preferences" })}>Settings</button>
		</section>
	</ReadingPane>;
}

function Projects({ host, data, selected, choose, manage, refresh }: Pick<Props, "data" | "host" | "manage"> & {
	selected?: string; choose: (project: string) => void; refresh: () => void;
}) {
	const [search, set] = useView({ project: "" }, "project-search", "");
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
		{!search && <button className="secondary" onClick={() => choose("")}><MessageSquareIcon />General Chat</button>}
		{!matches.length && <p role="status">{active.length ? "No matching projects." : "No active projects on this host."}</p>}
		{matches.map(p => <button key={p.id} data-anchor={p.id} className="task-row" aria-pressed={p.id === selected} onClick={() => { set(undefined); choose(p.id); }}>
			<span><strong>{p.name || p.id}</strong><small>{p.id}{p.folderMissing ? " · Folder missing" : ""}</small></span>
			<ChevronIcon direction="right" />
		</button>)}
	</div>;
}

export function ProjectHome({ host, data, client, manage, reconnect, warning }: Props) {
	// Undefined is the chooser. The daemon uses the empty project for standalone sessions.
	const [destination, save] = useView<{ id: string; from?: string } | undefined>({ project: "" }, "destination", undefined);
	const [switching, show] = useView({ project: "" }, "switch-project", false);
	const id = destination?.id;
	const current = data.projects.find(p => p.id === id && !p.archivedAt);
	const label = id === "" ? "General Chat" : current?.name || current?.id;
	const live = client?.scope.generation === data.generation && client.scope.handle === host.handle ? client : undefined;
	const landing = id === undefined || !label;
	useBack(() => false, landing);
	const refresh = () => live ? live.invalidate() : reconnect();
	const projects = <Projects host={host} data={data} manage={() => { show(false); manage(); }} selected={id} refresh={refresh}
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
		<Destination key={target.kind} project={id} host={host} client={live} target={target} nav={nav} manage={manage} />;
	const switchProject = () => show(true);
	return <>
		<QueueProvider key={id} project={id} client={live}>
			<Shell host={host} project={{ id, label }} banner={banner} switchContext={switchProject}
				onExit={() => { save(destination?.from ? { id: destination.from } : undefined); return true; }}
				screens={{
					Tasks: { list: nav => <TaskList nav={nav} project={id} client={live} />, detail },
					Queue: id ? { list: nav => <QueueList nav={nav} />, overview: () => <LaneOverview />, detail } : undefined,
					More: { list: nav => <More nav={nav} project={id} client={live} switchProject={switchProject}
						general={() => save({ id: "", from: id })} />, detail },
				}} />
		</QueueProvider>
		{switching && <Sheet title="Projects & hosts" close={() => show(false)}>{projects}</Sheet>}
	</>;
}
