import { FileTextIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { HostError, type PairedClient, type Session } from "./client";
import { instance, useLive } from "./discovery";
import { DocumentText, sizeLabel, useEvidence, type Artifact } from "./Evidence";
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

export function Results({ row, host, client, nav }: Props & { nav?: Navigation }) {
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
			{nav && result.references.flatMap(r => [r, ...r.supporting ?? []]).filter(r =>
				r.kind === "proposal" && r.projectId === project).map(ref =>
				<button key={ref.reference} className="secondary"
					onClick={() => nav.open({ kind: "item", item: ref.reference, revision: "" })}>
					Review proposal in Queue · {ref.caption || ref.reference}</button>)}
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
