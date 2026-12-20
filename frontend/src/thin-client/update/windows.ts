import { shell, type BrowserWindow } from "electron";
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";
import type { Installation } from "./install";
import { windowsPrograms } from "./native";

export const windowsAppId = "io.nathanw.AgentOrchestrator";

// Publish the GUI launcher only after the trial has become the active version.
export function configureWindowsLaunch(window: BrowserWindow, { root, current }: Installation) {
	const launcher = join(root, "launch.exe");
	const source = join(root, "releases", current, "scripts/launch.exe");
	try {
		const bytes = readFileSync(source);
		if (!existsSync(launcher) || !bytes.equals(readFileSync(launcher))) {
			const temp = join(root, ".launch-" + randomUUID());
			try {
				writeFileSync(temp, bytes, { flag: "wx" });
				renameSync(temp, launcher);
			} finally {
				rmSync(temp, { force: true });
			}
		}
	} catch {
		// A locked launcher must not keep the desktop from opening.
		if (!existsSync(launcher)) return;
	}

	window.setAppDetails({
		appId: windowsAppId, appIconPath: launcher, appIconIndex: 0,
		relaunchCommand: `"${launcher}"`, relaunchDisplayName: "Agent Orchestrator",
	});

	// Query the verified package helper, even if the root launcher was locked.
	// A missing or slow Programs folder must not delay showing the window.
	void windowsPrograms(source).then(programs => {
		if (programs) configureShortcut(programs, root, launcher);
	}).catch(() => {});
}

function configureShortcut(programs: string, root: string, launcher: string) {
	const link = join(programs, "Agent Orchestrator.lnk");
	if (!existsSync(link)) return;
	try {
		const details = shell.readShortcutLink(link);
		if (details.args || relative(launcher, details.target) !== "" || details.appUserModelId === windowsAppId) return;
		shell.writeShortcutLink(link, "update", {
			target: launcher, cwd: root, icon: launcher, iconIndex: 0, appUserModelId: windowsAppId,
		});
	} catch {
		// An unreadable Start shortcut doesn't prevent pinning the window.
	}
}
