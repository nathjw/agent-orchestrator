import { cleanup, fireEvent, render, screen, within, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { MessageRow } from "./MessageRow";
import { MessageDetailsContext } from "./message-details-context";
import { compactMessagePresentation, replacedMessageTools, type MessagePresentation } from "./message-row";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { OriginMessage } from "../../renderer/components/chat/ChatTimelineItems";
import { chatFixtureEmpty } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import type { ConversationMessage, ConversationActivity, ConversationSnapshot } from "../../renderer/types/conversation";

const queuedAt = "2026-11-28T01:01:00Z";
const processedAt = "2026-11-28T01:02:00Z";
function presentation(direction: "incoming" | "outgoing" = "incoming", state: MessagePresentation["delivery"]["state"] = "queued"): MessagePresentation {
	return { version: 1, direction, source: { kind: "conversation_message", id: "message" }, text: { kind: "conversation_message", id: "message", field: "text" }, metadata: { version: 1, sourceKind: "agent_message", intent: "request", requestId: "request-1", emitter: { kind: "session" }, sender: { kind: "session", sessionId: "sender", projectId: "project", displayName: "Keyboard review" }, recipient: { kind: "session", sessionId: "recipient", projectId: "project", displayName: "Task lead" } }, delivery: { state, queuedAt, processedAt: state === "processed" ? processedAt : undefined, sentAt: state === "sent" ? processedAt : undefined } };
}
function message(): ConversationMessage { return { kind: "message", id: "message", turnId: "turn", role: "user", origin: "automation", senderSessionId: "sender", text: "Check the focus order.", sequence: 1, revision: 0, streaming: false, createdAt: queuedAt, presentation: presentation() }; }
function outgoing(): ConversationActivity { return { kind: "activity", id: "outgoing", turnId: "turn", activityKind: "ao_action", status: "completed", summary: "Outgoing message", detail: { text: "Check the focus order.", action: "message.outgoing" }, sequence: 3, revision: 0, createdAt: queuedAt, presentation: presentation("outgoing", "sent") }; }
function snapshot(items: ConversationSnapshot["items"], state: "queued" | "completed" = "queued"): ConversationSnapshot { return { ...chatFixtureEmpty, items, latestSequence: 5, turns: [{ id: "turn", state, requestedAt: queuedAt, ...(state === "completed" ? { completedAt: processedAt } : {}) }] }; }

afterEach(() => { cleanup(); vi.unstubAllEnvs(); vi.restoreAllMocks(); });

it.each(["orchestrator", "worker"] as const)("retains exact queued facts in the %s direct-message path", (sessionRole) => {
	renderChat(<ChatWorkspace snapshot={snapshot([message()])} sessionRole={sessionRole} />);
	const row = screen.getByRole("article", { name: "From Keyboard review · Queued" });
	expect(row.querySelector("time")).toHaveAttribute("dateTime", queuedAt);
	expect(within(row).getAllByText("Check the focus order.")[0]).toBeVisible();
	expect(row.querySelector("details")).not.toHaveAttribute("open");
});

it("shows recorded processing alongside the original enqueue time despite turn failure/completion", () => {
	const p = presentation("incoming", "processed");
	render(<MessageRow id="message" text="Check focus" presentation={p} />);
	expect(screen.getByRole("article")).toHaveAccessibleName("From Keyboard review · Processed");
	expect([...document.querySelectorAll("time")].map((node) => node.dateTime)).toEqual([queuedAt, processedAt]);
});

it.each(["worker", "orchestrator"] as const)("distinguishes an open prompt from missing confirmation for a %s", (sessionRole) => {
	const row = message();
	row.presentation = presentation("incoming", "unconfirmed");
	row.presentation.delivery.evidence = "provider_input_pending";
	const view = renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} sessionRole={sessionRole} />);
	expect(screen.getByText("Awaiting confirmation")).not.toHaveClass("text-status-needs-you");
	expect(screen.getByRole("article").querySelector("time")).toBeNull();

	const settled = { ...row, revision: 1, presentation: presentation("incoming", "unconfirmed") };
	view.rerender(<ChatWorkspace snapshot={snapshot([settled], "completed")} sessionRole={sessionRole} />);
	expect(screen.getByText("Delivery unconfirmed")).toHaveClass("text-status-needs-you");

	const confirmed = { ...row, revision: 2, presentation: presentation("incoming", "processed") };
	view.rerender(<ChatWorkspace snapshot={snapshot([confirmed], "completed")} sessionRole={sessionRole} />);
	expect(screen.getByRole("article", { name: "From Keyboard review · Processed" })).toBeVisible();
	expect([...document.querySelectorAll("article time")].map(node => node.getAttribute("datetime"))).toEqual([queuedAt, processedAt]);
});

