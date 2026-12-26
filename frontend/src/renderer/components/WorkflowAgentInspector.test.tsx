import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import { projection, type Fields } from "../lib/workflow-session";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); host.POST.mockReset(); });
const catalogue: Catalogue = {
	definitions: [], examples: [], replacement: "{}", templates: fixtureTemplates,
	contracts: [
		{ name: "task.lead", kind: "agent", inputs: { brief: "Text", files: "Artifact[]", plan: "Artifact?" }, result: "Receipt" },
	],
};
const button = (name: string) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
function set(name: string, value: string) { fireEvent.change(field(name), { target: { value } }); }

function open(definition = fixtureDefinition("testdata/panel"), library = catalogue) {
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
		document={{ definition }} catalogue={library} /></QueryClientProvider>);
	return userEvent.setup();
}
async function save() {
	fireEvent.click(button("Save draft"));
	await screen.findByText("Draft saved");
	const saved: Definition = host.POST.mock.calls.at(-1)![1].body.definition;
	return { ...saved, document: JSON.stringify(load(saved.source)) };
}

it("round-trips independent Security settings and a typed fifth reviewer through save, YAML and validation", async () => {
	const def = fixtureDefinition("testdata/panel");
	const source = def.source.replaceAll("session: fresh", "session: reuse");
	const user = open({ ...def, source, document: JSON.stringify(load(source)) });
	await user.click(button("Security"));
	expect(screen.queryByText("Start a separate agent conversation")).toBeNull();
	set("Step prompt", "Check boundaries.");
	await user.click(button("Previous"));
	expect(field("Step ID")).toHaveValue("compliance");
	await user.click(button("Next"));
	expect(field("Step prompt")).toHaveValue("Check boundaries.");
	await user.click(button("Choose another"));
	await user.click(screen.getByRole("button", { name: /General reviewer · v1.*ao.general-reviewer@1/ }));
	await user.click(button("Apply assignment"));
	await user.click(button("Undo"));
	await user.click(screen.getByText("Included with AO"));
	expect(screen.getByText(/ao.security-reviewer@1/)).toBeVisible();
	await user.click(button("Redo"));
	await user.click(button("Add branch"));
	await user.click(await screen.findByRole("menuitem", { name: /Performance/ }));
	await waitFor(() => expect(field("Step ID")).toHaveFocus());
	set("Step prompt", "Look for repeated queries.");
	await user.click(screen.getByText("Agent instructions"));
	set("Agent instructions", "Measure avoidable work.");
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
	expect(screen.getAllByText("Choose a source.")).toHaveLength(2);
	await user.selectOptions(field("Bind pr"), "$in.pr");
	await user.selectOptions(field("Bind files"), "$in.files");
	expect(screen.getByText("What comes back · ReviewResult")).toBeVisible();
	expect(within(screen.getByRole("complementary", { name: "Step inspector" })).getByRole("button", { name: "Combined" })).toBeVisible();
	expect(screen.getByText("Required Changes")).toBeVisible();
	const saved = await save();

	const doc = projection(saved.document)!;
	const group = (doc.steps as Fields[])[0];
	expect(group.join).toBe("all");
	const branches = group.parallel as Fields[];
	expect(branches.map(b => b.id)).toEqual(["general", "intent", "compliance", "security", "performance"]);
	expect(branches[3].prompt).toBe("Check boundaries.");
	expect(branches.slice(0, 4).map(b => b.session)).toEqual(Array(4).fill("reuse"));
	expect(branches[4]).toEqual({ id: "performance", agent: "performance-reviewer", session: "fresh",
		with: { pr: "$in.pr", files: "$in.files" }, returns: "ReviewResult", prompt: "Look for repeated queries." });
	expect(doc.agents).toMatchObject({security:{template:"ao.general-reviewer@1"}, "performance-reviewer": { harness: "deepseek-harness", model: "second", effort: "high",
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
		definition: { source: saved.source + "\n# keep\n" } });
});

it("inspects a shared link and detaches one step without altering its siblings", async () => {
	const user = open();
	await user.click(button("Add branch"));
	await user.click(await screen.findByRole("menuitem", { name: "Start from Security" }));
	await user.click(screen.getByText("Agent instructions"));
	expect(field("Agent instructions")).toHaveAttribute("readonly");
	expect(screen.getByText(/Agent edits affect Security, Security2/)).toBeVisible();
	await user.click(button("Make independent"));
	await user.click(button("Only this step"));
	set("agent name", "general");
	expect(button("Add agent")).toBeDisabled();
	set("agent name", "audit");
	await user.click(button("Add agent"));
	set("Agent instructions", "Independent");
	const saved = await save();

	expect(projection(saved.document)?.agents).toMatchObject({ security:{template:"ao.security-reviewer@1"}, audit: { instructions: "Independent", returns: "ReviewResult" } });
});

it("retains unavailable choices and existing expressions, flags stale fields and protects referenced IDs", async () => {
	const definition = fixtureDefinition("testdata/architecture");
	const doc = projection(definition.document)!;
	((doc.agents as Fields).architect as Fields).model = "removed";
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
	expect(saved.agents).toMatchObject({ architect: { model: "default", effort: "default" } });
	expect(saved.types).toEqual(doc.types);
	expect(saved.validate).toEqual(doc.validate);
	expect((saved.steps as Fields[])[1].with).toEqual({ ...step.with, brief: "$earlier.renamed" });
});

it("shows saved lead assignment without a model override", async () => {
	const user = open(fixtureDefinition("implementation"));
	await user.click(screen.getByRole("button", { name: /Then.*Work/ }));
	await user.click(button("Work"));
	expect(screen.getByText(/saved harness/)).toBeVisible();
	expect(field("Agent")).toBeDisabled();
	expect(screen.queryByRole("radio", { name: "Continue" })).toBeNull();
	expect(within(screen.getByRole("complementary")).queryByRole("button", { name: "Model" })).toBeNull();
	expect(field("Bind plan")).toHaveValue("$in.plan");
});

it("creates a record, typed agent and optional collection without losing the existing validator", async () => {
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
	await user.click(screen.getByText("Workflow agents"));
	set("agent name", "auditor");
	await user.click(button("Add agent"));
	await user.click(screen.getByText("auditor · Independent agent · Text"));
	const roles = within(screen.getByText("auditor · Independent agent · Text").parentElement!);
	await user.selectOptions(roles.getByLabelText("auditor result type"), "Audit");
	await user.selectOptions(roles.getByLabelText("prompt type"), "Artifact");
	await user.click(roles.getByLabelText("prompt list"));
	await user.click(roles.getByLabelText("prompt optional"));
	expect(roles.queryByRole("option", { name: "Receipt" })).toBeNull();
	const doc = projection((await save()).document)!;
	expect(doc.types).toMatchObject({ Audit: { rating: { enum: ["pass", "fail"] } } });
	expect(doc.validate).toEqual(projection(fixtureDefinition("testdata/architecture").document)?.validate);
	expect(doc.agents).toMatchObject({ auditor: { inputs: { prompt: "Artifact[]?" }, returns: "Audit", harness: "" } });
});

it("escapes literal dollars, preserves false and zero, and uses the role once for shared result edits", async () => {
	const def = fixtureDefinition("testdata/architecture");
	const doc = projection(def.document)!;
	const steps = doc.steps as Fields[];
	steps.unshift({ ...steps[0], id: "other" });
	const role = (doc.agents as Fields).architect as Fields;
	role.inputs = { ...(role.inputs as Fields), count: "Int", enabled: "Bool" };
	const source = JSON.stringify(doc);
	const user = open({ ...def, source, document: source });
	await user.click(button("Check"));
	for (const port of ["count", "enabled", "brief"]) await user.selectOptions(field("Bind " + port), "#literal");
	set("brief literal", "$not.a.reference");
	expect(screen.getByText("What comes back · Assessment")).toBeVisible();
	await user.selectOptions(field("Result type"), "Text");
	const saved = projection((await save()).document)!;
	const edited = saved.steps as Fields[];
	expect(edited[1].with).toEqual({ count: 0, enabled: false, brief: "$$not.a.reference", documents: "$in.files" });
	expect([edited[0].returns, edited[1].returns]).toEqual(["Text", "Text"]);
	expect(saved.agents).toMatchObject({ architect: { returns: "Text" } });
});

it("copies a link into an independent agent and connects panel evidence in one edit", async () => {
	const user = open();
	await user.click(button("Security"));
	await user.click(screen.getByText("Agent instructions"));

	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	set("Agent instructions", "Evaluate permission changes.");
	await user.click(button("Connect brief"));
	expect(field("Bind brief")).toHaveValue("$in.prompt");
	await user.click(button("Undo"));
	expect(screen.queryByLabelText("Bind brief")).toBeNull();
	await user.click(button("Redo"));
	const saved = await save();

	const doc = projection(saved.document)!;
	expect(doc.agents).toMatchObject({ security: { instructions: "Evaluate permission changes.",
		harness: "deepseek-harness", model: "default", effort: "default", inputs: { pr: "PullRequest", brief: "Text" } } });
	expect(((doc.steps as Fields[])[0].parallel as Fields[])[3]).toMatchObject({
		id: "security", agent: "security", with: { pr: "$in.pr", brief: "$in.prompt" },
	});
});

it("keeps omitted optional bindings disconnected when making a local agent independent", async () => {
	const definition = fixtureDefinition("testdata/architecture");
	const doc = projection(definition.document)!;
	const role = (doc.agents as Fields).architect as Fields;
	(role.inputs as Fields).plan = "Artifact?";
	(doc.inputs as Fields).plan = "Artifact?";
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source });
	await user.click(button("Check"));
	await user.click(button("Copy for this step"));
	set("agent name", "independent");
	await user.click(button("Add agent"));
	const saved = projection((await save()).document)!;
	expect((saved.steps as Fields[])[0]).toEqual({ ...(doc.steps as Fields[])[0], agent: "independent" });
	expect((saved.agents as Fields).independent).toEqual(role);
});

