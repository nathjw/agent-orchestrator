import { QueryProgress, ReadState } from "./Status";
import { BusyIcon } from "./BusyIcon";
import { Fragment, useEffect, useState } from "react";
import { Archive, ChevronDown, ChevronUp, CircleAlert, CircleCheck, CirclePause, CirclePlay, CircleX, Clock, FileText,
	GitMerge, GitPullRequest, ListChecks, MessageCircle, MessageCircleQuestionMark } from "lucide-react";
import { CheckIcon, ChevronIcon, PlusIcon, XIcon } from "../../packages/product-ui/src/icons";
import { toSessionStatus } from "../../packages/product-ui/src/session-models";
import { type PairedClient, type Session } from "./client";
import { duplicateTitles, instance, listRoute, presentation, sessions, title, types, useLive, type Page, type Query } from "./discovery";
import { ReadingPane, useUnconfirmedReceipt, useView } from "./Workspace";
import { destination, entryKey, labels, type Entry, type InboxQuery } from "./inboxModel";
import { useQueue } from "./useQueue";
import { QueueRow } from "./QueueRow";
import { HeaderOptions, ScreenHeader, Views } from "./Header";
import type { Navigation } from "./Shell";

const section = (row: Session) => row.taskLifecycle === "completed" ? "completed" :
	row.taskLifecycle === "on_hold" ? "onHold" : "active";
const headings = { active: "Active", onHold: "On hold", completed: "Completed" };

const statuses = ["All", "Needs you", "Active", "On hold", "Completed", "Archived"];
const defaults = { status: "All", type: "", group: "", search: "" };
type Filters = typeof defaults;

export function QueryState({ query, name, pane }: { query: Query<unknown>; name: string; pane?: boolean }) {
	const { error, loading, synced } = query;
	if (error) return <p role="alert">{error.unsupported ? "Update AO on the host to load " + name + "." :
		error.failure === "MALFORMED" ? "The host returned invalid data." :
		error.failure === "LIMIT" ? "This response is too large for the phone." :
		error.status === 403 ? "Access denied." : "Couldn’t load " + name + "."}
		{synced && " Last synced " + new Date(synced).toLocaleString()}</p>;
	return !synced && loading ? <QueryProgress pane={pane} label={"Loading " + name + "…"} /> : null;
}

export function TaskStatus({ row }: { row: Session }) {
	const { label, tone, merged } = presentation(row);
	return <span className={"task-status " + tone}>{label}
		{merged && label !== "Merged" && <span className="merged"> · Merged PR</span>}</span>;
}

const decision = (entry?: Entry) => entry?.kind === "gate" || entry?.kind === "inspection";

// Join only requests for this project and instance. Keep Run and Results
// ahead of ordinary conversation entry when several agents need attention.
function taskRequests(project: string, rows: Session[], entries: Entry[] = []) {
	const resolved = new Set(rows.filter(row => row.queueRequestResolved).map(instance));
	const pending = new Map<string, Entry>();
	for (const e of entries) {
		if (e.project !== project || !e.task || e.item || e.status) continue;
		const id = JSON.stringify([e.task, e.created]);
		if (resolved.has(id) && e.agent === e.task && e.agentCreated === e.created &&
			["blocked", "waiting_input", "setup"].includes(e.kind)) continue;
		const current = pending.get(id);
		if (!current || decision(e) || e.kind === "planning" && !decision(current)) pending.set(id, e);
	}
	return pending;
}

// Only the Inbox entry can tie a request to a particular PR. Without
// that pin, prefer a single live PR or summarize ambiguous candidates.
function prCue(prs: Session["prs"], label: string, number?: number) {
	if (number) return "PR #" + number;
	if (!prs.length) return;
	const live = prs.filter(pr => pr.state === "open" || pr.state === "draft");
	if (live.length > 1) return live.length + " live PRs";
	if (live.length) return "PR #" + live[0].number;
	if (prs.length > 1) return prs.length + " PRs";
	const pr = prs[0];
	return pr.state === "merged" ? <span className="merged">{label !== "Merged" && "Merged "}PR #{pr.number}</span> :
		"PR #" + pr.number;
}

