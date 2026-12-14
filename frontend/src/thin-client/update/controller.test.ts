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
const desktop = { notify: vi.fn(), save: vi.fn(async () => {}), clear: vi.fn(async () => {}), exit: vi.fn() };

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

it("defers until the next interval, then serializes duplicate clicks through exit", async () => {
	await updater.ready();
	await vi.advanceTimersByTimeAsync(0);
	updater.later();
	await updater.apply();
	expect(updater.state.phase).toBe("idle");
	await vi.advanceTimersByTimeAsync(6 * 60 * 60_000);
	await Promise.all([updater.apply(tag, "draft"), updater.apply(tag, "duplicate")]);
	expect(desktop.save).toHaveBeenCalledExactlyOnceWith("draft");
	expect(managed.stage).toHaveBeenCalledOnce();
	expect(activation.activate).toHaveBeenCalledOnce();
	expect(desktop.exit).toHaveBeenCalledOnce();
	expect(desktop.notify.mock.calls.map(([state]) => state.phase)).toEqual([
		"available", "idle", "available", "saving", "downloading", "downloading", "verifying", "restarting",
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
	expect(updater.state).toEqual({ phase: "failed", reason: "login" });
	await updater.apply();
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
	await vi.advanceTimersByTimeAsync(6 * 60 * 60_000);
	expect(updater.state).toEqual({ phase: "failed", reason: "login" });
	await updater.apply();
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
