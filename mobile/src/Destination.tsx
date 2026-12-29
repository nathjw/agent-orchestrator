import { restriction } from "./conversation";
import { Reference } from "./Reference";
import { PortalSheets, Sheet, sheetPortal } from "./Surface";
import { QueueList } from "./QueueList";
import { useQueue } from "./useQueue";
import { describe, eligibility, readItem } from "./queue";
import { itemRoute } from "./QueueRow";
import { ItemInfo } from "./ItemInfo";
import { NewTask, PublishedWorkflows } from "./NewTask";
import { useImplementationSwitch } from "./SwitchToImplementation";
import { useTaskRead } from "./taskReview";
import { useEffect, useState } from "react";
import { QueueEditor } from "./QueueEditor";
import { useEvidence, type Artifact } from "./Evidence";
import { Team } from "./Team";
import { hasTaskSettings, TaskSettings } from "./TaskSettings";
import { TaskControls, Usage } from "./TaskControls";
import { Changes } from "./Changes";
import { NewChat } from "./NewChat";
import { Chat } from "./Chat";
import { WorkflowRun } from "./WorkflowRun";
import { ResultReader, Results, useQueueEdits } from "./FileScreens";
import { HostError, type PairedClient, type Session } from "./client";
import { agent, archived, hasChatPin, instance, presentation, supportsTarget, taskRoute, title, types, useLive, valid, type Task } from "./discovery";
import type { Host } from "./hosts";
import type { Entry } from "./inboxModel";
import { WorkspaceIcon } from "./WorkspaceIcon";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { HeaderOptions, ScreenHeader, Views, connection, useChatMenu } from "./Header";
import type { Detail, Navigation, TaskTab } from "./Shell";
import { QueryState, TaskStatus } from "./TaskList";
import { ReadingPane, useAppearance, useView } from "./Workspace";

interface Context { host: Host; project: string; projectLabel?: string; client?: PairedClient }

