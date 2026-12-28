import { ThinBackNavigation } from "../../thin-client/renderer/BackNavigation";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { ArtifactInspectorStateProvider } from "../lib/artifact-inspector-state";
import { connectHost, connectedHosts, disconnectHost } from "../lib/host-clients";
import { artifactReference } from "../lib/artifact-reference";
import { LOCAL_HOST } from "../lib/hosts";
import { setApiBaseUrl } from "../lib/api-client";
import { SessionArtifactsView } from "./SessionArtifactsView";
import { FileContentPane } from "./FileContentPane";
import { ArtifactFileView } from "./ArtifactFileView";
import { ArtifactVersionPreview } from "./ArtifactHistory";
import { ArtifactPage } from "./ArtifactPageFrame";
import { ArtifactLibrary } from "../../thin-client/renderer/ArtifactLibrary";
import { TaskResults } from "./TaskResults";
import { TooltipProvider } from "./ui/tooltip";
import { toWorkspaceSession } from "../hooks/useWorkspaceQuery";
import type { components } from "../../api/schema";
import { useUiStore } from "../stores/ui-store";

const api = vi.hoisted(() => ({ get: vi.fn(), renderUrl: vi.fn(), connect: vi.fn(), downloadArtifact: vi.fn() }));
vi.mock("../lib/bridge", async original => {
	const { aoBridge } = await original<typeof import("../lib/bridge")>();
	return { aoBridge: { ...aoBridge, remotes: { ...aoBridge.remotes, ...api, disconnect: vi.fn() } } };
});
vi.mock("../lib/host-clients", async original => ({
	...await original<typeof import("../lib/host-clients")>(),
	clientForSessionHost: () => ({ GET: api.get }),
}));
vi.mock("@tanstack/react-router", async original => ({
	...await original<typeof import("@tanstack/react-router")>(), useRouter: () => ({ history: { block: vi.fn() } }),
}));

