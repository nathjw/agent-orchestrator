import { Bot, ChevronRight, CircleCheck, CirclePause, FileDiff, FolderOpen, Gauge, GitMerge, GitPullRequest, ListChecks, MessageCircle, Users } from "lucide-react";
import { type ReactNode, useState } from "react";
import { ActionRow } from "./ActionRow";
import { Counts, useOpenComparison } from "./Changes";
import { instant, useLocalClock } from "./ChatTime";
import { type PR, usePullRequests } from "./changeModel";
import type { PairedClient, Session } from "./client";
import { agent, presentation, taskRoute } from "./discovery";
import { ViewIcon } from "./Header";
import { useRefreshRead } from "./Pull";
import type { Navigation, TaskTab } from "./Shell";
import { QueryProgress } from "./Status";
import "./task-overview.css";

interface Props { lead: Session; nav: Navigation; client?: PairedClient }

export function TaskRail({ tabs, current, select, descriptions }: {
	tabs: TaskTab[]; current: TaskTab; select: (tab: TaskTab) => void; descriptions: Partial<Record<TaskTab, string>>;
}) {
	return <nav aria-label="Task views" className="task-rail">
		{tabs.map(tab => <button className="ghost" key={tab} aria-label={"Open " + tab + " view"}
			aria-description={descriptions[tab]} aria-current={tab === current ? "page" : undefined} onClick={() => select(tab)}>
			<span><ViewIcon name={tab} /></span>{tab}
		</button>)}
	</nav>;
}

function ComparisonCard({ lead, nav, item, pr, error }: Pick<Props, "lead" | "nav"> & {
	item: Session["prs"][number]; pr?: PR; error: boolean;
}) {
	const reset = useOpenComparison();
	function go(view: "Files" | "Checks" | "Reviews") {
		const target = taskRoute(lead, { tab: "Changes", pr: item.url ? {
			url: item.url, number: item.number, checks: view === "Checks", files: view === "Files" || undefined,
		} : undefined });
		reset(lead.projectId ?? "", target);
		nav.open(target);
	}
	return <div className="overview-card comparison-card" data-anchor="comparison">
		<button className="ghost" onClick={() => go("Files")} aria-label={"View changed files for PR #" + item.number}>
			<span><FileDiff />Changes{lead.prs.length > 1 && " · " + lead.prs.length + " PRs"}<ChevronRight /></span>
			<strong>{pr?.title || "PR #" + item.number}</strong>
			<small>{pr?.title && "PR #" + item.number + " · "}{pr && Number.isFinite(pr.changedFiles) ?
				<>{pr.changedFiles} {pr.changedFiles === 1 ? "file" : "files"} changed
					<Counts file={pr} /></> :
				error ? "Details unavailable" : item.state}</small>
		</button>
		{item.url && <div>
			<button className="ghost" onClick={() => go("Checks")}><ListChecks />Checks</button>
			<button className="ghost" onClick={() => go("Reviews")}><Users />Reviews</button>
		</div>}
	</div>;
}

// Tasks without a workflow journal can still have dated provider events.
// Do not infer a merge or completion time from a session's last update.
function TaskActivity({ lead, prs }: { lead: Session; prs: PR[] }) {
	const clock = useLocalClock();
	const [expanded, expand] = useState(false);
	const events = [{ at: instant(lead.createdAt), title: "Task created", note: agent(lead), Icon: Bot, tone: "" }];
	for (const pr of prs) {
		const note = "PR #" + pr.number;
		events.push({ at: instant(pr.createdAt), title: "Pull request opened", note, Icon: GitPullRequest, tone: "" });
		if (pr.state === "merged") events.push({
			at: instant(pr.stateChangedAt), title: "Pull request merged", note, Icon: GitMerge, tone: "merged",
		});
	}
	const dated = events.filter((e): e is typeof e & { at: number } => e.at !== undefined).sort((a, b) => a.at - b.at);
	if (dated.length < 2) return null;
	return <div>
		<div className="activity-heading"><h3>Activity</h3>
			{dated.length > 3 && <button className="inline-action" aria-expanded={expanded}
				onClick={() => expand(!expanded)}>{expanded ? "Show recent" : "View all"}</button>}
		</div>
		<div className="run-timeline">{(expanded ? dated : dated.slice(-3)).map(({ at, title, note, Icon, tone }) =>
			<details key={JSON.stringify([at, note, title])}>
				<summary><span className={"event-icon " + tone}><Icon /></span>
					<span>{title}<small>{note}</small></span><time>{clock.clock.format(at)}</time><ChevronRight /></summary>
				<div className="event-receipt">{clock.full.format(at)}</div>
			</details>)}</div>
	</div>;
}

