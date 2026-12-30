import {
	canForce, interruptedInstalled, matchesTarget, validUpdate, type UpdateStatus,
} from "../../frontend/src/api/daemon-updates";
import { HostError, type PairedClient, type UpdateDecision, type WriteGuard } from "./client";
import { messages, type Host } from "./hosts";

type Force = Extract<UpdateDecision, { action: "force" }>;
type Attempt = { decision: Force; selection: UpdateStatus };
type Target = { tag: string; requestId: string; finishedAt: number };
type Problem = "offline" | "identity" | "access" | "unsupported" | "unavailable" | "invalid" | { reconnectError: string };
type Feedback = "changed" | "unconfirmed" | "retry" | "verified" | "unverified" | "checkFailed";
export interface UpdateView {
	status?: UpdateStatus;
	expected?: string;
	fresh: boolean;
	problem?: Problem;
	feedback?: Feedback;
	sending?: UpdateDecision["action"];
	opener?: HTMLElement;
	manage?: () => void;
	review?: UpdateStatus;
	expired?: boolean;
}

function valid(status: UpdateStatus) {
	return status && validUpdate(status) && typeof status.hostId === "string" && /^[!-~]{1,256}$/.test(status.hostId) &&
		status.hostId !== "local" && (!status.offeredTag || status.offeredTag.length < 160 &&
			/^v(0|[1-9]\d*)(\.(0|[1-9]\d*)){2}$/.test(status.offeredTag)) &&
		(!status.forceToken || /^[!-~]{1,256}$/.test(status.forceToken)) &&
		(!status.requestId || /^[a-zA-Z0-9_.:-]{1,128}$/.test(status.requestId)) &&
		(status.mode === "pinned" || !!status.installedTag.trim()) &&
		(status.phase === "idle" || !!status.offeredTag && !!status.requestId) &&
		(!status.lastResult || ["ready", "rolled-back", "rejected", "interrupted", "recovery-required",
			"verification-failed", "submission-failed", "cancelled", "failed"].includes(status.lastResult)) &&
		[status.checkedAt, status.finishedAt, status.hostTime, status.decisionAt, status.idleCheckedAt, status.nextIdleRetryAt,
			status.waitingSince, status.nextCheckAt].every(time => time === undefined || Number.isSafeInteger(time) && time >= 0);
}

function problem(error: unknown): Problem {
	if (error instanceof HostError) {
		if (error.failure === "IDENTITY" || error.status === 421) return "identity";
		if (error.status === 401 || error.status === 403 || error.failure === "STORAGE") return "access";
		if (error.failure === "MALFORMED" || error.failure === "LIMIT") return "invalid";
		if (error.unsupported || error.status === 404 || error.status === 426) return "unsupported";
		if (error.failure === "OFFLINE") return "offline";
	}
	return "unavailable";
}

function disconnected(status: Host["status"], retryBlocked: boolean): Problem {
	if (status === "IDENTITY") return "identity";
	if (status === "REVOKED" || status === "DENIED") return "access";
	if (status === "INCOMPATIBLE") return "unsupported";
	if (status !== "ONLINE" && status !== "OFFLINE") return { reconnectError: messages[status] };
	if (retryBlocked) return { reconnectError: "Check the host connection and daemon version before retrying." };
	return "offline";
}

// Pending, deferred and preparing can all describe the same transaction.
// Routine clock, blocker, policy and project changes aren't new selections.
function sameSelection(a: UpdateStatus, b: UpdateStatus) {
	return a.hostId === b.hostId && a.mode === b.mode && a.installedTag === b.installedTag &&
		a.offeredTag === b.offeredTag && a.requestId === b.requestId && a.waitingSince === b.waitingSince &&
		a.forceToken === b.forceToken && canForce(b);
}

export function canCheck(s: UpdateStatus) {
	return s.mode !== "pinned" && s.phase === "idle" && s.checkState === "idle" && !s.forced;
}

// One instance per selected saved connection, above both destinations. Nothing
// here is checkpointed. Only a dispatched, unresolved force retains a retry ID.
export class UpdateObserver {
	private view: UpdateView = { fresh: false };
	private listeners = new Set<() => void>();
	private client?: PairedClient;
	private visible = false;
	private timer?: ReturnType<typeof setTimeout>;
	private flight?: AbortController;
	private submitted = false;
	private refreshAfterPost = false;
	private polls = 0;
	private attempt?: Attempt;
	private target?: Target;
	private identity?: string;

