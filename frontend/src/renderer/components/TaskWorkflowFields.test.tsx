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
		definitions: [{ ref, taskType: "implementation", source: "{}", published: true, revision: 1 }],
		contracts: [], examples: [], presets: [], replacement: "{}",
	} });
	api.post.mockResolvedValue({ data: { panelRoles: ["primary", "support"], maxTurns: 2, width: 2 } });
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
	expect(api.post.mock.calls.at(-1)?.[1].body.review).toEqual(direct);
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
  definitions:[{ref,taskType:"implementation",published:true,source:"{}",revision:1}],
  contracts:[],examples:[],presets:[],replacement:"{}",
 }});
 const first = {id:1,login:"first"};
 const second = {id:2,login:"second"};
 const preview = (workflowPublisher:typeof first) => ({data:{workflowPublisher,panelRoles:["primary"],width:0,maxTurns:1}});
 api.post.mockResolvedValueOnce(preview(first))
  .mockRejectedValueOnce(new Error("Preview unavailable"))
  .mockResolvedValueOnce({ data: { issues: [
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
		definitions: [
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
	const picker = screen.getByRole(compact ? "button" : "combobox", { name: "Workflow" });
	if (compact) await user.click(picker);
	const options = screen.getAllByRole(compact ? "menuitem" : "option").filter(el => compact || el.parentElement === picker);
	expect(options.map(el => el.textContent)).toEqual(["Default", "Implementation · ao.implementation@1", "Build · team.build@2", "Missing · team.missing@3 · unavailable"]);
	if (compact) {
		expect(options[3]).toHaveAttribute("aria-disabled", "true");
		await user.click(options[2]);
	} else {
		expect(options[3]).toBeDisabled();
		await user.selectOptions(picker, "team.build@2");
	}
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
	const picker = screen.getByRole("combobox", { name: "Workflow" });
	expect(picker).toHaveValue("team.plan@7");
	expect(screen.getByRole("option", { name: /team.plan@7/ })).toBeDisabled();
	expect(onChange).not.toHaveBeenCalled();
	await userEvent.setup().selectOptions(picker, "");
	expect(onChange).toHaveBeenCalledWith({ ...value, workflowRef: undefined, workflowPublisher: undefined });
});
