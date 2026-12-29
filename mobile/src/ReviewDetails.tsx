import { useRefreshRead } from "./Pull";
import { useMemo } from "react";
import { CheckStateIcon } from "../../packages/product-ui/src/icons";
import { projectRun } from "../../frontend/src/renderer/lib/workflow-run";
import { confirmed } from "../../frontend/src/renderer/lib/workflow-activity";
import { checkRows, rounds, short, unthreadedFindings, type PR, type Review } from "./changeModel";
import type { PairedClient, Session } from "./client";
import { instance, useLive } from "./discovery";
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

function Vote({ run }: { run: Review }) {
	const complete = ["complete", "delivered"].includes(run.status);
	return <div className="vote">
		<strong>{run.parentRunId ? "Supporting" : "Primary"} · {run.harness} · {words(complete && run.verdict || run.status)}</strong>
		{run.body && <p>{run.body}</p>}
		{!run.parentRunId && <>
			<small>{run.githubReviewId ? "Published to provider" : "Publication unconfirmed"}</small>
			<small>{run.deliveredAt || run.status === "delivered" ? "Delivered to lead" :
				complete && run.autoInjectReview ? "Delivery pending confirmation" : "Delivery to lead unconfirmed"}</small>
		</>}
	</div>;
}

export function Reviews({ lead, client, url, head, pr, epoch }: {
	lead: Session; client?: PairedClient; url: string; head?: string; pr?: PR; epoch: number;
}) {
	const project = lead.projectId ?? "";
	const key = instance(lead);
	const query = useLive(client, project, key, async (api, signal) =>
		(await api.read("listReviews", { sessionId: lead.id }, signal)).body, { epoch });
	const workflow = useLive(lead.workflowRef ? client : undefined, project, key,
		(api, signal) => inspect(api, lead, signal), { epoch });
	useRefreshRead(() => Promise.all([query.refreshIfIdle(), workflow.refreshIfIdle()]));
	const run = workflow.value?.run;
	const stale = !client || !!workflow.error;
	const view = useMemo(() => run && projectRun(run, stale), [run, stale]);
	const selected = view?.prs.find(row => row.pr.url === url && head && row.pr.head === head);
	const reports = rounds((query.value?.runs ?? []).filter(r => r.sessionId === lead.id), url);
	const state = query.value?.reviews?.find(r => r.prUrl === url && r.targetSha === head);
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
		{state && <strong>AO review · {words(state.status)}</strong>}
		{!review && <p>Provider findings unavailable for this revision.</p>}
		{query.value && !reports.length && <p>No recorded review rounds for this PR.</p>}
		{reports.map(({ primary, supporting }, i) => {
			const panel = [...view?.panels.values() ?? []].find(p => p.split.review?.id === primary.id &&
				p.split.review.pr === url && p.split.review.head === primary.targetSha);
			const superseded = selected?.reviews.some(review => review.id === primary.id && review.comparison === "superseded");
			return <section className="round" key={primary.id} data-anchor={primary.id}>
				<small>Round {reports.length - i} · {head && primary.targetSha ? primary.targetSha === head ? "Selected head" : "Other head" :
					"Revision unverified"} · {short(primary.targetSha)} · {observed(primary.createdAt)}</small>
				{superseded && <small className="partial">Superseded feedback</small>}
				{primary.targetSha && <details><summary>Review revision</summary>{primary.targetSha}</details>}
				<Vote run={primary} />
				{supporting.map(r => <Vote run={r} key={r.id} />)}
				{panel?.branches.map(card => {
					const step = card.step;
					const report = step?.report;
					return <div key={card.id} className="vote"><strong>Panel · {card.title}</strong>
						{step && report && confirmed(step) ? <>
							<p>{report.requiredChanges} required · {report.suggestions} suggested</p>
							<p>{report.summary || step.detail}</p>
						</> : <p>{card.text}</p>}
					</div>;
				})}
			</section>;
		})}
		<QueryState query={workflow} name="workflow reports" />
		{run?.truncated && <p>Partial panel history. Open Run for earlier activity.</p>}
		{review && <>
			<strong>Provider · {words(review.decision)} · Unresolved human threads · {review.unresolvedThreadCount ?? "Unknown"}</strong>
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
