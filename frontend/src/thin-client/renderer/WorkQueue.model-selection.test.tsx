import { launchClient } from "../../renderer/components/workflow-picker.test-support";
import { pickWorkflow } from "../../renderer/components/workflow-picker.test-support";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { components } from "../../api/schema";
import type { AgentModelCatalog } from "../../renderer/hooks/useAgentModelsQuery";
import { WorkQueue } from "./WorkQueue";
import { useWorkQueueDraftStore } from "./work-queue-drafts";

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }));
vi.mock("../../renderer/hooks/useHostConnection", () => ({ useHostConnection: () => ({ baseUrl: "http://fixture.localhost" }) }));
vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({ useAgentReadinessQuery: () => ({ data: { agents: [] } }) }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForSessionHost: () => ({ ...launchClient(api.get,api.post), PUT: api.put }) }));
vi.mock("../../renderer/hooks/useAgentModelsQuery", () => ({
	agentModelsQueryOptions: (agent: string) => ({
		queryKey: ["fixture-models", agent],
		queryFn: async (): Promise<AgentModelCatalog> => ({
			agentId: agent,
			selectionMode: "catalog",
			customModelEntry: "none",
			allowCustom: false, fetchedAt: "2026-11-26T00:00:00Z", source: "native", stale: false,
			models: [
				{ id: `${agent}/default`, label: "Default model", isDefault: true, efforts: agent === "codex" ? ["low"] : ["low", "high"], defaultEffort: "low" },
				{ id: `${agent}/alternate`, label: "Alternate model", efforts: ["low", "high"], defaultEffort: agent === "opencode-v2" ? "low" : undefined },
				...(agent === "codex" ? [{id:"codex/support",label:"Support model",efforts:["high"]}] : []),
			],
		}),
	}),
	agentModelsQueryKey: (agent: string) => ["fixture-models", agent],
	refreshAgentModels: vi.fn(), revalidateAgentModels: vi.fn(),
}));
vi.mock("../../renderer/hooks/useOfferedModels", () => ({ useOfferedModels: (_agent: string, models: unknown[]) => ({ models: models ?? [] }) }));

vi.mock("../../renderer/components/CreateProjectAgentSheet", () => ({
	RequiredAgentField: ({ label, value, onChange }: { label: string; value: string; onChange: (value: string) => void }) =>
		<select aria-label={label} value={value} onChange={event => onChange(event.target.value)}>
			<option value="codex">Codex</option><option value="opencode-v2">OpenCode</option><option value="claude-code">Claude Code</option><option value="deepseek-harness">DSH</option>
		</select>,
}));
vi.mock("../../renderer/components/settings/ProjectRolePermissions", () => ({
	ProjectRolePermissions: ({label, onChange}: {label:string; onChange:(value:string)=>void}) =>
		<button type="button" onClick={()=>onChange("accept-edits")}>{label}</button>,
}));
vi.mock("../../renderer/components/GeneralAgentPresetsEditor", () => ({ GeneralAgentPresetsEditor: () => null }));

const defaults: components["schemas"]["WorkQueueSettings"] = {
	lead: { agent: "opencode-v2", agentConfig: { model: "opencode-v2/default", effort: "high", permissions: "bypass-permissions" } },
	reviewer: { harness: "opencode-v2", agentConfig: { model: "opencode-v2/default", effort: "high", permissions: "auto" } },
	taskAgents: [], autoReview: true, mode: "chat",
};
beforeEach(() => {
	useWorkQueueDraftStore.setState({ drafts: {} });
	vi.clearAllMocks();
	window.localStorage.clear();
	api.get.mockResolvedValue({ data: {
		queue: { running: false, revision: 1 }, defaults,
		lanes: [{ id: "lane", name: "Main", maxConcurrency: 2 }], items: [], hasMore: false,
	} });
	api.post.mockResolvedValue({ data: {} });
	api.put.mockResolvedValue({ data: {} });
});
afterEach(cleanup);

