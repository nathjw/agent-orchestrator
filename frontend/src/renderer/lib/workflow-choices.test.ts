import { expect, it } from "vitest";
import { workflowSupported } from "../hooks/useTaskTypes";
import { workflowChoices } from "./workflow-choices";
import { callChoices, panelChoices, pinCall, wireIssues } from "./workflow-composition";
import { nextVersion, projectRef, type Catalogue, type Definition } from "./workflow-definitions";
import { fixtureDefinition } from "./workflow-fixtures.test-support";
import { workflowGraph } from "./workflow-graph";
import { availableSources } from "./workflow-ports";
import { projection, type Fields } from "./workflow-session";

function version(v: number, id = "team.design-first"): Definition {
	const ref = id + "@" + v;
	return { ref, revision: 300 - v, published: true, taskType: "implementation", source: JSON.stringify({ id: ref, inputs: {}, steps: [] }) };
}

it("groups the exact ID independently of display name, storage counter, eligibility and input order", () => {
	const family = { name: "Implementation", generation: 1, description: "Build", archived: false };
	const definitions = [
		...[1, 10, 2, 9].map(v => version(v)), { ...version(12), taskType: undefined }, { ...version(13), published: false },
		version(1, "ao.implementation"), { ...version(1, "team.implementation"), family },
		{ ...version(4, "other.team.implementation"), family },
		{ ...version(2, "archived"), family: { ...family, archived: true } }, version(0), version(1, "bad@id"),
	];
	for (const rows of [definitions, definitions.toReversed()]) {
		const { families, names, byRef } = workflowChoices(rows, d => d.taskType ? {} : { blocked: "Reusable only" });
		expect(families.map(f => f.best.ref)).toEqual(["team.design-first@10", "ao.implementation@1", "other.team.implementation@4", "team.implementation@1"]);
		expect(families[0].versions.map(v => v.version)).toEqual([12, 10, 9, 2, 1]);
		expect(names.get("implementation")).toBe(3);
		expect(byRef.get("archived@2")?.definition.family?.archived).toBe(true);
	}
});

it("keeps hundreds of supported versions behind four suggestions", () => {
	const definitions = Array.from({ length: 800 }, (_, i) => version(Math.floor(i / 4) + 1, "team.build." + (i % 4)));
	const choices = workflowChoices(definitions, () => ({}));
	expect(choices.families.map(f => f.best.version)).toEqual([200, 200, 200, 200]);
	const types = [{ type: "implementation", workflowRefs: definitions.map(d => d.ref) }] as Parameters<typeof workflowSupported>[1];
	for (const { ref } of definitions) expect(workflowSupported({ workflowRef: ref }, types)).toBe(true);
});

it("ranks actual ports, recursion, expanded work and panel contracts independently before grouping", () => {
	const doc = { id: "team.parent@1", steps: [{ end: {} }] };
	const catalogue: Catalogue = {
		definitions: [9, 10, 12, 14, 15, 16].map(v => v === 12 ? { ...version(v), source: '{"inputs":{"plan":"Artifact"}}' } : version(v)),
		contracts: [], examples: [], replacement: "", maxExpanded: 128, maxDepth: 8,
		calls: Object.fromEntries([9, 10, 12, 14, 15, 16].map(v => [version(v).ref, {
			reviewers: ["general"], expanded: v === 15 ? 128 : 1, depth: v === 16 ? 8 : 1,
			dependencies: v === 14 ? [doc.id] : [], panelIssue: v === 10 || v === 12 ? "Extra bindings" : undefined,
		}])),
	};
	const scope = workflowGraph(doc)!.main;
	const calls = callChoices(catalogue, doc, scope, {}, new Map());
	expect(calls.families[0].best.version).toBe(10);
	expect(calls.byRef.get(version(12).ref)?.manual).toContain("plan");
	expect(calls.byRef.get(version(14).ref)?.blocked).toContain("Recursive");
	expect(calls.byRef.get(version(15).ref)?.blocked).toContain("expanded");
	expect(calls.byRef.get(version(16).ref)?.blocked).toContain("nesting");
	expect(callChoices(catalogue, doc, scope, {}, new Map([["$plan", { ref: "$plan", type: "Artifact", title: "Plan" }]])).families[0].best.version).toBe(12);
	const panels = panelChoices(catalogue, doc, {}, {});
	expect(panels.families[0].best.version).toBe(9);
	expect(panels.byRef.get(version(12).ref)?.blocked).toMatch(/manually/);
});

