import { confirmed, mergeResult, presentedFile, targetName, targets } from "./workflow-activity";
import type { Card, Panel, Review, Run, Status, Step, Tone } from "./workflow-run";

type PR = NonNullable<Run["pullRequests"]>[number];
type Subject = NonNullable<Step["subjects"]>[number];

export function plain(value?: string) {
	return value && !/(?:\$\/|[\\/]|[\da-f]{16,}|[{}]|\bao\.\w|\b\w+_\w+\b)/i.test(value) ? value : undefined;
}
// Older hosts may pass through a lifecycle token or a single rule's result.
// Never pair a fallback headline with advice for the discarded reason.
export function taskSummary(task: { lifecycle: string; waitReason?: string; nextAction?: string }) {
	const title = plain(task.waitReason?.trim());
	const detail = plain(task.nextAction?.trim());
	const state = task.lifecycle === "on_hold" ? "Task on hold" : task.lifecycle === "completed" ? "Task complete" :
		task.lifecycle === "archived" ? "Task archived" : task.lifecycle === "open" ? "Task open" : "Workflow status unavailable";
	if (!title || ["disabled", "not idle", "already approved"].includes(title) ||
		(task.lifecycle === "on_hold" && title === "Preparing lead")) return { title: state };
	return { title, detail: detail && detail !== title ? detail : undefined };
}

export const status = (tone: Tone, text: string): Status => ({ tone, text });
export const unknown = status("unknown", "Unknown");
export const earlier = status("skipped", "Superseded");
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

// Host reasons can contain arbitrary diagnostics. Only describe known waits.
export const waitReasons: ReadonlyMap<string, string> = new Map([
	["disabled", "Disabled"],
	["approval_required", "Approval required"],
	["already_approved", "Already approved"],
	["changes_requested_same_sha", "Changes requested on this revision"],
	["review_running", "Review in progress"],
	["reviews_unknown", "Review status unavailable"],
	["panel_pending", "Waiting for review reports"],
	["feedback_pending", "Feedback pending"],
	["feedback_unknown", "Feedback status unavailable"],
	["feedback_outstanding", "Feedback still open"],
	["awaiting_response", "Waiting for a response"],
	["resource_busy", "Waiting for another operation"],
	["snapshot_pending", "Waiting for a status update"],
	["manual_merge", "Waiting for a manual merge"],
	["awaiting_merge", "Waiting for a merge"],
	["already_merged", "Already merged"],
	["closed_unmerged", "PR closed without merging"],
	["no_qualifying_merge", "A merge is required"],
	["no_pr", "No PR recorded"],
	["open_pr", "PR still open"],
	["kanban_not_ready", "PR not ready"],
	["checkpoint", "Waiting at a checkpoint"],
	["cost_limit", "Cost limit reached"],
	["paused", "Paused"],
	["on_hold", "On hold"],
]);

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
	if (step.decision || step.received || step.failed || run.graphAvailable && !Array.isArray(run.topology?.nodes)) return;
	if (step.kind === "human" && step.inputVersions?.some(pin =>
		(pin.input === "candidate" || pin.input === "previous") && (!pin.id || step[pin.input]?.version !== pin.id))) return;
	if (!run.hold && (!run.lifecycle || run.lifecycle === "open") && step.status === "gate" && (legacy || step.control === "decide") && step.choices?.length &&
		!step.superseded && !changedTarget(run, step) && !run.outcome && run.active !== false && run.graphAvailable !== false) return "decide";
	return undefined;
}
export function changes(n: number) {
	return n + " required change" + (n === 1 ? "" : "s");
}
export function superseded(step?: Step) {
	return !!step && (step.superseded || step.status === "superseded" || step.status === "retired");
}

function changedTarget(run: Run, step: Step) {
	if (step.subjects?.some(s => s.superseded)) return true;
	for (const [url, head] of targets(step)) {
		const pr = run.pullRequests?.find(p => p.url === url);
		if (pr && (head && pr.head && pr.head !== head ||
			step.subjects?.some(s => s.pr === url && s.base && pr.base && s.base !== pr.base))) return true;
	}
	return false;
}

export function verifiedReview(run: Run, review: Review): Review {
	const pr = run.pullRequests?.find(p => p.url === review.pr);
	if (pr && (pr.head && review.head && pr.head !== review.head || pr.base && review.base && pr.base !== review.base))
		return { ...review, comparison: "superseded" };
	return review;
}

