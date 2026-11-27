import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { QueuedMessageDock, type QueuedMessage } from "../../renderer/components/chat/QueuedMessageDock";

afterEach(() => { cleanup(); vi.unstubAllEnvs(); });
const messages: QueuedMessage[] = ["a", "b", "c"].map((text, index) => ({
	turnId: text,
	message: { kind: "message", id: text, turnId: text, role: "user", origin: "human", text, sequence: index + 1, revision: 0, streaming: false, createdAt: "2026-11-28T00:00:00Z" },
}));

it("offers an explicit remove control on every confirmed queued message", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	const cancel = vi.fn().mockResolvedValue(undefined);
	const steer = vi.fn().mockResolvedValue(undefined);
	render(<QueuedMessageDock messages={messages} canSteer onPromoteQueuedTurn={steer} onCancelQueuedTurn={cancel} />);
	const row = within(screen.getByTestId("queued-message-b"));
	const remove = row.getByRole("button", { name: "Delete queued message" });
	expect(remove).toHaveAttribute("title", "Remove queued message");
	expect(remove.querySelector("svg.icon-x")).toBeInTheDocument();
	expect(screen.getAllByRole("button", { name: "Delete queued message" })).toHaveLength(3);
	expect(row.getByRole("button", { name: "Steer this queued message into the running turn" })).toHaveAttribute("title", "Steer this and all earlier queued messages into the running turn");
	await userEvent.click(remove);
	await waitFor(() => expect(cancel).toHaveBeenCalledExactlyOnceWith("b"));
	expect(steer).not.toHaveBeenCalled();
});

it("keeps a queued message visible and reports a failed removal", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	render(<QueuedMessageDock messages={messages} onCancelQueuedTurn={vi.fn().mockRejectedValue(new Error("Host unavailable"))} />);
	await userEvent.click(within(screen.getByTestId("queued-message-b")).getByRole("button", { name: "Delete queued message" }));
	await waitFor(() => expect(within(screen.getByTestId("queued-message-b")).getByRole("status")).toHaveTextContent("Host unavailable"));
	expect(screen.getByTestId("queued-message-b")).toBeVisible();
});
