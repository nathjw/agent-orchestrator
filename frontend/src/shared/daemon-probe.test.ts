import { describe, expect, it } from "vitest";
import { DAEMON_SERVICE_NAME, parseDaemonProbe } from "./daemon-probe";

describe("parseDaemonProbe", () => {
	const healthBody = { status: "ok", service: DAEMON_SERVICE_NAME, pid: 4242 };
	const readyBody = { status: "ready", service: DAEMON_SERVICE_NAME, pid: 4242 };

	it("accepts a well-formed healthz body", () => {
		expect(parseDaemonProbe("healthz", healthBody)).toEqual({
			status: "ok",
			service: DAEMON_SERVICE_NAME,
			pid: 4242,
			executablePath: undefined,
			workingDirectory: undefined,
			startupWorkingDirectory: undefined,
		});
	});

	it("accepts a well-formed readyz body and carries identity fields", () => {
		expect(
			parseDaemonProbe("readyz", {
				...readyBody,
				executablePath: "/bin/ao",
				workingDirectory: "/work/data",
				startupWorkingDirectory: "/work",
			}),
		).toEqual({
			status: "ready",
			service: DAEMON_SERVICE_NAME,
			pid: 4242,
			executablePath: "/bin/ao",
			workingDirectory: "/work/data",
			startupWorkingDirectory: "/work",
		});
	});

	it("rejects a status that does not match the endpoint", () => {
		expect(parseDaemonProbe("healthz", readyBody)).toBeNull();
		expect(parseDaemonProbe("readyz", healthBody)).toBeNull();
	});

	it("rejects a foreign or missing service", () => {
		expect(parseDaemonProbe("healthz", { ...healthBody, service: "something-else" })).toBeNull();
		expect(parseDaemonProbe("healthz", { status: "ok", pid: 1 })).toBeNull();
	});

	it("rejects a missing or non-integer pid", () => {
		expect(parseDaemonProbe("healthz", { status: "ok", service: DAEMON_SERVICE_NAME })).toBeNull();
		expect(parseDaemonProbe("healthz", { ...healthBody, pid: 1.5 })).toBeNull();
		expect(parseDaemonProbe("healthz", { ...healthBody, pid: "4242" })).toBeNull();
	});

	it("rejects non-object bodies", () => {
		expect(parseDaemonProbe("healthz", null)).toBeNull();
		expect(parseDaemonProbe("healthz", "ok")).toBeNull();
		expect(parseDaemonProbe("healthz", 200)).toBeNull();
	});

	it("drops identity fields that are not strings", () => {
		const probe = parseDaemonProbe("healthz", { ...healthBody, executablePath: 5, workingDirectory: {} });
		expect(probe?.executablePath).toBeUndefined();
		expect(probe?.workingDirectory).toBeUndefined();
		expect(probe?.startupWorkingDirectory).toBeUndefined();
	});

	it("carries appImagePath when the daemon reports it", () => {
		const probe = parseDaemonProbe("readyz", {
			...readyBody,
			appImagePath: "/home/user/Apps/agent-orchestrator.AppImage",
		});
		expect(probe?.appImagePath).toBe("/home/user/Apps/agent-orchestrator.AppImage");
	});

	it("drops appImagePath when absent or not a string", () => {
		expect(parseDaemonProbe("healthz", healthBody)?.appImagePath).toBeUndefined();
		expect(parseDaemonProbe("healthz", { ...healthBody, appImagePath: 42 })?.appImagePath).toBeUndefined();
	});
});

