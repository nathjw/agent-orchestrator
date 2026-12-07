import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { ContextMeter } from "../../renderer/components/chat/ContextMeter";
import { chatFixtureLongHistory } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";

beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => { cleanup(); vi.unstubAllEnvs(); vi.restoreAllMocks(); });

it("keeps full-width chat's quick-jump rail available and keyboard-operable beside the text", () => {
	const original = HTMLElement.prototype.getBoundingClientRect;
	const rect = (left: number, width: number) => ({ x: left, y: 0, left, right: left + width, top: 0, bottom: 800, width, height: 800 }) as DOMRect;
	vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
		if (this.dataset.testid === "chat-conversation-minimap") return rect(900 - 28, 24);
		if (this.parentElement?.getAttribute("role") === "log" && this.classList.contains("max-w-3xl")) {
			const rightPadding = Number.parseFloat(this.parentElement.style.paddingRight || "0") * 16;
			return rect(16, 900 - 16 - rightPadding);
		}
		return original.call(this);
	});
	renderChat(<ChatWorkspace snapshot={chatFixtureLongHistory(8)} />);
	const rail = screen.getByRole("scrollbar", { name: "Conversation scrollbar" });
	expect(rail).toHaveAttribute("aria-hidden", "false");
	expect(rail).toHaveAttribute("tabindex", "0");
	const log = screen.getByRole("log");
	Object.defineProperties(log, { scrollHeight: { configurable: true, value: 4000 }, clientHeight: { configurable: true, value: 800 }, scrollTop: { configurable: true, writable: true, value: 0 } });
	fireEvent.keyDown(rail, { key: "End" });
	expect(log.scrollTop).toBe(3200);
	expect(screen.queryByRole("button", { name: "Chat width" })).not.toBeInTheDocument();
});

it("shows provider token counts alongside the meter, including an unknown window", () => {
	const usage = { contextUsed: 156000, contextWindow: 1000000, inputTokens: 0, outputTokens: 0, cachedTokens: 0, totalTokens: 0 };
	const view = renderChat(<ContextMeter usage={usage} />);
	expect(screen.getByText("156k of 1M")).toBeVisible();
	expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuetext", "156,000 / 1,000,000 tokens (16%)");
	view.rerender(<ContextMeter usage={{ ...usage, contextWindow: 0 }} />);
	expect(screen.getByText("156k used")).toBeVisible();
	expect(screen.queryByText("156k of 1M")).not.toBeInTheDocument();
});

it("uses the orchestrator role label throughout thin session projection without changing stored IDs or worker names", () => {
	const session: Parameters<typeof toWorkspaceSession>[0] = { taskType: "implementation",
		taskEligibility: { implementationReview: true, autoMerge: true, autoFixCI: true, autoFixConflicts: true, autoFixReviewComments: true, requestedPrReview: false, requiresPr: true },
		autoInjectCI: false, autoInjectReview: false, autoReviewEnabled: false, chatProviderPreserved: false, createdAt: "2026-11-22T00:00:00Z", displayStatus: "Idle", isPinned: false, isTerminated: false, kanbanColumn: "building", lastEventAt: "2026-11-22T00:00:00Z", needsResume: false, outputType: "none", terminateOnPrMerge: false, workspacePublished: false, id: "default-1", projectId: "default", kind: "orchestrator", harness: "opencode-v2", mode: "chat", status: "idle", statusReadiness: "ready", terminalTitle: "default-1", displayName: "default-1", updatedAt: "2026-11-22T00:00:00Z", prs: [], activity: { state: "idle", lastActivityAt: "2026-11-22T00:00:00Z" } };
	expect(toWorkspaceSession(session, { id: "default", name: "Default" })).toMatchObject({ id: "default-1", title: "Orchestrator" });
	expect(toWorkspaceSession({ ...session, kind: "worker" }, { id: "default", name: "Default" }).title).toBe("default-1");
	vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
	expect(toWorkspaceSession(session, { id: "default", name: "Default" }).title).toBe("default-1");
});