export function TaskOverview({ lead, nav, client, children, heading, workflow, activity }: Props & {
	children?: ReactNode; heading?: ReactNode; workflow?: ReactNode; activity?: ReactNode;
}) {
	const clock = useLocalClock();
	const status = presentation(lead);
	const prs = lead.prs;
	const merged = lead.taskLifecycle === "completed" && prs.length > 0 && prs.every(p => p.state === "merged");
	const query = usePullRequests(prs.length ? client : undefined, lead);
	useRefreshRead(query.refreshIfIdle);
	// Bind all three shortcuts to the same PR even when the stack reorders.
	const item = prs.find(p => p.state === "open") ?? prs.find(p => p.state === "draft") ?? prs[0];
	const linked = query.value?.prs.filter(p => prs.some(ref => ref.url === p.url && ref.number === p.number)) ?? [];
	const pr = item && linked.find(p => p.url === item.url && p.number === item.number);
	const onlyMerge = merged && prs.length === 1 && pr?.state === "merged" ? pr : undefined;
	const mergedAt = instant(onlyMerge?.stateChangedAt);
	const time = mergedAt ?? instant(lead.updatedAt);
	const failing = item?.state === "open" && item.ci === "failing" && status.label === "Idle";
	const Icon = merged ? GitMerge : lead.taskLifecycle === "on_hold" ? CirclePause : status.closed ? CircleCheck :
		failing ? ListChecks : prs.length ? GitPullRequest : Bot;
	const summary = <div className={"task-outcome " + (merged ? "merged" : failing ? "attention" : status.tone)} data-anchor="outcome">
		<span><Icon /></span><div>
			<h2>{merged ? prs.length === 1 ? "PR #" + prs[0].number + " merged" : prs.length + " pull requests merged" : failing ? "Checks failing" : status.label}</h2>
			<small>{onlyMerge?.targetBranch && <>Into {onlyMerge.targetBranch} · </>}
				{time != null && <>{mergedAt === undefined && "Updated "}{clock.date.format(time)} · {clock.clock.format(time)}</>}
			</small>
		</div>
	</div>;
	return <div className="task-overview">
		<div className="overview-main">
			{heading === undefined || (merged && heading !== null) ? summary : heading}
			{children}
			{item && query.loading && !query.synced && <QueryProgress label="Loading pull request…" />}
			{item ? <ComparisonCard {...{ lead, item, pr, nav }} error={!!query.error} /> : lead.taskType === "implementation" &&
				<ActionRow className="overview-card" icon={<FileDiff />} onClick={() => nav.open(taskRoute(lead, { tab: "Changes" }))}>
					Inspect workspace{lead.branch && <small>{lead.branch}</small>}
				</ActionRow>}
			{activity ?? <TaskActivity lead={lead} prs={linked} />}
		</div>
		<div className="overview-side">
			<h3>Task details</h3>
			<div className="overview-card">
				<ActionRow icon={<Bot />} onClick={() => nav.open(taskRoute(lead, { tab: "Team" }))}>
					Lead<small>{agent(lead)}</small>
				</ActionRow>
				{workflow}
				<ActionRow icon={<Gauge />} data-anchor="usage-link" onClick={event =>
					nav.open(taskRoute(lead, { tab: "Details" }), event.currentTarget)}>Usage and limits</ActionRow>
			</div>
			{!!lead.artifactFiles?.length && <><h3>Results</h3>
				<ActionRow className="overview-card" icon={<FolderOpen />} onClick={() => nav.open(taskRoute(lead, { tab: "Results" }))}>
					{lead.artifactFiles.length === 1 ? lead.artifactFiles[0].path : lead.artifactFiles.length + " task files"}
				</ActionRow></>}
			{status.needs && lead.mode === "chat" && <ActionRow icon={<MessageCircle />} onClick={() =>
				nav.open(taskRoute(lead, { tab: "Chat" }))}>Review request in Chat</ActionRow>}
		</div>
	</div>;
}
