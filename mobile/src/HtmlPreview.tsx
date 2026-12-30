import { useCallback, useContext, useLayoutEffect, useRef, useState } from "react";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { HostError, type PairedClient } from "./client";
import { Check, History as HistoryIcon } from "lucide-react";
import { Download, DownloadDialog } from "./Download";
import { sizeLabel, type Artifact, type versions } from "./Evidence";
import { PortalSheets, Sheet } from "./Surface";
import { useWindow } from "./window";

type History = Awaited<ReturnType<typeof versions>>;
type Version = History["versions"][number];

function failure(error: unknown) {
	if (error instanceof HostError) {
		if (error.status === 401 || error.status === 403) return "Access revoked or denied. Check the pairing.";
		if (error.failure === "LIMIT" || error.status === 413) return "The host couldn’t serve this report. Check the saved version and retry.";
		if (error.failure === "FILE_STORAGE") return "Free space on this device and retry preview.";
		if (error.failure === "DENIED") return "Invalid HTML. Save as UTF-8 and register the report again.";
		if (error.failure === "STALE" || [404, 409, 410].includes(error.status)) return "This saved revision changed or is unavailable. Check the owner or choose another version.";
		if (error.failure === "UNSUPPORTED" || error.unsupported) return "Isolated preview unavailable. Update AO and Android System WebView.";
		if (error.failure === "EXPIRED") return "Preview expired. Open the report again.";
		if (error.failure === "VIEWER") return "The viewer stopped. Reopen the report or try Desktop.";
	}
	return "Couldn’t open the report. Check your pairing and try again.";
}

