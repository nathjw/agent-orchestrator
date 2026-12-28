import { Fragment, memo, useState, useRef, useLayoutEffect } from "react";
import { locationOf, occurrenceOf, revisionOf, scopeOf, type MapScope } from "../lib/workflow-run-map";
import { confirmed, targetName, targets } from "../lib/workflow-activity";
import { label } from "../lib/workflow-graph";
import { commandOrder, type Card, type RunView, type Status, type Tone } from "../lib/workflow-run";
import { workflowIcon } from "./WorkflowThumbnail";
import {
	Activity, Ban, CircleAlert, CircleCheck, CircleDashed, CircleDot, CircleHelp, CircleMinus,
	CircleX, Clock, GitMerge, ChevronRight, Zap, History, Route,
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
	return <span className="wr-symbol" data-kind={card.kind}><Icon /></span>;
}

type Props = {
	view: RunView;
	selected?: Card;
	choose: (card: Card, source?: Card) => void;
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

function evidenceLabel(card: Card) {
	const pin = card.pin ?? (card.step && [...targets(card.step)][0]);
	const iterations = locationOf(card)?.iterations;
	return [card.review && !card.step && !card.group && "Review", card.review ? targetName(card.review.pr, card.review.head) : pin && targetName(...pin),
		iterations?.length && "Iteration " + iterations.join(" › "), card.step && "Attempt " + card.step.attempt,
		card.text].filter(Boolean).join(" · ");
}

export function Occurrences({ view, selected, choose }: Props) {
	const occurrences = view.map.occurrences.get(selected?.node?.id ?? "");
	const records = selected?.id.startsWith("join:") ? occurrences?.map(c => view.panels.get(c.group?.id ?? "")?.join ?? c) : occurrences;
	if (!records?.length || records.length === 1 && records[0] === selected) return null;
	if (records.length === 1) return <button type="button" className="wr-link" onClick={() => choose(records[0])}>
		Recorded occurrence · {evidenceLabel(records[0])}
	</button>;
	return <label className="wr-pick">Recorded occurrences
		<select value={selected?.id} onChange={event => choose(view.cards.get(event.target.value)!)}>
			<option value={selected?.node && view.definitions.get(selected.node.id)?.id}>Definition</option>
			{records.map((c, i) => <option key={c.id} value={c.id}>{i + 1} · {evidenceLabel(c)}</option>)}
		</select>
	</label>;
}

function Trails({ view, selected, choose }: Props) {
	const [expanded, expand] = useState<Set<string>>(() => new Set());
	return [...view.trails].map(([url, trail]) => {
		const all = expanded.has(url);
		const compact = trail.length > 8 && !all;
		return <section className="wr-trail" key={url} aria-label={"Recorded on " + targetName(url)}>
			<strong><History /> Recorded on {targetName(url)}</strong>
			{trail.length > 8 && <button type="button" className="wr-link" aria-expanded={all} onClick={() => {
				const next = new Set(expanded);
				if (all) next.delete(url);
				else next.add(url);
				expand(next);
			}}>{all ? "Show summary" : "Show all " + trail.length + " records"}</button>}
			<div>{trail.map(({ card, title, detail, head, revision }, i) => {
				if (compact && i > 0 && i < trail.length - 3 && selected !== card) return null;
				const prior = trail[i - 1];
				const revisionLabel = head && !/^[a-f0-9]{16,}$/i.test(head) ? " · " + head.slice(0, 8) : "";
				const changed = prior?.head && head && prior.head !== head && prior.revision < revision;
				return <button type="button" key={card.id} className="wr-node" data-tone={card.tone}
					aria-pressed={selected === card} onClick={() => choose(card)}>
					<Symbol card={card} /><span>
						<small>{changed ? "Different revision" : head ? "Recorded revision" : "Revision unknown"}{revisionLabel}</small>
						<strong>{title}</strong>
						<small>{detail}{card.review?.publication && !card.group && " · Published"}</small>
					</span>
				</button>;
			})}</div>
		</section>;
	});
}

// Never borrow an outcome from a sibling handler or a later draft.
export function scopedStatus(view: RunView, card: Card, scope: MapScope): Status {
	const node = card.node;
	if (!node || view.definitions.get(node.id) !== card) return card;
	if (node.name === "ao.submitReview" && scope.occurrence && !view.ended) {
		const panel = [...view.panels.values()].find(p => p.split.group?.location?.handler === node.parent &&
			occurrenceOf(p.split) === scope.occurrence && p.split.review?.comparison === "matching" &&
			p.split.review.status === "running");
		if (panel && !panel.after) return { tone: "possible", text: "After all reports" };
	}
	if (node.kind !== "end" || node.arm !== "then" || !scope.iterations?.length) return card;
	const guard = view.definitions.get(node.parent ?? "")?.node;
	if (!guard?.condition || !guard.parent) return card;
	const gate = view.map.children.get(guard.parent)?.find(c => c.kind === "human" && c.node?.binding &&
		c.node.choices?.some(value => guard.condition === c.node!.binding + ".choice = " + value));
	if (!gate?.node) return card;
	const step = view.map.occurrences.get(gate.node.id)?.findLast(c => c.step &&
		occurrenceOf(c) === scope.occurrence && JSON.stringify(c.step.location?.iterations) === JSON.stringify(scope.iterations))?.step;
	if (step?.decision && !step.superseded && step.status !== "superseded" &&
		guard.condition !== gate.node.binding + ".choice = " + step.decision.choice)
		return { tone: "skipped", text: "Wasn’t needed · Chose " + step.decision.choice };
	return card;
}

type Navigation = Props & { manual: boolean; expanded: boolean; scope?: MapScope };

function Handlers({ view, selected, choose, manual, watches, active }: Navigation & { watches: Card[]; active?: Card }) {
	const [all, setAll] = useState(false);
	const previous = useRef<string[]>([]);
	const rows = watches.map(watch => {
		const records = view.map.descendants.get(watch.node!.id) ?? [];
		const work = records.filter(c => c.step || c.review || c.group || c.node?.kind === "emit");
		const current = work.find(c => c.tone === "active" || view.actions.includes(c)) ?? work.find(c => c.tone === "waiting");
		const last = current ?? work.findLast(c => c.review || c.step?.name !== "ao.requestNativeReview" || c.step?.target) ??
			work.at(-1) ?? records.at(-1);
		const responses = view.map.children.get(watch.node!.id) ?? [];
		const rank = current ? 0 : last?.tone === "failed" || last?.tone === "blocked" && last.step ? 1 :
			work.length ? 2 : last?.tone === "blocked" ? 3 : last ? 4 : 5;
		const occurrence = occurrenceOf(last);
		const trigger = last?.node === watch.node ? last : occurrence ?
			records.findLast(c => c.node === watch.node && occurrenceOf(c) === occurrence) : undefined;
		return { watch, last, trigger, rank, responses };
	});
	rows.sort((a, b) => a.rank - b.rank || revisionOf(b.last ?? b.watch) - revisionOf(a.last ?? a.watch));
	// Keep the buttons under the reader's pointer while inspecting history.
	if (manual && previous.current.length) {
		const positions = new Map(previous.current.map((id, i) => [id, i]));
		rows.sort((a, b) => (positions.get(a.watch.id) ?? Infinity) - (positions.get(b.watch.id) ?? Infinity));
	}
	useLayoutEffect(() => { previous.current = rows.map(r => r.watch.id); });
	const visible = rows.filter(({ watch, rank }, i) => i < 6 || rank <= 3 || watch === active);
	return <div className="wr-events">
		<header><strong><Zap /> {view.ended ? "Event history" : "While the task is open"}</strong><span>{view.ended ? "Recorded responses" : "Independent events · Can repeat"}</span></header>
		<div className="wr-event-grid">
			{(all ? rows : visible).map(({ watch, last, trigger, responses }) => {
				const future = watch.tone === "skipped" || watch.text === "Setting unknown";
				let state: Status = future && !last?.step && !last?.review && !last?.group ? watch : last ?? watch;
				if (last?.step?.name === "ao.sendFeedback" && confirmed(last.step)) state = { tone: "done", text: "Sent to lead" };
				if (state === last && last?.tone === "blocked" && !last.step)
					state = last.note ? { tone: "waiting", text: last.note } : watch;
				return <button type="button" className="wr-node" key={watch.id} data-tone={state.tone}
					aria-pressed={selected === watch || (selected?.node === watch.node && selected?.kind === "event")} data-context={active === watch}
					onClick={() => choose(trigger ?? watch, last)}>
					<Symbol card={watch} /><span><strong>{watch.title}</strong>
						{last && state !== watch && future ? <small>Future automation · {watch.text}</small> :
						responses.length > 1 && <small>{responses.map(c => c.title).join(" · ")}</small>}</span>
					<Badge {...state} /><ChevronRight />
				</button>;
			})}
		</div>
		{rows.length > visible.length && <button type="button" className="wr-link" aria-expanded={all} onClick={() => setAll(!all)}>
			{all ? "Show fewer events" : "Show " + (rows.length - visible.length) + " other events"}
		</button>}
	</div>;
}

export const RunMap = memo(function RunMap(props: Navigation) {
	const { view, selected, choose, expanded } = props;
	const { definitions, panels, map } = view;
	const focus = selected ?? view.current;
	const loc = locationOf(focus);
	const { occurrence, iterations: selectedIterations } = scopeOf(focus, props.scope);
	const panel = panels.get(focus?.group?.id ?? loc?.group ?? "") ??
		(focus?.step?.reviewPass ? [...panels.values()].find(p => p.split.review?.id === focus.step!.reviewPass) : undefined);
	const path = map.paths.get(focus?.node?.id ?? "") ?? [];
	const parallel = path.findLast(c => c.kind === "parallel") ?? (panel?.split.node && definitions.get(panel.split.node.id));
	const watch = path.findLast(c => c.node?.kind === "watch");
	const children = (card?: Card) => map.children.get(card?.node?.id ?? "") ?? [];
	// Match only the common enclosing calls, event and repeat iterations.
	// An earlier iteration must never borrow a sibling from the current one.
	function matches(card: Card, definition: Card) {
		const here = locationOf(card);
		const parents = map.paths.get(definition.node!.id) ?? [];
		if (watch && parents.includes(watch) && occurrenceOf(card) !== occurrence) return false;
		let depth = 0;
		for (const parent of parents) {
			if (parent === definition || !path.includes(parent)) break;
			if (parent.kind === "repeat") {
				if (selectedIterations?.[depth] && here?.iterations?.[depth] !== selectedIterations[depth]) return false;
				depth++;
			}
		}
		return true;
	}
	function latest(definition: Card) {
		if (definition.node === focus?.node && focus && !focus.group) return focus;
		if (panel?.split.node === definition.node && panel) return panel.split;
		const items = map.occurrences.get(definition.node!.id) ?? [];
		if (definition.node?.name === "ao.requestNativeReview") {
			const target = items.findLast(c => matches(c, definition) && (c.review || c.step?.target || c.step?.subjects?.some(s => s.pr)));
			if (target) return target;
		}
		return items.findLast(c => matches(c, definition)) ?? definition;
	}
	function button(card: Card, title = card.title, context?: string, state: Status = card) {
		if (state === card) state = scopedStatus(view, card, { occurrence, iterations: selectedIterations });
		return <button type="button" key={card.id} className="wr-node" aria-pressed={card === selected}
			data-context={!!card.node && path.some(c => c.node === card.node) && card.node !== focus?.node}
			data-tone={state.tone} onClick={() => choose(card)}>
			<Symbol card={card} /><span><strong>{title}</strong>{context && <small>{context}</small>}</span>{" "}<Badge {...state} />
		</button>;
	}
	function sequence(items: Card[]) {
		return <div className="wr-strip" data-long={items.length > 5}>
			{items.map((definition, i) => {
				const node = definition.node!;
				const card = latest(definition);
				const nested = children(definition);
				const lead = nested.length === 1 && nested[0].node?.name === "task.lead" ? latest(nested[0]) : undefined;
				const hint = node.kind === "if" ? nested.slice(0, 2).map(c => (c.node?.arm === "else" ? "Else " : "") + c.title).join(" · ") :
					node.choices?.map(label).join(" · ") ?? (node.kind === "parallel" ? nested.length + " branches" : undefined);
				const work = card === definition && nested.length ? map.descendants.get(node.id)?.findLast(c => matches(c, definition)) : undefined;
				const state = lead ?? (work ? {
					tone: work.tone, text: work.tone === "active" || work.tone === "waiting" || view.actions.includes(work) ? work.text : "Work recorded",
				} : card);
				return <Fragment key={node.id}>
					{i > 0 && items[i - 1].kind !== "end" && <i className="wr-edge" data-tone={state.tone} />}
					{button(card, definition.title, hint, state)}
				</Fragment>;
			})}
		</div>;
	}
	function split(definition: Card) {
		const record = latest(definition);
		const group = record.group;
		const current = group && panels.get(group.id);
		const start = current?.split ?? definition;
		const join = current?.join;
		const branches = current?.branches.map((c, i) => {
			if (focus?.step && loc?.group === group?.id && loc?.branch === group?.members[i]) return focus;
			return focus?.node === c.node && focus && !focus.step && !focus.group ? focus : c;
		}) ?? children(definition);
		const missing = !view.ended && group?.outstanding?.map(member => label(member)).join(", ");
		const failures = current?.branches.filter(c => c.tone === "failed").map(c => c.title).join(", ");
		const requirements = [missing && "Outstanding · " + missing, failures && "Failed · " + failures].filter(Boolean).join(" · ");
		return <div className="wr-panel">
			{button(start, current ? start.title : "Split · " + start.title)}
			<div className="wr-split">
				<div className="wr-branches">
					<Wires branches={branches} selected={selected} />
					{branches.map((c, i) => {
						const latest = current?.branches[i];
						const attempt = c.step?.attempt;
						const hint = attempt && latest?.step && latest !== c ?
							(attempt === latest.step.attempt ? "Earlier command · Latest · " : "Attempt " + attempt + " · Latest " + latest.step.attempt + " · ") + latest.text :
							attempt && attempt > 1 ? "Attempt " + attempt : undefined;
						return button(c, c.title, [hint, c.conversation].filter(Boolean).join(" · "));
					})}
					<Wires branches={branches} selected={selected} />
				</div>
			</div>
			{join ? button(join, join.title, requirements || "All results required") :
				button(definition, "Join all results")}
		</div>;
	}
	function iterations(parent: Card) {
		const depth = path.slice(0, path.indexOf(parent)).filter(c => c.kind === "repeat").length;
		const rounds = new Map<number, Card>();
		for (const record of map.descendants.get(parent.node!.id) ?? []) {
			const indices = locationOf(record)?.iterations;
			const iteration = indices?.[depth];
			if (!iteration || !record.step || !matches(record, parent)) continue;
			const first = rounds.get(iteration);
			// A later inner iteration is not a replacement for the first
			// command reached in the outer iteration.
			const prior = locationOf(first)?.iterations;
			if (!first || (first.node === record.node && prior?.length === indices.length &&
				prior.every((n, i) => n === indices[i]) && commandOrder(record.step, first.step!) > 0)) {
				rounds.set(iteration, record);
			}
		}
		return [...rounds].map(([i, card]) => <button type="button" key={i} data-picked={selectedIterations?.[depth] === i}
			onClick={() => choose(card)}>{card.title} {i}</button>);
	}
	function level(parent?: Card) {
		const items = children(parent);
		const lanes = Map.groupBy(items.filter(c => c.node?.arm !== "watch"), c => c.node!.arm);
		return <section className="wr-level" key={parent?.id ?? "root"}>
			{parent && <header><button type="button" className="wr-link" onClick={() => choose(parent)}>
				<Symbol card={parent} />{parent.title}
			</button>{parent.kind === "parallel" && panel?.split.review && <span>{targetName(panel.split.review.pr)} · All reports required</span>}
			{parent.kind === "repeat" && <div className="wr-meta">{iterations(parent)}</div>}</header>}
			{parent?.kind === "parallel" ? split(parent) : [...lanes].map(([arm, lane]) =>
				<div key={arm}>{(arm === "then" || arm === "else") && <strong>{label(arm)}</strong>}{sequence(lane)}</div>)}
		</section>;
	}
	const groups = path.filter(c => children(c).length > 0);
	const handlers = [undefined, ...groups].map(parent => {
		const watches = children(parent).filter(c => c.node?.arm === "watch");
		return watches.length ? <Handlers key={parent?.id ?? "root"} {...props} watches={watches} active={watch} /> : null;
	});
	if (!expanded) {
		const handler = panel?.split.group?.location?.handler;
		const publication = handler && panel?.split.review ? [...definitions.values()].find(c =>
			c.node?.parent === handler && c.node.name === "ao.submitReview") : undefined;
		return <section className="wr-map" aria-label="Run overview">
			{parallel ? split(parallel) : focus && button(focus)}
			{publication && button(focus?.node === publication.node && focus ? focus : panel?.after ?? publication)}
		</section>;
	}
	const onTrail = focus && [...view.trails.values()].some(items => items.some(item => item.card === focus));
	// A one-action handler is already expanded on its PR trail. Leave the
	// trigger selectable without repeating the same receipt on another row.
	const openGroups = groups.filter(c => c !== parallel &&
		!(onTrail && c === watch && children(c).length === 1 && children(c)[0].node === focus.node));
	return <section className="wr-map" aria-label="Run overview">
		<header><strong><Route /> Main flow</strong>
			{path.slice(0, -1).map(c => <button key={c.id} type="button" className="wr-link" onClick={() => choose(c)}>{c.title}</button>)}
		</header>
		{focus && !path.length && !onTrail && button(focus)}
		{level()}
		{parallel && level(parallel)}
		{view.trails.size > 0 && <Trails {...props} />}
		{openGroups.map(level)}
		{handlers}
		{map.detached.length > 0 && <section className="wr-level">
			<strong>Parent context unavailable</strong>
			{map.detached.map(c => button(latest(c)))}
		</section>}
	</section>;
});

// An optional linear alternative uses the same index and occurrence keys.
export function Definition({ view, selected, choose }: Props) {
	const [open, setOpen] = useState(false);
	function branch(id: string) {
		return view.map.children.get(id)?.map(card => {
			const node = card.node!;
			const records = view.map.occurrences.get(node.id) ?? [];
			const state = records.at(-1) ?? card;
			return <li key={node.id}>
				<button type="button" className="wr-line" aria-pressed={selected === card} onClick={() => choose(card)}>
					<Symbol card={card} />
					{node.arm === "then" ? "Then · " : node.arm === "else" ? "Else · " : ""}
					{card.title}<Badge tone={state.tone} text={records.length > 1 ? records.length + " records" : state.text} />
				</button>
				{view.map.children.has(node.id) && <ol>{branch(node.id)}</ol>}
			</li>;
		});
	}
	return <details className="wr-tree" onToggle={event => setOpen(event.currentTarget.open)}><summary><Activity /> Workflow used for this run · {view.definitions.size} steps</summary>
		<p>{view.ended ? "Missing records don’t tell us whether a step ran." : "Conditional steps run only when their conditions are met."}</p>
		{open && <ol>{branch("")}</ol>}
	</details>;
}
