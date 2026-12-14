import { useEffect } from "react";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RemoteProjectSettings } from "./ProjectSettings";
import type { ProjectSettingsDialogLayer } from "../../renderer/components/ProjectSettingsDialog";
import { WorkItemDefaults } from "./WorkItemDefaults";
import { readWorkItemDefaults, saveWorkItemDefaults } from "./work-item-defaults";
import type { WorkItemSettings } from "./WorkItemSettingsFields";

vi.mock("../../renderer/components/ProjectSettingsForm", () => ({ ProjectSettingsForm: () => null }));
vi.mock("../../renderer/components/ProjectSettingsDialog", () => ({
 ProjectSettingsDialog: ({ layer }: { layer: ProjectSettingsDialogLayer }) => <>
  {layer.navItems.map(item => <button key={item.id} onClick={item.onSelect}>{item.label}</button>)}
  {layer.body()}
 </>,
}));
const mocks=vi.hoisted(()=>({get:vi.fn(),put:vi.fn(),host:vi.fn(),connected:true,supported:true,state:vi.fn()}));
vi.mock("../../renderer/hooks/useHostConnection",()=>({useHostConnection:()=>({baseUrl:mocks.connected?"http://fixture.localhost":undefined})}));
vi.mock("../../renderer/hooks/useSettings",()=>({useSettings:()=>({settings:{workQueueDefaultsSupported:mocks.supported,generalAgents:[],defaultSessionMode:"chat"}})}));
vi.mock("../../renderer/hooks/useAgentReadinessQuery",()=>({loadProjectAgentDefaults:async()=>({workerAgent:"codex",reviewerAgent:"codex"})}));
vi.mock("../../renderer/lib/host-clients",()=>({clientForHost:(host:string)=>{mocks.host(host);return {GET:mocks.get,PUT:mocks.put};}}));
vi.mock("./WorkItemSettingsFields",()=>({WorkItemSettingsFields:({settings,setSettings,onValidityChange}:{settings:WorkItemSettings;setSettings:(update:(current:WorkItemSettings)=>WorkItemSettings)=>void;onValidityChange:(valid:boolean)=>void})=>{
 useEffect(()=>onValidityChange(true),[onValidityChange]);
 return <><select aria-label="Lead interface" value={settings.mode} onChange={event=>{const mode=event.target.value as WorkItemSettings["mode"];setSettings(current=>({...current,mode}));}}><option value="chat">Chat UI</option><option value="tui">Terminal UI</option></select><label><input type="checkbox" checked={settings.autoReview} onChange={event=>{const autoReview=event.target.checked;setSettings(current=>({...current,autoReview}));}}/>Automatic review</label><label><input type="checkbox" checked={Boolean(settings.autoMerge)} onChange={event=>{const autoMerge=event.target.checked;setSettings(current=>({...current,autoMerge}));}}/>Auto merge</label></>;
}}));
const defaults:WorkItemSettings={lead:{agent:"codex",agentConfig:{model:"model",effort:"high",permissions:"auto"}},reviewer:{harness:"codex",agentConfig:{model:"review"}},taskAgents:[{name:"Cross check",harness:"codex",agentConfig:{model:"model",permissions:"auto"}}],autoReview:true,autoMerge:true,mode:"tui"};
beforeEach(()=>{vi.clearAllMocks();localStorage.clear();mocks.connected=true;mocks.supported=true;mocks.get.mockImplementation(async(path:string)=>({data:path==="/api/v1/settings"?{workQueueDefaultsSupported:true}:path.includes("work-queue")?{defaults}: {project:{config:{defaultBranch:"develop",autoReview:false}}}}));mocks.put.mockResolvedValue({data:{}});});
afterEach(cleanup);
function setup(hostId="a",projectId?:string){render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><WorkItemDefaults hostId={hostId} projectId={projectId} onSaveState={mocks.state}/></QueryClientProvider>);return userEvent.setup();}
it("keeps complete host templates isolated and preserves explicit false and empty overrides",()=>{
 saveWorkItemDefaults("a",defaults);saveWorkItemDefaults("b",{...defaults,autoReview:false,autoMerge:false,taskAgents:[]});
 expect(readWorkItemDefaults("a")).toEqual(defaults);expect(readWorkItemDefaults("b")).toEqual({...defaults,autoReview:false,autoMerge:false,taskAgents:[]});expect(readWorkItemDefaults("c")).toBeUndefined();
 const copy=readWorkItemDefaults("a")!;copy.lead.agentConfig!.model="changed";expect(readWorkItemDefaults("a")).toEqual(defaults);
});
it.each(["broken",JSON.stringify(null),JSON.stringify({...defaults,lead:{agent:"unknown"}}),JSON.stringify({...defaults,mode:"unknown"}),JSON.stringify({...defaults,taskAgents:[null]})])("ignores malformed host defaults: %s",value=>{localStorage.setItem("ao.thin.work-item-defaults.a",value);expect(readWorkItemDefaults("a")).toBeUndefined();});
it("saves host templates locally without updating projects",async()=>{
 saveWorkItemDefaults("a",defaults);const user=setup();await screen.findByRole("checkbox",{name:"Automatic review"});await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));await user.click(screen.getByRole("button",{name:"Save defaults"}));
 await waitFor(()=>expect(readWorkItemDefaults("a")).toEqual({...defaults,autoMerge:false}));expect(mocks.put).not.toHaveBeenCalled();expect(readWorkItemDefaults("b")).toBeUndefined();
});
it("preserves unrelated project config and saves only this project's defaults on its owning host",async()=>{
 saveWorkItemDefaults("a",{...defaults,autoReview:false});const user=setup("a","project");await screen.findByRole("checkbox",{name:"Automatic review"});expect(screen.getByRole("checkbox",{name:"Automatic review"})).toBeChecked();
 await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));await user.click(screen.getByRole("button",{name:"Save defaults"}));
 await waitFor(()=>expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{id}/config",{params:{path:{id:"project"}},body:{config:{defaultBranch:"develop",autoReview:false,workQueueDefaults:{...defaults,autoMerge:false}}}}));
 expect(mocks.host.mock.calls.every(([host])=>host==="a")).toBe(true);expect(readWorkItemDefaults("a")?.autoReview).toBe(false);
});
it("retains the draft after a failed project save and supports retry",async()=>{
 mocks.put.mockResolvedValueOnce({error:{message:"Cannot save now"}});const user=setup("a","project");await screen.findByRole("checkbox",{name:"Auto merge"});await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));await user.click(screen.getByRole("button",{name:"Save defaults"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("Cannot save now");expect(screen.getByRole("checkbox",{name:"Auto merge"})).not.toBeChecked();await user.click(screen.getByRole("button",{name:"Save defaults"}));await waitFor(()=>expect(screen.getByRole("button",{name:"Save defaults"})).toBeDisabled());expect(mocks.put).toHaveBeenCalledTimes(2);
});
it.each(["offline","old host"])("blocks editing defaults for an %s",async mode=>{
 mocks.connected=mode!=="offline";mocks.supported=false;setup("a","project");expect(await screen.findByRole("alert")).toHaveTextContent(mode==="offline"?"Connect to this host":"Update this host");expect(screen.queryByRole("button",{name:"Save defaults"})).not.toBeInTheDocument();expect(mocks.put).not.toHaveBeenCalled();
});

it.each([undefined,"project"])("reopens the saved defaults immediately for %s with a fresh cache",async projectId=>{
 saveWorkItemDefaults("a",defaults);
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity}}});
 const view=()=>render(<QueryClientProvider client={client}><WorkItemDefaults hostId="a" projectId={projectId} onSaveState={mocks.state}/></QueryClientProvider>);
 view();await screen.findByRole("checkbox",{name:"Auto merge"});const user=userEvent.setup();await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));await user.click(screen.getByRole("button",{name:"Save defaults"}));
 await waitFor(()=>expect(screen.getByRole("button",{name:"Save defaults"})).toBeDisabled());cleanup();view();
 expect(await screen.findByRole("checkbox",{name:"Auto merge"})).not.toBeChecked();
});

