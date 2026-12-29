import { CornerDownLeft, Minimize2, Zap } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { rankSkills } from "../../frontend/src/renderer/components/chat/composerSuggest";
import { HostError, type Conversation, type FileScope, type PairedClient, type Session } from "./client";
import { acceptsMessages, activeTurn, chatWrite, checkDestination, waitingTurns } from "./conversation";

type Skill = Parameters<typeof rankSkills>[0][number];
const compact: Skill = { name: "compact", displayName: "compact", description: "Summarise the conversation to free up context." };
const reserved = /^(?:compact|new|clear|daybreak|btw)(?:\s|$)/i;

function providerSkills(rows: Skill[]) {
	const seen = new Set<string>();
	return rows.filter(skill => {
		const name = skill?.name;
		if (typeof name !== "string" || !/^[\p{L}\p{N}_][\p{L}\p{N}_.:-]*(?: [\p{L}\p{N}_.:-]+)*$/u.test(name) ||
			reserved.test(name) || skill.source === "AO" || seen.has(name) ||
			[skill.displayName, skill.description, skill.inputHint].some(field => field != null && typeof field !== "string")) return false;
		seen.add(name);
		return true;
	});
}

// A catalogue is optional, even for a typed provider command. Release its
// bridge slot as soon as the user moves on to prose, dispatch or another chat.
function useSkills(client: PairedClient | undefined, sessionId: string, model?: string) {
	const [skills, set] = useState<Skill[]>([]);
	useEffect(() => {
		set([]);
		if (!client) return;
		const controller = new AbortController();
		const timer = setTimeout(() => controller.abort(), 5000);
		void client.read("listSessionConversationSkills", { sessionId }, controller.signal).then(({ body }) => {
			if (!controller.signal.aborted && Array.isArray(body.skills)) set(providerSkills(body.skills));
		}).catch(() => {}).finally(() => clearTimeout(timer));
		return () => { clearTimeout(timer); controller.abort(); };
	}, [client, sessionId, model]);
	return skills;
}