it("reserves identities across gaps and never wraps an exhausted family", () => {
	expect(nextVersion("a@9", ["a@12", "a@10", "a@14", "b@99"])).toBe("a@15");
	expect(nextVersion("a@9", ["a@999999999"])).toBeUndefined();
	expect(projectRef("Release", ["team.release", "team.release-2@3"])).toBe("team.release-3@1");
	expect(projectRef("設計", [])).toBe("team.workflow@1");
});

it.each([false, true])("ranks an added required input using the pin's suggested binding (exact match %s)", exact => {
	const step = { id: "design", call: version(9).ref };
	const inputs: Fields = { prompt: "Text", notes: "Text" };
	if (exact) inputs.title = "Text";
	const doc = { id: "team.parent@1", inputs, steps: [step] };
	const latest = { ...version(12), source: JSON.stringify({ inputs: { title: "Text" } }) };
	const catalogue: Catalogue = { definitions: [version(9), latest], contracts: [], examples: [], replacement: "" };
	const graph = workflowGraph(doc)!;
	const sources = availableSources(graph.main.nodes[0], doc, catalogue);
	const choices = callChoices(catalogue, doc, graph.main, step, sources, graph);
	expect(choices.families[0].best.version).toBe(exact ? 12 : 9);
	expect(choices.byRef.get(latest.ref)?.manual).toBe(exact ? undefined : "Connect inputs manually · title");
	expect(pinCall(step, latest, graph.main, catalogue, doc, sources).with).toEqual(exact ? { title: "$in.title" } : {});
});

