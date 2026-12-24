import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { draftKey, type Definition } from "../lib/workflow-definitions";
import { fixtureDefinition, workflowFixtures } from "../lib/workflow-fixtures.test-support";
import { formatSource, type Session } from "../lib/workflow-session";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); localStorage.clear(); host.POST.mockReset(); });
const definitions = workflowFixtures.map(name => ({ ...fixtureDefinition(name), published: true }));
const panel = fixtureDefinition("testdata/panel");
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
const stage = (n: number) => button(new RegExp("^Stage " + n + " of "));
const inspector = () => screen.getByRole("complementary", { name: "Step inspector" });

function open(definition: Definition, hostId = "one", projectId = "p") {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const catalogue = { definitions: definitions.filter(d => d.ref !== definition.ref), presets: [], examples: [], replacement: "{}",
		contracts: [{ kind: "agent", name: "security-reviewer", result: "ReviewResult", inputs: { pr: "PullRequest" } }] };
	const show = (document: { definition: Definition }) => render(<QueryClientProvider client={client}>
		<WorkflowEditor hostId={hostId} projectId={projectId} document={document} catalogue={catalogue} />
	</QueryClientProvider>);
	show({ definition });
	return { show, user: userEvent.setup(), drafts: () => client.getQueryData<Session[]>(draftKey(hostId, projectId))! };
}

it("preserves one reviewer, history, viewport and draft through all three views and a save", async () => {
	const doc = JSON.parse(panel.document!);
	doc.inputs.other = "PullRequest";
	const { user, show, drafts } = open({ ...panel, source: formatSource(doc), document: JSON.stringify(doc) });
	host.POST.mockImplementation((_path, { body }) => ({ data: { definition: {
		...body.definition, document: JSON.stringify(load(body.definition.source)), revision: 2,
	}, width: 4, maxTurns: 4 } }));
	await user.click(button("Security"));
	fireEvent.change(field("Step prompt"), { target: { value: "Check access." } });
	await user.click(button("Zoom in"));
	await user.click(button("Focus"));
	expect(stage(2)).toHaveAttribute("aria-current", "step");
	expect(button("Security")).toHaveAttribute("aria-pressed", "true");
	expect(button("Security")).toHaveAccessibleDescription(/security-reviewer.*pr.*\$in.pr/);
	expect(screen.getByText(/Wait for all 4/)).toBeVisible();
	await user.click(button("Move Security earlier"));
	expect(button("Security")).toHaveFocus();
	expect(within(inspector()).getByText(/Branch 3 of 4/)).toBeVisible();
	await user.selectOptions(field("Bind pr"), "$in.other");
	await user.click(button("YAML"));
	const yaml = field("Workflow YAML") as HTMLTextAreaElement;
	fireEvent.change(yaml, { target: { value: yaml.value.replace("Check access.", "Check role access.") } });
	yaml.setSelectionRange(15, 21);
	await user.click(button("Canvas"));
	expect(button("Reset zoom")).toHaveTextContent("110%");
	expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.2");
	expect(field("Step prompt")).toHaveValue("Check role access.");
	expect(field("Bind pr")).toHaveValue("$in.other");
	await user.click(button("YAML"));
	expect((field("Workflow YAML") as HTMLTextAreaElement).selectionStart).toBe(15);
	await user.click(button("Focus"));
	expect(drafts()).toHaveLength(1);
	expect(drafts()[0].past).toHaveLength(4);
	await user.click(button("Undo"));
	expect(field("Step prompt")).toHaveValue("Check access.");
	await user.click(button("Canvas"));
	await user.click(button("Undo"));
	expect(field("Bind pr")).toHaveValue("$in.pr");
	await user.click(button("Undo"));
	expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.3");
	for (let i = 0; i < 3; i++) await user.click(button("Redo"));
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(drafts()).toHaveLength(1);
	cleanup();
	show(drafts()[0]);
	expect(field("Step ID")).toHaveValue("security");
	expect(field("Bind pr")).toHaveValue("$in.other");
	await user.click(button("Validate and preview"));
	await screen.findByText("Validation passed");
	expect(host.POST.mock.calls.map(([, req]) => req.body.operation)).toEqual(["parse", "draft", "validate"]);
});

