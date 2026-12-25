import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowLibrary } from "../../thin-client/renderer/WorkflowLibrary";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import type { Template, TemplateRequest, TemplateResponse } from "../lib/agent-templates";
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
	const panel = fixtureDefinition("testdata/panel");
	api.GET.mockImplementation(() => ({ data: { templates: templates.filter(t => t.published), management: true,
		contracts: [], examples: [], definitions: [panel], replacement: "{}" } }));
	let race = false;
	api.POST.mockImplementation((_path, { body }: { body: TemplateRequest }) => {
		requests.push(body);
		const { operation, ref, source, revision } = body;
		const template = templates.find(t => t.ref === ref);
		const ok = (data: TemplateResponse) => ({ data });
		if (operation === "list") return ok({ templates: [...templates] });
		if (operation === "validate" || operation === "get") return ok({ template });
		if (operation === "uses") return ok({ template, uncertain: ["team.invalid@1"] });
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
	return { user, requests, race: () => { race = true; } };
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
