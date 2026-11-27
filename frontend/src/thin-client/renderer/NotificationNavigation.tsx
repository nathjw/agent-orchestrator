import { Bell, BellRing, CircleAlert } from "../../renderer/components/app-icons";
import type { ComponentProps } from "react";
import { NotificationCenter } from "../../renderer/components/NotificationCenter";
import { NAV_ROW_CLASS, SIDEBAR_ROW_CLASS } from "../../renderer/components/SidebarNavigation";
import { useRemoteWorkspaces } from "../../renderer/hooks/useWorkspaceQuery";
import type { NotificationDTO } from "../../renderer/lib/notifications";
import { sessionUiKey } from "../../renderer/lib/hosts";
import { cn } from "../../renderer/lib/utils";

function notificationNeedsAttention(notification: NotificationDTO, reviewHandled: boolean): boolean {
	return notification.status === "unread" && !notification.resolvedAt && (
		notification.type === "needs_input" || notification.type === "ready_to_merge" ||
		(notification.type === "review_changes_requested" && !reviewHandled) || (notification.type === "work_queue_start_failed" || notification.type === "work_queue_failed")
	);
}

/** One host-scoped inbox, available on every thin-client page. */
export function ThinNotifications({ compact = false, onOpenSession, onOpenQueue }: {
	compact?: boolean;
	onOpenSession?: ComponentProps<typeof NotificationCenter>["onOpenSession"];
	onOpenQueue?: ComponentProps<typeof NotificationCenter>["onOpenQueue"];
}) {
	const workspaces = useRemoteWorkspaces();
	const automaticReviewSessions = new Set<string>();
	for (const workspace of workspaces.data) {
		const host = workspace.hostId;
		if (!host || !workspaces.loadedSessionHostIds.includes(host) || workspaces.failedHostIds.includes(host)) continue;
		for (const session of workspace.sessions) {
			// A saved preference alone cannot establish that AO can take the next turn.
			if (session.autoInjectReview === true && session.statusReadiness === "ready" &&
				(session.activity?.state === "active" || session.activity?.state === "idle") &&
				!session.isTerminated && !session.needsResume && !session.taskAgentLocked && !session.taskAgentArchived && !session.taskAgentStopPending &&
				(!session.provisionState || session.provisionState === "ready") &&
				!["Blocked", "Needs input", "Exited", "No signal", "Interrupted", "Terminated", "Review failed", "Review cancelled"].includes(session.displayStatus ?? "")) {
				automaticReviewSessions.add(sessionUiKey(session.id, host));
			}
		}
	}
	return <NotificationCenter onOpenSession={onOpenSession} onOpenQueue={onOpenQueue} renderSidebarTrigger={({ unreadCount, unreadNotifications, loadFailed }) => {
		const attentionCount = unreadNotifications.filter((notification) => notificationNeedsAttention(notification,
			Boolean(notification.reviewAutoInject === true && notification.hostId && automaticReviewSessions.has(sessionUiKey(notification.sessionId, notification.hostId))),
		)).length;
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
				attention && "font-semibold text-foreground")}
		>
			<Icon aria-hidden="true" className={cn("shrink-0", attention &&
				"text-amber-700 drop-shadow-[0_0_5px_color-mix(in_oklab,currentColor_45%,transparent)] motion-safe:animate-pulse dark:text-amber-300")} />
			{!compact && <span className="min-w-0 flex-1 truncate">Notifications</span>}
			{unreadCount > 0 && <span aria-hidden="true" className={cn(
				"min-w-4 shrink-0 text-right text-[11px] leading-none tabular-nums",
				attention ? "font-semibold text-amber-800 dark:text-amber-300" : "font-medium text-muted-foreground",
				compact && "absolute -right-0.5 -top-0.5 text-center text-[9px]",
			)}>{unreadCount > 99 ? "99+" : unreadCount}</span>}
		</button>;
	}} />;
}
