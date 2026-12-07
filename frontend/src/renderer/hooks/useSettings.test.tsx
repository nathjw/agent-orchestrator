import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { getMock, localPatch, remotePatch, remoteHost } = vi.hoisted(() => ({ getMock: vi.fn(), localPatch: vi.fn(), remotePatch: vi.fn(), remoteHost: vi.fn() }));

vi.mock("../lib/api-client", () => ({
	apiClient: { GET: getMock, PATCH: localPatch },
	apiErrorMessage: () => "request failed",
}));

vi.mock("../lib/host-clients", () => ({ clientForHost: (host: string) => { remoteHost(host); return { GET: getMock, PATCH: remotePatch }; } }));
import { useSettings, useUpdateSessionInterface } from "./useSettings";

function wrapper(queryClient: QueryClient) {
	return ({ children }: { children: ReactNode }) => (
		<QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
	);
}

beforeEach(() => {
	getMock.mockReset();
	localPatch.mockReset(); remotePatch.mockReset(); remoteHost.mockReset();
});

it("updates only the selected host's default interface without calling a local daemon", async () => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	client.setQueryData(["settings", "a"], { defaultSessionMode: "chat" });
	client.setQueryData(["settings", "b"], { defaultSessionMode: "chat" });
	remotePatch.mockResolvedValue({ data: { defaultSessionMode: "tui" } });
	const { result } = renderHook(() => useUpdateSessionInterface("a"), { wrapper: wrapper(client) });
	act(() => result.current.update("tui"));
	await waitFor(() => expect(remotePatch).toHaveBeenCalledWith("/api/v1/settings/session-interface", { body: { defaultSessionMode: "tui" } }));
	await waitFor(() => expect(client.getQueryState(["settings", "a"])?.isInvalidated).toBe(true));
	expect(client.getQueryState(["settings", "b"])?.isInvalidated).toBe(false);
	expect(remoteHost).toHaveBeenCalledWith("a"); expect(localPatch).not.toHaveBeenCalled();
});

describe("useSettings tracker intake gate", () => {
	it.each([
		[true, true],
		[false, false],
		[undefined, false],
	])("maps trackerIntakeEnabled=%s to %s", async (trackerIntakeEnabled, expected) => {
		getMock.mockResolvedValue({
			data: { trackerIntakeEnabled },
			error: undefined,
		});
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		const { result } = renderHook(() => useSettings("box-a"), { wrapper: wrapper(queryClient) });

		await waitFor(() => expect(result.current.settings?.trackerIntakeEnabled).toBe(expected));
		expect(getMock).toHaveBeenCalledWith("/api/v1/settings", { signal: expect.any(AbortSignal) });
	});
});
