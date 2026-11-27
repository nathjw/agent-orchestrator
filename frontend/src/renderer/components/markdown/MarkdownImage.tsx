import { mediaCrossOrigin } from "../../lib/file-media";
import { snapshotBlobUrl } from "../../hooks/useSessionWorkspaceFiles";
import { getApiBaseUrl } from "../../lib/api-client";
import { useContext, useState } from "react";
import { MarkdownFileContext } from "./markdown-file-context";
import { resolveMarkdownAssetPath, resolveArtifactImageSrc, resolveMarkdownImageSrc } from "../../lib/markdown-image-resolver";
import { baseUrlForHost } from "../../lib/host-clients";
import { useTranslation } from "react-i18next";
import { ChatImageDialog } from "../chat/ChatImage";
import { Pressable } from "../ui/pressable";

/**
 * react-markdown's `img` override: resolves a worktree-relative `src` via the
 * workspace blob route.
 *
 * A source that fails falls back to its alt text rather than a broken-image box.
 * The common case is not a typo: the renderer's CSP allows images only from
 * itself, `data:`, and the loopback daemon, so an `https://` image in a README
 * (a shields.io badge, a hosted screenshot) cannot load at all. Alt text is what
 * that reference actually has to offer here.
 */
export function MarkdownImage({ src, alt, interactive = true }: { src?: string; alt?: string; interactive?: boolean }) {
	const { t } = useTranslation();
	const [open, setOpen] = useState(false);
	const context = useContext(MarkdownFileContext);
	// The failed URL rather than a boolean: a version bump hands us a new URL for
	// the same reference, and that one deserves its own attempt.
	const [failedSrc, setFailedSrc] = useState<string | null>(null);
	const base = context?.hostId ? baseUrlForHost(context.hostId) : undefined;
	const resolvedSrc = context?.snapshotSource && src && !/^[a-z][a-z0-9+.-]*:/i.test(src) && !src.startsWith("//")
 ? (context.hostId && !base ? undefined : snapshotBlobUrl(base ?? getApiBaseUrl(),context.sessionId,resolveMarkdownAssetPath(src.startsWith("/") ? "" : context.filePath,src.replace(/^\/+/,"")),context.snapshotSource))
 : context?.artifactOrigin
		? resolveArtifactImageSrc(context.artifactOrigin, context.filePath, src)
		: context
		? context.hostId && !base ? undefined : resolveMarkdownImageSrc(context.sessionId, context.filePath, src, context.version, base)
		: src;
	if (!resolvedSrc || resolvedSrc === failedSrc) return <span className="text-muted-foreground">{alt ?? ""}</span>;
	const image = <img crossOrigin={mediaCrossOrigin(resolvedSrc)} src={resolvedSrc} alt={alt ?? ""} onError={() => setFailedSrc(resolvedSrc)} />;
	if (!interactive) return image;
	return <>
		<Pressable
			aria-label={alt ? t("chat.image.open", { name: alt }) : t("chat.image.openUnnamed")}
			className="inline-block max-w-full cursor-zoom-in align-middle focus-visible:outline-2 focus-visible:outline-ring"
			onClick={() => setOpen(true)}
		>
			{image}
		</Pressable>
		<ChatImageDialog open={open} onOpenChange={setOpen} url={resolvedSrc} label={alt ?? ""} />
	</>;
}
