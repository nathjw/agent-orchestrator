// @vitest-environment node
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as activation from "./activation";
import { ClientUpdater } from "./controller";
import * as managed from "./install";
import { LoginRequired } from "./native";
import * as releases from "./releases";

const tag = "v1.10.0";
const candidate = { identity: { tag } } as releases.Release;
let root: string;
let updater: ClientUpdater;
const desktop = { report: vi.fn(), online: vi.fn(() => true), notify: vi.fn(), save: vi.fn(async () => {}), clear: vi.fn(async () => {}), exit: vi.fn() };

beforeEach(async () => {
	root = await mkdtemp(join(tmpdir(), "update-test-"));
	vi.useFakeTimers();
	vi.spyOn(activation, "acknowledge").mockResolvedValue(false);
	vi.spyOn(activation, "activate").mockResolvedValue();
	vi.spyOn(releases, "resolveRelease").mockResolvedValue(candidate);
	vi.spyOn(managed, "stage").mockImplementation(async (_, __, folder, progress) => {
		progress(50);
		progress();
		return folder;
	});
	updater = new ClientUpdater({ root, access: "gh", target: "client-linux-x64", versions: "v1.2.3\n", current: "v1.2.3" }, desktop);
});
afterEach(async () => {
	vi.useRealTimers();
	vi.restoreAllMocks();
	vi.clearAllMocks();
	await rm(root, { recursive: true, force: true });
});

it("backs off offline without leaking diagnostics and retries on a timer", async () => {
	vi.mocked(releases.resolveRelease).mockRejectedValueOnce(new Error("private diagnostics")).mockRejectedValueOnce(new Error());
	await updater.ready();
	await vi.advanceTimersByTimeAsync(179_999);
	expect(releases.resolveRelease).toHaveBeenCalledTimes(2);
	expect(desktop.notify).not.toHaveBeenCalled();
	await vi.advanceTimersByTimeAsync(1);
	expect(updater.state).toEqual({ phase: "available", tag });
});

it("silences a dismissed tag until a manual check, then serializes duplicate clicks through exit", async () => {
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	updater.later();
	await updater.apply();
	expect(updater.state.phase).toBe("idle");
	await vi.advanceTimersByTimeAsync(30 * 60_000);
	expect(updater.state.phase).toBe("idle");
	expect(updater.status.offeredTag).toBe(tag);
	await updater.checkNow();
	await Promise.all([updater.apply(tag, "draft"), updater.apply(tag, "duplicate")]);
	expect(desktop.save).toHaveBeenCalledExactlyOnceWith("draft");
	expect(managed.stage).toHaveBeenCalledOnce();
	expect(activation.activate).toHaveBeenCalledOnce();
	expect(desktop.exit).toHaveBeenCalledOnce();
	expect(desktop.notify.mock.calls.map(([state]) => state.phase)).toEqual([
		"available", "idle", "idle", "available", "saving", "downloading", "downloading", "verifying", "restarting",
	]);
});

it("keeps the client open if drafts cannot be protected, and allows retry", async () => {
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	desktop.save.mockRejectedValueOnce(new Error("sensitive"));
	await updater.apply(tag, "draft");
	expect(updater.state).toEqual({ phase: "failed", tag, reason: "drafts" });
	expect(managed.stage).not.toHaveBeenCalled();
	expect(desktop.exit).not.toHaveBeenCalled();
	await updater.apply(tag, "draft");
	expect(desktop.exit).toHaveBeenCalledOnce();
});

it("exposes a safe login retry after private access fails", async () => {
	vi.mocked(releases.resolveRelease).mockRejectedValueOnce(new LoginRequired("credential"));
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	expect(updater.status.error).toBe("login");
	expect(JSON.stringify(desktop.report.mock.calls)).not.toContain("credential");
	expect(updater.state.phase).toBe("idle");
	await updater.checkNow();
	expect(updater.state).toEqual({ phase: "available", tag });
});

it("offers Retry after launch rollback without automatically installing", async () => {
	vi.mocked(activation.acknowledge).mockResolvedValue(true);
	expect(await updater.ready()).toEqual({ phase: "failed", reason: "launch" });
	await updater.apply();
	expect(updater.state).toEqual({ phase: "available", tag });
	expect(activation.activate).not.toHaveBeenCalled();
});

it("requires a fresh acceptance after Later, a login failure and a discovery retry", async () => {
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	updater.later();
	vi.mocked(releases.resolveRelease).mockRejectedValueOnce(new LoginRequired());
	await vi.advanceTimersByTimeAsync(30 * 60_000);
	expect(updater.status.error).toBe("login");
	expect(JSON.stringify(desktop.report.mock.calls)).not.toContain("credential");
	expect(updater.state.phase).toBe("idle");
	await updater.checkNow();
	expect(managed.stage).not.toHaveBeenCalled();
	expect(desktop.exit).not.toHaveBeenCalled();
	expect(updater.state).toEqual({ phase: "available", tag });
	await updater.apply("v1.9.1");
	await updater.apply();
	expect(desktop.save).not.toHaveBeenCalled();
	await updater.apply(tag, "saved queue");
	expect(desktop.save).toHaveBeenCalledExactlyOnceWith("saved queue");
	expect(managed.stage).toHaveBeenCalledOnce();
});

