import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowLibrary } from "./WorkflowLibrary";
import { WorkflowComparison } from "../../renderer/components/WorkflowComparison";
import { fixtureDefinition, fixtureTemplates } from "../../renderer/lib/workflow-fixtures.test-support";
import { record, workflowGraph } from "../../renderer/lib/workflow-graph";
import { indexWorkflows, inspect, propose, routes } from "../../renderer/lib/workflow-detail";
import type { Catalogue, Definition } from "../../renderer/lib/workflow-definitions";
import { projection, type Fields } from "../../renderer/lib/workflow-session";

const api = vi.hoisted(() => ({ GET: vi.fn(), POST: vi.fn(), created: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForSessionHost: (host: string) => {
	expect(host).toBe("box");
	return api;
} }));
vi.mock("../../renderer/components/NewChatPage", () => ({
	NewChatPage: ({ workflow, projectId, hostId }: { workflow: { ref: string; type: string }; projectId: string; hostId: string }) =>
		<p>{[hostId, projectId, workflow.type, workflow.ref].join(" / ")}</p>,
}));
vi.mock("../../renderer/components/WorkflowRun", () => ({
	WorkflowRun: ({ id, hostId, runId }: { id: string; hostId: string; runId: string }) => <p>{[hostId, id, runId].join(" / ")}</p>,
}));
afterEach(() => { cleanup(); vi.resetAllMocks(); });

function definition(ref: string, doc: Fields): Definition {
	const source = JSON.stringify({ ...doc, id: ref });
	return { ref, published: true, document: source, source, revision: 1 };
}
const agent = (id: string, alias = "impact") => ({ id, agent: alias, session: "fresh", prompt: "Keep " + id, returns: "Artifact", with: { brief: "$in.prompt" } });
const pin = { template: "team.impact@2" };
const source: { agents: Fields; steps: Fields[] } = {
	agents: { impact: pin, second: pin, detached: { instructions: "Independent" } },
	steps: [{ id: "analysis", parallel: [agent("check-impact"), agent("check-tests","second")], join: "all" },
		{ id: "design", call: "team.prepare@1" }, { id: "design-again", call: "team.prepare@1" },
		agent("check-again"), agent("check-local","detached"), { end: {} }],
};
const design = { ...definition("team.design-first@12", source), taskType: "implementation" };
const original = { ...definition("team.design-first@9", { ...source, steps: [agent("old")] }), taskType: "planning" };
const child = definition("team.prepare@1", { agents: { impact: pin, unused: pin }, steps: [{ repeat: 2, steps: [agent("write")] }],
	watch: [{ id: "alert", event: "ao.event", steps: [{ id: "sub", call: "team.missing@1" }] }] });
