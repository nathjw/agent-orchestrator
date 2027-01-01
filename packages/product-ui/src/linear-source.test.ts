import { expect, it } from "vitest";
import { frozenLinear, knownLinear, linearEvidence, linearPermission, linearReadds, linearSamples, linearSource, selectedLinear } from "./linear-source";

const root = "a".repeat(64);
const label = "22222222-2222-4222-8222-222222222220";
const scope = root + "." + label;
const stream = linearSource + "@" + scope;
const trigger = { source: linearSource, scope, match: "all", permission: linearPermission,
	filters: [{ field: "priority", operator: "equals", value: { integer: 0 } }] };
const samples = linearSamples(trigger);

it("keeps zero priority, rejects unsupported rules and never grants a missing catalog permission", () => {
	expect(knownLinear(trigger)).toBe(true);
	expect(samples[0].fields?.priority.integer).toBe(0);
	expect(knownLinear({ ...trigger, match: "any" })).toBe(false);
	expect(knownLinear({ ...trigger, filters: trigger.filters.concat(trigger.filters) })).toBe(false);
	expect(knownLinear({ ...trigger, scope: root })).toBe(false);
	expect(selectedLinear([{ health: { gaps: 0, more: false }, source: { id: linearSource, scope: root, resource: label,
		discoverLinear: true, fields: ["teamId", "statusId", "labelId", "priority"].map(name => ({
			name, operators: ["equals"], type: name === "priority" ? "integer" : "text",
		})) } }], scope)).toBeUndefined();
});

it("distinguishes a re-add only with earlier history for the same issue and label", () => {
	const checks = samples.map((event, sequence) => ({ stream, event, sequence })).reverse();
	expect([...linearReadds(checks)]).toEqual([3]);
	expect(linearReadds(checks.slice(0, 3)).size).toBe(0);
	expect(linearEvidence(stream, samples[2])).toBeUndefined();
	expect(linearEvidence(stream.replace(label, label.replace(/0$/, "1")), samples[0])).toBeUndefined();
	expect(linearEvidence(stream, { ...samples[0], id: samples[1].id })).toBeUndefined();
});

it("binds frozen evidence to the requested run, automation and revision", () => {
	const run = { source: "event", automationId: "intake", id: "confirmed", revision: 2 };
	const event = { ...samples[0], source: linearSource, scope };
	const brief = JSON.stringify({ trigger: { ...run, runId: run.id, event } });
	expect(frozenLinear(run, brief)?.key).toBe("ENG-324");
	for (const change of [{ id: "other" }, { revision: 3 }, { automationId: "other" }, { source: "manual" }])
		expect(frozenLinear({ ...run, ...change }, brief)).toBeUndefined();
});
