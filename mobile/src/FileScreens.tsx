import { useContext, useLayoutEffect, useRef, useState } from "react";
import { CompanionChat } from "./Chat";
import { HeaderOptions } from "./Header";
import { FileTextIcon, MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type PairedClient, type Session } from "./client";
import { instance } from "./discovery";
import { Evidence, PreviewContents, sizeLabel, useEvidence, type Artifact } from "./Evidence";
import type { Host } from "./hosts";
import { Companion, type Navigation } from "./Shell";
import { PlanningResults } from "./PlanningResults";
import { Sheet } from "./Surface";
import { useView } from "./Workspace";

type Props = { row: Session; host: Host; client?: PairedClient };
type Reference = components["schemas"]["DomainPlanningReference"];

function references(refs: Reference[], handle: string, open: (target: Artifact) => void) {
	return refs.flatMap(ref => [ref, ...ref.supporting ?? []]).filter(ref => ref.kind === "artifact").map((ref, i) =>
		ref.sessionId ? <button key={i} className="secondary" onClick={() => open({
			handle, sessionId: ref.sessionId!, project: ref.projectId ?? "", artifactId: ref.artifactId,
			path: ref.reference, version: ref.version, fingerprint: ref.fingerprint,
		})}><FileTextIcon />{ref.caption || ref.reference}{ref.version && " · v" + ref.version}</button> :
			<p key={i}>File owner unavailable</p>);
}

export function Results({ row, host, client, nav, refreshTask, stale, recovery, teamBlocked, open }: Props & {
	teamBlocked?: boolean; recovery?: React.ReactNode; nav: Navigation; refreshTask: () => void; stale: boolean;
	open: (file: Artifact) => void;
}) {
	const planning = row.taskType === "planning" && !row.taskParentId;
	return <>
		{planning && <PlanningResults key={instance(row)} lead={row} open={open} {...{ nav, client, host, refreshTask, stale, recovery, teamBlocked }} />}
		{row.artifactFiles?.length ? <strong>Task files · Saved versions</strong> : !planning && <p>No files listed.</p>}
		<TaskFiles {...{ row, host, client, open }} />
	</>;
}

type TaskFile = components["schemas"]["SessionArtifact"];

function htmlFailure(error: unknown) {
	if (error instanceof HostError) {
		if (error.failure === "LIMIT" || error.status === 413) return "Preview limit is 16 MiB. Open the report on Desktop.";
		if (error.failure === "DENIED") return "Invalid HTML. Save as UTF-8 and register the report again.";
		if (error.failure === "UNSUPPORTED" || error.unsupported) return "Isolated preview unavailable. Update AO and Android System WebView.";
		if (error.failure === "STALE" || error.status === 404) return "This saved revision changed or is unavailable. Refresh task files.";
		if (error.failure === "EXPIRED") return "Preview expired. Open the report again.";
		if (error.failure === "VIEWER") return "The viewer stopped. Reopen the report or try Desktop.";
	}
	return "Couldn’t open the report. Check your pairing and try again.";
}

// The dialog owns cancellation while native verifies the file. The single
// outstanding request ends when Back closes the native surface. Never save
// this selection or automatically open it on a new connection.
function TaskFiles({ row, host, client, open }: Props & { open: (file: Artifact) => void }) {
	const [selection, select] = useState<{ file: TaskFile; error?: string }>();
	const pending = useRef<AbortController | undefined>(undefined);
	useLayoutEffect(() => {
		select(undefined);
		return () => pending.current?.abort();
	}, [client, host.handle, row.projectId, instance(row)]);
	function close() {
		pending.current?.abort();
		pending.current = undefined;
		select(undefined);
	}
	async function preview(file: TaskFile) {
		if (file.registered !== true) return;
		const { path, id: artifactId, sha256: fingerprint, size } = file;
		const sessionId = row.id;
		const projectId = row.projectId ?? "";
		const controller = new AbortController();
		pending.current = controller;
		const { signal } = controller;
		select({ file });
		try {
			if (!client || client.scope.handle !== host.handle || client.signal.aborted) throw new Error();
			if (size > 16 * 1048576) throw new HostError("openHtmlArtifact", 413);
			if (!artifactId || !fingerprint) throw new HostError("openHtmlArtifact", 409, undefined, undefined, "STALE");
			const { body } = await client.read("listSessionArtifactVersions", { sessionId, path }, signal);
			const latest = body.versions?.[0];
			if (body.path !== path || !latest || latest.fileFingerprint !== fingerprint || latest.size !== size ||
				!Number.isSafeInteger(latest.version) || latest.version < 1)
				throw new HostError("openHtmlArtifact", 409, undefined, undefined, "STALE");
			const result = await client.read("openHtmlArtifact", { projectId, sessionId, createdAt: row.createdAt,
				artifactId, path, version: latest.version, fingerprint, size, light: document.documentElement.dataset.theme === "light" }, signal);
			if (!result.body.closed) throw new Error();
			if (!signal.aborted) close();
		} catch (error) {
			if (!signal.aborted) select({ file, error: htmlFailure(error) });
		}
	}
	return <>
		{row.artifactFiles?.map(file => {
			const html = /\.html?$/i.test(file.path);
			const unregistered = html && file.registered !== true;
			const hint = unregistered ? "Register this report on the host to preview it." : html ? "Preview HTML" : "Saved versions";
			return <button key={file.path} data-anchor={file.path} className="secondary result-file" disabled={unregistered}
				onClick={event => {
					if (html) {
						event.currentTarget.focus({ preventScroll: true });
						void preview(file);
					} else open({ handle: host.handle, project: row.projectId ?? "", sessionId: row.id, artifactId: file.id,
						instance: instance(row), path: file.path, fingerprint: file.sha256 });
				}}>
				<FileTextIcon /><span>{file.path}<small>{sizeLabel(file.size)} · {hint}</small></span>
			</button>;
		})}
		{selection && <Sheet small title={selection.file.path} close={close}>
			{selection.error ? <p role="alert">{selection.error}</p> : <p role="status">Verifying report…</p>}
		</Sheet>}
	</>;
}

