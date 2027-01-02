import { DaemonUpdateEntry, UpdateProvider } from "./DaemonUpdates";
import { CodexLoginProvider } from "./CodexLogin";
import { DownloadProvider } from "./Download";
import { Startup } from "./Startup";
import { PlusIcon } from "../../packages/product-ui/src/icons";
import { WorkspaceIcon } from "./WorkspaceIcon";
import { UnpairedHostView } from "@aoagents/product-ui/UnpairedHostView";
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useProjects, ProjectStatus } from "./useProjects";
import { ProjectHome } from "./ProjectHome";
import type { PairedClient } from "./client";
import { Frame, connection } from "./Header";
import { Workspace, type LeaveGuard } from "./Workspace";
import { Confirmation, useBack } from "./Surface";
import { useWindow } from "./window";
import { remember, saveEditor, request, type Command, type Fields, type NativePort } from "./bridge";
import { HostScopes, messages, type Host, type Snapshot } from "./hosts";

const empty: Fields = { label: "", address: "", trusted: false };
// Labels are editable. Keep the origin visible when a label alone could
// identify another pairing, without changing the saved host or its handle.
function hostIdentity(host: Host, hosts: Host[]) {
	if (!hosts.some(other => other !== host && other.label.trim().toLowerCase() === host.label.trim().toLowerCase())) return host.label;
	return host.label + " · " + host.address;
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
		<label>Host name<input enterKeyHint="next" id="label" disabled={disabled} required maxLength={50} autoComplete="off" value={draft.label}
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
	const [opening, setOpening] = useState(!!initial.active && !!window.aoData);
	const size = useWindow();
	const [draftsUnavailable, unavailable] = useState(false);
	const origin = useRef<{ handle: string; opener: string; restore?: () => void } | undefined>(undefined);
	// Only the Activity's transient view remembers deliberate host management.
	const [managing, manage] = useState(!!initial.editor || !!view && !coldLaunch);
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
	const revocationPending = useRef(false);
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

	function refreshActive() {
		needsRefresh.current = false;
		if (active && selected?.status !== "REVOKED") void run({ op: "reconnect", handle: active }, "refresh");
	}
	const feed = useProjects(selected, busy, refreshActive,
		storageFailed => void run({ op: "hosts" }, storageFailed ? "revocationStorageFailure" : "refresh"));

	async function run(command: Command, refresh?: "refresh" | "revocationStorageFailure") {
		if (guard.current && (command.op === "select" || command.op === "pair" || command.op === "forget" || command.op === "save")) {
			guard.current(() => void execute(command));
			return;
		}
		return execute(command, refresh);
	}

	async function execute(command: Command, refresh?: "refresh" | "revocationStorageFailure") {
		if (pending.current && command.op !== "forget") {
			// A picker reconnect may already be reading the in-memory registry.
			if (refresh === "revocationStorageFailure") revocationPending.current = true;
			return;
		}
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
			const next = result.snapshot;
			// Native can reject a label or stop pairing before the registry runs.
			// Keep the paused workspace and let the form display any field error.
			const notSubmitted = (command.op === "pair" || command.op === "save") && result.error === "LABEL" ||
				command.op === "pair" && ["ADDRESS", "TRUST", "CANCELLED"].includes(result.error);
			if (next || !notSubmitted) feed.bind(result.generation, next?.hosts.find(h => h.handle === next.active));
			if (next) {
				if (next.active !== active || command.op === "select" && !result.error) {
					firstHost.current = undefined;
					origin.current = undefined;
					unavailable(false);
				}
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
			if (pending.current === controller) {
				pending.current = null;
				setBusy("");
				if (revocationPending.current && !controller.signal.aborted) {
					revocationPending.current = false;
					void run({ op: "hosts" }, "revocationStorageFailure");
				}
			}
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
		if (needsRefresh.current && document.visibilityState === "visible") refreshActive();
	}, [active, selected?.status, showing]);

	// Cover only initial discovery. Once the picker is needed for recovery,
	// a retry must leave the host controls and any edits in place.
	const starting = opening && !!selected && selected.status !== "REVOKED" && !error && !feed.failure &&
		!showing && !managing && !draftsUnavailable && !feed.data && (needsRefresh.current || feed.checking);
	useLayoutEffect(() => { if (!starting) setOpening(false); }, [starting]);
	const browse = !draftsUnavailable && !!feed.data && !showing && !managing && !!selected;
	function back() {
		if (busy === "forget") return true;
		if (draft.confirm) setDraft({ ...draft, confirm: false });
		else if (showing && !busy && dirty) {
			setDiscard(true);
		} else if (showing && hosts.length && !busy) navigate();
		else if (managing && feed.data && !busy) {
			if (origin.current?.handle === active) origin.current.restore?.();
			manage(false);
		}
		else return !!busy;
		return true;
	}

	useBack(back, !browse);

	// The inset frame scrolls as one page on a phone. On a separating
	// fold each section scrolls independently. Never sample a hidden pane.
	const first = useRef(true);
	const lastPage = useRef(start.page);
	useLayoutEffect(() => {
		if (!main) return;
		const previous = lastPage.current;
		lastPage.current = draft.page;
		if (!first.current) {
			if (!draft.page && previous) {
				const opener = Array.from(list.current?.querySelectorAll<HTMLButtonElement>("[data-opener]") ?? [])
					.find(button => button.dataset.opener === previous);
				if (opener && !opener.disabled) {
					opener.focus({ preventScroll: true });
					return;
				}
			}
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
			if (!coldLaunch) input.focus({ preventScroll: true });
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
		if (browse) {
			remember(port, "");
			return;
		}
		if (draft.confirm || !main?.isConnected) return;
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
			remember(port, managing || showing ? view : "");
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
	}, [draft, dirty, editing, showing, managing, spansFold, port, active, browse, main]);

	useLayoutEffect(() => {
		if (!browse || !origin.current) return;
		const { handle, opener } = origin.current;
		origin.current = undefined;
		if (active !== handle) return;
		const focus = () => document.querySelector<HTMLElement>(opener)?.focus({ preventScroll: true });
		// The Projects header is portalled after its slots mount.
		if (document.querySelector(opener)) return focus();
		const frame = requestAnimationFrame(focus);
		return () => cancelAnimationFrame(frame);
	}, [browse]);

	useLayoutEffect(() => {
		if (!size.ime || !showing || !main) return;
		const field = main.querySelector<HTMLInputElement>("input:focus");
		field?.scrollIntoView?.({ block: "nearest" });
	}, [size, main, showing]);

	const disconnected = selected?.status === "ONLINE" ? feed.failure : undefined;
	const displayed = selected && { ...selected, label: hostIdentity(selected, hosts),
		status: disconnected?.status ?? selected.status };
	const frameHost = visibleHandle === active ? displayed : editing;
	const editorMessage = editing && (editing.handle === active && disconnected ? disconnected.reason : messages[editing.status]);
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
				<h1 tabIndex={-1}>Paired hosts</h1>
				{draftsUnavailable && <>
					<p role="alert">Couldn’t open phone drafts for {selected?.label}. Saved copies have been kept.</p>
					<button className="secondary" onClick={() => unavailable(false)}>Retry</button>
				</>}
				{hosts.map(host => <div className="row" key={host.handle}>
					<button className="host" aria-pressed={host.handle === active} disabled={!!busy}
						onClick={() => run({ op: "select", handle: host.handle })}>
						<WorkspaceIcon name="server" /><span>{host.label}{" "}
							<small>{host.handle === active ? "Selected · " : ""}{connection(host.handle === active && displayed ? displayed : host)}</small>
							{hosts.length > 1 && <small><bdi>{host.address}</bdi></small>}</span>
					</button>
					<button className="ghost" disabled={editingLocked}
						data-opener={host.handle} aria-label={"Settings for " + hostIdentity(host, hosts)} onClick={() => navigate(host)}>
						<WorkspaceIcon name="settings" />
					</button>
				</div>)}
				{!hosts.length && <p>Connect directly to the Linux host. Desktop can stay closed.</p>}
				{hosts.length > 0 && <button className="inline-action" data-opener="pair" disabled={!!busy} onClick={() => navigate("pair")}><PlusIcon />Pair another host</button>}
			</section>
			<section className="detail" ref={detail}>
				{pairing ? <UnpairedHostView model={{
					title: "Pair a host",
					description: "Use the secondary address reachable from this phone over LAN, VPN or a tunnel. Desktop can stay closed.",
				}}>
					<form onSubmit={e => { e.preventDefault(); if (canSubmit) void run({ op: "pair", ...fields }); }}>
						<HostFields draft={draft} disabled={editingLocked} update={patch => setDraft({ ...draft, ...patch })} />
						<p className="hint"><WorkspaceIcon name="shield" />The one-time code gives this phone access to your projects and permission to run tasks.</p>
						{status}
						<button disabled={!!busy || !canSubmit}><WorkspaceIcon name="server" />Continue to pairing code</button>
					</form>
				</UnpairedHostView> : editing ? draft.confirm ? <>
					<h1 tabIndex={-1}>Forget {editing.label}?</h1>
					<p>Remove this phone’s connection, cached data and drafts for {editing.address}. This won’t revoke the device on the host.</p>
					{status}
					<button className="secondary" onClick={back}>Cancel</button>
					<button className="danger" disabled={busy === "forget"} onClick={() => run({ op: "forget", handle: editing.handle })}>Forget on this phone</button>
				</> : <>
					<h1 tabIndex={-1}>Host settings</h1>
					<small>{editing.label} · <bdi>{editing.address}</bdi></small>
					{error !== editorMessage && <p>{editorMessage}</p>}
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
						<WorkspaceIcon name="shield" />{messages[selected.status]}
					</p>}
					{status}
					<DaemonUpdateEntry />
					{selected.status !== "REVOKED" && <button disabled={!!busy} onClick={() => run({ op: "reconnect", handle: active })}>Reconnect</button>}
					{selected.status !== "REVOKED" && <ProjectStatus feed={feed} />}
				</>}
			</section>
		</div>
	);

	return <Connections.Provider value={{ snapshot, scopes, client: feed.client, writable: feed.writable }}>
		{/* Keep the picker usable without binding a writable workspace to an unreadable pairing. */}
		<Workspace guard={guard} handle={draftsUnavailable || selected?.status === "REVOKED" ? "" : active}
			preserveAppearance={draftsUnavailable && selected?.status !== "REVOKED"}
			port={port} initial={snapshot.workspace} onOpenError={() => unavailable(true)}>
			<DownloadProvider key={selected?.status === "REVOKED" ? "" : active} client={feed.client}>
			<CodexLoginProvider host={selected?.label ?? ""} client={feed.client}>
			<UpdateProvider host={selected && { ...selected, status: feed.accessLost ? "DENIED" : disconnected?.status ?? selected.status }}
				client={showing ? undefined : feed.client} retryBlocked={feed.retryBlocked} reconnect={refreshActive}>
			{starting ? <Startup stage={feed.client ? "Loading projects…" : "Checking host…"} /> :
			browse && displayed && feed.data ? <ProjectHome cold={firstHost.current === active} started={() => { firstHost.current = undefined; }} host={displayed} data={feed.data}
				client={feed.client} background={feed.background} checking={feed.checking} offline={feed.offline} manage={(source, restore) => {
					const opener = source === "settings" ? ".preferences .manage-hosts" : 'header [aria-label="Manage hosts"]' ;
					origin.current = { handle: active, opener, restore };
					manage(true);
				}}
				reconnect={() => run({ op: "reconnect", handle: active })}
				warning={(error !== messages.OFFLINE && error) || feed.warning || ""} /> :
			<Frame host={frameHost} dual={wide} editor={showing && !!hosts.length}
				back={showing && hosts.length ? { label: "Close", run: back } :
					!draftsUnavailable && managing && feed.data ? { label: "Return to workspace", run: back } : undefined}>
				<main ref={setMain} className={spansFold ? "hosts folded" : "hosts"}>
					{layout}
				</main>
				{discard && <Confirmation title="Discard changes?" cancelLabel="Keep editing" cancel={() => setDiscard(false)}
					confirmLabel="Discard" confirm={() => { setDiscard(false); navigate(hosts.length ? undefined : "pair"); }}>
					Your edits to the host name and address will be lost.
				</Confirmation>}
			</Frame>}
			</UpdateProvider>
			</CodexLoginProvider>
			</DownloadProvider>
		</Workspace>
	</Connections.Provider>;
}
