import { duplicateWorkflow, pickWorkflow } from "./workflow-picker.test-support";
import { load } from "js-yaml";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => {
	cleanup();
	localStorage.clear();
	host.POST.mockReset();
});

async function openDraft(revision = 1) {
	const definitions = ["team.a@1", "team.b@1"].map((ref) => {
		const source = JSON.stringify({ apiVersion: "ao/v1", id: ref, inputs: { prompt: "Text", files: "Artifact[]" }, outputs: {}, steps: [] });
		return { ref, source, document: source, revision, published: false,
			family: { name: ref, description: "", generation: 7, archived: false } };
	});
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: definitions[0] }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions, management: true, contracts: [], examples: [], replacement: "{}" }}
			/>
		</QueryClientProvider>,
	);
	return user;
}

it("uses a draft revision only for its own reference, even when another draft has the same counter", async () => {
	host.POST.mockRejectedValue(new Error("Conflict"));
	const user = await openDraft();
	const save = screen.getByRole("button", { name: "Save draft" });
	for (const [i, ref] of ["team.a@1", "team.b@1", "team.new@1"].entries()) {
		fireEvent.change(screen.getByLabelText("Revision"), { target: { value: ref } });
		if (i === 1) {
			expect(save).toBeDisabled();
			expect(screen.getByText(/team.b@1 changed on the host/)).toBeVisible();
			continue;
		}
		await user.click(save);
		await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(i === 0 ? 1 : 2));
		expect(host.POST.mock.calls.at(-1)![1].body.definition).toMatchObject({ ref, revision: i === 0 ? 1 : 0 });
	}
});

it("continues editing the reference returned by a direct YAML save without preview", async () => {
	const source = "apiVersion: ao/v1\nid: team.new@1\nsteps: []\n";
	const saved = { ref: "team.new@1", revision: 1, source, published: false };
	host.POST.mockResolvedValueOnce(reply(saved.ref, 0)).mockResolvedValue({ data: { definition: saved } });
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	const save = screen.getByRole("button", { name: "Save draft" });
	await user.click(save);
	await screen.findByText(/Review the imported ID/);
	expect(host.POST).toHaveBeenCalledTimes(1);
	await user.click(save);
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[1][1].body).toMatchObject({ operation: "draft", definition: { source, revision: 0 },
		moveFrom: { ref: "team.a@1", revision: 1, generation: 7 } });
	await user.click(save);
	expect(host.POST.mock.calls[2][1].body.definition).toMatchObject(saved);
});

it("detaches a stale move source when recovering under a suggested project ID with details", async () => {
	const user = await openDraft();
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.new@1" } });
	await user.click(screen.getByText(/Name and description/));
	fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Independent" } });
	fireEvent.change(screen.getByLabelText("Description"), { target: { value: "My changes" } });
	host.POST.mockRejectedValueOnce(new Error("workflow changed, was published or no longer exists"))
		.mockResolvedValueOnce(reply("team.independent@1"));
	const save = screen.getByRole("button", { name: "Save draft" });
	await user.click(save);
	await user.click(await screen.findByRole("button", { name: "Use team.independent@1" }));
	await user.click(save);
	await screen.findByText("Draft saved");
	const retry = host.POST.mock.calls[1][1].body;
	expect(retry.moveFrom).toBeUndefined();
	expect(retry.definition).toMatchObject({ ref: "team.independent@1", revision: 0,
		initialDetails: { name: "Independent", description: "My changes" } });
	expect(host.POST.mock.calls[0][1].body.moveFrom).toEqual({ ref: "team.a@1", revision: 1, generation: 7 });
});

it("keeps invalid YAML after a parse error and returns to Focus to inspect an invalid gate binding", async () => {
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: "steps: [" } });
	host.POST.mockRejectedValueOnce(new Error("bad syntax"));
	await user.click(screen.getByRole("button", { name: "Focus" }));
	await screen.findByText("bad syntax");
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("steps: [");
	const source = "id: team.a@1\nsteps: []";
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	const doc = {
		id: "team.a@1",
		inputs: { prompt: "Text", files: "Artifact[]" },
		steps: [
			{ id: "analysis", join: "all", parallel: [{ id: "check", returns: "Artifact" }] },
			{ id: "ask", human: "Ready?", with: { candidate: "$in.prompt" }, choices: ["approve", "reject"] },
		],
	};
	host.POST.mockResolvedValueOnce({
		data: {
			definition: { ref: doc.id, source, document: JSON.stringify(doc), revision: 1, published: false },
		},
	});
	await user.click(screen.getByRole("button", { name: "Focus" }));
	expect(host.POST.mock.calls[1][1].body.operation).toBe("parse");
	await user.click(await screen.findByRole("button", { name: /Stage 3 of 3 · Ready/ }));
	expect(screen.getByLabelText("Bind candidate")).toHaveAttribute("aria-invalid", "true");
	await user.click(screen.getByRole("button", { name: "YAML" }));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(source);
});

