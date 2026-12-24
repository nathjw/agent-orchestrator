import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { fixtureDefinition } from "../lib/workflow-fixtures.test-support";
import { projection, type Fields } from "../lib/workflow-session";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); host.POST.mockReset(); });
const reviewers = ["general-reviewer", "security-reviewer"];
const catalogue: Catalogue = {
	definitions: [], examples: [], replacement: "{}",
	records: {
		PullRequest: { base: "Text", head: "Text", repository: "Text", url: "Text" },
		Claim: { locator: "Text", source: "Artifact", statement: "Text", stance: '{"enum":["supports","challenges","uncertain"]}' },
		Evidence: { claims: "Claim[]", gaps: "Text[]" },
		Finding: { file: "Text", line: "Int?", severity: '{"enum":["low","medium","high","critical"]}', description: "Text", recommendation: "Text" },
		ReviewResult: { approved: "Bool", requiredChanges: "Finding[]", suggestions: "Finding[]", summary: "Text" },
	},
	presets: [...reviewers, "research-writer"].map(role => ({ role, harness: "codex", instructions: role, model: "default", effort: "default" })),
	contracts: [
		{ name: "research-writer", kind: "agent", inputs: { question: "Text", evidence: "Evidence", sources: "Artifact[]" }, result: "Artifact" },
		...reviewers.map(name => ({ name, kind: "agent", inputs: { pr: "PullRequest" }, result: "ReviewResult" })),
		{ name: "task.lead", kind: "agent", inputs: { brief: "Text", files: "Artifact[]", plan: "Artifact?" }, result: "Receipt" },
	],
};
const button = (name: string) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
function set(name: string, value: string) { fireEvent.change(field(name), { target: { value } }); }

function open(definition = fixtureDefinition("testdata/panel")) {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	client.setQueryData(["agent-readiness", "isolated"], {
		agents: ["codex", "deepseek-harness"].map(id => ({
			id, label: id, installation: { state: "installed" }, authentication: { state: "authorized" },
		})),
	});
	for (const id of ["codex", "deepseek-harness"]) client.setQueryData(["agent-models", "isolated", id], {
		customModelEntry: "none", models: [
			{ id: "first", label: "First", isDefault: true, efforts: ["low"], defaultEffort: "low" },
			{ id: "second", label: "Second", efforts: ["medium", "high"], defaultEffort: "medium" },
		],
	});
	host.POST.mockImplementation((_path, { body }) => ({ data: { definition: {
		...body.definition, document: JSON.stringify(load(body.definition.source)), revision: 2,
	} } }));
	render(<QueryClientProvider client={client}><WorkflowEditor hostId="isolated" projectId="demo"
		document={{ definition }} catalogue={catalogue} /></QueryClientProvider>);
	return userEvent.setup();
}
async function save() {
	fireEvent.click(button("Save draft"));
	await screen.findByText("Draft saved");
	const saved: Definition = host.POST.mock.calls.at(-1)![1].body.definition;
	return { ...saved, document: JSON.stringify(load(saved.source)) };
}

