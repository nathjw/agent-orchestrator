import { launchClient } from "../../renderer/components/workflow-picker.test-support";
import { useState } from "react";
import { useUiStore } from "../../renderer/stores/ui-store";
import { useSelectedAgent } from "../../renderer/lib/task-agent-selection";
import { sessionUiKey } from "../../renderer/lib/hosts";
import { resetSessionTabState } from "../../renderer/lib/session-tab-state";
import { resetPRTabs, usePRTabs } from "../../renderer/lib/pr-tabs";
import { pickWorkflow } from "../../renderer/components/workflow-picker.test-support";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { components } from "../../api/schema";
import { WorkQueue, orderedQueueItems, workQueueKey, workQueuePhase } from "./WorkQueue";
import { WorkflowLibrary } from "./WorkflowLibrary";
import { useWorkQueueDraftStore } from "./work-queue-drafts";
import { BackNavigationContext, useBackNavigation, type BackNavigation } from "../../renderer/lib/back-navigation";
import { ThinBackNavigation } from "./BackNavigation";
import { createHashHistory } from "@tanstack/react-router";
import * as attachmentHooks from "../../renderer/hooks/useFileAttachments";

const mocks=vi.hoisted(()=>({get:vi.fn(),post:vi.fn(),put:vi.fn(),delete:vi.fn(),connected:true,history:undefined as unknown as ReturnType<typeof createHashHistory>}));
vi.mock("../../renderer/hooks/useHostConnection",()=>({useConnectedHosts:()=>["host"],useHostConnection:()=>({baseUrl:mocks.connected?"http://fixture.localhost":undefined})}));
vi.mock("../../renderer/hooks/useAgentReadinessQuery",()=>({useAgentReadinessQuery:()=>({data:{agents:[]}})}));
vi.mock("../../renderer/lib/host-clients",()=>({clientForSessionHost:()=>{if(!mocks.connected)throw new Error("Host is not connected");return {...launchClient(mocks.get,mocks.post),PUT:mocks.put,DELETE:mocks.delete};}}));
vi.mock("@tanstack/react-router",async(original)=>({...await original<typeof import("@tanstack/react-router")>(),useRouter:()=>({history:mocks.history}),Link:({children,params}:{children:React.ReactNode;params:{sessionId:string}})=><a href={`#task/${params.sessionId}`}>{children}</a>}));
vi.mock("../../renderer/components/CreateProjectAgentSheet",()=>({RequiredAgentField:({label,value}:{label:string;value:string})=><span aria-label={label}>{value}</span>}));
vi.mock("../../renderer/components/settings/ProjectAgentRoleControls",()=>({AgentModelField:()=>null,InheritReviewerDefaults:({children}:{children:React.ReactNode})=>children}));
vi.mock("../../renderer/components/settings/ProjectRolePermissions",()=>({ProjectRolePermissions:()=>null}));
vi.mock("../../renderer/components/GeneralAgentPresetsEditor",()=>({GeneralAgentPresetsEditor:()=>null}));
type Summary=components["schemas"]["WorkQueueItemSummary"];
const settings={lead:{agent:"opencode-v2",agentConfig:{model:"local/deepseek",effort:"max",permissions:"bypass-permissions"}},reviewer:{harness:"claude-code",agentConfig:{model:"sonnet"}},autoReview:true,autoMerge:true,mode:"chat" as const,taskAgents:[]};
const make=(id:string,extra:Partial<Summary>={}):Summary=>({taskType:"implementation",taskEligibility:{implementationReview:true,autoMerge:true,autoFixCI:true,autoFixConflicts:true,autoFixReviewComments:true,requestedPrReview:false,requiresPr:true},id,projectId:"p",laneId:"a",position:1024,promptPreview:`Implement ${id}`,lead:settings.lead,reviewer:settings.reviewer,taskAgentCount:0,autoReview:true,mode:"chat",state:"pending",phase:"pending",cancelRequested:false,revision:1,createdAt:"2026-11-26T00:00:00Z",updatedAt:"2026-11-26T00:00:00Z",...extra});
let data:components["schemas"]["WorkQueueResponse"];
const originalClearDraft=useWorkQueueDraftStore.getState().clearDraft;
beforeEach(()=>{
 window.history.replaceState(null,"","#/queue");mocks.history=createHashHistory();
 useWorkQueueDraftStore.setState({drafts:{},clearDraft:originalClearDraft});
 vi.clearAllMocks();mocks.connected=true;data={queue:{projectId:"p",running:false,generation:0,revision:3,completionRule:"ready",createdAt:"",updatedAt:""},defaults:settings,hasMore:false,lanes:[{id:"a",projectId:"p",name:"Main",paused:false,maxConcurrency:2,position:1024,createdAt:""},{id:"b",projectId:"p",name:"Parallel",paused:false,maxConcurrency:2,position:2048,createdAt:""}],items:[make("first"),make("done",{state:"completed",phase:"completed",outcome:"completed",leadSessionId:"lead-done"})]};
 mocks.get.mockImplementation(async()=>({data}));for(const fn of [mocks.post,mocks.put,mocks.delete])fn.mockResolvedValue({data:{ok:true}});
});
afterEach(()=>{cleanup();mocks.history.destroy();vi.restoreAllMocks();useWorkQueueDraftStore.setState({clearDraft:originalClearDraft});});
async function setup(hostId="host",projectId="p",navigation:BackNavigation|"history"|null=null,cache=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}})){const queue=<WorkQueue hostId={hostId} projectId={projectId}/>;render(<QueryClientProvider client={cache}>{navigation==="history"?<ThinBackNavigation>{queue}</ThinBackNavigation>:<BackNavigationContext.Provider value={navigation}>{queue}</BackNavigationContext.Provider>}</QueryClientProvider>);await screen.findByRole("region",{name:"Project work queue"});return userEvent.setup();}
it("shows the matching run ending without implying queue completion",async()=>{
 data.queue.running=true;
 data.items=[make("active",{state:"in_progress",phase:"running",leadSessionId:"lead",workflowRef:"team.reader@2"})];
 const reason="The readers found no evidence for an answer. No briefing was written.";
 const run={item:"active",run:"one",steps:[],active:false,currentEpoch:true,lifecycle:"open",outcome:"insufficient",exit:{location:{node:"$/1"},outcome:"insufficient",reason,guidance:"Check the gaps."}};
 mocks.get.mockImplementation(async(path:string)=>({data:path.endsWith("/workflow/run")?run:data}));
 await setup();
 const card=screen.getByRole("button",{name:data.items[0].promptPreview}).closest("article")!;
 await waitFor(()=>expect(card).toHaveTextContent(reason));
 expect(card).toHaveTextContent("Check the gaps.");
 expect(card).not.toHaveTextContent(/Working|Completed|Monitoring task/);
 expect(within(card).getByRole("link",{name:"Open task"})).toBeVisible();
});
it("shows one page header and keeps queue actions out of the open editor",async()=>{
 const user=await setup();
 const queue=screen.getByRole("heading",{name:"Work queue"});
 expect(queue.closest("header")).toHaveClass("center-panel-titlebar");
 expect(queue.closest("header")).not.toHaveTextContent("One task at a time");
 await user.click(screen.getByRole("button",{name:"Work item"}));
 expect(queue).not.toBeVisible();
 expect(screen.queryByRole("button",{name:"Start queue"})).toBeNull();
 expect(screen.queryByRole("button",{name:/Completed items/})).toBeNull();
 const editor=within(screen.getByRole("dialog",{name:"New work item"}));
 expect(editor.getByRole("heading",{name:"New work item"}).closest("header")).toHaveClass("center-panel-titlebar");
 expect(editor.getByRole("textbox",{name:"Work item title"})).toHaveFocus();
 await user.click(editor.getByRole("button",{name:"Close work item"}));
 expect(queue).toBeVisible();
});
it("orders active work before pending work and explains stop/cancel phases",()=>{
 const active=make("active",{state:"in_progress",phase:"running",position:4000});expect(orderedQueueItems([make("later",{position:2000}),active,make("first")],"a").map(i=>i.id)).toEqual(["active","first","later"]);
 expect(workQueuePhase(active,false)).toBe("Stopping");expect(workQueuePhase({...active,phase:"paused"},false)).toBe("Paused");expect(workQueuePhase({...active,cancelRequested:true},true)).toBe("Cancelling");
});
it("starts only through the daemon with the displayed queue revision",async()=>{const user=await setup();await user.click(screen.getByRole("button",{name:"Start queue"}));expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue",expect.objectContaining({params:{path:{projectId:"p"}},body:{running:true,revision:3}}));});
it("confirms stopping running work without deleting tasks",async()=>{
 data.queue.running=true;data.items=[make("active",{state:"in_progress",phase:"running",leadSessionId:"lead"})];const user=await setup();await user.click(screen.getByRole("button",{name:"Stop queue"}));const confirm=screen.getByRole("alertdialog",{name:"Stop work queue?"});expect(mocks.put).not.toHaveBeenCalled();await user.click(within(confirm).getByRole("button",{name:"Confirm"}));expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:{running:false,revision:3}}));expect(mocks.delete).not.toHaveBeenCalled();
});
it("opens completed history in a dialog and preserves task links",async()=>{await setup();const summary=screen.getByRole("button",{name:"Completed items, 1"});expect(screen.queryByRole("link",{name:"Open task"})).not.toBeInTheDocument();fireEvent.click(summary);expect(screen.getByRole("link",{name:"Open task"})).toHaveAttribute("href","#task/lead-done");});
it.each(["pending","in_progress","completed"] as const)("shows saved auto review and merge choices independently on %s cards",async(state)=>{
 data.queue.running=true;
 data.items=[{autoReview:true,autoMerge:true},{autoReview:true,autoMerge:false},{autoReview:false,autoMerge:true},{autoReview:false,autoMerge:false}].map((choices,index)=>make(`choice-${index}`,{...choices,state,phase:state==="in_progress"?"running":state}));
 await setup();
 if(state==="completed")fireEvent.click(screen.getByRole("button",{name:"Completed items, 4"}));
 for(const item of data.items){
  const card=within(screen.getByRole("button",{name:item.promptPreview}).closest("article")!);
  if(item.autoReview)expect(card.getByText("Auto review",{exact:true})).toBeVisible();
  else expect(card.queryByText("Auto review",{exact:true})).not.toBeInTheDocument();
  if(item.autoMerge)expect(card.getByText("Auto merge",{exact:true})).toBeVisible();
  else expect(card.queryByText("Auto merge",{exact:true})).not.toBeInTheDocument();
 }
});
it("shows saved lead effort and all reviewers, with full details on hover",async()=>{
 data.items=[make("configured",{reviewer:{harness:"codex",agentConfig:{model:"gpt-review",effort:"high"}},additionalReviewers:[{harness:"claude-code",agentConfig:{model:"opus",effort:"max"}}]})];
 await setup();
 const card=within(screen.getByRole("article"));
 expect(card.getByTitle("Lead: OpenCode · local/deepseek · max")).toHaveTextContent("OpenCode · local/deepseek · max");
 const reviewers=card.getByTitle("Reviewers (primary first): Codex · gpt-review · high; Claude Code · opus · max");
 expect(within(reviewers).getByRole("img",{name:"codex"})).toBeVisible();
 expect(within(reviewers).getByRole("img",{name:"claude-code"})).toBeVisible();
 expect(within(reviewers).getByText("gpt-review · high")).toBeVisible();
 expect(within(reviewers).getByText("opus · max")).toBeVisible();
 expect(reviewers).not.toHaveTextContent(/Codex|Claude Code/);
 expect(card.queryByText(/sonnet/)).not.toBeInTheDocument();
});
it("names routed models on lead and reviewer rows and their tooltips",async()=>{
 const agentConfig={model:'["litellm","deepseek-v4.1-flash"]',effort:"max"};
 data.items=[make("routed",{lead:{agent:"deepseek-harness",agentConfig},reviewer:{harness:"deepseek-harness",agentConfig}})];
 await setup();
 const summary="DeepSeek · DeepSeek V4.1 Flash (LiteLLM) · max";
 expect(screen.getByTitle("Lead: "+summary)).toHaveTextContent(summary);
 expect(screen.getByTitle("Reviewers (primary first): "+summary)).toHaveTextContent("DeepSeek V4.1 Flash (LiteLLM) · max");
});
it("omits disabled reviewers and missing model or effort values",async()=>{
 data.items=[make("mode-only",{lead:{agent:"codex"},autoReview:false})];
 await setup();
 expect(screen.getByTitle("Lead: Codex")).toHaveTextContent("Codex");
 expect(screen.queryByText(/^Review:/)).not.toBeInTheDocument();
});
it("keeps saved lead and automation details when the daemon omits reviewer metadata",async()=>{
 const {reviewer: _reviewer,...item}=make("no-reviewer",{autoMerge:true});
 mocks.get.mockResolvedValueOnce({data:{...data,items:[item]}});
 await setup();
 const card=within(screen.getByRole("article"));
 expect(card.getByTitle("Lead: OpenCode · local/deepseek · max")).toHaveTextContent("OpenCode · local/deepseek · max");
 expect(card.getByText("Auto review",{exact:true})).toBeVisible();
 expect(card.getByText("Auto merge",{exact:true})).toBeVisible();
 expect(card.queryByText(/^Review:/)).not.toBeInTheDocument();
 expect(card.queryByText(/sonnet/)).not.toBeInTheDocument();
});
it("creates a saved prompt with explicit frozen settings and a stable retry ID",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));const dialog=screen.getByRole("dialog",{name:"New work item"});expect(within(dialog).getByRole("button",{name:"Add to queue"})).toBeDisabled();await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(within(dialog).getByRole("textbox",{name:"Work item prompt"}),"Fix cancellation");mocks.post.mockResolvedValueOnce({error:{message:"The queue changed. Refresh and try again."}});await user.click(within(dialog).getByRole("button",{name:"Add to queue"}));await within(dialog).findByText("The queue changed. Refresh and try again.");await user.click(within(dialog).getByRole("button",{name:"Add to queue"}));expect(mocks.post).toHaveBeenCalledTimes(2);const first=mocks.post.mock.calls[0][1].body;expect(first).toMatchObject({prompt:"Fix cancellation",laneId:"a",settings:{...settings,autoMerge:true},clientRequestId:expect.any(String)});expect(mocks.post.mock.calls[1][1].body.clientRequestId).toBe(first.clientRequestId);
});
it("shows a queue load error from the host",async()=>{mocks.get.mockResolvedValue({error:{message:"not implemented"},response:{status:501}});const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});render(<QueryClientProvider client={cache}><WorkQueue hostId="old" projectId="p"/></QueryClientProvider>);expect(await screen.findByRole("alert")).toHaveTextContent("not implemented");});

