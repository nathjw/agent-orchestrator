import { WorkspaceIcon } from "./WorkspaceIcon";
import { ChevronIcon, MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { ScreenHeader } from "./Header";
import { ReadingPane, useClearView, useView } from "./Workspace";
import { inboxCount, type InboxQuery } from "./inboxModel";
import type { SnapshotData } from "./foreground";
import type { Host } from "./hosts";
import { duplicateTitles } from "./discovery";
import { Reference } from "./Reference";

const scope = { project: "", form: "projects" };

export function useProjectSearch() {
	// The original text field persisted its query. Keep it on recreation,
	// but never let an invisible field filter the list.
	const [query, set] = useView({ project: "" }, "project-search", "");
	const [open, show] = useView(scope, "searching", false);
	return {
		open, query: open ? query : "", set,
		show(value: boolean) {
			if (!value) set(undefined);
			show(value);
		},
	};
}

type Project = SnapshotData["projects"][number];

export function projectNames(projects: Project[]) {
	const name = (p: Project) => p.name.trim() || p.id;
	const duplicate = duplicateTitles(["general chat", ...projects.map(p => name(p).toLowerCase())]);
	return (p: Project) => duplicate.has(name(p).toLowerCase()) && name(p) !== p.id ? name(p) + " · " + p.id : name(p);
}

export function Projects({ host, counts, active, name, selected, missing, choose, manage, refresh, inbox, search }: {
	host: Host; counts: Map<string, number>; active: Project[]; name: (p: Project) => string; selected?: string; missing: boolean;
	inbox: InboxQuery; choose: (project: string) => void; manage: () => void; refresh: () => void;
	search: ReturnType<typeof useProjectSearch>;
}) {
	const clear = useClearView();
	const term = search.query.trim().toLowerCase();
	const priority = (id: string) => id === selected ? 2 : counts.has(id) ? 1 : 0;
	const rows = active.map(p => ({ id: p.id, label: name(p), missingFolder: p.folderMissing }));
	rows.push({ id: "", label: "General Chat", missingFolder: false });
	const matches = rows.filter(p => [p.label, p.id].some(value => value.toLowerCase().includes(term)))
		.sort((a, b) => priority(b.id) - priority(a.id));
	function row(id: string, label: string, missingFolder = false) {
		const count = counts.get(id);
		const current = selected === id;
		return <button key={id} data-anchor={id} className="task-row" aria-pressed={current} onClick={() => {
			if (!current) clear(scope, "anchor");
			choose(id);
		}}>
			{id ? <WorkspaceIcon name="folder" /> : <MessageSquareIcon />}
			<span><strong>{label}</strong>
				{count && <small className="task-status attention">{inboxCount(inbox, count)} {count === 1 && !inbox.value?.more ? "request" : "requests"}</small>}
				{missingFolder && <small>Folder missing</small>}
			</span>
			{current && <small>Current</small>}<ChevronIcon direction="right" />
		</button>;
	}
	return <main className="catalog">
		<ScreenHeader title="Projects &amp; hosts" compact
			search={{ scope, label: "Search projects", value: search.query, change: search.set, exclusive: true }}
			action={{ label: "Manage hosts", icon: <WorkspaceIcon name="server" />, run: manage }} />
		<ReadingPane scope={scope} label="Projects" refresh={refresh}>
			{missing && selected && <Reference host={host} project={selected} reason="This project was removed or archived. Choose another project." />}
			<div className="projects">
				{(!matches.length || !term && !active.length) && <p role="status">{active.length ? "No matching projects." : "No active projects on this host."}</p>}
				{matches.some(p => p.id) && <><h3>{host.label}</h3>
					<div className="row-panel">{matches.filter(p => p.id).map(p => row(p.id, p.label, p.missingFolder))}</div></>}
				{matches.some(p => !p.id) && <><h3>Standalone</h3><div className="row-panel">{row("", "General Chat")}</div></>}
			</div>
		</ReadingPane>
	</main>;
}
