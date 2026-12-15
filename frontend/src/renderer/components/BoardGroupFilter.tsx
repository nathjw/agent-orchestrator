import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { boardLifecycle, type BoardFilters } from "../lib/board-filters";
import type { WorkspaceSession } from "../types/workspace";
import type { Group } from "./TaskGroups";

export function BoardGroupFilter({ groups, filters, sessions, empty, loading, failed, retry, change, archive, spend, children }: {
	archive: ReactNode;
	spend?: ReactNode;
	children: ReactNode;
	groups: Group[] | null | undefined;
	filters: BoardFilters;
	sessions: WorkspaceSession[];
	empty: boolean;
	loading: boolean;
	failed: boolean;
	retry?: () => void;
	change: (next: BoardFilters) => void;
}) {
	const { t } = useTranslation();
	const { group, lifecycle } = filters;
	const selected = groups?.find(entry => entry.id === group);
	const unavailable = group !== undefined && (!groups || (group !== "" && !selected));
	const sections = [
		["active", t("taskGroup.active")],
		["on_hold", t("taskGroup.onHold")],
		["completed", t("taskPresentation.completed")],
	] as const;
	const status = loading ? t("common.loading")
		: failed || unavailable ? t("taskGroup.unavailable")
		: group !== undefined && sessions.length === 0 ? t("taskGroup.empty")
		: empty ? t("taskGroup.noMatches") : undefined;
	return (
		<div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b border-border px-3 py-1.5 text-xs text-muted-foreground">
			<select aria-label={t("taskGroup.filter")} title={selected?.name}
				className="h-7 w-44 min-w-0 max-w-full truncate rounded-md border border-border bg-background px-2 text-foreground"
				value={group === undefined ? "all" : group === "" ? "none" : `id:${group}`}
				onChange={event => {
					const value = event.target.value;
					change({ taskType: filters.taskType, group: value === "all" ? undefined : value === "none" ? "" : value.slice(3) });
				}}>
				<option value="all">{t("taskGroup.all")}</option>
				<option value="none">{t("taskGroup.none")}</option>
				{group && !selected && <option value={`id:${group}`} disabled>{loading ? t("common.loading") : t("taskGroup.unavailable")}</option>}
				{groups?.map(entry => <option key={entry.id} value={`id:${entry.id}`}>{entry.name}</option>)}
			</select>
			{group !== undefined && !unavailable && sections.map(([state, label]) => {
				const count = sessions.filter(session => boardLifecycle(session) === state).length;
				const active = lifecycle === state;
				return <button key={state} type="button" aria-pressed={active} disabled={!count && !active}
					className="h-7 rounded-md px-1.5 tabular-nums hover:bg-muted aria-pressed:bg-muted aria-pressed:text-foreground disabled:opacity-60"
					onClick={() => change({ ...filters, lifecycle: active ? undefined : state })}>
					{label} ({count})
				</button>;
			})}
			{spend}
			{group !== undefined && archive}
			<div className="ml-auto flex flex-wrap items-center gap-2">{children}</div>
			{status && <span role="status">{status}</span>}
			{failed && retry && <button type="button" className="underline" onClick={retry}>{t("taskGroup.retry")}</button>}
		</div>
	);
}
