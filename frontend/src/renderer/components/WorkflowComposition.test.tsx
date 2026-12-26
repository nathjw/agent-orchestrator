import { readFileSync } from "node:fs";
import { join } from "node:path";
import { duplicateWorkflow, pickWorkflow } from "./workflow-picker.test-support";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); host.POST.mockReset(); });
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
const inspector = () => within(screen.getByRole("complementary", { name: "Step inspector" }));
const menu = (name: string) => screen.findByRole("menuitem", { name });
const source = () => load((field("Workflow YAML") as HTMLTextAreaElement).value);
const fixture = (name: string) => ({ ...fixtureDefinition(name), published: true });
const implementation = fixture("implementation");
const spec = fixture("testdata/specification");
const panel = fixture("testdata/panel");
const copy = { ...implementation, ref: "team.copy@5",
	document: implementation.document!.replace(implementation.ref, "team.copy@5").replace("Artifact?", "Artifact") };
const roster = ["general", "intent", "compliance", "security"];

function open(definition: Definition, overrides: Partial<Catalogue> = {}) {
	const catalogue: Catalogue = {
		definitions: [implementation, copy, panel, spec, { ...spec, ref: "team.specification@2", published: false }],
		examples: [], templates: fixtureTemplates, replacement: fixtureDefinition("testdata/replacement").document!,
		calls: {
			[implementation.ref]: { reactive: true, lead: true, signals: ["opened", "ready", "merged"] },
			[copy.ref]: { reactive: true, lead: true, signals: ["opened", "ready", "merged"] },
			[spec.ref]: {}, [panel.ref]: { reviewers: roster },
		},
		contracts: [
			{ kind: "event", name: "ao.ciFailure", result: "CIFailure" },
			{ kind: "event", name: "ao.feedbackReady", result: "FeedbackBatch" },
			{ kind: "action", name: "ao.sendCI", event: "ao.ciFailure", result: "Receipt", inputs: { failure: "CIFailure" } },
			{ kind: "action", name: "ao.sendFeedback", event: "ao.feedbackReady", result: "Receipt", inputs: { batch: "FeedbackBatch" } },
		], ...overrides,
	};
	host.POST.mockImplementation(async (_, { body }) => {
		if (body.operation !== "replaceReview") throw new Error("Unexpected operation");
		const original = JSON.parse(body.definition.source);
		const change = JSON.parse(catalogue.replacement);
		const reviewers = catalogue.calls![body.base].reviewers;
		change.steps[1] = { ...change.steps[1], call: body.base, roster: reviewers };
		original.inputs.plan = "Artifact";
		original.watch[0] = change;
		return { data: { definition: { ...body.definition, document: JSON.stringify(original) }, panelWorkflow: body.base, panelRoles: reviewers } };
	});
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowEditor hostId="fixture" projectId="demo" catalogue={catalogue} document={{ definition }} />
	</QueryClientProvider>);
	return userEvent.setup();
}

it("inspects the published version, requires explicit replacement and preserves the approved specification and signals", async () => {
	const user = open(fixtureDefinition("testdata/design"));
	await user.click(button("Build"));
	await user.click(field("Workflow version"));
	await user.type(screen.getByRole("searchbox"), "team.specification@2");
	expect(screen.getByText("No matching workflows.")).toBeVisible();
	await user.clear(screen.getByRole("searchbox"));
	await user.click(button(/team.copy@5/));
	expect(button("Undo")).toBeDisabled();
	await user.click(button("Inspect " + copy.ref));
	const dialog = screen.getByRole("dialog");
	expect(within(dialog).getByText(/Read-only/)).toBeVisible();
	expect(within(dialog).queryByRole("button", { name: /Insert/ })).toBeNull();
	await user.click(within(dialog).getByRole("button", { name: "Close" }));
	await waitFor(() => expect(button("Inspect " + copy.ref)).toHaveFocus());
	expect(field("Workflow version")).toHaveValue(copy.ref);
	await user.click(button("Replace with " + copy.ref));
	expect(field("Bind plan")).toHaveValue("$design.spec");
	await user.click(screen.getByLabelText(/merged · MergeProof/));
	await user.click(button("YAML"));
	expect(source()).toMatchObject({ steps: [{}, {}, {}, {
		call: copy.ref, with: { files: "$in.files", prompt: "$in.prompt", plan: "$design.spec" }, forward: ["opened", "ready"],
	}, {}] });
	expect(host.POST).not.toHaveBeenCalled();
});

