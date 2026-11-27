import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, render, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { sessionArtifactFileQueryOptions } from "../renderer/hooks/useSessionWorkspaceFiles";
import { ReadOnlyFileView } from "../renderer/components/ReadOnlyFileView";

vi.mock("../renderer/lib/bridge", () => ({ aoBridge: {} }));
vi.mock("../renderer/hooks/useHostConnection", () => ({ useHostConnection: () => ({}) }));

afterEach(() => {
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
});

it("refreshes a mounted large HTML source view while keeping it read-only", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	let content = `<h1>Original report</h1>\n<!--${"x".repeat(300_000)}-->\n`;
	vi.stubGlobal("fetch", vi.fn(async () => new Response(content)));
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const options = sessionArtifactFileQueryOptions("worker", "report.html", "http://ao-api-token.localhost:4000/report.html");
	const annotation = { targets: [], status: "idle" as const, error: "", begin: vi.fn(), draftFor: () => "", statusFor: () => "idle" as const, setDraft: vi.fn(), cancel: vi.fn(), submit: vi.fn() };
	function Preview() {
		const { data } = useQuery(options);
		return data ? <><ReadOnlyFileView annotation={annotation} detail={data} sessionId="worker" /><output>{String(data.editable)}</output></> : null;
	}
	const view = render(<QueryClientProvider client={client}><Preview /></QueryClientProvider>);
	try {
		// Use the real Pierre component and cache, rather than a text-only mock.
		const source = () => view.container.querySelector("diffs-container")?.shadowRoot?.textContent;
		await waitFor(() => expect(source()).toContain("Original report"));
		const element = view.container.querySelector("diffs-container");
		const revision = client.getQueryData<{ fileFingerprint: string }>(options.queryKey!)?.fileFingerprint;
		expect(view.container.querySelector("output")).toHaveTextContent("false");
		await act(async () => { await client.refetchQueries({ queryKey: options.queryKey }); });
		expect(client.getQueryData<{ fileFingerprint: string }>(options.queryKey!)?.fileFingerprint).toBe(revision);
		expect(source()).toContain("Original report");
		content = content.replace("Original report", "Updated! report");
		await act(async () => { await client.refetchQueries({ queryKey: options.queryKey }); });
		await waitFor(() => expect(source()).toContain("Updated! report"));
		expect(source()).not.toContain("Original report");
		expect(view.container.querySelector("diffs-container")).toBe(element);
		expect(view.container.querySelector("output")).toHaveTextContent("false");
	} finally {
		view.unmount();
		client.clear();
	}
});
