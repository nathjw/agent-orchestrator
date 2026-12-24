import { Fragment, memo, useState } from "react";
import { type Card, type RunView, type Status, type Tone } from "../lib/workflow-run";
import { workflowIcon } from "./WorkflowThumbnail";
import {
	Activity, Ban, CircleAlert, CircleCheck, CircleDashed, CircleDot, CircleHelp, CircleMinus,
	CircleX, Clock, GitFork, GitMerge, RotateCcw,
} from "./app-icons";

const icons = {
	done: CircleCheck, active: CircleDot, possible: CircleDashed, skipped: CircleMinus, unknown: CircleHelp,
	failed: CircleX, waiting: Clock, blocked: Ban, attention: CircleAlert, merged: GitMerge,
};
export const tones: Record<Tone, string> = {
	done: "Complete", active: "In progress", possible: "Possible", skipped: "Inactive", unknown: "Unknown",
	failed: "Failed", waiting: "Waiting", blocked: "Blocked", attention: "Needs attention", merged: "Merged",
};
export function Badge({ tone, text }: Status) {
	const Icon = icons[tone];
	return <span className="wr-badge" data-tone={tone}><Icon />{text}</span>;
}
export function Symbol({ card }: { card: Card }) {
	const role = card.node?.name ?? card.step?.name;
	const Icon = card.id.startsWith("join:") ? GitMerge : workflowIcon(card.kind, role);
	return <span className="wr-symbol" data-kind={card.kind} data-security={role === "security-reviewer"}><Icon /></span>;
}

type Props = {
	view: RunView;
	selected?: Card;
	choose: (card: Card) => void;
};

// The branch paths terminate at the centres of equal tracks. Each side
// has its own rail in the stacked layout, so branches never imply sequence.
function Wires({ branches, selected }: { branches: Card[]; selected?: Card }) {
	return <svg className="wr-wires" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden>
		{branches.map((branch, i) => {
			const y = (i + .5) * 100 / branches.length;
			return <g key={branch.id} data-tone={branch.tone} data-picked={selected === branch}>
				<path d={`M0 50 C55 50 30 ${y} 100 ${y}`} />
			</g>;
		})}
	</svg>;
}

