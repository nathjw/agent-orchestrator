import { cleanup, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { NotificationDTO } from "../../renderer/lib/notifications";
import type { NotificationCenter } from "../../renderer/components/NotificationCenter";
import { ThinNotifications } from "./NotificationNavigation";

const inbox = vi.hoisted(() => ({ unreadCount: 0, unreadNotifications: [] as NotificationDTO[], loadFailed: false }));
vi.mock("../../renderer/components/NotificationCenter", () => ({
	NotificationCenter: ({ renderSidebarTrigger }: ComponentProps<typeof NotificationCenter>) => renderSidebarTrigger!(inbox),
}));
afterEach(() => { cleanup(); inbox.unreadCount = 0; inbox.unreadNotifications = []; inbox.loadFailed = false; });

function notification(type: NotificationDTO["type"], overrides: Partial<NotificationDTO> = {}): NotificationDTO {
	return { id: type, type, title: "Update", body: "", prUrl: "", projectId: "project", sessionId: "session",
		status: "unread", createdAt: "2026-11-27T00:00:00Z", target: { kind: "session", sessionId: "session" }, ...overrides };
}

it.each(["needs_input", "ready_to_merge", "review_changes_requested", "work_queue_start_failed"] as const)("calls attention to unread %s, then quiets when seen or resolved", (type) => {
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
