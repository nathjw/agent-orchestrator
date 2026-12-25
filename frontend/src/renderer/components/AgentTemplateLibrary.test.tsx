import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowLibrary } from "../../thin-client/renderer/WorkflowLibrary";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import type { Definition } from "../lib/workflow-definitions";
import { updateTemplate, type Template, type TemplateDraft, type TemplateRequest, type TemplateResponse } from "../lib/agent-templates";
import type { Fields } from "../lib/workflow-session";

const api = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => api, clientForHost: () => api }));
afterEach(() => { cleanup(); vi.resetAllMocks(); });

const button = (name: string | RegExp) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
const set = (name: string, value: string) => fireEvent.change(field(name), { target: { value } });

async function setup() {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	client.setQueryData(["agent-readiness", "host"], { agents: [] });
	const templates: Template[] = [...fixtureTemplates];
	const requests: TemplateRequest[] = [];
	let panel = fixtureDefinition("testdata/panel");
	const spec = { ...fixtureDefinition("testdata/specification"), published: true };
	const design = fixtureDefinition("testdata/design");
	api.GET.mockImplementation(() => ({ data: { templates: templates.filter(t => t.published), management: true,
		contracts: [], examples: [], definitions: [panel, spec, design], calls: { [spec.ref]: {} }, replacement: "{}" } }));
	let race = false;
	api.POST.mockImplementation((_path, { body }: { body: TemplateRequest & { definition?: Definition } }) => {
		if (body.definition && body.operation === "draft") {
			panel = { ...body.definition, document: JSON.stringify(load(body.definition.source)), revision: panel.revision + 1 };
			return { data: { definition: panel } };
		}
		requests.push(body);
		const { operation, ref, source, revision } = body;
		const template = templates.find(t => t.ref === ref);
		const ok = (data: TemplateResponse) => ({ data });
		if (operation === "list") return ok({ templates: [...templates] });
		if (operation === "validate" || operation === "get") return ok({ template });
		if (operation === "uses") {
			const uses = ref === "ao.security-reviewer@1" && panel.document?.includes(ref) ?
				[{ workflow: panel.ref, agent: "security", step: "security", published: false, template: ref }] : [];
			return ok({ template, uses, uncertain: panel.revision === 1 ? ["team.invalid@1"] : [] });
		}
		if (template && operation === "archive") {
			for (const [i, t] of templates.entries()) {
				if (t.ref.split("@")[0] === template.ref.split("@")[0])
					templates[i] = { ...t, archived: true, generation: t.generation + 1 };
			}
			return ok({ template: templates.find(t => t.ref === ref) });
		}
		if (template && operation === "discard") {
			if (template.generation !== body.generation || template.revision !== revision) throw new Error("Draft changed");
			templates.splice(templates.indexOf(template), 1);
			return ok({});
		}
		if (!ref || !source) throw new Error("Missing source");
		const doc = load(source) as Fields;
		const published = operation === "publish";
		const result = { ref, name: String(doc.name), source: operation === "draft" ? source : JSON.stringify(doc),
			published, generation: 3, revision: (revision ?? 0) + 1, archived: false };
		if (operation === "preview") return ok({ template: result });
		if (template) templates.splice(templates.indexOf(template), 1);
		templates.push(result);
		if (published && race) {
			race = false;
			return { error: { message: "revision changed or published" } };
		}
		return ok({ template: result });
	});
	const user = userEvent.setup();
	render(<QueryClientProvider client={client}>
		<WorkflowLibrary hostId="host" host={{ hostId: "host", status: "connected", revision: 1, label: "Host", url: "" }}
			loaded failed={false} onRetry={vi.fn()} onClose={vi.fn()}
			workspaces={["one", "two"].map(id => ({ hostId: "host", id, name: id, sessions: [], path: "/" }))} />
	</QueryClientProvider>);
	await user.click(await screen.findByRole("button", { name: "Agent templates" }));
	await screen.findByText("Security reviewer · v1");
	return { user, requests, client, templates, race: () => { race = true; } };
}

