// @vitest-environment node
import { execFileSync } from "node:child_process";
import { chmod, copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, expect, it } from "vitest";

const repoRoot = join(__dirname, "../../..");

let directory: string | undefined;
afterEach(async () => {
	if (directory) await rm(directory, { recursive: true, force: true });
});

it.skipIf(process.platform !== "linux")("quotes spaces, field codes and a trailing backslash in the desktop entry", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-launcher-"));
	const appDir = join(directory, `frontend/out/ao-remote-linux-${process.arch}`);
	const executable = join(appDir, "ao-remote");
	const resources = join(appDir, "resources");
	// The trailing backslash is the case the general string escape rule must
	// preserve: four backslashes in the file decode to one literal backslash.
	const dataDir = join(directory, "state dir %f $ ` \\");
	const dataHome = join(directory, "data home %f $ `");
	const envOut = join(directory, "env.txt");
	const argsOut = join(directory, "args.txt");
	await mkdir(resources, { recursive: true });
	await mkdir(join(directory, "scripts"), { recursive: true });
	await mkdir(dataDir, { recursive: true });
	await copyFile(join(repoRoot, "frontend/assets/icon.png"), join(resources, "icon.png"));
	await writeFile(join(directory, "scripts/prepare-thin-sandbox.sh"), "exit 0\n");
	await writeFile(executable, "#!/usr/bin/env bash\nprintf '%s' \"$AO_DATA_DIR\" > \"$AO_GIO_OUT\"\nprintf '%s' \"$*\" > \"$AO_GIO_ARGS\"\n");
	await chmod(executable, 0o755);
	const launcher = join(directory, "run-thin-client.sh");
	await copyFile(join(repoRoot, "run-thin-client.sh"), launcher);
	execFileSync("bash", [launcher, "--ozone-platform=x11"], {
		env: { ...process.env, AO_THIN_DATA_DIR: dataDir, XDG_DATA_HOME: dataHome, AO_GIO_OUT: envOut, AO_GIO_ARGS: argsOut },
		stdio: "pipe",
	});
	const desktop = await readFile(join(dataHome, "applications/ao-remote.desktop"), "utf8");
	const exec = desktop.split("\n").find((line) => line.startsWith("Exec="));
	// Independently specified from the specification: a literal percent is
	// doubled, a dollar sign and backtick carry two backslashes, and a literal
	// backslash carries four. The whole AO_DATA_DIR assignment is one argument.
	const twoBackslashes = "\\\\";
	const backtick = "\x60";
	const fourBackslashes = "\\\\\\\\";
	const expectedData = `AO_DATA_DIR=${directory}/state dir %%f \\\\$ ${twoBackslashes}${backtick} ${fourBackslashes}`;
	expect(exec).toBe(`Exec=env "${expectedData}" "${executable}"`);
	expect(desktop).toContain("Name=Agent Orchestrator\n");
	expect(desktop).toContain("StartupWMClass=orchestrator");
	expect(desktop).toContain("Icon=ao-remote");
	expect(await readFile(join(dataHome, "icons/hicolor/512x512/apps/ao-remote.png")))
		.toEqual(await readFile(join(resources, "icon.png")));
	expect(await readFile(envOut, "utf8")).toBe(dataDir);
	expect(await readFile(argsOut, "utf8")).toBe("--ozone-platform=x11");

	// Round-trip the generated entry through GLib's desktop parser when it is
	// available, so the assertion does not depend only on our own encoder.
	try {
		execFileSync("bash", ["-c", "command -v gio"], { stdio: "pipe" });
	} catch {
		return;
	}
	const gioEnv = join(directory, "gio-env.txt");
	const gioArgs = join(directory, "gio-args.txt");
	execFileSync("gio", ["launch", join(dataHome, "applications/ao-remote.desktop")], {
		env: { ...process.env, AO_GIO_OUT: gioEnv, AO_GIO_ARGS: gioArgs },
		stdio: "pipe",
	});
	expect(await readFile(gioEnv, "utf8")).toBe(dataDir);
	expect(await readFile(gioArgs, "utf8")).toBe("");
});
