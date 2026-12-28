import { implementationRef, implementationLabel } from "../../../../packages/product-ui/src/workflow-default";
import type { components } from "../../api/schema";
import { indexMap, recordedPaths } from "./workflow-run-map";
import { confirmed, groupBy, journal, mergeResult, targets } from "./workflow-activity";
import { label, operation, port, workflowName } from "./workflow-run-labels";
import {
	changes, control, describeRun, earlier, mergeApproval, plain, reviewStatus, status, superseded, terminal, unknown, verifiedReview, waitReasons,
} from "./workflow-status";
export { checks, control, plain } from "./workflow-status";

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
	kind: Exclude<Node["kind"], "watch"> | "event" | "unknown";
	node?: Node;
	step?: Step;
	group?: Group;
	review?: Review;
	requestId?: string;
	conversation?: string;
	previous?: Card;
	revision?: number;
	location?: Schema["WorkflowLocation"];
	pin?: [string, string];
	at?: number;
	started?: number;
	note?: string;
	exit?: Run["exit"];
};
export type Panel = { split: Card; branches: Card[]; join: Card; after?: Card; before?: Card };


const events = new Map(Object.entries({
	"ao.reviewBatch": "When a review is due", "ao.reviewTarget": "When ready for review",
	"ao.feedbackReady": "When feedback arrives", "ao.ciFailure": "If checks fail",
	"ao.stackConflict": "If there’s a conflict", "ao.mergeEligible": "When merge requirements are met",
	"ao.completionCandidate": "When the task may be complete", "ao.prOpened": "When a PR opens",
	"ao.readyForHuman": "When ready for review", "ao.allMerged": "After all PRs merge",
	"ao.queueAttention": "If the queue needs help", "ao.planAccepted": "After acceptance",
}));

function name(value: string) {
	if (value === "task.lead") return "Lead assignment";
	return plain(operation(value)) ?? "Workflow step";
}

// The setting belongs to future automatic work. A concrete command or result
// at the same location has its own state, even after consent changes.
function unrecorded(run: Run, node: Node, watch: Node | undefined, ended: boolean, stale: boolean): Status {
	if (ended) return status("unknown", "No record");
	if (stale) return status("unknown", "Last status unavailable");
	const event = watch?.name;
	const automatic = event === "ao.mergeEligible" ? run.autoMerge :
		event === "ao.reviewBatch" || event === "ao.reviewTarget" ? run.autoReview : undefined;
	if (automatic === false) return status("skipped", "Off for this task");
	if (event && ["ao.reviewBatch", "ao.reviewTarget", "ao.mergeEligible"].includes(event) && automatic == null)
		return status("unknown", "Setting unknown");
	if (event) return status("possible", events.get(event) ?? "If this happens");
	if (node.arm === "then" || node.arm === "else") return status("possible", node.arm === "then" ? "If true" : "Otherwise");
	return status("possible", node.kind === "end" ? "If reached" : "If needed");
}
export function version(ref?: string) {
	if (!ref) return "Workflow";
 if (ref === implementationRef) return implementationLabel;
	const number = ref.match(/@(\d+)$/)?.[1];
	return (plain(workflowName(ref)) ?? "Workflow") + (number ? " v" + number : "");
}
export function nodeTitle(node: Node) {
	switch (node.kind) {
		case "action": return name(node.name ?? "action");
		case "watch": return name(node.name ?? "event");
		case "wait": return name(node.name ?? "event");
		case "call": return node.name === "ao.output@1" ? "Prepare the result" : version(node.name);
		case "if": return node.condition === "ctx.assign" ? "If assigning a lead" :
			node.condition?.includes(".choice = ") ? "If " + node.condition.split(".choice = ")[1] : "Condition";
		case "transform": return node.combines?.length ? "Combine " + node.combines.map(c => label(c).toLowerCase()).join(" and ") : node.name?.startsWith("concat ") ? "Combine " + name(node.name.slice(7)).toLowerCase() :
			"Prepare " + port(node.binding || "inputs").toLowerCase();
		case "repeat": return "Repeat up to " + node.limit + " times";
		case "end": return node.name === "exhausted" ? "Stop at the limit" : node.name ? "End · " + name(node.name) : "Finish with the task result";
		case "emit": return "Pass on the " + (node.name === "ready" ? "readiness" :
			node.name === "opened" ? "new PR" : node.name === "merged" ? "merge" : name(node.name ?? "result").toLowerCase()) + " update";
		case "agent": if (node.name === "task.lead") return name(node.name); break;
	}
	return name(node.binding || node.name || node.kind);
}

