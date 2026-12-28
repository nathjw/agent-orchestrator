import { randomUUID } from "node:crypto";
import { lstatSync, readFileSync, renameSync } from "node:fs";
import { lstat, readFile, readdir, realpath, unlink, utimes, writeFile } from "node:fs/promises";
import { dirname, isAbsolute, join, relative, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { acquireActivation, exists, installedExecutable, releaseActivation, type Installation } from "./install";
import { check, validTag } from "./releases";

// Compare exact installer templates. Do not adopt a shortcut just because
// it has the expected filename or bundle identifier.
function desktop(root: string, icon: string, wmClass = "ao-managed-client") {
	const command = join(root, "launch").replaceAll("%", "%%").replace(/[\\"$`]/g, "\\$&").replaceAll("\\", "\\\\");
	return `[Desktop Entry]
Type=Application
Name=Agent Orchestrator
Exec="${command}"
Icon=${icon}
StartupWMClass=${wmClass}
Categories=Development;
`;
}

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>launch</string>
	<key>CFBundleIconFile</key>
	<string>electron.icns</string>
	<key>CFBundleIconName</key>
	<string>AppIcon</string>
	<key>CFBundleIdentifier</key>
	<string>io.nathanw.orchestrator.launcher</string>
	<key>CFBundleName</key>
	<string>Agent Orchestrator</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.developer-tools</string>
</dict>
</plist>
`;

async function regular(file: string) {
	const stat = await lstat(file);
	check(stat.isFile() && stat.nlink === 1 && stat.size > 0);
	return readFile(file);
}

async function plainDirectory(path: string, home: string) {
	const base = relative(home, path).startsWith("..") ? "/" : home;
	check(await realpath(path) === resolve(await realpath(base), relative(base, path)));
}

type Change = { file: string; bytes: Buffer; original?: Buffer };

async function changes({ root, current, target }: Installation) {
	const home = dirname(dirname(root));
	await plainDirectory(root, home);
	const linux = target === "client-linux-x64";
	const data = process.env.XDG_DATA_HOME || join(home, ".local/share");
	const shortcut = linux ? join(data, "applications/ao-managed-client.desktop")
		: join(home, "Applications/Agent Orchestrator.app");
	const destination = linux ? root : join(shortcut, "Contents/Resources");
	const releases = join(root, "releases");
	const resources = (tag: string) => join(releases, tag, "frontend/out", linux ? "ao-remote-linux-x64/resources" :
		`ao-remote-darwin-${target.slice(13)}/ao-remote.app/Contents/Resources`);
	const source = resources(current);
	await plainDirectory(source, home);
	let entry: Change | undefined;
	if (linux) {
		check(isAbsolute(data));
		await plainDirectory(dirname(shortcut), home);
		const original = await regular(shortcut);
		// GNOME caches the texture by URI. Only the icon path is versioned.
		const template = (tag: string, wmClass?: string) => desktop(root, join(resources(tag), "icon.png"), wmClass);
		const bytes = Buffer.from(template(current));
		const text = original.toString();
		check(bytes.equals(original) || text === desktop(root, join(root, "icon.png"), "orchestrator") ||
			(await readdir(releases)).some(tag => validTag(tag) &&
				(text === template(tag) || text === template(tag, "orchestrator"))));
		entry = { file: shortcut, bytes, original };
	} else {
		await plainDirectory(destination, home);
		const bin = join(shortcut, "Contents/MacOS");
		await plainDirectory(bin, home);
		const path = join(root, "launch");
		const quoted = /^[\w@%+=:,./-]+$/.test(path) ? path : "'" + path.replaceAll("'", "'\"'\"'") + "'";
		check((await regular(join(bin, "launch"))).toString() === `#!/bin/bash\nexec ${quoted} "$@"\n`);
		check((await regular(join(shortcut, "Contents/Info.plist"))).toString() === plist);
	}

	const pending: Change[] = [];
	for (const name of linux ? ["icon.png"] : ["electron.icns", "Assets.car"]) {
		const bytes = await regular(join(source, name));
		const file = join(destination, name);
		const original = linux && !await exists(file) ? undefined : await regular(file);
		if (!original?.equals(bytes)) pending.push({ file, bytes, original });
	}
	// An interrupted replacement may leave the ICNS and catalog on two
	// different releases. Establish ownership of each before writing either.
	const unmatched = new Set(pending.filter(change => change.original));
	if (unmatched.size) {
		for (const tag of await readdir(releases)) {
			if (tag === current || !validTag(tag)) continue;
			try {
				await plainDirectory(resources(tag), home);
				await installedExecutable(root, target, tag);
				for (const change of unmatched) {
					const old = join(resources(tag), relative(destination, change.file));
					if (change.original?.equals(await regular(old))) unmatched.delete(change);
				}
				if (!unmatched.size) break;
			} catch {
				// Unusable releases cannot establish ownership.
			}
		}
		check(!unmatched.size);
	}
	if (entry && (pending.length || !entry.original?.equals(entry.bytes))) pending.push(entry);
	return { shortcut, pending };
}

// Run in the newly confirmed app, including when its monitor predates this
// repair. Stage beside each destination (XDG may be a different filesystem).
export async function refreshLauncher(install: Installation) {
	const { root, versions, target } = install;
	if (target !== "client-linux-x64" && !target.startsWith("client-macos-")) return;
	const lock = join(root, ".activate");
	const staged = new Map<string, Change>();
	try {
		// An old monitor can still be retiring the acknowledged journal.
		// Wait only for our own trial. Never interfere with an installer.
		if (await exists(lock)) {
			const attempt = process.env.AO_CLIENT_ATTEMPT;
			if (!attempt || attempt === "retry") return;
			for (let i = 0; i < 20 && await exists(lock); i++) await delay(50);
		}
		const { shortcut, pending } = await changes(install);
		if (!pending.length) return;
		for (const change of pending) {
			const tmp = join(dirname(change.file), ".ao-icon-" + randomUUID());
			await writeFile(tmp, change.bytes, { flag: "wx", mode: change.original ? (await lstat(change.file)).mode : 0o644 });
			staged.set(tmp, change);
		}
		// Hold the installer's mutex only for final checks and publication.
		const id = randomUUID();
		await acquireActivation(root, { id, parent: process.pid, kind: "launcher" });
		try {
			check(readFileSync(join(root, "versions"), "utf8") === versions);
			for (const { file, original } of staged.values()) {
				const stat = lstatSync(file, { throwIfNoEntry: false });
				check(original ? stat?.isFile() && stat.nlink === 1 && original.equals(readFileSync(file)) : !stat);
			}
			for (const [tmp, change] of staged) renameSync(tmp, change.file);
		} finally {
			await releaseActivation(root, id);
		}
		if (target.startsWith("client-macos-")) await utimes(shortcut, new Date(), new Date());
	} catch {
		// An unavailable or customized launcher must never fail a handoff.
	} finally {
		for (const file of staged.keys()) await unlink(file).catch(() => {});
	}
}
