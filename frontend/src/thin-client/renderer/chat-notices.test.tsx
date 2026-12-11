import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixtureEmpty } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import type { ConversationActivity, ConversationItem, ConversationSnapshot } from "../../renderer/types/conversation";

const turnId = "notice-turn";
const createdAt = "2026-11-28T00:00:00Z";

function activity(overrides: Partial<ConversationActivity> = {}): ConversationActivity {
	return {
		kind: "activity", id: "notice", turnId, sequence: 3, revision: 0,
		activityKind: "system", status: "completed", summary: "Important event", createdAt,
		...overrides,
	};
}

function snapshot(notices: ConversationActivity[], state: "running" | "completed" = "completed"): ConversationSnapshot {
	const items: ConversationItem[] = [
		{ kind: "message", id: "prompt", turnId, sequence: 1, revision: 0, role: "user", origin: "human", text: "Continue this task", streaming: false, createdAt },
		activity({ id: "routine-before", sequence: 2, activityKind: "command", summary: "echo routine-before", detail: { command: "echo routine-before" } }),
		...notices,
		activity({ id: "routine-after", sequence: 20, activityKind: "command", summary: "echo routine-after", detail: { command: "echo routine-after" } }),
		{ kind: "message", id: "answer", turnId, sequence: 21, revision: 0, role: "assistant", origin: "provider", text: "The task is complete.", streaming: false, createdAt },
	];
	return {
		...chatFixtureEmpty, items, latestSequence: 21,
		controller: { state: state === "running" ? "busy" : "ready" },
		turns: [{ id: turnId, state, requestedAt: createdAt, startedAt: createdAt, ...(state === "completed" ? { completedAt: "2026-11-28T00:00:05Z" } : {}) }],
	};
}

const compaction = () => activity({
	summary: "Compacted conversation history",
	detail: { event: "compaction", tokensReclaimed: 11018, tokensAfter: 4632, contextWindow: 258400 },
});

beforeEach(() => {

	localStorage.clear();
});
afterEach(() => {
	cleanup();
	vi.unstubAllEnvs();
});

it("keeps compaction visible when a live turn finishes, without opening Worked for", async () => {
	const event = compaction();
	const view = renderChat(<ChatWorkspace snapshot={snapshot([event], "running")} />);
	expect(screen.getByText("The conversation history was compacted")).toBeVisible();
	view.rerender(<ChatWorkspace snapshot={snapshot([event])} />);
	const worked = await screen.findByRole("button", { name: /Worked for/ });
	expect(worked).toHaveAttribute("aria-expanded", "false");
	expect(screen.getByText("The conversation history was compacted")).toBeVisible();
	expect(screen.getByText("−11.0k · 2% full")).toBeVisible();
	expect(screen.getByText("The conversation history was compacted").closest("[data-turn-worked]")).toBeNull();
	expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
	await userEvent.click(worked);
	expect(screen.getAllByText("The conversation history was compacted")).toHaveLength(1);
	expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).not.toBeNull();
});

it("shows a historical compaction with no reported token counts", () => {
	renderChat(<ChatWorkspace snapshot={snapshot([activity({ detail: { event: "compaction" } })])} />);
	expect(screen.getByText("The conversation history was compacted")).toBeVisible();
	expect(screen.queryByText(/% full/)).not.toBeInTheDocument();
	expect(screen.getByRole("button", { name: /Worked for/ })).toHaveAttribute("aria-expanded", "false");
});

it.each([
	["allowed", "resolved", "allow_once", "Approved"],
	["remembered", "resolved", "allow_always", "Approved and remembered"],
	["rejected", "resolved", "reject_once", "Cancelled"],
	["expired", "failed", undefined, "Approval expired"],
] as const)("keeps %s permission decisions visible", (_case, status, decision, label) => {
	renderChat(<ChatWorkspace snapshot={snapshot([activity({ activityKind: "approval", status, detail: { command: "npm run build", decision } })])} />);
	expect(screen.getByText(label)).toBeVisible();
	expect(screen.getByText("npm run build")).toBeVisible();
	expect(screen.getByText(label).closest("[data-turn-worked]")).toBeNull();
});

