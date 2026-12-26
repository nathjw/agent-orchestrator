import { useEffect, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import type { PairedClient } from "./client";
import { destination, entryKey, labels, useInbox, type Entry, type InboxQuery } from "./inboxModel";
import type { Navigation, Route } from "./Shell";
import { ReadingPane, useView } from "./Workspace";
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
	const [activity, select] = useView(scope, "activity", false);
	const updates = useInbox(client, project);
	const [seen, mark] = useView<Record<string, string>>(scope, "seen", {});
	const [since, start] = useView(scope, "since", Date.now());
	useEffect(() => { start(since); }, []);
	const unread = (e: Entry) => e.updated && seen[entryKey(e)] !== e.updated &&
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
	function target(e: Entry) {
		if (e.kind === "needs_input" && !attention.stale && !attention.value?.more) {
			const matches = requests.filter(r => r.task === e.task && r.created === e.created &&
				r.agent === e.agent && r.agentCreated === e.agentCreated && (r.kind === "user_input" || r.kind === "approval"));
			if (matches.length === 1) return destination(matches[0]);
		}
		return destination(e);
	}
	function open(e: Entry, button: HTMLButtonElement) {
		const detail = target(e);
		if (activity && e.updated) mark({ ...Object.fromEntries(Object.entries(seen).slice(-99)), [entryKey(e)]: e.updated });
		if (detail) nav.select(detail, button);
	}
	return <>
		<div className="bar">
			<h1>Inbox</h1>
			{query.synced && <LastSync synced={query.synced} stale={query.stale} />}
			<button className="ghost" aria-label="Refresh Inbox" disabled={!client || query.loading}
				onClick={() => { attention.refresh(); updates.refresh(); }}>Refresh</button>
		</div>
		<div className="tabs" role="group" aria-label="Inbox view">
			<button aria-pressed={!activity} onClick={() => select(false)}>Needs you · {count(attention, requests.length)}</button>
			<button aria-pressed={activity} onClick={() => select(true)} aria-label={"Activity · " + count(updates, unseen) + " unread"}>
				Activity · {count(updates, unseen)}</button>
		</div>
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
				const detail = target(e);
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
