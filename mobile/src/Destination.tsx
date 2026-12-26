import { useState } from "react";
import { FileComposer } from "./Attachments";
import { ArtifactLinks, useEvidence } from "./Evidence";
import { ChatFiles, Results, WorkflowFiles } from "./FileScreens";
import { HostError, type PairedClient, type Session } from "./client";
import { agent, instance, taskRoute, title, types, useLive, valid, type Task } from "./discovery";
import type { Host } from "./hosts";
import { Tabs, type Detail, type Navigation, type TaskTab } from "./Shell";
import { QueryState, TaskStatus } from "./TaskList";
import { ReadingPane, useView } from "./Workspace";

interface Context { host: Host; project: string; client?: PairedClient }

export function Reference({ host, project, target, reason }: Context & { target?: Detail; reason: string }) {
	const parts = target?.kind === "task" ? [target.sessionId, target.agent !== target.sessionId && target.agent,
		target.tab, target.messageId, target.runId, target.stepId, target.version] :
		target?.kind === "item" ? ["Queue", target.item, target.revision] : [];
	const text = [host.label, host.address, project || "General Chat", ...parts].filter(Boolean).join(" / ");
	return <section>
		<p role="status">{reason}</p>
		<label>Reference · select to copy<textarea readOnly rows={3} value={text} onFocus={e => e.target.select()} /></label>
	</section>;
}

function QueueItem({ target, nav, ...context }: Context & { nav: Navigation; target: Extract<Detail, { kind: "item" }> }) {
	const { project, client } = context;
	const query = useLive(client, project, JSON.stringify([target.item, target.revision]), async (api, signal) => {
		const { body: { item } } = await api.read("getWorkQueueItem", { projectId: project, itemId: target.item }, signal);
		if (item.id !== target.item || item.projectId !== project)
			throw new HostError("getWorkQueueItem", 404);
		return item;
	});
	const latest = query.value;
	const owner = JSON.stringify([target.item, latest?.createdAt]);
	const [editing, remember] = useView<string | undefined>({ project, form: "queue-edit", instance: owner }, "revision", undefined);
	const [savedRevision, setSavedRevision] = useState<string>();
	const revision = latest && String(latest.revision);
	const editable = latest?.draft && latest.state === "pending";
	const conflict = !!editing && (editing !== revision || !editable);
	// A stale link can only show a different revision alongside the
	// explicitly blocked phone copy for this same item instance.
	const item = revision === target.revision || conflict ? latest : undefined;
	const scope = { project, form: "item", instance: target.item, version: target.revision };
	const { open, viewer } = useEvidence(scope, client);
	function advance(next: number, saved: boolean) {
		remember(undefined);
		setSavedRevision(saved ? String(next) : undefined);
		nav.replace({ ...target, revision: String(next) });
	}
	return <ReadingPane scope={scope} label="Work item">
		<QueryState query={query} name="this work item" />
		{savedRevision === target.revision && <p role="status">Draft saved · Revision {target.revision}</p>}
		{item ? <section><h2>{item.title || item.id}</h2><p>{item.draft ? "Draft" : item.outcome || item.phase} · Revision {item.revision}</p>
			<ArtifactLinks text={item.prompt} handle={context.host.handle} open={open} />
			{viewer}
			{(!editable || conflict) && <>
				<p>{item.prompt}</p>{item.attachments?.map(file => <p key={file.path}>{file.name} · {file.bytes} bytes · Saved on host</p>)}
			</>}
			{conflict && <p role="alert">The host item changed. Copy any edits you want to keep from revision {editing} below,
				then discard the phone copy to load the current item.</p>}
			{(editable || conflict) && <FileComposer client={client} handle={context.host.handle} item={item}
				scope={{ project, kind: "queue", owner: item.id, instance: owner, draft: "edit", version: editing ?? target.revision }}
				disabled={!!query.error} onEdit={conflict ? undefined : dirty => remember(dirty ? target.revision : undefined)}
				onSaved={next => advance(next, true)} onDiscard={conflict ? () => advance(item.revision, false) : undefined} />}
		</section> : !query.loading && <Reference {...context} target={target} reason="This revision is unavailable. Check the queue on Desktop." />}
	</ReadingPane>;
}

async function readTask(api: PairedClient, signal: AbortSignal, project: string, target: Task) {
	const sessionId = target.sessionId;
	const missing = new HostError("getSession", 404);
	if (!sessionId) throw missing;
	const { body: { session } } = await api.read("getSession", { sessionId }, signal);
	if (!valid(session) || (session.projectId ?? "") !== project || session.id !== sessionId ||
		session.taskParentId || instance(session) !== target.instance) throw missing;
	let agents: Session[] = [];
	let unavailable = false;
	if (session.kind === "worker") {
		try {
			const { body } = await api.read("listTaskAgents", { sessionId }, signal);
			agents = body.agents.filter(row => valid(row) && row.taskParentId === sessionId && (row.projectId ?? "") === project);
		} catch (error) {
			if (target.agent !== sessionId) throw error;
			unavailable = true;
		}
	}
	const row = target.agent === sessionId ? session :
		agents.find(a => a.id === target.agent && instance(a) === target.agentInstance);
	if (!row) throw missing;
	return { row, agents, unavailable };
}

