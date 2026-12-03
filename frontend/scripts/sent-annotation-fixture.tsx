// Actual sent-message renderers with local data only; no daemon requests.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";
import { createRoot } from "react-dom/client";
import "../src/renderer/styles.css";
import "../src/renderer/i18n/instance";
import { HumanMessage, SteerMessage } from "../src/renderer/components/chat/ChatTimelineItems";
import { withAttachmentReferences } from "../src/renderer/components/chat/messageAttachments";
import { TooltipProvider } from "../src/renderer/components/ui/tooltip";
import { workspaceQueryKey } from "../src/renderer/hooks/useWorkspaceQuery";
import type { ConversationActivity, ConversationMessage } from "../src/renderer/types/conversation";

const params = new URLSearchParams(location.search);
const mode = params.get("mode") ?? "message";
const width = Number(params.get("width") ?? 720);
const count = Number(params.get("count") ?? 1);
const paths = Array.from({ length: 4 }, (_, i) => `.ao/attachments/attachment-project-notes-${i + 1}.txt`);
const text = withAttachmentReferences("Please use these notes", paths);
const content: ConversationMessage["content"] = Array.from({ length: count }, (_, i) => ({
	type: "excerpt", annotationId: `annotation-${i}`, sourceConversationId: "fixture", sourceMessageId: `source-${i}`, sourceRevision: 0,
	text: "Selected text from the earlier conversation, wrapping to fit the available panel width.",
	comment: `Comment ${i + 1}: please consider these details before making the requested changes.`,
}));
const message: ConversationMessage = { kind: "message", id: "sent", turnId: "turn", sequence: 1, revision: 0,
	role: "user", origin: "human", text, content, streaming: false, createdAt: "2026-01-01T00:00:00Z" };
const activity: ConversationActivity = { kind: "activity", id: "steer", sequence: 2, revision: 0,
	activityKind: "system", status: "completed", summary: text, detail: { event: "steer", text, content, origin: "human" }, createdAt: message.createdAt };
const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0,
	refetchOnMount: false, refetchOnWindowFocus: false, refetchOnReconnect: false } } });
client.setQueryData(workspaceQueryKey, []);

function Fixture() {
	const [draft, setDraft] = useState(text);
	return <QueryClientProvider client={client}><TooltipProvider>
		<section data-testid="message-panel" className="bg-background" style={{ width, margin: 16 }}>
			{mode === "steer" ? <SteerMessage activity={activity} sessionId="fixture" apiBaseUrl={null} /> :
				<HumanMessage message={message} sessionId="fixture" apiBaseUrl={null} editing={mode === "edit"}
					editText={draft} onEditDraftChange={setDraft} onEditCancel={() => {}} onEdit={async () => {}} />}
		</section>
	</TooltipProvider></QueryClientProvider>;
}
createRoot(document.getElementById("root")!).render(<Fixture />);
