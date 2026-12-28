import { pickWorkflow } from "./workflow-picker.test-support";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { useState } from "react";
import { TaskWorkflowFields } from "./TaskWorkflowFields";
import { workflowFields, type WorkflowDraft } from "../hooks/useTaskTypes";
const api=vi.hoisted(()=>({get:vi.fn(),post:vi.fn()}));
vi.mock("../lib/host-clients",()=>({clientForSessionHost:(host:string)=>({GET:()=>api.get(host),POST:api.post})}));
afterEach(()=>{cleanup();vi.clearAllMocks();});
it("scopes workflow capabilities to the selected host and retains unsupported selection visibly",async()=>{
 api.get.mockImplementation(async(host:string)=>host==="new"?{data:{types:[{type:"implementation",eligibility:{}},{type:"planning",eligibility:{}},{type:"pr_review",eligibility:{}}]}}:{error:{message:"not found"}});
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 function Form({host}:{host:string}){const [value,onChange]=useState<WorkflowDraft>({});return <QueryClientProvider client={cache}><TaskWorkflowFields value={value} onChange={onChange} hostId={host}/></QueryClientProvider>;}
 const view=render(<Form host="new"/>);
 await waitFor(()=>expect(screen.getByRole("option",{name:"Planning"})).toBeEnabled());
 await userEvent.setup().selectOptions(screen.getByRole("combobox",{name:"Task type"}),"planning");
 view.rerender(<Form host="old"/>);
 await screen.findByRole("alert");
 expect(screen.getByRole("combobox",{name:"Task type"})).toHaveValue("planning");
 expect(screen.getByRole("option",{name:"PR Review"})).toBeDisabled();
 expect(api.get).toHaveBeenCalledWith("old");
});
it("drops irrelevant workflow fields from every request",()=>{
 const stale:WorkflowDraft={taskType:"planning",requestedOutput:"plan",review:{pr:"7",publish:true}};
 expect(workflowFields(stale)).toEqual({taskType:"planning",requestedOutput:"plan"});
 expect(workflowFields({...stale,taskType:"implementation"})).toEqual({});
 expect(workflowFields({...stale,taskType:"pr_review"})).toEqual({taskType:"pr_review",review:stale.review});
});

it("keeps compact workflow menus accessible and retains review options", async () => {
 const user = userEvent.setup();
 api.get.mockResolvedValue({data:{types:[{type:"implementation"},{type:"planning"},{type:"pr_review"}]}});
 const cache = new QueryClient({defaultOptions:{queries:{retry:false}}});
 function Form({disabled = false}:{disabled?:boolean}) {
  const [value,onChange] = useState<WorkflowDraft>({});
  return <QueryClientProvider client={cache}><TaskWorkflowFields compact disabled={disabled} value={value} onChange={onChange} hostId="new"/></QueryClientProvider>;
 }
 const view = render(<Form/>);
 await user.click(screen.getByRole("button",{name:"Task type"}));
 await user.click(await screen.findByRole("menuitem",{name:"Planning"}));
 await user.click(screen.getByRole("button",{name:"Expected output"}));
 await user.click(screen.getByRole("menuitem",{name:/^Plan$/}));
 expect(screen.getByRole("button",{name:"Expected output"})).toHaveTextContent("Plan");
 await user.click(screen.getByRole("button",{name:"Task type"}));
 await user.click(screen.getByRole("menuitem",{name:"PR Review"}));
 expect(screen.queryByRole("button",{name:"Expected output"})).not.toBeInTheDocument();
 await user.type(screen.getByRole("textbox",{name:"Target PR"}),"42");
 await user.click(screen.getByRole("checkbox",{name:"Publish review to provider"}));
 expect(screen.getByRole("textbox",{name:"Target PR"})).toHaveValue("42");
 expect(screen.getByRole("checkbox",{name:"Publish review to provider"})).not.toBeChecked();
 expect(screen.getByRole("checkbox",{name:"Auto-archive on merge"})).toBeChecked();
 view.rerender(<Form disabled/>);
 expect(screen.getByRole("button",{name:"Task type"})).toBeDisabled();
 expect(screen.getByRole("textbox",{name:"Target PR"})).toBeDisabled();
});

it("keeps a saved PR Review draft visible but unavailable when the catalogue omits it", async () => {
 api.get.mockResolvedValue({data:{types:[{type:"implementation"},{type:"planning"}]}});
 const cache = new QueryClient();
 render(<QueryClientProvider client={cache}>
  <TaskWorkflowFields hostId="disabled" value={{taskType:"pr_review",review:{pr:"7",publish:true}}} onChange={vi.fn()}/>
 </QueryClientProvider>);
 await waitFor(() => expect(screen.getByRole("option",{name:"Planning"})).toBeEnabled());
 expect(screen.getByRole("option",{name:"PR Review"})).toBeDisabled();
 expect(screen.getByRole("alert")).toHaveTextContent("PR Review is temporarily unavailable");
 expect(screen.getByRole("textbox",{name:"Target PR"})).toHaveValue("7");
});

