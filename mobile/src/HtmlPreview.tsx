import { useContext, useLayoutEffect, useRef, useState } from "react";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { HostError, type PairedClient } from "./client";
import type { Artifact, versions } from "./Evidence";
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
	const { reportBeside } = useWindow();
	// The native page still owns this reader when the shell sheet disappears
	// in split view. Retain the companion portal across that entire lifetime.
	const present = useContext(PortalSheets)?.present;
	useLayoutEffect(() => present?.(), [present]);
	const [received, progress] = useState(0);
	const [picker, show] = useState(false);
	const [problem, report] = useState<string>();
	// Resolving a live link checkpoints its identity before native verification.
	// Keep that constraint through retries and restores until a version is chosen.
	const requireLatest = file.version === undefined || file.requireLatest === true;
	const rows = record?.versions ?? [];
	const latest = rows[0];
	const row = file.version === undefined ? latest : rows.find(v => v.version === file.version);
	const live = (v: Version) => v === latest && v.fileFingerprint === record?.current && v.size === record?.size;
	const selected = row && (!file.fingerprint || row.fileFingerprint === file.fingerprint) &&
		(file.size === undefined || file.size === row.size) && (!requireLatest || live(row)) ? row : undefined;
	const name = record?.path ?? file.path;
	const valid = record?.registered === true && record.artifactId && isHtmlArtifact({ path: name });
	const delivered = file.deliveredVersion ?? (file.pinned ? file.version : undefined);
	function choose(v: Version, fromLive = false) {
		if (!record) return;
		select({ ...file, path: name, artifactId: record.artifactId, instance: record.owner,
			version: v.version, size: v.size, fingerprint: v.fileFingerprint, html: true, deliveredVersion: delivered,
			requireLatest: fromLive });
	}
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
			...(!requireLatest && { saved: true }) }, signal, progress).then(({ body }) => {
			if (signal.aborted || api.signal.aborted) return;
			if ("closed" in body && body.closed) close.current();
			else if ("versions" in body && body.versions) { show(true); refresh(); }
			else throw new Error();
		}).catch(cause => {
			if (!signal.aborted && !api.signal.aborted) report(failure(cause));
		});
		return () => controller.abort();
	}, [api, key, resolved, error, picker, requireLatest]);
	const unavailable = error ? failure(error) : !record ? undefined : !valid ?
		"Registered HTML report unavailable. Check the file on the host." : !selected ?
			(file.version ? "Version " + file.version : "This revision") + " is unavailable. No other version was substituted." : problem;
	if (reportBeside && resolved && !picker && !unavailable && api) return null;
	return <Sheet small title={name} subtitle={file.version ? (file.version === delivered ? "Delivered report" : "Report") + " · v" + file.version : undefined}
		close={() => picker ? show(false) : select()}>
		{!api ? <p role="status">Offline · Reconnect to the original host to check this report.</p> : <>
			{unavailable && <><p role="alert">{unavailable}</p><button onClick={() => {
				report(undefined); refresh();
			}}>Retry preview</button></>}
			{!picker && !unavailable && <>
				<p role="status">Verifying report…{received > 0 && selected && received < selected.size &&
					<span aria-live="off"> {Math.floor(100 * received / selected.size)}%</span>}</p>
				<button className="secondary" onClick={() => select()}>Cancel</button>
			</>}
			{(picker || unavailable) && valid && <>
				<strong>Report versions</strong>
				{rows.map(v => <button key={v.version} className="secondary" aria-current={selected === v}
					onClick={() => {
						if (!picker && !requireLatest && selected === v) refresh();
						choose(v); report(undefined); show(false);
					}}>{live(v) ? "Current" : "Saved"} · v{v.version}{delivered === v.version && " · Delivered"}</button>)}
			</>}
		</>}
	</Sheet>;
}
