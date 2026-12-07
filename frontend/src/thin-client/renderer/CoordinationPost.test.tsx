import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CoordinationPost } from "./CoordinationPost";
import { readCompletionPost, readQueuePost } from "./coordination-post";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { ChatLinkProvider } from "../../renderer/components/chat/ChatMarkdown";
import { ActivityRow } from "../../renderer/components/chat/ChatTimelineItems";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { remoteWorkspaceQueryKey, workspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { chatFixtureEmpty } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import type { ConversationItem } from "../../renderer/types/conversation";
import type { WorkspaceSummary } from "../../renderer/types/workspace";

const createdAt = "2026-11-27T00:00:00Z";
const requestId = "agent-orchestrator-27-analysis-3e134c71-86fa-469a-b23b-f6b46bd3c155";
const footer = "No acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work.";
const queueStart = "[AO project work queue] Start the saved work item by running this exact command once:\n'/home/daemon build/ao' work-queue launch wq-12 --attempt attempt-123456789\nUse this executable even if your PATH contains an older ao. The daemon supplies its saved prompt and agent settings. Return after the command succeeds. Do not inspect APIs, rewrite the brief, spawn a separate lead, poll, sleep, or manually report completion. A failed command must be reported, not bypassed.";
const queueAttention = "[AO project work queue: needs attention]\nItem wq-12, existing lead proj-7: Queue workflow needs attention: review feedback still needs addressing.\nA completed prompt is not a completed queue workflow. Use this executable even if PATH has an older ao:\n'/home/daemon build/ao' work-queue inspect wq-12\nThen guide this lead with:\n'/home/daemon build/ao' work-queue message wq-12 --request-id followup-boundary-12345 --message '<next concrete step>' --delivery queue\nUse --delivery steer only for an active Chat correction. Every message has a completion callback. Inspect the saved completion target and honour human restrictions. For a closed PR, explicit restrictions or a permanent permission/model/review blocker, report it to the human instead of reopening, relaxing permissions or repeatedly retrying. If the item is complete, stopped or cancelled, do not send work. Do not poll, sleep, spawn another lead or merely summarize the incomplete result.";
function receipt(outcome = "completed", joined = false, response = "The accessibility check passed. Keyboard navigation works.") {
	return [
		joined ? `[AO assignment result] Join ${requestId}\nLead/session: proj-7\nThe selected child requests and this requested synthesis turn have ended. Synthesis outcome: ${outcome}. Inspect the result for child failures; this does not assert PR/task lifecycle completion.`
			: `[AO completion] Request ${requestId}\nAgent/session: proj-7\nRequested turn outcome: ${outcome}. This records the requested turn ending, not completion of the wider task or PR.`,
		...(joined ? ["Child child-request: failed (proj-8)"] : []),
		...(outcome === "failed" ? ["Details: Provider disconnected"] : []),
		...(response ? ["Response excerpt:", response] : []),
		`Read exact final result: ao work result ${requestId}`,
		"Artifact: [report.md](ao://sessions/proj/proj-7/artifacts/report.md)", footer,
	].join("\n");
}

beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => { vi.restoreAllMocks(); cleanup(); vi.unstubAllEnvs(); });

it("shows a queued resume without claiming the lead already resumed", () => {
	const text = "[AO resume: checkpoint-1]\nCheckpoint: Before publication\nReason: Wait for a decision\nContinue from this checkpoint. Publish the change.";
	const view = render(<CoordinationPost text={text} createdAt={createdAt} queued />);
	expect(screen.getByText("Resume requested")).toBeVisible();
	expect(screen.queryByText("Resumed")).not.toBeInTheDocument();
	view.rerender(<CoordinationPost text={text} createdAt={createdAt} />);
	expect(screen.getByText("Resume requested")).toBeVisible();
});

it.each(["completed", "failed", "interrupted", "cancelled", "delivery_unknown"])("reads the recorded %s outcome without claiming task completion", (outcome) => {
	expect(readCompletionPost(receipt(outcome))).toMatchObject({ requestId, sessionId: "proj-7", outcome, joined: false, body: "The accessibility check passed. Keyboard navigation works." });
});

it("preserves failed child facts, multiline details and content resembling metadata", () => {
	const text = receipt("failed", true, "Read exact final result: prose from the agent\nArtifact: prose stays in the response").replace("Provider disconnected", "Provider disconnected\nRetry after reconnecting");
	expect(readCompletionPost(text)).toMatchObject({ joined: true, issue: "Provider disconnected\nRetry after reconnecting", childIssues: ["Child child-request: failed (proj-8)"], body: "Read exact final result: prose from the agent\nArtifact: prose stays in the response" });
});