it("round-trips independent Security settings and a typed fifth reviewer through save, YAML and validation", async () => {
	const user = open();
	await user.click(button("Security"));
	set("Step prompt", "Check boundaries.");
	await user.click(button("Previous"));
	expect(field("Step ID")).toHaveValue("compliance");
	await user.click(button("Next"));
	expect(field("Step prompt")).toHaveValue("Check boundaries.");
	await user.click(screen.getByText("Role instructions"));
	set("Role instructions", "Review permissions.");
	await user.click(button("Add branch"));
	await user.click(await screen.findByRole("menuitem", { name: /Performance/ }));
	await waitFor(() => expect(field("Step ID")).toHaveFocus());
	set("Step prompt", "Look for repeated queries.");
	await user.click(screen.getByText("Role instructions"));
	set("Role instructions", "Measure avoidable work.");
	await user.click(button("Model"));
	await user.click(await screen.findByText("Second"));
	expect(screen.getByText("Model · second / Effort · medium")).toBeVisible();
	await user.click(button("Undo"));
	expect(screen.getByText("Model · default / Effort · default")).toBeVisible();
	await user.click(button("Redo"));
	await user.click(button("Effort"));
	await user.click(await screen.findByText("High"));
	await user.click(button("Edit inputs"));
	set("input name", "files");
	await user.click(button("Add input"));
	await user.selectOptions(field("files type"), "Artifact");
	await user.click(field("files list"));
	await user.click(button("Disconnect pr"));
	expect(screen.getAllByText(/Required input/)).toHaveLength(2);
	await user.selectOptions(field("Bind pr"), "$in.pr");
	await user.selectOptions(field("Bind files"), "$in.files");
	await user.click(screen.getByText("Returns · Review Result"));
	expect(screen.getByText("Used by Combined")).toBeVisible();
	expect(screen.getByText("Required Changes")).toBeVisible();
	const saved = await save();
	expect(saved.presets).toEqual([{ ...catalogue.presets[1], instructions: "Review permissions." }]);
	const doc = projection(saved.document)!;
	const group = (doc.steps as Fields[])[0];
	expect(group.join).toBe("all");
	const branches = group.parallel as Fields[];
	expect(branches.map(b => b.id)).toEqual(["general", "intent", "compliance", "security", "performance"]);
	expect(branches[3].prompt).toBe("Check boundaries.");
	expect(branches[4]).toEqual({ id: "performance", agent: "performance-reviewer", session: "fresh",
		with: { pr: "$in.pr", files: "$in.files" }, returns: "ReviewResult", prompt: "Look for repeated queries." });
	expect(doc.roles).toEqual({ "performance-reviewer": { harness: "codex", model: "second", effort: "high",
		instructions: "Measure avoidable work.", inputs: { pr: "PullRequest", files: "Artifact[]" }, returns: "ReviewResult" } });
	cleanup();
	open(saved);
	await user.click(button("Performance"));
	await user.click(button("YAML"));
	set("Workflow YAML", saved.source + "\n# keep\n");
	await user.click(button("Canvas"));
	await screen.findByText("Model · second / Effort · high");
	await user.click(button("Validate and preview"));
	expect(host.POST.mock.calls.at(-1)![1].body).toMatchObject({ operation: "validate",
		definition: { presets: saved.presets, source: saved.source + "\n# keep\n" } });
});

it("edits a shared preset once, then detaches one step without altering its siblings", async () => {
	const user = open();
	await user.click(button("Add branch"));
	await user.click(await screen.findByRole("menuitem", { name: "Start from Security" }));
	await user.click(screen.getByText("Role instructions"));
	set("Role instructions", "Shared");
	expect(screen.getByText(/Role edits affect Security, Security2/)).toBeVisible();
	await user.click(button("Make role independent"));
	set("role name", "general-reviewer");
	expect(button("Add role")).toBeDisabled();
	set("role name", "audit");
	await user.click(button("Add role"));
	set("Role instructions", "Independent");
	const saved = await save();
	expect(saved.presets).toEqual([{ ...catalogue.presets[1], instructions: "Shared" }]);
	expect(projection(saved.document)?.roles).toMatchObject({ audit: { instructions: "Independent", returns: "ReviewResult" } });
});

it("retains unavailable choices and existing expressions, flags stale fields and protects referenced IDs", async () => {
	const definition = fixtureDefinition("testdata/architecture");
	const doc = projection(definition.document)!;
	((doc.roles as Fields).architect as Fields).model = "removed";
	const [step] = doc.steps as Fields[];
	step.with = { brief: "$earlier.old", documents: { concat: ["$in.files", "$in.files"] } };
	(doc.steps as Fields[]).unshift({ id: "earlier", transform: { renamed: "brief" } });
	const source = JSON.stringify(doc);
	const user = open({ ...definition, document: source, source });
	await user.click(button("Check"));
	expect(field("Step ID")).toHaveAttribute("readonly");
	expect(screen.getByText(/removed unavailable/)).toBeVisible();
	expect(screen.getByText(/Source unavailable/)).toBeVisible();
	await user.selectOptions(field("Bind brief"), "$earlier.renamed");
	await user.click(button("Use defaults"));
	const saved = projection((await save()).document)!;
	expect(saved.roles).toMatchObject({ architect: { model: "default", effort: "default" } });
	expect(saved.types).toEqual(doc.types);
	expect(saved.validate).toEqual(doc.validate);
	expect((saved.steps as Fields[])[1].with).toEqual({ ...step.with, brief: "$earlier.renamed" });
});

it("shows saved lead assignment without a model override", async () => {
	const user = open(fixtureDefinition("implementation"));
	await user.click(screen.getByRole("button", { name: /Then.*Work/ }));
	await user.click(button("Work"));
	expect(screen.getByText(/saved harness/)).toBeVisible();
	expect(within(screen.getByRole("complementary")).queryByRole("button", { name: "Model" })).toBeNull();
	expect(field("Bind plan")).toHaveValue("$in.plan");
});

