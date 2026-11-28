import { act, renderHook } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { usePreparedClone } from "./usePreparedClone";

const api = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/api-client", () => ({ apiClient: api, apiErrorMessage: () => "Request failed" }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => api }));

function streamResult(result: { path: string; remoteUrl: string; preparationId: string }) {
	return { data: new Response(`data: ${JSON.stringify({ result })}\n\n`).body };
}

beforeEach(() => { api.POST.mockReset(); });

it.each([400, 401, 403, 404, 405, 500, 503])("preserves destination check failures, including missing routes (%s)", async (status) => {
	const error = { message: "Could not inspect destination" };
	api.POST.mockResolvedValueOnce({ error, response: { status } });
	const { result } = renderHook(() => usePreparedClone("remote-host"));
	await expect(result.current.checkDestination({ remoteUrl: "file:///source", destinationParent: "/projects" }, new AbortController().signal)).rejects.toBe(error);
});

it("only bypasses an existing destination for the current flow's owned checkout", async () => {
	const prepared = { path: "/projects/source", remoteUrl: "file:///source", preparationId: "owned" };
	const destination = { remoteUrl: prepared.remoteUrl, path: prepared.path, exists: true, canUseExisting: true };
	api.POST.mockResolvedValue({ data: destination });
	const { result } = renderHook(() => usePreparedClone("test-host"));
	const input = { remoteUrl: prepared.remoteUrl, destinationParent: "~/projects" };
	await expect(result.current.checkDestination(input, new AbortController().signal)).resolves.toEqual(destination);
	api.POST.mockResolvedValueOnce(streamResult(prepared));
	await result.current.prepare(input.remoteUrl, input.destinationParent);
	await expect(result.current.checkDestination(input, new AbortController().signal)).resolves.toEqual({ ...destination, exists: false, canUseExisting: false });
	act(() => result.current.complete());
	await expect(result.current.checkDestination(input, new AbortController().signal)).resolves.toEqual(destination);
});

it("releases a checkout on a daemon supporting safe cleanup", async () => {
	const prepared = { path: "/projects/source", remoteUrl: "file:///source", preparationId: "owned" };
	api.POST.mockResolvedValueOnce({ data: { ...prepared, exists: false, canUseExisting: false } });
	const { result } = renderHook(() => usePreparedClone("current-host"));
	await result.current.checkDestination({ remoteUrl: prepared.remoteUrl, destinationParent: "/projects" }, new AbortController().signal);
	api.POST.mockResolvedValueOnce(streamResult(prepared));
	await result.current.prepare(prepared.remoteUrl, "/projects");
	api.POST.mockResolvedValueOnce({});
	await act(() => result.current.cleanup());
	expect(api.POST).toHaveBeenLastCalledWith("/api/v1/projects/clone/cleanup", {
		body: { path: prepared.path, preparationId: prepared.preparationId, keepCheckout: true },
	});
	expect(result.current.current()).toBeNull();
});

it("cancels the active clone request", async () => {
	api.POST.mockImplementation((_path, { signal }: { signal: AbortSignal }) => new Promise((_resolve, reject) => {
		signal.addEventListener("abort", () => reject(new DOMException("Cancelled", "AbortError")), { once: true });
	}));
	const { result } = renderHook(() => usePreparedClone("test-host"));
	const pending = result.current.prepare("file:///source", "~/projects");
	const rejection = expect(pending).rejects.toMatchObject({ name: "AbortError" });
	act(() => result.current.cancel());
	await rejection;
	expect(result.current.current()).toBeNull();
});

it("retains a checkout and its original input spelling for validation retries", async () => {
	const prepared = { path: "/Users/example/projects/source", remoteUrl: "file:///source", preparationId: "prepared" };
	api.POST.mockResolvedValue(streamResult(prepared));
	const { result } = renderHook(() => usePreparedClone("test-host"));
	await result.current.prepare("file:///source", "~/projects");
	expect(result.current.current()).toEqual(prepared);
	expect(result.current.matches({ remoteUrl: "file:///source", destinationParent: "~/projects" })).toBe(true);
	expect(result.current.matches({ remoteUrl: "file:///other", destinationParent: "~/projects" })).toBe(false);
});

