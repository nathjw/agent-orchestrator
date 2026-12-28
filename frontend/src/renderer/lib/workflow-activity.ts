import type { Card, Panel, Run, Step } from "./workflow-run";
import { prRepositoryFromUrl } from "./pr-repository";

// Android's minimum WebView predates Map.groupBy.
export function groupBy<T, K>(values: T[], key: (value: T) => K) {
	const groups = new Map<K, T[]>();
	for (const value of values) {
		const id = key(value);
		const group = groups.get(id);
		if (group) group.push(value);
		else groups.set(id, [value]);
	}
	return groups;
}

export function confirmed(step: Step) {
	return !!step.received && !step.failed && (!step.receipt || step.receipt === "accepted");
}

export function presentedFile(run: Run) {
	return run.steps?.some(step => step.name === "ao.present" && step.status === "settled" && !step.superseded && confirmed(step));
}

// An accepted merge request is distinct from a merged PR. Use the
// recorded outcome here even after a later revision replaces this attempt.
export function mergeResult(step: Step) {
	if (step.name !== "ao.merge") return;
	const merge = step.merge;
	if (merge?.confirmed) {
		if (merge.attribution === "workflow" && merge.response === "accepted")
			return { tone: "merged", text: "Merged automatically by this workflow." } as const;
		if (merge.attribution === "external") return { tone: "merged", text: "Merged outside this workflow." } as const;
		return { tone: "merged", text: "PR merged. Who requested the merge is unknown." } as const;
	}
	if (merge?.response === "in_progress") return { tone: "active", text: "Merge request in progress." } as const;
	if (merge?.response === "pending") return { tone: "waiting", text: "Merge request queued." } as const;
	if (merge?.response === "accepted") return { tone: "waiting", text: "Merge requested. Waiting for confirmation." } as const;
	if (merge?.response === "unsent" && step.superseded)
		return { tone: "skipped", text: "Merge request no longer needed." } as const;
	if (merge?.response === "unknown") return { tone: "unknown", text: "Checking whether the PR merged." } as const;
	switch (merge?.response ?? step.mergeOutcome) {
		case "unsent": return { tone: "blocked", text: "Merge not sent" } as const;
		case "refused": case "denied": return { tone: "blocked", text: "Merge refused" } as const;
		case "accepted": return { tone: "done", text: "Request accepted" } as const;
		default: return undefined;
	}
}

export function targetName(url: string, head?: string) {
	const number = url.match(/\/(?:pull|merge_requests)\/(\d+)/)?.[1];
	const repo = prRepositoryFromUrl(url);
	return (number && repo ? repo + "#" + number : "Pull request") + (head ? " · " + head.slice(0, 8) : "");
}