// A delivery or readiness signal belongs to a revision, not just a PR.
// Non-PR subjects (e.g. queue membership) can change after delivery.
function matches(pr: PR, subjects?: Subject[]) {
	const pins = subjects?.filter(s => s.pr === pr.url);
	return !!pr.head && !!pins?.some(s => s.head === pr.head) &&
		pins.every(s => !s.superseded && (!s.head || s.head === pr.head) && (!s.base || s.base === pr.base));
}

function order(a: string, b: string) {
	return a < b ? -1 : a > b ? 1 : 0;
}
function byCard(a: Card, b: Card) {
	return (b.step?.revision ?? b.revision ?? 0) - (a.step?.revision ?? a.revision ?? 0) || order(a.id, b.id);
}

function prName(run: Run, url: string) {
	const pr = run.pullRequests?.find(p => p.url === url);
	return pr && !run.pullRequests?.some(other => other.number === pr.number && other.url !== url) ?
		"PR #" + pr.number : targetName(url);
}

function subject(run: Run, card: Card) {
	const urls = card.review ? [card.review.pr] : card.step ? [...targets(card.step).keys()] : [];
	return urls.sort().map(url => prName(run, url)).join(", ");
}

type Decision = Pick<Step, "guidance" | "choices">;

export function decisionRound({ guidance }: Decision) {
	if (!guidance?.round || !guidance.limit || guidance.round > guidance.limit) return;
	return (guidance.draft ? "Draft " : "Round ") + guidance.round + " of " + guidance.limit;
}

export function consequence(step: Decision, choice: string) {
	const guidance = step.guidance;
	const effect = step.choices?.includes(choice) && guidance?.choices.find(c => c.choice === choice);
	const neutral = "Records this answer. The next step depends on the workflow.";
	if (!effect) return neutral;
	const reason = effect.reason ? " " + effect.reason : "";
	switch (effect.kind) {
		case "present": return "Returns this file for Planning acceptance. Coding won’t start.";
		case "deliverable": return "Returns this file as the workflow result.";
		case "implement": return "Passes this file to the lead for implementation.";
		case "revision": return effect.nextRound ?
			"Sends this file and your notes to the writer for draft " + effect.nextRound + "." : neutral;
		case "end": return effect.finalRevision ? "This is the final draft. Requesting changes will end this run." : "Stops the run." + reason;
		case "complete": return "Completes the workflow.";
		case "handlerEnd": return "Stops this event handler." + reason;
		case "handled": return "Finishes handling this event.";
		case "decision": return effect.nextRound ? "Continues to round " + effect.nextRound + "." : "Asks for another decision.";
		case "agent": return effect.nextRound ? "Starts an agent assignment in round " + effect.nextRound + "." : "Starts an agent assignment.";
		default: return neutral;
	}
}

export function recovery(step: Step) {
	if (step.name === "ao.merge") return {
		title: "Merge outcome unknown", action: "Check original merge",
		reason: "AO couldn’t confirm the merge. Check the original PR and revision at the provider first.",
		next: "Checking the original request won’t send another merge.",
	};
	if (step.name === "ao.submitReview") return {
		title: "AO couldn’t confirm whether the review was posted", action: "Check original review",
		reason: "Check the review on the original PR first.",
		next: "Checking the original request won’t post another review.",
	};
	return {
		title: "Outcome unknown", action: "Check original request",
		reason: "The receiver may have accepted this request. Check its history first.",
		next: "AO can look up the original request without repeating it.",
	};
}

function message(tone: Tone, title: string, reason: string, focus?: Card, next?: string, guidance?: string) {
	return { tone, title, reason, focus, next, guidance };
}
type Message = ReturnType<typeof message>;

function actionMessage(run: Run, card: Card) {
	const step = card.step!;
	const target = subject(run, card);
	if (step.status === "gate") {
		const round = decisionRound(step);
		const title = round ? (step.guidance?.draft ? "Review " + round.toLowerCase() : round) :
			step.candidate ? "Review the proposed file" : "Your decision" + (target ? " on " + target : " needed");
		const question = step.name.length > 160 ? step.name.slice(0, 157) + "…" : step.name;
		const final = step.guidance?.choices.find(c => c.finalRevision && step.choices?.includes(c.choice));
		return message("attention", title, question, card, final ? "Choosing “" + final.choice + "” will end this run." :
			"Compare the evidence and choose how to continue.");
	}
	const info = recovery(step);
	const title = step.name === "ao.merge" && target && !changedTarget(run, step) ? "Did " + target + " merge?" :
		(!["ao.submitReview", "ao.merge"].includes(step.name) ? card.title + " · Outcome unknown" : info.title) + (target ? " · " + target : "");
	const earlier = changedTarget(run, step) ? "This request concerns an earlier version. " : "";
	return message("attention", title, earlier + info.reason, card, control(run, step) ? info.next : undefined);
}

