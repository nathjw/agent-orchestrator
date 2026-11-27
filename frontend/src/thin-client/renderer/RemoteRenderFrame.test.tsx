import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RemoteRenderFrame } from "./RemoteRenderFrame";

const { renderUrl } = vi.hoisted(() => ({ renderUrl: vi.fn() }));
vi.mock("../../renderer/lib/bridge", () => ({ aoBridge: { remotes: { renderUrl } } }));
vi.mock("../../renderer/lib/host-clients", () => ({
	connectedHosts: () => ["host"],
	connectedHost: () => ({ base: "http://127.0.0.1:4000/host-token" }),
}));
vi.mock("../../renderer/components/chat/chat-image-source", () => ({
	useChatRenderSource: () => ({ sessionId: "session", baseUrl: "http://127.0.0.1:4000/host-token" }),
}));

beforeEach(() => {
	renderUrl.mockResolvedValue("http://ao-render-example.localhost:4000/");
	// jsdom does not implement the native dialog lifecycle or keyboard cancel.
	for (const method of ["showModal", "show", "close"]) {
		Object.defineProperty(HTMLDialogElement.prototype, method, {
			configurable: true,
			value: vi.fn(function (this: HTMLDialogElement) { this.open = method !== "close"; }),
		});
	}
});
afterEach(() => {
	cleanup();
	for (const method of ["showModal", "show", "close"]) Reflect.deleteProperty(HTMLDialogElement.prototype, method);
	vi.restoreAllMocks();
});

async function preview() {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><RemoteRenderFrame resource={{ renderId: "page" }} title="HTML page" height={300} /></QueryClientProvider>);
	await screen.findByTitle("HTML page");
	return { frame: screen.getByTitle("HTML page"), user: userEvent.setup() };
}

it("expands to an app-sized native modal and reduces without replacing the sandboxed page", async () => {
	const { frame, user } = await preview();
	expect(frame).toHaveStyle({ height: "300px" });
	expect(frame).toHaveAttribute("sandbox", "allow-scripts");
	expect(frame).toHaveAttribute("referrerpolicy", "no-referrer");
	await user.click(screen.getByRole("button", { name: "Expand preview" }));
	const dialog = screen.getByRole("dialog", { name: "HTML page" });
	expect(dialog).toHaveClass("fixed", "inset-0", "h-svh", "w-screen", "max-h-none", "max-w-none");
	expect(dialog).toHaveAttribute("aria-modal", "true");
	expect(dialog).toHaveAttribute("data-state", "open");
	expect(HTMLDialogElement.prototype.showModal).toHaveBeenCalledOnce();
	expect(frame).toHaveStyle({ height: "100%" });
	await user.click(screen.getByRole("button", { name: "Reduce preview" }));
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByTitle("HTML page")).toBe(frame);
	expect(frame).toHaveStyle({ height: "300px" });
	expect(screen.getByRole("region", { name: "HTML page" })).not.toHaveAttribute("data-state");
	expect(renderUrl).toHaveBeenCalledWith("host", "session", { renderId: "page" });
});

it("returns inline when Escape cancels the native modal", async () => {
	const { frame, user } = await preview();
	await user.click(screen.getByRole("button", { name: "Expand preview" }));
	const cancel = new Event("cancel", { cancelable: true });
	fireEvent(screen.getByRole("dialog"), cancel);
	expect(cancel.defaultPrevented).toBe(true);
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByRole("region", { name: "HTML page" })).toHaveAttribute("open");
	expect(screen.getByTitle("HTML page")).toBe(frame);
	screen.getByRole("button", { name: "Expand preview" }).focus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("dialog")).toBeInTheDocument();
});
