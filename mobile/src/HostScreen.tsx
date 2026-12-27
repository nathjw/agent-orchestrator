import { UnpairedHostView } from "@aoagents/product-ui/UnpairedHostView";
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useProjects, ProjectStatus } from "./useProjects";
import { ProjectHome } from "./ProjectHome";
import type { PairedClient } from "./client";
import { Frame } from "./Shell";
import { Workspace, type LeaveGuard } from "./Workspace";
import { Confirmation, useBack } from "./Surface";
import { useWindow } from "./window";
import { remember, saveEditor, request, type Command, type Fields, type NativePort } from "./bridge";
import { HostScopes, messages, type Host, type Snapshot } from "./hosts";

const empty: Fields = { label: "", address: "", trusted: false };
const paths = {
	server: "M3 4h18v6H3zM3 14h18v6H3zM7 7h1M7 17h1",
	shield: "M12 2 3 6v6c0 5 5 8 9 10 4-2 9-5 9-10V6zM8 12l3 3 5-6",
	back: "M20 12H4m7-7-7 7 7 7",
	plus: "M5 12h14M12 5v14",
	settings: "M3 7h4m4 0h10M3 17h10m4 0h4M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0",
};

function Icon({ name }: { name: keyof typeof paths }) {
	return <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"
		strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}

function shortStatus(status: Host["status"]) {
	switch (status) {
		case "REVOKED": return "Revoked";
		case "STALE": return "Not checked";
		case "ONLINE": return "Verified";
		case "OFFLINE": return "Offline";
		default: return "Check connection";
	}
}

interface Draft extends Fields { page: string; confirm: boolean }
interface Position { field?: string; start?: number; end?: number; listTop?: number; detailTop?: number }
const picker = { ...empty, page: "", confirm: false };

// Accept unfinished host/port input, but never retain userinfo, paths, queries or fragments.
function recoverableAddress(value: string) {
	return /^(?:https?:\/\/)?[a-z0-9.:\[\]-]*\/?$/i.test(value.trim()) ? value : "";
}

function restored(view: string | undefined, initial: Snapshot): Draft & Position {
	const fallback = initial.hosts.length ? picker : { ...picker, page: "pair" };
	if (view) {
		try {
			const value = JSON.parse(view);
			if ((value.page === "pair" || (!value.page && initial.hosts.length) || initial.hosts.some(h => h.handle === value.page)) &&
				typeof value.label === "string" && typeof value.address === "string") {
				return { ...value, address: recoverableAddress(value.address), trusted: false, confirm: false };
			}
		} catch { /* Discard an interrupted view. */ }
	}
	return fallback;
}

function requiresTrust(address: string, original?: Host) {
	return !!address && !/^https:\/\//i.test(address) && address !== original?.address;
}

function HostFields({ draft, original, update, disabled }: {
	draft: Draft; original?: Host; update: (fields: Partial<Fields>) => void; disabled: boolean;
}) {
	const raw = draft.address.trim();
	const target = raw.includes("://") ? raw : "http://" + raw;
	const safe = recoverableAddress(raw);
	const needsTrust = safe && requiresTrust(raw, original);
	return <>
		<label>Host name<input id="label" disabled={disabled} required maxLength={50} autoComplete="off" value={draft.label}
			onChange={e => update({ label: e.target.value })} placeholder="Linux host" /></label>
		<label>Address<input id="address" disabled={disabled} required maxLength={300} inputMode="url" autoCapitalize="none"
			spellCheck={false} autoComplete="off" value={draft.address} placeholder="host:port"
			onChange={e => update({ address: e.target.value, trusted: false })} /></label>
		{raw && (safe ? <p className="target">Destination <bdi>{target}</bdi></p> :
			<p role="alert">{messages.ADDRESS}</p>)}
		{needsTrust && <label className="trust"><input id="trust" disabled={disabled} type="checkbox" required checked={draft.trusted}
			onChange={e => update({ trusted: e.target.checked })} />
			I trust this network or tunnel. HTTP sends the code and device token without encryption.</label>}
	</>;
}

