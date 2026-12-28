import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, render, screen, fireEvent, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as hosts from "./host-clients";
import { artifactReference, type ResourceReference } from "./artifact-reference";
import { useArtifactReference } from "./use-artifact-reference";
import { TaskResults } from "../components/TaskResults";
import { useUiStore } from "../stores/ui-store";
import type { components } from "../../api/schema";

const bridge = vi.hoisted(() => ({ connect: vi.fn(), disconnect: vi.fn(), previewUrl: vi.fn() }));
vi.mock("./bridge", () => ({ aoBridge: { remotes: bridge } }));
const get = vi.fn();
const artifact = { id: "image-id", path: "plot #?.png", name: "Plot", kind: "file", rawUrl: "http://daemon/plot", updatedAt: "now", size: 1 };
const session = { id: "child", projectId: "project", taskParentId: "lead", isTerminated: true, taskAgentArchived: true, artifactFiles: [artifact] };
const ref = (hostId = "a"): ResourceReference => artifactReference("ao://sessions/project/child/artifacts/plot%20%23%3F.png", hostId)!;
async function connect(hostId = "a", base = `http://127.0.0.1:4000/${hostId}`) {
	bridge.connect.mockResolvedValue({ hostId, base, url: `http://${hostId}`, label: hostId });
	await act(async () => { await hosts.connectHost(`http://${hostId}`); });
}
function wrapper() {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
	return ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}