it("aborts a clone when its owning host changes", async () => {
	let requestSignal: AbortSignal | undefined;
	api.POST.mockImplementation((_path, { signal }: { signal: AbortSignal }) => {
		requestSignal = signal;
		return new Promise((_resolve, reject) => signal.addEventListener("abort", () => reject(new DOMException("Cancelled", "AbortError"))));
	});
	const { result, rerender } = renderHook(({ hostId }) => usePreparedClone(hostId), { initialProps: { hostId: "a" } });
	const pending = result.current.prepare("file:///source", "/projects");
	const rejection = expect(pending).rejects.toMatchObject({ name: "AbortError" });
	rerender({ hostId: "b" });
	await rejection;
	expect(requestSignal?.aborted).toBe(true);
});

it("reports each streamed git step and resolves with the streamed checkout", async () => {
	const prepared = { path: "/projects/source", remoteUrl: "file:///source", preparationId: "streamed" };
	// Frames split mid-event, as a network read can deliver them.
	const body = `data: {"progress":{"phase":"receiving_objects","attempt":1}}\n\ndata: {"progress":{"phase":"resol`
		+ `ving_deltas","attempt":1}}\n\ndata: ${JSON.stringify({ result: prepared })}\n\n`;
	const chunks = [body.slice(0, 40), body.slice(40)];
	const stream = new ReadableStream<Uint8Array>({
		start(controller) {
			for (const chunk of chunks) controller.enqueue(new TextEncoder().encode(chunk));
			controller.close();
		},
	});
	api.POST.mockResolvedValueOnce({ data: stream, response: { status: 200 } });
	const onProgress = vi.fn();
	const { result } = renderHook(() => usePreparedClone("test-host"));
	await expect(result.current.prepare(prepared.remoteUrl, "/projects", onProgress)).resolves.toEqual(prepared);
	expect(onProgress.mock.calls.map(([progress]) => progress.phase)).toEqual(["receiving_objects", "resolving_deltas"]);
	expect(api.POST).toHaveBeenCalledOnce();
	expect(api.POST).toHaveBeenCalledWith("/api/v1/projects/clone/prepare/stream", expect.objectContaining({ parseAs: "stream" }));
	expect(result.current.current()).toEqual(prepared);
});

it("rejects with the daemon's error envelope from the stream", async () => {
	const failure = { error: "bad_request", code: "GIT_CLONE_FAILED", message: "Could not clone this repository." };
	api.POST.mockResolvedValueOnce({ data: new Response(`data: ${JSON.stringify({ error: failure })}\n\n`).body, response: { status: 200 } });
	const { result } = renderHook(() => usePreparedClone("test-host"));
	await expect(result.current.prepare("file:///source", "/projects", vi.fn())).rejects.toEqual(failure);
	expect(result.current.current()).toBeNull();
});

it.each([404, 405])("reports a missing clone stream route without retrying another route (%s)", async (status) => {
	const error = { code: "NOT_FOUND", message: "Route unavailable" };
	api.POST.mockResolvedValueOnce({ error, response: { status } });
	const { result } = renderHook(() => usePreparedClone("test-host"));
	await expect(result.current.prepare("file:///source", "/projects", vi.fn())).rejects.toBe(error);
	expect(api.POST).toHaveBeenCalledOnce();
	expect(result.current.current()).toBeNull();
});

it.each([undefined, {}, new Response("").body])("rejects incomplete clone replies without starting another clone: %s", async (data) => {
	api.POST.mockResolvedValueOnce({ data });
	const { result } = renderHook(() => usePreparedClone("test-host"));
	await expect(result.current.prepare("file:///source", "/projects")).rejects.toThrow();
	expect(api.POST).toHaveBeenCalledOnce();
	expect(result.current.current()).toBeNull();
});
