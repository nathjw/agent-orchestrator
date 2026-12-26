import { useState } from "react";
import { confirmed, targets, targetName } from "../lib/workflow-activity";
import { plain, type Card, type Review, type Run, type RunView, type Status } from "../lib/workflow-run";
import { verifiedReview } from "../lib/workflow-status";
import { Badge } from "./WorkflowRunMap";
import { Evidence } from "./WorkflowRunEvidence";

type Vote = Status & { key: string; title: string; card?: Card; review?: Review; valid?: boolean };
type Round = { review: Review; votes: Vote[]; combined: Vote; revision: number };

function nativeVote(review: Review, key: string, title: string, card?: Card): Vote {
	const vote = { review, key, title, card };
	if (["complete", "delivered"].includes(review.status)) {
		if (review.verdict === "approved") return { ...vote, valid: true, tone: "done", text: "Approved" };
		if (review.verdict === "changes_requested") return { ...vote, valid: true, tone: "attention", text: "Changes requested" };
	}
	if (review.status === "running" && review.comparison === "matching") return { ...vote, tone: "active", text: "Reviewing" };
	if (review.status === "failed") return { ...vote, tone: "failed", text: "Failed" };
	if (review.status === "cancelled") return { ...vote, tone: "skipped", text: "Cancelled" };
	return { ...vote, tone: "unknown", text: "No verdict" };
}

function panelVote(card: Card, key: string, title: string, combined = false): Vote {
	const step = card.step;
	const report = step?.report;
	const vote = { card, key, title };
	if (report && (confirmed(step) || combined && !step.failed && !step.superseded)) {
		const n = report.requiredChanges;
		const suggestions = report.suggestions;
		return { ...vote, valid: true, tone: n ? "attention" : "done",
			text: (n ? n + " required" : "Approved") + (suggestions ? " · " + suggestions + " suggested" : "") };
	}
	if (step?.failed) return { ...vote, tone: "failed", text: "Failed" };
	return { ...vote, tone: card.tone === "active" ? "active" : "unknown",
		text: card.tone === "active" ? "Reviewing" : "No report" };
}

// Native supporting drafts have their own batches. Their parent points to
// the first primary of a possibly multi-PR batch, not necessarily this PR.
function roundsFor(run: Run, view: RunView, url: string) {
	const rounds: Round[] = [];
	const reviews = (run.reviews ?? []).map(r => verifiedReview(run, r));
	for (const review of reviews) {
		if (!url || review.pr !== url || review.parent) continue;
		const panel = [...view.panels.values()].find(p => p.split.review?.id === review.id);
		const native = view.native.find(c => c.review?.id === review.id);
		const start = view.steps.find(c => c.id === native?.requestId || c.step?.reviewPass === review.id);
		const revision = panel?.before?.step?.revision ?? start?.step?.revision ?? 0;
		const primary = nativeVote(review, "combined", "Combined", native ?? panel?.join);
		if (panel) {
			const votes = panel.branches.map((c, i) => panelVote(c, "branch:" + panel.split.group!.members[i], c.title));
			const combined = panel.after?.step?.report ? panelVote(panel.after, "combined", "Combined", true) : primary;
			if (!combined.valid && combined.tone === "active") combined.text = "Pending";
			rounds.push({ review, revision, votes, combined });
		} else {
			const parents = new Set(reviews.filter(r => !r.parent && r.batch === review.batch).map(r => r.id));
			const drafts = reviews.filter(r => r.parent && parents.has(r.parent) && r.pr === url && r.head === review.head)
				.sort((a, b) => a.created - b.created);
			// The launch creates new review rows. Only the saved roster entry
			// can pair two supporting reviewers across launches.
			const votes = drafts.map(r => nativeVote(r, r.settingId ? "setting:" + r.settingId : "launch:" + (r.reviewId || r.id),
				plain(r.harness) ?? "Reviewer"));
			if (!votes.length && native && !review.expectedReports) votes.push({ ...primary, key: "primary", title: "Primary" });
			rounds.push({ review, revision, votes, combined: primary });
		}
	}
	rounds.sort((a, b) => a.revision - b.revision || a.review.created - b.review.created);
	// Number same-harness reviewers once across rounds, regardless of draft arrival order.
	const members = new Map<string, string[]>();
	const drafts = rounds.flatMap(r => r.votes).filter(v => v.review && v.key !== "primary");
	for (const { title, key } of drafts) {
		const keys = members.get(title) ?? [];
		if (!keys.includes(key)) keys.push(key);
		members.set(title, keys);
	}
	for (const vote of drafts) {
		const keys = members.get(vote.title)!;
		if (keys.length > 1) vote.title += " · " + (keys.indexOf(vote.key) + 1);
	}
	return rounds;
}

function Report({ vote, choose }: { vote: Vote; choose: (card: Card) => void }) {
	const step = vote.card?.step;
	return <div className="wr-report">
		<header><strong>{vote.title}</strong><Badge tone={vote.tone} text={vote.text} /></header>
		{vote.review?.body ? <p className="whitespace-pre-wrap">{vote.review.body}</p> :
			step?.detail && step.received ? <Evidence step={step} /> :
			step?.report?.summary ? <p>{step.report.summary}</p> :
			vote.valid && <p>Report text unavailable.</p>}
		{vote.card && <button type="button" className="wr-link" onClick={() => choose(vote.card!)}>
			Inspect {step ? "attempt " + step.attempt : "review"}
		</button>}
	</div>;
}