it("traverses a long sequence by keyboard, inserts inline and returns from the inspector", async () => {
	const doc = { id: "team.long@1", steps: Array.from({ length: 90 }, (_, i) => ({ id: "step" + i, transform: {} })) };
	const { user } = open({ ...panel, ref: doc.id, document: JSON.stringify(doc), source: formatSource(doc) });
	await user.click(button("Focus"));
	stage(1).focus();
	await user.keyboard("{End}{ArrowLeft}");
	expect(stage(90)).toHaveFocus();
	expect(stage(90)).toHaveAttribute("aria-current", "step");
	await user.keyboard("{Home}{ArrowRight}");
	expect(stage(2)).toHaveFocus();
	expect(button("Undo")).toBeDisabled();
	await user.tab();
	expect(button("Insert after Step0")).toHaveFocus();
	await user.keyboard("{Enter}");
	await user.click(await screen.findByRole("menuitem", { name: "Human decision" }));
	await waitFor(() => expect(field("human")).toHaveFocus());
	await user.keyboard("{Escape}");
	expect(button("Approve this version?")).toHaveFocus();
	expect(stage(3)).toHaveAttribute("aria-current", "step");
});

it("drills through the pinned specification, distinguishes exits and returns to the caller", async () => {
	const { user } = open(fixtureDefinition("testdata/design"));
	await user.click(button("Focus"));
	await user.click(stage(4));
	await user.click(button("Inspect workflow"));
	const dialog = within(screen.getByRole("dialog"));
	const step = (i: number) => dialog.getByRole("button", { name: new RegExp("^Stage " + i + " of ") });
	await user.click(step(2));
	expect(dialog.getByLabelText("Maximum iterations")).toHaveValue(3);
	await user.click(dialog.getByRole("button", { name: /Steps.*4 steps/ }));
	await user.click(step(3));
	expect(dialog.getByLabelText("human")).toHaveAttribute("readonly");
	await user.click(step(5));
	expect(dialog.queryByRole("button", { name: /Insert/ })).toBeNull();
	expect(dialog.queryByRole("button", { name: /Stage.*rejected/ })).toBeNull();
	await user.click(dialog.getByRole("button", { name: /Then.*rejected/ }));
	await user.click(step(2));
	expect(dialog.getByLabelText("Outcome")).toHaveValue("rejected");
	await user.click(dialog.getByRole("button", { name: "Back" }));
	expect(step(5)).toHaveAttribute("aria-current", "step");
	await user.click(dialog.getByRole("button", { name: "Close" }));
	await waitFor(() => expect(button("Inspect workflow")).toHaveFocus());
	expect(stage(4)).toHaveAttribute("aria-current", "step");
	expect(button("Undo")).toBeDisabled();
});

it("keeps subscriptions independent and restores the main selection", async () => {
	const { user } = open(definitions[0]);
	await user.click(button("Focus"));
	await user.click(stage(3));
	await user.click(button("While running"));
	expect(screen.queryByLabelText("Workflow stages")).toBeNull();
	await user.click(button("Review Batch"));
	expect(stage(2)).toHaveAccessibleName(/Request Native Review/);
	await user.click(stage(2));
	expect(field("action")).toBeDisabled();
	await user.click(button("Main flow"));
	expect(stage(3)).toHaveAttribute("aria-current", "step");
	expect(host.POST).not.toHaveBeenCalled();
});

it("stores only the preferred arrangement for the same host and project", async () => {
	const { user } = open(panel);
	await user.click(button("Focus"));
	await user.click(stage(2));
	await user.click(button("Security"));
	await user.click(button("YAML"));
	for (const [hostId, projectId] of [["two", "p"], ["one", "q"], ["one", "p"]]) {
		cleanup();
		open(panel, hostId, projectId);
		const same = hostId === "one" && projectId === "p";
		expect(button(same ? "Focus" : "Canvas")).toHaveAttribute("aria-pressed", "true");
		if (same) expect(stage(1)).toHaveAttribute("aria-current", "step");
		expect(button("Undo")).toBeDisabled();
	}
});

it("shows partial steps, an invalid join and record rules without invoking another editor", async () => {
	const doc = JSON.parse(panel.document!);
	doc.steps[0].join = "any";
	doc.steps.push({});
	const { user } = open({ ...panel, document: JSON.stringify(doc), source: formatSource(doc) });
	await user.click(button("Focus"));
	await user.click(stage(2));
	expect(screen.getByText("Check join · any")).toBeVisible();
	expect(screen.queryByText(/Wait for all/)).toBeNull();
	await user.click(button("Join all branches"));
	expect(screen.getByText(/Wait for all 4/)).toBeVisible();
	await user.click(stage(5));
	expect(inspector()).toHaveTextContent("Open YAML");
	await user.click(button("Workflow settings"));
	await user.click(screen.getByText("Validation rules"));
	expect(field("Bind ReviewResult rule 1")).toHaveValue("$value.approved");
	await user.selectOptions(field("Bind ReviewResult rule 2"), "#boolean");
	await user.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toMatchObject({
		validate: { ReviewResult: { eq: ["$value.approved", true] } },
	});
});