it("waits for host reconnection before constructing its API client",async()=>{
 mocks.connected=false;const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});const tree=()=> <QueryClientProvider client={cache}><WorkQueue hostId="reconnecting" projectId="p"/></QueryClientProvider>;const view=render(tree());expect(screen.getByText("Loading work queue…")).toBeVisible();expect(mocks.get).not.toHaveBeenCalled();mocks.connected=true;view.rerender(tree());expect(await screen.findByRole("heading",{name:/Work queue/})).toBeVisible();
});

it("uses explicit project defaults when automatic review and merge are off",async()=>{
 data.defaults={...settings,autoReview:false,autoMerge:false};
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 expect(dialog.getByRole("checkbox",{name:"Automatic review"})).not.toBeChecked();
 const option=dialog.getByRole("checkbox",{name:"Auto merge"});expect(option).not.toBeChecked();
 expect(dialog.getByText("Squash merge when ready. Keep this lane occupied until all PRs are merged.")).toBeVisible();
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Implement and merge");await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[0][1].body.settings).toMatchObject({...settings,autoReview:false,autoMerge:false});
 expect(data.defaults).toEqual({...settings,autoReview:false,autoMerge:false});
});
it("allows both automatic defaults to be disabled for a new item",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 await user.click(dialog.getByRole("checkbox",{name:"Automatic review"}));await user.click(dialog.getByRole("checkbox",{name:"Auto merge"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Implement with manual review and merge");await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[0][1].body.settings).toEqual({...settings,workflowRef:"ao.implementation@1",autoReview:false,autoMerge:false});
});
it.each([{autoReview:false,autoMerge:false},{autoReview:true,autoMerge:true},{autoReview:false}])("preserves and edits a pending item's saved choices: %j",async(saved)=>{
 const item={...make("first"),prompt:"Saved brief",settings:{...settings,...saved,autoMerge:saved.autoMerge},revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));const review=dialog.getByRole("checkbox",{name:"Automatic review"});if(saved.autoReview)expect(review).toBeChecked();else expect(review).not.toBeChecked();
 const option=dialog.getByRole("checkbox",{name:"Auto merge"});if(saved.autoMerge)expect(option).toBeChecked();else expect(option).not.toBeChecked();await user.click(review);await user.click(option);await user.click(dialog.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({revision:7,settings:{...settings,workflowRef:"ao.implementation@1",autoReview:!saved.autoReview,autoMerge:!saved.autoMerge}})}));
 expect(mocks.post).not.toHaveBeenCalled();
});
it("labels completed automatic work as Merged while retaining cancellation labels",()=>{
 expect(workQueuePhase(make("merged",{state:"completed",phase:"completed",outcome:"completed",autoMerge:true}),true)).toBe("Merged");
 expect(workQueuePhase(make("cancelled",{state:"completed",phase:"completed",outcome:"cancelled",autoMerge:true}),true)).toBe("Cancelled");
});

