import type { components } from "../../api/schema";
import { clientForHost, connectedHost, connectionRevisionForHost } from "../../renderer/lib/host-clients";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";

export type UpdateBlocker = components["schemas"]["DaemonUpdateBlocker"];
export type UpdateStatus = components["schemas"]["DaemonUpdateStatus"];
type Decision = components["schemas"]["DaemonUpdateRequest"];
export type DaemonHost = RemoteHost & { updates?: DaemonUpdates; revision?: number };

const path = "/api/v1/daemon-update";
export const unavailable = "Update status unavailable. Check the host connection and retry.";
export const incompatible = "Incompatible API. Update the desktop and daemon to compatible versions.";
export const identityChanged = "Host identity changed. Check the address before reconnecting.";
export const unauthorized = "Daemon updates require a paired device. Edit this host to pair again.";

function failure(status: number) {
	switch (status) {
		case 401:
		case 403: return unauthorized;
		case 404:
		case 405: return "This daemon has no update API. Upgrade it on the host.";
		case 426: return incompatible;
		case 503: return "Update service unavailable. Check the daemon on the host.";
		default: return unavailable;
	}
}

function validBlocker(row: UpdateBlocker) {
	return row && typeof row.kind === "string" && Number.isFinite(row.evaluatedAt) &&
		(row.terminated === undefined || typeof row.terminated === "boolean") &&
		(row.omitted === undefined || Number.isSafeInteger(row.omitted) && row.omitted >= 0) &&
		[row.id, row.state, row.probe, row.projectId, row.sessionId, row.sessionState, row.lifecycle, row.reviewId,
			row.reviewerState, row.harness, row.turnId, row.turnState, row.itemId, row.itemState]
			.every(value => value === undefined || typeof value === "string");
}

export function canForce(status: UpdateStatus) {
	return Boolean(status.forceToken && status.offeredTag && !status.forced && status.mode !== "pinned" &&
		["idle", "pending", "deferred", "preparing"].includes(status.phase));
}

export function waitingForIdle(status: UpdateStatus) {
	return !status.forced && (status.phase === "pending" || status.phase === "deferred");
}

const longWaitThresholdMs = 15 * 60_000;

// Both timestamps come from this daemon. Decisions, inspections and even
// the force token can change during one request without resetting its age.
export function longWaitMs(status: UpdateStatus): number | undefined {
	const { requestId, waitingSince, hostTime, decisionAt, idleCheckedAt } = status;
	if (!waitingForIdle(status) || !canForce(status) || !requestId ||
		!waitingSince || waitingSince < 0 || !hostTime ||
		(decisionAt ?? 0) > hostTime || (idleCheckedAt ?? 0) > hostTime) return undefined;
	const duration = hostTime - waitingSince;
	return duration >= longWaitThresholdMs ? duration : undefined;
}

function valid(status: UpdateStatus) {
	return ["systemd", "pinned"].includes(status.mode) &&
		["idle", "pending", "deferred", "preparing", "switching"].includes(status.phase) &&
		typeof status.installedTag === "string" && typeof status.offeredTag === "string" &&
		(status.forced === undefined || typeof status.forced === "boolean") &&
		(status.canCancel === undefined || typeof status.canCancel === "boolean") &&
		typeof status.autoUpdateWhenIdle === "boolean" && typeof status.automatic === "boolean" &&
		(status.checkState === undefined || ["idle", "checking"].includes(status.checkState)) &&
		[status.nextCheckAt, status.waitingSince, status.decisionAt, status.hostTime, status.idleCheckedAt, status.nextIdleRetryAt]
			.every(value => value === undefined || Number.isFinite(value)) &&
		(status.blockers === undefined || Array.isArray(status.blockers) && status.blockers.every(validBlocker)) &&
		Number.isFinite(status.checkedAt) && Number.isFinite(status.finishedAt) &&
		[status.reason, status.checkError, status.forceToken, status.lastFailure, status.requestId, status.lastTag, status.lastResult]
			.every(value => value === undefined || typeof value === "string");
}

type Snapshot = {
	status?: UpdateStatus;
	error?: string;
	feedback?: "rejected" | Exclude<Decision["action"], "check">;
	sending?: boolean;
	fresh?: boolean;
	expected?: string;
	completed?: boolean;
};

/** One observer per saved address. Settings and the shell share a single poll
	* and decision, even while another host is selected or the dialog is closed. */
export class DaemonUpdates {
	private state: Snapshot = {};
	private listeners = new Set<() => void>();
	private timer?: number;
	private revision?: number;
	private flight?: AbortController;
	private uncertain?: Decision & { action: Exclude<Decision["action"], "check"> };

	constructor(private hostId: string, private url: string) {}

	snapshot = () => this.state;
	subscribe = (listener: () => void) => {
		this.listeners.add(listener);
		return () => { this.listeners.delete(listener); };
	};

	private publish(state: Snapshot) {
		this.state = state;
		for (const listener of this.listeners) listener();
	}