it("uses the panel's local PR type when detaching Security", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const source = definition.document!.replaceAll("PullRequest", "Comparison");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	const saved = projection((await save()).document)!;
	expect(saved.agents).toMatchObject({ security: { inputs: { pr: "Comparison" }, returns: "ReviewResult" } });
	expect(((saved.steps as Fields[])[0].parallel as Fields[])[3].with).toEqual({ pr: "$in.pr" });
	expect(field("Bind pr")).toHaveAttribute("aria-invalid", "false");
});

it("reconnects the Research transform after disconnecting evidence", async () => {
	const user = open(fixtureDefinition("testdata/research"));
	await user.click(button("Report"));
	await user.click(button("Make independent"));
	expect(button("Use independent copy")).toBeVisible();
	await user.click(button("Make independent"));
	expect(field("Bind evidence")).toHaveValue("$material");
	await user.click(button("Disconnect evidence"));
	const source = within(field("Bind evidence")).getByRole("option", { name: "Material · Record" });
	expect(source).toBeEnabled();
	await user.selectOptions(field("Bind evidence"), "$material");
	const saved = projection((await save()).document)!;
	expect((saved.steps as Fields[]).find(step => step.id === "report")?.with).toMatchObject({ evidence: "$material" });
});

it("resolves nested Research record aliases when detaching Report", async () => {
	const definition = fixtureDefinition("testdata/research");
	const source = definition.document!.replaceAll("Evidence", "ResearchData").replaceAll("Claim", "Citation");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Report"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	const saved = projection((await save()).document)!;
	expect(saved.agents).toMatchObject({ "research-writer": { inputs: { evidence: "ResearchData" }, returns: "Artifact" } });
	expect(saved.types).toMatchObject({ ResearchData: { claims: "Citation[]" } });
	expect((saved.steps as Fields[]).find(step => step.id === "report")?.with).toMatchObject({ evidence: "$material" });
});