function Progress({ round, choose }: { round: Round; choose: (card: Card) => void }) {
	const { review, votes, combined } = round;
	const working = votes.filter(v => v.tone === "active").map(v => v.title);
	const publication = combined.card?.step;
	const count = review.expectedReports ?? votes.length;
	return <div className="wr-progress">
		<strong>{count ? votes.filter(v => v.valid).length + " of " + count + (count === 1 ? " valid report" : " valid reports") : "Reports unavailable"}</strong>
		{count > votes.length && <p>Missing reports · {count - votes.length}</p>}
		{review.base && <p>Base · {review.base.slice(0, 8)}</p>}
		<p>{review.comparison === "superseded" ? "Earlier version of this PR" : review.comparison === "matching" ? "Matching revision" : "Revision unverified"}</p>
		{!!working.length && <p>Reviewing · {working.join(", ")}</p>}
		{votes.length === 1 && votes[0].key === "primary" && plain(review.harness) && <p>Primary · {review.harness}</p>}
		<p>{review.publication || publication?.name === "ao.submitReview" && confirmed(publication) ?
			"Publication recorded" : "Publication unconfirmed"}</p>
		{review.delivered ? <p>Delivery recorded · {new Date(review.delivered).toLocaleString()}</p> : null}
		{combined.card && <button type="button" className="wr-link" onClick={() => choose(combined.card!)}>Inspect outcome</button>}
	</div>;
}

export function ReviewComparison({ run, view, url, choose }: {
	run: Run; view: RunView; url: string; choose: (card: Card) => void;
}) {
	const rounds = roundsFor(run, view, url);
	const [left, setLeft] = useState(() => rounds[0]?.review.id);
	const [right, setRight] = useState(() => rounds.length > 1 ? rounds.at(-1)?.review.id : undefined);
	const [row, setRow] = useState<string>();
	if (!rounds.length) return <p>Review evidence unavailable.</p>;
	const find = (id?: string) => rounds.find(r => r.review.id === id);
	const pair = rounds.length === 1 ? rounds : [find(left) ?? rounds[0], find(right) ?? rounds.at(-1)!];
	const rows = new Map<string, string>();
	for (const round of pair) for (const v of round.votes) rows.set(v.key, v.title);
	if (!pair.every(r => r.votes.length === 1 && r.votes[0].key === "primary")) rows.set("combined", "Combined");
	const selected = row && rows.has(row) ? row : pair.flatMap(r => r.votes).find(v => v.valid && v.tone === "attention")?.key ?? rows.keys().next().value;
	const vote = (r: Round, key: string) => key === "combined" ? r.combined : r.votes.find(v => v.key === key);
	const feedback = view.steps.filter(c => c.step?.name === "ao.sendFeedback" && pair.some(r =>
		r.review.head && targets(c.step!).get(url) === r.review.head));
	return <section className="wr-box wr-comparison" aria-label="Review comparison">
		<header><strong>{targetName(url)} · {rounds.length > 1 ? "Compare rounds" : "Review details"}</strong></header>
		<div className="wr-pair">
			{pair.map((r, i) => <div key={i}>
				<select aria-label={i ? "Second review" : "First review"} value={r.review.id}
					onChange={e => (i ? setRight : setLeft)(e.target.value)}>
					{rounds.map((option, index) => <option key={option.review.id} value={option.review.id}>
						{run.truncated ? "Review " : "Round "}{index + 1} · {option.review.head?.slice(0, 8) || "Unknown head"}
					</option>)}
				</select>
				<Progress round={r} choose={choose} />
			</div>)}
		</div>
		<table><thead><tr><th>Reviewer</th>{pair.map((r, i) => <th key={i}>Review {rounds.indexOf(r) + 1}</th>)}</tr></thead>
			<tbody>{[...rows].map(([key, title]) => <tr key={key} data-picked={selected === key}>
				<th scope="row"><button type="button" aria-pressed={selected === key} onClick={() => setRow(key)}>{title}</button></th>
				{pair.map((r, i) => {
					const v = vote(r, key);
					return <td key={i}>{v ? <>
						<Badge tone={v.tone} text={v.text} />
						{v.card?.conversation && <small className="block">{v.card.conversation}</small>}
					</> : "Unavailable"}</td>;
				})}
			</tr>)}</tbody>
		</table>
		{selected && <div className="wr-pair">{pair.map((r, i) => {
			const v = vote(r, selected);
			return v ? <Report key={i + r.review.id + selected} vote={v} choose={choose} /> : <p key={i}>No matching report.</p>;
		})}</div>}
		{feedback.length ? feedback.map(c => <button type="button" className="wr-link" key={c.id} onClick={() => choose(c)}>
			{c.step && confirmed(c.step) ? "Feedback sent to lead" : "Feedback delivery unconfirmed"} · {targets(c.step!).get(url)?.slice(0, 8)}
		</button>) : <p>No confirmed delivery to the lead for these revisions.</p>}
	</section>;
}