it("switches typed call versions without losing a valid mapping, then previews the updated workflow", async () => {
	const user = userEvent.setup();
	const defs = [1, 2].map((n) => {
		const ref = "team.plan@" + n;
		return {
			ref,
			revision: n,
			published: true,
			source: JSON.stringify({
				id: ref,
				inputs: { files: "Artifact[]", brief: "Text" },
				outputs: { plan: "Artifact" },
			}),
		};
	});
	const doc = {
		id: "team.design@1",
		inputs: { prompt: "Text" },
		steps: [
			{
				id: "analysis",
				join: "all",
				parallel: [
					{ id: "impact", returns: "Artifact" },
					{ id: "tests", returns: "Artifact" },
				],
			},
			{ id: "design", call: defs[0].ref, with: { files: "$analysis", brief: "$in.prompt" } },
			{ id: "check", human: "Review?", with: { candidate: "$design.plan" }, choices: ["approve", "reject"] },
		],
	};
	const d = { ref: doc.id, revision: 1, published: false, source: JSON.stringify(doc), document: JSON.stringify(doc) };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: d }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions: [d, ...defs], contracts: [], examples: [], replacement: "{}" }}
			/>
		</QueryClientProvider>,
	);
	await user.click(action("Focus"));
	await user.click(screen.getByRole("button", { name: /Stage 3 of 4 · Design/ }));
	await pickWorkflow(user, screen.getByLabelText("Workflow version"), defs[1].ref);
	await user.click(action("Replace with team.plan@2"));
	expect(screen.getByLabelText("Bind files").querySelector('option[value="$analysis"]')).toBeTruthy();
	await user.click(screen.getByRole("button", { name: /Stage 4 of 4 · Review/ }));
	expect(screen.getByLabelText("Bind candidate").querySelector('option[value="$design.plan"]')).toBeTruthy();
	host.POST.mockRejectedValue(new Error("preview interrupted"));
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	await screen.findByText("preview interrupted");
	const next = load(host.POST.mock.calls[0][1].body.definition.source) as typeof doc;
	expect(next.steps[1]).toEqual({ ...doc.steps[1], call: "team.plan@2" });
	expect(next.steps[2]).toEqual(doc.steps[2]);
});

