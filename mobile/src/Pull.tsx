import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { BusyIcon } from "./BusyIcon";

type Read = () => unknown;
const Reads = createContext<Set<Read> | null>(null);

// Details, evidence checks and the active diff can each contribute their
// own read to a pane. Never register submission or receipt handlers here.
export function useRefreshRead(read: Read) {
	const reads = useContext(Reads);
	const latest = useRef(read);
	latest.current = read;
	useLayoutEffect(() => {
		if (!reads) return;
		const run = () => latest.current();
		reads.add(run);
		return () => { reads.delete(run); };
	}, [reads]);
}

const threshold = 80;
const blocked = "input,textarea,select,label,[contenteditable=true],[draggable=true],[role=switch],pre,code,.request,.attachments,.reader,.decision-review,.table-scroll,.earlier";
const selected = () => !window.getSelection()?.isCollapsed || window.aoWindow?.ime;

function accepts(pane: HTMLElement, target: Element) {
	if (selected() || target.closest(blocked) || target.closest("dialog") !== pane.closest("dialog")) return false;
	// Full-screen patches scroll vertically in the reader and horizontally
	// in the patch. Keep the sheet's pull reachable on a page of just lines.
	const reader = pane.matches(".sheet-body") ? pane.querySelector(":scope > .diff-reader > .reading") : null;
	if (target.closest(".patch") && !reader?.contains(target)) return false;
	if (reader && reader.scrollTop > 0) return false;
	for (let el: Element | null = target; el && el !== pane; el = el.parentElement) {
		if (el.scrollTop > 0 || el.scrollHeight > el.clientHeight && /auto|scroll/.test(getComputedStyle(el).overflowY)
			&& el !== reader && !(pane.matches(".changes") && el.matches(".reading"))) return false;
	}
	return pane.scrollTop <= 0;
}

// Place directly inside the active scroll container. Touch events keep
// normal browser scrolling until downward intent is clear. Pointer events
// alone are cancelled by Chromium as soon as native scrolling wins.
export function Pull({ name, read, children, scope }: {
	name: string; read: Read; children?: ReactNode; scope?: string;
}) {
	const button = useRef<HTMLButtonElement>(null);
	const latest = useRef(read);
	latest.current = read;
	const [refreshing, setRefreshing] = useState(false);
	const [reads] = useState(() => new Set<Read>());
	const run = useRef<Read>(undefined);
	useLayoutEffect(() => {
		const action = button.current!;
		const pane = action.parentElement!;
		let drag: { id: number; x: number; y: number; distance: number; target: Element } | undefined;
		let busy = false;
		setRefreshing(false);
		const controller = new AbortController();
		const { signal } = controller;
		const active = () => !document.hidden && !pane.closest("[hidden]") &&
			(Array.from(document.querySelectorAll("dialog[open]")).at(-1) ?? null) === pane.closest("dialog");
		function progress(distance: number) {
			const box = pane.getBoundingClientRect();
			const ratio = Math.min(1, distance / threshold);
			action.style.left = box.left + box.width / 2 + "px";
			action.style.top = box.top + 8 + "px";
			action.style.setProperty("--travel", String(ratio));
			action.dataset.pull = busy ? "busy" : ratio === 1 ? "ready" : "pull";
			if (!busy && (name === "tasks" || name === "chats")) pane.style.setProperty("--pull", 52 * ratio + "px");
		}
		function clear() {
			drag = undefined;
			pane.style.removeProperty("--pull");
			if (!busy) {
				delete action.dataset.pull;
				action.style.removeProperty("--travel");
			}
		}
		async function refresh() {
			if (busy || !active()) return;
			clear();
			busy = true;
			setRefreshing(true);
			progress(threshold);
			try {
				await Promise.all([latest.current(), ...Array.from(reads, read => read())]);
			} finally {
				busy = false;
				if (!signal.aborted) { setRefreshing(false); clear(); }
			}
		}
		run.current = refresh;
		function start(e: TouchEvent) {
			if (e.touches.length !== 1) return clear();
			if (busy || !active() || !pane.contains(e.target as Node) || !(e.target instanceof Element)) return;
			const touch = e.touches[0];
			if (touch.clientX < 24 || touch.clientX > window.innerWidth - 24 || !accepts(pane, e.target)) return;
			drag = { id: touch.identifier, x: touch.clientX, y: touch.clientY, target: e.target, distance: 0 };
		}
		function move(e: TouchEvent) {
			if (!drag) return;
			const finger = e.touches[0];
			if (e.touches.length !== 1 || finger.identifier !== drag.id || !e.cancelable || !active() ||
				!pane.contains(drag.target) || !accepts(pane, drag.target)) return clear();
			const dy = finger.clientY - drag.y, dx = Math.abs(finger.clientX - drag.x);
			if (!drag.distance && Math.max(Math.abs(dy), dx) < 6) return;
			if (dy <= dx * 1.6 || dy < drag.distance - 6) return clear();
			e.preventDefault();
			drag.distance = Math.max(dy, drag.distance);
			progress(dy);
		}
		function end(e: TouchEvent) {
			if (!drag) return;
			const finger = e.changedTouches[0];
			const commit = !e.touches.length && finger?.identifier === drag.id && drag.distance >= threshold &&
				finger.clientY - drag.y >= Math.max(threshold, drag.distance - 6) && pane.contains(drag.target) && accepts(pane, drag.target);
			if (drag.distance && e.cancelable) e.preventDefault();
			clear();
			if (commit) void refresh();
		}
		function key(e: KeyboardEvent) {
			if (e.defaultPrevented || !active() || e.altKey || e.shiftKey || e.metaKey ||
				!(e.key === "F5" || e.ctrlKey && e.key.toLowerCase() === "r")) return;
			const focused = document.activeElement;
			const container = pane.closest("dialog,.pane,.catalog");
			if (!pane.contains(focused) && !(container?.contains(focused) ||
				(!focused?.closest(".pane,dialog,.catalog") &&
					!pane.closest(".companion,.dual .master")))) return;
			e.preventDefault();
			if (!e.repeat) void refresh();
		}
		document.addEventListener("touchstart", start, { capture: true, passive: true, signal });
		pane.addEventListener("touchmove", move, { passive: false, signal });
		document.addEventListener("touchend", end, { capture: true, passive: false, signal });
		for (const type of ["touchcancel", "pointercancel"])
			document.addEventListener(type, clear, { capture: true, signal });
		// Chromium releases implicit capture before touchend on normal up.
		document.addEventListener("lostpointercapture", e => { if (e.buttons) clear(); }, { capture: true, signal });
		document.addEventListener("visibilitychange", clear, { signal });
		window.addEventListener("keydown", key, { signal });
		for (const type of ["blur", "resize", "ao-background", "ao-window", "ao-navigate", "pagehide"])
			window.addEventListener(type, clear, { signal });
		return () => { controller.abort(); busy = false; clear(); };
	}, [scope, name, reads]);
	return <Reads.Provider value={reads}>
		{children}
		<button ref={button} className="pull-action" aria-label={"Refresh " + name} aria-keyshortcuts="Control+r F5"
			onClick={() => run.current?.()}>
			{refreshing ? <BusyIcon /> : <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
				<path d="M21 3v6h-6M21 9a9 9 0 1 0 0 6" />
			</svg>}
		</button>
	</Reads.Provider>;
}
