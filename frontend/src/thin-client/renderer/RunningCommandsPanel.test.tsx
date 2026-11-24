import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import type { ConversationActivity, ConversationSnapshot } from "../../renderer/types/conversation";
import { RunningCommandsPanel, runningCommands } from "./RunningCommandsPanel";

const at = "2026-11-24T00:00:00Z";
const command = (id: string, extra: Partial<ConversationActivity> = {}): ConversationActivity => ({
	kind: "activity",
	id,
	turnId: "live",
	sequence: 1,
	revision: 0,
	activityKind: "command",
	status: "running",
	summary: id,
	createdAt: at,
	detail: { command: "npm test", cwd: "/asb/repo", processId: "process-7" },
	...extra,
});
const snapshot = (items: ConversationActivity[], extra: Partial<ConversationSnapshot> = {}): ConversationSnapshot => ({
	...chatFixture,
	controller: { state: "busy" },
	turns: [{ id: "live", state: "running", requestedAt: at, startedAt: at }],
	items,
	...extra,
});
afterEach(cleanup);

it("includes native commands and ACP/MCP shell inputs in a live turn", () => {
	const value = snapshot([
		command("native"),
		command("acp", {
			activityKind: "mcp_tool",
			status: "pending",
			detail: { input: { command: "go test ./...", description: "Run tests" } },
		}),
	]);
	expect(runningCommands(value).map((item) => item.id)).toEqual(["native", "acp"]);
});
it("does not label history, settled tools or non-command work as running shells", () => {
	const value = snapshot([
		command("completed", { status: "completed" }),
		command("exit", { detail: { command: "exit", exitCode: 0 } }),
		command("failed", { status: "failed" }),
		command("history", { turnId: "old" }),
		command("web", { detail: { text: "Search query" } }),
		command("reason", { activityKind: "reasoning" }),
	]);
	expect(runningCommands(value)).toEqual([]);
	expect(runningCommands(snapshot([command("c")], { controller: { state: "stopped" } }))).toEqual([]);
	expect(
		runningCommands(snapshot([command("c")], { turns: [{ id: "live", state: "completed", requestedAt: at }] })),
	).toEqual([]);
	expect(
		runningCommands(
			snapshot([command("c")], { turns: [{ id: "live", state: "running", rolledBack: true, requestedAt: at }] }),
		),
	).toEqual([]);
});
it("separates pending approvals from pending shell execution", () => {
	const approval = command("approval", { activityKind: "approval", status: "pending" });
	expect(runningCommands(snapshot([command("pending", { status: "pending" }), approval]))).toEqual([]);
	expect(runningCommands(snapshot([command("already-running"), approval])).map((item) => item.id)).toEqual([
		"already-running",
	]);
});
it("keeps a visible waiting indicator, exposes commands/output, and clears completed work", async () => {
	const value = snapshot([command("Test suite")]);
	const { rerender } = render(<RunningCommandsPanel snapshot={value} />);
	const panel = screen.getByRole("region", { name: "Commands in progress" });
	expect(within(panel).getByText("1 command in progress")).toBeVisible();
	expect(within(panel).getByText("Waiting for result")).toBeVisible();
	await userEvent.click(within(panel).getByText("1 command in progress"));
	expect(within(panel).getByText("No output yet. Waiting for the command to finish…")).toBeVisible();
	expect(within(panel).getByText("/asb/repo")).toBeVisible();
	expect(within(panel).getByText("Command · Process process-7")).toBeVisible();
	rerender(
		<RunningCommandsPanel
			snapshot={snapshot([command("Test suite", { detail: { command: "npm test", output: "23 tests passed" } })])}
		/>,
	);
	expect(within(panel).getByText("23 tests passed")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={snapshot([command("Test suite", { status: "completed" })])} />);
	expect(screen.queryByRole("region", { name: "Commands in progress" })).not.toBeInTheDocument();
});
it("lists concurrent commands and suppresses live claims while paused", async () => {
	const value = snapshot([
		command("first"),
		command("second", { detail: { command: "make build", output: "x".repeat(17000), outputTruncated: true } }),
	]);
	const { rerender } = render(<RunningCommandsPanel snapshot={value} />);
	await userEvent.click(screen.getByText("2 commands in progress"));
	expect(screen.getAllByRole("article")).toHaveLength(2);
	expect(screen.getByText("Showing the latest available output.")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={value} paused />);
	expect(screen.queryByRole("region", { name: "Commands in progress" })).not.toBeInTheDocument();
});
