import { useLayoutEffect } from "react";
import { ActionRow } from "./ActionRow";
import { EvidenceText } from "./EvidenceText";
import { AgentActions } from "./AgentActions";
import { ArtifactLinks, artifactRows, useEvidence } from "./Evidence";
import { BotIcon, ChevronIcon } from "../../packages/product-ui/src/icons";
import type { Assignment, PairedClient, Report, Session } from "./client";
import { readPage, restriction } from "./conversation";
import { agent, archived, duplicateTitles, instance, presentation, taskRoute, useLive } from "./discovery";
import type { Navigation } from "./Shell";
import { useRefreshRead } from "./Pull";
import { ArrowUpRight, Ban, CircleAlert, CircleCheck, CircleHelp, CirclePause, CircleX, Clock, History, MessageSquare } from "lucide-react";
import { ReviewerRow } from "./ReviewerRows";
import { isWorkflowPass, type Reviewer, type useReviews } from "./reviewers";
import { useView } from "./Workspace";
import { QueryState } from "./TaskList";

interface Props { stale?: boolean; handle: string; lead: Session; client?: PairedClient; nav: Navigation; headerAgent?: Session }

function memberNames(agents: Session[]) {
	const names = agents.map((row, i) => {
		const name = [row.displayName, row.terminalTitle].map(s => s?.trim()).find(s => s && s !== row.id && s !== row.harness &&
			s.toLowerCase() !== agent(row).toLowerCase() && !/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(s));
		return name || "Task agent " + (i + 1);
	});
	const duplicates = duplicateTitles(["Lead", ...names]);
	return names.map((name, i) => duplicates.has(name) ? name + " · " + (i + 1) : name);
}

function responseStatus({ outcome, phase, blockedReason }: Assignment) {
	switch (outcome || phase) {
		case "completed": return { label: "Response finished", Icon: CircleCheck, tone: "finished" };
		case "failed": return { label: "Response failed", Icon: CircleX, tone: "failed" };
		case "interrupted": return { label: "Response interrupted", Icon: CirclePause, tone: "attention" };
		case "cancelled": return { label: "Response cancelled", Icon: Ban };
	}
	if (blockedReason || phase === "blocked" || outcome === "blocked") return { label: "Blocked", Icon: CircleAlert, tone: "attention" };
	if (!outcome) {
		switch (phase) {
			case "pending": case "queued": return { label: "Queued", Icon: Clock };
			case "dispatching": return { label: "Starting", Icon: Clock };
			case "running": case "active": return { label: "In progress", Icon: Clock };
		}
	}
	return { label: "Response status unknown", Icon: CircleHelp };
}

function PendingRequests({ client, row, name, open }: { name: string; client?: PairedClient; row: Session; open: (id: string, conversation: string) => void }) {
	const pending = useLive(client, row.projectId ?? "", instance(row), (api, signal) => readPage(api, row.id, signal));
	useRefreshRead(pending.refreshIfIdle);
	const links = pending.value?.activities.filter(a => a.status === "pending" && ["approval", "user_input"].includes(a.activityKind));
	return <>
		<QueryState query={pending} name="pending requests" />
		{links?.map((item, i) => {
			const label = item.activityKind === "approval" ? "Review permission" : "Answer question";
			const conversation = pending.value!.conversationId;
			return <ActionRow key={item.id} className="team-request" icon={<MessageSquare />}
				aria-label={[label, item.summary, name, links.length > 1 && i + 1].filter(Boolean).join(" · ")}
				data-destination={JSON.stringify([instance(row), conversation, item.id])}
				onClick={() => open(item.id, conversation)}>{label} · {item.summary}</ActionRow>;
		})}
	</>;
}

interface MemberProps extends Props {
	name: string;
	preview: ReturnType<typeof useEvidence>["open"];
	row: Session;
	work: Assignment[];
	reports: Report[];
}

function assignmentPin(row: Session, work: Assignment) {
	return JSON.stringify(["assignment", instance(row), work.id, work.turnId]);
}

