import type { components } from "../../api/schema";
import { workflowName } from "./workflow-definitions";
import { label, type Edge, type Kind } from "./workflow-graph";

type Schema = components["schemas"];
export type Run = Schema["WorkflowInspection"];
export type Step = Schema["WorkflowStepView"];
export type Node = Schema["WorkflowRunNode"];
export type Group = Schema["WorkflowRunGroup"];
export type Review = Schema["WorkflowRecordedReview"];
export type Tone = "done" | "active" | "possible" | "skipped" | "unknown" | "failed" | "waiting" | "blocked" | "attention" | "merged";
export type Status = { tone: Tone; text: string };
export type Card = Status & {
	id: string;
	title: string;
	kind: Kind;
	node?: Node;
	step?: Step;
	group?: Group;
	review?: Review;
	requestId?: string;
	at?: number;
	started?: number;
	note?: string;
};
export type Panel = { split: Card; branches: Card[]; join: Card; after?: Card; before?: Card };
export type Activity = { id: string; card?: Card; title: string; text: string; at?: number };

const names: Record<string, string> = {
	"task.lead": "Lead assignment", "ao.requestNativeReview": "Native review",
	"ao.reserveReview": "Reserve review", "ao.submitReview": "Publish review",
	"ao.present": "Present for Planning acceptance", "ao.merge": "Merge request",
	"ao.requestCompletion": "Request completion", "ao.sendCI": "Send CI failure",
	"ao.sendConflict": "Send conflict", "ao.sendFeedback": "Feedback to lead",
	"ao.notifySupervisor": "Notify supervisor", "ao.taskCompleted": "Task completion",
	"ao.planAccepted": "Planning acceptance", "ao.prOpened": "PR opened",
	"ao.readyForHuman": "Ready for handoff", "ao.allMerged": "All PRs merged",
	"ao.reviewBatch": "Native review batch", "ao.reviewTarget": "Review target",
	"ao.mergeEligible": "Merge eligibility", "ao.completionCandidate": "Completion check",
};

export function plain(value?: string) {
	return value && !/(?:\$\/|[\\/]|[\da-f]{16,}|[{}]|\bao\.\w|\b\w+_\w+\b)/i.test(value) ? value : undefined;
}
function name(value: string) {
	return names[value] ?? plain(label(value.replaceAll(".", " "))) ?? "Workflow step";
}
export function version(ref?: string) {
	if (!ref) return "Workflow";
	const number = ref.match(/@(\d+)$/)?.[1];
	return (plain(workflowName(ref)) ?? "Workflow") + (number ? " v" + number : "");
}
export function nodeTitle(node: Node) {
	switch (node.kind) {
		case "action": return name(node.name ?? "action");
		case "watch": return "On " + name(node.name ?? "event");
		case "wait": return name(node.name ?? "event");
		case "call": return version(node.name);
		case "if": return "Condition";
		case "repeat": return "Repeat up to " + node.limit + " times";
		case "end": return node.name ? "End · " + name(node.name) : "Return";
		case "emit": return "Signal · " + name(node.name ?? "result");
		case "agent": if (node.name === "task.lead") return names[node.name]; break;
	}
	return name(node.binding || node.name || node.kind);
}

