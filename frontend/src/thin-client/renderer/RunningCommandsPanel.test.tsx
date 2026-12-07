import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { ActivityRow } from "../../renderer/components/chat/ChatTimelineItems";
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
const content = (text: string) => [{ type: "content", content: { type: "text", text } }];
const launch = (extra: Partial<ConversationActivity> = {}) => command("background-launch", {
	activityKind: "mcp_tool", status: "completed", summary: "bash", sequence: 2,
	detail: { input: { command: "sleep 30; echo finished", run_in_background: true, workdir: "/asb/repo" },
		output: "", content: content("started background job bash-d6feb1348d014fa4") },
	...extra,
});
const wait = (extra: Partial<ConversationActivity> = {}) => command("background-wait", {
	activityKind: "mcp_tool", status: "pending", summary: "job_output", sequence: 4,
	detail: { input: { job_id: "bash-d6feb1348d014fa4", timeout_ms: 40000, wait: true }, output: "" },
	...extra,
});
const monitor = (extra: Partial<ConversationActivity> = {}) => command("monitor-launch", {
	activityKind: "mcp_tool", status: "completed", summary: "Watch CI", sequence: 2,
	detail: { providerToolName: "Monitor", input: { command: "gh pr checks 42 --watch", persistent: true, cwd: "/asb/repo" }, output: '[{"type":"text","text":"Monitor started (task watch-1, persistent)."}]',
		content: content("Monitor started (task watch-1, persistent — runs until TaskStop or session end). You will be notified on each event.") },
	...extra,
});
const monitorEvent = (status = "", output = "", extra: Partial<ConversationActivity> = {}) => command("monitor-event", {
	activityKind: "system", status: "completed", sequence: 3,
	detail: { event: "claude.background_task", backgroundTask: { id: "watch-1", status }, output },
	...extra,
});
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

it("waits five seconds before showing a quiet command without needing snapshot updates", () => {
	vi.useFakeTimers();
	vi.setSystemTime(new Date(at));
	const { rerender } = render(<RunningCommandsPanel snapshot={snapshot([command("slow")])} />);
	act(() => vi.advanceTimersByTime(4999));
	expect(screen.queryByRole("region")).not.toBeInTheDocument();
	act(() => vi.advanceTimersByTime(1));
	expect(screen.getByText("1 command in progress")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={snapshot([command("slow", { status: "completed" })])} />);
	expect(screen.queryByRole("region")).not.toBeInTheDocument();
	expect(vi.getTimerCount()).toBe(0);
});

it("never shows a quick command and gives a subsequent command its own delay", () => {
	vi.useFakeTimers();
	vi.setSystemTime(new Date(at));
	const { rerender } = render(<RunningCommandsPanel snapshot={snapshot([command("quick")])} />);
	act(() => vi.advanceTimersByTime(3000));
	rerender(<RunningCommandsPanel snapshot={snapshot([command("quick", { status: "completed" })])} />);
	act(() => vi.advanceTimersByTime(5000));
	expect(screen.queryByRole("region")).not.toBeInTheDocument();
	const next = command("next", { createdAt: new Date().toISOString() });
	rerender(<RunningCommandsPanel snapshot={snapshot([next])} />);
	act(() => vi.advanceTimersByTime(4999));
	expect(screen.queryByRole("region")).not.toBeInTheDocument();
	act(() => vi.advanceTimersByTime(1));
	expect(screen.getByText("1 command in progress")).toBeVisible();
});

it("delays each concurrent command without resetting its age on output updates", () => {
	vi.useFakeTimers();
	vi.setSystemTime(new Date(at));
	const first = command("first");
	const { rerender } = render(<RunningCommandsPanel snapshot={snapshot([first])} />);
	act(() => vi.advanceTimersByTime(5000));
	const second = command("second", { createdAt: new Date().toISOString() });
	rerender(<RunningCommandsPanel snapshot={snapshot([first, second])} />);
	expect(screen.getByText("1 command in progress")).toBeVisible();
	act(() => vi.advanceTimersByTime(4000));
	rerender(<RunningCommandsPanel snapshot={snapshot([first, {
		...second, detail: { ...second.detail, output: "Still working" },
	}])} />);
	expect(screen.getByText("1 command in progress")).toBeVisible();
	act(() => vi.advanceTimersByTime(1000));
	expect(screen.getByText("2 commands in progress")).toBeVisible();
});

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