it("copies Implementation and replaces only its review handler with the selected panel version", async () => {
	const user = userEvent.setup();
	const other = { event: "ao.taskCompleted", steps: [] };
	const original = {
		id: "ao.implementation@1",
		inputs: { prompt: "Text" },
		watch: [other, { event: "ao.reviewBatch", steps: [{ action: "ao.requestNativeReview" }] }],
	};
	const roster = ["general", "intent", "compliance", "security", "performance"];
	const panel = {
		id: "team.panel@2", outputs: { report: "PanelReport" },
		agents: { ...JSON.parse(fixtureDefinition("testdata/panel").document!).agents, performance: { inputs: { pr: "PullRequest" } } },
		steps: [{ parallel: roster.map((agent) => ({ agent })) }],
	};
	const definitions = [original, panel].map((doc) => ({
		ref: doc.id,
		revision: 1,
		published: true,
		source: JSON.stringify(doc), document: JSON.stringify(doc),
	}));
	const steps = [
		{ id: "pr", action: "ao.reserveReview", with: { target: "$event" } },
		{ id: "panel", call: "team.review-panel@1", with: { pr: "$pr" } },
		{ action: "ao.submitReview", with: { pr: "$pr", report: "$panel.report" } },
	];
	const replacement = JSON.stringify({ event: "ao.reviewTarget", steps });
	host.POST.mockImplementationOnce(async (_, { body }) => {
		const doc = JSON.parse(body.definition.source);
		doc.watch[1] = { event: "ao.reviewTarget", steps: [steps[0], { ...steps[1], call: panel.id, roster }, steps[2]] };
		return { data: { definition: { ...body.definition, taskType: "implementation", document: JSON.stringify(doc) }, panelWorkflow: panel.id, panelRoles: roster } };
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: definitions[0] }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions, templates: fixtureTemplates, calls: { [panel.id]: { reviewers: roster } }, contracts: [], examples: [], replacement }}
			/>
		</QueryClientProvider>,
	);
	await duplicateWorkflow(user);
	await user.click(screen.getByText("While running"));
	await pickWorkflow(user, screen.getByLabelText("Review workflow"), panel.id);
	await user.click(screen.getByRole("button", { name: "Use this panel" }));
	await user.click(screen.getByRole("button", { name: "YAML" }));
	const source = (screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value;
	expect(load(source)).toEqual({
		id: "team.implementation@1",
		inputs: { prompt: "Text" },
		watch: [other, { event: "ao.reviewTarget", steps: [steps[0], { ...steps[1], call: panel.id, roster }, steps[2]] }],
	});
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "replaceReview", base: panel.id });
	host.POST.mockClear();
	host.POST.mockResolvedValueOnce({ data: {
		definition: { ref: "team.implementation@1", source, document: JSON.stringify(load(source)), revision: 0 },
		actions: ["ao.submitReview"], panelRoles: roster, maxTurns: 1, width: 5,
	} });
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	expect(host.POST.mock.calls[0][1].body.operation).toBe("validate");
	expect(host.POST.mock.calls[0][1].body).not.toHaveProperty("review");
	expect(await screen.findByText(/Reviewers in order/)).toHaveTextContent(roster.join(" → "));
});

it("binds a differently named record to an ordinary reviewer input by shape", () => {
	const doc = {
		id: "team.check@1",
		agents: { general: { template: "ao.general-reviewer@1" } },
		types: { Comparison: { head: "Text", base: "Text", repository: "Text", url: "Text" } },
		inputs: { pr: "Comparison" },
		steps: [{ id: "general", agent: "general", session: "fresh", with: { pr: "$in.pr" }, returns: "ReviewResult" }],
	};
	const d = { ref: doc.id, revision: 1, published: false, source: JSON.stringify(doc), document: JSON.stringify(doc) };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor document={{ definition: d }} hostId="h" projectId="p" catalogue={{
				definitions: [d],
				contracts: [], templates: fixtureTemplates,
				records: { PullRequest: { url: "Text", repository: "Text", head: "Text", base: "Text" } },
				examples: [], replacement: "{}",
			}} />
		</QueryClientProvider>,
	);
	fireEvent.click(action("General"));
	expect(screen.getByLabelText("Bind pr").querySelector('option[value="$in.pr"]')).toBeTruthy();
});

it("saves the chosen model and its effort for an independent agent", async () => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	client.setQueryData(["agent-models", "h", "codex"], {
		models: [
			{ id: "previous", label: "Previous", efforts: ["low"], defaultEffort: "low" },
			{ id: "replacement", label: "Replacement", efforts: ["high"], defaultEffort: "high" },
		],
	});
	const settings = { harness: "codex", model: "previous", effort: "low", instructions: "Write" };
	const ref = "team.models@1";
	const source = JSON.stringify({
		apiVersion: "ao/v1", id: ref, steps: [{ agent: "writer", session: "fresh" }],
		agents: { writer: { ...settings, inputs: {}, returns: "Artifact" } },
	});
	const definitions = [{ ref, source, document: source, revision: 1, published: false }];
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={client}>
			<WorkflowEditor document={{ definition: definitions[0] }} hostId="h" projectId="p"
				catalogue={{ definitions, contracts: [], examples: [], replacement: "{}" }} />
		</QueryClientProvider>,
	);
	await user.click(screen.getByText("Workflow agents"));
	await user.click(screen.getByText("writer · Independent agent · File"));
	await user.click(screen.getByRole("button", { name: "Model" }));
	await user.click(await screen.findByText("Replacement"));
	await user.click(action("Undo"));
	expect(action("Model")).toHaveTextContent("Previous");
	expect(action("Undo")).toBeDisabled();
	expect(screen.getByText("Draft saved")).toBeVisible();
	await user.click(action("Redo"));
	expect(action("Model")).toHaveTextContent("Replacement");
	expect(action("Redo")).toBeDisabled();
	host.POST.mockRejectedValue(new Error("Conflict"));
	await user.click(screen.getByRole("button", { name: "Save draft" }));
	const saved = host.POST.mock.calls[0][1].body.definition;
	const role = (load(saved.source) as typeof saved).agents.writer;
	expect(role).toMatchObject({ model: "replacement", effort: "high" });
});

