import { ArchiveReader, useArchive } from "./Archive";
import { ActionRow, FileIcon } from "./ActionRow";
import { Connection } from "./Header";
import { ReadState } from "./Status";
import { createPortal } from "react-dom";
import { HtmlPreview } from "./HtmlPreview";
import { Companion } from "./Shell";
import { createContext, useContext, useLayoutEffect, useMemo, useRef, useEffect, useState, type ReactNode, type RefObject } from "react";
import { fileSource, TextWindows } from "./textWindows";
import { Download, canDownload, Saving, sizeLabel, type Original } from "./Download";
import { CopyPreview, FileMenu, UnavailablePreview, useFileMenu, ZoomControls, type FileOptions } from "./FileMenu";
import { FileTextPane, MarkdownReader, PartialPreview, type ReadingText } from "./MarkdownReader";
import { ImageViewer, type ImagePosition } from "./ImageViewer";
import { WorkspaceIcon } from "./WorkspaceIcon";
import { XIcon } from "../../packages/product-ui/src/icons";
import { artifactAtPath, isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { artifactLink, parseArtifactLink } from "../../packages/shared/artifacts/links";
import type { components } from "../../frontend/src/api/schema";
import { HostError, rasterUrl, type FileScope, type PairedClient, type Archive, type MemberPreview, type Preview, type PromptAttachment, type QueueDownload } from "./client";
import { instance, useLive } from "./discovery";
import type { FileEntry, Saved } from "./files";
import type { Item } from "./queue";
import { Sheet, sheetPortal } from "./Surface";
import { useView, type Scope } from "./Workspace";

type Version = components["schemas"]["ArtifactVersionSummary"];
export interface Artifact {
	handle: string; project: string; sessionId: string; path: string;
	html?: boolean; size?: number; requireLatest?: boolean; deliveredVersion?: number; pinned?: boolean; checkpoint?: boolean;
	instance?: string; artifactId?: string; version?: number; fingerprint?: string;
}
export interface LocalFile { handle: string; scope: FileScope; file: string; name: string; bytes?: number; mimeType?: string }
interface QueueFile { handle: string; generation?: string; download: QueueDownload; invalid?: boolean }
interface QueueSelection {
	handle: string;
	item?: Pick<Item, "id" | "projectId" | "revision" | "createdAt" | "attachments">;
	revision: number;
	files?: FileEntry[];
	refresh: () => void;
}
export const PromptRefresh = createContext<((sequence: number, token: string) => void) | undefined>(undefined);
export interface PromptTarget { handle: string; project: string; prompt: PromptAttachment }
type Target = Artifact | LocalFile | QueueFile | PromptTarget;

export function promptDocumentKind(file: PromptAttachment) {
	if (file.reviewId) return;
	const mime = file.mimeType.toLowerCase();
	if (/\.zip$/i.test(file.name) && ["application/zip", "application/x-zip-compressed", "application/octet-stream"].includes(mime)) return "ZIP";
	if (/\.(md|markdown)$/i.test(file.name) &&
		["text/markdown", "text/plain", "text/x-markdown", "application/octet-stream"].includes(mime.split(";")[0].trim())) return "Markdown";
	return undefined;
}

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

export type ReportLink = { reference: string; project?: string; sessionId?: string };

export { sizeLabel } from "./Download";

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

type LinkProps = { text?: string; reports?: ReportLink[]; handle: string; open: (target: Artifact) => void };

export function ArtifactLinks(props: LinkProps) {
	return artifactRows(props).list;
}

// Team interleaves labeled outputs with other references. Collect all destinations
// before rendering, keeping each output's position even when a link repeats.
export function artifactRows({ text = "", reports, handle, open }: LinkProps, outputs: (ReportLink | undefined)[] = []) {
	const links = new Map<string, { href: string; target: Artifact; name: string; label: string }>();
	const names = new Map<string, { projects: Set<string>; owners: Set<string>; paths: Set<string> }>();
	function add(href: string, source: "text" | "report" | "output" = "text") {
		const target = artifactReference(handle, href);
		if (!target) return;
		const { project, sessionId, path } = target;
		const key = JSON.stringify([project, sessionId, path]);
		if (source !== "output" && links.has(key)) return;
		const full = sessionId + " · " + path;
		const label = !isHtmlArtifact(target) ? full : source === "text" ? full + " · Preview HTML" : "Preview HTML · " + full;
		const name = path.slice(path.lastIndexOf("/") + 1);
		const link = { href, target, name, label };
		if (source !== "output") links.set(key, link);
		const group = names.get(name) ?? { projects: new Set<string>(), owners: new Set<string>(), paths: new Set<string>() };
		group.projects.add(project);
		group.owners.add(sessionId);
		group.paths.add(path);
		names.set(name, group);
		return link;
	}
	for (const match of text.matchAll(/ao:\/\/sessions\/[^\s<>"`]+/g)) {
		add(linkDestination(match[0], text[match.index - 1]));
		if (links.size >= 16) break;
	}
	// Only structured artifact outputs may resolve a relative path against
	// the reporting session. Never infer a file from a name in the message.
	function addReport({ reference, project, sessionId }: ReportLink, source: "report" | "output") {
		if (typeof reference !== "string") return;
		if (reference.startsWith("ao://")) return add(reference, source);
		if (!sessionId || reference.includes(":")) return;
		return add(artifactLink(project || "__standalone__", sessionId, reference), source);
	}
	for (const report of reports ?? []) addReport(report, "report");
	const grouped = Array.from(links.values());
	const separate = outputs.map(output => output && addReport(output, "output"));
	function row({ href, target, name, label }: typeof grouped[number]) {
		const { projects, owners, paths } = names.get(name)!;
		const project = projects.size > 1 ? target.project || "Standalone" : "";
		const detail = [project, owners.size > 1 && target.sessionId, paths.size > 1 && target.path.slice(0, -name.length)]
			.filter(Boolean).join(" · ");
		return <ActionRow key={href} icon={<FileIcon path={target.path} />} data-destination={href}
			aria-label={project ? label + " · " + project : label} onClick={() => open(target)}>
			<bdi>{name}</bdi>{detail && <small>{detail}</small>}
		</ActionRow>;
	}
	const list = grouped.length ? <div className="action-list" role="group" aria-label="Linked files">
		{grouped.map(row)}
	</div> : null;
	return { list, outputs: separate.map(link => link && row(link)) };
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
	// A stable ID can follow a rename. Keep checkpoint text and HTML reports
	// in their original reader even if the current path changed suffix.
	if (!file || !session.createdAt) throw missing;
	const html = isHtmlArtifact(file);
	if (target.checkpoint && html || (target.html || isHtmlArtifact(target)) && !html) throw missing;
	const { body } = await api.read("listSessionArtifactVersions", { sessionId, path: file.path }, signal);
	if (body.path !== file.path || !Array.isArray(body.versions)) throw missing;
	if (html && body.versions.some((v, i, rows) => !Number.isSafeInteger(v?.version) || v.version < 1 ||
		i > 0 && rows[i - 1].version <= v.version || !Number.isSafeInteger(v.size) || v.size < 0 ||
		!/^[0-9a-f]{64}$/.test(v.fileFingerprint))) throw missing;
	return { session, html, registered: file.registered, size: file.size, path: file.path,
		artifactId: file.id, owner: instance(session), versions: body.versions, current: file.sha256 };
}

function errorLabel(error: unknown, { saved, archive, markdown }: SnapshotOptions = {}) {
	if (error instanceof HostError) {
		if ([401, 403].includes(error.status) || error.failure === "REVOKED") return "Access revoked or denied. Check the pairing.";
		if (error.operation === "downloadConversationImage" && (error.status === 409 || error.status === 404 || error.failure === "STALE")) {
			const kind = archive ? "ZIP" : markdown ? "document" : "image";
			return `Original ${kind} unavailable or changed. Return to the conversation and select the ${kind} again.`;
		}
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

// Android issues a single-use, no-store URL per raster. Keep the actual
// image with this response while its presentation moves between panes.
type LoadedPreview = ReadingText |
	(Exclude<MemberPreview, { kind: "text" }> & { image: HTMLImageElement });

type SnapshotOptions = { bytes?: number; retainImage?: boolean; saved?: boolean; archive?: boolean; markdown?: boolean; memberPage?: number; onConflict?: () => void };

function previewError(error: unknown, options: SnapshotOptions) {
	const { archive, memberPage } = options;
	const host = error instanceof HostError ? error : undefined;
	const failure = host?.failure;
	if (failure === "PREVIEW_UNAVAILABLE" && host?.status !== 413)
		return "Preview unavailable. Recheck the file on the original host.";
	if (failure === "RENDER_FAILED") return "This device couldn’t render the preview.";
	if (failure === "FILE_STORAGE") return "Free space on this device and retry the preview.";
	if (memberPage !== undefined) {
		if (memberPage > 1 && failure !== "STALE") return "Preview unavailable for page " + memberPage + ".";
		switch (failure) {
			case "STALE": return "Archive expired. Close it and open the saved file again.";
			case "LIMIT": return "This file exceeds the preview limits.";
			case "MALFORMED": return "This file is damaged. You can still open the other files.";
			default: return "Preview unavailable for this file. You can still open the other files.";
		}
	}
	if (failure === "MALFORMED") return archive ? "This ZIP is damaged or contains unsafe entries." : "This file is malformed.";
	if (archive && failure === "LIMIT") return "This ZIP exceeds the archive preview limits.";
	return errorLabel(error, options);
}

function useSnapshot(api: PairedClient | undefined, key: string,
	read: (client: PairedClient, signal: AbortSignal) => Promise<{ body: Preview }>,
	options: SnapshotOptions, page: number) {
	// The first raster owns the document capability. Keep its request alive
	// while cancelling each subsequent page independently.
	const pdf = useRef<{ token: string; owner: AbortController } | undefined>(undefined);
	useEffect(() => () => {
		pdf.current?.owner.abort();
		pdf.current = undefined;
	}, [api, key]);
	const [data, set] = useState<{ generation: string; key: string; page: number; value?: LoadedPreview | Archive; error?: string; permanent?: boolean; fallback?: boolean; unavailable?: boolean }>();
	const [attempt, retry] = useState(0);
	// DocumentsUI retires the foreground client. A decoded prompt raster
	// belongs to the exact handle and token in key. Keep that same DOM image
	// on return, without reusing its one-shot URL or resetting the full view.
	const retained = options.retainImage && data?.key === key && data.value?.kind === "image";
	useEffect(() => {
		if (retained) return;
		if (!api) {
			// A released archive cannot be reused across a reconnect.
			set(previous => options.memberPage !== undefined || previous?.value?.kind === "archive" ? undefined : previous);
			return;
		}
		const controller = new AbortController();
		const { signal } = controller;
		const generation = api.scope.generation;
		set(undefined);
		const token = pdf.current?.token;
		const request = token ? api.read("pdfPage", { document: token, page }, signal) : read(api, signal);
		request.then(({ body }) => {
			if (signal.aborted || api.signal.aborted) return;
			if (token && body.kind !== "pdf") throw new Error("Invalid PDF page");
			if (body.kind === "pdf" && body.document && !token) pdf.current = { token: body.document, owner: controller };
			if (body.kind === "text" && (body.size !== undefined || body.textSource !== undefined)) {
				const source = fileSource(api, body, options.bytes ?? body.size!);
				const windows = body.truncated || body.text.length > 16384 ? new TextWindows(source) : undefined;
				set({ generation, key, page, value: { ...body, windows } });
			} else if (body.kind === "text" || body.kind === "archive") set({ generation, key, page, value: body });
			else if (rasterUrl(body.src)) set({ generation, key, page, value: { ...body, image: new Image() } });
			else throw new Error("Invalid preview");
		}).catch(error => {
			if (signal.aborted || api.signal.aborted) return;
			if (options.onConflict && error instanceof HostError && error.status === 409) {
				options.onConflict();
				if (error.operation === "downloadConversationImage")
					set({ generation, key, page, error: previewError(error, options), permanent: true });
				return;
			}
			const permanent = error instanceof HostError && (error.failure === "MALFORMED" ||
				options.archive && (["DENIED", "LIMIT", "STALE"].includes(error.failure ?? "") ||
					[401, 403, 404, 410, 413].includes(error.status)));
			// Only an explicit reader limitation can offer the fallback. Native
			// save still verifies the source independently before writing.
			const unavailable = error instanceof HostError && (error.status === 0 || error.status === 413) &&
				(error.failure === "PREVIEW_UNAVAILABLE" || options.archive &&
					(error.failure === "LIMIT" || error.failure === "MALFORMED"));
			// Member rendering starts only after extraction and CRC verification.
			const fallback = error instanceof HostError && (options.memberPage !== undefined ?
				error.status === 0 && error.failure === "RENDER_FAILED" :
				options.retainImage && (error.failure === "RENDER_FAILED" || error.status >= 500 && error.status < 600));
			set({ generation, key, page, error: previewError(error, options), permanent, unavailable, fallback });
		});
		return () => { if (controller !== pdf.current?.owner) controller.abort(); };
	}, [api, key, page, attempt]);
	const loaded = data?.key === key && data.page === page && (retained || !api || api.scope.generation === data.generation) ? data : undefined;
	return { loaded, retry: () => retry(attempt + 1), expired: () => set(current => current === loaded ?
		{ generation: loaded!.generation, key, page, error: "Preview expired." } : current) };
}

function usePreview({ api, target, version, onConflict, actions, menuAnchor }: {
	api?: PairedClient; target: Target; version?: Version; actions: () => void;
	menuAnchor?: RefObject<HTMLButtonElement | null>; onConflict?: () => void;
}) {
	const local = "file" in target;
	const saved = "download" in target;
	const prompt = "prompt" in target;
	const promptKind = prompt ? promptDocumentKind(target.prompt) : undefined;
	const name = prompt ? target.prompt.name : local ? target.name : saved ? target.download.name : target.path;
	const scope: Scope = prompt ? { project: target.project, form: "chat-image", instance: target.prompt.token } : saved ? { project: target.download.projectId, form: "files/queue",
		instance: JSON.stringify([target.download.itemId, target.download.createdAt, target.download.attachmentId]),
		version: String(target.download.revision) } : { project: local ? target.scope.project : target.project, form: "preview",
		instance: local ? target.file : JSON.stringify([target.sessionId, target.instance, name]),
		version: version && version.version + "/" + version.fileFingerprint };
	const [outerPage, outerTurn] = useView(scope, "page", 1);
	const key = JSON.stringify([target.handle, scope, local && target.scope, prompt && target.prompt, saved && target.download, version?.size,
		!local && !saved && !prompt && target.artifactId]);
	const outer = useSnapshot(prompt || local || saved || version && !isHtmlArtifact(target) ? api : undefined, key, async (client, signal) => {
		if (version && version.size > 50 * 1048576) throw new HostError("previewVersion", 413, undefined, undefined, "PREVIEW_UNAVAILABLE");
		if (prompt) {
			const result = await client.read("downloadConversationImage", { ...target.prompt, thumbnail: false }, signal);
			const expected = promptKind === "Markdown" ? "text" : promptKind === "ZIP" ? "archive" : "image";
			if (result.body.kind !== expected) throw new HostError("downloadConversationImage", 409);
			return result;
		}
		return saved ? client.read("downloadWorkQueueAttachment", { ...target.download, page: outerPage }, signal) :
			local ? client.read("previewLocal", { scope: target.scope, file: target.file, page: outerPage }, signal) :
			client.read("previewVersion", { path: name, sessionId: target.sessionId, version: version!.version,
				fingerprint: version!.fileFingerprint, size: version!.size, page: outerPage }, signal);
	}, { onConflict, saved, retainImage: prompt && promptKind !== "Markdown", markdown: promptKind === "Markdown",
		bytes: prompt ? target.prompt.bytes : saved ? target.download.bytes : local ? target.bytes : version?.size, archive: /\.zip$/i.test(name) }, outerPage);
	const source = outer.loaded?.value;
	const archive = useArchive(api && source?.kind === "archive" ? source : undefined, scope, name, key);
	const member = archive?.member;
	const [innerPage, innerTurn] = useView(archive?.scope ?? scope, "page", 1);
	const inner = useSnapshot(member ? api : undefined, JSON.stringify([archive?.source.archive, member?.id]),
		(client, signal) => client.read("previewMember", { archive: archive!.source.archive, entry: member!.id, page: innerPage }, signal),
		{ memberPage: innerPage, bytes: member?.bytes }, innerPage);
	const { loaded, expired, retry } = member ? inner : outer;
	const page = member ? innerPage : outerPage;
	const turn = member ? innerTurn : outerTurn;
	const [expanded, expand] = useState<{ key: string; position: ImagePosition }>();
	const viewKey = JSON.stringify([key, page, archive?.path]);
	const content = loaded?.value?.kind !== "archive" ? loaded?.value : undefined;
	const media = content && content.kind !== "text" ? content : undefined;
	const full = !!media && expanded?.key === viewKey;
	// The decoded overview survives DocumentsUI, but a region source belongs
	// to one foreground client. Reopen only this pin if finer pixels are needed.
	const detail = useMemo(() => {
		const previous = media?.detail;
		if (!previous || !prompt || !api || loaded?.generation === api.scope.generation) return previous;
		const { width, height } = previous;
		return { width, height, source: async (signal: AbortSignal) => {
			const { body } = await api.read("downloadConversationImage", { ...target.prompt, thumbnail: false }, signal);
			if (body.kind !== "image" || !body.detail || body.detail.width !== width || body.detail.height !== height ||
				!rasterUrl(body.src)) throw new Error("Image detail unavailable");
			return body.detail.source;
		} };
	}, [api, key, loaded, media]);
	const title = member?.name ?? (name.split("/").pop() || name);
	const open = media && (() => expand({ key: viewKey, position: {} }));
	const markdown = prompt ? promptKind === "Markdown" : !archive && !media && (saved && target.download.mimeType === "text/markdown" ||
		local && target.mimeType === "text/markdown" || /\.(md|markdown)$/i.test(name));
	useLayoutEffect(() => {
		if (!media) return;
		const { image } = media;
		image.className = "page-image";
		image.alt = title + (media.kind === "pdf" ? " · Page " + page : "");
		image.draggable = false;
		image.onerror = expired;
		if (!image.hasAttribute("src")) image.src = media.src;
		return () => { image.onerror = null; };
	}, [media]);
	const recovery = loaded?.error && <>
		{page > 1 && <button disabled={!api} onClick={() => turn(1)}>Return to page 1</button>}
		{!loaded.permanent && <button disabled={!api} onClick={retry}>Retry preview</button>}
	</>;
	const body = !loaded ? null :
		!content ? loaded.error && <>
			<p role="alert">{loaded.error}</p>
			{recovery}
		</> :
		markdown || member?.kind === "markdown" ? null : <PreviewContents key={member?.id} scope={archive?.scope ?? scope}
			{...{ content, open, full }} tools={archive?.reading} name={member?.name ?? name} page={page} turn={turn} offline={!api} />;
	return { scope, archive, markdown, loading: !!api && !loaded, memberReady: !!content || !!inner.loaded?.fallback,
		verified: !!source || !!outer.loaded?.unavailable, fallback: outer.loaded?.fallback,
		renderBody: (download?: Original) => outer.loaded?.unavailable && download ?
			<UnavailablePreview download={download}>{page > 1 && recovery}</UnavailablePreview> : body,
		collapse: () => expand(undefined), text: content?.kind === "text" ? content : undefined, image: media?.kind === "image",
		expand: open && (media.kind === "image" || !archive) && <button className="ghost"
			aria-label={media.kind === "image" ? "Expand image" : "Expand PDF"} data-image onClick={open}><WorkspaceIcon name="expand" /></button>,
		viewer: full && <ImageViewer image={media.image} name={title} close={() => expand(undefined)}
			api={api} menuAnchor={menuAnchor} detail={detail} actions={actions} position={expanded.position} /> };
}

function PreviewContents({ scope, content, tools, name, page = 1, turn, offline, open, full }: {
	scope: Scope; content: LoadedPreview; tools?: boolean; name: string; page?: number;
	turn?: (value: number) => void; offline?: boolean; open?: () => void; full?: boolean;
}) {
	const [zoom] = useView(scope, "zoom", 100);
	const [copy, copying] = useState(false);
	return <>
		{content.kind === "pdf" && turn && <div className="reader-tools pdf-tools">
			<button className="ghost" disabled={offline || page <= 1} onClick={() => turn(page - 1)}>Previous</button>
			<span aria-live="polite">Page {page} of {content.pages}</span>
			<button className="ghost" disabled={offline || page >= content.pages} onClick={() => turn(page + 1)}>Next</button>
		</div>}
		{content.kind === "text" && tools && <ZoomControls scope={scope}>
			<button className="ghost" onClick={() => copying(true)}>Copy</button>
		</ZoomControls>}
		{copy && content.kind === "text" && <CopyPreview content={content} close={() => copying(false)} />}
		{content.kind === "text" && content.truncated && !content.windows && <PartialPreview />}
		{content.kind !== "text" && content.frameOnly && <small>Still preview · Animation is not shown.</small>}
		{content.kind === "text" ? <FileTextPane scope={scope} content={content} source zoom={zoom} /> : <div className="media-preview" role="region" aria-label="File contents" tabIndex={-1}>
			<button aria-label={"View " + name + " full screen"} onClick={open} ref={node => {
				if (node && !full && content.image.parentNode !== node) node.replaceChildren(content.image);
			}} />
		</div>}
	</>;
}

// Keep the verified bytes above the sheet/companion boundary. Changing
// presentation must neither download a new page nor substitute another pin.
function FilePreview({ client, target, select, alongside, inline, action }: {
	client?: PairedClient; target: Artifact | LocalFile | PromptTarget; select: (target?: Artifact) => void;
	alongside?: boolean; inline?: boolean; action?: ReactNode;
}) {
	const menu = useFileMenu();
	const checking = useContext(Connection).phase === "checking";
	const api = client?.scope.handle === target.handle && !client.signal.aborted ? client : undefined;
	const prompt = "prompt" in target && target.prompt;
	const imageAnchor = useRef<HTMLButtonElement>(null);
	const refreshEntry = useContext(PromptRefresh);
	const file = "path" in target ? target : undefined;
	const connection = useRef(client?.scope);
	if (client) connection.current = client.scope;
	const report = file && (file.html || isHtmlArtifact(file));
	// A report retry must invalidate the previous snapshot synchronously.
	// useLive.refresh otherwise retains old metadata while fetching the new rows.
	const [historyAttempt, reload] = useState(0);
	const history = useLive(file ? api : undefined, file?.project ?? "",
		JSON.stringify([connection.current, file?.handle, file?.project, file?.sessionId, file?.path, file?.artifactId, file?.instance, historyAttempt]),
		(client, signal) => versions(client, file!, signal), { watch: !report });
	const record = history.value;
	const html = report || record?.html;
	const rows = record?.versions ?? [];
	const current = file && rows.find(row => file.version !== undefined ? row.version === file.version :
		!(file.fingerprint || record?.current) || row.fileFingerprint === (file.fingerprint || record?.current));
	const pinned = current && (!file?.fingerprint || current.fileFingerprint === file.fingerprint) ? current : undefined;
	function choose(row: Version) {
		if (file && record) select({ ...file, artifactId: record.artifactId, path: record.path, version: row.version,
			instance: record.owner, fingerprint: row.fileFingerprint });
	}
	useEffect(() => {
		if (!html && file && pinned && (!file.fingerprint || !file.instance || !file.version)) choose(pinned);
	}, [record, pinned, file?.version, file?.fingerprint, file?.instance]);
	const ready = !file || !!(pinned && file.fingerprint && file.version && file.instance);
	const preview = usePreview({ api: ready && !html ? api : undefined,
		menuAnchor: imageAnchor,
		onConflict: prompt && refreshEntry ? () => refreshEntry(prompt.sequence, prompt.token) : undefined,
		target: file && record ? { ...file, path: record.path } : target, version: pinned, actions: menu.open });
	const slot = useContext(Companion);
	// Don't mount a new top-layer sheet over the full-screen viewer on fold.
	// Keep a large file in the cover sheet it opened in. Moving it to
	// the companion on load would add a second header and interrupt focus.
	const large = !!pinned && pinned.size > 16 * 1048576;
	const companion = !html && alongside && (slot?.split || slot?.reveal ||
		!large && (preview.image || preview.markdown || preview.archive) && file && !file.pinned);
	const previousPane = useRef<HTMLDivElement | null>(null);
	const markdownReader = useRef<HTMLDivElement>(null);
	const pane = preview.viewer ? previousPane.current : companion ? slot?.pane : null;
	useLayoutEffect(() => { previousPane.current = pane ?? null; }, [pane]);
	const close = () => select(undefined);
	const latest = useRef(close);
	latest.current = preview.archive?.back ?? close;
	useLayoutEffect(() => {
		if (!slot || !pane && !inline) return;
		const previous = document.activeElement;
		slot.show(() => () => latest.current(), !inline && !large && preview.image && !preview.archive);
		if (!pane) return () => slot.show(undefined);
		// The cover hides Chat until the pane is removed. Transfer focus
		// after Shell has made the destination visible in either direction.
		if (preview.markdown && previous?.matches("button[data-destination]")) {
			queueMicrotask(() => pane.querySelector<HTMLElement>(".markdown-heading h2")?.focus({ preventScroll: true }));
		}
		return () => {
			slot.show(undefined);
			// Direct Close can come from the expanded reader outside the pane.
			const focused = document.activeElement;
			if (!(previous instanceof HTMLElement) || !(pane.contains(focused) || markdownReader.current?.contains(focused))) return;
			if (preview.markdown || preview.archive) queueMicrotask(() => previous.focus({ preventScroll: true }));
			else previous.focus({ preventScroll: true });
		};
	}, [pane, inline, large, preview.image && !preview.archive, preview.markdown, !!preview.archive]);
	// A fold can replace the pane with a modal while File actions is open.
	// Let the reader enter the top layer first.
	const modal = !pane && !inline;
	const [sheetReady, setSheetReady] = useState(modal);
	useLayoutEffect(() => setSheetReady(modal), [modal]);
	const showDialogs = !modal || sheetReady;

	if (html && file) return <HtmlPreview api={api} file={file} record={record} error={history.error}
		refresh={() => reload(n => n + 1)} select={select} />;
	const name = "prompt" in target ? target.prompt.name : "file" in target ? target.name : record?.path ?? target.path;
	// Keep the same delayed indicator while selecting the pin and fetching its bytes.
	const resolving = api && file && !history.error && (!record || pinned && !ready);
	const warnings = <>
		{!api && !(checking && !modal) && <p role="status">Offline · Reconnect to the original host to check this file.</p>}
		{history.error && <><p role="alert">{errorLabel(history.error)}</p><button disabled={!api} onClick={history.refresh}>Retry</button></>}
		{(resolving || preview.loading) && <ReadState label="Loading preview…" />}
		{file && record && !pinned && <p role="alert">{file.version ? "Version " + file.version : "This revision"} is unavailable.
			No other version was substituted.</p>}
		{!preview.image && pinned && rows[0] !== pinned && <small>A newer saved version is available. Still showing v{pinned.version}.</small>}
	</>;
	function original(row: Version): Original | undefined {
		if (!file || !api || !history.verified || history.error || !record?.registered || !record.artifactId || !preview.verified ||
			!pinned || !Number.isSafeInteger(row.version) || file.size !== undefined && file.size !== pinned.size) return;
		const source: Original = { kind: "artifact", handle: file.handle, projectId: file.project,
			sessionId: record.session.id, createdAt: record.session.createdAt, artifactId: record.artifactId,
			path: record.path, version: row.version, fingerprint: row.fileFingerprint, size: row.size };
		return canDownload(source) ? source : undefined;
	}
	const attachment = prompt && api && (preview.verified || preview.fallback) && { kind: "prompt" as const, handle: target.handle, ...prompt };
	const download = attachment && canDownload(attachment) ? attachment : pinned && original(pinned);
	const stale = prompt ? () => refreshEntry?.(prompt.sequence, prompt.token) : undefined;
	const body = preview.renderBody(download);
	const versionLabel = (row: Version) => "v" + row.version + (rows[0] === row ? " · Latest" : "");
	const status = file?.checkpoint ? "Read only · Run context · v" + file.version : file?.pinned ? (pinned ? versionLabel(pinned) : "v" + file.version) + " · Delivered · Pinned" :
		pinned ? versionLabel(pinned) : file?.version ? "v" + file.version + " · Unavailable" : undefined;
	const bytes = prompt ? prompt.bytes : "file" in target ? target.bytes : pinned?.size;
	const options: FileOptions = {
		download: preview.fallback ? undefined : download, stale, status, action,
		versions: file && !file.pinned ? rows.map(row => ({
			version: row.version, latest: rows[0] === row, size: sizeLabel(row.size), selected: pinned === row,
			choose: api ? () => choose(row) : undefined, download: original(row),
		})) : undefined,
		details: <>
			<bdi>{file && (file.project || "General Chat") + " / " + file.sessionId + " / "}{name}</bdi>
			<small>{file ? status : prompt ? "Chat attachment" : "On this device"}{bytes !== undefined && " · " + sizeLabel(bytes)}</small>
		</>,
	};
	if (preview.markdown) {
		const available = ready && (!client || !!api);
		return <MarkdownReader ref={markdownReader} name={name} scope={preview.scope} pane={pane} inline={inline} single={!!pane && !slot?.split}
			close={close} content={available ? preview.text : undefined} {...options}>
			{file?.checkpoint && <small>{status}</small>}
			{warnings}
			{available && body}
		</MarkdownReader>;
	}
	const title = preview.image ? name.split("/").pop() || name : name;
	const subtitle = prompt ? "Chat attachment · " + sizeLabel(prompt.bytes) : preview.image && file?.version ? (file.pinned ? "Delivered version " : "Version ") + file.version : file ? (file.checkpoint ? "Read only · Run context" : file.pinned ? "Delivered version" : "Saved") +
		(file.version ? " · v" + file.version : "") + (pinned ? " · " + sizeLabel(pinned.size) : "") : "On this device";
	if (preview.archive) return <ArchiveReader key={preview.archive.source.archive} nav={preview.archive}
		download={download} markdownRef={markdownReader} {...{ pane, inline, close, showDialogs, warnings, subtitle, imageAnchor, action }}
		controls={menu} memberReady={preview.memberReady} expand={preview.expand} viewer={preview.viewer}
		text={preview.text} versions={options.versions} details={<>
			<small>{subtitle}</small>
			{file && <small>{file.project || "General Chat"} / {file.sessionId}</small>}
		</>}>{body}</ArchiveReader>;
	const controls = <>{preview.expand}{menu.button}</>;
	const actions = showDialogs && <FileMenu controls={menu} scope={preview.scope} content={preview.text} image={preview.image}
		imageAnchor={prompt && preview.viewer ? imageAnchor : undefined} onAction={preview.collapse} {...options} />;
	const content = <div className="reader">
		{warnings}
		{ready && (!client || api) && body}
		{preview.fallback && download && <Download source={download} display="row" stale={stale} />}
		{!preview.viewer && actions}
	</div>;
	const reader = <div className="beside-reader">
		<div ref={menu.bar} className="bar file-heading"><h2><bdi>{title}</bdi>{!(large && preview.image) && <small>{subtitle}</small>}</h2>{controls}
			<button className="ghost" aria-label={"Close " + name} onClick={close}><XIcon /></button></div>
		{content}
	</div>;
	return <>
		{pane ? createPortal(reader, pane) : inline ? reader :
			<Sheet headerRef={menu.bar} title={title} subtitle={large && preview.image ? <span className="sr-only">{subtitle}</span> : subtitle} close={close} tools={controls}>{content}</Sheet>}
		{ready && (!client || api) && preview.viewer}
		{preview.viewer && sheetPortal(actions)}
	</>;
}

function QueueReader({ client, target, queue, select }: {
	client?: PairedClient; target: QueueFile; queue?: QueueSelection; select: (next?: QueueFile) => void;
}) {
	const menu = useFileMenu();
	// A restored editor must enter the modal stack before its nested reader.
	const [mounted, mount] = useState(false);
	useLayoutEffect(() => mount(true), []);
	const d = target.download;
	const offline = !client || client.scope.handle !== target.handle || client.signal.aborted;
	const stale = target.invalid || !matches(target, queue);
	const large = d.bytes > 50 * 1048576;
	const ready = !offline && !stale && !large && target.generation === client.scope.generation;
	// The Save picker backgrounds this exact reader. Recheck its immutable
	// attachment on return. A restored editor still needs explicit recheck.
	const active = useContext(Saving);
	const saving = active?.kind === "archive" ? active.original : active;
	const imageAnchor = useRef<HTMLButtonElement>(null);
	const returning = useRef<QueueFile>(undefined);
	useLayoutEffect(() => {
		if (offline && saving?.kind === "queue" && saving.handle === target.handle &&
			saving.projectId === d.projectId && saving.itemId === d.itemId && saving.createdAt === d.createdAt &&
			saving.revision === d.revision && saving.attachmentId === d.attachmentId) returning.current = target;
		if (!offline && returning.current) {
			if (returning.current === target && !ready && !stale && !large)
				select({ ...target, generation: client.scope.generation });
			returning.current = undefined;
		}
	}, [offline, saving, target, client, ready, stale, large]);
	const preview = usePreview({ api: mounted && ready ? client : undefined, target, menuAnchor: imageAnchor, actions: menu.open, onConflict: () => {
		// An integrity conflict may leave the descriptor unchanged. Keep
		// this selection invalid until the user reopens it.
		select({ ...target, invalid: true });
		queue?.refresh();
	} });
	if (!mounted) return null;
	const warning = offline ? <p role="status">Offline. Reconnect to the original host to check this file.</p> :
		stale ? <p role="alert">{changed}</p> :
		large ? <p role="alert">Too large for this reader (50 MiB limit). Inspect the saved file on Desktop.</p> :
		!ready ? <><p role="status">Connection changed. Check this saved revision again.</p>
			<button onClick={() => select({ ...target, generation: client.scope.generation })}>Recheck preview</button></> :
		null;
	const source = { kind: "queue" as const, handle: target.handle, ...d };
	const download = ready && preview.verified && canDownload(source) ? source : undefined;
	const body = warning ?? (preview.loading ? <ReadState label="Loading preview…" /> : preview.renderBody(download));
	const details = <><bdi>{d.name}</bdi><small>Item revision {d.revision} · {sizeLabel(d.bytes)}</small>
		<small>Saved on host · {d.mimeType || "Unknown type"}</small>
		<bdi>{d.projectId} / {d.itemId} / {d.attachmentId}</bdi></>;
	if (ready && preview.archive) return <ArchiveReader key={preview.archive.source.archive} nav={preview.archive}
		download={download} controls={menu} imageAnchor={imageAnchor} memberReady={preview.memberReady} expand={preview.expand} viewer={preview.viewer} text={preview.text}
		returnAnchor={d.attachmentId} close={() => select(undefined)} details={<>
			<small>Item revision {d.revision} · {sizeLabel(d.bytes)}</small>
			<small>Saved on host · {d.mimeType || "Unknown type"}</small>
		</>}>{body}</ArchiveReader>;
	if (preview.markdown) return <MarkdownReader name={d.name} scope={preview.scope} close={() => select(undefined)}
		returnAnchor={d.attachmentId} content={ready ? preview.text : undefined}
		details={details} download={download}>
		{body}
	</MarkdownReader>;
	const actions = ready && <FileMenu controls={menu} scope={preview.scope} content={preview.text} image={preview.image}
		details={details} download={download} />;
	return <Sheet headerRef={menu.bar} title={d.name} subtitle={"Item revision " + d.revision + " · " + sizeLabel(d.bytes)}
		returnAnchor={d.attachmentId} close={() => select(undefined)} tools={ready && <>{preview.expand}{menu.button}</>}>
		<div className="reader queue-reader">
			{body}
			{ready && preview.viewer}
			{preview.viewer ? sheetPortal(actions) : actions}
		</div>
	</Sheet>;
}

export function Evidence({ client, target, select, alongside, queue, inline, action }: {
	inline?: boolean; action?: ReactNode;
	client?: PairedClient; target: Target; select: (next?: Target) => void; alongside?: boolean; queue?: QueueSelection;
}) {
	if ("download" in target) return <QueueReader client={client} target={target} queue={queue} select={select} />;
	return <FilePreview {...{ client, target, select, alongside, inline, action }} />;
}

export function useEvidence(scope: Scope, client?: PairedClient, alongside = false, queue?: QueueSelection) {
	const [target, select] = useView<Target | undefined>(scope, "evidence", undefined);
	const slot = useContext(Companion);
	// Only an explicit open should leave a folded reply. Restoring or pinning a version stays put.
	function open(next: Target) {
		if (alongside) slot?.reveal?.();
		select(next);
	}
	function savedTarget(file: Saved): QueueFile | undefined {
		if (!queue) return;
		const { handle, item, revision } = queue;
		return { handle, generation: client?.scope.generation, download: {
			projectId: scope.project, itemId: item?.id ?? "", createdAt: item?.createdAt ?? "", revision,
			attachmentId: file.path, bytes: file.bytes, name: file.name, mimeType: file.mimeType,
		} };
	}
	function openSaved(file: Saved) {
		const target = savedTarget(file);
		if (target) open(target);
	}
	function downloadSaved(file: Saved, close?: () => void) {
		const target = savedTarget(file);
		if (!target || !matches(target, queue)) return;
		const source = { kind: "queue" as const, handle: target.handle, ...target.download };
		if (canDownload(source)) return <Download source={source} stale={queue?.refresh} close={close} display={close ? "row" : "icon"} label={"Download " + file.name} />;
		return undefined;
	}
	return { open, openSaved, downloadSaved, viewer: target && <Evidence queue={queue} alongside={alongside} client={client} target={target} select={select} /> };
}
