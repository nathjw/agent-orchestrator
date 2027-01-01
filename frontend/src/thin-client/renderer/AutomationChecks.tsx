import { linearEvidence, linearReadds, linearRule, linearSource, priorities } from "../../../../packages/product-ui/src/linear-source";
import { LinearEvidence } from "../../../../packages/product-ui/src/LinearPicker";
import { openingFacts, openingTitle, attemptTitle } from "../../../../packages/product-ui/src/workflow-source";
import { mergeEvidence } from "../../../../packages/product-ui/src/automation-merge";
import { openLinkInSystemBrowser } from "../../renderer/lib/external-link-policy";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useState } from "react";
import { ChevronRight, CircleCheck, Minus, Zap } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { useLatestCallback } from "../../renderer/hooks/useStable";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { parseSessionLink } from "../../renderer/lib/session-links";
import { referenceOwnerQuery } from "../../renderer/lib/use-artifact-reference";
import { useArchivedProjects } from "./Archive";
import { useActiveProjectLookup } from "./AutomationRun";
import { Evidence } from "./AutomationEvents";
import { emptyClass, eventFilters, Loading, ReadError, time } from "./AutomationShared";
import { reasonText, taskCompletion, type Check, type Trigger } from "./automation-events";
import {
	checkedRun, currentConnection, useAutomationVersions, useEventChecks,
	type Automation, type HistoryRun,
} from "./automation-queries";

type Links = {
	host: RemoteHost; item: Automation; inspect?: (run: HistoryRun) => void;
	openTask: (project: string, task: string, check: number) => void;
};

function CheckRow({ host, item, check, inspect, openTask, trigger, projectIssue, readded }: Links & {
	check: Check; readded: boolean; trigger?: Trigger; projectIssue: (id: string) => Promise<string | undefined>;
}) {
	const cache = useQueryClient();
	const connection = useHostConnection(host.hostId);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const { event, reason, revision, runId, stream } = check;
	const merge = mergeEvidence(stream, event);
	const issue = linearEvidence(stream, event);
	const matched = reason === "matched";
	const Icon = matched ? CircleCheck : Minus;
	const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
	const target = parseSessionLink(event?.fields?.taskLink?.text ?? "");
	const verified = target && stream === taskCompletion + "@" + target.projectId &&
		target.projectId === event?.fields?.projectId?.text && target.sessionId === event?.fields?.taskId?.text;
	const online = host.status === "connected";
	async function follow(button: HTMLButtonElement, action: "task" | "run") {
		setBusy(true);
		setError("");
		try {
			if (action === "task") {
				if (!verified) return;
				const session = await cache.fetchQuery({ ...referenceOwnerQuery({ hostId: host.hostId, ...target }, connection.baseUrl, host.revision), staleTime: 0 });
				if (!session || session.taskParentId) throw new Error();
				if (!button.isConnected || !currentConnection(host)) return;
				const issue = await projectIssue(target.projectId);
				if (!button.isConnected || !currentConnection(host)) return;
				if (issue) setError(issue);
				else openTask(target.projectId, target.sessionId, check.sequence);
			} else if (runId && inspect) {
				const run = await checkedRun(host, item.id, runId, revision);
				if (button.isConnected && currentConnection(host)) inspect(run);
			}
		} catch {
			setError(action === "task" ? "Source task unavailable." : "Linked run unavailable.");
		} finally {
			setBusy(false);
		}
	}
	return <details className="group/check space-y-3 py-3">
		<summary className="flex cursor-pointer items-center gap-2 rounded-md hover:bg-interactive-hover">
			<Icon className={matched ? "size-4 shrink-0 text-success" : "size-4 shrink-0 text-muted-foreground"} />
			<span className="min-w-0 flex-1">
				{merge?.commit && <span className="mr-2 rounded-full bg-status-merged/10 px-2 py-1 text-xs font-medium text-status-merged">Merged</span>}
				<strong>{merge?.label ?? (issue ? issue.key + (readded ? " · Re-added · " : " · Label added · ") + priorities[issue.fields.priority.integer!] : openingTitle(event) || attemptTitle(event) || event?.fields?.taskId?.text || check.eventId)}</strong>
				{merge?.commit && <span className="block">{merge.title}<span className="block text-xs text-status-merged">AO merge confirmed · {merge.detail}</span></span>}
				<span className={merge?.warning ? "block text-xs text-warning" : "block text-xs text-muted-foreground"}>{matched ? "Matched" : "Skipped · " + reasonText(reason, event)}{openingFacts(event) && " · " + openingFacts(event)} · v{revision}</span>
			</span>
			<time className="text-xs text-muted-foreground" dateTime={check.checkedAt}>{time(check.checkedAt, zone)}</time>
			<ChevronRight className="size-4 shrink-0 text-muted-foreground group-open/check:rotate-90" />
		</summary>
		<LinearEvidence evidence={issue} />
		<p className="text-xs select-text">{stream} · {check.eventId}</p>
		{event ? <>
			<p>Occurred · {time(event.occurredAt, zone, true)}</p>
			{!issue && <Evidence sample={event} names={trigger?.filters?.map(f => f.field)} />}
		</> : <p>Event details unavailable.</p>}
		<p className="font-medium">Filter revision {revision}</p>
		{trigger && trigger.source + "@" + trigger.scope === stream ? <>
			<p>{trigger.source === linearSource ? linearRule(trigger) : trigger.match === "any" ? "Match any" : "Match all"}</p>
			{trigger.source !== linearSource && eventFilters(trigger).map((filter, i) => <p key={i} className="select-text whitespace-pre-wrap">{filter}</p>)}
		</> : <p>Original filters unavailable.</p>}
		<div className="flex flex-wrap gap-2">
			{merge?.url && <Button variant="ghost" onClick={() => void openLinkInSystemBrowser(merge.url!)}>View merged PR</Button>}
			{verified && <Button variant="ghost" data-row={"task-" + check.sequence} disabled={!online || busy}
				onClick={e => void follow(e.currentTarget, "task")}>View source task</Button>}
			{runId && (inspect ? <Button variant="ghost" data-check={check.sequence} data-row={"run-" + runId} disabled={!online || busy}
				onClick={e => void follow(e.currentTarget, "run")}>View run {runId}</Button> : <span>Run {runId} · Details unavailable</span>)}
		</div>
		{error && <p role="alert" className="text-warning">{error}</p>}
	</details>;
}

