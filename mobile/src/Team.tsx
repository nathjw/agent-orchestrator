import { ActionRow } from "./ActionRow";
import { AgentActions } from "./AgentActions";
import { ArtifactLinks, artifactRows, useEvidence } from "./Evidence";
import { BotIcon, ChevronIcon } from "../../packages/product-ui/src/icons";
import type { Assignment, PairedClient, Report, Session } from "./client";
import { readPage, restriction } from "./conversation";
import { agent, archived, instance, presentation, taskRoute, title, useLive } from "./discovery";
import type { Navigation } from "./Shell";
import { useRefreshRead } from "./Pull";
import { History, MessageSquare } from "lucide-react";
import { ReviewerRow } from "./ReviewerRows";
import { isWorkflowPass, type Reviewer, type useReviews } from "./reviewers";
import { useView } from "./Workspace";
import { QueryState } from "./TaskList";

interface Props { stale?: boolean; handle: string; lead: Session; client?: PairedClient; nav: Navigation }

function PendingRequests({ client, row, open }: { client?: PairedClient; row: Session; open: (id: string, conversation: string) => void }) {
	const pending = useLive(client, row.projectId ?? "", instance(row), (api, signal) => readPage(api, row.id, signal));
	useRefreshRead(pending.refreshIfIdle);
	const links = pending.value?.activities.filter(a => a.status === "pending" && ["approval", "user_input"].includes(a.activityKind));
	return <>
		<QueryState query={pending} name="pending requests" />
		{links?.map(item => <ActionRow key={item.id} icon={<MessageSquare />} onClick={() => open(item.id, pending.value!.conversationId)}>
			{item.activityKind === "approval" ? "Review permission" : "Answer question"} · {item.summary}</ActionRow>)}
	</>;
}

function Member({ stale, handle, preview, lead, row, client, nav, work, reports }: Props & { preview: ReturnType<typeof useEvidence>["open"]; row: Session; work: Assignment[]; reports: Report[] }) {
	const owner = { project: row.projectId, sessionId: row.id };
	const chat = row.mode === "chat";
	const blocked = restriction(row) || restriction(lead);
	function open(turnId?: string, messageId?: string, conversationId?: string) {
		nav.replace(taskRoute(lead, { turnId, messageId, conversationId }, row === lead ? undefined : row));
	}
	const name = row === lead ? "Lead" : title(row);
	const state = presentation(row);
	const merged = row.prs.length === 1 && row.prs[0].state === "merged" && row.prs[0];
	const status = merged && (state.label === "Idle" || state.label === "Completed") && !row.taskParentId ? "Merged #" + merged.number : state.label;
	return <section className="team-member" data-anchor={instance(row)}>
		<div className="team-actions"><button className="ghost member-row" onClick={() => open()}
			aria-label={[name, agent(row), row.id, status, chat ? "Open conversation" : "Open details"].join(" · ")}>
			<span className="review-icon lead-icon"><BotIcon /></span>
			<span className="member-copy"><strong>{agent(row)}</strong><small>{name}</small></span>
			<small className={state.tone}>{status}</small><ChevronIcon direction="right" />
		</button>
			{row !== lead && row.agentRevision && <AgentActions project={lead.projectId ?? ""} lead={lead} row={row} client={client}
				stale={!!stale} nav={nav} member={() => open()} />}
		</div>
		{blocked && blocked !== state.label && <p>{blocked}</p>}
		{chat && !archived(row) && presentation(row).needs &&
			<PendingRequests client={client} row={row} open={(id, conversation) => open(undefined, id, conversation)} />}
		{work.map(w => <div key={w.id}>
			<small>{w.operation} · {w.phase}{w.outcome && " · " + w.outcome}</small>
			{w.turnId && chat && <button className="ghost" onClick={() => open(w.turnId)}>Assigned turn · {w.turnId}</button>}
			{w.resultExcerpt && <pre>{w.resultExcerpt}</pre>}
			<ArtifactLinks text={w.resultExcerpt} handle={handle} open={preview}
				reports={w.artifacts?.map(a => ({ ...owner, reference: a.href }))} />
			{(w.blockedReason || w.errorMessage) && <p>{w.blockedReason || w.errorMessage}</p>}
		</div>)}
		{!!reports.length && <details>
			<summary>Reports · {reports.length}</summary>
			{reports.map(r => {
				const text = r.note || r.message;
				const files = artifactRows({ text, handle, open: preview }, r.outputs?.map(output =>
					output.kind === "artifact" ? { ...owner, reference: output.reference } : undefined));
				return <div key={r.id}>
					<small>Report{r.state && " · " + r.state} · {new Date(r.createdAt).toLocaleString()}</small>
					{text && <pre>{text}</pre>}
					{files.list}
					{r.outputs?.map((output, index) => <div key={index}>
						<strong>{output.label || output.kind.replaceAll("_", " ")}</strong>
						{files.outputs[index] ?? <pre>{output.reference}</pre>}
					</div>)}
				</div>;
			})}
		</details>}
	</section>;
}

