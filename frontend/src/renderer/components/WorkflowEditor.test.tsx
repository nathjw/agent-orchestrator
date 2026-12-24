import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => {
	cleanup();
	host.POST.mockReset();
});

async function openDraft() {
	const definitions = ["team.a@1", "team.b@1"].map((ref) => {
		const source = JSON.stringify({ apiVersion: "ao/v1", id: ref, inputs: { prompt: "Text", files: "Artifact[]" }, outputs: {}, steps: [] });
		return { ref, source, document: source, revision: 1, published: false };
	});
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: definitions[0] }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions, contracts: [], examples: [], presets: [], replacement: "{}" }}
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
		await user.click(save);
		await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(i + 1));
		expect(host.POST.mock.calls[i][1].body.definition).toMatchObject({ ref, revision: i === 0 ? 1 : 0 });
	}
});

it("continues editing the reference returned by a direct YAML save without preview", async () => {
	const source = "apiVersion: ao/v1\nid: team.new@1\nsteps: []\n";
	const saved = { ref: "team.new@1", revision: 1, source, published: false };
	host.POST.mockResolvedValue({ data: { definition: saved } });
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	const save = screen.getByRole("button", { name: "Save draft" });
	await user.click(save);
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "draft", definition: { source } });
	await user.click(save);
	expect(host.POST.mock.calls[1][1].body.definition).toMatchObject(saved);
});

it("builds a local reader in rows and sends the selected contract in the workflow source", async () => {
	const user = await openDraft();
	await user.click(screen.getByText("Custom fresh roles"));
	fireEvent.change(screen.getByLabelText("Role name"), { target: { value: "architect" } });
	await user.click(screen.getByRole("button", { name: "Add fresh role" }));
	fireEvent.change(screen.getByLabelText("instructions"), { target: { value: "Assess the architecture." } });
	fireEvent.change(screen.getByLabelText("returns"), { target: { value: "Assessment" } });
	await user.selectOptions(screen.getByLabelText("Add step"), "Agent");
	fireEvent.change(screen.getByLabelText("agent"), { target: { value: "architect" } });
	host.POST.mockRejectedValue(new Error("$.roles.architect.returns: unknown type Assessment"));
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	await screen.findByText("$.roles.architect.returns: unknown type Assessment");
	const body = host.POST.mock.calls[0][1].body;
	const doc = JSON.parse(body.definition.source);
	expect(doc.roles.architect).toMatchObject({
		instructions: "Assess the architecture.",
		inputs: { prompt: "Text", files: "Artifact[]" },
		returns: "Assessment",
	});
	expect(doc.steps[0]).toMatchObject({
		agent: "architect",
		session: "fresh",
		with: { prompt: "$in.prompt", files: "$in.files" },
		returns: "Assessment",
	});
	expect(screen.getByRole("button", { name: "Publish" })).toHaveProperty("disabled", true);
});

it("keeps invalid YAML after a parse error and returns to rows to fix an invalid gate binding", async () => {
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: "steps: [" } });
	host.POST.mockRejectedValueOnce(new Error("bad syntax"));
	await user.click(screen.getByRole("button", { name: "Rows" }));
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
	await user.click(screen.getByRole("button", { name: "Rows" }));
	expect(host.POST.mock.calls[1][1].body.operation).toBe("parse");
	await screen.findByText(/Bind candidate to Artifact/);
	expect(screen.getByLabelText("Bind candidate").querySelector('option[value="$in.prompt"]')).toBeNull();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(source);
});

it("switches typed call versions without losing a valid mapping, then previews the row document", async () => {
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
	const d = { ref: doc.id, revision: 1, published: false, source: JSON.stringify(doc) };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: d }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions: [d, ...defs], contracts: [], examples: [], presets: [], replacement: "{}" }}
			/>
		</QueryClientProvider>,
	);
	fireEvent.change(screen.getByLabelText("call"), { target: { value: defs[1].ref } });
	expect(screen.getByLabelText("Bind files").querySelector('option[value="$analysis"]')).toBeTruthy();
	expect(screen.getByLabelText("Bind candidate").querySelector('option[value="$design.plan"]')).toBeTruthy();
	host.POST.mockRejectedValue(new Error("preview interrupted"));
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	await screen.findByText("preview interrupted");
	const next = JSON.parse(host.POST.mock.calls[0][1].body.definition.source);
	expect(next.steps[1]).toEqual({ ...doc.steps[1], call: "team.plan@2" });
	expect(next.steps[2]).toEqual(doc.steps[2]);
});

