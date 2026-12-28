import type { ComponentProps } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { PlanningResults } from "./PlanningResults";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";
import type { TaskWorkflow } from "../lib/task-presentation";
import { sessionUiKey } from "../lib/hosts";
const api=vi.hoisted(()=>({get:vi.fn(),post:vi.fn(),host:vi.fn()}));
vi.mock("../hooks/useHostConnection",()=>({useConnectedHosts:()=>["host-a","host-b"]}));
vi.mock("../lib/host-clients",()=>({connectionRevisionForHost:()=>1,clientForSessionHost:(host:string)=>{api.host(host);return {GET:api.get,POST:api.post};}}));
vi.mock("@tanstack/react-router",()=>({Link:({to,params,search,...props}:ComponentProps<"a"> & {to:string;params:Record<string,string>;search?:{item:string}})=><a {...props} href={to.replace(/\$(\w+)/g,(_,key)=>encodeURIComponent(params[key]))+(search?`?item=${search.item}`:"")}/>}));
vi.mock("../lib/use-artifact-reference",async importOriginal=>({...await importOriginal<typeof import("../lib/use-artifact-reference")>(),useReferenceConnection:()=>"https://host.test"}));
const session={id:"planner",hostId:"host-a",workspaceId:"project",taskType:"planning",status:"idle"} as WorkspaceSession;
const task:TaskWorkflow={taskId:session.id,lifecycle:"open",epoch:1,revision:2,outputReady:true,reviewAutoArchiveOnMerge:false,updatedAt:"2026-12-07",planningResults:[{id:"delivery",taskId:session.id,epoch:1,current:true,summary:"The plan",deliveredAt:"2026-12-07",references:[{kind:"artifact",artifactId:"saved-plan",reference:"plan.md",sessionId:"child",projectId:"project"},{kind:"response",reference:"message",sessionId:"planner",conversationId:"conversation",turnId:"turn"},{kind:"proposal",reference:"proposal",projectId:"project"}]}]};
beforeEach(()=>{vi.clearAllMocks();api.get.mockImplementation((path:string)=>Promise.resolve(path.endsWith("/workflow")?{data:{task}}:{data:{session:{id:"child",projectId:"project",artifactFiles:[{id:"saved-plan",path:"plan.md"}]}}}));});
it("opens artifact, conversation and proposal results on their owning host",async()=>{
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<QueryClientProvider client={cache}><PlanningResults session={session}/></QueryClientProvider>);
 await screen.findByText("Output ready");
 expect(await screen.findByRole("link",{name:"plan.md"})).toHaveAttribute("href","/host/host-a/project/project/session/child");
 const fileOpen=vi.spyOn(useUiStore.getState(),"requestWorkspaceFileOpen");
 fireEvent.click(screen.getByRole("link",{name:"plan.md"}));
 expect(fileOpen).toHaveBeenCalledWith("child","plan.md","host-a",expect.objectContaining({artifactId:"saved-plan"}));
 expect(screen.getByRole("link",{name:"Proposal proposal"})).toHaveAttribute("href","/host/host-a/project/project/queue?item=proposal");
 const focus=vi.spyOn(useUiStore.getState(),"requestChatMessageFocus");
 fireEvent.click(screen.getByRole("link",{name:"Conversation result"}));
 expect(focus).toHaveBeenCalledWith(sessionUiKey("planner","host-a"),"message","");
 view.rerender(<QueryClientProvider client={cache}><PlanningResults session={{...session,hostId:"host-b"}}/></QueryClientProvider>);
 await screen.findByRole("link",{name:"plan.md"});
 expect(api.host).toHaveBeenLastCalledWith("host-b");
 view.unmount();cache.clear();
});
it("preserves earlier results after authorised reopening without calling them output-ready",async()=>{
 api.get.mockResolvedValue({data:{task:{...task,epoch:2,outputReady:false,planningResults:task.planningResults!.map(result=>({...result,current:false}))}}});
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<QueryClientProvider client={cache}><PlanningResults session={session}/></QueryClientProvider>);
 await screen.findByText("Previous result");expect(screen.getByText("Planning")).toBeVisible();expect(screen.queryByText("Output ready")).toBeNull();
 view.unmount();cache.clear();
});

it("opens the saved artifact after rename and path reuse",async()=>{
 api.get.mockImplementation((path:string)=>Promise.resolve(path.endsWith("/workflow")?{data:{task}}:{data:{session:{id:"child",projectId:"project",artifactFiles:[{id:"replacement",path:"plan.md"},{id:"saved-plan",path:"renamed.md",previousPaths:["plan.md"]}]}}}));
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<QueryClientProvider client={cache}><PlanningResults session={session}/></QueryClientProvider>);
 const fileOpen=vi.spyOn(useUiStore.getState(),"requestWorkspaceFileOpen");
 fireEvent.click(await screen.findByRole("link",{name:"plan.md"}));
 await waitFor(()=>expect(fileOpen).toHaveBeenCalledWith("child","renamed.md","host-a",expect.objectContaining({artifactId:"saved-plan"})));
 expect(api.get).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}",expect.objectContaining({params:{path:{sessionId:"child"}}}));
 expect(api.host).toHaveBeenLastCalledWith("host-a");
 view.unmount();cache.clear();
});
it.each(["deleted", "missing identity"])("does not open a replacement artifact when the saved artifact is %s",async scenario=>{
 const saved={...task,planningResults:task.planningResults!.map(result=>({...result,references:result.references.map(ref=>ref.kind==="artifact"&&scenario==="missing identity"?{...ref,artifactId:undefined}:ref)}))};
 api.get.mockImplementation((path:string)=>Promise.resolve(path.endsWith("/workflow")?{data:{task:saved}}:{data:{session:{id:"child",projectId:"project",artifactFiles:[{id:"replacement",path:"plan.md"}]}}}));
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<QueryClientProvider client={cache}><PlanningResults session={session}/></QueryClientProvider>);
 await screen.findByText(/Artifact unavailable/);
 expect(screen.queryByRole("link",{name:"plan.md"})).toBeNull();
 view.unmount();cache.clear();
});

