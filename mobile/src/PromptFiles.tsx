import { ChevronRight, ImageOff, Images, Paperclip } from "lucide-react";
import { useContext, useEffect, useRef, useState, type ReactElement } from "react";
import { withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import { Download, canDownload } from "./Download";
import { FileIcon } from "./ActionRow";
import { HostError, rasterUrl, type PairedClient, type PromptAttachment, type Session } from "./client";
import { PromptRefresh, sizeLabel, type PromptTarget } from "./Evidence";
import type { Message } from "./conversation";

// Older hosts put workspace uploads in the prompt text alone. The sending
// composer's exact suffix is useful for display only. It never grants access.
export type Uploads = { id: string; length: number; files: { name: string; path: string; mimeType: string }[] };
export function promptParts(text: string, content: Message["content"], id: unknown, uploads: Uploads[]) {
	const sent = typeof id === "string" && uploads.find(entry => entry.id === id);
	if (sent) {
		const body = text.slice(0, sent.length);
		if (withAttachmentReferences(body, sent.files.map(f => f.path)) === text)
			return { body, content: [...(content ?? []), ...sent.files.map(file => ({ ...file, type: "file", uri: file.path }))] };
	}
	return { body: text, content };
}

type File = NonNullable<Message["promptFiles"]>[number];
export type Gallery = { client?: PairedClient; row: Session; reviewId?: string; handle: string; open: (target: PromptTarget) => void };

function original(file: File, sequence: number, { row, handle, reviewId }: Gallery): PromptAttachment | undefined {
	const { identity, token, name, bytes, mimeType } = file;
	if (file.projectId !== (row.projectId ?? "") || !row.createdAt || file.createdAt !== row.createdAt || !token) return;
	const request = { sessionId: row.id, sequence, token, identity, name, bytes, mimeType, ...(reviewId && { reviewId }) };
	if (canDownload({ kind: "prompt", handle, ...request })) return request;
	return undefined;
}

function Thumbnail({ gallery, request, label, position }: {
	gallery: Gallery; request: PromptAttachment; label: string; position: string;
}) {
	const { client, handle, open, row } = gallery;
	const tile = useRef<HTMLButtonElement>(null);
	const refreshEntry = useContext(PromptRefresh);
	const [src, show] = useState<string>();
	const [failed, fail] = useState(false);
	useEffect(() => {
		show(undefined);
		fail(false);
		// This route returns original bytes. Keep large images tap-to-load.
		if (request.bytes > 16 * 1048576 || !client || client.scope.handle !== handle || typeof IntersectionObserver === "undefined") return;
		let pending: AbortController | undefined;
		const observer = new IntersectionObserver(entries => {
			if (!entries.at(-1)?.isIntersecting) {
				pending?.abort();
				pending = undefined;
				return;
			}
			if (pending) return;
			const controller = pending = new AbortController();
			const { signal } = controller;
			client.read("downloadConversationImage", { ...request, thumbnail: true }, signal).then(({ body }) => {
				if (signal.aborted || client.signal.aborted) return;
				observer.disconnect();
				if (body.kind !== "image" || !rasterUrl(body.src)) throw new Error("Invalid thumbnail");
				show(body.src);
			}).catch(error => {
				if (!signal.aborted && !client.signal.aborted) {
					observer.disconnect();
					fail(true);
					if (error instanceof HostError && error.status === 409) refreshEntry?.(request.sequence, request.token);
				}
			});
		});
		observer.observe(tile.current!);
		return () => { observer.disconnect(); pending?.abort(); };
	}, [client, handle, request.token, request.bytes]);
	const title = request.name + " · " + position;
	return <button className="prompt-tile" ref={tile} type="button" title={title}
		aria-label={"Open " + title + (failed ? " · Thumbnail unavailable" : "")}
		onClick={event => {
			event.currentTarget.focus({ preventScroll: true });
			open({ handle, project: row.projectId ?? "", prompt: request });
		}}>
		{failed ? <ImageOff /> : src ? <img alt="" src={src} onError={() => fail(true)} /> : <Images />}
		<bdi>{label}</bdi>
	</button>;
}

// Extracted inline images have positions among the non-quote attachments.
// With older hosts only the order within each list is known. Keep the
// projected list first in that case, without matching names or paths.
export function promptAttachments(content: Message["content"], files: Message["promptFiles"] = []) {
	const parts = content?.filter(part => part.type !== "excerpt").map(file => ({ file, projected: false as const })) ?? [];
	const projected = files.map(file => ({ file, projected: true as const }));
	const ordered: (typeof projected[number] | typeof parts[number])[] = [];
	let next = 0;
	for (const entry of projected) {
		const ordinal = entry.file.ordinal ?? ordered.length + 1;
		const gap = ordinal - ordered.length - 1;
		if (!Number.isSafeInteger(ordinal) || gap < 0 || next + gap > parts.length) return [...projected, ...parts];
		while (ordered.length < ordinal - 1) ordered.push(parts[next++]);
		ordered.push(entry);
	}
	return ordered.concat(parts.slice(next));
}

export function PromptFiles({ content, files = [], gallery, sequence = 0, pending }: {
	content: Message["content"]; files?: Message["promptFiles"]; gallery?: Gallery; sequence?: number; pending?: boolean;
}) {
	const refreshEntry = useContext(PromptRefresh);
	const attachments = promptAttachments(content, files);
	const count = attachments.length;
	const images = attachments.every(({ file, projected }) => (!projected && file.type === "image") || file.mimeType?.startsWith("image/"));
	const numbered = !images && count > 1;
	const rows: ReactElement[] = [];
	let tiles: ReactElement[] = [];
	function flushGallery() {
		if (!tiles.length) return;
		rows.push(<div key={"gallery-" + tiles[0].key} className="prompt-gallery"
			style={{ gridTemplateColumns: "repeat(" + Math.min(4, tiles.length) + ", minmax(0, 1fr))" }}>{tiles}</div>);
		tiles = [];
	}
	for (const [i, { file, projected }] of attachments.entries()) {
		const position = i + 1 + " of " + count;
		const ordinal = "#" + (i + 1);
		const request = gallery && projected && original(file, sequence, gallery);
		if (projected && request && gallery && /^image\/(png|jpe?g|webp|gif)$/.test(request.mimeType)) {
			const short = !file.opening && request.name.length <= 16 && !/^attachment-/i.test(request.name);
			const label = short ? (numbered ? ordinal + " " : "") + request.name : ordinal;
			tiles.push(<Thumbnail key={request.token} gallery={gallery} request={request} label={label} position={position} />);
			continue;
		}
		flushGallery();
		const number = numbered && <span className="prompt-ordinal" aria-hidden="true">{ordinal} </span>;
		if (!projected) {
			rows.push(<small key={i}>
				<span className="sr-only">{position} · </span>{number}
				<bdi>{file.fileReference?.path || file.name || file.mimeType || file.type}</bdi>
				{file.uri && !file.uri.startsWith("data:") && !file.uri.startsWith(".ao/attachments/") && file.uri !== file.name && <bdi> · {file.uri}</bdi>}
				{file.fileReference?.comment && " · " + file.fileReference.comment}
				{!pending && (file.type === "image" || file.mimeType?.startsWith("image/")) && " · Preview unavailable"}
			</small>);
		} else rows.push(<details key={i} className="prompt-file">
			<summary><FileIcon path={file.name} />{number}<bdi>{file.name}</bdi><span className="sr-only"> · {position}</span><ChevronRight /></summary>
			{request && gallery && !request.reviewId && /\.zip$/i.test(request.name) &&
				["application/zip", "application/x-zip-compressed", "application/octet-stream"].includes(request.mimeType.toLowerCase()) &&
				<button className="ghost" aria-label={"Open " + request.name + " · " + position}
					onClick={() => gallery.open({ handle: gallery.handle, project: gallery.row.projectId ?? "", prompt: request })}>
					<FileIcon path={request.name} />Open ZIP
				</button>}
			{request && gallery ? <Download source={{ kind: "prompt", handle: gallery.handle, ...request }} display="row"
				stale={() => refreshEntry?.(sequence, request.token)} /> :
				<small>{file.mimeType} · {sizeLabel(file.bytes)} · Preview unavailable. Check Desktop.</small>}
		</details>);
	}
	flushGallery();
	return <>
		{content?.map((part, i) => part.type === "excerpt" && <blockquote key={i}>
			{part.text}{part.comment && <small>{part.comment}</small>}
		</blockquote>)}
		{!!count && <details className="prompt-files" open={pending || !!files.length}>
			<summary>{images ? <Images /> : <Paperclip />}{count} {images ? "image" : "attachment"}{count !== 1 && "s"}<ChevronRight /></summary>
			<div className={numbered ? "prompt-set mixed" : "prompt-set"}>{rows}</div>
		</details>}
	</>;
}