it("previews inherited direct settings and the saved queue roster independently after reconnect", async () => {
	const ref = "team.implementation@2";
	api.get.mockResolvedValue({ data: {
		types: [{ type: "implementation", workflowRefs: [ref] }],
		launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [{ ref, taskType: "implementation", source: "{}", published: true, revision: 1 }],
		contracts: [], examples: [], replacement: "{}",
	} });
	api.post.mockResolvedValue({ data: { definition: { ref, published: true, taskType: "implementation", revision: 1 }, readerKey: "checked", panelRoles: ["primary", "support"], maxTurns: 2, width: 2 } });
	const direct = { worker: "codex", autoReview: false };
	const queued = {
		worker: "claude-code", autoReview: true,
		reviewers: [{ harness: "codex" as const }, { harness: "claude-code" as const, agentConfig: { model: "saved" } }],
	};
	const view = (review: typeof direct) => (
		<QueryClientProvider client={new QueryClient()}>
			<TaskWorkflowFields hostId="h" projectId="p" review={review} value={{ workflowRef: ref }} onChange={vi.fn()} />
		</QueryClientProvider>
	);
	const initial = render(view(direct));
	await screen.findByText(/Auto Review off/);
	expect(api.post.mock.calls.at(-1)?.[1].body.review).toEqual({worker:direct.worker});
	initial.unmount();
	render(view(queued));
	await screen.findByText(/Shared worktree/);
	expect(api.post.mock.calls.at(-1)?.[1].body.review).toEqual(queued);
	expect(screen.queryByText(/Auto Review off/)).toBeNull();
});

it.each(["direct", "queued"])("keeps the %s publisher stable across a changed preview", async (kind) => {
 const ref = "team.design@2";
 const user = userEvent.setup();
 api.get.mockResolvedValue({data:{
  types:[{type:"implementation",workflowRefs:[ref]}],
  launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions:[{ref,taskType:"implementation",published:true,source:"{}",revision:1}],
  contracts:[],examples:[],replacement:"{}",
 }});
 const first = {id:1,login:"first"};
 const second = {id:2,login:"second"};
 const definition = { ref, taskType:"implementation", published:true, revision:1 };
 const preview = (workflowPublisher:typeof first) => ({data:{definition,readerKey:"checked",workflowPublisher,panelRoles:["primary"],width:0,maxTurns:1}});
 api.post.mockResolvedValueOnce(preview(first))
  .mockRejectedValueOnce(new Error("Preview unavailable"))
  .mockResolvedValueOnce({ data: { definition, issues: [
   "reviewers[0]: expected deepseek-harness",
   "reviewers: select a registered GitHub repository for panel comparisons",
  ] } })
  .mockResolvedValue(preview(second));
 const review = {worker:"codex",autoReview:true,reviewers:kind==="queued"?[{harness:"codex" as const}]:undefined};
 const cache = new QueryClient();
 function Form(){
  const [value,onChange]=useState<WorkflowDraft>({workflowRef:ref});
  return <QueryClientProvider client={cache}>
   <TaskWorkflowFields hostId="h" projectId="p" review={review} value={value} onChange={onChange}/>
   <output>{JSON.stringify(workflowFields(value).workflowPublisher)}</output>
  </QueryClientProvider>;
 }
 render(<Form/>);
 await user.click(await screen.findByRole("button",{name:/Use @first/}));
 expect(screen.getByText(/Preview ·/)).toHaveTextContent(/^Preview · 1 initial turn at most$/);
 expect(screen.getByRole("status")).toHaveTextContent(JSON.stringify(first));
 await user.click(screen.getByRole("button",{name:"Refresh GitHub account"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("Preview unavailable");
 expect(screen.queryByText(/Shared worktree/)).toBeNull();
 await user.click(screen.getByRole("button",{name:"Retry preview"}));
 expect(await screen.findByText(/expected deepseek-harness/)).toHaveTextContent(
  kind === "queued" ? /Primary reviewer.*Review & merge/ : /Primary reviewer.*project’s reviewer settings/);
 expect(screen.getByText(/select a registered GitHub repository/)).not.toHaveTextContent(/Review & merge|reviewer settings/);
 await cache.invalidateQueries({queryKey:["workflow-preview"]});
 expect(await screen.findByText(/GitHub account changed/)).toHaveAttribute("role","alert");
 expect(screen.getByRole("status")).toHaveTextContent(JSON.stringify(first));
 await user.click(screen.getByRole("button",{name:/Use @second/}));
 expect(screen.getByRole("status")).toHaveTextContent(JSON.stringify(second));
});

it.each([true, false])("offers only eligible project revisions and keeps a missing one visible (compact %s)", async compact => {
	const user = userEvent.setup();
	const onChange = vi.fn();
	const value = { workflowRef: "team.missing@3", workflowPublisher: { id: 1, login: "first" } };
	api.get.mockResolvedValue({ data: {
		types: [{ type: "implementation", workflowRefs: ["ao.implementation@1"] }, { type: "planning" }],
		examples: [{ ref: "team.example@1" }],
		launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [
			{ ref: "ao.implementation@1", published: true, taskType: "implementation" },
			{ ref: "team.build@2", published: true, taskType: "implementation" },
			{ ref: "team.panel@1", published: true },
			{ ref: "team.plan@1", published: true, taskType: "planning" },
			{ ref: "team.draft@1", published: false, taskType: "implementation" },
		],
	} });
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="h" projectId="p" compact={compact} value={value} onChange={onChange} />
	</QueryClientProvider>);
	expect(await screen.findByRole("alert")).toHaveTextContent("team.missing@3");
	expect(screen.queryByText("Edit workflows")).toBeNull();
	expect(screen.queryByLabelText("Workflow YAML")).toBeNull();
	const picker = screen.getByRole("button", { name: "Workflow" });
	expect(picker).toHaveValue("team.missing@3");
	await user.click(picker);
	expect(screen.queryByRole("button", { name: "Default" })).toBeNull();
	expect(screen.getByRole("button", { name: /ao.implementation@1/ })).toBeEnabled();
	expect(screen.queryByRole("button", { name: /team.panel|team.plan|team.draft/ })).toBeNull();
	await user.click(screen.getByRole("button", { name: /team.build@2/ }));
	expect(onChange).toHaveBeenCalledWith({ workflowRef: "team.build@2", workflowPublisher: undefined });
	expect(api.post).not.toHaveBeenCalled();
});

it("keeps a saved Planning revision visible on a host without a catalogue and allows an explicit reset", async () => {
	api.get.mockResolvedValue({ data: { types: [{ type: "planning" }] } });
	const onChange = vi.fn();
	const value = { taskType: "planning" as const, workflowRef: "team.plan@7", requestedOutput: "plan" as const };
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="old" projectId="p" value={value} onChange={onChange} />
	</QueryClientProvider>);
	expect(await screen.findByRole("alert")).toHaveTextContent("team.plan@7");
	const picker = screen.getByRole("button", { name: "Workflow" });
	expect(picker).toHaveValue("team.plan@7");
	expect(screen.getByText("Temporarily unavailable")).toBeVisible();
	expect(onChange).not.toHaveBeenCalled();
	await pickWorkflow(userEvent.setup(), picker, "");
	expect(onChange).toHaveBeenCalledWith({ ...value, workflowRef: undefined, workflowPublisher: undefined });
});

it("retains an exact built-in when the project catalogue fails and recovers", async () => {
	const ref = "ao.implementation@1";
	const types = [{ type: "implementation", workflowRefs: [ref] }];
	api.get.mockResolvedValue({ data: { types } });
	const onChange = vi.fn();
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="old" projectId="p" value={{ workflowRef: ref }} onChange={onChange} />
	</QueryClientProvider>);
	expect(await screen.findByRole("alert")).toHaveTextContent(/Update AO.*reconnect/);
	expect(screen.getByRole("button", { name: "Workflow" })).toHaveValue(ref);
	expect(api.post).not.toHaveBeenCalled();
	api.get.mockResolvedValue({ data: { types, launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [{ ref, taskType: "implementation", published: true }] } });
	api.post.mockResolvedValue({ data: { width: 0, maxTurns: 1, definition: { ref, published:true, taskType:"implementation" }, readerKey:"checked" } });
	await userEvent.setup().click(screen.getByRole("button", { name: "Retry workflows" }));
	expect(await screen.findByRole("button", { name: "Workflow" })).toHaveValue(ref);
	expect(onChange).not.toHaveBeenCalled();
});

