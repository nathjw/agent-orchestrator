import type { FileCodeReference } from "../../shared/file-annotations";
import { utf8Bytes } from "../../shared/chat-excerpt";
import { captureExcerptSnapshot } from "./chat-excerpt-snapshot";

/** Positions come from the rendered AST, never a first-match search of the document. */
export function captureMarkdownSelection(body: HTMLElement, range: Range, content: string, path: string): FileCodeReference {
	const { text, snapshot } = captureExcerptSnapshot(body, range, content);
	const { start, end } = snapshot.sourceRange!;
	if (!text.trim() || utf8Bytes(text) > 24 * 1024 || utf8Bytes(snapshot.rawText) > 24 * 1024) throw new Error("Selected text exceeds 24 KiB. Select a smaller excerpt.");
	const line = content.slice(0, start).split("\n").length;
	const endLine = content.slice(0, end - 1).split("\n").length;
	const rows = content.split("\n").slice(line - 1, endLine);
	return {
		path, side: "file", line, endLine,
		lines: rows.map((text, index) => ({ kind: "context", side: "file", oldNo: line + index, newNo: line + index, text: text.replace(/\r$/, "") })),
		markdown: {
			text, rawText: snapshot.rawText, start, end,
			captureMode: snapshot.captureMode === "exact" ? "exact" : "block",
			prefix: [...content.slice(Math.max(0, start - 512), start)].slice(-256).join(""),
			suffix: [...content.slice(end, end + 512)].slice(0, 256).join(""),
		},
	};
}
