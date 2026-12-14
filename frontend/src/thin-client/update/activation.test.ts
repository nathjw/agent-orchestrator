// @vitest-environment node
import { EventEmitter } from "node:events";
import type { ChildProcess } from "node:child_process";
import { writeFileSync } from "node:fs";
import { link, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { acknowledge, activate, monitor } from "./activation";
import * as managed from "./install";
import * as native from "./native";

const id = "a".repeat(36);
const original = "v1.9.0\nv1.8.0\n";
const tag = "v1.10.0";
const next = tag + "\nv1.9.0\n";
let root: string;
let lock: string;
let install: managed.Installation;
let destination: string;
const child = () => Object.assign(new EventEmitter(), { unref: vi.fn() }) as unknown as ChildProcess;

beforeEach(async () => {
	root = await mkdtemp(join(tmpdir(), "client-activation-"));
	lock = join(root, ".activate");
	destination = join(root, "releases", tag);
	await mkdir(join(root, "releases"));
	await writeFile(join(root, "versions"), original);
	install = { root, current: "v1.9.0", access: "gh", versions: original, target: "client-linux-x64" };
	vi.spyOn(managed, "installation").mockResolvedValue(install);
	vi.spyOn(native, "launch").mockImplementation(child);
	vi.spyOn(native, "startMonitor").mockImplementation(child);
	vi.spyOn(process, "kill").mockImplementation(() => { throw Object.assign(new Error(), { code: "ESRCH" }); });
});
afterEach(async () => {
	vi.restoreAllMocks();
	vi.unstubAllEnvs();
	await rm(root, { recursive: true, force: true });
});

async function publishJournal() {
	const work = managed.workDirectory(root, id);
	await mkdir(work);
	await writeFile(join(work, "update.json"), JSON.stringify({ id, original, tag, parent: 123 }));
	await link(join(work, "update.json"), lock);
}

async function interrupted() {
	await publishJournal();
	await mkdir(destination);
	await writeFile(join(destination, ".update-" + id), "");
}

it("recovers the pre-switch journal, leaving previous versions intact and the tag retryable", async () => {
	await interrupted();
	expect(await acknowledge(install)).toBe(true);
	expect(await managed.exists(destination)).toBe(false);
	expect(await managed.exists(lock)).toBe(false);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
});

it("commits a switched, working renderer after an interrupted monitor", async () => {
	await interrupted();
	await writeFile(join(root, "versions"), next);
	expect(await acknowledge({ ...install, versions: next, current: tag })).toBe(false);
	expect(await managed.exists(lock)).toBe(false);
	expect(await managed.exists(destination)).toBe(true);
});

it("refuses concurrent installers and activation after the original selection changed", async () => {
	await mkdir(lock);
	await expect(activate(install, tag, root)).rejects.toThrow();
	expect(await managed.exists(lock)).toBe(true);
	await rm(lock, { recursive: true });
	vi.mocked(managed.installation).mockResolvedValue({ ...install, versions: next });
	await expect(activate(install, tag, root)).rejects.toThrow();
	expect(native.startMonitor).not.toHaveBeenCalled();
});

it("keeps the running version if a monitor cannot be started", async () => {
	const folder = join(root, "stage");
	await mkdir(folder);
	vi.mocked(native.startMonitor).mockImplementation(() => {
		const proc = child();
		queueMicrotask(() => proc.emit("error", new Error()));
		return proc;
	});
	await expect(activate(install, tag, folder)).rejects.toThrow();
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
	expect(await managed.exists(destination)).toBe(false);
});

it.each([false, true])("waits for renderer readiness and relaunches the previous version on failure (ready %s)", async ready => {
	await interrupted();
	vi.mocked(process.kill).mockReturnValueOnce(true);
	let acknowledged: Promise<boolean> | undefined;
	vi.mocked(native.launch).mockImplementationOnce(() => {
		const proc = child();
		if (ready) {
			vi.stubEnv("AO_CLIENT_ATTEMPT", id);
			acknowledged = acknowledge({ ...install, current: tag, versions: next });
		} else queueMicrotask(() => proc.emit("exit", 1));
		return proc;
	});
	await monitor(install, id);
	if (ready) expect(await acknowledged).toBe(false);
	expect(native.launch).toHaveBeenNthCalledWith(1, root, { tag, id });
	expect(native.launch).toHaveBeenCalledTimes(ready ? 1 : 2);
	if (!ready) expect(native.launch).toHaveBeenLastCalledWith(root);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(ready ? next : original);
	expect(await managed.exists(destination)).toBe(ready);
	expect(await managed.exists(lock)).toBe(false);
});

it("keeps the shortcut on the known good release throughout an unconfirmed trial", async () => {
	await interrupted();
	vi.mocked(process.kill).mockReturnValueOnce(true);
	let during: string | undefined;
	vi.mocked(native.launch).mockImplementationOnce(() => {
		const proc = child();
		void readFile(join(root, "versions"), "utf8").then(value => {
			during = value;
			proc.emit("exit", 1);
		});
		return proc;
	});
	await monitor(install, id);
	expect(during).toBe(original);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
	expect(await managed.exists(lock)).toBe(false);
});

it("awaits the trial desktop's exit after a timeout before launching the previous version", async () => {
	await interrupted();
	vi.mocked(process.kill).mockReturnValueOnce(true);
	const trial = child();
	let exited = false;
	trial.kill = vi.fn(() => {
		setTimeout(() => {
			exited = true;
			trial.emit("exit", null, "SIGKILL");
		}, 100);
		return true;
	});
	let exitedAtRelaunch = false;
	vi.mocked(native.launch).mockReturnValueOnce(trial).mockImplementationOnce(() => {
		exitedAtRelaunch = exited;
		return child();
	});
	const clock = vi.spyOn(Date, "now");
	clock.mockReturnValueOnce(0).mockReturnValue(65_000);
	await monitor(install, id);
	expect(exitedAtRelaunch).toBe(true);
	expect(trial.kill).toHaveBeenCalledWith("SIGKILL");
});

it("recovers via the stable shortcut when the monitor disappears and the candidate exits before mount", async () => {
	await interrupted();
	await writeFile(join(managed.workDirectory(root, id), "monitor"), "456");
	// Power was lost with the trial staged and no renderer acknowledgement.
	// On the next launch only the old desktop gets a chance to run.
	const active = managed.parseVersions(await readFile(join(root, "versions"), "utf8"));
	expect(active).toBe(install.current);
	expect(await acknowledge(install)).toBe(true);
	expect(native.launch).not.toHaveBeenCalled();
	expect(await managed.exists(lock)).toBe(false);
	expect(await managed.exists(destination)).toBe(false);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
});

it("leaves interrupted private writes unpublished and acquires a complete journal before rechecking", async () => {
	const partial = join(root, ".activate-" + id);
	await mkdir(partial);
	await writeFile(join(partial, "update.json"), '{"id":');
	expect(await acknowledge(install)).toBe(false);
	expect(await managed.exists(lock)).toBe(false);

	const folder = join(root, "stage");
	await mkdir(folder);
	vi.mocked(managed.installation).mockImplementationOnce(async () => {
		expect(await managed.readTransaction(root)).toMatchObject({ original, tag, parent: process.pid });
		await expect(mkdir(lock)).rejects.toMatchObject({ code: "EEXIST" });
		return install;
	});
	vi.mocked(native.startMonitor).mockImplementationOnce((base, attempt) => {
		writeFileSync(join(base, ".activate-" + attempt, "monitor"), "123");
		return child();
	});
	await activate(install, tag, folder);
	expect(native.startMonitor).toHaveBeenCalledOnce();
	expect(await acknowledge(install)).toBe(true);
	expect(await managed.exists(lock)).toBe(false);
	expect(await readFile(join(partial, "update.json"), "utf8")).toBe('{"id":');
});

it("recovers an interruption immediately after publication without consuming a manual lock", async () => {
	await publishJournal();
	expect(await acknowledge(install)).toBe(true);
	expect(await managed.exists(managed.workDirectory(root, id))).toBe(false);
	await mkdir(lock);
	expect(await acknowledge(install)).toBe(false);
	await expect(activate(install, tag, root)).rejects.toThrow();
	expect(await managed.exists(lock)).toBe(true);
	expect(managed.installation).not.toHaveBeenCalled();
});

it("releases a journal interrupted during revalidation without reverting a newer manual install", async () => {
	const versions = "v2.0.0\nv1.9.0\n";
	await writeFile(join(root, "versions"), versions);
	await mkdir(destination);
	await publishJournal();
	expect(await acknowledge({ ...install, versions, current: "v2.0.0" })).toBe(true);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(versions);
	expect(await managed.exists(destination)).toBe(true);
	expect(await managed.exists(lock)).toBe(false);
});