it("reopens the complete new-item draft after navigating away, without replacing its launch settings",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const prompt="Fix cancellation\nKeep the saved context. ";
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Draft title");
 await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),prompt);
 await user.selectOptions(screen.getByRole("combobox",{name:"Work item lane"}),"b");
 await user.selectOptions(screen.getByRole("combobox",{name:"Lead interface"}),"tui");
 await user.click(screen.getByRole("checkbox",{name:"Automatic review"}));
 await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));
 await user.click(screen.getByRole("checkbox",{name:"Parallelisable"}));
 cleanup();data.defaults={...settings,lead:{agent:"codex",agentConfig:{model:"different"}}};
 await setup();
 const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 expect(dialog.getByRole("textbox",{name:"Work item title"})).toHaveValue("Draft title");
 expect(dialog.getByRole("textbox",{name:"Work item prompt"})).toHaveValue(prompt);
 expect(dialog.getByRole("combobox",{name:"Work item lane"})).toHaveValue("b");
 expect(dialog.getByRole("combobox",{name:"Lead interface"})).toHaveValue("tui");
 expect(dialog.getByRole("checkbox",{name:"Automatic review"})).not.toBeChecked();
 expect(dialog.getByRole("checkbox",{name:"Auto merge"})).not.toBeChecked();
 expect(dialog.getByRole("checkbox",{name:"Parallelisable"})).toBeChecked();
 expect(mocks.post).not.toHaveBeenCalled();
 await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[0][1].body).toMatchObject({title:"Draft title",prompt,laneId:"b",parallelisable:true,settings:{...settings,mode:"tui",autoReview:false,autoMerge:false}});
 await waitFor(()=>expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
 cleanup();await setup();expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

it("keeps drafts separate by both host and project",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Original project draft");
 for(const [host,project] of [["other-host","p"],["host","other-project"]]){
  cleanup();await setup(host,project);expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button",{name:"Work item"}));
  expect(screen.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("");
  await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),`${host}/${project}`);
 }
 cleanup();await setup();expect(screen.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("Original project draft");
 cleanup();await setup("other-host","p");expect(screen.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("other-host/p");
});

it.each(["Cancel","Close work item","Escape"])("discards a draft through %s, including after returning to the queue",async action=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Discard this draft");
 if(action==="Escape")await user.keyboard("{Escape}");else await user.click(screen.getByRole("button",{name:action}));
 cleanup();await setup();expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
 await user.click(screen.getByRole("button",{name:"Work item"}));expect(screen.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("");
 expect(mocks.post).not.toHaveBeenCalled();
});

it("retains the retry ID after a failed submission and navigation",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Retry this exact item");
 mocks.post.mockResolvedValueOnce({error:{message:"Try again"}});
 await user.click(screen.getByRole("button",{name:"Add to queue"}));await screen.findByText("Try again");
 const first=mocks.post.mock.calls[0][1].body;
 cleanup();await setup();await user.click(screen.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[1][1].body).toEqual(first);
 await waitFor(()=>expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});


it.each(["success","failure"])("locks the restored draft until its pending submission settles: %s",async outcome=>{
 let finish!:(value:unknown)=>void;
 mocks.post.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve;}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Save while away");
 await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Save while away");
 await user.click(screen.getByRole("button",{name:"Add to queue"}));
 const submitted=mocks.post.mock.calls[0][1].body;
 cleanup();await setup();
 const prompt=screen.getByRole("textbox",{name:"Work item prompt"});
 expect(prompt).toHaveValue("Save while away");
 await user.type(prompt," unsent edit");
 await user.selectOptions(screen.getByRole("combobox",{name:"Work item lane"}),"b");
 await user.selectOptions(screen.getByRole("combobox",{name:"Lead interface"}),"tui");
 await user.click(screen.getByRole("checkbox",{name:"Automatic review"}));
 await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));
 expect(prompt).toHaveValue(submitted.prompt);
 expect(prompt).toHaveAttribute("readonly");
 expect(screen.getByRole("textbox",{name:"Work item title"})).toBeDisabled();
 expect(screen.getByRole("combobox",{name:"Work item lane"})).toHaveValue(submitted.laneId);
 expect(screen.getByRole("combobox",{name:"Work item lane"})).toBeDisabled();
 expect(screen.getByRole("combobox",{name:"Lead interface"})).toHaveValue(submitted.settings.mode);
 expect(screen.getByRole("combobox",{name:"Lead interface"})).toBeDisabled();
 expect(screen.getByRole("checkbox",{name:"Automatic review"})).toBeChecked();
 expect(screen.getByRole("checkbox",{name:"Automatic review"})).toBeDisabled();
 expect(screen.getByRole("checkbox",{name:"Auto merge"})).toBeChecked();
 expect(screen.getByRole("checkbox",{name:"Auto merge"})).toBeDisabled();
 expect(screen.getByRole("button",{name:"Add to queue"})).toBeDisabled();
 expect(screen.getByRole("button",{name:"Cancel"})).toBeDisabled();
 expect(screen.getByRole("button",{name:"Close work item"})).toBeDisabled();
 await user.keyboard("{Escape}");expect(screen.getByRole("dialog",{name:"New work item"})).toBeVisible();
 expect(mocks.post).toHaveBeenCalledTimes(1);
 await act(async()=>finish(outcome==="success"?{data:{}}:{error:{message:"Submission failed"}}));
 if(outcome==="success"){
  await waitFor(()=>expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  cleanup();await setup();expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
 }else{
  await screen.findByText("Submission failed");
  expect(prompt).not.toHaveAttribute("readonly");
  expect(screen.getByRole("button",{name:"Add to queue"})).toBeEnabled();
  cleanup();await setup();await screen.findByText("Submission failed");
  await user.click(screen.getByRole("button",{name:"Add to queue"}));
  expect(mocks.post.mock.calls[1][1].body).toEqual(submitted);
  await waitFor(()=>expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
 }
});

it("shows a title above the full prompt preview while keeping untitled cards readable",async()=>{
 data.items=[make("titled",{title:"Cancel safely",promptPreview:"Keep all task history intact."}),make("untitled")];
 await setup();
 const card=screen.getByText("Cancel safely").closest("article")!;
 expect(within(card).getByRole("button",{name:"Cancel safely Keep all task history intact."})).toBeVisible();
 expect(within(card).getByRole("button",{name:"Work item options: Cancel safely"})).toBeVisible();
 expect(screen.getByRole("button",{name:"Implement untitled"})).toBeVisible();
});
it("saves a required trimmed title independently of the prompt",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 const title=dialog.getByRole("textbox",{name:"Work item title"});expect(title).toHaveAttribute("maxlength","120");
 await user.type(title,"  Cancel safely  ");expect(dialog.getByRole("button",{name:"Add to queue"})).toBeDisabled();
 await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Keep all task history intact.");
 await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({title:"Cancel safely",prompt:"Keep all task history intact."})}));
});
it("loads and edits a pending title, including clearing it",async()=>{
 const item={...make("first"),title:"Original title",prompt:"Saved brief",settings,revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));
 const title=dialog.getByRole("textbox",{name:"Work item title"});expect(title).toHaveValue("Original title");
 await user.clear(title);await user.click(dialog.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({title:undefined,prompt:"Saved brief",revision:7})}));
});
it("retains admitted titles as read-only saved launch data",async()=>{
 const item={...make("active",{state:"in_progress",phase:"running"}),title:"Frozen title",prompt:"Saved brief",settings};
 data.items=[{...item,promptPreview:"Saved brief"}];
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByText("Frozen title"));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));
 expect(dialog.getByRole("textbox",{name:"Work item title"})).toHaveValue("Frozen title");
 expect(dialog.getByRole("textbox",{name:"Work item title"})).toHaveAttribute("readonly");
 expect(dialog.queryByRole("button",{name:"Save changes"})).toBeNull();
});

it("labels saved drafts separately from runnable pending items",async()=>{
 data.items=[make("draft",{draft:true}),make("pending")];
 await setup();
 expect(workQueuePhase(data.items[0],true)).toBe("Draft");
 expect(screen.getByText("1 draft")).toBeVisible();
 expect(screen.getByText("1 pending")).toBeVisible();
 expect(within(screen.getByRole("button",{name:"Implement draft"}).closest("article")!).getByText("Draft")).toBeVisible();
});
it("saves a Draft after navigation and retains its flag and identity on retry",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Plan before starting");
 await user.click(screen.getByRole("checkbox",{name:"Draft"}));
 cleanup();await setup();
 expect(screen.getByRole("checkbox",{name:"Draft"})).toBeChecked();
 mocks.post.mockResolvedValueOnce({error:{message:"Try again"}});
 await user.click(screen.getByRole("button",{name:"Save draft"}));
 await screen.findByRole("alert");
 await user.click(screen.getByRole("button",{name:"Save draft"}));
 expect(mocks.post).toHaveBeenCalledTimes(2);
 const first=mocks.post.mock.calls[0][1].body;
 expect(first).toMatchObject({draft:true,prompt:"Plan before starting"});
 expect(mocks.post.mock.calls[1][1].body).toEqual(first);
});
it.each([true,false])("edits a pending item's saved Draft choice from %s",async(saved)=>{
 const item={...make("first"),draft:saved,prompt:"Saved brief",settings,revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const option=screen.getByRole("checkbox",{name:"Draft"});
 if(saved)expect(option).toBeChecked();else expect(option).not.toBeChecked();
 await user.click(option);await user.click(screen.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({draft:!saved,revision:7})}));
});
it.each(["in_progress","completed"] as const)("keeps Draft immutable on %s items",async(state)=>{
 const item={...make("first",{state,phase:state==="in_progress"?"running":"completed"}),prompt:"Saved brief",settings};
 data.items=[item];mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();if(state==="completed")fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 expect(screen.getByRole("checkbox",{name:"Draft"})).toBeDisabled();
 expect(screen.queryByRole("button",{name:"Save changes"})).not.toBeInTheDocument();
});
it.each([true,false])("toggles Draft %s through a revision-fenced card action",async(saved)=>{
data.items=[make("first",{draft:saved,revision:7})];
 const item={...data.items[0],title:"Preserve title",prompt:"Complete saved brief",settings};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item options: Implement first"}));
 await user.click(screen.getByRole("menuitem",{name:saved?"Mark as pending":"Mark as draft"}));
 if(saved){
 const editor=within(await screen.findByRole("dialog",{name:"Work item"}));
 await waitFor(()=>expect(editor.getByRole("button",{name:"Save changes"})).toBeEnabled());
 await user.click(editor.getByRole("button",{name:"Save changes"}));
 expect(mocks.put.mock.calls[0][1].body).toMatchObject({revision:7,draft:false,workflowReaderKey:"checked",settings:{workflowRef:"ao.implementation@1"}});
 return;
 }
 await waitFor(()=>expect(mocks.put).toHaveBeenCalled());
 expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{projectId:"p",itemId:"first"}},body:{title:item.title,prompt:item.prompt,laneId:item.laneId,settings,draft:!saved,revision:7}});
});
it("shows a concurrent admission error instead of claiming Draft changed",async()=>{
 const item={...data.items[0],prompt:"Saved brief",settings,revision:2};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 mocks.put.mockResolvedValue({error:{message:"The queue changed. Refresh and try again."}});
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item options: Implement first"}));
 await user.click(screen.getByRole("menuitem",{name:"Mark as draft"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("The queue changed.");
 expect(mocks.put.mock.calls[0][1].body.revision).toBe(1);
 expect(data.items[0].draft).toBeUndefined();
});

it("picks, removes and saves attachment bytes with their original names",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Use the attached specification");
 await user.upload(dialog.getByLabelText("Work item attachments"),[new File(["spec"],"brief.txt",{type:"text/plain"}),new File(["ignore"],"remove.txt",{type:"text/plain"})]);
 await waitFor(()=>expect(dialog.getByRole("button",{name:"Remove brief.txt"})).toBeVisible());
 await user.click(await dialog.findByRole("button",{name:"Remove remove.txt"}));
 await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[0][1]).toMatchObject({headers:{"X-AO-Attachment-Upload":"1"},body:{attachments:[{name:"brief.txt",mimeType:"text/plain",data:"c3BlYw=="}]}});
});
it("pastes and drops files and preserves them across queue navigation",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const prompt=screen.getByRole("textbox",{name:"Work item prompt"});
 fireEvent.paste(prompt,{clipboardData:{files:[new File(["paste"],"paste.txt",{type:"text/plain"})]}});
 await screen.findByRole("button",{name:"Remove paste.txt"});
 fireEvent.drop(prompt,{dataTransfer:{files:[new File(["drop"],"drop.txt",{type:"text/plain"})]}});
 await screen.findByRole("button",{name:"Remove drop.txt"});
 cleanup();await setup();
 expect(screen.getByRole("button",{name:"Remove paste.txt"})).toBeVisible();expect(screen.getByRole("button",{name:"Remove drop.txt"})).toBeVisible();
});
it("preserves saved references on edits and sends an empty list when removed",async()=>{
 const item={...make("first"),prompt:"Implement first",settings,attachments:[{path:"attachment-saved.txt",name:"spec.txt",mimeType:"text/plain",bytes:4}]};
 const user=await setup();mocks.get.mockImplementation(async(path:string)=>({data:path.endsWith("/{itemId}")?{item}:data}));
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 await screen.findByRole("button",{name:"Remove spec.txt"});await user.click(screen.getByRole("button",{name:"Save changes"}));
 expect(mocks.put.mock.calls[0][1].body.attachments).toEqual([{path:"attachment-saved.txt"}]);
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 await user.click(await screen.findByRole("button",{name:"Remove spec.txt"}));await user.click(screen.getByRole("button",{name:"Save changes"}));
 expect(mocks.put.mock.calls[1][1].body.attachments).toEqual([]);
});
it("blocks unsupported SVG files",async()=>{
const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.upload(screen.getByLabelText("Work item attachments"),new File(["<svg/>"],"unsafe.svg",{type:"image/svg+xml"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("SVG files are not supported");expect(screen.queryByRole("button",{name:"Remove unsafe.svg"})).not.toBeInTheDocument();
});


it("offers exactly four categories and retains the selection across navigation and retries",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const select=screen.getByRole("combobox",{name:"Work item category"});
 expect(within(select).getAllByRole("option").map(option=>option.textContent)).toEqual(["Feature","Bug","Chore","Other"]);
 expect(select).toHaveValue("other");
 await user.selectOptions(select,"feature");
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Categorize saved work");
 cleanup();await setup();
 expect(screen.getByRole("combobox",{name:"Work item category"})).toHaveValue("feature");
 mocks.post.mockResolvedValueOnce({error:{message:"Try again"}});
 await user.click(screen.getByRole("button",{name:"Add to queue"}));
 await screen.findByRole("alert");
 await user.click(screen.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post).toHaveBeenCalledTimes(2);
 expect(mocks.post.mock.calls[0][1].body.category).toBe("feature");
 expect(mocks.post.mock.calls[1][1].body).toEqual(mocks.post.mock.calls[0][1].body);
});
it("shows categories on draft, pending, active and completed cards and defaults uncategorized items to Other",async()=>{
 data.items=[make("feature",{category:"feature",draft:true}),make("bug",{category:"bug"}),make("chore",{category:"chore",state:"in_progress",phase:"running"}),make("other",{category:"other",state:"completed",phase:"completed"}),make("legacy")];
 await setup();
 for(const category of ["Feature","Bug","Chore"])expect(screen.getByLabelText(`Category: ${category}`)).toBeVisible();
 expect(screen.getAllByLabelText("Category: Other")).toHaveLength(1);
 fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 expect(within(screen.getByRole("dialog",{name:"Completed items"})).getByLabelText("Category: Other")).toBeVisible();
});
it("edits a saved pending category with its revision",async()=>{
 const item={...make("first",{category:"bug",revision:7}),prompt:"Saved brief",settings};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const select=screen.getByRole("combobox",{name:"Work item category"});expect(select).toHaveValue("bug");
 await user.selectOptions(select,"chore");await user.click(screen.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({category:"chore",revision:7})}));
});
it.each(["in_progress","completed"] as const)("displays the saved category without allowing edits on %s items",async(state)=>{
 const item={...make("first",{category:"feature",state,phase:state==="in_progress"?"running":"completed"}),prompt:"Saved brief",settings};
 data.items=[item];mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();if(state==="completed")fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 const select=screen.getByRole("combobox",{name:"Work item category"});expect(select).toBeDisabled();expect(select).toHaveValue("feature");
 expect(screen.queryByRole("button",{name:"Save changes"})).not.toBeInTheDocument();
});

