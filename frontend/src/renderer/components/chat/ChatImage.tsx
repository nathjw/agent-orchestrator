import type { ResolvedResource } from "../../lib/artifact-reference";
/**
 * Images in agent prose.
 *
 * A bare `<img className="max-w-full">` rendered a screenshot as wide as the
 * conversation and as tall as the image itself, so one image could push the
 * reply off screen, and there was no way to see it larger. Images now read the
 * way attachments on a human message do: a height-capped preview that opens at
 * full size in a dialog.
 *
 * A paragraph made only of images (`![a](u1) ![b](u2)`, or one per line) is a
 * set, not prose, so it becomes a wrapping row of equal-height thumbnails.
 * Images mixed into a sentence stay in the sentence.
 */

import { mediaCrossOrigin } from "../../lib/file-media";
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode, type ComponentProps, type KeyboardEventHandler } from "react";
import type { ExtraProps } from "react-markdown";
import { useTranslation } from "react-i18next";
import { ChevronLeft, ChevronRight, Copy, Download, FileText, X } from "@/components/app-icons";
import { isMacPlatform } from "../../lib/platform";
import { cn } from "../../lib/utils";
import { useUiStore } from "../../stores/ui-store";
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from "../ui/context-menu";
import { Dialog, DialogClose, DialogContent, DialogTitle } from "../ui/dialog";
import { Button } from "../ui/button";
import { Pressable } from "../ui/pressable";
import { copyChatImage, saveChatImage } from "./chat-image-actions";
import { useChatImageSrc } from "./chat-image-source";
import { ATTACHMENT_TILE_CLASS } from "./messageAttachments";

/** Thumbnails in a gallery share one height so the row reads as a set. */
const InGallery = createContext(false);
/** An attachment on a message shares the tile height of every other attachment. */
const InAttachmentRow = createContext(false);
/** A linked image already has an action; a button inside a link is invalid. */
const InLink = createContext(false);

type ArtifactImageActions = { resource?: ResolvedResource; onOpenArtifact?: () => void };
type ViewerImage = { url: string; label: string } & ArtifactImageActions;
type ImageViewer = {
	register: (element: HTMLButtonElement, image: ViewerImage) => () => void;
	open: (element: HTMLButtonElement) => void;
};
const ImageViewerContext = createContext<ImageViewer | null>(null);

/** One gallery per thin-client transcript; other chats and composer drafts stay separate. */
export function ChatImageViewerScope({ children }: { children: ReactNode }) {
	return <ChatImageViewerProvider>{children}</ChatImageViewerProvider>;
}

function ChatImageViewerProvider({ children }: { children: ReactNode }) {
	const images = useRef(new Map<HTMLButtonElement, ViewerImage>());
	const opener = useRef<HTMLButtonElement | null>(null);
	const [selection, setSelection] = useState<{ images: ViewerImage[]; index: number } | null>(null);
	const [viewer] = useState<ImageViewer>(() => ({
		register(element, image) {
			images.current.set(element, image);
			return () => { images.current.delete(element); };
		},
		open(element) {
			// React effect order can differ after inserting older history. Read DOM
			// order at open, then keep a stable set while the conversation streams.
			const entries = [...images.current.entries()].filter(([node]) => node.isConnected);
			entries.sort(([a], [b]) => a === b ? 0 : a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1);
			const index = entries.findIndex(([node]) => node === element);
			if (index < 0) return;
			opener.current = element;
			setSelection({ images: entries.map(([, image]) => image), index });
		},
	}));
	const current = selection?.images[selection.index];
	return <ImageViewerContext.Provider value={viewer}>
		{children}
		<ChatImageDialog
			open={Boolean(current)} onOpenChange={(open) => { if (!open) setSelection(null); }}
			url={current?.url ?? ""} label={current?.label ?? ""} resource={current?.resource} onOpenArtifact={current?.onOpenArtifact}
			gallery={selection ? {
				index: selection.index, count: selection.images.length,
				onNavigate: (offset) => setSelection((value) => value ? { ...value, index: Math.max(0, Math.min(value.images.length - 1, value.index + offset)) } : null),
			} : undefined}
			onRestoreFocus={() => { if (opener.current?.isConnected) opener.current.focus({ preventScroll: true }); }}
		/>
	</ImageViewerContext.Provider>;
}

