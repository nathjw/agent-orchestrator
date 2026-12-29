import { ChevronRight, Images, Paperclip } from "lucide-react";
import { withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import type { Message } from "./conversation";

// Older hosts put workspace uploads in the prompt text alone. Only the
// sending composer knows which suffix it appended. Never classify prose
// (including examples of a complete attachment block) by its spelling.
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

export function PromptFiles({ content }: { content: Message["content"] }) {
	const files = content?.filter(part => part.type !== "excerpt") ?? [];
	const images = files.every(file => file.type === "image" || file.mimeType?.startsWith("image/"));
	return <>
		{content?.map((part, i) => part.type === "excerpt" && <blockquote key={i}>
			{part.text}{part.comment && <small>{part.comment}</small>}
		</blockquote>)}
		{!!files.length && <details className="prompt-files">
			<summary>{images ? <Images /> : <Paperclip />}{files.length} {images ? "image" : "attachment"}{files.length !== 1 && "s"}<ChevronRight /></summary>
			{files.map((file, i) => <small key={i}>
				{file.fileReference?.path || file.name || file.mimeType || file.type}
				{file.uri && !file.uri.startsWith("data:") && file.uri !== file.name && <bdi> · {file.uri}</bdi>}
				{file.fileReference?.comment && " · " + file.fileReference.comment}
			</small>)}
			<small>Saved on host</small>
		</details>}
	</>;
}
