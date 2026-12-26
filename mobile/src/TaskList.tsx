import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronIcon, XIcon } from "../../packages/product-ui/src/icons";
import { type PairedClient, type Session } from "./client";
import { agent, instance, presentation, sessions, taskRoute, title, types, useLive, type Page, type Query } from "./discovery";
import { ReadingPane, useView } from "./Workspace";
import { decisionReady, permitted } from "./run";
import { ready, readRun, workflow } from "./planning";
import { useQueue } from "./useQueue";
import { QueueRow } from "./QueueRow";
import { Sheet } from "./Surface";
import type { Navigation } from "./Shell";

const statuses = ["All", "Needs you", "Active", "On hold", "Completed", "Archived"];
const defaults = { status: "All", type: "", group: "", search: "" };
type Filters = typeof defaults;

export function QueryState({ query, name }: { query: Query<unknown>; name: string }) {
	const { error, loading, synced } = query;
	if (error) return <p role="alert">{error.unsupported ? "Update AO on the host to load " + name + "." :
		error.failure === "LIMIT" ? "This response is too large for the phone." :
		error.status === 403 ? "Access denied." : "Couldn’t load " + name + "."}
		{synced && " Last synced " + new Date(synced).toLocaleString()}</p>;
	return !synced && loading ? <p role="status">Loading {name}…</p> : null;
}

export function TaskStatus({ row }: { row: Session }) {
	const { label, tone, merged } = presentation(row);
	return <span className={"task-status " + tone}>{label}
		{merged && label !== "Merged" && <span className="merged"> · Merged PR</span>}</span>;
}

function matches(row: Session, filters: Filters, delivered = false) {
	const { needs, closed } = presentation(row);
	const term = filters.search.trim().toLowerCase();
	return (!filters.group || row.taskGroupId === filters.group) && (!filters.type || row.taskType === filters.type) &&
		(filters.status !== "Needs you" || needs || delivered) && (filters.status !== "Active" || !closed) &&
		(filters.status !== "On hold" || row.taskLifecycle === "on_hold") &&
		(filters.status !== "Completed" || row.taskLifecycle === "completed") &&
		(!term || [title(row), row.displayName, row.id, row.issueId, ...row.prs.map(pr => "#" + pr.number)]
			.some(value => value?.toLowerCase().includes(term)));
}

