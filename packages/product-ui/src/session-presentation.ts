import type {
	KanbanColumn,
	SessionActivity,
	SessionActivityState,
	SessionStatus,
	SessionStatusModel,
} from "./session-models";

export type AgentActivityView = {
	state: SessionActivityState;
	label: string;
	tone: string;
	dotClassName: string;
	indicatorClassName: string;
	breathe: boolean;
};

type AgentActivityBase = Omit<AgentActivityView, "indicatorClassName">;

const agentActivityBases: Record<SessionActivityState, AgentActivityBase> = {
	active: {
		state: "active",
		label: "Working",
		tone: "var(--color-status-working)",
		dotClassName: "bg-status-working",
		breathe: true,
	},
	idle: {
		state: "idle",
		label: "Idle",
		tone: "var(--color-status-idle)",
		dotClassName: "bg-status-idle",
		breathe: false,
	},
	waiting_input: {
		state: "waiting_input",
		label: "Input Needed",
		tone: "var(--color-status-needs-you)",
		dotClassName: "bg-status-needs-you",
		breathe: false,
	},
	blocked: {
		state: "blocked",
		label: "Awaiting Decision",
		tone: "var(--color-status-needs-you)",
		dotClassName: "bg-status-needs-you",
		breathe: false,
	},
	exited: {
		state: "exited",
		label: "Exited",
		tone: "var(--color-status-exited)",
		dotClassName: "bg-status-exited",
		breathe: false,
	},
	unknown: {
		state: "unknown",
		label: "Unknown",
		tone: "var(--color-status-unknown)",
		dotClassName: "bg-status-unknown",
		breathe: false,
	},
};

export function getAgentActivityView(activity?: SessionActivity | null): AgentActivityView {
	const state = activity?.state ?? "unknown";
	const view = agentActivityBases[state] ?? agentActivityBases.unknown;
	return {
		...view,
		indicatorClassName: `${view.dotClassName}${view.breathe ? " animate-status-pulse" : ""}`,
	};
}

export function isAgentActivityWorking(activity?: SessionActivity | null): boolean {
	return activity?.state === "active";
}

export type SessionStatusView = {
	label: string;
	className: string;
	/** Same tone as `className`, for surfaces that paint a dot instead of text. */
	dotClassName: string;
	cardClassName?: string;
};

const sessionStatusStyles: Record<SessionStatus, SessionStatusView> = {
	working: { label: "Working", className: "text-status-working", dotClassName: "bg-status-working" },
	idle: { label: "Idle", className: "text-status-idle", dotClassName: "bg-status-idle" },
	needs_input: { label: "Input needed", className: "text-status-needs-you", dotClassName: "bg-status-needs-you" },
	exited: { label: "Exited", className: "text-status-exited", dotClassName: "bg-status-exited" },
	no_signal: { label: "No signal", className: "text-status-unknown", dotClassName: "bg-status-unknown" },
	ci_failed: { label: "CI failed", className: "text-status-exited", dotClassName: "bg-status-exited" },
	changes_requested: { label: "Changes requested", className: "text-status-needs-you", dotClassName: "bg-status-needs-you" },
	commented: { label: "Commented", className: "text-status-in-review", dotClassName: "bg-status-in-review" },
	review_pending: { label: "Review pending", className: "text-status-in-review", dotClassName: "bg-status-in-review" },
	draft: { label: "Draft PR", className: "text-status-in-review", dotClassName: "bg-status-in-review" },
	pr_open: { label: "PR open", className: "text-status-in-review", dotClassName: "bg-status-in-review" },
	approved: { label: "Approved", className: "text-status-ready", dotClassName: "bg-status-ready" },
	mergeable: { label: "Ready", className: "text-status-ready", dotClassName: "bg-status-ready" },
	merged: { label: "Merged", className: "text-status-merged", dotClassName: "bg-status-merged" },
	terminated: {
		label: "Terminated",
		className: "text-status-terminated-foreground",
		dotClassName: "bg-status-terminated",
		cardClassName: "session-card-terminated",
	},
	unknown: { label: "Unknown status", className: "text-status-unknown", dotClassName: "bg-status-unknown" },
};

export function getSessionStatusView(status: SessionStatus): SessionStatusView {
	const normalizedStatus = sessionStatusStyles[status] ? status : "unknown";
	return sessionStatusStyles[normalizedStatus];
}

export type AttentionZone = "merge" | "action" | "pending" | "working" | "done";

export type AttentionZoneView = {
	zone: AttentionZone;
	label: string;
	glow: string;
	dot: string;
	dotGlow: boolean;
	titleClassName: string;
	dotClassName: string;
};

