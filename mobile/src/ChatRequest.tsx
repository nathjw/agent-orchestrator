import { ChevronRight, Clock, MessageCircleQuestionMark, ShieldQuestion } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { PairedClient, Session } from "./client";
import { activeTurn, isDecision, type Activity, type ThreadSnapshot, type useConversation } from "./conversation";
import { instance } from "./discovery";
import { destination, type InboxQuery } from "./inboxModel";
import { requestKey } from "./InputCard";

export type RequestInbox = Pick<InboxQuery, "complete" | "currentRows">;
type Reference = { id: string; kind: "approval" | "user_input"; revision?: number };

// Attention is host-wide and can be partial. An omission only withdraws a
// previously observed reference on a complete read, never a provider-only wait.
function useReferences(lead: Session, row: Session, inbox?: RequestInbox, removed?: string) {
	const observed = useRef(new Map<string, boolean>());
	const entries = inbox?.currentRows;
	const complete = inbox?.complete;
	const { live, withdrawn } = useMemo(() => {
		const live: Reference[] = [];
		for (const entry of entries ?? []) {
			if (entry.project !== (lead.projectId ?? "") || entry.status ||
				(entry.kind !== "approval" && entry.kind !== "user_input")) continue;
			const route = destination(entry);
			if (route?.kind === "task" && route.tab === "Chat" && route.request && route.messageId &&
				route.instance === instance(lead) && (route.agentInstance ?? route.instance) === instance(row))
				live.push({ id: route.messageId, kind: route.request.kind, revision: entry.revision });
		}
		const withdrawn = new Set<string>();
		for (const [id, closed] of observed.current)
			if ((closed || complete) && !live.some(ref => ref.id === id)) withdrawn.add(id);
		if (removed) withdrawn.add(removed);
		return { live, withdrawn };
	}, [entries, complete, removed, lead, row]);
	useLayoutEffect(() => {
		for (const id of withdrawn) observed.current.set(id, true);
		for (const ref of live) observed.current.set(ref.id, false);
	}, [live, withdrawn]);
	return { live, withdrawn };
}

export type RequestSearch = Pick<ReturnType<typeof useConversation>, "findRequest" | "prepending">;

export function useChatRequest(chat: ThreadSnapshot, search: RequestSearch, client: PairedClient | undefined,
	lead: Session, row: Session, inbox?: RequestInbox, removed?: string) {
	const { live, withdrawn } = useReferences(lead, row, inbox, removed);
	const turn = activeTurn(chat);
	const active = client && chat.controller === "busy" && chat.conversationId &&
		turn && !turn.completedAt && turn.id !== chat.settledTurn && chat.threadState?.status !== "system_error";
	const flags = chat.threadState?.waitingOn ?? [];
	const waits = (kind: string) => flags.includes("waiting_on_" + kind);
	const references = live.filter(r => !withdrawn.has(r.id));
	function unverified(a: Activity) {
		return chat.unverifiedRequests?.has(a.id) || !!turn?.completedAt ||
			references.some(r => r.id === a.id && (a.activityKind !== r.kind || r.revision !== undefined && r.revision !== a.revision));
	}
	const matches = (a: Activity) => !!active && isDecision(a) && a.status === "pending" && a.turnId === turn?.id &&
		!!a.requestId && Number.isSafeInteger(a.revision) && a.revision >= 0 && Number.isSafeInteger(a.sequence) && a.sequence > 0 &&
		!withdrawn.has(a.id) && !unverified(a) && (!flags.length || waits(a.activityKind)) &&
		(!references.length || references.some(r => r.id === a.id));
	const prior = useRef<string>(undefined);
	const candidates = chat.activities.filter(matches);
	const target = candidates.find(a => requestKey(chat, a) === prior.current) ??
		candidates.sort((a, b) => a.sequence - b.sequence)[0];
	const key = target && requestKey(chat, target);
	useLayoutEffect(() => { prior.current = key; }, [key]);

	const waiting = !!active && (flags.length > 0 || references.some(ref =>
		!chat.activities.some(a => a.id === ref.id && a.status !== "pending")));
	// A queue append advances the sequence, but doesn't renew this wait's read budget.
	const waitKey = waiting && JSON.stringify([client?.key(), client?.continuity,
		turn?.id, turn?.providerTurnId, [...flags].sort(), references.map(r => JSON.stringify(r)).sort(), [...withdrawn].sort()]);
	// A successful lookup can still need replay onto an in-flight poll.
	// Finding the card ends discovery without invalidating the wait itself.
	const evidence = !target && chat.hasMoreBefore && waitKey;
	const attempted = useRef<string>(undefined);
	const latest = useRef(waitKey);
	useLayoutEffect(() => {
		latest.current = waitKey;
		if (!evidence) attempted.current = undefined;
		return () => { latest.current = false; };
	}, [waitKey, evidence]);
	useEffect(() => {
		if (!evidence || search.prepending || attempted.current === evidence) return;
		attempted.current = evidence;
		search.findRequest(matches, () => latest.current === evidence);
	}, [evidence, search.prepending]);

	// The viewport root includes the reading pane's clip and any clipping
	// ancestors. Use a small visible strip even for very tall expanded forms.
	const [visible, show] = useState<string>();
	const observe = useCallback((node: HTMLElement | null) => {
		if (!node || !key) return;
		if (typeof IntersectionObserver !== "function") {
			show(key);
			return () => show(undefined);
		}
		let observer: IntersectionObserver;
		const measure = () => {
			observer?.disconnect();
			const threshold = Math.min(.5, 24 / node.offsetHeight);
			observer = new IntersectionObserver(([entry]) => {
				if (node.isConnected) show(entry.isIntersecting && entry.intersectionRatio >= threshold ? key : undefined);
			}, { threshold });
			observer.observe(node);
		};
		measure();
		const resize = typeof ResizeObserver === "function" && new ResizeObserver(measure);
		if (resize) resize.observe(node);
		return () => {
			if (resize) resize.disconnect();
			observer.disconnect();
			show(undefined);
		};
	}, [key]);
	const [pin, locate] = useState<{ id: string; sequence: number }>();
	const [expanded, expand] = useState(false);
	const boundary = !expanded && chat.requestBoundary;
	const approval = target?.activityKind === "approval";
	const signal = target ? visible !== key && <button type="button" key={key} className="chat-work request-link"
		onPointerDown={event => event.preventDefault()} onClick={() => {
			expand(true);
			locate({ id: target.id, sequence: target.sequence });
		}}>
		{approval ? <ShieldQuestion /> : <MessageCircleQuestionMark />}
		{approval ? "Approval needed" : "Answer needed"}<ChevronRight />
	</button> : waiting && <div className="chat-work request-wait"><Clock />Waiting for input</div>;
	return { target, observe, withdrawn, unverified, pin, boundary, reveal: () => expand(true), signal, waiting };
}