it.each(["sent", "failed", "unconfirmed", "unknown", "recorded"] as const)("renders outgoing %s using only its own boundary", (state) => {
	const p = presentation("outgoing", state); p.delivery.processedAt = queuedAt; p.delivery.recordedAt = processedAt;
	render(<MessageRow id="outgoing" text="Check focus" presentation={p} diagnostic={state === "failed" ? "Recipient locked" : undefined} />);
	const row = screen.getByTestId("message-row");
	expect(row).toHaveAccessibleName(new RegExp("^To Task lead"));
	expect(row.querySelectorAll("time")).toHaveLength(["sent", "recorded"].includes(state) ? 1 : 0);
	expect(within(row).queryByText("Processed")).toBeNull();
	if (state !== "sent") expect(within(row).queryByText("Sent")).toBeNull();
	if (state === "failed") expect(within(row).getByText("Recipient locked")).toBeVisible();
});

it("never substitutes creation time for a missing receipt, and missing state remains unknown", () => {
	const p = presentation("outgoing", "sent"); delete p.delivery.sentAt;
	render(<><MessageRow id="outgoing" text="Check focus" createdAt={queuedAt} presentation={p} /><MessageRow id="old" text="Old message" /></>);
	expect(screen.getByText("Time unavailable")).toBeVisible();
	expect(screen.getByRole("article", { name: "From Unknown agent · Delivery unknown" })).toBeVisible();
	expect(document.querySelector("article time")).toBeNull();
	expect(screen.getByLabelText(/^Recorded /)).toHaveAttribute("datetime", queuedAt);
});

it("propagates queue state through OriginMessage", () => {
	const item = message(); delete item.presentation; delete item.senderSessionId;
	render(<OriginMessage message={item} queued sessionId="receiver" />);
	expect(screen.getByRole("article", { name: /· Queued$/ })).toBeVisible();
});

it("keeps urgent questions visible and full original text collapsed, with keyboard-focusable details", async () => {
	const text = "Context.\n".repeat(30) + "Which platform should we support?";
	const p = presentation(); p.metadata!.summary = "Need a decision";
	render(<MessageRow id="question" text={text} originalText={`[from sender]\n${text}`} presentation={p} />);
	expect(screen.getByText("Which platform should we support?")).toBeVisible();
	const summary = screen.getByText("Details");
	summary.focus(); expect(summary).toHaveFocus();
	await userEvent.click(summary);
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
	expect(document.querySelector("pre")?.textContent).toBe(`[from sender]\n${text}`);
	expect(document.querySelector("article > p")).toBeNull();
	expect(document.querySelector("pre")).not.toBeVisible();
});

