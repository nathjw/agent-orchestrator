import { afterEach, expect, it, vi } from "vitest";
import { aoBridge } from "../../lib/bridge";
import { saveChatImage } from "./chat-image-actions";
vi.mock("../../lib/host-clients", () => ({
	connectedHosts: () => ["host-a", "host-b"],
	connectedHost: (id: string) => ({ base: `http://127.0.0.1:43210/${id}` }),
}));
afterEach(() => vi.restoreAllMocks());
it("downloads an artifact image with its exact name, host and version instead of re-encoding it", async () => {
	const save = vi.spyOn(aoBridge.remotes, "downloadArtifact").mockResolvedValue({ status: "saved" });
	const fetch = vi.spyOn(globalThis, "fetch");
	expect(await saveChatImage("http://127.0.0.1:43210/host-b/api/v1/sessions/child/preview/files/a%20b.svg?source=artifact&raw=true&artifactVersion=3", "Diagram")).toBe(true);
	expect(save).toHaveBeenCalledExactlyOnceWith("host-b", { sessionId: "child", path: "a b.svg", version: 3 });
	expect(fetch).not.toHaveBeenCalled();
});
it("returns false when the native artifact save dialog is cancelled", async () => {
	vi.spyOn(aoBridge.remotes, "downloadArtifact").mockResolvedValue({ status: "cancelled" });
	expect(await saveChatImage("http://127.0.0.1:43210/host-a/api/v1/sessions/lead/preview/files/image.png?source=artifact", "Image")).toBe(false);
});