it("keeps Vote when switching reviewers and offers no spurious result repair", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const source = definition.document!.replaceAll("ReviewResult", "Vote");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	expect(screen.queryByRole("button", { name: /Match agent result/ })).toBeNull();
	await user.selectOptions(field("Agent"), "general");
	await user.click(button("General"));
	await user.selectOptions(field("Agent"), "security");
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
	await user.click(screen.getByRole("button", { name: /Match agent result/ }));
	const saved = projection((await save()).document)!;
	expect(((saved.steps as Fields[])[0].parallel as Fields[])[3].returns).toBe("Vote");
});

it("does not copy a template with an incompatible nested enum into the workflow", async () => {
	const definition = fixtureDefinition("testdata/research");
	const source = definition.document!.replaceAll("Evidence", "ResearchData").replaceAll("Claim", "Citation")
		.replace("uncertain", "unknown");
	const user = open({ ...definition, source, document: source });
	await user.click(button("Report"));
	await user.click(button("Make independent"));
	expect(screen.getByText(/Define compatible records.*Evidence/)).toBeVisible();
	expect(screen.queryByLabelText("agent name")).toBeNull();
	expect(button("Undo")).toBeDisabled();
});

it("repairs an unavailable exact link and imports missing nested types and validation explicitly", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = projection(definition.document)!;
	delete doc.types;
	delete doc.validate;
	(doc.agents as Fields).security = { template: "team.unavailable@9" };
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source });
	await user.click(button("Security"));
	expect(screen.getByText(/Template unavailable.*team.unavailable@9/)).toBeVisible();
	expect(screen.queryByText(/Undeclared input/)).toBeNull();
	await user.click(screen.getByText("Existing connections"));
	expect(screen.getByText(/"pr": "\$in.pr"/)).toBeVisible();
	await user.click(button("Choose agent"));
	await user.click(screen.getByRole("button", { name: /Security reviewer · v1/ }));
	expect(screen.getByText(/Add records and validation/)).toBeVisible();
	await user.click(button("Apply assignment"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	const saved = projection((await save()).document)!;
	expect(saved.types).toMatchObject({ Finding: { file: "Text" }, ReviewResult: { requiredChanges: "Finding[]" } });
	expect(saved.validate).toEqual(projection(definition.document)!.validate);
	expect(saved.agents).toMatchObject({ security: { harness: "deepseek-harness", returns: "ReviewResult" } });
});