it.each(["incoming", "outgoing"] as const)("shows one full %s message with diagnostics nested inside Details", async (direction) => {
	const text = "All keyboard checks passed. The report is ready.";
	const raw = `[from sender] ${text}`;
	const p = presentation(direction, direction === "outgoing" ? "sent" : "processed");
	p.metadata!.summary = "Keyboard checks passed…";
	const view = render(<MessageRow id="disclosure" text={text} originalText={raw} presentation={p} envelope={{ retained: "source payload" }} />);
	const details = screen.getByText("Details");
	const diagnostics = screen.getByText("Diagnostics");
	const fullText = () => screen.getByText(text, { selector: "p" });
	expect(screen.getByText("Keyboard checks passed…")).toBeVisible();
	expect(screen.queryByText(text, { selector: "p" })).toBeNull();
	expect(diagnostics).not.toBeVisible();
	await userEvent.click(details);
	expect(screen.queryByText("Keyboard checks passed…")).toBeNull();
	expect(fullText()).toBeVisible();
	expect(diagnostics).toBeVisible();
	expect(diagnostics.closest("details")).not.toHaveAttribute("open");
	const blocks = [...document.querySelectorAll("pre")];
	expect(blocks).toHaveLength(2);
	for (const block of blocks) expect(block).not.toBeVisible();
	await userEvent.click(diagnostics);
	for (const block of blocks) expect(block).toBeVisible();
	expect(blocks[0]).toHaveTextContent(raw);
	expect(blocks[1]).toHaveTextContent('"retained": "source payload"');
	await userEvent.click(diagnostics);
	expect(details).toHaveAttribute("aria-expanded", "true");
	expect(fullText()).toBeVisible();
	// Refreshing the source does not restore its duplicate preview or open diagnostics.
	view.rerender(<MessageRow id="disclosure" text={text} originalText={raw} presentation={{ ...p }} />);
	expect(screen.queryByText("Keyboard checks passed…")).toBeNull();
	expect(diagnostics.closest("details")).not.toHaveAttribute("open");
	await userEvent.click(details);
	expect(screen.getByText("Keyboard checks passed…")).toBeVisible();
	expect(diagnostics).not.toBeVisible();
});

it("replaces a long clamped preview with one expanded message", async () => {
	vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 200 : 0; });
	vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 40 : 0; });
	const text = "Long context. ".repeat(40) + "End of the full message.";
	render(<MessageRow id="long" text={text} presentation={presentation()} />);
	const row = screen.getByTestId("message-row");
	expect(row.querySelector("[data-message-body]")).toHaveClass("line-clamp-2");
	await userEvent.click(screen.getByText("Details"));
	expect(row.querySelector(":scope > p")).toBeNull();
	expect(row.querySelector("[data-message-body]")).toHaveTextContent(text);
	expect(row.querySelector("pre")).not.toBeVisible();
});

it.each(["unknown", "request", "guidance", "progress", "answer", "decision_request"])("renders a %s message containing a question once without red prose", (intent) => {
	const text = "The checks passed. The native review still needs a decision. Should I start it?";
	const p = presentation("incoming", "processed"); p.metadata!.intent = intent;
	render(<MessageRow id="question" text={text} presentation={p} />);
	const row = screen.getByTestId("message-row");
	const visibleParagraphs = [...row.querySelectorAll("[data-message-body] p")];
	expect(visibleParagraphs).toHaveLength(1);
	expect(visibleParagraphs[0]).toHaveTextContent(text);
	expect(visibleParagraphs[0]).not.toHaveClass("text-status-needs-you");
	expect(row.querySelector("[data-message-body]")).not.toHaveClass("line-clamp-2");
});

it("does not repeat a summary that is part of the question's original line", () => {
	const p = presentation(); p.metadata!.summary = "Checks passed.";
	const text = "Checks passed. Should I start the review?";
	render(<MessageRow id="summary-prefix" text={text} presentation={p} />);
	const paragraphs = document.querySelectorAll("[data-message-body] p");
	expect(paragraphs).toHaveLength(1);
	expect(paragraphs[0]).toHaveTextContent(text);
});

it("retains a question omitted from the summary once, in ordinary text", () => {
	const p = presentation(); p.metadata!.summary = "Checks passed.";
	render(<MessageRow id="summary" text={"Checks passed.\nShould I start the review?"} presentation={p} />);
	const question = screen.getByText("Should I start the review?", { selector: "p" });
	expect(question).toBeVisible();
	expect(question).not.toHaveClass("text-status-needs-you");
	expect(screen.getByTestId("message-content").querySelectorAll("p")).toHaveLength(2);
});

it.each(["worker_report", "agent_message", "work_result"])("does not borrow the sender identity for an outgoing %s with no recipient", (sourceKind) => {
	const p = presentation("outgoing", "unconfirmed"); delete p.metadata!.recipient; p.metadata!.sourceKind = sourceKind;
	render(<MessageRow id="missing-recipient" text="Checks passed" presentation={p} senderIdentity={p.metadata!.sender} />);
	expect(screen.getByRole("article")).toHaveAccessibleName(`To ${sourceKind === "worker_report" ? "Project orchestrator" : "Recipient not recorded"} · Delivery unconfirmed`);
	expect(screen.queryByRole("link", { name: "Keyboard review" })).toBeNull();
});

