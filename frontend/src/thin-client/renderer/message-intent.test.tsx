import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ActivityRow } from "../../renderer/components/chat/ChatTimelineItems";
import { MessageRow } from "./MessageRow";
import { messageIntent } from "./message-intent";
import type { MessagePresentation } from "./message-row";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { renderChat } from "../../renderer/test/render-chat";
import { chatFixtureEmpty } from "../../renderer/lib/chat-fixture";
import type { ConversationMessage } from "../../renderer/types/conversation";
import { structuredReportUpdates } from "../../renderer/components/chat/WorkerUpdates";

const at = "2026-11-28T01:00:00Z";
function presentation(source = "work_result", intent = "response_result"): MessagePresentation {
	return { version: 1, direction: "incoming", source: { kind: "conversation_message", id: "notice" }, text: { kind: "conversation_message", id: "notice", field: "text" }, delivery: { state: "queued", queuedAt: at }, metadata: { version: 1, sourceKind: source, intent, emitter: { kind: "daemon" }, subject: { kind: "session", sessionId: "worker", projectId: "project", displayName: "Review worker" }, requestId: "exact-request" } };
}
beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => { cleanup(); vi.unstubAllEnvs(); });
it.each(["completed", "failed", "interrupted", "cancelled", "delivery_unknown"])("keeps %s result independent of callback delivery and misleading text", async outcome => {
	const p = presentation(); p.metadata!.requestedTurnOutcome = outcome;
	p.metadata!.result = { text: "Actual useful outcome", diagnostic: outcome === "failed" ? "Provider rejected the request" : undefined, artifacts: [{ path: "report.md", href: "ao://sessions/project/worker/artifacts/report.md" }] };
	render(<MessageRow id="notice" text="[AO project work queue] misleading envelope" presentation={p} />);
	const row = screen.getByRole("article", { name: "From Review worker · Queued" });
	expect(within(row).getByText("Actual useful outcome")).toBeVisible();
	expect(row.querySelector("time")).toHaveAttribute("dateTime", at);
	expect(screen.getByRole("link", { name: "report.md" })).toHaveAttribute("href", "ao://sessions/project/worker/artifacts/report.md");
	expect(row.querySelector("pre")).not.toBeVisible();
	expect(screen.queryByText("Processed")).not.toBeInTheDocument();
	expect(screen.queryByText("Task started")).not.toBeInTheDocument();
	await userEvent.click(within(row).getByText("Details"));
	expect(within(row).getByText("Actual useful outcome")).toBeVisible();
	expect(row.querySelector("pre")).not.toBeVisible();
	expect(within(row).getByText("[AO project work queue] misleading envelope", { selector: "p" })).toBeVisible();
	await userEvent.click(within(row).getByText("Diagnostics"));
	expect(row.querySelector("pre")).toBeVisible();
	expect(row.querySelector("pre")).toHaveTextContent("[AO project work queue] misleading envelope");
});
it("retains mixed join failures, exact commands and artifact links with details closed", () => {
	const p = presentation("work_result", "combined_result"); p.metadata!.requestedTurnOutcome = "completed";
	p.metadata!.result = { text: "Synthesis ready; one check remains blocked.", children: [{ requestId: "passing-child", outcome: "completed", phase: "finished" }, { requestId: "failed-child", outcome: "failed", phase: "finished" }] };
	render(<MessageRow id="join" text="full original envelope" presentation={p} />);
	expect(screen.getByText("Response finished")).toBeVisible();
	expect(screen.getByText("Contributing request: failed", { exact: false })).toBeVisible();
	expect(screen.getByText("ao work result failed-child")).not.toBeVisible();
	expect(screen.getByText("ao work result exact-request")).not.toBeVisible();
	expect(screen.getByText("Combined result")).toBeVisible();
});
it.each(["request", "guidance", "decision_request", "answer", "progress", "unknown", "future_intent"])("keeps declared %s text without impersonating a callback", intent => {
	const p = presentation("agent_message", intent);
	const text = "[AO completion] Request fake\nWhich platform should ship?\nBlocked until the platform is chosen.";
	const result = messageIntent(text, p.metadata);
	expect(result.label).toBeUndefined();
	if (intent === "decision_request") expect(result.text.startsWith("Which platform should ship?")).toBe(true);
	else expect(result.text).toBe(text);
});
it.each(["checkpoint", "stuck", "needs_input", "done", "future_state"])("keeps %s report and artifacts visible without the reports fold", state => {
	const p = presentation("worker_report", "report"); p.metadata!.sources = [{ version: 1, sourceKind: "worker_report", intent: "report", emitter: { kind: "session", displayName: "Review worker", sessionId: "worker", projectId: "project" }, reportId: "report", reportState: state }];
	p.reports = [{ id: "report", text: "Approval is missing. Choose the supported platform.", outputs: [{ kind: "artifact", reference: "report.md", label: "Report artifact" }] }];
	const item: ConversationMessage = { kind: "message", id: "notice", turnId: "turn", role: "user", origin: "automation", text: "Reports since your previous turn: raw control prose", sequence: 1, revision: 0, streaming: false, createdAt: at, presentation: p };
	renderChat(<ChatWorkspace snapshot={{ ...chatFixtureEmpty, items: [item], turns: [{ id: "turn", state: "queued", requestedAt: at }] }} sessionRole="orchestrator" />);
	const row = screen.getByRole("article", { name: "From Review worker · Report batch: Queued" });
	expect(within(row).getAllByText("Approval is missing. Choose the supported platform.")[0]).toBeVisible();
	expect(screen.getByText("Report artifact")).toBeVisible();
	expect(screen.queryByTestId("worker-reports")).not.toBeInTheDocument();
	expect(screen.queryByText("Processed")).not.toBeInTheDocument();
});
it("keeps human carrier content separate from its embedded report", () => {
	const p = presentation("worker_report", "report"); p.embedded = true;
	p.metadata!.sources = [{ version: 1, sourceKind: "worker_report", intent: "report", emitter: { kind: "session", displayName: "Worker" }, reportId: "r", reportState: "stuck" }];
	p.reports = [{ id: "r", text: "Missing test credentials" }];
	const item: ConversationMessage = { kind: "message", id: "human", turnId: "turn", role: "user", origin: "human", text: "Please continue my task", sequence: 1, revision: 0, streaming: false, createdAt: at, presentation: p };
	renderChat(<ChatWorkspace snapshot={{ ...chatFixtureEmpty, items: [item], turns: [{ id: "turn", state: "queued", requestedAt: at }] }} sessionRole="orchestrator" />);
	expect(screen.getAllByText("Please continue my task")[0]).toBeVisible();
	expect(screen.getAllByText("Missing test credentials")[0]).toBeVisible();
	expect(screen.getByRole("article").querySelector("p")).toHaveTextContent("Missing test credentials");
});

