import { Check, ClipboardCheck, CodeXml, FileText, Files, GitPullRequest, Info, MessagesSquare, type LucideIcon } from "lucide-react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { reviewerName, rolePolicy } from "./queuePolicy";
import { workflowLabel } from "../../packages/product-ui/src/workflow-default";
import { useCallback, useMemo, useRef, useState } from "react";
import { ChevronIcon, XIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import { AttachmentRows } from "./Attachments";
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
import { describe, eligibility, itemTitle, leadMemories, type Item } from "./queue";
import { itemRoute } from "./QueueRow";
import type { Navigation } from "./Shell";
import { Sheet } from "./Surface";
import { QueryState, TaskStatus } from "./TaskList";
import { useQueue } from "./useQueue";
import { useView, type Anchor, type Scope } from "./Workspace";

function settingsLabel(agent?: string, config?: components["schemas"]["AgentConfig"], reviewer = false) {
	if (!agent) return "Not configured";
	return [getAgentIdentity(agent).label, config?.model, config?.effort, "Approval policy · " + rolePolicy(agent, config?.permissions, reviewer).summary].filter(Boolean).join(" · ");
}

export function ItemInfo({ item, nav, remove, scope, stale, review, preview, handle, open }: {
	item: Item; nav: Navigation; scope: Scope; stale: boolean; review: () => void; preview: (file: Saved) => void;
	handle: string; open: (target: Artifact) => void;
	remove: (change: RemoveItem) => void;
}) {
	const queue = useQueue()!;
	const group = queue.state?.lanes.find(g => g.lane.id === item.laneId);
	const lane = group?.lane.name || (item.state === "completed" ? "History" : item.laneId);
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
		<ScreenHeader compact title="Work item" state={lane + " · Revision " + item.revision}>
			<HeaderOptions>
				{shortcut(FileText, "Brief", "title")}
				{shortcut(Files, "Saved files", "Saved files", item.attachments?.length ?? 0)}
				{shortcut(GitPullRequest, "Prerequisites", "Prerequisites", item.dependencies?.length ?? 0)}
				{shortcut(Info, "Execution details", "settings")}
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
		{queue.busy ? <QueueFeedback /> : queue.result?.item?.id === item.id && queue.result.item.createdAt === item.createdAt &&
			<div className="item-feedback">
				<QueueFeedback />
				{!queue.incompatible && <button className="ghost" aria-label="Dismiss result" onClick={queue.clear}><XIcon /></button>}
			</div>}
		<article className="document" data-anchor="brief"><Markdown text={item.prompt} open={visit} explicitLinks /></article>
		{item.attachments?.length ? <section data-anchor="Saved files" tabIndex={-1}>
			<h3>Saved files</h3>
			<AttachmentRows files={item.attachments} preview={preview} />
		</section> : <small data-anchor="Saved files" tabIndex={-1}>No saved files</small>}
		{links("Prerequisites", item.dependencies) ?? <small data-anchor="Prerequisites" tabIndex={-1}>No prerequisites</small>}
		{links("Dependent work", item.dependents)}
		<details data-anchor="settings" tabIndex={-1} open={expanded} onToggle={e => expand(e.currentTarget.open)}>
			<summary>Execution details</summary>
			{reason && reason !== issue && <p>{reason}</p>}
			{id && <small>Lead · {id}{row && <> · <TaskStatus row={row} />{row.taskOperationId && " · Operation pending"}</>}</small>}
			{item.state === "in_progress" && row?.mode === "chat" && !lead.error &&
				<p>These are the saved settings. Open Lead to change approval policy in an eligible conversation. Live reviewer policies are fixed.</p>}
			<Settings item={item} lane={lane} />
			<ArtifactLinks text={item.prompt} handle={handle} open={open} />
		</details>
		{source && <Sheet title="Brief source" subtitle={lane + " · Revision " + item.revision} close={() => show(false)}>
			<div className="literal">{item.prompt}</div>
		</Sheet>}
		{link && <Sheet title="Link destination" small close={() => inspect("")}>
			<label>Address · select to copy<textarea readOnly value={link} onFocus={e => e.target.select()} /></label>
		</Sheet>}
	</>;
}

function Settings({ item, lane }: { item: Item; lane: string }) {
	const s = item.settings;
	if (!s) return <small>Item {item.id} · Revision {item.revision} · {lane}</small>;
	return <dl>
		<dt>Item ID</dt><dd>{item.id} · Revision {item.revision}</dd>
		<dt>Lane</dt><dd>{lane} · {item.laneId}</dd>
		{item.category && <><dt>Category</dt><dd>{item.category}</dd></>}
		{item.orchestratorId && <><dt>Orchestrator</dt><dd>{item.orchestratorId}</dd></>}
		<dt>Origin</dt><dd>{item.raisedByAgent ? item.raisedByAgent.name + " · " + item.raisedByAgent.sessionId : "Project queue"}</dd>
		<dt>Created</dt><dd>{new Date(item.createdAt).toLocaleString()}</dd>
		{item.completedAt && <><dt>Finished</dt><dd>{new Date(item.completedAt).toLocaleString()}</dd></>}
		{item.taskGroupId && <><dt>Group</dt><dd>{item.taskGroupId}</dd></>}
		<dt>Workflow</dt><dd>{workflowLabel(s)}{s.workflowSnapshot && " · Pinned"}</dd>
		{s.requestedOutput && <><dt>Output</dt><dd>{s.requestedOutput.replace("_", " ")}</dd></>}
		<dt>Lead</dt><dd>{settingsLabel(s.lead?.agent, s.lead?.agentConfig)} · {s.mode === "chat" ? "Chat" : "Terminal"}</dd>
		<dt>Cost limit</dt><dd>{s.maxCostUsd == null ? "Unlimited" : "$" + s.maxCostUsd}</dd>
		<dt>Lead memory</dt><dd>{leadMemories(s)}</dd>
		{s.taskAgents?.map(a => <div key={a.name} className="queue-agent"><dt>{a.name}</dt><dd>{settingsLabel(a.harness, a.agentConfig)}</dd></div>)}
		<dt>Auto Review</dt><dd>{s.autoReview ? "On" : "Off"}</dd>
		{[s.reviewer, ...s.additionalReviewers ?? []].map((r, i) => r?.harness && <div key={i} className="queue-agent">
			<dt>{reviewerName(i)}</dt><dd>{settingsLabel(r.harness, r.agentConfig, true)}</dd>
		</div>)}
		<dt>Auto Merge</dt><dd>{s.autoMerge ? "On" : "Off"}</dd>
		{s.workflowPublisher && <><dt>Publisher</dt><dd>@{s.workflowPublisher.login}</dd></>}
	</dl>;
}