it("compares an exact update, explicitly splits shared uses and keeps unresolved inputs through undo and redo", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = projection(definition.document)!;
	const rows = (doc.steps as Fields[])[0].parallel as Fields[];
	rows.push({ ...rows[3], id: "uploads", prompt: "Only files" }, { ...rows[3], id: "orphan", agent: "undeclared" });
	const original = fixtureTemplates.find(t => t.ref === "ao.security-reviewer@1")!;
	const newer = { ...original, ref: "ao.security-reviewer@2", source: JSON.stringify({
		...projection(original.source), instructions: "Inspect API access", inputs: { pr: "PullRequest", brief: "Text" },
	}) };
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source }, { ...catalogue, templates: [...fixtureTemplates, newer] });
	await user.click(button("Actions for Security"));
	await user.click(await screen.findByRole("menuitem", { name: "Choose agent" }));
	expect(field("Find a template")).toBeVisible();
	await user.click(button("Cancel"));
	await user.click(button("Compare v2"));
	expect(screen.getByText("Inspect API access")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Apply assignment" })).toBeNull();
	await user.click(button("Only this step"));
	set("agent name", "undeclared");
	expect(button("Add agent")).toBeDisabled();
	set("agent name", "audit");
	await user.click(button("Add agent"));
	expect(field("Bind brief")).toHaveAttribute("aria-invalid", "true");
	await user.click(button("Undo"));
	expect(field("Agent")).toHaveValue("security");
	await user.click(button("Redo"));
	const result = projection((await save()).document)!;
	expect(result.agents).toMatchObject({ security: { template: original.ref }, audit: { template: newer.ref } });
	expect((result.steps as Fields[])[0].parallel).toEqual(rows.map((r, i) => i === 3 ? { ...r, agent: "audit" } : r));
	await user.click(button("Agents"));
	const audit = screen.getByText("audit · Security reviewer · v2");
	await user.click(audit);
	const controls = within(audit.parentElement!);
	await user.click(controls.getByText("Rename across 1 step"));
	fireEvent.change(controls.getByLabelText("local agent name"), { target: { value: "undeclared" } });
	expect(controls.getByRole("button", { name: "Rename agent" })).toBeDisabled();
	fireEvent.change(controls.getByLabelText("local agent name"), { target: { value: "access" } });
	await user.click(controls.getByRole("button", { name: "Rename agent" }));
	await user.click(button("Security"));
	expect(field("Agent")).toHaveValue("access");
});

