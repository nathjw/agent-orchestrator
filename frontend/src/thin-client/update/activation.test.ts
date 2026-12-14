// @vitest-environment node
import { EventEmitter } from "node:events";
import type { ChildProcess } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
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

async function interrupted() {
	await mkdir(lock);
	await writeFile(join(lock, "update.json"), JSON.stringify({ id, original, tag, parent: 123 }));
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
	vi.mocked(native.launch).mockImplementationOnce(() => {
		const proc = child();
		if (ready) {
			vi.stubEnv("AO_CLIENT_ATTEMPT", id);
			void acknowledge({ ...install, current: tag, versions: next });
		} else queueMicrotask(() => proc.emit("exit", 1));
		return proc;
	});
	await monitor(install, id);
	expect(native.launch).toHaveBeenNthCalledWith(1, root, id);
	expect(native.launch).toHaveBeenCalledTimes(ready ? 1 : 2);
	if (!ready) expect(native.launch).toHaveBeenLastCalledWith(root, "retry");
	expect(await readFile(join(root, "versions"), "utf8")).toBe(ready ? next : original);
	expect(await managed.exists(destination)).toBe(ready);
	expect(await managed.exists(lock)).toBe(false);
});
