import { createContext, useContext, useLayoutEffect, useRef, useState } from "react";
import { CompanionChat } from "./Chat";
import { HeaderOptions } from "./Header";
import { FileTextIcon, MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { isHtmlArtifact } from "../../packages/shared/artifacts/deliverables";
import type { PairedClient, Session } from "./client";
import { instance } from "./discovery";
import { ArtifactLinks, Evidence, PreviewContents, sizeLabel, type Artifact } from "./Evidence";
import type { Host } from "./hosts";
import { Companion, type Navigation } from "./Shell";
import { QueryState } from "./TaskList";
import { DeliveryCard, PlanningResults, type PlanQuery } from "./PlanningResults";
import { Sheet } from "./Surface";
import { useView } from "./Workspace";

type Props = { row: Session; host: Host; client?: PairedClient };
type Reference = components["schemas"]["DomainPlanningReference"];

export const RunArtifacts = createContext<{ handle: string; open: (target: Artifact) => void } | undefined>(undefined);

export function WorkflowLinks({ refs = [], text }: { refs?: Reference[]; text?: string }) {
	const reader = useContext(RunArtifacts);
	if (!reader) return null;
	const { handle, open } = reader;
	if (text) return <ArtifactLinks text={text} handle={handle} open={open} />;
	return refs.flatMap(ref => [ref, ...ref.supporting ?? []]).filter(ref => ref.kind === "artifact").map((ref, i) =>
		ref.sessionId ? <button key={i} className="secondary" onClick={() => open({
			handle, sessionId: ref.sessionId!, project: ref.projectId ?? "", artifactId: ref.artifactId,
			path: ref.reference, version: ref.version, fingerprint: ref.fingerprint,
		})}><FileTextIcon />{ref.caption || ref.reference}{ref.version && " · v" + ref.version}{isHtmlArtifact({ path: ref.reference }) && " · Preview HTML"}</button> :
			<p key={i}>File owner unavailable</p>);
}

export function Results({ row, host, client, nav, refreshTask, stale, recovery, teamBlocked, agents, open, switchAction, query }: Props & {
	switchAction?: React.ReactNode; query: PlanQuery;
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
		{planning && <PlanningResults key={instance(row)} lead={row} open={open} {...{ nav, client, host, refreshTask, stale, recovery, teamBlocked, agents, switchAction, query }} />}
		{history && <>
			<QueryState query={query} name="plan history" />
			{query.error && <button className="secondary" onClick={query.refresh}>Refresh plan history</button>}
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
	return <>
		{row.artifactFiles?.map(file => {
			const html = isHtmlArtifact(file);
			const unregistered = html && file.registered !== true;
			const hint = unregistered ? "Register this report on the host to preview it." : html ? "Preview HTML" : "Saved versions";
			return <button key={file.path} data-anchor={file.path} className="secondary result-file" disabled={unregistered}
				onClick={event => {
					event.currentTarget.focus({ preventScroll: true });
					open({ handle: host.handle, project: row.projectId ?? "", sessionId: row.id, artifactId: file.id,
						instance: instance(row), path: file.path, fingerprint: file.sha256, html });
				}}>
				<FileTextIcon /><span>{file.path}<small>{sizeLabel(file.size)} · {hint}</small></span>
			</button>;
		})}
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
	const paired = beside && row.mode === "chat" && !file.html && !isHtmlArtifact(file);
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

export function WorkflowFiles({ row, run }: Pick<Props, "row"> & { run: components["schemas"]["WorkflowInspection"] }) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "workflow-files" };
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
		<WorkflowLinks refs={run?.steps.flatMap(step => step.presented ?? [])} />
		{key && <Sheet title={selected?.title || "Workflow document"} subtitle={selected?.version}
			close={() => { inspect(undefined); showTools(false); }}
			tools={selected && <button className="ghost" aria-label="Reading controls" aria-expanded={tools}
				onClick={() => showTools(!tools)}><MoreHorizontalIcon /></button>}>
			<div className="reader">
				{selected ? <>
					{run?.truncated && <p role="alert">Partial evidence. Check Desktop before deciding.</p>}
					<WorkflowLinks text={selected.content} />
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
