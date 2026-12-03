import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../lib/bridge";
import { ArtifactDownloadButton } from "./ArtifactDownloadButton";

afterEach(() => vi.restoreAllMocks());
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