it("keeps each session and PR action visible between routine commands", async () => {
	const actions = [
		activity({ id: "spawn", activityKind: "ao_action", detail: { action: "session.spawned", displayName: "Cross check" } }),
		activity({ id: "pr", sequence: 4, activityKind: "ao_action", detail: { action: "pull_request.created", prNumber: 12, prTitle: "Chat notices", href: "https://github.com/fixture/repo/pull/12" } }),
	];
	const { container } = renderChat(<ChatWorkspace snapshot={snapshot(actions)} />);
	for (const name of [/Spawned an agent/, /Created a pull request/]) {
		const row = screen.getByRole("button", { name });
		await waitFor(() => expect(row).toBeVisible());
		expect(row.closest("[data-turn-worked]")).toBeNull();
	}
	await userEvent.click(screen.getByRole("button", { name: /Created a pull request/ }));
	expect(screen.getByRole("link", { name: /Open pull request/ })).toHaveAttribute("href", "https://github.com/fixture/repo/pull/12");
	expect(container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
});

it.each([
	["command", "ao send --session cross-check --message 'Review the cancellation path' --notify on-completion"],
	["command", "cd /work && env AO_PROJECT_ID=fixture /opt/ao send --session cross-check --message 'Review the cancellation path' --notify none"],
] as const)("keeps a %s session send visible during and after a turn: %s", async (activityKind, command) => {
	const send = activity({ activityKind, summary: "Send task guidance", detail: { command, output: "Message delivered to cross-check" } });
	const view = renderChat(<ChatWorkspace snapshot={snapshot([send], "running")} />);
	expect(await screen.findByRole("button", { name: /Messaged session cross-check/ })).toBeVisible();
	view.rerender(<ChatWorkspace snapshot={snapshot([send])} />);
	const worked = await screen.findByRole("button", { name: /Worked for/ });
	expect(worked).toHaveAttribute("aria-expanded", "false");
	const message = screen.getByRole("button", { name: /Messaged session cross-check/ });
	expect(message).toBeVisible();
	expect(message.closest("[data-turn-worked]")).toBeNull();
	expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
	expect(view.container.querySelector('[data-chat-activity-id="routine-after"]')).toBeNull();
	await userEvent.click(message);
	await waitFor(() => expect(screen.getByText(command, { selector: "pre" })).toBeVisible());
	expect(screen.getByText("Message delivered to cross-check")).toBeVisible();
	await userEvent.click(worked);
	expect(screen.getAllByRole("button", { name: /Messaged session cross-check/ })).toHaveLength(1);
	expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).not.toBeNull();
});

it.each([
	"echo 'ao send --session cross-check --message hello'",
] as const)("still folds routine commands that do not send a session message: %s", (command) => {
	const { container } = renderChat(<ChatWorkspace snapshot={snapshot([activity({ activityKind: "command", detail: { command } })])} />);
	expect(container.querySelector('[data-chat-activity-id="notice"]')).toBeNull();
	expect(screen.getByRole("button", { name: /Worked for/ })).toHaveAttribute("aria-expanded", "false");
});

