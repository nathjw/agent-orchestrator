import { BusyIcon } from "./BusyIcon";
import { CircleAlert, CircleCheck, Clock, Pencil } from "lucide-react";
import type { Ref } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import type { Navigation } from "./Shell";
import { types } from "./discovery";
import { describe, itemTitle, type Summary } from "./queue";
import { useQueue } from "./useQueue";

export const itemRoute = (item: Pick<Summary, "id" | "createdAt" | "revision">) => ({
	kind: "item" as const, item: item.id, revision: String(item.revision), createdAt: item.createdAt,
});

export function QueueRow({ item, nav, order, ref }: { item: Summary; nav: Navigation; order?: number; ref?: Ref<HTMLButtonElement> }) {
	const { state, view } = useQueue()!;
	const { issue, phase, reason } = describe(item, !!view?.queue.running, state?.lanes.find(g => g.lane.id === item.laneId), true);
	const selected = nav.route.detail;
	const title = itemTitle(item);
	const Icon = issue ? CircleAlert : item.draft ? Pencil : item.state === "completed" ? CircleCheck :
		item.state === "in_progress" && item.phase !== "paused" ? BusyIcon : Clock;
	const metadata = [reason || types[item.taskType], state?.duplicates.has(title) && item.id].filter(Boolean);
	return <button ref={ref} className="task-row queue-row" data-anchor={item.id} data-revision={item.revision} data-created={item.createdAt}
		aria-pressed={selected?.kind === "item" && selected.item === item.id && (!selected.createdAt || selected.createdAt === item.createdAt)}
		onClick={e => nav.select(itemRoute(item), e.currentTarget)}>
		<Icon aria-label={order ? "Position " + order : undefined} />
		<span className="queue-copy">
			<strong title={title}>{title}</strong>
			<small className={issue ? "queue-alert" : ""}>{metadata.join(" · ")}</small>
		</span>
		<small className={"task-status " + (issue ? "attention" : phase === "Working" ? "working" : "")}>{phase}</small>
		<ChevronIcon direction="right" />
	</button>;
}