it.each([
	"A human wrote [AO completion] Request abc",
	receipt().replace("Requested turn outcome:", "New outcome field:"),
	receipt().replace(footer, "A future footer"),
	receipt().replace("Artifact: [report.md]", "New field: [report.md]"),
])("leaves unknown or partial envelopes as ordinary text", (text) => {
	expect(readCompletionPost(text)).toBeUndefined();
});

it("leads with the result, keeps identifiers collapsed and offers the artifact", async () => {
	render(<CoordinationPost text={receipt()} createdAt={createdAt} name="Accessibility review" sessionId="proj-7" projectId="proj" />);
	const card = screen.getByRole("article", { name: "From Accessibility review · Delivery unknown" });
	expect(within(card).getAllByText("The accessibility check passed. Keyboard navigation works.")[0]).toBeVisible();
	expect(within(card).getByText(/wider task or PR may still need work/)).toBeVisible();
	expect(within(card).getByRole("link", { name: "Accessibility review" })).toHaveAttribute("href", "ao://sessions/proj/proj-7");
	expect(within(card).getAllByRole("link", { name: "report.md" })[0]).toHaveAttribute("href", "ao://sessions/proj/proj-7/artifacts/report.md");
	const raw = card.querySelector("pre")!;
	expect(raw).toHaveTextContent(requestId);
	expect(raw).not.toBeVisible();
	await userEvent.click(within(card).getByText("Details"));
	expect(raw).not.toBeVisible();
	await userEvent.click(within(card).getByText("Diagnostics"));
	expect(raw).toBeVisible();
	expect(raw.textContent).toBe(receipt());
});

it.each([
	["failed", "Response failed"], ["interrupted", "Response interrupted"],
	["cancelled", "Request cancelled"], ["delivery_unknown", "Response delivery unconfirmed"],
	["future_status", "Outcome unavailable"],
	["constructor", "Outcome unavailable"], ["toString", "Outcome unavailable"],
])("presents %s without a success label, including a missing response", (outcome, label) => {
	render(<CoordinationPost text={receipt(outcome, false, "")} createdAt={createdAt} />);
	expect(screen.getByText(label)).toBeVisible();
 expect(screen.getByRole("article")).toHaveAccessibleName("From proj-7 · Delivery unknown");
	expect(screen.getByText("No response text was included in this notice.")).toBeVisible();
	expect(screen.queryByText("Response finished")).not.toBeInTheDocument();
});

it("keeps unsuccessful contributions visible even when a synthesis response finished", () => {
	render(<CoordinationPost text={receipt("completed", true)} createdAt={createdAt} />);
	expect(screen.getByText("Response finished")).toBeVisible();
	expect(screen.getByText("Child child-request: failed (proj-8)")).toBeVisible();
});

it.each([
	["Task start requested", queueStart], ["Follow-up", queueAttention],
])("presents %s with commands retained in details", (label, text) => {
	render(<CoordinationPost text={text} createdAt={createdAt} />);
	expect(screen.getByText(label)).toBeVisible();
	expect(document.querySelector("pre")?.textContent).toBe(text);
	expect(document.querySelector("pre")).not.toBeVisible();
	if (text === queueStart) expect(screen.getByText(/does not confirm the task has started/)).toBeVisible();
	else expect(screen.getAllByText("Review feedback still needs addressing.")[0]).toBeVisible();
});

it.each([
	queueStart.replace("--attempt", "--future-option"), queueStart + "\nAdditional field",
	queueAttention.replace("work-queue inspect wq-12", "work-queue inspect wq-other"),
	queueAttention.replace("Then guide this lead with:", "New instructions:"),
])("leaves unfamiliar queue envelopes intact", (text) => {
	expect(readQueuePost(text)).toBeUndefined();
});

it("keeps long content readable on demand and avoids automatic external images", async () => {
	vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 200 : 0; });
	vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 40 : 0; });
	const text = "Long update. ".repeat(100) + "![tracking](https://example.com/tracker.png)";
	render(<CoordinationPost text={text} createdAt={createdAt} />);
	expect(document.querySelector("img")).toBeNull();
	await userEvent.click(screen.getByText("Details"));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
});