async function editor() {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	render(<QueryClientProvider client={cache}><WorkQueue hostId="host" projectId="project" /></QueryClientProvider>);
	const user = userEvent.setup();
	await user.click(await screen.findByRole("button", { name: "Work item" }));
	const dialog = within(screen.getByRole("dialog", { name: "New work item" }));
	await user.type(dialog.getByRole("textbox", { name: "Work item title" }), "Fix regression");
	await user.type(dialog.getByRole("textbox", { name: "Work item prompt" }), "Fix the regression");
	await waitFor(() => expect(dialog.getByRole("button", { name: "Lead model" })).toBeEnabled());
	return { user, dialog };
}

it("saves model changes for both roles without losing effort or approvals", async () => {
	const { user, dialog } = await editor();
	for (const role of ["Lead", "Reviewer"]) {
		const picker = dialog.getByRole("button", { name: `${role} model` });
		await user.click(picker);
		await user.click(screen.getByRole("menuitem", { name: "Alternate model" }));
		expect(picker).toHaveTextContent("Alternate model");
	}
	await user.click(dialog.getByRole("button", { name: "Add to queue" }));
	expect(api.post.mock.calls[0][1].body.settings).toMatchObject({
		lead: { agentConfig: { model: "opencode-v2/alternate", effort: "high", permissions: "bypass-permissions" } },
		reviewer: { agentConfig: { model: "opencode-v2/alternate", effort: "high", permissions: "auto" } },
	});
});

it.each(["Lead", "Reviewer"])("can queue after changing the %s harness and uses its concrete model and effort", async role => {
	const { user, dialog } = await editor();
	await user.selectOptions(dialog.getByLabelText(`${role} harness`), "claude-code");
	const picker = dialog.getByRole("button", { name: `${role} model` });
	await waitFor(() => expect(picker).toHaveTextContent("Default model"));
	await user.click(picker);
	await user.click(screen.getByRole("menuitem", { name: "Alternate model" }));
	expect(picker).toHaveTextContent("Alternate model");
	await user.click(picker);
	await user.click(screen.getByRole("menuitem", { name: "Default model" }));
	await waitFor(() => expect(dialog.getByRole("button", { name: "Add to queue" })).toBeEnabled());
	await user.click(dialog.getByRole("button", { name: "Add to queue" }));
	const saved = api.post.mock.calls[0][1].body.settings;
	expect(role === "Lead" ? saved.lead : saved.reviewer).toMatchObject({
		[role === "Lead" ? "agent" : "harness"]: "claude-code",
		agentConfig: { model: "claude-code/default", effort: "low", permissions: role === "Lead" ? "bypass-permissions" : "auto" },
	});
});

// An untouched catalog default must be saved too: model and effort defaults can
// arrive from separate picker effects immediately after the harness changes.
it.each(["Lead", "Reviewer"])("can queue immediately after changing the %s harness", async role => {
	const { user, dialog } = await editor();
	await user.selectOptions(dialog.getByLabelText(`${role} harness`), "claude-code");
	await waitFor(() => expect(dialog.getByRole("button", { name: "Add to queue" })).toBeEnabled());
	await user.click(dialog.getByRole("button", { name: "Add to queue" }));
	const saved = api.post.mock.calls[0][1].body.settings;
	expect(role === "Lead" ? saved.lead : saved.reviewer).toMatchObject({
		agentConfig: { model: "claude-code/default", permissions: role === "Lead" ? "bypass-permissions" : "auto" },
	});
});

