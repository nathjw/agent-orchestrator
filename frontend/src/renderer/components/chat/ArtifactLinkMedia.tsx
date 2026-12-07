import { FileText } from "@/components/app-icons";
import { useTranslation } from "react-i18next";
import { presentationIdentity } from "../../lib/artifact-presentation";
import { useState, type ReactNode } from "react";
import { Dialog, DialogContent, DialogTitle, DialogTrigger } from "../ui/dialog";
import type { ResolvedResource } from "../../lib/artifact-reference";
import { ChatImageButton } from "./ChatImage";
import { RemoteRenderFrame } from "../../../thin-client/renderer/RemoteRenderFrame";
import { ArtifactThumbnail } from "../ArtifactThumbnail";
import type { SessionArtifact } from "../../types/workspace";

/** Preserve the authored label as text; all generated controls are outside excerpt/copy projection. */
export function ArtifactLinkMedia({ resource, artifact, contentUrl, label, children, standalone, onOpen, compact = false, previewHeight }: {
	resource: ResolvedResource; artifact?: SessionArtifact; contentUrl: string; label: string; children: ReactNode;
	standalone: boolean; onOpen?: () => void; compact?: boolean; previewHeight?: number;
}) {
	const { t } = useTranslation();
	const [preview, setPreview] = useState(false);
	const [failed, setFailed] = useState<string>();
	const frame = <RemoteRenderFrame key={presentationIdentity(resource)} hostId={resource.hostId} sessionId={resource.sessionId}
		resource={{ artifactPath: resource.path, ...(resource.version.kind === "saved" ? { savedVersion: resource.version.number } : {}) }}
		height={previewHeight} title={label} onOpenArtifact={onOpen} availabilityUrl={contentUrl} />;
	if (resource.mediaType === "html") return <>
		{children}
		{standalone ? <div className="w-full basis-full" data-excerpt-exclude="" data-chat-find-exclude="">{frame}</div> : <>
			<Dialog open={preview} onOpenChange={setPreview}>
				<DialogTrigger asChild><button type="button" data-excerpt-exclude="" data-chat-find-exclude="" className="ml-1 rounded border px-1 text-xs" aria-label={`${t("files.preview")}: ${label}`}>{t("files.preview")}</button></DialogTrigger>
				<DialogContent className="z-overlay w-[min(64rem,90vw)] max-w-none" aria-describedby={undefined}>
					<DialogTitle>{label}</DialogTitle>{frame}
				</DialogContent>
			</Dialog>
		</>}
	</>;
	if (standalone && (resource.mediaType === "video" || resource.mediaType === "audio")) return <span className="inline-flex max-w-full flex-col gap-1 rounded border p-2">{children}{resource.mediaType === "video" ? <video src={contentUrl} controls preload="metadata" className="max-h-60 max-w-full" /> : <audio src={contentUrl} controls preload="none" />}</span>;
	if (resource.mediaType !== "image") return ["markdown", "pdf"].includes(resource.mediaType) ? <span className="inline-flex items-center gap-1 rounded border px-1 align-middle"><FileText aria-hidden="true" data-excerpt-exclude="" className="size-3" />{children}</span> : <>{children}</>;
	return <span className={standalone ? "inline-flex max-w-full flex-col gap-1 align-top" : "inline-flex items-center gap-1 align-middle"}>
		{failed === contentUrl ? <span className="text-xs text-muted-foreground" data-excerpt-exclude="">{t("files.imagePreviewFailed")} <button type="button" onClick={() => setFailed(undefined)}>{t("chat.controller.retry")}</button></span> :
		<ChatImageButton url={contentUrl} resource={resource} label={label} onOpenArtifact={onOpen}
			data-excerpt-exclude="" data-chat-find-exclude="" aria-label={t("chat.image.open", { name: label })}
			className={standalone ? compact ? "relative block h-24 w-40 max-w-full overflow-hidden rounded-md border" : "relative block h-40 w-60 max-w-full overflow-hidden rounded-md border" : "relative inline-block size-7 shrink-0 overflow-hidden rounded border"}>
			{artifact ? <ArtifactThumbnail imageFit="contain" onError={() => setFailed(contentUrl)} row={{ ...artifact, rawUrl: contentUrl, updatedAt: resource.version.kind === "saved" ? resource.version.fingerprint || String(resource.version.number) : artifact.updatedAt, sessionId: resource.sessionId, sessionTitle: "" }} /> : <img src={contentUrl} alt="" loading="lazy" className="size-full object-contain" onError={() => setFailed(contentUrl)} />}
		</ChatImageButton>}
		{children}
	</span>;
}
