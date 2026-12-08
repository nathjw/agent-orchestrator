import { useEffect, useState, type ReactNode } from "react";
import { ChevronRight } from "../../renderer/components/app-icons";
import { SidebarMenuSubItem } from "../../renderer/components/ui/sidebar";
import { boardKanbanColumnOrder } from "../../renderer/lib/session-presentation";
import { toKanbanColumn, type WorkspaceSession } from "../../renderer/types/workspace";

export function projectSessionGroups(sessions: WorkspaceSession[]) {
	const live = sessions.filter((session) => !session.isTerminated);
	const lastActiveAt = (session: WorkspaceSession) => {
		const activityAt = Date.parse(session.activity?.lastActivityAt ?? "");
		return Number.isFinite(activityAt) ? activityAt : Date.parse(session.updatedAt) || 0;
	};
	const recent = (a: WorkspaceSession, b: WorkspaceSession) => lastActiveAt(b) - lastActiveAt(a) || a.id.localeCompare(b.id);
	const statusOrder = (session: WorkspaceSession) => {
		const column = toKanbanColumn(session.kanbanColumn, session.scmStatus ?? session.status);
		const index = boardKanbanColumnOrder.indexOf(column);
		return index < 0 ? boardKanbanColumnOrder.length : index;
	};
	const completed = (session: WorkspaceSession) => session.taskLifecycle === "completed";
	const tasks = live.filter((session) => session.kind !== "orchestrator");
	return {
		orchestrators: live.filter((session) => session.kind === "orchestrator").sort(recent),
		active: tasks.filter((session) => !completed(session) && session.taskLifecycle !== "on_hold").sort((a, b) => statusOrder(a) - statusOrder(b) || recent(a, b)),
		completed: tasks.filter(completed).sort(recent),
		onHold: tasks.filter((session) => session.taskLifecycle === "on_hold").sort(recent),
	};
}
export function ProjectSessions({ sessions, selectedId, searching, renderSession, artifactsItem, queueItem, completedActions }: {
	artifactsItem?: ReactNode; queueItem?: ReactNode; sessions: WorkspaceSession[]; selectedId?: string; searching: boolean;
	completedActions?: ReactNode;
	renderSession: (session: WorkspaceSession) => ReactNode;
}) {
	const groups = projectSessionGroups(sessions);
	const [expanded, setExpanded] = useState(false);
	const [holdExpanded, setHoldExpanded] = useState(false);
	const selectedHeld = groups.onHold.some((session) => session.id === selectedId);
	useEffect(() => { if (selectedHeld) setHoldExpanded(true); }, [selectedHeld, selectedId]);
	const holdVisible = holdExpanded || (searching && groups.onHold.length > 0);
	const selectedCompleted = groups.completed.some((session) => session.id === selectedId);
	useEffect(() => { if (selectedCompleted) setExpanded(true); }, [selectedCompleted, selectedId]);
	const visible = expanded || (searching && groups.completed.length > 0);
	return <>
		{queueItem}
		{artifactsItem}
		{groups.orchestrators.map(renderSession)}
		{groups.active.map(renderSession)}
		{groups.onHold.length > 0 && <SidebarMenuSubItem>
			<button type="button" aria-expanded={holdVisible} onClick={() => setHoldExpanded(!holdExpanded)}
				className="flex h-7 w-full items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-sidebar-accent">
				<ChevronRight aria-hidden="true" className={`size-3 ${holdVisible ? "rotate-90" : ""}`} />
				On hold ({groups.onHold.length})
			</button>
			{holdVisible && <ul>{groups.onHold.map(renderSession)}</ul>}
		</SidebarMenuSubItem>}
		{groups.completed.length > 0 && <SidebarMenuSubItem>
			<div className="flex items-center gap-0.5 pr-1">
				<button type="button" aria-expanded={visible} onClick={() => setExpanded(!expanded)}
					className="flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-sidebar-accent">
					<ChevronRight aria-hidden="true" className={`size-3 ${visible ? "rotate-90" : ""}`} />
					Completed ({groups.completed.length})
				</button>
				{completedActions}
			</div>
			{visible && <ul>{groups.completed.map(renderSession)}</ul>}
		</SidebarMenuSubItem>}
	</>;
}