export function useCommands(prompt: string, editor: RefObject<HTMLTextAreaElement | null> | undefined,
	client: PairedClient | undefined, chat: Conversation | undefined, offerCompact: boolean, submit: () => void, insert: (text: string) => void) {
	const [focused, focus] = useState(false);
	const [composing, compose] = useState(false);
	const [dismissed, dismiss] = useState("");
	const [selected, select] = useState("");
	const list = useRef<HTMLDivElement>(null);
	const query = focused && !composing && dismissed !== prompt && /^\/[\p{L}\p{N}_.:-]*$/u.test(prompt) ? prompt.slice(1) : undefined;
	const skills = useSkills(query !== undefined && (chat?.controller === "ready" || chat?.controller === "busy") ?
		client : undefined, chat?.sessionId ?? "", chat?.settings?.model);
	const rows = query === undefined || !client ? [] : rankSkills(skills, query);
	if (query !== undefined && offerCompact && compact.name.startsWith(query.toLowerCase()))
		rows.unshift({ value: compact.name, label: compact.name, detail: compact.description });
	const index = rows.findIndex(row => row.value === selected);
	const close = () => { dismiss(prompt); select(""); };
	useLayoutEffect(() => {
		const picker = list.current;
		if (!picker) return;
		const cancel = (event: Event) => { event.preventDefault(); close(); };
		// Android can consume Back to hide its IME before aoBack is called.
		let ime = window.aoWindow?.ime;
		const resize = () => {
			if (ime && !window.aoWindow?.ime) close();
			ime = window.aoWindow?.ime;
		};
		picker.addEventListener("cancel", cancel);
		window.addEventListener("ao-window", resize);
		return () => {
			picker.removeEventListener("cancel", cancel);
			window.removeEventListener("ao-window", resize);
		};
	}, [prompt, !!rows.length]);
	useLayoutEffect(() => {
		if (index >= 0) list.current?.children[index]?.scrollIntoView?.({ block: "nearest" });
		else if (list.current) list.current.scrollTop = 0;
	}, [index, prompt]);
	function pick(value: string) {
		const next = "/" + value;
		insert(next);
		editor?.current?.focus({ preventScroll: true });
		dismiss(next);
		select("");
	}
	function key(event: KeyboardEvent) {
		if (event.target !== editor?.current || composing || event.nativeEvent.isComposing || event.keyCode === 229 ||
			event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
		if (event.key === "Enter" && prompt.trim() === "/compact" && index < 0) {
			event.preventDefault();
			if (!event.repeat) submit();
			return;
		}
		if (!rows.length) return;
		if (event.key === "ArrowDown" || event.key === "ArrowUp") {
			const down = event.key === "ArrowDown";
			select(rows[index < 0 ? down ? 0 : rows.length - 1 : (index + (down ? 1 : -1) + rows.length) % rows.length].value);
		} else if (event.key === "Tab" || event.key === "Enter" && (index >= 0 || !rows.some(row => "/" + row.value === prompt))) {
			if (!event.repeat) pick(rows[Math.max(index, 0)].value);
		} else return;
		event.preventDefault();
	}
	return {
		composing,
		edited: () => { focus(editor?.current === document.activeElement); dismiss(""); select(""); },
		events: {
			onFocus: () => focus(editor?.current === document.activeElement),
			onBlur: () => focus(false),
			onCompositionStart: () => compose(true),
			onCompositionEnd: () => compose(false),
			onKeyDown: key,
		},
		complete: () => {
			if (query === undefined || rows.some(row => "/" + row.value === prompt)) return false;
			const matches = rows.filter(row => row.value.toLowerCase().startsWith(query.toLowerCase()));
			if (!matches.length) return false;
			// A partial name shared by multiple commands still needs a choice.
			// Escape dismisses completion and leaves the literal draft sendable.
			if (matches.length > 1 && index < 0) select(matches[0].value);
			else pick(index < 0 ? matches[0].value : rows[index].value);
			return true;
		},
		picker: rows.length > 0 && <div className="slash-picker" role="group" aria-label="Slash commands" ref={list}>
			{rows.map(({ value, detail }, i) => <button key={value} className="ghost" type="button"
				aria-current={i === index || undefined} onPointerDown={event => event.preventDefault()} onClick={() => pick(value)}>
				{value === "compact" ? <Minimize2 /> : <Zap />}
				<span><strong>/{value}</strong>{detail && <small>{detail}</small>}</span><CornerDownLeft />
			</button>)}
		</div>,
	};
}

export const compacting = (chat: Conversation) => chat.activities.some(a =>
	a.detail?.event === "compaction.started" && a.status === "running");

export function unsupported(chat: Conversation) {
	if (!Array.isArray(chat.capabilities) || !chat.capabilities.includes("compaction"))
		return "This agent cannot compact its history.";
	if (chat.compactionBranchGuard !== true) return "Update AO on the host to compact this chat.";
	if (!chat.conversationId || !chat.activeBranchId) return "Refresh the chat to verify its branch before compacting.";
	return undefined;
}

export function compactBlock(chat: Conversation) {
	return unsupported(chat) || (compacting(chat) ? "Conversation history is already being compacted." :
		activeTurn(chat) || chat.controller === "busy" || chat.messages.some(m => m.streaming) ?
			"Finish or stop the current turn before compacting." :
		waitingTurns(chat).length ? "Wait for queued replies to finish before compacting." :
		!acceptsMessages(chat) ? "Reopen the conversation before compacting." : undefined);
}

// The provider starts a separate turn. A 202 says nothing about how much
// context was freed. Only a subsequent conversation read owns that figure.
export async function requestCompact(api: PairedClient, scope: FileScope, lead: Session, row: Session,
	chat: Conversation, signal: AbortSignal, current: () => boolean, dispatched: (verified: Conversation) => void) {
	const guard = api.guard(scope.project, [row.id, lead.id]);
	try {
		return await chatWrite(api, scope, lead, signal, guard, "compactSessionConversation", async checked => {
			const latest = await checkDestination(api, scope, signal, chat, lead, row);
			if (latest.harness !== chat.harness) return "Agent changed. Check the chat before compacting.";
			const reason = compactBlock(latest);
			if (reason) return reason;
			if (!current()) return "Draft changed. Check it before compacting.";
			const draftGuard = { ...checked, current: () => checked.current() && current() };
			const { status } = await api.write("compactSessionConversation", {
				sessionId: row.id, expectedConversationId: latest.conversationId, expectedActiveBranchId: latest.activeBranchId!,
			}, draftGuard, signal, () => dispatched(latest));
			if (status !== 202) throw new HostError("compactSessionConversation");
			return undefined;
		});
	} finally {
		guard.dispose();
	}
}