it("creates a record, typed role and optional collection without losing the existing validator", async () => {
	const user = open(fixtureDefinition("testdata/architecture"));
	await user.click(button("Workflow settings"));
	await user.click(screen.getByText("Record types"));
	set("record name", "Audit");
	await user.click(button("Add record"));
	await user.click(screen.getByText("Audit · 0 fields"));
	const audit = within(screen.getByText("Audit · 0 fields").parentElement!);
	fireEvent.change(audit.getByLabelText("field name"), { target: { value: "rating" } });
	await user.click(audit.getByRole("button", { name: "Add field" }));
	await user.selectOptions(audit.getByLabelText("rating type"), "#enum");
	set("rating option 1", "pass");
	await user.click(audit.getByRole("button", { name: "Add option" }));
	set("rating option 2", "fail");
	await user.click(screen.getByText("Custom fresh roles"));
	set("role name", "auditor");
	await user.click(button("Add role"));
	await user.click(screen.getByText("auditor · Text"));
	const roles = within(screen.getByText("auditor · Text").parentElement!);
	await user.selectOptions(roles.getByLabelText("auditor result type"), "Audit");
	await user.selectOptions(roles.getByLabelText("prompt type"), "Artifact");
	await user.click(roles.getByLabelText("prompt list"));
	await user.click(roles.getByLabelText("prompt optional"));
	expect(roles.queryByRole("option", { name: "Receipt" })).toBeNull();
	const doc = projection((await save()).document)!;
	expect(doc.types).toMatchObject({ Audit: { rating: { enum: ["pass", "fail"] } } });
	expect(doc.validate).toEqual(projection(fixtureDefinition("testdata/architecture").document)?.validate);
	expect(doc.roles).toMatchObject({ auditor: { inputs: { prompt: "Artifact[]?" }, returns: "Audit", harness: "" } });
});

it("escapes literal dollars, preserves false and zero, and uses the role once for shared result edits", async () => {
	const def = fixtureDefinition("testdata/architecture");
	const doc = projection(def.document)!;
	const steps = doc.steps as Fields[];
	steps.unshift({ ...steps[0], id: "other" });
	const role = (doc.roles as Fields).architect as Fields;
	role.inputs = { ...(role.inputs as Fields), count: "Int", enabled: "Bool" };
	const source = JSON.stringify(doc);
	const user = open({ ...def, source, document: source });
	await user.click(button("Check"));
	for (const port of ["count", "enabled", "brief"]) await user.selectOptions(field("Bind " + port), "#literal");
	set("brief literal", "$not.a.reference");
	await user.click(screen.getByText("Returns · Assessment"));
	await user.selectOptions(field("Result type"), "Text");
	const saved = projection((await save()).document)!;
	const edited = saved.steps as Fields[];
	expect(edited[1].with).toEqual({ count: 0, enabled: false, brief: "$$not.a.reference", documents: "$in.files" });
	expect([edited[0].returns, edited[1].returns]).toEqual(["Text", "Text"]);
	expect(saved.roles).toMatchObject({ architect: { returns: "Text" } });
});

it("moves the last preset override into a local declaration and connects panel evidence in one edit", async () => {
	const user = open();
	await user.click(button("Security"));
	await user.click(screen.getByText("Role instructions"));
	set("Role instructions", "Evaluate permission changes.");
	await user.click(button("Add input"));
	set("role name", "permissions");
	await user.click(button("Add role"));
	await user.click(button("Connect brief"));
	expect(field("Bind brief")).toHaveValue("$in.prompt");
	await user.click(button("Undo"));
	expect(screen.queryByLabelText("Bind brief")).toBeNull();
	await user.click(button("Redo"));
	const saved = await save();
	expect(saved.presets).toEqual([]);
	const doc = projection(saved.document)!;
	expect(doc.roles).toMatchObject({ permissions: { instructions: "Evaluate permission changes.",
		harness: "codex", model: "default", effort: "default", inputs: { pr: "PullRequest", brief: "Text" } } });
	expect(((doc.steps as Fields[])[0].parallel as Fields[])[3]).toMatchObject({
		id: "security", agent: "permissions", with: { pr: "$in.pr", brief: "$in.prompt" },
	});
});