const attentionZoneBases: Record<AttentionZone, AttentionZoneView> = {
	working: {
		zone: "working",
		label: "Working",
		glow: "color-mix(in srgb, var(--color-status-working) 7%, transparent)",
		dot: "var(--color-status-working)",
		dotGlow: true,
		titleClassName: "text-status-working",
		dotClassName: "bg-status-working",
	},
	action: {
		zone: "action",
		label: "Needs you",
		glow: "color-mix(in srgb, var(--color-status-needs-you) 6%, transparent)",
		dot: "var(--color-status-needs-you)",
		dotGlow: true,
		titleClassName: "text-status-needs-you",
		dotClassName: "bg-status-needs-you",
	},
	pending: {
		zone: "pending",
		label: "In review",
		glow: "color-mix(in srgb, var(--color-status-in-review) 5%, transparent)",
		dot: "var(--color-status-in-review)",
		dotGlow: false,
		titleClassName: "text-status-in-review",
		dotClassName: "bg-status-in-review",
	},
	merge: {
		zone: "merge",
		label: "Ready to merge",
		glow: "color-mix(in srgb, var(--color-status-ready) 7%, transparent)",
		dot: "var(--color-status-ready)",
		dotGlow: true,
		titleClassName: "text-status-ready",
		dotClassName: "bg-status-ready",
	},
	done: {
		zone: "done",
		label: "Terminated",
		glow: "var(--color-overlay-faint)",
		dot: "var(--color-status-terminated)",
		dotGlow: false,
		titleClassName: "text-status-terminated-foreground",
		dotClassName: "bg-status-terminated",
	},
};

export const attentionZoneOrder: AttentionZone[] = ["merge", "action", "pending", "working", "done"];
export const boardAttentionZoneOrder: AttentionZone[] = ["working", "action", "pending", "merge"];

/**
 * Board lanes in delivery order: building -> validating -> in review ->
 * ready. The middle two are the same review-feedback loop seen from either
 * side: validating while AO turns it, in review while a person does.
 * `archive` is deliberately absent — terminated sessions render in the archive
 * sheet, not as a lane.
 */
export const boardKanbanColumnOrder: KanbanColumn[] = [
	"building",
	"validating",
	"needs_review",
	"ready",
];

export type KanbanColumnView = {
	column: KanbanColumn;
	label: string;
	glow: string;
	dot: string;
	dotGlow: boolean;
	titleClassName: string;
	dotClassName: string;
};

const kanbanColumnBases: Record<KanbanColumn, KanbanColumnView> = {
	building: {
		column: "building",
		label: "Building",
		glow: "color-mix(in srgb, var(--color-status-working) 7%, transparent)",
		dot: "var(--color-status-working)",
		dotGlow: true,
		titleClassName: "text-status-working",
		dotClassName: "bg-status-working",
	},
	validating: {
		column: "validating",
		label: "Validating",
		glow: "color-mix(in srgb, var(--color-status-validating) 5%, transparent)",
		dot: "var(--color-status-validating)",
		dotGlow: false,
		titleClassName: "text-status-validating",
		dotClassName: "bg-status-validating",
	},
	needs_review: {
		column: "needs_review",
		label: "In review",
		glow: "color-mix(in srgb, var(--color-status-in-review) 5%, transparent)",
		dot: "var(--color-status-in-review)",
		dotGlow: false,
		titleClassName: "text-status-in-review",
		dotClassName: "bg-status-in-review",
	},
	ready: {
		column: "ready",
		label: "Ready",
		glow: "color-mix(in srgb, var(--color-status-ready) 7%, transparent)",
		dot: "var(--color-status-ready)",
		dotGlow: true,
		titleClassName: "text-status-ready",
		dotClassName: "bg-status-ready",
	},
	archive: {
		column: "archive",
		label: "Archive",
		glow: "var(--color-overlay-faint)",
		dot: "var(--color-status-terminated)",
		dotGlow: false,
		titleClassName: "text-status-terminated-foreground",
		dotClassName: "bg-status-terminated",
	},
};

export function getKanbanColumnView(column: KanbanColumn): KanbanColumnView {
	return kanbanColumnBases[column];
}

export function attentionZone(input: SessionStatus | SessionStatusModel): AttentionZone {
	const status = typeof input === "string" ? input : input.status;
	switch (status) {
		case "merged":
		case "approved":
		case "mergeable":
			return "merge";
		case "terminated":
			return "done";
		case "needs_input":
		case "exited":
		case "no_signal":
		case "ci_failed":
		case "changes_requested":
		case "commented":
		case "unknown":
			return "action";
		case "review_pending":
		case "pr_open":
		case "draft":
			return "pending";
		case "working":
		case "idle":
			return "working";
	}
}

export function getAttentionZoneView(status: SessionStatus): AttentionZoneView {
	return getAttentionZoneViewForZone(attentionZone(status));
}

export function getAttentionZoneViewForZone(zone: AttentionZone): AttentionZoneView {
	return attentionZoneBases[zone];
}

export type SessionTimelinePillStatus = Extract<
	SessionStatus,
	"no_signal" | "ci_failed" | "changes_requested" | "commented"
>;

export type SessionTimelinePillView = {
	label: string;
	tone: string;
	breathe: boolean;
};

const sessionTimelinePillBases: Record<
	SessionTimelinePillStatus,
	SessionTimelinePillView
> = {
	no_signal: {
		label: "No Signal",
		tone: "var(--color-status-unknown)",
		breathe: false,
	},
	ci_failed: {
		label: "CI Failed",
		tone: "var(--color-status-exited)",
		breathe: false,
	},
	changes_requested: {
		label: "Changes Requested",
		tone: "var(--color-status-needs-you)",
		breathe: false,
	},
	commented: {
		label: "Commented",
		tone: "var(--color-status-in-review)",
		breathe: false,
	},
};

export function getSessionTimelinePillView(status: SessionTimelinePillStatus): SessionTimelinePillView {
	return sessionTimelinePillBases[status];
}

export function isSessionIdle(session: SessionStatusModel): boolean {
	return session.status === "idle";
}
