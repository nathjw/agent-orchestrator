import { BusyIcon } from "./BusyIcon";
import { Bell, Bot, ChevronDown, ChevronUp, CircleAlert, CircleCheck, CircleStop, CircleX, ClipboardCheck, Gauge,
	GitMerge, GitPullRequest, GitPullRequestClosed, History, ListOrdered, MessageCircle,
	MessageCircleQuestionMark, MessageSquareDiff, ReceiptText, ShieldCheck, Workflow, type LucideIcon } from "lucide-react";
import { HeaderOptions, ScreenHeader } from "./Header";
import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { useLocalClock, type Stamp } from "./ChatTime";
import { useOpenComparison } from "./Changes";
import type { PairedClient } from "./client";
import { destination, entryKey, inboxCount, labels, markRead, nextStep, readKey, useInbox, type Entry, type InboxQuery } from "./inboxModel";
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

const subjectOf = (e: Entry) => e.title || e.ref;
const ownerOf = (e: Entry) => e.task ?? e.item ?? e.group;

// Multiple updates from one session do not make its own title ambiguous.
function ambiguousSubjects(rows: Entry[]) {
	const owners = new Map<string, string>();
	const ambiguous = new Set<string>();
	for (const row of rows) {
		const owner = ownerOf(row);
		if (!owner) continue;
		const title = subjectOf(row);
		if (owners.has(title) && owners.get(title) !== owner) ambiguous.add(title);
		owners.set(title, owner);
	}
	return ambiguous;
}

// When a title is clamped, check the reference itself. It can still be
// visible near the start, or obscured by the ellipsis on the second line.
function referenceVisible(title: HTMLElement, ref: string) {
	if (title.scrollHeight <= title.clientHeight) return true;
	const text = title.firstChild;
	if (!(text instanceof Text)) return false;
	const start = text.data.indexOf(ref);
	if (start < 0) return false;
	const range = document.createRange();
	range.setStart(text, start);
	range.setEnd(text, start + ref.length);
	const bounds = title.getBoundingClientRect();
	const style = getComputedStyle(title);
	const firstLine = bounds.top + parseFloat(style.lineHeight);
	const ellipsis = bounds.right - parseFloat(style.fontSize);
	const rects = Array.from(range.getClientRects());
	return rects.length > 0 && rects.every(rect => rect.width > 0 && rect.bottom <= bounds.bottom &&
		(rect.bottom <= firstLine || rect.right <= ellipsis));
}

function InboxCopy({ entry: e, ambiguous, wrap, time, historyOnly, step }: {
	entry: Entry; ambiguous: boolean; wrap: boolean; time?: Stamp; historyOnly: boolean; step?: string;
}) {
	const subject = subjectOf(e);
	const title = useRef<HTMLElement>(null);
	const references = e.number ? subject.match(/#\d+/g) : null;
	const unique = references?.length === 1 && references[0] === "#" + e.number ? references[0] : undefined;
	const [visible, setVisible] = useState(false);
	useLayoutEffect(() => {
		const el = title.current;
		if (!el || !unique) return;
		const measure = () => setVisible(referenceVisible(el, unique));
		measure();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [subject, unique, wrap]);

	const owner = ownerOf(e);
	const actor = e.agent !== owner && e.agent !== subject && e.agent;
	const showOwner = owner && owner !== subject && ambiguous;
	const pr = e.number && !(unique && visible) && "PR #" + e.number;
	const cue = [actor, showOwner && owner, pr, e.revision && "r" + e.revision, historyOnly && "History only"].filter(Boolean).join(" · ");
	const Icon = icons[e.kind];
	return <>
		<Icon aria-hidden strokeWidth={1.7} />
		<span className="inbox-copy">
			<strong ref={title} title={subject} className={wrap ? "wrap" : undefined}>{subject}</strong>
			<small>
				<span><span className="task-status">{labels[e.kind]}</span>{cue && " · " + cue}
					{owner && owner !== subject && !showOwner && <span className="row-id"> · {owner}</span>}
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
	const ambiguous = ambiguousSubjects(rows);
	const stamp = useActivityDates(activity);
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
				const copy = <InboxCopy entry={e} ambiguous={ambiguous.has(subjectOf(e))} wrap={scale > 1}
					time={time} historyOnly={activity && !detail} step={activity ? undefined : nextStep[e.kind]} />;
				if (!detail && !activity) return <div key={key} data-anchor={key} className={className}>{copy}</div>;
				return <Fragment key={key}>
					{time?.day && <h2 className="inbox-day">{time.day}</h2>}
					<button data-anchor={key} data-destination={JSON.stringify(detail)} className={className}
						data-tone={activity ? eventTone(e.kind) : "attention"}
						aria-pressed={detail && JSON.stringify(nav.route.detail) === JSON.stringify(detail)}
						onClick={event => open(e, event.currentTarget)}>
						{copy}
						{activity && unread(e) ? <span className="unread" role="img" aria-label="Unread" /> : detail && <ChevronIcon direction="right" />}
					</button>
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