// Screens inside the shell consume the latest selection and its cancellation
// signal together. A revoked or forgotten handle cannot create another scope.
const Connections = createContext<{ snapshot: Snapshot; scopes: HostScopes; client?: PairedClient; writable: boolean } | undefined>(undefined);

export function useHosts() {
	const context = useContext(Connections);
	if (!context) throw new Error("Host provider unavailable");
	return context;
}

type Props = { port: NativePort; initial: Snapshot; view?: string; coldLaunch?: boolean };
export function HostScreen({ port, initial, view, coldLaunch }: Props) {
	const guard = useRef<LeaveGuard | null>(null);
	const firstHost = useRef(coldLaunch && !initial.editor ? initial.active : undefined);
	const size = useWindow();
	const [draftsUnavailable, unavailable] = useState(false);
	const [managing, manage] = useState(!!initial.editor);
	const [discard, setDiscard] = useState(false);
	const [main, setMain] = useState<HTMLElement | null>(null);
	const [snapshot, setSnapshot] = useState(initial);
	const [start] = useState(() => restored(view || initial.editor, initial));
	const position = useRef<Position>({ listTop: start.listTop, detailTop: start.detailTop,
		field: start.field, start: start.start, end: start.end });
	const savedEditor = useRef(initial.editor ?? "");
	const [draft, setDraft] = useState<Draft>(start);
	const [busy, setBusy] = useState("");
	// Reconnect refreshes the current view. Other operations can close the form.
	const editingLocked = !!busy && busy !== "reconnect";
	const [notice, setNotice] = useState("");
	const [failure, setFailure] = useState<{ op: Command["op"]; message: string; handle?: string }>();
	const [scopes] = useState(() => {
		const value = new HostScopes();
		value.sync(initial);
		return value;
	});
	const needsRefresh = useRef(true);
	const pending = useRef<AbortController | null>(null);
	const detail = useRef<HTMLElement>(null);
	const list = useRef<HTMLElement>(null);
	const { hosts, active } = snapshot;
	const selected = hosts.find(h => h.handle === active);
	const editing = hosts.find(h => h.handle === draft.page);
	const pairing = draft.page === "pair";
	const showing = pairing || !!editing;
	const dirty = draft.label !== (editing?.label ?? "") || draft.address !== (editing?.address ?? "");
	const wide = size.split && !!hosts.length;
	const spansFold = wide && size.separated;
	const visibleHandle = pairing ? undefined : editing?.handle ?? active;
	const error = failure && (!failure.handle || failure.handle === visibleHandle) ? failure.message : "";

	function navigate(host?: Host | "pair") {
		if (editing && savedEditor.current) {
			saveEditor(port, editing.handle, "");
			savedEditor.current = "";
		}
		position.current = { listTop: position.current.listTop };
		setDraft(host === "pair" ? { ...picker, page: "pair" } : host ?
			{ ...picker, page: host.handle, label: host.label, address: host.address } : picker);
		setFailure(undefined);
		setNotice("");
	}

	const feed = useProjects(selected, busy, () => {
		if (active && selected?.status !== "REVOKED") void run({ op: "reconnect", handle: active }, "refresh");
	}, storageFailed => void run({ op: "hosts" }, storageFailed ? "revocationStorageFailure" : "refresh"));

	async function run(command: Command, refresh?: "refresh" | "revocationStorageFailure") {
		if (guard.current && (command.op === "select" || command.op === "pair" || command.op === "forget")) {
			guard.current(() => void execute(command));
			return;
		}
		return execute(command, refresh);
	}

	async function execute(command: Command, refresh?: "refresh" | "revocationStorageFailure") {
		if (pending.current && command.op !== "forget") return;
		feed.pause();
		pending.current?.abort();
		const handle = "handle" in command ? command.handle : undefined;
		function reportFailure(message: string, next?: Snapshot) {
			// Native may commit a switch before replying. Keep unconfirmed switches visible in the picker.
			const target = command.op === "select" && next?.active !== handle ? undefined : handle;
			setFailure({ op: command.op, handle: target, message });
		}
		const controller = new AbortController();
		pending.current = controller;
		setBusy(command.op);
		if (!refresh) { setNotice(""); setFailure(undefined); }
		try {
			const result = await request(port, command, controller.signal);
			if (controller.signal.aborted) return;
			feed.bind(result.generation);
			const next = result.snapshot;
			if (next) {
				if (next.active !== active || command.op === "select" && !result.error) unavailable(false);
				scopes.sync(next);
				setSnapshot(next);
			}
			if (refresh) {
				if (!showing) setNotice("");
				if (refresh === "revocationStorageFailure") {
					reportFailure("Secure storage couldn’t save the revocation. The old pairing and drafts may return after restart.", next);
				} else if (!next || result.error === "STORAGE") reportFailure(messages.STORAGE, next);
				else if (!showing) setFailure(undefined);
				else if (!result.error) {
					setFailure(previous => previous?.op === "reconnect" && previous.handle === handle ? undefined : previous);
				}
				return;
			}
			const paired = command.op === "pair" && next && next.hosts.length > hosts.length;
			if (paired || command.op === "select" && !result.error) manage(false);
			if (paired) {
				navigate();
				setNotice(!result.error ? "Phone paired and verified." :
					result.error === "REVOKED" ? "" : "Pairing saved. Reconnect without a new code.");
			} else if (!result.error && next) {
				if (command.op === "forget") {
					needsRefresh.current = next.active !== active && !!next.active;
					navigate(next.hosts.length ? undefined : "pair");
				}
				if (command.op === "save" || command.op === "select") navigate();
				setNotice(command.op === "save" ? "Host saved." : command.op === "forget" ? "Forgotten on this phone." : "");
			}
			if (result.error && result.error !== "CANCELLED") {
				reportFailure(messages[result.error], next);
			}
		} catch {
			if (!controller.signal.aborted) {
				reportFailure(command.op === "select" ? "Connection interrupted. Reopen AO to check which host is selected." :
					"Connection interrupted. Reopen AO to check the saved pairing.");
			}
		} finally {
			if (pending.current === controller) { pending.current = null; setBusy(""); }
		}
	}

	useEffect(() => {
		scopes.sync(initial);
		return () => {
			pending.current?.abort();
			scopes.sync({ hosts: [], active: "" });
		};
	}, [initial, scopes]);

	useEffect(() => {
		if (needsRefresh.current && document.visibilityState === "visible") {
			needsRefresh.current = false;
			if (active && selected?.status !== "REVOKED") void run({ op: "reconnect", handle: active }, "refresh");
		}
	}, [active, selected?.status, showing]);

	const browse = !draftsUnavailable && !!feed.data && !showing && !managing && !!selected;
	function back() {
		if (busy === "forget") return true;
		if (draft.confirm) setDraft({ ...draft, confirm: false });
		else if (showing && !busy && dirty) {
			setDiscard(true);
		} else if (showing && hosts.length && !busy) navigate();
		else if (managing && feed.data && !busy) manage(false);
		else return !!busy;
		return true;
	}

	useBack(back, !browse);

	// The inset frame scrolls as one page on a phone. On a separating
	// fold each section scrolls independently. Never sample a hidden pane.
	const first = useRef(true);
	useLayoutEffect(() => {
		if (!main) return;
		if (!first.current) {
			const title = (draft.page ? detail : list).current?.querySelector("h1");
			if (title) {
				title.tabIndex = -1;
				title.focus({ preventScroll: true });
			}
			return;
		}
		first.current = false;
		const input = start.field && document.getElementById(start.field);
		if (input instanceof HTMLInputElement && input.type === "text") {
			input.focus({ preventScroll: true });
			input.setSelectionRange(start.start ?? 0, start.end ?? 0);
		}
	}, [draft.page, draft.confirm, start, main]);

	useLayoutEffect(() => {
		if (browse || !main?.isConnected) return;
		const { listTop = 0, detailTop = 0 } = position.current;
		if (spansFold) {
			list.current!.scrollTop = listTop;
			detail.current!.scrollTop = draft.confirm ? 0 : detailTop;
		} else {
			main.scrollTop = draft.confirm ? 0 : showing ? detailTop : listTop;
		}
	}, [draft.page, draft.confirm, showing, spansFold, active, browse, main]);

	useLayoutEffect(() => {
		if (browse || draft.confirm || !main?.isConnected) return;
		const current = position.current;
		const save = () => {
			// Closing a dialog can return focus while the old form is retiring.
			if (current !== position.current) return;
			const input = document.activeElement;
			if (input instanceof HTMLInputElement && (input.id === "label" || input.id === "address")) {
				current.field = input.id;
				current.start = input.selectionStart ?? 0;
				current.end = input.selectionEnd ?? 0;
			}
			// Allowlist the editable fields. Pairing and trust never enter the registry.
			const view = JSON.stringify({ page: draft.page, label: draft.label, address: recoverableAddress(draft.address), ...current });
			remember(port, view);
			if (editing && editing.status !== "REVOKED") {
				const next = dirty ? view : "";
				if (savedEditor.current !== next) {
					saveEditor(port, editing.handle, next);
					savedEditor.current = next;
				}
			}
		};
		const onScroll = (event: Event) => {
			const target = event.target;
			if (!(target instanceof HTMLElement)) return;
			if (spansFold ? target !== list.current && target !== detail.current : target !== main) return;
			const key = (spansFold ? target === detail.current : showing) ? "detailTop" : "listTop";
			current[key] = target.scrollTop;
			save();
		};
		save();
		document.addEventListener("selectionchange", save);
		document.addEventListener("focusin", save);
		main.addEventListener("scroll", onScroll, true);
		return () => {
			document.removeEventListener("selectionchange", save);
			document.removeEventListener("focusin", save);
			main.removeEventListener("scroll", onScroll, true);
		};
	}, [draft, dirty, editing, showing, spansFold, port, active, browse, main]);

	const disconnected = feed.failure && selected?.status === "ONLINE";
	const displayed = disconnected ? { ...selected, status: "OFFLINE" as const } : selected;
	const fields = { label: draft.label.trim(), address: draft.address.trim(), trusted: draft.trusted };
	const canSubmit = !!fields.label && !!recoverableAddress(fields.address) && (fields.trusted || !requiresTrust(fields.address, editing));
	const progress = busy === "pair" ? "Pairing and checking access…" :
		busy === "forget" ? "Forgetting…" : busy === "save" ? "Saving host…" : "Checking host…";
	const status = <>
		<p role="status" className={notice && !busy && !error ? "verified" : ""}>{busy ? progress : notice || (!hosts.length ? "No host paired." : "")}</p>
		{error && <p role="alert">{error}</p>}
	</>;
	const layout = (
		<div key={draft.page} style={spansFold ? size.grid : undefined}
			className={"layout" + (showing ? " open" : "") + (wide ? " wide" : "") + (size.horizontal ? " vertical" : "")}>
			<section ref={list} className="list" inert={draft.confirm || showing && dirty}>
				{!draftsUnavailable && managing && feed.data && <button className="secondary" onClick={back}>Return to workspace</button>}
				<h1 tabIndex={-1}>Paired hosts</h1>
				{draftsUnavailable && <>
					<p role="alert">Couldn’t open phone drafts for {selected?.label}. Saved copies have been kept.</p>
					<button className="secondary" onClick={() => unavailable(false)}>Retry</button>
				</>}
				{hosts.map(host => <div className="row" key={host.handle}>
					<button className="host" aria-pressed={host.handle === active} disabled={!!busy}
						onClick={() => run({ op: "select", handle: host.handle })}>
						<Icon name="server" /><span>{host.label}{" "}
							<small>{host.handle === active ? "Selected · " : ""}{shortStatus(host.handle === active && disconnected ? "OFFLINE" : host.status)}</small>
							{hosts.some(other => other !== host && other.label === host.label) && <small>{host.address}</small>}</span>
					</button>
					<button className="ghost" disabled={editingLocked}
						aria-label={"Settings for " + host.label} onClick={() => navigate(host)}>
						<Icon name="settings" />
					</button>
				</div>)}
				{!hosts.length && <p>Connect directly to the Linux host. Desktop can stay closed.</p>}
				{hosts.length > 0 && <button className="secondary" disabled={!!busy} onClick={() => navigate("pair")}><Icon name="plus" />Pair another host</button>}
			</section>
			<section className="detail" ref={detail}>
				{showing && !!hosts.length && <button className="ghost back" onClick={back}><Icon name="back" />Paired hosts</button>}
				{pairing ? <UnpairedHostView model={{
					title: "Pair a host",
					description: "Use the host’s secondary address on your LAN, VPN or phone tunnel. A Desktop loopback forward only works on that computer.",
				}}>
					<form onSubmit={e => { e.preventDefault(); if (canSubmit) void run({ op: "pair", ...fields }); }}>
						<HostFields draft={draft} disabled={editingLocked} update={patch => setDraft({ ...draft, ...patch })} />
						<p className="hint"><Icon name="shield" />Enter or paste a fresh one-time pairing code in the Android prompt. This phone gets its own access.</p>
						{status}
						<button disabled={!!busy || !canSubmit}><Icon name="server" />Continue to pairing code</button>
					</form>
				</UnpairedHostView> : editing ? draft.confirm ? <>
					<h1 tabIndex={-1}>Forget {editing.label}?</h1>
					<p>Remove this phone’s connection, cached data and drafts for {editing.address}. This won’t revoke the device on the host.</p>
					{status}
					<button className="secondary" onClick={back}>Cancel</button>
					<button className="danger" disabled={busy === "forget"} onClick={() => run({ op: "forget", handle: editing.handle })}>Forget on this phone</button>
				</> : <>
					<h1 tabIndex={-1}>Host settings</h1>
					{error !== messages[editing.status] && <p>{messages[editing.status]}</p>}
					<form onSubmit={e => { e.preventDefault(); if (canSubmit) void run({ op: "save", handle: editing.handle, ...fields }); }}>
						<HostFields draft={draft} original={editing} disabled={editingLocked} update={patch => setDraft({ ...draft, ...patch })} />
						{status}
						<button disabled={!!busy || !canSubmit}>Save changes</button>
					</form>
					{editing.status !== "REVOKED" && <button className="secondary" disabled={!!busy}
						onClick={() => run({ op: "reconnect", handle: editing.handle })}>Reconnect to saved address</button>}
					<button className="danger" disabled={editingLocked} onClick={() => setDraft({ ...draft, confirm: true })}>Forget host</button>
				</> : selected && <>
					<h1 tabIndex={-1}>{selected.label}</h1>
					<p>{selected.address}</p>
					{!busy && !error && !notice && !disconnected && <p className={selected.status === "ONLINE" ? "verified" : "hint"}>
						<Icon name="shield" />{messages[selected.status]}
					</p>}
					{status}
					{selected.status !== "REVOKED" && <button disabled={!!busy} onClick={() => run({ op: "reconnect", handle: active })}>Reconnect</button>}
					{selected.status !== "REVOKED" && <ProjectStatus feed={feed} />}
				</>}
			</section>
		</div>
	);

	return <Connections.Provider value={{ snapshot, scopes, client: feed.client, writable: feed.writable }}>
		{/* Keep the picker usable without binding a writable workspace to an unreadable pairing. */}
		<Workspace guard={guard} handle={draftsUnavailable || selected?.status === "REVOKED" ? "" : active}
			port={port} initial={snapshot.workspace} onOpenError={() => unavailable(true)}>
			{browse && displayed && feed.data ? <ProjectHome cold={firstHost.current === active} started={() => { firstHost.current = undefined; }} host={displayed} data={feed.data}
				client={feed.client} manage={() => manage(true)}
				reconnect={() => run({ op: "reconnect", handle: active })}
				warning={error || (feed.failure ? "Live updates unavailable." : "")} /> :
			<Frame host={displayed} dual={wide}>
				<main ref={setMain} className={spansFold ? "hosts folded" : "hosts"}>
					{layout}
				</main>
				{discard && <Confirmation title="Discard changes?" cancelLabel="Keep editing" cancel={() => setDiscard(false)}
					confirmLabel="Discard" confirm={() => { setDiscard(false); navigate(hosts.length ? undefined : "pair"); }}>
					Your edits to the host name and address will be lost.
				</Confirmation>}
			</Frame>}
		</Workspace>
	</Connections.Provider>;
}
