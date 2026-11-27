import { cleanup, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { WorkspaceSession, WorkspaceSummary } from "../../renderer/types/workspace";
import type { NotificationDTO } from "../../renderer/lib/notifications";
import type { NotificationCenter } from "../../renderer/components/NotificationCenter";
import { ThinNotifications } from "./NotificationNavigation";

const workspaces = vi.hoisted(() => ({ data: [] as WorkspaceSummary[], loadedSessionHostIds: ["host-a"], failedHostIds: [] as string[] }));
vi.mock("../../renderer/hooks/useWorkspaceQuery", () => ({ useRemoteWorkspaces: () => workspaces }));
const inbox = vi.hoisted(() => ({ unreadCount: 0, unreadNotifications: [] as (NotificationDTO & { hostId?: string })[], loadFailed: false }));
vi.mock("../../renderer/components/NotificationCenter", () => ({
	NotificationCenter: ({ renderSidebarTrigger }: ComponentProps<typeof NotificationCenter>) => renderSidebarTrigger!(inbox),
}));
afterEach(() => { cleanup(); inbox.unreadCount = 0; inbox.unreadNotifications = []; inbox.loadFailed = false; workspaces.data = []; workspaces.loadedSessionHostIds = ["host-a"]; workspaces.failedHostIds = []; });

function notification(type: NotificationDTO["type"], overrides: Partial<NotificationDTO & { hostId: string }> = {}): NotificationDTO & { hostId?: string } {
	return { id: type, type, hostId: "host-a", reviewAutoInject: type === "review_changes_requested" ? true : undefined, title: "Update", body: "", prUrl: "", projectId: "project", sessionId: "session",
		status: "unread", createdAt: "2026-11-27T00:00:00Z", target: { kind: "session", sessionId: "session" }, ...overrides };
}

function workspace(overrides: Partial<WorkspaceSession> = {}, hostId = "host-a"): WorkspaceSummary {
	return { id: "project", name: "Project", path: "/project", hostId, sessions: [{ id: "session", workspaceId: "project", workspaceName: "Project", prs: [],
		title: "Worker", provider: "codex", status: "idle", statusReadiness: "ready", kanbanColumn: "validating",
		autoInjectReview: true, activity: { state: "idle", lastActivityAt: "2026-11-27T00:00:00Z" }, updatedAt: "2026-11-27T00:00:00Z", ...overrides }] };
}

it.each([false, true])("keeps an old manual result urgent after feedback is enabled, alongside a later automatic result (compact: %s)", (compact) => {
	workspaces.data = [workspace({ autoInjectReview: false })];
	const manual = notification("review_changes_requested", { id: "old-manual", reviewAutoInject: false });
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [manual];
	const { rerender } = render(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
	workspaces.data = [workspace()];
	rerender(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
	const automatic = notification("review_changes_requested", { id: "new-automatic", reviewAutoInject: true });
	inbox.unreadCount = 2;
	inbox.unreadNotifications = [manual, automatic];
	rerender(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 2 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [automatic];
	rerender(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread" })).not.toHaveAttribute("data-notification-attention");
});

it("keeps unknown result eligibility urgent even when the worker currently accepts feedback", () => {
	workspaces.data = [workspace()];
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification("review_changes_requested", { reviewAutoInject: undefined })];
	render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
});

it.each([
	["disabled feedback", { autoInjectReview: false }],
	["unknown feedback policy", { autoInjectReview: undefined }],
	["blocked worker", { activity: { state: "blocked", lastActivityAt: "" } }],
	["waiting for input", { activity: { state: "waiting_input", lastActivityAt: "" } }],
	["exited worker", { activity: { state: "exited", lastActivityAt: "" } }],
	["unknown activity", { activity: undefined }],
	["terminated worker", { isTerminated: true }],
	["resume required", { needsResume: true }],
	["locked worker", { taskAgentLocked: true }],
	["archived worker", { taskAgentArchived: true }],
	["stop pending", { taskAgentStopPending: true }],
	["interrupted worker", { displayStatus: "Interrupted" }],
	["no runtime signal", { displayStatus: "No signal" }],
	["review failure", { displayStatus: "Review failed" }],
	["cancelled review", { displayStatus: "Review cancelled" }],
	["unavailable status", { statusReadiness: "unavailable" }],
	["checking status", { statusReadiness: "checking" }],
	["failed startup", { provisionState: "failed" }],
	["manual review follow-up", { kanbanColumn: "needs_review", autoInjectReview: false }],
] satisfies [string, Partial<WorkspaceSession>][])("keeps review findings urgent with %s", (_name, overrides) => {
	workspaces.data = [workspace(overrides)];
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification("review_changes_requested")];
	render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
});

it.each(["active", "idle"] as const)("keeps an automatically handled review routine while the worker is %s", (state) => {
	workspaces.data = [workspace({ activity: { state, lastActivityAt: "" }, kanbanColumn: "ready" })];
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification("review_changes_requested")];
	render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread" })).not.toHaveAttribute("data-notification-attention");
});

it("uses the notification's own host and restores attention when its worker stops or becomes unavailable", () => {
	workspaces.data = [workspace({}, "host-b"), workspace()];
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification("review_changes_requested")];
	const { rerender } = render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread" })).not.toHaveAttribute("data-notification-attention");
	workspaces.data = [workspace({}, "host-b"), workspace({ autoInjectReview: false })];
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button")).toHaveAttribute("data-notification-attention", "true");
	workspaces.data = [workspace()];
	workspaces.failedHostIds = ["host-a"];
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button")).toHaveAttribute("data-notification-attention", "true");
	workspaces.failedHostIds = [];
	workspaces.loadedSessionHostIds = [];
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button")).toHaveAttribute("data-notification-attention", "true");
});

it.each(["needs_input", "ready_to_merge", "review_changes_requested", "work_queue_start_failed", "work_queue_failed"] as const)("calls attention to unread %s, then quiets when seen or resolved", (type) => {
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification(type)];
	const { rerender } = render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
	expect(screen.queryByText("Needs attention")).toBeNull();
	expect(document.querySelector(".motion-safe\\:animate-pulse")).not.toBeNull();
	inbox.unreadNotifications = [notification(type, { resolvedAt: "2026-11-27T01:00:00Z" })];
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button")).not.toHaveAttribute("data-notification-attention");
	expect(screen.getByText("1")).toBeVisible();
	inbox.unreadCount = 0;
	inbox.unreadNotifications = [notification(type, { status: "read" })];
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications" })).not.toHaveAttribute("data-notification-attention");
	expect(screen.queryByText("Needs attention")).toBeNull();
});