function QueueItem({ target, nav, ...context }: Context & { nav: Navigation; target: Extract<Detail, { kind: "item" }> }) {
	const { project, client } = context;
	const queue = useQueue(true);
	const mutation = queue?.mutation;
	const query = useLive(client, project, JSON.stringify([target.item, target.revision]), async (api, signal) => ({
		item: await readItem(api, project, target.item, signal), mutation,
	}), { epoch: queue?.epoch });
	// The queue may reconcile first. Its receipt cannot verify an older item.
	const verified = query.verified && query.value?.mutation === mutation;
	const [edits] = useQueueEdits(project);
	const editing = edits.find(edit => edit.item === target.item);
	const [review, requestReview] = useState<number>();
	const [reload, resetEditor] = useState(0);
	const [savedRevision, setSavedRevision] = useState<string>();
	const latest = query.value?.item;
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
	const stale = !verified || !current || !latest || !latest.createdAt || !!(editable && conflict);
	const version = editing?.revision ?? (item ? String(item.revision) : target.revision);
	const scope = { project, form: "item", instance: target.item, version: target.createdAt || target.revision };
	const { open, openSaved, viewer } = useEvidence(scope, client, false,
		{ handle: context.host.handle, item: item ?? undefined, revision: item?.revision ?? 0, refresh: query.refresh });
	const edit = !!target.edit && (item && editable || editing && latest !== undefined);
	function advance(row: NonNullable<typeof item>, saved: boolean) {
		setSavedRevision(saved ? String(row.revision) : undefined);
		// Saving conflicted edits as a separate draft changes the return row.
		const fromCreation = target.fromCreation || (saved && row.id !== target.item);
		nav.replace({ ...target, item: row.id, revision: String(row.revision), createdAt: row.createdAt,
			fromCreation, edit: !saved && eligibility(row).editable });
	}
	return <ReadingPane scope={scope} label="Work item" refreshLabel="item"
		refresh={() => Promise.all([query.refreshIfIdle(), queue?.query.refreshIfIdle()])}>
		{!item && <ScreenHeader title="Work item" state={target.item} />}
		<HeaderOptions more>
			{(editable && item || editing && latest !== undefined) && <button className="ghost" onClick={() => nav.replace({ ...target, edit: true })}>
				{editing ? "Continue phone edits" : "Edit work item"}</button>}
		</HeaderOptions>
		<QueryState query={query} name="this work item" />
		{editable && savedRevision === target.revision && revision === savedRevision && <p role="status">{latest?.draft ? "Draft" : "Pending item"} saved · Revision {target.revision}</p>}
		{item || deleted || replaced ? <section className="summary work-item">
			{(deleted || replaced || conflict) && <div role="alert">
				{deleted ? "This item was deleted on the host." : replaced ? "The host replaced this item." : "The host item changed."}
				{editing ? " Your unsaved phone copy is still available." : " Go back and select a current queue row."}
				{editing && <button className="secondary" onClick={() => nav.replace({ ...target, edit: true })}>Recover phone copy</button>}
			</div>}
			{item && <>
				<ItemInfo preview={openSaved} item={item} nav={nav} stale={stale} scope={scope} handle={context.host.handle} open={open}
					review={() => { requestReview(item.revision); nav.replace({ ...target, edit: true }); }} />
				{viewer}
			</>}
			{edit && <QueueEditor key={version + "/" + reload} reviewOnOpen={review === item?.revision && !!review}
				host={context.host} latest={latest} stale={!verified || !!latest && !latest.createdAt}
				address={{ handle: context.host.handle, scope: { project, kind: "queue", owner: target.item,
					instance: editing?.instance ?? owner, draft: "edit", version } }}
				close={() => {
					requestReview(undefined);
					if (latest) nav.replace({ ...target, edit: false, revision: String(latest.revision), createdAt: latest.createdAt });
					else nav.back();
				}}
				reload={() => {
					requestReview(undefined);
					resetEditor(n => n + 1);
					if (latest) advance(latest, false);
				}} saved={row => advance(row, true)} />}
		</section> : (!query.loading || query.verified) && <>
			<Reference {...context} target={target} reason="This revision is unavailable. Go back to the queue or check the original reference on Desktop." />
			{latest && <button className="secondary" onClick={() => nav.open(itemRoute(latest))}>Open revision {latest.revision}</button>}
		</>}
	</ReadingPane>;
}