const panelRef = "team.design-first@2";
function panelCatalogue(ref = panelRef, revision = 1) {
	api.get.mockResolvedValue({
		data: {
			types: [{ type: "implementation", workflowRefs: [ref] }],
			launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [{ ref, taskType: "implementation", published: true, source: "{}", revision }],
		},
	});
}
const example = {
	definition: { ref: panelRef, published: true, taskType: "implementation", revision: 1 }, readerKey: "checked",
	panelRoles: ["general", "performance-reviewer"],
	width: 2,
	maxTurns: 4,
	panel: {
		active: true,
		matches: false,
		key: "checked",
		source: "Project reviewers",
		reviewers: [{ harness: "codex" }, { harness: "codex" }],
		rows: ["general", "performance-reviewer"].map((role, index) => ({
			role,
			required: { harness: "codex", model: "model", effort: "high", account: "work" },
			action: index ? "Add" : "Keep",
		})),
	},
	workflowPublisher: { id: 7, login: "owner" },
};
function PanelForm({
	workflowRef = panelRef,
	host = "lab",
	compact = false,
	worker = "codex",
}: {
	workflowRef?: string;
	host?: string;
	compact?: boolean;
	worker?: string;
}) {
	const [value, onChange] = useState<WorkflowDraft>({ workflowRef });
	return (
		<>
			<TaskWorkflowFields
				compact={compact}
				hostId={host}
				projectId="project"
				review={{ worker, autoReview: true }}
				value={value}
				onChange={onChange}
			/>
			<output aria-label="Request">{JSON.stringify(workflowFields(value))}</output>
		</>
	);
}
it("restores readiness after a compact panel preview finishes refreshing", async () => {
	panelCatalogue();
	const response = { data: example };
	api.post.mockResolvedValue(response);
	const valid = vi.fn();
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<TaskWorkflowFields
				compact
				hostId="lab"
				projectId="project"
				review={{ worker: "codex", autoReview: true }}
				value={{
					workflowRef: panelRef,
					workflowPublisher: example.workflowPublisher,
					workflowPanelKey: example.panel.key,
				}}
				onChange={vi.fn()}
				onValidityChange={valid}
			/>
		</QueryClientProvider>,
	);
	const refresh = await screen.findByRole("button", { name: "Refresh GitHub account" });
	const ready = () => valid.mock.calls.at(-1)?.[0];
	await waitFor(() => expect(ready()).toBe(true));
	const reply = Promise.withResolvers<typeof response>();
	api.post.mockReturnValueOnce(reply.promise);
	await user.click(refresh);
	await waitFor(() => expect(ready()).toBe(false));
	reply.resolve(response);
	await waitFor(() => expect(ready()).toBe(true));
});