export const RunMap = memo(function RunMap({ view, selected, choose }: Props) {
	const { current, steps, panels, native, waiting, definitions } = view;
	const focus = selected ?? current;
	const pass = focus?.step?.reviewPass;
	const panel = panels.get(focus?.group?.id ?? focus?.step?.location?.group ?? "") ??
		(pass ? [...panels.values()].find(p => p.split.review?.id === pass) : undefined);
	function button(card: Card) {
		return <button type="button" key={card.id} className="wr-node" aria-pressed={card === selected}
			data-tone={card.tone} onClick={() => choose(card)}>
			<Symbol card={card} /><strong>{card.title}</strong><Badge {...card} />
		</button>;
	}
	const shown: Card[] = [];
	let map;
	if (panel) {
		const { split, join } = panel;
		// A retry in the same branch must not replace the selected attempt.
		const branches = panel.branches.map((c, i) => focus && focus.step?.location?.group === split.group?.id &&
			focus?.step?.location?.branch === split.group?.members[i] ? focus : c);
		const before = focus?.step?.name === "ao.reserveReview" ? focus : panel.before;
		const after = focus?.step?.name === "ao.submitReview" ? focus : panel.after;
		const start = before ?? split;
		// Show publication as contingent only if this handler actually declares it.
		const handler = split.group?.location?.handler;
		const publication = after ?? (handler && split.review ? [...definitions.values()].find(c =>
			c.node?.parent === handler && c.node.name === "ao.submitReview") : undefined);
		shown.push(start, ...branches, join);
		if (publication) shown.push(publication);
		map = <div className="wr-panel">
			{button(start)}
			<div className="wr-split">
				<button type="button" className="wr-split-title" onClick={() => choose(split)} aria-pressed={selected === split}>
					<GitFork /><strong>{split.title}</strong><span>{split.text}</span>
				</button>
				<div className="wr-branches">
					<Wires branches={branches} selected={selected} />
					{branches.map(button)}
					<Wires branches={branches} selected={selected} />
				</div>
			</div>
			{button(join)}
			{publication && <><i className="wr-edge" data-tone={publication.tone} />{button(publication)}</>}
		</div>;
	} else {
		// A strip of recorded work, never a guessed sequence of future effects.
		const recorded = steps.flatMap(c => {
			if (c.group || c.step?.status === "delivered") return [];
			if (c.step?.name !== "ao.requestNativeReview") return [c];
			const reviews = native.filter(r => r.requestId === c.id);
			return reviews.length ? reviews : c.step.target || c === focus ? [c] : [];
		});
		if (view.outcome) recorded.push(view.outcome);
		else if (focus?.step?.name !== "ao.sendFeedback") recorded.push(...waiting);
		if (focus && !recorded.includes(focus)) {
			const node = focus.node;
			const lane = [...definitions.values()].filter(c => c.node?.parent === node?.parent && c.node?.arm === node?.arm);
			const offset = Math.max(0, lane.indexOf(focus) - 1);
			shown.push(...(lane.includes(focus) && node?.arm !== "watch" && node?.arm !== "branch" ?
				lane.slice(offset, offset + 4) : [focus]));
		} else {
			if (focus?.step?.name === "ao.sendFeedback" && focus.step.received) {
				const prior = recorded.slice(0, recorded.indexOf(focus));
				const lead = prior.findLast(c => c.step?.name === "task.lead");
				if (lead) shown.push(lead);
				shown.push(...prior.filter(c => c !== lead).slice(-2), focus);
			} else {
				const end = Math.min(recorded.length, Math.max(4, recorded.indexOf(focus!) + 2));
				shown.push(...recorded.slice(Math.max(0, end - 4), end));
			}
		}
		if (!shown.length) shown.push(...[...definitions.values()].filter(c => c.node?.arm === "main").slice(0, 4));
		map = <div className="wr-strip" data-count={shown.length}>
			{shown.map((card, i) => <Fragment key={card.id}>
				{i > 0 && <i className="wr-edge" data-tone={card.tone} />}{button(card)}
			</Fragment>)}
		</div>;
	}
	const feedback = focus?.step?.name === "ao.sendFeedback" && focus.step.received && focus.tone === "attention" ? focus : undefined;
	if (!shown.length) return null;
	return <section className="wr-map" aria-label="Run overview">
		{map}
		{feedback && <div className="wr-loop">
			<svg viewBox="0 0 100 36" preserveAspectRatio="none" aria-hidden>
				<path d="M98 0 V13 Q98 28 93 28 H7 Q2 28 2 13 V0" vectorEffect="non-scaling-stroke" />
			</svg>
			<button type="button" className="wr-return" onClick={() => choose(feedback)}>
				<RotateCcw /> Feedback sent to the lead
			</button>
		</div>}
		<div className="wr-legend">
			{[...new Set(shown.map(c => c.tone))].map(tone =>
				<Badge key={tone} tone={tone} text={tone === "attention" ? "Decision or change" : tones[tone]} />)}
		</div>
	</section>;
});

// The full, immutable structure is always accessible, including unobserved
// alternatives and handlers. An absent command is not evidence of a skip.
export function Definition({ view, selected, choose }: Props) {
	const [open, setOpen] = useState(false);
	const children = new Map<string, Card[]>();
	for (const card of view.definitions.values()) {
		const parent = card.node?.parent ?? "";
		if (!children.has(parent)) children.set(parent, []);
		children.get(parent)!.push(card);
	}
	function branch(id: string) {
		return children.get(id)?.map(card => {
			const node = card.node!;
			const records = [...view.steps, ...view.waiting].filter(c => c.node === node);
			const state = records.at(-1) ?? card;
			return <li key={node.id}>
				<button type="button" className="wr-line" aria-pressed={selected === card} onClick={() => choose(card)}>
					<Symbol card={card} />
					{node.arm === "then" ? "Then · " : node.arm === "else" ? "Else · " : ""}
					{card.title}<Badge tone={state.tone} text={records.length > 1 ? records.length + " records" : state.text} />
				</button>
				{children.has(node.id) && <ol>{branch(node.id)}</ol>}
			</li>;
		});
	}
	return <details className="wr-tree" onToggle={event => setOpen(event.currentTarget.open)}><summary><Activity /> Pinned workflow · {view.definitions.size} steps</summary>
		<p>Possible steps depend on the workflow. Some run only when an event occurs.</p>
		{open && <ol>{branch("")}</ol>}
	</details>;
}
