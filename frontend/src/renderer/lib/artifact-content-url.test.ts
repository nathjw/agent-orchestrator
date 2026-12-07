import { describe, expect, it, vi } from "vitest";
import { artifactContentUrl } from "./artifact-content-url";

vi.mock("./api-client", () => ({ getApiBaseUrl: () => "http://127.0.0.1:3002" }));

const previewUrl = "http://ao-preview-artifact.s1.localhost:3002/chart.png?raw=true";
const directUrl = "http://127.0.0.1:3002/api/v1/sessions/s1/artifact-files/chart.png?raw=true";

describe("artifactContentUrl", () => {
	it("reads a saved version through the daemon's preview route", () => {
		expect(artifactContentUrl("s1", "dir/chart a.png", previewUrl, 3)).toBe("http://127.0.0.1:3002/api/v1/sessions/s1/preview/files/dir/chart%20a.png?source=artifact&raw=true&artifactVersion=3");
	});

	it("adds a saved version to a direct link", () => {
		expect(artifactContentUrl("s1", "chart.png", directUrl, 3)).toBe(`${directUrl}&artifactVersion=3`);
	});

	it("retains exactly the selected version when a resolved URL is already versioned", () => {
		expect(artifactContentUrl("s1", "chart.png", `${directUrl}&artifactVersion=1`, 3)).toBe(`${directUrl}&artifactVersion=3`);
	});

	it("leaves the live file's URL without a version", () => {
		expect(artifactContentUrl("s1", "chart.png", previewUrl)).toBe("http://127.0.0.1:3002/api/v1/sessions/s1/preview/files/chart.png?source=artifact&raw=true");
		expect(artifactContentUrl("s1", "chart.png", directUrl)).toBe(directUrl);
	});
});

it("keeps authenticated API roots for relative artifact images", async () => {
 const { artifactContentRoot } = await import("./artifact-content-url");
 const raw = "http://127.0.0.1:41000/capability/api/v1/sessions/default-47/preview/files/docs/report.md?source=artifact&raw=true&artifactVersion=2";
 expect(artifactContentRoot(raw, "docs/report.md")).toBe("http://127.0.0.1:41000/capability/api/v1/sessions/default-47/preview/files/?source=artifact&raw=true");
 expect(artifactContentRoot(raw, "other.md")).toBeUndefined();
});