it("shows agent provenance and a transcript link on the board and in item details",async()=>{
 const raisedByAgent={sessionId:"discovery-agent",name:"Discovery agent"};
 const item={...make("proposal",{draft:true,raisedByAgent}),prompt:"Investigate reconnect",settings};
 data.items=[make("proposal",{draft:true,raisedByAgent})];
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();
 expect(screen.getByText(/Raised by agent/)).toBeVisible();
 expect(screen.getByRole("link",{name:"Discovery agent"})).toHaveAttribute("href","#task/discovery-agent");
 await user.click(screen.getByRole("button",{name:"Implement proposal"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));
 expect(dialog.getByText(/Raised by agent/)).toBeVisible();
 expect(dialog.getByRole("link",{name:"Discovery agent"})).toHaveAttribute("href","#task/discovery-agent");
 await user.click(dialog.getByRole("button",{name:"Save changes"}));
 expect(mocks.put.mock.calls[0][1].body).not.toHaveProperty("raisedByAgent");
});

function backFixture() {
 let dismiss: (()=>void)|undefined;
 const navigation:BackNavigation={
  register(callback){dismiss=callback;return()=>{dismiss=undefined;};},
  dismiss(){if(!dismiss)return false;dismiss();return true;},
  hasLayers:()=>Boolean(dismiss),subscribe:()=>()=>{},
 };
 return {navigation,back:()=>{act(()=>{expect(navigation.dismiss()).toBe(true);});}};
}
it("closes saved work-item details through Back without changing the saved item",async()=>{
 const item={...make("first"),prompt:"Saved brief",settings,revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const {navigation,back}=backFixture();const user=await setup("host","p",navigation);
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 await waitFor(()=>expect(screen.getByRole("button",{name:"Save changes"})).toBeEnabled());
 back();expect(screen.queryByRole("dialog")).toBeNull();
 expect(screen.getByRole("heading",{name:/Work queue/})).toBeVisible();
 expect(mocks.put).not.toHaveBeenCalled();expect(mocks.delete).not.toHaveBeenCalled();
 expect(navigation.hasLayers()).toBe(false);
});
it("keeps a submitting work item open when Back is pressed",async()=>{
 let finish!: (result:unknown)=>void;
 mocks.post.mockReturnValueOnce(new Promise(resolve=>{finish=resolve;}));
 const {navigation,back}=backFixture();const user=await setup("host","p",navigation);
 await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Keep this submission");
 await user.click(screen.getByRole("button",{name:"Add to queue"}));
 back();expect(screen.getByRole("dialog",{name:"New work item"})).toBeVisible();
 await act(async()=>{finish({data:{item:{}}});});
 await waitFor(()=>expect(screen.queryByRole("dialog")).toBeNull());
 expect(mocks.post).toHaveBeenCalledTimes(1);expect(navigation.hasLayers()).toBe(false);
});
it.each(["lane","confirmation"])("dismisses a queue %s through Back",async(kind)=>{
 const {navigation,back}=backFixture();const user=await setup("host","p",navigation);
 if(kind==="lane")await user.click(screen.getByRole("button",{name:"Lane"}));
 else {
  await user.click(screen.getByRole("button",{name:"Work item options: Implement first"}));
  await user.click(screen.getByRole("menuitem",{name:"Delete"}));
 }
 expect(screen.getByRole(kind==="lane"?"dialog":"alertdialog")).toBeVisible();
 back();expect(screen.queryByRole("dialog")).toBeNull();expect(screen.queryByRole("alertdialog")).toBeNull();
 expect(mocks.post).not.toHaveBeenCalled();expect(mocks.delete).not.toHaveBeenCalled();
});

it("preserves a focused macOS draft and its attachments for Option+Left, then closes on Cmd+[",async()=>{
 vi.spyOn(navigator,"platform","get").mockReturnValue("MacIntel");
 vi.spyOn(navigator,"userAgent","get").mockReturnValue("Macintosh");
 const clear=vi.spyOn(useWorkQueueDraftStore.getState(),"clearDraft");
 const purge=vi.spyOn(attachmentHooks,"purgeFileAttachments");
 const user=await setup("host","p","history");
 await user.click(screen.getByRole("button",{name:"Work item"}));
 const prompt=screen.getByRole("textbox",{name:"Work item prompt"}) as HTMLTextAreaElement;
 await user.type(prompt,"Keep the unfinished draft");
 await user.upload(screen.getByLabelText("Work item attachments"),new File(["spec"],"spec.txt",{type:"text/plain"}));
 await screen.findByRole("button",{name:"Remove spec.txt"});
 clear.mockClear();purge.mockClear();
 const saved=useWorkQueueDraftStore.getState().drafts[JSON.stringify(["host","p"])];
 prompt.focus();prompt.setSelectionRange(18,18);
 for(const modifiers of [{altKey:true},{altKey:true,metaKey:true}]){
  const key=new KeyboardEvent("keydown",{key:"ArrowLeft",...modifiers,bubbles:true,cancelable:true});
  fireEvent(prompt,key);
  expect(key.defaultPrevented).toBe(false);
  expect(prompt).toHaveFocus();expect(prompt).toHaveValue("Keep the unfinished draft");
  expect(screen.getByRole("button",{name:"Remove spec.txt"})).toBeVisible();
  expect(useWorkQueueDraftStore.getState().drafts[JSON.stringify(["host","p"])]).toEqual(saved);
  expect(clear).not.toHaveBeenCalled();expect(purge).not.toHaveBeenCalled();
 }
 fireEvent.keyDown(prompt,{key:"[",code:"BracketLeft",metaKey:true});
 expect(screen.queryByRole("dialog")).toBeNull();
 expect(clear).toHaveBeenCalledTimes(1);expect(purge).toHaveBeenCalledTimes(1);
 expect(useWorkQueueDraftStore.getState().drafts[JSON.stringify(["host","p"])]).toBeUndefined();
 expect(mocks.history.location.href).toBe("/queue");
});


it.each([false,true])("lets a person cancel a completed follow-up and retry failed stopping (cancelRequested=%s)",async(cancelRequested)=>{
 data.queue.running=true;
 data.items=[make("followup",{state:"completed",phase:"completed",outcome:"completed",autoMerge:true,leadSessionId:"retained-lead",error:"Manual intervention required: Follow-up stop failed. In Work queue, open Completed and choose Cancel follow-up.",canCancelFollowup:true,cancelRequested,revision:7})];
 const user=await setup();fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 const action=screen.getByRole("button",{name:"Cancel follow-up"});
 await user.click(action);
 const dialog=within(screen.getByRole("alertdialog",{name:"Cancel this follow-up?"}));
 expect(dialog.getByText(/previous successful outcome.*retained/i)).toBeVisible();
 expect(mocks.post).not.toHaveBeenCalled();
 await user.click(dialog.getByRole("button",{name:"Keep working"}));
 expect(mocks.post).not.toHaveBeenCalled();
 await user.click(screen.getByRole("button",{name:"Cancel follow-up"}));
 mocks.post.mockResolvedValueOnce({error:{message:"The queue changed. Refresh and try again."}});
 await user.click(within(screen.getByRole("alertdialog")).getByRole("button",{name:"Confirm"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("The queue changed. Refresh and try again.");
 expect(mocks.post).toHaveBeenCalledTimes(1);
 data.items=[{...data.items[0],revision:8}];
 mocks.get.mockResolvedValue({data});
 cleanup();await setup();fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 await user.click(screen.getByRole("button",{name:"Cancel follow-up"}));
 let complete!:()=>void;
 mocks.post.mockImplementationOnce(()=>new Promise(resolve=>{complete=()=>{data.items=[{...data.items[0],canCancelFollowup:false,cancelRequested:true}];resolve({data:{ok:true}});};}));
 await user.click(within(screen.getByRole("alertdialog")).getByRole("button",{name:"Confirm"}));
 expect(within(screen.getByRole("alertdialog")).getByRole("button",{name:"Confirm"})).toBeDisabled();
 expect(mocks.post).toHaveBeenLastCalledWith("/api/v1/projects/{projectId}/work-queue/items/{itemId}/cancel",{params:{path:{projectId:"p",itemId:"followup"}},body:{revision:8}});
 await act(async()=>complete());
 await waitFor(()=>expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
 expect(screen.queryByRole("button",{name:"Cancel follow-up"})).not.toBeInTheDocument();
 expect(screen.getByText("Needs attention",{exact:true})).toBeVisible();
 expect(mocks.post).not.toHaveBeenCalledWith(expect.stringContaining("/retry"),expect.anything());
 expect(mocks.delete).not.toHaveBeenCalled();
 cleanup();await setup();fireEvent.click(screen.getByRole("button",{name:"Completed items, 1"}));
 expect(screen.queryByRole("button",{name:"Cancel follow-up"})).not.toBeInTheDocument();
});
it("keeps ineligible completed work free of follow-up cancellation controls",async()=>{
 data.items=[make("merged",{state:"completed",phase:"completed",outcome:"completed",autoMerge:true,leadSessionId:"lead"}),make("cancelled",{state:"completed",phase:"completed",outcome:"cancelled",autoMerge:true}),make("manual-merge",{state:"completed",phase:"completed",outcome:"completed",autoMerge:false,error:"Previous failure"})];
 await setup();fireEvent.click(screen.getByRole("button",{name:"Completed items, 3"}));
 expect(screen.queryByRole("button",{name:"Cancel follow-up"})).not.toBeInTheDocument();
 expect(screen.queryByText("Retry",{exact:true})).not.toBeInTheDocument();
});

 it.each([false,true])("sets the explicit lane pause state while queue running=%s",async running=>{
  data.queue.running=running;
  const user=await setup();await user.click(screen.getByRole("button",{name:"Main options"}));
  await user.click(screen.getByRole("menuitem",{name:"Pause lane"}));
  expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}/paused",{params:{path:{projectId:"p",laneId:"a"}},body:{paused:true}});
  expect(mocks.post).not.toHaveBeenCalled();
 });
 it("shows paused lanes and resumes them without starting the project queue",async()=>{
  data.lanes[0].paused=true;
  const user=await setup();const lane=within(screen.getByRole("region",{name:"Main"}));
  expect(lane.getByText("Paused")).toBeVisible();
  expect(within(screen.getByRole("region",{name:"Parallel"})).queryByText("Paused")).toBeNull();
  await user.click(lane.getByRole("button",{name:"Main options"}));await user.click(screen.getByRole("menuitem",{name:"Resume lane"}));
  expect(mocks.put).toHaveBeenCalledTimes(1);
  expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}/paused",{params:{path:{projectId:"p",laneId:"a"}},body:{paused:false}});
 });
 it("keeps a rejected lane pause visible and reports the daemon error",async()=>{
  mocks.put.mockResolvedValueOnce({error:{message:"Lane could not be paused"}});
  const user=await setup();await user.click(screen.getByRole("button",{name:"Main options"}));await user.click(screen.getByRole("menuitem",{name:"Pause lane"}));
  expect(await screen.findByRole("alert")).toHaveTextContent("Lane could not be paused");
  expect(within(screen.getByRole("region",{name:"Main"})).queryByText("Paused")).toBeNull();
 });

it("creates a lane with the default max concurrency and edits it",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Lane"}));
 const dialog=within(screen.getByRole("dialog",{name:"New lane"}));
 expect(dialog.getByRole("spinbutton",{name:"Max concurrency"})).toHaveValue(2);
 await user.click(dialog.getByRole("button",{name:"Save"}));
 expect(mocks.post).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes",{params:{path:{projectId:"p"}},body:{name:"Lane 3",maxConcurrency:2}});
 await user.click(screen.getByRole("button",{name:"Main options"}));await user.click(screen.getByRole("menuitem",{name:"Edit lane"}));
 const edit=within(await screen.findByRole("dialog",{name:"Edit lane"}));
 const concurrency=edit.getByRole("spinbutton",{name:"Max concurrency"});
 expect(concurrency).toHaveValue(2);
 await user.clear(concurrency);await user.type(concurrency,"5");
 await user.click(edit.getByRole("button",{name:"Save"}));
 await waitFor(()=>expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}/concurrency",{params:{path:{projectId:"p",laneId:"a"}},body:{maxConcurrency:5}}));
});
it("does not raise a concurrently lowered lane limit while renaming",async()=>{
 const cache=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
 const user=await setup("host","p",null,cache);
 await user.click(screen.getByRole("button",{name:"Main options"}));
 await user.click(screen.getByRole("menuitem",{name:"Edit lane"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Edit lane"}));
 await user.clear(dialog.getByRole("textbox",{name:"Lane name"}));
 await user.type(dialog.getByRole("textbox",{name:"Lane name"}),"Renamed");
 data={...data,lanes:data.lanes.map((lane,index)=>index===0?{...lane,maxConcurrency:1}:lane)};
 await act(()=>cache.invalidateQueries({queryKey:workQueueKey("host","p")}));
 await waitFor(()=>expect(screen.getByText("max 1")).toBeVisible());
 expect(dialog.getByRole("spinbutton",{name:"Max concurrency"})).toHaveValue(2);
 await user.click(dialog.getByRole("button",{name:"Save"}));
 await waitFor(()=>expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{projectId:"p",laneId:"a"}},body:{name:"Renamed"}}));
 expect(mocks.put).not.toHaveBeenCalledWith(expect.stringContaining("/concurrency"),expect.anything());
});
it("flags a work item as parallelisable and shows the flag on its card",async()=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 const toggle=dialog.getByRole("checkbox",{name:"Parallelisable"});
 expect(toggle).not.toBeChecked();
 await user.click(toggle);
 await user.type(dialog.getByRole("textbox",{name:"Work item title"}),"Parallel work");
 await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Run alongside other work");
 await user.click(dialog.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post.mock.calls[0][1].body).toMatchObject({title:"Parallel work",parallelisable:true});
 cleanup();data.items=[make("parallel",{title:"Parallel work",parallelisable:true})];
 await setup();
 const card=within(screen.getByRole("article"));
 expect(card.getByText("Parallelisable",{exact:true})).toBeVisible();
});
it("keeps the parallelisable flag when editing a pending item",async()=>{
 const item={...make("first"),prompt:"Saved brief",parallelisable:true,revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));
 expect(dialog.getByRole("checkbox",{name:"Parallelisable"})).toBeChecked();
 await user.click(dialog.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({parallelisable:true,revision:7})}));
});
it("collects completed work across lanes, searches it and restores focus on Escape",async()=>{
 data.items=[make("old",{state:"completed",phase:"completed",laneId:"removed",completedAt:"2026-11-25T00:00:00Z"}),make("recent",{state:"completed",phase:"completed",laneId:"completed-system",completedAt:"2026-11-27T00:00:00Z"})];
 const user=await setup();
 expect(screen.queryByRole("button",{name:"Implement old"})).toBeNull();
 const link=screen.getByRole("button",{name:"Completed items, 2"});await user.click(link);
 const dialog=within(screen.getByRole("dialog",{name:"Completed items"}));
 expect(dialog.getAllByRole("button",{name:/Implement/}).map(button=>button.textContent)).toEqual(["Implement recent","Implement old"]);
 expect(dialog.queryByRole("button",{name:"Add work"})).toBeNull();
 await user.type(dialog.getByRole("textbox",{name:"Search completed items"}),"old");
 expect(dialog.queryByRole("button",{name:"Implement recent"})).toBeNull();
 expect(dialog.getByRole("button",{name:"Implement old"})).toBeVisible();
 await user.keyboard("{Escape}");
 expect(screen.queryByRole("dialog")).toBeNull();expect(link).toHaveFocus();
});
it("allows deleting a lane containing only completed history and excludes Completed from creation",async()=>{
 data.items=[make("done",{state:"completed",phase:"completed"})];
 const user=await setup();await user.click(screen.getByRole("button",{name:"Main options"}));
 await user.click(screen.getByRole("menuitem",{name:"Delete empty lane"}));
 await user.click(within(screen.getByRole("alertdialog")).getByRole("button",{name:"Confirm"}));
 expect(mocks.delete).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/lanes/{laneId}",{params:{path:{projectId:"p",laneId:"a"}}});
 await user.click(screen.getByRole("button",{name:"Work item"}));
 expect(within(screen.getByRole("combobox",{name:"Work item lane"})).getAllByRole("option").map(option=>option.textContent)).toEqual(["Main","Parallel"]);
});
it("shows empty completed history and dismisses it through Back",async()=>{
 data.items=[];const {navigation,back}=backFixture();const user=await setup("host","p",navigation);
 await user.click(screen.getByRole("button",{name:"Completed items, 0"}));
 expect(screen.getByText("No completed items")).toBeVisible();back();expect(screen.queryByRole("dialog")).toBeNull();
});

