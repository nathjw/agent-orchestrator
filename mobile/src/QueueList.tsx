import { ActionRow } from "./ActionRow";
import { Bell, Check, ChevronDown, FilePenLine, CircleAlert, CirclePlay, CircleStop, Clock, History, Kanban, Layers, ListPlus, Pencil } from "lucide-react";
import { useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronIcon, MoreHorizontalIcon, PlusIcon } from "../../packages/product-ui/src/icons";
import { useCreations } from "./QueueEditor";
import { useQueueEdits } from "./FileScreens";
import { LaneSheets, QueueFeedback, useLaneEditor } from "./LaneEditor";
import { Confirmation, Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useView, type Anchor } from "./Workspace";
import { Connection, HeaderOptions, ScreenHeader } from "./Header";
import type { Detail, Navigation } from "./Shell";
import { impact } from "./queueActions";
import { itemRoute, QueueRow } from "./QueueRow";
import { itemTitle, queueState, type Lane, type Queue, type Summary } from "./queue";
import { useQueue, useQueueFocus } from "./useQueue";
import "./queue.css";

function QueueStatus({ label }: { label: string }) {
	const pending = label === "Starting" || label === "Stopping";
	const Icon = label === "Running" ? CirclePlay : label === "Stopped" ? CircleStop : pending ? Clock : CircleAlert;
	const tone = label === "Running" ? " working" : label === "Stopped" ? "" : pending ? " pending" : " attention";
	return <span className={"queue-status" + tone}><Icon /><span>{label}</span></span>;
}