it.each(["agent_message", "worker_report"])("distinguishes pending %s from uncertain delivery and updates to the captured recipient", (sourceKind) => {
	const row = outgoing();
	row.presentation = presentation("outgoing", "unconfirmed");
	Object.assign(row.presentation.metadata!, { sourceKind, reportId: sourceKind === "worker_report" ? "report-1" : undefined, reportState: sourceKind === "worker_report" ? "checkpoint" : undefined });
	delete row.presentation.metadata!.recipient;
	row.detail = { ...row.detail, version: 1, state: "pending", diagnostic: "" } as typeof row.detail;
	if (sourceKind === "worker_report") row.presentation.reports = [{ id: "report-1", text: "Check the focus order." }];
	const view = renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} />);
	expect(screen.getByText("Pending delivery")).not.toHaveClass("text-status-needs-you");
	expect(screen.queryByText("Delivery unconfirmed")).toBeNull();
	expect(document.querySelector("article time")).toBeNull();
	const sent = { ...row, revision: 1, detail: { ...row.detail, state: "sent" }, presentation: { ...row.presentation, metadata: { ...row.presentation.metadata!, recipient: { kind: "session", sessionId: "orchestrator", projectId: "project", displayName: "Captured orchestrator" } }, delivery: { state: "sent" as const, sentAt: processedAt } } };
	view.rerender(<ChatWorkspace snapshot={snapshot([sent], "completed")} />);
	expect(screen.getByRole("article", { name: "To Captured orchestrator · Sent" })).toBeVisible();
	expect(document.querySelector("article time")).toHaveAttribute("dateTime", processedAt);
});

it.each(["agent_message", "worker_report"])("preserves a pending %s delivery error until a confirmed receipt replaces it", (sourceKind) => {
	const diagnostic = "prompt submission was not observed";
	const row = outgoing();
	row.presentation = presentation("outgoing", "unconfirmed");
	Object.assign(row.presentation.metadata!, { sourceKind, reportId: sourceKind === "worker_report" ? "report-1" : undefined, reportState: sourceKind === "worker_report" ? "checkpoint" : undefined });
	row.detail = { ...row.detail, version: 1, state: "pending", diagnostic } as typeof row.detail;
	if (sourceKind === "worker_report") row.presentation.reports = [{ id: "report-1", text: "Check the focus order." }];
	const view = renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} />);
	const article = screen.getByRole("article", { name: "To Task lead · Delivery unconfirmed" });
	expect(within(article).getByText("Delivery unconfirmed")).toHaveClass("text-status-needs-you");
	expect(within(article).getByText(diagnostic)).toBeVisible();
	expect(within(article).getByText(diagnostic).closest("details")).toBeNull();
	expect(article.querySelector("details")).not.toHaveAttribute("open");
	expect(screen.queryByText("Pending delivery")).toBeNull();
	expect(article.querySelector("time")).toBeNull();
	// Report acknowledgement retains last_error; a confirmed retry supersedes it.
	const sent = { ...row, revision: 1, detail: { ...row.detail, state: "sent", diagnostic: sourceKind === "worker_report" ? diagnostic : "" }, presentation: { ...row.presentation, delivery: { state: "sent" as const, sentAt: processedAt } } };
	view.rerender(<ChatWorkspace snapshot={snapshot([sent], "completed")} />);
	expect(screen.getByRole("article", { name: "To Task lead · Sent" })).toBeVisible();
	expect(screen.queryByText(diagnostic)).toBeNull();
	if (sourceKind === "worker_report") expect(screen.getByRole("article").querySelector("details")).toHaveTextContent(diagnostic);
});

it("keeps uncertain sends and unsupported outgoing envelopes distinct from pending intake", () => {
	for (const detail of [{ version: 1, state: "unconfirmed" }, { version: 2, state: "pending" }, { state: "pending" }]) {
		const row = outgoing(); row.presentation = presentation("outgoing", "unconfirmed");
		row.detail = { ...row.detail, ...detail } as typeof row.detail;
		const view = renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} />);
		expect(screen.getByText("Delivery unconfirmed")).toHaveClass("text-status-needs-you");
		expect(screen.queryByText("Pending delivery")).toBeNull();
		view.unmount();
	}
});

