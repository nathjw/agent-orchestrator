// The only desktop process boundary. Every command, switch and working
// directory comes from the managed install or this module, never IPC.
import { execFile, spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, isAbsolute, join } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);
const windows = process.platform === "win32";
const system = join(process.env.SystemRoot ?? "C:\\Windows", "System32");

export class LoginRequired extends Error {}

export async function windowsPrograms(launcher: string) {
	const { stdout } = await run(launcher, ["--programs"], {
		windowsHide: true, timeout: 5_000, maxBuffer: 128 * 1024,
	});
	return isAbsolute(stdout) ? stdout : undefined;
}

export async function githubToken() {
	// LaunchServices and desktop entries need not inherit an interactive PATH.
	const search = windows
		? [join(process.env.ProgramFiles ?? "C:\\Program Files", "GitHub CLI"),
			join(homedir(), "AppData/Local/Programs/GitHub CLI")]
		: ["/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/snap/bin", join(homedir(), ".local/bin")];
	const program = [...search, ...(process.env.PATH ?? "").split(delimiter)]
		.filter(dir => isAbsolute(dir)).map(dir => join(dir, windows ? "gh.exe" : "gh")).find(existsSync);
	if (!program) throw new LoginRequired();
	const { stdout } = await run(program, ["auth", "token", "--hostname", "github.com", "--secure-storage"], {
		windowsHide: true, timeout: 15_000, maxBuffer: 16384,
		env: { ...process.env, GH_TOKEN: "", GITHUB_TOKEN: "", GH_DEBUG: "", GH_PROMPT_DISABLED: "1" },
	}).catch(() => { throw new LoginRequired(); });
	if (!stdout.trim()) throw new LoginRequired();
	return stdout.trim();
}

export async function extract(archive: string, destination: string) {
	// Only verified archives enter a new, private directory. ditto preserves
	// framework symlinks and resource forks. Windows ships libarchive tar.
	const options = { windowsHide: true, timeout: 180_000, env: { ...process.env, TAR_OPTIONS: "", GZIP: "" } };
	if (process.platform === "darwin") {
		await run("/usr/bin/ditto", ["-x", "-k", archive, destination], options);
	} else {
		await run(windows ? join(system, "tar.exe") : "/usr/bin/tar", ["-xf", archive, "-C", destination], options);
	}
}

export function startMonitor(root: string, id: string) {
	return spawn(process.execPath, [], {
		cwd: root, detached: true, windowsHide: true, stdio: "ignore",
		env: { ...process.env, AO_CLIENT_MONITOR: id, AO_CLIENT_ATTEMPT: undefined },
	});
}

export function launch(root: string, trial?: { tag: string; id: string }) {
	const env: NodeJS.ProcessEnv = { ...process.env, AO_CLIENT_ATTEMPT: trial?.id ?? "retry" };
	delete env.AO_CLIENT_MONITOR;
	// A trial needs a handle to the desktop itself. Unix release runners
	// prepare the sandbox and exec Electron. Windows inherits the managed
	// profile from the monitor and skips the non-exec batch wrapper.
	let program = windows ? join(system, "cmd.exe") : join(root, "launch");
	if (trial) {
		const folder = join(root, "releases", trial.tag);
		program = join(folder, windows ? "frontend/out/ao-remote-win32-x64/ao-remote.exe" : "run-thin-client.sh");
		if (windows) env.AO_CLIENT_TAG = trial.tag;
	}
	// Hide only the recovery console. On Electron itself windowsHide can
	// suppress the first BrowserWindow.show() after the trial commits.
	const recoveryConsole = windows && !trial;
	return spawn(program, recoveryConsole ? ["/d", "/c", ".\\launch.cmd"] : [], {
		cwd: root, detached: true, windowsHide: recoveryConsole, stdio: "ignore", env,
	});
}
