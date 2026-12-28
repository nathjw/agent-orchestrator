import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdir, mkdtemp, readdir, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { load } from "js-yaml";
import { describe, expect, it } from "vitest";

const repositoryRoot = path.resolve(import.meta.dirname, "..");
const releaseMutationPatterns = [
  /gh release (?:create|delete|edit|publish|upload)\b/,
  /gh api(?=[^\n]*(?:releases|git\/refs\/tags))(?=[^\n]*(?:(?:--method|-X)\s+(?:DELETE|PATCH|POST|PUT)))[^\n]*/,
  /curl(?=[^\n]*(?:releases|git\/refs\/tags))(?=[^\n]*(?:(?:--request|-X)\s*(?:DELETE|PATCH|POST|PUT)))[^\n]*/,
  /github\.rest\.repos\.(?:createRelease|deleteRelease|updateRelease|uploadReleaseAsset)\b/,
  /uses:\s*(?:actions\/create-release|ncipollo\/release-action|softprops\/action-gh-release)@/,
  /git tag\b(?![^\n]*(?:--list\b|-l\b|--contains\b|--no-contains\b|--points-at\b|--merged\b|--no-merged\b|--sort\b|--column\b|--ignore-case\b|--verify\b|-v\b|-n\d*\b))[^\n]*\S/,
  /git push\b[^\n]*(?:--tags\b|--follow-tags\b|refs\/tags\/|\btag\s+\S+|\bv?\d+\.\d+\.\d+(?:[-+][^\s]+)?\b)/,
  /electron-forge publish/,
  /npm run publish/,
];

type WorkflowSource = { name: string; contents: string };

function findReleaseMutationViolations(workflows: WorkflowSource[]) {
  return workflows.flatMap(({ name, contents }) => {
    const logicalCommands = contents.replace(/\\\r?\n[ \t]*/g, " ");
    const violations = releaseMutationPatterns
      .filter((pattern) => pattern.test(logicalCommands))
      .map((pattern) => `${name}: ${pattern.source}`);

    if (
      /contents:\s*write/.test(contents) &&
      /(?:\brelease\b|git\/refs\/tags)/i.test(contents)
    ) {
      violations.push(`${name}: write-enabled release workflow`);
    }

    return violations;
  });
}