it("preserves disclosure across refresh, name change and row remount within one Chat", async () => {
	const state = new Map<string, boolean>();
	const view = (p: MessagePresentation, show = true) => <MessageDetailsContext.Provider value={state}>{show && <MessageRow id="stable" text="Check focus" presentation={p} />}</MessageDetailsContext.Provider>;
	const p = presentation(); p.metadata!.summary = "Short summary"; const rendered = render(view(p));
	await userEvent.click(screen.getByText("Details"));
	const next = presentation("incoming", "processed"); next.metadata!.summary = "Short summary"; next.metadata!.sender!.displayName = "Renamed review";
	rendered.rerender(view(next)); expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
	rendered.rerender(view(next, false)); rendered.rerender(view(next));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
});

it("shows accepted outgoing communication outside work folds and replaces only the correlated single command", async () => {
	const tool: ConversationActivity = { ...outgoing(), id: "tool", presentation: undefined, sequence: 2, activityKind: "command", summary: "ao send", detail: { command: "ao send --session recipient --request-id request-1 --message 'Check the focus order.' --notify none", output: "Accepted" } };
	const other = { ...tool, id: "other", sequence: 4, detail: { command: "cat unrelated.txt", output: "Unrelated work" } };
	renderChat(<ChatWorkspace snapshot={snapshot([message(), tool, outgoing(), other], "completed")} />);
	const row = screen.getByRole("article", { name: "To Task lead · Sent" }); expect(row).toBeVisible();
	expect(screen.queryByText("Messaged session")).toBeNull();
	expect(screen.getByRole("list", { name: "Orchestrator commands" })).toBeVisible();
	expect(screen.getByRole("list", { name: "Orchestrator commands" })).toHaveTextContent("ao send --session recipient --request-id request-1");
	await userEvent.click(within(row).getByText("Diagnostics"));
	expect(within(row).getAllByText(/--request-id request-1/).length).toBeGreaterThan(0);
	expect(screen.getByRole("button", { name: /Worked/ })).toBeVisible();
});

it("retains ambiguous, compound, failed, other-recipient and uncorrelated tools", () => {
	const tool: ConversationActivity = { ...outgoing(), id: "tool", presentation: undefined, activityKind: "command", detail: { command: "ao send --request-id request-1 --message test && cat unrelated.txt" } };
	expect(replacedMessageTools([tool, outgoing()]).size).toBe(0);
	tool.detail = { command: "ao send --request-id request-1 --message test" }; tool.status = "failed";
	expect(replacedMessageTools([tool, outgoing()]).size).toBe(0);
	tool.status = "completed";
	expect(replacedMessageTools([tool, outgoing(), { ...outgoing(), id: "second" }]).size).toBe(0);
});

it.each(["\n", "\r\n", "\r"])("keeps newline-separated shell work out of message deduplication (%j)", async (separator) => {
	const command = `ao send --session recipient --request-id request-1 --message test${separator}cat unrelated.txt`;
	const tool: ConversationActivity = { ...outgoing(), id: "multiline-tool", presentation: undefined, sequence: 2, activityKind: "command", summary: "Send and read", detail: { command, output: "Unrelated file content" } };
	expect(replacedMessageTools([tool, outgoing()]).size).toBe(0);
	renderChat(<ChatWorkspace snapshot={snapshot([message(), tool, outgoing()], "completed")} />);
	const row = screen.getByRole("article", { name: "To Task lead · Sent" });
	expect(row).toBeVisible();
	// The unrelated shell output remains on its own activity, never in message Details.
	expect(within(row).queryByText(/Unrelated file content/)).toBeNull();
	const fold = screen.queryByRole("button", { name: /Worked/ });
	if (fold) await userEvent.click(fold);
	const activity = document.querySelector<HTMLElement>('[data-chat-activity-id="multiline-tool"]')!;
	expect(activity).toBeInTheDocument();
	await userEvent.click(within(activity).getAllByRole("button")[0]!);
	await waitFor(() => expect(within(activity).getByText("Unrelated file content")).toBeVisible());
});