function assignmentHistory(cards: Card[]) {
	const assignments = new Map(cards.filter(c => c.step?.agentRequest).map(c => [c.step!.agentRequest!, c]));
	for (const card of cards) {
		const step = card.step!;
		const turn = step.conversation;
		if (!turn) continue;
		const previous = turn.previous && assignments.get(turn.previous);
		// Only the host's request link can identify an earlier assignment.
		// Session or reviewer equality by itself never proves continuation.
		if (previous && previous.step && previous.step.revision < step.revision && turn.scope &&
			previous.step.conversation?.scope === turn.scope && previous.step.agentSession &&
			previous.step.agentSession === step.agentSession && step.location?.node && previous.step.location?.node === step.location?.node &&
			(!step.reviewPass || card.review?.pr && card.review.pr === previous.review?.pr)) {
			card.previous = previous;
		}
		const prior = card.previous?.step;
		const round = prior?.reviewRound ?? prior?.location?.round;
		switch (turn.state) {
			case "new": card.conversation = "New conversation"; break;
			case "continued":
				card.conversation = round ? "Continued from round " + round : "Continued conversation";
				break;
			case "blocked": card.conversation = "Conversation blocked"; break;
			case "not_delivered": card.conversation = "Assignment not delivered"; break;
			case "unconfirmed": card.conversation = "Delivery unconfirmed"; break;
			case "waiting": card.conversation = "Waiting for confirmation"; break;
			case "superseded": card.conversation = "Superseded assignment"; break;
			default: card.conversation = "Conversation history unavailable";
		}
	}
}

function stepStatus(run: Run, step: Step, ended: boolean, review?: Review): Status {
	const action = control(run, step);
	if (action) return status("attention", action === "decide" ? "Decision needed" : "Check original request");
	const merge = mergeResult(step);
	if (step.merge && merge) return merge;
	if (step.status === "checking") return ended ? unknown : status("waiting", "Checking original request");
	if (step.status === "inspection" || step.receipt === "unknown" || step.mergeOutcome === "unknown" && !confirmed(step)) return status("unknown", "Outcome unknown");
	if (superseded(step) || review?.comparison === "superseded" ||
		step.subjects?.some(s => s.superseded && (s.pr || step.name === "ao.sendConflict"))) return earlier;
	if (merge) return merge;
	if (step.received && step.name === "ao.requestCompletion") return status("done", "Requested");
	if (step.status === "delivered") return status("done", "Delivered to queue");
	if (step.conversation?.state === "unconfirmed") return status("unknown", "Delivery unconfirmed");
	if (step.conversation?.state === "blocked") return status("blocked", "Conversation blocked");
	if (step.failed || step.receipt === "failed") return status("failed", "Failed");
	if (step.receipt === "unapplied") return status("unknown", "Result not applied");
	if (step.status === "stale") return status("blocked", "Version changed");
	if (step.status === "missing evidence") return status("blocked", "File unavailable");
	if (step.status === "gate" || step.status === "blocked") return status("blocked", "Blocked");
	if (step.reviewPass && review?.comparison !== "matching") return status("unknown", "Revision unverified");
	if (confirmed(step)) {
		if (step.name === "task.lead") return status("done", "Brief delivered");
		if (step.name === "ao.submitReview") return status("done", "Published");
		if (step.report) return step.report.approved ? status("done", "Approved") :
			status("attention", changes(step.report.requiredChanges));
		if (step.decision) return status("done", label(step.decision.choice));
		if (step.name === "ao.sendFeedback" || step.name === "ao.sendCI" || step.name === "ao.sendConflict") return status("done", "Sent to lead");
		if (step.name === "ao.merge") return status("done", "Request confirmed");
		if (step.name === "ao.requestNativeReview") return status("done", "Requested");
		return status("done", "Complete");
	}
	if (["skipped", "cancelled"].includes(step.status)) return status("skipped", label(step.status));
	if (ended) return run.hold || run.lifecycle === "on_hold" ? status("blocked", "On hold") : unknown;
	if (step.status === "finished" || step.status === "settled") return status("unknown", "Result unconfirmed");
	if (step.status === "pending" || step.status === "queued") return status("waiting", "Queued");
	if (["running", "claimed", "dispatching"].includes(step.status))
		return status("active", step.reviewPass && step.location?.branch ? "Reviewing" : "In progress");
	return unknown;
}
// Retargeting can restart attempts inside the same group. Prefer the
// newest command revision, using authority and attempt only to break ties.
export function commandOrder(a: Step, b: Step) {
	const current = (s: Step) => Number(!!s.key && s.key === s.effectKey);
	return a.revision - b.revision || current(a) - current(b) || Number(superseded(b)) - Number(superseded(a)) || a.attempt - b.attempt;
}

