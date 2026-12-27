import { BotIcon, ChevronIcon } from "../../packages/product-ui/src/icons";
import type { Assignment, PairedClient, Report, Session } from "./client";
import { readPage, restriction } from "./conversation";
import { agent, archived, instance, presentation, taskRoute, title, useLive } from "./discovery";
import type { Navigation } from "./Shell";
import { QueryState, TaskStatus } from "./TaskList";

interface Props { lead: Session; client?: PairedClient; nav: Navigation }

function PendingRequests({ client, row, open }: { client?: PairedClient; row: Session; open: (id: string, conversation: string) => void }) {
	const pending = useLive(client, row.projectId ?? "", instance(row), (api, signal) => readPage(api, row.id, signal));
	const links = pending.value?.activities.filter(a => a.status === "pending" && ["approval", "user_input"].includes(a.activityKind));
	return <>
		<QueryState query={pending} name="pending requests" />
		{links?.map(item => <button key={item.id} className="secondary" onClick={() => open(item.id, pending.value!.conversationId)}>
			{item.activityKind === "approval" ? "Review permission" : "Answer question"} · {item.summary}</button>)}
	</>;
}

function Member({ lead, row, client, nav, work, reports }: Props & { row: Session; work: Assignment[]; reports: Report[] }) {
	const chat = row.mode === "chat";
	const blocked = restriction(row) || restriction(lead);
	function open(turnId?: string, messageId?: string, conversationId?: string) {
		nav.replace(taskRoute(lead, { turnId, messageId, conversationId }, row === lead ? undefined : row));
	}
	const name = row === lead ? "Lead" : title(row);
	return <section className="team-member" data-anchor={instance(row)}>
		<button className="task-row" onClick={() => open()}>
			<BotIcon /><span>
				<b>{name} · {agent(row)}</b>
				<small>{row.id} · <TaskStatus row={row} /></small>
				<small>{chat ? "Open conversation" : "Open summary"}</small>
			</span><ChevronIcon direction="right" />
		</button>
		{blocked && <p>{blocked}</p>}
		{chat && !archived(row) && presentation(row).needs &&
			<PendingRequests client={client} row={row} open={(id, conversation) => open(undefined, id, conversation)} />}
		{work.map(w => <div key={w.id}>
			<small>{w.operation} · {w.phase}{w.outcome && " · " + w.outcome}</small>
			{w.turnId && chat && <button className="ghost" onClick={() => open(w.turnId)}>Assigned turn · {w.turnId}</button>}
			{w.resultExcerpt && <pre>{w.resultExcerpt}</pre>}
			{(w.blockedReason || w.errorMessage) && <p>{w.blockedReason || w.errorMessage}</p>}
		</div>)}
		{!!reports.length && <details>
			<summary>Reports · {reports.length}</summary>
			{reports.map(r => <div key={r.id}>
				<small>Report{r.state && " · " + r.state} · {new Date(r.createdAt).toLocaleString()}</small>
				{(r.note || r.message) && <pre>{r.note || r.message}</pre>}
				{r.outputs?.map((output, index) => <div key={index}>
					<strong>{output.label || output.kind.replaceAll("_", " ")}</strong>
					<pre>{output.reference}</pre>
				</div>)}
			</div>)}
		</details>}
	</section>;
}

export function Team({ agents, ...props }: Props & { agents: Session[] }) {
	const { lead, client } = props;
	const project = lead.projectId ?? "";
	const work = useLive(client, project, instance(lead), async (api, signal) => {
		const { body } = await api.read("listCoordinationWork", { callerSessionId: lead.id }, signal);
		return body.requests.filter(w => w.callerSessionId === lead.id);
	});
	const reports = useLive(project ? client : undefined, project, instance(lead), async (api, signal) => {
		const { body } = await api.read("listReports", { projectId: project }, signal);
		return body.reports.filter(r => r.projectId === project);
	});
	return <>
		<QueryState query={work} name="assigned turns" />
		<QueryState query={reports} name="reports" />
		{work.value?.length === 100 && <small>Showing the latest 100 assignments.</small>}
		{[lead, ...agents].map(row => <Member {...props} key={instance(row)} row={row}
			work={work.value?.filter(w => w.targetSessionId === row.id) ?? []}
			reports={reports.value?.filter(r => r.sessionId === row.id) ?? []} />)}
		{!agents.length && <p>No additional agents.</p>}
	</>;
}