// The shell owns selection and cancellation. The isolated viewer owns all
// document bytes. Resizing either pane never starts a second transfer.
export function HtmlPreview({ api, file, record, error, refresh, select }: {
	api?: PairedClient; file: Artifact; record?: History; error?: HostError; refresh: () => void;
	select: (next?: Artifact) => void;
}) {
	const target = useContext(DownloadDialog);
	const dialog = useCallback((el: HTMLElement | null) => target?.(el?.closest("dialog") ?? null), [target]);
	const { reportBeside } = useWindow();
	// The native page still owns this reader when the shell sheet disappears
	// in split view. Retain the companion portal across that entire lifetime.
	const present = useContext(PortalSheets)?.present;
	useLayoutEffect(() => present?.(), [present]);
	const [received, progress] = useState(0);
	const [attempt, retry] = useState(0);
	const [picker, show] = useState(false);
	const [problem, report] = useState<string>();
	// Resolving a live link checkpoints its identity before native verification.
	// Keep that constraint through retries and restores until native verifies the pin or the user chooses a row.
	const requireLatest = file.version === undefined || file.requireLatest === true;
	const listTop = useRef(0);
	const restoreList = useCallback((list: HTMLDivElement | null) => {
		if (list) list.scrollTop = listTop.current;
	}, []);
	const rows = record?.versions ?? [];
	const latest = rows[0];
	const row = file.version === undefined ? latest : rows.find(v => v.version === file.version);
	const live = (v: Version) => v === latest && v.fileFingerprint === record?.current && v.size === record?.size;
	const selected = row && (!file.fingerprint || row.fileFingerprint === file.fingerprint) &&
		(file.size === undefined || file.size === row.size) && (!requireLatest || live(row)) ? row : undefined;
	const name = record?.path ?? file.path;
	const artifactId = record?.artifactId;
	const valid = record?.registered === true && artifactId && isHtmlArtifact({ path: name });
	const delivered = file.deliveredVersion ?? (file.pinned ? file.version : undefined);
	function choose(v: Version, fromLive = false) {
		if (!record) return;
		select({ ...file, path: name, artifactId: record.artifactId, instance: record.owner,
			version: v.version, size: v.size, fingerprint: v.fileFingerprint, html: true, deliveredVersion: delivered,
			requireLatest: fromLive });
	}
	// Only this mounted reader can request its parked WebView. The ID is
	// ephemeral. The exact verified pin survives Activity replacement.
	const reader = useRef<string | undefined>(undefined);
	// Dismissal can happen offline, after the foreground client has
	// retired. Only the local shell owns the parked reader.
	function release() {
		if (!reader.current) return;
		try {
			window.aoData?.postMessage(JSON.stringify({ v: 1, op: "releaseHtml", args: { reader: reader.current } }));
		} catch { /* detached */ }
		reader.current = undefined;
	}
	useLayoutEffect(() => release, []);
	const close = useRef(() => select());
	close.current = () => select();
	const resolved = !!(record && selected && valid && file.instance && file.artifactId && file.version && file.fingerprint);
	useLayoutEffect(() => {
		if (!error && valid && selected && !resolved) choose(selected, requireLatest);
	}, [record, selected, resolved, error, requireLatest]);
	const key = JSON.stringify([file.handle, file.project, file.sessionId, file.instance, file.artifactId,
		name, file.version, file.fingerprint, selected?.size]);
	useLayoutEffect(() => {
		if (!api || !resolved || !selected || !record?.artifactId || error || picker) return;
		const { version, fileFingerprint: fingerprint, size } = selected;
		progress(0);
		if (size === 0) { report("Empty report. Choose another version."); return; }
		const controller = new AbortController();
		const { signal } = controller;
		report(undefined);
		void api.read("openHtmlArtifact", { projectId: file.project, sessionId: file.sessionId, createdAt: record.session.createdAt,
			artifactId: record.artifactId, path: name, version, fingerprint, size, light: document.documentElement.dataset.theme === "light",
			...(!requireLatest && { saved: true, reader: reader.current }) }, signal, progress, id => {
			if (signal.aborted || api.signal.aborted) return;
			reader.current = id;
			if (requireLatest) choose(selected);
		}).then(({ body }) => {
			if (signal.aborted || api.signal.aborted) return;
			if ("closed" in body && body.closed) close.current();
			else if ("versions" in body && body.versions) { listTop.current = 0; show(true); refresh(); }
			else throw new Error();
		}).catch(cause => {
			if (!signal.aborted && !api.signal.aborted) report(failure(cause));
		});
		// Checkpointing the displayed pin clears requireLatest without reopening it.
		return () => controller.abort();
	}, [api, key, resolved, error, picker, attempt]);
	const unavailable = error ? failure(error) : !record ? undefined : !valid ?
		"Registered HTML report unavailable. Check the file on the host." : !selected ?
			(file.version ? "Version " + file.version : "This revision") + " is unavailable. No other version was substituted." : problem;
	if (reportBeside && resolved && !picker && !unavailable && api) return null;
	return <Sheet small title={name} close={() => picker ? show(false) : select()}>
		<span hidden ref={dialog} />
		{!api ? <p role="status">Offline · Reconnect to the original host to check this report.</p> : <>
			{unavailable && <div className="report-problem"><p role="alert">{unavailable}</p>
				<button className="ghost" onClick={() => {
					report(undefined); show(false); refresh();
				}}>Retry preview</button></div>}
			{!unavailable && (!picker || !record) && <>
				<p role="status">Verifying report…{received > 0 && selected && received < selected.size &&
					<span aria-live="off"> {Math.floor(100 * received / selected.size)}%</span>}</p>
				<button className="secondary" onClick={() => select()}>Cancel</button>
			</>}
			{(picker || unavailable) && valid && artifactId && !error &&
				<div role="group" aria-label="Report versions" className="report-versions"
					ref={restoreList} onScroll={event => { listTop.current = event.currentTarget.scrollTop; }}>
					{rows.map(v => {
						const active = selected === v;
						const status = delivered === v.version ? "Delivered" : live(v) ? "Current" : "Saved";
						const label = ["Version " + v.version, status, sizeLabel(v.size), name,
							v.createdAt, v.source, v.harness, v.restoredFrom && "Restored from v" + v.restoredFrom].filter(Boolean).join(" · ");
						return <div key={v.version}>
							<button className="action-row" aria-current={active} aria-label={label}
								onClick={() => {
									if (!picker && active) retry(n => n + 1);
									if (!active) release();
									choose(v); report(undefined); show(false);
								}}>
								{active ? <Check aria-hidden /> : <HistoryIcon aria-hidden />}
								<span>Version {v.version}<small>{status} · {sizeLabel(v.size)}</small></span>
							</button>
							<Download label={"Download " + name + " · v" + v.version} source={{
								kind: "artifact", handle: file.handle, projectId: file.project, sessionId: file.sessionId,
								createdAt: record.session.createdAt, artifactId, path: name,
								version: v.version, size: v.size, fingerprint: v.fileFingerprint,
							}} />
						</div>;
					})}
				</div>}
		</>}
	</Sheet>;
}