it("refreshes a clean cached form from the daemon before saving another setting",async()=>{
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:0}}});
 client.setQueryData(["thin-work-item-defaults","a","project"],defaults);
 const fresh:WorkItemSettings={...defaults,lead:{agent:"codex",agentConfig:{model:"new-model",permissions:"auto"}},taskAgents:[],autoReview:false,autoMerge:false,mode:"chat"};
 let finish!:(value:unknown)=>void;
 mocks.get.mockImplementation(path=>path.includes("work-queue")?new Promise(resolve=>{finish=resolve;}):Promise.resolve({data:path==="/api/v1/settings"?{workQueueDefaultsSupported:true}:{project:{config:{defaultBranch:"develop"}}}}));
 render(<QueryClientProvider client={client}><WorkItemDefaults hostId="a" projectId="project" onSaveState={mocks.state}/></QueryClientProvider>);
 expect(screen.getByRole("checkbox",{name:"Auto merge"})).toBeChecked();
 await waitFor(()=>expect(finish).toBeDefined());
 await act(async()=>finish({data:{defaults:fresh}}));
 await waitFor(()=>expect(screen.getByRole("checkbox",{name:"Auto merge"})).not.toBeChecked());
 expect(screen.getByRole("checkbox",{name:"Automatic review"})).not.toBeChecked();
 expect(screen.getByRole("combobox",{name:"Lead interface"})).toHaveValue("chat");
 expect(screen.getByRole("status")).toHaveTextContent("Saved");
 expect(screen.getByRole("button",{name:"Save defaults"})).toBeDisabled();
 const user=userEvent.setup();await user.selectOptions(screen.getByRole("combobox",{name:"Lead interface"}),"tui");
 await user.click(screen.getByRole("button",{name:"Save defaults"}));
 await waitFor(()=>expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{id}/config",expect.objectContaining({body:{config:{defaultBranch:"develop",workQueueDefaults:{...fresh,mode:"tui"}}}})));
});

