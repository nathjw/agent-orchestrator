import { useRefreshRead } from "./Pull";
import { useMemo } from "react";
import { CheckStateIcon } from "../../packages/product-ui/src/icons";
import { projectRun } from "../../frontend/src/renderer/lib/workflow-run";
import { confirmed } from "../../frontend/src/renderer/lib/workflow-activity";
import { checkRows, short, unthreadedFindings, type PR, type Review } from "./changeModel";
import type { PairedClient, Session } from "./client";
import { instance, useLive } from "./discovery";
import { ChevronRight, Send } from "lucide-react";
import { EvidenceText } from "./EvidenceText";
import { ReviewDisclosure, ReviewerRow } from "./ReviewerRows";
import { useReviews } from "./reviewers";
import type { Navigation } from "./Shell";
import { inspect } from "./run";
import { QueryState } from "./TaskList";

const words = (state = "unavailable") => state.replaceAll("_", " ");
const observed = (date?: string) => date && Date.parse(date) > 0 ? new Date(date).toLocaleString() : "time unavailable";

export function Checks({ pr }: { pr: PR }) {
	const checks = checkRows(pr);
	return <>
		<strong>CI · {pr.ci?.state ?? "unknown"} · {checks.filter(c => c.status === "passed").length} of {checks.length} passed</strong>
		<small>Observed {observed(pr.ciObservedAt)}</small>
		{!checks.length && <p>No individual check results available.</p>}
		{checks.map(({ name, status }, i) => <div key={i} className={"check-row " + status} data-anchor={name + i}>
			<CheckStateIcon state={status === "in_progress" ? "running" : status === "queued" || status === "unknown" ? "pending" :
				status === "cancelled" ? "failed" : status} />
			<span>{name}</span><small>{words(status)}</small>
		</div>)}
	</>;
}

function Publication({ run, number }: { run: Review; number: number }) {
	return <div className="vote">
		<strong>Round {number} · {observed(run.createdAt)}</strong>
		<small>Review revision · {run.targetSha || "Unverified"}</small>
		<small>{run.githubReviewId ? "Published to provider" : "Publication unconfirmed"}</small>
		<small>{run.deliveredAt || run.status === "delivered" ? "Delivered to lead" :
			run.status === "complete" && run.autoInjectReview ? "Delivery pending confirmation" : "Delivery to lead unconfirmed"}</small>
	</div>;
}

