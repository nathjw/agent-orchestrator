import { isSessionLink } from "../../lib/session-links";
import { isWebLink } from "../../lib/external-link-policy";
import type { ActivityStatus, ConversationActivity, ConversationItem } from "../../types/conversation";

export type ActivityDisplayState = "running" | "success" | "failed" | "cancelled" | "recovered" | "pending";

export type ActivityDisplayDescriptor = {
	label: string;
	state: ActivityDisplayState;
	batchPolicy: "ordinary" | "boundary";
	href?: string;
	linkLabel?: "Open session" | "Open pull request";
	operationId?: string;
	ariaLabel: string;
};

const ACTION_LABELS = {
	"session.spawned": "Spawned an agent",
	"session.terminated": "Terminated an agent",
	"session.renamed": "Renamed a session",
	"session.restored": "Restored a session",
	"session.agent_switched": "Switched the agent",
	"pull_request.claimed": "Claimed a pull request",
	"pull_request.created": "Created a pull request",
} as const;

type AOActionName = keyof typeof ACTION_LABELS;

const ACTION_COUNTS = {
	"session.spawned": (count: number) => `Spawned ${count} agents`,
	"session.terminated": (count: number) => `Terminated ${count} agents`,
	"session.renamed": (count: number) => `Renamed ${count} sessions`,
	"session.restored": (count: number) => `Restored ${count} sessions`,
	"session.agent_switched": (count: number) => `Switched the agent ${count} times`,
	"pull_request.claimed": (count: number) => `Claimed ${count} pull requests`,
	"pull_request.created": (count: number) => `Created ${count} pull requests`,
} as const;

export function isAOActionName(value: string): value is AOActionName {
	return Object.prototype.hasOwnProperty.call(ACTION_LABELS, value);
}

export function aoActionName(activity: ConversationActivity): string {
	const action = activity.detail?.action;
	return typeof action === "string" ? action : "";
}

export function summarizeAOActions(activities: ConversationActivity[]): string {
	const names = activities.map(aoActionName);
	const action = names[0] ?? "";
	if (isAOActionName(action) && names.every((name) => name === action)) {
		if (names.length === 1) return ACTION_LABELS[action];
		return ACTION_COUNTS[action](names.length);
	}
	const counts = new Map<string, number>();
	for (const name of names) counts.set(name, (counts.get(name) ?? 0) + 1);
	const parts: string[] = [];
	const seen = new Set<string>();
	for (const name of names) {
		if (seen.has(name)) continue;
		seen.add(name);
		const count = counts.get(name) ?? 1;
		if (isAOActionName(name)) {
			parts.push(count === 1 ? ACTION_LABELS[name] : ACTION_COUNTS[name](count));
			continue;
		}
		parts.push(count === 1 ? "ao action" : `Performed ${count} ao actions`);
	}
	return parts.join(" · ");
}

export function describeConversationActivity(activity: ConversationActivity): ActivityDisplayDescriptor | undefined {
	if (activity.activityKind !== "ao_action") return undefined;
	const action = aoActionName(activity);
	const known = isAOActionName(action);
	const label = known ? ACTION_LABELS[action] : "ao action";
	const href = safeActionHref(activity.detail?.href);
	const state = displayState(activity.status);
	const operationId = text(activity.detail?.operationId);
	const ariaLabel = [label, statusLabel(state), text(activity.detail?.displayName)].filter(Boolean).join(", ");
	return {
		label,
		state,
		batchPolicy: "ordinary",
		href,
		linkLabel: href ? (isSessionLink(href) ? "Open session" : "Open pull request") : undefined,
		operationId,
		ariaLabel,
	};
}

export function isOrdinaryActivity(item: ConversationItem): boolean {
	return item.kind === "activity"
		&& item.activityKind !== "approval"
		&& item.activityKind !== "user_input"
		&& item.activityKind !== "error"
		&& item.activityKind !== "reasoning"
		&& item.detail?.event === undefined;
}

export function actionDetailLines(activity: ConversationActivity): string[] {
	const detail = activity.detail;
	if (!detail) return [];
	const lines: string[] = [];
	const previousName = text(detail.previousDisplayName);
	const name = text(detail.displayName);
	if (previousName && name && previousName !== name) lines.push(`${previousName} -> ${name}`);
	else if (name) lines.push(name);
	const previousHarness = text(detail.previousHarness);
	const harness = text(detail.harness);
	if (previousHarness && harness && previousHarness !== harness) lines.push(`${previousHarness} -> ${harness}`);
	else if (harness) lines.push(harness);
	const title = text(detail.prTitle);
	const number = typeof detail.prNumber === "number" && detail.prNumber > 0 ? `#${detail.prNumber}` : "";
	if (title || number) lines.push([number, title].filter(Boolean).join(" "));
	const descriptor = describeConversationActivity(activity);
	if (descriptor) lines.push(statusLabel(descriptor.state));
	const error = text(detail.error);
	if (error && detail.action === "session.agent_switched") {
		lines.push("Agent switch failed");
	} else if (error) lines.push(error);
	return lines;
}

function displayState(status: ActivityStatus): ActivityDisplayState {
	switch (status) {
		case "running":
			return "running";
		case "completed":
			return "success";
		case "failed":
			return "failed";
		case "cancelled":
			return "cancelled";
		case "recovered":
			return "recovered";
		case "pending":
		case "resolved":
			return "pending";
		default:
			return "pending";
	}
}

function statusLabel(state: ActivityDisplayState): string {
	switch (state) {
		case "running":
			return "Running";
		case "success":
			return "Completed";
		case "failed":
			return "Failed";
		case "cancelled":
			return "Cancelled";
		case "recovered":
			return "Recovered";
		case "pending":
			return "Pending";
		default:
			return "Pending";
	}
}

function safeActionHref(value: unknown): string | undefined {
	if (typeof value !== "string") return undefined;
	const href = value.trim();
	if (isSessionLink(href)) return href;
	if (!isWebLink(href)) return undefined;
	try {
		const url = new URL(href);
		if (url.protocol !== "https:" || url.username || url.password) return undefined;
		return url.toString();
	} catch {
		return undefined;
	}
}

function text(value: unknown): string {
	return typeof value === "string" ? value.trim() : "";
}
