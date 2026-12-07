import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import type { FileCodeReference } from "../../../shared/file-annotations";
import { useAskInChat } from "../../lib/chat-context-bus";
import { useChatDraftTranslation } from "../../lib/chat-draft-messages";
import { captureMarkdownSelection } from "../../lib/markdown-selection";
import { ChatSelectionActions } from "../chat/ChatSelectionActions";

export type MarkdownReferenceIdentity = Pick<FileCodeReference, "source" | "commitSha" | "fileFingerprint" | "workspaceVersion">;

export function MarkdownSelectionActions({ bodyRef, content, filePath, sessionId, hostId, identity, onActiveChange }: {
	bodyRef: RefObject<HTMLDivElement | null>; content: string; filePath: string; sessionId: string; hostId?: string; identity: MarkdownReferenceIdentity;
	onActiveChange: (active: boolean) => void;
}) {
	const ask = useAskInChat(sessionId, hostId, false);
	const [selection, setSelection] = useState<{ range: Range; excerpt: { text: string; comment?: string }; reference: FileCodeReference }>();
	const [captureError, setCaptureError] = useState<string>();
	const commentRef = useRef("");
	const clear = useCallback(() => { setSelection(undefined); setCaptureError(undefined); onActiveChange(false); }, [onActiveChange]);
	useEffect(() => { clear(); }, [content, filePath, sessionId, hostId, identity, clear]);
	useEffect(() => {
		const body = bodyRef.current;
		if (!body || !ask) return;
		let timer: ReturnType<typeof setTimeout> | undefined;
		const capture = (event: Event) => {
			if (event.target instanceof Element && event.target.closest("[data-chat-selection-actions]")) return;
			clearTimeout(timer);
			timer = setTimeout(() => {
				// A written, unsaved comment stays until explicitly added or dismissed.
				if (commentRef.current.trim()) return;
				const native = window.getSelection();
				const range = native?.rangeCount ? native.getRangeAt(0) : undefined;
				if (!range || native?.isCollapsed || !body.contains(range.startContainer) || !body.contains(range.endContainer)) { clear(); return; }
				try {
					const reference = captureMarkdownSelection(body, range, content, filePath);
					setCaptureError(undefined);
					onActiveChange(true);
					setSelection({ range: range.cloneRange(), excerpt: { text: reference.markdown!.text }, reference: { ...reference, ...identity } });
				} catch (error) { clear(); setCaptureError(error instanceof Error ? error.message : "chat.draft.excerptBodySelection"); }
			}, 0);
		};
		document.addEventListener("pointerup", capture);
		body.addEventListener("keyup", capture);
		return () => { clearTimeout(timer); document.removeEventListener("pointerup", capture); body.removeEventListener("keyup", capture); };
	}, [ask, bodyRef, content, filePath, identity, clear, onActiveChange]);
	return <>
		{selection && ask ? createPortal(<ChatSelectionActions positioning="fixed" key={`${selection.reference.markdown?.start}:${selection.reference.markdown?.end}`} selection={selection} viewportRef={bodyRef} onInvalid={clear} commentRef={commentRef} onAdd={comment => {
			if (!ask({ ...selection.reference, comment })) throw new Error("chat.draft.fileAnnotationAddFailed");
			window.getSelection()?.removeAllRanges();
			clear();
		}} />, document.body) : null}
		{captureError ? <MarkdownSelectionError message={captureError} /> : null}
	</>;
}

function MarkdownSelectionError({ message }: { message: string }) {
	const translate = useChatDraftTranslation();
	return <p role="alert" className="sticky bottom-0 bg-background p-2 text-sm text-destructive">{translate(message)}</p>;
}