export function Checks({ versions, ready, target, ...props }: Links & {
	versions: boolean; ready: (pages: number) => void; target?: number;
}) {
	const { host, item } = props;
	const history = useEventChecks(host, item.id);
	const isActive = useActiveProjectLookup(host.hostId);
	const archived = useArchivedProjects(host.hostId, false);
	// The workspace list can change while the host verifies the session.
	const projectIssue = useLatestCallback(async (id: string) => {
		if (isActive(id)) return undefined;
		const projects = await archived.refetch({ throwOnError: true });
		return projects.data?.some(p => p.id === id)
			? "Restore the archived project before opening the source task."
			: "The source project is unavailable on this host.";
	});
	const rows = [...new Map(history.data?.pages.flatMap(p => p.checks).map(c => [c.sequence, c])).values()];
	const readded = linearReadds(rows);
	const online = host.status === "connected";
	const previous = useAutomationVersions(host, item.id, versions && rows.some(c => c.revision !== item.revision));
	const revisions = new Map(previous.data?.pages.flatMap(p => p.versions).map(v => [v.revision, v.trigger]));
	// New checks may have moved the return row onto an older page.
	const done = useEffectEvent(ready);
	const { isFetching, hasNextPage, fetchNextPage, isError } = history;
	const oldest = rows.at(-1)?.sequence;
	useEffect(() => {
		if (online && isFetching) return;
		if (online && !isError && hasNextPage && target && oldest && oldest > target) {
			void fetchNextPage();
			return;
		}
		done(0);
	}, [online, isFetching, isError, hasNextPage, target, oldest, fetchNextPage]);
	return <>
		{online && history.isPending && <Loading label="checks" />}
		{!online && !history.data && <p>Reconnect to see checks.</p>}
		{online && history.error && <ReadError cached={!!history.data} error={history.error} retry={() => void history.refetch()} />}
		{history.data && !rows.length && !history.error && <div className={emptyClass}>
			<Zap /><strong className="text-foreground">No events checked yet</strong>
			<p>{item.trigger?.source === linearSource ? "Only recorded additions appear here. Retained labels don’t create checks." : "New completions will appear here after polling."}</p>
		</div>}
		<div className="divide-y">{rows.map(check => <CheckRow key={check.sequence} {...props} check={check} readded={readded.has(check.sequence)} projectIssue={projectIssue}
			trigger={check.revision === item.revision ? item.trigger : revisions.get(check.revision)} />)}</div>
		{online && history.hasNextPage && <Button variant="quiet" disabled={history.isFetching} onClick={() => void history.fetchNextPage()}>Load older checks</Button>}
		{online && previous.isEnabled && previous.error && <ReadError error={previous.error} cached retry={() => void previous.refetch()} />}
		{online && previous.isEnabled && previous.hasNextPage && rows.some(c => c.revision < item.revision && !revisions.has(c.revision)) &&
			<Button variant="quiet" disabled={previous.isFetching} onClick={() => void previous.fetchNextPage()}>Load older filters</Button>}
	</>;
}