it("saves two additional reviewers on the same harness with independent models", async () => {
 const { user, dialog } = await editor();
 await user.click(dialog.getByText("Additional reviewers", {exact:true}));
 for (const number of [1, 2]) {
  await user.click(dialog.getByRole("button", {name: "Add adversarial reviewer"}));
  await user.selectOptions(dialog.getByLabelText(`Additional reviewer ${number} harness`), "opencode-v2");
  const model = dialog.getByRole("button", {name: `Additional reviewer ${number} model`});
  await waitFor(() => expect(model).toHaveTextContent("Default model"));
  if (number === 2) {
   await user.click(model);
   await user.click(screen.getByRole("menuitem", {name: "Alternate model"}));
  }
 }
 await user.click(dialog.getByRole("button", {name: "Add to queue"}));
 expect(api.post.mock.calls[0][1].body.settings.additionalReviewers).toEqual([
  expect.objectContaining({harness: "opencode-v2", agentConfig: expect.objectContaining({model: "opencode-v2/default"})}),
  expect.objectContaining({harness: "opencode-v2", agentConfig: expect.objectContaining({model: "opencode-v2/alternate"})}),
 ]);
});

it("blocks an incomplete additional reviewer and permits removing it", async () => {
 const { user, dialog } = await editor();
 const disclosure=dialog.getByText("Additional reviewers",{exact:true}).closest("summary")!;
 expect(disclosure.parentElement).not.toHaveAttribute("open");
 await user.click(disclosure);
 await user.click(dialog.getByRole("button", {name: "Add adversarial reviewer"}));
 expect(dialog.getByRole("button", {name: "Add to queue"})).toBeDisabled();
 await user.click(disclosure);
 expect(disclosure.parentElement).not.toHaveAttribute("open");
 expect(dialog.getByRole("button", {name: "Add to queue"})).toBeDisabled();
 await user.click(disclosure);
 await user.click(dialog.getByRole("button", {name: "Remove additional reviewer 1"}));
 await waitFor(() => expect(dialog.getByRole("button", {name: "Add to queue"})).toBeEnabled());
 await user.click(dialog.getByRole("button", {name: "Add to queue"}));
 const settings = JSON.parse(JSON.stringify(api.post.mock.calls[0][1].body.settings));
 expect(settings).not.toHaveProperty("additionalReviewers");
});

it("opts one approved queue item into the advertised Implementation revision",async()=>{
 const previous=api.get.getMockImplementation();
 const definition={ref:"ao.implementation@1",taskType:"implementation",published:true,revision:1};
 api.get.mockImplementation(async(path:string,...args:unknown[])=>{
  if(path==="/api/v1/task-types")return {data:{types:[{type:"implementation",workflowRefs:[definition.ref]}]}};
  if(path.endsWith("/workflows"))return {data:{launchInputs:true,launchChecks:true,definitions:[definition]}};
  return previous?.(path,...args);
 });
 api.post.mockResolvedValue({data:{definition,readerKey:"checked",width:1,maxTurns:1}});
 const {user,dialog}=await editor();
 const picker=await dialog.findByRole("button",{name:"Workflow"});
 const merge=dialog.getByRole("checkbox",{name:"Auto merge"});
 const consent=(merge as HTMLInputElement).checked;
 await pickWorkflow(user,picker,definition.ref);
 const add=dialog.getByRole("button",{name:"Add to queue"});
 await waitFor(()=>expect(add).toBeEnabled());
 await user.click(add);
 expect(api.post.mock.calls.at(-1)![1].body.workflowReaderKey).toBe("checked");
 const saved=api.post.mock.calls.at(-1)![1].body.settings;
 expect(saved).toMatchObject({workflowRef:"ao.implementation@1",autoMerge:consent});
 expect(saved.workflowSnapshot).toBeUndefined();
});

