import { createContext, useContext, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { checkpoint, type NativePort } from "./bridge";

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

// The native handle is bound to a verified identity for its entire lifetime.
// Only view values belong here. Never store commands, consent or submissions.
class ViewStore {
	private values = new Map<string, unknown>();
	private listeners = new Set<() => void>();

	constructor(private handle: string, initial: string | undefined, private port: NativePort) {
		if (!initial) return;
		try {
			const parsed = JSON.parse(initial);
			if (parsed.v === 1 && parsed.handle === handle) this.values = new Map(parsed.entries);
		} catch { /* Ignore unreadable or obsolete snapshots. */ }
	}

	subscribe = (listener: () => void) => {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	};

	get = (name: string) => this.values.get(name);

	set = (name: string, value: unknown) => {
		if (Object.is(value, this.get(name))) return;
		if (value === undefined) this.values.delete(name);
		else this.values.set(name, value);
		for (const listener of this.listeners) listener();
		if (!this.handle) return;
		try {
			checkpoint(this.port, this.handle, JSON.stringify({ v: 1, handle: this.handle, entries: [...this.values] }));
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

export function useView<T>(scope: Scope, name: string, fallback: T) {
	const store = useStore();
	const id = key(scope, name);
	const saved = useSyncExternalStore(store.subscribe, () => store.get(id));
	return [saved === undefined ? fallback : saved as T, (value: T | undefined) => store.set(id, value)] as const;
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

export function DraftField({ scope, label, original = "", readOnly = false }: {
	scope: Scope; label: string; original?: string; readOnly?: boolean;
}) {
	const [draft, setDraft] = useDraft(scope, original);
	const ref = useRef<HTMLTextAreaElement>(null);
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
		<textarea ref={ref} readOnly={readOnly} autoComplete="off" value={draft.text} onChange={capture} onSelect={capture}
			onScroll={capture} onFocus={() => store.set("focus", id)} />
	</label>;
}

interface Anchor { item?: string; offset: number; top: number }

// Mark stable message/file/row identities with data-anchor. Restore relative
// to that content after reflow or a prepend, even when rows changed height.
export function ReadingPane({ scope, label, children }: { scope: Scope; label: string; children: ReactNode }) {
	const ref = useRef<HTMLDivElement>(null);
	const store = useStore();
	const id = key(scope, "anchor");
	useLayoutEffect(() => {
		const pane = ref.current!;
		const rows = () => Array.from(pane.querySelectorAll<HTMLElement>("[data-anchor]"));
		const top = () => pane.getBoundingClientRect().top;
		let restored: number | undefined;
		if (!store.get(id)) pane.scrollTop = 0;
		function restore() {
			const saved = store.get(id) as Anchor | undefined;
			if (!saved || !pane.clientHeight) return;
			const row = saved.item && rows().find(node => node.dataset.anchor === saved.item);
			pane.scrollTop = row ? pane.scrollTop + row.getBoundingClientRect().top - top() - saved.offset : saved.top;
			restored = pane.scrollTop;
		}
		function save() {
			if (!pane.clientHeight || pane.scrollTop === restored) return;
			restored = undefined;
			const y = top();
			const row = rows().find(node => node.getBoundingClientRect().bottom > y);
			const next = { item: row?.dataset.anchor, offset: row ? row.getBoundingClientRect().top - y : 0, top: pane.scrollTop };
			if (JSON.stringify(next) !== JSON.stringify(store.get(id))) store.set(id, next);
		}
		restore();
		const observer = typeof ResizeObserver === "function" ? new ResizeObserver(restore) : undefined;
		observer?.observe(pane);
		observer?.observe(pane.firstElementChild!);
		const mutations = new MutationObserver(restore);
		mutations.observe(pane, { childList: true, subtree: true, characterData: true });
		pane.addEventListener("scroll", save);
		return () => {
			observer?.disconnect();
			mutations.disconnect();
			pane.removeEventListener("scroll", save);
		};
	}, [store, id]);
	return <div className="reading" ref={ref} role="region" aria-label={label} tabIndex={0}><div>{children}</div></div>;
}