it.each([
	["failed", "exit 2", { exitCode: 2 }],
	["cancelled", "stopped", {}],
	["recovered", "outcome unknown", {}],
] as const)("keeps a %s command outcome out of both activity folds", (status, label, detail) => {
	const { container } = renderChat(<ChatWorkspace snapshot={snapshot([activity({ activityKind: "command", status, summary: "npm run build", detail: { command: "npm run build", ...detail } })])} />);
	expect(screen.getByText(label)).toBeVisible();
	expect(container.querySelector('[data-chat-activity-id="notice"]')?.closest("[data-turn-worked]")).toBeNull();
	expect(container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
});

it.each(["failed", "cancelled", "completed"] as const)("keeps a subagent's %s or missing report outcome visible", async (status) => {
	const launch = activity({ activityKind: "reasoning", status, detail: { providerToolName: "Agent", input: { description: "Cross check", subagent_type: "Explore" }, output: status === "completed" ? "Async agent launched successfully." : "Launch failed" } });
	renderChat(<ChatWorkspace snapshot={snapshot([launch])} />);
	await waitFor(() => expect(screen.getByTestId("subagent-team")).toBeVisible());
	expect(screen.getByTestId("subagent-team").closest("[data-turn-worked]")).toBeNull();
});

it.each([
	["context.reset", "Context was reset"],
	["context.boundary", "Conversation context changed"],
	["approval_mode.substituted", "Approval mode was changed"],
] as const)("retains existing visibility for %s warnings", (event, summary) => {
	renderChat(<ChatWorkspace snapshot={snapshot([activity({ summary, detail: { event } })])} />);
	expect(screen.getByText(summary)).toBeVisible();
	expect(screen.getByText(summary).closest("[data-turn-worked]")).toBeNull();
});

it("keeps a spawned session's live status visible without opening either fold", () => {
	const spawn = activity({ activityKind: "command", summary: "ao spawn", detail: { command: "ao spawn --name 'Cross check'", output: 'spawned session cross-check "Cross check" (idle)' } });
	renderChat(<ChatWorkspace snapshot={snapshot([spawn])} sessionRole="orchestrator" />);
	expect(screen.getByRole("button", { name: "Spawned 1 agent" })).toHaveAttribute("aria-expanded", "true");
	expect(screen.getByText("Status unavailable")).toBeVisible();
	expect(screen.getByText("Status unavailable").closest("[data-turn-worked]")).toBeNull();
});

it("still folds successful subagent reports with routine work", async () => {
	const launch = activity({ activityKind: "reasoning", detail: { providerToolName: "Agent", input: { description: "Cross check", subagent_type: "Explore" }, output: "Checks passed." } });
	renderChat(<ChatWorkspace snapshot={snapshot([launch])} />);
	expect(screen.queryByTestId("subagent-team")).not.toBeInTheDocument();
	await userEvent.click(screen.getByRole("button", { name: /Worked for/ }));
	await waitFor(() => expect(screen.getByTestId("subagent-team")).toBeVisible());
});

it.each(["outgoing", "progress"] as const)("keeps a turnless %s row between the preceding and subsequent output", kind => {
	const row = activity({
		id: "communication", turnId: undefined, sequence: 3,
		activityKind: kind === "outgoing" ? "ao_action" : "system",
		detail: kind === "outgoing" ? { action: "message.outgoing", text: "Please check the release notes" } : { event: "agent.progress", text: "The release notes are checked", senderSessionId: "peer" },
		presentation: {
			version: 1, direction: kind === "outgoing" ? "outgoing" : "incoming",
			metadata: { version: 1, sourceKind: kind === "outgoing" ? "agent_message" : "agent_progress", intent: kind === "outgoing" ? "request" : "progress", emitter: { kind: "session", sessionId: "peer" } },
			source: { kind: "conversation_activity", id: "communication" }, text: { kind: "conversation_activity", id: "communication", field: "detail.text" },
			delivery: kind === "outgoing" ? { state: "sent", sentAt: createdAt } : { state: "recorded", recordedAt: createdAt },
		},
	});
	const data = snapshot([row], "running");
	data.items = data.items.filter(item => item.id !== "routine-before" && item.id !== "routine-after");
	data.items.splice(1, 0, { kind: "message", id: "before", turnId, sequence: 2, revision: 0, role: "assistant", origin: "provider", text: "Work before communication", streaming: false, createdAt });
	const queued = { ...data.items[0]!, id: "queued-later", turnId: "queued-later", sequence: 2.5, text: "Waiting for the current work" } as ConversationItem;
	const liveTail: ConversationSnapshot = { ...data, items: [...data.items.filter(item => item.id !== "answer"), queued].sort((a, b) => a.sequence - b.sequence), turns: [...data.turns, { id: "queued-later", state: "queued", requestedAt: createdAt }] };
	if (queued.kind === "message") { queued.origin = "automation"; }
	const view = renderChat(<ChatWorkspace snapshot={liveTail} />);
	expect(screen.getByRole("article", { name: kind === "outgoing" ? /· Sent$/ : /· Recorded$/ }).compareDocumentPosition(screen.getAllByText("Waiting for the current work")[0]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	view.rerender(<ChatWorkspace snapshot={data} />);
	const assertOrder = (settled = false) => {
		const row = screen.getByTestId("message-row");
		if (!settled) expect(screen.getByText("Work before communication").compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(row.compareDocumentPosition(screen.getByText("The task is complete.")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(row.querySelector("details")).not.toHaveAttribute("open");
	};
	assertOrder();
	view.rerender(<ChatWorkspace snapshot={{ ...data, turns: data.turns.map(turn => ({ ...turn, state: "completed", completedAt: createdAt })) }} />);
	assertOrder(true);
});


it.each(["coordination", "artifacts"])("keeps guide %s visible with its result after routine work folds", async (topic) => {
 const command = `ao guide ${topic}`;
 const guide = activity({ activityKind: "command", status: "running", detail: { command } });
 const view = renderChat(<ChatWorkspace snapshot={snapshot([guide], "running")} />);
 expect(screen.getByText("Reading Orchestrator guide", { exact: true })).toBeVisible();
 view.rerender(<ChatWorkspace snapshot={snapshot([{ ...guide, status: "completed", detail: { command, output: "Guide procedure and revision" } }])} />);
 const row = (await screen.findByText("Read Orchestrator guide", { exact: true })).closest("button")!;
 expect(row).toBeVisible();
 expect(row.closest("[data-turn-worked]")).toBeNull();
 expect(screen.getByRole("button", { name: /Worked for/ })).toHaveAttribute("aria-expanded", "false");
 await userEvent.click(row);
 await waitFor(() => expect(screen.getByText("Guide procedure and revision")).toBeVisible());
 expect(screen.getByText(command, { selector: "pre" })).toBeVisible();
 expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
});


it.each([
	"ao send --help",
	"ao session get cross-check --transcript 50 --json",
	"cat README.md && ao guide review --json && git status",
	"bash -lc 'git status\nao guide review'",
	"printf input | ao render --stdin",
])("keeps AO use visible outside both work folds: %s", async command => {
	const event = activity({ activityKind: "command", detail: { command, output: "call output" } });
	const view = renderChat(<ChatWorkspace snapshot={snapshot([event], "running")} />);
	expect(screen.getByRole("list", { name: "Orchestrator commands" })).toBeVisible();
	view.rerender(<ChatWorkspace snapshot={snapshot([event])} />);
	expect(await screen.findByRole("button", { name: /Worked for/ })).toHaveAttribute("aria-expanded", "false");
	const list = screen.getByRole("list", { name: "Orchestrator commands" });
	expect(list).toBeVisible();
	expect(list.closest("[data-turn-worked]")).toBeNull();
	const row = view.container.querySelector('[data-chat-activity-id="notice"]')!;
	await userEvent.click(row.querySelector("button")!);
	await waitFor(() => expect(screen.getByText("call output")).toBeVisible());
});

it("shows every composite tool request, retaining duplicates and one output disclosure", async () => {
	const event = activity({ activityKind: "mcp_tool", detail: { toolName: "functions.exec", input: 'await tools.exec_command({cmd: "ao guide review --json; ao session ls; ao session ls"})', result: "combined output" } });
	const view = renderChat(<ChatWorkspace snapshot={snapshot([event])} />);
	const list = screen.getByRole("list", { name: "Orchestrator commands" });
	expect(list).toBeVisible();
	expect(list.querySelectorAll("li")).toHaveLength(3);
	expect(list.closest("[data-turn-worked]")).toBeNull();
	await userEvent.click(view.container.querySelector('[data-chat-activity-id="notice"] button')!);
	await waitFor(() => expect(screen.getByText("combined output")).toBeVisible());
});

it("keeps AO requests visible beside a collapsed memory read", () => {
	const event = activity({ activityKind: "command", detail: { command: "cat /memories/MEMORY.md; ao guide review --json" }, memoryRead: { sessionId: "fixture", paths: ["/memories/MEMORY.md"] } });
	renderChat(<ChatWorkspace snapshot={snapshot([event])} />);
	expect(screen.getByTestId("memory-read-row").querySelector("button")).toHaveAttribute("aria-expanded", "false");
	expect(screen.getByRole("list", { name: "Orchestrator commands" })).toBeVisible();
});

it.each([
	["AO command", { activityKind: "command", detail: { command: "ao session ls", output: "Session list output" } }],
	["memory write", { activityKind: "command", detail: { command: "echo updated > /memories/MEMORY.md" }, memoryWrite: { sessionId: "fixture", paths: ["/memories/MEMORY.md"], operation: "write" } }],
	["memory read", { activityKind: "command", detail: { command: "cat /memories/MEMORY.md" }, memoryRead: { sessionId: "fixture", paths: ["/memories/MEMORY.md"] } }],
	["compaction", { detail: { event: "compaction" } }],
	["approval", { activityKind: "approval", status: "resolved", detail: { command: "npm run build", decision: "allow_once" } }],
	["failed command", { activityKind: "command", status: "failed", detail: { command: "npm run build", exitCode: 2 } }],
	["AO action", { activityKind: "ao_action", detail: { action: "pull_request.created", prNumber: 12, prTitle: "Timeline", href: "https://github.com/fixture/repo/pull/12" } }],
	["warning", { detail: { event: "context.reset" } }],
] satisfies [string, Partial<ConversationActivity>][])("interleaves %s with work on expansion without remounting it", async (_label, overrides) => {
	const user = userEvent.setup();
	const data = snapshot([activity(overrides)]);
	const view = renderChat(<ChatWorkspace snapshot={data} />);
	const row = () => {
		if (_label === "memory write") return screen.getByTestId("memory-write-row");
		if (_label === "memory read") return screen.getByTestId("memory-read-row");
		if (_label === "compaction") return screen.getByText("The conversation history was compacted");
		if (_label === "approval") return screen.getByText("Approved");
		if (_label === "AO action") return screen.getByRole("button", { name: /Created a pull request/ });
		return view.container.querySelector('[data-chat-activity-id="notice"]')!;
	};
	const persistent = row();
	expect(persistent).not.toBeNull();
	const worked = screen.getByRole("button", { name: /Worked for/ });
	await user.click(worked);
	const before = view.container.querySelector('[data-chat-activity-id="routine-before"]')!;
	const after = view.container.querySelector('[data-chat-activity-id="routine-after"]')!;
	expect(before).not.toBeNull();
	expect(after).not.toBeNull();
	expect(before.compareDocumentPosition(persistent) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(persistent.compareDocumentPosition(after) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(after.compareDocumentPosition(screen.getByText("The task is complete.")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	expect(row()).toBe(persistent);
	await user.click(worked);
	expect(row()).toBe(persistent);
	expect(view.container.querySelector('[data-chat-activity-id="routine-before"]')).toBeNull();
});

it("preserves an open AO row and keyboard focus while toggling chronological work", async () => {
	const user = userEvent.setup();
	const event = activity({ activityKind: "command", detail: { command: "ao session ls", output: "Session list output" } });
	const view = renderChat(<ChatWorkspace snapshot={snapshot([event], "running")} />);
	const row = view.container.querySelector('[data-chat-activity-id="notice"]')!;
	await user.click(row.querySelector("button")!);
	await screen.findByText("Session list output");
	view.rerender(<ChatWorkspace snapshot={snapshot([event])} />);
	expect(view.container.querySelector('[data-chat-activity-id="notice"]')).toBe(row);
	const worked = await screen.findByRole("button", { name: /Worked for/ });
	worked.focus();
	for (const key of ["{Enter}", " "]) {
		await user.keyboard(key);
		expect(worked).toHaveFocus();
		expect(screen.getByText("Session list output")).toBeVisible();
		expect(view.container.querySelector('[data-chat-activity-id="notice"]')).toBe(row);
	}
	expect(worked).toHaveAttribute("aria-expanded", "false");
});

it("keeps notices recorded after the final answer after it in either disclosure state", async () => {
	const data = snapshot([]);
	data.items.push(activity({ id: "post-answer", sequence: 22, summary: "Post-answer warning", detail: { event: "context.reset" } }));
	data.latestSequence = 22;
	renderChat(<ChatWorkspace snapshot={data} />);
	const assertOrder = () => expect(screen.getByText("The task is complete.").compareDocumentPosition(screen.getByText("Post-answer warning")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	assertOrder();
	await userEvent.click(screen.getByRole("button", { name: /Worked for/ }));
	assertOrder();
});


it("keeps reads, writes and AO requests visible as siblings", () => {
 const event=activity({activityKind:"command",detail:{command:"cat /memories/user.md; echo updated > /memories/MEMORY.md; ao guide review"},memoryRead:{sessionId:"fixture",paths:["/memories/user.md"]},memoryWrite:{sessionId:"fixture",paths:["/memories/MEMORY.md"],operation:"write"}});
 renderChat(<ChatWorkspace snapshot={snapshot([event])} />);
 expect(screen.getByRole("button",{name:"Read memory user.md"})).toBeVisible();
 expect(screen.getByRole("button",{name:"Wrote memory MEMORY.md"})).toBeVisible();
 expect(screen.getByRole("list",{name:"Orchestrator commands"})).toBeVisible();
 expect(screen.getByTestId("memory-write-row").closest('[data-testid="memory-read-row"]')).toBeNull();
});
