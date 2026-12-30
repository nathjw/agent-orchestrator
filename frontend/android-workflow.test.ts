// @vitest-environment node
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { load } from "js-yaml";
import { describe, expect, it } from "vitest";

type Step = { if?: string; uses?: string; run?: string; with?: Record<string, unknown> };
type Job = { name: string; steps: Step[]; needs: string[]; if?: string };
const source = readFileSync(new URL("../.github/workflows/pr.yml", import.meta.url), "utf8");
const workflow = load(source) as { on: string; permissions: unknown; jobs: Record<string, Job> };
const { frontend } = workflow.jobs;
const androidJobs = ["android-browser", "android-pairing", "android-adaptive", "android-upgrade"];
const commands = (id: string) => workflow.jobs[id].steps.flatMap(step => step.run?.trim().split("\n") ?? []);

it("builds the Windows thin client before exercising live and saved HTML in Electron", () => {
	const job = workflow.jobs["desktop-html"];
	expect(job).toHaveProperty("runs-on", "windows-2025");
	const build = job.steps.findIndex(step => step.run === "npm --prefix frontend run thin:package");
	const smoke = job.steps.findIndex(step => step.run === "npm --prefix frontend run thin:smoke");
	expect(build).toBeGreaterThan(-1);
	expect(smoke).toBeGreaterThan(build);
	expect(job.steps[smoke]).toMatchObject({ env: { AO_THIN_SMOKE_LARGE_HTML_ONLY: "1" } });
});