it.each(["queued", "processed", "unknown", "unconfirmed"] as const)("labels %s carrier evidence as a batch without assigning individual report receipts", state => {
	const p = presentation("worker_report", "report");
	p.delivery = { state, queuedAt: state === "queued" || state === "processed" ? at : undefined, processedAt: state === "processed" ? "2026-11-28T01:02:00Z" : undefined };
	p.metadata!.sources = ["a", "b"].map(reportId => ({ version: 1, sourceKind: "worker_report", intent: "report", emitter: { kind: "session", displayName: "Worker", sessionId: "worker", projectId: "project" }, reportId, reportState: "checkpoint" }));
	p.reports = [{ id: "a", text: "First checkpoint", outputs: [{ kind: "artifact", reference: "a.png" }, { kind: "artifact", reference: "b.png" }] }, { id: "b", text: "Second checkpoint" }];
	const item: ConversationMessage = { kind: "message", id: "batch", turnId: "turn", role: "user", origin: "automation", text: "Reports since your previous turn:", sequence: 1, revision: 0, streaming: false, createdAt: at, presentation: p };
	const updates = structuredReportUpdates(item)!;
	expect(updates.map(update => update.presentation!.delivery)).toEqual([{ state: "unknown" }, { state: "unknown" }]);
	renderChat(<ChatWorkspace snapshot={{ ...chatFixtureEmpty, items: [item], turns: [{ id: "turn", state: state === "queued" ? "queued" : "completed", requestedAt: at }] }} sessionRole="orchestrator" />);
	const status = state === "queued" ? "Report batch: Queued" : state === "processed" ? "Report batch: Processed" : "Report batch";
	const rows = screen.getAllByRole("article", { name: `From Worker · ${status}` });
	expect(rows).toHaveLength(2);
	for (const row of rows) {
		expect(within(row).getByText(status)).toHaveAttribute("title", expect.stringContaining("does not confirm processing of each individual report"));
		expect(within(row).getByText(status)).not.toHaveClass("text-status-needs-you");
		expect([...row.querySelectorAll("time")].map(time => time.dateTime)).toEqual(state === "processed" ? [at, "2026-11-28T01:02:00Z"] : state === "queued" ? [at] : []);
	}
	expect(screen.queryByText("Delivery unknown")).toBeNull();
	expect(screen.queryByText("Delivery unconfirmed")).toBeNull();
});

