import { createHash, verify } from "node:crypto";
import { readdir, readFile, stat } from "node:fs/promises";
import path from "node:path";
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

describe("private workflows", () => {
  const directory = path.join(repositoryRoot, ".github", "workflows");
  async function readWorkflows() {
    const names = (await readdir(directory)).filter((name) => /\.ya?ml$/.test(name));
    return Promise.all(names.map(async (name) => ({ name, contents: await readFile(path.join(directory, name), "utf8") })));
  }

  it("keeps release publication out of test and PR workflows", async () => {
    expect(findReleaseMutationViolations((await readWorkflows()).filter(({ name }) => name !== "releases.yml"))).toEqual([]);
  });

  it("limits release writes to an explicitly enabled publisher after successful builds", async () => {
    const workflow = (await readWorkflows()).find(({ name }) => name === "releases.yml")!.contents;
    expect(workflow).not.toMatch(/pull_request/);
    expect(workflow).toMatch(/tags: \['v\*'\]/);
    expect(workflow).toMatch(/publish:\n    needs: build/);
    expect(workflow).toMatch(/inputs\.publish/);
    expect(workflow).toMatch(/vars\.AO_RELEASE_PUBLISH == 'true'/);
    expect(workflow.match(/contents: write/g)).toHaveLength(1);
    expect(workflow).toMatch(/scripts\/release\.py publish/);
  });

  it("keeps signing isolated from builds and checks the same selection before publishing", async () => {
    const workflow = (await readWorkflows()).find(({ name }) => name === "releases.yml")!.contents;
    const [builds, publisher] = workflow.split("\n  publish:\n");
    expect(builds).toMatch(/release\.py matrix --targets "\$RELEASE_TARGETS"/);
    expect(builds).toContain("fromJSON(needs.select.outputs.matrix)");
    expect(builds).not.toMatch(/secrets\.|contents: write/);
    expect(publisher).toContain("github.repository == 'nathanw-io/agent-orchestrator'");
    expect(publisher).toContain("ref: refs/heads/main");
    expect(publisher).toContain("environment: release");
    const [sign, upload] = publisher.split("- name: Upload verified assets");
    expect(sign).toContain("secrets.AO_RELEASE_SIGNING_KEY");
    expect(sign).toContain("vars.AO_RELEASE_PUBLIC_KEY");
    expect(sign).toContain("scripts/release.py sign");
    expect(upload).not.toContain("AO_RELEASE_SIGNING_KEY");
    for (const step of [sign, upload]) {
      expect(step).toContain('--public-key "$RUNNER_TEMP/release.pub" --targets "$RELEASE_TARGETS"');
    }
    expect(upload).toContain('scripts/release.py upload "${args[@]}"');
    expect(upload).toContain('scripts/release.py publish "${args[@]}"');
  });

  it("verifies shared component fixtures as raw bytes with Node crypto", async () => {
    const fixture = (name: string) => readFile(path.join(repositoryRoot, "test/release-feed", name));
    const key = await fixture("public.pem");
    const { archiveBase64 } = JSON.parse((await fixture("cases.json")).toString());
    const archive = Buffer.from(archiveBase64, "base64");
    for (const name of ["desktop", "daemon", "mac", "preview"]) {
      const bytes = await fixture(name + ".json");
      const signature = Buffer.from((await fixture(name + ".json.sig")).toString(), "base64");
      expect(verify("sha256", bytes, key, signature)).toBe(true);
      expect(verify("sha256", bytes.subarray(0, -1), key, signature)).toBe(false);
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