it("shows a missing pinned template without selecting another version", () => {
	const source = JSON.stringify({ agents: { writer: { template: "team.writer@1" } }, steps: [{ agent: "writer" }] });
	const definition = { ref: "team.writing@1", source, document: source, revision: 1, published: true };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition }}
				hostId="h"
				projectId="p"
				catalogue={{
					definitions: [definition],
					contracts: [],
					examples: [],
					replacement: "{}",
					templates: [{ ref: "team.writer@2", revision: 1, generation: 1, published: true, archived: false }],
				}}
			/>
		</QueryClientProvider>,
	);
	fireEvent.click(screen.getByText("Workflow agents"));
	fireEvent.click(screen.getByText("writer · Writer · v1"));
	expect(screen.getByText(/Template unavailable/)).toHaveTextContent("team.writer@1");
	expect(host.POST).not.toHaveBeenCalled();
});

const action = (name: string) => screen.getByRole("button", { name });
const raw = () => screen.getByLabelText("Workflow YAML");
const typeSource = (value: string) => fireEvent.change(raw(), { target: { value } });
function reply(id: string, revision = 1) {
	const document = JSON.stringify({ id, steps: [] });
	return { data: { definition: { ref: id, revision, source: document, document, published: false }, width: 0, maxTurns: 0 } };
}

it("accepts only the latest overlapping parse and ignores a validation that finishes after typing", async () => {
	const user = await openDraft();
	const first = Promise.withResolvers<unknown>();
	const validation = Promise.withResolvers<unknown>();
	host.POST.mockReturnValueOnce(first.promise).mockResolvedValueOnce(reply("team.latest@1", 0))
		.mockReturnValueOnce(validation.promise);
	await user.click(action("YAML"));
	typeSource("id: team.slow@1");
	await user.click(action("Canvas"));
	const source = "# incomplete\nid: team.latest@1\nsteps: []";
	typeSource(source);
	await user.click(action("Canvas"));
	await act(async () => first.resolve(reply("team.slow@1")));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.latest@1");
	await user.click(action("YAML"));
	expect(raw()).toHaveValue(source);
	await user.click(action("Validate and preview"));
	typeSource("id: [");
	await act(async () => validation.resolve(reply("team.latest@1", 0)));
	expect(raw()).toHaveValue("id: [");
	expect(action("Publish")).toBeDisabled();
	await user.click(action("Restore last parse"));
	expect(raw()).toHaveValue(source);
	await user.click(action("Undo"));
	expect(raw()).toHaveValue("id: [");
});

it("retains exact YAML through validation and requires a new preview after edits, even after undo", async () => {
	const user = await openDraft();
	const source = "# local notes\nid: team.a@1\nsteps: []";
	host.POST.mockResolvedValue(reply("team.a@1"));
	await user.click(action("YAML"));
	typeSource(source);
	await user.click(action("Validate and preview"));
	await screen.findByText("Validation passed");
	expect(raw()).toHaveValue(source);
	expect(action("Publish")).toBeEnabled();
	typeSource(source + "\n# changed");
	expect(action("Publish")).toBeDisabled();
	await user.click(action("Undo"));
	expect(raw()).toHaveValue(source);
	expect(action("Publish")).toBeDisabled();
	expect(host.POST).toHaveBeenCalledTimes(1);
	await user.click(action("Validate and preview"));
	await user.click(action("Publish"));
	expect(host.POST).toHaveBeenCalledTimes(2);
	const published = reply("team.a@1", 2);
	published.data.definition.published = true;
	host.POST.mockResolvedValueOnce(published);
	await user.click(action("Publish version"));
	await screen.findByRole("button", { name: "Duplicate as new" });
	expect(host.POST.mock.calls[2][1].body).toMatchObject({ operation: "publish", definition: { source, revision: 1 } });
	expect(host.POST.mock.calls.every(([, request]) => !("review" in request.body))).toBe(true);
	expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
});

