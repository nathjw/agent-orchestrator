import { expect, it } from "vitest";
import { frozenMerge, mergeEvidence, mergeSource } from "./automation-merge";

it("verifies the stream, repository, provider link and frozen run identity", () => {
	const scope = "github.com/acme/widgets";
	const stream = mergeSource + "@" + scope;
	const url = "https://" + scope + "/pull/431";
	const fields = { prNumber: { integer: 431 }, repository: { text: scope }, targetBranch: { text: "main" },
		attribution: { text: "ao" }, mergeCommit: { text: "a".repeat(40) }, prLink: { text: url } };
	expect(mergeEvidence(stream, { fields })?.url).toBe(url);
	expect(mergeEvidence(stream + "-other", { fields })).toBeUndefined();
	expect(mergeEvidence(stream, { fields: { ...fields, prLink: { text: url + "?token=private" } } })?.url).toBeUndefined();
	expect(mergeEvidence(stream, { fields: { ...fields, attribution: { text: "unknown" } } })?.url).toBeUndefined();
	const run = { id: "r", automationId: "a", revision: 2, source: "retry" };
	const brief = JSON.stringify({ trigger: { runId: run.id, automationId: "a", revision: 2, event: { source: mergeSource, scope, fields } } });
	expect(frozenMerge(brief, run)).toBe("PR #431 · main · Commit aaaaaaa");
	expect(frozenMerge(brief, { ...run, revision: 3 })).toBeUndefined();
});
