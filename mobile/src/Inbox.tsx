import { BusyIcon } from "./BusyIcon";
import { Bell, Bot, CheckCheck, ChevronDown, ChevronUp, CircleAlert, CircleCheck, CircleStop, CircleX, ClipboardCheck, Gauge,
	GitMerge, GitPullRequest, GitPullRequestClosed, History, ListOrdered, MessageCircle,
	MessageCircleQuestionMark, MessageSquareDiff, ReceiptText, ShieldCheck, Workflow, type LucideIcon } from "lucide-react";
import { HeaderOptions, ScreenHeader } from "./Header";
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { useLocalClock, type Stamp } from "./ChatTime";
import { useOpenComparison } from "./Changes";
import type { PairedClient } from "./client";
import { actorOf, ownerOf, subjectOf, useInboxTitles, type InboxHint } from "./inboxTitles";
import { activityReads, destination, entryKey, inboxCount, labels, markRead, nextStep, useInbox, type Entry, type InboxQuery } from "./inboxModel";
import type { Navigation, Route } from "./Shell";
import { ReadingPane, useActivityMarks, useUnconfirmedReceipt, useView } from "./Workspace";
import { useWindow } from "./window";
import { useQueue } from "./useQueue";
import { QueryState } from "./TaskList";

const icons: Record<Entry["kind"], LucideIcon | typeof BusyIcon> = {
	gate: Workflow, inspection: ReceiptText, planning: ClipboardCheck, approval: ShieldCheck,
	user_input: MessageCircleQuestionMark, waiting_input: MessageCircleQuestionMark, blocked: CircleAlert,
	setup: CircleX, recovery: CircleAlert, item: ListOrdered, queue: ListOrdered, cost: Gauge, group_cost: Gauge,
	merge: GitMerge, review: GitPullRequest, ci_pending: BusyIcon, ci_failing: CircleX, ci_passing: CircleCheck,
	automation: Bot, active: BusyIcon, idle: MessageCircle, exited: CircleStop, needs_input: MessageCircleQuestionMark,
	review_completed: ClipboardCheck, review_changes_requested: MessageSquareDiff, pr_closed_unmerged: GitPullRequestClosed,
	pr_merged: GitMerge, ready_to_merge: GitPullRequest, work_queue_start_failed: CircleX, work_queue_failed: CircleX,
};

function eventTone(kind: Entry["kind"]) {
	switch (kind) {
		case "idle": case "exited": case "pr_closed_unmerged": return "muted";
		case "automation": return "automation";
		case "pr_merged": return "merged";
		case "setup": case "ci_failing": case "work_queue_start_failed": case "work_queue_failed": return "failure";
		case "active": case "ci_pending": case "ci_passing": case "review_completed": case "ready_to_merge": return "progress";
		default: return "attention";
	}
}

function useActivityDates(active: boolean) {
	const { clock, date, full } = useLocalClock();
	const [day, advance] = useState(0);
	useEffect(() => {
		if (!active) return;
		// Schedule the next local midnight, including short and long DST days.
		const now = new Date();
		const next = new Date(now).setHours(24, 0, 0, 0);
		const timer = setTimeout(() => advance(n => n + 1), next - now.getTime());
		return () => clearTimeout(timer);
	}, [active, clock, day]);
	return useMemo(() => {
		if (!active) return;
		const today = new Date();
		const yesterday = new Date(today);
		yesterday.setDate(today.getDate() - 1);
		const short = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
		const relative = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
		function relativeDay(offset: number) {
			const label = relative.format(offset, "day");
			return label[0].toLocaleUpperCase() + label.slice(1);
		}
		function heading(at: Date) {
			if (at.toDateString() === today.toDateString()) return relativeDay(0);
			if (at.toDateString() === yesterday.toDateString()) return relativeDay(-1);
			return (at.getFullYear() === today.getFullYear() ? short : date).format(at);
		}
		return (updated: Entry["updated"], previous: Entry["updated"]) => {
			if (!updated) return;
			const at = new Date(updated);
			const sameDay = previous && at.toDateString() === new Date(previous).toDateString();
			return { at: updated, day: sameDay ? undefined : heading(at), short: clock.format(at), exact: full.format(at) };
		};
	}, [active, clock, date, full, day]);
}