it.each(["spec", "other"])("checks forwarded panel evidence by its original input · %s", async input => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = JSON.parse(definition.document!);
	doc.inputs.other = "Artifact";
	doc.steps[0].parallel[2].with.spec = "$prep.spec";
	doc.steps.unshift({ id: "prep", transform: { spec: "$in." + input } });
	const user = open({ ...definition, document: JSON.stringify(doc) });
	await user.click(button("Compliance"));
	const picker = field("Bind spec");
	const forwarded = picker.querySelector('option[value="$prep.spec"]');
	expect(picker).toHaveValue("$prep.spec");
	expect(picker).toHaveAttribute("aria-invalid", String(input !== "spec"));
	if (input === "spec") expect(forwarded).toBeEnabled();
	else expect(forwarded).toBeDisabled();
	expect(picker.querySelector('option[value="$in.other"]')).toBeNull();
});

it("keeps the exact task lead path even for an identity transform", async () => {
	const definition = fixtureDefinition("implementation");
	const doc = JSON.parse(definition.document!);
	doc.steps[0].then[0].with.brief = "$prep.brief";
	doc.steps.unshift({ id: "prep", transform: { brief: "$in.prompt" } });
	const user = open({ ...definition, document: JSON.stringify(doc) });
	await user.click(screen.getByRole("button", { name: /Then.*Work/ }));
	await user.click(button("Work"));
	const picker = field("Bind brief");
	expect(picker).toHaveAttribute("aria-invalid", "true");
	expect(picker.querySelector('option[value="$prep.brief"]')).toBeDisabled();
});

it("allows disconnecting optional panel evidence but still requires the PR and checks supplied evidence", async () => {
	const definition = fixtureDefinition("testdata/panel");
	const doc = JSON.parse(definition.document!);
	doc.inputs.other = "Artifact";
	doc.agents.compliance = { harness: "codex", model: "default", effort: "default", instructions: "Check the change.",
		inputs: { pr: "PullRequest?", spec: "Artifact?" }, returns: "ReviewResult" };
	doc.steps[0].parallel[2].with.spec = "$in.other";
	const source = JSON.stringify(doc);
	const user = open({ ...definition, source, document: source });
	await user.click(button("Compliance"));
	expect(field("Bind spec")).toHaveAttribute("aria-invalid", "true");
	expect(field("Bind spec").querySelector('option[value="$in.other"]')).toBeDisabled();
	await user.selectOptions(field("Bind spec"), "$in.spec");
	expect(field("Bind spec")).toHaveAttribute("aria-invalid", "false");
	await user.click(button("Disconnect spec"));
	expect(field("Bind spec")).toHaveAttribute("aria-invalid", "false");
	expect(screen.queryByText("Use the matching workflow input for this assignment.")).toBeNull();
	expect(load((await save()).source)).toHaveProperty("steps.0.parallel.2.with", { pr: "$in.pr" });
	await user.click(button("Disconnect pr"));
	expect(field("Bind pr")).toHaveAttribute("aria-invalid", "true");
});

it("edits Start requirements without changing the reader bindings and reopens a saved explicit zero", async () => {
	const user = open(fixtureDefinition("testdata/research"));
	await user.click(button("Workflow settings"));
	expect(field("files minimum files")).toHaveValue("1");
	expect(field("prompt must not be blank")).toBeChecked();
	await user.selectOptions(field("files minimum files"), "2");
	await user.selectOptions(field("files minimum files"), "0");
	await user.click(button("Undo"));
	expect(field("files minimum files")).toHaveValue("2");
	await user.click(button("Redo"));
	await user.click(field("prompt must not be blank"));
	const saved = await save();
	expect(projection(saved.document)?.inputs).toEqual({prompt:"Text", files:{type:"Artifact[]",minItems:0}});
	cleanup();
	const reopened = open(saved);
	await reopened.click(button("Workflow settings"));
	expect(field("files minimum files")).toHaveValue("0");
	await reopened.click(field("prompt must not be blank"));
	await reopened.click(button("Report"));
	expect(field("Bind sources")).toHaveValue("$in.files");
	expect(field("Bind question")).toHaveValue("$in.prompt");
});