/**
 * True when a paragraph holds two or more images and nothing else but the
 * whitespace and line breaks between them.
 */
export function isImageOnlyParagraph(node: ExtraProps["node"]): boolean {
	if (!node) return false;
	let images = 0;
	for (const child of node.children) {
		if (child.type === "element" && child.tagName === "img") images++;
		else if (child.type === "element" && child.tagName === "br") continue;
		else if (!(child.type === "text" && child.value.trim() === "")) return false;
	}
	return images >= 2;
}

export function ChatImageGallery({ children }: { children: ReactNode }) {
	const { t } = useTranslation();
	return (
		<div role="group" aria-label={t("chat.image.gallery")} className="my-2 flex flex-wrap gap-2 first:mt-0 last:mb-0">
			<InGallery.Provider value={true}>{children}</InGallery.Provider>
		</div>
	);
}

/** A message's attached images: each is a tile the same height as any other attachment. */
export function ChatImageAttachmentRow({ children }: { children: ReactNode }) {
	return <InAttachmentRow.Provider value={true}>{children}</InAttachmentRow.Provider>;
}

export function ChatImageLinkScope({ children }: { children: ReactNode }) {
	return <InLink.Provider value={true}>{children}</InLink.Provider>;
}

/** Right-click actions for an image: copy it to the clipboard or save it to disk. */
function ChatImageMenu({ url, label, resource, onOpenArtifact, children }: { url: string; label: string; children: ReactNode } & ArtifactImageActions) {
	const { t } = useTranslation();
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	const run = (action: () => Promise<unknown>, success: string | null, failure: string) => {
		void action().then(
			(done) => {
				if (success && done !== false) showGlobalToast(success);
			},
			(error: unknown) => showGlobalToast(failure, error instanceof Error ? error.message : undefined, "error"),
		);
	};
	return (
		<ContextMenu>
			<ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
			<ContextMenuContent className="min-w-40">
				{onOpenArtifact && <ContextMenuItem onSelect={onOpenArtifact}><FileText aria-hidden="true" />{t("chat.artifact.openInPanel")}</ContextMenuItem>}
				<ContextMenuItem onSelect={() => run(() => copyChatImage(url), null, t("chat.image.copyFailed"))}>
					<Copy aria-hidden="true" />
					{t("chat.image.copy")}
				</ContextMenuItem>
				<ContextMenuItem onSelect={() => run(() => saveChatImage(url, label, resource), null, t("chat.image.saveFailed"))}>
					<Download aria-hidden="true" />
					{t("chat.image.save")}
				</ContextMenuItem>
			</ContextMenuContent>
		</ContextMenu>
	);
}

/** A custom thumbnail that participates in the surrounding transcript gallery. */
export function ChatImageButton({ url, label, resource, onOpenArtifact, children, ...props }: {
	url: string; label: string;
} & ArtifactImageActions & Omit<ComponentProps<typeof Pressable>, "ref" | "onClick" | "resource">) {
	const viewer = useContext(ImageViewerContext);
	const trigger = useRef<HTMLButtonElement>(null);
	const [open, setOpen] = useState(false);
	useEffect(() => {
		if (viewer && trigger.current) return viewer.register(trigger.current, { url, label, resource, onOpenArtifact });
		return undefined;
	}, [viewer, url, label, resource, onOpenArtifact]);
	return <>
		<ChatImageMenu url={url} label={label} resource={resource} onOpenArtifact={onOpenArtifact}>
			<Pressable {...props} ref={trigger} onClick={() => viewer && trigger.current ? viewer.open(trigger.current) : setOpen(true)}>{children}</Pressable>
		</ChatImageMenu>
		<ChatImageDialog open={open} onOpenChange={setOpen} url={url} label={label} resource={resource} onOpenArtifact={onOpenArtifact}
			onRestoreFocus={() => trigger.current?.focus({ preventScroll: true })} />
	</>;
}

