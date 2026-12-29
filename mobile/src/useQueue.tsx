import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLive, useWriteState } from "./discovery";
import type { PairedClient } from "./client";
import { useView } from "./Workspace";
import { queueState, readQueue, type Item, type Lane, type Summary } from "./queue";
import { applyChange, type Outcome, type QueueChange } from "./queueActions";

function useProjectQueue(project: string, client?: PairedClient) {
	const [result, setResult] = useState<Outcome & { item?: Pick<Item, "id" | "createdAt"> }>();
	const [busy, setBusy] = useState(false);
	const lock = useRef<AbortController | null>(null);
	const [epoch, advance] = useState(0);
	const [mutation, changed] = useState(0);
	const [missing, setMissing] = useState<PairedClient>();
	const [readers, count] = useState(0);
	const query = useLive(project && readers ? client : undefined, project, "queue", async (api, signal) => ({
		view: await readQueue(api, project, signal), mutation, epoch, subscription: signal,
	}), { projectEventsOnly: true, epoch });
	const view = query.value?.view;
	const state = useMemo(() => view && queueState(view), [view]);
	const incompatible = !!client && client === missing || !!query.error?.unsupported;
	const current = !busy && query.verified && query.value?.mutation === mutation;
	// A pull or passive read shares this signal. Losing the last reader
	// aborts it even if the paired client stays connected.
	const confirmed = current && query.value?.epoch === epoch && !query.value.subscription.aborted;
	const ready = useWriteState(client) === "ready" && !incompatible && current;
	useEffect(() => () => lock.current?.abort(), []);
	function refresh() {
		advance(n => n + 1);
	}
	function afterWrite() {
		changed(n => n + 1);
		refresh();
	}
	async function submit(change: QueueChange) {
		if (!ready || !client || lock.current) return false;
		const controller = new AbortController();
		lock.current = controller;
		setBusy(true);
		setResult(undefined);
		const outcome = await applyChange(client, project, change, controller.signal);
		if (controller.signal.aborted) return false;
		if ("item" in change) {
			const { id, createdAt } = change.item;
			setResult({ ...outcome, item: { id, createdAt } });
			client.invalidate();
		} else setResult(outcome);
		if (outcome.unsupported) setMissing(client);
		// Never repeat an uncertain request. Only a subsequent successful
		// read on this connection can release the write gate.
		lock.current = null;
		setBusy(false);
		afterWrite();
		return outcome.ok;
	}
	return { count, epoch, mutation, project, client, query, view, state, ready, confirmed, refresh, afterWrite, submit, result, busy, incompatible,
		clear: () => { if (!incompatible) setResult(undefined); } };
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

export function useQueueFocus(project: string) {
	const [focus, set] = useView<Pick<Lane, "id" | "createdAt"> | undefined>({ project, form: "queue" }, "focus", undefined);
	return [focus, (lane?: Lane) => set(lane && { id: lane.id, createdAt: lane.createdAt })] as const;
}
