import type { ChatExcerptSnapshot } from "../../../shared/chat-excerpt";
import { FileAnnotationPreview } from "./FileAnnotationPreview";
import type { ChatFileReference } from "../../../shared/chat-file-reference";
import { MessageSquareQuote, X } from "@/components/app-icons";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { Pressable } from "../ui/pressable";

export interface ChatAnnotationSummaryItem {
	snapshot?: ChatExcerptSnapshot;
	kind?: "chat" | "file";
	fileReference?: ChatFileReference;
	order?: number;
	text: string;
	comment?: string;
	conversationId?: string;
	id?: string;
	messageId?: string;
	revision?: number;
}

interface ChatAnnotationSummaryProps {
	annotations: readonly ChatAnnotationSummaryItem[];
	onSelect?: (annotation: ChatAnnotationSummaryItem) => void;
	onRemove?: (annotation: ChatAnnotationSummaryItem) => void;
	onRemoveAll?: () => void;
	onEditFileComment?: (reference: ChatFileReference, comment: string) => boolean;
	disabled?: boolean;
	className?: string;
}

/** Inline annotation cards in one horizontally scrollable, content-height row. */
export function ChatAnnotationSummary({
	annotations,
	onSelect,
	onRemove,
	onRemoveAll,
	onEditFileComment,
	disabled = false,
	className,
}: ChatAnnotationSummaryProps) {
	annotations = [...annotations].sort((a, b) => (a.order ?? 0) - (b.order ?? 0) || Number(Boolean(a.fileReference)) - Number(Boolean(b.fileReference)));
	const { t } = useTranslation();
	const removeRefs = useRef<(HTMLButtonElement | null)[]>([]);
	const pendingRemoval = useRef<{ annotation: ChatAnnotationSummaryItem; index: number } | null>(null);
	// Wait for the caller to remove the item before focusing the updated list.
	useLayoutEffect(() => {
		const pending = pendingRemoval.current;
		if (!pending || annotations.some((item) => (pending.annotation.id ? item.id === pending.annotation.id : item === pending.annotation))) return;
		pendingRemoval.current = null;
		removeRefs.current[Math.min(pending.index, annotations.length - 1)]?.focus({ preventScroll: true });
	}, [annotations]);
	if (annotations.length === 0) return null;
	return (
		<div
			data-excerpt-exclude=""
			className={cn("flex w-full min-w-0 max-w-full items-start gap-1.5", className)}
			// Composer padding focuses its editor on mousedown. Let annotation text
			// keep the browser default so dragging can start a native selection.
			onMouseDown={(event) => event.stopPropagation()}
			onClick={(event) => event.stopPropagation()}
		>
			<div
				role="region"
				data-chat-annotations=""
				aria-label={t("chat.annotationReferences")}
				tabIndex={0}
				className="flex min-w-0 flex-1 items-stretch gap-1.5 overflow-x-auto overflow-y-hidden p-0.5 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
			>
				{annotations.map((annotation, index) => (
					<div key={annotation.id ?? `${annotation.messageId ?? "annotation"}-${index}`} className="relative w-80 max-w-full min-w-0 shrink-0 rounded bg-interactive-hover">
						<div className={cn("px-2.5 py-1.5 text-xs", onRemove && "pr-7")}>
							{annotation.fileReference ? <><FileAnnotationPreview reference={annotation.fileReference} index={index + 1} />{annotation.fileReference.markdown && onEditFileComment ? <FileCommentEditor reference={annotation.fileReference} disabled={disabled} onSave={onEditFileComment} /> : null}</> :
								<ChatExcerptPreview annotation={annotation} index={index + 1} disabled={disabled} onNavigate={() => onSelect?.(annotation)} />}
						</div>
						{onRemove ? (
							<Button
								type="button"
								variant="quiet"
								size="icon-xs"
								ref={(node) => { removeRefs.current[index] = node; }}
								disabled={disabled}
								aria-label={t("chat.removeAnnotation", { count: index + 1 })}
								className="absolute right-1 top-1 before:hidden transition-none focus-visible:ring-1 focus-visible:ring-ring"
								onClick={() => {
									pendingRemoval.current = { annotation, index };
									onRemove(annotation);
								}}
							>
								<X aria-hidden="true" className="size-3" />
							</Button>
						) : null}
					</div>
				))}
			</div>
			{onRemoveAll ? (
				<Button
					type="button"
					variant="quiet"
					size="icon-xs"
					disabled={disabled}
					aria-label={t("chat.removeAllAnnotations")}
					className="mt-1 shrink-0 before:hidden transition-none focus-visible:ring-1 focus-visible:ring-ring"
					onClick={onRemoveAll}
				>
					<X aria-hidden="true" className="size-3" />
				</Button>
			) : null}
		</div>
	);
}