it.each(["implementation","planning","pr_review"] as const)("creates a %s queue draft with eligible settings",async type=>{
 const catalogue = type === "pr_review" ? ["implementation","planning","pr_review"] : ["implementation","planning"];
 const previous=api.get.getMockImplementation();
 api.get.mockImplementation(async(path:string,...args:unknown[])=>{
  if(path==="/api/v1/task-types")return {data:{types:catalogue.map(type=>({type,eligibility:{requestedPrReview:type==="pr_review",autoMerge:type==="implementation"}}))}};
  return previous?.(path,...args);
 });
 const {user,dialog}=await editor();
 await waitFor(()=>expect(dialog.getByRole("option",{name:"Planning"})).toBeEnabled());
 if(type!=="pr_review")expect(dialog.getByRole("option",{name:"PR Review"})).toBeDisabled();
 await user.selectOptions(dialog.getByRole("combobox",{name:"Task type"}),type);
 if(type==="planning") {
  await user.selectOptions(dialog.getByRole("combobox",{name:"Expected output"}),"work_proposals");
  expect(dialog.queryByRole("checkbox",{name:"Automatic review"})).not.toBeInTheDocument();
 }
 if(type==="pr_review") {
  expect(dialog.getByRole("button",{name:"Add to queue"})).toBeDisabled();
  await user.type(dialog.getByRole("textbox",{name:"Target PR"}),"https://github.com/o/r/pull/7");
  expect(dialog.getByRole("checkbox",{name:"Auto-archive on merge"})).toBeChecked();
 }
 if(type!=="implementation")expect(dialog.queryByRole("checkbox",{name:"Auto merge"})).not.toBeInTheDocument();
 await user.click(dialog.getByRole("checkbox",{name:"Draft"}));
 await waitFor(()=>expect(dialog.getByRole("button",{name:"Save draft"})).toBeEnabled());
 await user.click(dialog.getByRole("button",{name:"Save draft"}));
 const saved=api.post.mock.calls[0][1].body;
 expect(saved.draft).toBe(true);
 expect(saved.settings.taskType??"implementation").toBe(type);
 if(type!=="implementation")expect(saved.settings).toMatchObject({autoMerge:false,autoReview:false});
 if(type==="pr_review")expect(saved.settings.review).toMatchObject({pr:"https://github.com/o/r/pull/7",autoArchiveOnMerge:true,publish:true});
});


it("saves an unset primary DeepSeek reviewer permission without granting Auto", async () => {
 api.get.mockResolvedValue({data:{queue:{running:false,revision:1},defaults:{...defaults,reviewer:{harness:"opencode-v2",agentConfig:{model:"opencode-v2/default"}}},lanes:[{id:"lane",name:"Main",maxConcurrency:2}],items:[],hasMore:false}});
 const {user,dialog}=await editor();
 await user.selectOptions(dialog.getByLabelText("Reviewer harness"),"deepseek-harness");
 await waitFor(()=>expect(dialog.getByRole("button",{name:"Reviewer model"})).toHaveTextContent("Default model"));
 await waitFor(()=>expect(dialog.getByRole("button",{name:"Add to queue"})).toBeEnabled());
 await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(api.post.mock.calls[0][1].body.settings.reviewer).toMatchObject({harness:"deepseek-harness",agentConfig:{model:"deepseek-harness/default"}});
 expect(api.post.mock.calls[0][1].body.settings.reviewer.agentConfig.permissions).toBeUndefined();
});