it("acknowledges an older save without losing new text and retries a disconnected save with its new revision", async () => {
	const user = await openDraft();
	const save = Promise.withResolvers<unknown>();
	host.POST.mockResolvedValueOnce(reply("team.a@1")).mockReturnValueOnce(save.promise).mockRejectedValueOnce(new Error("Host disconnected"));
	await user.click(action("YAML"));
	typeSource("id: team.a@1\nsteps: []");
	await user.click(action("Save draft"));
	typeSource("steps: [");
	const saved = reply("team.a@1", 2);
	saved.data.definition.source = "id: team.a@1\nsteps: []";
	await act(async () => save.resolve(saved));
	expect(raw()).toHaveValue("steps: [");
	await screen.findByText("Unsaved");
	await user.click(action("Save draft"));
	await screen.findByText("Host disconnected");
	expect(raw()).toHaveValue("steps: [");
	expect(host.POST.mock.calls[2][1].body.definition).toMatchObject({ revision: 2, source: "steps: [" });
	host.POST.mockResolvedValueOnce({ response: { status: 409 } }).mockResolvedValueOnce({ data: { definition: { ref: "team.a@1", source: "steps: [", revision: 3, published: false } } });
	await user.click(action("Save draft"));
	await screen.findByText("Draft saved");
	await user.click(action("Restore last parse"));
	expect(raw()).toHaveValue("id: team.a@1\nsteps: []");
});

it("keeps the selected nested decision open across typing, YAML, undo and redo", async () => {
	const user = await openDraft();
	await user.click(action("Focus"));
	await user.click(action("Add first step"));
	await user.click(await screen.findByRole("menuitem", { name: "Condition" }));
	await user.click(screen.getByRole("button", { name: /Then.*Continue/ }));
	await user.click(action("Add first step"));
	await user.click(await screen.findByRole("menuitem", { name: "Human decision" }));
	const field = screen.getByLabelText("human");
	await user.clear(field);
	await user.type(field, "New decision?");
	expect(field).toHaveFocus();
	expect(field).toBeVisible();
	expect(fireEvent.keyDown(field, { ctrlKey: true, key: "z" })).toBe(true);
	await user.click(action("YAML"));
	await user.click(action("Focus"));
	expect(screen.getByLabelText("human")).toBeVisible();
	await user.click(action("Undo"));
	expect(screen.getByLabelText("human")).toHaveValue("Approve this version?");
	await user.click(action("Redo"));
	expect(screen.getByLabelText("human")).toHaveValue("New decision?");
});

it("keeps a direct YAML rename's acknowledged revision while typing during save", async () => {
	const user = await openDraft(4);
	const pending = Promise.withResolvers<unknown>();
	const saved = reply("team.new@1");
	const source = "id: team.new@1\nsteps: []\n";
	saved.data.definition.source = source;
	host.POST.mockResolvedValueOnce(reply("team.new@1", 0)).mockReturnValueOnce(pending.promise).mockResolvedValue(reply("team.new@1", 2));
	await user.click(action("YAML"));
	typeSource(source);
	await user.click(action("Save draft"));
	await screen.findByText(/Review the imported ID/);
	await user.click(action("Save draft"));
	const latest = source + "# still editing";
	typeSource(latest);
	await act(async () => pending.resolve(saved));
	await screen.findByText("Unsaved");
	expect(raw()).toHaveValue(latest);
	expect(screen.getByLabelText("Revision")).toHaveValue("team.new@1");
	await user.click(action("Undo"));
	expect(raw()).toHaveValue(source);
	expect(screen.getByLabelText("Revision")).toHaveValue("team.new@1");
	expect(screen.getByText("Draft saved")).toBeVisible();
	await user.click(action("Redo"));
	await user.click(action("Save draft"));
	expect(host.POST.mock.calls[3][1].body.definition).toMatchObject({ ref: "team.new@1", revision: 1, source: latest });
});

it("recovers the original draft revision when parsing a rename back without saving", async () => {
	const user = await openDraft(4);
	for (const id of ["team.b@1", "team.a@1"]) {
		host.POST.mockResolvedValueOnce(reply(id, 0));
		await user.click(action("YAML"));
		typeSource("id: " + id + "\nsteps: []");
		await user.click(action("Canvas"));
		await waitFor(() => expect(screen.getByLabelText("Revision")).toHaveValue(id));
	}
	expect(host.POST.mock.calls[1][1].body.definition).toMatchObject({ ref: "team.b@1", revision: 0 });
	host.POST.mockResolvedValueOnce(reply("team.a@1", 5));
	await user.click(action("Save draft"));
	expect(host.POST.mock.calls[2][1].body.definition).toMatchObject({ ref: "team.a@1", revision: 4 });
});