export const status = (tone: Tone, text: string): Status => ({ tone, text });
const unknown = status("unknown", "Unknown");
const earlier = status("skipped", "Superseded");
const possible = status("possible", "Possible");
export function checks(value?: string): Status {
	switch (value) {
		case "passed": case "passing": return status("done", "Passed");
		case "failed": case "failing": return status("failed", "Failed");
		case "pending": case "in_progress": return status("active", "In progress");
		case "queued": return status("waiting", "Queued");
		case "skipped": return status("skipped", "Skipped");
		case "cancelled": return status("skipped", "Cancelled");
		default: return unknown;
	}
}
export function reviewStatus(review: Review): Status {
	if (review.comparison === "superseded") return earlier;
	if (review.comparison !== "matching") return status("unknown", "Revision unverified");
	if (review.status === "running") return status("active", "Reviewing");
	if (review.status === "failed") return status("failed", "Failed");
	if (review.status === "cancelled") return status("skipped", "Cancelled");
	if (["complete", "delivered"].includes(review.status)) {
		if (review.verdict === "approved") return status("done", "Approved");
		if (review.verdict === "changes_requested") return status("attention", "Changes requested");
	}
	return unknown;
}
export function control(run: Run, step: Step) {
	if (!step.key || !step.evidence || run.currentEpoch === false) return;
	// Older inspectors predate explicit controls. Never infer permission from
	// a status when the host speaks the pinned inspection contract.
	const legacy = run.graphAvailable === undefined;
	if (step.status === "inspection" && (legacy || step.control === "recheck")) return "recheck";
	if (step.status === "gate" && (legacy || step.control === "decide") && step.choices?.length &&
		!step.superseded && !run.outcome && run.active !== false && run.graphAvailable !== false) return "decide";
	return undefined;
}
function stepStatus(run: Run, step: Step, review?: Review): Status {
	const action = control(run, step);
	if (action) return status("attention", action === "decide" ? "Decision needed" : "Inspect receipt");
	if (step.status === "checking") return status("waiting", "Checking receipt");
	if (step.status === "inspection" || step.receipt === "unknown") return status("unknown", "Receipt unknown");
	if (step.name === "ao.merge" && step.mergeOutcome === "unsent") return status("blocked", "Merge not sent");
	if (step.name === "ao.merge" && ["refused", "denied"].includes(step.mergeOutcome ?? "")) return status("blocked", "Merge refused");
	if (step.received && step.name === "ao.merge" && step.mergeOutcome === "accepted")
		return status("done", "Request accepted");
	if (step.received && step.name === "ao.requestCompletion") return status("done", "Requested");
	if (step.status === "delivered") return status("done", "Delivered to queue");
	if (step.superseded || ["superseded", "retired"].includes(step.status) ||
		step.subjects?.some(s => s.superseded && s.pr) || review?.comparison === "superseded") return earlier;
	if (step.failed || step.receipt === "failed") return status("failed", "Failed");
	if (step.receipt === "unapplied") return status("unknown", "Result not applied");
	if (step.status === "stale") return status("blocked", "Evidence changed");
	if (step.status === "missing evidence") return status("blocked", "Evidence missing");
	if (step.status === "gate" || step.status === "blocked") return status("blocked", "Blocked");
	if (step.reviewPass && review?.comparison !== "matching") return status("unknown", "Revision unverified");
	if (step.received) {
		if (step.report) return step.report.approved ? status("done", "Approved") :
			status("attention", changes(step.report.requiredChanges));
		if (step.decision) return status(step.decision.choice === "revise" ? "attention" : "done", label(step.decision.choice));
		if (step.name === "ao.sendFeedback") return status("attention", "Sent to lead");
		if (step.name === "ao.merge") return status("done", "Request confirmed");
		if (step.name === "ao.requestNativeReview") return status("done", "Requested");
		return status("done", "Complete");
	}
	if (["skipped", "cancelled"].includes(step.status)) return status("skipped", label(step.status));
	if (run.outcome || run.active === false) return unknown;
	if (step.status === "finished" || step.status === "settled") return status("unknown", "Result unconfirmed");
	if (step.status === "pending" || step.status === "queued") return status("waiting", "Queued");
	if (["running", "claimed", "dispatching"].includes(step.status))
		return status("active", step.reviewPass && step.location?.branch ? "Reviewing" : "In progress");
	return unknown;
}
function changes(n: number) {
	return n + " required change" + (n === 1 ? "" : "s");
}
function legacyGroup(id: string, steps: Step[]): Group {
	const latest = new Map(steps.map(s => [s.location?.branch, s]));
	const location = steps[0].location!;
	const members = location.members ?? [];
	const completed = members.filter(m => latest.get(m)?.received);
	const outstanding = members.filter(m => !completed.includes(m));
	const superseded = outstanding.length > 0 && outstanding.every(m => ["retired", "superseded"].includes(latest.get(m)?.status ?? ""));
	return { id, location, members, completed, outstanding: superseded ? [] : outstanding, superseded, joined: false };
}

const transitions: Record<string, string> = {
	requested: "Requested", accepted: "Response accepted", settled: "Finished", retry: "Retry",
	not_accepted: "Not accepted", reused: "Reused", emitted: "Sent", handled: "Handled",
	wait_superseded: "Wait superseded", superseded: "Superseded", invalidated: "Invalidated",
	timeout: "Timed out", drained: "Finished waiting", retired_unsent: "Retired before sending",
	cancelled: "Cancelled", offer_rechecked: "Delivery rechecked", success: "Run complete",
	rejected: "Rejected", insufficient: "Insufficient evidence", exhausted: "Revision limit reached",
	stopped: "Stopped", blocked: "Blocked",
};

