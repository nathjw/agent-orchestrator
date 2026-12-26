import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowEditor } from "./WorkflowEditor";
import { type Catalogue, type Definition } from "../lib/workflow-definitions";
import { type Fields, formatSource } from "../lib/workflow-session";
import { dataType } from "../lib/workflow-language";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); localStorage.clear(); host.POST.mockReset(); });
const button = (name: string) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
const catalogue = { definitions: [], contracts: [], examples: [], replacement: "", templates: fixtureTemplates };
const ref = "team.check-1.impact@3";
const definition = (doc: Fields): Definition => ({ ref, revision: 1, published: false,
	source: formatSource(doc), document: JSON.stringify(doc) });
function open(draft: Definition, library: Catalogue = catalogue) {
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowEditor hostId="test" projectId="demo" document={{ definition: draft }} catalogue={library} />
	</QueryClientProvider>);
	return userEvent.setup();
}
const step = { id: "same-name_2", agent: "impact", session: "fresh", returns: "Artifact", prompt: "Read this.",
	with: { brief: "$in.prompt", files: "$in.files" } };
const doc: Fields = { id: ref, inputs: { prompt: "Text", files: "Artifact[]" }, agents: { impact: { template: "ao.impact-reader@1" } },
	steps: [{ if: "$ctx.assign", then: [step], else: [{ id: "group", parallel: [step], join: "all" }] }, { end: {} }] };
const details = { document: ref, step: step.id, agent: "impact", reason: "required", expected: "Text",
	path: "$.steps.0.else.0.parallel.0.with.brief", line: 5 };
const error = { code: "WORKFLOW_DIAGNOSTIC", message: "Untranslated message", details };

it("uses only the typed occurrence in Focus, then ignores a late diagnostic after an edit", async () => {
	const user = open(definition(doc));
	await user.click(button("Focus"));
	host.POST.mockResolvedValueOnce({ error });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	expect(field("Bind brief")).toHaveFocus();
	expect(button("Same name 2")).toHaveAttribute("data-node", "$.steps.0.else.0.parallel.0");
	const pending = Promise.withResolvers<unknown>();
	host.POST.mockReturnValueOnce(pending.promise);
	await user.click(button("Validate and preview"));
	await user.type(field("Step prompt"), " Added detail.");
	await act(() => pending.resolve({ error }));
	expect(screen.queryByText("Untranslated message")).toBeNull();
	await user.click(button("YAML"));
	const saved = load((field("Workflow YAML") as HTMLTextAreaElement).value);
	expect(saved).toHaveProperty("steps.0.then.0", step);
	expect(saved).toHaveProperty("steps.0.else.0.parallel.0.prompt", "Read this. Added detail.");
});

