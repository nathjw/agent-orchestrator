import { CodexLoginEntry } from "./CodexLogin";
import { DaemonUpdateEntry } from "./DaemonUpdates";
import { AutomationDetail } from "./Automations";
import { AgentActions } from "./AgentActions";
import { capitalise, Disclosure, ExecutionFacts, Fact, join } from "./WorkFacts";
import logo from "../../frontend/assets/ao-logo.svg";
import { Activity, Bot, ChevronRight, Clock, Copy, GitBranch, GitPullRequest, Hash, ListChecks,
	MessageSquare, Moon, Pencil, Settings2, Sun, Users, Workflow } from "lucide-react";
import { useLocalClock } from "./ChatTime";
import { SettingSwitch } from "./SettingSwitch";
import { restriction } from "./conversation";
import { Reference } from "./Reference";
import { PortalSheets, Sheet, sheetPortal } from "./Surface";
import { QueueList } from "./QueueList";
import { useQueue } from "./useQueue";
import { describe, eligibility, readItem, readQueue, type Queue } from "./queue";
import { matchesItem } from "./queueNotice";
import type { RemoveItem } from "./queueActions";
import { itemRoute } from "./QueueRow";
import { ItemInfo } from "./ItemInfo";
import { NewTask, PublishedWorkflows } from "./NewTask";
import { useImplementationSwitch } from "./SwitchToImplementation";
import { useTaskRead } from "./taskReview";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { QueueEditor } from "./QueueEditor";
import { useEvidence, type Artifact } from "./Evidence";
import { ReviewCopies, ReviewerLine } from "./ReviewerRows";
import { reviewsApply, useReviews } from "./reviewers";
import { Team } from "./Team";
import { hasTaskSettings, TaskSettings } from "./TaskSettings";
import { returning } from "./finishReview";
import type { Receipt } from "./lifecycle";
import { RenameSession } from "./RenameSession";
import { TaskControls } from "./TaskControls";
import { Changes } from "./Changes";
import { NewChat } from "./NewChat";
import { Chat } from "./Chat";
import { WorkflowRun } from "./WorkflowRun";
import { ResultReader, Results, useQueueEdits } from "./FileScreens";
import { HostError, type PairedClient, type Session } from "./client";
import { agent, archived, hasChatPin, instance, presentation, supportsTarget, taskRoute, title, types, useLive, valid, type Task } from "./discovery";
import type { Host } from "./hosts";
import { entryKey, type InboxQuery } from "./inboxModel";
import { WorkspaceIcon } from "./WorkspaceIcon";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { HeaderOptions, ScreenHeader, Views, connection, useChatMenu } from "./Header";
import { QueryProgress, TaskReads, useDelayedNotice } from "./Status";
import { useWideTask } from "./window";
import { TaskOverview, TaskRail } from "./TaskOverview";
import { TaskFeedback, type Detail, type Navigation, type TaskTab } from "./Shell";
import { QueryState, TaskStatus } from "./TaskList";
import { itemScope, ReadingPane, useAppearance, useView, type Scope } from "./Workspace";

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
	// A stream notification can deliver the 404 before our write reply.
	// Keep the reviewed copy read-only until this route's exact request settles.
	const removal = queue?.removal;
	const observed = query.value?.item;
	const receipt = queue?.notice;
	useLayoutEffect(() => {
		if (receipt && observed !== undefined && !matchesItem(receipt, observed, verified))
			queue?.setNotice(undefined);
	}, [receipt, verified, observed, queue?.setNotice]);
	const pending = removal && removal.client === client && removal.target === target ? removal.item : undefined;
	const latest = observed === null && pending ? pending : observed;
	useLayoutEffect(() => {
		if (removal && observed && observed.id === removal.item.id &&
			(observed.createdAt !== removal.item.createdAt || observed.revision > removal.item.revision))
			removal.invalidate();
	}, [observed, removal]);
	async function remove(change: RemoveItem) {
		const receipt = await queue?.remove(change, target);
		if (receipt) nav.removed(receipt);
	}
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
	const stale = !!pending || !verified || !current || !latest || !latest.createdAt || !!(editable && conflict);
	const version = editing?.revision ?? (item ? String(item.revision) : target.revision);
	const scope = itemScope(project, target);
	const { open, openSaved, downloadSaved, viewer } = useEvidence(scope, client, false,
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
			{(editable && item || editing && latest !== undefined) && <button className="ghost" disabled={!!pending} onClick={() => nav.replace({ ...target, edit: true })}>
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
				<ItemInfo remove={remove} preview={openSaved} download={downloadSaved} item={item} nav={nav} stale={stale} scope={scope} handle={context.host.handle} open={open}
					review={() => { requestReview(item.revision); nav.replace({ ...target, edit: true }); }} />
				{viewer}
			</>}
			{edit && <QueueEditor key={version + "/" + reload} reviewOnOpen={review === item?.revision && !!review}
				host={context.host} latest={latest} stale={!verified || !!latest && !latest.createdAt}
				itemFailed={!!query.error || !!latest && !latest.createdAt}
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

function TaskFacts({ row }: { row: Session }) {
	const time = useLocalClock();
	const updated = new Date(row.updatedAt);
	return <>
		<h3 data-anchor="title">{row.taskParentId ? "Task agent" : !row.projectId ? "General Chat" :
			row.kind === "orchestrator" ? "Orchestrator" : "Task"}</h3>
		<ExecutionFacts>
			<Fact anchor="status" name="Status" icon={Activity}><TaskStatus row={row} /></Fact>
			<Fact anchor="agent" name="Agent" icon={Bot}>{join(agent(row), row.model)}</Fact>
			{row.workflowRef && <Fact anchor="workflow" name="Workflow" icon={Workflow}>{row.workflowRef}</Fact>}
			{row.branch && <Fact anchor="branch" name="Branch" icon={GitBranch}>{row.branch}</Fact>}
			{row.prs.map(pr => <Fact key={pr.url || pr.number} anchor={"pr-" + (pr.url || pr.number)} name="Pull request" icon={GitPullRequest}>
				<span className={pr.state === "merged" ? "merged" : undefined}>#{pr.number} · {capitalise(pr.state || "unknown")}</span>
				{pr.review && pr.review !== "none" && " · " + capitalise(pr.review.replaceAll("_", " "))}
				{pr.ci && <> · <span className={"ci-" + pr.ci}>{capitalise(pr.ci)}</span></>}
			</Fact>)}
			{Number.isFinite(updated.valueOf()) && <Fact anchor="updated" name="Updated" icon={Clock}>
				<time dateTime={row.updatedAt}>{updated.toDateString() !== new Date().toDateString() && time.date.format(updated) + " "}
					{time.clock.format(updated)}</time>
			</Fact>}
		</ExecutionFacts>
		{row.taskAgentStopPending && <p>Agent stop pending</p>}
		{row.taskAgentLocked && <p>Agent locked</p>}
		{row.taskCostLimitReached && <p>Cost limit reached</p>}
	</>;
}

function TechnicalFacts({ scope, row, lead, agents, nav }: {
	scope: Scope; row: Session; lead: Session; agents: Session[]; nav: Navigation;
}) {
	const [technical, showTechnical] = useView(scope, "technical", false);
	return <Disclosure technical anchor="technical" open={technical} toggle={() => showTechnical(!technical)}>
		<div className="session-references">
			<dl className="review-facts">
				<Fact anchor="interface" name="Interface" icon={MessageSquare}>{row.mode === "chat" ? "Chat" : "Terminal"}</Fact>
				<Fact anchor="session" name="Session" icon={Hash}>{row.id}</Fact>
				{row.taskType && <Fact anchor="task-type" name="Task type" icon={ListChecks}>{types[row.taskType]}</Fact>}
				{row.taskGroupId && <Fact anchor="group-id" name="Group ID" icon={Hash}>{row.taskGroupId}</Fact>}
			</dl>
			{lead.workflowRef && <button data-anchor="workflow-run" data-destination={lead.workflowRef}
				aria-label={"Workflow run · " + lead.workflowRef}
				onClick={event => nav.open(taskRoute(lead, { tab: "Run" }), event.currentTarget)}>
				<Workflow aria-hidden /><span>Workflow run{lead.workflowRef !== row.workflowRef && " · " + lead.workflowRef}</span>
				<ChevronRight aria-hidden />
			</button>}
			{!row.taskParentId && agents.map(child =>
				<button key={instance(child)} data-anchor={instance(child)} data-destination={instance(child)}
					onClick={event => nav.open(taskRoute(row, {}, child), event.currentTarget)}>
					<Bot aria-hidden /><span>{title(child)}
						<small>{join(title(child) !== child.id && child.id, agent(child))} · <TaskStatus row={child} /></small>
					</span><ChevronRight aria-hidden />
				</button>)}
		</div>
	</Disclosure>;
}

// A proposal's author isn't its owner. A queue summary names the lead but
// doesn't carry a session creation time, so bind it to a fresh lead read.
export function owningItem(queue: Queue | undefined, lead: Session) {
	if (!lead.projectId || queue?.queue.projectId !== lead.projectId || lead.taskParentId) return;
	const owners = queue.items.filter(i => i.leadSessionId === lead.id && i.projectId === lead.projectId);
	if (owners.length !== 1) return;
	const [item] = owners;
	const created = Date.parse(lead.createdAt);
	if (!item.id || item.draft || !Number.isSafeInteger(item.revision) || item.revision < 1 ||
		!(Date.parse(item.createdAt) <= created) || item.completedAt && !(Date.parse(item.completedAt) >= created)) return;
	return item;
}

function QueueLink({ lead, client, nav, target }: { lead: Session; client?: PairedClient; nav: Navigation; target: Task }) {
	const queue = useQueue();
	const item = queue?.query.verified && !queue.busy && queue.query.value?.mutation === queue.mutation && owningItem(queue.view, lead);
	const [error, report] = useState(false);
	const checking = useRef<AbortController | undefined>(undefined);
	useLayoutEffect(() => () => { checking.current?.abort(); checking.current = undefined; }, [client, target]);
	async function open() {
		const project = lead.projectId;
		if (!project || !item || !client || checking.current) return;
		const controller = checking.current = new AbortController();
		const { signal } = controller;
		const continuity = client.continuity;
		report(false);
		try {
			const [fresh, task] = await Promise.all([readQueue(client, project, signal), readTask(client, signal, project, target)]);
			if (signal.aborted || client.signal.aborted) return;
			const owner = owningItem(fresh, task.lead);
			if (client.continuity !== continuity || !owner || owner.id !== item.id || owner.createdAt !== item.createdAt ||
				lead.queueOwned && !task.lead.queueOwned) throw new Error();
			nav.open(itemRoute(owner));
		} catch {
			if (!signal.aborted) { report(true); queue?.refresh(); }
		} finally {
			if (checking.current === controller) checking.current = undefined;
		}
	}
	return <>
		{item && <HeaderOptions more section="queue">
			<button className="ghost" onClick={open}><ListChecks />View queue item
				<small>{describe(item, !!queue?.view?.queue.running).phase}</small></button>
		</HeaderOptions>}
		{error && <TaskFeedback><p role="alert">The linked work item changed or couldn’t be verified. Check the work queue.</p></TaskFeedback>}
	</>;
}

function TaskDetail({ target, nav, inbox, ...context }: Context & { target: Task; nav: Navigation; inbox?: InboxQuery }) {
	const { project, client, host } = context;
	// A complete omission retires this pin immediately. Only a verified
	// match can reopen it, even if a later read fails or covers fewer pages.
	const pin = target.request?.key;
	const [withdrawnPin, remember] = useState<string>();
	const present = pin && inbox?.currentRows?.some(e => entryKey(e) === pin);
	const withdrawn = !!pin && !present && (inbox?.complete || withdrawnPin === pin);
	useLayoutEffect(() => {
		if (pin && (present || inbox?.complete)) remember(present ? undefined : pin);
	}, [pin, present, inbox?.complete]);
	const key = JSON.stringify([target.sessionId, target.instance, target.agent, target.agentInstance]);
	const query = useTaskRead(client, project, key, (api, signal) => readTask(api, signal, project, target));
	const row = query.value?.row;
	const [saved] = useView<Receipt | undefined>({ project, instance: target.instance, form: "task-finish" }, "receipt", undefined);
	const transition = saved?.retryOnly ? undefined : saved;
	const [copy, showCopy] = useState(false);
	const { reply, viewsOpen, moreOpen } = useChatMenu();
	const reviewerRoute = target.reviewer !== undefined;
	const reviewLead = query.value?.lead;
	const relevant = reviewsApply(reviewLead);
	const reviews = useReviews(relevant && (viewsOpen || reviewerRoute || target.tab === "Team") ? client : undefined, reviewLead);
	const reviewer = target.reviewer && reviews.value?.members.get(target.reviewer);
	const [renaming, rename] = useState(false);
	const [settings, showSettings] = useState<{ owner: string; reply?: HTMLTextAreaElement }>();
	const owner = JSON.stringify([host.handle, project, key]);
	const [policyOwner, markOwner] = useState(false);
	const ownsQueue = !!query.value?.lead.queueOwned || policyOwner;
	const queue = useQueue(!!project && (target.tab === "Results" && ["planning", "implementation"].includes(row?.taskType ?? "") ||
		!reviewerRoute && moreOpen && (ownsQueue || row?.kind === "worker" && !row.taskParentId)));
	const related = queue?.query.verified && query.value ? owningItem(queue.view, query.value.lead) : undefined;
	const results = target.tab === "Results";
	const planning = results && row?.taskType === "planning" && !row.taskParentId;
	const implementation = row?.kind === "worker" && !row.taskParentId && row.taskType === "implementation";
	// Session details do not advertise prior Planning deliveries. Discover
	// them when choosing a view or restoring a Results link.
	const change = useImplementationSwitch({ host, client, row, reply, taskRead: query,
		agents: query.value?.agents ?? [], unavailable: query.value?.unavailable,
		readPlans: planning || (implementation || row?.taskType === "planning" && !row.taskParentId) && (viewsOpen || results),
		queued: !!related || ownsQueue });
	const history = change.plans;
	const teamProgress = useDelayedNotice(viewsOpen && reviews.loading && !reviews.value ? "Loading team…" : undefined);
	const historyProgress = useDelayedNotice(viewsOpen && history.loading && !history.verified ? "Checking plan history…" : undefined);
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
	const wide = useWideTask(nav.divided);
	if (!row) return <ReadingPane scope={scope} label="Task details" refreshLabel={results ? "results" : "details"}
		refresh={() => Promise.all([query.refreshIfIdle(), results && history.refreshIfIdle(), queue?.query.refreshIfIdle()])}>
		<ScreenHeader compact title={target.agent} state={target.tab} />
		{client && !query.error ? <QueryProgress pane label={target.tab === "Chat" ? "Connecting…" : "Loading task…"} /> : <>
			<Reference {...context} target={target} reason={query.error?.status === 404 ?
				"This task or agent is no longer available here. Go back to choose another." :
				"Can’t open this task. Check access on the selected host."} />
			<button disabled={!client} onClick={query.refresh}>Try again</button>
		</>}
	</ReadingPane>;
	const { lead, agents, unavailable } = query.value!;
	// File-free tasks can still have response-only deliveries. Keep Results
	// reachable until the host verifies there is no history.
	const planReader = !row.taskParentId && (implementation || row.taskType === "planning" && row.kind === "worker");
	const unknownHistory = planReader && !row.artifactFiles?.length && !history.verified;
	const tabs: TaskTab[] = [];
	const taskView = !!project && lead.kind === "worker" && !row.taskParentId;
	const rail = taskView && wide && !reviewerRoute && !nav.foldedReply;
	if (taskView) tabs.push("Overview");
	if (row.mode === "chat" || reviewerRoute) tabs.push("Chat");
	if (lead.workflowRef && !taskView) tabs.push("Run");
	if (lead.prs.length || lead.branchState || lead.kind === "worker" && lead.taskType === "implementation") tabs.push("Changes");
	if (row.artifactFiles?.length || planReader && (results || hasHistory || unknownHistory ||
		row.taskType === "planning" && (task?.planningResults?.length || task?.outputReady))) tabs.push("Results");
	if (lead.kind === "worker") tabs.push("Team");
	if (!taskView) tabs.push("Details");
	const heading = nav.foldedReply && target.tab !== "Results" || target.tab === "Team" ? lead : row;
	const available = tabs.includes(target.tab) || target.tab === "Details" || target.tab === "Run" && !!lead.workflowRef;
	const fullView = supportsTarget(target, row) && available &&
		!(row.taskParentId && (target.tab === "Changes" || target.tab === "Run"));
	const status = presentation(heading);
	const current = nav.foldedReply ? "Chat" : target.tab;
	const selectedTab = taskView && (current === "Run" || current === "Details") ?
		target.journal === "Agents" ? "Team" : "Overview" : current;
	const recipient = row.taskParentId ? "Child · " + row.id : agent(row);
	const finished = current === "Chat" && row === lead && (archived(row) || row.taskLifecycle === "completed") &&
		restriction(row) === status.label;
	const state = current === "Run" ? [current, lead.workflowRef] : planning ? [current, "Planning"] :
		finished ? [current, status.label, "Read-only"] : [current, heading === row ? recipient : agent(heading), status.label];
	const descriptions: Partial<Record<TaskTab, string>> = {
		Team: unavailable || relevant && reviews.error ? "Incomplete" : relevant && !reviews.value ? teamProgress :
			String(agents.length + 1 + (relevant ? reviews.value?.count ?? 0 : 0)),
		Results: unknownHistory ? !client ? "Offline" : history.error ? "Retry plan history" : historyProgress : undefined,
	};
	function select(tab: TaskTab) {
		if (nav.foldedReply && (tab === target.tab || tab === "Overview" && target.tab === "Run")) { nav.back(); return; }
		if (target.journal && tab === selectedTab) { nav.back(); return; }
		if (tab === "Overview" && current === "Run" && !target.journal && !target.stepId && !target.runId && !target.version) return;
		if (tab === "Results" && history.error) history.refresh();
		// Only a deliberate selection can release a deep link.
		const chatPin = hasChatPin(target);
		if (tab === current && (reviewerRoute || nav.foldedReply || fullView && !target.result && !chatPin)) return;
		const pinned = target.pr || target.result || target.runId || target.stepId || target.version;
		const leadView = row?.taskParentId && (tab === "Run" || tab === "Changes");
		const keepSource = chatPin || leadView || tab === "Team" || tab === "Details" || tab === "Overview" ||
			tab === "Changes" && target.tab === "Chat" || pinned && tab !== target.tab;
		const go = keepSource ? nav.open : nav.replace;
		go(taskRoute(lead, { tab }, row?.taskParentId && !leadView ? row : undefined));
	}
	const renameLabel = !reviewerRoute && !target.orchestrator && lead.kind === "worker" && row === lead &&
		(project || row.mode === "chat") && (project ? "Rename task" : "Rename chat");
	const configure = !reviewerRoute && hasTaskSettings({ lead, row }) ? () => showSettings({ owner, reply }) : undefined;
	const details = fullView && target.tab === "Details";
	const overview = fullView && target.tab === "Overview";
	// On Team the selected child's row owns both menus and one request receipt.
	const headerAgent = target.tab === "Team" && row.taskParentId ? row : undefined;
	const controls = !reviewerRoute && lead.kind === "worker" && !row.taskParentId && <TaskControls key={target.instance}
		lead={lead} client={client} stale={!query.verified} details={details}
		finish={fullView && !target.orchestrator ? { project, agents, unavailable, nav, related, results, refresh: query.afterAttempt } : undefined} />;
	const recovery = <Reference {...context} target={target} />;
	return <>
		<ScreenHeader compact picker={!rail} title={reviewerRoute ? reviewer ? reviewer.name + " · Reviewer" : "Reviewer" : title(heading)}
			notice={!reviewerRoute && finished ? status.label + " · Read-only" :
				heading.kind === "orchestrator" ? context.projectLabel : taskView && !reviewerRoute ?
					(target.journal ?? (current === "Run" ? "Overview" : current)) + " · " + status.label : current === "Team" ? "Team" : undefined}
			state={reviewerRoute ? "Reviewer chat" : state.join(" · ")}>
			<Views label="Task view" tabs={tabs} current={selectedTab} select={select} descriptions={descriptions}>
				{(row.taskParentId || reviewerRoute) && <button className="ghost" onClick={() => nav.replace(taskRoute(lead))}>
					<Users />Return to lead<small>{title(lead)}</small></button>}
			</Views>
			<HeaderOptions more section="settings">
				{taskView && !details && !reviewerRoute && <button className="ghost" onClick={() => select("Details")}><Activity />Task details</button>}
				{renameLabel && <button className="ghost" onClick={() => rename(true)}><Pencil />{renameLabel}</button>}
				{configure && <button className="ghost" onClick={configure}><Settings2 />Task settings</button>}
				{!reviewerRoute && change.action}
			</HeaderOptions>
		</ScreenHeader>
		{rail && <TaskRail tabs={tabs} current={selectedTab} select={select} descriptions={descriptions} />}
		{!details && controls}
		{!reviewerRoute && fullView && !headerAgent && <AgentActions key={owner} {...context} lead={lead} row={row} nav={nav}
			stale={!query.verified || !!transition || !!related && related.state !== "completed"} />}
		{!reviewerRoute && (ownsQueue || related) && query.verified && <QueueLink lead={lead} client={client} nav={nav} target={target} />}
		{!reviewerRoute && <HeaderOptions more section="links">
			<button className="ghost" onClick={() => showCopy(true)}><Copy />Copy task reference</button>
		</HeaderOptions>}
		{/* Header commands stay available when a cover preview hides the task pane. */}
		{sheetPortal(<>
			{renameLabel && renaming && <RenameSession label={renameLabel} lead={lead} client={client}
				verified={query.verified} refresh={query.refresh} close={() => rename(false)} />}
			{change.sheet}
			{configure && <TaskSettings key={owner} open={change.switched || settings?.owner === owner}
				switched={change.switched ? change.receipt ? "Switched to Implementation" : "This task is now Implementation" : undefined}
				reply={change.intent?.reply ?? settings?.reply} close={() => { showSettings(undefined); change.close(); }}
				lead={lead} row={row} client={client} stale={!query.verified} refreshTask={query.refresh} onQueueOwner={markOwner} />}
			{copy && <Sheet title="Copy task reference" small close={() => showCopy(false)}>{recovery}</Sheet>}
		</>)}
		{reviewerRoute ? <PortalSheets.Provider value={{}}>
			<QueryState query={query} name="task details" />
			<QueryState query={reviews} name="reviewers" />
			{fullView && reviewer && !reviewer.unavailable ? <>
				<ReviewerLine member={reviewer} />
				<Chat key={reviewer.pin} reviewer={reviewer} lead={lead} row={lead} client={client} nav={nav}
					recovery={<ReviewCopies lead={lead} member={reviewer} />} handle={host.handle} stale={!query.verified || !reviews.verified}
					refreshTask={() => Promise.all([query.refreshIfIdle(), reviews.refreshIfIdle()])} />
			</> : !reviews.loading && <p role="status">{reviewer && reviewer.unavailable || "This review is unavailable. Return to the original round."}</p>}
			{fullView && reviewer && reviewer.unavailable && <ReviewCopies lead={lead} member={reviewer} />}
			{reviews.error && <button className="ghost" onClick={reviews.refresh}>Retry reviewers</button>}
		</PortalSheets.Provider> : fullView && target.tab === "Changes" ? <>
			<QueryState query={query} name="task details" />
			<Changes recovery={recovery} key={key} lead={row} client={client} nav={nav} handle={host.handle} stale={!query.verified} refreshTask={query.refreshIfIdle} />
		</> : fullView && (target.tab === "Run" || overview && lead.workflowRef) ? <>
			<QueryState query={query} name="task details" />
			<WorkflowRun key={key} lead={row} agents={agents} nav={nav} host={host} client={client}
				target={target} readTask={query.refreshIfIdle} refreshTask={query.refresh} taskVerified={query.verified} />
		</> : fullView && target.tab === "Chat" ? <PortalSheets.Provider value={{}}>
			<QueryState query={query} name="task details" />
			<Chat inbox={inbox} readOnlyHeader={finished} refreshTask={query.refreshIfIdle} key={JSON.stringify([key, target.messageId, target.turnId, target.conversationId])}
				row={row} lead={lead} handle={host.handle} client={client} stale={!query.verified || !!transition} restoring={transition && returning(transition.action)}
				nav={nav} recovery={recovery} conversationId={target.conversationId}
				messageId={target.messageId} turnId={target.turnId} requestKind={target.request?.kind} withdrawn={withdrawn} />
		</PortalSheets.Provider> : <ReadingPane scope={scope} label="Task details" refreshLabel={results ? "results" : "details"}
		refresh={() => Promise.all([query.refreshIfIdle(), results && history.refreshIfIdle(), queue?.query.refreshIfIdle()])}>
			<section className={target.tab === "Team" ? "summary team-list" : details ? "summary session-facts" : overview ? "run-view" : "summary"}>
				<QueryState query={query} name="task details" />
				{overview && <TaskOverview {...{ lead, client, nav }} />}
				{details && <>
					<TaskFacts row={row} />
					{row.mode !== "chat" && <p>Use Desktop to interact with the terminal.</p>}
					{row.mode === "chat" && row.status === "needs_input" && <button className="secondary" onClick={() =>
						nav.open(taskRoute(lead, { tab: "Chat" }, row.taskParentId ? row : undefined))}>Review request in Chat</button>}
					{controls}
					{unavailable && <p>Task agents unavailable.</p>}
					<TechnicalFacts scope={scope} row={row} lead={lead} agents={agents} nav={nav} />
				</>}
				{!fullView ? <Reference {...context} target={target} reason="Open this reference on Desktop to see the requested view." /> :
					target.tab === "Team" ? <>{unavailable && <p role="alert">Some task agents are unavailable.</p>}
						<Team headerAgent={headerAgent} stale={!query.verified || !!transition || !!related && related.state !== "completed"}
							handle={host.handle} lead={lead} agents={agents} nav={nav} client={client} reviews={relevant ? reviews : undefined} /></> :
					target.tab === "Results" ? <Results open={openFile}
						query={history} recovery={recovery} row={row} host={host} client={client} nav={nav}
						refreshTask={query.refresh} stale={!query.verified} agents={agents}
						teamBlocked={unavailable || agents.some(a => a.taskAgentLocked || a.taskAgentStopPending)} /> : null}
			</section>
		</ReadingPane>}
		{fullView && target.tab === "Results" && selected &&
			<ResultReader {...{ row, lead, host, client, nav }} stale={!query.verified} file={selected}
				select={file ? selectFile : selectDelivery} />}
	</>;
}

export function Destination({ target, nav, manage, inbox, ...context }: Context & {
	target: Detail; nav: Navigation; manage: () => void; inbox?: InboxQuery;
}) {
	if (target.kind === "automation") return <AutomationDetail key={JSON.stringify(target)} {...context} target={target} nav={nav} />;
	if (target.kind === "newChat") return context.project === "" ? <NewChat host={context.host} client={context.client} nav={nav} /> : null;
	if (target.kind === "task") return <TaskReads key={JSON.stringify([context.host.handle, context.project, target.instance, target.agent, target.agentInstance])}><TaskDetail
		inbox={inbox}
		{...context} target={target} nav={nav} /></TaskReads>;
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
	return <Settings host={context.host} project={context.project} manage={manage} />;
}

export function Settings({ host, project, manage }: Context & { manage: () => void }) {
	const { theme, setTheme, compact, setCompact } = useAppearance();
	const version = document.querySelector<HTMLMetaElement>('meta[name="ao-version"]')?.content;
	const commit = document.querySelector<HTMLMetaElement>('meta[name="ao-commit"]')?.content;
	return <ReadingPane scope={{ project, form: "settings" }} label="Settings">
		<ScreenHeader title="Settings" />
		<section className="preferences">
			<h3>Display</h3>
			<div className="theme-options" role="radiogroup" aria-label="Theme">
				{(["light", "dark"] as const).map(value => <label key={value}>
					<input type="radio" name="theme" checked={value === theme} onChange={() => setTheme(value)} />
					{value === "light" ? <><Sun />Light</> : <><Moon />Dark</>}
				</label>)}
			</div>
			<div className="task-settings">
				<SettingSwitch label="Compact spacing" enabled={compact} change={setCompact} disabled={false} help="Fit more items on screen." />
			</div>
			<h3>Connections</h3>
			<button className="task-row manage-hosts" onClick={manage}>
				<WorkspaceIcon name="server" /><span><strong>Manage hosts</strong><small>{host.label} · {host.status === "ONLINE" ? "Connected" : connection(host)}</small></span>
				<ChevronIcon direction="right" />
			</button>
			<DaemonUpdateEntry manage={manage} />
			<CodexLoginEntry />
			<h3>About</h3>
			<div className="task-row"><img alt="" width="48" height="48" src={logo} /><span>Agent Orchestrator<small>Android {version ?? "development build"}</small>
				{commit && <small>Source commit <code>{commit}</code></small>}</span>
			</div>
		</section>
	</ReadingPane>;
}