it("preserves dirty edits when cached defaults refetch in the background",async()=>{
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:0}}});
 client.setQueryData(["thin-work-item-defaults","a","project"],defaults);
 let finish!:(value:unknown)=>void;
 mocks.get.mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 render(<QueryClientProvider client={client}><WorkItemDefaults hostId="a" projectId="project" onSaveState={mocks.state}/></QueryClientProvider>);
 const user=userEvent.setup();await user.click(screen.getByRole("checkbox",{name:"Automatic review"}));
 await waitFor(()=>expect(finish).toBeDefined());
 await act(async()=>finish({data:{defaults:{...defaults,autoMerge:false,mode:"chat"}}}));
 await waitFor(()=>expect(client.isFetching()).toBe(0));
 expect(screen.getByRole("checkbox",{name:"Automatic review"})).not.toBeChecked();
 expect(screen.getByRole("checkbox",{name:"Auto merge"})).toBeChecked();
 expect(screen.getByRole("combobox",{name:"Lead interface"})).toHaveValue("tui");
 expect(screen.getByRole("button",{name:"Save defaults"})).toBeEnabled();
 expect(screen.queryByRole("status")).not.toBeInTheDocument();
});

it("blocks the restart guard until edited project work item defaults finish saving", async () => {
 const user = userEvent.setup();
 let finish!: () => void;
 mocks.put.mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve({ data: {} }); }));
 render(<QueryClientProvider client={new QueryClient()}>
  <RemoteProjectSettings hostId="a" projectId="project" />
 </QueryClientProvider>);
 const canRestart = () => window.dispatchEvent(new Event("beforeunload", { cancelable: true }));
 await user.click(screen.getByRole("button", { name: "Work items" }));
 const toggle = await screen.findByRole("checkbox", { name: "Auto merge" });
 expect(canRestart()).toBe(true);
 await user.click(toggle);
 expect(canRestart()).toBe(false);
 await user.click(screen.getByRole("button", { name: "Save defaults" }));
 await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce());
 expect(canRestart()).toBe(false);
 await act(async () => finish());
 await screen.findByText("Saved");
 expect(canRestart()).toBe(true);
});