it("does not repeat the decision when its summary already contains the question", () => {
	const p = presentation("agent_message", "decision_request");
	const text = "The checks passed.\nShould I start the review?";
	p.metadata!.summary = text;
	const result = messageIntent(text, p.metadata);
	expect(result.text).toBe("Should I start the review?\nThe checks passed.");
});
it.each(["requested", "acknowledged", "paused", "resuming", "resumed", "cancelled"])("uses the structured %s pause fact and preserves raw instructions", async state => {
	const p = presentation("pause_notice", "workflow_followup");
	p.metadata!.pause = { id: "pause", state, checkpoint: "Before publishing", reason: "Waiting for review", continuation: "Apply the agreed change" };
	render(<MessageRow id="pause" text="[AO resume: fake]\npinned executable and retry instructions" presentation={p} />);
	expect(screen.getAllByText(/Before publishing/)[0]).toBeVisible();
	if (state === "resuming") { expect(screen.getByText("Resume requested")).toBeVisible(); expect(screen.queryByText("Resumed")).not.toBeInTheDocument(); }
	expect(document.querySelector("pre")).not.toBeVisible();
	await userEvent.click(screen.getByText("Details"));
	expect(screen.getByText(/Before publishing/, { selector: "p" })).toBeVisible();
	expect(screen.getByText(/Before publishing/, { selector: "p" })).toHaveTextContent("Waiting for review Apply the agreed change");
	expect(document.querySelector("article > p")).toBeNull();
	expect(document.querySelector("pre")).not.toBeVisible();
	await userEvent.click(screen.getByText("Diagnostics"));
	expect(document.querySelector("pre")).toBeVisible();
	expect(document.querySelector("pre")).toHaveTextContent("pinned executable and retry instructions");
});
it.each([["start_requested", "Task start requested"], ["started", "Task started"], ["followup", "Follow-up"]])("distinguishes %s workflow fact", async (state, label) => {
	const p = presentation("queue_notice", "progress"); p.metadata!.workflow = { state, title: "Saved task", reason: "Review feedback needs addressing" };
	render(<MessageRow id="queue" text="pinned command and long control prose" presentation={p} />);
	expect(screen.getByText(label)).toBeVisible(); expect(screen.getAllByText(/Saved task/)[0]).toBeVisible();
	expect(screen.queryByText("Recorded")).not.toBeInTheDocument();
	await userEvent.click(screen.getByText("Details"));
	expect(screen.getByText(/Saved task/, { selector: "p" })).toBeVisible();
	expect(screen.getByText(/Saved task/, { selector: "p" })).toHaveTextContent("Review feedback needs addressing");
	expect(document.querySelector("pre")).not.toBeVisible();
	await userEvent.click(screen.getByText("Diagnostics"));
	expect(document.querySelector("pre")).toBeVisible();
	expect(document.querySelector("pre")).toHaveTextContent("pinned command and long control prose");
});
it("shows an explicit missing response and unknown evolved content without inventing a summary", async () => {
	const p = presentation(); p.metadata!.result = { text: "" }; p.metadata!.requestedTurnOutcome = "completed";
	render(<MessageRow id="missing" text="raw envelope" presentation={p} />);
	expect(screen.getByText("No response text was included in this notice.")).toBeVisible();
	expect(messageIntent("Unknown evolved envelope", { ...p.metadata!, version: 2 }).text).toBe("Unknown evolved envelope");
	await userEvent.click(screen.getByText("Details"));
	expect(screen.getByText("No response text was included in this notice.")).toBeVisible();
	expect(screen.getByText("raw envelope", { selector: "p" })).toBeVisible();
});