// Decorate the resolved row label, never a lower-priority PR or activity.
function taskDecoration(row: Session, { label, tone }: ReturnType<typeof presentation>, action: string | undefined, merged: boolean) {
	if (action || tone === "attention") return { Icon: row.projectId ? CircleAlert : MessageCircleQuestionMark, color: "attention" };
	if (merged || label === "Merged") return { Icon: GitMerge, color: "merged" };
	if (label === "Awaiting review" || label === "Review pending") {
		return { Icon: row.projectId && row.prs.length ? GitPullRequest : FileText, color: "review" };
	}
	if (label === "Queue item cancelled") return { Icon: CircleX, color: "" };
	if (label === "On hold") return { Icon: CirclePause, color: "" };
	if (label === "Completed") return { Icon: CircleCheck, color: row.projectId ? "" : "completed" };
	if (label === "Archived") return { Icon: Archive, color: "" };
	if (tone === "working") return { Icon: BusyIcon, color: "working" };
	return label === "Idle" ? { Icon: row.projectId ? MessageCircle : CirclePlay, color: "idle" } : { Icon: Clock, color: "" };
}

function chatLabel(label: string) {
	if (label === "Queue item cancelled") return "Cancelled";
	if (label === "Input needed" || label === "Input Needed") return "Needs you";
	return label;
}

// Older hosts may also return project workers. Rank only loaded chat leads,
// after joining live requests, preserving discovery order within each tier.
function chatRank({ row, status, entry }: { row: Session; status: ReturnType<typeof presentation>; entry?: Entry }) {
	if (section(row) === "completed") return 4;
	if (section(row) === "onHold") return 3;
	if (entry || status.needs) return 0;
	return status.tone === "working" ? 1 : 2;
}

function matches(row: Session, filters: Filters, status: ReturnType<typeof presentation>, request?: Entry) {
	const term = filters.search.trim().toLowerCase();
	return (!filters.group || row.taskGroupId === filters.group) && (!filters.type || row.taskType === filters.type) &&
		(filters.status !== "Needs you" || status.needs || request) && (filters.status !== "Active" || !status.closed) &&
		(filters.status !== "On hold" || row.taskLifecycle === "on_hold") &&
		(filters.status !== "Completed" || row.taskLifecycle === "completed") &&
		(!term || [title(row), row.displayName, row.id, row.issueId, ...row.prs.map(pr => "#" + pr.number)]
			.some(value => value?.toLowerCase().includes(term)));
}

