import { createPortal } from "react-dom";
import { Companion } from "./Shell";
import { useContext, useLayoutEffect, useRef, useEffect, useState, type ReactNode } from "react";
import { FileTextIcon, MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import { artifactAtPath } from "../../packages/shared/artifacts/deliverables";
import { parseArtifactLink } from "../../packages/shared/artifacts/links";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type FileScope, type PairedClient, type Preview, type QueueDownload } from "./client";
import { instance, useLive } from "./discovery";
import type { FileEntry, Saved } from "./files";
import type { Item } from "./queue";
import { Sheet } from "./Surface";
import { ReadingPane, useView, type Scope } from "./Workspace";

type Version = components["schemas"]["ArtifactVersionSummary"];
export interface Artifact {
	handle: string; project: string; sessionId: string; path: string;
	pinned?: boolean; instance?: string; artifactId?: string; version?: number; fingerprint?: string;
}
export interface LocalFile { handle: string; scope: FileScope; file: string; name: string }
interface QueueFile { handle: string; generation?: string; download: QueueDownload; invalid?: boolean }
interface QueueSelection {
	handle: string;
	item?: Pick<Item, "id" | "projectId" | "revision" | "createdAt" | "attachments">;
	revision: number;
	files?: FileEntry[];
	refresh: () => void;
}
type Target = Artifact | LocalFile | QueueFile;

const changed = "The item or saved file changed. Return to the queue and select the file again.";

function matches(target: QueueFile, selection?: QueueSelection) {
	const { item, files, handle } = selection ?? {};
	const d = target.download;
	const same = (f: FileEntry) => "path" in f && f.path === d.attachmentId && f.name === d.name &&
		f.bytes === d.bytes && f.mimeType === d.mimeType;
	return target.handle === handle && item?.id === d.itemId && item.projectId === d.projectId &&
		item.createdAt === d.createdAt && item.revision === d.revision && item.attachments?.some(same) && (!files || files.some(same));
}

export function artifactReference(handle: string, link: string, version?: number): Artifact | undefined {
	const parsed = parseArtifactLink(link);
	if (!parsed || version !== undefined && (!Number.isSafeInteger(version) || version < 1)) return;
	return { handle, project: parsed.projectId === "__standalone__" ? "" : parsed.projectId,
		sessionId: parsed.sessionId, path: parsed.path, version };
}

export function sizeLabel(bytes: number) {
	return bytes < 1024 ? bytes + " B" : bytes < 1048576 ? (bytes / 1024).toFixed(1) + " KiB" :
		(bytes / 1048576).toFixed(1) + " MiB";
}

// encodeURIComponent leaves parentheses in AO filenames. Only a closing
// delimiter belonging to the surrounding prose or Markdown ends the link.
function linkDestination(raw: string, opening: string | undefined) {
	if (opening === "(") {
		let depth = 1;
		for (let i = 0; i < raw.length; i++) {
			if (raw[i] === "(") depth++;
			if (raw[i] === ")" && --depth === 0) return raw.slice(0, i);
		}
	}
	let end = raw.length;
	while (end && ",.;:]}".includes(raw.charAt(end - 1))) end--;
	if (opening === "'" && raw[end - 1] === "'") end--;
	return raw.slice(0, end);
}