function Member({ stale, handle, preview, lead, row, name, client, nav, work, reports, headerAgent }: MemberProps) {
	const owner = { project: row.projectId, sessionId: row.id };
	const chat = row.mode === "chat";
	const child = row === lead ? undefined : row;
	const blocked = restriction(row) || restriction(lead);
	function open(messageId?: string, conversationId?: string) {
		nav.replace(taskRoute(lead, { messageId, conversationId }, child));
	}
	const provider = agent(row);
	const scope = { project: lead.projectId ?? "", instance: instance(lead), agent: instance(row), form: "Team" };
	const [earlier, toggle] = useView(scope, "assignments", false);
	const [showReports, toggleReports] = useView(scope, "reports", false);
	// A follow-up can move the opener into history while Chat is on screen.
	useLayoutEffect(() => {
		const anchor = nav.route?.sourceAnchor;
		if (!anchor) return;
		const index = work.findIndex(w => assignmentPin(row, w) === anchor);
		if (index < 0 || !nav.consumeReturn(anchor)) return;
		if (index > 0 && !earlier) toggle(true);
	}, [nav, row, work, earlier, toggle]);

	function assignment(w: Assignment, index: number) {
		const { Icon, tone, label } = responseStatus(w);
		const pin = assignmentPin(row, w);
		const description = name + (index ? " · Earlier assignment " + index : "");
		const turnId = chat && (!w.targetMode || w.targetMode === "chat") && w.turnId?.trim() ? w.turnId : undefined;
		return <div className="team-assignment" key={pin}>
			<div className="turn-line">
				<small className={tone}><Icon />{label}</small>
				{turnId && <button className="inline-action" aria-label={"View turn · " + description}
					data-anchor={pin} data-destination={pin} onClick={e =>
						nav.open(taskRoute(lead, { turnId }, child), e.currentTarget)}>
					View turn<ArrowUpRight aria-hidden />
				</button>}
			</div>
			{w.blockedReason && <p className="turn-blocked">{w.blockedReason}</p>}
			{w.errorMessage && w.errorMessage !== w.blockedReason && <p className="turn-error">{w.errorMessage}</p>}
			{w.resultExcerpt && <EvidenceText lead={lead} client={client} kind="excerpt" hasTurn={!!turnId}
				pin={pin} description={description} text={w.resultExcerpt} />}
			<ArtifactLinks text={w.resultExcerpt} handle={handle} open={preview}
				reports={w.artifacts?.map(a => ({ ...owner, reference: a.href }))} />
		</div>;
	}
	const state = presentation(row);
	const merged = row.prs.length === 1 && row.prs[0].state === "merged" && row.prs[0];
	const status = merged && (state.label === "Idle" || state.label === "Completed") && !row.taskParentId ? "Merged #" + merged.number : state.label;
	return <section className="team-member" data-anchor={instance(row)}>
		<div className="team-actions"><button className="ghost member-row" onClick={() => open()}
			data-destination={instance(row)}
			aria-label={[name, provider, status, chat ? "Open conversation" : "Open details"].join(" · ")}>
			<span className="review-icon lead-icon"><BotIcon /></span>
			<span className="member-copy"><strong>{row === lead ? provider : name}</strong><small>{row === lead ? name : provider}</small></span>
			<small className={state.tone}>{status}</small><ChevronIcon direction="right" />
		</button>
			{row !== lead && (row.agentRevision || row === headerAgent) && <AgentActions project={lead.projectId ?? ""} lead={lead} row={row} client={client}
				stale={!!stale} nav={nav} member={{ name, open: () => open(), header: row === headerAgent }} />}
		</div>
		{blocked && blocked !== state.label && <p>{blocked}</p>}
		{chat && !archived(row) && state.needs &&
			<PendingRequests client={client} row={row} name={name} open={open} />}
		{work[0] && assignment(work[0], 0)}
		{work.length > 1 && <button className="ghost review-disclosure" aria-expanded={earlier}
			aria-label={"Earlier assignments · " + (work.length - 1) + " · " + name} onClick={() => toggle(earlier ? undefined : true)}>
			<History />Earlier assignments<small>{work.length - 1}</small><ChevronIcon direction={earlier ? "down" : "right"} />
		</button>}
		{earlier && work.slice(1).map((w, i) => assignment(w, i + 1))}
		{!!reports.length && <details open={showReports} onToggle={e => toggleReports(e.currentTarget.open || undefined)}>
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
	const names = ["Lead", ...memberNames(agents)];
	const { open, viewer } = useEvidence({ project, instance: instance(lead), form: "team-reports" }, client);
	function previewOwner(target: Parameters<typeof open>[0]) {
		const owner = "sessionId" in target && [lead, ...agents].find(row => row.id === target.sessionId);
		open(owner ? { ...target, instance: instance(owner) } : target);
	}
	const work = useLive(client, project, instance(lead), async (api, signal) => {
		const { body } = await api.read("listCoordinationWork", { callerSessionId: lead.id }, signal);
		// The host orders caller history newest first, including pending turns.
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
		<div className="review-panel">{[lead, ...agents].map((row, i) => <Member name={names[i]} preview={previewOwner} {...props} key={instance(row)} row={row}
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
					onClick={() => {
						const next = open ? earlier.filter(v => v !== url) : [...earlier, url];
						toggle(next.length ? next : undefined);
					}}>
					<History />Earlier rounds<small>{past.length}</small><ChevronIcon direction={open ? "down" : "right"} />
				</button>}
				{open && past.map(round => <div className="review-panel" key={round.primary.id}>{round.members.map(row)}</div>)}
			</div>;
		})}
		{!!reviews?.value?.unmatched.length && <><h3>Reviewers · Round unavailable</h3>
			<div className="review-panel">{reviews.value.unmatched.map(row)}</div></>}
		{reviews?.verified && !reviews.value?.count && <small>No recorded reviewers.</small>}
		{lead.workflowRef && <ActionRow icon={<History />} onClick={() =>
			props.nav.open(taskRoute(lead, { tab: "Run", journal: "Agents" }))}>Workflow assignments</ActionRow>}
		{viewer}
	</>;
}
