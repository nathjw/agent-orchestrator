import { QueueList } from "./QueueList";
import { useQueue } from "./useQueue";
import { describe, eligibility, readItem } from "./queue";
import { itemRoute } from "./QueueRow";
import { ItemInfo } from "./ItemInfo";
import { NewTask, PublishedWorkflows } from "./NewTask";
import { useState } from "react";
import { QueueEditor } from "./QueueEditor";
import { ArtifactLinks, useEvidence } from "./Evidence";
import { Team } from "./Team";
import { TaskControls, Usage } from "./TaskControls";
import { Changes } from "./Changes";
import { Chat } from "./Chat";
import { WorkflowRun } from "./WorkflowRun";
import { Results, useQueueEdits } from "./FileScreens";
import { HostError, type PairedClient, type Session } from "./client";
import { agent, instance, presentation, taskRoute, title, types, useLive, valid, type Task } from "./discovery";
import type { Host } from "./hosts";
import { HeaderOptions, ScreenHeader, Views } from "./Header";
import type { Detail, Navigation, TaskTab } from "./Shell";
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
	const queue = useQueue(true);
	const query = useLive(client, project, JSON.stringify([target.item, target.revision]), (api, signal) =>
		readItem(api, project, target.item, signal), { epoch: queue?.epoch });
	const [edits] = useQueueEdits(project);
	const editing = edits.find(edit => edit.item === target.item);
	const [review, requestReview] = useState<number>();
	const [savedRevision, setSavedRevision] = useState<string>();
	const latest = query.value;
	const deleted = latest === null;
	const owner = JSON.stringify([target.item, latest?.createdAt]);
	const revision = latest && String(latest.revision);
	const editable = latest && eligibility(latest).editable;
	const replaced = !!latest && (!!editing && editing.instance !== owner ||
		!!target.createdAt && target.createdAt !== latest.createdAt);
	const conflict = !!editing && latest !== undefined && (replaced || editing.revision !== revision || !editable);
	// A list selection follows the same item instance as its phase changes.
	// A pinned revision link still requires the exact requested revision.
	const live = !target.revision || !!target.createdAt && target.createdAt === latest?.createdAt;
	const current = live || revision === target.revision;
	const item = !replaced && (current || conflict) ? latest : undefined;
	// A conflicting phone copy blocks edits, but the current host run can still be stopped.
	const stale = !!query.error || !!query.loading || !current || !!(editable && conflict);
	const version = editing?.revision ?? (item ? String(item.revision) : target.revision);
	const scope = { project, form: "item", instance: target.item, version: target.createdAt || target.revision };
	const { open, openSaved, viewer } = useEvidence(scope, client, false,
		{ handle: context.host.handle, item: item ?? undefined, revision: item?.revision ?? 0, refresh: query.refresh });
	const edit = !!target.edit && (item && editable || editing && latest !== undefined);
	function advance(row: NonNullable<typeof item>, saved: boolean) {
		setSavedRevision(saved ? String(row.revision) : undefined);
		nav.replace({ kind: "item", item: row.id, revision: String(row.revision), createdAt: row.createdAt, edit: !saved && eligibility(row).editable });
	}
	return <ReadingPane scope={scope} label="Work item">
		<ScreenHeader title="Work item" state={item ? describe(item, !!queue?.view?.queue.running).phase + " · " + item.id : target.item}>
			<HeaderOptions more><button className="ghost" disabled={!client || query.loading}
				onClick={queue?.refresh ?? query.refresh}>Refresh item</button></HeaderOptions>
		</ScreenHeader>
		<QueryState query={query} name="this work item" />
		{editable && savedRevision === target.revision && revision === savedRevision && <p role="status">{latest?.draft ? "Draft" : "Pending item"} saved · Revision {target.revision}</p>}
		{item || deleted || replaced ? <section className="summary">
			{(editable && item || editing) && <button className="secondary" onClick={() => nav.replace({ ...target, edit: true })}>
				{editing ? "Continue phone edits" : "Edit work item"}</button>}
			{item && <>
				<ItemInfo preview={openSaved} item={item} nav={nav} stale={stale} showBrief
					review={() => { requestReview(item.revision); nav.replace({ ...target, edit: true }); }} />
				<ArtifactLinks text={item.prompt} handle={context.host.handle} open={open} />
				{viewer}
			</>}
			{(deleted || conflict) && <p role="alert">
				{deleted ? "This item was deleted on the host." : replaced ? "The host replaced this item." : "The host item changed."}
				{conflict && " Your unsaved phone copy is still available."}
			</p>}
			{edit && <QueueEditor key={version} reviewOnOpen={review === item?.revision && !!review} host={context.host} latest={latest} stale={!!query.error || !!query.loading}
				address={{ handle: context.host.handle, scope: { project, kind: "queue", owner: target.item,
					instance: editing?.instance ?? owner, draft: "edit", version } }}
				close={() => {
					requestReview(undefined);
					if (latest) nav.replace({ ...target, edit: false, revision: String(latest.revision), createdAt: latest.createdAt });
					else nav.back();
				}}
				reload={() => latest && advance(latest, false)} saved={row => advance(row, true)} />}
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
	return { row, lead: session, agents, unavailable };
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
	const queue = useQueue(!!project && (target.tab === "Results" ||
		!!query.value?.lead.queueOwned && ["Summary", "Details"].includes(target.tab)));
	const related = queue?.view?.items.filter(i => i.leadSessionId === target.sessionId || i.raisedByAgent?.sessionId === row?.id && !!row);
	const scope = { project, instance: target.instance, agent: target.agentInstance ?? target.agent, form: target.tab, version: target.version };
	if (!row) return <ReadingPane scope={scope} label="Task details">
		<ScreenHeader title={target.agent} state={target.tab} />
		{query.loading || client && !query.error ? <p role="status">Loading task…</p> : <>
			<Reference {...context} target={target} reason={query.error?.status === 404 ?
				"This task or agent is no longer available here. Go back to choose another." :
				"Can’t open this task. Check access on the selected host."} />
			<button disabled={!client} onClick={query.refresh}>Try again</button>
		</>}
	</ReadingPane>;
	const planning = target.tab === "Results" && row.taskType === "planning" && !row.taskParentId;
	const tabs: TaskTab[] = ["Summary"];
	if (row.mode === "chat") tabs.push("Chat");
	if (query.value?.lead.kind === "worker") tabs.push("Team", "Details");
	if (row.workflowRef && !row.taskParentId) tabs.push("Run");
	if (!row.taskParentId && (row.prs.length || row.branchState || row.kind === "worker" && row.taskType === "implementation")) tabs.push("Changes");
	if (row.artifactFiles?.length || row.taskType === "planning") tabs.push("Results");
	const heading = nav.foldedReply || target.tab === "Team" || target.tab === "Details" ? query.value!.lead : row;
	const fullView = (!target.messageId || target.tab === "Chat") && !target.runId && !target.stepId && !target.version && tabs.includes(target.tab);
	const status = presentation(heading);
	function select(tab: TaskTab) {
		// A compact reply is still attached to the pinned evidence behind it.
		if (nav.foldedReply && tab === target.tab) { nav.back(); return; }
		// Reopening Results explicitly releases a previous Inbox delivery pin.
		if (tab === current && (nav.foldedReply || fullView && !target.result)) return;
		const go = tab === "Team" || tab === "Details" || tab === "Changes" && target.tab === "Chat" ? nav.open : nav.replace;
		go({ ...target, tab, gateRevision: undefined, evidence: undefined, pr: undefined, result: undefined,
			turnId: undefined, version: undefined, messageId: undefined, runId: undefined, stepId: undefined });
	}
	const current = nav.foldedReply ? "Chat" : target.tab;
	return <>
		<ScreenHeader title={title(heading)} state={[current, agent(heading), status.label].join(" · ")}
			info={<small>{heading.id} · {agent(heading)} · {status.label}</small>}>
			<Views label="Task view" tabs={tabs} current={current} select={select} />
			<HeaderOptions more><button className="ghost" disabled={!client || query.loading}
				onClick={query.refresh}>Refresh details</button></HeaderOptions>
		</ScreenHeader>
		{fullView && target.tab === "Changes" ? <>
			<QueryState query={query} name="task details" />
			<Changes key={key} lead={row} client={client} nav={nav} handle={host.handle} stale={!!query.error} refreshTask={query.refresh} />
		</> : target.tab === "Run" && tabs.includes("Run") ? <>
			<QueryState query={query} name="task details" />
			<WorkflowRun key={key} lead={row} agents={query.value!.agents} nav={nav} host={host} client={client}
				target={target} refreshTask={query.refresh} stale={!!query.error || !!query.loading} />
		</> : fullView && target.tab === "Chat" ? <>
			<QueryState query={query} name="task details" />
			<Chat key={JSON.stringify([key, target.messageId, target.turnId])} row={row} lead={query.value!.lead} handle={host.handle} client={client} stale={!!query.error}
				nav={nav} messageId={target.messageId} turnId={target.turnId} />
		</> : <ReadingPane scope={scope} label="Task details">
			<section className="summary">
				<QueryState query={query} name="task details" />
				<div data-anchor="title">
					<small>{heading.id} · {heading.taskParentId ? "Task agent" : !project ? "General Chat" :
						heading.kind === "orchestrator" ? "Orchestrator" : types[heading.taskType]}</small>
					{!planning && target.tab !== "Details" && target.tab !== "Team" && <TaskStatus row={row} />}
				</div>
				{["Details", "Summary", "Results"].includes(target.tab) && related?.filter(item =>
					!planning || item.leadSessionId === target.sessionId).map(item =>
					<button key={item.id} className="secondary" onClick={() => nav.open(itemRoute(item))}>
						{item.leadSessionId === target.sessionId ? "View queue item" : "Review proposal"} · {item.title || item.id}
						{target.tab === "Results" && " · " + describe(item, !!queue?.view?.queue.running).phase}
					</button>)}
				{!fullView ? <Reference {...context} target={target} reason="Open this reference on Desktop to see the requested view." /> :
					target.tab === "Team" ? query.value?.unavailable ? <p role="alert">Task agents unavailable.</p> :
						<Team lead={query.value!.lead} agents={query.value!.agents} nav={nav} client={client} /> :
					target.tab === "Details" ? <TaskControls key={target.instance} lead={query.value!.lead} client={client} stale={!!query.error} /> :
					target.tab === "Summary" ? <>
						<Summary row={row} />
						{row.mode === "chat" && row.status === "needs_input" && <button onClick={() =>
							nav.open(taskRoute(query.value!.lead, { tab: "Chat" }, row.taskParentId ? row : undefined))}>Review request in Chat</button>}
						{!row.taskParentId && query.value?.agents.map(child =>
							<button className="secondary" key={instance(child)} data-anchor={instance(child)}
								onClick={() => nav.open(taskRoute(row, {}, child))}>
								{title(child)} · {agent(child)} · <TaskStatus row={child} />
							</button>)}
						{query.value?.unavailable && <p>Task agents unavailable.</p>}
						<Reference host={host} project={project} target={target} reason={row.mode === "chat" ?
							"Open Chat to see recent messages and files." : "Use Desktop to interact with the terminal."} />
					</> :
					target.tab === "Results" ? <Results row={row} host={host} client={client} nav={nav}
						refreshTask={query.refresh} stale={!!query.error || !!query.loading || !!query.value?.unavailable ||
							!!query.value?.agents.some(a => a.taskAgentLocked || a.taskAgentStopPending)} /> : null}
			</section>
		</ReadingPane>}
	</>;
}