export function ArtifactLinks({ text, handle, open }: { text: string; handle: string; open: (target: Artifact) => void }) {
	const links = new Map<string, Artifact>();
	for (const match of text.matchAll(/ao:\/\/sessions\/[^\s<>"`]+/g)) {
		const link = linkDestination(match[0], text[match.index - 1]);
		const target = artifactReference(handle, link);
		if (target) links.set(link, target);
		if (links.size >= 16) break;
	}
	return Array.from(links, ([link, target]) => <button className="secondary" key={link} onClick={() => open(target)}>
		<FileTextIcon />{target.sessionId} · {target.path}
	</button>);
}

export async function versions(api: PairedClient, target: Artifact, signal: AbortSignal) {
	const { sessionId, project, handle } = target;
	const missing = new HostError("previewVersion", 404);
	if (handle !== api.scope.handle) throw missing;
	// Read the actual owner, even when the source is a parent task and
	// the author is an archived child absent from the active task list.
	const { body: { session } } = await api.read("getSession", { sessionId }, signal);
	if (!session || session.id !== sessionId || (session.projectId ?? "") !== project ||
		target.instance && instance(session) !== target.instance) throw missing;
	const file = target.artifactId ? session.artifactFiles?.find(f => f.id === target.artifactId) :
		artifactAtPath(session.artifactFiles, target.path);
	if (!file) throw missing;
	const { body } = await api.read("listSessionArtifactVersions", { sessionId, path: file.path }, signal);
	if (body.path !== file.path || !Array.isArray(body.versions)) throw missing;
	return { session, path: file.path, artifactId: file.id, owner: instance(session), versions: body.versions, current: file.sha256 };
}

function errorLabel(error: unknown, saved = false) {
	if (error instanceof HostError) {
		if ([401, 403].includes(error.status)) return "Access revoked or denied. Check the pairing.";
		if (saved) {
			if (error.unsupported) return "This host doesn’t support saved attachment previews. Update AO on the host or check Desktop.";
			if (error.status === 409 || error.failure === "STALE") return changed;
			if (error.status === 404 || error.status === 410) return "This saved file expired or is unavailable. Check the original item on Desktop.";
			if (error.failure === "DENIED") return "Unsupported file type or invalid content. Inspect the saved file on Desktop.";
		}
		if (error.status === 413 || error.failure === "LIMIT" || error.body?.code === "WORK_QUEUE_ATTACHMENT_TOO_LARGE") return "Too large to preview here. Open Desktop to inspect the full file.";
		if (error.status === 404 || error.failure === "STALE") return "This file or saved version is unavailable. Check the owner or choose another version.";
		if (error.failure === "DENIED") return "Unsupported or malformed file. Review it on Desktop.";
		if (error.unsupported) return "This host does not support saved versions.";
	}
	return "Couldn’t load this preview. Check your connection.";
}

// A deliberately small Markdown subset. Never pass document content to
// an HTML parser, URL attribute, embedded viewer or privileged listener.
export function DocumentText({ text, markdown }: { text: string; markdown: boolean }) {
	if (!text) return <p>Empty file</p>;
	const lines = text.split("\n");
	if (lines.length > 2000 || text.split("**", 1001).length > 1000) return <pre>{text}</pre>;
	let code = false;
	return lines.map((line, index) => {
		let content: ReactNode = line || "\n";
		if (markdown) {
			if (line.startsWith("```")) code = !code;
			if (code || line.startsWith("```")) content = <code>{content}</code>;
			else if (/^#{1,6} /.test(line)) content = <h3>{line.replace(/^#+ /, "")}</h3>;
			else if (/^[-*] /.test(line)) content = "• " + line.slice(2);
			else if (line.startsWith("> ")) content = <blockquote>{line.slice(2)}</blockquote>;
			else if (line.length < 1000 && line.includes("**")) content = line.split("**").map((part, i) =>
				i % 2 ? <strong key={i}>{part}</strong> : part);
		}
		return <div key={index} data-anchor={"line-" + index}>{content}</div>;
	});
}

function Reader({ api, target, version, tools = true, onConflict }: {
	api: PairedClient; target: Target; version?: Version; tools?: boolean; onConflict?: () => void;
}) {
	const local = "file" in target;
	const saved = "download" in target;
	const name = local ? target.name : saved ? target.download.name : target.path;
	const scope: Scope = saved ? { project: target.download.projectId, form: "files/queue",
		instance: JSON.stringify([target.download.itemId, target.download.createdAt, target.download.attachmentId]),
		version: String(target.download.revision) } : { project: local ? target.scope.project : target.project, form: "preview",
		instance: local ? target.file : JSON.stringify([target.sessionId, target.instance, name]),
		version: version && version.version + "/" + version.fileFingerprint };
	const [zoom, scale] = useView(scope, "zoom", 100);
	const [page, turn] = useView(scope, "page", 1);
	const [source, showSource] = useView(scope, "source", false);
	const [data, set] = useState<{ page: number; value?: Preview; error?: string }>();
	const [attempt, retry] = useState(0);
	useEffect(() => {
		const controller = new AbortController();
		const { signal } = controller;
		set(undefined);
		async function load() {
			if (version && version.size > 16 * 1048576) throw new HostError("previewVersion", 413);
			const { body } = saved ? await api.read("downloadWorkQueueAttachment", { ...target.download, page }, signal) :
				local ? await api.read("previewLocal", { scope: target.scope, file: target.file, page }, signal) :
				await api.read("previewVersion", { path: name, sessionId: target.sessionId, version: version!.version,
					fingerprint: version!.fileFingerprint, size: version!.size, page }, signal);
			if (body.kind !== "text" && !/^https:\/\/appassets\.androidplatform\.net\/preview\/[a-f0-9-]{36}$/.test(body.src))
				throw new Error("Invalid preview");
			if (!signal.aborted && !api.signal.aborted) set({ page, value: body });
		}
		load().catch(error => {
			if (signal.aborted || api.signal.aborted) return;
			if (onConflict && error instanceof HostError && error.status === 409) {
				onConflict();
				return;
			}
			set({ page, error: errorLabel(error, saved) });
		});
		return () => controller.abort();
	}, [api, page, attempt]);
	if (!data || data.page !== page) return <p role="status">Loading preview…</p>;
	const content = data.value;
	if (!content) return <><p role="alert">{data.error}</p><button onClick={() => retry(attempt + 1)}>Retry preview</button></>;
	const markdown = saved && target.download.mimeType === "text/markdown" || /\.(md|markdown)$/i.test(name);
	return <>
		<div className="reader-tools" hidden={!tools && content.kind !== "pdf"}>
			<button hidden={!tools} className="ghost" aria-label="Zoom out" disabled={zoom <= 75} onClick={() => scale(zoom - 25)}>−</button>
			<button hidden={!tools} className="ghost" aria-label="Reset zoom" onClick={() => scale(100)}>{zoom}%</button>
			<button hidden={!tools} className="ghost" aria-label="Zoom in" disabled={zoom >= 300} onClick={() => scale(zoom + 25)}>+</button>
			{content.kind === "pdf" && <>
				<button className="ghost" disabled={page <= 1} onClick={() => turn(page - 1)}>Previous</button>
				<span>Page {page} of {content.pages}</span>
				<button className="ghost" disabled={page >= content.pages} onClick={() => turn(page + 1)}>Next</button>
			</>}
			{markdown && content.kind === "text" && <button className="ghost" onClick={() => showSource(!source)}>
				{source ? "Markdown" : "Source"}</button>}
		</div>
		{content.kind === "text" && content.truncated && <p className="partial" role="alert">
			Partial preview · First 96 KiB only. Review the full evidence on Desktop before deciding.</p>}
		{content.kind !== "text" && content.frameOnly && <small>Still preview · Animation is not shown.</small>}
		<ReadingPane scope={{ ...scope, agent: String(page) }} label="File contents">
			{content.kind === "text" ? <article style={{ fontSize: zoom + "%" }} className={markdown && !source ? "prose" : "source"}>
				<DocumentText text={content.text} markdown={markdown && !source} />
			</article> : <img className="page-image" style={{ width: zoom + "%" }} alt={name + " · Page " + page}
				src={content.src} onError={() => set({ page, error: "Preview expired." })} />}
		</ReadingPane>
	</>;
}

function SavedFile({ api, target, select }: { api: PairedClient; target: Artifact; select: (target: Artifact) => void }) {
	const { sessionId, project, path } = target;
	const history = useLive(api, project, JSON.stringify(api.key(sessionId, path, target.instance ?? "", target.artifactId ?? "")),
		(client, signal) => versions(client, target, signal));
	const record = history.value;
	const rows = record?.versions ?? [];
	const current = rows.find(row => target.version !== undefined ? row.version === target.version :
		!(target.fingerprint || record?.current) || row.fileFingerprint === (target.fingerprint || record?.current));
	const pinned = current && (!target.fingerprint || current.fileFingerprint === target.fingerprint) ? current : undefined;
	function choose(row: Version) {
		select({ ...target, artifactId: record!.artifactId, path: record!.path, version: row.version, instance: record!.owner, fingerprint: row.fileFingerprint });
	}
	useEffect(() => {
		if (pinned && (!target.fingerprint || !target.instance || !target.version)) choose(pinned);
	}, [record, pinned]);
	if (!record && !history.error) return <p role="status">Checking saved versions…</p>;
	return <>
		<small>{project || "General Chat"} / {sessionId} / {path}</small>
		{history.error && <><p role="alert">{errorLabel(history.error)}</p><button onClick={history.refresh}>Retry</button></>}
		{target.pinned && pinned && <strong>Delivered version · v{pinned.version} · {sizeLabel(pinned.size)}</strong>}
		{!target.pinned && rows.length > 0 && <label className="version">Saved version
			<select value={pinned?.version ?? ""} onChange={e => {
				const row = rows.find(v => String(v.version) === e.target.value);
				if (row) choose(row);
			}}>
				{!pinned && <option disabled value="">Unavailable</option>}
				{rows.map((row, index) => <option value={row.version} key={row.version}>
					v{row.version}{index === 0 ? " · Latest saved" : ""} · {sizeLabel(row.size)}</option>)}
			</select></label>}
		{record && !pinned && <p role="alert">{target.version ? "Version " + target.version : "This revision"} is unavailable.
			No other version was substituted.</p>}
		{pinned && rows[0] !== pinned && <small>A newer saved version is available. Still showing v{pinned.version}.</small>}
		{pinned && target.fingerprint && target.version && target.instance && <Reader api={api}
			key={JSON.stringify(api.key(sessionId, path, String(pinned.version), pinned.fileFingerprint))}
			target={{ ...target, path: record!.path }} version={pinned} />}
	</>;
}

function QueueReader({ client, target, queue, select }: {
	client?: PairedClient; target: QueueFile; queue?: QueueSelection; select: (next?: QueueFile) => void;
}) {
	const [tools, showTools] = useState(false);
	// A restored editor must enter the modal stack before its nested reader.
	const [mounted, mount] = useState(false);
	useLayoutEffect(() => mount(true), []);
	if (!mounted) return null;
	const d = target.download;
	const offline = !client || client.scope.handle !== target.handle || client.signal.aborted;
	const stale = target.invalid || !matches(target, queue);
	const large = d.bytes > 16 * 1048576;
	const ready = !offline && !stale && !large && target.generation === client.scope.generation;
	return <Sheet title={d.name} subtitle={"Item revision " + d.revision + " · " + sizeLabel(d.bytes)}
		returnAnchor={d.attachmentId} close={() => select(undefined)}
		tools={ready && <button className="ghost" aria-label="Reading controls" aria-expanded={tools}
			onClick={() => showTools(!tools)}><MoreHorizontalIcon /></button>}>
		<div className="reader queue-reader">
			{ready && tools && <small>Saved on host · {d.mimeType || "Unknown type"}</small>}
			{offline ? <p role="status">Offline. Reconnect to the original host to check this file.</p> :
				stale ? <p role="alert">{changed}</p> :
				large ? <p role="alert">Too large for the 16 MiB preview limit. Inspect the saved file on Desktop.</p> :
				!ready ? <><p role="status">Connection changed. Check this saved revision again.</p>
					<button onClick={() => select({ ...target, generation: client.scope.generation })}>Recheck preview</button></> :
				<Reader api={client} key={JSON.stringify([client.scope, d])} target={target} tools={tools} onConflict={() => {
					// An integrity conflict may leave the descriptor unchanged. Keep
					// this selection invalid across refreshes until the user reopens it.
					select({ ...target, invalid: true });
					queue?.refresh();
				}} />}
		</div>
	</Sheet>;
}

export function Evidence({ client, target, select, alongside, queue }: {
	client?: PairedClient; target: Target; select: (next?: Target) => void; alongside?: boolean; queue?: QueueSelection;
}) {
	const slot = useContext(Companion);
	const pane = alongside && slot?.pane;
	const close = () => select(undefined);
	const latest = useRef(close);
	latest.current = close;
	useLayoutEffect(() => {
		if (!pane || !slot) return;
		const previous = document.activeElement;
		slot.show(() => () => latest.current());
		return () => {
			slot.show(undefined);
			if (pane.contains(document.activeElement) && previous instanceof HTMLElement) previous.focus({ preventScroll: true });
		};
	}, [pane]);
	if ("download" in target) return <QueueReader client={client} target={target} queue={queue} select={select} />;
	const content = <div className="reader">
			{!client || client.scope.handle !== target.handle ? <p role="status">Reconnect to the original host to view this file.</p> :
				"file" in target ? <><strong>{target.name}</strong><Reader key={JSON.stringify(client.key(target.file))} api={client} target={target} /></> :
					<SavedFile api={client} target={target} select={select} />}
		</div>;
	return pane ? createPortal(<div className="beside-reader">
		<div className="bar"><strong>File preview</strong><button className="ghost" onClick={close}>Close</button></div>
		{content}
	</div>, pane) : <Sheet title="File preview" close={close}>{content}</Sheet>;
}

export function useEvidence(scope: Scope, client?: PairedClient, alongside = false, queue?: QueueSelection) {
	const [target, select] = useView<Target | undefined>(scope, "evidence", undefined);
	const slot = useContext(Companion);
	// Only an explicit open should leave a folded reply. Restoring or pinning a version stays put.
	function open(next: Target) {
		if (alongside) slot?.reveal?.();
		select(next);
	}
	function openSaved(file: Saved) {
		if (!queue) return;
		const { handle, item, revision } = queue;
		open({ handle, generation: client?.scope.generation, download: {
			projectId: scope.project, itemId: item?.id ?? "", createdAt: item?.createdAt ?? "", revision,
			attachmentId: file.path, bytes: file.bytes, name: file.name, mimeType: file.mimeType,
		} });
	}
	return { open, openSaved, viewer: target && <Evidence queue={queue} alongside={alongside} client={client} target={target} select={select} /> };
}