it("shows event and response together, replaces only native review, and undoes the plan and roster in one edit", async () => {
	const user = open(implementation);
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	expect(button("Ask your usual reviewers")).toBeVisible();
	await pickWorkflow(user, field("Review workflow"), panel.ref);
	await user.click(button("Use this panel"));
	expect(button("Reserve the pull request for review")).toBeVisible();
	expect(button("Post one combined GitHub comment")).toBeVisible();
	await user.click(button("YAML"));
	const original = JSON.parse(implementation.document!);
	const replacement = JSON.parse(fixtureDefinition("testdata/replacement").document!);
	replacement.steps[1].roster = roster;
	expect(source()).toEqual({ ...original, id: "team.implementation@1", inputs: { ...original.inputs, plan: "Artifact" },
		watch: [replacement, ...original.watch.slice(1)] });
	await user.click(button("Undo"));
	expect(source()).toEqual({ ...original, id: "team.implementation@1" });
});

it("repairs an imported reviewer order by explicitly reselecting the same panel", async () => {
	const draft = fixtureDefinition("implementation");
	const doc = JSON.parse(draft.document!);
	const replacement = JSON.parse(fixtureDefinition("testdata/replacement").document!);
	replacement.steps[1].roster = roster.toReversed();
	doc.watch[0] = replacement;
	doc.inputs.plan = "Artifact";
	const user = open({ ...draft, document: JSON.stringify(doc) });
	await user.click(button("While running"));
	await user.click(button("A pull request is ready for review"));
	await user.click(button("Panel"));
	expect(field("Workflow version")).toHaveValue(panel.ref);
	await pickWorkflow(user, field("Workflow version"), panel.ref);
	await user.click(button("Replace with " + panel.ref));
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("watch.0.steps.1.roster", roster);
});

it("inserts only on choosing a version and rules out nested watches and recursive dependencies", async () => {
	const user = open(fixtureDefinition("implementation"), { calls: {
		[copy.ref]: { reactive: true }, [spec.ref]: { dependencies: [implementation.ref] }, [panel.ref]: {},
	} });
	await user.click(button("While running"));
	await user.click(button("Feedback is ready"));
	await user.click(button("Insert before Send feedback to the lead"));
	await user.click(await menu("Use another workflow…"));
	await user.click(field("Workflow version"));
	await user.click(button("Why are some unavailable?"));
	const picker = within(screen.getByRole("dialog", { name: "Workflow version choices" }));
	expect(picker.getByRole("button", { name: /team.copy/ })).toBeDisabled();
	expect(picker.getByRole("button", { name: /specification/ })).toBeDisabled();
	await user.keyboard("{Escape}");
	await pickWorkflow(user, field("Workflow version"), panel.ref);
	await user.click(button("Insert " + panel.ref));
	expect(inspector().getByText("Review panel · v1", { selector: "span" })).toBeVisible();
	await user.click(button("Undo"));
	expect(button("Send feedback to the lead")).toBeVisible();
});

it("switches trigger and repairs the action and event binding using only compatible contracts", async () => {
	const user = open(implementation);
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	await user.click(button("A check fails"));
	await user.selectOptions(field("event"), "ao.feedbackReady");
	await user.click(button("Send failed checks to the lead"));
	expect(inspector().getByText(/Choose an action for this trigger/)).toBeVisible();
	await user.selectOptions(field("action"), "ao.sendFeedback");
	expect(field("Bind batch")).toHaveValue("$event");
	expect(inspector().getByText(/already used/)).toBeVisible();
	await user.click(button("While running"));
	await user.click(screen.getAllByRole("button", { name: "Feedback is ready" })[1]);
	await user.click(button("Remove handler"));
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("watch.1.steps.0", { action: "ao.sendFeedback", with: { batch: "$event" } });
});