it.each([0, 50, null])("shows saved cost limit %s under work-item automation settings", async (maxCostUsd) => {
 data.items=[make("budget",{maxCostUsd,autoReview:true,autoMerge:true})];
 await setup();
 const card=within(screen.getByRole("article"));
 expect(card.getByText("Max cost",{exact:true})).toBeVisible();
 expect(card.getByText(maxCostUsd==null?"Unlimited":`$${maxCostUsd}`,{exact:true})).toBeVisible();
 expect(card.getByText("Auto merge",{exact:true})).toBeVisible();
});

it("opens a planning proposal by its saved item id without submitting or executing it",async()=>{
 const item={...make("proposal"),draft:true,prompt:"Explore cancellation options",settings:{...settings,taskType:"planning" as const,autoReview:false,autoMerge:false}};
 mocks.get.mockImplementation((path:string)=>Promise.resolve({data:path.endsWith("/items/{itemId}")?{item}:path==="/api/v1/task-types"?{types:[]}:data}));
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<QueryClientProvider client={cache}><WorkQueue hostId="proposal-host" projectId="p" initialItemId="proposal"/></QueryClientProvider>);
 await screen.findByRole("dialog",{name:"Work item"});
 expect(mocks.get).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/items/{itemId}",{params:{path:{projectId:"p",itemId:"proposal"}}});
 expect(screen.getByRole("textbox",{name:"Work item prompt"})).toHaveValue("Explore cancellation options");
 expect(mocks.post).not.toHaveBeenCalled();expect(mocks.put).not.toHaveBeenCalled();
 view.unmount();cache.clear();
});

