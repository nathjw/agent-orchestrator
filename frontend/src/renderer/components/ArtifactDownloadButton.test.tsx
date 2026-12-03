import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../lib/bridge";
import { GlobalToast } from "./GlobalToast";
import { useUiStore } from "../stores/ui-store";
import { ArtifactDownloadButton } from "./ArtifactDownloadButton";

afterEach(() => { vi.restoreAllMocks(); useUiStore.getState().clearGlobalToast(); });
const target = { hostId: "host-b", sessionId: "agent-2", path: "nested/data.bin", name: "data.bin", version: 4 };
it("saves the selected artifact version from its owning host, with pending and success feedback", async () => {
	let finish!: (result: { status: "saved" }) => void;
	const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button", { name: "Download: data.bin" }));
	expect(screen.getByRole("button", { name: "Downloading…: data.bin" })).toBeDisabled();
	expect(save).toHaveBeenCalledExactlyOnceWith("host-b", { sessionId: "agent-2", path: "nested/data.bin", version: 4 });
	await act(async () => finish({ status: "saved" }));
	expect(screen.getByRole("status")).toHaveTextContent("Artifact downloaded");
});
it("treats native dialog cancellation as a quiet outcome", async () => {
	vi.spyOn(aoBridge.remotes, "downloadArtifact").mockResolvedValue({ status: "cancelled" });
	render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button"));
	await waitFor(() => expect(screen.getByRole("button")).toBeEnabled());
	expect(screen.queryByRole("alert")).toBeNull();
	expect(screen.queryByRole("status")).toBeNull();
});
it("shows transfer errors and allows retry", async () => {
	const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockRejectedValueOnce(new Error("Host disconnected")).mockResolvedValue({ status: "saved" });
	render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button"));
	expect(await screen.findByRole("alert")).toHaveTextContent("Host disconnected");
	fireEvent.click(screen.getByRole("button"));
	await screen.findByRole("status");
	expect(save).toHaveBeenCalledTimes(2);
	expect(screen.queryByRole("alert")).toBeNull();
});
it("does not offer a download without an explicit host", () => {
	render(<ArtifactDownloadButton {...target} hostId={undefined} />);
	expect(screen.queryByRole("button")).toBeNull();
});

it("clears failed-download feedback after five seconds without retrying", async () => {
	vi.useFakeTimers();
	try {
		const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockRejectedValue(new Error("Host disconnected"));
		render(<ArtifactDownloadButton {...target} />);
		await act(async () => { fireEvent.click(screen.getByRole("button")); });
		expect(screen.getByRole("alert")).toHaveTextContent("Host disconnected");
		await act(async () => { await vi.advanceTimersByTimeAsync(5_000); });
		expect(screen.queryByRole("alert")).toBeNull();
		expect(save).toHaveBeenCalledTimes(1);
	} finally { vi.useRealTimers(); }
});

it.each([
	{ version: 5 }, { path: "other.bin" }, { sessionId: "agent-3" }, { hostId: "host-c" }, { projectId: "other-project" },
])("clears feedback when the download target changes: %j", async (changed) => {
	vi.spyOn(aoBridge.remotes, "downloadArtifact").mockRejectedValue(new Error("Host disconnected"));
	const view = render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button"));
	await screen.findByRole("alert");
	view.rerender(<ArtifactDownloadButton {...target} {...changed} />);
	expect(screen.queryByRole("alert")).toBeNull();
	view.rerender(<ArtifactDownloadButton {...target} />);
	expect(screen.queryByRole("alert")).toBeNull();
});

it.each(["unmount", "version"])("reports a late failure after %s without attaching it to the new target", async (change) => {
	let fail!: (error: Error) => void;
	vi.spyOn(aoBridge.remotes, "downloadArtifact").mockImplementation(() => new Promise((_resolve, reject) => { fail = reject; }));
	// The shell-level notice stays mounted independently of the artifact view.
	render(<GlobalToast />);
	const view = render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button", { name: "Download: data.bin" }));
	if (change === "unmount") view.unmount();
	else view.rerender(<ArtifactDownloadButton {...target} version={5} />);
	await act(async () => fail(new Error("Host disconnected")));
	const notice = screen.getByRole("alert");
	expect(notice).toHaveAttribute("data-global-toast");
	expect(notice).toHaveTextContent("Download failed: nested/data.bin · v4");
	expect(notice).toHaveTextContent("host-b · agent-2");
	expect(notice).toHaveTextContent("Host disconnected");
	if (change === "version") {
		expect(view.container.querySelector('[role="alert"]')).toBeNull();
		expect(screen.getByRole("button", { name: "Download: data.bin" })).toBeEnabled();
	}
	vi.useFakeTimers();
	try {
		await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
		expect(screen.getByRole("alert")).toBe(notice);
		fireEvent.click(screen.getByRole("button", { name: "Dismiss notification" }));
		expect(screen.queryByRole("alert")).toBeNull();
	} finally { vi.useRealTimers(); }
});

it.each(["saved", "cancelled"] as const)("does not report a failure for a %s download after navigation", async (status) => {
	let finish!: (result: { status: "saved" | "cancelled" }) => void;
	vi.spyOn(aoBridge.remotes, "downloadArtifact").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	render(<GlobalToast />);
	const view = render(<ArtifactDownloadButton {...target} />);
	fireEvent.click(screen.getByRole("button", { name: "Download: data.bin" }));
	view.unmount();
	await act(async () => finish({ status }));
	expect(screen.queryByRole("alert")).toBeNull();
	expect(useUiStore.getState().globalToasts).toHaveLength(0);
});