it.each([false, true])("keeps panel adoption local and GitHub consent independent (compact %s)", async (compact) => {
	panelCatalogue();
	api.post.mockResolvedValue({ data: example });
	const cache = new QueryClient();
	const user = userEvent.setup();
	const view = (worker: string) => (
		<QueryClientProvider client={cache}>
			<PanelForm compact={compact} worker={worker} />
		</QueryClientProvider>
	);
	const form = render(view("codex"));
	const use = () => screen.findByRole("button", { name: "Use these reviewers" });
	const request = () => JSON.parse(screen.getByLabelText("Request").textContent!);
	const apply = await use();
	expect(screen.queryByText(/Use @owner/)).toBeNull();
	expect(screen.getAllByText("Account · work")).toHaveLength(2);
	apply.focus();
	await user.keyboard("{Enter}");
	await user.click(await screen.findByRole("button", { name: "Compare settings" }));
	expect(screen.getByText("Performance reviewer")).toBeVisible();
	expect(request()).toEqual({ workflowRef: panelRef, workflowPanelKey: "checked" });
	await user.click(screen.getByRole("button", { name: "Undo" }));
	expect(request()).toEqual({ workflowRef: panelRef });
	await user.click(await use());
	await user.click(await screen.findByText(/Use @owner/));
	expect(request().workflowPublisher).toEqual(example.workflowPublisher);
	api.post.mockResolvedValue({ data: { ...example, workflowPublisher: { id: 8, login: "other" } } });
	await user.click(screen.getByText("Refresh GitHub account"));
	await screen.findByText(/GitHub account changed/);
	expect(request().workflowPublisher).toBeUndefined();
	await user.click(screen.getByText(/Use @other/));
	form.rerender(view("claude-code"));
	expect(request()).toEqual({ workflowRef: panelRef });
});
it("discards delayed application after a host change and blocks an unavailable role", async () => {
	panelCatalogue();
	const reply = Promise.withResolvers<{ data: typeof example }>();
	api.post
		.mockResolvedValueOnce({ data: example })
		.mockReturnValueOnce(reply.promise)
		.mockResolvedValue({
			data: {
				...example,
				panel: {
					...example.panel,
					key: undefined,
					rows: [{ ...example.panel.rows[1], blocker: "Install the required agent." }],
				},
			},
		});
	const cache = new QueryClient();
	const view = (host: string) => (
		<QueryClientProvider client={cache}>
			<PanelForm host={host} />
		</QueryClientProvider>
	);
	const form = render(view("lab"));
	await userEvent.setup().click(await screen.findByText("Use these reviewers"));
	form.rerender(view("other"));
	await screen.findByText("Install the required agent.");
	reply.resolve({ data: example });
	await waitFor(() => expect(cache.isFetching()).toBe(0));
	expect(screen.getByText("Use these reviewers")).toBeDisabled();
	expect(screen.getByLabelText("Request")).not.toHaveTextContent("checked");
});

it("clears consent on lookup failure and requires a new confirmation after retry", async () => {
	panelCatalogue();
	api.post.mockResolvedValue({ data: example });
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<PanelForm />
		</QueryClientProvider>,
	);
	await user.click(await screen.findByText("Use these reviewers"));
	await user.click(await screen.findByText(/Use @owner/));
	api.post.mockRejectedValueOnce(new Error("Host disconnected"));
	await user.click(screen.getByText("Refresh GitHub account"));
	await screen.findByText("Host disconnected");
	expect(screen.getByLabelText("Request")).not.toHaveTextContent("owner");
	await user.click(screen.getByText("Retry preview"));
	expect(await screen.findByText(/Use @owner/)).toBeEnabled();
	expect(screen.getByLabelText("Request")).not.toHaveTextContent("owner");
});

it("uses the host policy even when the local project still says automatic", async () => {
	panelCatalogue();
	api.post.mockResolvedValue({ data: { ...example, panel: { active: false }, workflowPublisher: undefined } });
	render(
		<QueryClientProvider client={new QueryClient()}>
			<PanelForm />
		</QueryClientProvider>,
	);
	await screen.findByText(/Manual review available/);
	expect(screen.queryByText("Use these reviewers")).toBeNull();
	expect(screen.queryByText(/GitHub comments/)).toBeNull();
	expect(JSON.parse(screen.getByLabelText("Request").textContent!)).toEqual({ workflowRef: panelRef });
});

