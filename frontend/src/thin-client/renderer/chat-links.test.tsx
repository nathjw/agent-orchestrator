import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AppBrowserLinkContext } from "../../renderer/components/AppLink";
import { ChatLinkProvider, ChatMarkdown } from "../../renderer/components/chat/ChatMarkdown";
import { aoBridge } from "../../renderer/lib/bridge";

const { get } = vi.hoisted(() => ({ get: vi.fn() }));
vi.mock("../../renderer/lib/api-client", async (original) => ({
	...await original<typeof import("../../renderer/lib/api-client")>(),
	apiClient: { GET: get },
}));
vi.mock("../../renderer/lib/use-session-link-navigation", () => ({
	useSessionLinkSource: () => ({ ready: true, workspaces: [] }),
}));

beforeEach(() => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	get.mockResolvedValue({ data: { title: "Website preview" } });
});
afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
	vi.unstubAllEnvs();
});

function chat(text: string, remoteHost = false) {
	const browser = vi.fn();
	const file = vi.fn();
	const session = vi.fn();
	const external = vi.spyOn(aoBridge.app, "openExternal").mockResolvedValue(undefined);
	render(
		<AppBrowserLinkContext.Provider value={browser}>
			<ChatLinkProvider sessionId="worker" onLinkOpen={browser} onFileOpen={file} onSessionLinkOpen={session} workspacePaths={["src/app.ts", "reports/index.html"]} remoteHost={remoteHost}>
				<ChatMarkdown text={text} />
			</ChatLinkProvider>
		</AppBrowserLinkContext.Provider>,
	);
	return { browser, file, session, external };
}

it.each(["https://example.test/docs", "http://example.test/docs"])("opens %s externally for mouse, modifiers, keyboard and middle click", async (url) => {
	const user = userEvent.setup();
	const { browser, external } = chat(`[Website](${url})`);
	const link = screen.getByRole("link", { name: "Website" });
	for (const modifiers of [{}, { ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
		expect(fireEvent.click(link, modifiers)).toBe(false);
	}
	link.focus();
	await user.keyboard("{Enter}");
	const middle = new MouseEvent("auxclick", { bubbles: true, cancelable: true, button: 1 });
	fireEvent(link, middle);
	expect(middle.defaultPrevented).toBe(true);
	expect(external).toHaveBeenCalledTimes(6);
	expect(external.mock.calls.every(([target]) => target === url)).toBe(true);
	expect(browser).not.toHaveBeenCalled();
});

it("opens bare web URLs externally in remote chat", () => {
	const url = "https://example.test/bare";
	const { browser, external } = chat(url, true);
	fireEvent.click(screen.getByRole("link", { name: url }));
	expect(external).toHaveBeenCalledExactlyOnceWith(url);
	expect(browser).not.toHaveBeenCalled();
});

it("retains the explicit Orchestrator Browser context-menu action", async () => {
	const url = "https://example.test/menu";
	const { browser, external } = chat(`[Website](${url})`);
	fireEvent.contextMenu(screen.getByRole("link", { name: "Website" }));
	expect(browser).not.toHaveBeenCalled();
	expect(external).not.toHaveBeenCalled();
	await userEvent.click(screen.getByRole("menuitem", { name: "Open in Orchestrator Browser" }));
	expect(browser).toHaveBeenCalledExactlyOnceWith(url);
	expect(external).not.toHaveBeenCalled();
});

it("opens hover-preview links in the external browser too", async () => {
	const url = "https://preview.example.test/docs";
	const { browser, external } = chat(`[Website](${url})`);
	fireEvent.pointerOver(screen.getByRole("link", { name: "Website" }), { pointerType: "mouse" });
	fireEvent.click(await screen.findByRole("link", { name: "Website preview" }));
	fireEvent.click(screen.getByRole("link", { name: "preview.example.test" }));
	expect(external.mock.calls).toEqual([[url], [url]]);
	expect(browser).not.toHaveBeenCalled();
});

it("preserves file, HTML preview, session and artifact navigation", () => {
	const sessionUrl = "ao://sessions/project/worker";
	const artifactUrl = "ao://sessions/project/worker/artifacts/report.md";
	const { browser, file, session, external } = chat(`[Source](src/app.ts) [Preview](reports/index.html) [Worker](${sessionUrl}) [Report](${artifactUrl})`);
	for (const name of ["Source", "Preview", "Worker", "Report"]) fireEvent.click(screen.getByRole("link", { name }));
	expect(file).toHaveBeenCalledExactlyOnceWith("src/app.ts");
	expect(browser).toHaveBeenCalledExactlyOnceWith("reports/index.html");
	expect(session.mock.calls).toEqual([[sessionUrl], [artifactUrl]]);
	expect(external).not.toHaveBeenCalled();
});

it("keeps remote host-local URLs unavailable rather than opening desktop localhost", () => {
	const { browser, external } = chat("[Host preview](http://localhost:5173)", true);
	expect(screen.queryByRole("link", { name: "Host preview" })).toBeNull();
	expect(screen.getByTitle(/remote host/)).toBeInTheDocument();
	expect(browser).not.toHaveBeenCalled();
	expect(external).not.toHaveBeenCalled();
});

it("preserves the upstream chat browser default", () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "");
	const url = "https://example.test/upstream";
	const { browser, external } = chat(`[Website](${url})`);
	fireEvent.click(screen.getByRole("link", { name: "Website" }));
	expect(browser).toHaveBeenCalledExactlyOnceWith(url);
	expect(external).not.toHaveBeenCalled();
});
