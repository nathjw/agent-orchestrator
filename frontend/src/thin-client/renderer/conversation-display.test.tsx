import userEvent from "@testing-library/user-event";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { ChatWidthPicker, useChatWidth } from "./chat-width";
import { ContextMeter } from "../../renderer/components/chat/ContextMeter";
import { projectSessionGroups } from "./project-sessions";
import type { WorkspaceSession } from "../../renderer/types/workspace";

afterEach(() => { cleanup(); vi.unstubAllEnvs(); localStorage.removeItem("ao.thin.chat-width.v1"); });
it("updates and persists the shared width preset, including full width", async () => {
	function Current() { const width = useChatWidth(); return <output>{width.maxWidth}</output>; }
	render(<><ChatWidthPicker /><Current /></>);
	expect(screen.getByRole("status")).toHaveTextContent("none");
	await userEvent.click(screen.getByRole("button", { name: "Chat width" }));
	await userEvent.click(await screen.findByRole("menuitem", { name: "Wide" }));
	expect(screen.getByRole("status")).toHaveTextContent("64rem");
	await userEvent.click(screen.getByRole("button", { name: "Chat width" }));
	await userEvent.click(await screen.findByRole("menuitem", { name: "Full width" }));
	expect(screen.getByRole("status")).toHaveTextContent("none");
	expect(localStorage.getItem("ao.thin.chat-width.v1")).toBe("full");
});
it("shows honest pending context usage until provider measurements arrive during a live turn", () => {

	const view = render(<ContextMeter pending />);
	expect(screen.getByText("Context usage pending")).toHaveAttribute("title", expect.stringContaining("only after a model response"));
	view.rerender(<ContextMeter pending usage={{ contextUsed: 25000, contextWindow: 100000, inputTokens: 0, outputTokens: 0, cachedTokens: 0, totalTokens: 0 }} />);
	expect(screen.queryByText("Context usage pending")).not.toBeInTheDocument();
	expect(screen.getByRole("progressbar", { name: "Context window used" })).toHaveAttribute("aria-valuenow", "25");
});
it("orders tasks by Board status then latest activity, without pin overrides", () => {
	const session = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({ id, workspaceId: "p", workspaceName: "P", title: id, provider: "opencode-v2", status: "working", kanbanColumn: "building", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	const groups = projectSessionGroups([
		session("ready-to-merge", { status: "mergeable", kanbanColumn: "ready" }),
		session("held", { taskLifecycle: "on_hold", isPinned: true }),
		session("done", { taskLifecycle: "completed", status: "merged", kanbanColumn: "ready" }),
		session("work", { updatedAt: "2026-11-25T00:00:00Z", activity: { state: "idle", lastActivityAt: "2026-11-20T00:00:00Z" } }),
		session("pin-done", { taskLifecycle: "completed", isPinned: true, status: "merged", kanbanColumn: "ready" }),
		session("attention", { status: "needs_input" }), session("orchestrator", { kind: "orchestrator" }),
		session("recent-work", { activity: { state: "active", lastActivityAt: "2026-11-23T01:00:00+01:00" } }),
		session("invalid-activity", { activity: { state: "idle", lastActivityAt: "invalid" } }),
		session("validating", { kanbanColumn: "validating" }),
		session("review", { kanbanColumn: "needs_review", isPinned: true, pinnedAt: "2026-11-26T00:00:00Z" }),
		session("archived", { isTerminated: true }),
		session("ready-but-working", { kanbanColumn: "ready", activity: { state: "active", lastActivityAt: "2026-11-22T00:00:00Z" } }),
	]);
	expect(groups.orchestrators.map((s) => s.id)).toEqual(["orchestrator"]);
	expect(groups.active.map((s) => s.id)).toEqual(["recent-work", "attention", "invalid-activity", "work", "validating", "review", "ready-but-working", "ready-to-merge"]);
	expect(groups.completed.map((s) => s.id)).toEqual(["done", "pin-done"]);
	expect(groups.onHold.map((s) => s.id)).toEqual(["held"]);
});

it("uses durable completion while keeping merged but uncompleted tasks active", () => {
	const session = (id: string, extra: Partial<WorkspaceSession>): WorkspaceSession => ({ id, workspaceId: "p", workspaceName: "P", title: id, provider: "opencode-v2", status: "exited", kanbanColumn: "ready", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	const groups = projectSessionGroups([
		session("merged-exited", { taskLifecycle: "completed", scmStatus: "merged", activity: { state: "exited", lastActivityAt: "2026-11-22T00:00:00Z" } }),
		session("ready-exited", { scmStatus: "mergeable" }),
		session("merged-uncompleted", { taskLifecycle: "open", scmStatus: "merged" }),
		session("merged-working", { status: "working", scmStatus: "merged", activity: { state: "active", lastActivityAt: "2026-11-22T00:00:00Z" } }),
		session("merged-waiting", { scmStatus: "merged", activity: { state: "waiting_input", lastActivityAt: "2026-11-22T00:00:00Z" } }),
		session("merged-blocked", { scmStatus: "merged", activity: { state: "blocked", lastActivityAt: "2026-11-22T00:00:00Z" } }),
	]);
	expect(groups.completed.map((s) => s.id)).toEqual(["merged-exited"]);
	expect(groups.active.map((s) => s.id)).toEqual(expect.arrayContaining(["ready-exited", "merged-uncompleted", "merged-working", "merged-waiting", "merged-blocked"]));
});
