import { diffLines } from "diff";
import { useMemo } from "react";
import { BotIcon } from "../../packages/product-ui/src/icons";
import { confirmed, targets } from "../../frontend/src/renderer/lib/workflow-activity";
import type { Card, Run, Step } from "../../frontend/src/renderer/lib/workflow-run";
import type { Session } from "./client";
import { taskRoute, title } from "./discovery";
import type { Navigation } from "./Shell";
import { ReadingPane, useView, type Scope } from "./Workspace";

export function context(step: Step) {
	const loc = step.location;
	return [loc?.event, ...loc?.calls ?? [], loc?.branch && "Branch " + loc.branch,
		loc?.iterations?.length && "Iteration " + loc.iterations.join(" › "),
		"Attempt " + step.attempt, "Revision " + step.revision].filter(Boolean).join(" · ");
}

export function Pins({ step }: { step: Step }) {
	return <>
		{[...targets(step)].map(([url, head]) => <p key={url}>{url} · {head || "Revision unavailable"}</p>)}
		{step.inputVersions?.map((v, i) => <small key={i}>{v.input} · {v.id} · {v.version ? "v" + v.version : "Version unavailable"}</small>)}
		{step.detail && !step.decision && <div className="source">{step.detail}</div>}
		{(step.evidence || step.request || step.subjects?.length) && <details>
			<summary>Original request and evidence</summary>
			{step.request && <div className="source">{step.request}</div>}
			{step.subjects?.map((s, i) => <p key={i}>{s.scope} · {s.identity} · v{s.version}</p>)}
			<small>{step.effectKey} {step.evidence} {step.sourceEvidence}</small>
		</details>}
	</>;
}

function Changes({ previous, current }: { previous: string; current: string }) {
	const lines = useMemo(() => diffLines(previous, current, { maxEditLength: 1000, timeout: 60 }), [previous, current]);
	if (previous === current) return <p>Unchanged from the previous file. Check the requested revisions.</p>;
	if (!lines) return <p>Large change. Read Current and Previous separately.</p>;
	return <div className="source">{lines.map((line, i) =>
		<span key={i} className={line.added ? "run-added" : line.removed ? "run-removed" : ""}>
			{line.value.replace(/^(.+)/gm, value => (line.added ? "+ " : line.removed ? "− " : "  ") + value)}
			{!line.value.endsWith("\n") && "\n"}
		</span>)}</div>;
}

export function Documents({ step, run, scope, expanded }: { step: Step; run: Run; scope: Scope; expanded?: boolean }) {
	const { candidate, previous } = step;
	const [tab, select] = useView(scope, "comparison", "Current");
	const both = candidate && previous;
	const file = both && tab === "Previous" ? previous : candidate ?? previous;
	if (!file) return null;
	const content = <section>
		{both && tab === "Changes" ? <Changes previous={previous.content} current={candidate.content} /> :
			<div className="source">{file.content}</div>}
		<details><summary>File versions</summary>
			{candidate && <p>Current · {candidate.version}</p>}
			{previous && <p>Previous · {previous.version}</p>}
		</details>
		{previous && run.steps.filter(s => s.decision && s.candidate?.version === previous.version).map(s =>
			<div key={s.effectKey} className="source"><small>Previous decision · {s.decision!.choice}</small>
				{s.decision!.notes && <p>{s.decision!.notes}</p>}</div>)}
	</section>;
	return <>
		{both && <div className="tabs" role="group" aria-label="Compare pinned drafts">
			{["Current", "Previous", "Changes"].map(value => <button key={value} aria-pressed={tab === value}
				onClick={() => select(value)}>{value}</button>)}
		</div>}
		{expanded ? <ReadingPane scope={{ ...scope, form: "compare/" + tab }} label="Pinned evidence">{content}</ReadingPane> : content}
	</>;
}

export function RecordDetails({ card, lead, agents, nav }: {
	card: Card; lead: Session; agents: Session[]; nav: Navigation;
}) {
	const s = card.step;
	const agent = s?.agentSession && [lead, ...agents].find(a => a.id === s.agentSession);
	const review = card.review;
	return <section>
		{card.note && <p>{card.note}</p>}
		{card.group && <p>{card.group.members.join(" · ")} · {card.group.joined ? "Joined" :
			card.group.outstanding?.length ? "Waiting for " + card.group.outstanding.join(", ") : "Join unconfirmed"}</p>}
		{review && <p>{review.pr} · {review.head} · {review.comparison} · {review.verdict ?? review.status}</p>}
		{s && <>
			<small>{context(s)}</small>
			{s.decision && <div className="source"><strong>Operator decision · {s.decision.choice}</strong>
				{s.decision.notes && <p>{s.decision.notes}</p>}</div>}
			{s.agentSession && <p>{agent && title(agent)} · {s.agentSession} · {s.agentSettings}</p>}
			{card.conversation && <p>{card.conversation} · {s.conversation?.reason}</p>}
			{s.agentTurn && (agent && agent.mode === "chat" ?
				<button className="secondary" onClick={() => nav.open(taskRoute(lead, { tab: "Chat", turnId: s.agentTurn },
					agent === lead ? undefined : agent))}><BotIcon />Assigned turn · {s.agentTurn}</button> :
				<p>Turn {s.agentTurn} · Conversation unavailable here. Inspect on Desktop.</p>)}
			{s.kind === "agent" && !confirmed(s) && <p>{s.failed || s.receipt === "failed" ? "Submission failed" :
				"No confirmed result. Finishing a turn alone does not submit the required output."}</p>}
			{s.report && <p>{s.name === "ao.submitReview" ? "Combined report" : "Report"} · {s.report.requiredChanges} required changes · {s.report.suggestions} suggestions</p>}
			{s.receipt && <p>Receipt · {s.receipt} {s.receiptId}</p>}
			{s.name === "ao.submitReview" && confirmed(s) && <p>Published. Check feedback delivery to the lead separately.</p>}
			{s.status === "missing evidence" && <p>Missing evidence. Check the original host on Desktop.</p>}
			<Pins step={s} />
			{(["candidate", "previous", "plan"] as const).map(field => s[field] && <details key={field}>
				<summary>{field === "plan" ? s.planApproved ? "Approved plan" : "Provided plan" :
					field === "candidate" ? "Candidate" : "Previous version"}</summary>
				<small>{s[field].version}</small><div className="source">{s[field].content}</div>
			</details>)}
		</>}
	</section>;
}