	watch(revision: number) {
		this.revision = revision;
		this.publish({ ...this.state, fresh: false, sending: false, error: undefined });
		void this.load();
		return () => {
			this.revision = undefined;
			this.publish({ ...this.state, fresh: false });
			window.clearTimeout(this.timer);
			this.flight?.abort();
		};
	}

	private connected() {
		return this.revision === connectionRevisionForHost(this.hostId) && connectedHost(this.hostId)?.url === this.url;
	}

	request(action: Decision["action"], displayed: UpdateStatus) {
		const { status, sending, fresh } = this.state;
		if (!fresh || sending || status !== displayed || !this.connected() ||
			status.mode === "pinned" || status.phase === "switching") return;
		if (action === "check") {
			if (this.uncertain || status.phase !== "idle" || status.checkState !== "idle") return;
			this.publish({ ...this.state, sending: true, feedback: undefined });
			void this.load({ hostId: this.hostId, action, offeredTag: "", requestId: crypto.randomUUID() });
			return;
		}
		if (action === "apply" && (status.phase !== "idle" || !status.offeredTag)) return;
		if (action === "force" && !canForce(status)) return;
		if (action === "cancel" && (!status.canCancel || !status.forceToken)) return;
		const offeredTag = status.offeredTag;
		const previous = this.uncertain;
		if (previous && (previous.action !== action || previous.offeredTag !== offeredTag)) return;
		const body = previous ?? {
			hostId: this.hostId, action, offeredTag, requestId: crypto.randomUUID(),
			...((action === "force" || action === "cancel") && { forceToken: status.forceToken }),
		};
		this.uncertain = body;
		this.publish({ ...this.state, sending: true, feedback: undefined });
		void this.load(body);
	}

	refresh = () => {
		if (!this.state.sending && this.connected()) void this.load(undefined, true);
	};

	// A lost reply may already have committed. Only an explicit retry replays
	// the decision, and only while the same action and offer still apply.
	private accept(data: UpdateStatus, acknowledged: boolean) {
		const pending = this.uncertain;
		const active = data.phase !== "idle";
		const applied = (pending?.action === "apply" || pending?.action === "force") && data.requestId === pending.requestId;
		if (pending) {
			// A pre-existing pending request does not acknowledge a lost escalation.
			const resolved = pending.action === "force" || pending.action === "cancel" ? applied || pending.forceToken !== data.forceToken
				: pending.action === "apply" ? applied || active
				: data.autoUpdateWhenIdle === (pending.action === "enable-auto");
			if (acknowledged || resolved || pending.offeredTag !== data.offeredTag) this.uncertain = undefined;
		}

		// lastResult is historical even during a new attempt. Keep the observed
		// target across a disconnect and only announce a newly finished attempt.
		const previous = this.state.status;
		const changed = previous && previous.finishedAt !== data.finishedAt;
		const completed = !active && Boolean(data.lastResult && (changed || applied || this.state.completed));
		let expected = data.lastTag;
		if (applied) expected = pending.offeredTag;
		else if (previous && previous.phase !== "idle") expected = previous.offeredTag;
		else if (!changed && this.state.expected) expected = this.state.expected;

		this.publish({
			status: data, fresh: true, completed,
			expected: active ? data.offeredTag : expected,
			feedback: this.uncertain?.action ?? (this.state.feedback === "rejected" && !this.state.fresh ? "rejected" : undefined),
		});
	}

	private fail(error: string) {
		this.publish({ ...this.state, sending: false, fresh: false, error });
	}

	private async load(body?: Decision, inspect = false) {
		window.clearTimeout(this.timer);
		this.flight?.abort();
		const flight = new AbortController();
		this.flight = flight;
		const signal = AbortSignal.any([flight.signal, AbortSignal.timeout(12_000)]);
		const current = () => !flight.signal.aborted && this.connected();
		let delay = 15_000;
		try {
			const client = clientForHost(this.hostId);
			const { data, response } = body
				? await client.POST(path, { body, signal })
				: await client.GET(path, { signal, cache: "no-store", params: inspect ? { query: { inspect: "1" } } : undefined });
			if (!current()) return;
			if (!response.ok) {
				if (body && response.status < 500) this.uncertain = undefined;
				if (body && (response.status === 409 || response.status === 400)) {
					this.publish({ ...this.state, sending: false, fresh: false, feedback: "rejected" });
					delay = 0;
					return;
				}
				this.fail(failure(response.status));
				if ([401, 403, 404, 405, 426].includes(response.status)) delay = 300_000;
				return;
			}
			if (!data || data.hostId !== this.hostId || !valid(data)) {
				this.fail(data?.hostId && data.hostId !== this.hostId ? identityChanged : incompatible);
				return;
			}
			this.accept(data, Boolean(body));
			delay = data.phase !== "idle" || body ? 2_000 : 30_000;
		} catch {
			if (current()) this.fail(unavailable);
		} finally {
			if (current()) this.timer = window.setTimeout(() => { if (this.connected()) void this.load(); }, delay);
		}
	}
}
