import { describe, expect, it } from "vitest";
import { artifactChangeError, canChangeSessionArtifacts } from "./artifacts";
import { CloudCpError } from "./cloud-cp/errors";

describe("artifactChangeError", () => {
	it("reads the control plane's refusal as view only", () => {
		const refused = new CloudCpError("Only the person who started this session can change its files.", { status: 403, code: "artifact_not_owner" });
		expect((artifactChangeError(refused, "View only.") as Error).message).toBe("View only.");
	});

	it("leaves every other failure as it is", () => {
		const changed = new CloudCpError("The file changed since it was opened.", { status: 409, code: "artifact_changed" });
		const offline = new Error("network down");
		expect(artifactChangeError(changed, "View only.")).toBe(changed);
		expect(artifactChangeError(offline, "View only.")).toBe(offline);
	});
});

describe("canChangeSessionArtifacts", () => {
	it("gives a cloud session's files to the person who started it, and only them", () => {
		expect(canChangeSessionArtifacts({ orgId: "org-1", createdByUserId: "u-1" }, "u-1")).toBe(true);
		expect(canChangeSessionArtifacts({ orgId: "org-1", createdByUserId: "u-1" }, "u-2")).toBe(false);
		expect(canChangeSessionArtifacts({ orgId: "org-1", createdByUserId: "u-1" }, undefined)).toBe(false);
	});

	it("always gives a local session's files to this person", () => {
		expect(canChangeSessionArtifacts(undefined, undefined)).toBe(true);
	});

	it("leaves the decision to a control plane too old to name the creator", () => {
		expect(canChangeSessionArtifacts({ orgId: "org-1" }, "u-2")).toBe(true);
	});
});
