import { useLayoutEffect, useRef, useState } from "react";
import { MoreHorizontalIcon, PlusIcon } from "../../packages/product-ui/src/icons";
import { useCreations } from "./QueueEditor";
import { useQueueEdits } from "./FileScreens";
import { LaneSheets, QueueFeedback, useLaneEditor } from "./LaneEditor";
import { Confirmation } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useView, type Anchor } from "./Workspace";
import { TextField } from "./WorkFields";
import type { Detail, Navigation } from "./Shell";
import { impact } from "./queueActions";
import { QueueRow } from "./QueueRow";
import { itemTitle, queueState, type Queue, type Summary } from "./queue";
import { useQueue } from "./useQueue";
import "./queue.css";

export function LaneOverview() {
	const { project, state, view } = useQueue()!;
	const { edit } = useLaneEditor();
	return <ReadingPane scope={{ project, form: "lane-overview" }} label="Lane overview">
		<section>
			<div className="queue-bar"><h2>Lane overview</h2>
				<button className="ghost" disabled={!view || view.lanes.length >= 16} onClick={() => edit()}><PlusIcon />Add lane</button></div>
			{state?.lanes.map(({ lane, active, drafts, items }) =>
				<section className="lane-summary" key={lane.id} data-anchor={lane.id}>
					<div className="queue-bar"><strong>{lane.name}</strong><small>{lane.paused && "Paused · "}{active.length} / {lane.maxConcurrency} active</small></div>
					<progress aria-label={lane.name + " capacity"} value={Math.min(active.length, lane.maxConcurrency)} max={lane.maxConcurrency} />
					<div className="queue-bar"><small>{items.length} items · {drafts} draft</small>
						<button className="ghost" aria-label={"Edit " + lane.name} onClick={() => edit(lane)}>Edit lane</button></div>
				</section>)}
			<p>Open an item to inspect its brief, dependencies and lead. Paused lanes keep their active work.</p>
		</section>
	</ReadingPane>;
}

function QueueControl({ view }: { view: Queue }) {
	const { state, ready, submit } = useQueue()!;
	const [request, set] = useState<{ view: Queue; retry?: boolean }>();
	const review = request?.view;
	const action = view.queue.running ? "Stop queue" : "Start queue";
	const snapshot = review && queueState(review);
	const paused = snapshot?.lanes.filter(l => l.lane.paused).length;
	const changed = review && impact(review, request.retry) !== impact(view, request.retry);
	return <>
		<div className="queue-bar">
			<strong className={"task-status " + (view.queue.running ? "working" : "attention")}>{state?.label}</strong>
			<button className="secondary" disabled={!ready || state?.shutdown} onClick={() => set({ view })}>{action}</button>
		</div>
		{state?.stopping && <p role="status">Restart waits for the host to finish stopping active teams. Their slots stay occupied.</p>}
		{state?.followupFailure ? <p role="alert">{itemTitle(state.followupFailure)} · {state.followupFailure.error}
			{" "}Review the follow-up on Desktop before restarting.</p> :
			!view.queue.running && view.hasMore ? <p role="status">History is incomplete. This phone can’t confirm whether unlisted follow-up teams stopped.</p> :
			!view.queue.running && !!state?.followups.length && <p role="status">This phone can’t confirm whether follow-up teams stopped. Check their leads in History.</p>}
		{view.queue.error && <>
			<p role="alert">{view.queue.error}</p>
			{!state?.shutdown && <button className="secondary" disabled={!ready} onClick={() => set({ view, retry: true })}>Retry queue</button>}
		</>}
		{review && snapshot && <Confirmation title={request.retry ? "Retry queue?" : review.queue.running ? "Stop the queue?" : "Start the queue?"}
			confirmLabel={request.retry ? "Retry queue" : review.queue.running ? "Stop queue" : "Start queue"} disabled={!ready || changed || state?.shutdown}
			cancel={() => set(undefined)} confirm={() => { set(undefined); void submit({ kind: "toggle", ...request }); }}>
			{snapshot.active.length} active {snapshot.active.length === 1 ? "slot" : "slots"}
			{!!snapshot.followups.length && " · " + snapshot.followups.length + " follow-up " + (snapshot.followups.length === 1 ? "team" : "teams")}
			{" · "}{snapshot.pending} pending · {paused} {paused === 1 ? "lane" : "lanes"} paused.
			{review.hasMore && <span className="queue-team">Counts cover listed work only. Unlisted follow-up teams may be affected.</span>}
			{request.retry ? (review.queue.running ? " Clearing the queue error can start eligible work." : " Retry while keeping the queue stopped.") :
				review.queue.running ? " Ask all active leads, agents and reviewers to stop. Teams keep their slots for restart. Pause a lane to prevent new starts only." :
				" Resume teams stopped by the queue and allow eligible starts. Held tasks keep their slots. Drafts and paused lanes stay as they are."}
			{snapshot.active.map(i => <span className="queue-team" key={i.id}>{itemTitle(i)} · {i.leadSessionId || i.phase}</span>)}
			{!!snapshot.followups.length && <>
				<span className="queue-team">Follow-ups use no lane slots. {request.retry ? "Retry keeps the current queue state." : review.queue.running ?
					"Stopping also asks these teams to stop." : "Starting may resume these teams."}</span>
				{snapshot.followups.map(i => <span className="queue-team" key={i.id}>{itemTitle(i)} · {i.leadSessionId || i.id}</span>)}
			</>}
			{changed && " Queue changed. Close and review again."}
		</Confirmation>}
	</>;
}