/**
 * react-markdown's `img` override for chat.
 *
 * A source that fails falls back to its alt text rather than a broken-image box,
 * matching `MarkdownImage` in the file viewer.
 */
export function ChatImage({ src, alt, inline, resource, onOpenArtifact, onError: onLoadError }: {
	src?: string | Blob;
	alt?: string;
	/** A chip sized for a line of prose. */
	inline?: boolean;
	/** Told when `src` fails, so the caller can offer another source in its place. */
	onError?: () => void;
} & ArtifactImageActions) {
	const { t } = useTranslation();
	const inGallery = useContext(InGallery);
	const inAttachmentRow = useContext(InAttachmentRow);
	const inLink = useContext(InLink);
	// The failed URL rather than a boolean: a new URL deserves its own attempt.
	const [failedSrc, setFailedSrc] = useState<string | null>(null);
	const rawUrl = typeof src === "string" ? src : undefined;
	const url = useChatImageSrc(rawUrl);
	const label = alt ?? "";

	if (!url || url === failedSrc)
		return (
			<span
				className={cn(
					"text-muted-foreground",
					inGallery && "inline-flex h-40 items-center rounded-md border border-border px-3",
					inAttachmentRow && ATTACHMENT_TILE_CLASS,
				)}
			>
				{label || rawUrl}
			</span>
		);

	// Batched with the caller's own update: a replacement source draws without
	// the alt text showing in between.
	const onError = () => {
		setFailedSrc(url);
		onLoadError?.();
	};

	if (inLink) {
		return (
			<img
				crossOrigin={mediaCrossOrigin(url)}
				src={url}
				alt={label}
				loading="lazy"
				onError={onError}
				className="inline-block h-auto max-h-80 max-w-full rounded-md object-contain align-middle"
			/>
		);
	}

	return (
		<ChatImageButton
			url={url} label={label} resource={resource} onOpenArtifact={onOpenArtifact}
			aria-label={label ? t("chat.image.open", { name: label }) : t("chat.image.openUnnamed")}
			className={cn(
				"max-w-full cursor-zoom-in overflow-hidden rounded-md transition-opacity duration-150 hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring motion-reduce:transition-none",
				// A tile's edge is on the image, so its border counts inside the 64px.
				!inAttachmentRow && "border border-border bg-background",
				inline
					? "mx-0.5 inline-flex items-center gap-1 py-0.5 pl-0.5 pr-1.5 align-middle text-[0.9em] leading-none"
					: "inline-block align-top",
			)}
		>
			{inline ? (
				<>
					<img crossOrigin={mediaCrossOrigin(url)} src={url} alt="" onError={onError} className="size-4 shrink-0 rounded-sm object-cover" />
					<span>{label}</span>
				</>
			) : (
			<img
				crossOrigin={mediaCrossOrigin(url)}
				src={url}
				alt={label}
				loading="lazy"
				onError={onError}
				className={cn(
					// Never `object-cover`: a wide screenshot in a narrow conversation
					// column is clamped by `max-w-full` to less than its aspect-ratio
					// width, and cropping there cuts the edges off the before/after pair
					// this layout exists for.
					"block max-w-full object-contain",
					// One height makes the row read as a set. The width floor is for the
					// decode: a lazy image has no width until it lands, so without it the
					// row wraps against zero-width boxes and reflows image by image.
					// A tile is the exception: it is a thumbnail that opens full size, so an
					// image fills between one square and two rather than letterboxing.
					inAttachmentRow
						? "h-16 w-auto min-w-16 max-w-32 rounded-md border border-border bg-background object-cover"
						: inGallery
							? "h-40 w-auto min-w-24"
							: "h-auto max-h-80",
				)}
			/>
			)}
		</ChatImageButton>
	);
}

