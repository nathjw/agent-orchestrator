import { load } from "js-yaml";
import { expect, it } from "vitest";
import { newWorkflow } from "./workflow-definitions";
import { fixtureDefinition, workflowFixtures } from "./workflow-fixtures.test-support";
import { acknowledge, dirty, editFields, openSession, parsed, projection, transact, travel } from "./workflow-session";

it.each(workflowFixtures)("round-trips the full %s document through repeated source and structure edits", (name) => {
	const initial = fixtureDefinition(name);
	const doc = projection(initial.document)!;
	const copy = newWorkflow("team.copy@1", initial);
	expect(copy.definition.ref).not.toBe(initial.ref);
	let s = openSession(copy);
	for (let pass = 0; pass < 3; pass++) {
		const withComment = "# still editing\n" + s.definition.source;
		const document = JSON.stringify(load(withComment));
		s = transact(s, { ...s.definition, source: withComment, document: undefined });
		s = parsed(s, { ...s.definition, document, source: "normalised by host" });
		expect(s.definition.source).toBe(withComment);
		s = editFields(s, { ...projection(s.definition.document)!, id: "team.check@" + (pass + 1) });
		expect(load(s.definition.source)).toEqual({ ...doc, id: s.definition.ref });
		expect(projection(s.definition.document)?.agents).toEqual(projection(initial.document)?.agents);
		expect(travel(s).definition.source).toBe(withComment);
	}
});

it("moves a nested selection, falls back on deletion, and keeps revisions out of history", () => {
	const a = { id: "first", wait: "a" };
	const b = { id: "second", wait: "b" };
	const initial = { id: "team.test@1", steps: [{ id: "fork", parallel: [a, b] }] };
	const definition = { ref: initial.id, revision: 4, source: JSON.stringify(initial), document: JSON.stringify(initial), published: false };
	const start = { ...openSession({ definition }), selection: "$.steps.0.parallel.1" };
	const moved = editFields(start, { ...initial, steps: [{ id: "fork", parallel: [b, a] }] });
	expect(moved.selection).toBe("$.steps.0.parallel.0");
	const removed = editFields(moved, { ...initial, steps: [{ id: "fork", parallel: [a] }] });
	expect(removed.selection).toBe("$.steps.0.parallel");
	const saved = acknowledge(removed, { ...removed.definition, revision: 5 });
	expect(dirty(saved)).toBe(false);
	const undone = travel(saved);
	expect(undone.selection).toBe(moved.selection);
	expect(undone.definition.revision).toBe(5);
	expect(travel(undone).selection).toBe(start.selection);
	expect(travel(undone, true).definition).toEqual(saved.definition);
	const renamed = editFields(undone, { ...initial, id: "team.test@2" });
	expect(renamed.definition.revision).toBe(0);
	expect(renamed.future).toEqual([]);
	expect(travel(renamed).definition.revision).toBe(5);
});

it("retains a nested anonymous selection when a save reorders fields or preserves identical siblings", () => {
	const doc = { id: "team.test@1", steps: [{ if: "$ctx.assign", then: [{ emit: "ready", value: "$event" }, { emit: "ready", value: "$event" }] }] };
	const definition = { ref: doc.id, revision: 1, source: JSON.stringify(doc), document: JSON.stringify(doc), published: false };
	const start = { ...openSession({ definition }), selection: "$.steps.0.then.1" };
	const canonical = JSON.stringify({ id: doc.id, steps: [{ then: doc.steps[0].then, if: "$ctx.assign" }] });
	expect(acknowledge(start, { ...definition, revision: 2, document: canonical }).selection).toBe(start.selection);
});
