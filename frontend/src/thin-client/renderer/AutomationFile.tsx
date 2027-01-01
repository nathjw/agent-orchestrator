import { useState } from "react";
import { changedSelection, pinLabel, readablePin, type FilePin } from "../../../../packages/product-ui/src/schedule-file";
import { FileText, ChevronRight } from "../../renderer/components/app-icons";
import { isHtmlArtifact } from "../../shared/html-artifact";
import { ArtifactFileView } from "../../renderer/components/ArtifactFileView";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { Pressable } from "../../renderer/components/ui/pressable";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { useArtifactReference } from "../../renderer/lib/use-artifact-reference";
import { cn } from "../../renderer/lib/utils";
import { useCheckpointPreview } from "./automation-queries";
import { rowClass } from "./AutomationShared";

type Props = { host: RemoteHost; project: string; pin: FilePin };
type Current = { automationId: string; generation: number };

function CurrentFile({ host, pin, automationId, generation }: Omit<Props, "project"> & Current) {
	const preview = useCheckpointPreview(host, automationId, generation, pin);
	if (preview.isFetching) return <p role="status">Checking saved version…</p>;
	if (preview.isError || !preview.data) return <p className="p-5">{changedSelection} <Button variant="quiet"
		onClick={() => void preview.refetch()}>Try again</Button></p>;
	return <pre className="h-full overflow-auto p-5 text-sm select-text whitespace-pre-wrap [overflow-wrap:anywhere]">{preview.data}</pre>;
}

function HistoricalFile({ host, project, pin }: Props) {
	const { resolution, contentUrl, retry } = useArtifactReference({
		kind: "artifact", hostId: host.hostId, projectId: project || undefined, sessionId: pin.sessionId,
		artifactId: pin.artifactId, path: pin.name, savedVersion: pin.version, savedFingerprint: pin.sha256,
	});
	if (resolution.status === "loading") return <p role="status">Checking saved version…</p>;
	if (resolution.status !== "resolved" || !contentUrl) return <p className="p-5">Saved version unavailable. No other version was substituted.
		<Button variant="quiet" onClick={retry}>Try again</Button></p>;
	// A stable artifact ID follows renames. Never hand pinned text to the live page viewer.
	if (isHtmlArtifact(resolution.resource)) return <p className="p-5">This file was renamed to HTML. The live page cannot be used as a saved version.</p>;
	return <ArtifactFileView readOnly disableFeedback artifactName={pin.name} path={resolution.resource.path}
		hostId={host.hostId} sessionId={pin.sessionId} rawUrl={contentUrl} />;
}

export function AutomationFile({ host, project, pin, current }: Props & { current?: Current }) {
	const [open, select] = useState<FilePin>();
	if (!readablePin(pin)) return <p>Saved file version unavailable.</p>;
	return <Dialog open={!!open} onOpenChange={value => select(value ? pin : undefined)}>
		<DialogTrigger asChild>
			<Pressable className={rowClass} disabled={host.status !== "connected"}>
				<FileText className="size-4 shrink-0" /><span className="min-w-0 flex-1">{pinLabel(pin)}</span><ChevronRight className="size-4" />
			</Pressable>
		</DialogTrigger>
		{open && <DialogContent className={cn(settingsDialogContentClass, "h-[75vh] w-[min(48rem,95vw)]")} showCloseButton={false}>
			<DialogTitle className={cn(settingsDialogHeaderClass, "break-all")}>{open.name}</DialogTitle>
			<DialogDescription className="px-5 py-2">Read only · {host.label} · Run {open.runId} · v{open.version}</DialogDescription>
			<div className="min-h-0 flex-1">
				{host.status !== "connected" ? <p>Reconnect to the original host to view this file.</p>
					: current ? <CurrentFile {...current} host={host} pin={open} />
					: <HistoricalFile host={host} project={project} pin={open} />}
			</div>
			<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
		</DialogContent>}
	</Dialog>;
}