export function Reviews({ lead, client, url, head, pr, epoch, nav }: {
	nav: Navigation;
	lead: Session; client?: PairedClient; url: string; head?: string; pr?: PR; epoch: number;
}) {
	const project = lead.projectId ?? "";
	const key = instance(lead);
	const query = useReviews(client, lead, epoch);
	const workflow = useLive(lead.workflowRef ? client : undefined, project, key,
		(api, signal) => inspect(api, lead, signal), { epoch });
	useRefreshRead(() => Promise.all([query.refreshIfIdle(), workflow.refreshIfIdle()]));
	const run = workflow.value?.run;
	const stale = !client || !!workflow.error;
	const view = useMemo(() => run && projectRun(run, stale), [run, stale]);
	const selected = view?.prs.find(row => row.pr.url === url && head && row.pr.head === head);
	const reports = query.value?.groups.get(url) ?? [];
	const activeHead = reports.find(r => r.primary.targetSha === head);
	const current = reports.find(r => r.primary.status !== "cancelled") ?? reports[0];
	const state = query.value?.states.find(r => r.prUrl === url && r.targetSha === head);
	const review = pr?.review;
	const threads = pr?.threads ?? [];
	return <>
		{view && <div className="vote" data-anchor="workflow">
			<strong className={view.headline.tone === "merged" ? "merged" : ""}>Task · {view.headline.title}</strong>
			<p>{view.headline.reason} {view.actions.length > 0 && "Check Run for pending decisions."}</p>
			{view.queue.map(label => <small key={label}>{label}</small>)}
			{selected?.feedback?.step && confirmed(selected.feedback.step) &&
				<small>Workflow feedback delivered for {short(head)}. Delivery can combine multiple reviews.</small>}
		</div>}
		<QueryState query={query} name="review rounds" />
		{query.value && !reports.length && <p>No recorded review rounds for this PR.</p>}
		{reports.map(({ primary, members, number }) => {
			const panel = [...view?.panels.values() ?? []].find(p => p.split.review?.id === primary.id &&
				p.split.review.pr === url && p.split.review.head === primary.targetSha);
			const superseded = selected?.reviews.some(review => review.id === primary.id && review.comparison === "superseded");
			const cancelled = primary.status === "cancelled";
			return <section className="review-round" key={primary.id}>
				{!cancelled && <h3 data-anchor={primary.id}>Round {number} · {head && primary.targetSha ? primary.targetSha === head ?
					"Selected revision" : activeHead && number < activeHead.number ? "Previous revision" : "Other revision" : "Revision unverified"}</h3>}
				{superseded && <small className="partial">Superseded feedback</small>}
				<div className="review-panel">
					{members.map(member => <ReviewerRow key={member.pin} {...{ member, nav, lead, client }} findings />)}
				</div>
				{members.map(member => member.reports.map(report => <div className="vote" key={report.id}>
					<strong>{member.name} · {member.role === "Primary" ? "Independent draft" : "Report"} · {words(report.verdict || report.status)}</strong>
					{report.body && <EvidenceText lead={lead} client={client} kind="review" text={report.body}
						pin={JSON.stringify([member.pin, report.id, report.createdAt, report.batchId])}
						description={member.name + " · Round " + number + " · Independent report"} />}
				</div>))}
				{current.primary === primary && <ReviewDisclosure className="publication" lead={lead} pin={members[0].pin}>
					<summary className="review-disclosure"><Send />Publication and delivery<ChevronRight /></summary>
					{state && <strong>AO review · {words(state.status)}</strong>}
					{reports.map(r => <Publication key={r.primary.id} run={r.primary} number={r.number} />)}
				</ReviewDisclosure>}
				{panel?.branches.map(card => {
					const step = card.step;
					const report = step?.report;
					return <div key={card.id} className="vote"><strong>Panel · {card.title}</strong>
						{step && report && confirmed(step) ? <>
							<p>{report.requiredChanges} required · {report.suggestions} suggested</p>
							<EvidenceText lead={lead} client={client} kind="review" text={report.summary || step.detail || ""}
								pin={JSON.stringify(["panel", members[0].pin, run?.run, step.path, step.attempt, step.effectKey, step.revision])}
								description={card.title + " · Round " + number} />
						</> : <p>{card.text}</p>}
					</div>;
				})}
			</section>;
		})}
		{!current && state && <strong>AO review · {words(state.status)}</strong>}
		{query.value?.unmatched.filter(m => m.run?.prUrl === url).map(member =>
			<div className="review-panel" key={member.pin}><small>Round unverified</small>
				<ReviewerRow {...{ member, nav, lead, client }} findings /></div>)}
		{!review && <p>Provider findings unavailable for this revision.</p>}
		<QueryState query={workflow} name="workflow reports" />
		{run?.truncated && <p>Partial panel history. Open Run for earlier activity.</p>}
		{review && <>
			<strong>Provider · {words(review.decision).replace(/^./, letter => letter.toUpperCase())}</strong>
			<span>{review.unresolvedThreadCount == null ? "Unresolved human threads · Unknown" :
				review.unresolvedThreadCount + " unresolved human " + (review.unresolvedThreadCount === 1 ? "thread" : "threads")}</span>
			<small>Observed {observed(pr.reviewObservedAt)}</small>
			{threads.map(t => <section className="round" key={t.id} data-anchor={t.id}>
				<strong>{t.resolved ? "Resolved" : "Unresolved"} · {t.path} {t.line}</strong>
				{t.comments?.map(c => <div className="vote" key={c.id}><small>{c.author}</small><p>{c.body}</p></div>)}
			</section>)}
			{unthreadedFindings(pr).map(r => <div className="vote" key={r.reviewerId}>
				<strong>{r.reviewerId} · {r.count} unresolved {r.count === 1 ? "comment" : "comments"}</strong>
				{r.links?.map((l, i) => <p key={i}>{l.file} {l.line} · {l.body || "Comment unavailable"}</p>)}
			</div>)}
			{review.reviews?.map((r, i) => <div key={i} className="vote">
				<strong>{r.reviewerId} · {words(r.verdict)}</strong><p>{r.body}</p>
			</div>)}
		</>}
	</>;
}
