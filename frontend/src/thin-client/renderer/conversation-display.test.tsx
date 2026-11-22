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
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const view = render(<ContextMeter pending />);
	expect(screen.getByText("Context usage pending")).toHaveAttribute("title", expect.stringContaining("only after a model response"));
	view.rerender(<ContextMeter pending usage={{ contextUsed: 25000, contextWindow: 100000, inputTokens: 0, outputTokens: 0, cachedTokens: 0, totalTokens: 0 }} />);
	expect(screen.queryByText("Context usage pending")).not.toBeInTheDocument();
	expect(screen.getByRole("progressbar", { name: "Context window used" })).toHaveAttribute("aria-valuenow", "25");
});
it("orders orchestrators, pinned tasks and active state groups ahead of completed work", () => {
	const session = (id: string, extra: Partial<WorkspaceSession> = {}): WorkspaceSession => ({ id, workspaceId: "p", workspaceName: "P", title: id, provider: "opencode-v2", status: "working", kanbanColumn: "building", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	const groups = projectSessionGroups([
		session("ready-to-merge", { status: "mergeable", kanbanColumn: "ready" }),
		session("done", { status: "merged", kanbanColumn: "ready" }),
		session("work"), session("pin-done", { isPinned: true, status: "merged", kanbanColumn: "ready" }),
		session("attention", { status: "needs_input" }), session("orchestrator", { kind: "orchestrator" }),
		session("archived", { isTerminated: true }),
		session("ready-but-working", { kanbanColumn: "ready", activity: { state: "active", lastActivityAt: "2026-11-22T00:00:00Z" } }),
	]);
	expect(groups.orchestrators.map((s) => s.id)).toEqual(["orchestrator"]);
	expect(groups.pinned.map((s) => s.id)).toEqual(["pin-done"]);
	expect(groups.active.map((s) => s.id)).toEqual(["ready-to-merge", "attention", "ready-but-working", "work"]);
	expect(groups.completed.map((s) => s.id)).toEqual(["done"]);
});

it("uses merged SCM facts for exited tasks while keeping ready or working tasks active", () => {
	const session = (id: string, extra: Partial<WorkspaceSession>): WorkspaceSession => ({ id, workspaceId: "p", workspaceName: "P", title: id, provider: "opencode-v2", status: "exited", kanbanColumn: "ready", updatedAt: "2026-11-22T00:00:00Z", prs: [], ...extra });
	const groups = projectSessionGroups([
		session("merged-exited", { scmStatus: "merged", activity: { state: "exited", lastActivityAt: "2026-11-22T00:00:00Z" } }),
		session("ready-exited", { scmStatus: "mergeable" }),
		session("merged-working", { status: "working", scmStatus: "merged", activity: { state: "active", lastActivityAt: "2026-11-22T00:00:00Z" } }),
	]);
	expect(groups.completed.map((s) => s.id)).toEqual(["merged-exited"]);
	expect(groups.active.map((s) => s.id)).toEqual(expect.arrayContaining(["ready-exited", "merged-working"]));
});
