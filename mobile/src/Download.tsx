import { short, type ChangeSource } from "./changeModel";
import { createPortal } from "react-dom";
import { CircleAlert, CircleCheck, CircleX, Download as DownloadIcon, X } from "lucide-react";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import type { NativePort } from "./bridge";
import { HostError, type PairedClient, type PromptAttachment, type QueueDownload } from "./client";
import { BusyIcon } from "./BusyIcon";
import { useWindow } from "./window";

declare global {
	interface Window { aoDownloads?: NativePort }
}

export function sizeLabel(bytes: number) {
	return bytes < 1024 ? bytes + " B" : bytes < 1048576 ? (bytes / 1024).toFixed(1) + " KiB" :
		(bytes / 1048576).toFixed(1) + " MiB";
}

// A caller may specify a historical version. Otherwise pin the newest row
// only if it still matches the file the person tapped. Never pass a URL.
export type Original = Readonly<{
	kind: "artifact"; handle: string; projectId: string; sessionId: string; createdAt: string;
	artifactId: string; path: string; fingerprint: string; size: number; version?: number;
}> | Readonly<{ kind: "queue"; handle: string } & QueueDownload> |
	Readonly<{ kind: "prompt"; handle: string } & PromptAttachment>;

export type DownloadSource = Original | Readonly<{
	kind: "archive"; handle: string; original: Original; archive: string; entry?: string; name: string; bytes: number;
}>;

type Source = DownloadSource | ChangeSource;

function filename(source: Source) {
	if (source.kind === "change") return source.originalPath;
	return source.kind === "artifact" ? source.path : source.name;
}

export function canDownload(source: DownloadSource): boolean {
	if (source.kind === "archive") return !!(source.archive && source.name && source.handle === source.original.handle) &&
		(source.entry === undefined || !!source.entry) && Number.isSafeInteger(source.bytes) && source.bytes >= 0 &&
		canDownload(source.original);
	if (source.kind !== "artifact") {
		const key = source.kind === "prompt" ? source.identity : source.attachmentId;
		if (!source.handle || typeof source.mimeType !== "string" || !source.name || source.name === "." || source.name === ".." ||
			/[\\/\p{Cc}]/u.test(source.name) || !Number.isSafeInteger(source.bytes) || source.bytes < 1 ||
			source.bytes > 50 * 1048576 || !/^attachment-[a-f0-9]{64}([.][A-Za-z0-9_-]+)+$/.test(key)) return false;
		return source.kind === "prompt" ? !!source.sessionId && /^[a-f0-9]{64}$/.test(source.token) &&
			Number.isSafeInteger(source.sequence) && source.sequence > 0 :
			!!(source.projectId && source.itemId && source.createdAt) && Number.isSafeInteger(source.revision) && source.revision > 0;
	}
	return !!(source.handle && source.sessionId && source.createdAt && source.artifactId && source.path) &&
		/^[a-f0-9]{64}$/.test(source.fingerprint) && Number.isSafeInteger(source.size) && source.size >= 0 &&
		(source.version === undefined || Number.isSafeInteger(source.version) && source.version > 0);
}

type Notice = {
	source: Source; state: "saving" | "saved" | "error" | "interrupted" | "offline" | "stale" | "denied" | "update" | "damaged";
	progress?: number; name?: string;
};
// A modal makes the rest of the document inert. Keep status and Retry
// in its top layer while DocumentsUI retires the foreground connection.
export const DownloadDialog = createContext<((dialog: HTMLDialogElement | null) => void) | undefined>(undefined);
export const Downloads = createContext<((source: Source, stale?: () => void, damaged?: () => void) => void) | undefined>(undefined);
export const Saving = createContext<Source | undefined>(undefined);
let sequence = 0;

export function Download({ source, label: customLabel, display = "icon", close, stale, damaged }: {
	source: DownloadSource; label?: string; display?: "icon" | "row" | "version" | "fallback"; close?: () => void; stale?: () => void; damaged?: () => void;
}) {
	const start = useContext(Downloads);
	const member = source.kind === "archive" && source.entry;
	const action = source.kind === "archive" ? member ? "Download file" : "Download ZIP" : "Download";
	const label = source.kind === "archive" ? action + " · " + source.name :
		display === "version" && source.kind === "artifact" ? "Download version " + source.version :
		display === "icon" || source.kind === "prompt" ? "Download " + filename(source) : "Download";
	return <button type="button" className={"ghost " + (display === "icon" ? "download" : "download-" + display)}
		aria-label={customLabel ?? label} disabled={!start || !canDownload(source)} onClick={() => { close?.(); start?.(source, stale, damaged); }}>
		<DownloadIcon aria-hidden />
		{(display === "row" || display === "fallback") && action}
		{display === "row" && <small>{member ? <bdi>{source.name}</bdi> :
			sizeLabel(source.kind === "artifact" ? source.size : source.bytes)}</small>}
	</button>;
}

