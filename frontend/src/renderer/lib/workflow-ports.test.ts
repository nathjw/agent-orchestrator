import { draftOutputs, presentationText } from "./workflow-outputs";
import { expect, it } from "vitest";
import { fixtureDefinition } from "./workflow-fixtures.test-support";
import type { Catalogue } from "./workflow-definitions";
import { projection, type Fields } from "./workflow-session";
import { signalProblem, suggest } from "./workflow-composition";
import { workflowGraph } from "./workflow-graph";
import { availableSources, consumers, fits, agentFor, safeTypes } from "./workflow-ports";

const catalogue: Catalogue = {
	definitions: [{ ...fixtureDefinition("testdata/architecture"), published: true }],
	examples: [], replacement: "{}",
	contracts: [{ kind: "event", name: "ao.prOpened", result: "PullRequest", inputs: {} }],
};

it("offers prior call fields, joined lists and scoped event data without leaking branches", () => {
	const doc = projection(fixtureDefinition("testdata/panel").document)!;
	const steps = doc.steps as Fields[];
	steps.splice(1, 0, { id: "call", call: "team.architecture@1" }, { id: "check", agent: "reader" });
	doc.watch = [{ event: "ao.prOpened", steps: [{ agent: "reader" }] }];
	const graph = workflowGraph(doc)!;
	const [group, , check] = graph.main.nodes;
	const branch = availableSources(group.children[0].nodes[2], doc, catalogue);
	expect(branch.has("$general")).toBe(false);
	expect(branch.has("$reviews")).toBe(false);
	const options = availableSources(check, doc, catalogue);
	expect(options.get("$reviews")?.type).toBe("ReviewResult[]");
	expect(options.get("$reviews[].approved")?.type).toBe("Bool[]");
	expect(options.get("$reviews[].suggestions")?.type).toBe("Finding[][]");
	expect(options.has("$reviews[].suggestions[].description")).toBe(false);
	expect(options.get("$call.assessment.risks[].mitigation")?.type).toBe("Text?[]");
	expect(options.get("$call.safe")?.type).toBe("Bool");
	expect(options.has("$event")).toBe(false);
	const event = availableSources(graph.watch.nodes[0].children[0].nodes[0], doc, catalogue);
	expect(event.get("$event.head")?.type).toBe("Text");
	expect(event.has("$reviews")).toBe(false);
	expect(consumers(graph, group.value).map(n => n.title)).toEqual(["Combined"]);
});

it("keeps optional and list shapes distinct and tracks loop consumers", () => {
	const doc = projection(fixtureDefinition("testdata/specification").document)!;
	const graph = workflowGraph(doc)!;
	const [draft] = graph.main.nodes[0].children[0].nodes;
	const options = availableSources(draft, doc, catalogue);
	const previous = options.get("$state.previous")!;
	expect(previous.type).toBe("Artifact?");
	expect(fits(previous, "Artifact", doc)).toBe(false);
	expect(fits(previous, "Artifact?", doc)).toBe(true);
	expect(fits(options.get("$in.files")!, "Artifact?", doc)).toBe(false);
	expect(options.get("$state.notes")?.type).toBe("Text");
	expect(consumers(graph, draft.value)).toContain(graph.main.nodes[0]);
	expect(availableSources(graph.main.nodes[1], doc, catalogue).has("$state.notes")).toBe(false);
});

it("excludes service receipts, decisions, cycles and unsafe nested records from agent choices", () => {
	expect(safeTypes({ types: {
		Bad: { proof: "Receipt?" }, AlsoBad: { votes: "Decision[]" }, Wrapper: { nested: "Bad[]" },
		Loop: { next: "Loop" }, Good: { citations: "Artifact[]", level: { enum: ["low", "high"] } },
	} })).toEqual(["Text", "Bool", "Int", "Artifact", "Good"]);
});

it("only offers complete compatible fields and excludes circular records", () => {
	const doc = { types: { Output: { items: "Text[]", approved: "Bool" } } };
	const source = { ref: "$report", title: "Report", type: "Record" };
	expect(fits({ ...source, fields: { items: "Text[]", approved: "Bool" } }, "Output", doc)).toBe(true);
	expect(fits({ ...source, fields: { items: "Expression", approved: "Bool" } }, "Output", doc)).toBe(false);
	expect(fits({ ...source, type: "Loop" }, "Loop", { types: { Loop: { item: "Loop" } } })).toBe(false);
	expect(fits({ ...source, fields: { items: "Expression", approved: "Text" } }, "Output", doc)).toBe(false);
	expect(fits({ ...source, fields: { items: "Expression", renamed: "Unknown" } }, "Output", doc)).toBe(false);
});

it("uses the producing call's nested record schemas and validation when binding its result", () => {
	const ref = "team.source@1";
	const rule = { eq: ["$value.count", 1] };
	const source = JSON.stringify({
		outputs: { payload: "Payload" }, types: { Payload: { rows: "Row[]" }, Row: { count: "Int" } },
		validate: { Row: rule },
	});
	const caller = { types: { Payload: { rows: "Row[]" }, Row: { count: "Text" } } };
	const sources = availableSources({ available: [{ id: "load", call: ref }] }, caller, {
		...catalogue, definitions: [{ ref, source, revision: 1, published: true }],
	});
	const result = sources.get("$load.payload")!;
	const compatible = { types: { Batch: { rows: "Item[]" }, Item: { count: "Int" } }, validate: { Item: rule } };
	expect(fits(result, "Batch?", caller, compatible)).toBe(true);
	expect(fits(result, "Batch", caller, { ...compatible, validate: {} })).toBe(false);
	expect(fits(result, "Payload", caller)).toBe(false);
});