// A node can occur many times. An effect is one attempt, a group is one
// split, and an observation is neither. Never decode a journal path.
export function projectRun(run: Run) {
	const graph = run.graphAvailable ? run.topology : undefined;
	const nodes = new Map(graph?.nodes.map(node => [node.id, node]));
	const cards = new Map<string, Card>();
	const add = (card: Card) => { cards.set(card.id, card); return card; };
	const definitions = new Map<string, Card>();
	const edges: Edge[] = [];
	const lanes = new Map<string, string>();
	for (const node of nodes.values()) {
		const lane = JSON.stringify([node.parent, node.arm]);
		const previous = lanes.get(lane);
		if (node.arm === "branch" && node.parent) {
			edges.push({ from: node.parent, to: node.id, meaning: "split" });
		} else if (node.arm !== "watch" && previous && nodes.get(previous)?.kind !== "end") {
			edges.push({ from: previous, to: node.id, meaning: "next" });
		}
		lanes.set(lane, node.id);
		definitions.set(node.id, add({ id: "node:" + node.id, node, title: nodeTitle(node),
			kind: node.kind === "watch" ? "event" : node.kind, ...possible }));
	}
	const effects = new Map<string, Card>();
	const groups = new Map(run.groups?.map(g => [g.id, g]));
	const byGroup = new Map<string, Card[]>();
	const reviews = new Map(run.reviews?.map(r => [r.id, r]));
	const steps = run.steps.map(step => {
		const loc = step.location;
		const node = nodes.get(loc?.node ?? "");
		const review = reviews.get(step.reviewPass ?? "");
		const id = "step:" + (step.effectKey || JSON.stringify([step.path, step.attempt, step.revision]));
		const title = step.status === "delivered" ? "Queue delivery" : loc?.branch ? name(loc.branch) : step.kind === "human" ? plain(step.name) ?? "Decision" :
			node ? nodeTitle(node) : name(step.name);
		const card = add({ id, node, step, title, review, kind: definitions.get(node?.id ?? "")?.kind ?? "unknown",
			at: step.receivedAt, ...stepStatus(run, step, review) });
		if (step.effectKey) effects.set(step.effectKey, card);
		if (loc?.group) {
			if (!byGroup.has(loc.group)) byGroup.set(loc.group, []);
			byGroup.get(loc.group)!.push(card);
		}
		return card;
	});
	for (const [id, members] of byGroup) {
		if (!groups.has(id) && members[0].step?.location?.members?.length) groups.set(id, legacyGroup(id, members.map(c => c.step!)));
	}
	const panels = new Map<string, Panel>();
	for (const group of groups.values()) {
		const members = byGroup.get(group.id) ?? [];
		const pass = members.find(c => c.step?.reviewPass)?.step?.reviewPass ??
			(group.location?.occurrence ? steps.find(c => c.step?.occurrence === group.location.occurrence && c.step?.reviewPass)?.step?.reviewPass : undefined);
		const review = reviews.get(pass ?? "");
		const node = nodes.get(group.location?.node ?? "");
		const count = group.completed?.length ?? 0;
		const left = group.outstanding?.length ?? 0;
		const stale = group.superseded || review?.comparison === "superseded";
		const state = stale ? earlier : group.joined ? status("done", "Joined") :
			left && run.active !== false && !run.outcome ? status("waiting", "Waiting for " + left) : unknown;
		const split = add({ id: "split:" + group.id, kind: "parallel", node, group, review,
			title: pass ? "Review panel" : node ? nodeTitle(node) : "Parallel work",
			tone: state.tone, text: count + " of " + group.members.length + " done" });
		const join = add({ ...split, id: "join:" + group.id, title: pass ? "Combine feedback" : "Join results", ...state });
		const branches = group.members.map(m => {
			const card = members.findLast(c => c.step?.location?.branch === m);
			if (card) {
				card.group = group;
				if (stale && !control(run, card.step!)) Object.assign(card, earlier);
				return card;
			}
			const result = group.completed?.includes(m) ? status("done", "Received") :
				group.outstanding?.includes(m) ? status("waiting", "Waiting") : unknown;
			return add({ id: JSON.stringify([group.id, m]), title: name(m), kind: "agent", group, ...(stale ? earlier : result) });
		});
		const before = pass ? steps.find(c => c.step?.reviewPass === pass && c.step.name === "ao.reserveReview") : undefined;
		const after = pass ? steps.find(c => c.step?.reviewPass === pass && c.step.name === "ao.submitReview") : undefined;
		panels.set(group.id, { split, branches, join, before, after });
	}
	const waiting: Card[] = [];
	for (const [i, wait] of (run.waitDetails ?? []).entries()) {
		const node = nodes.get(wait.location?.node ?? "");
		if (!node || run.outcome || node.kind !== "wait") continue;
		const tone = wait.state === "failed" || wait.state === "blocked" || wait.state === "unknown" ? wait.state : "waiting";
		waiting.push(add({ id: JSON.stringify(["wait", node.id, wait.key || i]), kind: "wait", node,
			title: nodeTitle(node), ...status(tone, label(tone)) }));
	}
	const native: Card[] = [];
	for (const review of reviews.values()) {
		const request = steps.find(c => c.step?.reviewBatch === review.batch && review.head && review.pr &&
			(c.step.subjects?.some(s => s.pr === review.pr && s.head === review.head) ||
				c.step.target?.split(", ").includes(review.pr + " " + review.head)));
		if (!request) continue;
		native.push(add({ id: "review:" + review.id, kind: "agent", review, node: request.node, requestId: request.id,
			title: "Native review", at: review.created, ...reviewStatus(review) }));
	}
	const activity: Activity[] = [];
	for (const event of run.events ?? []) {
		for (const [i, obs] of (event.observations ?? []).entries()) {
			const pr = run.pullRequests?.find(p => p.url === obs.pr);
			activity.push({ id: event.revision + ":obs:" + i, title: name(obs.event),
				text: (pr ? "#" + pr.number + " · " : "") + (obs.state === "ready" ? "Observed" : label(obs.state)), at: event.recorded });
		}
		for (const [i, change] of (event.changes ?? []).entries()) {
			const effect = effects.get(change.key ?? "");
			const card = effect ?? definitions.get(change.location?.node ?? "");
			if (effect && change.kind === "requested") effect.started = event.recorded;
			// A keyless settlement identifies a node, not a command in the
			// selected pass. Command status comes from its attempt above.
			if (card && !effect && change.kind === "settled" && !["action", "agent", "human"].includes(card.kind)) {
				Object.assign(card, status("done", "Recorded"), { at: event.recorded });
			}
			activity.push({ id: event.revision + ":change:" + i, card, title: card?.title ?? "Run",
				text: change.kind === "accepted" && card?.step?.received && card.step.report && card.tone !== "skipped" ?
					card.text : transitions[change.kind] ?? "Updated", at: event.recorded });
		}
	}
	const actions = steps.filter(c => control(run, c.step!)).sort((a, b) =>
		Number(b.step?.status === "gate") - Number(a.step?.status === "gate"));
	const live = steps.filter(c => c.tone === "active" || c.tone === "waiting");
	const activePanels = [...panels.values()].filter(p => p.join.tone === "waiting");
	const runningReviews = native.filter(c => c.tone === "active");
	const blocked = steps.filter(c => c.tone === "blocked" || c.tone === "failed");
	const feedback = steps.findLast(c => c.step?.name === "ao.sendFeedback" && c.step.received && c.tone === "attention");
	const headline = describeRun(run, actions, live, activePanels, runningReviews, feedback);
	const outcome = run.outcome ? add({ id: "outcome", title: "Run outcome", kind: "end", tone: headline.tone,
		text: run.outcome === "success" ? "Settled" : headline.title, note: headline.reason }) : undefined;
	const current = actions[0] ?? outcome ?? (headline.tone === "blocked" ? blocked.at(-1) : undefined) ??
		live[0] ?? runningReviews[0] ?? activePanels[0]?.join ?? feedback ?? waiting[0] ?? native[0] ?? steps.at(-1);
	const concurrent = [...live, ...runningReviews, ...activePanels.filter(p =>
		!live.some(c => c.group === p.split.group)).map(p => p.join)];
	return { cards, definitions, edges, outcome, steps, panels, waiting, native, activity, current, actions, headline, concurrent };
}

