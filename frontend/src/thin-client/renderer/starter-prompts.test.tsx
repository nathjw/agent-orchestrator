import { cleanup, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { chatFixture } from "../../renderer/lib/chat-fixture";
import { renderChat } from "../../renderer/test/render-chat";
import { saveStarterPrompts } from "./session-preferences";

beforeEach(() => { localStorage.clear(); vi.stubEnv("VITE_AO_THIN_CLIENT", "1"); });
afterEach(() => { cleanup(); vi.unstubAllEnvs(); localStorage.clear(); });
const empty = { ...chatFixture, items: [], turns: [], latestSequence: 0 };
it("fills the composer with a custom prompt while keeping the original heading", async () => {
	saveStarterPrompts([{ label: "Investigate failure", prompt: "Trace the retry path before editing files." }]);
	const send = vi.fn();
	renderChat(<ChatWorkspace snapshot={empty} onSend={send} />);
	expect(await screen.findByRole("heading", { name: "What do you want to work on?" })).toBeVisible();
	await userEvent.click(await screen.findByRole("button", { name: "Investigate failure" }));
	expect(screen.getByRole("combobox", { name: "Message the agent" })).toHaveTextContent("Trace the retry path before editing files.");
	expect(send).not.toHaveBeenCalled();
});
it("lets an empty list hide starter suggestions", async () => {
	saveStarterPrompts([]);
	renderChat(<ChatWorkspace snapshot={empty} />);
	expect(await screen.findByRole("heading", { name: "What do you want to work on?" })).toBeVisible();
	expect(document.querySelectorAll(".welcome-prompt-suggestion")).toHaveLength(0);
});
