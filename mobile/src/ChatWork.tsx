import { useCallback, useEffect, useRef, useState, type RefCallback } from "react";
import { LatticeLoader } from "../../frontend/src/renderer/components/chat/LatticeLoader";
import { stepInProgress } from "../../frontend/src/renderer/components/chat/activity-summary";
import type { Conversation } from "./client";
import { acceptsMessages, activeTurn, type Activity, type Message, type ThreadSnapshot } from "./conversation";
import "../../frontend/src/renderer/components/chat/lattice.css";

export const compactLabel = "Compacting conversation…";
export const compaction = (a: Activity) => a.activityKind === "system" &&
	(a.detail?.event === "compaction.started" || a.detail?.event === "compaction");

const labels = { reasoning: "Thinking…", command: "Running command…", mcp_tool: "Using tool…",
	file_change: "Editing files…", auto_review: "Reviewing…", ao_action: "Working…" };

type Work = { label: string; inline?: string };

// A 202 can arrive before the provider starts its turn. Allow one lagging
// head after acceptance, then retire the local signal on the next read.
// History prepends and re-renders don't consume that allowance.
export function useManualCompact(chat: ThreadSnapshot, verified: boolean) {
	const [request, setRequest] = useState<{ sequence: number; compactedAt?: string | null; acceptedAt?: number }>();
	const head = useRef(0);
	const read = chat.headRead ?? 0;
	const pending = !!request && verified && chat.latestSequence <= request.sequence &&
		(!chat.compactedAt || Date.parse(chat.compactedAt) <= (request.compactedAt ? Date.parse(request.compactedAt) : 0)) &&
		(request.acceptedAt === undefined || read < request.acceptedAt + 2);
	useEffect(() => {
		head.current = read;
		if (request && !pending) setRequest(undefined);
	}, [read, request, pending]);
	function compactRequest(update?: Conversation | "accepted") {
		if (update === "accepted") {
			const acceptedAt = head.current;
			setRequest(current => current && { ...current, acceptedAt });
		} else setRequest(update && { sequence: update.latestSequence, compactedAt: update.compactedAt });
	}
	return { manual: pending, compactRequest };
}

// A busy controller can be dispatching the queue. Only a durable turn (or
// our own outstanding compact request) identifies work in this thread.
export function currentWork(chat: ThreadSnapshot, manual: boolean, withdrawn: Set<string>): Work | undefined {
	if (!chat.conversationId || !acceptsMessages(chat) || chat.controller === "hibernated" ||
		chat.threadState?.status === "system_error" || chat.threadState?.waitingOn?.length) return;
	const turn = activeTurn(chat);
	if (manual && !turn) return { label: compactLabel };
	if (!turn || turn.completedAt || turn.id === chat.settledTurn) return;
	if (chat.activities.some(a => a.turnId === turn.id && a.status === "pending" && !withdrawn.has(a.id) &&
		(a.activityKind === "approval" || a.activityKind === "user_input"))) return;

	// Retained history and prepends can still contain old, unrefreshed
	// starts. Filter live candidates before comparing sequence because
	// parallel commands can finish in either order.
	let latest: Message | Activity | undefined;
	for (const item of [...chat.activities, ...chat.messages]) {
		if (item.turnId !== turn.id || item.sequence < (chat.headStart ?? 0) ||
			latest && item.sequence <= latest.sequence) continue;
		if (item.kind === "message") {
			if (item.role === "assistant" && item.streaming && item.text.trim()) latest = item;
			continue;
		}
		if (!stepInProgress(item) || item.detail?.error || item.detail?.success === false ||
			typeof item.detail?.exitCode === "number" && item.detail.exitCode !== 0) continue;
		if (Object.hasOwn(labels, item.activityKind) ||
			compaction(item) && item.status === "running" && item.detail?.event === "compaction.started") latest = item;
	}
	if (latest?.kind === "message") return { label: "Writing…", inline: latest.id };
	if (latest) {
		if (compaction(latest)) return { label: compactLabel };
		return { label: labels[latest.activityKind as keyof typeof labels], inline: latest.id };
	}
	return { label: "Working…" };
}

export type InlineWork = { id: string; observe: RefCallback<HTMLElement>; visible: boolean };

// Follow the actual label in the clipped reading pane, including sticky
// group summaries. Revisions of the same step keep the observer and trail.
export function useWorkSignal(work?: Work) {
	const [visible, setVisible] = useState(false);
	const observe = useCallback((node: HTMLElement | null) => {
		if (!node) return;
		if (typeof IntersectionObserver !== "function") {
			setVisible(true);
			return () => setVisible(false);
		}
		const observer = new IntersectionObserver(([entry]) => {
			if (node.isConnected) setVisible(entry.intersectionRatio >= .75);
		}, { threshold: .75 });
		observer.observe(node);
		return () => { observer.disconnect(); setVisible(false); };
	}, []);
	const inline = work?.inline ? { id: work.inline, observe, visible } : undefined;
	const fallback = work && !inline?.visible;
	// Keep one live region. Scrolling moves the visual indicator without
	// changing its accessible text or announcing every provider revision.
	const signal = <div className={fallback ? "chat-work" : "sr-only"}>
		{fallback && <Working />}<span aria-live="polite" aria-atomic="true">{work?.label}</span>
	</div>;
	return { inline, signal };
}

export function Working() {
	const observe = useCallback((node: HTMLSpanElement | null) => {
		if (!node || typeof IntersectionObserver !== "function") return;
		const observer = new IntersectionObserver(([entry]) => node.classList.toggle("in-view", entry.isIntersecting));
		observer.observe(node);
		return () => observer.disconnect();
	}, []);
	return <span ref={observe} className="working"><LatticeLoader /></span>;
}
