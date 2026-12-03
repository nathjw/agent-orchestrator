// Browser-only regression fixture: disposable drafts, no daemon or provider calls.
import { useState } from "react";
import { createRoot } from "react-dom/client";
import "../src/renderer/styles.css";
import "../src/renderer/i18n/instance";
import { McpServerBanner } from "../src/renderer/components/chat/ChatStatusBanners";
import { ChatComposer } from "../src/renderer/components/chat/ChatComposer";
import { SideComposer } from "../src/renderer/components/chat/IndependentSideChats";
import { QueuedMessageDock, type QueuedMessage } from "../src/renderer/components/chat/QueuedMessageDock";
import { TooltipProvider } from "../src/renderer/components/ui/tooltip";
import { writeChatExcerptReferences, type ChatDraftExcerptReference } from "../src/renderer/lib/chat-drafts";

const params = new URLSearchParams(location.search);
const side = params.get("side") === "1";
const count = Number(params.get("queue") ?? 0);
const long = params.get("long") === "1";
const mcp = params.get("mcp") === "1";
const tall = params.get("tall") === "1";
const references: ChatDraftExcerptReference[] = [{
	id: "annotation", conversationId: "fixture", messageId: "source", revision: 0, role: "assistant",
	text: "Selected quote\n".repeat(tall ? 100 : 1), comment: "A comment\n".repeat(tall ? 100 : 1),
}];
if (!side) writeChatExcerptReferences("composer-overflow-fixture", references);
const skills = [{ name: "review", displayName: "review", source: "repo" },
	...(long ? Array.from({ length: 30 }, (_, i) => ({ name: `review-${i}`, displayName: `review-${i}`, source: "repo" })) : [])];
const filePaths = ["src/example.ts", ...(long ? Array.from({ length: 30 }, (_, i) => `src/example-${i}.ts`) : [])];
const messages: QueuedMessage[] = Array.from({ length: count }, (_, index) => ({
	turnId: `queued-${index + 1}`,
	message: { kind: "message", id: `message-${index + 1}`, turnId: `queued-${index + 1}`, sequence: index + 1, revision: 0,
		role: "user", origin: "human", text: `Queued question ${index + 1}`, streaming: false, createdAt: "2026-01-01T00:00:00Z" },
}));

function Fixture() {
	const [text, setText] = useState("");
	const [action, setAction] = useState("");
	const [inactive, setInactive] = useState(false);
	const queuedDock = count ? <QueuedMessageDock messages={messages}
		onBeginQueuedEdit={(id) => setAction(`edit ${id}`)}
		onCancelQueuedTurn={async (id) => { setAction(`delete ${id}`); }} /> : undefined;
	return <TooltipProvider>
		<button onClick={() => setInactive(!inactive)}>{inactive ? "Return to chat" : "Open file pane"}</button>
		{inactive ? <div role="region" aria-label="File viewer">File content</div> : null}
		<div data-testid="chat-pane" inert={inactive || undefined} className={inactive ? "invisible pointer-events-none" : ""}>
		<section className="cursor-chat-surface relative flex min-h-0 min-w-0 flex-col overflow-hidden bg-background"
			style={{ width: "min(700px, calc(100vw - 32px))", height: "calc(100vh - 70px)", margin: 16, border: "1px solid gray" }}>
			<div className="shrink-0 p-3">{side ? "Side" : "Main"} composer regression fixture</div>
			<div className="min-h-0 flex-1">Existing conversation</div>
			{side ? <SideComposer draft={{ version: 1, text, attachments: [], references }}
				onChange={setText} onSend={(value) => setAction(`send ${value}`)} onInterrupt={() => {}} onAttach={() => {}}
				files={[]} onRemoveFile={() => {}} ready running={false} sending={false} models={[]} skills={skills}
				side={{ id: "side", sessionId: "session", mainConversationId: "main", contextMode: "native", createdAt: "2026-01-01", updatedAt: "2026-01-01", label: "Side", state: "ready", hasWork: false }}
				onSettings={() => {}} onRemoveReference={() => {}} onRemoveAllReferences={() => {}} onCompact={() => {}}
				focusKey={0} queuedDock={queuedDock} /> :
				<div className="cursor-chat-composer-dock shrink-0 px-4 pb-3">
					<div className="relative">
					{mcp ? <McpServerBanner sessionId="overflow-mcp" servers={[{ name: "playwright", status: "failed" }]} placement="above" /> : null}
					<ChatComposer draftSessionId="composer-overflow-fixture" skills={skills} filePaths={filePaths}
						onSend={async (value) => { setAction(`send ${value}`); }} queuedDock={queuedDock} />
					</div>
				</div>}
		</section>
		</div>
		<output>{action}</output>
	</TooltipProvider>;
}
createRoot(document.getElementById("root")!).render(<Fixture />);