it("edits the loop limit, notes policy, decision condition, state and early exit on one document", async () => {
	const user = open(fixtureDefinition("testdata/specification"));
	await user.click(button("Repeat up to 3 times"));
	fireEvent.change(field("Maximum iterations"), { target: { value: 2 } });
	expect(screen.getAllByLabelText("Bind previous")[1]).toHaveValue("$draft");
	await user.click(button(/Steps.*4 steps/));
	await user.click(button(/^Is this specification/));
	expect(field("Bind previous")).toHaveValue("$state.previous");
	expect(field("Bind candidate")).toHaveValue("$draft");
	await user.click(field("Require notes for reject"));
	await user.click(screen.getAllByRole("button", { name: "Condition" })[1]);
	await user.selectOptions(field("Decision choice"), "revise");
	await user.click(button(/Then.*rejected/));
	await user.click(button("End · rejected"));
	await user.selectOptions(field("Outcome"), "insufficient");
	const reason = "No match for <status>.";
	const guidance = "Check the account.";
	fireEvent.change(field("What happened?"), { target: { value: reason } });
	fireEvent.change(field("Suggested next step"), { target: { value: guidance } });
	expect(screen.getByLabelText("Run preview")).toHaveTextContent(reason);
	expect(screen.getByLabelText("Run preview")).toHaveTextContent(guidance);
	await user.selectOptions(field("Outcome"), "success");
	expect(screen.queryByLabelText("What happened?")).toBeNull();
	await user.click(button("Undo"));
	expect(field("What happened?")).toHaveValue(reason);
	expect(field("Suggested next step")).toHaveValue(guidance);
	await user.click(button("YAML"));
	expect(source()).toMatchObject({ steps: [{ repeat: 2, steps: [{}, { requireNotes: ["revise", "reject"] }, {},
		{ if: { eq: ["$decision.choice", "revise"] }, then: [{ end: "insufficient", reason, guidance }] }] }, { end: "exhausted" }] });
});