export function terminal(run: Run): Message | undefined {
	if (run.currentEpoch === false) return message("skipped", "Earlier run", "This run was replaced. Open the current task for live progress.");
	if (run.outcome === "insufficient" || run.outcome === "rejected" || run.outcome === "exhausted") {
		const outcome = { insufficient: "Insufficient", rejected: "Rejected", exhausted: "Limit reached" }[run.outcome];
		const exit = run.exit?.outcome === run.outcome ? run.exit : undefined;
		return message("skipped", outcome, exit?.reason || "The reason is unavailable.", undefined,
			run.lifecycle === "open" ? "The task is still open." : run.lifecycle ? "Task · " + run.lifecycle.replaceAll("_", " ") : undefined, exit?.guidance);
	}
	const merged = run.pullRequests?.filter(p => p.state === "merged");
	if (run.outcome === "success" && merged?.length === 1 && run.pullRequests?.length === 1)
		return message("merged", prName(run, merged[0].url) + " merged", run.lifecycle === "completed" ? "The task is complete." : "The workflow finished successfully.");
	if (run.outcome === "success") return message("done", "Run complete",
		run.lifecycle === "completed" ? "The task closed." : "The workflow finished successfully.");
	if (run.outcome === "stopped" || run.lifecycle === "stopped") return message("skipped", "Run stopped", "Earlier work remains available in Activity.");
	if (run.outcome) return message("skipped", "Run ended", "The workflow ended. Its reason is unavailable.");
	if (run.lifecycle === "archived") return message("skipped", "Task archived", "Review the recorded work in Activity.");
	if (run.lifecycle === "completed") return message("done", "Task complete", "The task closed.");
	if (run.lifecycle === "on_hold") {
		const unknown = run.steps.some(step => step.status === "inspection" || step.status === "checking");
		const decision = run.steps.some(step => step.kind === "human" && !superseded(step) &&
			(step.status === "gate" || step.status === "blocked"));
		return message("blocked", "Task on hold", unknown ? "A workflow action is still unconfirmed." :
			blocker(run) ?? (decision ? "A decision is pending." : "The workflow is paused."));
	}
	if (run.hold) return message("blocked", "Run on hold", "The workflow is paused.");
	if (run.active === false) return message("skipped", "Run history", "This run is no longer active.");
	return undefined;
}

export function blocker(run: Run) {
	if (run.waits?.includes("Automatic merge paused after provider refusal"))
		return "Automatic merge paused. Check repository access, rate limits and branch rules.";
	for (const text of run.blockers ?? []) {
		if (text.startsWith("GitHub publisher changed") || text.startsWith("GitHub publisher unavailable"))
			return "Restore the approved GitHub account on the host before checking publication.";
		if (text.startsWith("GitHub review verification failed")) return "Check the approved GitHub account and its access to this pull request.";
		if (text.startsWith("no approved GitHub publisher")) return "This panel has no approved publisher. Review the task’s Auto Review settings.";
	}
	return undefined;
}

function panelMessage(run: Run, panel: Panel) {
	const { split, branches, join } = panel;
	const group = split.group!;
	const review = split.review;
	const outstanding = branches.filter((_, i) => group.outstanding?.includes(group.members[i]));
	const focus = outstanding.length === 1 ? outstanding[0] : join;
	const count = (group.completed?.length ?? 0) + " of " + group.members.length;
	const names = outstanding.map(c => c.title).join(", ");
	if (branches.some(c => c.step?.reviewPass) && review?.comparison !== "matching")
		return message("unknown", "Review revision unverified", "Check the PR revision before relying on the reports.", focus);
	const target = review ? prName(run, review.pr) : "";
	const running = focus.tone === "active" && review;
	const checking = outstanding.filter(c => c.tone === "active");
	const title = review && checking.length > 1 ?
		(checking.length === 2 ? "Two" : checking.length) + " reviewers are checking " + target :
		running ? focus.title + " is reviewing " + target : review ? "Waiting for reports on " + target : "Waiting for parallel results";
	return message(running ? "active" : "waiting", title,
		count + (review ? " reports received." : " results received.") + (names && !running ? " Still needed from " + names + "." : ""),
		focus, "AO needs every result before it can combine them.");
}