const pageSize = 30;

export function QueueList({ nav }: { nav: Navigation }) {
	const { project, client, query, state, view, refresh, busy, incompatible, epoch } = useQueue(true)!;
	const { edit, show } = useLaneEditor();
	const [creations] = useCreations(project);
	const [edits] = useQueueEdits(project);
	const [tab, select] = useView({ project, form: "queue" }, "tab", "Lanes");
	const scope = { project, form: "queue-" + tab };
	const [search, find] = useView(scope, "search", "");
	const [, setAnchor] = useView<Anchor | undefined>(scope, "anchor", undefined);
	const [pages, more] = useView<Record<string, number>>(scope, "pages", {});
	const term = search.trim().toLowerCase();
	const matches = (i: Summary) => !term || [i.title, i.id, i.promptPreview, i.leadSessionId, i.category, i.outcome, i.taskGroupId]
		.some(s => s?.toLowerCase().includes(term));
	const filtered = (tab === "History" ? state?.history : state?.alerts)?.filter(matches) ?? [];
	const missing = view && !query.error ? edits.filter(e => !view.items.some(i => i.id === e.item)) : [];
	const visibleItems = (name: string, items: Summary[]) => term && !name.toLowerCase().includes(term) ? items.filter(matches) : items;
	const previous = useRef(nav.route.detail);
	const [returnTo, setReturnTo] = useState<Extract<Detail, { kind: "item" }>>();
	const target = useRef<HTMLButtonElement>(null);
	useLayoutEffect(() => {
		const prior = previous.current;
		previous.current = nav.route.detail;
		setReturnTo(nav.route.page === "Queue" && !nav.route.detail && prior?.kind === "item" ? prior : undefined);
	}, [nav.route]);

	// The host acknowledges a move before the destination lane refreshes.
	// Keep the item identity until that read finishes or the user moves on.
	const refreshing = !!client && !query.error && (busy || !!query.loading || query.value?.epoch !== epoch);
	useLayoutEffect(() => {
		if (!returnTo || !refreshing) return;
		const cancel = () => setReturnTo(undefined);
		const events = ["focusin", "pointerdown", "keydown", "wheel"] as const;
		for (const event of events) document.addEventListener(event, cancel, true);
		return () => {
			for (const event of events) document.removeEventListener(event, cancel, true);
		};
	}, [returnTo, refreshing]);
	useLayoutEffect(() => {
		if (!returnTo || nav.route.detail || refreshing) return;
		if (!target.current && tab === "Lanes") {
			for (const { lane, items } of state?.lanes ?? []) {
				const index = visibleItems(lane.name, items).findIndex(isTarget);
				const page = Math.floor(index / pageSize) + 1;
				if (page > (pages[lane.id] || 1)) {
					more({ ...pages, [lane.id]: page });
					return;
				}
			}
		}
		if (target.current) {
			const row = target.current;
			row.scrollIntoView?.({ block: "nearest" });
			// A reorder can put this row at the old anchor's offset without
			// a scroll event. Pin it before the reading pane observes the move.
			const pane = row.closest(".reading");
			if (pane) setAnchor({ item: returnTo.item, top: pane.scrollTop,
				offset: row.getBoundingClientRect().top - pane.getBoundingClientRect().top });
			row.focus({ preventScroll: true });
		}
		setReturnTo(undefined);
	});
	function isTarget(item: Summary) {
		return item.id === returnTo?.item && (!returnTo.createdAt || item.createdAt === returnTo.createdAt);
	}
	function rows(items: Summary[], key: string) {
		const count = (pages[key] || 1) * pageSize;
		return <>{items.slice(0, count).map((i, index) =>
			<QueueRow key={i.id} ref={isTarget(i) ? target : undefined} item={i} nav={nav} order={tab === "Lanes" && !term ? index + 1 : undefined} />)}
			{items.length > count && <button className="secondary" onClick={() => more({ ...pages, [key]: count / pageSize + 1 })}>
				Show more · {items.length - count} remaining</button>}</>;
	}
	return <>
		<div className="bar queue-heading">
			<h1>Work queue</h1>
			<button className="ghost" disabled={!view} onClick={() => show(true)}>Manage lanes</button>
			<button className="ghost" aria-label="Refresh queue" disabled={!client || busy} onClick={refresh}>
				<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
					<path d="M20 10a8 8 0 1 0-1 7M20 4v6h-6" /></svg></button>
		</div>
		<ReadingPane scope={scope} ordered label="Queue briefs">
			<section className="queue-list">
				<QueryState query={query} name="the work queue" />
				{!client && !view && <p>Reconnect to load the work queue.</p>}
				<QueueFeedback />
				{view && state && <>
					<QueueControl view={view} />
					<button disabled={incompatible} onClick={() => nav.open({ kind: "brief", lane: "" })}><PlusIcon />Work item</button>
					{creations.map(c => <button key={c.draft} className="secondary"
						onClick={() => nav.open({ kind: "brief", lane: c.lane, origin: c.draft })}>
						Continue phone draft · {view.lanes.find(l => l.id === c.lane)?.name || (c.draft === "orchestrator" ? "Orchestrator" : project)}
					</button>)}
					<small>{state.active.length} active · {state.pending} pending · {state.drafts} draft</small>
					{view.hasMore && <small>Showing the first {view.items.length} items from the host. Counts and search cover these items only.</small>}
					<div className="tabs" role="group" aria-label="Queue view">
						{["Lanes", "History", "Needs you"].map(t => <button key={t} aria-pressed={tab === t} onClick={() => select(t)}>
							{t}{t === "Needs you" && !!state.alerts.length && " (" + state.alerts.length + ")"}</button>)}
					</div>
					<TextField key={tab} scope={scope} label={tab === "Needs you" ? "Search alerts" : "Search " + tab.toLowerCase()} placeholder="Title, ID, category or brief"
						maxLength={160} value={search} change={s => { setAnchor(undefined); more(undefined); find(s); }} />
					{missing.map(e => <button className="secondary" key={e.item} disabled={!client}
						onClick={event => nav.select({ kind: "item", item: e.item, revision: e.revision, edit: true }, event.currentTarget)}>
						Open phone copy · {e.item} · Revision {e.revision}</button>)}
					{tab === "Lanes" ? <>
						{state.lanes.map(({ lane, items, active }) => {
							const visible = visibleItems(lane.name, items);
							return <section className="queue-lane" key={lane.id}>
								<div className="queue-bar" data-anchor={"lane-" + lane.id}>
									<div><h2>{lane.name}</h2><small>{lane.paused && <b className="queue-alert">Paused · </b>}
										{active.length} / {lane.maxConcurrency} active · {items.length} items</small></div>
									<button className="ghost" disabled={incompatible} onClick={() => nav.open({ kind: "brief", lane: lane.id })}>New draft</button>
									<button className="ghost" aria-label={lane.name + " lane options"} onClick={() => edit(lane)}><MoreHorizontalIcon /></button>
								</div>
								{visible.length ? rows(visible, lane.id) : <p>{items.length ? "No matches." : "Empty lane"}</p>}
							</section>;
						})}
						<button className="secondary" disabled={view.lanes.length >= 16} onClick={() => edit()}><PlusIcon />New lane</button>
						{view.lanes.length >= 16 && <small>Maximum of 16 lanes reached.</small>}
					</> : filtered.length ? rows(filtered, tab) :
						<p>{term ? "No matches." : tab === "History" ? "No completed or cancelled items." : "No item alerts."}</p>}
				</>}
			</section>
		</ReadingPane>
		<LaneSheets />
	</>;
}