const inspections = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
it.skipIf(!inspections)("uses engine inspections for the five-member direct and queue proposals", async () => {
	const read = (name: string) => JSON.parse(readFileSync(join(inspections!, name + ".json"), "utf8"));
	panelCatalogue();
	const preview = read("panel-setup");
	api.post.mockResolvedValue({ data: preview });
	const user = userEvent.setup();
	const direct = render(
		<QueryClientProvider client={new QueryClient()}>
			<PanelForm />
		</QueryClientProvider>,
	);
	await screen.findByText("Performance reviewer");
	expect(screen.getAllByRole("listitem")).toHaveLength(5);
	expect(screen.getAllByText("Change")).toHaveLength(2);
	expect(screen.getByText("Add")).toBeVisible();
	await user.click(screen.getByText("Use these reviewers"));
	await user.click(await screen.findByText(/Use @owner/));
	expect(JSON.parse(screen.getByLabelText("Request").textContent!)).toEqual({
		workflowRef: panelRef,
		workflowPublisher: preview.workflowPublisher,
		workflowPanelKey: preview.panel.key,
	});
	direct.unmount();
	const queue = read("queue-setup"),
		matched = read("queue-matched");
	api.post.mockResolvedValue({ data: queue });
	const change = vi.fn();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<TaskWorkflowFields
				draft
				hostId="lab"
				projectId="project"
				review={{
					worker: "codex",
					autoReview: true,
					reviewers: queue.panel.rows.flatMap((r: { current?: { harness: string } }) =>
						r.current ? [{ harness: r.current.harness }] : [],
					),
				}}
				value={{ workflowRef: panelRef }}
				onChange={change}
			/>
		</QueryClientProvider>,
	);
	await user.click(await screen.findByText("Use these reviewers"));
	await waitFor(() => expect(change).toHaveBeenCalledTimes(1));
	expect(change.mock.calls[0][1]).toEqual(matched.panel.reviewers);
	expect(change.mock.calls[0][0].workflowPanelKey).toEqual(matched.panel.key);
	expect(change.mock.calls[0][0].workflowPublisher).toBeUndefined();
});

it.each([true, false])("navigates eligible history by keyboard and keeps the old exact selection on cancel (compact %s)", async compact => {
	const user = userEvent.setup();
	const onChange = vi.fn();
	const rows = [1, 2, 9, 10, 12, 13].map(n => ({
		ref: "team.design-first@" + n, published: n !== 13, taskType: n === 12 ? undefined : "implementation",
		source: "{}", revision: 25, family: { name: "Design first", description: "Agree first" },
	}));
	api.get.mockResolvedValue({ data: { types: [{ type: "implementation" }], launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: rows } });
	api.post.mockResolvedValue({ data: { definition: rows[2], readerKey: "checked", maxTurns: 1, width: 0 } });
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="h" projectId="p" compact={compact} value={{ workflowRef: rows[2].ref }} onChange={onChange} />
	</QueryClientProvider>);
	await screen.findByText("v10 available");
	const picker = screen.getByRole("button", { name: "Workflow" });
	expect(picker).toHaveTextContent("Design firstv9");
	picker.focus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("searchbox")).toHaveFocus();
	expect(screen.getByRole("button", { name: /team.design-first@10/ })).toHaveAttribute("aria-pressed", "false");
	expect(screen.queryByRole("button", { name: /team.design-first@9/ })).toBeNull();
	await user.keyboard("{ArrowDown}{ArrowDown}");
	expect(screen.getByRole("button", { name: /Choose another version/ })).toHaveFocus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("button", { name: /team.design-first@12/ })).toBeDisabled();
	expect(screen.getByRole("button", { name: /team.design-first@9/ })).toHaveAttribute("aria-pressed", "true");
	expect(screen.queryByRole("button", { name: /team.design-first@13/ })).toBeNull();
	await user.keyboard("{Escape}");
	expect(screen.getByRole("button", { name: /Choose another version/ })).toHaveFocus();
	await user.keyboard("{Escape}");
	await waitFor(() => expect(picker).toHaveFocus());
	await pickWorkflow(user, picker, rows[2].ref);
	expect(onChange).not.toHaveBeenCalled();
	await pickWorkflow(user, picker, rows[0].ref);
	expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ workflowRef: rows[0].ref }));
});

