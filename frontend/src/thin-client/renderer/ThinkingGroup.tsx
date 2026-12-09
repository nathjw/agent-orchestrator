import { ChevronRight } from "@/components/app-icons";
import { TimelineTimestamp, TimelineRow } from "../../renderer/components/chat/TimelineTimestamp";
import type { ConversationActivity } from "../../renderer/types/conversation";
import { ChatMarkdown } from "../../renderer/components/chat/ChatMarkdown";

/** Finished thoughts share one disclosure; the running thought stays live outside. */
export function ThinkingGroup({ activities }: { activities: ConversationActivity[] }) {
	return <details className="group/thoughts py-1" data-thinking-group="">
		<summary className="chat-timed-row cursor-pointer text-caption text-muted-foreground"><TimelineTimestamp at={activities[0]?.createdAt} label="Group started" /><span className="flex items-center gap-1">{activities.length} thinking responses<ChevronRight aria-hidden="true" className="size-3 shrink-0 transition-transform group-open/thoughts:rotate-90" /></span></summary>
		<div className="mt-2 flex max-h-[43.2rem] flex-col gap-3 overflow-y-auto pr-2">
			{activities.map((activity, index) => <TimelineRow key={activity.id} id={activity.id} at={activity.createdAt}><section data-chat-activity-id={activity.id} className="min-w-0 border-t border-border pt-2">
				<p className="mb-1 text-micro text-muted-foreground">Thought {index + 1}</p>
				<ChatMarkdown text={activity.detail?.text ?? activity.detail?.reason ?? ""} muted />
				{activity.detail?.textTruncated && <p className="text-micro text-muted-foreground">This thinking text stops at the host's storage limit.</p>}
			</section></TimelineRow>)}
		</div>
	</details>;
}