function legacyGroup(id: string, location: Group["location"], latest: Map<string, Card>): Group {
	const members = location.members ?? [];
	const completed = members.filter(m => {
		const step = latest.get(m)?.step;
		return step && !superseded(step) && confirmed(step) && (!step.reviewPass || step.report);
	});
	const outstanding = members.filter(m => !completed.includes(m));
	const stale = outstanding.length > 0 && outstanding.every(m => superseded(latest.get(m)?.step));
	return { id, location, members, completed, outstanding: stale ? [] : outstanding, superseded: stale, joined: false };
}

// A node can occur many times. An effect is one attempt, a group is one
// split, and an observation is neither. Never decode a journal path.
export function projectRun(run: Run, stale = false, live?: ReturnType<typeof describeRun>) {
	const ended = terminal(run);
	const graph = run.graphAvailable && Array.isArray(run.topology?.nodes) ? run.topology : undefined;
	const nodes = new Map(graph?.nodes.filter(n => n?.id && n.kind).map(node => [node.id, node]));
	const cards = new Map<string, Card>();
	const add = (card: Card) => { cards.set(card.id, card); return card; };
	const definitions = new Map<string, Card>();
	const edges: { from: string; to: string; meaning: "next" | "split" }[] = [];
	const lanes = new Map<string, string>();
	const watches = new Map<string, Node>();
	const responses = groupBy([...nodes.values()].filter(n => n.arm === "handler"), n => n.parent);
	for (const node of nodes.values()) {
		const lane = JSON.stringify([node.parent, node.arm]);
		const previous = lanes.get(lane);
		if (node.arm === "branch" && node.parent) {
			edges.push({ from: node.parent, to: node.id, meaning: "split" });
		} else if (node.arm !== "watch" && previous && nodes.get(previous)?.kind !== "end") {
			edges.push({ from: previous, to: node.id, meaning: "next" });
		}
		lanes.set(lane, node.id);
		const watch = node.kind === "watch" ? node : watches.get(node.parent ?? "");
		if (watch) watches.set(node.id, watch);
		const children = responses.get(node.id);
		const action = children?.length === 1 && children[0].kind === "action" ? children[0].name : undefined;
		const title = action === "ao.requestNativeReview" ? "Ask your reviewers" :
			action === "ao.merge" && run.autoMerge === true ? "Merge when ready" :
			action ? name(action) : nodeTitle(node);
		definitions.set(node.id, add({ id: "node:" + node.id, node, title,
			kind: node.kind === "watch" ? "event" : node.kind, ...unrecorded(run, node, watch, !!ended, stale) }));
	}
	const effects = new Map<string, Card>();
	const groups = new Map(run.groups?.map(g => [g.id, g]));
	const byGroup = new Map<string, { latest: Map<string, Card>; revision: number }>();
	const requests = new Map<string, Card | undefined>();
	const reservations = new Map<string, Card>();
	const publications = new Map<string, Card>();
	const reviews = new Map(run.reviews?.map(r => [r.id, verifiedReview(run, r)]));
	// A publication can start the next history page, outside the host's
	// per-page pass lookup. Match only a confirmed reservation or assigned
	// reviewer in the same occurrence, never a sibling handler invocation.
	const passes = new Map<string, string>();
	for (const s of run.steps) {
		if (s.occurrence && s.reviewPass && (s.agentRequest || (s.name === "ao.reserveReview" && s.received)))
			passes.set(s.occurrence, s.reviewPass);
	}
	const steps = run.steps.map(step => {
		if (step.name === "ao.submitReview" && !step.reviewPass && step.occurrence) {
			const reviewPass = passes.get(step.occurrence);
			if (reviewPass) step = { ...step, reviewPass };
		}
		const loc = step.location;
		const node = nodes.get(loc?.node ?? "");
		const review = reviews.get(step.reviewPass ?? "");
		const id = "step:" + (step.effectKey || JSON.stringify([step.path, step.attempt, step.revision]));
		const title = step.status === "delivered" ? "Queue delivery" : loc?.branch ? name(loc.branch) : step.kind === "human" ? step.name || "Decision" :
			node ? nodeTitle(node) : name(step.name);
		const card = add({ id, node, step, title, review, kind: definitions.get(node?.id ?? "")?.kind ?? "unknown",
			at: step.receivedAt, ...stepStatus(run, step, !!ended, review) });
		if (step.effectKey) effects.set(step.effectKey, card);
		if (step.name === "ao.requestNativeReview" && step.reviewBatch) {
			for (const [url, head] of targets(step)) {
				const key = JSON.stringify([step.reviewBatch, url, head]);
				const prior = requests.get(key);
				if (!requests.has(key) || prior?.step && !confirmed(prior.step) && confirmed(step)) requests.set(key, card);
				else if (prior?.step && confirmed(prior.step) === confirmed(step)) requests.set(key, undefined);
			}
		}
		if (step.name === "ao.reserveReview" && step.reviewPass) reservations.set(step.reviewPass, card);
		if (step.name === "ao.submitReview" && step.reviewPass) publications.set(step.reviewPass, card);
		if (loc?.group && loc.branch) {
			let group = byGroup.get(loc.group);
			if (!group) {
				group = { latest: new Map(), revision: step.revision };
				byGroup.set(loc.group, group);
			}
			// Retrying a branch does not move the split in the PR history.
			group.revision = Math.min(group.revision, step.revision);
			const previous = group.latest.get(loc.branch);
			if (!previous || commandOrder(step, previous.step!) > 0) group.latest.set(loc.branch, card);
		}
		return card;
	});
	assignmentHistory(steps);
	for (const [id, { latest }] of byGroup) {
		const location = latest.values().next().value?.step?.location;
		if (!groups.has(id) && location?.members?.length) groups.set(id, legacyGroup(id, location, latest));
	}
	const panels = new Map<string, Panel>();
	const declared = new Map<string, Node>();
	for (const node of nodes.values()) {
		if (node.arm === "branch") declared.set(JSON.stringify([node.parent, node.binding]), node);
	}
	for (const group of groups.values()) {
		const commands = byGroup.get(group.id);
		const latest = commands?.latest;
		const members = Array.from(latest?.values() ?? []);
		const groupPasses = new Set(members.flatMap(c => c.step?.reviewPass ? [c.step.reviewPass] : []));
		const pass = groupPasses.size > 1 ? undefined : groupPasses.values().next().value ?? passes.get(group.location?.occurrence ?? "");
		const review = reviews.get(pass ?? "");
		const anchor = nodes.get(group.location?.node ?? "");
		const node = anchor?.kind !== "parallel" && anchor?.arm === "branch" ? nodes.get(anchor.parent ?? "") : anchor;
		const count = group.completed?.length ?? 0;
		const left = group.outstanding?.length ?? 0;
		const stale = group.superseded || review?.comparison === "superseded";
		const state = group.joined ? status("done", "Joined") : stale ? earlier :
			left && !ended ? status("waiting", "Waiting for " + left) : status("unknown", "No join recorded");
		const split = add({ id: "split:" + group.id, kind: "parallel", node, group, review,
			revision: commands?.revision,
			title: pass ? "Review panel" : node ? nodeTitle(node) : "Parallel work",
			tone: state.tone, text: count + " of " + group.members.length + " done" });
		const join = add({ ...split, id: "join:" + group.id, title: pass ? "Combine feedback" : "Join results", ...state });
		const branches = group.members.map(m => {
			const card = latest?.get(m);
			if (card) {
				card.group = group;
				if (stale && !control(run, card.step!)) Object.assign(card, earlier);
				else if (group.outstanding?.includes(m) && card.step?.received && !card.step.failed)
					Object.assign(card, status("unknown", pass ? "Report unconfirmed" : "Result unconfirmed"));
				return card;
			}
			const result = group.completed?.includes(m) ? status("done", "Received") :
				state.tone === "waiting" && group.outstanding?.includes(m) ? status("waiting", "Waiting") : unknown;
			const branch = node && declared.get(JSON.stringify([node.id, m]));
			return add({ id: JSON.stringify([group.id, m]), title: name(m), kind: definitions.get(branch?.id ?? "")?.kind ?? "agent", node: branch, group, ...(stale ? earlier : result) });
		});
		const before = pass ? reservations.get(pass) : undefined;
		const after = pass ? publications.get(pass) : undefined;
		panels.set(group.id, { split, branches, join, before, after });
	}
	const approval = live ? live.approval : mergeApproval(run);
	const waiting: Card[] = [];
	const triggers: Card[] = [];
	for (const [i, wait] of (run.waitDetails ?? []).entries()) {
		const node = nodes.get(wait.location?.node ?? "");
		if (!node || ended) continue;
		if (node.kind === "watch" && (wait.reason === "unsettled" || wait.reason === "disabled" || definitions.get(node.id)?.tone === "skipped")) continue;
		if (node.kind === "watch" || (node.kind !== "wait" && wait.location?.handler && wait.state === "waiting")) {
			const tone = wait.state === "failed" || wait.state === "unknown" || wait.state === "blocked" ? wait.state : "waiting";
			const reason = waitReasons.get(wait.reason ?? "");
			const subject = wait.subjects?.find(s => s.pr);
			const isApproval = wait.reason === "approval_required" && wait.location?.event === "ao.mergeEligible";
			triggers.push(add({ id: JSON.stringify(["trigger", node.id, wait.key || i]), node, kind: "event",
				location: wait.location, title: definitions.get(node.id)!.title, note: reason,
				pin: isApproval ? approval?.pin : subject?.pr ? [subject.pr, subject.head ?? ""] : undefined,
				...status(tone, tone === "blocked" ? "Condition unmet" : label(tone)) }));
			continue;
		}
		if (node.kind !== "wait") continue;
		const tone = wait.state === "failed" || wait.state === "blocked" || wait.state === "unknown" ? wait.state : "waiting";
		waiting.push(add({ id: JSON.stringify(["wait", node.id, wait.key || i]), kind: "wait", node, location: wait.location,
			title: nodeTitle(node), ...status(tone, label(tone)) }));
	}
	const native: Card[] = [];
	for (const review of reviews.values()) {
		if (review.parent || !review.batch || !review.head || !review.pr) continue;
		const request = requests.get(JSON.stringify([review.batch, review.pr, review.head]));
		if (!request) continue;
		native.push(add({ id: "review:" + review.id, kind: "agent", review, node: request.node, requestId: request.id,
			title: "Native review", at: review.created, location: request.step?.location, revision: request.step?.revision,
			...(ended && review.status === "running" ? unknown : reviewStatus(review)) }));
	}
	const transitions: Card[] = [];
	const activity = journal(run, steps, effects, definitions, panels, native, name, card => transitions.push(add(card)));
	const map = indexMap(definitions, [...steps, ...native, ...triggers, ...transitions], panels, waiting);
	const partial = definitions.size > 0 && (map.detached.length > 0 || nodes.size !== graph?.nodes.length ||
		steps.some(c => c.step?.location?.node && !c.node));
	const trails = recordedPaths(run, steps, native, panels, transitions);
	const presentation = live ?? describeRun(run, steps, [...panels.values()], native, waiting, stale, approval);
	for (const row of presentation.prs) cards.set(row.card.id, row.card);
	const { headline } = presentation;
	const outcome = run.outcome ? add({ id: "outcome", title: "Run outcome", kind: "end", tone: headline.tone,
		text: stale ? "Last known" : run.currentEpoch === false ? "Earlier run" : run.outcome === "success" ? "Finished" : headline.title }) : undefined;
	// Historical projections use the live selection and permissions, mapped
	// to their own card objects for identity-based UI selection.
	const ending = run.exit && transitions.findLast(c => c.exit && !c.exit.location.handler &&
		c.exit.location.node === run.exit?.location.node && c.exit.outcome === run.outcome);
	const current = ending ?? outcome ?? cards.get(presentation.focus?.id ?? "");
	const actions = presentation.actions.map(c => cards.get(c.id)!);
	return { ended: !!ended, exit: run.exit, cards, map, partial, trails, definitions, edges, outcome, steps, panels, waiting, native, activity, presentation, ...presentation, actions, current };
}

export type RunView = ReturnType<typeof projectRun>;
