import { Startup } from "./Startup";
import { Pull } from "./Pull";
import { createContext, useContext, useImperativeHandle, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { ChatArrow } from "./ChatArrow";
import { checkpoint, request, type NativePort } from "./bridge";
import { connectDrafts, type DraftSession } from "./draftBridge";
import { DraftStore, draftField, purgeV1Field } from "./draftStore";
import { Confirmation, Sheet } from "./Surface";
import { workspaceLimit } from "./hosts";
import type { Detail, Route } from "./Shell";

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

const device = { project: "" };
const destinationKey = key(device, "destination");

export function itemScope(project: string, target: Extract<Detail, { kind: "item" }>): Scope {
	return { project, form: "item", instance: target.item, version: target.createdAt || target.revision };
}

// Keep the section and its position longest when only part of a view fits.
const itemFields = ["technical", "execution", "section", "anchor"];

function promote<T>(entries: Map<string, T>, name: string) {
	const value = entries.get(name);
	if (value === undefined) return;
	entries.delete(name);
	entries.set(name, value);
}

// Read marks, reading positions and disclosure choices share a host-wide budget.
// Drafts, decisions and other navigation state stay outside this cache.
function cacheKind(name: string) {
	if (!name.startsWith("[")) return;
	const [, , , form, version, field] = JSON.parse(name);
	if (form === "automation/run" || form === "automation/session" && field === "owner")
		return field === "anchor" ? "position" : "disclosure";
	if (form === "inbox" && field === "seen") return "marks";
	if (form === "item" && itemFields.includes(field)) return field === "anchor" ? "position" : "disclosure";
	if ((form === "Details" || form === "Team") && field === "anchor") return "position";
	if (form === "Team" && ["assignments", "reports", "earlier"].includes(field)) return "disclosure";
	if (form === "Details" && field === "technical") return "disclosure";
	if (form === "evidence-text" || form === "questions" && field === "answerOpen") return "disclosure";
	if ((form === "chat/reply" || form === "review/reply") && (field === "sentFiles" || field === "expandedSteps" || field === "expandedRuns" || /^\["(?:step|part)",/.test(field))) return "disclosure";
	if (version && /^(changes\/|files\/|diff\/|Checks$|Reviews$)/.test(form)) return "position";
	return undefined;
}

type ActivityMarks = Record<string, string>;

// The native handle is bound to a verified identity for its entire lifetime.
// Only view values belong here. Never store commands, consent or submissions.
class ViewStore {
	private values = new Map<string, unknown>();
	private recent = new Map<string, number>();
	private recentSize = 0;
	private activeMarks?: string;
	private listeners = new Set<() => void>();

	readonly drafts: DraftStore;
	// A quote from a result can open a different screen. Only the next
	// navigation can consume that request, and it never enters a checkpoint.
	quotedReply?: { id: string; entered: boolean };
	readonly editors = new Map<string, HTMLTextAreaElement>();
	private closed = false;
	private deferred = false;
	private notify = () => { for (const listener of this.listeners) listener(); };

	constructor(readonly handle: string, session: DraftSession, private port: NativePort) {
		const parsed = session.workspace && JSON.parse(session.workspace);
		const valid = parsed && parsed.v === 1 && parsed.handle === handle;
		const schema = valid && parsed.draftSchema === 2 ? 2 : 1;
		this.drafts = new DraftStore(session, () => this.snapshot(), this.notify, () => {
			if (!this.deferred) return;
			this.deferred = false;
			this.checkpoint();
		}, schema);
		// The draft patch and the checkpoint use separate native writes.
		// Only mark the purge complete after the encrypted deletions commit.
		this.deferred = this.drafts.atRisk;
		if (!valid) return;
		const legacy = new Map<string, unknown>();
		const entries = new Map<string, unknown>(parsed.entries);
		// Set the protected window and restore the selected item last before
		// applying the cache budget to a legacy checkpoint.
		this.activateDestination(entries);
		let removed = false;
		for (const [name, value] of entries) {
			if (schema === 1 && purgeV1Field(name)) { removed = true; continue; }
			if (name === key({ project: "" }, "appearance")) continue;
			if (draftField(name)) legacy.set(name, value);
			else this.write(name, value);
		}
		this.drafts.migrate(legacy);
		if (removed && !legacy.size && !this.deferred) this.checkpoint();
	}

	close() {
		this.closed = true;
		this.drafts.close();
	}

	subscribe = (listener: () => void) => {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	};

	get = (name: string) => this.drafts.values.get(name) ?? this.values.get(name);

	// A project can open directly in Chat without ever mounting Inbox.
	private activateDestination(entries: Map<string, unknown>) {
		const destination = entries.get(destinationKey) as { id: string } | undefined;
		this.activeMarks = destination && key({ project: destination.id, form: "inbox" }, "seen");
		if (destination) this.activateRoute(destination.id, entries);
	}

	activateMarks(name: string) {
		if (!this.values.has(destinationKey)) this.activeMarks = name;
	}

	private activateRoute(project: string, entries: Map<string, unknown>) {
		const history = entries.get(key({ project }, "history")) as Route[] | undefined;
		const detail = Array.isArray(history) && history.at(-1)?.detail;
		if (detail && detail.kind === "item") this.activateItem(itemScope(project, detail), entries);
	}

	// Back can revisit an item without changing any values. Keep eviction
	// and the next checkpoint in the same order without scheduling a save.
	activateItem(scope: Scope, entries = this.values) {
		for (const field of itemFields) {
			const name = key(scope, field);
			promote(this.recent, name);
			promote(entries, name);
		}
	}

	private write(name: string, value: unknown) {
		this.values.delete(name);
		if (value !== undefined) this.values.set(name, value);
		if (!cacheKind(name)) return;
		this.recentSize -= this.recent.get(name) ?? 0;
		this.recent.delete(name);
		if (value === undefined) return;
		const size = JSON.stringify([name, value]).length + 1;
		this.recent.set(name, size);
		this.recentSize += size;
		this.trim();
	}

	private trim() {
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

	// Only consult local receipts when a complete host list would otherwise
	// claim there is nothing to check. A read never settles a phone receipt.
	unconfirmed(project: string, instances?: Set<string>) {
		for (const [id, value] of this.values) {
			if (!value || !id.startsWith("[") || !(id.endsWith('"uncertain"]') || id.endsWith('"status"]'))) continue;
			const [owner, instance, , form, , field] = JSON.parse(id);
			if (owner !== project || instances && !instances.has(instance)) continue;
			if (form === "task-controls" && field === "uncertain") return true;
			if (form === "receipt" && field === "status") {
				// Earlier v1 checkpoints distinguished pending and accepted receipts only by text.
				const receipt = value as { unconfirmed?: boolean; text?: string };
				if (receipt.unconfirmed ?? receipt.text === "Receipt unconfirmed. Check the current request before trying again.") return true;
			}
		}
		return false;
	}

	private snapshot() {
		const encode = (entries: [string, unknown][]) => JSON.stringify({ v: 1, handle: this.handle, draftSchema: 2, entries });
		const full = encode([...this.values]);
		if (full.length <= workspaceLimit || !this.recent.size) return full;
		// Reclaim cache space for receipts without disturbing the live reader
		// or dropping the active project's read marks.
		let length = full.length;
		const saved = new Map(this.values);
		for (const [id, size] of this.recent) {
			if (id === this.activeMarks) continue;
			saved.delete(id);
			length -= size;
			if (length <= workspaceLimit) break;
		}
		return encode([...saved]);
	}

	// Serialize taps against the last acknowledged marks. Concurrent navigation
	// checkpoints must include the pending write, but readers see the old value
	// until the registry accepts it. Never commit a trimmed or stale window.
	private savingMarks = Promise.resolve();
	private pendingMarks?: { name: string; previous?: ActivityMarks };
	marks(name: string) {
		return this.pendingMarks?.name === name ? this.pendingMarks.previous : this.get(name) as ActivityMarks | undefined;
	}

	saveMarks(name: string, update: (marks: ActivityMarks) => ActivityMarks, signal: AbortSignal, current: () => boolean) {
		const save = this.savingMarks.then(async () => {
			await this.drafts.durable();
			const valid = () => !this.closed && !signal.aborted && this.activeMarks === name && current();
			if (!valid()) throw new Error("Activity changed");
			const previous = this.marks(name);
			const next = update(previous ?? {});
			this.pendingMarks = { name, previous };
			this.write(name, next);
			try {
				await request(this.port, { op: "commitCheckpoint", handle: this.handle, workspace: this.snapshot() }, signal);
				if (!valid() || this.get(name) !== next) throw new Error("Activity changed");
			} catch (error) {
				this.write(name, previous);
				if (!this.closed && !this.deferred) this.checkpoint();
				throw error;
			} finally {
				this.pendingMarks = undefined;
				this.notify();
			}
		});
		this.savingMarks = save.catch(() => {});
		return save;
	}

	// Include the new value in any concurrent view checkpoints while waiting
	// for the registry to acknowledge the write. Revert on a failed save.
	async commit(name: string, value: unknown, signal: AbortSignal) {
		await this.drafts.durable();
		if (signal.aborted) throw new Error("Cancelled");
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
		if (this.closed || Object.is(value, this.get(name))) return;
		const field = draftField(name);
		if (field) {
			this.drafts.set(name, value);
			if (value === undefined) {
				const parts = JSON.parse(name);
				const ranges = parts[5] === "title" ? ["Title-range", "Title · optional-range"] :
					parts[5] === "form" || parts[5] === "settings" ? ["Max cost · USD-range"] : [];
				for (const range of ranges) {
					parts[5] = range;
					this.set(JSON.stringify(parts), undefined);
				}
			}
		} else {
			this.write(name, value);
			// Shell saves navigation synchronously, before the new pane mounts.
			if (name === destinationKey) {
				this.activateDestination(this.values);
				this.trim();
			} else if (name.endsWith('"history"]')) {
				this.activateRoute(JSON.parse(name)[0], this.values);
				if (this.quotedReply?.entered) this.quotedReply = undefined;
				else if (this.quotedReply) this.quotedReply.entered = true;
			}
		}
		this.notify();
		if (field || !save || !this.handle) return;
		// Preserve the durable request id until the matching text deletion
		// lands. A crash between commits can leave a receipt, never a
		// previously submitted draft with its request identity stripped.
		if (this.drafts.legacy || this.drafts.atRisk && value === undefined &&
			(name.endsWith('"intentId"]') || name.endsWith('"guidanceReceipt"]') || name.endsWith('"attempt"]'))) this.deferred = true;
		if (this.deferred) return;
		this.checkpoint();
	};

	private checkpoint() {
		try {
			checkpoint(this.port, this.handle, this.snapshot());
		} catch {
			window.dispatchEvent(new Event("ao-storage-error"));
		}
	}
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

export function useUnconfirmedReceipt(project: string | undefined, instances?: Set<string>) {
	const store = useStore();
	return useSyncExternalStore(store.subscribe, () => project !== undefined && store.unconfirmed(project, instances));
}

export function useActivityMarks(project: string) {
	const store = useStore();
	const scope = { project, form: "inbox" };
	const id = key(scope, "seen");
	useLayoutEffect(() => store.activateMarks(id), [store, id]);
	const marks = useSyncExternalStore(store.subscribe, () => store.marks(id));
	return [marks ?? {}, (update: (marks: ActivityMarks) => ActivityMarks, signal: AbortSignal, current: () => boolean) =>
		store.saveMarks(id, update, signal, current)] as const;
}

export function useTaskDraft(project: string, instances: string[]) {
	const store = useStore();
	return useSyncExternalStore(store.subscribe, () => {
		for (const [key, value] of store.drafts.values) {
			const [owner, instance, , form, , field] = JSON.parse(key);
			if (owner !== project || !instances.includes(instance) || form !== "chat/reply") continue;
			if (field === "draft" && (value as Draft)?.text || field === "quote" && value ||
				field === "files" && Array.isArray(value) && value.length) return true;
		}
		return false;
	});
}

// A stopped review may have no readable transcript. Enumerate only this
// pass's draft versions, without copying the draft into the navigation state.
export function useReviewCopies(project: string, instance: string, agent: string) {
	const store = useStore();
	const prefix = JSON.stringify([project, instance, agent, "review/reply"]).slice(0, -1) + ",";
	const saved = useSyncExternalStore(store.subscribe, () => {
		const versions = new Set<string>();
		for (const id of store.drafts.values.keys()) {
			if (id.startsWith(prefix)) versions.add(JSON.parse(id)[4]);
		}
		return JSON.stringify([...versions]);
	});
	return { handle: store.handle, versions: JSON.parse(saved) as string[] };
}

export function useClearView() {
	const store = useStore();
	return <T,>(scope: Scope, name: string, matches?: (value: T) => boolean) => {
		const id = key(scope, name);
		const value = store.get(id);
		if (value !== undefined && (!matches || matches(value as T))) store.set(id, undefined);
	};
}

export function useCommitView<T>(scope: Scope, name: string) {
	const store = useStore();
	return (value: T, signal: AbortSignal) => store.commit(key(scope, name), value, signal);
}

export function useAppearance() {
	const [theme, setTheme] = useView<"dark" | "light">(device, "theme", "dark");
	const [compact, setCompact] = useView(device, "compact", true);
	return { theme: theme === "light" ? "light" : "dark", setTheme, compact: compact !== false, setCompact };
}

export type LeaveGuard = (leave: () => void) => void;
export function useLeaveGuard() {
	return useContext(Context)?.drafts.guard;
}

export function useSaveDrafts() {
	const store = useStore();
	return () => store.drafts.durable();
}

function Recovery() {
	const store = useStore();
	const drafts = store.drafts;
	const warning = useSyncExternalStore(store.subscribe, () => drafts.warning);
	const [copy, select] = useState(false);
	const [confirm, ask] = useState(false);
	const [saving, wait] = useState(false);
	const [failed, report] = useState(false);
	const [storage, problem] = useState(false);
	useLayoutEffect(() => {
		const fail = () => problem(true);
		window.addEventListener("ao-storage-error", fail);
		return () => window.removeEventListener("ao-storage-error", fail);
	}, []);
	function close() {
		drafts.dismiss();
		select(false);
		ask(false);
		report(false);
		problem(false);
	}
	async function retry() {
		wait(true);
		if (await drafts.retry()) close();
		else report(true);
		wait(false);
	}
	if (!warning && !storage) return null;
	const unsaved = drafts.unsaved;
	return <Sheet small title={warning ? "Brief not saved" : "Couldn’t save on this phone"} close={close}>
		<p role="alert">{warning ? "The phone couldn’t store this edit. Copy unsaved text before leaving. Retry saves only on this phone." :
			"Copy unsent text before leaving. Check available storage on this phone."}</p>
		{unsaved.length > 0 && <button className="secondary" onClick={() => select(true)}>Select unsaved brief</button>}
		{failed && <p role="status">Still unable to save. Check available storage.</p>}
		{warning?.leave && <button className="danger" onClick={() => ask(true)}>Leave without saving…</button>}
		<div className="actions recovery">
			<button className="secondary" onClick={close}>Keep editing</button>
			{warning && <button disabled={saving} onClick={retry}>Retry save</button>}
		</div>
		{copy && <Sheet title="Copy before leaving" close={() => select(false)} small>
			{unsaved.map((value, i) => <textarea key={i} aria-label="Unsaved text" data-restore-focus={i === 0 ? "" : undefined}
				readOnly value={value} onFocus={e => e.currentTarget.select()} />)}
			<button onClick={close}>Keep editing</button>
		</Sheet>}
		{confirm && warning?.leave && <Confirmation title="Leave without saving?" cancel={() => ask(false)}
			confirmLabel="Leave without saving" confirm={() => { close(); warning.leave?.(); }}>
			Changes since the last phone save may be lost. Copy your text first.
		</Confirmation>}
	</Sheet>;
}

function applyAppearance(theme: unknown, compact: unknown) {
	const root = document.documentElement;
	root.dataset.theme = theme === "light" ? "light" : "dark";
	root.dataset.density = compact === false ? "normal" : "compact";
}

// A switch can leave the new pairing waiting for its draft channel. Use
// only the appearance entries in the selected pairing's local snapshot.
function openingAppearance(handle: string, initial?: string) {
	let entries: Map<string, unknown> | undefined;
	if (handle && initial) {
		try {
			const parsed = JSON.parse(initial);
			if (parsed.v === 1 && parsed.handle === handle) entries = new Map(parsed.entries);
		} catch { /* The draft channel owns workspace recovery. */ }
	}
	applyAppearance(entries?.get(key(device, "theme")), entries?.get(key(device, "compact")));
}

function AppearanceProvider({ children }: { children: ReactNode }) {
	const { theme, compact } = useAppearance();
	useLayoutEffect(() => applyAppearance(theme, compact), [theme, compact]);
	return <>{children}<Recovery /></>;
}

interface Props {
	handle: string; initial?: string; port: NativePort; children: ReactNode; guard?: RefObject<LeaveGuard | null>;
	onOpenError?: () => void;
	preserveAppearance?: boolean;
}
export function Workspace(props: Props) {
	return <BoundWorkspace key={props.handle} {...props} />;
}

function BoundWorkspace({ handle, port, children, guard, initial, onOpenError, preserveAppearance }: Props) {
	const [store, set] = useState<ViewStore>();
	const [failed, fail] = useState(false);
	const [attempt, retry] = useState(0);
	useLayoutEffect(() => {
		if (!preserveAppearance) openingAppearance(handle, initial);
		let active: ViewStore | undefined;
		function ready(session: DraftSession) {
			active = new ViewStore(handle, session, port);
			if (guard) guard.current = active.drafts.guard;
			set(active);
		}
		const close = handle ? connectDrafts(handle, ready, onOpenError ?? (() => fail(true)), initial) :
			ready({ workspace: "", entries: {}, async write() {} });
		return () => {
			close?.();
			if (guard) guard.current = null;
			active?.close();
		};
	}, [handle, port, attempt]);
	if (!store && !failed) return <Startup stage="Opening phone drafts…" />;
	if (!store) return <main className="startup">
		<p role="alert">Couldn’t open phone drafts. Saved copies have been kept.</p>
		<button onClick={() => { fail(false); retry(attempt + 1); }}>Retry</button>
	</main>;
	return <Context.Provider value={store}>
		{preserveAppearance ? children : <AppearanceProvider>{children}</AppearanceProvider>}
	</Context.Provider>;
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

// Measure wrapping without collapsing the live textarea. Even a temporary
// height of zero lets Chromium clamp the neighboring transcript's scrollTop.
function layoutReply(input: HTMLTextAreaElement, expanded: boolean, reveal: boolean) {
	const focused = reveal && document.activeElement === input;
	if (expanded && !focused) return;
	const width = input.getBoundingClientRect().width;
	if (!width) return;
	const mirror = document.createElement("div");
	mirror.className = "reply-measure";
	mirror.style.width = width + "px";
	// Give a final empty line a box, including after a trailing newline.
	const text = document.createTextNode(input.value + "\u200b");
	mirror.append(text);
	input.after(mirror);
	const box = mirror.getBoundingClientRect();
	if (!expanded) input.style.height = box.height + "px";
	if (focused && input.scrollHeight > input.clientHeight) {
		const range = new Range();
		const index = input.selectionDirection === "backward" ? input.selectionStart : input.selectionEnd;
		range.setStart(text, index);
		// A collapsed range between two newlines has no rectangle in Blink.
		range.setEnd(text, index + 1);
		const caret = range.getBoundingClientRect();
		const y = caret.top - box.top - input.clientTop - input.scrollTop;
		if (y < 0) input.scrollTop += Math.floor(y);
		else if (y + caret.height > input.clientHeight) input.scrollTop += Math.ceil(y + caret.height - input.clientHeight);
	}
	mirror.remove();
}

export function DraftField({ scope, label, original = "", readOnly = false, editor, submit, placeholder, expanded, showLabel }: {
	showLabel?: boolean;
	editor?: RefObject<HTMLTextAreaElement | null>; submit?: () => void; placeholder?: string; expanded?: boolean;
	scope: Scope; label: string; original?: string; readOnly?: boolean;
}) {
	const [draft, setDraft] = useDraft(scope, original);
	const internal = useRef<HTMLTextAreaElement>(null);
	const ref = editor ?? internal;
	const composing = useRef(false);
	useLayoutEffect(() => {
		if (editor && !expanded) layoutReply(editor.current!, false, false);
	}, [draft.text, editor, expanded]);
	const id = key(scope, "draft");
	const store = useStore();
	useLayoutEffect(() => {
		const field = ref.current!;
		if (editor) store.editors.set(id, field);
		// Restore a chat selection even on a cold start, but only raise the
		// keyboard for an explicit action. Ignore legacy saved chat focus.
		const quoted = store.quotedReply?.id === id;
		if (quoted) store.quotedReply = undefined;
		if (expanded || quoted || !editor && store.get("focus") === id) {
			field.dataset.restoreFocus = "";
			field.focus({ preventScroll: true });
		}
		const restore = () => {
			if (field.isConnected && field.value === draft.text) {
				field.setSelectionRange(draft.start, draft.end, draft.direction);
				field.scrollTop = draft.top;
			}
		};
		// The parent sheet enters the top layer after its children mount.
		// Hidden textareas cannot restore a scroll offset until then.
		if (expanded || field.closest("dialog:not([open])")) queueMicrotask(restore);
		else restore();
		let frame = 0;
		const reveal = () => {
			cancelAnimationFrame(frame);
			frame = requestAnimationFrame(() => {
				if (!field.isConnected) return;
				if (editor) layoutReply(field, !!expanded, true);
				if (document.activeElement === field) field.scrollIntoView?.({ block: "nearest" });
			});
		};
		// WebView can change the selection without a key or pointer event
		// (hardware shortcuts and selection handles). Save it before teardown.
		const selected = () => { if (document.activeElement === field) capture(); };
		if (editor) field.addEventListener("select", selected);
		const observer = editor && typeof ResizeObserver === "function" ? new ResizeObserver(reveal) : undefined;
		observer?.observe(field);
		if (editor) document.fonts?.addEventListener("loadingdone", reveal);
		window.addEventListener("resize", reveal);
		window.addEventListener("ao-window", reveal);
		return () => {
			field.removeEventListener("select", selected);
			if (store.editors.get(id) === field) store.editors.delete(id);
			observer?.disconnect();
			cancelAnimationFrame(frame);
			document.fonts?.removeEventListener("loadingdone", reveal);
			window.removeEventListener("resize", reveal);
			window.removeEventListener("ao-window", reveal);
		};
	}, [id, store, editor, expanded]);
	function capture() {
		if (readOnly || !ref.current) return;
		const input = ref.current;
		const next = { text: input.value, start: input.selectionStart, end: input.selectionEnd,
			direction: input.selectionDirection, top: input.scrollTop };
		if (JSON.stringify(next) !== JSON.stringify(store.get(id))) setDraft(next);
	}
	return <label className="draft">{(!placeholder || showLabel) && label}
		<textarea ref={ref} aria-label={placeholder ? label : undefined} placeholder={placeholder} rows={editor ? 1 : undefined} readOnly={readOnly}
			onCompositionStart={() => { composing.current = true; }}
			onCompositionEnd={() => { composing.current = false; }}
			onKeyDown={e => {
				if (submit && (e.ctrlKey || e.metaKey) && e.key === "Enter" && !e.shiftKey && !e.altKey &&
					!composing.current && !e.nativeEvent.isComposing && e.keyCode !== 229) {
					e.preventDefault();
					if (!e.repeat) submit();
				}
			}} autoComplete="off" value={draft.text} onChange={capture} onSelect={capture} onBlur={editor ? capture : undefined}
			onScroll={capture} onFocus={editor ? undefined : () => store.set("focus", id)} />
	</label>;
}

export interface Anchor { item?: string; start?: string; sequence?: number; offset: number; top: number }

// Nested evidence shares its enclosing pane's checkpoint. Pass only its
// key so scrolling doesn't re-render the pane or its readers.
const ReadingPosition = createContext<string | undefined>(undefined);

// Mark stable message/file/row identities with data-anchor. Restore relative
// to that content after reflow or a prepend, even when rows changed height.
export function useReadingAnchor(scope?: Scope) {
	const store = useStore();
	const parent = useContext(ReadingPosition);
	const id = scope ? key(scope, "anchor") : parent;
	return id ? store.get(id) as Anchor | undefined : undefined;
}

// Chromium can dispatch touch down/up to one row but synthesize the click
// on its neighbour if a live update moved the list. Follow only the original
// navigation button, never forward a submission or synthesize a scrolling tap.
function useNavigationTap() {
	const press = useRef<{ id: number; button: HTMLButtonElement; identity: string }>(undefined);
	const [missing, report] = useState(false);
	const identity = (button: HTMLButtonElement) => JSON.stringify([
		button.dataset.anchor, button.dataset.created, button.dataset.destination, button.dataset.activityAction,
	]);
	return {
		missing,
		onPointerDownCapture(event: React.PointerEvent) {
			press.current = undefined;
			report(false);
			if (!event.isPrimary || !(event.target instanceof Element)) return;
			const button = event.target.closest<HTMLButtonElement>("button.task-row[data-anchor], button[data-destination], button[data-activity-action]");
			// Mouse and pen presses on a chat also need to reject a changed
			// request, but only touch gets synthetic click redirection.
			if (event.pointerType !== "touch" && !button?.matches(".chat-row, [data-activity-action]")) return;
			if (button && !button.matches(":disabled")) press.current = { id: event.pointerId, button, identity: identity(button) };
		},
		onPointerCancelCapture() { press.current = undefined; },
		onClickCapture(event: React.MouseEvent) {
			const original = press.current;
			if (!original || (event.nativeEvent as PointerEvent).pointerId !== original.id) return;
			press.current = undefined;
			const { button } = original;
			const available = button.isConnected && button.getClientRects().length && identity(button) === original.identity &&
				!button.closest(':disabled, [aria-disabled="true"], [inert]');
			if (available && button.contains(event.target as Node)) return;
			event.preventDefault();
			event.stopPropagation();
			// An Activity opener can mark its row read too. Never redirect
			// either action if the row moved or its version changed.
			if (button.hasAttribute("data-activity-action")) return;
			if (!available) { report(true); return; }
			if ((event.nativeEvent as PointerEvent).pointerType !== "touch") return;
			button.focus({ preventScroll: true });
			button.click();
		},
	};
}

export function ReadingPane({ scope, label, children, follow, messageId, ordered, refresh, refreshLabel, jumpRef }: {
	jumpRef?: RefObject<(() => void) | null>;
	scope: Scope; label: string; children: ReactNode; follow?: boolean; messageId?: string | { id: string; sequence: number }; refresh?: () => unknown; refreshLabel?: string; ordered?: boolean | "groups";
}) {
	const ref = useRef<HTMLDivElement>(null);
	const store = useStore();
	const id = key(scope, "anchor");
	const details = scope.form === "Details";
	const trackFocus = ordered === "groups" || details;
	const trackTrigger = scope.form === "Team" || scope.form === "Reviews" || scope.form === "Results" || scope.form === "files/archive-list" || details;
	const [away, setAway] = useState(false);
	const { missing, ...tap } = useNavigationTap();
	function jump() {
		const pane = ref.current!;
		store.set(id, undefined);
		pane.scrollTop = pane.scrollHeight;
		setAway(false);
	}
	useImperativeHandle(jumpRef, () => jump);
	useLayoutEffect(() => {
		if (scope.form === "item") store.activateItem(scope);
		const pane = ref.current!;
		let cached: HTMLElement[] | undefined;
		let groups: HTMLElement[][] | undefined;
		function rows() {
			if (cached) return cached;
			const anchors = Array.from(pane.querySelectorAll<HTMLElement>("[data-anchor]"));
			if (ordered) cached = anchors;
			return anchors;
		}
		const findAnchor = (item?: string) => item && rows().find(node => node.dataset.anchor === item);
		function firstVisible(y: number) {
			// Adjacent lanes restart at the same height. Search each ordered
			// group in traversal order, including after a one-column reflow.
			if (ordered === "groups") {
				groups ??= Array.from(pane.querySelectorAll("[data-anchor-group]"),
					group => Array.from(group.querySelectorAll<HTMLElement>("[data-anchor]")));
				for (const group of groups) {
					const row = firstAfter(group, y);
					if (row) return row;
				}
				return;
			}
			if (!ordered) return rows().find(node => node.getBoundingClientRect().bottom > y);
			return firstAfter(rows(), y);
		}
		function firstAfter(anchors: HTMLElement[], y: number) {
			let low = 0, high = anchors.length;
			while (low < high) {
				const mid = (low + high) >>> 1;
				// scrollTop is rounded to CSS pixels. Ignore a subpixel sliver
				// of the previous row after scrollIntoView or a fold.
				if (anchors[mid].getBoundingClientRect().bottom > y + .5) high = mid;
				else low = mid + 1;
			}
			return anchors[low];
		}
		const top = () => pane.getBoundingClientRect().top;
		const chat = follow ? pane.closest(".chat") : null;
		const replyHeight = () => chat?.querySelector(":scope > .reply")?.clientHeight ?? 0;
		const workHeight = () => chat?.querySelector(":scope > .chat-work")?.clientHeight ?? 0;
		let lastTop: number | undefined;
		let width = 0;
		let height = 0;
		let viewportHeight = 0;
		let previousReplyHeight = 0;
		let previousWorkHeight = 0;
		const request = typeof messageId === "object" ? messageId : undefined;
		let target = typeof messageId === "string" ? messageId : request?.id;
		if (!store.get(id)) pane.scrollTop = 0;
		const atBottom = () => pane.scrollHeight - pane.clientHeight - pane.scrollTop < 2;
		function restore() {
			if (!pane.clientHeight) return;
			width = pane.clientWidth;
			height = pane.clientHeight;
			viewportHeight = window.innerHeight;
			previousReplyHeight = replyHeight();
			previousWorkHeight = workHeight();
			const original = store.get(id) as (Anchor & { requestContext?: Anchor }) | undefined;
			let saved = original;
			const pinned = findAnchor(target);
			if (pinned) {
				// A collapsed group borrows its first step's anchor. Wait for
				// useTimeline to reveal that row before consuming the pin.
				if (pinned.matches(".step-group > button")) return;
				const step = pinned.closest(".step-group");
				const offset = step?.querySelector(":scope > button[aria-expanded=true]")?.getBoundingClientRect().height ?? 0;
				// Keep a little preceding context when there is room. Retain
				// the exact request and its cursor for folds and Back.
				const room = height - pinned.offsetHeight - 53;
				saved = { item: target, sequence: request?.sequence,
					offset: request ? Math.max(0, Math.min(96, room)) : offset, top: 0 };
				target = undefined;
			}
			if (follow && !saved) {
				pane.scrollTop = pane.scrollHeight;
				lastTop = pane.scrollTop;
				setAway(false);
				return;
			}
			if (!saved) return;
			let row = findAnchor(saved.item);
			// A resolved request can fold into the preceding steps. Only
			// promote a fallback that is actually in the restored history.
			if (!row && saved.requestContext) {
				row = findAnchor(saved.requestContext.item);
				if (row) saved = saved.requestContext;
			}
			if (row) {
				const box = row.getBoundingClientRect();
				// A hinge can shorten the pane below a focused card. Keep its
				// original offset for unfolding and respect partially scrolled rows.
				// Leave room for the focus outline on Details links.
				const bottom = height - box.height - (details ? 6 : 0);
				const offset = (ordered === "groups" || trackTrigger) && row.contains(document.activeElement)
					? Math.min(saved.offset, Math.max(0, bottom)) : saved.offset;
				pane.scrollTop += box.top - top() - offset;
				// Save the nearby row with the request so it survives Back.
				// Recompute after a fold or prepend, including on a later visit.
				if (pinned && request || saved.requestContext) {
					const context = position();
					if (JSON.stringify(context) !== JSON.stringify(saved.requestContext))
						saved = { ...saved, top: context.top, requestContext: context };
				}
			} else pane.scrollTop = saved.top;
			if (saved !== original) store.set(id, saved);
			// Keep the anchor through a temporary clamp, but only offer a
			// jump when there is content below the restored position.
			if (follow) setAway(!atBottom());
			lastTop = pane.scrollTop;
		}
		function atTemporaryBottom() {
			// Space can open up before the reply or Writing row grows.
			// Only a scroll to that intermediate bottom can be a clamp.
			if (!chat) return false;
			const temporaryHeight = pane.clientHeight + Math.max(0, replyHeight() - previousReplyHeight)
				+ Math.max(0, workHeight() - previousWorkHeight);
			const temporaryBottom = Math.max(0, pane.scrollHeight - temporaryHeight);
			return temporaryHeight > height + 1 && Math.abs(temporaryBottom - pane.scrollTop) <= 1;
		}
		function save() {
			if (!pane.clientHeight || pane.scrollTop === lastTop) return;
			// A fold or keyboard resize can clamp Chat to a temporary bottom
			// before ResizeObserver runs. When only the reply shrinks, scrolling
			// past the new bottom into history is a deliberate reading action.
			const resized = width !== pane.clientWidth || height !== pane.clientHeight;
			const reflow = resized && follow && (width !== pane.clientWidth || viewportHeight !== window.innerHeight);
			// The reply and Writing row can consume all the space released
			// by a fold, leaving the final pane at its original height.
			const clamped = lastTop !== undefined && pane.scrollTop < lastTop &&
				((resized && pane.scrollTop + pane.clientHeight >= pane.scrollHeight - 1) || atTemporaryBottom());
			if (reflow || clamped) {
				restore();
				return;
			}
			lastTop = pane.scrollTop;
			if (follow) {
				const bottom = atBottom();
				setAway(!bottom);
				if (bottom) { store.set(id, undefined); return; }
			}
			remember();
		}
		function position(): Anchor {
			const y = top();
			// Tab can move focus without scrolling. Keep a focused control
			// anchored across folds until the reader scrolls past it.
			const focused = trackFocus && pane.contains(document.activeElement)
				? document.activeElement?.closest<HTMLElement>("[data-anchor]") : undefined;
			const box = focused?.getBoundingClientRect();
			const row = box && box.top >= y && box.bottom <= y + pane.clientHeight ? focused : firstVisible(y);
			// Include the beginning of the expanded run in the history request
			// on Back, while restoring the offset against the actual step.
			const group = row?.parentElement?.dataset;
			return { item: row?.dataset.anchor, start: group?.start,
				sequence: Number(group?.startSequence ?? row?.dataset.sequence) || undefined,
				offset: row ? row.getBoundingClientRect().top - y : 0, top: pane.scrollTop };
		}
		function remember() {
			const next = position();
			if (JSON.stringify(next) !== JSON.stringify(store.get(id))) store.set(id, next);
		}
		// Expanding a large step group or selecting text at the tail is an
		// explicit reading action. Keep that position as the live head grows.
		function hold(event: Event) {
			if (!pane.clientHeight) return;
			if (trackTrigger) {
				// Record the actual trigger before its body disappears or navigation
				// unmounts it. A keyboard action can precede the scroll event.
				const trigger = event.target instanceof Element && event.target.closest<HTMLElement>("button[data-anchor][data-destination]");
				if (trigger && trigger.closest(".reading") === pane) {
					const box = trigger.getBoundingClientRect();
					const offset = Math.max(0, Math.min(box.top - top(), pane.clientHeight - box.height));
					store.set(id, { item: trigger.dataset.anchor, offset, top: pane.scrollTop });
				}
				return;
			}
			const button = event.target instanceof Element && event.target.closest<HTMLElement>("[data-disclosure]");
			if (button) {
				// The pinned button moves independently of its content. Before
				// removing a deep anchor, point at the collapsed summary instead.
				const offset = Math.max(0, button.getBoundingClientRect().top - top());
				const openingGroup = button.dataset.anchor && button.ariaExpanded === "false";
				const parent = button.parentElement!.dataset;
				store.set(id, { item: button.dataset.disclosure, sequence: Number(parent.startSequence ?? parent.sequence),
					offset: offset + (openingGroup ? button.offsetHeight : 0), top: pane.scrollTop });
				button.focus({ preventScroll: true });
				return;
			}
			if (store.get(id)) return;
			if (event.type === "selectionchange") {
				if (pane.querySelector("textarea:focus, input:focus")) return;
				const selection = window.getSelection();
				if (!selection || selection.isCollapsed || !pane.contains(selection.anchorNode)) return;
			} else if (!(event.target instanceof Element && event.target.closest("summary, .step button"))) return;
			remember();
		}
		if (follow || trackTrigger) pane.addEventListener("click", hold, true);
		if (follow) document.addEventListener("selectionchange", hold);
		restore();
		const observer = typeof ResizeObserver === "function" ? new ResizeObserver(restore) : undefined;
		observer?.observe(pane);
		observer?.observe(pane.firstElementChild!);
		const mutations = new MutationObserver(() => {
			cached = groups = undefined;
			restore();
		});
		mutations.observe(pane, { childList: true, subtree: true, characterData: true,
			...(follow && { attributeFilter: ["data-anchor"] }),
			...(ordered === "groups" && { attributeFilter: ["style"] }) });
		function onFocus(event: FocusEvent) {
			// Shell returns focus after the initial restore. Reapply the saved
			// offset with the link focused so a shorter pane clamps it without
			// replacing the anchor with the first visible row.
			const button = event.target;
			if (details && button instanceof HTMLButtonElement && button.dataset.destination &&
				button.dataset.anchor === (store.get(id) as Anchor | undefined)?.item) {
				restore();
				return;
			}
			remember();
		}
		if (trackFocus) pane.addEventListener("focusin", onFocus);
		pane.addEventListener("scroll", save);
		return () => {
			observer?.disconnect();
			mutations.disconnect();
			pane.removeEventListener("focusin", onFocus);
			pane.removeEventListener("scroll", save);
			pane.removeEventListener("click", hold, true);
			document.removeEventListener("selectionchange", hold);
		};
	}, [store, id, follow, messageId, ordered, details, trackTrigger, trackFocus]);
	return <>
		<div className="reading" ref={ref} role="region" aria-label={label} tabIndex={0} {...tap}>
			<ReadingPosition.Provider value={id}>
				{refresh ? <Pull scope={id} name={refreshLabel ?? label} read={refresh}><div>{children}</div></Pull> : <div>{children}</div>}
			</ReadingPosition.Provider>
		</div>
		{missing && <p role="status">That destination changed. Choose it again from the updated list.</p>}
		{follow && away && <button className="chat-arrow latest" aria-label="Jump to latest" onClick={jump}><ChatArrow down /></button>}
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
		if (scope.form !== "chat/reply") store.set("focus", id);
		// The matching scoped reply can already be visible alongside a patch.
		const editor = store.editors.get(id);
		if (!editor?.getClientRects().length || document.querySelector("dialog[open]")) {
			if (scope.form === "chat/reply") store.quotedReply = { id, entered: false };
			return false;
		}
		editor.focus({ preventScroll: true });
		requestAnimationFrame(() => {
			if (document.activeElement !== editor || editor.value !== text) return;
			editor.setSelectionRange(text.length, text.length);
			editor.scrollTop = editor.scrollHeight;
		});
		return true;
	};
}
