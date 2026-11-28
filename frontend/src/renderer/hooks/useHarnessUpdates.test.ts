import { describe, expect, it } from "vitest";
import { harnessInUseFromError, isActiveInstallJob, isFailedInstallJob, needsHarnessLogin } from "./useHarnessUpdates";

describe("harness job and login helpers", () => {
	it("classifies running and failed install jobs", () => {
		for (const status of ["running", "installing", "verifying"] as const) expect(isActiveInstallJob({ status })).toBe(true);
		for (const status of ["failed", "unsupported", "interrupted"] as const) expect(isFailedInstallJob({ status })).toBe(true);
		expect(isActiveInstallJob({ status: "succeeded" })).toBe(false);
		expect(isFailedInstallJob({ status: "succeeded" })).toBe(false);
		expect(isActiveInstallJob(undefined)).toBe(false);
	});

	it("asks for login only when the harness has a login flow and reads as signed out", () => {
		expect(needsHarnessLogin({ action: "login" }, "unauthorized")).toBe(true);
		expect(needsHarnessLogin({ action: "instructions" }, "unauthorized")).toBe(false);
		expect(needsHarnessLogin({ action: "login" }, "authorized")).toBe(false);
		expect(needsHarnessLogin(undefined, "unauthorized")).toBe(false);
	});
});


describe("installer active-session errors", () => {
	it("lists worker and reviewer sessions once so the user can clear the block", () => {
		expect(harnessInUseFromError({ code: "HARNESS_ACTIVE", details: {
			sessionIds: ["worker", "shared"], reviewerSessionIds: ["shared", "reviewer"], starting: true,
		} })).toEqual({ count: 3, sessionIds: ["worker", "shared", "reviewer"], level: "blocked", starting: true });
	});
	it("leaves unrelated and unstructured errors to the normal error message", () => {
		expect(harnessInUseFromError({ code: "INSTALL_FAILED", details: { count: 1 } })).toBeUndefined();
		expect(harnessInUseFromError({ code: "HARNESS_ACTIVE" })).toBeUndefined();
	});
});