beforeEach(async () => {
	get.mockReset().mockResolvedValue({ data: { session } });
	vi.spyOn(hosts, "clientForSessionHost").mockImplementation(() => ({ GET: get }) as never);
	bridge.previewUrl.mockReset().mockImplementation(async (host, owner) => `http://127.0.0.1:4000/${host}/api/v1/sessions/${owner}/preview/files/plot%20%23%3F.png?source=artifact&raw=true`);
	await connect();
});
afterEach(async () => {
	cleanup();
	for (const id of hosts.connectedHosts()) await hosts.disconnectHost(id);
	vi.restoreAllMocks();
});
it("shares a metadata read across repeated links to an archived child", async () => {
	const { result } = renderHook(() => [useArtifactReference(ref()), useArtifactReference(ref())], { wrapper: wrapper() });
	await waitFor(() => expect(result.current[0].resolution.status).toBe("resolved"));
	expect(get).toHaveBeenCalledOnce();
	expect(bridge.previewUrl).toHaveBeenCalledExactlyOnceWith("a", "child", artifact.rawUrl);
	expect(result.current[0].contentUrl).toContain("/child/preview/");
	expect(result.current[0].resolution).toMatchObject({ resource: { canonicalHref: "ao://sessions/project/child/artifacts/plot%20%23%3F.png" } });
});
it("separates colliding IDs on two hosts and cancels a stale owner lookup", async () => {
	await connect("b");
	let oldSignal: AbortSignal | undefined;
	get.mockImplementationOnce((_path, options) => { oldSignal = options.signal; return new Promise(() => {}); });
	const view = renderHook(({ host }) => useArtifactReference(ref(host)), { initialProps: { host: "a" }, wrapper: wrapper() });
	view.rerender({ host: "b" });
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
	expect(oldSignal?.aborted).toBe(true);
	expect(view.result.current.contentUrl).toContain("/b/");
	expect(bridge.previewUrl).not.toHaveBeenCalledWith("a", expect.anything(), expect.anything());
});
it("drops content on host removal and rereads on reconnect even at the same base", async () => {
	const view = renderHook(() => useArtifactReference(ref()), { wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
	await act(async () => { await hosts.disconnectHost("a"); });
	expect(view.result.current).toMatchObject({ resolution: { status: "unavailable", reason: "disconnected" }, contentUrl: undefined });
	await connect();
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
	expect(get).toHaveBeenCalledTimes(2);
	expect(bridge.previewUrl).toHaveBeenCalledTimes(2);
});
it("verifies standalone owners and rejects project mismatches", async () => {
	get.mockResolvedValue({ data: { session: { ...session, projectId: undefined } } });
	const view = renderHook(({ projectId }) => useArtifactReference({ ...ref(), projectId }), { initialProps: { projectId: "project" }, wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.resolution).toEqual({ status: "unavailable", reason: "missing" }));
	view.rerender({ projectId: "__standalone__" });
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
});
it("verifies saved media versions and never silently serves live bytes", async () => {
	get.mockImplementation(async path => path.endsWith("artifact-versions") ? { data: { versions: [{ version: 2 }] } } : { data: { session } });
	const view = renderHook(({ version }) => useArtifactReference({ ...ref(), kind: "artifact", savedVersion: version }), { initialProps: { version: 2 }, wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.contentUrl).toContain("artifactVersion=2"));
	view.rerender({ version: 3 });
	await waitFor(() => expect(view.result.current.resolution).toEqual({ status: "unavailable", reason: "unsupported-version" }));
	expect(view.result.current.contentUrl).toBeUndefined();
});
it("never reuses a saved URL for a different fingerprint of the same version", async () => {
	get.mockImplementation(async path => path.endsWith("artifact-versions")
		? { data: { versions: [{ version: 2, fileFingerprint: "original" }] } } : { data: { session } });
	const view = renderHook(({ fingerprint }) => useArtifactReference({
		...ref(), kind: "artifact", savedVersion: 2, savedFingerprint: fingerprint,
	}), { initialProps: { fingerprint: "original" }, wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.contentUrl).toContain("artifactVersion=2"));
	view.rerender({ fingerprint: "different" });
	expect(view.result.current.contentUrl).toBeUndefined();
	await waitFor(() => expect(view.result.current.resolution).toEqual({ status: "unavailable", reason: "unsupported-version" }));
	expect(bridge.previewUrl).toHaveBeenCalledOnce();
});
it.each([null, { ...session, artifactFiles: [] }])("reports missing owners/files", async missing => {
	get.mockResolvedValue({ data: { session: missing } });
	const view = renderHook(() => useArtifactReference(ref()), { wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.resolution).toEqual({ status: "unavailable", reason: "missing" }));
	expect(bridge.previewUrl).not.toHaveBeenCalled();
});
it("reports errors and retries metadata", async () => {
	get.mockRejectedValueOnce(new Error("offline"));
	const view = renderHook(() => useArtifactReference(ref()), { wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.resolution.status).toBe("error"));
	act(() => view.result.current.retry());
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
});
it("uses the staged owner route without artifact or arbitrary-path lookup", async () => {
	const view = renderHook(() => useArtifactReference({ kind: "attachment", hostId: "a", sessionId: "child", path: ".ao/attachments/attachment-abc.png" }), { wrapper: wrapper() });
	await waitFor(() => expect(view.result.current.resolution.status).toBe("resolved"));
	expect(view.result.current.contentUrl).toBe("http://127.0.0.1:4000/a/api/v1/sessions/child/preview/files/.ao/attachments/attachment-abc.png");
	expect(get).not.toHaveBeenCalled();
});

// Exercise the result card through actual identity and version resolution.
it.each(["plot #?.png", "renamed #?.png"])("keeps live navigation for %s after the presented version is pruned", async path => {
	get.mockImplementation(async route => route.endsWith("artifact-versions")
		? { data: { versions: Array.from({ length: 50 }, (_, i) => ({ version: i + 2 })) } }
		: { data: { session: { ...session, artifactFiles: [{ ...artifact, path }] } } });
	useUiStore.setState({ workspaceFileOpenRequest: null });
	const task = { taskId: "lead", lifecycle: "open", planningResults: [{ id: "result", current: true, presentationOnly: true,
		references: [{ kind: "artifact", reference: artifact.path, artifactId: artifact.id, sessionId: "child", projectId: "project", version: 1, caption: "Saved plot" }],
	}] } as components["schemas"]["DomainTaskWorkflow"];
	render(<TaskResults task={task} hostId="a" />, { wrapper: wrapper() });
	const latest = screen.getByRole("button", { name: "View latest" });
	await waitFor(() => expect(latest).toBeEnabled());
	await waitFor(() => expect(get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/artifact-versions", expect.objectContaining({ params: { path: { sessionId: "child" }, query: { path } } })));
	expect(screen.getByRole("button", { name: "Saved plot" })).toBeDisabled();
	expect(screen.queryByRole("button", { name: "Download: Saved plot" })).not.toBeInTheDocument();
	fireEvent.click(latest);
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "child", hostId: "a", path, source: "artifact" });
	expect(bridge.previewUrl).not.toHaveBeenCalled();
});
