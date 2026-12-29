import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLive, useWriteState } from "./discovery";
import type { PairedClient } from "./client";
import { useView } from "./Workspace";
import { queueState, readQueue, type Item, type Lane, type Summary } from "./queue";
import { applyChange, type DeletedItem, type Outcome, type QueueChange, type RemoveItem } from "./queueActions";
import { matchesQueue, receiptLane, type Receipt } from "./queueNotice";
import type { Detail, Route } from "./Shell";

interface Notice extends Receipt {
	route: Route;
	client: PairedClient;
	continuity: number;
	expires: number;
}
const noticeDuration = 3400;

type ItemTarget = Extract<Detail, { kind: "item" }>;
interface Removal {
	target: ItemTarget;
	client: PairedClient;
	item: Item;
	invalidate: () => void;
}

function useProjectQueue(project: string, client?: PairedClient) {
	const [result, setResult] = useState<Outcome & { item?: Pick<Item, "id" | "createdAt"> }>();
	const [notice, setNotice] = useState<Notice>();
	const visit = useRef<{ route: Route }>(undefined);
	const [busy, setBusy] = useState(false);
	const [transition, setTransition] = useState<string>();
	const [removal, setRemoval] = useState<Removal>();
	const [removed, setRemoved] = useState<Outcome["removed"]>();
	const lock = useRef<AbortController | null>(null);
	const [epoch, advance] = useState(0);
	const [mutation, changed] = useState(0);
	const [missing, setMissing] = useState<PairedClient>();
	const [readers, count] = useState(0);
	const query = useLive(project && readers ? client : undefined, project, "queue", async (api, signal) => ({
		view: await readQueue(api, project, signal), mutation, epoch, subscription: signal,
	}), { projectEventsOnly: true, epoch });
	const snapshot = query.value?.view;
	const reconciled = query.value?.mutation === mutation;
	// Hide cached copies through the acknowledged revision until the list catches up.
	// A fresh snapshot (including a replacement instance) always wins.
	const view = useMemo(() => !snapshot || !removed || reconciled ? snapshot : {
		...snapshot, items: snapshot.items.filter(i => i.id !== removed.id ||
			i.createdAt !== removed.createdAt || i.revision > removed.revision),
	}, [snapshot, removed, reconciled]);
	const state = useMemo(() => view && queueState(view), [view]);
	const incompatible = !!client && client === missing || !!query.error?.unsupported;
	const current = !busy && query.verified && reconciled;
	// A pull or passive read shares this signal. Losing the last reader
	// aborts it even if the paired client stays connected.
	const confirmed = current && query.value?.epoch === epoch && !query.value.subscription.aborted;
	const connected = useWriteState(client) === "ready";
	const ready = connected && !incompatible && current;
	const invalid = notice && (!connected || notice.client !== client || notice.continuity !== client.continuity ||
		!!query.error || !!view && !matchesQueue(notice, view, reconciled));
	useLayoutEffect(() => {
		if (!notice) return;
		const expire = () => setNotice(current => current === notice ? undefined : current);
		const remaining = notice.expires - Date.now();
		if (invalid || remaining <= 0) { expire(); return; }
		const timer = setTimeout(expire, remaining);
		const resume = () => { if (Date.now() >= notice.expires) expire(); };
		document.addEventListener("visibilitychange", resume);
		return () => {
			clearTimeout(timer);
			document.removeEventListener("visibilitychange", resume);
		};
	}, [notice, invalid]);
	useEffect(() => () => lock.current?.abort(), []);
	function refresh() {
		advance(n => n + 1);
	}
	function afterWrite() {
		changed(n => n + 1);
		refresh();
	}
	async function submit(change: QueueChange) {
		if (!ready || !client || lock.current) return;
		const controller = new AbortController();
		const origin = visit.current;
		const continuity = client.continuity;
		setNotice(undefined);
		lock.current = controller;
		setBusy(true);
		setRemoved(undefined);
		setTransition(change.kind === "toggle" && !change.retry ?
			(change.view.queue.running ? "Stopping" : "Starting") : undefined);
		setResult(undefined);
		const outcome = await applyChange(client, project, change, controller.signal);
		if (controller.signal.aborted) return;
		if ("item" in change) {
			const { id, createdAt } = change.item;
			if (outcome.removed) setRemoved(outcome.removed);
			else if (!outcome.ok) setResult({ ...outcome, item: { id, createdAt } });
			client.invalidate();
		} else if (!outcome.ok) setResult(outcome);
		if (outcome.ok && change.kind !== "toggle" && change.kind !== "remove" && origin && origin === visit.current)
			setNotice({ route: origin.route, client, continuity, change, message: outcome.message,
				destination: outcome.createdLane ?? outcome.movedTo, expires: Date.now() + noticeDuration });
		if (!outcome.ok) setTransition(undefined);
		if (outcome.unsupported) setMissing(client);
		// Never repeat an uncertain request. Only a subsequent successful
		// read on this connection can release the write gate.
		lock.current = null;
		setBusy(false);
		afterWrite();
		return outcome.ok ? outcome : undefined;
	}
	// Following a prerequisite unmounts the originating detail. Keep its reviewed
	// copy with the project write until the receipt arrives, never in saved history.
	async function remove(change: RemoveItem, target: ItemTarget) {
		if (!ready || !client || lock.current) return;
		let valid = true;
		setRemoval({ target, client, item: change.item, invalidate: () => {
			valid = false;
			setRemoval(undefined);
		} });
		const receipt = await submit(change);
		setRemoval(undefined);
		return valid ? receipt?.removed : undefined;
	}
	useLayoutEffect(() => {
		if (!removal) return;
		const { item } = removal;
		// The cached list can predate the reviewed detail. Both fresh preflight
		// reads still have to match the exact revision before posting a delete.
		const summary = snapshot?.items.find(row => row.id === item.id);
		if (client !== removal.client || summary && (summary.createdAt !== item.createdAt || summary.revision > item.revision))
			removal.invalidate();
	}, [client, snapshot, removal]);
	// Retire transient presentation with this write, including before a
	// later editor save increments the same mutation counter.
	useEffect(() => {
		if (!current) return;
		setTransition(undefined);
		setRemoved(undefined);
	}, [current]);
	const switching = (busy || !reconciled && !query.error) ? transition : undefined;
	return { visit, notice: invalid ? undefined : notice, setNotice, count, switching, epoch, mutation, project, client,
		query, view, state, ready, confirmed, refresh, afterWrite, submit, remove, removal, result, busy, incompatible,
		clear: () => { setNotice(undefined); if (!incompatible) setResult(undefined); } };
}

