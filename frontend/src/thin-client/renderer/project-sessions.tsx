import { useEffect, useState, type ReactNode } from "react";
import { ChevronRight } from "../../renderer/components/app-icons";
import { SidebarMenuSubItem } from "../../renderer/components/ui/sidebar";
import { attentionZone, attentionZoneOrder } from "../../renderer/lib/session-presentation";
import type { WorkspaceSession } from "../../renderer/types/workspace";

export function projectSessionGroups(sessions: WorkspaceSession[]) {
	const live = sessions.filter((session) => !session.isTerminated);
	const recent = (a: WorkspaceSession, b: WorkspaceSession) => b.updatedAt.localeCompare(a.updatedAt) || a.id.localeCompare(b.id);
	const completed = (session: WorkspaceSession) => (session.status === "merged" || session.scmStatus === "merged")
		&& !["active", "waiting_input", "blocked"].includes(session.activity?.state ?? "");
	const tasks = live.filter((session) => session.kind !== "orchestrator");
	return {
		orchestrators: live.filter((session) => session.kind === "orchestrator").sort(recent),
		pinned: tasks.filter((session) => session.isPinned).sort((a, b) => (b.pinnedAt ?? "").localeCompare(a.pinnedAt ?? "") || recent(a, b)),
		active: tasks.filter((session) => !session.isPinned && !completed(session)).sort((a, b) => attentionZoneOrder.indexOf(attentionZone(a.status)) - attentionZoneOrder.indexOf(attentionZone(b.status)) || recent(a, b)),
		completed: tasks.filter((session) => !session.isPinned && completed(session)).sort(recent),
	};
}
export function ProjectSessions({ sessions, selectedId, searching, renderSession, artifactsItem, queueItem }: {
	artifactsItem?: ReactNode; queueItem?: ReactNode; sessions: WorkspaceSession[]; selectedId?: string; searching: boolean;
	renderSession: (session: WorkspaceSession) => ReactNode;
}) {
	const groups = projectSessionGroups(sessions);
	const [expanded, setExpanded] = useState(false);
	const selectedCompleted = groups.completed.some((session) => session.id === selectedId);
	useEffect(() => { if (selectedCompleted) setExpanded(true); }, [selectedCompleted, selectedId]);
	const visible = expanded || (searching && groups.completed.length > 0);
	return <>
		{artifactsItem}
		{groups.orchestrators.map(renderSession)}
 {queueItem}
 {[...groups.pinned, ...groups.active].map(renderSession)}
		{groups.completed.length > 0 && <SidebarMenuSubItem>
			<button type="button" aria-expanded={visible} onClick={() => setExpanded(!expanded)}
				className="flex h-7 w-full items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-sidebar-accent">
				<ChevronRight aria-hidden="true" className={`size-3 ${visible ? "rotate-90" : ""}`} />
				Completed ({groups.completed.length})
			</button>
			{visible && <ul>{groups.completed.map(renderSession)}</ul>}
		</SidebarMenuSubItem>}
	</>;
}