export function targets(step: Step) {
	const pins = new Map<string, string>();
	for (const subject of step.subjects ?? []) {
		if (subject.pr && (subject.head || !pins.has(subject.pr))) pins.set(subject.pr, subject.head ?? "");
	}
	for (const target of step.target?.split(", ") ?? []) {
		const [url, head] = target.trim().split(/\s+/);
		if (url && !pins.get(url)) pins.set(url, head === "unknown" || head === "removed" ? "" : head?.replace(/^closed\//, "") ?? "");
	}
	return pins;
}

type Entry = { id: string; revision: number; card?: Card; title: string; text: string; at?: number };
const outcomes: Record<string, string> = {
	requested: "Requested", accepted: "Response recorded", retry: "Retry scheduled",
	not_accepted: "Not accepted", emitted: "Update passed on", superseded: "Superseded", invalidated: "Invalidated",
	timeout: "Timed out", retired_unsent: "Retired before sending", cancelled: "Cancelled",
	success: "Run complete", rejected: "Rejected", insufficient: "Insufficient",
	exhausted: "Limit reached", stopped: "Stopped", blocked: "Blocked",
};

function result(card: Card) {
	const s = card.step!;
	const merge = mergeResult(s);
	if (merge) return merge.text;
	if (s.failed || s.receipt === "failed") return "Failed";
	if (s.decision) return "Operator chose “" + s.decision.choice + "”";
	if (!confirmed(s)) return card.text;
	if (s.name === "ao.sendFeedback") return "Sent to the lead";
	if (s.name === "ao.sendCI") return "The lead received the failing check";
	if (s.name === "ao.sendConflict") return "The lead received the conflict report";
	if (s.name === "ao.submitReview") return s.superseded || card.review?.comparison === "superseded"
		? "Publication confirmed · Superseded" : "Publication confirmed";
	if (s.report) return s.report.approved ? "Approved" : s.report.requiredChanges + " required change" + (s.report.requiredChanges === 1 ? "" : "s");
	if (s.name === "task.lead") return "Brief delivered";
	if (s.name === "ao.requestNativeReview") return "Native review requested";
	if (s.name === "ao.reserveReview") return "Review reserved";
	if (s.kind === "agent") return "Result received";
	return card.text;
}

function context(card: Card, assignment = true) {
	const s = card.step!;
	const pins = [...targets(s)].map(([url, head]) => targetName(url, s.reviewRound ? head : undefined));
	return [...pins, s.reviewRound && "Round " + s.reviewRound, assignment && card.conversation, s.location?.iterations?.length && "Iteration " + s.location.iterations.join(" › "),
		s.attempt > 1 && "Attempt " + s.attempt].filter(Boolean).join(" · ");
}

// Journal revisions are ordered even when receiver clocks disagree. Rebuild
// from the inspection on every read. Only command keys identify attempts.
export function journal(run: Run, steps: Card[], effects: Map<string, Card>, definitions: Map<string, Card>,
	panels: Map<string, Panel>, native: Card[], name: (raw: string) => string, record: (card: Card) => void) {
	const entries = new Map<string, Entry>();
	const observations = new Set<string>();
	const represented = new Set<Card>();
	const dispatched = new Set<string>();
	const watches = groupBy([...definitions.values()].filter(c => c.kind === "event"), c => c.node?.name);
	const batches = groupBy(native, c => c.requestId);
	// A wait or split can recur inside a single handler invocation.
	const locationKey = (loc: Step["location"]) => JSON.stringify([loc?.node, loc?.occurrence, loc?.iterations]);
	const settlements = new Map<string, Card>();
	const joins = groupBy([...panels.values()], p => locationKey(p.join.group?.location));
	for (const card of steps) {
		const key = card.step?.location?.occurrence ?? card.step?.occurrence;
		if (key) dispatched.add(key);
	}
	const events = [...(run.events ?? [])].sort((a, b) => a.revision - b.revision);
	for (const event of events) {
		const { revision, recorded: at } = event;
		for (const obs of event.observations ?? []) {
			const id = JSON.stringify([obs.event, obs.key, obs.state, obs.evidence, obs.pr, obs.head, obs.base]);
			if (observations.has(id) || obs.state === "blocked") continue;
			observations.add(id);
			const candidates = watches.get(obs.event);
			const node = candidates?.length === 1 ? candidates[0].node : undefined;
			const title = obs.event === "ao.ciFailure" ? "Checks failed" : name(obs.event);
			const text = obs.state === "ready" ? "Observed" : obs.state === "failed" ? "Failed" : "Unconfirmed";
			const card: Card = { id: "observation:" + id, title, text, node, kind: "event", revision, at,
				location: { node: node?.id, handler: node?.id, occurrence: obs.key, event: obs.event },
				tone: obs.state === "ready" ? "done" : obs.state === "failed" ? "failed" : "unknown",
				pin: obs.pr ? [obs.pr, obs.head ?? ""] : undefined };
			// Dispatch folds the observation into Activity's command row, but
			// the original observation remains selectable on the map.
			record(card);
			if (obs.state === "ready" && dispatched.has(obs.key)) continue;
			entries.set(id, { id, revision, card, title: obs.event === "ao.ciFailure" && obs.state === "ready" ? "Checks failed" : title,
				text: [text, obs.pr && targetName(obs.pr)].filter(Boolean).join(" · "), at });
		}
		for (const [i, change] of (event.changes ?? []).entries()) {
			const effect = effects.get(change.key ?? "");
			const loc = change.location;
			const node = definitions.get(loc?.node ?? "");
			if (change.kind === "wait_superseded") {
				const key = locationKey(loc);
				const previous = settlements.get(key);
				if (previous) {
					previous.tone = "skipped";
					previous.text = "Superseded";
					settlements.delete(key);
				}
			}
			let transition: Card | undefined;
			if (change.exit) {
				const exit = change.exit;
				const card: Card = { id: JSON.stringify(["ending", revision, i]), node: node?.node, kind: "end",
					location: exit.location, exit, revision, at, tone: "skipped",
					title: (exit.location.handler ? "Handler stopped" : "Run ended") + " · " + outcomes[exit.outcome], text: "Ended here" };
				record(card);
				entries.set(card.id, { id: card.id, revision, at, card, title: card.title, text: exit.location.handler ? "This occurrence stopped" : "Workflow outcome" });
				continue;
			}
			if (!effect && node && ["settled", "emitted"].includes(change.kind) && !["action", "agent", "human", "parallel"].includes(node.kind)) {
				transition = { ...node, id: JSON.stringify(["transition", revision, i]), location: loc, revision, at,
					tone: node.kind === "if" ? "unknown" : "done",
					text: node.kind === "if" ? "Evaluated" : change.kind === "emitted" ? "Passed on" : "Recorded" };
				if (change.kind === "settled") settlements.set(locationKey(loc), transition);
				record(transition);
			}
			if (effect && change.kind === "requested") {
				effect.started = at;
				if (effect.step?.name === "ao.requestNativeReview" && effect.step.received) {
					const batch = batches.get(effect.id) ?? [];
					if (!targets(effect.step).size || batch.length) {
						represented.add(effect);
						for (const card of batch) {
							const r = card.review!;
							const id = card.id;
							const verdict = ["complete", "delivered"].includes(r.status) ?
								r.verdict === "approved" ? "Approved" : r.verdict === "changes_requested" ? "Changes requested" : "No verdict" : card.text;
							entries.set(id, { id, revision, at: r.created, card, title: "Native review · " + verdict,
								text: "Started on " + targetName(r.pr) });
						}
						continue;
					}
				}
				const group = panels.get(effect.step?.location?.group ?? "");
				if (group && effect.step?.attempt === 1) {
					const id = revision + group.split.id;
					entries.set(id, { id, revision, at, card: group.split, title: group.split.title,
						text: ["Branches requested", context(effect, false)].filter(Boolean).join(" · ") });
					if (!effect.conversation && !effect.step.received && !effect.step.failed && effect.tone === "active") represented.add(effect);
					continue;
				}
			}
			if (effect?.step?.name === "ao.requestNativeReview" && represented.has(effect) &&
				effect.step.received && change.kind === "accepted" && (!targets(effect.step).size || batches.has(effect.id))) continue;
			const groups = node?.kind === "parallel" ? joins.get(locationKey(loc)) : undefined;
			const panel = groups?.length === 1 ? groups[0] : undefined;
			const joined = change.kind === "settled" && panel?.join.group?.joined;
			const text = joined ? "Results combined" : outcomes[change.kind];
			if (!text || (!effect && change.kind === "superseded" && !node)) continue;
			const card = effect ?? panel?.join ?? transition ?? node;
			// Receiver failures can end in a keyless block. Keep the failed
			// attempt inspectable even when only its request has an effect key.
			if (effect && !(change.kind === "requested" && (effect.step?.failed || effect.step?.receipt === "failed")))
				represented.add(effect);
			const id = revision + ":" + i;
			const retiredMerge = effect?.step?.merge && ["superseded", "invalidated", "retired_unsent"].includes(change.kind);
			const outcome = effect && (change.kind === "accepted" || retiredMerge) ? result(effect) :
				effect?.step?.kind === "human" && change.kind === "requested" ? "Decision requested" : text;
			entries.set(id, { id, revision, card, title: card?.title ?? "Workflow",
				text: [outcome, effect && context(effect, change.kind !== "requested")].filter(Boolean).join(" · "), at });
		}
	}
	// Commands can outlive the journal window. An uncertain receipt also
	// has no corresponding reducer response.
	for (const card of steps) {
		const step = card.step!;
		if (represented.has(card) && !["checking", "inspection"].includes(step.status)) continue;
		const id = "attempt:" + card.id;
		entries.set(id, { id, card, revision: step.revision, at: step.receivedAt,
			title: step.status === "delivered" ? name(step.name) + " · Queue delivery" : card.title,
			text: [result(card), context(card)].filter(Boolean).join(" · ") });
	}
	return [...entries.values()].sort((a, b) => a.revision - b.revision);
}