function QueueControl({ view }: { view: Queue }) {
	const { state, ready, submit } = useQueue()!;
	const [request, set] = useState<{ view: Queue; retry?: boolean }>();
	const review = request?.view;
	const action = view.queue.running ? "Stop queue" : "Start queue";
	const Icon = view.queue.running ? CircleStop : CirclePlay;
	const snapshot = review && queueState(review);
	const paused = snapshot?.lanes.filter(l => l.lane.paused).length;
	const changed = review && impact(review, request.retry) !== impact(view, request.retry);
	return <>
		<HeaderOptions more section="queue">
			<button className="ghost" disabled={!ready || state?.shutdown} onClick={() => set({ view })}><Icon />{action}</button>
		</HeaderOptions>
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
				review.queue.running ? " Ask active leads, agents and reviewers across all lanes to stop. Teams keep their slots for restart. Pause a lane to prevent new starts only." :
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

function PhoneCopies({ nav, listed, pin }: {
	nav: Navigation; listed: (id: string) => boolean; pin: (node: HTMLElement) => void;
}) {
	const { project, client, view, query } = useQueue()!;
	const [creations] = useCreations(project);
	const [edits] = useQueueEdits(project);
	// Visible host rows already offer Continue phone edits. Keep a separate
	// path for copies outside this view, including removed and paged items.
	const missing = view && !query.error ? edits.filter(e => !listed(e.item)) : [];
	const copies = <div className="action-list">
		{creations.map(c => <ActionRow key={c.draft} icon={<FilePenLine />} disabled={!view}
			onClick={() => nav.open({ kind: "brief", lane: c.lane, origin: c.draft })}>
			Continue phone draft · {view?.lanes.find(l => l.id === c.lane)?.name || (c.draft === "orchestrator" ? "Orchestrator" : project)}
		</ActionRow>)}
		{missing.map(e => <ActionRow icon={<FilePenLine />} key={e.instance} disabled={!client}
			onClick={event => nav.select({ kind: "item", item: e.item, revision: e.revision, edit: true }, event.currentTarget)}>
			Open phone copy · {e.item} · Revision {e.revision}</ActionRow>)}
	</div>;
	const copiesCount = creations.length + missing.length;
	if (!copiesCount && !view) return null;
	return copiesCount > 1 ? <details className="queue-copies" data-anchor-group="">
		<summary data-anchor="phone-copies" onClick={event => pin(event.currentTarget)}>
			Phone copies ({copiesCount})
		</summary>
		{copies}
	</details> : copies;
}

const pageSize = 30;
const firstPages: Record<string, number> = {};

// Keep keyed sections in host and tab order. The wide grid uses one track
// whose height is the largest margin + lane height. Margins never change
// the observed lane sizes. Read all heights before changing any placement.
function arrangeLanes(container: HTMLElement) {
	// Compute even on the cover. A fold can change the column count
	// without changing the individual lane widths.
	if (!container.clientWidth) return;
	const lanes = Array.from(container.querySelectorAll<HTMLElement>(".queue-lane"));
	const heights = lanes.map(lane => lane.getBoundingClientRect().height);
	const ends = [0, 0];
	lanes.forEach((lane, index) => {
		const column = ends[0] <= ends[1] ? 0 : 1;
		lane.style.setProperty("--lane-column", String(column + 1));
		lane.style.setProperty("--lane-top", ends[column] + "px");
		ends[column] += heights[index];
	});
}

export function QueueList({ nav }: { nav: Navigation }) {
	const checking = useContext(Connection).phase === "checking";
	const { project, client, query, state, view, busy, ready, switching, incompatible, epoch } = useQueue(true)!;
	const { edit } = useLaneEditor();
	const full = view && view.lanes.length >= 16;
	const [expanded, expand] = useView({ project, form: "queue" }, "empty", false);
	const [added, reveal] = useState<Lane>();
	const addedHeader = useRef<HTMLDivElement>(null);
	const [tab, select] = useView({ project, form: "queue" }, "tab", "Lanes");
	const [focus, focusLane] = useQueueFocus(project);
	const focused = view?.lanes.find(l => l.id === focus?.id && l.createdAt === focus.createdAt);
	const [options, openOptions] = useState<Lane>();
	const current = options && view?.lanes.find(l => l.id === options.id && l.createdAt === options.createdAt);
	const scope = { project, form: "queue-" + tab, instance: focus?.id, version: focus?.createdAt };
	const browsing = tab === "Lanes";
	const title = focus ? focused?.name ?? (query.verified ? "Lane unavailable" : "Work queue") : browsing ? "Work queue" : tab;
	function choose(next: string, lane?: Lane) {
		focusLane(lane);
		select(next);
	}
	function viewButton(next: string, content: ReactNode, lane?: Lane) {
		const selected = lane ? lane === focused : tab === next && !focus;
		return <button key={lane?.id} className="ghost" aria-label={lane && "Focus " + lane.name}
			aria-pressed={selected} onClick={() => choose(next, lane)}>
			{content}{selected && <Check className="selected-mark" />}
		</button>;
	}
	function create(lane = "", source?: HTMLButtonElement) {
		openOptions(undefined);
		nav.open({ kind: "brief", lane }, source);
	}
	const [search, find] = useView(scope, "search", "");
	const [, clearLaneSearch] = useView({ project, form: "queue-Lanes" }, "search", "");
	const [, setAnchor, currentAnchor] = useView<Anchor | undefined>(scope, "anchor", undefined);
	const [pages, more] = useView<Record<string, number>>(scope, "pages", firstPages);
	const term = search.trim().toLowerCase();
	const matches = (query: string) => (i: Summary) => !query ||
		[i.title, i.id, i.promptPreview, i.leadSessionId, i.category, i.outcome, i.taskGroupId].some(s => s?.toLowerCase().includes(query));
	const filtered = (tab === "History" ? state?.history : state?.alerts)?.filter(matches(term)) ?? [];
	const visibleItems = (name: string, items: Summary[], query = term) =>
		query && !name.toLowerCase().includes(query) ? items.filter(matches(query)) : items;
	function filter(value: string) {
		// A surviving card can move between a column and the full-width list.
		// Keep its offset and enough pages to reach it when search is cleared.
		const id = browsing && currentAnchor()?.item;
		const group = id && state?.lanes.find(g => g.items.some(i => i.id === id));
		const index = group ? visibleItems(group.lane.name, group.items, value.trim().toLowerCase()).findIndex(i => i.id === id) : -1;
		if (index < 0) setAnchor(undefined);
		more(group && index >= pageSize ? { [group.lane.id]: Math.floor(index / pageSize) + 1 } : undefined);
		find(value);
	}
	const groups = (state?.lanes ?? []).filter(g => !focus || g.lane === focused)
		.map(g => ({ ...g, visible: visibleItems(g.lane.name, g.items) }))
		.filter(g => g.visible.length || focused);
	const container = useRef<HTMLDivElement>(null);
	useLayoutEffect(() => {
		const node = container.current;
		if (!node || node.childElementCount < 3) return;
		// Place host changes and newly paged rows before restoring a selection.
		arrangeLanes(node);
		if (typeof ResizeObserver !== "function") return;
		let frame = 0;
		const observer = new ResizeObserver(() => {
			// The reading pane observes its content height. Finish this resize
			// delivery before changing that height.
			cancelAnimationFrame(frame);
			frame = requestAnimationFrame(() => arrangeLanes(node));
		});
		for (const lane of node.children) observer.observe(lane);
		return () => {
			observer.disconnect();
			cancelAnimationFrame(frame);
		};
	}, [view, tab, focus, term, pages, nav.route.detail]);
	const empty = state?.lanes.filter(g => !g.items.length && g.lane.name.toLowerCase().includes(term)) ?? [];
	const allEmpty = !groups.length && !focus && !term;
	useLayoutEffect(() => {
		if (!added || !addedHeader.current) return;
		addedHeader.current.scrollIntoView?.({ block: "nearest" });
		addedHeader.current.querySelector("button")?.focus({ preventScroll: true });
		reveal(undefined);
	}, [added, view]);
	const previous = useRef(nav.route.detail);
	const adjacent = useRef<ReturnType<typeof itemRoute> | undefined>(undefined);
	const limit = (key: string) => (pages[key] || 1) * pageSize;
	// Remember a visible neighbour before a notification can remove the row.
	// Never follow a deleted item into another filter, lane or page.
	useLayoutEffect(() => {
		const selected = nav.route.detail;
		if (selected?.kind !== "item") return;
		if (previous.current !== selected) adjacent.current = undefined;
		const rows = browsing ? groups.flatMap(g => g.visible.slice(0, limit(g.lane.id))) : filtered.slice(0, limit(tab));
		const index = rows.findIndex(i => i.id === selected.item && i.createdAt === selected.createdAt);
		if (index < 0) return;
		const neighbour = rows[index + 1] ?? rows[index - 1];
		adjacent.current = neighbour && itemRoute(neighbour);
	}, [nav.route.detail, view, tab, focus, term, pages]);
	const [returnTo, setReturnTo] = useState<Extract<Detail, { kind: "item" }> & { adjacent?: boolean }>();
	const target = useRef<HTMLButtonElement>(null);
	useLayoutEffect(() => {
		const prior = previous.current;
		previous.current = nav.route.detail;
		// A creation has no source row. A recovery link also has none, but
		// should leave the originating lane, filter and page intact.
		const { page, detail, sourceAnchor, sourceCreated } = nav.route;
		if (nav.deleted && !detail) {
			setReturnTo(adjacent.current && { ...adjacent.current, adjacent: true });
			return;
		}
		setReturnTo(page === "Queue" && !detail && prior?.kind === "item" &&
			(prior.fromCreation || sourceAnchor === prior.item && sourceCreated === prior.createdAt) ? prior : undefined);
	}, [nav.route]);

	// Back and disclosure toggles can both change the reading target without
	// scrolling. Pin it before the pane observes the next layout change.
	function pin(node: HTMLElement) {
		const pane = node.closest(".reading");
		if (pane) setAnchor({ item: node.dataset.anchor, top: pane.scrollTop,
			offset: node.getBoundingClientRect().top - pane.getBoundingClientRect().top });
	}

	// The host acknowledges a move before the destination lane refreshes.
	// Keep the item identity until that read finishes or the user moves on.
	const refreshing = !!client && !query.error && (busy || !query.verified || query.value?.epoch !== epoch);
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
		if (!target.current && state && !returnTo.adjacent) {
			// A move can leave a focused lane or a lane-name search. Follow
			// the original instance, even if the new position is on page two.
			const destination = state.lanes.find(g => g.items.some(isTarget));
			if (browsing && destination) {
				if (focus && focused !== destination.lane) { focusLane(destination.lane); return; }
				if (term && !visibleItems(destination.lane.name, destination.items).some(isTarget)) { filter(""); return; }
			}
			const key = browsing ? destination?.lane.id : tab;
			const items = browsing ? groups.find(g => g.lane.id === key)?.visible : filtered;
			const index = items?.findIndex(isTarget) ?? -1;
			const page = Math.floor(index / pageSize) + 1;
			if (key && page > (pages[key] || 1)) {
				more({ ...pages, [key]: page });
				return;
			}
		}
		if (target.current) {
			const row = target.current;
			row.scrollIntoView?.({ block: "nearest" });
			pin(row);
			row.focus({ preventScroll: true });
		}
		setReturnTo(undefined);
	});
	function isTarget(item: Summary) {
		return item.id === returnTo?.item && (!returnTo.createdAt || item.createdAt === returnTo.createdAt);
	}
	function listed(id: string) {
		const contains = (items: Summary[], key: string) => items.some((item, i) => i < limit(key) && item.id === id);
		return browsing ? groups.some(g => contains(g.visible, g.lane.id)) : contains(filtered, tab);
	}
	function rows(items: Summary[], key: string) {
		const count = limit(key);
		return <>{items.slice(0, count).map((i, index) =>
			<QueueRow key={JSON.stringify([i.id, i.createdAt])} ref={isTarget(i) ? target : undefined} item={i} nav={nav} order={tab === "Lanes" && !term ? index + 1 : undefined} />)}
			{items.length > count && <button className="inline-action" onClick={() => more({ ...pages, [key]: count / pageSize + 1 })}>
				<ChevronDown />Show more · {items.length - count} remaining</button>}</>;
	}
	const partial = view?.hasMore;
	function laneStatus(lane: Lane, count: number) {
		if (lane.paused) return "Paused";
		return count + "/" + lane.maxConcurrency + (partial ? " active listed" : " active");
	}
	function laneHeader(lane: Lane, count: number) {
		return <div className="queue-bar" ref={lane.id === added?.id && lane.createdAt === added.createdAt ? addedHeader : undefined} data-anchor={"lane-" + lane.id}>
			<button className="ghost" data-destination={JSON.stringify([focused ? "all" : "focus", lane.id, lane.createdAt])}
				aria-label={focused ? "Show all work" : "Focus " + lane.name}
				aria-description={laneStatus(lane, count)} onClick={() => focusLane(focused ? undefined : lane)}>
				<span role="heading" aria-level={2}>{lane.name}</span>
				<small className={lane.paused ? "queue-alert" : ""}>{laneStatus(lane, count)}</small>
			</button>
			<button className="ghost" data-destination={JSON.stringify(["options", lane.id, lane.createdAt])}
				aria-label={lane.name + " lane options"} onClick={() => openOptions(lane)}><MoreHorizontalIcon /></button>
		</div>;
	}
	const label = state?.shutdown ? state.label : switching ?? (query.verified ? state?.label : undefined);
	return <>
		<ScreenHeader title={title} state={label} indicator={label && <QueueStatus label={label} />} info={state &&
			<small>{partial && "Listed only · "}{state.active.length} active · {state.pending} pending · {state.drafts} draft</small>}
			progress={busy && !switching ? "Updating queue…" : view && client && !query.verified && !query.error ? "Last known queue" : undefined}
			search={{ scope, exclusive: true, label: focused ? "Search " + focused.name : tab === "Needs you" ? "Search alerts" : "Search " + tab.toLowerCase(),
				value: search, change: filter }}
			action={view ? { label: "Work item", icon: <PlusIcon />, disabled: incompatible, run: () => create(focused?.id) } : undefined}>
			<HeaderOptions><div role="group" className="described-views" aria-label="Queue view">
				{viewButton("Lanes", <><Kanban />All work</>)}
				{viewButton("Needs you", <><Bell />Needs you{state && " (" + state.alerts.length + (partial ? " listed" : "") + ")"}</>)}
				{viewButton("History", <><History />History</>)}
				{state && <strong>Focus a lane</strong>}
				{state?.lanes.map(({ lane, items }) => viewButton("Lanes", <>{lane.name}
					<small>{items.length}{partial ? " listed" : items.length === 1 ? " item" : " items"}{lane.paused && " · Paused"}</small>
				</>, lane))}
			</div></HeaderOptions>
			<HeaderOptions more>
				<button className="ghost" disabled={!ready || full} onClick={() => edit()}><ListPlus />Add lane</button>
				{full && <small>Maximum of 16 lanes reached.</small>}
			</HeaderOptions>
		</ScreenHeader>
		{search && <button className="ghost clear" onClick={() => filter("")}><span>Clear search · {search}</span></button>}
		<ReadingPane scope={scope} ordered={browsing ? "groups" : true} label="Queue briefs" refreshLabel="queue" refresh={() => !busy && query.refreshIfIdle()}>
			<section className="queue-list">
				{(client || query.error) && <QueryState query={query} pane name="the work queue" />}
				{!checking && !client && !view && !query.error && <p>Reconnect to load the work queue.</p>}
				<QueueFeedback />
				{view && <QueueControl view={view} />}
				<PhoneCopies nav={nav} listed={listed} pin={pin} />
				{view && state && <>
					{partial && <small>Showing the first {view.items.length} items from the host. Counts and search cover these items only.</small>}
					{/* Keep modal confirmations outside size containment. Older Android
					    WebViews can crash promoting a nested dialog to the top layer. */}
					<section className="queue-work">
						{browsing ? <>
							{groups.length > 0 && <div className="queue-groups" ref={container}>
								{groups.map(({ lane, visible, active }) => <section className="queue-lane" key={lane.id} data-anchor-group="">
									{laneHeader(lane, active.length)}
									{visible.length ? rows(visible, lane.id) : term ? query.verified && <p>No matches.</p> :
										<button className="inline-action" disabled={incompatible} data-anchor={"draft-" + lane.id}
											data-created={lane.createdAt} onClick={event => create(lane.id, event.currentTarget)}>
											<PlusIcon />New draft
										</button>}
								</section>)}
							</div>}
							{query.verified && !groups.length && (focus ? <button className="ghost" onClick={() => focusLane()}>Lane unavailable · Show all work</button> :
								term ? !empty.length && <p>No matches.</p> :
									<p className="queue-empty">{partial ? "No active or pending work listed." : "No work in these lanes."}</p>)}
							{!focus && !!empty.length && <div data-anchor-group="">
								{!allEmpty && <button className="empty-toggle" data-anchor="empty-lanes" aria-expanded={expanded}
									onClick={event => { pin(event.currentTarget); expand(!expanded); }}>
									<Layers />{empty.length} {partial ? (empty.length === 1 ? "lane" : "lanes") + " without listed work" : empty.length === 1 ? "empty lane" : "empty lanes"}
									<ChevronIcon direction={expanded ? "up" : "down"} />
								</button>}
								{(expanded || allEmpty) && <div className="empty-lanes">
									{empty.map(({ lane }) => <div key={lane.id}>{laneHeader(lane, 0)}</div>)}
								</div>}
							</div>}
						</> : filtered.length ? rows(filtered, tab) : query.verified &&
							<p>{term ? "No matches." : tab === "History" ? "No completed or cancelled items." : "No item alerts."}</p>}
					</section>
				</>}
			</section>
		</ReadingPane>
		{options && <Sheet title="Lane options" panel="options" close={() => openOptions(undefined)}>
			<div className="panel-list lane-options">
				<strong>{current?.name ?? options.name}</strong>
				{!current && <p role="alert">Lane unavailable.</p>}
				<button className="ghost" disabled={!current || incompatible} onClick={() => create(options.id)}><PlusIcon />New draft</button>
				<button className="ghost" disabled={!current} onClick={() => { openOptions(undefined); edit(current); }}><Pencil />Edit lane</button>
			</div>
		</Sheet>}
		<LaneSheets created={lane => {
			choose("Lanes");
			clearLaneSearch(undefined);
			expand(true);
			reveal(lane);
		}} />
	</>;
}