it("renders an agent's robot marker as the card icon while retaining the recorded text", () => {
	render(<CoordinationPost text={`:robot: ${receipt()}`} createdAt={createdAt} />);
	expect(screen.getByRole("article", { name: "From proj-7 · Delivery unknown" })).toBeVisible();
	expect(document.querySelector("pre")?.textContent).toBe(`:robot: ${receipt()}`);
});

const message = (text: string, origin: "human" | "automation" = "automation"): ConversationItem => ({
	kind: "message", id: "message", turnId: "turn", role: "user", origin, sequence: 1, revision: 0, streaming: false, text, createdAt,
	...(origin === "automation" ? { senderSessionId: "proj-7", senderProjectId: "proj", senderDisplayName: "Accessibility review" } : {}),
});
function chat(item: ConversationItem) {
	return { ...chatFixtureEmpty, latestSequence: item.sequence, turns: [{ id: "turn", state: "completed" as const, requestedAt: createdAt, completedAt: createdAt }], items: [item] };
}

it.each(["worker", "orchestrator"] as const)("uses the readable card in the %s chat", async (sessionRole) => {
	renderChat(<ChatWorkspace snapshot={chat(message(`[from proj-7 "Accessibility review"] ${receipt()}`))} sessionRole={sessionRole} />);
	expect(await screen.findByRole("article", { name: "From Accessibility review · Delivery unknown" })).toBeVisible();
	expect(screen.getAllByTestId("message-row")).toHaveLength(1);
});

it("keeps human text that resembles a callback in the human message", () => {
	renderChat(<ChatWorkspace snapshot={chat(message(receipt(), "human"))} />);
	expect(screen.queryByTestId("message-row")).not.toBeInTheDocument();
	expect(screen.getByText(/\[AO completion\] Request/)).toBeVisible();
});

it("renders reports with a useful state and the report text when opened", async () => {
	const item = { ...message("Reports since your previous turn:\n\n[needs_input] [Accessibility review](ao://sessions/proj/proj-7)\nShould we support the older keyboard shortcut?"), senderSessionId: undefined, senderDisplayName: undefined };
	renderChat(<ChatWorkspace snapshot={chat(item)} sessionRole="orchestrator" />);
	expect(screen.queryByTestId("worker-reports")).not.toBeInTheDocument();
	expect(await screen.findByText("Needs your input")).toBeVisible();
	expect(screen.getAllByText("Should we support the older keyboard shortcut?")[0]).toBeVisible();
});

it.each(["worker", "orchestrator"] as const)("labels a steer and retains attachments and delete-delivery warnings in the %s chat", async (sessionRole) => {
	const item: ConversationItem = { kind: "activity", id: "steer", turnId: "turn", sequence: 2, revision: 0, activityKind: "system", status: "completed", summary: "Steer", createdAt, detail: { event: "steer", text: '[from proj-7 "Accessibility review"] Please check focus order.', senderSessionId: "proj-7", senderProjectId: "proj", senderDisplayName: "Accessibility review", deliveredBeforeDelete: true, content: [{ type: "resource", name: "Extra context", uri: "file:///fixture/context.txt" }] } };
	renderChat(<ChatWorkspace snapshot={chat(item)} sessionRole={sessionRole} />);
	expect(await screen.findByRole("article", { name: /· Delivery unknown$/ })).toBeVisible();
	expect(screen.getAllByText("Please check focus order.")[0]).toBeVisible();
	expect(screen.getByText("The agent received this before it could be deleted.")).toBeVisible();
	expect(screen.getByText("Extra context")).toBeVisible();
});

it("presents passive progress without adding execution controls", () => {
	render(<ActivityRow activity={{ kind: "activity", id: "progress", activityKind: "system", status: "completed", sequence: 1, revision: 0, summary: "Agent progress", createdAt, detail: { event: "agent.progress", text: "Reviewing keyboard navigation", senderSessionId: "unavailable" } }} />);
	expect(screen.getByRole("article", { name: "From unavailable · Recorded" })).toBeVisible();
	expect(screen.getAllByText("Recorded")[0]).toHaveAttribute("title", "Timeline only; the agent was not woken.");
	expect(screen.queryByRole("button")).toBeNull();
});