it("keeps a late v9 preview out of the v12 selection and clears scoped consent", async () => {
	const user = userEvent.setup();
	const older = Promise.withResolvers<unknown>();
	const old = "team.design-first@9", latest = "team.design-first@12";
	api.get.mockResolvedValue({ data: { types: [{ type: "implementation" }],
		launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [old, latest].map(ref => ({ ref, taskType: "implementation", source: "{}", published: true })) } });
	api.post.mockReturnValueOnce(older.promise).mockResolvedValue({ data: { definition: {ref:latest, published:true, taskType:"implementation"}, readerKey: "checked", maxTurns: 12, width: 1 } });
	function Form() {
		const [value, set] = useState<WorkflowDraft>({ workflowRef: old, workflowPanelKey: "previous", workflowPublisher: { id: 9, login: "old" } });
		return <><TaskWorkflowFields hostId="h" projectId="p" value={value} onChange={set}/><output>{JSON.stringify(workflowFields(value))}</output></>;
	}
	render(<QueryClientProvider client={new QueryClient()}><Form/></QueryClientProvider>);
	await screen.findByText("v12 available");
	await user.click(screen.getByRole("button", { name: "Workflow" }));
	await user.click(screen.getByRole("button", { name: /team.design-first@12/ }));
	await screen.findByText(/12 initial turns/);
	older.resolve({ data: { maxTurns: 9, width: 1, panelRoles: ["stale"] } });
	await older.promise;
	expect(screen.queryByText(/9 initial turns/)).toBeNull();
	expect(screen.getByRole("status")).toHaveTextContent(JSON.stringify({ workflowRef: latest }));
	expect(api.post.mock.calls.map(([, request]) => request.body.definition.ref)).toEqual([old, latest]);
});

it.each([false, true, undefined])("blocks a required analyst independently of automatic review (%s)", async active => {
	panelCatalogue();
	const valid = vi.fn();
	const response = {
		...example, panelRoles: active === undefined ? [] : example.panelRoles, panel: active === undefined ? undefined : { ...example.panel, active, matches: true },
		issueOwners: [{ index: 0, workflow: panelRef, agent: "impact-analyst", reason: "model" }],
		issues: ["impact-analyst: Choose a model available on this host."],
	};
	api.post.mockResolvedValue({ data: response });
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="h" projectId="p" review={{ worker: "codex", autoReview: active }}
			value={{ workflowRef: panelRef, workflowPublisher: active ? example.workflowPublisher : undefined }}
			onChange={vi.fn()} onValidityChange={valid} />
	</QueryClientProvider>);
	await screen.findByText(/Impact analyst needs a model/);
	expect(valid.mock.calls.at(-1)?.[0]).toBe(false);
	api.post.mockResolvedValue({ data: { ...response, issues: [], issueOwners: [] } });
	await userEvent.setup().click(screen.getByRole("button", { name: "Retry setup" }));
	await waitFor(() => expect(valid.mock.calls.at(-1)?.[0]).toBe(true));
});

it.each([false, true])("uses confirmed files on the current form only, compact %s", async compact => {
	const user = userEvent.setup();
	const ref = "team.compare@4";
	const other = "team.question@1";
	const definitions = [ref, other].map(id => ({ ref: id, published: true, taskType: "planning", requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:id === ref ? 1 : 0} } }));
	api.get.mockResolvedValue({ data: { types: [{type: "planning"}], launchInputs:true, launchChecks:true, delegateReaderKeys:true, definitions } });
	const pending = Promise.withResolvers<{ data: { width: number; maxTurns: number } }>();
	const ok = { data: { width: 2, maxTurns: 3, definition: definitions[0], readerKey:"checked" } };
	api.post.mockImplementation(async (_, {body}) => ({data:{...ok.data, definition:body.definition, readerKey:"checked"}}));
	const attach = vi.fn();
	const valid = vi.fn();
	const ready = () => valid.mock.calls.at(-1)?.[0];
	const cache = new QueryClient();
	function Form({ ids, preparing, draft }: { ids: string[]; preparing?: boolean; draft?: boolean }) {
		const [value, onChange] = useState<WorkflowDraft>({ taskType: "planning", workflowRef: ref });
		return <QueryClientProvider client={cache}>
			<textarea aria-label="Question" defaultValue="How could AO support foldable Android phones?" />
			<TaskWorkflowFields hostId="host" projectId="project" value={value} onChange={onChange}
				compact={compact} draft={draft} queueAutoMerge={draft === undefined ? undefined : false}
				files={{ promptProvided:true, ids, pending: !!preparing, attach }} onValidityChange={valid} />
		</QueryClientProvider>;
	}
	const view = render(<Form ids={[]} />);
	await screen.findByText(/Attach 1 more file/);
	expect(ready()).toBe(false);
	await user.click(screen.getByRole("button", { name: "Attach a file" }));
	expect(attach).toHaveBeenCalledOnce();
	view.rerender(<Form ids={[]} preparing />);
	expect(ready()).toBe(false);
	view.rerender(<Form ids={[]} draft />);
	await waitFor(() => expect(ready()).toBe(true));
	expect(screen.getByText(/before approval/)).toBeVisible();
	view.rerender(<Form ids={[]} draft={false} />);
	expect(ready()).toBe(false);
	view.rerender(<Form ids={["retained.txt"]} draft={false} />);
	await waitFor(() => expect(ready()).toBe(true));
	api.post.mockReturnValueOnce(pending.promise);
	view.rerender(<Form ids={["new.txt"]} draft={false} />);
	expect(ready()).toBe(false);
	view.rerender(<Form ids={[]} draft={false} />);
	pending.resolve(ok);
	await screen.findByText(/Attach 1 more file/);
	expect(ready()).toBe(false);
	await user.click(screen.getByRole("button", { name: "Choose another workflow" }));
	await user.type(screen.getByRole("searchbox"), other + "{Enter}");
	await waitFor(() => expect(ready()).toBe(true));
	expect(screen.queryByText(/Attach 1 more file/)).toBeNull();
	expect(screen.getByLabelText("Question")).toHaveValue("How could AO support foldable Android phones?");
	await pickWorkflow(user, screen.getByRole("button", { name: "Workflow" }), ref);
	await waitFor(() => expect(screen.getByRole("button", { name: "Attach a file" })).toHaveFocus());
});

