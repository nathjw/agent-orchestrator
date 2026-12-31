import { Bot, Brain, Calendar, Check, ClipboardCheck, CodeXml, FileText, Files, GitPullRequest, Hash, ListChecks,
	ListOrdered, ListTree, MessagesSquare, ShieldCheck, Tag, User, Workflow, type LucideIcon } from "lucide-react";
import { rolePolicy } from "./queuePolicy";
import { effectiveWorkflow, implementationRef } from "../../packages/product-ui/src/workflow-default";
import { useLocalClock } from "./ChatTime";
import { outputs } from "./workSettings";
import { AgentFacts, capitalise, Cost, Disclosure, ExecutionFacts, Fact, join, proposer, ReviewerFacts, roleLabel } from "./WorkFacts";
import { useCallback, useMemo, useRef, useState } from "react";
import { ChevronIcon, XIcon } from "../../packages/product-ui/src/icons";
import { AttachmentRows, type SavedDownload } from "./Attachments";
import { HostError } from "./client";
import { useRefreshRead } from "./Pull";
import { presentation, taskRoute, types, useLive, valid } from "./discovery";
import { ArtifactLinks, artifactReference, type Artifact } from "./Evidence";
import type { Saved } from "./files";
import { HeaderOptions, ScreenHeader } from "./Header";
import { sameItem, type RemoveItem } from "./queueActions";
import { ItemActions } from "./ItemActions";
import { QueueFeedback } from "./LaneEditor";
import { Markdown } from "./Markdown";
import { describe, eligibility, itemTitle, type Item } from "./queue";
import { itemRoute } from "./QueueRow";
import type { Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { QueryState, TaskStatus } from "./TaskList";
import { useQueue } from "./useQueue";
import { useView, type Anchor, type Scope } from "./Workspace";

export function ItemInfo({ item, nav, remove, scope, stale, review, preview, download, handle, open }: {
	item: Item; nav: Navigation; scope: Scope; stale: boolean; review: () => void; download: SavedDownload; preview: (file: Saved) => void;
	handle: string; open: (target: Artifact) => void;
	remove: (change: RemoveItem) => void;
}) {
	const queue = useQueue()!;
	const group = queue.state?.lanes.find(g => g.lane.id === item.laneId);
	const lane = group?.lane.name || (item.state === "completed" ? "History" : "Unavailable");
	const byId = useMemo(() => new Map(queue.view?.items.map(i => [i.id, i])), [queue.view]);
	// Only the matching queue summary knows whether follow-up cleanup is still outstanding.
	const summary = byId.get(item.id);
	const status = item.state === "completed" && summary && sameItem(item, summary) ? summary : item;
	const { phase, reason, issue } = describe(status, queue.view?.queue.running ?? true, group);
	const title = itemTitle(item);
	const duplicate = queue.state?.duplicates.has(title);
	const s = item.settings;
	const id = item.leadSessionId ?? "";
	const lead = useLive(id ? queue.client : undefined, queue.project, id, async (api, signal) => {
		const { body: { session } } = await api.read("getSession", { sessionId: id }, signal);
		if (!valid(session) || session.id !== id || session.projectId !== queue.project || session.taskParentId)
			throw new HostError("getSession", 404);
		return session;
	}, { epoch: queue.epoch });
	useRefreshRead(lead.refreshIfIdle);
	const row = lead.value;
	const action = item.draft && eligibility(item).editable ? { label: "Review", run: review, disabled: stale || !queue.ready } :
		id ? { label: "Lead", run: () => row && nav.open(taskRoute(row)), disabled: !row || !!lead.error } : undefined;
	const [source, show] = useState(false);
	const [link, inspect] = useState("");
	const openFile = useRef(open);
	openFile.current = open;
	const visit = useCallback((href: string) => {
		const target = artifactReference(handle, href);
		if (target) openFile.current(target);
		else inspect(href);
	}, [handle]);
	const [, pin] = useView<Anchor | undefined>(scope, "anchor", undefined);
	const [expanded, expand] = useView(scope, "execution", false);
	const heading = useRef<HTMLDivElement>(null);
	const [selected, select] = useView(scope, "section", "title");
	function jump(anchor: string) {
		select(anchor);
		if (anchor === "settings") expand(true);
		requestAnimationFrame(() => {
			const section = heading.current?.parentElement?.querySelector<HTMLElement>('[data-anchor="' + anchor + '"]');
			if (!section) return;
			pin({ item: anchor, offset: 0, top: 0 });
			section.focus({ preventScroll: true });
			section.scrollIntoView({ block: "start" });
		});
	}
	function shortcut(Icon: LucideIcon, label: string, anchor = label, count?: number) {
		return <button className="ghost" aria-label={count === undefined ? label : label + " · " + count} aria-pressed={selected === anchor} onClick={() => jump(anchor)}>
			<Icon />{label}{count !== undefined && <small>{count}</small>}{selected === anchor && <Check className="selected-mark" />}
		</button>;
	}
	const links = (label: string, links: Item["dependencies"]) => links?.length ? <section data-anchor={label} tabIndex={-1}>
		<h3>{label}</h3>
		{links.map(d => {
			const related = byId.get(d.id);
			const status = related ? describe(related, !!queue.view?.queue.running).phase :
				d.draft ? "Draft" : d.outcome === "cancelled" ? "Cancelled" : d.state === "completed" ?
					"Completed" : d.state === "in_progress" ? "In progress" : "Pending";
			return <button className="task-row" key={d.id} data-anchor={label + "/" + d.id} data-created={related?.createdAt}
				onClick={({ currentTarget: button }) => {
					const pane = button.closest(".reading")!;
					pin({ item: button.dataset.anchor, top: pane.scrollTop,
						offset: button.getBoundingClientRect().top - pane.getBoundingClientRect().top });
					nav.open(related ? itemRoute(related) : { kind: "item", item: d.id, revision: "" }, button);
				}}>
				<span>{d.title || d.id}<small>{status} · {queue.view?.lanes.find(l => l.id === d.laneId)?.name ||
					(d.state === "completed" ? "History" : d.laneId)}{d.title && " · " + d.id}</small></span>
				<ChevronIcon direction="right" />
			</button>;
		})}
	</section> : null;
	return <>
		<ScreenHeader compact title="Work item" state={lane + " · Revision " + item.revision}
			progress={queue.busy ? "Updating item…" : undefined}>
			<HeaderOptions>
				{shortcut(FileText, "Brief", "title")}
				{shortcut(Files, "Saved files", "Saved files", item.attachments?.length ?? 0)}
				{shortcut(GitPullRequest, "Prerequisites", "Prerequisites", item.dependencies?.length ?? 0)}
				{shortcut(ListTree, "Execution details", "settings")}
			</HeaderOptions>
			<HeaderOptions more>
				{action && <button className="ghost" disabled={action.disabled} onClick={action.run}>
					{item.draft ? <ClipboardCheck /> : <MessagesSquare />}{action.label}
				</button>}
				<button className="ghost" onClick={() => show(true)}><CodeXml />View source</button>
			</HeaderOptions>
		</ScreenHeader>
		<div data-anchor="title" ref={heading} tabIndex={-1}>
			<h2>{title}</h2>
			<small><span className={issue ? "queue-alert" : "task-status"}>{phase}</span>
				{s?.taskType && " · " + types[s.taskType]} · {item.parallelisable ? "Parallel" : "Serial"}{duplicate && " · " + item.id}</small>
		</div>
		{issue && <p className="queue-alert">{issue}</p>}
		{row && !lead.error && presentation(row).needs && <small>Lead · <TaskStatus row={row} /></small>}
		{lead.error && <p role="alert">Lead unavailable · {id}. Pull down to try again.</p>}
		{queue.query.error && <QueryState query={queue.query} name="queue actions" />}
		{queue.view && <ItemActions remove={remove} key={queue.client?.scope.generation} item={item} view={queue.view} stale={stale} />}
		{!queue.busy && queue.result?.item?.id === item.id && queue.result.item.createdAt === item.createdAt &&
			<div className="item-feedback">
				<QueueFeedback />
				{!queue.incompatible && <button className="ghost" aria-label="Dismiss result" onClick={queue.clear}><XIcon /></button>}
			</div>}
		<article className="document" data-anchor="brief"><Markdown text={item.prompt} open={visit} explicitLinks /></article>
		{item.attachments?.length ? <section data-anchor="Saved files" tabIndex={-1}>
			<h3>Saved files</h3>
			<AttachmentRows files={item.attachments} download={download} preview={preview} />
		</section> : <small data-anchor="Saved files" tabIndex={-1}>No saved files</small>}
		{links("Prerequisites", item.dependencies) ?? <small data-anchor="Prerequisites" tabIndex={-1}>No prerequisites</small>}
		{links("Dependent work", item.dependents)}
		<Disclosure anchor="settings" open={expanded} toggle={() => expand(!expanded)}>
			{reason && reason !== issue && <p>{reason}</p>}
			{row && <small>Lead · <TaskStatus row={row} />{row.taskOperationId && " · Operation pending"}</small>}
			{item.state === "in_progress" && row?.mode === "chat" && !lead.error &&
				<p>These are the saved settings. Open Lead to change approval policy in an eligible conversation. Live reviewer policies are fixed.</p>}
			<Settings item={item} lane={lane} scope={scope} />
			<ArtifactLinks text={item.prompt} handle={handle} open={open} />
		</Disclosure>
		{source && <Sheet title="Brief source" subtitle={lane + " · Revision " + item.revision} close={() => show(false)}>
			<div className="literal">{item.prompt}</div>
		</Sheet>}
		{link && <Sheet title="Link destination" small close={() => inspect("")}>
			<label>Address · select to copy<textarea readOnly value={link} onFocus={e => e.target.select()} /></label>
		</Sheet>}
	</>;
}

function Settings({ item, lane, scope }: { item: Item; lane: string; scope: Scope }) {
	const s = item.settings;
	const [technical, show] = useView(scope, "technical", false);
	const clock = useLocalClock();
	const planning = s?.taskType === "planning";
	const workflow = s && effectiveWorkflow(s);
	const lead = s?.lead;
	const policy = lead?.agent && lead.agentConfig?.permissions ? rolePolicy(lead.agent, lead.agentConfig.permissions).summary : "Unavailable";
	function timestamp(value: string) {
		const date = new Date(value);
		if (!Number.isFinite(date.getTime())) return value;
		return <time dateTime={value}>{join(clock.date.format(date), clock.clock.format(date))}<small>{value}</small></time>;
	}
	return <>
		<ExecutionFacts autoReview={planning ? false : s?.autoReview} autoMerge={!planning && s?.autoMerge}>
			<Fact name="Lane" icon={ListOrdered}>{lane} · Revision {item.revision}</Fact>
			{item.category && <Fact name="Category" icon={Tag}>{capitalise(item.category)}</Fact>}
			{s ? <>
				<Fact name="Workflow" icon={Workflow}>{join(workflow === implementationRef ? "Implementation v1 · Default" :
					workflow || (planning ? "Planning" : "Default workflow"), !!s.workflowSnapshot && "Pinned")}</Fact>
				{s.requestedOutput && <Fact name="Output" icon={ListChecks}>{outputs[s.requestedOutput]}</Fact>}
				{s.workflowPublisher && <Fact name="Publisher" icon={User}>@{s.workflowPublisher.login}</Fact>}
				<Fact name="Lead" icon={Bot}>{roleLabel(lead?.agent, lead?.agentConfig)}</Fact>
				<Fact name="Approval policy" icon={ShieldCheck}>{policy}</Fact>
				<Fact name="Memories" icon={Brain}>{lead?.agent === "claude-code" ? "Claude Code manages its own memories" : s.useMemories ? "Requested" : "Off"}</Fact>
				<Cost budget={s.maxCostUsd} />
				<AgentFacts agents={s.taskAgents} />
				<ReviewerFacts reviewers={[s.reviewer, ...s.additionalReviewers ?? []]} inactive={planning} />
			</> : <Fact name="Item" icon={Hash} stack>{item.id}<small>Saved settings unavailable</small></Fact>}
		</ExecutionFacts>
		<Disclosure technical anchor="technical" open={technical} toggle={() => show(!technical)}>
			<dl className="review-facts">
				{s?.mode && <Fact name="Interface" icon={MessagesSquare}>{s.mode === "chat" ? "Chat" : "Terminal"}</Fact>}
				<Fact name="Origin" icon={User} stack>{item.raisedByAgent ? proposer(item.raisedByAgent) : "Project queue"}</Fact>
				<Fact name="Created" icon={Calendar}>{timestamp(item.createdAt)}</Fact>
				{item.completedAt && <Fact name="Finished" icon={Calendar}>{timestamp(item.completedAt)}</Fact>}
				<Fact name="Item ID" icon={Hash} stack>{item.id}</Fact>
				<Fact name="Lane ID" icon={Hash} stack>{item.laneId}</Fact>
				{item.leadSessionId && <Fact name="Lead session" icon={Hash} stack>{item.leadSessionId}</Fact>}
				{item.orchestratorId && <Fact name="Orchestrator" icon={Hash} stack>{item.orchestratorId}</Fact>}
				{item.taskGroupId && <Fact name="Task group" icon={Hash} stack>{item.taskGroupId}</Fact>}
				{s?.workflowPublisher && <Fact name="Publisher ID" icon={Hash} stack>{s.workflowPublisher.id}</Fact>}
			</dl>
		</Disclosure>
	</>;
}