it("keeps omitted optional bindings disconnected when making a local role independent", async () => {
	const definition = fixtureDefinition("testdata/architecture");
	const doc = projection(definition.document)!;
	const role = (doc.roles as Fields).architect as Fields;
	(role.inputs as Fields).plan = "Artifact?";
	(doc.inputs as Fields).plan = "Artifact?";
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source });
	await user.click(button("Check"));
	await user.click(button("Make role independent"));
	set("role name", "independent");
	await user.click(button("Add role"));
	const saved = projection((await save()).document)!;
	expect((saved.steps as Fields[])[0]).toEqual({ ...(doc.steps as Fields[])[0], agent: "independent" });
	expect((saved.roles as Fields).independent).toEqual(role);
});

it("uses the panel's local PR type when detaching Security", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const source = definition.document!.replaceAll("PullRequest", "Comparison");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	await user.click(button("Make role independent"));
	set("role name", "security-local");
	await user.click(button("Add role"));
	const saved = projection((await save()).document)!;
	expect(saved.roles).toMatchObject({ "security-local": { inputs: { pr: "Comparison" }, returns: "ReviewResult" } });
	expect(((saved.steps as Fields[])[0].parallel as Fields[])[3].with).toEqual({ pr: "$in.pr" });
	expect(field("Bind pr")).toHaveAttribute("aria-invalid", "false");
});

it("reconnects the Research transform after disconnecting evidence", async () => {
	const user = open(fixtureDefinition("testdata/research"));
	await user.click(button("Report"));
	await user.click(button("Make role independent"));
	expect(screen.getByText(/loses the preset’s instruction/)).toBeVisible();
	await user.click(button("Make role independent"));
	expect(field("Bind evidence")).toHaveValue("$material");
	await user.click(button("Disconnect evidence"));
	const source = within(field("Bind evidence")).getByRole("option", { name: "Step · Material · Record" });
	expect(source).toBeEnabled();
	await user.selectOptions(field("Bind evidence"), "$material");
	const saved = projection((await save()).document)!;
	expect((saved.steps as Fields[])[4].with).toMatchObject({ evidence: "$material" });
});

it("resolves nested Research record aliases when detaching Report", async () => {
	const definition = fixtureDefinition("testdata/research");
	const source = definition.document!.replaceAll("Evidence", "ResearchData").replaceAll("Claim", "Citation");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Report"));
	await user.click(button("Make role independent"));
	set("role name", "local-writer");
	await user.click(button("Add role"));
	const saved = projection((await save()).document)!;
	expect(saved.roles).toMatchObject({ "local-writer": { inputs: { evidence: "ResearchData" }, returns: "Artifact" } });
	expect(saved.types).toMatchObject({ ResearchData: { claims: "Citation[]" } });
	expect((saved.steps as Fields[])[4].with).toMatchObject({ evidence: "$material" });
});

it("keeps Vote when switching reviewer presets and offers no spurious result repair", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const source = definition.document!.replaceAll("ReviewResult", "Vote");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	expect(screen.queryByRole("button", { name: /Match role result/ })).toBeNull();
	await user.selectOptions(field("Role"), "general-reviewer");
	await user.click(button("General"));
	await user.selectOptions(field("Role"), "security-reviewer");
	const saved = projection((await save()).document)!;
	const branches = (saved.steps as Fields[])[0].parallel as Fields[];
	expect(branches.map(branch => branch.returns)).toEqual(["Vote", "Vote", "Vote", "Vote"]);
	expect(saved.validate).toEqual(projection(source)!.validate);
});

it("repairs a mismatched step result with the local Vote alias", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = projection(definition.document!.replaceAll("ReviewResult", "Vote"))!;
	((doc.steps as Fields[])[0].parallel as Fields[])[3].returns = "Text";
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	await user.click(screen.getByRole("button", { name: /Match role result/ }));
	const saved = projection((await save()).document)!;
	expect(((saved.steps as Fields[])[0].parallel as Fields[])[3].returns).toBe("Vote");
});

it("does not copy a preset with an incompatible nested enum into the workflow", async () => {
	const definition = fixtureDefinition("testdata/research");
	const source = definition.document!.replaceAll("Evidence", "ResearchData").replaceAll("Claim", "Citation")
		.replace("uncertain", "unknown");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Report"));
	await user.click(button("Make role independent"));
	expect(screen.getByText(/Define compatible records.*Evidence/)).toBeVisible();
	expect(screen.queryByLabelText("role name")).toBeNull();
	expect(button("Undo")).toBeDisabled();
});