const path = "lab #1/Bridge ?%23.HtM";
const encoded = "lab%20%231/Bridge%20%3F%2523.HtM";
const file = { id: "stable", path, name: path.split("/")[1], kind: "file" as const, size: 1_100_000, registered: true, updatedAt: "v2" };
const owner = { id: "child", projectId: "project", workspaceId: "project", kind: "orchestrator", artifactFiles: [file] };
const workspaceSession = toWorkspaceSession(owner as unknown as components["schemas"]["ControllersSessionView"], { id: "project", name: "Project" });
const fingerprint = "a".repeat(64);
const version = { version: 1, fileFingerprint: fingerprint, createdAt: "2026-12-04T00:00:00Z" };
const selection = { path, projectId: "project", artifactId: "stable", savedVersion: 1, savedFingerprint: fingerprint };
const page = (host: string) => `http://ao-render-${host}.localhost:4000/`;
const fetchPage = vi.fn();
let client: QueryClient;
function wrap(children: ReactNode) {
	return <QueryClientProvider client={client}><TooltipProvider><ArtifactInspectorStateProvider>{children}</ArtifactInspectorStateProvider></TooltipProvider></QueryClientProvider>;
}
function viewer(host: string, key = 1, saved = true, active = true) {
	return <SessionArtifactsView hostId={host} session={workspaceSession} active={active} request={saved ? { key, ...selection } : { key, path }} />;
}
beforeEach(async () => {
	client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	api.connect.mockImplementation(async (url, hostId) => ({ url, hostId, label: "Same name", base: `http://127.0.0.1:4000/${hostId}` }));
	await connectHost("http://linux", "a");
	await connectHost("http://127.0.0.1", "b");
	setApiBaseUrl("http://127.0.0.1:4000/local");
	api.get.mockReset().mockImplementation(async route => {
		if (route.endsWith("/artifact-versions")) return { data: { versions: [version] } };
		if (route.endsWith("/sessions")) return { data: { sessions: [owner] } };
		if (route.endsWith("/{sessionId}")) return { data: { session: owner } };
		throw new Error(`Unexpected text read: ${route}`);
	});
	api.renderUrl.mockReset().mockImplementation(async host => page(host));
	fetchPage.mockReset().mockImplementation(async () => new Response("<script>never display this</script>", { headers: { etag: `"${fingerprint}"` } }));
	vi.stubGlobal("fetch", fetchPage);
	vi.stubGlobal("IntersectionObserver", class {
		constructor(private callback: IntersectionObserverCallback) {}
		observe(target: Element) { this.callback([{ target, isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver); }
		disconnect() {}
	});
});
afterEach(async () => {
	cleanup();
	client.clear();
	setApiBaseUrl(null);
	for (const host of connectedHosts()) await disconnectHost(host);
	vi.unstubAllGlobals();
});
it.each(["inspector", "gallery", "library", "generic", "restored file tab", "saved", "loopback", "local"] as const)("routes %s through a single admitted page without a text reader", async route => {
	const saved = route === "restored file tab" || route === "saved" || route === "local";
	const host = route === "loopback" ? "b" : route === "local" ? LOCAL_HOST : "a";
	render(wrap(route === "library" ? <ArtifactLibrary hostId={host} projectId="project" />
		: route === "gallery" ? <SessionArtifactsView hostId={host} session={workspaceSession} />
		: route === "generic" ? <ArtifactFileView hostId={host} sessionId="child" path={path} artifactName={file.name} initialEditing />
		: route === "restored file tab" ? <FileContentPane hostId={host} sessionId="child" path={path} source={{ kind: "artifact", savedVersion: 1 }}
			initialEditing initialMode="file" split={false} annotation={{ targets: [], status: "idle", error: "", begin: vi.fn(), draftFor: () => "", statusFor: () => "idle", setDraft: vi.fn(), cancel: vi.fn(), submit: vi.fn() }} />
		: saved ? <ArtifactVersionPreview sessionId="child" hostId={host} path={path} version={1} restoring={false} onBack={vi.fn()} />
		: viewer(host, 1, false)));
	if (route === "library" || route === "gallery") fireEvent.click(await screen.findByText(file.name));
	expect(await screen.findByTitle(file.name)).toHaveAttribute("src", page(host));
	expect(document.querySelector("iframe")).toHaveAttribute("sandbox", "allow-scripts");
	expect(document.querySelector("pre, textarea, diffs-container, [data-artifact-selection-scope]")).toBeNull();
	expect(fetchPage.mock.calls[0][0]).toBe(`http://127.0.0.1:4000/${host}/api/v1/sessions/child/preview/files/${encoded}?source=artifact&raw=true${saved ? "&artifactVersion=1" : ""}`);
	expect(api.renderUrl).toHaveBeenCalledWith(host, "child", expect.objectContaining({ artifactPath: path, savedVersion: saved ? 1 : undefined }));
	expect(api.get.mock.calls.some(([route]) => route.endsWith("/{version}"))).toBe(false);
});
it("retains a saved selection across inactive panes and tab remounts, then reopens live explicitly", async () => {
	const view = render(wrap(viewer("a")));
	await screen.findByTitle(file.name);
	view.rerender(wrap(viewer("a", 1, true, false)));
	expect(document.querySelector("iframe, pre")).toBeNull();
	view.rerender(wrap(null));
	view.rerender(wrap(viewer("a")));
	await screen.findByTitle(file.name);
	expect(screen.getByText("Saved version 1")).toBeVisible();
	expect(fetchPage.mock.calls.every(([url]) => url.endsWith("&artifactVersion=1"))).toBe(true);
	view.rerender(wrap(viewer("a", 2, false)));
	await waitFor(() => expect(fetchPage.mock.calls.at(-1)?.[0]).toMatch(/raw=true$/));
	expect(screen.queryByText("Saved version 1")).toBeNull();
});
it("discards a delayed render URL after changing hosts, disconnecting and reconnecting at the same base", async () => {
	const pending = Promise.withResolvers<string>();
	api.renderUrl.mockReturnValueOnce(pending.promise);
	const view = render(wrap(viewer("a")));
	await waitFor(() => expect(api.renderUrl).toHaveBeenCalledOnce());
	view.rerender(wrap(viewer("b")));
	expect(await screen.findByTitle(file.name)).toHaveAttribute("src", page("b"));
	await act(async () => pending.resolve(page("a")));
	expect(screen.getByTitle(file.name)).toHaveAttribute("src", page("b"));
	await act(async () => { await disconnectHost("b"); });
	expect(document.querySelector("iframe, pre")).toBeNull();
	await act(async () => { await connectHost("http://127.0.0.1", "b"); });
	expect(await screen.findByTitle(file.name)).toHaveAttribute("src", page("b"));
	expect(api.renderUrl).toHaveBeenCalledTimes(3);
});
it.each(["pruned", "oversized", "chunked", "wrong fingerprint"])("fails closed for a %s saved page and retries only that revision", async reason => {
	if (reason === "chunked") {
		const chunk = new Uint8Array(1024 * 1024);
		fetchPage.mockResolvedValueOnce(new Response(new ReadableStream({
			pull(controller) { controller.enqueue(chunk); },
		}), { headers: { etag: `"${fingerprint}"` } }));
	} else fetchPage.mockResolvedValueOnce(new Response("<script>never display this</script>", {
		status: reason === "pruned" ? 410 : 200,
		headers: { etag: reason === "wrong fingerprint" ? '"different"' : `"${fingerprint}"`, "content-length": reason === "oversized" ? String(51 * 1024 * 1024) : "35" },
	}));
	render(wrap(viewer("a")));
	expect(await screen.findByRole("alert")).toHaveTextContent("Page unavailable");
	expect(api.renderUrl).not.toHaveBeenCalled();
	expect(document.body).not.toHaveTextContent("never display");
	fireEvent.click(screen.getByText("Try again"));
	await screen.findByTitle(file.name);
	expect(fetchPage.mock.calls.every(([url]) => url.endsWith("&artifactVersion=1"))).toBe(true);
});
it("opens a result dialog and Open in Artifacts with the exact saved identity", async () => {
	const task = { taskId: "lead", planningResults: [{ id: "result", current: true, references: [{
		kind: "artifact", artifactId: file.id, reference: path, sessionId: "child", projectId: "project", caption: "Crossings", version: 1, fingerprint,
	}] }] } as components["schemas"]["DomainTaskWorkflow"];
	render(wrap(<TaskResults hostId="a" task={task} />));
	await screen.findByTitle("Crossings");
	fireEvent.click(screen.getByRole("button", { name: "Open in Artifacts" }));
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "child", hostId: "a", artifact: selection });
	fireEvent.click(screen.getByRole("button", { name: "Crossings" }));
	await screen.findByTitle(file.name);
	expect(fetchPage.mock.calls.every(([url]) => url.endsWith("&artifactVersion=1"))).toBe(true);
});
it("never resolves the same path under a replacement identity", () => {
	render(wrap(<SessionArtifactsView hostId="a" session={workspaceSession} request={{ ...selection, key: 1, artifactId: "gone" }} />));
	expect(screen.getByText("Artifact unavailable.")).toBeVisible();
	expect(fetchPage).not.toHaveBeenCalled();
	expect(artifactReference(`ao://sessions/project/child/artifacts/${encoded}`, "a")?.path).toBe(path);
});
it("shares the three-frame limit with an explicitly opened page", async () => {
	render(wrap(<>{[1, 2, 3, 4].map(id => <ArtifactPage key={id} sessionId="child" hostId="a" path={`${id}.html`} title={String(id)} />)}</>));
	await screen.findByTitle("3");
	expect(screen.getByText(/Preview limit reached/)).toBeVisible();
	expect(fetchPage).toHaveBeenCalledTimes(3);
});

