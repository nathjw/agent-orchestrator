import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RemoteRenderFrame } from "./RemoteRenderFrame";
import { BackNavigationContext, type BackNavigation } from "../../renderer/lib/back-navigation";

const { renderUrl, connect, disconnect } = vi.hoisted(() => ({ renderUrl: vi.fn(), connect: vi.fn(), disconnect: vi.fn() }));
vi.mock("../../renderer/lib/bridge", () => ({ aoBridge: { remotes: { renderUrl, connect, disconnect } } }));
import { connectHost, connectedHosts, disconnectHost } from "../../renderer/lib/host-clients";

beforeEach(async () => {
	vi.stubGlobal("IntersectionObserver", class { constructor(private callback: IntersectionObserverCallback) {} observe(target: Element) { this.callback([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver); } disconnect() {} unobserve() {} });
	connect.mockImplementation(async (_url, hostId = "host") => ({ hostId, label: hostId, url: `http://${hostId}`, base: `http://127.0.0.1:4000/${hostId}-token` }));
	await connectHost("http://host", "host");
	await connectHost("http://child-host", "child-host");
	vi.stubGlobal("fetch", vi.fn(async () => new Response("", { headers: { etag: '"revision"' } })));
	renderUrl.mockReset().mockResolvedValue("http://ao-render-example.localhost:4000/");
	// jsdom does not implement the native dialog lifecycle or keyboard cancel.
	for (const method of ["showModal", "show", "close"]) {
		Object.defineProperty(HTMLDialogElement.prototype, method, {
			configurable: true,
			value: vi.fn(function (this: HTMLDialogElement) { this.open = method !== "close"; }),
		});
	}
});
afterEach(async () => {
	cleanup();
	for (const hostId of connectedHosts()) await disconnectHost(hostId);
	for (const method of ["showModal", "show", "close"]) Reflect.deleteProperty(HTMLDialogElement.prototype, method);
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
});

async function preview(navigation: BackNavigation | null = null) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={client}><BackNavigationContext.Provider value={navigation}><RemoteRenderFrame hostId="host" sessionId="session" resource={{ renderId: "page" }} title="HTML page" height={300} /></BackNavigationContext.Provider></QueryClientProvider>);
	await screen.findByTitle("HTML page");
	return { frame: screen.getByTitle("HTML page"), user: userEvent.setup() };
}

it("reduces on Back while retaining the same sandboxed page", async () => {
	let dismiss: (() => void) | undefined;
	const navigation: BackNavigation = {
		register(callback) { dismiss = callback; return () => { dismiss = undefined; }; },
		dismiss: () => false, hasLayers: () => Boolean(dismiss), subscribe: () => () => {},
	};
	const { frame, user } = await preview(navigation);
	await user.click(screen.getByRole("button", { name: "Expand preview" }));
	expect(dismiss).toBeDefined();
	act(() => dismiss?.());
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getByTitle("HTML page")).toBe(frame);
	expect(frame).toHaveAttribute("sandbox", "allow-scripts");
	expect(screen.getByRole("button", { name: "Expand preview" })).toBeInTheDocument();
	expect(dismiss).toBeUndefined();
});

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

it("routes a child artifact explicitly, independent of the open Chat owner", async () => {
	const client = new QueryClient();
	render(<QueryClientProvider client={client}><RemoteRenderFrame hostId="child-host" sessionId="archived-child" resource={{ artifactPath: "report.html", savedVersion: 2 }} title="Child report" /></QueryClientProvider>);
	await screen.findByTitle("Child report");
	expect(renderUrl).toHaveBeenCalledWith("child-host", "archived-child", { artifactPath: "report.html", savedVersion: 2, entityTag: '"revision"' });
});

it("keeps an interactive frame mounted across repeated successful host checks", async () => {
	const { frame } = await preview();
	frame.setAttribute("data-retained-state", "input and scroll state");
	// A new query would remain pending and replace the iframe with Loading.
	renderUrl.mockImplementation(() => new Promise(() => {}));
	await act(async () => {
		await connectHost("http://host", "host");
		await connectHost("http://host", "host");
	});
	expect(renderUrl).toHaveBeenCalledOnce();
	expect(screen.getByTitle("HTML page")).toBe(frame);
	expect(frame).toHaveAttribute("data-retained-state", "input and scroll state");
});

it("caps active pages at three and admits a waiting page after an explicit close", async () => {
	const client = new QueryClient();
	render(<QueryClientProvider client={client}>{[1, 2, 3, 4].map(id => <RemoteRenderFrame key={id} hostId="host" sessionId="session" resource={{ renderId: `page-${id}` }} title={`Page ${id}`} />)}</QueryClientProvider>);
	await screen.findByTitle("Page 3");
	expect(document.querySelectorAll("iframe")).toHaveLength(3);
	expect(screen.queryByTitle("Page 4")).toBeNull();
	expect(screen.getByText(/Preview limit reached/)).toBeVisible();
	await userEvent.setup().click(screen.getAllByRole("button", { name: "Close page preview" })[0]);
	await screen.findByTitle("Page 4");
	expect(document.querySelectorAll("iframe")).toHaveLength(3);
	expect(screen.queryByTitle("Page 1")).toBeNull();
});

it("registers Save as artifact and preserves the frame on registration failure", async () => {
 const hosts = await import("../../renderer/lib/host-clients");
 const post = vi.fn().mockResolvedValueOnce({ data: { saved: true, registered: false, registrationError: "registration_failed" } }).mockResolvedValueOnce({ data: { saved: true, registered: true } });
 vi.spyOn(hosts, "clientForSessionHost").mockReturnValue({ POST: post } as never);
 const { frame, user } = await preview();
 await user.click(screen.getByRole("button", { name: "Save as artifact" }));
 await screen.findByRole("status");
 expect(screen.getByTitle("HTML page")).toBe(frame);
 await user.click(screen.getByRole("button", { name: "Save as artifact" }));
 expect(await screen.findByRole("button", { name: "Saved in Artifacts" })).toBeDisabled();
 expect(screen.getByTitle("HTML page")).toBe(frame);
 expect(post).toHaveBeenLastCalledWith("/api/v1/sessions/{sessionId}/renders/{renderId}/artifact", { params: { path: { sessionId: "session", renderId: "page" } }, body: { title: "HTML page" } });
});