// Lives at pairing scope. A foreground client is needed to start, but its
// signal retires when DocumentsUI opens and must not own the accepted save.
export function DownloadProvider({ client, children }: { client?: PairedClient; children: ReactNode }) {
	const [notice, show] = useState<Notice>();
	const [dialog, target] = useState<HTMLDialogElement | null>(null);
	const refresh = useRef<(() => void) | undefined>(undefined);
	const active = useRef<AbortController | undefined>(undefined);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		if (notice?.state !== "saved") return;
		const timer = setTimeout(() => show(undefined), 3500);
		return () => clearTimeout(timer);
	}, [notice]);

	async function start(source: Source, onStale?: () => void, damaged?: () => void) {
		if (active.current) return;
		refresh.current = onStale;
		const port = window.aoDownloads;
		if (!client || client.signal.aborted || client.scope.handle !== source.handle || !port) return show({ source, state: "offline" });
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
			if (source.kind === "artifact" && source.version === undefined) {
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
					case "DAMAGED": damaged?.(); return finish({ source, state: "damaged" });
					case "DENIED": return finish({ source, state: "denied" });
					case "STALE": onStale?.(); return finish({ source, state: "stale" });
					case "UPDATE_HOST": return finish({ source, state: "update" });
					case "OFFLINE": return finish({ source, state: "offline" });
					case "ERROR": return finish({ source, state: "error" });
					default: return finish({ source, state: "interrupted" });
				}
			};
			const { handle: _, ...pin } = source;
			const payload = pin.kind === "archive" ? { ...pin, original: { ...pin.original, handle: undefined } } : pin;
			port.postMessage(JSON.stringify({ v: 1, id, ...client.scope, op: "save", source: payload }));
		} catch (error) {
			const stale = error instanceof HostError && (error.status === 404 || error.failure === "STALE");
			finish({ source, state: stale ? "stale" : "offline" });
		}
	}

	return <Downloads.Provider value={client ? start : undefined}>
		<DownloadDialog.Provider value={target}>
			<Saving.Provider value={notice?.state === "saving" ? notice.source : undefined}>{children}</Saving.Provider>
		</DownloadDialog.Provider>
		{notice && <DownloadNotice dialog={dialog} notice={notice} retry={client ? () => start(notice.source, refresh.current) : undefined}
			close={() => { active.current?.abort(); show(undefined); }} />}
	</Downloads.Provider>;
}

function DownloadNotice({ notice, retry, close, dialog }: { dialog: HTMLDialogElement | null; notice: Notice; retry?: () => void; close: () => void }) {
	const { safe } = useWindow();
	const { source, state, progress } = notice;
	const saving = state === "saving";
	const retryable = source.kind !== "archive" && (state === "error" || state === "offline" || state === "interrupted");
	const name = state === "saved" && notice.name ? notice.name : filename(source).split("/").at(-1);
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
				{source.kind === "change" && (saving || state === "saved") && <small>
					{source.side === "before" ? "Base · " + short(source.expectedBaseSha) : "prNumber" in source ?
						"PR #" + source.prNumber + " · " + short(source.expectedTipSha) : "Working file"}
				</small>}
				{state === "damaged" && <small>This file is damaged. You can still open the other files.</small>}
				{state === "error" && <small>Choose another location.</small>}
				{state === "interrupted" && <small>Transfer interrupted. Try again.</small>}
				{state === "update" && <small>Update AO on the host to download this file.</small>}
				{state === "offline" && <small>Check the host connection.</small>}
				{state === "denied" && <small>Access denied. Check the pairing.</small>}
				{state === "stale" && <small>{source.kind === "change" ?
					"Complete file unavailable (2 MiB limit). Refresh Changes and select a version again." :
					source.kind === "queue" ? "Reopen the work item and review the latest saved files." : "Select the file again."}</small>}
				{saving && progress !== undefined && <progress aria-label="Save progress" value={progress} max={100} />}
			</div>
			{retryable ? <button className="ghost" disabled={!retry} onClick={retry}>Retry</button> :
				<button className="ghost" aria-label={saving ? "Cancel download of " + name : "Dismiss download status"}
					onClick={close}><X aria-hidden /></button>}
		</div>
	</div>;
	return dialog ? createPortal(layer, dialog) : layer;
}
