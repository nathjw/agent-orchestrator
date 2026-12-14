import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../../renderer/lib/bridge";
import type { ClientUpdate } from "../../shared/client-update";
import { ClientUpdateDialog, restartHost } from "./ClientUpdateDialog";
import { useWorkQueueDraftStore } from "./work-queue-drafts";

afterEach(() => {
	cleanup();
	localStorage.clear();
	delete aoBridge.app.clientUpdate;
	useWorkQueueDraftStore.setState({ drafts: {} });
});

async function setup() {
	let publish!: (state: ClientUpdate) => void;
	const bridge = {
		status: vi.fn(), onStatus: vi.fn(), checkNow: vi.fn(),
		ready: vi.fn(async () => ({ phase: "available" as const, tag: "v1.2.3" })),
		onChange: (listener: typeof publish) => { publish = listener; return vi.fn(); },
		restoreDrafts: vi.fn(async () => JSON.stringify({ queue: { prompt: "saved" } })),
		apply: vi.fn(async () => {}), later: vi.fn(async () => {}),
	};
	aoBridge.app.clientUpdate = bridge;
	render(<ClientUpdateDialog hostId="selected-host" dirty={false} />);
	const update = await screen.findByText("Update and restart");
	return { bridge, update, publish };
}

it("offers Later without staging a draft snapshot or switching versions", async () => {
	const { bridge } = await setup();
	expect(screen.getByText(/Install Agent Orchestrator v1.2.3/)).toBeVisible();
	fireEvent.click(screen.getByText("Later"));
	expect(bridge.later).toHaveBeenCalled();
	expect(bridge.apply).not.toHaveBeenCalled();
});

it("honors dirty guards, saves host and drafts, and blocks interaction during progress", async () => {
	const { bridge, update, publish } = await setup();
	window.addEventListener("beforeunload", event => event.preventDefault(), { once: true });
	fireEvent.click(update);
	expect(bridge.apply).not.toHaveBeenCalled();
	fireEvent.click(screen.getByText("Retry"));
	expect(restartHost()).toBe("selected-host");
	expect(bridge.apply).toHaveBeenCalledExactlyOnceWith("v1.2.3", JSON.stringify({ queue: { prompt: "saved" } }));
	act(() => publish({ phase: "downloading", tag: "v1.2.3", percent: 35 }));
	expect(screen.getByRole("progressbar")).toHaveAttribute("value", "35");
	expect(screen.getByText("Later")).toBeDisabled();
	fireEvent.keyDown(document, { key: "Escape" });
	expect(bridge.later).not.toHaveBeenCalled();
	act(() => publish({ phase: "failed", reason: "launch" }));
	await waitFor(() => expect(screen.getByText("Retry")).toBeEnabled());
});

it("offers recovery guidance and dismissal when startup verification fails", async () => {
	const { bridge, publish } = await setup();
	act(() => publish({ phase: "failed", reason: "install" }));
	expect(screen.queryByText("Retry")).toBeNull();
	expect(screen.getByText(/desktop installer/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
	expect(bridge.later).toHaveBeenCalledOnce();
	expect(bridge.apply).not.toHaveBeenCalled();
});