function InboxCopy({ entry: e, hint, wrap, time, historyOnly, step }: {
	entry: Entry; hint: InboxHint; wrap: boolean; time?: Stamp; historyOnly: boolean; step?: string;
}) {
	const subject = subjectOf(e);
	const owner = ownerOf(e);
	const cue = [actorOf(e), hint.owner, hint.pr, e.revision && "r" + e.revision, historyOnly && "History only"].filter(Boolean).join(" · ");
	const Icon = icons[e.kind];
	return <>
		<Icon aria-hidden strokeWidth={1.7} />
		<span className="inbox-copy">
			<strong ref={hint.title} title={subject} className={wrap ? "wrap" : undefined}>{subject}</strong>
			<small>
				<span><span className="task-status">{labels[e.kind]}</span>{cue && " · " + cue}
					{owner && owner !== subject && owner !== hint.owner && <span className="row-id"> · {owner}</span>}
				</span>
				{time && <time dateTime={time.at} aria-label={time.exact}>{time.short}</time>}
				{step && <span className="consequence">{step}</span>}
			</small>
		</span>
	</>;
}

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

const emptyRows: Entry[] = [];

export type InboxSource = "views" | "list";

export function Inbox({ project, client, attention, nav, other, switchProject }: {
	project: string; client?: PairedClient; attention: InboxQuery; nav: Navigation; other: Other[]; switchProject: (id: string, source: InboxSource) => void;
}) {
	const scope = { project, form: "inbox" };
	const prepareComparison = useOpenComparison();
	const { scale } = useWindow();
	const [activity, select] = useView(scope, "activity", false);
	const updates = useInbox(client, project);
	const [seen, mark] = useActivityMarks(project);
	const [since, start] = useView<number | string | undefined>(scope, "since", undefined);
	const snapshot = updates.value?.snapshot;
	useEffect(() => {
		if (updates.verified && since === undefined) start(snapshot ?? Date.now());
	}, [updates.verified, since, snapshot]);
	const { unread, epoch, covered } = activityReads(seen, since, snapshot);
	const requests = useMemo(() => attention.value?.rows.filter(e => e.project === project) ?? [], [attention.value, project]);
	const events = updates.value?.rows ?? emptyRows;
	const query = activity ? updates : attention;
	const rows = activity ? events : requests;
	const queue = useQueue();
	const empty = query.complete && !rows.length;
	const receipt = useUnconfirmedReceipt(!activity && empty ? project : undefined);
	const unseen = events.filter(unread).length;
	const needsLabel = "Needs you · " + inboxCount(attention, requests.length);
	const partial = updates.value?.partial && !covered;
	const count = updates.value ? unseen + (partial ? "+" : "") + (updates.verified ? "" : "?") : inboxCount(updates, unseen);
	const activityLabel = "Activity · " + count + " unread";
	const links = (source: InboxSource) => other.map(item =>
		<ProjectLink key={item.id} other={item} choose={id => switchProject(id, source)} />);
	const hints = useInboxTitles(rows, scale);
	const [failure, fail] = useState("");
	const [result, announce] = useState("");
	const [clearing, clear] = useState(false);
	const latest = useRef(updates);
	latest.current = updates;
	async function save(entry?: Entry, dot?: HTMLButtonElement) {
		fail("");
		announce("");
		if (!updates.verified || !client) {
			fail("Couldn’t verify Activity. Refresh and try again.");
			return;
		}
		if (!entry && !snapshot) {
			fail("Update AO on the host to mark all activity as read.");
			return;
		}
		if (!entry) clear(true);
		const continuity = client.continuity;
		const opener = dot?.previousElementSibling;
		const focused = dot && document.activeElement === dot;
		try {
			await mark(current => entry ? markRead(current, events, entry, epoch) : { through: snapshot! },
				client.signal, () => client.continuity === continuity && latest.current.verified &&
					latest.current.value?.snapshot?.split(":")[0] === snapshot?.split(":")[0]);
			if (focused && opener instanceof HTMLButtonElement && (document.activeElement === dot || document.activeElement === document.body))
				opener.focus({ preventScroll: true });
			announce(entry ? "Update marked as read." : "Current updates marked as read.");
		} catch {
			fail("Couldn’t save read status on this phone. Try again.");
		} finally {
			if (!entry) clear(false);
		}
	}
	const action = activity && (unseen > 0 || partial) ? {
		label: "Mark all as read", icon: <CheckCheck aria-hidden className="inbox-check" />, disabled: clearing, run: () => void save(),
	} : undefined;
	const stamp = useActivityDates(activity);
	// A historical needs_input notification identifies the session only.
	// An unrelated pending request must never supply its message pin.
	function open(e: Entry, button: HTMLButtonElement) {
		const detail = destination(e);
		if (activity && unread(e)) void save(e);
		if (detail) {
			prepareComparison(project, detail);
			nav.select(detail, button);
		}
	}
	return <>
		<ScreenHeader title={activity ? activityLabel : needsLabel} state="Inbox" action={action}>
			<HeaderOptions>
				<div role="group" aria-label="Inbox view">
					<button className="ghost" aria-pressed={!activity} onClick={() => select(false)}><Bell />{needsLabel}</button>
					<button className="ghost" aria-pressed={activity} onClick={() => select(true)}><History />{activityLabel}</button>
				</div>
				{other.length > 0 && <div role="group" aria-label="Other projects"><strong>Other projects</strong>{links("views")}</div>}
				{query.synced && <LastSync synced={query.synced} stale={query.stale} />}
			</HeaderOptions>
		</ScreenHeader>
		<span className="sr-only" aria-live="polite">{result}</span>
		{activity && failure && <p role="status">{failure}</p>}
		<ReadingPane ordered refreshLabel="Inbox" refresh={() => Promise.all([attention.refreshIfIdle(), updates.refreshIfIdle()])}
			key={String(activity)} scope={{ ...scope, form: activity ? "activity" : "attention" }} label={activity ? "Activity" : "Needs you"}>
			<QueryState query={query} pane name={activity ? "recent activity" : "human requests"} />
			{query.error && client && !query.error.unsupported && <button className="ghost" onClick={query.refreshIfIdle}>Retry</button>}
			{!rows.length && query.value?.more && <p>No matches on these pages. Load more to check further.</p>}
			{receipt && <p role="status">Receipt unconfirmed. Check the task on this phone.</p>}
			{empty && !receipt && (activity || !queue?.busy) && <section className="inbox-empty">
				<h2>{activity ? "No recent activity" : "All caught up"}</h2>
				{!activity && <p>No open requests in this project.</p>}
			</section>}
			{rows.map((e, index) => {
				const key = entryKey(e);
				const detail = destination(e);
				const time = stamp?.(e.updated, rows[index - 1]?.updated);
				const className = "task-row inbox-row " + (activity ? "inbox-event" : "inbox-request");
				const hint = hints(key);
				const copy = <InboxCopy entry={e} hint={hint} wrap={scale > 1}
					time={time} historyOnly={activity && !detail} step={activity ? undefined : nextStep[e.kind]} />;
				if (!detail && !activity) return <div key={key} data-anchor={key} className={className}>{copy}</div>;
				const pending = activity && unread(e);
				const selected = detail && JSON.stringify(nav.route.detail) === JSON.stringify(detail);
				const version = activity && JSON.stringify([key, epoch, e.activityVersion, e.updated, pending]);
				const main = <button key={key} data-anchor={key} data-destination={JSON.stringify(detail)}
					data-activity-action={activity ? "open:" + version : undefined}
					className={activity ? "inbox-open" : className} data-tone={activity ? undefined : "attention"}
					aria-pressed={selected} onClick={event => open(e, event.currentTarget)}>
					{copy}
					{pending ? <span className="sr-only">Unread</span> : detail && <ChevronIcon direction="right" />}
				</button>;
				if (!activity) return main;
				return <Fragment key={key}>
					{time?.day && <h2 className="inbox-day">{time.day}</h2>}
					<div className={className} data-tone={eventTone(e.kind)}>
						{main}
						{pending && <button className="ghost inbox-mark" data-activity-action={"read:" + version}
							aria-label={["Mark as read", subjectOf(e), labels[e.kind], actorOf(e), hint.owner, hint.pr, time?.exact].filter(Boolean).join(" · ")}
							onClick={event => void save(e, event.currentTarget)}><span className="unread" /></button>}
					</div>
				</Fragment>;
			})}
			{query.previous && <button className="inline-action" data-destination={JSON.stringify(["previous", project, activity, query.value?.pages])}
				disabled={!query.verified || query.paging} aria-busy={query.paging} onClick={query.previous}><ChevronUp />Earlier pages</button>}
			{query.value?.more && <button className="inline-action" data-destination={JSON.stringify(["more", project, activity, query.value?.pages])}
				disabled={!query.verified || query.paging} aria-busy={query.paging} onClick={query.more}>
				<ChevronDown />Partial count · Load more {activity ? "activity" : "requests"}</button>}
			{!activity && (other.length === 1 ? links("list") : other.length > 1 &&
				<details className="other-projects"><summary>{other.length} other projects need you</summary>{links("list")}</details>)}
		</ReadingPane>
	</>;
}