it("shows blocking dependencies and reverse relationships on cards",async()=>{
 const dependency={id:"foundation",title:"Foundation",laneId:"b",state:"pending",draft:true};
 data.items=[make("dependent",{dependencies:[dependency]}),make("foundation",{title:"Foundation",laneId:"b",draft:true,dependents:[{id:"dependent",title:"Feature",laneId:"a",state:"pending"}]})];
 await setup();
 expect(screen.getByText("Waiting for dependencies")).toBeVisible();
 expect(screen.getByText(/Foundation \(Draft\)/)).toBeVisible();
 expect(screen.getByText(/Feature \(Pending\)/)).toBeVisible();
 expect(workQueuePhase(make("done-dependency",{dependencies:[{...dependency,draft:false,state:"completed",outcome:"completed"}]}),true)).toBe("Pending");
 expect(workQueuePhase(make("cancelled-dependency",{dependencies:[{...dependency,draft:false,state:"completed",outcome:"cancelled"}]}),true)).toBe("Waiting for dependencies");
});

it("saves dependencies from another lane and keeps them in an unsent draft",async()=>{
 data.items.push(make("cross-lane",{title:"Cross lane foundation",laneId:"b"}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const editor=within(screen.getByRole("dialog",{name:"New work item"}));
 const disclosure=editor.getByText("Dependencies",{exact:true}).closest("summary")!;
 expect(disclosure.parentElement).not.toHaveAttribute("open");
 await user.click(disclosure);
 await user.selectOptions(editor.getByRole("combobox",{name:"Add dependency"}),"cross-lane");
 await user.click(disclosure);
 expect(disclosure).toHaveTextContent("1 required");
 expect(useWorkQueueDraftStore.getState().drafts[JSON.stringify(["host","p"])].dependencyIds).toEqual(["cross-lane"]);
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"Test work");await user.type(editor.getByRole("textbox",{name:"Work item prompt"}),"Build on foundation");
 await user.click(editor.getByRole("button",{name:"Add to queue"}));
 expect(mocks.post).toHaveBeenCalledWith("/api/v1/projects/{projectId}/work-queue/items",expect.objectContaining({body:expect.objectContaining({dependencyIds:["cross-lane"]})}));
});

it("shows an agent draft's cross-lane prerequisite and keeps it on approval",async()=>{
 const dependency={id:"wq-a",title:"Foundation",laneId:"b",state:"pending",draft:true};
 const item={...make("first",{draft:true,raisedByAgent:{sessionId:"planner",name:"Planner"},dependencies:[dependency]}),prompt:"Saved brief",settings,dependencyIds:[dependency.id]};
 data.items=[item];
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const editor=within(await screen.findByRole("dialog",{name:"Work item"}));
 expect(editor.getByText("Depends on")).toBeVisible();
 expect(editor.getByText("Foundation · Draft")).toBeVisible();
 await user.click(editor.getByRole("checkbox",{name:"Draft"}));
 await user.click(editor.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({dependencyIds:["wq-a"],draft:false,revision:1})}));
});

it("retains dependencies outside the queue page and explicitly removes them",async()=>{
data.hasMore=true;
 const saved={...make("first"),prompt:"Implement first",settings,dependencyIds:["old"],dependencies:[{id:"old",title:"Older prerequisite",laneId:"history",state:"completed",outcome:"completed"}],dependents:[{id:"next",title:"Next work",laneId:"b",state:"pending"}]};
 mocks.get.mockImplementation(async(path:string)=>({data:path.endsWith("/{itemId}")?{item:saved}:data}));
 const user=await setup();await user.click(screen.getByRole("button",{name:"Implement first"}));
 const editor=within(screen.getByRole("dialog",{name:"Work item"}));
 expect(editor.getByText("Dependencies",{exact:true}).closest("details")).toHaveAttribute("open");
 expect(editor.getByText(/Older prerequisite · Completed/)).toBeVisible();
 expect(editor.getByText(/Next work \(Pending\)/)).toBeVisible();
 expect(within(editor.getByRole("combobox",{name:"Add dependency"})).queryByRole("option",{name:/Implement first/})).not.toBeInTheDocument();
 await user.click(editor.getByRole("button",{name:"Remove dependency Older prerequisite"}));
 await user.click(editor.getByRole("button",{name:"Save changes"}));
 expect(mocks.put).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({dependencyIds:[],revision:1})}));
});

 it.each([false,true])("requires a non-blank title for a new item (draft: %s)",async(isDraft)=>{
 const user=await setup();await user.click(screen.getByRole("button",{name:"Work item"}));
 const dialog=within(screen.getByRole("dialog",{name:"New work item"}));
 if(isDraft)await user.click(dialog.getByRole("checkbox",{name:"Draft"}));
 const title=dialog.getByRole("textbox",{name:"Work item title"});
 expect(title).toBeRequired();
 await user.type(dialog.getByRole("textbox",{name:"Work item prompt"}),"Implement the change");
 const save=dialog.getByRole("button",{name:isDraft?"Save draft":"Add to queue"});
 expect(save).toBeDisabled();
 await user.type(title,"   ");expect(save).toBeDisabled();
 await user.click(save);expect(mocks.post).not.toHaveBeenCalled();
 await user.type(title,"Named work");expect(save).toBeEnabled();
 await user.clear(title);expect(save).toBeDisabled();
 await user.type(title,"  Named work  ");await user.click(save);
 expect(mocks.post).toHaveBeenCalledWith(expect.any(String),expect.objectContaining({body:expect.objectContaining({title:"Named work",draft:isDraft})}));
});

it("blocks an update restart while an existing pending brief has unsaved edits", async () => {
 const item={...make("first"),prompt:"Saved brief",settings,revision:7};
 mocks.get.mockImplementation(async(path:string)=>({data:path.includes("/items/")?{item}:data}));
 const user=await setup();
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 const dialog=within(await screen.findByRole("dialog",{name:"Work item"}));
 const canRestart=()=>window.dispatchEvent(new Event("beforeunload",{cancelable:true}));
 expect(canRestart()).toBe(true);
 await user.type(dialog.getByRole("textbox",{name:"Work item prompt"})," with unsaved changes");
 expect(canRestart()).toBe(false);
 await user.click(dialog.getByRole("button",{name:"Save changes"}));
 await waitFor(()=>expect(canRestart()).toBe(true));
});

it("keeps the chosen group on a human draft without changing launch defaults",async()=>{
 mocks.get.mockImplementation(async(path:string)=>path.endsWith("/task-groups")?{data:{groups:[{id:"release",projectId:"p",name:"Release",revision:3}]}}:{data});
 const user=await setup();
 await user.click(screen.getByRole("button",{name:"Work item"}));
 await user.type(screen.getByRole("textbox",{name:"Work item title"}),"API changes");
 await user.type(screen.getByRole("textbox",{name:"Work item prompt"}),"Plan the route");
 await user.selectOptions(await screen.findByRole("combobox",{name:"Task group"}),"release");
 await user.click(screen.getByRole("checkbox",{name:"Draft"}));
 await user.click(screen.getByRole("button",{name:"Save draft"}));
 await waitFor(()=>expect(mocks.post).toHaveBeenCalledTimes(1));
 expect(mocks.post.mock.calls[0][1].body).toMatchObject({taskGroup:{id:"release",revision:3},draft:true});
 expect(mocks.post.mock.calls[0][1].body.settings).not.toHaveProperty("taskGroup");
});

it.each(["ao.implementation@1","team.build@1"])("shows an agent's proposed %s and lets a person change it before approval",async workflowRef=>{
 const item={...make("first",{draft:true,workflowRef,raisedByAgent:{sessionId:"planner",name:"Planner"}}),prompt:"Saved brief",settings:{...settings,taskType:"implementation",workflowRef,workflowSnapshot:"saved"}};
 data.items=[item];
 mocks.get.mockImplementation(async(path:string)=>{
  if(path==="/api/v1/task-types")return {data:{types:[{type:"implementation",workflowRefs:["ao.implementation@1"]}]}};
  if(path.endsWith("/workflows"))return {data:{launchInputs:true,launchChecks:true,examples:[],templates: [],replacement:"{}",definitions:[{ref:workflowRef,revision:0,published:true,taskType:"implementation",document:"{}",source:"{}"}]}};
  return {data:path.includes("/items/")?{item}:data};
 });
 const user=await setup();
 await user.click(screen.getByRole("button",{name:"Implement first"}));
 const editor=within(await screen.findByRole("dialog",{name:"Work item"}));
 const workflow=await editor.findByRole("button",{name:"Workflow"});
 expect(workflow).toHaveValue(workflowRef);
 expect(editor.getByRole("checkbox",{name:"Draft"})).toBeChecked();
 expect(mocks.put).not.toHaveBeenCalled();
 await pickWorkflow(user,workflow,"ao.implementation@1");
 await user.click(editor.getByRole("button",{name:"Save changes"}));
 const body=mocks.put.mock.calls[0][1].body;
 expect(body).toMatchObject({draft:true,revision:1,settings:{autoReview:true,autoMerge:true}});
 expect(body.settings.workflowRef).toBe("ao.implementation@1");
 expect(body.settings.workflowSnapshot).toBeUndefined();
});