interface Props { project: string; client?: PairedClient; nav: Navigation }
export function TaskList({ project, client, nav }: Props) {
	const scope = { project, form: "tasks" };
	const [filters, save] = useView(scope, "filters", defaults);
	const [sheet, show] = useView(scope, "sheet", false);
	const [selection, select] = useView<number[]>(scope, "selection", []);
	const search = useRef<HTMLInputElement>(null);
	useLayoutEffect(() => {
		if (selection.length && !nav.route.detail && !sheet) {
			search.current?.focus({ preventScroll: true });
			search.current?.setSelectionRange(selection[0], selection[1]);
		}
	}, []);
	const groups = useLive(project ? client : undefined, project, "groups", async (api, signal) => {
		const { body } = await api.read("listTaskGroups", { projectId: project }, signal);
		return new Map(body.groups.filter(g => g.projectId === project).map(g => [g.id, g.name]));
	});
	const needsQueue = !!project && filters.status === "Needs you";
	const queue = useQueue(needsQueue);
	const alerts = needsQueue ? queue?.state?.alerts.filter(i =>
		(!filters.type || i.taskType === filters.type) && (!filters.group || i.taskGroupId === filters.group) &&
		[i.title, i.id, i.promptPreview, i.leadSessionId].some(s => s?.toLowerCase().includes(filters.search.trim().toLowerCase()))) : [];
	const history = filters.status === "Archived";
	const listScope = { project, form: history ? "archive" : "current" };
	const [pages, setPages] = useView(listScope, "pages", 1);
	const [, resetAnchor] = useView(listScope, "anchor", undefined);
	const query = useLive<Page>(client, project, listScope.form, (api, signal, previous) =>
		sessions(api, signal, project, history, pages, previous));
	const [baseline, setBaseline] = useView({ project: "" }, "baseline", 0);
	const [read, mark] = useView<Record<string, number>>({ project: "" }, "seen", {});
	const readKey = (row: Session) => JSON.stringify([project, row.id, row.createdAt]);
	useEffect(() => { if (!baseline) setBaseline(Date.now()); }, [baseline]);
	const rows = query.value?.rows ?? [];
	// Session status and unread activity cannot establish delivery. Inspect
	// open Planning and published workflow leads in bounded batches.
	const [limit, increase] = useState(40);
	const candidates = filters.status === "Needs you" ? rows.filter(row => (row.taskType === "planning" || row.workflowRef) &&
		!presentation(row).closed && matches(row, filters, true)) : [];
	const batchRows = candidates.slice(0, limit);
	// Session readiness can change while the same refresh is scanning the previous rows.
	const scan = batchRows.map(row => [instance(row), row.taskType, row.workflowRef, decisionReady(row)]);
	const attention = useLive(batchRows.length ? client : undefined, project, JSON.stringify(scan),
		async (api, signal) => {
			const delivered = new Set<string>();
			const decisions = new Set<string>();
			let missing = false;
			for (const row of batchRows) {
				signal.throwIfAborted();
				try {
					const task = await workflow(api, row, signal);
					if (ready(task)) delivered.add(instance(row));
					if (row.workflowRef && task.workflowRun && task.lifecycle === "open") {
						const run = await readRun(api, task, signal);
						if (run.steps.some(s => permitted(row, task, run, s))) decisions.add(instance(row));
					}
				} catch { missing = true; }
			}
			return { delivered, decisions, missing };
		});
	const decision = (row: Session) => !!attention.value?.decisions.has(instance(row));
	const delivered = (row: Session) => !!attention.value?.delivered.has(instance(row));
	const visible = rows.filter(row => matches(row, filters, decision(row) || delivered(row)));
	const more = !!query.value?.cursor;
	const active = filters.type || filters.group || filters.search || filters.status !== "All";
	const [batch, setBatch] = useState(0);
	function loadMore() {
		setPages(pages + 1);
		query.refresh();
	}
	// Sparse results (especially general sessions on a busy host) should
	// not look empty. Bound automatic lookahead and offer another batch.
	useEffect(() => {
		if (!client || !more || visible.length || attention.loading || candidates.length > limit || query.loading || query.error || pages >= batch + 5) return;
		const timer = setTimeout(loadMore, 250);
		return () => clearTimeout(timer);
	}, [client, more, visible.length, attention.loading, candidates.length, limit, query.loading, query.error, pages, batch, filters]);
	function update(patch: Partial<Filters>) {
		if (!patch.status || (patch.status === "Archived") === history) resetAnchor(undefined);
		save({ ...filters, ...patch });
	}
	function refresh() {
		client?.invalidate();
	}
	function open(row: Session, trigger: HTMLButtonElement) {
		const id = readKey(row);
		const updated = Date.parse(row.updatedAt);
		if (Number.isFinite(updated)) {
			const entries = Object.entries(read).filter(([key]) => key !== id).slice(-255);
			mark({ ...Object.fromEntries(entries), [id]: updated });
		}
		nav.select(taskRoute(row, decision(row) ? { tab: "Run" } : delivered(row) ? { tab: "Results" } : undefined), trigger);
	}
	const selected = nav.route.detail;
	const names = groups.value;
	const groupLabel = (id: string) => names?.get(id) ?? id;
	return <>
		<div className="bar">
			<h1>{project ? "Tasks" : "General Chat"}</h1>
			{project && <button className="ghost" onClick={() => nav.open({ kind: "brief" })}>New task</button>}
			<button className="ghost" disabled={!client} onClick={refresh} aria-label="Refresh tasks">
				<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
					<path d="M20 10a8 8 0 1 0-1 7M20 4v6h-6" />
				</svg>
			</button>
		</div>
		<div className="task-tools">
			<input type="search" maxLength={160} placeholder="Search title or ID" aria-label="Search tasks" autoComplete="off"
				ref={search} value={filters.search} onChange={e => update({ search: e.target.value })}
				onFocus={e => select([e.currentTarget.selectionStart ?? 0, e.currentTarget.selectionEnd ?? 0])}
				onSelect={e => select([e.currentTarget.selectionStart ?? 0, e.currentTarget.selectionEnd ?? 0])}
				onBlur={() => select(undefined)} />
			<button className="secondary" onClick={() => show(true)}>Filters</button>
		</div>
		<div className="tabs statuses" role="group" aria-label="Task status">
			{["All", "Needs you", "Active", "Archived"].map(status =>
				<button key={status} aria-pressed={filters.status === status} onClick={() => update({ status })}>{status}</button>)}
		</div>
		{active && <button className="ghost clear" aria-label="Clear filters" onClick={() => update(defaults)}>
			<XIcon /><span>{[filters.status, types[filters.type as Session["taskType"]], groupLabel(filters.group), filters.search]
				.filter(Boolean).join(" · ")}</span></button>}
		{sheet && <Sheet title="Filter tasks" close={() => show(false)} actions={<>
			<button className="secondary" onClick={() => update(defaults)}>Clear filters</button>
			<button onClick={() => show(false)}>Show tasks</button>
		</>}>
			<label>Status<select value={filters.status} onChange={e => update({ status: e.target.value })}>
				{statuses.map(s => <option key={s}>{s}</option>)}</select></label>
			{project && <>
				<label>Task type<select value={filters.type} onChange={e => update({ type: e.target.value })}>
					<option value="">All types</option>
					{Object.entries(types).map(([id, label]) => <option value={id} key={id}>{label}</option>)}</select></label>
				<label>Group<select value={filters.group} onChange={e => update({ group: e.target.value })}>
					<option value="">All groups</option>
					{[...new Set([...(names?.keys() ?? []), ...rows.map(row => row.taskGroupId), filters.group])]
						.map(id => id && <option key={id} value={id}>{groupLabel(id)}</option>)}</select></label>
				<QueryState query={groups} name="groups" />
			</>}
		</Sheet>}
		<ReadingPane key={JSON.stringify(filters)} scope={listScope} label="Task list">
			<QueryState query={query} name="tasks" />
			{!client && !query.value && <p>Reconnect to load this list.</p>}
			{needsQueue && queue && <QueryState query={queue.query} name="queue alerts" />}
			{needsQueue && queue?.view?.queue.error && <p role="alert">Queue · {queue.view.queue.error}</p>}
			{alerts?.map(item => <QueueRow key={item.id} nav={nav} item={item} />)}
			{attention.loading && <p role="status">Checking decisions and Planning deliveries…</p>}
			{attention.value?.missing && <p role="alert">Some workflow or Planning results couldn’t be checked. Refresh tasks.</p>}
			{candidates.length > limit && <button className="secondary" onClick={() => increase(limit + 40)}>Check more tasks</button>}
			{query.value && !visible.length && !attention.loading && candidates.length <= limit && !query.loading && !query.error &&
				<p role="status">{more ? "No matches in these pages." : active ? "No matching tasks." :
					project ? "No tasks in this project." : "No general Chat sessions."}</p>}
			{visible.map(row => {
				const id = instance(row);
				const unread = !!baseline && Date.parse(row.updatedAt) > (read[readKey(row)] ?? baseline);
				return <button className="task-row" key={id} data-anchor={id} onClick={event => open(row, event.currentTarget)}
					aria-pressed={selected?.kind === "task" && selected.instance === id}>
					<span className="task-copy">
						<strong>{title(row)}</strong>
						<small>{[row.id, row.taskGroupId && groupLabel(row.taskGroupId), agent(row)].filter(Boolean).join(" · ")}</small>
						<small>{decision(row) ? <span className="task-status attention">Review in Run</span> : delivered(row) ? <span className="task-status attention">Review Planning result</span> : <TaskStatus row={row} />} · {row.prs.length ? "PR #" + row.prs[0].number :
							row.workflowRef || types[row.taskType] || "Chat"}</small>
					</span>
					{unread ? <span className="unread" role="img" aria-label="Unread" /> : <ChevronIcon direction="right" />}
				</button>;
			})}
			{more && <button className="secondary" disabled={!client || query.loading} onClick={() => {
				setBatch(pages); loadMore();
			}}>{query.loading ? "Loading…" : "Load more"}</button>}
		</ReadingPane>
	</>;
}