function ChatExcerptPreview({ annotation, index, disabled, onNavigate }: { annotation: ChatAnnotationSummaryItem; index: number; disabled: boolean; onNavigate: () => void }) {
	const { t } = useTranslation();
	const [expanded, setExpanded] = useState(false);
	const [overflow, setOverflow] = useState(false);
	const preview = useRef<HTMLPreElement>(null);
	const card = useRef<HTMLDivElement>(null);
	const pointerStart = useRef<{ x: number; y: number } | null>(null);
	const dragged = useRef(false);
	const previewId = useId();
	const text = annotation.snapshot?.badgeOnly ? "" : annotation.text;
	const shortened = Array.from(text.split("\n").slice(0, 6).join("\n")).slice(0, 600).join("");
	const clipped = shortened !== text;
	useLayoutEffect(() => {
		const element = preview.current;
		if (!element || expanded) return;
		const measure = () => setOverflow(element.scrollHeight > element.clientHeight);
		measure();
		const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
		observer?.observe(element);
		return () => observer?.disconnect();
	}, [text, expanded]);
	const navigate = () => {
		if (disabled || dragged.current) return;
		const selection = window.getSelection();
		if (selection && !selection.isCollapsed && selection.rangeCount && card.current && selection.getRangeAt(0).intersectsNode(card.current)) return;
		onNavigate();
	};
	return <div
		ref={card}
		className={disabled ? undefined : "cursor-pointer text-popover-foreground hover:text-foreground"}
		onPointerDownCapture={event => {
			pointerStart.current = { x: event.clientX, y: event.clientY };
			dragged.current = false;
		}}
		onPointerMoveCapture={event => {
			const start = pointerStart.current;
			if (start && Math.hypot(event.clientX - start.x, event.clientY - start.y) > 4) dragged.current = true;
		}}
		onPointerUpCapture={() => { pointerStart.current = null; }}
		onClick={event => {
			if (event.target instanceof Element && event.target.closest("button, a, input, textarea, select")) return;
			navigate();
		}}
	>
		<Pressable disabled={disabled} onClick={event => { if (event.detail === 0) dragged.current = false; navigate(); }} aria-label={annotation.text || t("chat.excerpt.flowchartAttached")}
			className="mb-1 flex w-full min-w-0 items-center gap-2 border-b border-border/60 pb-1.5 text-left text-popover-foreground hover:text-foreground">
			<span className="min-w-0 flex-1 font-semibold">{index}. {t("chat.excerpt.selectedText")}</span>
			{annotation.snapshot?.containsFlowchart ? <span className="shrink-0 rounded bg-background/60 px-1.5 py-0.5 font-mono text-[10px]">{t("chat.excerpt.flowchartAttached")}</span> : null}
		</Pressable>
		{text ? <pre ref={preview} id={previewId} className={cn("whitespace-pre-wrap break-words font-sans text-xs leading-5 select-text", !expanded && "line-clamp-6")}>{expanded ? text : shortened + (clipped ? "…" : "")}</pre> : null}
		{clipped || overflow ? <Button type="button" variant="link" disabled={disabled} className="mt-1 text-xs text-muted-foreground" aria-expanded={expanded} aria-controls={previewId} onClick={() => setExpanded(value => !value)}>{t(expanded ? "chat.fileAnnotationShowLess" : "chat.fileAnnotationShowMore")}</Button> : null}
		{annotation.comment ? <p className="mt-1.5 flex gap-1.5 whitespace-pre-wrap break-words text-xs font-medium leading-5 text-foreground select-text">
			<MessageSquareQuote aria-hidden="true" className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
			<span className="min-w-0">{annotation.comment}</span>
		</p> : null}
	</div>;
}

function FileCommentEditor({ reference, disabled, onSave }: { reference: ChatFileReference; disabled: boolean; onSave: (reference: ChatFileReference, comment: string) => boolean }) {
	const { t } = useTranslation();
	const [editing, setEditing] = useState(false);
	const [comment, setComment] = useState(reference.comment ?? "");
	if (!editing) return <Button type="button" variant="link" disabled={disabled} className="mt-1 text-xs" onClick={() => { setComment(reference.comment ?? ""); setEditing(true); }}>{t("chat.annotation.editComment")}</Button>;
	const save = () => { if (onSave(reference, comment.trim())) setEditing(false); };
	return <div className="mt-2">
		<textarea autoFocus value={comment} maxLength={1000} disabled={disabled} aria-label={t("chat.annotation.commentLabel")} className="w-full resize-y rounded border border-border bg-background p-1 text-xs" onChange={event => setComment(event.target.value)} onKeyDown={event => {
			event.stopPropagation();
			if (event.key === "Escape") { event.preventDefault(); setEditing(false); }
			if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); save(); }
		}} />
		<Button type="button" variant="link" disabled={disabled} onClick={save}>{t("chat.annotation.save")}</Button>
	</div>;
}
