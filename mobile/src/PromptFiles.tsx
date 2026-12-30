import { ChevronRight, ImageOff, Images, Paperclip } from "lucide-react";
import { useContext, useEffect, useRef, useState } from "react";
import { withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import { FileIcon } from "./ActionRow";
import { HostError, rasterUrl, type PairedClient, type PromptImage, type Session } from "./client";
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
export type Gallery = { client?: PairedClient; row: Session; handle: string; open: (target: PromptTarget) => void };

function imageRequest(file: File, sequence: number, row: Session): PromptImage | undefined {
	const { identity, token, name, bytes, mimeType } = file;
	if (file.projectId !== (row.projectId ?? "") || !row.createdAt || file.createdAt !== row.createdAt ||
		!Number.isSafeInteger(sequence) || sequence < 1 || !token || !/^[a-f0-9]{64}$/.test(token) ||
		!/^attachment-[a-f0-9]{64}([.][a-zA-Z0-9_-]+)+$/.test(identity) ||
		!/^image\/(png|jpe?g|webp|gif)$/.test(mimeType) || !Number.isSafeInteger(bytes) || bytes < 1 || bytes > 16 * 1048576 ||
		!name || /[\\/\p{Cc}]/u.test(name)) return;
	return { sessionId: row.id, sequence, token, identity, name, bytes, mimeType };
}

function Thumbnail({ gallery, request, label, position }: {
	gallery: Gallery; request: PromptImage; label: string; position: string;
}) {
	const { client, handle, open, row } = gallery;
	const tile = useRef<HTMLButtonElement>(null);
	const refreshEntry = useContext(PromptRefresh);
	const [src, show] = useState<string>();
	const [failed, fail] = useState(false);
	useEffect(() => {
		show(undefined);
		fail(false);
		if (!client || client.scope.handle !== handle || typeof IntersectionObserver === "undefined") return;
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
	}, [client, handle, request.token]);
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

export function PromptFiles({ content, files = [], gallery, sequence = 0 }: {
	content: Message["content"]; files?: Message["promptFiles"]; gallery?: Gallery; sequence?: number;
}) {
	const other = content?.filter(part => part.type !== "excerpt") ?? [];
	const count = files.length + other.length;
	const images = files.every(file => file.mimeType.startsWith("image/")) &&
		other.every(file => file.type === "image" || file.mimeType?.startsWith("image/"));
	const tiles = [], rows = [];
	for (const [i, file] of files.entries()) {
		const request = gallery && imageRequest(file, sequence, gallery.row);
		if (request && gallery) {
			const label = file.opening || file.name.length > 16 || /^attachment-/i.test(file.name) ? "#" + (i + 1) : file.name;
			tiles.push(<Thumbnail key={request.token} gallery={gallery} request={request} label={label} position={i + 1 + " of " + count} />);
		} else rows.push(<details key={i} className="prompt-file">
			<summary><FileIcon path={file.name} /><bdi>{file.name}</bdi><ChevronRight /></summary>
			<small>{file.mimeType} · {sizeLabel(file.bytes)} · {file.bytes > 16 * 1048576 ? "Too large to preview here." : "Preview unavailable. Check Desktop."}</small>
		</details>);
	}
	return <>
		{content?.map((part, i) => part.type === "excerpt" && <blockquote key={i}>
			{part.text}{part.comment && <small>{part.comment}</small>}
		</blockquote>)}
		{!!count && <details className="prompt-files" open={!!files.length}>
			<summary>{images ? <Images /> : <Paperclip />}{count} {images ? "image" : "attachment"}{count !== 1 && "s"}<ChevronRight /></summary>
			<div className="prompt-set">
				{!!tiles.length && <div className="prompt-gallery" style={{ gridTemplateColumns: "repeat(" + Math.min(4, tiles.length) + ", minmax(0, 1fr))" }}>{tiles}</div>}
				{rows}
				{other.map((file, i) => <small key={i}>
					<bdi>{file.fileReference?.path || file.name || file.mimeType || file.type}</bdi>
					{file.uri && !file.uri.startsWith("data:") && !file.uri.startsWith(".ao/attachments/") && file.uri !== file.name && <bdi> · {file.uri}</bdi>}
					{file.fileReference?.comment && " · " + file.fileReference.comment}
					{(file.type === "image" || file.mimeType?.startsWith("image/")) && " · Preview unavailable"}
				</small>)}
			</div>
		</details>}
	</>;
}
