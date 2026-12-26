import { ChevronIcon } from "../../packages/product-ui/src/icons";
import type { Navigation } from "./Shell";
import { types } from "./discovery";
import { describe, itemTitle, type Summary } from "./queue";
import { useQueue } from "./useQueue";

export const itemRoute = (item: Summary) => ({ kind: "item" as const, item: item.id, revision: String(item.revision), createdAt: item.createdAt });

export function QueueRow({ item, nav, order }: { item: Summary; nav: Navigation; order?: number }) {
	const { state, view } = useQueue()!;
	const { issue, phase, reason } = describe(item, !!view?.queue.running, state?.lanes.find(g => g.lane.id === item.laneId));
	const selected = nav.route.detail;
	return <button className="task-row queue-row" data-anchor={item.id}
		aria-pressed={selected?.kind === "item" && selected.item === item.id}
		onClick={e => nav.select(itemRoute(item), e.currentTarget)}>
		<span>
			<strong>{order && <span className="queue-index">{order} · </span>}{itemTitle(item)}</strong>
			<small><span className={"task-status " + (issue ? "attention" : phase === "Working" ? "working" : "")}>{phase}</span>
				{item.category && " · " + item.category}{item.parallelisable && " · Parallel"}</small>
			{reason && <small className={issue ? "queue-alert" : ""}>{reason}</small>}
			<small>{[types[item.taskType], item.leadSessionId, "Revision " + item.revision].filter(Boolean).join(" · ")}</small>
		</span><ChevronIcon direction="right" />
	</button>;
}
