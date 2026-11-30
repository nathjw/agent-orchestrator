import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { MessageRow } from "./MessageRow";
import type { MessagePresentation } from "./message-row";
import { MessageDetailsContext } from "./message-details-context";
import { completeMessageText } from "./message-intent";

function presentation(source = "agent_message", intent = "guidance"): MessagePresentation {
	return { version: 1, direction: "incoming", source: { kind: "conversation_message", id: "notice" }, text: { kind: "conversation_message", id: "notice", field: "text" }, delivery: { state: "queued" }, metadata: { version: 1, sourceKind: source, intent, emitter: { kind: "daemon" } } };
}
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

it("keeps the full task prompt readable when workflow metadata contains only its title", async () => {
	const p = presentation("queue_notice", "task_start_request");
	p.metadata!.workflow = { title: "Repair settings navigation", state: "start_requested" };
	const text = "Preserve keyboard focus after saving.\n\nAcceptance criteria:\n- Escape closes the dialog.\n- Tab reaches every control.\n\nVerify the real desktop before publishing.";
	render(<MessageRow id="task" text={text} presentation={p} />);
	const content = screen.getByTestId("message-content");
	expect(within(content).getByText("Repair settings navigation")).toBeVisible();
	expect(within(content).queryByText("Escape closes the dialog.")).toBeNull();
	await userEvent.click(screen.getByRole("button", { name: /^Details:/ }));
	expect(screen.getByTestId("message-content")).toBe(content);
	expect(within(content).getByText(/Repair settings navigation/)).toBeVisible();
	expect(within(content).getByText("Escape closes the dialog.")).toBeVisible();
	expect(within(content).getByText("Tab reaches every control.")).toBeVisible();
	expect(within(content).getByText("Verify the real desktop before publishing.")).toBeVisible();
	expect(screen.getByText("Diagnostics").closest("details")).not.toHaveAttribute("open");
});

it.each(["result", "pause", "workflow"])("expands both original detail and supplemental %s content", async kind => {
	const p = presentation(kind === "result" ? "work_result" : kind === "pause" ? "pause_notice" : "queue_notice", kind === "result" ? "response_result" : "workflow_followup");
	if (kind === "result") p.metadata!.result = { text: "Structured outcome" };
	if (kind === "pause") p.metadata!.pause = { id: "pause", state: "paused", checkpoint: "Structured checkpoint", reason: "Wait for approval" };
	if (kind === "workflow") p.metadata!.workflow = { state: "followup", title: "Structured follow-up", reason: "Check the release notes" };
	render(<MessageRow id="supplemental" text="Original detail that must remain readable." presentation={p} />);
	const content = screen.getByTestId("message-content");
	expect(content).toHaveTextContent("Structured");
	await userEvent.click(screen.getByRole("button", { name: /^Details:/ }));
	expect(content).toHaveTextContent("Structured");
	expect(within(content).getByText("Original detail that must remain readable.")).toBeVisible();
	expect(document.querySelector("pre")).not.toBeVisible();
});

it.each(["report actions", "attachment children", "structured artifacts"])("keeps %s after the body in the same content region", async source => {
	const p = presentation(source === "structured artifacts" ? "work_result" : "agent_message", source === "structured artifacts" ? "response_result" : "guidance");
	const link = <a href="ao://sessions/project/worker/artifacts/report.md">report.md</a>;
	if (source === "structured artifacts") p.metadata!.result = { text: "Compact outcome", artifacts: [{ path: "report.md", href: "ao://sessions/project/worker/artifacts/report.md" }] };
	else p.metadata!.summary = "Compact outcome";
	render(<MessageRow id="attachment" text="The complete outcome with additional context." presentation={p} actions={source === "report actions" ? link : undefined}>{source === "attachment children" ? link : undefined}</MessageRow>);
	const content = screen.getByTestId("message-content");
	const attachment = within(content).getByRole("link", { name: "report.md" });
	const body = content.querySelector("[data-message-body]")!;
	for (let i = 0; i < 3; i++) {
		expect(within(content).getByRole("link", { name: "report.md" })).toBe(attachment);
		expect(content.querySelector("[data-message-body]")).toBe(body);
		expect(body.compareDocumentPosition(attachment) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(attachment).toBeVisible();
		await userEvent.click(screen.getByRole("button", { name: /^Details:/ }));
	}
});

it("omits redundant Details even when a short result has technical inspection commands", async () => {
	const p = presentation("work_result", "response_result");
	p.metadata!.result = { text: "All checks passed." };
	p.metadata!.requestId = "request-short";
	render(<MessageRow id="short" text="All checks passed." presentation={p} />);
	expect(screen.queryByRole("button", { name: /^Details:/ })).toBeNull();
	expect(screen.getByText("Diagnostics")).toBeVisible();
	expect(document.querySelectorAll("details")).toHaveLength(1);
	expect(screen.getByText("ao work result request-short")).not.toBeVisible();
	await userEvent.click(screen.getByText("Diagnostics"));
	expect(screen.getByText("ao work result request-short")).toBeVisible();
	expect(screen.getByText("All checks passed.", { selector: "p" })).toBeVisible();
});

it("offers Details for measured overflow and removes it when a resize reveals all the text", async () => {
	let naturalHeight = 20;
	const callbacks = new Set<() => void>();
	vi.stubGlobal("ResizeObserver", class { constructor(private callback: () => void) { callbacks.add(callback); } observe() {} disconnect() { callbacks.delete(this.callback); } });
	vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? naturalHeight : 0; });
	vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? this.classList.contains("line-clamp-2") ? Math.min(40, naturalHeight) : naturalHeight : 0; });
	render(<MessageRow id="resize" text="A message which wraps in the narrow window." />);
	expect(screen.queryByRole("button", { name: /^Details:/ })).toBeNull();
	naturalHeight = 80;
	act(() => { for (const callback of [...callbacks]) callback(); });
	const button = screen.getByRole("button", { name: /^Details:/ });
	expect(button).toHaveAttribute("aria-expanded", "false");
	expect(screen.getByText("Diagnostics")).not.toBeVisible();
	button.focus();
	await userEvent.keyboard("{Enter}");
	expect(button).toHaveAttribute("aria-expanded", "true");
	expect(document.querySelector("[data-message-body]")).not.toHaveClass("line-clamp-2");
	await userEvent.keyboard(" ");
	expect(button).toHaveAttribute("aria-expanded", "false");
	naturalHeight = 20;
	act(() => { for (const callback of [...callbacks]) callback(); });
	expect(screen.queryByRole("button", { name: /^Details:/ })).toBeNull();
	expect(screen.getByText("Diagnostics")).toBeVisible();
});

