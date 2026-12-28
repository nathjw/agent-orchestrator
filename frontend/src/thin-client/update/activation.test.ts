// @vitest-environment node
import { execFileSync } from "node:child_process";
import { EventEmitter } from "node:events";
import type { ChildProcess } from "node:child_process";
import { writeFileSync } from "node:fs";
import { link, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { acknowledge, activate, monitor } from "./activation";
import * as launcher from "./launcher";
import * as managed from "./install";
import * as native from "./native";

const id = "a".repeat(36);
const original = "v1.9.0\nv1.8.0\n";
const tag = "v1.10.0";
const next = tag + "\nv1.9.0\n";
let home: string;
let root: string;
let lock: string;
let install: managed.Installation;
let destination: string;
const child = () => Object.assign(new EventEmitter(), { unref: vi.fn() }) as unknown as ChildProcess;

beforeEach(async () => {
	home = await mkdtemp(join(tmpdir(), "client activation '"));
	root = join(home, ".ao/client");
	vi.stubEnv("XDG_DATA_HOME", join(home, "custom data"));
	lock = join(root, ".activate");
	destination = join(root, "releases", tag);
	await mkdir(join(root, "releases"), { recursive: true });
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
	await rm(home, { recursive: true, force: true });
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
	const refresh = vi.spyOn(launcher, "refreshLauncher");
	expect(await acknowledge(install)).toBe(true);
	expect(refresh).not.toHaveBeenCalled();
	expect(await managed.exists(destination)).toBe(false);
	expect(await managed.exists(lock)).toBe(false);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
});

it("commits a switched, working renderer after an interrupted monitor", async () => {
	await interrupted();
	const refresh = vi.spyOn(launcher, "refreshLauncher").mockResolvedValue();
	await writeFile(join(root, "versions"), next);
	expect(await acknowledge({ ...install, versions: next, current: tag })).toBe(false);
	expect(refresh).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ current: tag, versions: next }));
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
	const refresh = vi.spyOn(launcher, "refreshLauncher").mockImplementation(async () => {
		expect(await readFile(join(root, "versions"), "utf8")).toBe(next);
	});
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
	expect(refresh).toHaveBeenCalledTimes(ready ? 1 : 0);
	if (ready) await refresh.mock.results[0].value;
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

// Use the real installer templates so the app and the offline installer
// cannot silently disagree on ownership, quoting or bundle metadata.
async function shortcutFixture(mac = false, earlier: string[] = []) {
	const target = mac ? "client-macos-arm64" : "client-linux-x64";
	const app = mac ? "frontend/out/ao-remote-darwin-arm64/ao-remote.app/Contents" : "frontend/out/ao-remote-linux-x64";
	const names = mac ? ["electron.icns", "Assets.car"] : ["icon.png"];
	for (const version of [...earlier, install.current, tag]) {
		const folder = join(root, "releases", version);
		const assets = join(folder, app, mac ? "Resources" : "resources");
		await mkdir(assets, { recursive: true });
		for (const name of names) await writeFile(join(assets, name), version + name);
		await writeFile(join(assets, "app.asar"), "app");
		await mkdir(join(folder, "scripts"));
		if (mac) await mkdir(join(folder, app, "MacOS"));
		for (const file of ["run-thin-client.sh", "scripts/prepare-thin-sandbox.sh", join(app, mac ? "MacOS/ao-remote" : "ao-remote")]) {
			await writeFile(join(folder, file), "fixture", { mode: 0o755 });
		}
		const build = { formatVersion: 1, tag: version, version: version.slice(1), target, profile: "remote-only", sourceCommit: "a".repeat(40) };
		await writeFile(join(folder, "BUILD_INFO.json"), JSON.stringify(build));
		await writeFile(join(folder, "ao-client.json"), JSON.stringify({
			...build, component: "client", channel: "stable", publisher: "nathjw/agent-orchestrator", targets: [{ target }],
		}));
	}
	const installer = await readFile(join(__dirname, "../../../../install-client.sh"), "utf8");
	const script = installer.split("<<'PYTHON'\n")[1].split('if __name__ == "__main__"')[0];
	execFileSync("python3", ["-I", "-", target], { env: { ...process.env, HOME: home },
		input: script + `
target = sys.argv[1]
create_shortcut(shortcut_path(target), target, ROOT / "releases/v1.9.0")
` });
	const desktop = join(home, "custom data/applications/ao-managed-client.desktop");
	const assets = mac ? join(home, "Applications/Agent Orchestrator.app/Contents/Resources") : root;
	if (!mac) {
		await writeFile(join(root, "icon.png"), install.current + "icon.png");
		await writeFile(desktop, (await readFile(desktop, "utf8"))
			.replace(/^Icon=.*$/m, `Icon=${root}/icon.png`).replace("StartupWMClass=ao-managed-client", "StartupWMClass=orchestrator"));
	}
	return { active: { ...install, target, current: tag, versions: next }, desktop, assets, names };
}

