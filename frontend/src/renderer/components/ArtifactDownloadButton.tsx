import { useTranslation } from "react-i18next";
import { Download, Loader2 } from "./app-icons";
import { useArtifactDownload, type ArtifactDownloadTarget } from "../hooks/useArtifactDownload";
import { Button } from "./ui/button";

export function ArtifactDownloadButton({ name, ...target }: ArtifactDownloadTarget & { name: string }) {
	const { t } = useTranslation();
	const download = useArtifactDownload(target);
	if (!download.available) return null;
	const label = t(download.pending ? "artifacts.downloading" : "artifacts.download");
	return <span className="relative inline-flex shrink-0">
		<Button aria-label={`${label}: ${name}`} title={label} disabled={download.pending} onClick={() => void download.download()} size="icon-sm" variant="quiet">
			{download.pending ? <Loader2 aria-hidden="true" className="size-icon-sm animate-spin" /> : <Download aria-hidden="true" className="size-icon-sm" />}
		</Button>
		{download.saved && <span className="sr-only" role="status">{t("artifacts.downloaded")}</span>}
		{download.error && <span role="alert" className="absolute right-0 top-full z-50 w-64 rounded-md bg-popover p-2 text-caption text-destructive shadow-md">{download.error}</span>}
	</span>;
}