it.skipIf(!inspections)("engine inspections · keeps a missing research pin and separates examples from archived versions", async () => {
	const data = JSON.parse(readFileSync(join(inspections!, "research-catalogue.json"), "utf8"));
	const [files, open] = data.definitions;
	api.get.mockResolvedValue({ data: {
		...data, types: [{ type: "planning" }], launchInputs: true, launchChecks: true, delegateReaderKeys: true, definitions: [files],
		archived: [{ ...open, family: { ...open.family, archived: true } }],
	} });
	const onChange = vi.fn();
	const value = { taskType: "planning" as const, workflowRef: "lab.handsets@8" };
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="h" projectId="p" value={value} onChange={onChange} />
	</QueryClientProvider>);
	expect(await screen.findByRole("alert")).toHaveTextContent(value.workflowRef);
	const picker = screen.getByRole("button", { name: "Workflow" });
	expect(picker).toHaveValue(value.workflowRef);
	expect(screen.queryByText(/For a question alone/)).toBeNull();
	await userEvent.setup().click(picker);
	expect(screen.getByRole("button", { name: /Research.*Project/ })).toHaveTextContent(files.ref);
	expect(screen.queryByRole("button", { name: /Device study|Open research/ })).toBeNull();
	expect(onChange).not.toHaveBeenCalled();
	expect(api.post).not.toHaveBeenCalled();
});

it("uses the published minimum for renamed inputs and offers only known compatible alternatives", async () => {
 const ref="lab.comparison@3";
 const definitions=[2,0,undefined,1].map((minItems,index)=>({ref:[ref,"lab.survey@1","lab.unknown@1","lab.single@1"][index],published:true,taskType:"planning",requirements:{
  request:{type:"Text",nonBlank:true},receipts:{type:"Artifact[]",minItems},
 }}));
 api.get.mockResolvedValue({data:{types:[{type:"planning"}],launchChecks:true,launchInputs:true,delegateReaderKeys:true,definitions}});
 api.post.mockResolvedValue({data:{definition:definitions[0],readerKey:"checked",width:1,maxTurns:1}});
 const cache=new QueryClient();
 const changed=vi.fn();
 const valid=()=>changed.mock.calls.at(-1)?.[0];
 const form=(ids:string[],promptProvided=true)=><QueryClientProvider client={cache}>
  <TaskWorkflowFields hostId="host" projectId="paper" value={{taskType:"planning",workflowRef:ref}}
   onChange={vi.fn()} onValidityChange={changed} files={{ids,promptProvided,pending:false,attach:vi.fn()}} />
 </QueryClientProvider>;
 const view=render(form([],false));
 await screen.findByText(/Enter a question/);
 expect(screen.queryByText(/Use .*lab.survey/)).toBeNull();
 expect(valid()).toBe(false);
 view.rerender(form([]));
 await screen.findByText("Attach 2 more files.");
 expect(screen.getByText(/Use .*lab.survey/)).toBeVisible();
 expect(screen.queryByText(/Use .*lab.unknown/)).toBeNull();
 expect(screen.queryByText(/Use .*lab.single/)).toBeNull();
 view.rerender(form(["a"]));
 await screen.findByText("Attach 1 more file.");
 expect(screen.getByText(/Use .*lab.single/)).toBeVisible();
 expect(valid()).toBe(false);
 view.rerender(form(["a","b"]));
 await waitFor(()=>expect(valid()).toBe(true));
 expect(api.post.mock.calls.at(-1)?.[1].body.launch).toMatchObject({fileCount:2,promptProvided:true});
 expect(api.post.mock.calls.at(-1)?.[1].body.launch).not.toHaveProperty("hasFiles");
 view.rerender(form(["a"]));
 expect(valid()).toBe(false);
 view.rerender(form([]));
 expect(screen.getByText("Attach 2 more files.")).toBeVisible();
});

