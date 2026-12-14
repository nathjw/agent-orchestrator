import { randomUUID } from "node:crypto";
import { mkdir, readFile, rename, rm, rmdir, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { exists, installation, parseVersions, removeTree, type Installation } from "./install";
import { launch, startMonitor } from "./native";
import { check, compareStable } from "./releases";

type Transaction = { id: string; parent: number; original: string; tag: string };

function alive(pid: number) {
	try {
		process.kill(pid, 0);
		return true;
	} catch (error) {
		return (error as NodeJS.ErrnoException).code !== "ESRCH";
	}
}

async function move(from: string, to: string) {
	// A Windows scanner or a concurrent launcher can briefly hold a handle.
	for (let attempt = 0; ; attempt++) {
		try {
			await rename(from, to);
			return;
		} catch (error) {
			if (attempt >= 20 || !["EACCES", "EPERM", "EBUSY"].includes((error as NodeJS.ErrnoException).code ?? "")) throw error;
			await delay(150);
		}
	}
}

async function readTransaction(lock: string): Promise<Transaction> {
	const tx = JSON.parse(await readFile(join(lock, "update.json"), "utf8"));
	check(typeof tx.id === "string" && /^[a-f0-9-]{36}$/.test(tx.id) && Number.isSafeInteger(tx.parent) && tx.parent > 0);
	check(compareStable(tx.tag, parseVersions(tx.original)) > 0);
	return tx;
}

function switched(tx: Transaction) {
	return tx.tag + "\n" + parseVersions(tx.original) + "\n";
}

async function pointer(root: string, versions: string) {
	const temp = join(root, ".activate", randomUUID());
	await writeFile(temp, versions, { flag: "wx", flush: true });
	await move(temp, join(root, "versions"));
}

async function finish(root: string, tx: Transaction, success: boolean) {
	const lock = join(root, ".activate");
	check((await readTransaction(lock)).id === tx.id);
	const versions = await readFile(join(root, "versions"), "utf8");
	check(versions === switched(tx) || (!success && versions === tx.original));
	if (!success) {
		if (versions !== tx.original) await pointer(root, tx.original);
		// Move only our own failed package, never an installed/unrelated tag.
		const failed = join(root, "releases", tx.tag);
		if (await exists(join(failed, ".update-" + tx.id))) await move(failed, join(lock, "failed"));
	}
	const retired = join(root, ".finished-" + tx.id);
	await move(lock, retired);
	await removeTree(retired);
}

async function waitFor(file: string, alive: () => boolean, timeout: number) {
	const deadline = Date.now() + timeout;
	while (!await exists(file)) {
		if (!alive() || Date.now() >= deadline) return false;
		await delay(100);
	}
	return true;
}

// The old binary supervises the switch using a separate Electron profile.
// It must acknowledge the handoff before we close the working desktop.
export async function activate(install: Installation, tag: string, folder: string) {
	const { root, current, versions: original } = install;
	check(compareStable(tag, current) > 0);
	const tx = { id: randomUUID(), parent: process.pid, original, tag };
	const lock = join(root, ".activate");
	const destination = join(root, "releases", tag);
	await mkdir(lock);
	try {
		const latest = await installation(current.slice(1));
		check(latest.versions === original && latest.access === install.access && !await exists(destination));
		await writeFile(join(lock, "update.json"), JSON.stringify(tx), { flag: "wx", flush: true });
	} catch (error) {
		await rm(join(lock, "update.json"), { force: true });
		await rmdir(lock);
		throw error;
	}
	try {
		await writeFile(join(folder, ".update-" + tx.id), "", { flag: "wx" });
		await move(folder, destination);
		const child = startMonitor(root, tx.id);
		let running = true;
		child.once("error", () => { running = false; });
		child.once("exit", () => { running = false; });
		child.unref();
		check(await waitFor(join(lock, "monitor"), () => running, 20_000) && running);
	} catch (error) {
		await finish(root, tx, false);
		throw error;
	}
}

async function runTrial(root: string, lock: string, tx: Transaction) {
	// The shortcut must remain bootable even if the monitor or machine
	// dies. Only commit versions after a successful renderer handoff.
	const child = launch(root, { tag: tx.tag, id: tx.id });
	let ready = false;
	let running = true;
	const exited = new Promise<void>(resolve => {
		const done = () => { running = false; resolve(); };
		child.once("exit", done);
		// An error on an already spawned process (e.g. a failed kill)
		// is not proof that it released its profile.
		child.on("error", () => { if (!child.pid) done(); });
	});
	try {
		if (await waitFor(join(lock, "ready"), () => running, 60_000) && running) {
			check(await readFile(join(lock, "ready"), "utf8") === tx.id);
			check(await readFile(join(root, "versions"), "utf8") === tx.original);
			check(running);
			await pointer(root, switched(tx));
			ready = true;
			child.unref();
		}
	} finally {
		if (!ready && running) {
			child.kill("SIGKILL");
			await exited;
		}
	}
	return ready;
}

export async function monitor(install: Installation, id: string) {
	const { root } = install;
	const lock = join(root, ".activate");
	const tx = await readTransaction(lock);
	check(tx.id === id && tx.original === install.versions && alive(tx.parent));
	await writeFile(join(lock, "monitor"), String(process.pid), { flag: "wx" });
	// Wait for all profile and single-instance handles to be released.
	for (let i = 0; alive(tx.parent); i++) {
		if (i === 300 || !await exists(lock)) return;
		await delay(100);
	}
	let ready = false;
	try {
		check((await readTransaction(lock)).id === id && await readFile(join(root, "versions"), "utf8") === tx.original);
		ready = await runTrial(root, lock, tx);
	} finally {
		// Windows can keep files locked even after the launcher exits. Once
		// the pointer is restored, cleanup must not prevent recovery.
		try {
			await finish(root, tx, ready);
		} finally {
			if (!ready && await readFile(join(root, "versions"), "utf8") === tx.original) {
				const previous = launch(root);
				previous.on("error", () => {});
				previous.unref();
			}
		}
	}
}

// Called after mounting the trusted UI. An interrupted monitor can leave its
// journal either side of the atomic pointer change. Never break installer locks.
export async function acknowledge(install: Installation) {
	const { root, versions } = install;
	const lock = join(root, ".activate");
	if (!await exists(join(lock, "update.json"))) return process.env.AO_CLIENT_ATTEMPT === "retry";
	const tx = await readTransaction(lock);
	const file = join(lock, "monitor");
	const pid = await exists(file) ? Number(await readFile(file, "utf8")) : undefined;
	if (versions === switched(tx) && process.env.AO_CLIENT_ATTEMPT === tx.id) {
		const pending = join(lock, "ready-" + tx.id);
		await writeFile(pending, tx.id, { flag: "wx" });
		await move(pending, join(lock, "ready"));
		// Keep the window hidden and the protected snapshot intact until
		// the monitor has made this release the stable launch target.
		const deadline = Date.now() + 10_000;
		while (await readFile(join(root, "versions"), "utf8") !== versions) {
			check(Date.now() < deadline);
			await delay(100);
		}
		return false;
	}
	check(!alive(tx.parent) && !(pid && alive(pid)));
	const success = versions === switched(tx);
	await finish(root, tx, success);
	return !success;
}
