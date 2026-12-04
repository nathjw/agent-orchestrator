import { act, cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import type { ConversationSnapshot } from "../../renderer/types/conversation";
import { THINKING_DISPLAY_KEY } from "./thinking-display";

function snapshot(status: "running" | "completed", text = "Local model thinking text"): ConversationSnapshot {
	return {
		...chatFixture,
		turns: [],
		items: [
			{
				kind: "activity",
				id: "local-thought",
				sequence: 1,
				revision: 0,
				activityKind: "reasoning",
				status,
				summary: "Reasoning",
				detail: { text },
				createdAt: "2026-11-22T00:00:00Z",
			},
		],
		latestSequence: 1,
	};
}

beforeEach(() => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	localStorage.removeItem(THINKING_DISPLAY_KEY);
});
afterEach(() => {
	cleanup();
	vi.unstubAllEnvs();
});

it("lets the reader expand and collapse completed model thinking in the conversation", async () => {
	renderChat(<ChatWorkspace snapshot={snapshot("completed")} />);
	await screen.findByText("Thought", { exact: true });
	expect(screen.getByText("Local model thinking text")).not.toBeVisible();
	await userEvent.click(screen.getByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).toBeVisible();
	await userEvent.click(screen.getByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).not.toBeVisible();
});

it("defaults new chats to collapsed thinking while allowing manual expansion", async () => {
	renderChat(<ChatWorkspace snapshot={snapshot("running")} />);
	expect(screen.getByRole("checkbox", { name: "Keep thinking collapsed" })).toBeChecked();
	expect(await screen.findByText("Local model thinking text")).not.toBeVisible();
	await userEvent.click(screen.getByLabelText("still thinking").closest("summary")!);
	expect(screen.getByText("Local model thinking text")).toBeVisible();
	expect(localStorage.getItem(THINKING_DISPLAY_KEY)).toBeNull();
});

it("opens streaming thought text and keeps it separate from the assistant's answer", async () => {
	localStorage.setItem(THINKING_DISPLAY_KEY, "false");
	renderChat(<ChatWorkspace snapshot={snapshot("running")} />);
	expect(await screen.findByLabelText("still thinking")).toBeVisible();
	expect(screen.getByText("Local model thinking text")).toBeVisible();
});

it("shares the composer's collapse choice with this remote chat's streamed thoughts", async () => {
	localStorage.setItem(THINKING_DISPLAY_KEY, "false");
	renderChat(<ChatWorkspace snapshot={snapshot("running")} assetBaseUrl="http://fixture.localhost:1234/capability" />);
	expect(await screen.findByText("Local model thinking text")).toBeVisible();
	const toggle = screen.getByRole("checkbox", { name: "Keep thinking collapsed" });
	expect(toggle).not.toBeChecked();
	await userEvent.click(toggle);
	expect(screen.getByText("Local model thinking text")).not.toBeVisible();
	await userEvent.click(toggle);
	expect(screen.getByText("Local model thinking text")).toBeVisible();
});

it("folds completed thinking into the turn's work history", async () => {
	const value = snapshot("completed");
	value.turns = [{ id: "turn-1", state: "completed", requestedAt: "2026-11-22T00:00:00Z", startedAt: "2026-11-22T00:00:00Z", completedAt: "2026-11-22T00:00:05Z" }];
	value.items = [
		{ kind: "message", id: "prompt", turnId: "turn-1", role: "user", origin: "human", text: "A reasoning problem", sequence: 1, revision: 0, streaming: false, createdAt: "2026-11-22T00:00:00Z" },
		{ ...value.items[0]!, turnId: "turn-1", sequence: 2 },
		{ kind: "message", id: "answer", turnId: "turn-1", role: "assistant", origin: "provider", text: "The answer", sequence: 3, revision: 0, streaming: false, createdAt: "2026-11-22T00:00:05Z" },
	];
	value.latestSequence = 3;
	renderChat(<ChatWorkspace snapshot={value} />);
	expect(screen.getByText("The answer")).toBeVisible();
	expect(screen.queryByText("Thought", { exact: true })).not.toBeInTheDocument();
	await userEvent.click(await screen.findByRole("button", { name: /Worked for/ }));
	await userEvent.click(await screen.findByText("Thought", { exact: true }));
	expect(screen.getByText("Local model thinking text")).toBeVisible();
	expect(screen.getByText("Local model thinking text").closest("[data-turn-worked]")).not.toBeNull();
});