it.skipIf(process.platform !== "linux")("repairs after an old monitor switches versions and retires its journal", async () => {
	const { active, desktop } = await shortcutFixture();
	await publishJournal();
	vi.stubEnv("AO_CLIENT_ATTEMPT", id);
	const refresh = vi.spyOn(launcher, "refreshLauncher");
	const mounted = acknowledge(active);
	await vi.waitFor(async () => expect(await managed.exists(join(managed.workDirectory(root, id), "ready"))).toBe(true));
	expect(refresh).not.toHaveBeenCalled();
	expect(await readFile(join(root, "icon.png"), "utf8")).toBe(install.current + "icon.png");
	await writeFile(join(root, "versions"), next);
	expect(await mounted).toBe(false);
	expect(await managed.exists(lock)).toBe(true);
	await rm(lock);
	await refresh.mock.results[0].value;
	const entry = await readFile(desktop, "utf8");
	expect(entry).toContain("StartupWMClass=ao-managed-client");
	expect(entry).toContain(`Exec="${root}/launch"`);
	expect(entry).toContain(`Icon=${destination}/frontend/out/ao-remote-linux-x64/resources/icon.png`);
	expect(await readFile(join(root, "icon.png"), "utf8")).toBe(tag + "icon.png");
});

it.skipIf(process.platform === "win32").each([false, true])("repairs only confirmed, installer-owned assets on ordinary startup (Mac %s)", async mac => {
	const { active, assets, names } = await shortcutFixture(mac);
	const file = join(assets, names[0]);
	await launcher.refreshLauncher(active);
	expect(await readFile(file, "utf8")).toBe(install.current + names[0]);
	await writeFile(join(root, "versions"), next);
	await mkdir(lock);
	await launcher.refreshLauncher(active);
	expect(await managed.exists(lock)).toBe(true);
	expect(await readFile(file, "utf8")).toBe(install.current + names[0]);
	await rm(lock, { recursive: true });
	await writeFile(file, "custom");
	await launcher.refreshLauncher(active);
	expect(await readFile(file, "utf8")).toBe("custom");
	await rm(file);
	const other = join(home, "other");
	await writeFile(other, install.current + names[0]);
	await symlink(other, file);
	await launcher.refreshLauncher(active);
	expect(await readFile(file, "utf8")).toBe(install.current + names[0]);
	await rm(file);
	await writeFile(file, install.current + names[0]);
	const refresh = vi.spyOn(launcher, "refreshLauncher");
	expect(await acknowledge(active)).toBe(false);
	await refresh.mock.results[0].value;
	for (const name of names) expect(await readFile(join(assets, name), "utf8")).toBe(tag + name);
});

it.skipIf(process.platform === "win32")("recovers a dead launcher refresh before the next update and preserves manual locks", async () => {
	const { active } = await shortcutFixture();
	await writeFile(join(root, "versions"), next);
	// Simulate process exit after publication but before releasing the mutex.
	vi.spyOn(managed, "releaseActivation").mockRejectedValueOnce(new Error("interrupted"));
	await launcher.refreshLauncher(active);
	const owner = await managed.readJournal(root);
	expect(owner).toMatchObject({ parent: process.pid, kind: "launcher" });
	const work = managed.workDirectory(root, owner!.id);
	vi.spyOn(launcher, "refreshLauncher").mockResolvedValue();
	vi.mocked(process.kill).mockReturnValueOnce(true);
	expect(await acknowledge(active)).toBe(false);
	expect(await managed.exists(lock)).toBe(true);
	expect(await acknowledge(active)).toBe(false);
	expect(await managed.exists(lock)).toBe(false);
	expect(await managed.exists(work)).toBe(false);
	expect(await readFile(join(root, "versions"), "utf8")).toBe(next);
	const folder = join(root, "stage");
	await mkdir(folder);
	vi.mocked(managed.installation).mockResolvedValue(active);
	vi.mocked(native.startMonitor).mockImplementationOnce((base, attempt) => {
		writeFileSync(join(managed.workDirectory(base, attempt), "monitor"), "123");
		return child();
	});
	await activate(active, "v1.11.0", folder);
	expect(await acknowledge(active)).toBe(true);
	await mkdir(lock);
	expect(await acknowledge(active)).toBe(false);
	expect(await managed.exists(lock)).toBe(true);
});

it.skipIf(process.platform === "win32")("repairs Mac resources left on different retained versions by an interrupted update", async () => {
	const { active, assets, names } = await shortcutFixture(true, ["v1.8.0"]);
	await writeFile(join(assets, "Assets.car"), "v1.8.0Assets.car");
	await writeFile(join(root, "versions"), next);
	await launcher.refreshLauncher(active);
	for (const name of names) expect(await readFile(join(assets, name), "utf8")).toBe(tag + name);
});