function prRow(run: Run, pr: PR, steps: Card[]) {
	const name = prName(run, pr.url);
	const related = steps.filter(c => {
		const s = c.step!;
		if (superseded(s) || s.status === "cancelled" || s.subjects?.some(t => t.superseded)) return false;
		return matches(pr, s.subjects) || (!s.subjects?.length && !!pr.head && targets(s).get(pr.url) === pr.head);
	});
	const latest = (operation: string) => related.find(c => c.step?.name === operation);
	function notice(operation: string, event: string) {
		const card = latest(operation);
		const step = card?.step;
		if (!step) return;
		// A rerun or review edit can create a new obligation on the same head.
		const replaced = run.events?.some(e => e.revision >= step.revision && e.observations?.some(o =>
			o.event === event && o.pr === pr.url && o.head === pr.head && o.state === "ready" &&
			(o.key !== step.occurrence || o.evidence && o.evidence !== step.sourceEvidence)));
		return replaced ? undefined : card;
	}
	const details = [...pr.checks ?? []].sort((a, b) => order(a.name, b.name) || order(a.url ?? "", b.url ?? ""));
	const failed = details.filter(c => checks(c.status).tone === "failed");
	const ciNotice = notice("ao.sendCI", "ao.ciFailure");
	// GitLab includes optional jobs in the details. Only the provider summary
	// or a current AO failure on this revision establishes actionable failure.
	let ci = checks(pr.ci);
	if (ci.tone === "unknown") {
		const queued = run.waitDetails?.some(w => w.location?.event === "ao.ciFailure" &&
			(w.reason === "resource_busy" || w.reason === "awaiting_response") && matches(pr, w.subjects));
		if (failed.length && (ciNotice || queued)) ci = checks("failed");
		else if (details.some(c => ["active", "waiting"].includes(checks(c.status).tone))) ci = checks("pending");
	}
	const failure = ci.tone === "failed" && failed.length === 1 ? failed[0].name : undefined;
	const state = pr.state === "merged" ? status("merged", "Merged") : pr.state === "closed" ? status("skipped", "Closed") :
		status(ci.tone, "Checks · " + ci.text);
	const card: Card = { id: JSON.stringify(["pr", pr.url, pr.head, pr.base]), title: name, kind: "event", at: pr.observed, ...state };
	const reviews = run.reviews?.filter(r => !r.parent && r.pr === pr.url).map(r => verifiedReview(run, r)) ?? [];
	// A conflict can clear and recur without changing the PR head. The host
	// marks the previous conflict subject superseded independently of the PR.
	const observedConflict = run.events?.some(e => e.observations?.some(o =>
		o.event === "ao.stackConflict" && o.state === "ready" && o.pr === pr.url && o.head === pr.head &&
		matches(pr, o.subjects) && !o.subjects?.some(s => s.superseded)));
	const conflict = latest("ao.sendConflict") ?? (observedConflict ? card : undefined);
	// A merged head retires its watch. Keep its receipt on that exact PR.
	const receipts = pr.state === "merged" && pr.head ? steps.filter(c =>
		c.step?.merge?.confirmed && c.step.name === "ao.merge" && targets(c.step).get(pr.url) === pr.head) : [];
	const merge = receipts.find(c => c.step?.merge?.response === "accepted") ?? receipts[0] ?? latest("ao.merge");
	const feedback = notice("ao.sendFeedback", "ao.feedbackReady");
	const sent = !!ciNotice?.step && confirmed(ciNotice.step);
	const publications = related.filter(c => c.step?.name === "ao.submitReview" && confirmed(c.step!) && c.review?.comparison !== "superseded");
	return { name, pr, ci, card, details, failure, reviews, merge, feedback, ciNotice, sent, publications, conflict };
}
type Row = ReturnType<typeof prRow>;

function checkFailure({ name, pr, failure, ciNotice, card, sent }: Row) {
	const what = failure ? failure + " failed" : "Checks failed";
	const open = pr.state === "open" ? " The PR remains open." : "";
	if (sent) return message("active", "The lead received the failing check on " + name, what + "." + open, ciNotice,
		"Wait for an update from the lead.");
	const sending = ciNotice && ["waiting", "active"].includes(ciNotice.tone);
	return message(sending ? "waiting" : "failed", "Checks failed on " + name,
		what + "." + open, card, sending ? "AO is sending the failure to the lead." :
			"Inspect the failing checks. AO hasn’t confirmed delivery of this failure to the lead.");
}