it("copies the included reviewer, blocks duplicate inputs, preserves unavailable settings and recovers a concurrent publication", async () => {
	const { user, requests, race } = await setup();
	await user.click(button(/Security reviewer · v1/));
	await screen.findByText(/Usage is incomplete/);
	expect(screen.queryByText("Archive")).toBeNull();
	await user.click(button("Duplicate to project"));
	set("Name", "API security reviewer");
	set("Instructions", "Check access");
	expect(screen.getByText(/deepseek-harness unavailable/)).toBeVisible();
	await user.click(button("Add input"));
	set("Input 2 name", "pr");
	expect(button("Save draft")).toBeDisabled();
	await user.click(button("Review & publish"));
	expect(screen.getByRole("alert")).toHaveTextContent(/input names/);
	set("Input 2 name", "brief");
	await user.click(button("Save draft"));
	await screen.findByText(/Draft saved/);
	await user.click(button("Review & publish"));
	race();
	await user.click(await screen.findByRole("button", { name: "Publish v1" }));
	await user.click(await screen.findByRole("button", { name: "Continue as v2" }));
	expect(field("Instructions")).toHaveValue("Check access");
	await user.click(button("Review & publish"));
	await user.click(await screen.findByRole("button", { name: "Publish v2" }));
	await screen.findByText(/Existing workflows still use v1/);
	const writes = requests.filter(r => r.operation === "publish");
	expect(writes.map(w => [w.ref, w.revision])).toEqual([["team.security-reviewer@1", 1], ["team.security-reviewer@2", 0]]);
	expect(load(writes[1].source!)).toMatchObject({ harness: "deepseek-harness", name: "API security reviewer",
		instructions: "Check access", inputs: { pr: "PullRequest", brief: "Text" }, validate: { ReviewResult: expect.anything() } });
});

it("keeps incomplete YAML separate across projects with matching IDs and ignores late previews", async () => {
	const { user } = await setup();
	await user.click(button("New template"));
	await user.click(button("YAML"));
	set("Template YAML", "unfinished: [");
	const preview = Promise.withResolvers<unknown>();
	api.POST.mockReturnValueOnce(preview.promise);
	await user.click(button("Review & publish"));
	await user.selectOptions(field("Workflow project"), "two");
	await user.click(await screen.findByRole("button", { name: "New template" }));
	await user.click(button("YAML"));
	set("Template YAML", "other: [");
	preview.resolve({ error: { message: "late from one" } });
	await user.selectOptions(field("Workflow project"), "one");
	await waitFor(() => expect(field("Template YAML")).toHaveValue("unfinished: ["));
	expect(screen.queryByText("late from one")).toBeNull();
	await user.selectOptions(field("Workflow project"), "two");
	expect(field("Template YAML")).toHaveValue("other: [");
});