it("groups only adjacent thinking, retaining its position among messages and tool calls", async () => {
	const value = snapshot("completed");
	const turnId = "chronological-turn";
	const createdAt = "2026-11-22T00:00:00Z";
	value.turns = [{ id: turnId, state: "completed", requestedAt: createdAt, startedAt: createdAt, completedAt: "2026-11-22T00:00:05Z" }];
	const thought = (sequence: number) => ({ ...value.items[0]!, id: `thought-${sequence}`, turnId, sequence, detail: { text: `Thinking step ${sequence}` } });
	value.items = [
		{ kind: "message", id: "prompt", turnId, role: "user", origin: "human", text: "Check the files", sequence: 1, revision: 0, streaming: false, createdAt },
		thought(2), thought(3),
		{ kind: "message", id: "progress", turnId, role: "assistant", origin: "provider", text: "Checking the implementation", sequence: 4, revision: 0, streaming: false, createdAt },
		{ kind: "activity", id: "command", turnId, activityKind: "command", status: "completed", summary: "Read implementation", detail: { command: "cat implementation.ts" }, sequence: 5, revision: 0, createdAt },
		thought(6), thought(7),
		{ kind: "message", id: "answer", turnId, role: "assistant", origin: "provider", text: "Files checked", sequence: 8, revision: 0, streaming: false, createdAt },
	];
	value.latestSequence = 8;
	const { container } = renderChat(<ChatWorkspace snapshot={value} />);
	expect(screen.queryByText(/thinking responses/)).not.toBeInTheDocument();
	await userEvent.click(await screen.findByRole("button", { name: /Worked for/ }));
	const work = container.querySelector("[data-turn-worked]")!;
	const groups = within(work as HTMLElement).getAllByText("2 thinking responses").map((summary) => summary.closest("details")!);
	expect(groups).toHaveLength(2);
	const progress = screen.getByText("Checking the implementation");
	const command = work.querySelector('[data-chat-activity-id="command"]')!;
	expect(command).not.toBeNull();
	const before = (first: Node, second: Node) => expect(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	before(groups[0]!, progress);
	before(progress, command);
	before(command, groups[1]!);
	expect(groups[0]).toHaveTextContent("Thinking step 2");
	expect(groups[1]).toHaveTextContent("Thinking step 7");
	expect(screen.getByText("Files checked").closest("[data-turn-worked]")).toBeNull();
});

it("does not add blank thought rows when the provider supplies no text", () => {
	renderChat(<ChatWorkspace snapshot={snapshot("completed", "")} />);
	expect(screen.queryByText("Thought", { exact: true })).not.toBeInTheDocument();
});

it("updates live thinking text before the turn completes and groups finished thoughts without hiding the running thought", async () => {
	localStorage.setItem(THINKING_DISPLAY_KEY, "false");
	const value = snapshot("running", "Streaming first fragment");
	const turn = { id: "thinking-turn", state: "running" as const, requestedAt: "2026-11-22T00:00:00Z", startedAt: "2026-11-22T00:00:00Z" };
	value.turns = [turn];
	value.items = [{ ...value.items[0]!, turnId: turn.id }];
	const result = renderChat(<ChatWorkspace snapshot={value} />);
	expect(await screen.findByText("Streaming first fragment")).toBeVisible();
	const updated = { ...value, latestSequence: 21, items: [
		...Array.from({ length: 20 }, (_, index) => ({ ...value.items[0]!, id: `done-${index}`, sequence: index + 1, status: "completed" as const, detail: { text: `Finished thought ${index + 1}` } })),
		{ ...value.items[0]!, sequence: 21, revision: 2, detail: { text: "Streaming first fragment and the next fragment" } },
	] };
	result.rerender(<ChatWorkspace snapshot={updated} />);
	expect(screen.getByLabelText("still thinking").closest("details")).toHaveTextContent("Streaming first fragment and the next fragment");
	expect(screen.getByLabelText("still thinking").closest("details")).toHaveAttribute("open");
	expect(screen.getByText("Finished thought 20", { exact: true })).not.toBeVisible();
	await userEvent.click(screen.getByText("20 thinking responses", { exact: true }));
	expect(screen.getByText("Finished thought 20", { exact: true })).toBeVisible();
	await userEvent.click(screen.getByText("20 thinking responses", { exact: true }));
	expect(screen.getByLabelText("still thinking").closest("details")).toHaveAttribute("open");
});


it("persists one choice across mounted chats and future chat mounts", async () => {
	localStorage.setItem(THINKING_DISPLAY_KEY, "false");
 const first=snapshot("running","First host thinking");const second={...snapshot("running","Second host thinking"),sessionId:"another-session"};
 const view=renderChat(<><ChatWorkspace snapshot={first} assetBaseUrl="http://host-one.localhost"/><ChatWorkspace snapshot={second} assetBaseUrl="http://host-two.localhost"/></>);
 await userEvent.click(screen.getAllByRole("checkbox",{name:"Keep thinking collapsed"})[0]);
 expect(localStorage.getItem(THINKING_DISPLAY_KEY)).toBe("true");
 for(const toggle of screen.getAllByRole("checkbox",{name:"Keep thinking collapsed"})) expect(toggle).toBeChecked();
 expect(screen.getByText("First host thinking")).not.toBeVisible();expect(screen.getByText("Second host thinking")).not.toBeVisible();
 view.unmount();renderChat(<ChatWorkspace snapshot={snapshot("running")} assetBaseUrl="http://third-host.localhost"/>);
 expect(screen.getByRole("checkbox",{name:"Keep thinking collapsed"})).toBeChecked();expect(screen.getByText("Local model thinking text")).not.toBeVisible();
 await userEvent.click(screen.getByRole("checkbox",{name:"Keep thinking collapsed"}));
 expect(localStorage.getItem(THINKING_DISPLAY_KEY)).toBe("false");expect(screen.getByText("Local model thinking text")).toBeVisible();
});


it("applies preference changes from another desktop window", async () => {
	localStorage.setItem(THINKING_DISPLAY_KEY, "false");
 renderChat(<ChatWorkspace snapshot={snapshot("running")} />);
 expect(await screen.findByText("Local model thinking text")).toBeVisible();
 act(()=>{localStorage.setItem(THINKING_DISPLAY_KEY,"true");window.dispatchEvent(new StorageEvent("storage",{key:THINKING_DISPLAY_KEY,newValue:"true"}));});
 expect(screen.getByRole("checkbox",{name:"Keep thinking collapsed"})).toBeChecked();
 expect(screen.getByText("Local model thinking text")).not.toBeVisible();
});
