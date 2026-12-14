import { createHash } from "node:crypto";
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
    const [build, publish] = rest.split("\n  publish:\n");
    expect(workflow).not.toMatch(/pull_request|AO_RELEASE_|secrets\./);
    expect(prepare).toContain("name: Tag and release client and daemon");
    expect(prepare).toContain("tags: ['v*']");
    expect(prepare).toContain("workflow_dispatch:");
    expect(prepare).toContain("github.repository == 'nathanw-io/agent-orchestrator'");
    expect(prepare).toContain("inputs.tag || github.ref_name");
    expect(prepare).toContain("if: github.event_name == 'workflow_dispatch'");
    expect(prepare).toContain('matrix --tag "$RELEASE_TAG" --targets all');
    expect(prepare).toContain('-f ref="refs/tags/$RELEASE_TAG" -f sha="$GITHUB_SHA"');
    expect(build).toContain("needs: prepare");
    expect(build).toContain("python -m unittest discover");
    expect(build).toContain("fromJSON(needs.prepare.outputs.matrix)");
    expect(build).toContain("ref: refs/tags/${{ env.RELEASE_TAG }}");
    expect(workflow).not.toMatch(/actions\/(upload|download)-artifact|--clobber/);
    expect(prepare).toContain("--verify-tag --draft");
    expect(prepare).toContain("gh release create");
    const [tests, staging] = build.split("      - name: Upload verified files to the draft");
    expect(tests).not.toContain("GH_TOKEN");
    expect(tests).toContain("persist-credentials: false");
    expect(tests).toContain("scripts/asb-container/smoke.py");
    expect(staging).toContain("--json isDraft");
    expect(staging).toContain('gh release upload "$RELEASE_TAG"');
    expect(build).not.toMatch(/gh release (edit|create)|scripts\/release.py publish/);
    expect(publish).toContain('gh release download "$RELEASE_TAG"');
    expect(publish).toContain("needs: build");
    expect(publish).toContain("ref: refs/heads/main");
    expect(publish).toContain('--targets all');
    expect(publish).toContain('scripts/release.py upload "${args[@]}"');
    expect(publish).toContain('scripts/release.py publish "${args[@]}"');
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
