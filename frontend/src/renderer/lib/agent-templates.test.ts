import { expect, it } from "vitest";
import { fixtureDefinition, fixtureTemplates } from "./workflow-fixtures.test-support";
import { assignAgent, materialize, portableAgent, templateDraft, templateFamilies, updateTemplate } from "./agent-templates";
import { editFields, openSession, projection, travel, type Fields } from "./workflow-session";
import { renameAgent } from "./workflow-edits";
import { workflowGraph } from "./workflow-graph";

const security = fixtureTemplates.find(t => t.ref === "ao.security-reviewer@1")!;
const settings = projection(security.source)!;

it("chooses exact numeric publications after filtering and keeps older versions and identical names distinct", () => {
	const versions = [9, 12, 10].map(v => ({ ...security, included: false, ref: "team.api@" + v }));
	const list = [security, ...versions, { ...versions[0], ref: "team.api@13", published: false },
		{ ...versions[0], ref: "team.retired@1", archived: true }];
	expect(templateFamilies(list, "boundaries").map(g => g.best.ref)).toEqual(["team.api@12", security.ref]);
	expect(templateFamilies(list, "team.api@9")[0].versions.map(t => t.ref)).toEqual(["team.api@12", "team.api@10", "team.api@9"]);
	expect(templateFamilies(list, "", true).map(g => g.best.ref)).toEqual(["team.retired@1"]);
});

it("preserves unrepresentable input labels and nested validation through unrelated changes", () => {
	const d = templateDraft("team.api@1", settings);
	const bad = updateTemplate(d, {}, [["pr", "PullRequest"], ["pr", "Artifact[]?"]]);
	expect(updateTemplate(bad, { name: "New" }).rows).toEqual(bad.rows);
	const fixed = updateTemplate(bad, {}, [["brief", "Artifact[]?"], ["pr", "PullRequest"]]);
	expect(fixed.rows).toBeUndefined();
	expect(fixed.doc).toMatchObject({ inputs: { brief: "Artifact[]?", pr: "PullRequest" }, types: settings.types, validate: settings.validate });
});

it("extracts only the reachable closure, keeps false rules and excludes assignment, authority and unrelated records", () => {
	const owner = { types: { File: { contents: "Artifact" }, Report: { files: "File[]?" }, Private: { secret: "Text" } },
		validate: { File: false, Report: { empty: "$value.files" }, Private: true } };
	const fields = { harness: "codex", model: "default", effort: "high", instructions: "Check", inputs: {}, returns: "Report" };
	const extracted = portableAgent({ ...fields, prompt: "private", id: "task", with: { file: "id" }, account: "private",
		permissions: "write", credentials: "secret" }, owner);
	expect(extracted).toEqual({ ...fields, types: { File: owner.types.File, Report: owner.types.Report },
		validate: { File: false, Report: owner.validate.Report } });
});

it("renames conflicts throughout nested records, reuses equivalent declarations and undoes the whole assignment", () => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = projection(definition.document)!;
	const original = structuredClone(doc);
	(doc.types as Fields).Finding = { old: "Bool" };
	(doc.types as Fields).FindingAgent = { taken: "Bool" };
	const copy = materialize(doc, settings);
	expect(copy.conflicts).toEqual(expect.arrayContaining(["Finding → FindingAgent2", "ReviewResult → ReviewResultAgent"]));
	expect(copy.agent.inputs).toEqual({ pr: "PullRequest" });
	expect(copy.document).toMatchObject({ types: { Finding: { old: "Bool" }, FindingAgent: { taken: "Bool" },
		FindingAgent2: (original.types as Fields).Finding, ReviewResultAgent: { suggestions: "FindingAgent2[]" } },
		validate: { ReviewResultAgent: (original.validate as Fields).ReviewResult } });
	expect(materialize(copy.document, settings).added).toEqual([]);
	const node = workflowGraph(doc)!.main.nodes[0].children[0].nodes[3];
	node.value.session = "reuse";
	const next = assignAgent(copy.document, node, "audit", copy.agent);
	const before = openSession({ definition: { ...definition, document: JSON.stringify(doc) } });
	const after = editFields(before, next, false, node.path);
	expect(projection(travel(after).definition.document)).toEqual(doc);
	expect(projection(travel(travel(after), true).definition.document)).toEqual(next);
	expect(workflowGraph(next)!.nodes.get(node.path)?.value).toEqual({ ...node.value, agent: "audit" });
	expect((next.agents as Fields).security).toEqual({ template: security.ref });
});

it("reserves unresolved step references during rename and split without treating input data as a step", () => {
	const doc = projection(fixtureDefinition("testdata/panel").document)!;
	doc.watch = [{ steps: [{ then: [{ agent: "audit" }] }] }];
	const node = [...workflowGraph(doc, [], fixtureTemplates)!.nodes.values()].find(n => n.value.agent === "security")!;
	expect(renameAgent(doc, "security", "audit")).toBe(doc);
	expect(assignAgent(doc, node, "audit", { template: security.ref })).toBe(doc);
	node.value.with = { agent: "payload" };
	expect(renameAgent(doc, "security", "payload")).not.toBe(doc);
});