it("copies Implementation and replaces only its review handler with the selected panel version", async () => {
	const user = userEvent.setup();
	const other = { event: "ao.taskCompleted", steps: [] };
	const original = {
		id: "ao.implementation@1",
		inputs: { prompt: "Text" },
		watch: [other, { event: "ao.reviewBatch", steps: [{ action: "ao.nativeReview" }] }],
	};
	const roster = ["general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer", "performance"];
	const panel = {
		id: "team.panel@2", outputs: { report: "PanelReport" },
		roles: { performance: { inputs: { pr: "Comparison" } } },
		steps: [{ parallel: roster.map((agent) => ({ agent })) }],
	};
	const definitions = [original, panel].map((doc) => ({
		ref: doc.id,
		revision: 1,
		published: true,
		source: JSON.stringify(doc),
	}));
	const steps = [
		{ id: "pr", action: "ao.reserveReview", with: { target: "$event" } },
		{ id: "panel", call: "team.review-panel@1", with: { pr: "$pr" } },
		{ action: "ao.submitReview", with: { pr: "$pr", report: "$panel.report" } },
	];
	const replacement = JSON.stringify({ event: "ao.reviewTarget", steps });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				document={{ definition: definitions[0] }}
				hostId="h"
				projectId="p"
				catalogue={{ definitions, contracts: [], examples: [], presets: [], replacement }}
			/>
		</QueryClientProvider>,
	);
	await user.click(screen.getByRole("button", { name: "Make a copy" }));
	await user.click(screen.getByText("While running"));
	await user.selectOptions(screen.getByLabelText("Review workflow"), panel.id);
	await user.click(screen.getByRole("button", { name: "Replace native review with panel" }));
	await user.click(screen.getByRole("button", { name: "YAML" }));
	const source = (screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value;
	expect(JSON.parse(source)).toEqual({
		id: "team.implementation@1",
		inputs: { prompt: "Text", plan: "Artifact" },
		watch: [other, { event: "ao.reviewTarget", steps: [steps[0], { ...steps[1], call: panel.id, roster }, steps[2]] }],
	});
	expect(host.POST).not.toHaveBeenCalled();
	host.POST.mockResolvedValueOnce({ data: {
		definition: { ref: "team.implementation@1", source, document: source, revision: 0 },
		actions: ["ao.submitReview"], panelRoles: roster, maxTurns: 1, width: 5,
	} });
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	expect(host.POST.mock.calls[0][1].body.operation).toBe("validate");
	expect(host.POST.mock.calls[0][1].body).not.toHaveProperty("review");
	expect(await screen.findByText(/Required reviewers in order/)).toHaveTextContent(roster.join(" → "));
});

it("binds a differently named record to an ordinary reviewer input by shape", () => {
	const doc = {
		id: "team.check@1",
		types: { Comparison: { head: "Text", base: "Text", repository: "Text", url: "Text" } },
		inputs: { pr: "Comparison" },
		steps: [{ id: "general", agent: "general-reviewer", session: "fresh", with: { pr: "$in.pr" }, returns: "ReviewResult" }],
	};
	const d = { ref: doc.id, revision: 1, published: false, source: JSON.stringify(doc) };
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor document={{ definition: d }} hostId="h" projectId="p" catalogue={{
				definitions: [d],
				contracts: [{ name: "general-reviewer", kind: "agent", inputs: { pr: "PullRequest" }, result: "ReviewResult" }],
				records: { PullRequest: { url: "Text", repository: "Text", head: "Text", base: "Text" } },
				examples: [], presets: [], replacement: "{}",
			}} />
		</QueryClientProvider>,
	);
	expect(screen.getByLabelText("Bind pr").querySelector('option[value="$in.pr"]')).toBeTruthy();
});

it.each(["preset", "inline"])("saves the chosen model and its effort for the %s role", async (kind) => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	client.setQueryData(["agent-models", "h", "codex"], {
		models: [
			{ id: "previous", label: "Previous", efforts: ["low"], defaultEffort: "low" },
			{ id: "replacement", label: "Replacement", efforts: ["high"], defaultEffort: "high" },
		],
	});
	const preset = { harness: "codex", model: "previous", effort: "low", instructions: "Write" };
	const ref = "team.models@1";
	const source = JSON.stringify({
		apiVersion: "ao/v1", id: ref, steps: [{ agent: "writer", session: "fresh" }],
		roles: kind === "inline" ? { writer: { ...preset, inputs: {}, returns: "Artifact" } } : {},
	});
	const definitions = [{ ref, source, document: source, revision: 1, published: false }];
	const presets = kind === "preset" ? [{ ...preset, role: "writer" }] : [];
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={client}>
			<WorkflowEditor document={{ definition: definitions[0] }} hostId="h" projectId="p"
				catalogue={{ definitions, contracts: [], examples: [], presets, replacement: "{}" }} />
		</QueryClientProvider>,
	);
	await user.click(screen.getByText(kind === "preset" ? "Task agent presets" : "Custom fresh roles"));
	if (kind === "preset") await user.click(screen.getByText("writer · previous"));
	await user.click(screen.getByRole("button", { name: "Model" }));
	await user.click(await screen.findByText("Replacement"));
	host.POST.mockRejectedValue(new Error("Conflict"));
	await user.click(screen.getByRole("button", { name: "Save draft" }));
	const saved = host.POST.mock.calls[0][1].body.definition;
	const role = kind === "preset" ? saved.presets[0] : JSON.parse(saved.source).roles.writer;
	expect(role).toMatchObject({ model: "replacement", effort: "high" });
});

it.each(["changed", "removed"])("shows saved published settings when a preset has %s", (state) => {
	const preset = { role: "writer", harness: "codex", model: "review-model", effort: "high", instructions: "Write" };
	const definition = {
		ref: "team.writing@1", source: '{"steps":[{"agent":"writer"}]}', revision: 1, published: true, presets: [preset],
	};
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor document={{ definition }} hostId="h" projectId="p" catalogue={{
				definitions: [definition], contracts: [], examples: [], replacement: "{}",
				presets: state === "removed" ? [] : [{ ...preset, harness: "other", model: "default", effort: "low" }],
			}} />
		</QueryClientProvider>,
	);
	fireEvent.click(screen.getByText("Task agent presets"));
	fireEvent.click(screen.getByText("writer · review-model"));
	expect(screen.getByText("Harness · codex")).toBeVisible();
	expect(screen.getByText("Model · review-model")).toBeVisible();
	expect(screen.getByText("Effort · high")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Model" })).toBeNull();
	expect(host.POST).not.toHaveBeenCalled();
});