it.skipIf(!inspections)("engine inspections · shows mixed policies without introducing a launch override", async () => {
	const preview = JSON.parse(readFileSync(join(inspections!, "panel-setup-mixed.json"), "utf8"));
	const workflowRef = preview.definition.ref;
	panelCatalogue(workflowRef, preview.definition.revision);
	api.post.mockResolvedValue({ data: preview });
	const user = userEvent.setup();
	render(<QueryClientProvider client={new QueryClient()}><PanelForm workflowRef={workflowRef} compact /></QueryClientProvider>);
	const rows = await screen.findAllByRole("listitem");
	expect(rows).toHaveLength(3);
	expect(rows[0]).toHaveTextContent(/Correctness.*Continue/);
	expect(rows[1]).toHaveTextContent(/Intent.*Continue/);
	expect(rows[2]).toHaveTextContent(/Security.*Start fresh/);
	expect(screen.queryByRole("radio", { name: "Continue" })).toBeNull();
	await user.click(screen.getByText("Use these reviewers"));
	const request = () => JSON.parse(screen.getByLabelText("Request").textContent!);
	expect(request()).toEqual({ workflowRef, workflowPanelKey: preview.panel.key });
	await user.click(await screen.findByText(/Use @owner/));
	expect(request()).toEqual({ workflowRef, workflowPanelKey: preview.panel.key, workflowPublisher: preview.workflowPublisher });
});

it.each([{}, {launchInputs: true}, {launchChecks: true}, {launchInputs: true, launchChecks: true}])("keeps the exact selection without retrying unsupported launch checks %j", async capabilities => {
	const ref = "lab.research-brief@3";
	const definition = { ref, published: true, taskType: "planning" };
	api.get.mockResolvedValue({ data: { types: [{ type: "planning" }], definitions: [definition], ...capabilities } });
	api.post.mockResolvedValue({ data: { definition, readerKey: "preview-only", width: 1, maxTurns: 1 } });
	const valid = vi.fn(), change = vi.fn();
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="old" projectId="p" value={{ workflowRef: ref, taskType:"planning" }}
			onChange={change} onValidityChange={valid} />
	</QueryClientProvider>);
	expect(await screen.findByRole("alert")).toHaveTextContent(/Update AO.*reconnect/);
	expect(screen.getByRole("button", { name: "Workflow" })).toHaveValue(ref);
	expect(valid.mock.calls.at(-1)?.[0]).toBe(false);
	expect(change).not.toHaveBeenCalled();
	expect(api.post).not.toHaveBeenCalled();
});

it("requires a launch check for unknown inputs and ignores a late success after clearing the prompt", async () => {
	const ref = "lab.research-brief@3";
	const definition = { ref, published: true, revision: 2, taskType: "planning" };
	api.get.mockResolvedValue({ data: { types: [{ type: "planning" }], definitions: [definition], launchInputs:true, launchChecks:true, delegateReaderKeys:true } });
	const valid = vi.fn(), cache = new QueryClient();
	const late = Promise.withResolvers<unknown>();
	const checked = { definition, readerKey: "checked", maxTurns: 1, width: 1 };
	api.post.mockReturnValueOnce(late.promise).mockResolvedValueOnce({ data: { ...checked, inputIssues: [
		{code:"non_blank", path:"$.inputs.question", message:"Enter non-blank text."},
		{code:"min_items", path:"$.inputs.documents", minimum:2, actual:0},
	] } }).mockResolvedValueOnce({data:{definition, maxTurns:1, width:1}});
	const form = (promptProvided: boolean) => <QueryClientProvider client={cache}>
		<TaskWorkflowFields hostId="h" projectId="p" value={{workflowRef:ref,taskType:"planning"}} onChange={vi.fn()}
			onValidityChange={valid} files={{ids:[], promptProvided, pending:false, attach:vi.fn()}}/>
	</QueryClientProvider>;
	const view = render(form(true));
	await screen.findByText("File requirements unavailable");
	expect(screen.queryByText(/Files optional/)).toBeNull();
	view.rerender(form(false));
	await screen.findByText("Attach 2 more files.");
	expect(api.post.mock.calls[1][1].body.launch).toMatchObject({fileCount:0,promptProvided:false});
	late.resolve({data:checked});
	await late.promise;
	expect(screen.getByText(/Enter a question/)).toBeVisible();
	expect(valid.mock.calls.at(-1)?.[0]).toBe(false);
	view.rerender(form(true));
	await screen.findByText(/Update AO/);
	expect(valid.mock.calls.at(-1)?.[0]).toBe(false);
});

it.each([true, false])("requires a current launch check for standalone Implementation (supported %s)", async supported => {
	const ref = "ao.implementation@1";
	const definition = { ref, published: true, taskType: "implementation", revision: 0 };
	api.get.mockResolvedValue({ data: { types: [{ type:"implementation", workflowRefs:[ref] }],
		launchChecks:true, launchInputs:supported, definitions:[definition] } });
	api.post.mockResolvedValue({data:{definition, readerKey:"checked", width:1, maxTurns:1}});
	const valid = vi.fn();
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="host" value={{}} onChange={vi.fn()} onValidityChange={valid} />
	</QueryClientProvider>);
	expect(await screen.findByText("Implementation v1 (Default)")).toBeVisible();
 expect(screen.queryByLabelText(/Use workflow engine/)).toBeNull();
	if (supported) {
		await screen.findByText(/1 initial turn/);
		expect(api.post.mock.calls[0][1].body.launch).toMatchObject({fileCount:0, promptProvided:false, queued:false});
	} else {
		await screen.findByText(/Update AO/);
		expect(api.post).not.toHaveBeenCalled();
	}
	expect(valid.mock.calls.at(-1)?.[0]).toBe(supported);
});
