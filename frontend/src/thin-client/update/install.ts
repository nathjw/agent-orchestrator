import * as fs from "node:fs";
import { access, link, lstat, mkdir, readFile, realpath, unlink, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join, relative, resolve } from "node:path";
import { extract } from "./native";
import { check, compareStable, download, publisher, validTag, type Access, type Build, type Release } from "./releases";

// Electron's virtual filesystem treats .asar as a directory. Never descend
// into an application archive while validating or removing an extracted tree.
const disk: typeof fs = process.versions.electron ? require("original-fs") : fs;
export async function removeTree(path: string) {
	await disk.promises.rm(path, { recursive: true, force: true, maxRetries: 3 }).catch(() => {});
}

export type Installation = {
	root: string;
	target: string;
	access: Access;
	versions: string;
	current: string;
};

export async function exists(file: string) {
	try {
		await lstat(file);
		return true;
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
		return false;
	}
}

async function plain(file: string, directory = false) {
	const stat = await lstat(file);
	check(directory ? stat.isDirectory() : stat.isFile() && stat.size > 0);
}

function executable(target: string) {
	if (target === "client-windows-x64") return "frontend/out/ao-remote-win32-x64/ao-remote.exe";
	if (target === "client-linux-x64") return "frontend/out/ao-remote-linux-x64/ao-remote";
	check(["client-macos-x64", "client-macos-arm64"].includes(target));
	return `frontend/out/ao-remote-darwin-${target.slice(13)}/ao-remote.app/Contents/MacOS/ao-remote`;
}

async function verifyPackage(folder: string, target: string, tag: string, expected?: Build) {
	await plain(folder, true);
	check(!await exists(join(folder, ".git")));
	const exe = join(folder, executable(target));
	const win = target === "client-windows-x64";
	const runner = join(folder, win ? "run-thin-client.cmd" : "run-thin-client.sh");
	const info = join(folder, "BUILD_INFO.json");
	const base = await realpath(folder);
	const helper = join(folder, win ? "scripts/launch.exe" : "scripts/prepare-thin-sandbox.sh");
	for (const file of [info, exe, runner, helper]) {
		await plain(file);
		check(!relative(base, await realpath(file)).startsWith(".."));
	}
	if (!win) {
		await access(exe, 1);
		await access(runner, 1);
	}
	const asar = resolve(exe, target.startsWith("client-macos-") ? "../../Resources/app.asar" : "../resources/app.asar");
	const stat = await disk.promises.lstat(asar);
	check(stat.isFile() && stat.size > 0 && !relative(base, await disk.promises.realpath(asar)).startsWith(".."));
	const build = JSON.parse(await readFile(info, "utf8"));
	check(build.profile === "remote-only" && build.formatVersion === 1 && build.target === target &&
		build.tag === tag && build.version === tag.slice(1) && typeof build.sourceCommit === "string" &&
		/^[0-9a-f]{40}$/.test(build.sourceCommit));
	for (const [key, value] of Object.entries(expected ?? {})) check(build[key] === value);
	return { exe, build };
}

export function parseVersions(versions: string) {
	const lines = versions.split("\n");
	check(lines.pop() === "" && lines.length >= 1 && lines.length <= 2 && lines.every(validTag));
	return lines[0];
}

export type Transaction = { id: string; parent: number; original: string; tag: string };

export function workDirectory(root: string, id: string) {
	return join(root, ".activate-" + id);
}

type Refresh = { id: string; parent: number; kind: "launcher" };
type Journal = Transaction | Refresh;

function journalName(tx: Journal) {
	return "kind" in tx ? "launcher.json" : "update.json";
}

// Publish the flushed ownership record and acquire the mutex in a single
// no-replace operation. Directories are reserved for manual installers.
export async function acquireActivation(root: string, tx: Journal) {
	const work = workDirectory(root, tx.id);
	await mkdir(work);
	try {
		const journal = join(work, journalName(tx));
		await writeFile(journal, JSON.stringify(tx), { flag: "wx", flush: true });
		await link(journal, join(root, ".activate"));
		return work;
	} catch (error) {
		await removeTree(work);
		throw error;
	}
}

export async function releaseActivation(root: string, id: string) {
	await unlink(join(root, ".activate"));
	await removeTree(workDirectory(root, id));
}