it("maps ordered projections and guides compiler errors back to the affected field", async () => {
	const user = open(fixtureDefinition("testdata/panel"));
	await user.click(button("Combined"));
	expect(field("Bind approved 1")).toHaveValue("$reviews[].approved");
	expect(field("Bind suggestions")).toHaveValue("#flatten");
	await user.selectOptions(field("Bind reports"), "$in.prompt");
	await user.click(button("Close inspector"));
	host.POST.mockResolvedValueOnce({ error: { code: "WORKFLOW_DIAGNOSTIC", message: "Incompatible result",
		details: { document: panel.ref, path: "$.steps.1.transform.reports", reason: "incompatible", expected: "ReviewResult[]", actual: "Text" } } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	await waitFor(() => expect(field("Bind reports")).toHaveFocus());
	await user.selectOptions(field("Bind reports"), "$reviews");
	expect(button("Publish")).toBeDisabled();
	await user.click(button("YAML"));
	expect(source()).toEqual(JSON.parse(panel.document!));
});

it("keeps a missing pin visible until the author chooses an available replacement", async () => {
	const design = fixtureDefinition("testdata/design");
	const user = open({ ...design, document: design.document!.replace(implementation.ref, "team.missing@7") });
	await user.click(button("Build"));
	expect(inspector().getByText(/Missing team.missing@7/)).toBeVisible();
	await pickWorkflow(user, field("Workflow version"), copy.ref);
	expect(button("Undo")).toBeDisabled();
	await user.click(button("Replace with " + copy.ref));
	expect(inspector().queryByText(/Missing team.missing@7/)).toBeNull();
	await user.click(button("Undo"));
	expect(inspector().getByText(/Missing team.missing@7/)).toBeVisible();
});

it("edits nested list operations using scoped result paths", async () => {
	const user = open(fixtureDefinition("testdata/design"));
	await user.click(button("Context"));
	expect(field("Bind files")).toHaveValue("#concat");
	await user.selectOptions(field("Bind files"), "#empty");
	expect(field("Bind files 1 2")).toHaveValue("$analysis");
	await user.click(button("Add list"));
	await user.selectOptions(field("Bind files 1 3"), "$in.files");
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("steps.1.transform.files", { empty: { concat: ["$in.files", "$analysis", "$in.files"] } });
});

it("blocks publication when a local revision collides with an existing host draft", async () => {
	const user = open(implementation);
	await duplicateWorkflow(user);
	fireEvent.change(field("Revision"), { target: { value: "team.specification@2" } });
	expect(screen.getByText("Conflicted")).toBeVisible();
	host.POST.mockResolvedValueOnce({ data: { definition: { ...spec, ref: "team.specification@2", published: false }, width: 1, maxTurns: 1 } });
	await user.click(button("Validate and preview"));
	await screen.findByText("Validation passed");
	expect(button("Publish")).toBeDisabled();
	expect(field("Revision")).toHaveValue("team.specification@2");
	expect(button("Undo")).toBeEnabled();
});

it("links a child compiler path and nested role issue to the caller, even when the path also exists locally", async () => {
	const design = fixtureDefinition("testdata/design");
	const user = open(design);
	host.POST.mockResolvedValueOnce({ error: { code: "WORKFLOW_DIAGNOSTIC", message: "Conflicting writer",
		details: { document: implementation.ref, path: "$.steps.0.if", reason: "session" } } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	expect(field("Workflow version")).toHaveFocus();
	host.POST.mockResolvedValueOnce({ data: { definition: design, width: 2, maxTurns: 6,
		issues: ["unavailable model"], issueOwners: [{ index: 0, agent: "specification-writer", workflow: spec.ref }] } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	expect(inspector().getByText("Specification · v1", { selector: "span" })).toBeVisible();
	expect(button("Publish")).toBeDisabled();
});

it("opens While running and repairs an empty handler with a missing trigger", async () => {
	const doc = JSON.parse(implementation.document!);
	doc.watch = [{ id: "review", steps: [] }];
	const user = open({ ...implementation, published: false, document: JSON.stringify(doc) });
	await user.click(button("While running"));
	await user.click(button(/Incomplete handler/));
	await user.selectOptions(field("event"), "ao.ciFailure");
	await user.click(button("Add first step"));
	await user.click(await menu("Action"));
	await user.selectOptions(field("action"), "ao.sendCI");
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("watch", [{ id: "review", event: "ao.ciFailure",
		steps: [{ action: "ao.sendCI", with: { failure: "$event" } }] }]);
});

it("locks outcomes used in reversed comparisons and nested transform expressions", async () => {
	const doc = JSON.parse(spec.document!);
	const body = doc.steps[0].steps;
	body[3].if = { eq: ["reject", "$decision.choice"] };
	body.splice(2, 0, { id: "check", transform: { editing: { eq: [{ eq: ["$decision.choice", "revise"] }, true] } } });
	const user = open({ ...spec, published: false, document: JSON.stringify(doc) });
	await user.click(button(/Steps.*5 steps/));
	await user.click(button(/^Is this specification/));
	expect(field("Choice 3")).toHaveAttribute("readonly");
	expect(button("Remove choice reject")).toBeDisabled();
	expect(field("Choice 2")).toHaveAttribute("readonly");
	expect(button("Remove choice revise")).toBeDisabled();
});

it("allows manual wiring when a panel requires another input", async () => {
	const doc = JSON.parse(panel.document!);
	doc.inputs = { pr: "PullRequest", extra: "Text" };
	doc.steps[0].parallel = doc.steps[0].parallel.filter((s: { id: string }) => ["general", "security"].includes(s.id));
	const slim = { ...panel, ref: "team.slim@1", document: JSON.stringify({ ...doc, id: "team.slim@1" }) };
	const roles = [roster[0], roster[3]];
	const user = open(implementation, {
		definitions: [implementation, panel, slim],
		calls: { [panel.ref]: { reviewers: roster }, [slim.ref]: { reviewers: roles, panelIssue: "Extra template bindings" } },
	});
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	await user.click(field("Review workflow"));
	expect(screen.queryByRole("button", { name: /team.slim@1/ })).toBeNull();
	await user.click(button("Why are some unavailable?"));
	expect(button(/team.slim@1/)).toBeDisabled();
	expect(button(/team.slim@1/)).toHaveTextContent("Wire this panel manually. Extra template bindings");
	await user.click(button(new RegExp(panel.ref)));
	await user.click(button("Use this panel"));
	await user.click(button("A pull request is ready for review"));
	await user.click(button("Panel"));
	await pickWorkflow(user, field("Workflow version"), slim.ref);
	await user.click(button("Replace with " + slim.ref));
	for (const key of ["prompt", "files", "spec"]) await user.click(button("Disconnect " + key));
	expect(inspector().queryByText("Extra template bindings")).toBeNull();
	expect(field("Bind pr")).toHaveValue("$pr");
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("watch.0.steps.1", { id: "panel", call: slim.ref, roster: roles, with: { pr: "$pr", extra: "$in.prompt" } });
});

it.each([
	{ values: ["draft", "final"], compatible: true },
	{ values: ["final", "draft"], compatible: false },
	{ values: ["draft", "other"], compatible: false },
])("compares forwarded enum values and order against $values", async ({ values, compatible }) => {
	const status = { enum: ["draft", "final"] };
	const child = { ...spec, document: JSON.stringify({ id: spec.ref, inputs: { status }, outputs: {}, signals: { status },
		steps: [{ emit: "status", value: "$in.status" }, { end: {} }] }) };
	const doc = { id: "team.caller@1", inputs: { status }, outputs: {}, signals: { status: { enum: values } },
		steps: [{ id: "notify", call: spec.ref, with: { status: "$in.status" }, forward: ["status"] }, { end: {} }] };
	const user = open({ ...spec, published: false, ref: doc.id, document: JSON.stringify(doc) },
		{ definitions: [child], calls: { [spec.ref]: { signals: ["status"] } } });
	await user.click(button("Notify"));
	const warning = inspector().queryByText(/Check the update passed on/);
	const toggle = screen.getByLabelText(/status · draft/);
	await user.click(toggle);
	if (compatible) {
		expect(warning).toBeNull();
		expect(toggle).toBeEnabled();
		await user.click(toggle);
		expect(toggle).toBeChecked();
	} else {
		expect(warning).not.toBeNull();
		expect(toggle).toBeDisabled();
	}
});

it.each(["Then", "Else"])("excludes later parent results when suggesting a call inside %s", async lane => {
	const doc = { id: "team.branch@1", agents: { writer: { template: "ao.specification-writer@1" } }, inputs: {}, outputs: {}, steps: [
		{ if: "$ctx.assign", then: [] },
		{ id: "writer", agent: "writer", returns: "Artifact" },
		{ end: {} },
	] };
	const child = { ...spec, document: JSON.stringify({ id: spec.ref, inputs: { plan: "Artifact" }, outputs: {}, steps: [{ end: {} }] }) };
	const user = open({ ...spec, ref: doc.id, published: false, document: JSON.stringify(doc) }, { definitions: [child] });
	await user.click(button(new RegExp("^" + lane + ".*Continue")));
	await user.click(button("Add first step"));
	await user.click(await menu("Use another workflow…"));
	await pickWorkflow(user, field("Workflow version"), child.ref);
	await user.click(button("Insert " + child.ref));
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("steps.0." + lane.toLowerCase() + ".0.with", {});
});

async function validateChanges(user: ReturnType<typeof open>, section: string) {
	host.POST.mockImplementationOnce(async (_, { body }) => ({ data: {
		definition: { ...body.definition, document: JSON.stringify(load(body.definition.source)) },
		width: 0, maxTurns: 1, changes: ["id", section],
	} }));
	await user.click(button("Validate and preview"));
	return within(await screen.findByRole("complementary", { name: "Validation preview" }));
}

it("reports the deleted middle handler and its action without changing later handlers", async () => {
	const user = open(implementation);
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	await user.click(button("A check fails"));
	await user.click(button("Remove handler"));
	const preview = await validateChanges(user, "watch");
	expect(preview.getAllByText(/^Removed ·/).map(el => el.textContent)).toEqual(["Removed · A check fails", "Removed · Send failed checks to the lead"]);
	expect(preview.queryAllByRole("button", { name: /→|Completion Candidate|Request Completion/ })).toHaveLength(0);
});

it("matches unchanged anonymous steps after a deletion within one handler", async () => {
	const doc = JSON.parse(implementation.document!);
	doc.signals.alsoOpened = "PullRequest";
	doc.watch.find((row: { id: string }) => row.id === "observed").steps.unshift({ emit: "alsoOpened", value: "$event" });
	const original = { ...implementation, document: JSON.stringify(doc) };
	const user = open(original, { definitions: [original] });
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	await user.click(button("A pull request opens"));
	await user.click(button("Actions for Send update · alsoOpened"));
	await user.click(await menu("Remove step"));
	const preview = await validateChanges(user, "watch");
	expect(preview.getAllByText(/^Removed ·/).map(el => el.textContent)).toEqual(["Removed · Send update · alsoOpened"]);
	expect(preview.queryByRole("button", { name: /Send update · opened/ })).toBeNull();
});

it("keeps reordered parallel branches visible in the preview without claiming removal", async () => {
	const user = open(panel);
	await duplicateWorkflow(user);
	await user.click(button("Actions for Security"));
	await user.click(await menu("Move earlier"));
	const preview = await validateChanges(user, "steps");
	expect(preview.getByRole("button", { name: /Moved · Security/ })).toBeVisible();
	expect(preview.queryByText(/^Removed ·/)).toBeNull();
});

it.each([
	{ caller: "Entry[]", compatible: true },
	{ caller: "Entry", compatible: false },
	{ caller: "Entry[]?", compatible: false },
	{ caller: "Entry?[]", compatible: false },
	{ caller: "Entry[][]", compatible: false },
])("checks the record alias and wrappers when forwarding Item[] to $caller", async ({ caller, compatible }) => {
	const shape = { name: "Text", ready: "Bool" };
	const rule = { eq: ["$value.ready", true] };
	const child = { ...spec, document: JSON.stringify({ id: spec.ref, types: { Item: shape }, validate: { Item: rule },
		inputs: { items: "Item[]" }, signals: { items: "Item[]" }, outputs: {},
		steps: [{ emit: "items", value: "$in.items" }, { end: {} }] }) };
	const doc = { id: "team.caller@1", types: { Entry: shape }, validate: { Entry: rule }, inputs: { items: "Entry[]" },
		signals: { items: caller }, outputs: {},
		steps: [{ id: "notify", call: spec.ref, with: { items: "$in.items" }, forward: ["items"] }, { end: {} }] };
	const user = open({ ...spec, published: false, ref: doc.id, document: JSON.stringify(doc) },
		{ definitions: [child], calls: { [spec.ref]: { signals: ["items"] } } });
	await user.click(button("Notify"));
	const toggle = screen.getByLabelText(/items · List of Item/);
	expect(!!inspector().queryByText(/Check the update passed on/)).toBe(!compatible);
	await user.click(toggle);
	if (compatible) {
		expect(toggle).toBeEnabled();
		await user.click(toggle);
		expect(toggle).toBeChecked();
	} else expect(toggle).toBeDisabled();
});

it("keeps an archived exact call inspectable while excluding it from replacements", async () => {
	const family = { name: "Prepare specification", description: "", generation: 2, archived: true };
	const user = open(fixtureDefinition("testdata/design"), { definitions: [implementation, { ...spec, family }] });
	await user.click(button("Design"));
	expect(inspector().getByText("Prepare specification · v1 · Archived")).toBeVisible();
	await user.click(field("Workflow version"));
	expect(screen.queryByRole("button", { name: /Prepare specification/ })).toBeNull();
	await user.keyboard("{Escape}");
	await user.click(button("Inspect workflow"));
	expect(screen.getByRole("dialog")).toBeVisible();
	expect(host.POST).not.toHaveBeenCalled();
});

it("excludes archived panels from the review replacement picker", async () => {
	const family = { name: "Former panel", description: "", generation: 2, archived: true };
	const user = open(implementation, { definitions: [implementation, { ...panel, family }] });
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	expect(screen.queryByLabelText("Review workflow")).toBeNull();
	expect(button("Ask your usual reviewers")).toBeVisible();
});

it("uses the compatible panel once, allows an older pin, and replaces that exact call only on request", async () => {
	const versions = [9, 10, 12].map(n => ({ ...panel, ref: "team.review-panel@" + n,
		document: panel.document!.replace(panel.ref, "team.review-panel@" + n) }));
	const user = open(implementation, {
		definitions: [implementation, ...versions], calls: {
			[versions[0].ref]: { reviewers: roster }, [versions[1].ref]: { reviewers: roster },
			[versions[2].ref]: { reviewers: roster, panelIssue: "Needs a manual connection" },
		},
	});
	await duplicateWorkflow(user);
	await user.click(button("While running"));
	await user.click(field("Review workflow"));
	expect(button(/team.review-panel@10/)).toBeEnabled();
	expect(screen.queryByRole("button", { name: /team.review-panel@9/ })).toBeNull();
	await user.click(button(/Choose another version/));
	expect(button(/team.review-panel@12/)).toBeDisabled();
	await user.click(button(/team.review-panel@9/));
	expect(field("Review workflow")).toHaveValue(versions[0].ref);
	await user.click(button("Use this panel"));
	await user.click(button("A pull request is ready for review"));
	await user.click(button("Panel"));
	expect(field("Workflow version")).toHaveValue(versions[0].ref);
	await user.click(field("Workflow version"));
	await user.click(button(/team.review-panel@12/));
	expect(inspector().getByText("Review panel · v9")).toBeVisible();
	await user.click(button("Replace with " + versions[2].ref));
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("watch.0.steps.1.call", versions[2].ref);
	await user.click(button("Undo"));
	expect(source()).toHaveProperty("watch.0.steps.1.call", versions[0].ref);
});

it.each([
	["renamed plan", "$in.approvedSpec", "$in.approvedSpec", "$in.approvedSpec", false],
	["same plan", "$in.plan", "$chosen.doc", "$in.plan", false],
	["forwarded plan", "$in.other", "$forwarded.plan", "$in.other", true],
	["unproven plan", "$draft", "$forwarded.plan", undefined, false],
] as const)("matches panel evidence in the lead and handler scopes independently · %s", async (_, input, binding, expected, matchesLocal) => {
	const draft = fixtureDefinition("implementation");
	const doc = JSON.parse(draft.document!);
	const branch = doc.steps[0].then;
	branch[0].with.plan = binding;
	branch.unshift({ id: "draft", agent: "writer", returns: "Artifact" },
		{ id: "chosen", transform: { doc: input } }, { id: "forwarded", transform: { plan: "$chosen.doc" } });
	doc.inputs = { ...doc.inputs, plan: "Artifact", other: "Artifact", approvedSpec: "Artifact" };
	const handler = JSON.parse(fixtureDefinition("testdata/replacement").document!);
	delete handler.steps[1].with.spec;
	handler.steps.splice(1, 0, { id: "chosen", transform: { doc: "$in.other" } });
	doc.watch[0] = handler;
	const sourceText = JSON.stringify(doc);
	const user = open({ ...draft, source: sourceText, document: sourceText });
	await user.click(button("While running"));
	await user.click(button("A pull request is ready for review"));
	await user.click(button("Panel"));
	const picker = field("Bind spec");
	const offered = [...picker.querySelectorAll("option:enabled")].map(o => o.getAttribute("value"));
	expect(offered).toEqual(matchesLocal ? [expected, "$chosen.doc"] : expected ? [expected] : []);
	await pickWorkflow(user, field("Workflow version"), panel.ref);
	await user.click(button("Replace with " + panel.ref));
	expect(field("Bind spec")).toHaveValue(expected ?? "");
	await user.click(button("YAML"));
	const args = handler.steps[2].with;
	expect(source()).toHaveProperty("watch.0.steps.2.with", expected ? { ...args, spec: expected } : args);
});

it.each(["$state.items", "$in.local"])("checks Next iteration against the child schema inferred from Initial state · %s", async items => {
	const child = { id: "team.source@1", outputs: { items: "Payload[][]" }, types: { Payload: { file: "Artifact" } } };
	const doc = { id: "team.parent@1", inputs: { local: "Payload[]" }, types: { Payload: { file: "Text" } },
		steps: [{ id: "child", call: child.id }, { repeat: 2, initial: { items: { flatten: "$child.items" } },
			steps: [{ id: "copy", transform: { items: "$state.items" } }], next: { items } }, { end: {} }] };
	const draft = (record: typeof child | typeof doc) => ({
		ref: record.id, source: JSON.stringify(record), document: JSON.stringify(record), revision: 1, published: false,
	});
	const user = open(draft(doc), { definitions: [{ ...draft(child), published: true }], calls: { [child.id]: {} } });
	await user.click(button("Repeat up to 2 times"));
	const next = within(screen.getByText("Next iteration").parentElement!).getByLabelText("Bind items");
	expect(next).toHaveAttribute("aria-invalid", String(items === "$in.local"));
	expect(next.querySelector('option[value="$state.items"]')).toBeEnabled();
	expect(next.querySelector('option[value="$copy.items"]')).toBeEnabled();
	if (items === "$in.local") expect(next.querySelector('option[value="$in.local"]')).toBeDisabled();
	else expect(next.querySelector('option[value="$in.local"]')).toBeNull();
	if (items === "$state.items") {
		await user.selectOptions(next, "#concat");
		const operand = screen.getByLabelText("Bind items 2");
		expect(operand.querySelector('option[value="$state.items"]')).toBeEnabled();
		expect(operand.querySelector('option[value="$in.local"]')).toBeNull();
	}
	await user.selectOptions(next, "$state.items");
	expect(next).toHaveAttribute("aria-invalid", "false");
	await user.click(button("YAML"));
	expect(source()).toHaveProperty("steps.1.next.items", "$state.items");
	expect(source()).toHaveProperty("steps.1.initial.items", { flatten: "$child.items" });
});

const inspections = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
it.skipIf(!inspections)("engine inspections · saves and publishes the checked Implementation replacement at the exact mixed revision", async () => {
	const read = (name: string) => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	const parent = read("panel-parent");
	const replacement = read("panel-replacement");
	const selected = { ...read("panel-draft"), published: true };
	const user = open({ ...parent, document: parent.source }, {
		definitions: [implementation, selected],
		calls: { [selected.ref]: { reviewers: replacement.panelRoles } },
	});
	host.POST.mockResolvedValueOnce({ data: replacement });
	await user.click(button("While running"));
	await pickWorkflow(user, field("Review workflow"), selected.ref);
	await screen.findByText(/Intent · Continue/);
	expect(screen.getByText(/Security · Start fresh/)).toBeVisible();
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "replaceReview", base: selected.ref });
	await user.click(button("Use this panel"));
	await user.click(button("Undo"));
	await user.click(button("Redo"));
	await user.click(button("YAML"));
	expect(source()).toEqual(JSON.parse(replacement.definition.document));
	host.POST.mockResolvedValueOnce({ data: read("panel-saved") });
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	host.POST.mockResolvedValueOnce({ data: read("panel-saved") });
	await user.click(button("Validate and preview"));
	await screen.findByText("Validation passed");
	host.POST.mockResolvedValueOnce({ data: read("panel-published") });
	await user.click(button("Publish"));
	await user.click(button("Publish version"));
	await screen.findByText("Published · Read-only");
	const request = host.POST.mock.calls.at(-1)![1].body;
	expect(request.operation).toBe("publish");
	expect(load(request.definition.source)).toEqual(JSON.parse(replacement.definition.document));
	expect(request).not.toHaveProperty("review");
});