it.each([
	{ id: "team.a@1", revision: 4 },
	{ id: "team.c@1", revision: 0 },
	{ id: "team.new@1", revision: 0 },
])("resolves a direct YAML save to $id after an unsaved visual rename", async ({ id, revision }) => {
	const user = await openDraft(4);
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.new@1" } });
	await user.click(action("YAML"));
	const source = "# preserve this comment\nid: " + id + "\nsteps: []";
	typeSource(source);
	const result = reply(id, revision + 1);
	result.data.definition.source = source;
	host.POST.mockResolvedValueOnce(reply(id, 0)).mockResolvedValueOnce(result);
	await user.click(action("Save draft"));
	if (id !== "team.new@1") {
		await screen.findByText(/Review the imported ID/);
		await user.click(action("Save draft"));
	}
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls.map(([, { body }]) => body)).toMatchObject([
		{ operation: "parse", definition: { ref: "team.new@1", revision: 0, source } },
		{ operation: "draft", definition: { ref: id, revision, source } },
	]);
	expect(raw()).toHaveValue(source);
});

it("can still save broken YAML under the unsaved visual ID without borrowing the original revision", async () => {
	const user = await openDraft(4);
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.new@1" } });
	await user.click(action("YAML"));
	const source = "id: team.a@1\nsteps: [";
	typeSource(source);
	host.POST.mockImplementation(async (_, { body }) => body.operation === "parse"
		? { error: { message: "bad syntax" }, response: { status: 409 } }
		: { data: { definition: { ...body.definition, revision: 1 } } });
	await user.click(action("Save draft"));
	await screen.findByText("Draft saved");
	expect(raw()).toHaveValue(source);
	expect(host.POST.mock.calls.at(-1)?.[1].body).toMatchObject({
		operation: "draft", definition: { ref: "team.new@1", revision: 0, source },
	});
});

it("does not write when the host disconnects while resolving a direct save", async () => {
	const user = await openDraft(4);
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.new@1" } });
	await user.click(action("YAML"));
	const source = "id: team.a@1\nsteps: []";
	typeSource(source);
	host.POST.mockRejectedValueOnce(new Error("Host disconnected"));
	await user.click(action("Save draft"));
	await screen.findByText("Host disconnected");
	expect(raw()).toHaveValue(source);
	expect(host.POST).toHaveBeenCalledTimes(1);
	expect(host.POST.mock.calls[0][1].body.operation).toBe("parse");
});

it.each(["disconnect", "diagnostic"])("reports a failed save after more typing without applying an old field error · %s", async cause => {
	const user = await openDraft();
	const save = Promise.withResolvers<unknown>();
	host.POST.mockReturnValueOnce(save.promise);
	await user.click(action("YAML"));
	await user.click(action("Save draft"));
	await waitFor(() => expect(host.POST).toHaveBeenCalledOnce());
	const current = "id: team.a@1\nsteps: []\n# keep writing";
	typeSource(current);
	await act(async () => {
		if (cause === "disconnect") save.reject(new Error("Host disconnected"));
		else save.resolve({ error: { code: "WORKFLOW_DIAGNOSTIC", message: "Obsolete field problem", details: {
			document: "team.a@1", path: "$.inputs.prompt", line: 2, reason: "unknown_type",
		} } });
	});
	expect(await screen.findByRole("alert")).toHaveTextContent("Couldn’t save the draft");
	expect(screen.queryByText("Obsolete field problem")).toBeNull();
	expect(screen.queryByText("Go to line 2")).toBeNull();
	expect(raw()).toHaveValue(current);
	expect(action("Save draft")).toBeEnabled();
});

it("does not write a raw draft after leaving the project during parse", async () => {
	const user = await openDraft();
	const pending = Promise.withResolvers<unknown>();
	host.POST.mockReturnValueOnce(pending.promise);
	await user.click(action("YAML"));
	typeSource("id: team.a@1\nsteps: []\n# local");
	await user.click(action("Save draft"));
	await waitFor(() => expect(host.POST).toHaveBeenCalledOnce());
	cleanup();
	await act(async () => pending.resolve(reply("team.a@1")));
	expect(host.POST).toHaveBeenCalledOnce();
});
