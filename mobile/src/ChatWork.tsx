import { BusyIcon } from "./BusyIcon";
import { useEffect, useRef, useState } from "react";
import { Brain, ChevronRight, FilePenLine, Minimize2, PenLine, Search, Terminal, Wrench, type LucideIcon } from "lucide-react";
import { stepInProgress } from "../../frontend/src/renderer/components/chat/activity-summary";
import type { Conversation } from "./client";
import { acceptsMessages, activeTurn, type Activity, type Message, type ThreadSnapshot } from "./conversation";

export const compactLabel = "Compacting…";
export const compaction = (a: Activity) => a.activityKind === "system" &&
	(a.detail?.event === "compaction.started" || a.detail?.event === "compaction");

type Work = { label: string; Icon: LucideIcon | typeof BusyIcon; jump?: () => void };

const working = { label: "Working…", Icon: BusyIcon };
const compacting = { label: compactLabel, Icon: Minimize2 };
const actions = {
	reasoning: { label: "Thinking…", Icon: Brain },
	command: { label: "Running command…", Icon: Terminal },
	mcp_tool: { label: "Using tool…", Icon: Wrench },
	file_change: { label: "Editing files…", Icon: FilePenLine },
	auto_review: { label: "Reviewing…", Icon: Search },
	ao_action: working,
};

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
	if (manual && !turn) return compacting;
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
		if (Object.hasOwn(actions, item.activityKind) ||
			compaction(item) && item.status === "running" && item.detail?.event === "compaction.started") latest = item;
	}
	if (!latest) return working;
	if (latest.kind === "message") return { label: "Writing…", Icon: PenLine };
	return compaction(latest) ? compacting : actions[latest.activityKind as keyof typeof actions];
}

// Keep the live region mounted across turn changes, even when it takes no space.
export function WorkSignal({ work }: { work?: Work }) {
	const Icon = work?.Icon;
	return <div className={work ? "chat-work" : "sr-only"} aria-live="polite" aria-atomic="true">
		{work?.jump ? <button className="request-link" onPointerDown={event => event.preventDefault()} onClick={work.jump}>
			<work.Icon aria-hidden />{work.label}<ChevronRight aria-hidden />
		</button> : Icon && <><Icon aria-hidden /><span>{work?.label}</span></>}
	</div>;
}