const archived = { ...definition("team.old@1", { steps: [{ call: design.ref }] }), family: { name: "Earlier", archived: true, description: "", generation: 1 } };
const templates = [2,3,4].map(v => {
	const ref = "team.impact@" + v;
	return { ...fixtureTemplates[0], ref, included: false, name: "Impact analyst", source: JSON.stringify({
		id: ref, instructions: v === 2 ? "Check risk" : "Include migration risks", harness: "codex", model: "default", effort: "high",
		inputs: v === 4 ? { brief: "Text", design: "Artifact" } : { brief: "Text" }, returns: "Artifact",
	}) };
});
function setup(current = design) {
	const definitions = [current, original, child, definition("team.prepare@2", { steps: [{ end: {} }] }), archived,
		{ ...fixtureDefinition("testdata/design"), ref: "invalid@1", document: undefined, source: "steps: [" }];
	const data: Catalogue = { definitions, examples: [], contracts: [], replacement: "{}", management: true, templates,
		calls: Object.fromEntries(definitions.filter(d => d.published).map(d => [d.ref, {}])) };
	api.GET.mockImplementation(async path => ({ data: path.endsWith("/task-types") ?
		{ types: [{ type: "implementation" }, { type: "planning" }] } : { ...data, definitions: [...definitions] } }));
	api.POST.mockImplementation(async (path, { params, body }) => {
		expect(params.path.projectId).toBe("project");
		if (path.endsWith("/activity")) return { data: { items: body.runs && body.allVersions ?
			[{ id: "task", run: "historical", title: "Earlier launch", kind: "Run", root: original.ref }] : [] } };
		if (path.endsWith("/templates")) return { data: { templates, template: templates.find(t => t.ref === body.ref),
			uses: definitions.filter(d => d.source.includes(body.ref)).map(d => ({
				workflow: d.ref, template: body.ref, agent: "impact-2", step: "check-impact", published: d.published,
			})) } };
		const doc = load(body.definition.source) as Fields;
		const d = { ...body.definition, document: JSON.stringify(doc), revision: 1 };
		if (body.operation === "draft") definitions.push(d);
		const missing = [...workflowGraph(doc)!.nodes.values()].some(({ value }) =>
			record(record(doc.agents)[String(value.agent)]).template === "team.impact@4" && !record(value.with).design);
		return { data: { definition: { ...d, taskType: "implementation" }, issues: missing ? ["Missing design file"] : [] } };
	});
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	render(<QueryClientProvider client={cache}>
		<WorkflowLibrary hostId="box" host={{ hostId: "box", revision: 1, label: "Box", status: "connected", url: "" }} loaded
			workspaces={[{ hostId: "box", id: "project", name: "Shop", sessions: [], path: "/" }]}
			onRetry={vi.fn()} failed={false} onClose={vi.fn()} onOpenSession={api.created} />
	</QueryClientProvider>);
	return { user: userEvent.setup(), definitions, data };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const card = () => screen.findByRole("button", { name: /Design first.*Published/ });

it("retains the exact tab, version, originating control and library search across nested destinations", async () => {
	const { user } = setup();
	await user.type(await screen.findByLabelText("Search workflows"), "design");
	await user.click(await card());
	await user.click(button("Versions"));
	expect(screen.getByLabelText("Compare from")).toHaveValue(original.ref);
	await user.click(button("Connections"));
	expect(screen.getAllByText(/Unavailable · team.missing/)).toHaveLength(2);
	expect(screen.getByText(/Direct · Published · Archived/)).toBeVisible();
	const link = screen.getAllByRole("button", { name: "Prepare v1" })[1];
	await user.click(link);
	expect(screen.getByRole("combobox", { name: "Workflow version" })).toHaveValue(child.ref);
	expect(screen.queryByRole("button", { name: "Start task" })).toBeNull();
	await user.click(button("Back"));
	await waitFor(() => expect(link).toHaveFocus());
	expect(button("Connections")).toHaveAttribute("aria-pressed", "true");
	const analyst = screen.getAllByRole("button", { name: "Impact analyst · v2" })[0];
	await user.click(analyst);
	await screen.findByText("Used by · team.impact@2");
	await user.click(button("Back to workflow"));
	await waitFor(() => expect(analyst).toHaveFocus());
	await user.selectOptions(screen.getByRole("combobox", { name: "Workflow version" }), original.ref);
	await user.click(await screen.findByRole("button", { name: "Start task" }));
	await screen.findByText("box / project / planning / team.design-first@9");
	await user.click(button("Back to workflow"));
	expect(api.created).not.toHaveBeenCalled();
	await user.click(button("Recent runs"));
	await screen.findByText(/No recorded runs/);
	await user.click(button("All versions"));
	await user.click(await screen.findByRole("button", { name: "View run" }));
	await screen.findByText("box / task / historical");
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	expect(screen.getByLabelText("Search workflows")).toHaveValue("design");
});

it("splits only the selected assignment, validates v4, undoes and saves v3, then returns through Used by", async () => {
	const { user, definitions } = setup();
	await user.click(await card());
	await user.click(button("Connections"));
	await user.click(screen.getAllByRole("button", { name: "Compare v3" })[0]);
	await screen.findByText(/Include migration risks/);
	await user.selectOptions(screen.getByLabelText("Update"), "$.steps.0.parallel.0");
	await user.selectOptions(screen.getByLabelText("Proposed version"), "team.impact@4");
	await screen.findByText("Missing design file");
	expect(button("Open draft for repair")).toBeVisible();
	await user.selectOptions(screen.getByLabelText("Proposed version"), "team.impact@3");
	await user.click(await screen.findByRole("button", { name: "Create updated draft" }));
	await screen.findByLabelText("Revision");
	await user.click(button("YAML"));
	const yaml = () => (screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value;
	const changed = yaml();
	expect(load(changed)).toEqual({ ...source, id:"team.design-first@13", agents:{...source.agents, "impact-2":{template:"team.impact@3"}},
		steps: [{ ...source.steps[0], parallel:[agent("check-impact","impact-2"), agent("check-tests","second")] }, ...source.steps.slice(1)] });
	await user.click(button("Undo"));
	expect(load(yaml())).toEqual({ ...source, id:"team.design-first@13" });
	await user.click(button("Redo"));
	expect(yaml()).toBe(changed);
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(definitions[0]).toEqual(design);
	expect(definitions.at(-1)?.source).toBe(changed);
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	await user.click(button("Agent templates"));
	await user.click(await screen.findByText("All versions (3)"));
	await user.click(button(/Impact analyst · team.impact@3/));
	await user.click(await screen.findByRole("button", { name: /team.design-first@13 draft/ }));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.design-first@13");
});

it("keeps both paths to a shared dependency but only changes one call", () => {
	const { data } = setup();
	const index = indexWorkflows(data);
	const parents = routes(index, child.ref, true);
	expect(parents.routes.filter(p => p.length === 1)).toHaveLength(2);
	expect(parents.routes.filter(p => p.length === 2)).toHaveLength(2);
	const owner = inspect(design)!;
	const draft = propose(owner, [], { kind: "call", node: owner.calls[1] }, "team.prepare@2")!;
	expect(projection(draft.definition.document)?.steps).toEqual(source.steps.map((s,i) => i===2 ? { ...s, call: "team.prepare@2" } : s));
});

it("compares stable identities, instructions, validators and unknown fields without confusing equal labels", () => {
	const steps = [agent("first"),agent("second"),{id:"a",human:"Approve?"},{id:"b",human:"Approve?"}];
	const before = { id:"a@9", steps, agents:{impact:pin}, validate:{Report:{eq:["a","b"]}}, extra:{future:true} };
	const after = { id:"a@12",steps:[agent("inserted"),steps[1],{...steps[0],prompt:"Changed"},steps[3]],agents:{impact:{instructions:"Check risk"}},
		validate:{Report:{eq:["a","c"]}}, extra:{future:false} };
	const { container, rerender } = render(<WorkflowComparison before={before} after={after} />);
	for (const text of ["Moved · First","Added · Inserted","Removed · Approve?", "Step prompt","Template link","Reusable instructions","Validators","/extra/future"])
		expect(container.textContent).toContain(text);
	rerender(<WorkflowComparison before={before} after={{...before,validate:after.validate}} />);
	expect(within(container).getByText(/Validators/)).toBeVisible();
	rerender(<WorkflowComparison before={before} after={{...before,id:"a@12"}} />);
	expect(screen.getByText("Workflow content unchanged.")).toBeVisible();
});

it("drops delayed activity for the previous version and paginates the selected one", async () => {
	const { user } = setup();
	await user.click(await card());
	const late = Promise.withResolvers<object>();
	const run = { id: "task", run: "current", title: "Earlier launch", kind: "Run", root: original.ref };
	api.POST.mockImplementationOnce(() => late.promise)
		.mockResolvedValueOnce({ data: { items: [run], next: "41" } })
		.mockResolvedValueOnce({ data: { items: [run, { ...run, run: "older", title: "Another launch" }] } });
	await user.click(button("Recent runs"));
	await waitFor(() => expect(api.POST).toHaveBeenCalledTimes(1));
	await user.selectOptions(screen.getByLabelText("Workflow version"), original.ref);
	await screen.findByText(run.title);
	late.resolve({ data: { items: [{ ...run, title: "Wrong version" }] } });
	await user.click(button("Load more"));
	await screen.findByText("Another launch");
	expect(api.POST.mock.calls.at(-1)?.[1].body).toMatchObject({ ref: original.ref, cursor: "41", allVersions: false });
	expect(screen.getAllByText(run.title)).toHaveLength(1);
	expect(screen.queryByText("Wrong version")).toBeNull();
});

it("checks just the second call and refuses a draft if the library changes during review", async () => {
	const { user, definitions } = setup();
	await user.click(await card());
	await user.click(button("Connections"));
	await user.click(screen.getAllByRole("button", { name: "Compare v2" })[1]);
	const create = await screen.findByRole("button", { name: "Create updated draft" });
	const validation = api.POST.mock.calls.find(([, args]) => args.body.operation === "validate")?.[1].body;
	expect(validation.base).toBe(design.ref);
	expect(load(validation.definition.source)).toMatchObject({
		id: "team.design-first@13", steps: source.steps.map((step, i) => i === 2 ? { ...step, call: "team.prepare@2" } : step),
	});
	definitions.push({ ...definition("team.design-first@13", source), published: false });
	await user.click(create);
	await screen.findByText(/Could not confirm|library changed/);
	expect(screen.queryByLabelText("Revision")).toBeNull();
	expect(api.POST.mock.calls.some(([, args]) => args.body.operation === "draft")).toBe(false);
});

it("distinguishes identical Check steps and restores only the split Else occurrence", async () => {
	const steps = [{ if: "$ctx.assign", then: [agent("check")], else: [agent("check")] }];
	const { user } = setup({ ...design, ...definition(design.ref, { ...source, inputs: { prompt: "Text" }, steps }) });
	await user.click(await card());
	await user.click(button("Connections"));
	await user.click(screen.getAllByRole("button", { name: "Compare v3" })[0]);
	const update = await screen.findByLabelText("Update");
	expect(within(update).getByRole("option", { name: /Only Check.*Then.*Step 1/ })).toBeInTheDocument();
	await user.selectOptions(update, within(update).getByRole("option", { name: /Only Check.*Else.*Step 1/ }));
	await user.selectOptions(screen.getByLabelText("Proposed version"), "team.impact@4");
	await user.click(await screen.findByRole("button", { name: "Open draft for repair" }));
	await screen.findByLabelText("Revision");
	await user.click(button("Fix here"));
	expect(screen.getByLabelText("Agent")).toHaveValue("impact-2");
	expect(screen.getByLabelText("Bind design")).toHaveFocus();
	await user.click(button("Use v2 again"));
	await screen.findByText("Validation passed");
	await user.click(button("YAML"));
	const yaml = () => load((screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value);
	expect(yaml()).toMatchObject({ agents: { impact: pin }, steps });
	await user.click(button("Undo"));
	expect(yaml()).toMatchObject({ agents: { impact: pin, "impact-2": { template: "team.impact@4" } },
		steps: [{ ...steps[0], else: [agent("check", "impact-2")] }] });
});
