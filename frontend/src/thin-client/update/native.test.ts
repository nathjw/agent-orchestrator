// @vitest-environment node
import { afterEach, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ run: vi.fn(), spawn: vi.fn() }));
vi.mock("node:util", async original => ({
	...await original<typeof import("node:util")>(),
	promisify: () => mocks.run,
}));
vi.mock("node:child_process", () => ({ execFile: vi.fn(), spawn: mocks.spawn }));
vi.mock("node:fs", () => ({ existsSync: () => true }));

afterEach(() => {
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
	vi.resetModules();
	vi.resetAllMocks();
});

it("requests only the github.com OS keyring even with no GUI PATH, and redacts lookup errors", async () => {
	vi.stubEnv("PATH", "");
	vi.stubEnv("GH_TOKEN", "not-used");
	const { githubToken, LoginRequired } = await import("./native");
	mocks.run.mockResolvedValueOnce({ stdout: "synthetic\n" }).mockRejectedValueOnce(new Error("private diagnostic"));
	expect(await githubToken()).toBe("synthetic");
	expect(mocks.run).toHaveBeenCalledWith(expect.stringMatching(/[/\\]gh(\.exe)?$/),
		["auth", "token", "--hostname", "github.com", "--secure-storage"],
		expect.objectContaining({ env: expect.objectContaining({ GH_TOKEN: "", GITHUB_TOKEN: "" }) }));
	await expect(githubToken()).rejects.toEqual(new LoginRequired());
});

it("queries the Windows Programs folder without a console and ignores empty or relative results", async () => {
	const { windowsPrograms } = await import("./native");
	const programs = process.platform === "win32" ? "D:\\Redirected\\プログラム" : "/Redirected/プログラム";
	mocks.run.mockResolvedValueOnce({ stdout: programs }).mockResolvedValueOnce({ stdout: "" }).mockResolvedValueOnce({ stdout: "relative" });
	expect(await windowsPrograms("launch.exe")).toBe(programs);
	expect(mocks.run).toHaveBeenCalledWith("launch.exe", ["--programs"], expect.objectContaining({ windowsHide: true, timeout: 5000 }));
	expect(await windowsPrograms("launch.exe")).toBeUndefined();
	expect(await windowsPrograms("launch.exe")).toBeUndefined();
});

it.each(["win32", "darwin", "linux"])("uses platform extraction and a fixed launcher on %s", async platform => {
	vi.stubGlobal("process", { ...process, platform });
	const { launch, extract, startMonitor } = await import("./native");
	await extract("archive", "destination");
	expect(mocks.run.mock.calls[0][0]).toMatch(platform === "darwin" ? /\/ditto$/ : /[\\/]tar(\.exe)?$/);
	launch("install root");
	const [program, args, options] = mocks.spawn.mock.calls[0];
	expect(program).toMatch(platform === "win32" ? /[\\/]cmd.exe$/ : /[\\/]launch$/);
	expect(args).toEqual(platform === "win32" ? ["/d", "/c", ".\\launch.cmd"] : []);
	expect(options).toMatchObject({ cwd: "install root", env: { AO_CLIENT_ATTEMPT: "retry" } });
	expect(options.shell).toBeUndefined();
	if (platform === "win32") expect(options.windowsHide).toBe(true);

	// A cmd wrapper can exit while Electron still holds the profile. Never
	// supervise the batch wrapper for the trial, even on timeout.
	launch("install root", { tag: "v1.2.3", id: "id" });
	const [trial, trialArgs, trialOptions] = mocks.spawn.mock.calls[1];
	expect(trial.replaceAll("\\", "/")).toBe("install root/releases/v1.2.3/" + (platform === "win32"
		? "frontend/out/ao-remote-win32-x64/ao-remote.exe" : "run-thin-client.sh"));
	expect(trialArgs).toEqual([]);
	expect(trialOptions.env.AO_CLIENT_ATTEMPT).toBe("id");
	if (platform === "win32") {
		expect(trialOptions.windowsHide).toBeFalsy();
		startMonitor("install root", "id");
		expect(mocks.spawn.mock.calls[2][2]).toMatchObject({ windowsHide: true, env: { AO_CLIENT_MONITOR: "id" } });
	}
});