function Summary({ row }: { row: Session }) {
	return <>
		<dl>
			<dt>Agent</dt><dd>{agent(row)}{row.model && " · " + row.model}</dd>
			<dt>Interface</dt><dd>{row.mode === "chat" ? "Chat" : "Terminal"}</dd>
			{row.taskGroupId && <><dt>Group ID</dt><dd>{row.taskGroupId}</dd></>}
			{row.branch && <><dt>Branch</dt><dd>{row.branch}</dd></>}
			{row.workflowRef && <><dt>Workflow</dt><dd>{row.workflowRef}</dd></>}
			<dt>Updated</dt><dd>{new Date(row.updatedAt).toLocaleString()}</dd>
		</dl>
		{row.taskAgentStopPending && <p>Agent stop pending</p>}
		{row.taskAgentLocked && <p>Agent locked</p>}
		{row.taskCostLimitReached && <p>Cost limit reached</p>}
	</>;
}

function TaskDetail({ target, nav, ...context }: Context & { target: Task; nav: Navigation }) {
	const { project, client, host } = context;
	const key = JSON.stringify([target.sessionId, target.instance, target.agent, target.agentInstance]);
	const query = useLive(client, project, key, (api, signal) => readTask(api, signal, project, target));
	const row = query.value?.row;
	const scope = { project, instance: target.instance, agent: target.agentInstance ?? target.agent, form: target.tab, version: target.version };
	if (!row) return <ReadingPane scope={scope} label="Task details">
		{query.loading || client && !query.error ? <p role="status">Loading task…</p> : <>
			<Reference {...context} target={target} reason={query.error?.status === 404 ?
				"This task or agent is no longer available here. Go back to choose another." :
				"Can’t open this task. Check access on the selected host."} />
			<button disabled={!client} onClick={query.refresh}>Try again</button>
		</>}
	</ReadingPane>;
	const tabs: TaskTab[] = ["Summary"];
	if (row.mode === "chat") tabs.push("Chat");
	if (row.workflowRef) tabs.push("Run");
	if (row.prs.length || row.branchState) tabs.push("Changes");
	if (row.artifactFiles?.length || row.taskType === "planning") tabs.push("Results");
	const fullView = !target.messageId && !target.runId && !target.stepId && !target.version && tabs.includes(target.tab);
	return <>
		{(tabs.length > 1 || !fullView) && <Tabs tabs={tabs} current={target.tab}
			select={tab => nav.replace({ ...target, tab, version: undefined, messageId: undefined, runId: undefined, stepId: undefined })} />}
		<ReadingPane scope={scope} label="Task details">
			<section className="summary">
				<QueryState query={query} name="task details" />
				<div data-anchor="title">
					<small>{row.id} · {row.taskParentId ? "Task agent" : !project ? "General Chat" :
						row.kind === "orchestrator" ? "Orchestrator" : types[row.taskType]}</small>
					<h2>{title(row)}</h2>
					<TaskStatus row={row} />
				</div>
				{!fullView ? <Reference {...context} target={target} reason="Open this reference on Desktop to see the requested view." /> :
					target.tab === "Summary" ? <>
						<Summary row={row} />
						{!row.taskParentId && query.value?.agents.map(child =>
							<button className="secondary" key={instance(child)} data-anchor={instance(child)}
								onClick={() => nav.open(taskRoute(row, {}, child))}>
								{title(child)} · {agent(child)} · <TaskStatus row={child} />
							</button>)}
						{query.value?.unavailable && <p>Task agents unavailable.</p>}
						<Reference host={host} project={project} target={target} reason={row.mode === "chat" ?
							"Open Chat to see recent messages and files." : "Use Desktop to interact with the terminal."} />
					</> : target.tab === "Chat" ? <ChatFiles row={row} host={host} client={client} /> :
					target.tab === "Run" ? <>
						<h2>Workflow</h2><p>{row.workflowRef}</p>
						<WorkflowFiles row={row} host={host} client={client} />
					</> : target.tab === "Results" ? <Results row={row} host={host} client={client} /> : <>
						{row.branchState && <p>{row.branch} · {row.branchState.commits} commits · {row.branchState.behind} behind</p>}
						{row.prs.map(pr => <div key={pr.url} data-anchor={pr.url}>
							<strong className={pr.state === "merged" ? "merged" : ""}>PR #{pr.number} · {pr.state}</strong>
							<p>CI {pr.ci} · Review {pr.review.replaceAll("_", " ")}</p>
						</div>)}
					</>}
				<button className="secondary" disabled={!client || query.loading} onClick={query.refresh}>Refresh details</button>
			</section>
		</ReadingPane>
	</>;
}

export function Destination({ target, nav, manage, ...context }: Context & {
	target: Detail; nav: Navigation; manage: () => void;
}) {
	const [, appearance] = useView({ project: "" }, "appearance", false);
	if (target.kind === "task") return <TaskDetail {...context} target={target} nav={nav} />;
	if (target.kind === "brief") {
		const project = context.project;
		const kind = target.lane ? "queue" : "launch";
		const scope = { project, instance: project, form: kind, version: "1" };
		return <ReadingPane scope={scope} label={target.lane ? "New draft" : "New task"}>
			{target.lane && <small>Lane · {target.lane}</small>}
			<FileComposer client={context.client} handle={context.host.handle} lane={target.lane}
				scope={{ project, instance: project, kind, owner: project, draft: target.lane ?? "new", version: "1" }} />
		</ReadingPane>;
	}
	if (target.kind === "item") return <QueueItem key={target.item} {...context} target={target} nav={nav} />;
	return <ReadingPane scope={{ project: context.project, form: "settings" }} label="Settings">
		<section>
			<h2>Settings</h2>
			<button className="secondary" onClick={() => appearance(true)}>Appearance and spacing</button>
			<p>{context.host.label} · {context.host.address}</p>
			<button className="secondary" onClick={manage}>Manage hosts</button>
		</section>
	</ReadingPane>;
}