it("reports progress and exact deadlines, shares forced checks and never interprets discovery as consent", async () => {
	const source = vi.mocked(releases.resolveRelease);
	source.mockResolvedValueOnce(undefined);
	const start = Date.now();
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	expect(updater.status).toMatchObject({ installedTag: "v1.2.3", checkedAt: start, nextCheckAt: start + 1_800_000 });
	await vi.advanceTimersByTimeAsync(1_799_999);
	expect(source).toHaveBeenCalledOnce();
	await vi.advanceTimersByTimeAsync(1);
	expect(source).toHaveBeenCalledTimes(2);
	const last = Date.now();
	await vi.advanceTimersByTimeAsync(100);
	const lookup = Promise.withResolvers<releases.Release>();
	source.mockReturnValueOnce(lookup.promise);
	const checks = Promise.all([updater.checkNow(), updater.checkNow()]);
	await vi.advanceTimersByTimeAsync(0);
	expect(source).toHaveBeenCalledTimes(3);
	expect(updater.status.checking).toBe(true);
	await updater.apply(tag);
	desktop.online.mockReturnValueOnce(false);
	lookup.reject(new Error("private network diagnostics"));
	await checks;
	expect(updater.status).toMatchObject({ error: "offline", checking: false, checkedAt: last, nextCheckAt: Date.now() + 60_000 });
	source.mockRejectedValueOnce(new releases.GitHubAccessError("private access diagnostics"));
	await updater.checkNow();
	expect(updater.status).toMatchObject({ error: "github", checkedAt: last, nextCheckAt: Date.now() + 120_000 });
	expect(JSON.stringify(desktop.report.mock.calls)).not.toContain("private");
	await vi.advanceTimersByTimeAsync(100);
	await updater.checkNow();
	expect(updater.status.error).toBeUndefined();
	expect(updater.status).toMatchObject({ checkedAt: Date.now(), nextCheckAt: Date.now() + 1_800_000, offeredTag: tag });
	await vi.advanceTimersByTimeAsync(120_000);
	expect(source).toHaveBeenCalledTimes(5);
	expect(managed.stage).not.toHaveBeenCalled();
	expect(desktop.exit).not.toHaveBeenCalled();
});

it.each(["success", "failure"] as const)("shares a pending scheduled lookup after Later and reports %s", async result => {
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	const lastSuccess = updater.status.checkedAt;
	const lookup = Promise.withResolvers<releases.Release>();
	vi.mocked(releases.resolveRelease).mockReturnValueOnce(lookup.promise);
	await vi.advanceTimersByTimeAsync(30 * 60_000);
	expect(updater.state).toEqual({ phase: "available", tag });
	updater.later();
	expect(updater.state.phase).toBe("idle");
	expect.soft(updater.status.checking).toBe(true);
	expect.soft(updater.status.nextCheckAt).toBeUndefined();
	const manual = updater.checkNow();
	await vi.advanceTimersByTimeAsync(0);
	if (result === "success") lookup.resolve(candidate);
	else lookup.reject(new LoginRequired());
	await manual;
	expect(releases.resolveRelease).toHaveBeenCalledTimes(2);
	expect(updater.status.checking).toBe(false);
	if (result === "success") {
		expect(updater.state).toEqual({ phase: "available", tag });
		expect(updater.status.checkedAt).toBe(Date.now());
	} else {
		expect(updater.status).toMatchObject({ error: "login", checkedAt: lastSuccess, nextCheckAt: Date.now() + 60_000 });
		expect(updater.state.phase).toBe("idle");
	}
	expect(managed.stage).not.toHaveBeenCalled();
});

it("keeps discovery disabled after startup verification fails and is dismissed", async () => {
	vi.mocked(activation.acknowledge).mockRejectedValueOnce(new Error("private diagnostic"));
	expect(await updater.ready()).toEqual({ phase: "failed", reason: "install" });
	expect(updater.status.mode).toBe("invalid");
	updater.later();
	expect(updater.state.phase).toBe("idle");
	await updater.checkNow();
	await vi.advanceTimersByTimeAsync(30 * 60_000);
	expect(activation.acknowledge).toHaveBeenCalledOnce();
	expect(releases.resolveRelease).not.toHaveBeenCalled();
	expect(managed.stage).not.toHaveBeenCalled();
});
