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
const { frontend, android } = workflow.jobs;
const report = android.steps.at(-1)!;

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
		for (const step of android.steps) {
			if (step.uses) expect(step.uses).toMatch(/^actions\/[\w-]+@[a-f0-9]{40}$/);
		}
		expect(android.steps[0].uses).toMatch(/^actions\/checkout@/);
		expect(android.steps[0].with?.["persist-credentials"]).toBe(false);
	});

	it("keeps signing disposable and exercises upgrades on the offline emulator", () => {
		const read = (name: string) => readFileSync(new URL("../android/" + name, import.meta.url), "utf8");
		const candidates = read("candidates.sh");
		expect(candidates).toContain("keytool -genkeypair");
		expect(candidates).toContain("--test-only");
		expect(candidates).toContain("cmp ");
		expect(candidates).not.toMatch(/gh release|git tag|--ks-pass pass:/);
		const emulator = read("emulator-smoke.sh");
		expect(emulator).toContain('pairing-smoke.py --upgrade "$AO_ANDROID_CANDIDATES"');
		expect(emulator).toContain("pairing-smoke.py --live");
		expect(emulator).toContain("pairing-smoke.py --adaptive");
	});

	it("uploads only synthetic screenshots and JSON reports, including on failure", () => {
		expect(android.steps.filter(step => step.uses?.includes("upload-artifact"))).toEqual([report]);
		expect(report.uses).toMatch(/^actions\/upload-artifact@[a-f0-9]{40}$/);
		expect(report.if).toBe("always()");
		expect(report.with).toEqual({
			name: "android-journeys",
			path: "${{ runner.temp }}/android-report/*.json\n${{ runner.temp }}/android-report/*.png\n",
			"retention-days": 7,
			"if-no-files-found": "warn",
		});
	});

	it("requires the mobile checks, Android build and emulator", () => {
		for (const job of [android, frontend]) {
			expect(job).not.toHaveProperty("continue-on-error");
			for (const step of job.steps) {
				expect(step).not.toHaveProperty("continue-on-error");
				if (step !== report) expect(step).not.toHaveProperty("if");
			}
		}
		expect(android).not.toHaveProperty("if");
		expect(android.steps.map(step => step.run)).toEqual(expect.arrayContaining([
			"npm ci --ignore-scripts",
			"npm --prefix mobile run typecheck",
			"npm --prefix mobile test",
			"android/gradlew -p android lintDebug testDebugUnitTest assembleDebug assembleFixture",
			expect.stringMatching(/\ntimeout \d+ python3 android\/pairing-smoke\.py --contracts\n/),
			expect.stringMatching(/\ntimeout \d+ node mobile\/discovery\.mjs --budget\n/),
			expect.stringMatching(/\ntimeout \d+ node mobile\/workday\.mjs\nandroid\/gradlew -p android assembleFixtureAndroidTest\n/),
			expect.stringMatching(/\nnode mobile\/adaptive\.mjs\n/),
			expect.stringMatching(/\nnode mobile\/discovery\.mjs --launch\n/),
			expect.stringMatching(/\nnode mobile\/discovery\.mjs --results\n/),
			expect.stringContaining("test_android_release.py"),
			expect.stringContaining('bash android/candidates.sh "$RUNNER_TEMP/candidates"'),
			expect.stringMatching(/export AO_ANDROID_CANDIDATES="\$RUNNER_TEMP\/candidates"\nbash android\/emulator-smoke\.sh\s*$/),
		]));
		expect(frontend.name).toBe("Frontend");
		expect(frontend.needs).toEqual(["frontend-build", "frontend-tests", "journeys", "android"]);
		expect(frontend.if).toBe("always()");
	});

	it.runIf(process.platform === "linux").each(["success", "failure", "skipped", "cancelled"])("runs the aggregate with Android %s", result => {
		const gate = frontend.steps[0].run!.replace(/\$\{\{ needs\.([\w-]+)\.result \}\}/g,
			(_, job) => job === "android" ? result : "success");
		const check = spawnSync("bash", ["-e", "-c", gate]);
		expect(check.status).toBe(result === "success" ? 0 : 1);
	});
});