it("leaves the graph untouched after a failed template publication", async () => {
	const { user } = await setup();
	await user.click(button("Workflows"));
	await user.click(button(/Review panel/));
	await user.click(button("Security"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	await user.click(button("Save as template"));
	await user.click(await screen.findByRole("button", { name: "Review & publish" }));
	await screen.findByRole("button", { name: "Publish v1" });
	api.POST.mockResolvedValueOnce({ error: { message: "Host rejected publication" } });
	await user.click(button("Publish v1"));
	await screen.findByText("Host rejected publication");
	await user.click(button("Back to workflow"));
	expect(screen.getByText("Independent agent · security")).toBeVisible();
	await user.click(button("Undo"));
	expect(button("Undo")).toBeDisabled();
	expect(screen.getByText("Security reviewer · v1")).toBeVisible();
});

async function openArchivedDraft() {
	const context = await setup();
	const { user } = context;
	await user.click(button(/Security reviewer · v1/));
	await user.click(await screen.findByRole("button", { name: "Duplicate to project" }));
	await user.click(button("Review & publish"));
	await user.click(await screen.findByRole("button", { name: "Publish v1" }));
	await user.click(await screen.findByRole("button", { name: "Edit as v2" }));
	set("Instructions", "Check access");
	await user.click(button("Save draft"));
	await screen.findByText(/Draft saved/);
	await user.click(button("Back to version"));
	await user.click(await screen.findByRole("button", { name: "Archive" }));
	await user.click(button("Archive template"));
	await screen.findByRole("button", { name: "Restore" });
	await user.click(button("Back to templates"));
	await user.click(button(/Drafts/));
	await user.click(button(/Saved draft · Resume/));
	return context;
}

it("refreshes an archived family restored elsewhere while the draft stays open", async () => {
	const { user, client, templates, requests } = await openArchivedDraft();
	set("Instructions", "Keep this local edit");
	await user.click(button("Review & publish"));
	expect(await screen.findByRole("button", { name: "Publish v2" })).toBeDisabled();
	for (const [i, t] of templates.entries()) {
		if (t.archived) templates[i] = { ...t, archived: false, generation: t.generation + 1 };
	}
	// The same project prefix as the workflowsChanged event.
	await act(() => client.invalidateQueries({ queryKey: ["workflow-catalogue", "host", "two"] }));
	expect(button("Publish v2")).toBeDisabled();
	await act(() => client.invalidateQueries({ queryKey: ["workflow-catalogue", "host", "one"] }));
	await waitFor(() => expect(button("Publish v2")).toBeEnabled());
	await user.click(button("Publish v2"));
	await screen.findByText(/Published v2/);
	const published = requests.filter(r => r.operation === "publish").at(-1)!;
	expect(published).toMatchObject({ ref: "team.security-reviewer@2", revision: 1, generation: 5 });
	expect(load(published.source!)).toMatchObject({ instructions: "Keep this local edit" });
});

it.each(["generation", "revision"] as const)("rechecks the resumed draft before discard after a change of %s", async changed => {
	const { user, requests, client, templates } = await openArchivedDraft();
	await user.click(button("Discard draft"));
	expect(button("Confirm discard")).toBeEnabled();
	const index = templates.findIndex(t => !t.published);
	templates[index] = { ...templates[index], generation: 5, revision: changed === "revision" ? 2 : 1 };
	await act(() => client.invalidateQueries({ queryKey: ["workflow-catalogue", "host", "one"] }));
	await waitFor(() => expect(screen.queryByText("Confirm discard")).toBeNull());
	await user.click(button("Discard draft"));
	if (changed === "revision") {
		expect(screen.getByText(/Host versions will stay unchanged/)).toBeVisible();
		await user.click(button("Confirm discard"));
		await screen.findByRole("button", { name: /Resume draft/ });
		expect(requests.some(r => r.operation === "discard")).toBe(false);
		return;
	}
	await user.click(button("Confirm discard"));
	await screen.findByText("No working drafts.");
	expect(requests.filter(r => r.operation === "discard")).toEqual([
		expect.objectContaining({ ref: "team.security-reviewer@2", revision: 1, generation: 5 }),
	]);
});

function delayNextWrite() {
	const gate = Promise.withResolvers<void>();
	const respond = api.POST.getMockImplementation()!;
	api.POST.mockImplementationOnce(async (...args) => { await gate.promise; return respond(...args); });
	return gate;
}

it.each([false, true])("uses the revision acknowledged after reopening a pending save, newer edits present = %s", async newer => {
	const { user, requests, client } = await setup();
	await user.click(button("New template"));
	set("Instructions", "First draft");
	const gate = delayNextWrite();
	await user.click(button("Save draft"));
	await user.click(button("Workflows"));
	if (newer) client.setQueryData<TemplateDraft[]>(["local-templates", "host", "one"], drafts =>
		drafts?.map(d => updateTemplate(d, { instructions: "Next draft" })));
	await user.click(button("Agent templates"));
	expect(await screen.findByLabelText("Instructions")).toHaveValue(newer ? "Next draft" : "First draft");
	expect(button("Save draft")).toBeDisabled();
	gate.resolve();
	await waitFor(() => expect(client.isMutating()).toBe(0));
	await screen.findByText(newer ? /Local changes/ : /Draft saved/, { selector: "[role=status]" });
	expect(screen.queryByText(/Concurrent changes/)).toBeNull();
	if (!newer) set("Instructions", "Next draft");
	expect(button("Save draft")).toBeEnabled();
	await user.click(button("Save draft"));
	await screen.findByText(/Draft saved/);
	const saves = requests.filter(r => r.operation === "draft");
	expect(saves.map(r => r.revision)).toEqual([0, 1]);
	expect(load(saves[1].source!)).toMatchObject({ instructions: "Next draft" });
});

it.each([false, true])("reconciles publication after leaving the editor, newer edits present = %s", async newer => {
	const { user, client } = await setup();
	await user.click(button(/Security reviewer · v1/));
	await user.click(await screen.findByRole("button", { name: "Duplicate to project" }));
	await user.click(button("Review & publish"));
	await screen.findByRole("button", { name: "Publish v1" });
	const gate = delayNextWrite();
	await user.click(button("Publish v1"));
	await user.click(button("Workflows"));
	const localKey = ["local-templates", "host", "one"];
	if (newer) client.setQueryData<TemplateDraft[]>(localKey, drafts => drafts?.map(d => ({ ...d, source: "new work", doc: undefined })));
	gate.resolve();
	await waitFor(() => expect(client.isMutating()).toBe(0));
	await user.click(button("Agent templates"));
	if (newer) expect(await screen.findByLabelText("Template YAML")).toHaveValue("new work");
	else {
		await screen.findByRole("heading", { name: "Security reviewer · v1" });
		expect(screen.queryByText(/Concurrent changes/)).toBeNull();
		expect(client.getQueryData(localKey)).toEqual([]);
	}
});

it("offers a deliberate link after publication from a mounted workflow", async () => {
	const { user } = await setup();
	await user.click(button("Workflows"));
	await user.click(button(/Review panel/));
	await user.click(button("Security"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	await user.click(button("Save as template"));
	await user.click(await screen.findByRole("button", { name: "Review & publish" }));
	await user.click(await screen.findByRole("button", { name: "Publish v1" }));
	await user.click(await screen.findByRole("button", { name: "Review link to v1" }));
	expect(button("Apply assignment")).toBeVisible();
	expect(screen.getByText("Independent agent · security")).toBeVisible();
});

it("refreshes the open template's direct uses after saving a workflow without the link", async () => {
	const { user } = await setup();
	await user.click(button(/Security reviewer · v1/));
	await user.click(await screen.findByRole("button", { name: /team.review-panel@1 draft/ }));
	await user.click(button("Security"));
	await user.click(button("Make independent"));
	await user.click(button("Use independent copy"));
	await user.click(button("Save draft"));
	await screen.findByText(/Draft saved/);
	await user.click(button("Back to agent templates"));
	expect(await screen.findByText("No direct uses in saved workflows.")).toBeVisible();
	expect(screen.queryByRole("button", { name: /team.review-panel@1 draft/ })).toBeNull();
});

it("opens exact template detail inside Inspect workflow and returns to the selected step", async () => {
	const { user } = await setup();
	await user.click(button("Workflows"));
	await user.click(button(/Design first/));
	await user.click(button("Design"));
	await user.click(button("Inspect workflow"));
	const callee = within(screen.getByRole("dialog"));
	await user.click(callee.getByRole("button", { name: /^Steps.*4 steps/ }));
	await user.click(callee.getByRole("button", { name: "Draft" }));
	const view = callee.getByRole("button", { name: "View template" });
	await user.click(view);
	expect(await callee.findByRole("heading", { name: "Specification writer · v1" })).toBeVisible();
	expect(view).not.toBeVisible();
	await user.click(callee.getByRole("button", { name: "Back to workflow" }));
	await waitFor(() => expect(view).toHaveFocus());
	await user.click(view);
	await user.keyboard("{Escape}");
	expect(view).toBeVisible();
	await user.keyboard("{Escape}");
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("focuses the real template YAML location and retains invalid text", async () => {
	const { user } = await setup();
	await user.click(button("New template"));
	await user.click(button("YAML"));
	const source = "inputs:\n  name: Text\n  name: Artifact";
	set("Template YAML", source);
	api.POST.mockResolvedValueOnce({ error: { code: "WORKFLOW_DIAGNOSTIC", message: "duplicate field",
		details: { document: "", reason: "duplicate", path: "$.inputs.name", line: 3 } } });
	await user.click(button("Review & publish"));
	await user.click(await screen.findByRole("button", { name: "Fix here" }));
	const yaml = field("Template YAML") as HTMLTextAreaElement;
	expect(yaml).toHaveFocus();
	expect(yaml).toHaveValue(source);
	expect(source.slice(yaml.selectionStart, yaml.selectionEnd)).toBe("  name: Artifact");
});