	constructor(readonly handle: string) {}

	snapshot = () => this.view;
	subscribe = (listener: () => void) => {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	};
	private publish(change: Partial<UpdateView>) {
		this.view = { ...this.view, ...change };
		for (const listener of this.listeners) listener();
	}

	private stop() {
		clearTimeout(this.timer);
		this.flight?.abort();
		this.flight = undefined;
		this.submitted = this.refreshAfterPost = false;
	}
	private fail(reason: Problem) {
		const lost = reason === "identity" || reason === "access";
		if (lost) this.attempt = this.target = undefined;
		this.publish({ problem: reason, fresh: false, review: undefined, sending: undefined,
			...(lost && { status: undefined, feedback: undefined, expected: undefined }),
			...(this.attempt && { feedback: "unconfirmed" }) });
	}

	bind(client: PairedClient | undefined, status: Host["status"], retryBlocked = false) {
		const sync = () => {
			this.stop();
			this.client = client?.scope.handle === this.handle && client.writable && status === "ONLINE" ? client : undefined;
			if (!this.client) {
				this.fail(disconnected(status, retryBlocked));
			} else {
				this.publish({ fresh: false, sending: undefined, review: undefined });
				if (this.visible || this.view.opener) void this.load();
			}
		};
		const unsubscribe = client?.observeReadiness(sync);
		sync();
		return () => {
			unsubscribe?.();
			this.stop();
			this.client = undefined;
		};
	}

	entry() {
		this.visible = true;
		if (!this.view.opener) this.readVisible();
		return () => {
			this.visible = false;
			if (!this.view.opener && !this.submitted) this.stop();
		};
	}
	private readVisible() {
		if (this.submitted) this.refreshAfterPost = true;
		else void this.load();
	}
	open(opener: HTMLElement, manage?: () => void) {
		if (this.view.opener) return;
		this.polls = 0;
		this.publish({ opener, manage, fresh: false, expired: false });
		this.readVisible();
	}
	close = () => {
		// Cancel reads and queued decisions. Leave a dispatched POST alone,
		// including when the user navigates away from both entries.
		if (!this.submitted) this.stop();
		this.refreshAfterPost = false;
		this.publish({ opener: undefined, manage: undefined, review: undefined,
			sending: this.submitted ? this.view.sending : undefined,
			feedback: this.attempt && !this.submitted ? "unconfirmed" : undefined });
	};
	cancel = () => {
		if (this.view.sending) this.stop();
		this.publish({ review: undefined, sending: undefined });
		this.schedule();
	};
	refresh = (inspect = false) => {
		if (this.view.sending || !this.view.opener || this.submitted) return;
		this.polls = 0;
		void this.load(undefined, inspect);
	};
	review = (status: UpdateStatus) => {
		if (!this.available(status) || !canForce(status) || this.view.review) return;
		this.publish({ review: status });
	};
	private available(status: UpdateStatus) {
		return this.client?.writable && this.view.opener && this.view.status === status && this.view.fresh &&
			!this.view.sending && !this.submitted && !document.hidden;
	}
	check = (status: UpdateStatus) => {
		if (!this.available(status) || !canCheck(status) || this.attempt || this.view.review) return;
		void this.load({ action: "check", requestId: crypto.randomUUID() });
	};
	confirm = (review: UpdateStatus) => {
		const status = this.view.status;
		if (!status || !this.available(status) || this.view.review !== review || !sameSelection(review, status)) return;
		void this.load(this.attempt?.decision ?? { action: "force", requestId: crypto.randomUUID(),
			offeredTag: review.offeredTag, forceToken: review.forceToken! });
	};

	private validate(status: UpdateStatus) {
		if (!valid(status)) throw new HostError("getDaemonUpdate", 0, undefined, undefined, "MALFORMED");
		if (this.identity && status.hostId !== this.identity) throw new HostError("getDaemonUpdate", 421);
		this.identity = status.hostId;
	}

