import { linearSource, linearGuidance, linearPollStatus, disconnected } from "./linear-source";
import { workflowLabel } from "./WorkflowPicker";
import { useRef, useState, type ReactNode } from "react";
import { openingFor, type Opening, guidance, healthLabel, noConnection, resyncWarning, workflowSource, type Health } from "./workflow-source";

type Entry = { source: { id: string; scope: string; resource?: string; workflowId?: string; discoverWorkflows?: boolean; discoverLinear?: boolean; labelId?: string }; health: Health };
type Consumer = { id: string; displayName: string; enabled: boolean; trigger?: { source?: string; scope?: string } };
type Props<T extends Consumer> = {
	owner?: object; entries: Entry[]; items: T[]; current: boolean; refresh: () => void;
	check: (source: typeof linearSource | typeof workflowSource | Opening["source"], scope: string, gaps?: number) => Promise<Health>;
	single?: boolean;
	present?: (source: Entry["source"], name: string, status: string, detail: ReactNode) => ReactNode;
	consumer: (item: T) => ReactNode;
	button: (label: string, click: () => void, disabled: boolean) => ReactNode;
	confirm: (description: string, cancel: () => void, proceed: () => void, disabled: boolean) => ReactNode;
};

function Source<T extends Consumer>({ entry: { source, health }, owner, items, current, check, refresh, consumer, button, confirm, present }: Props<T> & { entry: Entry }) {
	const [review, setReview] = useState<string>();
	const [busy, setBusy] = useState(false);
	const [feedback, setFeedback] = useState<{ status?: string; text: string }>();
	const active = useRef(false);
	const linear = source.id === linearSource;
	const opening = openingFor(source.id);
	const github = source.id === workflowSource || !!opening;
	const workflow = workflowLabel(owner, source.scope) ?? "Workflow " + source.workflowId;
	const name = linear ? "Linear · " + source.resource + (source.labelId ? " · Label " + source.labelId : "") : opening ? opening.title + " · " + source.resource : github ? "GitHub · " + source.resource + (source.workflowId ? " · " + workflow : "")
		: "AO journal · " + (source.scope === "__standalone__" ? "Standalone tasks" : source.scope);
	const users = items.filter(a => a.trigger?.source === source.id && a.trigger.scope === source.scope);
	const snapshot = JSON.stringify([health.gaps, health.resyncRequired, users.map(a => [a.id, a.enabled])]);
	const activeUsers = users.some(a => a.enabled);
	const status = JSON.stringify([health.checkedAt, health.failure, health.gaps, health.resyncRequired]);
	const message = current && (!feedback?.status || feedback.status === status) && feedback?.text;
	const time = (value?: string | null) => value ? new Date(value).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "Unknown";
	const issue = linear ? linearGuidance(health) : github && guidance(health, source.id);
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
			const result = await check(linear ? linearSource : opening?.source ?? workflowSource, source.scope, resync ? health.gaps : undefined);
			if (!Number.isSafeInteger(result.gaps) || typeof result.more !== "boolean" ||
				resync && (result.resyncRequired || result.gaps !== health.gaps)) throw new Error();
			report((linear ? linearGuidance(result) : guidance(result, source.id)) || (resync ? "Resync accepted. Watch for the next successful check." :
				result.succeededAt ? "Access verified · " + time(result.succeededAt) : "Access could not be verified."));
		} catch {
			report(resync ? "Couldn’t confirm resync. Refresh and review coverage before trying again." : "Couldn’t verify access. Check the connection on the host.");
		} finally {
			if (resync) refresh();
			active.current = false;
			setBusy(false);
		}
	}
	const label = source.discoverWorkflows || source.discoverLinear ? "Host connection" :
			users.length && !activeUsers && !issue ? "Polling paused" : linear && health.resyncRequired ? "Coverage gap" : linear && issue ? "Check Linear access" :
			linear ? linearPollStatus(health) : healthLabel(health, source.id);
	const detail = <section className="next-schedule space-y-2 rounded-xl border bg-muted/50 p-4">
		{!present && <h3 className="font-semibold">{name}</h3>}
		<p>{!current ? "Last known status · " : ""}{label}</p>
		{!source.discoverWorkflows && !source.discoverLinear && <>
			<small className="block text-muted-foreground">Last successful check · {time(health.succeededAt)}</small>
			<small className="block text-muted-foreground">Next poll · {current && !health.resyncRequired && activeUsers ? time(health.nextPollAt) : "—"}</small>
			{health.gaps > 0 && <small className="block">Recorded coverage gaps · {health.gaps}</small>}
		</>}
		{issue && <p className="hint rounded-md bg-interactive-active p-3">{issue}</p>}
		{users.length > 0 && <div>
			<small>Used by {users.length} {users.length === 1 ? "automation" : "automations"}</small>
			{users.map(consumer)}
		</div>}
		{(github || linear) && button("Check access", () => void run(false), disabled)}
		{(github && (opening || source.workflowId) || linear && source.labelId) && health.resyncRequired && health.gaps > 0 && button("Review resync", () => setReview(snapshot), disabled)}
		{review && confirm(name + " · " + users.length + (users.length === 1 ? " automation affected. " : " automations affected. ") + (linear ? "All automations using this label will start a new baseline. Missed additions won’t be replayed." : opening ? resyncWarning.replace("workflow", "source") : resyncWarning) +
			(review !== snapshot ? " Source changed. Cancel and review again." : ""), () => setReview(undefined), () => void run(true), disabled || review !== snapshot)}
		{(busy || message) && <p role="status">{busy ? "Checking…" : message}</p>}
	</section>;
	return present ? present(source, name, label, detail) : detail;
}

export function EventSources<T extends Consumer>(props: Props<T>) {
	const { entries, items } = props;
	const subscribed = new Set(entries.filter(e => e.source.workflowId || e.source.labelId).map(e => e.source.scope.split(".")[0]));
	const rows = props.single ? entries : entries.filter(({ source, health }) => source.id === workflowSource || source.id === linearSource
		? !(source.discoverWorkflows || source.discoverLinear) || !subscribed.has(source.scope)
		: (openingFor(source.id) && health.resyncRequired) || items.some(item => item.trigger?.source === source.id && item.trigger.scope === source.scope));
	return <>
		{!props.present && <p>The host checks for events. No inbound webhooks.</p>}
		{(!props.present || !rows.length) && !entries.some(e => e.source.discoverWorkflows) && <p role="status" className="hint rounded-md bg-warning/10 p-3">{noConnection}</p>}
		{!props.single && items.some(item => item.trigger?.source === linearSource && !entries.some(e => e.source.id === linearSource &&
			e.source.scope === item.trigger?.scope?.split(".")[0])) && <p role="alert" className="hint text-warning">{disconnected}</p>}
		{rows.map(entry => <Source {...props} entry={entry} key={entry.source.id + "@" + entry.source.scope} />)}
	</>;
}