it.each(["pr_merged", "pr_closed_unmerged", "review_completed"] as const)("shows only a count for %s", (type) => {
	inbox.unreadCount = 120;
	inbox.unreadNotifications = [notification(type)];
	render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, 120 unread" })).not.toHaveAttribute("data-notification-attention");
	expect(screen.getByText("99+")).toBeVisible();
	expect(screen.queryByText("Needs attention")).toBeNull();
	expect(document.querySelector(".motion-safe\\:animate-pulse")).toBeNull();
});

it.each([false, true])("keeps review findings routine alongside a real input request (compact: %s)", (compact) => {
	workspaces.data = [workspace()];
	inbox.unreadCount = 2;
	inbox.unreadNotifications = [notification("review_changes_requested"), notification("needs_input")];
	const { rerender } = render(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 2 unread, 1 item needs your attention" })).toHaveAttribute("data-notification-attention", "true");
	inbox.unreadCount = 1;
	inbox.unreadNotifications = [notification("review_changes_requested")];
	rerender(<ThinNotifications compact={compact} />);
	expect(screen.getByRole("button", { name: "Notifications, 1 unread" })).not.toHaveAttribute("data-notification-attention");
	expect(screen.getByText("1")).toBeVisible();
	expect(screen.queryByText("Needs attention")).toBeNull();
	expect(document.querySelector(".motion-safe\\:animate-pulse")).toBeNull();
});

it("keeps an empty inbox available and calls attention to load failures until recovery", () => {
	const { rerender } = render(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications" })).toBeEnabled();
	inbox.loadFailed = true;
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button", { name: "Notifications, Could not load notifications" })).toHaveAttribute("data-notification-attention", "true");
	expect(screen.getByRole("button")).toHaveAttribute("title", "Notifications, Could not load notifications");
	expect(screen.queryByText("Inbox unavailable")).toBeNull();
	inbox.loadFailed = false;
	rerender(<ThinNotifications />);
	expect(screen.getByRole("button")).not.toHaveAttribute("data-notification-attention");
});

it("retains the count and accessible attention cue in the collapsed rail", () => {
	inbox.unreadCount = 2;
	inbox.unreadNotifications = [notification("needs_input"), notification("ready_to_merge")];
	render(<ThinNotifications compact />);
	expect(screen.getByRole("button", { name: "Notifications, 2 unread, 2 items need your attention" })).toHaveAttribute("data-notification-attention", "true");
	expect(screen.getByText("2")).toBeVisible();
	expect(screen.queryByText("Notifications")).toBeNull();
});
