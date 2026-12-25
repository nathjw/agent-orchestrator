import { confirmed, targets } from "./workflow-activity";
import type { Card, Panel, Run } from "./workflow-run";

export function locationOf(card?: Card) {
	return card?.location ?? card?.step?.location ?? card?.group?.location;
}

export function occurrenceOf(card?: Card) {
	return locationOf(card)?.occurrence ?? card?.step?.occurrence;
}

export type MapScope = { occurrence?: string; iterations?: number[] };

export function scopeOf(card?: Card, fallback?: MapScope): MapScope {
	return {
		occurrence: occurrenceOf(card) ?? fallback?.occurrence,
		iterations: locationOf(card)?.iterations ?? fallback?.iterations,
	};
}

// A possible step has no location. Keep only the context of the watch
// and repeats shared with the previously inspected path.
export function definitionScope(from: Card[], to: Card[], scope: MapScope): MapScope {
	const watch = to.findLast(c => c.node?.kind === "watch");
	let depth = 0;
	for (const [index, parent] of to.entries()) {
		if (from[index] !== parent) break;
		if (parent.kind === "repeat") depth++;
	}
	return {
		occurrence: watch && from.includes(watch) ? scope.occurrence : undefined,
		iterations: scope.iterations?.slice(0, depth),
	};
}

export function revisionOf(card: Card) {
	return card.revision ?? card.step?.revision ?? 0;
}

function append<K, V>(index: Map<K, V[]>, key: K, value: V) {
	const items = index.get(key);
	if (items) items.push(value);
	else index.set(key, [value]);
}

// Only use the immutable parent relation. Treat disconnected components as
// separate roots, never as continuations of the main sequence.
export function indexMap(definitions: Map<string, Card>, records: Card[], panels: Map<string, Panel>, waiting: Card[]) {
	const children = new Map<string, Card[]>();
	const paths = new Map<string, Card[]>();
	const occurrences = new Map<string, Card[]>();
	const descendants = new Map<string, Card[]>();
	const detached: Card[] = [];
	for (const card of definitions.values()) {
		const node = card.node!;
		const path = [card];
		let parent = node.parent;
		while (parent) {
			const ancestor = definitions.get(parent);
			if (!ancestor || path.includes(ancestor)) break;
			path.unshift(ancestor);
			parent = ancestor.node!.parent;
		}
		paths.set(node.id, parent ? [card] : path);
		if (parent || (!node.parent && !["main", "watch"].includes(node.arm))) detached.push(card);
		else append(children, node.parent ?? "", card);
	}
	for (const panel of panels.values()) records.push(panel.split);
	records.sort((a, b) => revisionOf(a) - revisionOf(b));
	// Live waits describe the current inspection, even when the last
	// settlement at the same location is still in the journal.
	records.push(...waiting);
	for (const card of records) {
		if (!card.node) continue;
		append(occurrences, card.node.id, card);
		for (const parent of paths.get(card.node.id) ?? []) append(descendants, parent.node!.id, card);
	}
	return { children, paths, occurrences, descendants, detached };
}

type Observation = { card: Card; revision: number; head: string; title: string; detail: string };

// These are independent observations ordered by the journal. A review's
// creation clock and a feedback request do not date publication or delivery.
export function recordedPaths(run: Run, steps: Card[], native: Card[], panels: Map<string, Panel>, transitions: Card[]) {
	const trails = new Map<string, Observation[]>();
	const accepted = new Map<string, number>();
	for (const event of run.events ?? []) {
		for (const change of event.changes ?? []) {
			if (change.key && change.kind === "accepted") accepted.set(change.key, event.revision);
		}
	}
	for (const card of transitions) {
		if (card.pin && card.tone !== "unknown") {
			const [url, head] = card.pin;
			append(trails, url, { card, revision: revisionOf(card), head, title: card.title, detail: card.text });
		}
	}
	for (const card of [...native, ...Array.from(panels.values(), p => p.split)]) {
		const r = card.review;
		if (!r?.pr || !r.head || !revisionOf(card)) continue;
		const verdict = ["complete", "delivered"].includes(r.status) ?
			r.verdict === "changes_requested" ? "Changes requested" : r.verdict === "approved" ? "Approved" : card.text : card.text;
		append(trails, r.pr, { card, revision: revisionOf(card), head: r.head, title: "Review",
			detail: r.comparison === "superseded" ? verdict + " · Earlier version of this PR" : verdict });
	}
	for (const card of steps) {
		const step = card.step!;
		if (!["ao.sendFeedback", "ao.submitReview", "ao.sendCI", "ao.sendConflict", "ao.merge"].includes(step.name)) continue;
		const delivery = confirmed(step);
		const revision = delivery ? accepted.get(step.effectKey ?? "") : undefined;
		for (const [url, head] of targets(step)) {
			if (!head) continue;
			const title = step.name === "ao.sendFeedback" ? delivery ? "Feedback delivered to lead" : "Feedback request" :
				step.name === "ao.submitReview" ? delivery ? "Review published" : "Publication request" : card.title;
			append(trails, url, { card, revision: revision ?? step.revision, head, title,
				detail: delivery && ["ao.sendFeedback", "ao.submitReview"].includes(step.name) ?
					revision ? "Confirmed" : "Receipt available · request order" : card.text });
		}
	}
	for (const trail of trails.values()) {
		trail.sort((a, b) => a.revision - b.revision);
		let round = 0;
		for (const item of trail) {
			if (item.title === "Review" && !run.truncated) item.title += " " + ++round;
		}
	}
	return trails;
}