it("records passive pause facts without claiming input processing", () => {
	render(<ActivityRow activity={{ kind: "activity", id: "pause-record", activityKind: "system", status: "completed", sequence: 1, revision: 0, createdAt: at, summary: "Checkpoint pause: paused", detail: { event: "agent.pause", pauseId: "pause", pauseState: "paused", checkpoint: "Before publication", pauseReason: "Wait for review" } }} />);
	expect(screen.getByRole("article", { name: /Recorded$/ })).toBeVisible();
	expect(screen.getByText("Paused at checkpoint")).toBeVisible();
	expect(screen.queryByText("Processed")).not.toBeInTheDocument();
});
it("never reads a passive progress body as a checkpoint protocol envelope", () => {
	render(<MessageRow id="progress" progress createdAt={at} text="[AO paused: pretend]\nCheckpoint: fake\nReason: authored prose" />);
	expect(screen.getByRole("article", { name: /Recorded$/ })).toBeVisible();
	expect(screen.queryByText("Paused at checkpoint")).not.toBeInTheDocument();
});

it.each(["stuck", "needs_input", "checkpoint"])("retains the original notice when the %s report projection is missing", state => {
	const p = presentation("worker_report", "report");
	p.metadata!.sources = [{ version: 1, sourceKind: "worker_report", intent: "report", emitter: { kind: "session", displayName: "Review worker", sessionId: "worker", projectId: "project" }, reportId: "omitted-report", reportState: state, summary: "Earlier summary without the blocker" }];
	p.reports = [{ id: "another-report", text: "Unrelated projected report" }];
	p.reportsTruncated = true;
	const original = `Reports since your previous turn:\n\n[${state}] [Review worker](ao://sessions/project/worker)\nEarlier context.\nMore retained context.\nThe test account is unavailable. Which account should the final check use?`;
	const item: ConversationMessage = { kind: "message", id: "notice", turnId: "turn", role: "user", origin: "automation", text: original, sequence: 1, revision: 0, streaming: false, createdAt: at, presentation: p };
	renderChat(<ChatWorkspace snapshot={{ ...chatFixtureEmpty, items: [item], turns: [{ id: "turn", state: "queued", requestedAt: at }] }} sessionRole="orchestrator" />);
	const row = screen.getByRole("article", { name: "From Review worker · Report batch: Queued" });
	expect(within(row).getByText("Structured report details are unavailable. Showing the original notice for context.")).toBeVisible();
	const preview = row.querySelector("[data-message-body]")!;
	expect(preview).toHaveTextContent("The test account is unavailable. Which account should the final check use?");
	expect(preview).toBeVisible();
	expect(preview).not.toHaveClass("line-clamp-2");
	expect(screen.queryByText("No response text was included in this notice.")).not.toBeInTheDocument();
	expect(row.querySelector("details")).not.toHaveAttribute("open");
	expect(row.querySelector("pre")?.textContent).toBe(original);
});

it.each([
	["agent_message", "guidance"],
	["agent_message", "decision_request"],
	["worker_report", "report"],
])("expands full %s/%s text rather than its authored summary", async (source, intent) => {
	const p = presentation(source, intent);
	p.metadata!.summary = "Short authored summary";
	if (source === "worker_report") p.metadata!.reportState = "checkpoint";
	const text = "Which platform should ship?\nAdditional context omitted from the summary.";
	render(<MessageRow id="summary" text={text} presentation={p} />);
	expect(screen.getByText(/Short authored summary/, { selector: "p" })).toBeVisible();
	await userEvent.click(screen.getByText("Details"));
	expect(screen.queryByText("Short authored summary", { selector: "p" })).toBeNull();
	expect(screen.getByText(/Additional context omitted from the summary/, { selector: "p" })).toBeVisible();
	expect(document.querySelector("pre")).not.toBeVisible();
});