it("resolves a task name from the surrounding workspace and labels the orchestrator", async () => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	client.setQueryData(workspaceQueryKey, [{ id: "proj", name: "Project", sessions: [{ id: "proj-7", workspaceId: "proj", title: "Accessibility review", provider: "codex" }, { id: "proj-1", workspaceId: "proj", title: "proj-1", kind: "orchestrator", provider: "codex" }] }] as WorkspaceSummary[]);
	render(<QueryClientProvider client={client}><TooltipProvider><ChatLinkProvider>
		<CoordinationPost text="Review complete" createdAt={createdAt} sessionId="proj-7" projectId="proj" />
		<CoordinationPost text="Check focus order" createdAt={createdAt} sessionId="proj-1" projectId="proj" />
		<CoordinationPost text="Unknown sender" createdAt={createdAt} sessionId="proj-404" projectId="proj" />
		<CoordinationPost text={queueAttention} createdAt={createdAt} />
	</ChatLinkProvider></TooltipProvider></QueryClientProvider>);
	expect(await screen.findByRole("link", { name: "Accessibility review" })).toBeVisible();
	expect(await screen.findByRole("link", { name: "Orchestrator" })).toBeVisible();
	expect(screen.getByRole("article", { name: "From proj-404 · Delivery unknown" })).toBeVisible();

	client.clear();
});

it("resolves names from the owning remote host rather than another host or the local daemon", async () => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	const workspaces = (title: string) => [{ id: "proj", sessions: [{ id: "proj-7", workspaceId: "proj", title, provider: "codex" }] }] as WorkspaceSummary[];
	client.setQueryData(workspaceQueryKey, workspaces("Local task"));
	client.setQueryData(remoteWorkspaceQueryKey("other"), workspaces("Other host task"));
	client.setQueryData(remoteWorkspaceQueryKey("asb"), workspaces("Owning host task"));
	render(<QueryClientProvider client={client}><TooltipProvider><ChatLinkProvider remoteHost sessionLinkHostId="asb">
		<CoordinationPost text="Review complete" createdAt={createdAt} sessionId="proj-7" projectId="proj" />
	</ChatLinkProvider></TooltipProvider></QueryClientProvider>);
	expect(await screen.findByRole("link", { name: "Owning host task" })).toBeVisible();
	expect(screen.queryByText("Local task")).not.toBeInTheDocument();
	expect(screen.queryByText("Other host task")).not.toBeInTheDocument();
	client.clear();
});

it("explains an older report and retains its original artifact metadata", () => {
	render(<CoordinationPost text="Waiting for approval" originalText="Waiting for approval\nartifact: reports/report.md" createdAt={createdAt} state="needs_input" superseded />);
	expect(screen.getByText(/Earlier report; a newer update/)).toBeVisible();
	expect(screen.getByText("Needs your input")).not.toHaveClass("text-status-needs-you");
	expect(document.querySelector("pre")).toHaveTextContent("artifact: reports/report.md");
});

it.each(["future_state", "constructor"])("keeps an unfamiliar %s report state readable", (state) => {
	render(<CoordinationPost text="Review the attached result" createdAt={createdAt} state={state} />);
	expect(screen.getByText("Report", { exact: true })).toBeVisible();
	expect(document.querySelector("pre:last-child")).toHaveTextContent(state);
});

// Work-queue launch delivers a deferred automation message with task-owned paths.
it.each([["1", true], ["1", false], ["0", false]] as const)("shows queued assignment files from the receiving task on its host (thin=%s, sender=%s)", async (thin, sender) => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", thin);
	const brief = "Implement the attached specification. ".repeat(100);
	const text = `${sender ? '[from proj-7 "Orchestrator"] ' : ""}${brief}\n\nAttached files (read these files in the workspace for context):\n- .ao/attachments/attachment-1.txt\n- .ao/attachments/attachment-2.png`;
	const assignment = sender ? message(text) : { ...message(text), senderSessionId: undefined, senderProjectId: undefined, senderDisplayName: undefined };
	const snapshot = { ...chat(assignment), sessionId: "receiving-task" };
	renderChat(<ChatWorkspace snapshot={snapshot} assetBaseUrl="https://task-host.example" />);
	const files = await screen.findByRole("list", { name: "Assignment attachments" });
	expect(files).toBeVisible();
	expect(within(files).getByText("attachment-1.txt")).toBeVisible();
	expect(within(files).getByRole("img")).toHaveAttribute("src", "https://task-host.example/api/v1/sessions/receiving-task/preview/files/.ao/attachments/attachment-2.png");
});

it("renders emoji shortcodes in system messages while keeping original diagnostics", () => {
	render(<CoordinationPost text=":robot: System update :tada:" createdAt={createdAt} />);
	expect(screen.getByTestId("message-content").querySelector("[data-message-body]")).toHaveTextContent("🤖 System update 🎉");
	expect(screen.getByTestId("message-row").querySelector("pre")).toHaveTextContent(":robot: System update :tada:");
});