const Context = createContext<ReturnType<typeof useProjectQueue> | undefined>(undefined);
export function QueueProvider({ project, client, children, observe }: {
	project: string; client?: PairedClient; children: ReactNode; observe: (items: Summary[]) => void;
}) {
	const queue = useProjectQueue(project, client);
	useEffect(() => {
		if (queue.confirmed && queue.view) observe(queue.view.items);
	}, [queue.confirmed, queue.view, observe]);
	return <Context.Provider value={queue}>{children}</Context.Provider>;
}

// Share one active reader across panes. Leave all transport slots free
// for conversations when the visible destination needs no queue data.
export function useQueue(subscribe = false) {
	const queue = useContext(Context);
	const count = queue?.count;
	useEffect(() => {
		if (!subscribe || !count) return;
		count(n => n + 1);
		return () => count(n => n - 1);
	}, [count, subscribe]);
	return queue;
}

// A Back navigation can reuse the exact Route object. Give each visit
// a fresh identity, independent of sheets, folds and passive refreshes.
export function useQueueNotice(route?: Route, focus?: Pick<Lane, "id" | "createdAt">) {
	const { visit, notice, setNotice, client } = useQueue() ?? {};
	useLayoutEffect(() => {
		if (!visit || !route) return;
		visit.current = { route };
		return () => { visit.current = undefined; };
	}, [visit, route, client]);
	// Focusing another lane changes the list without replacing the route.
	const target = notice && receiptLane(notice);
	const visible = notice && notice.route === route && (!focus || !target ||
		focus.id === target.id && focus.createdAt === target.createdAt);
	useLayoutEffect(() => {
		if (notice && !visible) setNotice?.(undefined);
	}, [notice, visible, setNotice]);
	function showDeletion(destination: Route, item: DeletedItem) {
		if (client) setNotice?.({ route: destination, client, continuity: item.continuity, expires: Date.now() + noticeDuration,
			change: { kind: "remove", item }, message: "Work item deleted" });
	}
	return { notice: visible ? notice : undefined, showDeletion };
}

export function useQueueFocus(project: string) {
	const [focus, set] = useView<Pick<Lane, "id" | "createdAt"> | undefined>({ project, form: "queue" }, "focus", undefined);
	return [focus, (lane?: Lane) => set(lane && { id: lane.id, createdAt: lane.createdAt })] as const;
}