export function Destination({ target, nav, manage, ...context }: Context & {
	target: Detail; nav: Navigation; manage: () => void;
}) {
	const [, appearance] = useView({ project: "" }, "appearance", false);
	if (target.kind === "task") return <TaskDetail {...context} target={target} nav={nav} />;
	if (target.kind === "brief") {
		const project = context.project;
		if (target.lane === undefined) return <NewTask key={target.origin} {...context} nav={nav} origin={target.origin} />;
		const draft = target.origin || target.lane || "new";
		return <QueueEditor key={draft} host={context.host} lane={target.lane} close={nav.back}
			address={{ handle: context.host.handle, scope: { project, instance: project, kind: "queue", owner: project, draft, version: "1" } }}
			saved={row => nav.replace({ kind: "item", item: row.id, createdAt: row.createdAt, revision: String(row.revision) })} />;
	}
	if (target.kind === "item") return <QueueItem key={target.item} {...context} target={target} nav={nav} />;
	if (target.page === "queue") return <QueueList nav={nav} />;
	if (target.page === "workflows") return <PublishedWorkflows {...context} nav={nav} />;
	if (target.page === "usage") return <ReadingPane scope={{ project: context.project, form: "usage", version: target.group }} label="Usage & limits">
		<Usage group={target.group} client={context.client} project={context.project} nav={nav} />
	</ReadingPane>;
	const version = document.querySelector<HTMLMetaElement>('meta[name="ao-version"]')?.content;
	const commit = document.querySelector<HTMLMetaElement>('meta[name="ao-commit"]')?.content;
	return <ReadingPane scope={{ project: context.project, form: "settings" }} label="Settings">
		<section>
			<ScreenHeader title="Settings" />
			<button className="secondary" onClick={() => appearance(true)}>Appearance and spacing</button>
			<p>{context.host.label} · {context.host.address}</p>
			<button className="secondary" onClick={manage}>Manage hosts</button>
			<h3>About</h3>
			<p>Agent Orchestrator · Android {version ?? "development build"}</p>
			{commit && <small>Source commit <code>{commit}</code></small>}
		</section>
	</ReadingPane>;
}