function conflictMessage({ name, conflict }: Row) {
	if (!conflict) return;
	const sent = conflict.step && confirmed(conflict.step);
	return message(sent ? "active" : "waiting", "Merge conflict on " + name,
		sent ? "The lead received the conflict report." : "AO hasn’t confirmed delivery of the conflict to the lead.",
		conflict, "Wait for the conflict to clear before merging.");
}

function mergeProblem(row: Row) {
	const { merge, name } = row;
	if (!merge?.step || mergeResult(merge.step)?.tone !== "blocked") return;
	if (merge.step.mergeOutcome !== "unsent") return message("blocked", "The provider declined the merge of " + name,
		"Check repository permissions and branch rules.", merge);
	return message("blocked", "Merge not sent for " + name, "Check the original request in Activity.", merge);
}

function reviewMessage(row: Row, native: Card[]) {
	const { name, feedback, publications, reviews, pr } = row;
	const matching = reviews.filter(r => r.comparison === "matching");
	const published = publications.length === 1 ? publications[0] : undefined;
	if (feedback?.step && confirmed(feedback.step)) {
		// A delivery can batch comments from several reviews or omit resolved findings.
		return message("active", "The lead received review feedback on " + name,
			"Delivery is confirmed. A fix hasn’t been confirmed yet.", feedback, "Check the next revision for changes.");
	}
	const change = matching.sort((a, b) => b.created - a.created || order(a.id, b.id)).find(r => ["complete", "delivered"].includes(r.status) && r.verdict === "changes_requested");
	if (published?.step?.report?.requiredChanges || change) {
		const posted = !!(published || change?.publication);
		return message("waiting", posted ? "Review posted on " + name : "Changes requested on " + name,
			"AO hasn’t confirmed delivery to the lead.",
			published ?? native.find(c => c.review?.id === change?.id) ?? row.card);
	}
	if (reviews.length && !matching.length) {
		const earlier = reviews.every(r => r.comparison === "superseded");
		return message("unknown", earlier ? name + " changed" : "Review revision unverified",
			earlier ? "Earlier reviews refer to a previous version." : "Check the current revision of " + name + ".",
			native.filter(c => c.review?.pr === pr.url).sort(byCard)[0] ?? row.card);
	}
	return undefined;
}

// Each eligible candidate gets the same approval failure. Its subjects pin
// the candidate, while the observation identifies the PR needing approval.
export function mergeApproval(run: Run) {
	const open = run.pullRequests?.filter(pr => pr.state === "open") ?? [];
	const waits = run.waitDetails?.filter(w => w.location?.event === "ao.mergeEligible" && w.state === "blocked" &&
		w.reason === "approval_required" && !w.subjects?.some(s => s.superseded) && open.some(pr => matches(pr, w.subjects)));
	if (!waits?.length) return;
	const sequences = new Map(waits.map(w => [w.location?.occurrence || w.key, w.sequence]));
	const blockers = new Set<PR | undefined>();
	for (const event of run.events ?? []) {
		if (!event.sequence) continue;
		for (const o of event.observations ?? []) {
			if (o.event !== "ao.mergeEligible" || o.state !== "blocked" || sequences.get(o.key) !== event.sequence ||
				o.subjects?.some(s => s.superseded)) continue;
			blockers.add(open.find(pr => pr.url === o.pr && !!o.head && pr.head === o.head));
		}
	}
	// A legacy single-PR inspection can identify the only candidate without a journal.
	if (!blockers.size && run.pullRequests?.length === 1) blockers.add(open[0]);
	const target = blockers.size === 1 ? [...blockers][0] : undefined;
	const pin: Card["pin"] = target?.head ? [target.url, target.head] : undefined;
	return { target, pin };
}