it("uses structured provenance for agent opening prompts and preserves native/human and specialized messages", () => {
	const item = message(); item.origin = "human";
	renderChat(<ChatWorkspace snapshot={snapshot([item])} />);
	expect(screen.getByRole("article", { name: /From Keyboard review/ })).toBeVisible();
	delete item.presentation; expect(compactMessagePresentation(item)).toBeUndefined();
	item.presentation = presentation(); item.presentation.metadata!.sourceKind = "future_source";
	expect(compactMessagePresentation(item)).toBeUndefined();
	item.presentation.embedded = true; expect(compactMessagePresentation(item)).toBeUndefined();
});

it.each(["steer", "agent.progress"])("uses structured %s delivery and keeps resource content below its body", async (event) => {
	const item: ConversationActivity = { ...outgoing(), presentation: presentation("incoming", event === "steer" ? "processed" : "recorded"), activityKind: "system", detail: { event: event as "steer", text: "Please check focus order.", senderSessionId: "sender", deliveredBeforeDelete: event === "steer", content: [{ type: "resource", name: "Checklist", uri: "file:///fixture/checklist.txt" }] } };
	item.presentation!.delivery.recordedAt = processedAt;
	renderChat(<ChatWorkspace snapshot={snapshot([item], "completed")} />);
	const row = screen.getByRole("article", { name: event === "steer" ? "From Keyboard review · Processed" : "From Keyboard review · Recorded" });
	if (event === "steer") expect(screen.getByText("Received before it could be deleted.")).toBeVisible();
	expect(within(row).getByText("Checklist")).toBeVisible();
	expect(within(row).getByTestId("message-content")).toContainElement(within(row).getByText("Checklist"));
});

it("correlates generated request receipts without hiding other recipients", () => {
	const tool: ConversationActivity = { ...outgoing(), id: "tool", presentation: undefined, activityKind: "command", detail: { command: "ao send --session recipient --message test", output: "Work request request-1; inspect with: ao work get request-1\n" } };
	expect(replacedMessageTools([tool, outgoing()]).get("outgoing")?.[0]).toBe(tool);
	tool.detail!.command = "ao send --session someone-else --message test";
	expect(replacedMessageTools([tool, outgoing()]).size).toBe(0);
});

it("replaces reports by the exact report receipt and preserves future opaque content", () => {
	const row = outgoing(); row.presentation!.metadata!.reportId = "report-1";
	const tool: ConversationActivity = { ...row, id: "report-tool", presentation: undefined, activityKind: "command", detail: { command: "ao report --checkpoint --note 'Checks passed'", output: "Recorded report report-1. Queued for the project orchestrator; do not resend. Inspect saved reports with ao report list.\n" } };
	expect(replacedMessageTools([tool, row]).get(row.id)).toEqual([tool]);
	row.detail = { ...row.detail, content: { future: "request payload" } as never };
	renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} />);
	expect(screen.getByRole("article", { name: "To Task lead · Sent" })).toBeVisible();
});

it("opens exact encoded session and artifact links through the owning Chat", async () => {
	const { ChatLinkProvider } = await import("../../renderer/components/chat/ChatMarkdown");
	const onOpen = vi.fn(); const p = presentation();
	p.metadata!.sender = { kind: "session", sessionId: "agent-a", projectId: "project-b", displayName: "Captured name" };
	render(<ChatLinkProvider remoteHost sessionId="viewer" sessionLinkHostId="owning-host" onSessionLinkOpen={onOpen}>
		<MessageRow id="links" text="[Checklist](ao://sessions/project-b/agent-a/artifacts/check%20list.md)" presentation={p} />
	</ChatLinkProvider>);
	// Test link routing without starting hover preview timers on pointer entry and focus.
	fireEvent.click(screen.getByRole("link", { name: "Captured name" }));
	expect(onOpen).toHaveBeenLastCalledWith("ao://sessions/project-b/agent-a");
	fireEvent.click(screen.getByRole("link", { name: "Checklist" }));
	expect(onOpen).toHaveBeenLastCalledWith("ao://sessions/project-b/agent-a/artifacts/check%20list.md");
});

