import { Bell, History } from "lucide-react";
import { HeaderOptions, ScreenHeader } from "./Header";
import { useEffect, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { duplicateTitles } from "./discovery";
import { useOpenComparison } from "./Changes";
import type { PairedClient } from "./client";
import { destination, entryKey, inboxCount, labels, markRead, nextStep, readKey, useInbox, type Entry, type InboxQuery } from "./inboxModel";
import type { Navigation, Route } from "./Shell";
import { ReadingPane, useActivityMarks, useUnconfirmedReceipt, useView } from "./Workspace";
import { useQueue } from "./useQueue";
import { QueryState } from "./TaskList";

function LastSync({ synced, stale }: { synced: number; stale: boolean }) {
	const [, tick] = useState(0);
	useEffect(() => {
		const timer = setInterval(() => tick(n => n + 1), 30000);
		return () => clearInterval(timer);
	}, []);
	const age = Math.floor((Date.now() - synced) / 60000);
	return <small>{stale ? "Last known" : "Updated"} · {age < 1 ? "just now" : age + " min ago"}</small>;
}

interface Other { id: string; label: string; count: string }

function ProjectLink({ other, choose }: { other: Other; choose: (id: string) => void }) {
	const [, history] = useView<Route[]>({ project: other.id }, "history", []);
	const [, activity] = useView({ project: other.id, form: "inbox" }, "activity", false);
	return <button className="ghost inbox-other" data-project={other.id} onClick={() => {
		history([{ page: "Inbox" }]);
		activity(false);
		choose(other.id);
	}}>{other.label} · {other.count} open <ChevronIcon direction="right" /></button>;
}

export type InboxSource = "views" | "list";

export function Inbox({ project, client, attention, nav, other, switchProject }: {
	project: string; client?: PairedClient; attention: InboxQuery; nav: Navigation; other: Other[]; switchProject: (id: string, source: InboxSource) => void;
}) {
	const scope = { project, form: "inbox" };
	const prepareComparison = useOpenComparison();
	const [activity, select] = useView(scope, "activity", false);
	const updates = useInbox(client, project);
	const [seen, mark] = useActivityMarks(project);
	const [since, start] = useView(scope, "since", Date.now());
	useEffect(() => { start(since); }, []);
	const unread = (e: Entry) => e.updated && seen[readKey(e)] !== e.updated &&
		(e.status ? e.status === "unread" : Date.parse(e.updated) > since);
	const requests = attention.value?.rows.filter(e => e.project === project) ?? [];
	const events = updates.value?.rows ?? [];
	const query = activity ? updates : attention;
	const rows = activity ? events : requests;
	const queue = useQueue();
	const empty = query.complete && !rows.length;
	const receipt = useUnconfirmedReceipt(!activity && empty ? project : undefined);
	const unseen = events.filter(unread).length;
	const needsLabel = "Needs you · " + inboxCount(attention, requests.length);
	const activityLabel = "Activity · " + inboxCount(updates, unseen) + " unread";
	const links = (source: InboxSource) => other.map(item =>
		<ProjectLink key={item.id} other={item} choose={id => switchProject(id, source)} />);
	const duplicates = duplicateTitles(rows.map(e => e.title || e.ref));
	// A historical needs_input notification identifies the session only.
	// An unrelated pending request must never supply its message pin.
	function open(e: Entry, button: HTMLButtonElement) {
		const detail = destination(e);
		if (activity) mark(markRead(seen, events, e));
		if (detail) {
			prepareComparison(project, detail);
			nav.select(detail, button);
		}
	}
	return <>
		<ScreenHeader title={activity ? activityLabel : needsLabel} state="Inbox">
			<HeaderOptions>
				<div role="group" aria-label="Inbox view">
					<button className="ghost" aria-pressed={!activity} onClick={() => select(false)}><Bell />{needsLabel}</button>
					<button className="ghost" aria-pressed={activity} onClick={() => select(true)}><History />{activityLabel}</button>
				</div>
				{other.length > 0 && <div role="group" aria-label="Other projects"><strong>Other projects</strong>{links("views")}</div>}
				{query.synced && <LastSync synced={query.synced} stale={query.stale} />}
			</HeaderOptions>
		</ScreenHeader>
		<ReadingPane ordered refreshLabel="Inbox" refresh={() => Promise.all([attention.refreshIfIdle(), updates.refreshIfIdle()])}
			key={String(activity)} scope={{ ...scope, form: activity ? "activity" : "attention" }} label={activity ? "Activity" : "Needs you"}>
			<QueryState query={query} name={activity ? "recent activity" : "human requests"} />
			{!client && <p>Offline · Reconnect to check what’s still open.</p>}
			{query.error && client && !query.error.unsupported && <button className="ghost" onClick={query.refreshIfIdle}>Retry</button>}
			{!rows.length && query.value?.more && <p>No matches on these pages. Load more to check further.</p>}
			{receipt && <p role="status">Receipt unconfirmed. Check the task on this phone.</p>}
			{empty && !receipt && (activity || !queue?.busy) && <section className="inbox-empty">
				<h2>{activity ? "No recent activity" : "All caught up"}</h2>
				{!activity && <p>No open requests in this project.</p>}
			</section>}
			{rows.map(e => {
				const key = entryKey(e);
				const detail = destination(e);
				const subject = e.title || e.ref;
				const owner = e.task ?? e.item ?? e.group;
				const actor = e.agent !== e.task ? e.agent : undefined;
				const cue = [actor, duplicates.has(subject) && owner, e.number && "PR #" + e.number, e.revision && "r" + e.revision,
					activity && e.updated && new Date(e.updated).toLocaleString(), activity && !detail && "History only"].filter(Boolean).join(" · ");
				const copy = <span className="task-copy">
					<strong title={subject}>{subject}</strong>
					<small>
						<span className={"task-status " + (activity ? "" : "attention")}>{labels[e.kind]}</span>
						{cue && " · " + cue}
						{!activity && nextStep[e.kind] && <span className="consequence">{nextStep[e.kind]}</span>}
						{owner && !duplicates.has(subject) && <span className="row-id"> · {owner}</span>}
					</small>
				</span>;
				if (!detail && !activity) return <div key={key} data-anchor={key} className="task-row inbox-row">{copy}</div>;
				return <button key={key} data-anchor={key} data-destination={JSON.stringify(detail)} className="task-row inbox-row"
					aria-pressed={!!detail && JSON.stringify(nav.route.detail) === JSON.stringify(detail)}
					onClick={event => open(e, event.currentTarget)}>
					{copy}
					{activity && unread(e) ? <span className="unread" role="img" aria-label="Unread" /> : detail && <ChevronIcon direction="right" />}
				</button>;
			})}
			{query.previous && <button className="secondary" data-destination={JSON.stringify(["previous", project, activity, query.value?.pages])}
				disabled={!query.verified || query.paging} aria-busy={query.paging} onClick={query.previous}>Earlier pages</button>}
			{query.value?.more && <button className="secondary" data-destination={JSON.stringify(["more", project, activity, query.value?.pages])}
				disabled={!query.verified || query.paging} aria-busy={query.paging} onClick={query.more}>
				Partial count · Load more {activity ? "activity" : "requests"}</button>}
			{!activity && (other.length === 1 ? links("list") : other.length > 1 &&
				<details className="other-projects"><summary>{other.length} other projects need you</summary>{links("list")}</details>)}
		</ReadingPane>
	</>;
}