it.each([true, false])("resolves same-named records independently for each candidate (bound %s)", bound => {
	const step: Fields = { id: "design", call: version(9).ref, with: bound ? { payload: "$in.payload" } : {} };
	const doc = { id: "team.parent@1", inputs: { payload: "Payload" }, types: { Payload: { count: "Int" } }, steps: [step] };
	const catalogue: Catalogue = {
		definitions: [9, 12].map(n => ({ ...version(n), source: JSON.stringify({
			inputs: { payload: "Payload" }, types: { Payload: { count: n === 9 ? "Int" : "Text" } },
		}) })),
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const sources = availableSources(graph.main.nodes[0], doc, catalogue);
	const choices = callChoices(catalogue, doc, graph.main, step, sources, graph);
	expect(choices.families[0].best.version).toBe(9);
	expect(choices.byRef.get(version(12).ref)?.manual).toContain("payload");
	const pin = (index: number) => pinCall(step, catalogue.definitions[index], graph.main, catalogue, doc, sources);
	expect(pin(0).with).toEqual({ payload: "$in.payload" });
	expect(pin(1).with).toEqual(bound ? { payload: "$in.payload" } : {});
	const changed = { ...doc, steps: [pin(1)] };
	expect(wireIssues(workflowGraph(changed)!, catalogue, changed).main.nodes[0].problems)
		.toContainEqual(expect.stringMatching(bound ? /validation rules|needs/ : /needs payload/));
});

it.each([
	["bound integer", "Artifact", "spec", "count"],
	["consumed output", "Int", "result", "spec"],
] as const)("retains the compatible version for a %s", (_, type, output, problem) => {
	const step = { id: "design", call: version(9).ref, with: { count: 3 } };
	const doc = { id: "team.parent@1", steps: [step, { end: { spec: "$design.spec" } }] };
	const catalogue: Catalogue = {
		definitions: [9, 12].map(n => ({ ...version(n), source: JSON.stringify({
			inputs: { count: n === 9 ? "Int" : type }, outputs: { [n === 9 ? "spec" : output]: "Artifact" },
		}) })),
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const choices = callChoices(catalogue, doc, graph.main, step, new Map(), graph);
	expect(choices.families[0].best.version).toBe(9);
	expect(choices.byRef.get(version(12).ref)?.manual).toContain(problem);
});

it("only checks outputs used in the replaced call's own scope", () => {
	const left = { id: "design", call: version(9).ref };
	const right = { id: "design", call: version(9).ref };
	const doc = { id: "team.parent@1", steps: [{ if: true,
		then: [left, { end: { spec: "$design.spec" } }],
		else: [right, { end: { spec: "$design.result" } }],
	}] };
	const catalogue: Catalogue = {
		definitions: [9, 12].map(n => ({ ...version(n), source: JSON.stringify({
			inputs: {}, outputs: n === 9 ? { spec: "Artifact", result: "Artifact" } : { result: "Artifact" },
		}) })),
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const [yes, no] = graph.main.nodes[0].children;
	expect(callChoices(catalogue, doc, yes, left, new Map(), graph).families[0].best.version).toBe(9);
	expect(callChoices(catalogue, doc, no, right, new Map(), graph).families[0].best.version).toBe(12);
});

it("checks Design first outputs with the inferred type of concatenated lists", () => {
	const doc = projection(fixtureDefinition("testdata/design").document)!;
	const spec = { ...fixtureDefinition("testdata/specification"), published: true };
	const ref = "team.specification@12";
	const renamed = spec.document!.replace(spec.ref, ref).replaceAll('"spec":', '"result":');
	const catalogue: Catalogue = {
		definitions: [spec, { ...spec, ref, document: renamed, source: renamed }],
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const design = graph.main.nodes.find(n => n.value.id === "design")!;
	const sources = availableSources(design, doc, catalogue);
	expect(sources.get("$context.files")?.type).toBe("Artifact[]");
	const choices = callChoices(catalogue, doc, design.scope, design.value, sources, graph);
	expect(choices.families[0].best.ref).toBe(spec.ref);
	expect(choices.byRef.get(spec.ref)?.manual).toBeUndefined();
	expect(choices.byRef.get(ref)?.manual).toContain("spec");
});

it("checks complete parallel join results even when only one output is projected", () => {
	const left = { id: "left", call: version(9).ref };
	const right = { id: "right", call: version(9).ref };
	const doc: Fields = { id: "team.parent@1", steps: [
		{ id: "group", parallel: [left, right], join: "all" }, { end: { specs: "$group[].spec" } },
	] };
	const catalogue: Catalogue = {
		definitions: [9, 12].map(n => ({ ...version(n), source: JSON.stringify({
			inputs: {}, outputs: n === 9 ? { spec: "Artifact" } : { spec: "Artifact", extra: "Text" },
		}) })),
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const scope = graph.main.nodes[0].children[0];
	const choices = callChoices(catalogue, doc, scope, left, new Map(), graph);
	expect(choices.families[0].best.version).toBe(9);
	expect(choices.byRef.get(version(12).ref)?.manual).toMatch(/parallel/i);
	// A broken imported branch can be repaired by matching its sibling.
	left.call = version(12).ref;
	const repaired = callChoices(catalogue, doc, scope, left, new Map(), graph);
	expect(repaired.families[0].best.version).toBe(9);
	expect(repaired.byRef.get(version(9).ref)?.manual).toBeUndefined();
});

it("only suggests reserved review evidence and the same plan the lead received", () => {
	const doc = { inputs: { approved: "Artifact" }, steps: [{ agent: "task.lead", with: { plan: "$in.approved" } }] };
	const panel = { ...version(1), source: JSON.stringify({ inputs: { pr: "PullRequest", spec: "Artifact" } }) };
	const scope = { ...workflowGraph(doc)!.main, event: "ao.reviewTarget" };
	const catalogue: Catalogue = { definitions: [panel], contracts: [], examples: [], replacement: "" };
	const sources = new Map([
		["$in.spec", { title: "Draft", ref: "$in.spec", type: "Artifact" }],
		["$in.pr", { title: "PR", ref: "$in.pr", type: "PullRequest" }],
		["$in.approved", { title: "Approved", ref: "$in.approved", type: "Artifact" }],
		["$reserve", { title: "Review", ref: "$reserve", type: "PullRequest", producer: { id: "reserve", action: "ao.reserveReview" } }],
	]);
	expect(pinCall({}, panel, scope, catalogue, doc, sources).with).toEqual({ pr: "$reserve", spec: "$in.approved" });
	sources.delete("$reserve");
	sources.delete("$in.approved");
	expect(pinCall({}, panel, scope, catalogue, doc, sources).with).toEqual({});
});

it("ranks a parallel call against the child schema preserved by its sibling's flatten", () => {
	const source = version(1, "team.source");
	source.source = JSON.stringify({ outputs: { items: "Payload[][]" }, types: { Payload: { file: "Artifact" } } });
	const call = { id: "check", call: version(9).ref };
	const doc: Fields = { id: "team.parent@1", types: { Payload: { file: "Text" } }, steps: [
		{ id: "child", call: source.ref },
		{ id: "group", parallel: [call, { id: "batch", transform: { items: { flatten: "$child.items" } } }], join: "all" },
	] };
	const catalogue: Catalogue = {
		definitions: [source, ...[9, 12].map(n => ({ ...version(n), source: JSON.stringify({
			outputs: { items: "Payload[]" }, types: { Payload: { file: n === 9 ? "Artifact" : "Text" } },
		}) }))],
		contracts: [], examples: [], replacement: "",
	};
	const graph = workflowGraph(doc)!;
	const scope = graph.main.nodes[1].children[0];
	const choices = callChoices(catalogue, doc, scope, call, new Map(), graph);
	expect(choices.byRef.get(version(9).ref)?.manual).toBeUndefined();
	expect(choices.byRef.get(version(12).ref)?.manual).toMatch(/parallel/i);
});