interface Props { attention: InboxQuery; project: string; client?: PairedClient; nav: Navigation }
export function TaskList({ project, client, nav, attention }: Props) {
	const scope = { project, form: "tasks" };
	const [filters, save] = useView(scope, "filters", defaults);
	const groups = useLive(project ? client : undefined, project, "groups", async (api, signal) => {
		const { body } = await api.read("listTaskGroups", { projectId: project }, signal);
		return new Map(body.groups.filter(g => g.projectId === project).map(g => [g.id, g.name]));
	});
	const needs = filters.status === "Needs you";
	const needsQueue = !!project && needs;
	const queue = useQueue(needsQueue);
	const alerts = needsQueue ? queue?.state?.alerts.filter(i =>
		(!filters.type || i.taskType === filters.type) && (!filters.group || i.taskGroupId === filters.group) &&
		[i.title, i.id, i.promptPreview, i.leadSessionId].some(s => s?.toLowerCase().includes(filters.search.trim().toLowerCase()))) ?? [] : [];
	const history = filters.status === "Archived";
	const listScope = { project, form: history ? "archive" : "current" };
	const [pages, setPages, currentPages] = useView(listScope, "pages", 1);
	const [, resetAnchor] = useView(listScope, "anchor", undefined);
	const query = useLive<Page>(client, project, listScope.form, (api, signal, previous) =>
		sessions(api, signal, project, history, currentPages, previous));
	const [baseline, setBaseline] = useView({ project: "" }, "baseline", 0);
	const [read, mark] = useView<Record<string, number>>({ project: "" }, "seen", {});
	const readKey = (row: Session) => JSON.stringify([project, row.id, row.createdAt]);
	useEffect(() => { if (!baseline) setBaseline(Date.now()); }, [baseline]);
	// Inbox can reprioritize chats independently of the session snapshot.
	// Hold the displayed order, but keep request destinations live so
	// ReadingPane can reject a removed or retargeted button.
	const [press, setPress] = useState<{ id: number; rows: Session[]; order?: Map<string, number> }>();
	useEffect(() => {
		if (!press) return;
		let frame = 0;
		const cancel = () => setPress(undefined);
		const release = (event: PointerEvent) => {
			if (event.pointerId !== press.id) return;
			// Chromium still has to dispatch mouseup and click after pointerup.
			// Moving the button during capture can swallow the click entirely.
			if (press.order && event.type === "pointerup") frame = requestAnimationFrame(cancel);
			else cancel();
		};
		window.addEventListener("pointerup", release, true);
		window.addEventListener("pointercancel", release, true);
		window.addEventListener("blur", cancel);
		return () => {
			cancelAnimationFrame(frame);
			window.removeEventListener("pointerup", release, true);
			window.removeEventListener("pointercancel", release, true);
			window.removeEventListener("blur", cancel);
		};
	}, [press]);
	const latest = query.value?.rows ?? [];
	const identities = press && new Set(latest.map(instance));
	const rows = press && identities && identities.size === press.rows.length && press.rows.every(row => identities.has(instance(row)))
		? press.rows : latest;
	const pending = taskRequests(project, rows, attention.currentRows);
	const blockers = new Map(alerts.filter(item => item.phase === "blocked").map(item => [item.id, item]));
	const duplicates = duplicateTitles(rows.map(title));
	const visible = rows.flatMap(row => {
		const status = presentation(row);
		const id = instance(row);
		const entry = row.statusReadiness === "ready" && !status.closed ? pending.get(id) : undefined;
		// A queue blocker can also leave a generic activity flag on its lead.
		// Keep any independent request and never infer absence from a partial Inbox.
		const blocker = row.queueBlockerId && blockers.get(row.queueBlockerId);
		if (blocker && blocker.leadSessionId === row.id && Date.parse(blocker.createdAt) <= Date.parse(row.createdAt) &&
			!entry && !row.taskCostLimitReached && query.verified && queue?.confirmed && attention.complete) return [];
		return matches(row, filters, status, entry) ? [{ row, id, status, entry }] : [];
	});
	const more = !!query.value?.cursor;
	const active = filters.type || filters.group || filters.search || filters.status !== "All";
	const partial = more || needs && (attention.value?.more || queue?.view?.hasMore);
	const unknown = !query.verified || needs && (attention.stale || needsQueue && !queue?.confirmed);
	const total = visible.length + alerts.length;
	const grouped = !active;
	if (!project && !history) {
		const order = rows === press?.rows ? press.order : undefined;
		visible.sort((a, b) => order ? (order.get(a.id) ?? order.size) - (order.get(b.id) ?? order.size) :
			chatRank(a) - chatRank(b));
	}
	const totals = query.value?.counts ?? { active: 0, onHold: 0, completed: 0 };
	if (!query.value?.counts) for (const { row } of visible) totals[section(row)]++;
	const stopping = needsQueue && queue?.state && (queue.state.shutdown ||
		!queue.view?.queue.running && queue.state.followups.length > 0 ||
		queue.state.active.some(item => item.cancelRequested || item.phase === "stopping"));
	const incomplete = needs && (!attention.complete || needsQueue &&
		(queue?.view?.hasMore !== false || queue.view.queue.error || stopping));
	const unverified = needs && rows.some(row => !presentation(row).closed &&
		(row.statusReadiness !== "ready" || row.status === "no_signal" || toSessionStatus(row.status) === "unknown" ||
			row.taskOperationId || row.taskAgentStopPending));
	const count = query.value ? total + (partial ? "+" : "") + (unknown || unverified ? "?" : "") : query.error || !client ? "?" : "…";
	const empty = !total && !unknown && !partial && !incomplete && !unverified;
	const needsOnly = needs && !filters.type && !filters.group && !filters.search;
	const inboxOnly = needsOnly && empty && (pending.size > 0 || attention.currentRows?.some(e => e.project === project && !e.task));
	const clear = needsOnly && empty && !inboxOnly;
	const receipt = useUnconfirmedReceipt(clear ? project : undefined, clear ? new Set(rows.map(instance)) : undefined);
	const caughtUp = clear && !receipt;
	const [batch, setBatch] = useState(0);
	// Sparse-filter lookahead is passive too. A tap can join that page
	// and authorize the next batch without skipping a cursor.
	const paging = query.loading && batch === query.value?.pages && pages > batch;
	function loadMore() {
		if (!query.verified || !query.value?.cursor || paging) return;
		setPages(query.value.pages + 1);
		query.refreshIfIdle();
	}
	// Sparse results (especially general sessions on a busy host) should
	// not look empty. Bound automatic lookahead and offer another batch.
	useEffect(() => {
		if (!client || !more || visible.length || query.loading || query.error || pages >= batch + 5) return;
		const timer = setTimeout(loadMore, 250);
		return () => clearTimeout(timer);
	}, [client, more, visible.length, query.loading, query.error, pages, batch, filters]);
	function update(patch: Partial<Filters>) {
		if (!patch.status || (patch.status === "Archived") === history) resetAnchor(undefined);
		save({ ...filters, ...patch });
	}
	function refresh() {
		// A failed Load more leaves a larger window but an obsolete cursor.
		return Promise.all([query.refreshFromHead(), groups.refreshIfIdle(), attention.refreshIfIdle(),
			needsQueue && queue?.query.refreshIfIdle()]);
	}
	function open(row: Session, entry: Entry | undefined, trigger: HTMLButtonElement) {
		const target = entry?.kind === "user_input" || entry?.kind === "approval"
			? destination(entry) : listRoute(row, decision(entry), entry?.kind === "planning");
		if (!target) return;
		// The click has its destination. Back can restore the list before
		// the next frame, so release any order held for this press now.
		setPress(undefined);
		const id = readKey(row);
		const updated = Date.parse(row.updatedAt);
		if (Number.isFinite(updated)) {
			const entries = Object.entries(read).filter(([key]) => key !== id).slice(-255);
			mark({ ...Object.fromEntries(entries), [id]: updated });
		}
		nav.select(target, trigger);
	}
	const selected = nav.route.detail;
	const names = groups.value;
	const groupLabel = (id: string) => names?.get(id) ?? id;
	const newChat = () => nav.open({ kind: "newChat" });
	const view = filters.status === "All" ? project ? "Tasks" : "General Chat" : filters.status;
	const singular = project ? "task" : "chat";
	const plural = singular + "s";
	const noun = !project && count === "1" ? singular : plural;
	const summary = [filters.status !== "All" && filters.status, types[filters.type as Session["taskType"]],
		groupLabel(filters.group), filters.search].filter(Boolean).join(" · ");
	return <>
		<ScreenHeader compact={!!project} title={view} info={<small>{count} matching {noun}{summary && " · " + summary}</small>}
			search={{ scope, exclusive: true, label: "Search " + plural, value: filters.search, change: search => update({ search }) }}
			action={project ? { label: "New task", icon: <PlusIcon />, run: () => nav.open({ kind: "brief" }) } :
				{ label: "New chat", icon: <PlusIcon />, run: newChat }}>
			<Views label={project ? "Task status" : "Chat status"} tabs={statuses} current={filters.status} select={status => update({ status })} />
			<HeaderOptions>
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
				{active && <button className="ghost" onClick={() => update(defaults)}>Clear filters</button>}
				{project && <button className="ghost">Show tasks</button>}
			</HeaderOptions>
		</ScreenHeader>
		{active && !caughtUp && <button className="ghost clear" aria-label="Clear filters" aria-description={summary} onClick={() => update(defaults)}>
			<XIcon /><span>{summary}</span></button>}

		<ReadingPane key={JSON.stringify(filters)} scope={listScope} label={project ? "Task list" : "Chat list"} refreshLabel={plural} refresh={refresh} ordered>
			<QueryState query={query} pane={!needs} name={plural} />
			{client && query.error && !query.error.unsupported && <button className="ghost" onClick={refresh}>Retry</button>}
			{needsQueue && queue && <QueryState query={queue.query} name="queue alerts" />}
			{needsQueue && queue?.view?.queue.error && <p role="alert">Queue · {queue.view.queue.error}</p>}
			{needsQueue && queue?.view?.hasMore && <p role="status">Partial queue · Only listed alerts are included.</p>}
			{!total && stopping && <p role="status">Stop unconfirmed. Check Queue for the latest status.</p>}
			{needs && !total && unverified && <p role="status">Some {singular} statuses are unconfirmed.</p>}
			{alerts.map(item => <QueueRow key={JSON.stringify([item.id, item.createdAt])} nav={nav} item={item} />)}
			{needs && <QueryState query={attention} name="Inbox" />}
			{needs && attention.previous && <button className="inline-action" aria-busy={attention.paging}
				data-destination={JSON.stringify(["requests", project, "previous", attention.value?.pages])}
				disabled={!attention.verified || attention.paging} onClick={attention.previous}><ChevronUp />Earlier requests</button>}
			{needs && attention.value?.more && <button className="inline-action" aria-busy={attention.paging}
				data-destination={JSON.stringify(["requests", project, "more", attention.value?.pages])}
				disabled={!attention.verified || attention.paging} onClick={attention.more}><ChevronDown />Check more requests</button>}
			{receipt && <p role="status">Receipt unconfirmed. Check the {singular} on this phone.</p>}
			{inboxOnly && <p role="status">Check Inbox for other open requests{project && " in this project"}.</p>}
			{caughtUp && <section className="tasks-clear" role="status">
				<CheckIcon />
				<h2>You’re all caught up</h2>
				<p>No {plural} need your attention.</p>
				<button className="secondary" data-destination="all-tasks" onClick={() => update(defaults)}>
					<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5">
						<path d="M3 5h2m3 0h13M3 12h2m3 0h13M3 19h2m3 0h13" />
					</svg>All {plural}
				</button>
			</section>}
			{query.value && !total && !unknown && !clear && !inboxOnly && (empty || more) &&
				(!project && !active && !more ? <section className="empty-chats">
					<h2>Start a conversation</h2>
					<p>Chat directly on this host without a project.</p>
					<button className="ghost" onClick={newChat}><span><PlusIcon />New chat</span></button>
				</section> : more ? <p role="status">No matches in these pages.</p> :
					<ReadState pane icon={ListChecks} label={active ? "No matching " + plural + "." :
						"No tasks in this project. Use New task to get started."} />)}
			{visible.map(({ row, id, status, entry }, index) => {
				const bucket = section(row);
				const start = grouped && (!index || section(visible[index - 1].row) !== bucket);
				const unread = !!baseline && Date.parse(row.updatedAt) > (read[readKey(row)] ?? baseline);
				const action = entry && (decision(entry) ? "Review decision" : labels[entry.kind]);
				const name = title(row);
				const { label } = status;
				const group = row.taskGroupId && !filters.group && names?.get(row.taskGroupId);
				const pr = !!project && prCue(row.prs, action || label, entry?.number);
				const merged = !!project && !action && label === "Completed" && row.prs.length === 1 && row.prs[0].state === "merged";
				const cue = project && (pr || group || types[row.taskType] || "Chat");
				const state = action || (project ? label : chatLabel(label));
				const { Icon, color } = taskDecoration(row, status, action, merged);
				return <Fragment key={id}>
					{start && <h2 className="task-bucket">{headings[bucket]} <span>{totals[bucket]}{!query.value?.counts && more && "+"}</span></h2>}
					<button className={"task-row session-row" + (project ? "" : " chat-row")} data-anchor={id} data-destination={entry && entryKey(entry)}
						onPointerDown={event => {
							if ((grouped || !project) && event.isPrimary) setPress({
								id: event.pointerId, rows,
								order: project || history ? undefined : new Map(visible.map(({ id }, index) => [id, index])),
							});
						}}
						onClick={event => open(row, entry, event.currentTarget)}
						aria-pressed={selected?.kind === "task" && selected.instance === id}>
						<Icon aria-hidden="true" className={"task-status " + color} strokeWidth={1.75} />
						<span className="task-copy">
							<strong title={name}>{name}</strong>
							<small>
								<span className={merged ? "sr-only" : "task-status " + color}>{state}</span>
								{merged ? <span className="merged">Merged #{row.prs[0].number}</span> : cue &&
									<span className={grouped && !pr ? "sr-only" : undefined}> · {cue}</span>}
								{name !== row.id && <span className={duplicates.has(name) ? undefined : "row-id"}> · {row.id}</span>}
							</small>
						</span>
						{unread && <span className="unread" role="img" aria-label="Unread" />}
						<ChevronIcon direction="right" />
					</button>
				</Fragment>;
			})}
			{more && <button className="inline-action" data-destination={JSON.stringify(["more", listScope, query.value?.pages])}
				disabled={!query.verified || paging} aria-busy={paging} onClick={() => {
				setBatch(query.value!.pages); loadMore();
			}}><ChevronDown />Load more</button>}
		</ReadingPane>
	</>;
}
