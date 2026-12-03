// Actual empty thin-client ChatWorkspace: exercises its welcome sizing effect.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import "../src/renderer/styles.css";
import "../src/renderer/i18n/instance";
import { ChatWorkspace } from "../src/renderer/components/chat/ChatWorkspace";
import { TooltipProvider } from "../src/renderer/components/ui/tooltip";
import { captureFileReference } from "../src/shared/chat-file-reference";
import { workspaceQueryKey } from "../src/renderer/hooks/useWorkspaceQuery";
import { setApiBaseUrl } from "../src/renderer/lib/api-client";
import { writeChatComposerText, writeChatFileReferences } from "../src/renderer/lib/chat-drafts";
import type { ConversationSnapshot } from "../src/renderer/types/conversation";

const sessionId = "welcome-annotation-fixture";
const params = new URLSearchParams(location.search);
const annotated = params.get("annotated") !== "0";
const populated = params.get("conversation") === "1";
setApiBaseUrl(location.origin);
writeChatComposerText(sessionId, Array.from({ length: 100 }, (_, i) => `Draft line ${i + 1}: keep the welcome editor and its controls reachable.`).join("\n"));
writeChatFileReferences(sessionId, annotated ? [captureFileReference({ path: "src/example.ts", side: "file", line: 1, endLine: 20,
	lines: Array.from({ length: 20 }, (_, i) => ({ kind: "context", oldNo: i + 1, newNo: i + 1, text: `const value${i + 1} = ${i + 1};` })),
}, sessionId)] : []);
const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0,
	refetchOnMount: false, refetchOnWindowFocus: false, refetchOnReconnect: false } } });
client.setQueryData(workspaceQueryKey, []);
const snapshot: ConversationSnapshot = { sessionId, conversationId: "welcome", harness: "codex", mode: "chat",
	controller: { state: "ready" }, latestSequence: populated ? 1 : 0, turns: [], items: populated ? [{ kind: "message", id: "earlier", role: "assistant", text: "Earlier conversation to search", sequence: 1, revision: 0, streaming: false, createdAt: "2026-01-01T00:00:00Z" }] : [], settings: {} };
createRoot(document.getElementById("root")!).render(<QueryClientProvider client={client}><TooltipProvider>
	<div style={{ height: "100vh" }}><ChatWorkspace snapshot={snapshot} onSend={async () => {}}
		welcomeHeading="Welcome sizing regression" skills={[{ name: "review", displayName: "review", source: "repo" }]}
		filePaths={["src/example.ts"]} /></div>
</TooltipProvider></QueryClientProvider>);