it("changes only the focused invocation, including after keyboard undo, duplicate and detach", async () => {
	const user = open();
	await user.click(button("Security"));
	await user.click(button("Focus"));
	const fresh = () => screen.getByRole("radio", { name: "Start fresh" });
	const reuse = () => screen.getByRole("radio", { name: "Continue" });
	expect(fresh()).toBeChecked();
	fresh().focus();
	await user.keyboard("{ArrowRight}");
	expect(reuse()).toBeChecked();
	expect(screen.getByText(/Continue with this reviewer/)).toBeVisible();
	await user.keyboard("{Control>}z{/Control}");
	expect(fresh()).toBeChecked();
	await user.click(button("Redo"));
	expect(reuse()).toBeChecked();
	await user.click(button("Canvas"));
	await user.click(button("Add branch"));
	await user.click(await screen.findByRole("menuitem", { name: "Start from Security" }));
	expect(reuse()).toBeChecked();
	await user.click(fresh());
	await user.click(button("Make independent"));
	await user.click(button("Only this step"));
	set("agent name", "separate");
	await user.click(button("Add agent"));
	const saved = await save();
	const branches = (projection(saved.document)!.steps as Fields[])[0].parallel as Fields[];
	expect(branches.map(b => b.session)).toEqual(["fresh", "fresh", "fresh", "reuse", "fresh"]);
	expect(branches.at(-1)?.agent).toBe("separate");
	cleanup();
	open(saved);
	await user.click(button("Security"));
	expect(reuse()).toBeChecked();
	await user.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toEqual(projection(saved.document));
});

it("edits the specification draft cycle without changing the previous file and notes bindings", async () => {
	const user = open(fixtureDefinition("testdata/specification"));
	await user.click(button("Repeat up to 3 times"));
	await user.click(screen.getByRole("button", { name: /Steps.*4 steps/ }));
	await user.click(button("Draft"));
	await user.click(field("Continue"));
	expect(screen.getByText(/Continue the same conversation for the next draft/)).toBeVisible();
	expect(projection((await save()).document)).toHaveProperty("steps.0.steps.0", expect.objectContaining({
		session: "reuse", with: expect.objectContaining({ previous: "$state.previous", changes: "$state.notes" }),
	}));
});

const inspections = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
it.skipIf(!inspections)("engine inspections · saves and reopens the exact mixed panel with three linked local templates", async () => {
	const mixed: Definition = JSON.parse(readFileSync(join(inspections!, "panel-draft.json"), "utf8"));
	const source = mixed.source.replaceAll("session: reuse", "session: fresh");
	const docs = readFileSync("../backend/internal/service/workflow/testdata/development.yaml", "utf8").split("---\n");
	const templates = docs.slice(0, 3).map(raw => {
		const doc = load(raw) as Fields;
		return {
			ref: String(doc.id), source: JSON.stringify(doc), name: String(doc.name), description: String(doc.description),
			revision: 1, generation: 1, archived: false, published: true, included: false,
		};
	});
	const library = { ...catalogue, templates };
	const user = open({ ...mixed, source, document: JSON.stringify(load(source)) }, library);
	for (const role of ["Correctness", "Intent"]) {
		await user.click(button(role));
		expect(field("Start fresh")).toBeChecked();
		await user.click(field("Continue"));
	}
	await user.click(button("Security"));
	expect(field("Start fresh")).toBeChecked();
	const saved = await save();
	expect(load(saved.source)).toEqual(JSON.parse(mixed.document!));
	cleanup();
	const reopened = open(saved, library);
	await reopened.click(button("Intent"));
	expect(field("Continue")).toBeChecked();
	await reopened.click(screen.getByText("Project template"));
	expect(screen.getByText(/lab.context-reviewer@1/)).toBeVisible();
	await reopened.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toEqual(JSON.parse(mixed.document!));
});

it("preserves an unfamiliar policy and other host fields when editing a different reviewer", async () => {
	const def = fixtureDefinition("testdata/panel");
	const doc = JSON.parse(def.document!);
	const branches = doc.steps[0].parallel;
	branches[0].session = { future: "opaque" };
	branches[3].futureOptions = { on: false, count: 0 };
	const user = open({ ...def, document: JSON.stringify(doc), source: JSON.stringify(doc) });
	await user.click(button("Security"));
	await user.click(field("Continue"));
	branches[3].session = "reuse";
	expect(load((await save()).source)).toEqual(doc);
	await user.click(button("General"));
	expect(screen.getByText("Choose Start fresh or Continue for this step.")).toBeVisible();
	expect(field("Start fresh")).not.toBeChecked();
	expect(field("Continue")).not.toBeChecked();
});