describe("release workflow", () => {
  const directory = path.join(repositoryRoot, ".github", "workflows");
  async function readWorkflows() {
    const names = (await readdir(directory)).filter((name) => /\.ya?ml$/.test(name));
    return Promise.all(names.map(async (name) => ({ name, contents: await readFile(path.join(directory, name), "utf8") })));
  }

  it("keeps release publication out of test and PR workflows", async () => {
    expect(findReleaseMutationViolations((await readWorkflows()).filter(({ name }) => name !== "releases.yml"))).toEqual([]);
  });

  it("uses one pipeline for a pushed tag and an on-demand branch release", async () => {
    const workflow = (await readWorkflows()).find(({ name }) => name === "releases.yml")!.contents;
    const [prepare, rest] = workflow.split("\n  build:\n");
    const [build, protectedJobs] = rest.split("\n  sign:\n");
    const [sign, finalJobs] = protectedJobs.split("\n  publish:\n");
    const [publish, verify] = finalJobs.split("\n  verify:\n");
    expect(workflow).not.toMatch(/pull_request|AO_RELEASE_/);
    expect(build + publish + verify).not.toMatch(/secrets\./);
    expect(sign).not.toMatch(/: write|npm |gradlew|cache:|refs\/tags\/\$\{\{/);
    expect(prepare).toContain("name: Tag and release Desktop, daemon and Android");
    expect(prepare).toContain("github.ref_protected");
    expect(prepare).toContain("github.ref == 'refs/heads/main'");
    expect(prepare).toContain("git merge-base --is-ancestor");
    expect(prepare).toContain("environment: release");
    expect(prepare + build).not.toMatch(/id-token: write|attestations: write/);
    expect(publish).toContain("environment: release");
    expect(publish).toContain("deployment_branch_policy");
    expect(publish).toContain('--source-ref "$GITHUB_REF" --source-digest "$GITHUB_SHA"');
    expect(publish).not.toContain("gh release verify");
    expect(verify).toContain("needs: publish");
    expect(verify).toContain("attestations: read");
    expect(verify).not.toMatch(/: write|environment: release/);
    expect(verify).toContain("persist-credentials: false");
    expect(verify).toMatch(/python3 scripts\/wait_for_release_attestation\.py\s+gh release verify "\$RELEASE_TAG" --repo "\$GITHUB_REPOSITORY"\s*$/);
    expect(publish).toContain("id-token: write");
    expect(publish).toContain("attestations: write");
    expect(publish).toMatch(/release\.py upload[\s\S]*actions\/attest@[a-f0-9]{40}[\s\S]*gh attestation verify[\s\S]*release\.py publish/);
    expect(prepare).toContain("tags: ['v*']");
    expect(prepare).toContain("workflow_dispatch:");
    expect(prepare).toContain("github.repository == 'nathjw/agent-orchestrator'");
    expect(prepare).toContain("inputs.tag || github.ref_name");
    expect(prepare).toContain("if: github.event_name == 'workflow_dispatch'");
    expect(prepare).toMatch(/skip_macos:\s+(?:description: [^\n]+\s+)?type: boolean\s+default: false/);
    expect(prepare).toContain("RELEASE_TARGETS: ${{ inputs.skip_macos && 'no-macos' || 'all' }}");
    expect(prepare).toContain('matrix --tag "$RELEASE_TAG" --targets "$RELEASE_TARGETS"');
    expect(prepare).toContain('-f ref="refs/tags/$RELEASE_TAG" -f sha="$GITHUB_SHA"');
    expect(build).toContain("needs: prepare");
    expect(build).toContain("python -m unittest discover");
    expect(build).toContain("fromJSON(needs.prepare.outputs.matrix)");
    expect(build).toContain("ref: refs/tags/${{ env.RELEASE_TAG }}");
    expect(workflow).not.toContain("--clobber");
    expect(prepare).toContain("--verify-tag --draft");
    expect(prepare).toContain("gh release create");
    expect(build).not.toMatch(/GH_TOKEN|contents: write|gh release|scripts\/release.py publish/);
    expect(build).toContain("persist-credentials: false");
    expect(build).toContain("scripts/asb-container/smoke.py");
    expect(build).toContain("actions/upload-artifact@");
    expect(publish).toContain("actions/download-artifact@");
    expect(publish).not.toContain("gh release download");
    expect(publish).toContain("group: publish-android");
    expect(publish).toContain("subject-path: ${{ runner.temp }}/release/*");
    expect(publish).toContain("printf '%s\\0' \"$RUNNER_TEMP/release\"/*");
    expect(publish).toContain("ref: refs/heads/main");
    const commands = publish.replace(/\s+/g, " ");
    expect(commands).toContain('--targets "$RELEASE_TARGETS") python scripts/release.py upload "${args[@]}"');
    expect(commands).toContain('--targets "$RELEASE_TARGETS") python scripts/release.py publish "${args[@]}"');
  });

  it("isolates Android signing and keeps the unsigned artifact out of publication", async () => {
    type Step = { id?: string; run?: string; uses?: string; env?: Record<string, string>; with?: Record<string, string> };
    type Job = {
      permissions: unknown; needs: string | string[]; environment?: string; steps: Step[];
      env?: Record<string, string>; outputs?: Record<string, string>;
    };
    const source = (await readWorkflows()).find(({ name }) => name === "releases.yml")!.contents;
    const { prepare, build, android, sign, publish } = (load(source) as { jobs: Record<string, Job> }).jobs;
    const check = prepare.steps.find(step => step.id === "android")!;
    expect(prepare.steps.indexOf(check)).toBeLessThan(prepare.steps.findIndex(step => step.run?.includes("POST")));
    expect(check.env?.HAS_STORE).toBe("${{ secrets.AO_ANDROID_KEYSTORE_BASE64 != '' }}");
    expect(check.env?.HAS_PASSWORD).toBe("${{ secrets.AO_ANDROID_STORE_PASSWORD != '' }}");
    expect(check.run).toContain("release.py android-previous");
    if (process.platform === "linux") {
      for (const missing of ["HAS_STORE", "HAS_PASSWORD"]) {
        const result = spawnSync("bash", ["-ec", check.run!], {
          env: { HAS_STORE: "true", HAS_PASSWORD: "true", [missing]: "false" }, encoding: "utf8",
        });
        expect(result.status).toBe(1);
        expect(result.stdout).toContain("::error::Set AO_ANDROID_KEYSTORE_BASE64");
      }
    }
    for (const builder of [build, android]) {
      expect(builder.needs).toBe("prepare");
      expect(builder.permissions).toEqual({ contents: "read" });
      expect(builder.environment).toBeUndefined();
      expect(builder.steps.find(step => step.uses?.startsWith("actions/checkout"))?.with).toMatchObject({
        ref: "refs/tags/${{ env.RELEASE_TAG }}", "fetch-depth": 1, "persist-credentials": false,
      });
    }
    expect(build.steps.at(-1)?.with?.name).toBe("release-${{ matrix.target }}");
    expect(android.steps.find(step => step.id === "android")?.run).toContain("android_release.py build");
    expect(android.steps.at(-1)?.with?.name).toBe("unsigned-android");
    expect(android.outputs?.unsigned_sha256).toBe("${{ steps.android.outputs.sha256 }}");
    expect(sign.environment).toBe("release");
    expect(sign.needs).toEqual(["prepare", "android"]);
    expect(sign.env?.UNSIGNED_SHA256).toBe("${{ needs.android.outputs.unsigned_sha256 }}");
    expect(sign.steps.find(step => step.uses?.includes("download-artifact"))?.with?.name).toBe("unsigned-android");
    expect(sign.permissions).toEqual({ contents: "read", actions: "read" });
    expect(sign.steps.find(step => step.uses?.startsWith("actions/checkout"))?.with).toMatchObject({
      ref: "refs/heads/main", "persist-credentials": false,
    });
    const signing = sign.steps.find(step => step.run?.includes("android_release.py sign"))!;
    expect(sign.steps.filter(step => JSON.stringify(step).includes("secrets."))).toEqual([signing]);
    expect(signing.env).toEqual({
      AO_ANDROID_KEYSTORE_BASE64: "${{ secrets.AO_ANDROID_KEYSTORE_BASE64 }}",
      AO_ANDROID_STORE_PASSWORD: "${{ secrets.AO_ANDROID_STORE_PASSWORD }}",
      AO_ANDROID_CERTIFICATE_SHA256: "${{ vars.AO_ANDROID_CERTIFICATE_SHA256 }}",
    });
    expect(sign.steps[sign.steps.indexOf(signing) - 1].run).toMatch(/GITHUB_SHA[\s\S]*android_release.py check/);
    expect(signing.run).toContain('--unsigned-sha256 "$UNSIGNED_SHA256"');
    expect(sign.steps.at(-1)?.with).toMatchObject({ name: "signed-android", path: "${{ runner.temp }}/signed/" });
    expect(publish.needs).toEqual(["prepare", "build", "android", "sign"]);
    expect(publish.steps.filter(step => step.uses?.includes("download-artifact"))
      .map(step => step.with?.pattern ?? step.with?.name)).toEqual(["release-*", "signed-android"]);
    expect(publish.steps.map(step => step.run).join("\n")).toMatch(/android_release.py verify[\s\S]*release.py upload/);
    expect(source).not.toContain("--test-only");
  });

  it.runIf(process.platform === "linux")("verifies each Android file against the event and propagates failure", async () => {
    const source = (await readWorkflows()).find(({ name }) => name === "releases.yml")!.contents;
    const { jobs } = load(source) as { jobs: { publish: { steps: { run?: string }[] } } };
    const command = jobs.publish.steps.find(step => step.run?.includes("gh attestation verify"))!.run!;
    const temp = await mkdtemp(path.join(tmpdir(), "release fixture-"));
    try {
      const directory = path.join(temp, "release");
      await mkdir(directory);
      const files = [".apk", ".apk.json", ".apk.sha256"].map(ext => "ao-android-v1.2.3-universal" + ext);
      for (const file of files) await writeFile(path.join(directory, file), "fixture");
      await writeFile(path.join(temp, "gh"), [
        "#!/bin/bash",
        'if [[ "$*" == "attestation trusted-root" ]]; then echo roots; exit 0; fi',
        'echo "${3##*/}"',
        '[[ "$*" == *"--source-ref $GITHUB_REF --source-digest $GITHUB_SHA" && "${3##*/}" != "$FAIL_FILE" ]]',
      ].join("\n"), { mode: 0o755 });
      for (const ref of ["refs/heads/main", "refs/tags/v1.2.3"]) {
        for (const fail of ["", ...files]) {
          const result = spawnSync("bash", ["-ec", command], {
            env: {
              RUNNER_TEMP: temp, PATH: temp + ":/usr/bin:/bin", FAIL_FILE: fail,
              GITHUB_REF: ref, GITHUB_SHA: "a".repeat(40), GITHUB_REPOSITORY: "fixture/repo", BUNDLE: "bundle",
            },
            encoding: "utf8",
          });
          expect(result.stdout.trim().split("\n").sort()).toEqual(files);
          expect(result.status).toBe(fail ? 123 : 0);
        }
      }
    } finally {
      await rm(temp, { recursive: true, force: true });
    }
  });

  it("checks shared archive sizes and hashes with Node crypto", async () => {
    const fixture = (name: string) => readFile(path.join(repositoryRoot, "test/release-feed", name));
    const { archiveBase64 } = JSON.parse((await fixture("cases.json")).toString());
    const archive = Buffer.from(archiveBase64, "base64");
    for (const name of ["desktop", "daemon", "mac", "preview"]) {
      const bytes = await fixture(name + ".json");
      for (const entry of JSON.parse(bytes.toString()).targets) {
        expect(entry.size).toBe(archive.length);
        expect(entry.sha256).toBe(createHash("sha256").update(archive).digest("hex"));
      }
    }
  });

  it("keeps local reusable workflow and action references valid", async () => {
    for (const { contents } of await readWorkflows()) {
      for (const [, reference] of contents.matchAll(/uses:\s*(\.\/[^\s#]+)/g)) {
        await expect(stat(path.resolve(repositoryRoot, reference))).resolves.toBeDefined();
      }
    }
  });
});
