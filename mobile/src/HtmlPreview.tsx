import { useLayoutEffect, useRef, useState } from "react";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import { HostError, type PairedClient } from "./client";
import type { Artifact, versions } from "./Evidence";
import { Sheet } from "./Surface";
import { useWindow } from "./window";

type History = Awaited<ReturnType<typeof versions>>;
type Version = History["versions"][number];

function failure(error: unknown) {
	if (error instanceof HostError) {
		if (error.status === 401 || error.status === 403) return "Access revoked or denied. Check the pairing.";
		if (error.failure === "LIMIT" || error.status === 413) return "Preview limit is 16 MiB. Open the report on Desktop.";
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
	const [picker, show] = useState(false);
	const [problem, report] = useState<string>();
	const [attempt, retry] = useState(0);
	const rows = record?.versions ?? [];
	const latest = rows[0];
	const row = file.version === undefined ? latest : rows.find(v => v.version === file.version);
	const live = (v: Version) => v === latest && v.fileFingerprint === record?.current && v.size === record?.size;
	const selected = row && (!file.fingerprint || row.fileFingerprint === file.fingerprint) &&
		(file.version !== undefined || live(row)) ? row : undefined;
	const name = record?.path ?? file.path;
	const valid = record?.registered === true && record.artifactId && isHtmlArtifact({ path: name });
	const delivered = file.deliveredVersion ?? (file.pinned ? file.version : undefined);
	function choose(v: Version) {
		if (!record) return;
		select({ ...file, path: name, artifactId: record.artifactId, instance: record.owner,
			version: v.version, fingerprint: v.fileFingerprint, html: true, deliveredVersion: delivered });
	}
	const close = useRef(() => select());
	close.current = () => select();
	// Capture the original live-open constraint before writing the resolved
	// identity to the workspace. Reconnects and explicit choices are exact pins.
	const initial = useRef(file.version === undefined);
	const resolved = !!(record && selected && valid && file.instance && file.artifactId && file.version && file.fingerprint);
	useLayoutEffect(() => {
		if (file.version === undefined) initial.current = true;
		if (!error && valid && selected && !resolved) choose(selected);
	}, [record, selected, resolved, error, file.version]);
	const key = JSON.stringify([file.handle, file.project, file.sessionId, file.instance, file.artifactId,
		name, file.version, file.fingerprint, selected?.size]);
	useLayoutEffect(() => {
		if (!api || !resolved || !selected || !record?.artifactId || error || picker) return;
		const { version, fileFingerprint: fingerprint, size } = selected;
		if (size > 16 * 1048576) { report(failure(new HostError("openHtmlArtifact", 413))); return; }
		if (size === 0) { report("Empty report. Choose another version."); return; }
		const controller = new AbortController();
		const { signal } = controller;
		report(undefined);
		void api.read("openHtmlArtifact", { projectId: file.project, sessionId: file.sessionId, createdAt: record.session.createdAt,
			artifactId: record.artifactId, path: name, version, fingerprint, size, light: document.documentElement.dataset.theme === "light",
			...(!initial.current && { saved: true }) }, signal).then(({ body }) => {
			if (signal.aborted || api.signal.aborted) return;
			if ("closed" in body && body.closed) close.current();
			else if ("versions" in body && body.versions) { show(true); refresh(); }
			else throw new Error();
		}).catch(cause => {
			if (!signal.aborted && !api.signal.aborted) report(failure(cause));
		});
		return () => { controller.abort(); initial.current = false; };
	}, [api, key, resolved, error, picker, attempt]);
	const unavailable = error ? failure(error) : !record ? undefined : !valid ?
		"Registered HTML report unavailable. Check the file on the host." : !selected ?
			(file.version ? "Version " + file.version : "This revision") + " is unavailable. No other version was substituted." : problem;
	if (reportBeside && resolved && !picker && !unavailable && api) return null;
	return <Sheet small title={name} subtitle={file.version ? (file.version === delivered ? "Delivered report" : "Report") + " · v" + file.version : undefined}
		close={() => picker ? show(false) : select()}>
		{!api ? <p role="status">Offline · Reconnect to the original host to check this report.</p> : <>
			{unavailable && <><p role="alert">{unavailable}</p><button onClick={() => {
				report(undefined); retry(n => n + 1); refresh();
			}}>Retry preview</button></>}
			{!picker && !unavailable && <p role="status">Verifying report…</p>}
			{(picker || unavailable) && valid && <>
				<strong>Report versions</strong>
				{rows.map(v => <button key={v.version} className="secondary" aria-current={selected === v}
					onClick={() => {
						initial.current = false;
						choose(v); report(undefined); show(false); retry(n => n + 1);
					}}>{live(v) ? "Current" : "Saved"} · v{v.version}{delivered === v.version && " · Delivered"}</button>)}
			</>}
		</>}
	</Sheet>;
}