describe("required Android PR checks", () => {
	it.runIf(process.platform === "linux")("uses the SDK adb and stops if device discovery fails", () => {
		const sdk = mkdtempSync(join(tmpdir(), "ao sdk-"));
		try {
			mkdirSync(join(sdk, "platform-tools"));
			writeFileSync(join(sdk, "platform-tools/adb"), '#!/bin/sh\n[ "$1" = devices ] && exit 42\n', { mode: 0o755 });
			const result = spawnSync("bash", ["android/emulator-smoke.sh"], {
				cwd: join(import.meta.dirname, ".."),
				env: { ANDROID_HOME: sdk, PATH: "/usr/bin:/bin" },
				encoding: "utf8",
			});
			expect(result.status, result.stderr).toBe(42);
		} finally {
			rmSync(sdk, { recursive: true, force: true });
		}
	});

	it("runs for every PR with read-only access and no release credentials", () => {
		expect(workflow.on).toBe("pull_request");
		expect(workflow.permissions).toEqual({ contents: "read" });
		expect(source).not.toMatch(/\bsecrets\b|\bwrite-all\b/);
		for (const job of Object.values(workflow.jobs)) expect(job).not.toHaveProperty("permissions");
		for (const id of androidJobs) {
			const { steps } = workflow.jobs[id];
			for (const step of steps) {
				if (step.uses) expect(step.uses).toMatch(/^actions\/[\w-]+@[a-f0-9]{40}$/);
			}
			expect(steps[0].uses).toMatch(/^actions\/checkout@/);
			expect(steps[0].with?.["persist-credentials"]).toBe(false);
		}
	});

	it.runIf(process.platform === "linux")("retries only a wrapper timeout once before building candidates", () => {
		const { steps } = workflow.jobs["android-upgrade"];
		const prepare = steps.findIndex(step => step.run?.includes("android/gradlew -p android --version"));
		expect(prepare).toBeGreaterThan(-1);
		expect(prepare).toBeLessThan(steps.findIndex(step => step.run?.includes("bash android/candidates.sh")));
		const cwd = mkdtempSync(join(tmpdir(), "ao wrapper-"));
		try {
			mkdirSync(join(cwd, "android"));
			writeFileSync(join(cwd, "android/gradlew"), `#!/bin/bash
				[[ "$*" == "-p android --version" ]] || exit 2
				echo attempt >> trace
				if [[ "$MODE" == success || "$MODE" == recover && $(wc -l < trace) == 2 ]]; then exit 0; fi
				if [[ "$MODE" == checksum ]]; then echo "Verification of Gradle distribution failed" >&2
				else echo "Caused by: java.net.SocketTimeoutException: Connect timed out" >&2; fi
				exit 1
			`, { mode: 0o755 });
			for (const [mode, status, attempts] of [
				["success", 0, 1], ["recover", 0, 2], ["timeout", 1, 2], ["checksum", 1, 1],
			] as const) {
				writeFileSync(join(cwd, "trace"), "");
				const result = spawnSync("bash", ["-e", "-c", steps[prepare].run!], {
					cwd, env: { MODE: mode, PATH: "/usr/bin:/bin" }, encoding: "utf8",
				});
				expect(result.status, mode).toBe(status);
				expect(readFileSync(join(cwd, "trace"), "utf8"), mode).toBe("attempt\n".repeat(attempts));
			}
		} finally {
			rmSync(cwd, { recursive: true, force: true });
		}
	});

	it("keeps signing disposable", () => {
		const candidates = readFileSync(new URL("../android/candidates.sh", import.meta.url), "utf8");
		expect(candidates).toContain("keytool -genkeypair");
		expect(candidates).toContain("--test-only");
		expect(candidates).toContain("cmp ");
		expect(candidates).not.toMatch(/gh release|git tag|--ks-pass pass:/);
	});

	it.runIf(process.platform === "linux")("runs each emulator suite offline and preserves the combined local run", () => {
		const sdk = mkdtempSync(join(tmpdir(), "ao sdk-"));
		const stub = (path: string, script: string) =>
			writeFileSync(join(sdk, path), "#!/bin/bash\nset -e\n" + script, { mode: 0o755 });
		try {
			for (const dir of ["platform-tools", "cmdline-tools/latest/bin", "emulator"]) {
				mkdirSync(join(sdk, dir), { recursive: true });
			}
			stub("cmdline-tools/latest/bin/avdmanager", `
				read -r answer
				mkdir "$ANDROID_AVD_HOME/ao.avd"
				echo hw.keyboard=no > "$ANDROID_AVD_HOME/ao.avd/config.ini"
			`);
			stub("emulator/emulator", "exit 0");
			stub("platform-tools/adb", `
				case "$*" in
					"shell getprop "*|"shell settings get global airplane_mode_on") echo 1 ;;
					"shell dumpsys webviewupdate") echo "Current WebView package" ;;
					"shell cmd connectivity airplane-mode enable") echo offline >> "$TRACE" ;;
					"install "*) echo install >> "$TRACE" ;;
					"exec-out uiautomator "*) echo 'package="io.aoagents.android.debug" text="Pair a host" text="No host paired."' ;;
				esac
			`);
			stub("platform-tools/python3", 'echo "$*" >> "$TRACE"');
			const trace = join(sdk, "trace");
			const run = (suite: string[], candidates = "") => {
				writeFileSync(trace, "");
				const result = spawnSync("bash", ["android/emulator-smoke.sh", ...suite], {
					cwd: join(import.meta.dirname, ".."),
					env: { ANDROID_HOME: sdk, PATH: "/usr/bin:/bin", TRACE: trace, AO_ANDROID_CANDIDATES: candidates },
					encoding: "utf8", timeout: 5000,
				});
				expect(result.status, result.stderr).toBe(0);
				return readFileSync(trace, "utf8").trim().split("\n");
			};
			const pairing = ["install", "-u pairing-smoke.py", "-u pairing-smoke.py --live"];
			const upgrade = "-u pairing-smoke.py --upgrade candidates";
			const adaptive = "-u pairing-smoke.py --adaptive";
			expect(run(["pairing"])).toEqual(["offline", ...pairing]);
			expect(run(["upgrade"], "candidates")).toEqual(["offline", upgrade]);
			expect(run(["adaptive"])).toEqual(["offline", adaptive]);
			expect(run([])).toEqual(["offline", ...pairing, adaptive]);
			expect(run([], "candidates")).toEqual(["offline", ...pairing, upgrade, adaptive]);
		} finally {
			rmSync(sdk, { recursive: true, force: true });
		}
	});

	it.each(androidJobs)("%s only uploads synthetic screenshots and JSON reports, including on failure", id => {
		const { steps } = workflow.jobs[id];
		const report = steps.at(-1)!;
		expect(steps.filter(step => step.uses?.includes("upload-artifact"))).toEqual([report]);
		expect(report.uses).toMatch(/^actions\/upload-artifact@[a-f0-9]{40}$/);
		expect(report.if).toBe("always()");
		expect(report.with).toEqual({
			name: "${{ github.job }}-journeys",
			path: "${{ runner.temp }}/android-report/*.json\n${{ runner.temp }}/android-report/*.png\n",
			"retention-days": 7,
			"if-no-files-found": "warn",
		});
	});

	it.runIf(process.platform === "linux")("executes the screen check after the production build and propagates its exit", () => {
		const layouts = workflow.jobs["android-browser"].steps.find(step => step.run?.includes("node mobile/discovery.mjs --screens"));
		const script = `
			npm() { echo "npm $*"; }
			timeout() { shift; "$@"; }
			node() { echo "node $*"; if [[ "$*" == "mobile/discovery.mjs --screens" ]]; then return 42; fi; }
			${layouts!.run}
		`;
		const result = spawnSync("bash", ["-e", "-c", script], { encoding: "utf8" });
		expect(result.status, result.stderr).toBe(42);
		const calls = result.stdout.trim().split("\n");
		expect(calls).toContain("npm --prefix mobile run build");
		expect(calls.at(-1)).toBe("node mobile/discovery.mjs --screens");
	});

	it("runs independent jobs and keeps each emulator with its inputs", () => {
		for (const id of androidJobs) {
			expect(workflow.jobs[id]).not.toHaveProperty("if");
			expect(workflow.jobs[id]).not.toHaveProperty("needs");
		}
		for (const id of [...androidJobs, "frontend"]) {
			const job = workflow.jobs[id];
			expect(job).not.toHaveProperty("continue-on-error");
			for (const step of job.steps) {
				expect(step).not.toHaveProperty("continue-on-error");
				if (!step.uses?.includes("upload-artifact")) expect(step).not.toHaveProperty("if");
			}
		}
		const browser = commands("android-browser");
		expect(browser).toContainEqual(expect.stringMatching(/^npm ci --ignore-scripts/));
		expect(browser).toContain("npm --prefix mobile run typecheck");
		expect(browser).toContain("npm --prefix mobile test");
		expect(browser).toContain("npm --prefix mobile run build");
		expect(browser).toContain("npm --prefix mobile run build -- --mode fixture --outDir .cache/fixture");
		expect(browser).toContain("node mobile/adaptive.mjs");
		expect(browser.join("\n")).not.toMatch(/sdkmanager|gradlew|emulator-smoke/);
		expect(browser).toContain("node mobile/discovery.mjs");
		expect(browser).toContainEqual(expect.stringMatching(/^timeout \d+ node mobile\/discovery\.mjs --budget$/));
		for (const flag of ["navigation", "menus", "files", "html", "html-routes", "saved", "chat", "changes", "team", "launch", "queue", "editor", "editor-controls", "drafts", "management", "results"]) {
			expect(browser).toContain("node mobile/discovery.mjs --" + flag);
		}
		expect(browser.filter(line => line === "node mobile/discovery.mjs --screens")).toHaveLength(1);
		for (const name of ["QueueLaneUpdate", "QueueAttachment", "QueueEditor", "PlanningAcceptedDeliveryReleasesQueueWithoutPR"]) {
			expect(browser).toContainEqual(expect.stringMatching(new RegExp("^\\(cd backend && go test .*" + name + "\\b")));
		}
		const pairing = commands("android-pairing");
		expect(pairing).toContainEqual(expect.stringContaining("AO_ANDROID_FIXTURE="));
		expect(pairing).toContainEqual(expect.stringMatching(/^timeout \d+ python3 android\/pairing-smoke\.py --contracts$/));
		expect(pairing.at(-1)).toBe("bash android/emulator-smoke.sh pairing android/gradlew -p android lintDebug testDebugUnitTest assembleDebug");
		const emulatorBuild = (suite: "adaptive" | "upgrade") => {
			const steps = workflow.jobs["android-" + suite].steps;
			const lines = steps.findLast(step => step.run)!.run!.trim().split("\n");
			const timeout = suite === "adaptive" ? "timeout 720 " : "";
			expect(lines[0]).toBe(`bash android/emulator-smoke.sh ${suite} ${timeout}bash -eo pipefail /dev/fd/3 3<<'BUILD'`);
			expect(lines.at(-1)).toBe("BUILD");
			return lines.slice(1, -1);
		};
		const adaptive = emulatorBuild("adaptive");
		expect(adaptive.filter(line => /assembleFixture|AO_WORKFLOW_TEST_INSPECTIONS|go test|workday\.mjs/.test(line))).toEqual([
			"android/gradlew -p android assembleFixture",
			expect.stringContaining("AO_WORKFLOW_TEST_INSPECTIONS="),
			expect.stringContaining("go test -count=1"),
			expect.stringMatching(/^timeout \d+ node mobile\/workday\.mjs$/),
			"android/gradlew -p android assembleFixtureAndroidTest",
		]);
		expect(adaptive).toContain("node mobile/discovery.mjs --run");
		expect(adaptive).toContain("node mobile/discovery.mjs --inbox");
		const upgrade = emulatorBuild("upgrade");
		expect(upgrade).toContain('bash android/candidates.sh "$AO_ANDROID_CANDIDATES"');
		expect(upgrade).toContainEqual(expect.stringContaining("test_android_release.py"));
		for (const suite of ["pairing", "adaptive", "upgrade"]) {
			const runs = commands("android-" + suite);
			expect(runs).toContainEqual(expect.stringContaining("system-images;android-35;google_apis;x86_64"));
			expect(runs.filter(line => line.startsWith("bash android/emulator-smoke.sh "))).toHaveLength(1);
		}
		expect(frontend.name).toBe("Frontend");
		expect(frontend.needs).toEqual(["frontend-build", "desktop-html", "frontend-tests", "journeys", ...androidJobs]);
		expect(frontend.if).toBe("always()");
	});

	it.runIf(process.platform === "linux").each(["desktop-html", ...androidJobs])("requires success from %s", id => {
		for (const result of ["success", "failure", "skipped", "cancelled"]) {
			const gate = frontend.steps[0].run!.replace(/\$\{\{ needs\.([\w-]+)\.result \}\}/g,
				(_, job) => job === id ? result : "success");
			const check = spawnSync("bash", ["-e", "-c", gate]);
			expect(check.status).toBe(result === "success" ? 0 : 1);
		}
	});
});
