import { canDownload, Download, type DownloadSource } from "./Download";
import { createContext, useContext, useLayoutEffect, useRef } from "react";
import { CompanionChat } from "./Chat";
import { HeaderOptions } from "./Header";
import { MessageSquare } from "lucide-react";
import { ActionRow, FileIcon } from "./ActionRow";
import type { components } from "../../frontend/src/api/schema";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import type { AutomationDetailRecord, PairedClient, Session } from "./client";
import { instance } from "./discovery";
import { ArtifactLinks, Evidence, sizeLabel, type Artifact } from "./Evidence";
import type { Host } from "./hosts";
import { Companion, type Navigation } from "./Shell";
import { QueryState } from "./TaskList";
import { DeliveryCard, PlanningResults, type PlanQuery } from "./PlanningResults";
import { MarkdownReader } from "./MarkdownReader";
import { Sheet } from "./Surface";
import { useView, type Scope } from "./Workspace";

type Props = { row: Session; host: Host; client?: PairedClient };
type Reference = components["schemas"]["DomainPlanningReference"];

export const RunArtifacts = createContext<{ handle: string; open: (target: Artifact) => void } | undefined>(undefined);

export function WorkflowLinks({ refs = [], text }: { refs?: Reference[]; text?: string }) {
	const reader = useContext(RunArtifacts);
	if (!reader) return null;
	const { handle, open } = reader;
	if (text) return <ArtifactLinks text={text} handle={handle} open={open} />;
	const files = refs.flatMap(ref => [ref, ...ref.supporting ?? []]).filter(ref => ref.kind === "artifact");
	return <div className="action-list">{files.map((ref, i) =>
		ref.sessionId ? <ActionRow key={i} icon={<FileIcon path={ref.reference} />} onClick={() => open({
			handle, sessionId: ref.sessionId!, project: ref.projectId ?? "", artifactId: ref.artifactId,
			path: ref.reference, version: ref.version, fingerprint: ref.fingerprint,
		})}>{ref.caption || ref.reference}{ref.version && " · v" + ref.version}{isHtmlArtifact({ path: ref.reference }) && " · Preview HTML"}</ActionRow> :
			<p key={i}>File owner unavailable</p>)}</div>;
}

export function Results({ row, host, client, nav, refreshTask, stale, recovery, teamBlocked, agents, open, query }: Props & {
	query: PlanQuery;
	agents: Session[]; teamBlocked?: boolean; recovery?: React.ReactNode; nav: Navigation; refreshTask: () => void; stale: boolean;
	open: (file: Artifact) => void;
}) {
	const planning = row.taskType === "planning" && !row.taskParentId;
	const pin = nav.route.detail?.kind === "task" ? nav.route.detail.result : undefined;
	const history = row.taskType === "implementation" && !row.taskParentId && row.kind === "worker";
	const task = history ? query.value : undefined;
	const previous = task?.planningResults?.filter(r => !r.current && r.epoch < task.epoch &&
		(!pin || r.id === pin.id && task.revision > pin.revision)).reverse() ?? [];
	return <>
		{planning && <PlanningResults key={instance(row)} lead={row} open={open} {...{ nav, client, host, refreshTask, stale, recovery, teamBlocked, agents, query }} />}
		{history && <>
			<QueryState query={query} name="plan history" />
			{query.error && <button className="secondary" onClick={query.refresh}>Retry plan history</button>}
			{!!previous.length && <strong>Plan history</strong>}
			{previous.map(result => <DeliveryCard key={result.id} lead={row} {...{ result, open, client, nav }} />)}
			{pin && task && !previous.length && <>
				<p role="status">The linked delivery is unavailable. Choose Results to see the task’s history.</p>
				{recovery}
			</>}
		</>}
		{(!history || !pin) && <>
			{row.artifactFiles?.length ? <strong>Task files · Saved versions</strong> : !planning && !history && <p>No files listed.</p>}
			<TaskFiles {...{ row, host, open }} />
		</>}
	</>;
}

function TaskFiles({ row, host, open }: Props & { open: (file: Artifact) => void }) {
	return <div className="action-list">
		{row.artifactFiles?.map(file => {
			const html = isHtmlArtifact(file);
			const unregistered = html && file.registered !== true;
			const hint = unregistered ? "Register this report on the host to preview it." : html ? "Preview HTML" : "Saved versions";
			const size = sizeLabel(file.size);
			const source: DownloadSource = { kind: "artifact", handle: host.handle, projectId: row.projectId ?? "",
				sessionId: row.id, createdAt: row.createdAt, artifactId: file.id ?? "", path: file.path,
				fingerprint: file.sha256 ?? "", size: file.size };
			const available = file.registered && canDownload(source);
			const unavailable = file.registered && !available ? " · Download unavailable" : "";
			return <div className="file-chip" key={file.path} data-anchor={file.path}>
				<ActionRow icon={<FileIcon path={file.path} />} chevron={!available} disabled={unregistered}
					aria-label={file.path + " · " + size + " · " + hint + unavailable}
					onClick={event => {
						event.currentTarget.focus({ preventScroll: true });
						open({ handle: host.handle, project: row.projectId ?? "", sessionId: row.id, artifactId: file.id,
							instance: instance(row), path: file.path, fingerprint: file.sha256, html });
					}}>
					<bdi>{file.path}</bdi><small>{size}{unregistered && " · " + hint}{unavailable}</small>
				</ActionRow>
				{available && <Download source={source} />}
			</div>;
		})}
	</div>;
}