function delivery(run: Run, row: Row) {
	const { pr, name, merge, card } = row;
	if (pr.state === "merged") {
		const result = merge?.step?.merge?.confirmed ? mergeResult(merge.step) : undefined;
		return message("merged", name + " merged", result?.text ?? "The provider confirmed the merge.", card);
	}
	if (pr.state === "closed") {
		// A direct task can settle with both merged and closed PRs.
		if (run.contract === "merged" || run.waits?.includes("closed_unmerged") ||
			run.waitDetails?.some(w => w.state === "blocked" && w.reason === "closed_unmerged"))
			return message("blocked", name + " closed without merging", "Check the PR history before continuing.", card);
		return;
	}
	if (merge?.step?.mergeOutcome === "accepted" || merge?.step && confirmed(merge.step))
		return message("waiting", "Waiting for merge confirmation on " + name, "The provider hasn’t confirmed a merge.", merge);
	if (pr.state !== "open" || row.conflict) return;
	const waits = run.waitDetails?.filter(w => w.reason === "manual_merge");
	const manual = waits?.length ? waits.some(w => matches(pr, w.subjects)) : run.waits?.includes("manual_merge");
	const automatic = run.autoMerge;
	const ready = run.signals?.some(s => s.name === "ready" && (s.offered || s.consumed) && matches(pr, s.subjects));
	const unverified = row.reviews.some(r => r.comparison === "unknown" || r.comparison === "matching" && r.status === "running");
	if (run.autoReview === false && ready && row.ci.tone === "done" && !unverified && !row.reviews.some(r => r.comparison === "matching"))
		return message("attention", "Ready for you to review", name + " is ready. Auto Review is off for this task.", card,
			"Open the PR to review the changes." + (automatic === false ? " Merge manually when ready." : ""));
	if (manual && !automatic && ready && row.ci.tone === "done" && !unverified) return message("attention", name + " is ready for you to merge",
		automatic === false ? "Auto Merge is off. Check the provider’s current merge requirements." : "Check the provider’s current merge requirements.", card);
	if (manual && !automatic) return message("waiting", "Waiting for a manual merge", "Check reviews, checks and stack order on " + name + " before merging.", card);
	if (run.waits?.includes("awaiting_merge") && (!run.waitDetails?.some(w => w.reason === "awaiting_merge") ||
		run.waitDetails.some(w => w.reason === "awaiting_merge" && matches(pr, w.subjects)))) return message("waiting", "Waiting for " + name + " to merge",
		automatic ? "Auto Merge is on. AO is waiting for the merge requirements to be met." : "AO hasn’t recorded a merge yet.", card);
	return undefined;
}

function stepMessage(run: Run, card: Card) {
	const step = card.step!;
	const target = subject(run, card);
	const suffix = target ? " on " + target : "";
	if (step.status === "checking") return message("waiting", "Checking the original request", card.title + suffix + " is awaiting confirmation.", card);
	if (step.name === "ao.submitReview") {
		const n = step.report?.requiredChanges;
		return message("active", (n ? changes(n) + " in review" : "Posting the review") + suffix,
			"Publication is pending. AO hasn’t confirmed feedback delivery.", card);
	}
	if (step.name === "ao.sendFeedback") return message("active", "Sending review feedback" + suffix, "AO is waiting for delivery to the lead.", card);
	if (step.name === "ao.merge") return message("active", "Merge request" + (target ? " for " + target : ""),
		"AO is waiting for the result of the request.", card);
	return message(card.tone, card.title + suffix + " · " + card.text, "AO is waiting for a result.", card);
}

function fallback(run: Run, waiting?: Card) {
	if (run.waits?.includes("requires_fresh_settlement")) return message("waiting", "Waiting for an update", "AO needs a fresh status before closing the run.", waiting);
	if (run.waits?.includes("resource_busy")) return message("waiting", "Waiting for another operation", "Work can continue once the resource is free.", waiting);
	if (run.waits?.includes("awaiting ao.planAccepted")) return message("waiting", "Waiting for Planning acceptance", "Review the plan in task results.", waiting);
	if (run.waits?.includes("awaiting ao.taskCompleted")) {
		if (run.taskType === "implementation" && !run.pullRequests?.length && !run.truncated) {
			const received = run.steps.some(s => s.name === "task.lead" && confirmed(s) && !superseded(s));
			const detail = run.pullRequests?.length === 0 ? "No pull request has been recorded." : "";
			if (received) return message("waiting", "The lead received the task", detail || "The task is open.", waiting);
			if (run.lifecycle === "open") return message("waiting", "Task open", detail, waiting);
		}
		const guidance = presentedFile(run)
			? "Review the presented file in Planning results."
			: run.taskType === "planning" ? "Check Planning results for a plan to review and accept." : "The task is still open.";
		return message("waiting", "Waiting for task completion", guidance, waiting);
	}
	if (waiting) return message(waiting.tone, "Waiting for " + waiting.title, "AO will continue when this event is recorded.", waiting);
	return message("unknown", "Awaiting an update", "Check the latest recorded activity.");
}

