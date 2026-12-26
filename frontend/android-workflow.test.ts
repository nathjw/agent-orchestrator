// @vitest-environment node
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { load } from "js-yaml";
import { describe, expect, it } from "vitest";

type Step = { uses?: string; run?: string; with?: Record<string, unknown> };
type Job = { name: string; steps: Step[]; needs: string[]; if?: string };
const source = readFileSync(new URL("../.github/workflows/pr.yml", import.meta.url), "utf8");
const workflow = load(source) as { on: string; permissions: unknown; jobs: Record<string, Job> };
const { frontend, android } = workflow.jobs;

describe("required Android PR checks", () => {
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

	it("requires the mobile checks, Android build and emulator", () => {
		for (const job of [android, frontend]) {
			expect(job).not.toHaveProperty("continue-on-error");
			for (const step of job.steps) {
				expect(step).not.toHaveProperty("continue-on-error");
				expect(step).not.toHaveProperty("if");
			}
		}
		expect(android).not.toHaveProperty("if");
		expect(android.steps.map(step => step.run)).toEqual(expect.arrayContaining([
			"npm ci --ignore-scripts",
			"npm --prefix mobile run typecheck",
			"npm --prefix mobile test",
			"android/gradlew -p android lintDebug testDebugUnitTest assembleDebug",
			expect.stringMatching(/\nbash android\/emulator-smoke\.sh\s*$/),
		]));
		expect(frontend.name).toBe("Frontend");
		expect(frontend.needs).toEqual(["frontend-build", "frontend-tests", "journeys", "android"]);
		expect(frontend.if).toBe("always()");
	});

	it.each(["success", "failure", "skipped", "cancelled"])("runs the aggregate with Android %s", result => {
		const gate = frontend.steps[0].run!.replace(/\$\{\{ needs\.([\w-]+)\.result \}\}/g,
			(_, job) => job === "android" ? result : "success");
		const check = spawnSync("bash", ["-e", "-c", gate]);
		expect(check.status).toBe(result === "success" ? 0 : 1);
	});
});
