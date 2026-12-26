import { createContext, useContext, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { checkpoint, request, type NativePort } from "./bridge";
import { workspaceLimit } from "./hosts";

export interface Scope {
	project: string;
	instance?: string;
	agent?: string;
	form?: string;
	version?: string;
}

function key(scope: Scope, name: string) {
	return JSON.stringify([scope.project, scope.instance, scope.agent, scope.form, scope.version, name]);
}

// Read marks and versioned reading positions share a host-wide budget.
// Drafts, decisions and other navigation state stay outside this cache.
function cacheKind(name: string) {
	if (!name.startsWith("[")) return;
	const [, , , form, version, field] = JSON.parse(name);
	if (form === "inbox" && field === "seen") return "marks";
	if (version && /^(changes\/|files\/|diff\/|Checks$|Reviews$)/.test(form)) return "position";
	return undefined;
}

// The native handle is bound to a verified identity for its entire lifetime.
// Only view values belong here. Never store commands, consent or submissions.
class ViewStore {
	private values = new Map<string, unknown>();
	private recent = new Map<string, number>();
	private recentSize = 0;
	private activeMarks?: string;
	private listeners = new Set<() => void>();

	constructor(private handle: string, initial: string | undefined, private port: NativePort) {
		if (!initial) return;
		try {
			const parsed = JSON.parse(initial);
			if (parsed.v === 1 && parsed.handle === handle) {
				for (const [name, value] of new Map<string, unknown>(parsed.entries)) this.write(name, value);
			}
		} catch { /* Ignore unreadable or obsolete snapshots. */ }
	}

	subscribe = (listener: () => void) => {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	};

	get = (name: string) => this.values.get(name);

	// Reopening an older project can change which window to retain even
	// when all its activity has already been read.
	activateMarks(name: string) {
		this.activeMarks = name;
	}

	private write(name: string, value: unknown) {
		this.values.delete(name);
		if (value !== undefined) this.values.set(name, value);
		const kind = cacheKind(name);
		if (!kind) return;
		if (kind === "marks") this.activeMarks = name;
		this.recentSize -= this.recent.get(name) ?? 0;
		this.recent.delete(name);
		if (value === undefined) return;
		const size = JSON.stringify([name, value]).length + 1;
		this.recent.set(name, size);
		this.recentSize += size;
		// Keep one active window in addition to the shared cache. Long PR
		// references in that window must not crowd out every diff position.
		const activeSize = this.activeMarks ? this.recent.get(this.activeMarks) ?? 0 : 0;
		for (const [id, length] of this.recent) {
			if (this.recentSize - activeSize <= workspaceLimit / 4) break;
			if (id === this.activeMarks) continue;
			this.recentSize -= length;
			this.recent.delete(id);
			this.values.delete(id);
		}
	}

	private snapshot() {
		const encode = (entries: [string, unknown][]) => JSON.stringify({ v: 1, handle: this.handle, entries });
		const full = encode([...this.values]);
		if (full.length <= workspaceLimit || !this.recent.size) return full;
		// Reclaim cache space for drafts and receipts without disturbing
		// the live reader. Omit the active window only as a last resort.
		let length = full.length;
		const saved = new Map(this.values);
		for (const [id, size] of this.recent) {
			if (id === this.activeMarks) continue;
			saved.delete(id);
			length -= size;
			if (length <= workspaceLimit) break;
		}
		if (length > workspaceLimit && this.activeMarks) saved.delete(this.activeMarks);
		return encode([...saved]);
	}

	// Include the new value in any concurrent view checkpoints while waiting
	// for the registry to acknowledge the write. Revert on a failed save.
	async commit(name: string, value: unknown, signal: AbortSignal) {
		const previous = this.get(name);
		this.set(name, value, false);
		try {
			await request(this.port, { op: "commitCheckpoint", handle: this.handle, workspace: this.snapshot() }, signal);
		} catch (error) {
			if (this.get(name) === value) this.set(name, previous);
			throw error;
		}
	}

	set = (name: string, value: unknown, save = true) => {
		if (Object.is(value, this.get(name))) return;
		this.write(name, value);
		for (const listener of this.listeners) listener();
		if (!save || !this.handle) return;
		try {
			checkpoint(this.port, this.handle, this.snapshot());
		} catch {
			window.dispatchEvent(new Event("ao-storage-error"));
		}
	};
}

const Context = createContext<ViewStore | null>(null);

function useStore() {
	const store = useContext(Context);
	if (!store) throw new Error("Missing Workspace");
	return store;
}

// Share a single focus owner with the composer. Restoring one editor must
// never steal a selection from another request in the same transcript.
export function useFieldFocus(scope: Scope, name: string) {
	const store = useStore();
	const id = key(scope, name);
	return { restore: () => store.get("focus") === id, capture: () => store.set("focus", id) };
}

export function useView<T>(scope: Scope, name: string, fallback: T) {
	const store = useStore();
	const id = key(scope, name);
	const saved = useSyncExternalStore(store.subscribe, () => store.get(id));
	return [saved === undefined ? fallback : saved as T, (value: T | undefined) => store.set(id, value),
		() => (store.get(id) as T | undefined) ?? fallback] as const;
}

export function useActivityMarks(project: string) {
	const store = useStore();
	const scope = { project, form: "inbox" };
	const id = key(scope, "seen");
	useLayoutEffect(() => store.activateMarks(id), [store, id]);
	return useView<Record<string, string>>(scope, "seen", {});
}

export function useClearView() {
	const store = useStore();
	return (scope: Scope, name: string) => store.set(key(scope, name), undefined);
}

export function useCommitView<T>(scope: Scope, name: string) {
	const store = useStore();
	return (value: T, signal: AbortSignal) => store.commit(key(scope, name), value, signal);
}

const device = { project: "" };

export function useAppearance() {
	const [theme, setTheme] = useView<"dark" | "light">(device, "theme", "dark");
	const [compact, setCompact] = useView(device, "compact", false);
	return { theme, setTheme, compact, setCompact };
}

const SaveFailure = createContext(false);

export function SaveWarning() {
	return useContext(SaveFailure) ?
		<p className="storage-error" role="alert">Couldn’t save on this phone. Copy unsent text before leaving.</p> : null;
}

function AppearanceProvider({ children }: { children: ReactNode }) {
	const { theme, compact } = useAppearance();
	const [failed, setFailed] = useState(false);
	useLayoutEffect(() => {
		const root = document.documentElement;
		root.dataset.theme = theme;
		root.dataset.density = compact ? "compact" : "normal";
	}, [theme, compact]);
	useLayoutEffect(() => {
		const fail = () => setFailed(true);
		window.addEventListener("ao-storage-error", fail);
		return () => window.removeEventListener("ao-storage-error", fail);
	}, []);
	return <SaveFailure.Provider value={failed}>
		<SaveWarning />
		{children}
	</SaveFailure.Provider>;
}

interface Props { handle: string; initial?: string; port: NativePort; children: ReactNode }
export function Workspace(props: Props) {
	return <BoundWorkspace key={props.handle} {...props} />;
}

function BoundWorkspace({ handle, initial, port, children }: Props) {
	const [store] = useState(() => new ViewStore(handle, initial, port));
	return <Context.Provider value={store}><AppearanceProvider>{children}</AppearanceProvider></Context.Provider>;
}

interface Draft {
	text: string;
	start: number;
	end: number;
	direction: "forward" | "backward" | "none";
	top: number;
}

export function useDraft(scope: Scope, original = "") {
	return useView<Draft>(scope, "draft", { text: original, start: 0, end: 0, direction: "none", top: 0 });
}

export function DraftField({ scope, label, original = "", readOnly = false, editor, submit }: {
	editor?: RefObject<HTMLTextAreaElement | null>; submit?: () => void;
	scope: Scope; label: string; original?: string; readOnly?: boolean;
}) {
	const [draft, setDraft] = useDraft(scope, original);
	const internal = useRef<HTMLTextAreaElement>(null);
	const ref = editor ?? internal;
	const composing = useRef(false);
	useLayoutEffect(() => {
		if (!editor) return;
		const input = ref.current!;
		const grow = () => {
			const top = input.scrollTop;
			input.style.height = "auto";
			input.style.height = input.scrollHeight + 2 + "px";
			input.scrollTop = top;
		};
		grow();
		window.addEventListener("resize", grow);
		window.addEventListener("ao-window", grow);
		return () => {
			window.removeEventListener("resize", grow);
			window.removeEventListener("ao-window", grow);
		};
	}, [draft.text, editor]);
	const id = key(scope, "draft");
	const store = useStore();
	useLayoutEffect(() => {
		const field = ref.current!;
		if (store.get("focus") === id) {
			field.dataset.restoreFocus = "";
			field.focus({ preventScroll: true });
		}
		field.setSelectionRange(draft.start, draft.end, draft.direction);
		field.scrollTop = draft.top;
		const reveal = () => requestAnimationFrame(() => {
			if (document.activeElement === field && field.isConnected) field.scrollIntoView?.({ block: "nearest" });
		});
		window.addEventListener("resize", reveal);
		window.addEventListener("ao-window", reveal);
		return () => {
			window.removeEventListener("resize", reveal);
			window.removeEventListener("ao-window", reveal);
		};
	}, [id, store]);
	function capture() {
		const input = ref.current!;
		const next = { text: input.value, start: input.selectionStart, end: input.selectionEnd,
			direction: input.selectionDirection, top: input.scrollTop };
		if (JSON.stringify(next) !== JSON.stringify(store.get(id))) setDraft(next);
	}
	return <label className="draft">{label}
		<textarea ref={ref} rows={editor ? 1 : undefined} readOnly={readOnly}
			onCompositionStart={() => { composing.current = true; }}
			onCompositionEnd={() => { composing.current = false; }}
			onKeyDown={e => {
				if (submit && (e.ctrlKey || e.metaKey) && e.key === "Enter" && !e.shiftKey && !e.altKey &&
					!composing.current && !e.nativeEvent.isComposing && e.keyCode !== 229) {
					e.preventDefault();
					if (!e.repeat) submit();
				}
			}} autoComplete="off" value={draft.text} onChange={capture} onSelect={capture}
			onScroll={capture} onFocus={() => store.set("focus", id)} />
	</label>;
}

export interface Anchor { item?: string; sequence?: number; offset: number; top: number }

// Mark stable message/file/row identities with data-anchor. Restore relative
// to that content after reflow or a prepend, even when rows changed height.
export function useReadingAnchor(scope: Scope) {
	const store = useStore();
	return store.get(key(scope, "anchor")) as Anchor | undefined;
}

export function ReadingPane({ scope, label, children, follow, messageId, ordered }: {
	scope: Scope; label: string; children: ReactNode; follow?: boolean; messageId?: string; ordered?: boolean;
}) {
	const ref = useRef<HTMLDivElement>(null);
	const store = useStore();
	const id = key(scope, "anchor");
	const [away, setAway] = useState(false);
	function jump() {
		const pane = ref.current!;
		store.set(id, undefined);
		pane.scrollTop = pane.scrollHeight;
		setAway(false);
	}
	useLayoutEffect(() => {
		const pane = ref.current!;
		let cached: HTMLElement[] | undefined;
		function rows() {
			if (cached) return cached;
			const anchors = Array.from(pane.querySelectorAll<HTMLElement>("[data-anchor]"));
			if (ordered) cached = anchors;
			return anchors;
		}
		function firstVisible(y: number) {
			const anchors = rows();
			// Only flat vertical lists have monotonically increasing row bottoms.
			// Nested sections and grids still need a document-order search.
			if (!ordered) return anchors.find(node => node.getBoundingClientRect().bottom > y);
			let low = 0, high = anchors.length;
			while (low < high) {
				const mid = (low + high) >>> 1;
				if (anchors[mid].getBoundingClientRect().bottom > y) high = mid;
				else low = mid + 1;
			}
			return anchors[low];
		}
		const top = () => pane.getBoundingClientRect().top;
		let restored: number | undefined;
		let width = 0;
		let height = 0;
		let target = messageId;
		if (!store.get(id)) pane.scrollTop = 0;
		function restore() {
			if (!pane.clientHeight) return;
			width = pane.clientWidth;
			height = pane.clientHeight;
			if (target && rows().some(row => row.dataset.anchor === target)) {
				store.set(id, { item: target, offset: 0, top: 0 });
				target = undefined;
			}
			const saved = store.get(id) as Anchor | undefined;
			if (follow) {
				setAway(!!saved);
				if (!saved) {
					pane.scrollTop = pane.scrollHeight;
					restored = pane.scrollTop;
					return;
				}
			}
			if (!saved) return;
			const row = saved.item && rows().find(node => node.dataset.anchor === saved.item);
			pane.scrollTop = row ? pane.scrollTop + row.getBoundingClientRect().top - top() - saved.offset : saved.top;
			restored = pane.scrollTop;
		}
		function save() {
			if (!pane.clientHeight || pane.scrollTop === restored) return;
			// Chromium can clamp scrollTop before ResizeObserver runs while
			// the grid switches between one and two panes. Keep the old anchor.
			if (follow && restored !== undefined && pane.scrollTop < restored &&
				pane.scrollTop + pane.clientHeight >= pane.scrollHeight - 1 &&
				(width !== pane.clientWidth || height !== pane.clientHeight)) {
				restore();
				return;
			}
			restored = undefined;
			if (follow) {
				const bottom = pane.scrollHeight - pane.clientHeight - pane.scrollTop < 22;
				setAway(!bottom);
				if (bottom) { store.set(id, undefined); return; }
			}
			const y = top();
			const row = firstVisible(y);
			const next = { item: row?.dataset.anchor, sequence: Number(row?.dataset.sequence) || undefined,
				offset: row ? row.getBoundingClientRect().top - y : 0, top: pane.scrollTop };
			if (JSON.stringify(next) !== JSON.stringify(store.get(id))) store.set(id, next);
		}
		restore();
		const observer = typeof ResizeObserver === "function" ? new ResizeObserver(restore) : undefined;
		observer?.observe(pane);
		observer?.observe(pane.firstElementChild!);
		const mutations = new MutationObserver(() => {
			cached = undefined;
			restore();
		});
		mutations.observe(pane, { childList: true, subtree: true, characterData: true });
		pane.addEventListener("scroll", save);
		return () => {
			observer?.disconnect();
			mutations.disconnect();
			pane.removeEventListener("scroll", save);
		};
	}, [store, id, follow, messageId, ordered]);
	return <>
		<div className="reading" ref={ref} role="region" aria-label={label} tabIndex={0}><div>{children}</div></div>
		{follow && away && <button className="latest secondary" onClick={jump}>↓ Latest</button>}
	</>;
}

// A result quote belongs to the verified conversation and branch. Append
// to the latest phone draft without importing a send request or consent.
export function useAppendDraft() {
	const store = useStore();
	return (scope: Scope, addition: string) => {
		const id = key(scope, "draft");
		const previous = store.get(id) as Draft | undefined;
		const text = (previous?.text ? previous.text + "\n\n" : "") + addition;
		store.set(id, { text, start: text.length, end: text.length, direction: "none", top: 0 } satisfies Draft);
		store.set("focus", id);
	};
}