// A delivered file normally sits beside its decision. Explicitly pairing it
// with Chat gives the file the detail pane and leaves the decision mounted.
export function ResultReader({ row, lead, host, client, nav, stale, file, select }: Props & {
	lead: Session; nav: Navigation; stale: boolean; file: Artifact; select: (file?: Artifact) => void;
}) {
	const slot = useContext(Companion);
	const scope = { project: row.projectId ?? "", instance: instance(row), form: "results" };
	const [beside, show] = useView(scope, "beside", false);
	const paired = beside && row.mode === "chat" && !file.html && !isHtmlArtifact(file);
	const visible = paired && (slot?.split || nav.route.reply);
	const opener = useRef(document.activeElement);
	function close() {
		slot?.reply(false);
		show(false);
		select();
	}
	useLayoutEffect(() => () => {
		const button = opener.current;
		if (button instanceof HTMLElement) queueMicrotask(() => button.focus({ preventScroll: true }));
	}, []);
	const action = slot && row.mode === "chat" && <button className="inline-action" onClick={() => {
		if (!slot.split) slot.reply(true);
		show(true);
	}}><MessageSquare />{slot.split ? "Beside chat" : "Reply in Chat"}</button>;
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

// The turn pins a registered file ID, not a byte revision. Resolve only that
// ID on the verified session and let Evidence pin the selected bytes.
export function RunFiles({ scope, files, client, owner, openFile }: {
	openFile?: (file: Artifact) => void;
	scope: Scope; files: NonNullable<AutomationDetailRecord["turn"]>["artifacts"]; client?: PairedClient; owner?: Session;
}) {
	const [file, select] = useView<Artifact | undefined>(scope, "evidence", undefined);
	return <>
		<strong data-anchor="files">Pinned artifacts</strong>
		<small>The run recorded file IDs only. Open a file to see its saved versions.</small>
		<div className="action-list">{files.map(({ id, path }) => {
			const saved = owner?.artifactFiles?.find(row => row.id === id && row.registered);
			return <ActionRow key={id} icon={<FileIcon path={path} />} disabled={!saved || !client}
				data-anchor={id} data-destination={id} onClick={event => {
					if (!owner || !saved || !client || client.signal.aborted) return;
					event.currentTarget.focus({ preventScroll: true });
					(openFile ?? select)({ handle: client.scope.handle, project: scope.project, sessionId: owner.id, instance: instance(owner),
						artifactId: id, path, fingerprint: saved.sha256, html: isHtmlArtifact(saved) });
				}}>
				<bdi>{path}</bdi><small>{saved ? sizeLabel(saved.size) : "File unavailable"}</small>
			</ActionRow>;
		})}</div>
		{!openFile && file && <Evidence alongside client={owner && instance(owner) === file.instance && files.some(row => row.id === file.artifactId) ? client : undefined}
			target={file} select={next => { if (!next || "sessionId" in next) select(next); }} />}
	</>;
}

export function WorkflowFiles({ row, run }: Pick<Props, "row"> & { run: components["schemas"]["WorkflowInspection"] }) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "workflow-files" };
	const [key, inspect] = useView<string | undefined>(scope, "document", undefined);
	const docs = run?.steps.flatMap(step => (["candidate", "previous", "plan"] as const).flatMap(field => {
		const doc = step[field];
		return doc ? [{ ...doc, title: step.name + " · " + field,
			id: JSON.stringify([run.run, step.path, step.attempt, step.effectKey, doc.version]) }] : [];
	})) ?? [];
	const selected = docs.find(doc => doc.id === key);
	return <>
		{run?.truncated && <p role="alert">Partial workflow evidence. Review the full run on Desktop.</p>}
		<div className="action-list">{docs.map((doc, i) => <ActionRow icon={<FileIcon path={doc.title} />} key={i} onClick={() => inspect(doc.id)}>
			{doc.title} · {doc.version}</ActionRow>)}</div>
		<WorkflowLinks refs={run?.steps.flatMap(step => step.presented ?? [])} />
		{key && (selected ? <MarkdownReader name={selected.title} scope={{ ...scope, version: key }}
			close={() => inspect(undefined)} content={{ kind: "text", text: selected.content, truncated: false }}
			status={selected.version} details={<><bdi>{selected.title}</bdi><small>{selected.version} · {sizeLabel(new TextEncoder().encode(selected.content).byteLength)}</small>
				<WorkflowLinks text={selected.content} /></>}>
			{run?.truncated && <p role="alert">Partial evidence. Check Desktop before deciding.</p>}
		</MarkdownReader> : <Sheet title="Workflow document" close={() => inspect(undefined)}>
			<p role="status">This workflow version is unavailable.</p>
		</Sheet>)}
	</>;
}

// Workspace isolates the paired host. Keep only edit pointers in the
// project list so opening one still goes through the item access check.
type QueueEdit = { item: string; instance: string; revision: string };
export function useQueueEdits(project: string) {
	return useView<QueueEdit[]>({ project, form: "queue-edit" }, "edits", []);
}
