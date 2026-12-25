import { expect, it } from "vitest";
import { addBranch, addRoleBranch, canMove, insertKinds, insertStep, moveNode, removeNode } from "./workflow-edits";
import { visibleScope, visualNodeLimit, workflowGraph } from "./workflow-graph";
import { fixtureDefinition, workflowFixtures } from "./workflow-fixtures.test-support";
import { editFields, openSession, projection, travel, type Fields } from "./workflow-session";

function graphFor(...args: Parameters<typeof workflowGraph>) {
	const graph = workflowGraph(...args);
	if (!graph) throw new Error("Expected a visual projection");
	return graph;
}

const fixture = (name: string) => projection(fixtureDefinition(name).document)!;

it.each(workflowFixtures)("projects %s without inventing references, ids or steps", name => {
	const doc = fixture(name);
	const graph = graphFor(doc);
	expect(graph.main.nodes.map(n => n.value)).toEqual(doc.steps);
	expect(Array.from(graph.nodes.values()).flatMap(n => n.problems)).toEqual([]);
	expect(projection(fixtureDefinition(name).document)).toEqual(doc);
});

it("keeps the ordered join and distinguishes bindings from sequence edges", () => {
	const doc = fixture("testdata/panel");
	const graph = graphFor(doc);
	const [fork, combine, end] = graph.main.nodes;
	const branches = fork.children[0].nodes;
	expect(branches.map(n => n.title)).toEqual(["General", "Intent", "Compliance", "Security"]);
	expect(branches[1].sources).toEqual(["$in.pr", "$in.prompt", "$in.files"]);
	expect(combine.sources).toContain("$reviews[].approved");
	expect(end.detail).toBe("PanelReport");
	expect(graph.edges.filter(e => e.meaning === "split").map(e => e.to)).toEqual(branches.map(n => n.path));
	expect(graph.edges.filter(e => e.meaning === "join").map(e => e.from)).toEqual(branches.map(n => n.path));
	expect(graph.edges).toContainEqual({ from: fork.path + ".join", to: combine.path, meaning: "next" });
	expect(moveNode(doc, branches[0], combine)).toBeUndefined();
	expect(moveNode(doc, combine, end)).toBeUndefined();
	expect(graphFor(moveNode(doc, combine, fork)!.doc).main.nodes[0].problems[0]).toContain("Reviews");
	expect(graphFor(removeNode(doc, combine)!.doc).main.nodes[1].problems).toEqual(["Combined is unavailable. Choose an earlier value."]);
	expect(insertKinds(graph.main, 2)).not.toContain("End");
	expect(insertKinds(graph.main, 3)).toEqual([]);
});

it("creates a named group and limits duplicates to eight independent results", () => {
	let doc: Fields = { steps: [{ id: "reader", transform: {} }] };
	let graph = graphFor(doc);
	doc = insertStep(doc, graph, graph.main, 1, "Parallel")!.doc;
	for (let i = 2; i < 8; i++) {
		graph = graphFor(doc);
		const branches = graph.main.nodes[1].children[0];
		doc = addBranch(doc, graph, branches, branches.nodes[0])!.doc;
	}
	graph = graphFor(doc);
	const group = graph.main.nodes[1];
	const scope = group.children[0];
	expect(group.value.join).toBe("all");
	expect(new Set(Array.from(graph.nodes.values(), n => n.value.id)).size).toBe(10);
	expect(addBranch(doc, graph, scope, scope.nodes[0])).toBeUndefined();
	expect(insertKinds(scope, 1)).toEqual([]);
	expect(insertStep(doc, graph, scope, 1, "End")).toBeUndefined();
	expect(canMove(scope.nodes[0], scope.nodes[7])).toBe(true);
});

it("keeps anonymous exits, handler-local events and nested repeats in separate scopes", () => {
	const doc = fixture("implementation");
	const graph = graphFor(doc);
	const [review, ci] = graph.watch.nodes;
	const handler = review.children[0];
	expect(visibleScope(graph, review.path)).toBe(handler);
	expect(insertKinds(handler, 1)).not.toContain("End");
	expect(insertKinds(handler, 1)).toContain("Action");
	expect(graph.edges.filter(e => e.from === review.path)).toEqual([
		{ from: review.path, to: handler.nodes[0].path, meaning: "handler" },
	]);
	expect(canMove(handler.nodes[0], ci.children[0].nodes[0])).toBe(false);
	const changed = insertStep(doc, graph, handler, 0, "Repeat")!;
	const nested = graphFor(changed.doc).nodes.get(changed.selection)!.children[0];
	expect(nested.event).toBe("ao.reviewBatch");
	expect(insertKinds(nested, 0)).not.toContain("End");
	expect(changed.doc.steps).toEqual(doc.steps);
	expect((changed.doc.watch as Fields[])[1]).toEqual(ci.value);
});