it("prefers the current compatible result and compares every nested list and optional marker", () => {
	const host: Catalogue = {
		...catalogue,
		templates: [{ref:"team.reader@1",revision:1,generation:1,published:true,archived:false,
 source:JSON.stringify({types:{ Record: { items: "Entry[]?" }, Entry: { notes: "Text?" } }, returns:"Record",inputs:{extra:"Record[]?"}})}],
	};
	const doc = { agents: { reader: {template:"team.reader@1"} }, types: {
		WrongList: { items: "Item?" }, WrongOptional: { items: "Item[]" }, WrongField: { items: "Required[]?" },
		Record: { items: "Item[]?" }, Alias: { items: "Item[]?" },
		Item: { notes: "Text?" }, Required: { notes: "Text" },
	}, inputs: { extra: "Alias[]?" } };
	const resolve = (result: string) => agentFor("reader", doc, host, result);
	expect(resolve("Alias")).toMatchObject({ result: "Alias", inputs: { extra: "Alias[]?" } });
	for (const wrong of ["WrongList", "WrongOptional", "WrongField"]) expect(resolve(wrong).result).toBe("Record");
});

it("preserves nested signal record fields and validation across aliases", () => {
	const rule = { eq: ["$value.ready", true] };
	const child = { signals: { items: "Group[]?" }, types: { Group: { list: "Item[]" }, Item: { ready: "Bool" } },
		validate: { Item: rule } };
	const caller = { signals: { items: "Batch[]?" }, types: { Batch: { list: "Entry[]" }, Entry: { ready: "Bool" } },
		validate: { Entry: rule } };
	expect(signalProblem(caller, child, "items")).toBe(false);
	expect(signalProblem({ ...caller, validate: {} }, child, "items")).toBe(true);
	expect(signalProblem({ ...caller, types: { ...caller.types, Entry: { ready: "Text" } } }, child, "items")).toBe(true);
	expect(signalProblem({ ...caller, signals: { items: "Batch?[]" } }, child, "items")).toBe(true);
});

it("retains child schemas through flatten, concat, forwarding and projections", () => {
	const ref = "team.source@1";
	const rule = { eq: ["$value.ready", true] };
	const payload = { item: "Artifact", ready: "Bool" };
	const child = { outputs: { items: "Payload[][]", more: "Payload[]" },
		types: { Payload: payload }, validate: { Payload: rule } };
	const caller = { inputs: { local: "Payload[]" }, types: {
		Payload: { ...payload, item: "Text" }, Bundle: { items: "Payload[]" },
	} };
	const compatible = { types: { Report: payload, Batch: { items: "Report[]" } }, validate: { Report: rule } };
	const sources = availableSources({ available: [
		{ id: "child", call: ref },
		{ id: "flat", transform: { items: { flatten: "$child.items" } } },
		{ id: "combined", transform: { items: { concat: ["$flat.items", "$child.more"] } } },
		{ id: "forward", transform: { items: "$combined.items" } },
		{ id: "bad", transform: { items: { concat: ["$child.more", "$in.local"] } } },
	] }, caller, { ...catalogue, definitions: [{ ref, source: JSON.stringify(child), revision: 1, published: true }] });
	for (const step of ["$flat", "$combined", "$forward"]) {
		const source = sources.get(step + ".items")!;
		expect(fits(source, "Payload[]", caller)).toBe(false);
		expect(fits(source, "Report[]", caller, compatible)).toBe(true);
		expect(fits(source, "Report[]", caller, { ...compatible, validate: {} })).toBe(false);
		expect(sources.get(step + ".items[].item")?.type).toBe("Artifact[]");
		expect(fits(sources.get(step)!, "Bundle", caller)).toBe(false);
		expect(fits(sources.get(step)!, "Batch", caller, compatible)).toBe(true);
		expect(suggest({ items: "Payload[]" }, new Map([[source.ref, source]]), caller)).toEqual({});
	}
	expect(fits(sources.get("$bad.items")!, "Payload[]", caller)).toBe(false);
	expect(fits(sources.get("$bad.items")!, "Report[]", caller, compatible)).toBe(false);
});

it("disambiguates named outputs and retains nested constraints across an unchanged transform", () => {
	const types = { Evaluation: { score: "Int", approved: "Bool" } };
	const validate = { Evaluation: "$value.approved" };
	const outputs = { "risk-file": "Artifact", risk_file: "Artifact", result: "Evaluation", possible: "Artifact?" };
	const version = { ref: "team.files@2", revision: 1, published: true, source: JSON.stringify({ types, validate, outputs }) };
	const available: Fields[] = [{ id: "review", call: version.ref }, { id: "map", transform: { assessment: "$review.result" } }];
	const doc = { types, validate };
	const sources = availableSources({ available }, doc, { ...catalogue, definitions: [version] });
	for (const port of ["risk-file", "risk_file"]) {
		const key = "$review." + port;
		expect(sources.get(key)?.title).toContain(key);
	}
	expect(fits(sources.get("$review.possible")!, "Artifact", doc)).toBe(false);
	expect(fits(sources.get("$map.assessment")!, "Evaluation", doc)).toBe(true);
	expect(fits(sources.get("$map.assessment")!, "Evaluation", doc, { types })).toBe(false);
	expect(sources.get("$map.assessment.score")?.type).toBe("Int");
});

it("distinguishes case-sensitive file keys in every presentation summary", () => {
	const doc = { outputs: { report: "Artifact", Report: "Artifact" },
		steps: [{ end: { report: "$first", Report: "$second" } }] };
	const selections = Object.keys(doc.outputs).map(key => {
		const choice = draftOutputs({ ...doc, deliverable: key });
		const text = presentationText(choice);
		expect(text).toContain(key);
		return text;
	});
	expect(new Set(selections).size).toBe(2);
});