it("protects the retained queue selection after navigating to the workflow library", async () => {
 const ref = "team.build@1";
 let archived = false;
 mocks.get.mockImplementation(async (path: string) => {
  if (path === "/api/v1/task-types") return { data: { types: [{ type: "implementation" }] } };
  if (!path.endsWith("/workflows")) return { data };
  const row = { ref, revision: 1, published: true, taskType: "implementation", document: "{}", source: "{}",
   family: { name: "Build", description: "", generation: 2, archived } };
  return { data: { management: true, contracts: [], examples: [], templates: [], replacement: "{}",
   definitions: archived ? [] : [row], archived: archived ? [row] : [] } };
 });
 const cache = new QueryClient();
 const user = await setup("host", "p", null, cache);
 await user.click(screen.getByRole("button", { name: "Work item" }));
 await pickWorkflow(user, await screen.findByRole("button", { name: "Workflow" }), ref);
 cleanup();
 expect(cache.getQueryCache().findAll({ queryKey: ["workflow-preview"], type: "active" })).toHaveLength(0);
 archived = true;
 mocks.post.mockResolvedValue({ data: { versions: 1, uses: [], uncertain: [] } });
 render(<QueryClientProvider client={cache}>
  <WorkflowLibrary hostId="host" host={{ hostId: "host", label: "host", url: "", status: "connected", revision: 1 }}
   workspaces={[{ id: "p", hostId: "host", name: "Project", path: "/", sessions: [] }]}
   loaded failed={false} onRetry={vi.fn()} onClose={vi.fn()} />
 </QueryClientProvider>);
 await user.click(await screen.findByRole("button", { name: "Archived" }));
 await user.click(screen.getByRole("button", { name: "Manage Archived " + ref }));
 await screen.findByText(/0 saved uses/);
 const remove = () => screen.getByRole("button", { name: "Delete permanently" });
 expect(remove()).toBeDisabled();
 expect(screen.getByText(/unsaved work item/i)).toBeVisible();
 const drafts = useWorkQueueDraftStore.getState().drafts;
 act(() => useWorkQueueDraftStore.setState({ drafts: {} }));
 await user.click(remove());
 act(() => useWorkQueueDraftStore.setState({ drafts }));
 expect(remove()).toBeDisabled();
});

it.each([9, 12])("retains a saved exact queue pin across catalogue refresh until an explicit change (v%s)", async version => {
	const cache = new QueryClient();
	const old = "team.design-first@9", latest = "team.design-first@12";
	const item = { ...make("first", { draft: true, workflowRef: old }), prompt: "Saved brief",
		settings: { ...settings, taskType: "implementation", workflowRef: old, workflowSnapshot: "saved" } };
	data.items = [item];
	const refs = [old];
	mocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/task-types") return { data: { types: [{ type: "implementation" }] } };
		if (path.endsWith("/workflows")) return { data: {
			launchChecks: true, launchInputs: true,
			definitions: refs.map(ref => ({ ref, published: true, taskType: "implementation", source: "{}" })),
		} };
		return { data: path.includes("/items/") ? { item } : data };
	});
	mocks.post.mockImplementation(async (_, {body}) => ({ data: { definition: body.definition, readerKey:"checked", maxTurns: 2, width: 1 } }));
	const user = await setup("host", "p", null, cache);
	await user.click(screen.getByRole("button", { name: "Implement first" }));
	const editor = within(await screen.findByRole("dialog", { name: "Work item" }));
	await editor.findByText(/2 initial turns/);
	refs.push(latest);
	await act(async () => { await cache.invalidateQueries({ queryKey: ["workflow-catalogue"] }); });
	await editor.findByText("v12 available");
	const picker = editor.getByRole("button", { name: "Workflow" });
	expect(picker).toHaveValue(old);
	await user.type(editor.getByLabelText("Work item title"), "Edited title");
	if (version === 12) {
		await user.click(picker);
		await user.click(screen.getByRole("button", { name: /team.design-first@12/ }));
	}
	const save = editor.getByRole("button", { name: "Save changes" });
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(save);
	const ref = version === 12 ? latest : old;
	expect(mocks.post.mock.calls.at(-1)![1].body.definition.ref).toBe(ref);
	expect(mocks.put.mock.calls[0][1].body).toMatchObject({
		draft: true, title: "Edited title", settings: { autoReview: true, autoMerge: true, workflowRef: ref },
	});
});

it("ranks queue delivery before grouping and keeps the pin when Auto merge changes", async () => {
	const old = "team.design-first@9", latest = "team.design-first@12";
	const item = { ...make("first", { draft: true, workflowRef: old }), prompt: "Saved brief",
		settings: { ...settings, taskType: "implementation", autoMerge: true, workflowRef: old, workflowSnapshot: "saved" } };
	data.items = [item];
	mocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/task-types") return { data: { types: [{ type: "implementation" }] } };
		if (path.endsWith("/workflows")) return { data: {
			launchChecks: true, launchInputs: true,
			definitions: [old, latest].map(ref => ({ ref, published: true, taskType: "implementation", source: "{}" })),
			calls: { [old]: {}, [latest]: { mergeIssue: "signals.merged: missing or incompatible offer" } },
		} };
		return { data: path.includes("/items/") ? { item } : data };
	});
	mocks.post.mockImplementation(async (_, {body}) => ({ data: { definition: body.definition, readerKey:"checked", maxTurns: 2, width: 1 } }));
	const user = await setup("host", "p");
	await user.click(screen.getByRole("button", { name: "Implement first" }));
	const editor = within(await screen.findByRole("dialog", { name: "Work item" }));
	await editor.findByText(/2 initial turns/);
	const picker = editor.getByRole("button", { name: "Workflow" });
	const merge = editor.getByRole("checkbox", { name: "Auto merge" });
	await user.click(picker);
	expect(screen.getByRole("button", { name: /team.design-first@9/ })).toBeEnabled();
	await user.click(screen.getByRole("button", { name: /Choose another version/ }));
	expect(screen.getByRole("button", { name: /team.design-first@12/ })).toBeDisabled();
	await user.keyboard("{Escape}{Escape}");
	await user.click(merge);
	expect(picker).toHaveValue(old);
	await editor.findByText("v12 available");
	await user.click(picker);
	await user.click(screen.getByRole("button", { name: /team.design-first@12/ }));
	await user.click(merge);
	expect(picker).toHaveValue(latest);
	expect(editor.getByText(/signals.merged/)).toBeVisible();
	expect(editor.getByRole("button", { name: "Save changes" })).toBeDisabled();
	await user.click(merge);
	await waitFor(() => expect(editor.getByRole("button", { name: "Save changes" })).toBeEnabled());
	expect(picker).toHaveValue(latest);
});

it("shows the Auto Merge blocker alongside the archived queue pin without replacing it", async () => {
	const ref = "team.design-first@9";
	const item = { ...make("first", { draft: true, workflowRef: ref }), prompt: "Saved brief",
		settings: { ...settings, taskType: "implementation", autoMerge: false, workflowRef: ref, workflowSnapshot: "saved" } };
	data.items = [item];
	mocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/task-types") return { data: { types: [{ type: "implementation" }] } };
		if (path.endsWith("/workflows")) return { data: {
			launchChecks: true, launchInputs: true,
			definitions: [], archived: [{ ref, published: true, taskType: "implementation", source: "{}",
				family: { archived: true, name: "Design first", description: "", generation: 3 } }],
			archivedCalls: { [ref]: { mergeIssue: "signals.merged: missing or incompatible offer" } },
		} };
		return { data: path.includes("/items/") ? { item } : data };
	});
	mocks.post.mockImplementation(async (_, {body}) => ({ data: { definition: body.definition, readerKey:"checked", maxTurns: 2, width: 1 } }));
	const user = await setup("host", "p");
	await user.click(screen.getByRole("button", { name: "Implement first" }));
	const editor = within(await screen.findByRole("dialog", { name: "Work item" }));
	await editor.findByText(/2 initial turns/);
	const picker = editor.getByRole("button", { name: "Workflow" });
	const merge = editor.getByRole("checkbox", { name: "Auto merge" });
	const save = editor.getByRole("button", { name: "Save changes" });
	expect(editor.getByText("Archived")).toBeVisible();
	await user.click(merge);
	expect(save).toBeDisabled();
	expect(picker).toHaveValue(ref);
	expect(editor.getByText(/Archived/)).toHaveTextContent(/Auto Merge.*signals.merged/);
	await user.click(merge);
	await waitFor(() => expect(save).toBeEnabled());
	expect(editor.getByText("Archived")).toBeVisible();
	expect(picker).toHaveValue(ref);
});

