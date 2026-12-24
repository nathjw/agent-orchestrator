import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { fixtureDefinition } from "../lib/workflow-fixtures.test-support";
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
const roster = ["general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer"];

function open(definition: Definition, overrides: Partial<Catalogue> = {}) {
	const catalogue: Catalogue = {
		definitions: [implementation, copy, panel, spec, { ...spec, ref: "team.specification@2", published: false }],
		examples: [], presets: [], replacement: fixtureDefinition("testdata/replacement").document!,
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
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowEditor hostId="fixture" projectId="demo" catalogue={catalogue} document={{ definition }} />
	</QueryClientProvider>);
	return userEvent.setup();
}

it("inspects the published version, requires explicit replacement and preserves the approved specification and signals", async () => {
	const user = open(fixtureDefinition("testdata/design"));
	await user.click(button("Build"));
	await user.selectOptions(field("Workflow version"), copy.ref);
	expect(within(field("Workflow version")).queryByText("team.specification@2")).toBeNull();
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
	await user.click(button("Make a copy"));
	await user.click(button("While running"));
	expect(button("Request Native Review")).toBeVisible();
	await user.selectOptions(field("Review workflow"), panel.ref);
	await user.click(button("Replace native review with panel"));
	expect(button("Reserve Review")).toBeVisible();
	expect(button("Submit Review")).toBeVisible();
	await user.click(button("YAML"));
	const original = JSON.parse(implementation.document!);
	const replacement = JSON.parse(fixtureDefinition("testdata/replacement").document!);
	replacement.steps[1].roster = roster;
	expect(source()).toEqual({ ...original, id: "team.implementation@1", inputs: { ...original.inputs, plan: "Artifact" },
		watch: [replacement, ...original.watch.slice(1)] });
	await user.click(button("Undo"));
	expect(source()).toEqual({ ...original, id: "team.implementation@1" });
});

it("inserts only on choosing a version and rules out nested watches and recursive dependencies", async () => {
	const user = open(fixtureDefinition("implementation"), { calls: {
		[copy.ref]: { reactive: true }, [spec.ref]: { dependencies: [implementation.ref] }, [panel.ref]: {},
	} });
	await user.click(button("While running"));
	await user.click(button("Feedback Ready"));
	await user.click(button("Insert before Send Feedback"));
	await user.click(await menu("Call a workflow…"));
	const picker = within(field("Workflow version"));
	expect(picker.getByRole("option", { name: /team.copy/ })).toBeDisabled();
	expect(picker.getByRole("option", { name: /specification/ })).toBeDisabled();
	await user.selectOptions(field("Workflow version"), panel.ref);
	await user.click(button("Insert " + panel.ref));
	expect(inspector().getByText(panel.ref, { selector: "span" })).toBeVisible();
	await user.click(button("Undo"));
	expect(button("Send Feedback")).toBeVisible();
});

it("switches trigger and repairs the action and event binding using only compatible contracts", async () => {
	const user = open(implementation);
	await user.click(button("Make a copy"));
	await user.click(button("While running"));
	await user.click(button("CI Failure"));
	await user.selectOptions(field("event"), "ao.feedbackReady");
	await user.click(button("Send CI"));
	expect(inspector().getByText(/Choose an action for this trigger/)).toBeVisible();
	await user.selectOptions(field("action"), "ao.sendFeedback");
	expect(field("Bind batch")).toHaveValue("$event");
	expect(inspector().getByText(/already used/)).toBeVisible();
	await user.click(button("While running"));
	await user.click(screen.getAllByRole("button", { name: "Feedback Ready" })[1]);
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
	await user.click(button("YAML"));
	expect(source()).toMatchObject({ steps: [{ repeat: 2, steps: [{}, { requireNotes: ["revise", "reject"] }, {},
		{ if: { eq: ["$decision.choice", "revise"] }, then: [{ end: "insufficient" }] }] }, { end: "exhausted" }] });
});

it("maps ordered projections and guides compiler errors back to the affected field", async () => {
	const user = open(fixtureDefinition("testdata/panel"));
	await user.click(button("Combined"));
	expect(field("Bind approved 1")).toHaveValue("$reviews[].approved");
	expect(field("Bind suggestions")).toHaveValue("#flatten");
	await user.selectOptions(field("Bind reports"), "$in.prompt");
	await user.click(button("Close inspector"));
	host.POST.mockRejectedValueOnce(new Error("team.review-panel@1:43 $.steps.1.transform.reports: incompatible result"));
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Check Combined" }));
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
	await user.selectOptions(field("Workflow version"), copy.ref);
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
	await user.click(button("Make a copy"));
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
	host.POST.mockRejectedValueOnce(new Error("ao.implementation@1:4 $.steps.0.if: conflicting writer"));
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Check Build" }));
	expect(field("Workflow version")).toHaveFocus();
	host.POST.mockResolvedValueOnce({ data: { definition: design, width: 2, maxTurns: 6,
		issues: ["specification-writer: unavailable model"] } });
	await user.click(button("Validate and preview"));
	await user.click(await screen.findByRole("button", { name: "Check Design" }));
	expect(inspector().getByText(spec.ref, { selector: "span" })).toBeVisible();
	expect(button("Publish")).toBeDisabled();
});