it("prevents closing both exits before another step, including after an anonymous edit and undo", () => {
	const definition = fixtureDefinition("testdata/specification");
	const doc = projection(definition.document)!;
	const graph = graphFor(doc);
	const body = graph.main.nodes[0].children[0];
	const [approve, reject] = body.nodes.slice(2);
	expect(insertKinds(approve.children[1], 0)).not.toContain("End");
	expect(insertKinds(reject.children[1], 0)).toContain("End");
	const move = moveNode(doc, reject, approve)!;
	const before = { ...openSession({ definition }), selection: reject.path };
	const after = editFields(before, move.doc);
	expect(after.selection).toBe(move.selection);
	expect(travel(after).selection).toBe(reject.path);
	expect(travel(travel(after), true).selection).toBe(move.selection);
	const edit = insertStep(doc, graph, reject.children[1], 0, "End")!;
	const next = graphFor(edit.doc);
	expect(visibleScope(next, edit.selection).lane).toBe("else");
	expect(next.nodes.get(reject.path)?.terminal).toBe(true);
	expect(next.nodes.get(approve.path)?.children[0].nodes[0].value).toEqual({ end: { spec: "$draft", approval: "$decision" } });
});

it("surfaces missing inputs without confusing literal strings, prompts and scoped references", () => {
	const doc: Fields = { steps: [
		{ id: "read", agent: "reader", prompt: "$example", with: { brief: "$in.prompt", escaped: "$$quoted" } },
		{ id: "nested", parallel: [{ id: "left", transform: { title: "$read" } }, { id: "right", transform: { title: "$left" } }], join: "all" },
	] };
	const graph = graphFor(doc);
	expect(graph.main.nodes[0].problems).toEqual(["Task description is unavailable. Choose an earlier value."]);
	const [left, right] = graph.main.nodes[1].children[0].nodes;
	expect(left.problems).toEqual([]);
	expect(right.problems).toEqual(["Left is unavailable. Choose an earlier value."]);
});

it("adds a compatible local reviewer with declared inputs and never rewrites the existing roster", () => {
	const doc = fixture("testdata/panel");
	doc.agents = {
		reviewer: { inputs: { pr: "PullRequest" }, returns: "ReviewResult" },
		other: { inputs: { missing: "Artifact" }, returns: "ReviewResult" },
		reader: { inputs: {}, returns: "Artifact" },
	};
	const graph = graphFor(doc);
	const group = graph.main.nodes[0].children[0];
	expect(addRoleBranch(doc, graph, group, "reader")).toBeUndefined();
	expect(addRoleBranch(doc, graph, group, "other")).toBeUndefined();
	const edit = addRoleBranch(doc, graph, group, "reviewer")!;
	const next = graphFor(edit.doc);
	expect(next.nodes.get(edit.selection)?.value).toMatchObject({
		agent: "reviewer", session: "fresh", returns: "ReviewResult", with: { pr: "$in.pr" },
	});
	expect(next.main.nodes[0].children[0].rows.slice(0, 4)).toEqual(group.rows);
	expect(next.nodes.get(edit.selection)?.bindings).toEqual([{ name: "pr", type: "PullRequest", source: "$in.pr" }]);
});

it("opens nested parallel groups and checks missing contract inputs", () => {
	const doc: Fields = {
		agents: { reader: { inputs: { file: "Artifact", hint: "Text?" }, returns: "Text", harness: "codex", model: "default", effort: "default", instructions: "Read the file." } },
		steps: [{ id: "a", parallel: [{ id: "b", parallel: [{ id: "r", agent: "reader", with: {} }], join: "all" }], join: "all" }],
	};
	const graph = graphFor(doc);
	const inner = graph.main.nodes[0].children[0].nodes[0].children[0];
	expect(visibleScope(graph, inner.path)).toBe(inner);
	expect(visibleScope(graph, inner.nodes[0].path)).toBe(inner);
	expect(inner.nodes[0].problems).toEqual(["R needs a file."]);
	expect(removeNode(doc, inner.nodes[0])).toBeUndefined();
});

it("bounds the total visual projection across branches, exits and handlers", () => {
	const steps = Array.from({ length: visualNodeLimit - 2 }, () => ({ id: "x" }));
	const watch = [{ event: "ao.reviewBatch", steps: [{ action: "ao.requestNativeReview" }] }];
	expect(workflowGraph({ steps, watch })).toBeDefined();
	expect(workflowGraph({ steps: [...steps, { if: true, then: [{ parallel: [{ id: "x" }] }] }], watch })).toBeUndefined();
	expect(workflowGraph({ steps: [], watch: [{ event: "ao.reviewBatch", steps: [...steps, ...steps] }] })).toBeUndefined();
});