export type RunView = ReturnType<typeof projectRun>;

function describeRun(run: Run, actions: Card[], live: Card[], panels: Panel[], native: Card[], feedback?: Card) {
	const summary = (tone: Tone, title: string, reason: string) => ({ tone, title, reason });
	if (actions.length) return actions.some(c => c.step?.status === "gate") ?
		summary("attention", "Waiting for your decision", "Read the evidence and choose how to continue.") :
		summary("attention", "A receipt needs checking", "Inspect the original request before rechecking.");
	if (run.outcome === "success") return summary("done", "Run complete", "The workflow has settled.");
	if (run.outcome === "stopped") return summary("skipped", "Run stopped", "Earlier work and receipts remain available.");
	if (run.outcome === "exhausted") return summary("blocked", "Revision limit reached", "Review the last draft before starting a new task.");
	if (run.outcome === "rejected") return summary("blocked", "Decision rejected", "Review the decision notes before starting new work.");
	if (run.outcome) return summary("failed", "Run ended", "Check the last recorded steps for the outcome.");
	if (run.active === false || run.currentEpoch === false) return summary("skipped", "Run history", "This run is no longer active.");
	if (run.hold) return summary("blocked", "Run on hold", "Check the task before resuming.");
	if (run.blockers?.length || run.problems?.length || run.steps.some(s => ["missing evidence", "blocked", "stale"].includes(s.status))) return summary("blocked", "Run blocked", "Check the affected step and its evidence in Diagnostics.");
	const prs = run.pullRequests ?? [];
	if (panels.length > 1 || native.length > 1 || (panels.length && native.length) || prs.length > 1 && (live.length || native.length || panels.length))
		return summary("active", "Work is in progress", "Follow each branch and pull request below for its latest result.");
	const panel = panels[0];
	if (panel) {
		if (panel.split.title === "Review panel" && panel.split.review?.comparison !== "matching")
			return summary("unknown", "Review revision unverified", "Check the recorded pull request before relying on the reports.");
		const outstanding = panel.branches.filter(c => c.tone === "active");
		const one = panel.branches.includes(live[0]) && outstanding.length === 1 && panel.split.group?.outstanding?.length === 1 && live.length === 1;
		return summary("active", one && panel.split.review?.comparison === "matching" ? outstanding[0].title + " is reviewing the pull request" :
			"Waiting for parallel results", panel.split.text + ". All results are needed before they can be combined.");
	}
	if (live.length > 1) return summary("active", "Several steps are in progress", "Follow each step below for its latest result.");
	if (live.length) {
		const card = live[0];
		const n = card.step?.report?.requiredChanges;
		if (card.step?.status === "checking") return summary("waiting", "Checking the receipt", "The operation stays blocked until the receiver confirms its status.");
		if (n) return summary("attention", changes(n) + " in review", "Publication is pending. Feedback has not been confirmed.");
		return summary(card.tone, card.title + " · " + card.text, "Waiting for a confirmed result.");
	}
	if (native.length) return summary("active", "Native review is running", "Waiting for a verdict on this revision.");
	if (feedback) {
		const report = run.steps.findLast(s => s.name === "ao.submitReview" && s.received && !s.superseded &&
			s.report?.requiredChanges && s.subjects?.some(t => t.pr && t.head && !t.superseded &&
				feedback.step?.subjects?.some(f => f.pr === t.pr && f.head === t.head)));
		return summary("attention", "Feedback sent to the lead", report?.report ?
			changes(report.report.requiredChanges) + " in the published review." : "Check the lead’s conversation for the response.");
	}
	// Milestones retain emitted names even if the queue withdraws the offer.
	const deliveredOrReady = run.signals
		? run.signals.some(s => s.consumed || (s.name === "ready" && s.offered))
		: run.milestones?.includes("ready");
	if (deliveredOrReady)
		return summary("waiting", "Waiting for final settlement", "The delivery milestone is recorded. The run is still open.");
	if (prs.some(p => p.ci === "failing")) return summary("failed", "Checks failed", "Inspect the failing checks on the pull request.");
	if (prs.some(p => p.ci === "pending")) return summary("active", "Checks are running", "Waiting for the provider’s results.");
	if (run.reviews?.some(r => r.comparison === "unknown")) return summary("unknown", "Review revision unverified", "Check the pull request for the current revision.");
	if (run.reviews?.length && run.reviews.every(r => r.comparison === "superseded"))
		return summary("waiting", "The pull request changed", "Earlier reviews do not apply to the current revision.");
	if (run.waits?.includes("requires_fresh_settlement")) return summary("waiting", "Waiting for updated settlement evidence", "AO needs a fresh observation before closing the run.");
	if (run.waits?.includes("resource_busy")) return summary("waiting", "Waiting for another operation", "Work can continue once the resource is free.");
	if (run.waits?.includes("awaiting ao.planAccepted")) return summary("waiting", "Waiting for Planning acceptance", "Review the plan in task results.");
	if (run.waits?.includes("awaiting ao.taskCompleted")) {
		const reason = run.workflowRef === "ao.planning@1" ?
			"Planning requires explicit acceptance of the presented result." :
			"The workflow stays open until AO records task completion.";
		return summary("waiting", "Waiting for task completion", reason);
	}
	return summary("unknown", "Awaiting an update", "Check the latest recorded activity.");
}
