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

  it("keeps local reusable workflow and action references valid", async () => {
    for (const { contents } of await readWorkflows()) {
      for (const [, reference] of contents.matchAll(/uses:\s*(\.\/[^\s#]+)/g)) {
        await expect(stat(path.resolve(repositoryRoot, reference))).resolves.toBeDefined();
      }
    }
  });
});