it("shows DSH's blocking job_output as the original background command, then removes the finished wait", async () => {
	const { rerender } = render(<RunningCommandsPanel snapshot={snapshot([wait(), launch()])} />);
	await userEvent.click(screen.getByText("1 command in progress"));
	expect(screen.getByText("Waiting for background process")).toBeVisible();
	expect(screen.getByText("Background command · Job bash-d6feb1348d014fa4")).toBeVisible();
	expect(screen.getByText("sleep 30; echo finished", { selector: "pre" })).toBeVisible();
	expect(screen.getByText("/asb/repo")).toBeVisible();
	expect(screen.getByText("No output yet. Waiting for the command to finish…")).toBeVisible();
	expect(screen.queryByText("started background job bash-d6feb1348d014fa4")).not.toBeInTheDocument();
	rerender(<RunningCommandsPanel snapshot={snapshot([launch(), wait({ status: "running", detail: {
		input: { job_id: "bash-d6feb1348d014fa4", wait: true }, content: content("background 30s started"),
	} })])} />);
	expect(screen.getByText("background 30s started")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={snapshot([launch(), wait({ status: "completed" })])} />);
	expect(screen.queryByRole("region", { name: "Commands in progress" })).not.toBeInTheDocument();
});

it("recognizes timeout-to-background receipts and retains the last observed output during a wait", () => {
	const start = launch({ detail: {
		input: { command: "sleep 10; echo done", timeoutMs: 1000 },
		content: content("starting\n[still running after 1000ms; moved to background job bash-d6feb1348d014fa4]"),
	} });
	const read = wait({ id: "read", sequence: 3, status: "completed", detail: {
		input: { job_id: "bash-d6feb1348d014fa4" }, content: content("tick 1\n[status: running]"),
	} });
	const [result] = runningCommands(snapshot([wait(), read, start]));
	expect(result.detail).toMatchObject({ command: "sleep 10; echo done", output: "tick 1\n[status: running]" });
	expect(result.backgroundJobId).toBe("bash-d6feb1348d014fa4");
});

it("uses only the matching job launch and can show a wait when its launch is outside the loaded page", () => {
	const old = launch({ turnId: "old" });
	const other = launch({ id: "other", sequence: 3, detail: {
		input: { command: "unrelated command" }, content: content("started background job bash-other"),
	} });
	expect(runningCommands(snapshot([old, other, wait()]))[0].detail?.command).toBe("sleep 30; echo finished");
	expect(runningCommands(snapshot([wait()]))[0].detail?.command).toBe("Background job bash-d6feb1348d014fa4");
	expect(runningCommands(snapshot([old, wait()], { turns: [
		{ id: "old", state: "completed", rolledBack: true, requestedAt: at },
		{ id: "live", state: "running", requestedAt: at },
	] }))[0].detail?.command).toBe("Background job bash-d6feb1348d014fa4");
});

it("does not infer live background processes from completed launches, reads, kills or blocked requests", () => {
	for (const items of [
		[launch()],
		[launch(), wait({ status: "completed" })],
		[launch(), wait({ status: "failed" })],
		[launch(), wait({ summary: "job_kill" })],
		[launch(), wait({ detail: { input: { job_id: "bash-d6feb1348d014fa4", wait: false } } })],
		[launch(), wait(), command("approval", { activityKind: "approval", status: "pending" })],
		[launch(), wait({ turnId: "old" })],
	]) expect(runningCommands(snapshot(items))).toEqual([]);
	expect(runningCommands(snapshot([launch(), wait()], { controller: { state: "stopped" } }))).toEqual([]);
});

it("displays ACP shell text content even when detail.output is empty", async () => {
	render(<RunningCommandsPanel snapshot={snapshot([command("acp", {
		activityKind: "mcp_tool", detail: { input: { command: "make build" }, output: "", content: content("build progress") },
	})])} />);
	await userEvent.click(screen.getByText("1 command in progress"));
	expect(screen.getByText("build progress")).toBeVisible();
});

