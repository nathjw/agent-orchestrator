import { createPortal } from "react-dom";
import { CircleAlert, CircleCheck, CircleX, Download as DownloadIcon, X } from "lucide-react";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import type { NativePort } from "./bridge";
import { HostError, type PairedClient } from "./client";
import { BusyIcon } from "./BusyIcon";
import { useWindow } from "./window";

declare global {
	interface Window { aoDownloads?: NativePort }
}

// A caller may specify a historical version. Otherwise pin the newest row
// only if it still matches the file the person tapped. Never pass a URL.
export type DownloadSource = Readonly<{
	kind: "artifact"; handle: string; projectId: string; sessionId: string; createdAt: string;
	artifactId: string; path: string; fingerprint: string; size: number; version?: number;
}>;

export function canDownload(source: DownloadSource) {
	return !!(source.handle && source.sessionId && source.createdAt && source.artifactId && source.path) &&
		/^[a-f0-9]{64}$/.test(source.fingerprint) && Number.isSafeInteger(source.size) && source.size >= 0 &&
		(source.version === undefined || Number.isSafeInteger(source.version) && source.version > 0);
}

type Notice = {
	source: DownloadSource; state: "saving" | "saved" | "error" | "interrupted" | "offline" | "stale" | "denied";
	progress?: number; name?: string;
};
// A modal makes the rest of the document inert. Keep status and Retry
// in its top layer while DocumentsUI retires the foreground connection.
export const DownloadDialog = createContext<((dialog: HTMLDialogElement | null) => void) | undefined>(undefined);
const Downloads = createContext<((source: DownloadSource) => void) | undefined>(undefined);
let sequence = 0;

export function Download({ source, label }: { source: DownloadSource; label?: string }) {
	const start = useContext(Downloads);
	return <button type="button" className="ghost download" aria-label={label ?? "Download " + source.path}
		disabled={!start || !canDownload(source)} onClick={() => start?.(source)}><DownloadIcon aria-hidden /></button>;
}

// Lives at pairing scope. A foreground client is needed to start, but its
// signal retires when DocumentsUI opens and must not own the accepted save.
export function DownloadProvider({ client, children }: { client?: PairedClient; children: ReactNode }) {
	const [notice, show] = useState<Notice>();
	const [dialog, target] = useState<HTMLDialogElement | null>(null);
	const active = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		if (notice?.state !== "saved") return;
		const timer = setTimeout(() => show(undefined), 3500);
		return () => clearTimeout(timer);
	}, [notice]);

	async function start(source: DownloadSource) {
		if (active.current) return;
		const port = window.aoDownloads;
		if (!client || client.scope.handle !== source.handle || !port) return show({ source, state: "offline" });
		const job = active.current = new AbortController();
		const id = String(++sequence);
		const { handle } = source;
		function finish(result?: Notice) {
			if (active.current !== job) return;
			active.current = undefined;
			port!.onmessage = null;
			show(result);
		}
		job.signal.addEventListener("abort", () => {
			finish();
			try { port.postMessage(JSON.stringify({ v: 1, id, handle, op: "cancel" })); } catch { /* detached */ }
		});
		show({ source, state: "saving" });
		try {
			if (source.version === undefined) {
				const { path, sessionId } = source;
				const { body } = await client.read("listSessionArtifactVersions", { path, sessionId }, job.signal);
				if (job.signal.aborted) return;
				const latest = body.versions?.[0];
				if (body.path !== path || !latest || latest.fileFingerprint !== source.fingerprint ||
					latest.size !== source.size || !Number.isSafeInteger(latest.version) || latest.version < 1)
					return finish({ source, state: "stale" });
				source = { ...source, version: latest.version };
			}
			port.onmessage = ({ data }) => {
				if (active.current !== job || typeof data !== "string" || data.length > 2048) return;
				let reply;
				try { reply = JSON.parse(data); } catch { return; }
				if (reply?.v !== 1 || reply.id !== id || reply.handle !== handle) return;
				if (reply.status === "SAVED" && typeof reply.name !== "string" ||
					reply.status === "SAVING" && (!Number.isInteger(reply.progress) || reply.progress < 0 || reply.progress > 100)) return;
				switch (reply.status) {
					case "SAVING": return show({ source, state: "saving", progress: reply.progress });
					case "SAVED": return finish({ source, state: "saved", name: reply.name });
					case "CANCELLED": return finish();
					case "DENIED": return finish({ source, state: "denied" });
					case "STALE": return finish({ source, state: "stale" });
					case "OFFLINE": return finish({ source, state: "offline" });
					case "ERROR": return finish({ source, state: "error" });
					default: return finish({ source, state: "interrupted" });
				}
			};
			const { handle: _, ...pin } = source;
			port.postMessage(JSON.stringify({ v: 1, id, ...client.scope, op: "save", source: pin }));
		} catch (error) {
			const stale = error instanceof HostError && (error.status === 404 || error.failure === "STALE");
			finish({ source, state: stale ? "stale" : "offline" });
		}
	}

	return <Downloads.Provider value={client ? start : undefined}>
		<DownloadDialog.Provider value={target}>{children}</DownloadDialog.Provider>
		{notice && <DownloadNotice dialog={dialog} notice={notice} retry={client ? () => start(notice.source) : undefined}
			close={() => { active.current?.abort(); show(undefined); }} />}
	</Downloads.Provider>;
}

function DownloadNotice({ notice, retry, close, dialog }: { dialog: HTMLDialogElement | null; notice: Notice; retry?: () => void; close: () => void }) {
	const { safe } = useWindow();
	const { source, state, progress } = notice;
	const saving = state === "saving";
	const retryable = state === "error" || state === "offline" || state === "interrupted";
	const name = state === "saved" ? notice.name : source.path.split("/").at(-1);
	const layer = <div className="download-layer" style={safe}>
		<div className={"download-notice " + state}>
			{retryable ? <button className="ghost dismiss-error" onClick={close} aria-label="Dismiss download error">
				<CircleX aria-hidden />
			</button> : saving ? <BusyIcon /> : state === "saved" ? <CircleCheck aria-hidden /> : <CircleAlert aria-hidden />}
			<div role="status" aria-atomic="true">
				<span className="download-label">
					{saving ? "Saving " : state === "saved" ? "Saved " : state === "stale" ? "Version unavailable · " : "Couldn’t save "}
					<bdi>{name || "file"}</bdi>{saving && "…"}
				</span>
				{state === "error" && <small>Choose another location.</small>}
				{state === "interrupted" && <small>Transfer interrupted. Try again.</small>}
				{state === "offline" && <small>Check the host connection.</small>}
				{state === "denied" && <small>Access denied. Check the pairing.</small>}
				{state === "stale" && <small>Select the file again.</small>}
				{saving && progress !== undefined && <progress aria-label="Save progress" value={progress} max={100} />}
			</div>
			{retryable ? <button className="ghost" disabled={!retry} onClick={retry}>Retry</button> :
				<button className="ghost" aria-label={saving ? "Cancel download of " + name : "Dismiss download status"}
					onClick={close}><X aria-hidden /></button>}
		</div>
	</div>;
	return dialog ? createPortal(layer, dialog) : layer;
}