// A delivered file normally sits beside its decision. Explicitly pairing it
// with Chat gives the file the detail pane and leaves the decision mounted.
export function ResultReader({ row, lead, host, client, nav, stale, file, select }: Props & {
	lead: Session; nav: Navigation; stale: boolean; file: Artifact; select: (file?: Artifact) => void;
}) {
	const slot = useContext(Companion);
	const scope = { project: row.projectId ?? "", instance: instance(row), form: "results" };
	const [beside, show] = useView(scope, "beside", false);
	const paired = beside && row.mode === "chat";
	const visible = paired && (slot?.split || nav.route.reply);
	const opener = useRef(document.activeElement);
	function close() {
		slot?.reply(false);
		show(false);
		select();
	}
	useLayoutEffect(() => {
		if (!paired || !slot) return;
		slot.show(() => close);
		return () => slot.show(undefined);
	}, [paired]);
	useLayoutEffect(() => () => {
		const button = opener.current;
		if (button instanceof HTMLElement) queueMicrotask(() => button.focus({ preventScroll: true }));
	}, []);
	const action = slot && row.mode === "chat" && <button className="secondary" onClick={() => {
		if (!slot.split) slot.reply(true);
		show(true);
	}}>{slot.split ? "Beside chat" : "Reply in Chat"}</button>;
	return <>
		<Evidence client={client} target={file} alongside={file.pinned && !paired} inline={paired}
			action={visible ? undefined : action} select={next => {
				if (!next) close();
				else if ("sessionId" in next) select(next);
			}} />
		{paired && slot && <>
			{!nav.foldedReply && <HeaderOptions more>
				{!visible && action}
				<button className="ghost" onClick={() => { slot.reply(false); show(false); }}>Close chat</button>
			</HeaderOptions>}
			<CompanionChat pane={slot.pane} {...{ row, lead, nav, stale }} handle={host.handle}
				hidden={!visible} client={client} />
		</>}
	</>;
}

export function WorkflowFiles({ row, host, client, run }: Props & { run: components["schemas"]["WorkflowInspection"] }) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "workflow-files" };
	const { open, viewer } = useEvidence(scope, client);
	const [key, inspect] = useView<string | undefined>(scope, "document", undefined);
	const [tools, showTools] = useState(false);
	const docs = run?.steps.flatMap(step => (["candidate", "previous", "plan"] as const).flatMap(field => {
		const doc = step[field];
		return doc ? [{ ...doc, title: step.name + " · " + field,
			id: JSON.stringify([run.run, step.path, step.attempt, step.effectKey, doc.version]) }] : [];
	})) ?? [];
	const selected = docs.find(doc => doc.id === key);
	return <>
		{run?.truncated && <p role="alert">Partial workflow evidence. Review the full run on Desktop.</p>}
		{docs.map((doc, i) => <button className="secondary" key={i} onClick={() => inspect(doc.id)}>
			<FileTextIcon />{doc.title} · {doc.version}</button>)}
		{references(run?.steps.flatMap(step => step.presented ?? []) ?? [], host.handle, open)}
		{viewer}
		{key && <Sheet title={selected?.title || "Workflow document"} subtitle={selected?.version}
			close={() => { inspect(undefined); showTools(false); }}
			tools={selected && <button className="ghost" aria-label="Reading controls" aria-expanded={tools}
				onClick={() => showTools(!tools)}><MoreHorizontalIcon /></button>}>
			<div className="reader">
				{selected ? <>
					{run?.truncated && <p role="alert">Partial evidence. Check Desktop before deciding.</p>}
					<PreviewContents scope={{ ...scope, version: key }} name={selected.title} markdown tools={tools}
						content={{ kind: "text", text: selected.content, truncated: false }} />
				</> : <p role="status">This workflow version is unavailable.</p>}
			</div>
		</Sheet>}
	</>;
}

// Workspace isolates the paired host. Keep only edit pointers in the
// project list so opening one still goes through the item access check.
type QueueEdit = { item: string; instance: string; revision: string };
export function useQueueEdits(project: string) {
	return useView<QueueEdit[]>({ project, form: "queue-edit" }, "edits", []);
}
