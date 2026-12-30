import { ActionRow } from "./ActionRow";
import { diffLines } from "diff";
import { useContext, useLayoutEffect, useMemo, useRef } from "react";
import { createPortal } from "react-dom";
import { BotIcon, FileTextIcon } from "../../packages/product-ui/src/icons";
import { confirmed, targets } from "../../frontend/src/renderer/lib/workflow-activity";
import type { Card, Run, Step } from "../../frontend/src/renderer/lib/workflow-run";
import type { Session } from "./client";
import { taskRoute, title } from "./discovery";
import { WorkflowLinks } from "./FileScreens";
import { Sheet } from "./Surface";
import { Companion, type Navigation } from "./Shell";
import { ReadingPane, useView, type Scope } from "./Workspace";

export function context(step: Step) {
	const loc = step.location;
	return [loc?.event, ...loc?.calls ?? [], loc?.branch && "Branch " + loc.branch,
		loc?.iterations?.length && "Iteration " + loc.iterations.join(" › "),
		"Attempt " + step.attempt, "Revision " + step.revision].filter(Boolean).join(" · ");
}

export function Pins({ step }: { step: Step }) {
	return <>
		<WorkflowLinks refs={step.presented ? [step.presented] : []} />
		<WorkflowLinks text={step.detail} />
		{[...targets(step)].map(([url, head]) => <p key={url}>{url} · {head || "Revision unavailable"}</p>)}
		{step.kind !== "human" && step.inputVersions?.map((v, i) => <small key={i}>{v.input} · {v.id} · {v.version ? "v" + v.version : "Version unavailable"}</small>)}
		{step.detail && !step.decision && <div className="source">{step.detail}</div>}
		{(step.evidence || step.request || step.subjects?.length) && <details>
			<summary>Original request and evidence</summary>
			{step.request && <><WorkflowLinks text={step.request} /><div className="source">{step.request}</div></>}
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

export function Documents({ step, run, scope, pane, beside, dismiss }: {
	step: Step; run: Run; scope: Scope; pane?: HTMLElement; beside?: () => void; dismiss: () => void;
}) {
	const { candidate, previous } = step;
	const both = candidate && previous;
	const [tab, select] = useView(scope, "comparison", both ? "Changes" : previous ? "Previous" : "Current");
	const [mode, setMode] = useView<"focused" | "full" | undefined>(scope, "readingEvidence", undefined);
	const opener = useRef<HTMLButtonElement>(null);
	const show = useContext(Companion)?.show;
	useLayoutEffect(() => {
		if (!pane || !show) return;
		// Back dismisses the reader. A fold only removes its pane, so the
		// focused comparison continues in a sheet on the smaller window.
		show(() => () => { setMode(undefined); dismiss(); });
		return () => show(undefined);
	}, [pane, show]);
	const restoring = useRef(false);
	useLayoutEffect(() => {
		// Expand evidence remounts its opener. Restore it in this commit,
		// before a user can focus the notes and start editing again.
		if (!restoring.current) return;
		restoring.current = false;
		opener.current?.focus({ preventScroll: true });
	}, [mode]);
	// Moving out of a sheet replaces its DOM. The next focus change can
	// therefore arrive without a blur from the old reader.
	useLayoutEffect(() => {
		if (!pane || mode !== "focused") return;
		const leave = (event: FocusEvent) => {
			if (!pane.contains(event.target as Node)) setMode(undefined);
		};
		document.addEventListener("focusin", leave);
		return () => document.removeEventListener("focusin", leave);
	}, [pane, mode]);
	const file = both && tab === "Previous" ? previous : candidate ?? previous;
	if (!file) return null;
	const round = step.guidance?.draft && step.guidance.round;
	const title = both && round && round > 1 ? "Draft " + (round - 1) + " → " + round :
		both ? "Compare files" : candidate ? "Current file" : "Previous file";
	const full = mode === "full" || (!pane && mode === "focused");
	const feedback = previous && run.steps.filter(s => s.decision && s.candidate?.version === previous.version);
	const reader = <div className="run-reader" onFocusCapture={() => { if (!full) setMode("focused"); }}>
		<ReadingPane scope={{ ...scope, form: "compare/" + tab }} label="Pinned evidence">
			<section>
				<small>{title} · Step revision {step.revision}</small>
				<div className="run-tools">
					{both && <select aria-label={round ? "Compare pinned drafts" : "Compare pinned files"} value={tab} onChange={e => select(e.target.value)}>
						<option>Changes</option><option>Current</option><option>Previous</option>
					</select>}
					{!full && <button className="ghost" ref={opener} onClick={() => setMode("full")}>Expand evidence</button>}
				</div>
				{both && tab === "Changes" ? <Changes previous={previous.content} current={candidate.content} /> :
					<><WorkflowLinks text={file.content} /><div className="source">{file.content}</div></>}
				{feedback?.map(s =>
					<div key={s.effectKey} data-anchor={s.effectKey}><strong>Previous decision · {s.decision!.choice}</strong>
						{s.decision!.notes && <div className="prose">{s.decision!.notes}</div>}</div>)}
				<details><summary>File versions</summary>
					{candidate && <p>Current · {candidate.version}</p>}
					{previous && <p>Previous · {previous.version}</p>}
				</details>
			</section>
		</ReadingPane>
	</div>;
	return <>
		{pane ? !full && createPortal(reader, pane) : <div className="run-tools">
			<ActionRow icon={<FileTextIcon />} className="compare-file" ref={opener} onClick={() => setMode("focused")}>
				{title}{both && <small>{tab}{!!feedback?.length && " · Earlier feedback"}</small>}
			</ActionRow>
			{beside && <button className="ghost" onClick={beside}>Beside notes</button>}
		</div>}
		{full && <Sheet title="Pinned evidence" close={() => {
			restoring.current = true;
			setMode(undefined);
		}}>{reader}</Sheet>}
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
				<ActionRow icon={<BotIcon />} onClick={() => nav.open(taskRoute(lead, { tab: "Chat", turnId: s.agentTurn },
					agent === lead ? undefined : agent))}>Assigned turn · {s.agentTurn}</ActionRow> :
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
				<small>{s[field].version}</small><WorkflowLinks text={s[field].content} /><div className="source">{s[field].content}</div>
			</details>)}
		</>}
	</section>;
}
