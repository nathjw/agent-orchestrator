import { cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import { mergeConversationPages, toSnapshot } from "../../renderer/hooks/useConversation";
import type { ConversationGoal, ConversationSnapshot } from "../../renderer/types/conversation";

beforeEach(() => vi.stubEnv("VITE_AO_THIN_CLIENT", "1"));
afterEach(() => { cleanup(); vi.unstubAllEnvs(); });

function snapshot(goal?: ConversationGoal): ConversationSnapshot {
	return { ...chatFixture, items: [], turns: [], goal };
}

it.each([
	["active", "Active"], ["paused", "Paused"], ["blocked", "Blocked"],
	["usageLimited", "Usage limited"], ["budgetLimited", "Budget limited"], ["complete", "Complete"],
])("shows a %s goal outside the collapsed transcript", async (status, label) => {
	renderChat(<ChatWorkspace snapshot={snapshot({ objective: "Ship the fix", status })} />);
	const panel = await screen.findByRole("region", { name: "Goal" });
	expect(within(panel).getByRole("status")).toHaveTextContent(label);
	expect(within(panel).getAllByText("Ship the fix")[0]).toBeVisible();
	expect(panel.closest("[data-chat-composer-column]")).not.toBeNull();
});

it("expands the full objective, reason and reported usage, and follows live status and clears", async () => {
	const goal = { objective: "Ship the fix\nand verify it", status: "active", tokensUsed: 1234, tokenBudget: 50000, timeUsedSeconds: 125 };
	const view = renderChat(<ChatWorkspace snapshot={snapshot(goal)} />);
	await userEvent.click(await screen.findByText("Goal", { exact: true }));
	expect(screen.getByText("1,234 of 50,000 tokens · 2m 5s elapsed")).toBeVisible();
	view.rerender(<ChatWorkspace snapshot={snapshot({ ...goal, status: "blocked", reason: "Waiting for access" })} />);
	expect(screen.getByRole("status", { name: "" })).toHaveTextContent("Blocked");
	expect(screen.getByText("Waiting for access")).toBeVisible();
	view.rerender(<ChatWorkspace snapshot={snapshot()} />);
	expect(screen.queryByRole("region", { name: "Goal" })).not.toBeInTheDocument();
});

it("shows DSH's reported rounds and disarmed continuation without inventing token usage", async () => {
	renderChat(<ChatWorkspace snapshot={snapshot({ objective: "Verify deployment", status: "active", rounds: 3, maxRounds: 12, activation: "disarmed" })} />);
	await userEvent.click(await screen.findByText("Goal", { exact: true }));
	expect(screen.getByText("3 of 12 rounds")).toBeVisible();
	expect(screen.getByText(/Automatic continuation disarmed/)).toBeVisible();
	expect(screen.queryByText(/tokens|elapsed/)).not.toBeInTheDocument();
});

it("does not infer a goal from prose or leave housekeeping rows in the timeline", () => {
	const value = snapshot();
	value.items = [{ kind: "activity", id: "goal-event", sequence: 1, revision: 0, activityKind: "system", status: "completed", summary: "Goal updated", detail: { event: "goal.updated" }, createdAt: "2026-11-27T00:00:00Z" }];
	renderChat(<ChatWorkspace snapshot={value} />);
	expect(screen.queryByText("Goal updated")).not.toBeInTheDocument();
	expect(screen.queryByRole("region", { name: "Goal" })).not.toBeInTheDocument();
});

it("keeps the live snapshot's goal state when merging older history, including a clear", () => {
	const old = snapshot({ objective: "Old goal", status: "active" });
	const live = snapshot({ objective: "New goal", status: "paused" });
	expect(mergeConversationPages([live, old])?.goal).toEqual(live.goal);
	expect(mergeConversationPages([snapshot(), old])?.goal).toBeUndefined();
	const wire: Parameters<typeof toSnapshot>[0] = { goal: live.goal, controller: "ready", latestSequence: 0, conversationId: "c", sessionId: "s", mode: "chat", turns: [], messages: [], activities: [], hasMoreBefore: false, branchedFromEarlierMessage: false, nativeForkAvailableAfterSequence: 0, settings: { approvalMode: "auto" }, continueTurnId: "" };
	expect(toSnapshot(wire).goal).toEqual(live.goal);
});