async function readTask(api: PairedClient, signal: AbortSignal, project: string, target: Task) {
	const sessionId = target.sessionId;
	const missing = new HostError("getSession", 404);
	if (!sessionId || !target.instance || !target.agent ||
		(target.agent === sessionId ? target.agentInstance !== undefined && target.agentInstance !== target.instance :
			!target.agentInstance)) throw missing;
	const { body: { session } } = await api.read("getSession", { sessionId }, signal);
	if (!valid(session) || (session.projectId ?? "") !== project || session.id !== sessionId ||
		session.taskParentId || instance(session) !== target.instance) throw missing;
	let agents: Session[] = [];
	let unavailable = false;
	if (session.kind === "worker") {
		try {
			const { body } = await api.read("listTaskAgents", { sessionId }, signal);
			agents = body.agents.filter(row => valid(row) && row.taskParentId === sessionId && (row.projectId ?? "") === project);
			unavailable = agents.length !== body.agents.length;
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
	const query = useTaskRead(client, project, key, (api, signal) => readTask(api, signal, project, target));
	const row = query.value?.row;
	const [copy, showCopy] = useState(false);
	const { reply, viewsOpen } = useChatMenu();
	const [settings, showSettings] = useState<{ owner: string; reply?: HTMLTextAreaElement }>();
	const owner = JSON.stringify([host.handle, project, key]);
	const queue = useQueue(!!project && (target.tab === "Results" ||
		!!query.value?.lead.queueOwned && ["Summary", "Details"].includes(target.tab)));
	const related = queue?.view?.items.filter(i => i.leadSessionId === target.sessionId || i.raisedByAgent?.sessionId === row?.id && !!row);
	const results = target.tab === "Results";
	const planning = results && row?.taskType === "planning" && !row.taskParentId;
	const implementation = row?.kind === "worker" && !row.taskParentId && row.taskType === "implementation";
	// Session details do not advertise prior Planning deliveries. Discover
	// them when choosing a view or restoring a Results link.
	const change = useImplementationSwitch({ host, client, row, reply, taskRead: query,
		agents: query.value?.agents ?? [], unavailable: query.value?.unavailable,
		readPlans: planning || implementation && (viewsOpen || results),
		queued: !!related?.some(item => item.leadSessionId === target.sessionId) });
	const history = change.plans;
	const task = history.value;
	const hasHistory = implementation && task?.planningResults?.some(r => !r.current && r.epoch < task.epoch);
	useEffect(() => {
		if (results && row && !row.artifactFiles?.length && row.taskType !== "planning" && !target.result &&
			supportsTarget(target, row) && query.verified && (!implementation || history.verified && !hasHistory)) {
			nav.replace(taskRoute(query.value!.lead, {}, row.taskParentId ? row : undefined));
		}
	}, [results, row, target, query.verified, implementation, history.verified, hasHistory]);
	const scope = { project, instance: target.instance, agent: target.agentInstance ?? target.agent, form: target.tab, version: target.version };
	const resultScope = { project, instance: target.agentInstance ?? target.instance, form: "results", version: target.result?.id };
	const [file, selectFile] = useView<Artifact | undefined>(resultScope, "evidence", undefined);
	const [delivery, selectDelivery] = useView<Artifact | undefined>({ ...resultScope, form: "deliveries" }, "evidence", undefined);
	const selected = file ?? delivery;
	function openFile(next: Artifact) {
		selectFile(next.pinned ? undefined : next);
		selectDelivery(next.pinned ? next : undefined);
	}
	if (!row) return <ReadingPane scope={scope} label="Task details" refreshLabel={results ? "results" : "details"}
		refresh={() => Promise.all([query.refreshIfIdle(), results && history.refreshIfIdle(), queue?.query.refreshIfIdle()])}>
		<ScreenHeader title={target.agent} state={target.tab} />
		{query.loading || client && !query.error ? <p role="status">Loading task…</p> : <>
			<Reference {...context} target={target} reason={query.error?.status === 404 ?
				"This task or agent is no longer available here. Go back to choose another." :
				"Can’t open this task. Check access on the selected host."} />
			<button disabled={!client} onClick={query.refresh}>Try again</button>
		</>}
	</ReadingPane>;
	const { lead, agents, unavailable } = query.value!;
	// File-free tasks can still have response-only deliveries. Keep Results
	// reachable until the host verifies there is no history.
	const unknownHistory = implementation && !row.artifactFiles?.length && !hasHistory && !history.verified;
	const tabs: TaskTab[] = [];
	if (row.mode === "chat") tabs.push("Chat");
	if (lead.workflowRef) tabs.push("Run");
	if (lead.prs.length || lead.branchState || lead.kind === "worker" && lead.taskType === "implementation") tabs.push("Changes");
	if (row.artifactFiles?.length || row.taskType === "planning" || hasHistory || unknownHistory || implementation && results) tabs.push("Results");
	if (lead.kind === "worker") tabs.push("Team", "Details");
	tabs.push("Summary");
	const heading = nav.foldedReply && target.tab !== "Results" || target.tab === "Team" || target.tab === "Details" ? lead : row;
	const fullView = supportsTarget(target, row) && tabs.includes(target.tab) &&
		!(row.taskParentId && (target.tab === "Changes" || target.tab === "Run"));
	const status = presentation(heading);
	const current = nav.foldedReply ? "Chat" : target.tab;
	const recipient = row.taskParentId ? "Child · " + row.id : agent(row);
	const finished = current === "Chat" && row === lead && (archived(row) || row.taskLifecycle === "completed") &&
		restriction(row) === status.label;
	const state = current === "Run" ? [current, lead.workflowRef] : planning ? [current, "Planning"] :
		finished ? [current, status.label, "Read-only"] : [current, heading === row ? recipient : agent(heading), status.label];
	const descriptions: Record<TaskTab, string | undefined> = {
		Chat: recipient, Run: row.taskParentId ? "Lead workflow" : lead.workflowRef,
		Changes: row.taskParentId ? "Lead task" : lead.prs.length === 1 ? "#" + lead.prs[0].number : undefined,
		Team: unavailable ? "Unavailable" : agents.length ? (agents.length + 1) + " participants" : "Lead only", Details: "Usage and controls",
		Results: row.taskType === "planning" ? "Deliveries and files" : hasHistory ? "Plan history and files" :
			!unknownHistory ? "Files" : !client ? "Offline" : history.error ? "Retry plan history" : "Checking plan history…",
		Summary: "Task information",
	};
	function select(tab: TaskTab) {
		if (nav.foldedReply && tab === target.tab) { nav.back(); return; }
		if (tab === "Results" && history.error) history.refresh();
		// Only a deliberate selection can release a deep link.
		const chatPin = hasChatPin(target);
		if (tab === current && (nav.foldedReply || fullView && !target.result && !chatPin)) return;
		const pinned = target.pr || target.result || target.runId || target.stepId || target.version;
		const leadView = row?.taskParentId && (tab === "Run" || tab === "Changes");
		const keepSource = chatPin || leadView || tab === "Team" || tab === "Details" ||
			tab === "Changes" && target.tab === "Chat" || pinned && tab !== target.tab;
		const go = keepSource ? nav.open : nav.replace;
		go(taskRoute(lead, { tab }, row?.taskParentId && !leadView ? row : undefined));
	}
	const configure = hasTaskSettings({ lead, row }) ? () => showSettings({ owner, reply }) : undefined;
	const tools = <>
		<button className="ghost" onClick={() => showCopy(true)}>Copy task reference</button>
	</>;
	const recovery = <Reference {...context} target={target} />;
	return <>
		<ScreenHeader compact title={title(heading)} state={state.join(" · ")}
			info={<small>{row.taskParentId && <>{heading === row ? "Task · " + title(lead) + " · " + lead.id :
				"Child · " + title(row) + " · " + row.id}<br /></>}
				{current} · {heading.taskParentId ? "Child" : "Lead"} · {agent(heading)} · {heading.id} · {status.label}</small>}>
			<Views label="Task view" tabs={tabs} current={current} select={select} descriptions={descriptions}>
				{row.taskParentId && <button className="ghost" onClick={() => nav.replace(taskRoute(lead))}>
					Return to lead<small>{agent(lead)} · {lead.id}</small></button>}
			</Views>
			<HeaderOptions more>
				{change.action}
				{configure && <button className="ghost" onClick={configure}>Task settings</button>}
				{tools}
			</HeaderOptions>
		</ScreenHeader>
		{/* Header commands stay available when a cover preview hides the task pane. */}
		{sheetPortal(<>
			{change.sheet}
			{configure && <TaskSettings key={owner} open={change.switched || settings?.owner === owner}
				switched={change.switched ? change.receipt ? "Switched to Implementation" : "This task is now Implementation" : undefined}
				reply={change.intent?.reply ?? settings?.reply} close={() => { showSettings(undefined); change.close(); }}
				lead={lead} row={row} client={client} stale={!query.verified} refreshTask={query.refresh} nav={nav} />}
			{copy && <Sheet title="Copy task reference" small close={() => showCopy(false)}>{recovery}</Sheet>}
		</>)}
		{fullView && target.tab === "Changes" ? <>
			<QueryState query={query} name="task details" />
			<Changes recovery={recovery} key={key} lead={row} client={client} nav={nav} handle={host.handle} stale={!query.verified} refreshTask={query.refreshIfIdle} />
		</> : fullView && target.tab === "Run" ? <>
			<QueryState query={query} name="task details" />
			<WorkflowRun key={key} lead={row} agents={agents} nav={nav} host={host} client={client}
				target={target} readTask={query.refreshIfIdle} refreshTask={query.refresh} taskVerified={query.verified} />
		</> : fullView && target.tab === "Chat" ? <PortalSheets.Provider value={{}}>
			<QueryState query={query} name="task details" />
			<Chat refreshTask={query.refreshIfIdle} key={JSON.stringify([key, target.messageId, target.turnId, target.conversationId])}
				row={row} lead={lead} handle={host.handle} client={client} stale={!query.verified}
				nav={nav} readOnlyHeader={finished} recovery={recovery} conversationId={target.conversationId}
				messageId={target.messageId} turnId={target.turnId} />
		</PortalSheets.Provider> : <ReadingPane scope={scope} label="Task details" refreshLabel={results ? "results" : "details"}
		refresh={() => Promise.all([query.refreshIfIdle(), results && history.refreshIfIdle(), queue?.query.refreshIfIdle()])}>
			<section className="summary">
				<QueryState query={query} name="task details" />
				{fullView && target.tab === "Summary" && <>
					<div data-anchor="title">
						<small>{row.id} · {row.taskParentId ? "Task agent" : !project ? "General Chat" :
							row.kind === "orchestrator" ? "Orchestrator" : types[row.taskType]} · </small><TaskStatus row={row} />
					</div>
					<Summary row={row} />
					{row.mode !== "chat" && <p>Use Desktop to interact with the terminal.</p>}
				</>}
				{fullView && target.tab === "Details" && <>
					<TaskControls configure={configure} key={target.instance} lead={lead} client={client} stale={!query.verified} />
					{lead.mode !== "chat" && <p>Use Desktop to interact with the terminal.</p>}
					{lead.taskGroupId && <button className="secondary" onClick={() => nav.open({
						kind: "settings", page: "usage", group: lead.taskGroupId,
					})}>Group usage · {lead.taskGroupId}</button>}
					{lead.workflowRef && <button className="secondary" onClick={() => nav.open(taskRoute(lead, { tab: "Run" }))}>
						Workflow run · {lead.workflowRef}</button>}
				</>}
				{fullView && !planning && ["Details", "Summary", "Results"].includes(target.tab) && related?.map(item =>
					<button key={item.id} className="secondary" onClick={() => nav.open(itemRoute(item))}>
						{item.leadSessionId === target.sessionId ? "View queue item" : "Review proposal"} · {item.title || item.id}
						{target.tab === "Results" && " · " + describe(item, !!queue?.view?.queue.running).phase}
					</button>)}
				{!fullView ? <Reference {...context} target={target} reason="Open this reference on Desktop to see the requested view." /> :
					target.tab === "Team" ? unavailable ? <p role="alert">Task agents unavailable.</p> :
						<Team handle={host.handle} lead={lead} agents={agents} nav={nav} client={client} /> :
					target.tab === "Summary" ? <>
						{row.mode === "chat" && row.status === "needs_input" && <button onClick={() =>
							nav.open(taskRoute(lead, { tab: "Chat" }, row.taskParentId ? row : undefined))}>Review request in Chat</button>}
						{!row.taskParentId && agents.map(child =>
							<button className="secondary" key={instance(child)} data-anchor={instance(child)}
								onClick={() => nav.open(taskRoute(row, {}, child))}>
								{title(child)} · {agent(child)} · <TaskStatus row={child} />
							</button>)}
						{unavailable && <p>Task agents unavailable.</p>}
					</> :
					target.tab === "Results" ? <Results open={openFile} switchAction={change.action}
						query={history} recovery={recovery} row={row} host={host} client={client} nav={nav}
						refreshTask={query.refresh} stale={!query.verified} agents={agents}
						teamBlocked={unavailable || agents.some(a => a.taskAgentLocked || a.taskAgentStopPending)} /> : null}
				{fullView && (target.tab === "Summary" || target.tab === "Details") && <div className="task-utilities">{tools}</div>}
			</section>
		</ReadingPane>}
		{fullView && target.tab === "Results" && selected &&
			<ResultReader {...{ row, lead, host, client, nav }} stale={!query.verified} file={selected}
				select={file ? selectFile : selectDelivery} />}
	</>;
}

export function Destination({ target, nav, manage, requests, ...context }: Context & {
	target: Detail; nav: Navigation; manage: () => void; requests?: Entry[];
}) {
	if (target.kind === "newChat") return context.project === "" ? <NewChat host={context.host} client={context.client} nav={nav} /> : null;
	if (target.kind === "task") return <TaskDetail key={JSON.stringify([context.host.handle, context.project, target.instance, target.agent, target.agentInstance])}
		{...context} target={target} nav={nav} />;
	if (target.kind === "brief") {
		const project = context.project;
		if (target.lane === undefined) return <NewTask key={target.origin} {...context} nav={nav} origin={target.origin} />;
		const draft = target.origin || target.lane || "new";
		return <QueueEditor key={draft} host={context.host} lane={target.lane} close={nav.back}
			address={{ handle: context.host.handle, scope: { project, instance: project, kind: "queue", owner: project, draft, version: "1" } }}
			saved={row => nav.replace({ kind: "item", fromCreation: true, item: row.id, createdAt: row.createdAt, revision: String(row.revision) })} />;
	}
	if (target.kind === "item") return <QueueItem key={target.item} {...context} target={target} nav={nav} />;
	if (target.page === "queue") return <QueueList nav={nav} />;
	if (target.page === "workflows") return <PublishedWorkflows {...context} nav={nav} />;
	if (target.page === "usage") return <ReadingPane scope={{ project: context.project, form: "usage", version: target.group }} label="Usage & limits">
		<Usage requests={requests} group={target.group} client={context.client} project={context.project} nav={nav} />
	</ReadingPane>;
	return <Settings host={context.host} project={context.project} manage={manage} />;
}

function Settings({ host, project, manage }: Context & { manage: () => void }) {
	const [, appearance] = useView({ project: "" }, "appearance", false);
	const { theme, compact, setCompact } = useAppearance();
	const version = document.querySelector<HTMLMetaElement>('meta[name="ao-version"]')?.content;
	const commit = document.querySelector<HTMLMetaElement>('meta[name="ao-commit"]')?.content;
	return <ReadingPane scope={{ project, form: "settings" }} label="Settings">
		<ScreenHeader title="Settings" />
		<section className="preferences">
			<h3>Display</h3>
			<button className="task-row" onClick={() => appearance(true)}>
				<WorkspaceIcon name="display" /><span><strong>Appearance</strong><small>{theme === "light" ? "Light" : "Dark"}</small></span>
				<ChevronIcon direction="right" />
			</button>
			<label className="choice"><WorkspaceIcon name="settings" /><span>Compact spacing</span>
				<input type="checkbox" checked={compact} onChange={() => setCompact(!compact)} />
			</label>
			<h3>Connections</h3>
			<button className="task-row manage-hosts" onClick={manage}>
				<WorkspaceIcon name="server" /><span><strong>Manage hosts</strong><small>{host.label} · {connection(host)}</small></span>
				<ChevronIcon direction="right" />
			</button>
			<h3>About</h3>
			<p>Agent Orchestrator · Android {version ?? "development build"}</p>
			{commit && <small>Source commit <code>{commit}</code></small>}
		</section>
	</ReadingPane>;
}
