// @vitest-environment node
import { execFileSync } from "node:child_process";
import { chmod, copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, expect, it } from "vitest";

const repoRoot = join(__dirname, "../../..");

// Mirror the launcher's desktop_quote: double literal percent signs, then
// escape the characters the desktop entry specification reserves inside quotes.
function desktopQuote(value: string): string {
	return `"${value
		.replaceAll("%", "%%")
		.replaceAll("\\", "\\\\")
		.replaceAll('"', '\\"')
		.replaceAll("$", "\\$")
		.replaceAll("`", "\\`")}"`;
}

let directory: string | undefined;
afterEach(async () => {
	if (directory) await rm(directory, { recursive: true, force: true });
});

it.skipIf(process.platform !== "linux")("quotes spaces and literal field codes in the desktop entry", async () => {
	directory = await mkdtemp(join(tmpdir(), "ao thin %f $ ` "));
	const appDir = join(directory, `frontend/out/ao-remote-linux-${process.arch}`);
	const executable = join(appDir, "ao-remote");
	const resources = join(appDir, "resources");
	const dataDir = join(directory, "state dir %f $ `");
	const dataHome = join(directory, "data home %f $ `");
	await mkdir(resources, { recursive: true });
	await mkdir(join(directory, "scripts"), { recursive: true });
	await mkdir(dataDir, { recursive: true });
	await copyFile(join(repoRoot, "frontend/assets/icon.png"), join(resources, "icon.png"));
	await writeFile(join(directory, "scripts/prepare-thin-sandbox.sh"), "exit 0\n");
	await writeFile(executable, "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > \"$AO_DATA_DIR/args.txt\"\n");
	await chmod(executable, 0o755);
	const launcher = join(directory, "run-thin-client.sh");
	await copyFile(join(repoRoot, "run-thin-client.sh"), launcher);
	execFileSync("bash", [launcher, "--ozone-platform=x11"], {
		env: { ...process.env, AO_THIN_DATA_DIR: dataDir, XDG_DATA_HOME: dataHome },
		stdio: "pipe",
	});
	const desktop = await readFile(join(dataHome, "applications/ao-remote.desktop"), "utf8");
	const exec = desktop.split("\n").find((line) => line.startsWith("Exec="));
	expect(exec).toBe(`Exec=env ${desktopQuote(`AO_DATA_DIR=${dataDir}`)} ${desktopQuote(executable)}`);
	expect(desktop).toContain("StartupWMClass=orchestrator");
	expect(desktop).toContain("Icon=ao-remote");
	expect(await readFile(join(dataHome, "icons/hicolor/512x512/apps/ao-remote.png")))
		.toEqual(await readFile(join(resources, "icon.png")));
	expect(await readFile(join(dataDir, "args.txt"), "utf8")).toBe("--ozone-platform=x11\n");
});