const prUrl = "https://github.com/org/repo/pull/42";
async function openActivity(kind: "queue" | "run") {
 const first = "team.build@1";
 let selected = first;
 const definitions = [1, 2].map(version => {
  const ref = "team.build@" + version;
  const source = JSON.stringify({ id: ref, steps: [{ end: {} }] });
  return { ref, source, document: source, revision: 1, published: true, taskType: "implementation" };
 });
 mocks.get.mockImplementation(async (path: string) => {
  if (path.endsWith("/task-types")) return { data: { types: [{ type: "implementation" }] } };
  if (path.endsWith("/workflows")) return { data: { launchChecks:true, launchInputs:true, definitions, templates: [], contracts: [], examples: [], replacement: "{}",
   calls: Object.fromEntries(definitions.map(d => [d.ref, {}])) } };
  if (path.endsWith("/workflow/run")) return { data: { run: "run", workflowRef: first, revision: 2,
   pullRequests: [{ url: prUrl, number: 42, head: "abc", ci: "pending", state: "open" }],
   steps: [{ path: "$/assessment", name: "architect", attempt: 1, revision: 1, status: "settled", agentSession: "designer", agentTurn: "turn" }] } };
  if (path.includes("/items/")) return { data: { item: { ...data.items[0], prompt: "Saved brief",
   settings: { ...settings, taskType: "implementation", workflowRef: selected } } } };
  return { data };
 });
 mocks.post.mockImplementation(async (_path: string, { body }) => ({ data: body.launch ? { definition:body.definition, readerKey:"checked" } : { items: body.runs ?
  [{ kind: "Run", id: "lead", run: "run", root: first }] :
  body.ref === selected ? [{ kind: "Queue item", id: "first", title: "Saved choice", root: selected }] : [] } }));
 mocks.put.mockImplementation(async (_path: string, { body }) => {
  selected = body.settings.workflowRef;
  return { data: { ok: true } };
 });
 function Workspace() {
  useBackNavigation(true, () => { throw new Error("Back reached the covered workspace"); }, 80);
  const [destination, reveal] = useState(["other", "another", "underlying"]);
  const [host, project, task] = destination;
  const key = sessionUiKey(task, host);
  const [agent] = useSelectedAgent(key);
  const tab = usePRTabs(key).active;
  return task === "underlying" ? <WorkflowLibrary hostId="host" host={{ hostId: "host", label: "Host", url: "", status: "connected", revision: 1 }}
   workspaces={[{ id: "p", hostId: "host", name: "Project", path: "/", sessions: [] }]}
   loaded failed={false} onRetry={vi.fn()} onClose={vi.fn()} onOpenSession={(p, s, h) => reveal([h, p, s])} /> :
   <output>{[host, project, task, agent ?? tab ?? "chat"].join(" / ")}</output>;
 }
 render(<QueryClientProvider client={new QueryClient()}><ThinBackNavigation><Workspace /></ThinBackNavigation></QueryClientProvider>);
 const user = userEvent.setup();
 await user.click(await screen.findByRole("button", { name: /Build.*Published/ }));
 await user.selectOptions(screen.getByLabelText("Workflow version"), first);
 await user.click(screen.getByRole("button", { name: kind === "queue" ? "Connections" : "Recent runs" }));
 await user.click(await screen.findByRole("button", { name: kind === "queue" ? "Open queue item" : "View run" }));
 if (kind === "queue") await screen.findByRole("dialog", { name: "Work item" });
 else await screen.findByRole("button", { name: "Open Run" });
 return user;
}
const browserBack = () => fireEvent.keyDown(window, { key: "BrowserBack" });

it("refreshes Used by after saving a different version from the embedded queue", async () => {
 const user = await openActivity("queue");
 await pickWorkflow(user, await screen.findByRole("button", { name: "Workflow" }), "team.build@2");
 await user.click(screen.getByRole("button", { name: "Save changes" }));
 await screen.findByRole("heading", { name: "Work queue" });
 expect(mocks.put.mock.calls[0][1].body.settings.workflowRef).toBe("team.build@2");
 browserBack();
 await screen.findByText("No saved selections found.");
 await user.selectOptions(screen.getByLabelText("Workflow version"), "team.build@2");
 expect(await screen.findByText("Saved choice")).toBeVisible();
});

it("dismisses embedded queue controls before leaving the page and reveals the selected task", async () => {
 const user = await openActivity("queue");
 browserBack();
 await user.click(screen.getByRole("button", { name: /Work item options: Implement first/ }));
 await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
 expect(screen.getByRole("alertdialog")).toBeVisible();
 browserBack();
 expect(screen.queryByRole("alertdialog")).toBeNull();
 expect(mocks.delete).not.toHaveBeenCalled();
 await user.click(screen.getByRole("button", { name: "Completed items, 1" }));
 await user.click(await screen.findByText("Open task"));
 expect(screen.getByText("host / p / lead-done / chat")).toBeVisible();
});

it("collapses the embedded Run before leaving Recent runs", async () => {
 const user = await openActivity("run");
 await user.click(screen.getByRole("button", { name: "Open Run" }));
 expect(screen.getByRole("button", { name: "Back to task" })).toBeVisible();
 browserBack();
 expect(screen.getByRole("button", { name: "Open Run" })).toBeVisible();
 browserBack();
 expect(screen.getByRole("button", { name: "View run" })).toBeVisible();
});

it.each(["agent", "PR"])("reveals the owning session and its %s tab from the embedded Run", async target => {
 const { developerMode, prView } = useUiStore.getState();
 useUiStore.setState({ developerMode: true, prView: true });
 try {
  const user = await openActivity("run");
  await user.click(screen.getByRole("button", { name: "Open Run" }));
  if (target === "agent") {
   await user.click(screen.getByRole("button", { name: /Architect.*Attempt 1/ }));
   await user.click(screen.getByRole("button", { name: "Open agent conversation" }));
  } else await user.click(screen.getByRole("button", { name: "#42" }));
  expect(screen.getByText("host / p / lead / " + (target === "agent" ? "designer" : prUrl))).toBeVisible();
 } finally {
  cleanup();
  resetSessionTabState();
  resetPRTabs();
  useUiStore.setState({ developerMode, prView });
 }
});

it("checks retained and new files when a person approves a planning draft", async () => {
	const ref = "lab.research-brief@3";
	const item = { ...make("first", { draft: true, workflowRef: ref }), prompt: "What changes for Android?",
		settings: { ...settings, taskType: "planning", workflowRef: ref, autoReview: false, autoMerge: false },
		attachments: [{ path: "attachment-saved.txt", name: "spec.txt", mimeType: "text/plain", bytes: 4 }] };
	data.items = [item];
	const definition = { ref, published: true, taskType: "planning", source: "{}", requirements: { question: {type:"Text", nonBlank:true}, documents: {type:"Artifact[]", minItems:2} } };
	mocks.get.mockImplementation(async (path: string) => {
		if (path === "/api/v1/task-types") return { data: { types: [{ type: "planning", eligibility: {} }] } };
		if (path.endsWith("/workflows")) return { data: { launchChecks: true, launchInputs: true, definitions: [definition] } };
		return { data: path.includes("/items/") ? { item } : data };
	});
	mocks.post.mockImplementation(async (_, { body }) => ({ data: { definition, readerKey:"checked", maxTurns: 2, width: 1, inputIssues: body.launch.fileCount === 2 ? [] :
		[{code:"min_items", minimum:2, actual:body.launch.fileCount, path:"$.inputs.documents"}] } }));
	const user = await setup();
	await user.click(screen.getByRole("button", { name: "Implement first" }));
	const editor = within(await screen.findByRole("dialog", { name: "Work item" }));
	const save = editor.getByRole("button", { name: "Save changes" });
	await waitFor(() => expect(save).toBeEnabled());
	await editor.findByText(/Attach 1 more file/);
	const prompt = editor.getByLabelText("Work item prompt");
	await user.clear(prompt);
	await user.type(prompt, "   ");
	await editor.findByText(/Enter a question/);
	await waitFor(() => expect(save).toBeEnabled());
	expect(mocks.post.mock.calls.at(-1)![1].body.launch).toMatchObject({fileCount:1, promptProvided:false, queued:true, draft:true});
	await user.click(editor.getByRole("button", { name: "Remove spec.txt" }));
	await editor.findByText("You can save a draft. Add the missing files before approval.");
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(editor.getByRole("checkbox", { name: "Draft" }));
	await editor.findByText(/Attach 2 more files/);
	expect(save).toBeDisabled();
	const input = editor.getByLabelText("Work item attachments");
	await user.upload(input, new File(["<svg/>"], "unsafe.svg", { type: "image/svg+xml" }));
	await editor.findByText(/SVG files are not supported/);
	expect(save).toBeDisabled();
	expect(mocks.put).not.toHaveBeenCalled();
	await user.upload(input, new File(["spec"], "actual.txt", { type: "text/plain" }));
	await editor.findByText(/Attach 1 more file/);
	expect(save).toBeDisabled();
	await user.upload(input, new File(["data"], "second.txt", { type: "text/plain" }));
	await waitFor(() => expect(mocks.post.mock.calls.at(-1)![1].body.launch).toMatchObject({fileCount:2, promptProvided:false}));
	expect(save).toBeDisabled();
	await user.clear(prompt);
	await user.type(prompt, item.prompt);
	await waitFor(() => expect(save).toBeEnabled());
	await user.click(save);
	expect(mocks.put.mock.calls[0][1].body).toMatchObject({
		prompt: item.prompt, draft: false, workflowReaderKey: "checked", settings: { workflowRef: ref }, attachments: [{ name: "actual.txt", data: "c3BlYw==" }, { name:"second.txt", data:"ZGF0YQ==" }],
	});
});

it("checks the current readers before marking a workflow pending from the card and after a conflict", async () => {
	const ref = "team.study@1";
	const item = { ...make("first", { draft: true, workflowRef: ref }), prompt: "Keep this question",
		settings: { ...settings, taskType: "planning", workflowRef: ref, autoReview: false, autoMerge: false } };
	data.items = [item];
	const definition = { ref, published: true, taskType: "planning" };
	mocks.get.mockImplementation(async (path: string) => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning", eligibility: {} }] } };
		if (path.endsWith("/workflows")) return { data: { launchChecks: true, launchInputs: true, definitions: [definition] } };
		return { data: path.includes("/items/") ? { item } : data };
	});
	let readerKey = "original";
	mocks.post.mockImplementation(async () => ({ data: { definition, readerKey, width: 1, maxTurns: 1 } }));
	mocks.put.mockResolvedValueOnce({ error: { code: "WORKFLOW_READERS_CHANGED", message: "Review the new readers" } });
	const user = await setup();
	await user.click(screen.getByRole("button", { name: "Work item options: Implement first" }));
	await user.click(screen.getByRole("menuitem", { name: "Mark as pending" }));
	const editor = within(await screen.findByRole("dialog", { name: "Work item" }));
	const save = editor.getByRole("button", { name: "Save changes" });
	await waitFor(() => expect(save).toBeEnabled());
	expect(mocks.put).not.toHaveBeenCalled();
	readerKey = "replacement";
	await user.click(save);
	await editor.findByText("Review the new readers");
	expect(mocks.put.mock.calls[0][1].body).toMatchObject({ workflowReaderKey: "original", draft: false });
	await waitFor(() => expect(save).toBeEnabled());
	expect(mocks.put).toHaveBeenCalledTimes(1);
	await user.click(save);
	expect(mocks.put.mock.calls[1][1].body).toMatchObject({ workflowReaderKey: "replacement", prompt: item.prompt, revision: item.revision });
});