it("applies and undoes the panel in Review & merge, then saves a draft without consent", async () => {
	const previous = api.get.getMockImplementation();
	const ref = "team.design-first@2";
	api.get.mockImplementation(async (path: string, ...args: unknown[]) => {
		if (path === "/api/v1/task-types") return { data: { types: [{ type: "implementation", workflowRefs: [ref] }] } };
		if (path.endsWith("/workflows"))
			return { data: { launchChecks:true, launchInputs:true, definitions: [{ ref, published: true, source: "{}", taskType: "implementation" }] } };
		return previous?.(path, ...args);
	});
	const reviewer = { harness: "claude-code", agentConfig: { model: "claude-code/default", effort: "high" } };
	const reviewers = [reviewer, reviewer, reviewer, reviewer, reviewer];
	api.post.mockImplementation(async (path, { body }) => {
		if (!path.endsWith("/workflows")) return { data: {} };
		const matches = body.review.reviewers.length === 5;
		return {
			data: {
				definition: body.definition, readerKey: "checked",
				maxTurns: 3,
				width: 5,
				workflowPublisher: { id: 9, login: "owner" },
				panel: {
					active: true,
					matches,
					source: "Work item",
					key: "checked",
					reviewers,
					rows: reviewers.map((r, i) => ({
						role: "role-" + i,
						action: matches ? "Keep" : i ? "Add" : "Change",
						required: { harness: r.harness, ...r.agentConfig },
					})),
				},
			},
		};
	});
	const { user, dialog } = await editor();
	await user.click(dialog.getByRole("checkbox", { name: "Draft" }));
	const picker = dialog.getByRole("button", { name: "Workflow" });
	await pickWorkflow(user, picker, ref);
	const apply = async () => {
		await user.click(await dialog.findByRole("button", { name: "Use these reviewers" }));
		await waitFor(() => expect(dialog.getByLabelText("Reviewer harness")).toHaveValue("claude-code"));
		expect(dialog.getByText("Additional reviewers")).toHaveTextContent("4");
	};
	await apply();
	await user.click(await dialog.findByRole("button", { name: "Undo" }));
	expect(dialog.getByLabelText("Reviewer harness")).toHaveValue(defaults.reviewer.harness);
	await apply();
	await user.click(dialog.getByText("Additional reviewers", { exact: true }));
	await user.click(dialog.getByRole("button", { name: "Remove additional reviewer 1" }));
	expect(dialog.queryByRole("button", { name: "Undo" })).toBeNull();
	await pickWorkflow(user, picker, "ao.implementation@1");
	expect(dialog.getByText("Additional reviewers")).toHaveTextContent("Optional");
	expect(dialog.getByLabelText("Reviewer harness")).toHaveValue(defaults.reviewer.harness);
	await pickWorkflow(user, picker, ref);
	await apply();
	expect(dialog.queryByText(/Use @owner/)).toBeNull();
	expect(dialog.getByRole("textbox", { name: "Work item prompt" })).toHaveValue("Fix the regression");
	const save = dialog.getByRole("button", { name: "Save draft" });
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(save);
	const body = api.post.mock.calls.at(-1)![1].body;
	expect(body.draft).toBe(true);
	expect(body).not.toHaveProperty("workflowReaderKey");
	expect(body.settings).toMatchObject({
		reviewer,
		additionalReviewers: reviewers.slice(1),
		lead: defaults.lead,
		workflowPanelKey: "checked",
	});
	expect(body.settings.workflowPublisher).toBeUndefined();
	expect(body.settings.workflowSnapshot).toBeUndefined();
});

const panelRef = "team.design-first@2";
const publisher = { id: 9, login: "owner" };
type QueueSettings = components["schemas"]["WorkQueueSettings"];

function savedPanelFixture(inherited: QueueSettings["reviewer"] = { harness: "opencode-v2", agentConfig: {} }) {
	const previous = api.get.getMockImplementation();
	const preview = (reviewers: QueueSettings["reviewer"][]) => ({
		data: {
			definition: { ref:panelRef, published:true, taskType:"implementation" }, readerKey:"checked",
			maxTurns: 4,
			width: 2,
			workflowPublisher: publisher,
			panel: {
				active: true,
				matches: reviewers.length === 2,
				source: "Work item",
				key: "account-A",
				reviewers: [inherited, inherited],
				rows: [0, 1].map((i) => ({
					role: "role-" + i,
					action: reviewers.length === 2 ? "Keep" : i ? "Add" : "Change",
					current: reviewers[i] && {
						harness: reviewers[i].harness,
						model:
							reviewers[i].agentConfig?.model ||
							(i === 1 && reviewers[i].harness === "codex" ? "codex/support" : reviewers[i].harness + "/alternate"),
						effort: reviewers[i].agentConfig?.effort || "high",
					},
					required: {
						harness: inherited.harness,
						model:
							(reviewers.length === 2 && reviewers[i]?.agentConfig?.model) ||
							(i === 1 && inherited.harness === "codex" ? "codex/support" : inherited.harness + "/alternate"),
						effort: reviewers[i]?.agentConfig?.effort || "high",
					},
				})),
			},
		},
	});
	let saved: unknown;
	api.get.mockImplementation(async (path: string, ...args: unknown[]) => {
		if (path.endsWith("/task-types"))
			return { data: { types: [{ type: "implementation", workflowRefs: [panelRef] }] } };
		if (path.endsWith("/workflows"))
			return { data: { launchChecks:true, launchInputs:true, definitions: [{ ref: panelRef, published: true, source: "{}", taskType: "implementation" }] } };
		if (path.endsWith("/items/{itemId}")) return { data: { item: saved } };
		return previous?.(path, ...args);
	});
	api.post.mockImplementation(async (path, { body }) =>
		path.endsWith("/workflows") ? preview(body.review.reviewers) : { data: {} },
	);
	return async (settings: QueueSettings, draft: boolean) => {
		saved = {
			id: "saved",
			title: "Fix regression",
			state: "pending",
			laneId: "lane",
			revision: 3,
			prompt: "Existing brief",
			draft,
			settings: { ...settings, workflowSnapshot: "saved", workflowPanelKey: undefined },
		};
		const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		render(
			<QueryClientProvider client={cache}>
				<WorkQueue hostId="host" projectId="project" initialItemId="saved" />
			</QueryClientProvider>,
		);
		const dialog = within(await screen.findByRole("dialog", { name: "Work item" }));
		await dialog.findByText(/Already matches/);
		await waitFor(() => expect(dialog.getByRole("button", { name: "Reviewer model" })).toBeEnabled());
		return dialog;
	};
}

