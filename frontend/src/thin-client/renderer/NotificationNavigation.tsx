import { Bell, BellRing, CircleAlert } from "../../renderer/components/app-icons";
import type { ComponentProps } from "react";
import { NotificationCenter } from "../../renderer/components/NotificationCenter";
import { NAV_ROW_CLASS, SIDEBAR_ROW_CLASS } from "../../renderer/components/SidebarNavigation";
import type { NotificationDTO } from "../../renderer/lib/notifications";
import { cn } from "../../renderer/lib/utils";

function notificationNeedsAttention(notification: NotificationDTO): boolean {
	return notification.status === "unread" && !notification.resolvedAt && (
		notification.type === "needs_input" || notification.type === "ready_to_merge" ||
		notification.type === "review_changes_requested" || notification.type === "work_queue_start_failed"
	);
}

/** One host-scoped inbox, available on every thin-client page. */
export function ThinNotifications({ compact = false, onOpenSession, onOpenQueue }: {
	compact?: boolean;
	onOpenSession?: ComponentProps<typeof NotificationCenter>["onOpenSession"];
	onOpenQueue?: ComponentProps<typeof NotificationCenter>["onOpenQueue"];
}) {
	return <NotificationCenter onOpenSession={onOpenSession} onOpenQueue={onOpenQueue} renderSidebarTrigger={({ unreadCount, unreadNotifications, loadFailed }) => {
		const attentionCount = unreadNotifications.filter(notificationNeedsAttention).length;
		const attention = attentionCount > 0 || loadFailed;
		const detail = loadFailed ? "Could not load notifications" : attentionCount > 0
			? `${attentionCount} ${attentionCount === 1 ? "item needs" : "items need"} your attention` : "";
		const label = ["Notifications", unreadCount > 0 ? `${unreadCount} unread` : "", detail].filter(Boolean).join(", ");
		const Icon = loadFailed ? CircleAlert : attention ? BellRing : Bell;
		return <button type="button" aria-label={label} title={label}
			data-notification-attention={attention || undefined}
			className={cn(NAV_ROW_CLASS, SIDEBAR_ROW_CLASS,
				"relative flex w-full items-center text-left focus-visible:outline-2 focus-visible:outline-ring",
				compact ? "size-8 justify-center p-0" : "px-2.5",
				attention && "bg-warning/15 text-warning ring-1 ring-inset ring-warning/40 hover:bg-warning/20 hover:text-warning")}
		>
			<Icon aria-hidden="true" className={cn("shrink-0", attention && "motion-safe:animate-pulse")} />
			{!compact && <span className="min-w-0 flex-1">
				<span className="block truncate">Notifications</span>
				{attention && <span className="block truncate text-[10px] leading-3">{loadFailed ? "Inbox unavailable" : "Needs attention"}</span>}
			</span>}
			{unreadCount > 0 && <span aria-hidden="true" className={cn(
				"rounded-full px-1.5 text-[10px] font-semibold tabular-nums",
				attention ? "bg-warning text-background" : "bg-interactive-active text-muted-foreground",
				compact && "absolute -right-1 -top-1 min-w-4 px-1 text-center text-[9px]",
			)}>{unreadCount > 99 ? "99+" : unreadCount}</span>}
			{compact && loadFailed && <span aria-hidden="true" className="absolute -right-0.5 -top-0.5 size-2 rounded-full bg-warning" />}
		</button>;
	}} />;
}
