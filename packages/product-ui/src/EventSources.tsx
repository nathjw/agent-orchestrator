import { workflowLabel } from "./WorkflowPicker";
import { useRef, useState, type ReactNode } from "react";
import { guidance, healthLabel, noConnection, resyncWarning, workflowSource, type Health } from "./workflow-source";

type Entry = { source: { id: string; scope: string; resource?: string; workflowId?: string; discoverWorkflows?: boolean }; health: Health };
type Consumer = { id: string; displayName: string; enabled: boolean; trigger?: { source?: string; scope?: string } };
type Props<T extends Consumer> = {
	owner?: object; entries: Entry[]; items: T[]; current: boolean; refresh: () => void;
	check: (scope: string, gaps?: number) => Promise<Health>;
	consumer: (item: T) => ReactNode;
	button: (label: string, click: () => void, disabled: boolean) => ReactNode;
	confirm: (description: string, cancel: () => void, proceed: () => void, disabled: boolean) => ReactNode;
};

function Source<T extends Consumer>({ entry: { source, health }, owner, items, current, check, refresh, consumer, button, confirm }: Props<T> & { entry: Entry }) {
	const [review, setReview] = useState<string>();
	const [busy, setBusy] = useState(false);
	const [feedback, setFeedback] = useState<{ status?: string; text: string }>();
	const active = useRef(false);
	const github = source.id === workflowSource;
	const workflow = workflowLabel(owner, source.scope) ?? "Workflow " + source.workflowId;
	const name = github ? "GitHub · " + source.resource + (source.workflowId ? " · " + workflow : "")
		: "AO journal · " + (source.scope === "__standalone__" ? "Standalone tasks" : source.scope);
	const users = items.filter(a => a.trigger?.source === source.id && a.trigger.scope === source.scope);
	const snapshot = JSON.stringify([health.gaps, health.resyncRequired, users.map(a => [a.id, a.enabled])]);
	const activeUsers = users.some(a => a.enabled);
	const status = JSON.stringify([health.checkedAt, health.failure, health.gaps, health.resyncRequired]);
	const message = current && (!feedback?.status || feedback.status === status) && feedback?.text;
	const time = (value?: string | null) => value ? new Date(value).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "Unknown";
	const issue = github && guidance(health);
	const disabled = busy || !current;
	async function run(resync: boolean) {
		if (active.current || disabled || resync && review !== snapshot) return;
		active.current = true;
		setReview(undefined);
		setBusy(true);
		setFeedback(undefined);
		// A probe never updates the durable health record. A later host poll
		// supersedes its result even when the probe reply arrives last.
		const report = (text: string) => setFeedback({ status: resync ? undefined : status, text });
		try {
			const result = await check(source.scope, resync ? health.gaps : undefined);
			if (!Number.isSafeInteger(result.gaps) || typeof result.more !== "boolean" ||
				resync && (result.resyncRequired || result.gaps !== health.gaps)) throw new Error();
			report(guidance(result) || (resync ? "Resync accepted. Watch for the next successful check." :
				result.succeededAt ? "Access verified · " + time(result.succeededAt) : "Access could not be verified."));
		} catch {
			report(resync ? "Couldn’t confirm resync. Refresh and review coverage before trying again." : "Couldn’t verify access. Check the connection on the host.");
		} finally {
			if (resync) refresh();
			active.current = false;
			setBusy(false);
		}
	}
	return <section className="next-schedule space-y-2 rounded-xl border bg-muted/50 p-4">
		<h3 className="font-semibold">{name}</h3>
		<p>{!current ? "Last known status · " : ""}{source.discoverWorkflows ? "Host connection" :
			users.length && !activeUsers && !issue ? "Polling paused" : healthLabel(health, source.id)}</p>
		{!source.discoverWorkflows && <>
			<small className="block text-muted-foreground">Last successful check · {time(health.succeededAt)}</small>
			<small className="block text-muted-foreground">Next poll · {current && !health.resyncRequired && activeUsers ? time(health.nextPollAt) : "—"}</small>
			{health.gaps > 0 && <small className="block">Recorded coverage gaps · {health.gaps}</small>}
		</>}
		{issue && <p className="hint rounded-md bg-interactive-active p-3">{issue}</p>}
		{users.length > 0 && <div>
			<small>Used by {users.length} {users.length === 1 ? "automation" : "automations"}</small>
			{users.map(consumer)}
		</div>}
		{github && button("Check access", () => void run(false), disabled)}
		{github && source.workflowId && health.resyncRequired && health.gaps > 0 && button("Review resync", () => setReview(snapshot), disabled)}
		{review && confirm(name + " · " + users.length + (users.length === 1 ? " automation affected. " : " automations affected. ") + resyncWarning +
			(review !== snapshot ? " Source changed. Cancel and review again." : ""), () => setReview(undefined), () => void run(true), disabled || review !== snapshot)}
		{(busy || message) && <p role="status">{busy ? "Checking…" : message}</p>}
	</section>;
}

export function EventSources<T extends Consumer>(props: Props<T>) {
	const { entries, items } = props;
	const subscribed = new Set(entries.filter(e => e.source.workflowId).map(e => e.source.scope.split(".")[0]));
	const rows = entries.filter(({ source }) => source.id === workflowSource
		? !source.discoverWorkflows || !subscribed.has(source.scope)
		: items.some(item => item.trigger?.source === source.id && item.trigger.scope === source.scope));
	return <>
		<p>The host checks for events. No inbound webhooks.</p>
		{!entries.some(e => e.source.discoverWorkflows) && <p role="status" className="hint rounded-md bg-warning/10 p-3">{noConnection}</p>}
		{rows.map(entry => <Source {...props} entry={entry} key={entry.source.id + "@" + entry.source.scope} />)}
	</>;
}
