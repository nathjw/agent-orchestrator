import type { ConversationActivity } from "../../renderer/types/conversation";
import { ChatMarkdown } from "../../renderer/components/chat/ChatMarkdown";

/** Finished thoughts share one disclosure; the running thought stays live outside. */
export function ThinkingGroup({ activities }: { activities: ConversationActivity[] }) {
	return <details className="rounded-md border-l-2 border-border-strong py-1 pl-3" data-thinking-group="">
		<summary className="cursor-pointer text-caption text-muted-foreground">{activities.length} thinking responses</summary>
		<div className="mt-2 flex max-h-[43.2rem] flex-col gap-3 overflow-y-auto pr-2">
			{activities.map((activity, index) => <section key={activity.id} data-chat-activity-id={activity.id} className="min-w-0 border-t border-border pt-2">
				<p className="mb-1 text-micro text-muted-foreground">Thought {index + 1}</p>
				<ChatMarkdown text={activity.detail?.text ?? activity.detail?.reason ?? ""} muted />
				{activity.detail?.textTruncated && <p className="text-micro text-muted-foreground">This thinking text stops at the host's storage limit.</p>}
			</section>)}
		</div>
	</details>;
}
