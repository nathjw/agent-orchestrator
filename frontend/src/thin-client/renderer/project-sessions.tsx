import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isArchivedSession } from "../../renderer/lib/standalone-archive";
import { ChevronRight, AlertCircle } from "../../renderer/components/app-icons";
import { SidebarMenuSubItem } from "../../renderer/components/ui/sidebar";
import { boardKanbanColumnOrder, getSessionRowIndicator, isSessionRowWorking } from "../../renderer/lib/session-presentation";
import { toKanbanColumn, type WorkspaceSession } from "../../renderer/types/workspace";

export function projectSessionGroups(sessions: WorkspaceSession[]) {
	const live = sessions.filter((session) => !session.taskParentId && !isArchivedSession(session));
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
// Build within each visible lifecycle section. Hidden/missing originals never hide
// their forks, and ancestry never changes a session's lifecycle or ownership.
function forkRows(sessions: WorkspaceSession[], renderSession: ProjectSessionsProps["renderSession"]) {
	const ids = new Set(sessions.map(session => session.id));
	const children = new Map<string, WorkspaceSession[]>();
	for (const session of sessions) {
		const source = session.forkSourceSessionId;
		if (source && source !== session.id && ids.has(source)) {
			const siblings = children.get(source) ?? [];
			siblings.push(session);
			children.set(source, siblings);
		}
	}
	const visited = new Set<string>();
	const render = (session: WorkspaceSession): ReactNode => {
		if (visited.has(session.id)) return null;
		visited.add(session.id);
		const forks = (children.get(session.id) ?? []).filter((fork) => !visited.has(fork.id));
		return renderSession(session, forks.length > 0
			? <ul className="ml-3 border-l border-sidebar-border pl-1">{forks.map(render)}</ul>
			: undefined);
	};
	const roots = sessions.filter((session) => !session.forkSourceSessionId || session.forkSourceSessionId === session.id || !ids.has(session.forkSourceSessionId));
	const rows = new Map(roots.map(row => [row.id, render(row)]));
	// Malformed cyclic ancestry must not make sessions disappear.
	for (const session of sessions) if (!visited.has(session.id)) rows.set(session.id, render(session));
	return rows;
}

type Section = "active" | "onHold" | "completed";
type ProjectSessionsProps = {
	artifactsItem?: ReactNode;
	queueItem?: ReactNode;
	completedActions?: ReactNode;
	sessions: WorkspaceSession[];
	selectedId?: string;
	searching: boolean;
	scope: string;
	choices: ReadonlySet<string>;
	toggle: (key: string) => void;
	names?: ReadonlyMap<string, string>;
	groupFallback?: string;
	spend?: (id: string) => ReactNode;
	onGroup?: (id: string) => void;
	activeGroup?: string;
	renderSession: (session: WorkspaceSession, children?: ReactNode) => ReactNode;
};

// Selection and search only reveal ancestors for the duration of that visit.
// An explicit click can still fold the selected task back up.
function useDisclosure(props: ProjectSessionsProps, key: string, rows: WorkspaceSession[], defaultOpen: boolean) {
	const selected = rows.some(row => row.id === props.selectedId) ? props.selectedId : undefined;
	const [folded, setFolded] = useState<string>();
	if (folded && folded !== selected) setFolded(undefined);
	const savedOpen = props.choices.has(key) ? !defaultOpen : defaultOpen;
	const open = props.searching || savedOpen || Boolean(selected && folded !== selected);
	return {
		open,
		button: {
			"aria-expanded": open,
			disabled: props.searching,
			onClick: () => {
				setFolded(open ? selected : undefined);
				if (open === savedOpen) props.toggle(key);
			},
		},
	};
}

const nestedListClass = "ml-2 border-l border-sidebar-border pl-0.5";

function TaskGroupRows({ id, rows, props, section, label }: {
	id: string; rows: WorkspaceSession[]; props: ProjectSessionsProps; section: Section; label: string;
}) {
	const { t } = useTranslation();
	const spend = props.spend?.(id);
	const spendId = useId();
	const name = props.names?.get(id) ?? props.groupFallback ?? id;
	const { open, button } = useDisclosure(props, JSON.stringify(["group", props.scope, section, id]), rows, true);
	const attention = section === "active" ? rows.filter(row =>
		!row.hasActiveTaskAgent && (!row.statusReadiness || row.statusReadiness === "ready") &&
		(getSessionRowIndicator(row) === "attention" || (!row.displayStatus && !isSessionRowWorking(row) &&
			(row.status === "changes_requested" || row.status === "ci_failed")))
	).length : 0;
	const count = `${label} (${rows.length})`;
	const notice = attention ? `${t("command.group.attention")} (${attention})` : "";
	const description = [name, count, notice].filter(Boolean).join(" · ");
	return <SidebarMenuSubItem>
		<div className="flex h-7 min-w-0 items-center rounded-md text-xs text-muted-foreground hover:bg-sidebar-accent">
			<button type="button" {...button} aria-label={t("taskGroup.toggle", { name, section: label })}
				className="flex size-7 shrink-0 items-center justify-center rounded-md hover:text-foreground">
				<ChevronRight aria-hidden className={`size-3.5 ${open ? "rotate-90" : ""}`} />
			</button>
			<button type="button" disabled={!props.onGroup} onClick={() => props.onGroup?.(id)}
				aria-describedby={spend ? spendId : undefined} title={description} aria-label={t("taskGroup.board", { name: description })}
				aria-current={props.activeGroup === id ? "page" : undefined}
				className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md pr-2 text-left tabular-nums hover:text-foreground aria-[current=page]:bg-interactive-active aria-[current=page]:text-foreground">
				<span className="min-w-0 flex-1 truncate font-medium">{name}</span>
				{spend && <span id={spendId}>{spend}</span>}
				<span title={count}>{rows.length}</span>
				{attention > 0 && <span title={notice} className="flex items-center gap-0.5 text-status-needs-you">
					<AlertCircle aria-hidden className="size-3" />{attention}
				</span>}
			</button>
		</div>
		{open && <ul className={nestedListClass}>
			{[...forkRows(rows, props.renderSession).values()]}
		</ul>}
	</SidebarMenuSubItem>;
}

function SectionRows({ props, section, rows, label, disclosure }: {
	props: ProjectSessionsProps; section: Section; rows: WorkspaceSession[]; label: string;
	disclosure?: ReturnType<typeof useDisclosure>;
}) {
	// Emit a group at the first member's position. Ungrouped rows keep their
	// relative order and share a fork forest, even across intervening groups.
	const grouped = new Map<string, WorkspaceSession[]>();
	for (const row of rows) {
		if (!row.taskGroupId) continue;
		const members = grouped.get(row.taskGroupId) ?? [];
		members.push(row);
		grouped.set(row.taskGroupId, members);
	}
	const roots = forkRows(rows.filter(row => !row.taskGroupId), props.renderSession);
	const content = rows.map(row => {
		if (!row.taskGroupId) return roots.get(row.id);
		const members = grouped.get(row.taskGroupId);
		if (!members || members[0] !== row) return null;
		return <TaskGroupRows key={JSON.stringify(["group", row.taskGroupId])}
			id={row.taskGroupId} rows={members} props={props} section={section} label={label} />;
	});
	if (!disclosure) return content;
	const { open, button } = disclosure;
	return <SidebarMenuSubItem>
		<div className="flex items-center gap-0.5 pr-1">
			<button type="button" {...button}
				className="flex h-7 min-w-0 flex-1 items-center gap-1.5 rounded-md px-2 text-xs text-muted-foreground hover:bg-sidebar-accent">
				<ChevronRight aria-hidden className={`size-3 ${open ? "rotate-90" : ""}`} />
				{label} ({rows.length})
			</button>
			{section === "completed" && props.completedActions}
		</div>
		{open && <ul className={nestedListClass}>{content}</ul>}
	</SidebarMenuSubItem>;
}

export function ProjectSessions(props: ProjectSessionsProps) {
	const { t } = useTranslation();
	const groups = projectSessionGroups(props.sessions);
	const onHold = useDisclosure(props, JSON.stringify(["section", props.scope, "onHold"]), groups.onHold, false);
	const completed = useDisclosure(props, JSON.stringify(["section", props.scope, "completed"]), groups.completed, false);
	// A collapsed section has no headings. A collapsed group still has one.
	const active = new Set(groups.active.map(row => row.taskGroupId));
	const held = new Set(onHold.open ? groups.onHold.map(row => row.taskGroupId) : []);
	const heldProps = { ...props, spend: (id: string) => !active.has(id) && props.spend?.(id) };
	const completedProps = { ...props, spend: (id: string) => !held.has(id) && heldProps.spend(id) };
	return <>
		{props.queueItem}
		{props.artifactsItem}
		{[...forkRows(groups.orchestrators, props.renderSession).values()]}
		<SectionRows props={props} section="active" label={t("taskGroup.active")} rows={groups.active} />
		{groups.onHold.length > 0 && <SectionRows props={heldProps} disclosure={onHold} section="onHold" label={t("taskGroup.onHold")} rows={groups.onHold} />}
		{groups.completed.length > 0 && <SectionRows props={completedProps} disclosure={completed} section="completed" label={t("taskPresentation.completed")} rows={groups.completed} />}
	</>;
}
