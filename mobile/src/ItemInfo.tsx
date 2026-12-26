import { useState } from "react";
import { PaperclipIcon } from "../../packages/product-ui/src/icons";
import type { components } from "../../frontend/src/api/schema";
import type { Navigation } from "./Shell";
import { Confirmation } from "./Surface";
import { useQueue } from "./useQueue";
import { describe, eligibility, itemTitle, type Item } from "./queue";
import { ItemActions } from "./ItemActions";
import { QueueFeedback } from "./LaneEditor";
import { taskRoute, types, useLive, valid } from "./discovery";
import { QueryState, TaskStatus } from "./TaskList";
import { HostError } from "./client";

function Lead({ id, nav }: { id: string; nav: Navigation }) {
	const queue = useQueue();
	const project = queue?.project;
	const lead = useLive(queue?.client, project ?? "", id, async (api, signal) => {
		const { body: { session } } = await api.read("getSession", { sessionId: id }, signal);
		if (!valid(session) || session.id !== id || session.projectId !== project || session.taskParentId)
			throw new HostError("getSession", 404);
		return session;
	});
	const row = lead.value;
	return <>
		<QueryState query={lead} name="the lead task" />
		<button disabled={!row || !!lead.error} onClick={() => row && nav.open(taskRoute(row, { tab: row.mode === "chat" ? "Chat" : "Summary" }))}>
			Open lead task · {id}</button>
		{row && <small>Lead · <TaskStatus row={row} />{row.taskOperationId && " · Operation pending"}</small>}
	</>;
}

function settingsLabel(agent?: string, config?: components["schemas"]["AgentConfig"]) {
	return [agent || "Default", config?.model, config?.effort, config?.permissions].filter(Boolean).join(" · ");
}

export function ItemInfo({ item, nav, showBrief, stale, review }: {
	item: Item; nav: Navigation; showBrief: boolean; stale: boolean; review: () => void;
}) {
	const queue = useQueue();
	const group = queue?.state?.lanes.find(g => g.lane.id === item.laneId);
	const { phase, reason, issue } = describe(item, queue?.view?.queue.running ?? true, group);
	const [retry, ask] = useState<number>();
	const s = item.settings;
	const links = (label: string, links: Item["dependencies"]) => links?.length ? <section data-anchor={label}>
		<strong>{label}</strong>
		{links.map(d => <button className="task-row" key={d.id} onClick={() =>
			nav.open({ kind: "item", item: d.id, revision: "" })}>
			<span>{d.title || d.id}<small>{d.draft ? "Draft" : d.outcome || d.state.replace("_", " ")}
				{" · "}{queue?.view?.lanes.find(l => l.id === d.laneId)?.name || (d.state === "completed" ? "History" : d.laneId)}</small></span>
		</button>)}
	</section> : null;
	return <>
		<div data-anchor="title">
			<small>{group?.lane.name || (item.state === "completed" ? "History" : item.laneId)} · {item.id}</small>
			<h2>{itemTitle(item)}</h2>
			<strong className={issue ? "queue-alert" : ""}>{phase} · Revision {item.revision}</strong>
			<p>{[s?.taskType && types[s.taskType], item.category, item.parallelisable ? "Parallelisable" : "Serial"].filter(Boolean).join(" · ")}</p>
		</div>
		{reason && <p className={issue ? "queue-alert" : ""}>{reason}</p>}
		{item.leadSessionId && <Lead id={item.leadSessionId} nav={nav} />}
		{queue && eligibility(item).retry && <button className="secondary" disabled={stale || !queue.ready}
			onClick={() => ask(item.revision)}>Retry</button>}
		{queue && retry && <Confirmation title="Retry this operation?" cancel={() => ask(undefined)}
			confirmLabel="Retry" disabled={stale || !queue.ready || item.revision !== retry || !eligibility(item).retry}
			confirm={() => {
				ask(undefined);
				void queue.submit({ kind: "retry", id: item.id, revision: retry });
			}}>Ask the host to retry {itemTitle(item)} at revision {retry}. This can restart work or continue shutdown.</Confirmation>}
		{queue && <QueueFeedback />}
		{queue?.view && <ItemActions key={queue.client?.scope.generation} item={item} view={queue.view} stale={stale} review={review} />}
		{showBrief && <p className="queue-brief" data-anchor="brief">{item.prompt}</p>}
		{item.attachments?.map(file => <div className="hint" key={file.path} data-anchor={file.path}>
			<PaperclipIcon /><span>{file.name}<br /><small>{file.mimeType} · {file.bytes} bytes · Saved on host</small></span>
		</div>)}
		{links("Prerequisites", item.dependencies)}
		{links("Dependent work", item.dependents)}
		{!item.dependencies?.length && !item.dependents?.length && <small>No prerequisites or dependent work</small>}
		{s && <dl data-anchor="settings">
			<dt>Origin</dt><dd>{item.raisedByAgent ? item.raisedByAgent.name + " · " + item.raisedByAgent.sessionId : "Project queue"}</dd>
			<dt>Created</dt><dd>{new Date(item.createdAt).toLocaleString()}</dd>
			{item.completedAt && <><dt>Finished</dt><dd>{new Date(item.completedAt).toLocaleString()}</dd></>}
			{item.taskGroupId && <><dt>Group</dt><dd>{item.taskGroupId}</dd></>}
			<dt>Workflow</dt><dd>{s.workflowRef || "Default"}{s.workflowSnapshot && " · Pinned"}</dd>
			{s.requestedOutput && <><dt>Output</dt><dd>{s.requestedOutput.replace("_", " ")}</dd></>}
			<dt>Lead</dt><dd>{settingsLabel(s.lead?.agent, s.lead?.agentConfig)} · {s.mode === "chat" ? "Chat" : "Terminal"}</dd>
			<dt>Cost limit</dt><dd>{s.maxCostUsd == null ? "Unlimited" : "$" + s.maxCostUsd}</dd>
			<dt>Memories</dt><dd>{s.useMemories ? "On" : "Off"}</dd>
			{s.taskAgents?.map(a => <div key={a.name} className="queue-agent"><dt>{a.name}</dt><dd>{settingsLabel(a.harness, a.agentConfig)}</dd></div>)}
			<dt>Auto Review</dt><dd>{s.autoReview ? "On" : "Off"}</dd>
			{s.autoReview && <><dt>Reviewers</dt><dd>{[s.reviewer, ...s.additionalReviewers ?? []].map(r => settingsLabel(r?.harness, r?.agentConfig)).join(", ")}</dd></>}
			<dt>Auto Merge</dt><dd>{s.autoMerge ? "On" : "Off"}</dd>
			{s.workflowPublisher && <><dt>Publisher</dt><dd>@{s.workflowPublisher.login}</dd></>}
		</dl>}
	</>;
}