it("keeps unknown diagnostics in details without guessing from the message or disclosing tokens", async () => {
	const user = open(definition(doc));
	host.POST.mockResolvedValueOnce({ error: { ...error, message: "$.steps.0.if: future reason Bearer private-value",
		details: { ...details, reason: "future" } } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByText("Technical details"));
	expect(screen.getByText(/future reason/)).toHaveTextContent("[redacted]");
	expect(document.body).not.toHaveTextContent("private-value");
	expect(screen.queryByRole("button", { name: "Fix here" })).toBeNull();
	await user.click(button("Show YAML"));
	await user.click(button("Go to line 5"));
	const yaml = field("Workflow YAML") as HTMLTextAreaElement;
	expect(yaml.value.slice(yaml.selectionStart, yaml.selectionEnd)).toBe(yaml.value.split("\n")[4]);
	expect(dataType("AuditRecord[]?")).toBe("List of AuditRecord · Optional");
});

it("takes an independent definition error to its owner even with two users", async () => {
	const user = open(definition({ ...doc, agents: { impact: { instructions: "", inputs: { brief: "Text", files: "Artifact[]" }, returns: "Artifact" } } }));
	host.POST.mockResolvedValueOnce({ error: { ...error, details: { document: ref, agent: "impact",
		path: "$.agents.impact.instructions", reason: "agent_field" } } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	expect(field("Agent instructions")).toHaveFocus();
	expect(screen.queryByLabelText("Step prompt")).toBeNull();
});

const dir = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
function fixtures() {
	return JSON.parse(readFileSync(join(dir!, "repairs.json"), "utf8"));
}

it.skipIf(!dir)("engine inspections · connect the required plan, validate, undo, redo and reopen exactly", async () => {
	const { missing, missingError, preview, valid, catalogue } = fixtures();
	const user = open(missing, catalogue);
	host.POST.mockResolvedValueOnce({ error: missingError }).mockResolvedValueOnce({ data: preview });
	await user.click(button("Validate and preview"));
	await screen.findByText("Technical details");
	button("Fix here").focus();
	await user.keyboard("{Enter}");
	const picker = field("Bind plan");
	expect(picker).toHaveFocus();
	const option = within(picker).getByRole("option", { name: "Design → Specification · One file" });
	expect(option).toHaveValue("$design.spec");
	expect([...picker.querySelectorAll("option:enabled")].map(o => o.getAttribute("value"))).toEqual(["$design.spec"]);
	await user.selectOptions(picker, option);
	await user.click(button("Show Design"));
	await user.click(button("Back to Implement with review"));
	expect(field("Bind plan")).toHaveFocus();
	await user.click(button("Validate and preview"));
	await screen.findByText("Validation passed");
	expect(load(host.POST.mock.calls[1][1].body.definition.source)).toEqual(JSON.parse(valid.document));
	await user.click(button("YAML"));
	await user.click(button("Undo"));
	expect((field("Workflow YAML") as HTMLTextAreaElement).value).toBe(missing.source);
	await user.click(button("Redo"));
	const source = (field("Workflow YAML") as HTMLTextAreaElement).value;
	expect(load(source)).toEqual(JSON.parse(valid.document));
	const saved = { ...valid, source, revision: 2 };
	host.POST.mockResolvedValueOnce({ data: { definition: saved } });
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[2][1].body).toMatchObject({ operation: "draft", definition: { source } });
	cleanup();
	open(saved, catalogue);
	await user.click(button("Implement with review"));
	expect(field("Bind plan")).toHaveValue("$design.spec");
	expect(field("Workflow version")).toHaveValue("team.implementation@1");
});

it.skipIf(!dir)("engine inspections · show the wrong value without offering it", async () => {
	const { wrong, wrongError, catalogue } = fixtures();
	const user = open(wrong, catalogue);
	host.POST.mockResolvedValueOnce({ error: wrongError });
	await user.click(button("Validate and preview"));
	await screen.findByText("Technical details");
	await user.click(button("Fix here"));
	expect(field("Bind plan")).toHaveValue("$in.prompt");
	expect(within(field("Bind plan")).getByRole("option", { name: "Task description · Text" })).toBeDisabled();
	expect(screen.getByRole("complementary")).toHaveTextContent("The task description is text. This step needs one file.");
});

it.skipIf(!dir).each([false, true])("engine inspections · confirm the earlier pin, lost version = %s", async lost => {
	const { impact, impactError, valid, preview, catalogue } = fixtures();
	const user = open(impact, { ...catalogue, definitions: [...catalogue.definitions, valid] });
	host.POST.mockResolvedValueOnce({ error: impactError }).mockResolvedValueOnce(lost ? { error } : { data: preview });
	await user.click(button("Validate and preview"));
	await screen.findByText("Technical details");
	await user.click(button("Fix here"));
	expect(field("Bind design")).toHaveFocus();
	expect(screen.getByText("No compatible source at this point.")).toBeVisible();
	await user.click(button("Use v2 again"));
	await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(2));
	expect(host.POST.mock.calls[1][1].body.operation).toBe("validate");
	expect(load(host.POST.mock.calls[1][1].body.definition.source)).toEqual(JSON.parse(valid.document));
	if (lost) {
		expect(await screen.findByText(/Could not confirm the earlier version/)).toBeVisible();
		expect(button("Undo")).toBeDisabled();
		expect(field("Bind design")).toBeVisible();
	} else {
		await screen.findByText("Validation passed");
		await user.click(button("Undo"));
		expect(field("Bind design")).toHaveAttribute("aria-invalid", "true");
		expect(field("Step ID")).toHaveValue("check-impact");
	}
	await user.click(button("YAML"));
	expect(field("Workflow YAML")).toHaveValue(impact.source);
});

it("restores a split link without retargeting the sibling that still uses the original", async () => {
	const old = fixtureTemplates.find(t => t.ref === "ao.impact-reader@1")!;
	const next = { ...old, ref: "ao.impact-reader@4", source: JSON.stringify({
		...JSON.parse(old.source), inputs: { brief: "Text", files: "Artifact[]", design: "Artifact" },
	}) };
	const sibling = { ...step, id: "second" };
	const original = definition({ ...doc, steps: [step, sibling, { end: {} }] });
	const updated = definition({ ...doc, agents: { ...doc.agents as Fields, other: { template: next.ref } },
		steps: [{ ...step, agent: "other" }, sibling, { end: {} }] });
	const expected = { ...JSON.parse(updated.document!), steps: JSON.parse(original.document!).steps };
	const user = open(updated, { ...catalogue, definitions: [original], templates: [...fixtureTemplates, next] });
	await user.click(button("Fix here"));
	expect(field("Bind design")).toHaveFocus();
	host.POST.mockResolvedValueOnce({ data: { definition: definition(expected) } });
	await user.click(button("Use v1 again"));
	await screen.findByText("Validation passed");
	expect(load(host.POST.mock.calls[0][1].body.definition.source)).toEqual(expected);
	expect(field("Agent")).toHaveValue("impact");
	await user.click(button("Undo"));
	expect(field("Agent")).toHaveValue("other");
});

it("repairs next.notes without changing the initial notes in Specification", async () => {
	const original = fixtureDefinition("testdata/specification");
	const parsed = JSON.parse(original.document!);
	delete parsed.steps[0].next.notes;
	const user = open(definition({ ...parsed, id: ref }));
	host.POST.mockResolvedValueOnce({ error: { ...error, details: {
		document: ref, path: "$.steps.0.next.notes", reason: "required", expected: "Text",
	} } });
	await user.click(button("Validate and preview"));
	await screen.findByText("Technical details");
	await user.click(button("Fix here"));
	const next = within(screen.getByText("Next iteration").parentElement!).getByLabelText("Bind notes");
	expect(next).toHaveFocus();
	await user.selectOptions(next, "$decision.notes");
	await user.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toEqual({ ...JSON.parse(original.document!), id: ref });
});

it.each(["$$Keep this exactly.\n  Even spacing.", { eq: ["$in.prompt", "review"] }, 42])(
	"checks the previous pin without rewriting literal or operator bindings · %j", async brief => {
		const old = fixtureTemplates.find(t => t.ref === "ao.impact-reader@1")!;
		const inputs = { brief: typeof brief === "object" ? "Bool" : "Text", files: "Artifact[]" };
		const versions = [1, 4].map(v => ({ ...old, ref: "ao.impact-reader@" + v, source: JSON.stringify({
			...JSON.parse(old.source), inputs: v === 1 ? inputs : { ...inputs, design: "Artifact" },
		}) }));
		const prior: Fields = { ...doc, steps: [{ ...step, with: { ...step.with, brief } }, { end: {} }] };
		const user = open(definition({ ...prior, agents: { impact: { template: versions[1].ref } } }),
			{ ...catalogue, definitions: [definition(prior)], templates: versions });
		await user.click(button("Fix here"));
		if (brief === 42) {
			expect(screen.queryByRole("button", { name: "Use v1 again" })).toBeNull();
			return;
		}
		host.POST.mockResolvedValueOnce({ data: { definition: definition(prior) } });
		await user.click(button("Use v1 again"));
		await screen.findByText("Validation passed");
		expect(load(host.POST.mock.calls[0][1].body.definition.source)).toEqual(prior);
		await user.click(button("YAML"));
		expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toEqual(prior);
	});

it("does not infer a split restore from matching indices after unrelated YAML changes", async () => {
	const old = fixtureTemplates.find(t => t.ref === "ao.impact-reader@1")!;
	const next = { ...old, ref: "ao.impact-reader@4", source: JSON.stringify({
		...JSON.parse(old.source), inputs: { brief: "Text", files: "Artifact[]", design: "Artifact" },
	}) };
	const before = definition({ ...doc, steps: [{ if: "$ctx.assign", then: [step], else: [step] }] });
	const after = definition({ ...doc, agents: { ...doc.agents as Fields, other: { template: next.ref } },
		steps: [{ if: false, then: [step], else: [{ ...step, agent: "other" }] }] });
	const user = open(after, { ...catalogue, definitions: [before], templates: [...fixtureTemplates, next] });
	await user.click(button("Fix here"));
	expect(field("Bind design")).toHaveFocus();
	expect(screen.queryByRole("button", { name: "Use v1 again" })).toBeNull();
});

it("repairs an exact named output independently of the file chosen for Planning", async () => {
	const inputs = { prompt: "Text", files: "Artifact[]" };
	const outputs = { briefing: "Artifact", appendix: "Artifact", score: "Int" };
	const child = { ...definition({ id: "team.evidence@2", inputs, outputs, steps: [] }), ref: "team.evidence@2", published: true };
	const draft = definition({ id: ref, inputs, outputs, agents: { analyst: { inputs: { evidence: "Artifact" }, returns: "Text" } },
		steps: [{ id: "research", call: child.ref, with: { prompt: "$in.prompt", files: "$in.files" } },
			{ id: "check", agent: "analyst", session: "fresh", with: { evidence: "$research.sources" }, returns: "Text" },
			{ end: { briefing: "$research.briefing", appendix: "$research.appendix", score: "$research.score" } }] });
	const library = { ...catalogue, definitions: [child, draft] };
	const user = open(draft, library);
	await user.click(button("Focus"));
	await user.click(button("Fix here"));
	const picker = field("Bind evidence");
	expect(picker).toHaveFocus();
	expect(picker).toHaveValue("");
	expect(within(picker).getByRole("option", { name: /Research → Score.*Needs One file/i })).toBeDisabled();
	await user.selectOptions(picker, "$research.appendix");
	await user.click(button("Show Research"));
	await user.click(button("Back to Check"));
	expect(field("Bind evidence")).toHaveValue("$research.appendix");
	await user.click(button("Workflow settings"));
	await user.click(screen.getByText("Outputs", { selector: "summary" }));
	const choice = field("Present for acceptance");
	expect(choice).toHaveDisplayValue("Choose the file to present");
	await user.selectOptions(choice, "briefing");
	await user.click(button("YAML"));
	const yaml = field("Workflow YAML") as HTMLTextAreaElement;
	expect(load(yaml.value)).toMatchObject({ deliverable: "briefing" });
	expect(load(yaml.value)).toHaveProperty("steps.1.with.evidence", "$research.appendix");
	await user.click(button("Undo"));
	expect(load(yaml.value)).not.toHaveProperty("deliverable");
	await user.click(button("Redo"));
	const saved = { ...draft, source: yaml.value.replace('deliverable: "briefing"', 'deliverable: "removed"') };
	cleanup();
	open({ ...saved, document: JSON.stringify(load(saved.source)) }, library);
	await user.click(button("YAML"));
	host.POST.mockResolvedValueOnce({ error: { ...error, details: { document: ref, reason: "deliverable", path: "$.deliverable" } } });
	await user.click(button("Validate and preview"));
	await screen.findByText("Choose the exact name of a required file output.");
	await user.click(button("Canvas"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	expect(field("Present for acceptance")).toHaveFocus();
	expect(field("Present for acceptance")).toHaveAttribute("aria-invalid", "true");
	await user.selectOptions(field("Present for acceptance"), "appendix");
	await user.click(button("YAML"));
	const fixed = load((field("Workflow YAML") as HTMLTextAreaElement).value);
	expect(fixed).toHaveProperty("deliverable", "appendix");
	expect(fixed).toHaveProperty("steps.1.with.evidence", "$research.appendix");
});
