import type { Card, Panel, Run, Step } from "./workflow-run";
import { prRepositoryFromUrl } from "./pr-display";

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
	not_accepted: "Not accepted", emitted: "Signal emitted", superseded: "Superseded", invalidated: "Invalidated",
	timeout: "Timed out", retired_unsent: "Retired before sending", cancelled: "Cancelled",
	success: "Run complete", rejected: "Rejected", insufficient: "Insufficient evidence",
	exhausted: "Revision limit reached", stopped: "Stopped", blocked: "Blocked",
};

function result(card: Card) {
	const s = card.step!;
	if (s.failed || s.receipt === "failed") return "Failed";
	if (s.decision) return "Operator chose “" + s.decision.choice + "”";
	if (!s.received) return card.text;
	if (s.name === "ao.sendFeedback") return "Sent to the lead";
	if (s.name === "ao.submitReview") return "Publication confirmed";
	if (s.report) return s.report.approved ? "Approved" : s.report.requiredChanges + " required change" + (s.report.requiredChanges === 1 ? "" : "s");
	if (s.name === "task.lead") return "Brief delivered";
	if (s.name === "ao.requestNativeReview") return "Native review requested";
	if (s.name === "ao.reserveReview") return "Review reserved";
	if (s.kind === "agent") return "Result received";
	return card.text;
}

function context(card: Card) {
	const s = card.step!;
	const pins = [...targets(s)].map(([url, head]) => targetName(url, head));
	return [...pins, s.location?.iterations?.length && "Iteration " + s.location.iterations.join(" › "),
		s.attempt > 1 && "Attempt " + s.attempt].filter(Boolean).join(" · ");
}

// Journal revisions are ordered even when receiver clocks disagree. Rebuild
// from the inspection on every read. Only command keys identify attempts.
export function journal(run: Run, steps: Card[], effects: Map<string, Card>, definitions: Map<string, Card>,
	panels: Map<string, Panel>, native: Card[], name: (raw: string) => string) {
	const entries = new Map<string, Entry>();
	const observations = new Set<string>();
	const represented = new Set<Card>();
	const events = [...(run.events ?? [])].sort((a, b) => a.revision - b.revision);
	for (const event of events) {
		const { revision, recorded: at } = event;
		for (const obs of event.observations ?? []) {
			const id = JSON.stringify([obs.event, obs.key, obs.state, obs.evidence, obs.pr, obs.head, obs.base]);
			if (observations.has(id) || obs.state === "blocked") continue;
			observations.add(id);
			const card = steps.find(c => c.step!.occurrence === obs.key);
			if (card && obs.state === "ready") continue;
			entries.set(id, { id, revision, card, title: name(obs.event),
				text: [obs.state === "ready" ? "Observed" : obs.state === "failed" ? "Failed" : "Unconfirmed",
					obs.pr && targetName(obs.pr, obs.head)].filter(Boolean).join(" · "), at });
		}
		for (const [i, change] of (event.changes ?? []).entries()) {
			const effect = effects.get(change.key ?? "");
			const loc = change.location;
			const node = definitions.get(loc?.node ?? "");
			if (!effect && change.kind === "settled" && node && !["action", "agent", "human"].includes(node.kind))
				Object.assign(node, { tone: "done", text: "Recorded", at });
			if (effect && change.kind === "requested") {
				effect.started = at;
				if (effect.step?.name === "ao.requestNativeReview" && effect.step.received) {
					const batch = native.filter(c => c.requestId === effect.id);
					if (!targets(effect.step).size || batch.length) {
						represented.add(effect);
						for (const card of batch) {
							const r = card.review!;
							const id = card.id;
							const verdict = ["complete", "delivered"].includes(r.status) ?
								r.verdict === "approved" ? "Approved" : r.verdict === "changes_requested" ? "Changes requested" : "No verdict" : card.text;
							entries.set(id, { id, revision, at: r.created, card, title: "Native review · " + verdict,
								text: "Started on " + targetName(r.pr, r.head) });
						}
						continue;
					}
				}
				const group = panels.get(effect.step?.location?.group ?? "");
				if (group && effect.step?.attempt === 1) {
					const id = revision + group.split.id;
					entries.set(id, { id, revision, at, card: group.split, title: group.split.title,
						text: ["Branches requested", context(effect)].filter(Boolean).join(" · ") });
					if (!effect.step.received && !effect.step.failed && effect.tone === "active") represented.add(effect);
					continue;
				}
			}
			if (effect?.step?.name === "ao.requestNativeReview" && represented.has(effect) &&
				effect.step.received && change.kind === "accepted" && (!targets(effect.step).size || native.some(c => c.requestId === effect.id))) continue;
			const panel = node?.kind === "parallel" && loc?.occurrence ?
				[...panels.values()].find(p => p.join.node === node.node && p.join.group?.location?.occurrence === loc.occurrence) : undefined;
			const joined = change.kind === "settled" && panel?.join.group?.joined;
			const text = joined ? "Results combined" : outcomes[change.kind];
			if (!text || (!effect && change.kind === "superseded" && !node)) continue;
			const card = effect ?? panel?.join ?? node;
			// Receiver failures can end in a keyless block. Keep the failed
			// attempt inspectable even when only its request has an effect key.
			if (effect && !(change.kind === "requested" && (effect.step?.failed || effect.step?.receipt === "failed")))
				represented.add(effect);
			const id = revision + ":" + i;
			const outcome = effect && change.kind === "accepted" ? result(effect) :
				effect?.step?.kind === "human" && change.kind === "requested" ? "Decision requested" : text;
			entries.set(id, { id, revision, card, title: card?.title ?? "Workflow",
				text: [outcome, effect && context(effect)].filter(Boolean).join(" · "), at });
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