it("shows a completed Claude Monitor launch as a background command and updates its output", async () => {
	const { rerender } = render(<RunningCommandsPanel snapshot={snapshot([monitor()])} />);
	await userEvent.click(screen.getByText("1 command in progress"));
	expect(screen.getByText("Waiting for background process")).toBeVisible();
	expect(screen.getByText("Background command · Job watch-1")).toBeVisible();
	expect(screen.getByText("gh pr checks 42 --watch", { selector: "pre" })).toBeVisible();
	expect(screen.getByText("/asb/repo")).toBeVisible();
	expect(screen.getByText("No output yet. Waiting for the command to finish…")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={snapshot([monitorEvent("", "Checks: 2 pending"), monitor()])} />);
	expect(screen.getByText("Checks: 2 pending")).toBeVisible();
	rerender(<RunningCommandsPanel snapshot={snapshot([monitor(), monitorEvent("completed")])} />);
	expect(screen.queryByRole("region", { name: "Commands in progress" })).not.toBeInTheDocument();
});

it("tracks persistent monitors across settled turns without reviving terminated or rolled-back work", () => {
	const turns = [{ id: "live", state: "completed" as const, requestedAt: at }];
	expect(runningCommands(snapshot([monitor()], { turns, controller: { state: "ready" } }))).toHaveLength(1);
	for (const status of ["completed", "failed", "stopped", "killed", "paused"]) {
		expect(runningCommands(snapshot([monitor(), monitorEvent(status)]))).toEqual([]);
		// Fast tasks can end before the tool's start receipt is delivered.
		expect(runningCommands(snapshot([monitorEvent(status, "", { sequence: 1 }), monitor()]))).toEqual([]);
	}
	expect(runningCommands(snapshot([monitor()], { turns: [{ ...turns[0], rolledBack: true }] }))).toEqual([]);
	expect(runningCommands(snapshot([monitor()], { controller: { state: "stopped" } }))).toEqual([]);
	const reset = monitorEvent("", "", { detail: { event: "claude.background_tasks_reset" } });
	expect(runningCommands(snapshot([monitor(), reset]))).toEqual([]);
	expect(runningCommands(snapshot([monitor(), monitorEvent("", "", { detail: { event: "provider_switch" } })]))).toEqual([]);
});

it("matches monitor events by task ID and keeps the last output through status-only updates", () => {
	const other = monitorEvent("failed", "Other output", { detail: {
		event: "claude.background_task", backgroundTask: { id: "watch-other", status: "failed" }, output: "Other output",
	} });
	const result = runningCommands(snapshot([monitor(), monitorEvent("", "Check 1 passed"), other,
		monitorEvent("running", "", { sequence: 4 })]));
	expect(result).toHaveLength(1);
	expect(result[0].detail?.output).toBe("Check 1 passed");
	expect(runningCommands(snapshot([monitorEvent("running", "Check 1 passed")]))).toEqual([]);
});

it("uses reported expiry rather than input timeouts and requires a confirmed shell Monitor receipt", () => {
	const deadline = monitor({ detail: { toolName: "Monitor", input: { command: "tail -f build.log", timeout_ms: 5000 },
		output: "Monitor started (task watch-1, timeout 5000ms)." } });
	// The old tool timestamp can include time spent waiting for approval.
	expect(runningCommands(snapshot([deadline]))).toHaveLength(1);
	expect(runningCommands(snapshot([deadline, monitorEvent("stopped", "[Monitor expired after 5 seconds.]")]))).toEqual([]);
	for (const item of [
		monitor({ status: "failed" }),
		monitor({ detail: { providerToolName: "Monitor", input: { command: "tail -f build.log" }, output: "Denied" } }),
		monitor({ detail: { providerToolName: "Other", input: { command: "echo Monitor" }, output: "Monitor started (task watch-1, timeout 5000ms)." } }),
		monitor({ detail: { providerToolName: "Monitor", input: { ws: { url: "wss://example.test/events" } }, output: "Monitor started (task watch-1, persistent)." } }),
	]) expect(runningCommands(snapshot([item]))).toEqual([]);
});

it("keeps task lifecycle receipts out of the transcript while the command panel shows their output", () => {
	const event = monitorEvent("", "Check 1 passed");
	render(<><ActivityRow activity={event} /><RunningCommandsPanel snapshot={snapshot([monitor(), event])} /></>);
	expect(screen.queryByText("monitor-event")).not.toBeInTheDocument();
	expect(screen.getByText("Check 1 passed")).toBeInTheDocument();
});
