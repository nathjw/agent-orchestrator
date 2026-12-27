import { HeaderOptions, ScreenHeader } from "./Header";
import { useEffect, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { useOpenComparison } from "./Changes";
import type { PairedClient } from "./client";
import { destination, entryKey, labels, markRead, readKey, useInbox, type Entry, type InboxQuery } from "./inboxModel";
import type { Navigation, Route } from "./Shell";
import { ReadingPane, useActivityMarks, useView } from "./Workspace";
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

interface Other { id: string; label: string; count: number }

function ProjectLink({ other, choose }: { other: Other; choose: (id: string) => void }) {
	const [, history] = useView<Route[]>({ project: other.id }, "history", []);
	const [, activity] = useView({ project: other.id, form: "inbox" }, "activity", false);
	return <button className="ghost inbox-other" onClick={() => {
		history([{ page: "Inbox" }]);
		activity(false);
		choose(other.id);
	}}>{other.label} · {other.count} open <ChevronIcon direction="right" /></button>;
}

export function Inbox({ project, client, attention, nav, other, switchProject }: {
	project: string; client?: PairedClient; attention: InboxQuery; nav: Navigation; other: Other[]; switchProject: (id: string) => void;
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
	const incomplete = query.stale || !!query.value?.more;
	const unseen = events.filter(unread).length;
	function count(q: InboxQuery, n: number) {
		return !q.value ? q.error || !client ? "?" : "…" : n + (q.value.more ? "+" : "") + (q.stale ? "?" : "");
	}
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
		<ScreenHeader title="Inbox" state={activity ? "Activity · " + count(updates, unseen) + " unread" :
			"Needs you · " + count(attention, requests.length)}>
			<HeaderOptions>
				<div role="group" aria-label="Inbox view">
					<button className="ghost" aria-pressed={!activity} onClick={() => select(false)}>Needs you · {count(attention, requests.length)}</button>
					<button className="ghost" aria-pressed={activity} onClick={() => select(true)}>Activity · {count(updates, unseen)} unread</button>
				</div>
				{query.synced && <LastSync synced={query.synced} stale={query.stale} />}
			</HeaderOptions>
			<HeaderOptions more><button className="ghost" disabled={!client || query.loading}
				onClick={() => { attention.refresh(); updates.refresh(); }}>Refresh Inbox</button></HeaderOptions>
		</ScreenHeader>
		<ReadingPane key={String(activity)} scope={{ ...scope, form: activity ? "activity" : "attention" }} label={activity ? "Activity" : "Needs you"}>
			<QueryState query={query} name={activity ? "recent activity" : "human requests"} />
			{!client && <p>Offline · Reconnect to check what’s still open.</p>}
			{other.length === 1 ? <ProjectLink other={other[0]} choose={switchProject} /> :
				other.length > 1 && <details><summary>{other.length} other projects need you</summary>
					{other.map(item => <ProjectLink key={item.id} other={item} choose={switchProject} />)}
				</details>}
			{query.value && !rows.length && !incomplete && !query.loading && <section className="inbox-empty">
				<h2>{activity ? "No recent activity" : "All caught up"}</h2>
				{!activity && <p>No open requests in this project.</p>}
			</section>}
			{rows.map(e => {
				const key = entryKey(e);
				const detail = destination(e);
				const subject = e.title || e.ref;
				return <button key={key} data-anchor={key} className="task-row inbox-row" disabled={!detail && !activity}
					aria-pressed={!!detail && JSON.stringify(nav.route.detail) === JSON.stringify(detail)}
					onClick={event => open(e, event.currentTarget)}>
					<span className="task-copy">
						<span className={"task-status " + (activity ? "" : "attention")}>{labels[e.kind]}</span>
						<strong>{subject}</strong>
						<small>{[e.agent ?? e.item ?? e.group, e.number && "#" + e.number, e.revision && "r" + e.revision,
							e.updated && new Date(e.updated).toLocaleString(), !detail && "History only"].filter(Boolean).join(" · ")}</small>
					</span>
					{activity && unread(e) ? <span className="unread" role="img" aria-label="Unread" /> : detail && <ChevronIcon direction="right" />}
				</button>;
			})}
			{query.previous && <button className="secondary" disabled={!client || query.loading} onClick={query.previous}>Earlier pages</button>}
			{query.value?.more && <button className="secondary" disabled={!client || query.loading} onClick={query.more}>
				Partial count · Load more {activity ? "activity" : "requests"}</button>}
		</ReadingPane>
	</>;
}