export async function readJournal(root: string): Promise<Journal | undefined> {
	const lock = join(root, ".activate");
	const stat = await lstat(lock, { bigint: true }).catch(error => {
		if (error.code !== "ENOENT") throw error;
	});
	// Both manual installers own directories. Never recover those as updates.
	if (!stat?.isFile()) return;
	const tx = JSON.parse(await readFile(lock, "utf8"));
	check(typeof tx.id === "string" && /^[a-f0-9-]{36}$/.test(tx.id) && Number.isSafeInteger(tx.parent) && tx.parent > 0);
	if ("kind" in tx) check(tx.kind === "launcher");
	else check(compareStable(tx.tag, parseVersions(tx.original)) > 0);
	const work = workDirectory(root, tx.id);
	await plain(work, true);
	const journal = await lstat(join(work, journalName(tx)), { bigint: true });
	check(journal.isFile() && stat.dev === journal.dev && stat.ino === journal.ino);
	return tx;
}

export async function readTransaction(root: string): Promise<Transaction | undefined> {
	const tx = await readJournal(root);
	return tx && !("kind" in tx) ? tx : undefined;
}

export async function installation(version: string, execPath = process.execPath, home = homedir()): Promise<Installation> {
	const root = join(home, ".ao/client");
	check(process.env.AO_MANAGED_CLIENT_ROOT && resolve(process.env.AO_MANAGED_CLIENT_ROOT) === root);
	const os = process.platform === "win32" ? "windows" : process.platform === "darwin" ? "macos" : process.platform;
	const target = `client-${os}-${process.arch}`;
	await plain(root, true);
	check(!await exists(join(root, ".git")));
	await plain(join(root, "releases"), true);
	for (const file of ["install.json", "versions", process.platform === "win32" ? "launch.cmd" : "launch"]) {
		await plain(join(root, file));
	}
	const marker = JSON.parse(await readFile(join(root, "install.json"), "utf8"));
	check(marker.formatVersion === 1 && marker.managedBy === "ao-client" && marker.publisher === publisher &&
		marker.channel === "stable" && marker.target === target && ["gh", "public"].includes(marker.access));
	let versions = await readFile(join(root, "versions"), "utf8");
	const active = parseVersions(versions);
	const current = "v" + version;
	if (current !== active) {
		// Only the monitor's specific trial can run before the pointer is
		// committed. All subsequent operations use the confirmed pair.
		const id = process.env.AO_CLIENT_ATTEMPT;
		check(id && /^[a-f0-9-]{36}$/.test(id) && compareStable(current, active) > 0);
		const tx = await readTransaction(root);
		check(tx?.id === id && tx.original === versions && tx.tag === current);
		check(await exists(join(root, "releases", current, ".update-" + id)));
		versions = current + "\n" + active + "\n";
	}
	const exe = await installedExecutable(root, target, current);
	check(await realpath(exe) === await realpath(execPath));
	return { root, target, access: marker.access, versions, current };
}

export async function installedExecutable(root: string, target: string, current: string) {
	const folder = join(root, "releases", current);
	const { exe, build } = await verifyPackage(folder, target, current);
	const receipt = join(folder, "ao-client.json");
	await plain(receipt);
	const feed = JSON.parse(await readFile(receipt, "utf8"));
	check(feed.publisher === publisher && feed.component === "client" && feed.formatVersion === 1 &&
		feed.tag === current && feed.version === current.slice(1) && feed.sourceCommit === build.sourceCommit &&
		feed.channel === (current.includes("-") ? "prerelease" : "stable") &&
		Array.isArray(feed.targets) && feed.targets.some((entry: { target: string }) => entry.target === target));
	return exe;
}

export async function stage(install: Installation, release: Release, scratch: string, progress: (percent?: number) => void) {
	check(release.entry.target === install.target && compareStable(release.identity.tag, install.current) > 0);
	const { archive, stem, build } = await download(install.access, release, scratch, progress);
	progress();
	const directory = join(scratch, "extract");
	await mkdir(directory);
	await extract(archive, directory);
	const folder = join(directory, stem);
	await verifyPackage(folder, install.target, build.tag, build);
	await writeFile(join(folder, "ao-client.json"), release.feed, { flag: "wx" });
	return folder;
}