it("downloads v1 and handles Back from full screen, saved page and viewer in order", async () => {
	api.downloadArtifact.mockResolvedValue({ status: "saved" });
	render(wrap(<ThinBackNavigation>{viewer("a")}</ThinBackNavigation>));
	await screen.findByTitle(file.name);
	fireEvent.click(screen.getByRole("button", { name: "Download: " + file.name }));
	expect(api.downloadArtifact).toHaveBeenCalledWith("a", { sessionId: "child", path, version: 1 });
	fireEvent.click(screen.getByRole("button", { name: "Maximize" }));
	expect(screen.getByRole("button", { name: "Return to panel" })).toBeVisible();
	const back = () => fireEvent.keyDown(window, { key: "BrowserBack" });
	back();
	expect(screen.getByRole("button", { name: "Maximize" })).toBeVisible();
	expect(screen.getByText("Saved version 1")).toBeVisible();
	back();
	await waitFor(() => expect(fetchPage.mock.calls.at(-1)?.[0]).toMatch(/raw=true$/));
	expect(screen.queryByText("Saved version 1")).toBeNull();
	back();
	expect(screen.getByTitle("HTML page")).toBeVisible();
	expect(document.querySelector("iframe, pre")).toBeNull();
});

it("opens the saved child page directly from a library owner's result without leaving a session request", async () => {
	useUiStore.setState({ workspaceFileOpenRequest: null });
	const lead = { id: "lead", kind: "worker", projectId: "project", displayName: "Project lead" };
	const child = { ...owner, kind: "worker", taskParentId: "lead" };
	const task = { taskId: "lead", planningResults: [{
		id: "result", current: true, references: [{ kind: "artifact", artifactId: file.id, reference: path, sessionId: "child",
			projectId: "project", caption: "Crossings", version: 1, fingerprint }],
	}] };
	const normalGet = api.get.getMockImplementation()!;
	api.get.mockImplementation(async route => {
		if (route.endsWith("/sessions")) return { data: { sessions: [lead] } };
		if (route.endsWith("/workflow")) return { data: { task } };
		if (route.endsWith("/task-agents")) return { data: { agents: [child] } };
		return normalGet(route);
	});
	client.setQueryData(["task-results", "a", "lead"], task);
	render(wrap(<ArtifactLibrary hostId="a" projectId="project" />));
	fireEvent.click(await screen.findByText("Project lead"));
	await screen.findByTitle("Crossings");
	fireEvent.click(screen.getByRole("button", { name: "Open in Artifacts" }));
	expect(await screen.findByTitle(file.name)).toHaveAttribute("src", page("a"));
	expect(screen.getByText("Saved version 1")).toBeVisible();
	expect(api.renderUrl).toHaveBeenLastCalledWith("a", "child", expect.objectContaining({ artifactPath: path, savedVersion: 1, savedFingerprint: fingerprint }));
	expect(useUiStore.getState().workspaceFileOpenRequest).toBeNull();
});
