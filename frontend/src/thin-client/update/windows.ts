import { app, shell, type BrowserWindow } from "electron";
import { randomUUID } from "node:crypto";
import { existsSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";
import type { Installation } from "./install";

export const windowsAppId = "io.nathanw.AgentOrchestrator";

// An in-app update from a batch-only installation never runs install-client.ps1.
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

	const programs = join(app.getPath("appData"), "Microsoft/Windows/Start Menu/Programs");
	for (const name of ["Agent Orchestrator.lnk", "Orchestrator.lnk"]) {
		const link = join(programs, name);
		if (!existsSync(link)) continue;
		try {
			const details = shell.readShortcutLink(link);
			const legacy = relative(join(root, "launch.cmd"), details.target) === "";
			const managed = relative(launcher, details.target) === "";
			if (details.args || (!legacy && !managed)) continue;
			if (managed && details.appUserModelId === windowsAppId) continue;
			shell.writeShortcutLink(link, "update", {
				target: launcher, cwd: root, icon: launcher, iconIndex: 0, appUserModelId: windowsAppId,
			});
		} catch {
			// An unreadable Start shortcut doesn't prevent pinning the window.
		}
	}
	window.setAppDetails({
		appId: windowsAppId, appIconPath: launcher, appIconIndex: 0,
		relaunchCommand: `"${launcher}"`, relaunchDisplayName: "Agent Orchestrator",
	});
}