it("retains expansion within its Chat scope and resets it on a host/session scope change", async () => {
	const p = presentation(); p.metadata!.summary = "Compact message";
	const scope = new Map<string, boolean>();
	const view = (state: Map<string, boolean>) => <MessageDetailsContext.Provider value={state}><MessageRow id="same-id" text="The complete message." presentation={p} /></MessageDetailsContext.Provider>;
	const rendered = render(view(scope));
	await userEvent.click(screen.getByRole("button", { name: /^Details:/ }));
	rendered.rerender(<MessageDetailsContext.Provider value={scope} />);
	rendered.rerender(view(scope));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "true");
	rendered.rerender(view(new Map()));
	expect(screen.getByRole("button", { name: /^Details:/ })).toHaveAttribute("aria-expanded", "false");
});

it("does not repeat structured lines already present in the original body", () => {
	expect(completeMessageText("Checkpoint: Before publication\nReason: Wait for approval\nFull instruction.", "Before publication\nWait for approval")).toBe("Checkpoint: Before publication\nReason: Wait for approval\nFull instruction.");
	expect(completeMessageText("Task detail.", "Task title\nMore context")).toBe("Task title\nMore context\n\nTask detail.");
	expect(completeMessageText("Do not concatenate outputs.", "cat")).toBe("cat\n\nDo not concatenate outputs.");
});

it("reveals a clipped link when keyboard navigation reaches the message body", async () => {
	vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 200 : 0; });
	vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 40 : 0; });
	render(<MessageRow id="keyboard" text={"Context. ".repeat(40) + "[Report](ao://sessions/project/worker/artifacts/report.md)"} />);
	const button = screen.getByRole("button", { name: /^Details:/ });
	expect(button).toHaveAttribute("aria-expanded", "false");
	await userEvent.tab();
	expect(screen.getByRole("link", { name: "Report" })).toHaveFocus();
	expect(button).toHaveAttribute("aria-expanded", "true");
	expect(document.querySelector("[data-message-body]")).not.toHaveClass("line-clamp-2");
});

it.each(["contained summary", "summary-only links", "structured excerpt"])("reveals focused controls in a differing %s without replacing them", async kind => {
	vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 200 : 0; });
	vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return this.hasAttribute("data-message-body") ? 40 : 0; });
	const summary = "Context. ".repeat(40) + "[Report](ao://sessions/project/worker/artifacts/report.md) [Evidence](ao://sessions/project/worker/artifacts/evidence.md)";
	const p = presentation(kind === "structured excerpt" ? "work_result" : "agent_message");
	if (kind === "structured excerpt") { p.metadata!.result = { text: summary }; p.metadata!.requestedTurnOutcome = "completed"; }
	else p.metadata!.summary = summary;
	const text = kind === "contained summary" ? summary + "\n\nAdditional original detail." : "Additional original detail.";
	render(<MessageRow id="summary-keyboard" text={text} presentation={p} />);
	const body = document.querySelector("[data-message-body]")!;
	const report = screen.getByRole("link", { name: "Report" });
	const evidence = screen.getByRole("link", { name: "Evidence" });
	const details = screen.getByRole("button", { name: /^Details:/ });
	expect(body).toHaveClass("line-clamp-2");
	await userEvent.tab();
	expect(report).toHaveFocus();
	expect(screen.getByRole("link", { name: "Report" })).toBe(report);
	expect(body).not.toHaveClass("line-clamp-2");
	expect(details).toHaveAttribute("aria-expanded", "false");
	await userEvent.tab();
	expect(evidence).toHaveFocus();
	expect(body).not.toHaveClass("line-clamp-2");
	await userEvent.tab();
	expect(details).toHaveFocus();
	expect(body).toHaveClass("line-clamp-2");
	await userEvent.keyboard("{Enter}");
	expect(details).toHaveAttribute("aria-expanded", "true");
	expect(body).not.toHaveClass("line-clamp-2");
	expect(body).toHaveTextContent("Additional original detail.");
});
