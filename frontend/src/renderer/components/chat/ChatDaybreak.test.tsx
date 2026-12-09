import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "./ChatWorkspace";
import { TooltipProvider } from "../ui/tooltip";
import { typeInLexicalEditor } from "../../test/lexical";
import type { ChatConfigOption, ConversationSnapshot } from "../../types/conversation";

beforeEach(() => localStorage.clear());

const snapshot: ConversationSnapshot = {
	conversationId: "daybreak-conversation", sessionId: "daybreak-session", harness: "codex",
	mode: "chat", controller: { state: "ready" }, turns: [], items: [], latestSequence: 0,
	oldestSequence: 1, hasMoreBefore: false, settings: { model: "test-model", reasoningEffort: "high" },
};
const option: ChatConfigOption = {
	id: "daybreak", name: "Daybreak", category: "daybreak", type: "boolean", currentBoolean: false, choices: [],
};

it("routes the workspace Daybreak command through the provider option without sending work", async () => {
	const choose = vi.fn().mockResolvedValue([{ ...option, currentBoolean: true }]);
	const send = vi.fn();
	render(<TooltipProvider><ChatWorkspace snapshot={snapshot} onSend={send} configOptions={[option]} onChooseConfigOption={choose} /></TooltipProvider>);
	await typeInLexicalEditor(screen.getByLabelText("Message the agent"), "/daybreak on");
	await userEvent.keyboard("{Enter}");
	await waitFor(() => expect(choose).toHaveBeenCalledWith("daybreak", { enabled: true }));
	await waitFor(() => expect(screen.getByText("Daybreak on. Applies to new turns.")).toBeVisible());
	expect(send).not.toHaveBeenCalled();
});

it("does not offer the Daybreak command while settings are locked", async () => {
	const choose = vi.fn();
	render(<TooltipProvider><ChatWorkspace snapshot={snapshot} configOptions={[option]} onChooseConfigOption={choose} settingsLocked /></TooltipProvider>);
	await typeInLexicalEditor(screen.getByLabelText("Message the agent"), "/");
	expect(screen.queryByRole("option", { name: /daybreak/i })).not.toBeInTheDocument();
	expect(choose).not.toHaveBeenCalled();
});