function queueStatus(run: Run) {
	// A historical milestone survives withdrawal. Only fall back on older hosts.
	const labels = new Set<string>();
	for (const signal of run.signals ?? []) {
		if (signal.consumed) labels.add(signal.name === "ready" ? "Readiness delivered to queue" :
			signal.name === "merged" ? "Merge milestone delivered to queue" :
			signal.name === "planAccepted" ? "Plan acceptance delivered to queue" : "Result delivered to queue");
	}
	if (!run.signals?.some(s => s.name === "ready" && s.consumed) && run.signals?.some(s => s.offered && s.name === "ready"))
		labels.add("Readiness offered to queue");
	if (!run.signals && run.milestones?.includes("ready")) labels.add("Readiness recorded");
	return [...labels].sort();
}

// Only the latest inspection can supply the live message and its focus.
// The journal may have more detail, but cannot nominate current work.
export function describeRun(run: Run, steps: Card[], panels: Panel[], native: Card[], waiting: Card[], stale: boolean,
	approval: ReturnType<typeof mergeApproval>) {
	const ordered = [...steps].sort(byCard);
	const prs = [...run.pullRequests ?? []].sort((a, b) => a.number - b.number || order(a.url, b.url)).map(pr => prRow(run, pr, ordered));
	const open = prs.filter(row => !["closed", "merged"].includes(row.pr.state ?? ""));
	const actions = ordered.filter(c => control(run, c.step!)).sort((a, b) =>
		Number(b.step?.status === "gate") - Number(a.step?.status === "gate") || order(subject(run, a), subject(run, b)) || byCard(a, b));
	const end = terminal(run);
	const closed = new Set(prs.filter(row => row.pr.state === "closed" || row.pr.state === "merged").map(row => row.pr.url));
	const live = ordered.filter(c => (c.tone === "active" || c.tone === "waiting") && !changedTarget(run, c.step!) && (!c.review || !closed.has(c.review.pr)));
	const running = native.filter(c => c.tone === "active" && !closed.has(c.review!.pr)).sort(byCard);
	const currentPanels = panels.filter(p => !p.split.group?.superseded &&
		(!p.split.review || !closed.has(p.split.review.pr) && p.split.review.comparison !== "superseded"))
		.sort((a, b) => byCard(a.split, b.split));
	const activePanels = currentPanels.filter(p => p.join.tone === "waiting");
	const concurrent = end || stale ? [] : [...live, ...running, ...activePanels.filter(p =>
		!live.some(c => c.group === p.split.group)).map(p => p.join)];
	const queue = queueStatus(run);
	const advice = blocker(run);
	const deliveries = prs.map(row => delivery(run, row));
	const review = open.map(row => reviewMessage(row, native));
	function select(): Message {
		if (end) return end;
		if (actions.length) return actionMessage(run, actions[0]);
		const gate = ordered.find(c => ["stale", "missing evidence", "gate"].includes(c.step!.status));
		if (gate) return message("blocked", gate.step?.status === "missing evidence" ? "A file is unavailable" :
			gate.step?.status === "stale" || changedTarget(run, gate.step!) ? "This draft has changed" : "Decision unavailable",
			"Open the latest version on the original host before deciding.", gate);
		const checking = ordered.find(c => c.step?.status === "checking");
		if (checking) return stepMessage(run, checking);
		const uncertain = ordered.find(c => c.step?.status === "inspection" || !superseded(c.step) &&
			(c.step?.receipt === "unknown" || c.step?.mergeOutcome === "unknown" && !confirmed(c.step)));
		if (uncertain) return actionMessage(run, uncertain);
		const refused = open.map(mergeProblem).find(Boolean);
		if (refused) return advice ? { ...refused, reason: advice } : refused;
		const refusedTurn = ordered.find(c => c.step?.conversation?.state === "blocked" &&
			!superseded(c.step) && !changedTarget(run, c.step) && c.review?.comparison !== "superseded" &&
			!steps.some(next => next.step?.path === c.step?.path && next.step!.revision > c.step!.revision));
		if (refusedTurn) return message("blocked", refusedTurn.title + " · Conversation blocked",
			refusedTurn.step!.conversation!.reason || "Check the original agent in Run.", refusedTurn);
		const blocked = ordered.find(c => c.step?.status === "blocked" && !superseded(c.step));
		if (advice || blocked || run.blockers?.length || run.problems?.length)
			return message("blocked", "Run blocked", advice ?? "Check the affected step in Activity and review task access before continuing.",
				blocked ?? ordered.find(c => c.tone === "failed"));
		const failures = open.filter(row => row.ci.tone === "failed").map(checkFailure);
		const failure = failures.find(m => m.tone === "failed") ?? failures[0];
		if (failure) return failure;
		const conflict = open.map(conflictMessage).find(Boolean);
		if (conflict) return conflict;
		const feedback = review.find(m => m?.focus?.step?.name === "ao.sendFeedback");
		if (feedback) return feedback;
		if (activePanels.length) return panelMessage(run, activePanels[0]);
		const operation = live.find(c => !c.group || c.group.joined);
		if (operation) return stepMessage(run, operation);
		if (running.length) {
			const card = running[0], target = subject(run, card);
			const members = run.reviews?.filter(r => r.parent === card.review!.id && r.status === "running");
			return message("active", members && members.length > 1 ? (members.length === 2 ? "Two" : members.length) + " reviewers are checking " + target :
				"Review in progress on " + target, "AO is waiting for a verdict.", card);
		}
		const joined = currentPanels.find(p => p.join.group?.joined && p.split.review?.status === "running" && !p.after);
		if (joined) return message("active", "Reports combined for " + prName(run, joined.split.review!.pr),
			"AO has combined the reports. Publication is unconfirmed.", joined.join);
		const pending = open.find(row => ["active", "waiting"].includes(row.ci.tone));
		if (pending) {
			const check = pending.details.find(c => ["active", "waiting"].includes(checks(c.status).tone));
			return message("active", "Checks are running", "AO is waiting for " + (check?.name || "results") + " on " + pending.name + ".", pending.card);
		}
		const result = review.find(m => m && m.tone !== "unknown");
		if (result) return result;
		if (approval) {
			const blocker = open.find(row => row.pr === approval.target);
			return message("waiting", blocker ? "Waiting for approval to merge " + blocker.name : "Waiting for review approval",
				"AO needs review approval before it can merge.", blocker?.card ?? waiting[0]);
		}
		const next = deliveries.find(m => m?.tone === "blocked") ?? review.find(Boolean) ??
			deliveries.find(m => m && m.tone !== "merged") ?? deliveries.find(Boolean);
		if (next) return next;
		const posted = open.find(row => row.publications.length);
		if (posted) return message("done", "Review posted on " + posted.name, "The provider accepted the review.", posted.publications[0]);
		return fallback(run, waiting[0]);
	}
	let headline = select();
	if (stale && run.currentEpoch !== false) {
		const last = headline.focus?.requestId ? headline.title + " · " + subject(run, headline.focus) : headline.title;
		headline = message("unknown", running.length || activePanels.some(p => p.split.review) ? "Connection lost during review" : "Run status unavailable",
			"Last known state · " + last + ". " + (run.exit?.reason ? run.exit.reason + " " : "") + "Reconnect to refresh.", headline.focus);
	} else if (run.currentEpoch !== false) {
		const extra = [
			!end && actions.length > 1 && (actions.length - 1) + " more waiting for you.",
			end && headline.tone !== "merged" && prs.filter(row => row.pr.state === "merged").map(row => row.name + " merged.").join(" "),
			end && actions.length && "You can still check the original request.",
		].filter(Boolean);
		if (extra.length) headline = { ...headline, reason: [headline.reason, ...extra].join(" ") };
	}
	const focus = headline.focus ?? (!end && !approval ? waiting[0] ?? ordered.find(c => !superseded(c.step) && !changedTarget(run, c.step!)) : undefined);
	const pins = focus?.step && targets(focus.step);
	const summary = prs.map(row => {
		const active = !end && !stale && !closed.has(row.pr.url);
		const sent = active && row.ci.tone === "failed" && row.sent;
		const reviewing = active && row.reviews.some(r => r.comparison === "matching" && r.status === "running" &&
			!currentPanels.some(p => p.split.review?.id === r.id && p.join.group?.joined));
		const highlighted = row.card === focus || focus?.review?.pr === row.pr.url || pins?.has(row.pr.url);
		const issue = active && row.merge !== focus ? mergeProblem(row) : undefined;
		const conflict = active && row.conflict !== headline.focus ? row.conflict : undefined;
		return { ...row, highlighted, sent, reviewing, issue, conflict };
	});
	return { prs: summary, actions, concurrent, queue, headline, focus, advice, approval };
}