export function Team({ agents, reviews, ...props }: Props & { agents: Session[]; reviews?: ReturnType<typeof useReviews> }) {
	const { lead, client } = props;
	const project = lead.projectId ?? "";
	const { open, viewer } = useEvidence({ project, instance: instance(lead), form: "team-reports" }, client);
	function previewOwner(target: Parameters<typeof open>[0]) {
		const owner = "sessionId" in target && [lead, ...agents].find(row => row.id === target.sessionId);
		open(owner ? { ...target, instance: instance(owner) } : target);
	}
	const work = useLive(client, project, instance(lead), async (api, signal) => {
		const { body } = await api.read("listCoordinationWork", { callerSessionId: lead.id }, signal);
		return body.requests.filter(w => w.callerSessionId === lead.id);
	});
	const reports = useLive(project ? client : undefined, project, instance(lead), async (api, signal) => {
		const { body } = await api.read("listReports", { projectId: project }, signal);
		return body.reports.filter(r => r.projectId === project);
	});
	useRefreshRead(() => Promise.all([work.refreshIfIdle(), reviews?.refreshIfIdle()]));
	const [earlier, toggle] = useView<string[]>({ project, instance: instance(lead), form: "Team" }, "earlier", []);
	const row = (member: Reviewer) => <ReviewerRow key={member.pin} lead={lead} nav={props.nav} member={member} />;
	useRefreshRead(reports.refreshIfIdle);
	return <>
		<QueryState query={work} name="assigned turns" />
		<QueryState query={reports} name="reports" />
		{work.value?.length === 100 && <small>Showing the latest 100 assignments.</small>}
		<h3>Task agents</h3>
		<div className="review-panel">{[lead, ...agents].map(row => <Member preview={previewOwner} {...props} key={instance(row)} row={row}
			work={work.value?.filter(w => w.targetSessionId === row.id) ?? []}
			reports={reports.value?.filter(r => r.sessionId === row.id) ?? []} />)}</div>
		{reviews && <QueryState query={reviews} name="reviewers" />}
		{reviews?.value && [...reviews.value.groups].map(([url, passes]) => {
			const rounds = passes.filter(pass => !isWorkflowPass(pass.primary));
			const latest = rounds[0];
			if (!latest) return null;
			const current = rounds.find(r => r.primary.status !== "cancelled");
			const visible = rounds.filter(r => r === latest || r === current || r.members.some(m => m.run?.status === "running"));
			const past = rounds.filter(r => !visible.includes(r));
			const open = earlier.includes(url);
			return <div className="team-group" key={url}>
				<h3>Reviewers · PR {latest.members[0].pr}</h3>
				{visible.map(r => <div className="review-panel" key={r.primary.id}>{r.members.map(row)}</div>)}
				{!!past.length && <button className="ghost review-disclosure" aria-expanded={open}
					onClick={() => toggle(open ? earlier.filter(v => v !== url) : [...earlier, url])}>
					<History />Earlier rounds<small>{past.length}</small><ChevronIcon direction={open ? "down" : "right"} />
				</button>}
				{open && past.map(round => <div className="review-panel" key={round.primary.id}>{round.members.map(row)}</div>)}
			</div>;
		})}
		{!!reviews?.value?.unmatched.length && <><h3>Reviewers · Round unavailable</h3>
			<div className="review-panel">{reviews.value.unmatched.map(row)}</div></>}
		{reviews?.verified && !reviews.value?.count && <small>No recorded reviewers.</small>}
		{viewer}
	</>;
}