it.each([false, true])("renders retained outgoing attachment JSON (request envelope=%s)", async (envelope) => {
	const content = [{ type: "resource", name: "Outgoing checklist", uri: "file:///fixture/checklist.txt" }];
	const row = outgoing(); row.detail = { ...row.detail, content: JSON.stringify(envelope ? { text: "Check focus", content } : content) as never };
	renderChat(<ChatWorkspace snapshot={snapshot([row], "completed")} />);
	expect(screen.getByText("Outgoing checklist")).toBeVisible();
});

it("keeps disclosures closed when switching to another host with colliding session and source IDs", async () => {
	const { ChatLinkProvider } = await import("../../renderer/components/chat/ChatMarkdown");
	const view = (host: string) => <ChatLinkProvider remoteHost sessionId="same-session" sessionLinkHostId={host}>
		<MessageRow key={host} id="same-source" text="Check the host-specific result" presentation={{ ...presentation(), metadata: { ...presentation().metadata!, summary: "Short summary" } }} />
	</ChatLinkProvider>;
	const rendered = render(view("a"));
	await userEvent.click(screen.getByText("Details"));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
	rendered.rerender(view("b"));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "false");
});

it("moves the same queued incoming source to its accepted steer without duplicating it", () => {
	const source = message(); source.turnId = "queued-source"; source.sequence = 2;
	const prompt: ConversationMessage = { ...source, id: "prompt", turnId: "active", sequence: 1, origin: "human", senderSessionId: undefined, presentation: undefined, text: "Review the changes" };
	const before: ConversationMessage = { ...prompt, id: "before", sequence: 3, role: "assistant", text: "Work before the correction" };
	const initial: ConversationSnapshot = { ...chatFixtureEmpty, items: [prompt, source, before], latestSequence: 3, turns: [{ id: "active", state: "running", requestedAt: queuedAt, startedAt: queuedAt }, { id: source.turnId, state: "queued", requestedAt: queuedAt }] };
	const view = renderChat(<ChatWorkspace snapshot={initial} />);
	expect(screen.getByRole("article", { name: "From Keyboard review · Queued" })).toBeVisible();
	const steer: ConversationActivity = { kind: "activity", id: "accepted-steer", turnId: "active", sequence: 4, revision: 0, activityKind: "system", status: "completed", summary: "Use the release branch", detail: { event: "steer", text: "Use the release branch", senderSessionId: "sender", providerInputSourceTurnIds: [source.turnId] }, createdAt: processedAt };
	const accepted: ConversationSnapshot = { ...initial, latestSequence: 5, turns: initial.turns.slice(0, 1), batchedDeliveries: [{ turnId: source.turnId, deliveredWithTurnId: "active", steerActivityId: steer.id }], items: [prompt, { ...source, revision: 1, presentation: presentation("incoming", "processed") }, before, steer, { ...before, id: "after", sequence: 5, text: "Work after the correction" }] };
	view.rerender(<ChatWorkspace snapshot={accepted} />);
	const row = screen.getByRole("article", { name: "From Keyboard review · Processed" });
	expect(screen.queryByRole("article", { name: "From Keyboard review · Queued" })).toBeNull();
	expect([...row.querySelectorAll("time")].map(time => time.dateTime)).toEqual([queuedAt, processedAt]);
	expect(screen.getByText("Work before the correction").compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(row.compareDocumentPosition(screen.getByText("Work after the correction")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

const prefixedFallbacks = [
	{ sourceKind: "agent_message", intent: "decision_request" },
	{ sourceKind: "work_result", intent: "response_result" },
	{ sourceKind: "queue_notice", intent: "workflow_followup", workflow: { state: "started" } },
];
it.each(prefixedFallbacks)("keeps a robot prefix visible without redundant Details for $sourceKind", metadata => {
	const p = presentation(); Object.assign(p.metadata!, metadata);
	const text = ":robot: Please confirm the rollout.";
	render(<MessageRow id="prefixed-fallback" text={text} presentation={p} />);
	expect(document.querySelector("[data-message-body]")).toHaveTextContent("🤖 Please confirm the rollout.");
	expect(screen.queryByRole("button", { name: /^Details:/ })).toBeNull();
	expect(document.querySelector("[data-message-diagnostics] pre")).toHaveTextContent(text);
});