it("preserves the project model inherited by both reviewers when a saved panel draft reopens for approval", async () => {
	const reopen = savedPanelFixture();
	const { user, dialog } = await editor();
	await user.click(dialog.getByRole("checkbox", { name: "Draft" }));
	await pickWorkflow(user, dialog.getByRole("button", { name: "Workflow" }), panelRef);
	await user.click(await dialog.findByText("Use these reviewers"));
	const save = dialog.getByText("Save draft");
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(save);
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	const submitted = api.post.mock.calls.find(([path]) => path.endsWith("/work-queue/items"))![1].body;
	expect(submitted.settings.reviewer.agentConfig.model).toBeUndefined();
	expect(submitted.settings.workflowPublisher).toBeUndefined();
	cleanup();
	const form = await reopen(submitted.settings, true);
	await user.click(form.getByText("Compare settings"));
	expect(within(form.getByRole("region", { name: "Review panel" })).getAllByText(/alternate/i)).toHaveLength(4);
	await user.click(form.getByRole("checkbox", { name: "Draft" }));
	await user.click(await form.findByText(/Use @owner/));
	await user.click(form.getByText("Save changes"));
	const approved = api.put.mock.calls[0][1].body;
	expect(approved.draft).toBe(false);
	expect(approved.settings.workflowPublisher).toEqual(publisher);
	expect(approved.settings.reviewer).toEqual(submitted.settings.reviewer);
	expect(approved.settings.additionalReviewers).toEqual(submitted.settings.additionalReviewers);
});

it("sends the fresh panel key on brief-only pending edits and retains the edit on account drift", async () => {
	const reopen = savedPanelFixture();
	const form = await reopen(
		{ ...defaults, workflowRef: panelRef, workflowPublisher: publisher, additionalReviewers: [defaults.reviewer] },
		false,
	);
	const user = userEvent.setup();
	const brief = form.getByRole("textbox", { name: "Work item prompt" });
	await user.type(brief, " updated");
	api.put.mockImplementationOnce(async (_path, { body }) =>
		body.settings.workflowPanelKey === "account-A" ? { error: { message: "Review panel changed" } } : { data: {} },
	);
	await user.click(form.getByText("Save changes"));
	expect(api.put.mock.calls[0][1].body).toMatchObject({
		revision: 3,
		settings: { workflowPanelKey: "account-A", workflowPublisher: publisher },
	});
	expect(await form.findByText("Review panel changed")).toBeVisible();
	expect(brief).toHaveValue("Existing brief updated");
});