it("confirms a one-way change on the selected host and refreshes the workflow and session list", async () => {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const invalidate = vi.spyOn(cache, "invalidateQueries");
	const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
	const planner = { ...session, title: "Design", kind: "worker", taskLifecycle: "open" } as WorkspaceSession;
	const view = render(<QueryClientProvider client={cache}><PlanningResults session={planner} /></QueryClientProvider>);
	try {
		await screen.findByText("Output ready");
		const button = screen.getByRole("button", { name: "Switch to Implementation" });
		fireEvent.click(button);
		expect(confirm).toHaveBeenCalledWith(expect.stringContaining("Design"));
		expect(api.post).not.toHaveBeenCalled();

		const switched = { ...task, epoch: 2, revision: 8, outputReady: false, planningResults: [] };
		api.get.mockResolvedValueOnce({ data: { task: { ...task, revision: 7 } } });
		api.post.mockResolvedValueOnce({ data: { task: switched } });
		fireEvent.click(button);
		await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/workflow/implement", {
			params: { path: { sessionId: "planner" } }, body: { expectedRevision: 7 },
		}));
		expect(api.host).toHaveBeenLastCalledWith("host-a");
		expect(cache.getQueryData(["task-workflow", "host-a", "planner"])).toEqual(switched);
		expect(cache.getQueryData(["task-results", "host-a", "planner"])).toEqual(switched);
		expect(invalidate).toHaveBeenCalledWith({ queryKey: ["remote-workspaces", "host-a"] });
	} finally {
		confirm.mockRestore();
		view.unmount();
		cache.clear();
	}
});

it("limits the action to open planning leads and disables it during work", async () => {
	const cache = new QueryClient();
	const inspector = (overrides: Partial<WorkspaceSession>) => (
		<QueryClientProvider client={cache}>
			<PlanningResults session={{ ...session, kind: "worker", taskLifecycle: "open", ...overrides }} />
		</QueryClientProvider>
	);
	const view = render(inspector({ hasActiveTaskAgent: true }));
	await screen.findByText("Output ready");
	const button = () => screen.queryByRole("button", { name: "Switch to Implementation" });
	expect(button()).toBeDisabled();
	view.rerender(inspector({ taskLifecycle: "on_hold" }));
	expect(button()).toBeNull();
	view.rerender(inspector({ taskParentId: "lead" }));
	expect(button()).toBeNull();
	view.rerender(inspector({ taskType: "implementation" }));
	expect(button()).toBeNull();
	view.unmount();
	cache.clear();
});

it("keeps Planning visible when a workflow change conflicts", async () => {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
	const toast = vi.spyOn(useUiStore.getState(), "showGlobalToast");
	api.post.mockResolvedValueOnce({ error: { code: "TASK_CHANGED", message: "Task changed" } });
	const view = render(<QueryClientProvider client={cache}>
		<PlanningResults session={{ ...session, title: "Design", kind: "worker", taskLifecycle: "open" }} />
	</QueryClientProvider>);
	try {
		await screen.findByText("Output ready");
		fireEvent.click(screen.getByRole("button", { name: "Switch to Implementation" }));
		await waitFor(() => expect(toast).toHaveBeenCalledWith("Could not switch to Implementation", "Task changed", "error"));
		expect(screen.getByText("Output ready")).toBeVisible();
		expect(cache.getQueryData(["task-results", "host-a", "planner"])).toBeUndefined();
	} finally {
		confirm.mockRestore();
		toast.mockRestore();
		view.unmount();
		cache.clear();
	}
});

it("keeps the verified saved page when opening a workflow link", async () => {
	const ref = { ...task.planningResults![0].references[0], reference: "report.HTM", version: 1, fingerprint: "sha" };
	const saved = { ...task, planningResults: [{ ...task.planningResults![0], references: [ref] }] };
	api.get.mockImplementation(async route => route.endsWith("/workflow") ? { data: { task: saved } }
		: { data: { session: { id: "child", projectId: "project", artifactFiles: [{ id: "saved-plan", path: ref.reference }] } } });
	const cache = new QueryClient();
	const view = render(<QueryClientProvider client={cache}><PlanningResults session={session} /></QueryClientProvider>);
	fireEvent.click(await screen.findByRole("link", { name: ref.reference }));
	expect(useUiStore.getState().workspaceFileOpenRequest).toMatchObject({ sessionId: "child", hostId: "host-a",
		artifact: { projectId: "project", artifactId: "saved-plan", path: ref.reference, savedVersion: 1, savedFingerprint: "sha" } });
	view.unmount();
	cache.clear();
});