export function ChatImageDialog({ open, onOpenChange, url, label, resource, onOpenArtifact, gallery, onRestoreFocus, children, onKeyDown, toolbarActions }: {
	open: boolean; onOpenChange: (open: boolean) => void; url: string; label: string;
	gallery?: { index: number; count: number; onNavigate: (offset: number) => void };
	onRestoreFocus?: () => void;
	/** Optional artifact media renderer, retaining its zoom and pan controls. */
	children?: ReactNode;
	onKeyDown?: KeyboardEventHandler<HTMLDivElement>;
	/** Additional actions supplied by an artifact viewer. */
	toolbarActions?: ReactNode;
} & ArtifactImageActions) {
	const { t } = useTranslation();
	const content = useRef<HTMLDivElement>(null);
	const navigate = (offset: number) => {
		// A navigation button can become disabled at either end. Keep focus
		// on the viewer so subsequent arrows and Escape still reach it.
		content.current?.focus({ preventScroll: true });
		gallery?.onNavigate(offset);
	};
	const [failedSrc, setFailedSrc] = useState<string | null>(null);
	const restoreFocus = useCallback((event: Event) => {
		if (!onRestoreFocus) return;
		event.preventDefault();
		onRestoreFocus();
	}, [onRestoreFocus]);
	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent
				ref={content}
				onOpenAutoFocus={(event) => { event.preventDefault(); content.current?.focus({ preventScroll: true }); }}
				aria-describedby={undefined}
				className="z-overlay h-svh w-screen max-w-none gap-0 overflow-hidden rounded-none border-0 bg-background p-0 sm:rounded-none"
				showCloseButton={false}
				onCloseAutoFocus={restoreFocus}
				onEscapeKeyDown={(event) => event.stopPropagation()}
				onKeyDown={(event) => {
					onKeyDown?.(event);
					if (!gallery || event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
					if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
					event.preventDefault();
					event.stopPropagation();
					navigate(event.key === "ArrowLeft" ? -1 : 1);
				}}
			>
				<div className={cn("flex min-h-9 shrink-0 items-center gap-2 border-b border-border px-2", isMacPlatform() && "min-h-traffic-light-clearance pl-(--size-titlebar-cluster-left) [html:has(.native-fullscreen)_&]:min-h-9 [html:has(.native-fullscreen)_&]:pl-2")}>
					<DialogTitle className="min-w-0 flex-1 truncate text-sm">{label || t("chat.image.untitled")}</DialogTitle>
					{gallery && gallery.count > 1 ? <>
						<span aria-live="polite" aria-atomic="true" className="text-xs tabular-nums text-muted-foreground">{gallery.index + 1} / {gallery.count}</span>
						<Button variant="ghost" size="icon-sm" aria-label={t("pr.description.previousImage")} disabled={gallery.index === 0} onClick={() => navigate(-1)}><ChevronLeft aria-hidden="true" className="size-icon-sm" /></Button>
						<Button variant="ghost" size="icon-sm" aria-label={t("pr.description.nextImage")} disabled={gallery.index === gallery.count - 1} onClick={() => navigate(1)}><ChevronRight aria-hidden="true" className="size-icon-sm" /></Button>
					</> : null}
					{toolbarActions}
					{onOpenArtifact && <Button variant="ghost" size="icon-sm" aria-label={t("chat.artifact.openInPanel")} onClick={() => { onOpenChange(false); onOpenArtifact(); }}><FileText aria-hidden="true" className="size-icon-sm" /></Button>}
					<DialogClose asChild><Button variant="ghost" size="icon-sm" aria-label={t("common.close")}><X aria-hidden="true" className="size-icon-sm" /></Button></DialogClose>
				</div>
				<ChatImageMenu url={url} label={label} resource={resource} onOpenArtifact={onOpenArtifact}>
					<div className="flex min-h-0 flex-1 items-center justify-center p-2">
						{children ?? (failedSrc === url ? <p role="status" className="text-sm text-muted-foreground">{t("files.imagePreviewFailed")}</p> : <img key={url} crossOrigin={mediaCrossOrigin(url)} src={url} alt={label} onError={() => setFailedSrc(url)} className="size-full min-h-0 min-w-0 object-contain" />)}
					</div>
				</ChatImageMenu>
			</DialogContent>
		</Dialog>
	);
}
