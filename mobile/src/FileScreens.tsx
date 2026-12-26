import { FileTextIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { acceptsMessages, canReply } from "./files";
import { FileComposer } from "./Attachments";
import { HostError, type PairedClient, type Session } from "./client";
import { instance, presentation, useLive } from "./discovery";
import { ArtifactLinks, DocumentText, sizeLabel, useEvidence, type Artifact } from "./Evidence";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { ReadingPane, useView } from "./Workspace";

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

export function Results({ row, host, client }: Props) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "results" };
	const { open, viewer } = useEvidence(scope, client);
	const results = useLive(row.taskType === "planning" && !row.taskParentId ? client : undefined, project, scope.instance,
		async (api, signal) => {
			const { body: { task } } = await api.read("getTaskWorkflow", { sessionId: row.id }, signal);
			if (task.taskId !== row.id) throw new HostError("getTaskWorkflow", 404);
			return task.planningResults?.filter(r => r.taskId === row.id) ?? [];
		});
	return <>
		<QueryState query={results} name="deliveries" />
		{results.value?.map(result => <section data-anchor={result.id} key={result.id}>
			<small>{result.current ? "Current" : "Previous"} delivery</small>
			<p>{result.summary}</p>
			{references(result.references, host.handle, open)}
		</section>)}
		{!row.artifactFiles?.length && !results.loading && !results.value?.length && <p>No files listed.</p>}
		{row.artifactFiles?.map(file => <button key={file.path} data-anchor={file.path} className="secondary result-file"
			onClick={() => open({ handle: host.handle, project, sessionId: row.id, artifactId: file.id,
				instance: scope.instance, path: file.path, fingerprint: file.sha256 })}>
			<FileTextIcon /><span>{file.path}<small>{sizeLabel(file.size)} · Saved versions</small></span>
		</button>)}
		{viewer}
	</>;
}

export function ChatFiles({ row, host, client }: Props) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "conversation" };
	const { open, viewer } = useEvidence(scope, client);
	const query = useLive(client, project, scope.instance, async (api, signal) => {
		const { body } = await api.read("getSessionConversation", { sessionId: row.id }, signal);
		if (body.sessionId !== row.id) throw new HostError("getSessionConversation", 404);
		return body;
	});
	const chat = query.value;
	const closed = presentation(row).closed;
	const available = chat && !query.error && canReply(row) && acceptsMessages(chat.controller);
	return <>
		<QueryState query={query} name="recent messages" />
		{chat?.hasMoreBefore && <small>Recent messages only · Earlier history on Desktop</small>}
		{chat && !chat.messages.length && <p>No messages yet.</p>}
		{chat?.messages.map(message => <article key={message.id} data-anchor={message.id}>
			<small>{message.role === "assistant" ? "Agent" : message.authoredByUser ? "You" : message.origin}</small>
			<div className="prose"><DocumentText text={message.text} markdown /></div>
			<ArtifactLinks text={message.text} handle={host.handle} open={open} />
		</article>)}
		{viewer}
		{!available && !closed && <p>Sending unavailable. Check the current task and Chat status.</p>}
		<FileComposer handle={host.handle} client={client} disabled={!available} closed={closed}
			scope={{ project, instance: scope.instance, owner: row.id, kind: "chat", draft: "reply", version: "1" }} />
	</>;
}