	private accept(status: UpdateStatus, decision?: UpdateDecision) {
		const { review, feedback } = this.view;
		const changed = review && !sameSelection(review, status);
		let next: Feedback | undefined = changed ? "changed" : feedback;
		if (next === "checkFailed" && status.checkedAt > (this.view.status?.checkedAt ?? 0)) next = undefined;
		if (this.attempt) {
			const { selection, decision: force } = this.attempt;
			if (status.requestId === force.requestId) {
				this.target = { tag: force.offeredTag, requestId: force.requestId, finishedAt: selection.finishedAt };
				this.attempt = undefined;
				next = undefined;
			} else if (sameSelection(selection, status)) {
				// An older pending request does not acknowledge the escalation.
				next = "retry";
			} else {
				this.attempt = this.target = undefined;
				next = "changed";
			}
		}
		let expected = this.view.expected;
		if (status.phase !== "idle") {
			// Show independent host activity, but only a matching phone decision
			// above can establish a target for verification.
			expected = this.target?.tag ?? status.offeredTag;
			if (next === "verified" || next === "unverified") next = undefined;
		} else if (this.target) {
			const { tag, requestId, finishedAt } = this.target;
			expected = tag;
			const completed = status.finishedAt > finishedAt && status.requestId === requestId;
			if (completed && status.lastResult === "ready" && matchesTarget(status, tag)) next = "verified";
			else if (interruptedInstalled(status, tag) || completed && status.lastResult && status.lastResult !== "ready") next = undefined;
			else next = "unverified";
			this.target = undefined;
		} else if (next === "verified" && (!matchesTarget(status, expected) || status.lastResult !== "ready" ||
			status.finishedAt !== this.view.status?.finishedAt || status.requestId !== this.view.status?.requestId)) {
			next = undefined;
		}
		if (decision?.action === "check") next = undefined;
		this.publish({ status, fresh: true, problem: this.client?.updateDecisionsUnavailable ? "unsupported" : undefined,
			feedback: next, expired: false,
			expected, review: changed || decision ? undefined : review, sending: undefined });
	}

	private schedule() {
		clearTimeout(this.timer);
		const { opener, status, problem, sending } = this.view;
		if (!opener || !this.client || sending || problem && problem !== "unavailable") return;
		if (this.polls >= 90) {
			this.publish({ fresh: false, expired: true, review: undefined });
			return;
		}
		const busy = status && (status.phase !== "idle" || status.checkState === "checking");
		this.timer = setTimeout(() => {
			this.polls++;
			void this.load();
		}, problem ? 5000 : busy ? 2000 : 15000);
	}

	private async load(decision?: UpdateDecision, inspect = false) {
		const client = this.client;
		if (!client?.writable || document.hidden) return;
		this.stop();
		const controller = this.flight = new AbortController();
		const signal = controller.signal;
		const current = () => this.flight === controller && this.client === client && client.writable && !document.hidden;
		const timeout = setTimeout(() => controller.abort(), 15_000);
		const selection = this.view.status;
		if (decision) {
			this.polls = 0;
			this.publish({ sending: decision.action, feedback: undefined });
		}
		let refresh = false;
		try {
			// Re-read before a user decision. The server also consumes the token
			// atomically, covering the interval between this read and the POST.
			const read = await client.read("getDaemonUpdate", inspect ? { inspect: "1" } : {}, signal);
			if (!current()) return;
			this.validate(read.body);
			if (!decision || !selection || read.body.checkState === "checking" ||
				(decision.action === "check" ? !canCheck(read.body) : !sameSelection(selection, read.body))) {
				this.accept(read.body);
				return;
			}
			// A project guard would invalidate a host decision on unrelated
			// workspace events. Keep the same native generation and feed epoch.
			const guard: WriteGuard = { signal: client.signal, continuity: client.continuity,
				current, dispose() {} };
			const response = await client.write("requestDaemonUpdate", decision, guard, signal, () => {
				this.submitted = true;
				if (decision.action === "force") this.attempt = { decision, selection };
				this.publish({ review: undefined });
			});
			if (!current()) return;
			this.validate(response.body);
			this.accept(response.body, decision);
		} catch (error) {
			if (!current()) return;
			if (this.submitted && error instanceof HostError && [400, 409].includes(error.status)) {
				// A racing completion of the previous wait doesn't acknowledge a rejected escalation.
				this.attempt = this.target = undefined;
				this.publish({ fresh: false, sending: undefined, review: undefined, feedback: "changed" });
				refresh = !!this.view.opener || this.visible;
			} else {
				this.fail(problem(error));
				if (decision?.action === "check") this.publish({ feedback: "checkFailed" });
			}
		} finally {
			clearTimeout(timeout);
			if (current()) {
				this.flight = undefined;
				this.submitted = false;
				refresh ||= this.refreshAfterPost && !!(this.visible || this.view.opener);
				this.refreshAfterPost = false;
				if (refresh) void this.load();
				else this.schedule();
			}
		}
	}
}