it("drops an inherited supporting reviewer on Default after a primary approval edit", async () => {
	savedPanelFixture();
	const { user, dialog } = await editor();
	const picker = dialog.getByRole("button", { name: "Workflow" });
	await pickWorkflow(user, picker, panelRef);
	await user.click(await dialog.findByText("Use these reviewers"));
	await dialog.findByText("Undo");
	await user.click(dialog.getByRole("button", { name: "Reviewer approval" }));
	await dialog.findByText(/Already matches/);
	await pickWorkflow(user, picker, "ao.implementation@1");
	expect(dialog.getByText("Additional reviewers")).toHaveTextContent("Optional");
	await user.click(dialog.getByText("Add to queue"));
	const settings = api.post.mock.calls.find(([path]) => path.endsWith("/work-queue/items"))![1].body.settings;
	expect(settings.reviewer.agentConfig.permissions).toBe("accept-edits");
	expect(settings.additionalReviewers).toBeUndefined();
	expect(settings.workflowPanelKey).toBeUndefined();
});

it("validates high effort on both inherited host models while the catalogue default only supports low", async () => {
	const reviewer: QueueSettings["reviewer"] = { harness: "codex", agentConfig: { effort: "high" } };
	const reopen = savedPanelFixture(reviewer);
	const form = await reopen({ ...defaults, workflowRef: panelRef, reviewer, additionalReviewers: [reviewer] }, true);
	const user = userEvent.setup();
	expect(form.getByRole("button", { name: "Reviewer model" })).toHaveTextContent("Alternate model");
	expect(form.getByRole("button", { name: "Additional reviewer 1 model" })).toHaveTextContent("Support model");
	expect(form.queryByText(/tuning is no longer supported/)).toBeNull();
	const save = form.getByRole("button", { name: "Save changes" });
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(save);
	const settings = api.put.mock.calls[0][1].body.settings;
	expect(settings.reviewer).toEqual(reviewer);
	expect(settings.additionalReviewers).toEqual([reviewer]);
});

async function reopenExplicitReviewer() {
	const model = "opencode-v2/alternate";
	const reviewer = { harness: "opencode-v2", agentConfig: { model } };
	const supporting = { harness: "opencode-v2", agentConfig: {} };
	const reopen = savedPanelFixture();
	const form = await reopen({ ...defaults, workflowRef: panelRef, reviewer, additionalReviewers: [supporting] }, true);
	const user = userEvent.setup();
	const save = async () => {
		const button = form.getByRole("button", { name: "Save changes" });
		await waitFor(() => expect(button).toBeEnabled());
		await user.click(button);
		const settings = api.put.mock.calls[0][1].body.settings;
		expect(settings.additionalReviewers).toEqual([supporting]);
		expect(api.post.mock.calls.at(-1)?.[1].body.review.reviewers).toEqual([settings.reviewer, supporting]);
		return settings.reviewer.agentConfig;
	};
	return { user, form, save, model };
}

it("keeps one explicit click on the catalogue default model through panel refresh and save", async () => {
	const { user, form, save } = await reopenExplicitReviewer();
	const picker = form.getByRole("button", { name: "Reviewer model" });
	expect(picker).toHaveTextContent("Alternate model");
	await user.click(picker);
	await user.click(screen.getByRole("menuitem", { name: "Default model" }));
	await form.findByText(/Already matches/);
	expect(picker).toHaveTextContent("Default model");
	const saved = await save();
	expect(saved.model).toBe("opencode-v2/default");
	expect(saved.effort).toBeUndefined();
});

it.each(["Low", "High"])("shows inherited effort for an explicit model and saves an explicit click on %s", async (level) => {
	const { user, form, save, model } = await reopenExplicitReviewer();
	const picker = form.getByRole("button", { name: "Reviewer Effort" });
	expect(picker).toHaveTextContent("High");
	await user.click(picker);
	await user.click(screen.getByRole("menuitemradio", { name: level }));
	await form.findByText(/Already matches/);
	expect(picker).toHaveTextContent(level);
	expect(await save()).toEqual({ model, effort: level.toLowerCase() });
});