export function WorkflowFiles({ row, host, client }: Props) {
	const project = row.projectId ?? "";
	const scope = { project, instance: instance(row), form: "workflow-files" };
	const { open, viewer } = useEvidence(scope, client);
	const [key, inspect] = useView<string | undefined>(scope, "document", undefined);
	const [zoom, scale] = useView(scope, "zoom", 100);
	const query = useLive(client, project, scope.instance, async (api, signal) =>
		(await api.read("getWorkflowRun", { sessionId: row.id }, signal)).body);
	const run = query.value;
	const docs = run?.steps.flatMap(step => (["candidate", "previous", "plan"] as const).flatMap(field => {
		const doc = step[field];
		return doc ? [{ ...doc, title: step.name + " · " + field,
			id: JSON.stringify([run.run, step.path, step.attempt, step.key, doc.version]) }] : [];
	})) ?? [];
	const selected = docs.find(doc => doc.id === key);
	return <>
		<QueryState query={query} name="workflow evidence" />
		{run?.truncated && <p role="alert">Partial workflow evidence. Review the full run on Desktop.</p>}
		{docs.map((doc, i) => <button className="secondary" key={i} onClick={() => inspect(doc.id)}>
			<FileTextIcon />{doc.title} · {doc.version}</button>)}
		{references(run?.steps.flatMap(step => step.presented ?? []) ?? [], host.handle, open)}
		{viewer}
		{key && <Sheet title="Workflow document" close={() => inspect(undefined)}>
			<div className="reader">
				{selected ? <>
					<strong>{selected.title} · {selected.version}</strong>
					{run?.truncated && <p role="alert">Partial evidence. Check Desktop before deciding.</p>}
					<div className="reader-tools">
						<button className="ghost" aria-label="Zoom out" disabled={zoom <= 75} onClick={() => scale(zoom - 25)}>−</button>
						{zoom}%
						<button className="ghost" aria-label="Zoom in" disabled={zoom >= 300} onClick={() => scale(zoom + 25)}>+</button>
					</div>
					<ReadingPane scope={{ ...scope, version: key }} label="File contents">
						<div className="source" style={{ fontSize: zoom + "%" }}><DocumentText text={selected.content} markdown={false} /></div>
					</ReadingPane>
				</> : <p role="status">{query.loading ? "Loading…" : "This workflow version is unavailable."}</p>}
			</div>
		</Sheet>}
		<p>Review decisions on Desktop.</p>
	</>;
}

// Workspace isolates the paired host. Keep only edit pointers in the
// project list so opening one still goes through the item access check.
type QueueEdit = { item: string; instance: string; revision: string };
export function useQueueEdits(project: string) {
	return useView<QueueEdit[]>({ project, form: "queue-edit" }, "edits", []);
}

export function QueueFiles({ nav, project, client }: { nav: Navigation; project: string; client?: PairedClient }) {
	const query = useLive(client, project, "drafts", async (api, signal) =>
		(await api.read("getProjectWorkQueue", { projectId: project }, signal)).body);
	const queue = query.value;
	const [edits] = useQueueEdits(project);
	const lanes = queue?.lanes.filter(lane => lane.projectId === project) ?? [];
	const laneIds = new Set(lanes.map(lane => lane.id));
	const items = queue?.items.filter(item => item.projectId === project && laneIds.has(item.laneId)) ?? [];
	const listed = new Set(items.map(item => item.id));
	const missing = queue && !query.error ? edits.filter(edit => !listed.has(edit.item)) : [];
	return <ReadingPane scope={{ project, form: "queue-files" }} label="Queue briefs">
		<section><h1>Queue</h1>
			<QueryState query={query} name="queue briefs" />
			{missing.length > 0 && <section>
				<h2>Unsaved on this phone</h2>
				{missing.map(edit => <button className="task-row" data-anchor={edit.item} key={edit.item} disabled={!client}
					onClick={e => nav.select({ kind: "item", item: edit.item, revision: edit.revision }, e.currentTarget)}>
					<span>Open phone copy · {edit.item}<small>Revision {edit.revision}</small></span>
				</button>)}
			</section>}
			{lanes.map(lane => <section key={lane.id}>
				<h2>{lane.name}</h2>
				<button className="secondary" onClick={() => nav.open({ kind: "brief", lane: lane.id })}>New draft</button>
				{items.filter(item => item.laneId === lane.id).map(item =>
					<button className="task-row" data-anchor={item.id} key={item.id}
						onClick={e => nav.select({ kind: "item", item: item.id, revision: String(item.revision) }, e.currentTarget)}>
						<span>{item.title || item.id}<small>{item.draft ? "Draft" : item.phase} · Revision {item.revision}</small></span>
					</button>)}
			</section>)}
			{queue && !queue.items.length && <p>No briefs in this queue.</p>}
			{queue?.hasMore && <p>Partial list. See all work on Desktop.</p>}
			<button className="secondary" disabled={!client} onClick={query.refresh}>Refresh queue</button>
		</section>
	</ReadingPane>;
}
