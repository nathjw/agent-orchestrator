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
    const [build, finalJobs] = rest.split("\n  publish:\n");
    const [publish, verify] = finalJobs.split("\n  verify:\n");
    expect(workflow).not.toMatch(/pull_request|AO_RELEASE_|secrets\./);
    expect(prepare).toContain("name: Tag and release client and daemon");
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
    expect(publish).toContain("needs: build");
    expect(publish).toContain("ref: refs/heads/main");
    const commands = publish.replace(/\s+/g, " ");
    expect(commands).toContain('--targets "$RELEASE_TARGETS") python scripts/release.py upload "${args[@]}"');
    expect(commands).toContain('--targets "$RELEASE_TARGETS") python scripts/release.py publish "${args[@]}"');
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
