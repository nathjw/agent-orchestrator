import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { TaskReviewerSettings, taskReviewerSettingsKey } from "./TaskReviewerSettings";

const { get, put, clients } = vi.hoisted(() => ({get: vi.fn(), put: vi.fn(), clients: vi.fn()}));
vi.mock("../lib/host-clients", () => ({clientForSessionHost: clients, clientForHost: clients}));
vi.mock("../hooks/useAgentReadinessQuery", () => ({useAgentReadinessQuery: () => ({data:{agents:[]}})}));
vi.mock("./ReviewerPicker", () => ({ReviewerPicker: (props: {ariaLabel:string; value:string; model:string; disabled:boolean; onAgentChange:(harness:string)=>void; onConfigChange:(config:{model:string; effort:string})=>void}) => <div>
  <button aria-label={props.ariaLabel} disabled={props.disabled} onClick={() => props.onAgentChange("deepseek-harness")}>{props.value} {props.model}</button>
  <button aria-label={`Model ${props.ariaLabel}`} disabled={props.disabled} onClick={() => props.onConfigChange({model:"replacement",effort:"high"})}>Change model</button>
</div>}));
const roster = () => ({reviewers:[
  {id:"primary",harness:"codex",agentConfig:{model:"original",permissions:"auto"},disabled:false},
  {id:"additional-1",harness:"codex",agentConfig:{model:"support"},disabled:false},
]});
beforeEach(() => {
  get.mockReset(); put.mockReset(); clients.mockReset();
  clients.mockReturnValue({GET:get,PUT:put});
  get.mockImplementation(async (path: string) => path === "/api/v1/settings" ? {data:{memoryDirectory:"/host/memories"}} : path === "/api/v1/sessions/{sessionId}" ? {data:{session:{projectId:"project"}}} : path === "/api/v1/projects/{id}" ? {data:{status:"ok",project:{id:"project",config:{memoryDirectory:"/project/memories"}}}} : {data:roster()});
  put.mockImplementation(async (_path, options) => ({data:options.body}));
});
function show(hostId = "host-a") {
  const client = new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
  render(<QueryClientProvider client={client}><TaskReviewerSettings sessionId="task" hostId={hostId}/></QueryClientProvider>);
  return client;
}
it("saves harness and model changes to the selected host without starting a review", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", {name:"Model Main reviewer harness and model"}));
  await waitFor(() => expect(put).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/reviews/settings", {
    params:{path:{sessionId:"task"}}, body:{reviewers:[{...roster().reviewers[0],agentConfig:{model:"replacement",mode:"",effort:"high",permissions:"auto"}},roster().reviewers[1]]},
  }));
  await userEvent.click(screen.getByRole("button", {name:"Supporting reviewer 1 harness and model"}));
  await waitFor(() => expect(put.mock.lastCall?.[1].body.reviewers[1]).toEqual({...roster().reviewers[1],harness:"deepseek-harness",agentConfig:{}}));
  expect(clients).toHaveBeenCalledWith("host-a");
});
it("skips and requires only supporting reviewers, preserving same-harness identities", async () => {
  show();
  await userEvent.click(await screen.findByRole("button",{name:"Skip supporting reviewer 1"}));
  expect(await screen.findByText("Supporting reviewer 1 · skipped")).toBeInTheDocument();
  expect(put.mock.lastCall?.[1].body.reviewers).toEqual([roster().reviewers[0],{...roster().reviewers[1],disabled:true}]);
  expect(screen.queryByRole("button",{name:/Skip.*main/i})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button",{name:"Require supporting reviewer 1"}));
  expect(await screen.findByRole("button",{name:"Skip supporting reviewer 1"})).toBeEnabled();
});
it("retains saved settings when a save fails and isolates equal task IDs across hosts", async () => {
  put.mockResolvedValue({error:{message:"Save refused"}});
  const client = show("host-b");
  client.setQueryData(taskReviewerSettingsKey("task","host-a"), "other-host");
  await userEvent.click(await screen.findByRole("button",{name:"Skip supporting reviewer 1"}));
  expect(await screen.findByRole("alert")).toHaveTextContent("Save refused");
  expect(screen.getByRole("button",{name:"Skip supporting reviewer 1"})).toBeEnabled();
  expect(client.getQueryData(taskReviewerSettingsKey("task","host-a"))).toBe("other-host");
});
it("only disables edits while a settings save is pending", async () => {
  let finish!: (value: unknown) => void;
  put.mockImplementation(() => new Promise(resolve => {finish=resolve;}));
  show();
  await userEvent.click(await screen.findByRole("button",{name:"Skip supporting reviewer 1"}));
  expect(screen.getByRole("button",{name:"Main reviewer harness and model"})).toBeDisabled();
  finish({data:roster()});
  await waitFor(() => expect(screen.getByRole("button",{name:"Main reviewer harness and model"})).toBeEnabled());
});

it("configures and adds a supporting reviewer atomically on the selected host", async () => {
  const client = show("host-b");
  await userEvent.click(await screen.findByRole("button", {name:"Add reviewer"}));
  expect(put).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", {name:"New reviewer harness and model"}));
  await userEvent.click(screen.getByRole("button", {name:"Model New reviewer harness and model"}));
  await userEvent.click(screen.getByRole("button", {name:"New reviewer approval"}));
  await userEvent.click(screen.getByRole("menuitem", {name:"Accept edits"}));
  expect(put).not.toHaveBeenCalled();
  expect(screen.getByText(/Joins the next review/)).toHaveTextContent("waits for all required supporting reports");
  await userEvent.click(screen.getByRole("button", {name:"Add reviewer"}));
  await screen.findByRole("button", {name:"Supporting reviewer 2 harness and model"});
  const saved = put.mock.lastCall?.[1].body.reviewers;
  expect(saved.slice(0,2)).toEqual(roster().reviewers);
  expect(saved[2]).toEqual({id:expect.any(String),harness:"deepseek-harness",agentConfig:{model:"replacement",mode:"",effort:"high",permissions:"accept-edits"},disabled:false});
  expect(new Set(saved.map((r: {id:string}) => r.id)).size).toBe(3);
  expect(clients).toHaveBeenCalledWith("host-b");
  expect(client.getQueryData(taskReviewerSettingsKey("task","host-b"))).toEqual({reviewers:saved});
  await userEvent.click(screen.getByRole("button", {name:"Skip supporting reviewer 2"}));
  await screen.findByRole("button", {name:"Require supporting reviewer 2"});
  expect(put.mock.lastCall?.[1].body.reviewers[2]).toEqual({...saved[2],disabled:true});
});

it("saves approval edits without discarding reviewer configuration", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", {name:"Main reviewer approval"}));
  await userEvent.click(screen.getByRole("menuitem", {name:"Accept edits"}));
  await waitFor(() => expect(put.mock.lastCall?.[1].body.reviewers[0]).toEqual({...roster().reviewers[0],agentConfig:{model:"original",permissions:"accept-edits"}}));
});

it("cancels additions without saving and retains the draft on save failure", async () => {
  show();
  await userEvent.click(await screen.findByRole("button", {name:"Add reviewer"}));
  await userEvent.click(screen.getByRole("button", {name:"Cancel"}));
  expect(put).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", {name:"New reviewer harness and model"})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", {name:"Add reviewer"}));
  await userEvent.click(screen.getByRole("button", {name:"Model New reviewer harness and model"}));
  put.mockResolvedValueOnce({error:{message:"Save refused"}});
  await userEvent.click(screen.getByRole("button", {name:"Add reviewer"}));
  expect(await screen.findByRole("alert")).toHaveTextContent("Save refused");
  expect(screen.getByRole("button", {name:"New reviewer harness and model"})).toHaveTextContent("replacement");
  const failed = put.mock.lastCall?.[1].body;
  await userEvent.click(screen.getByRole("button", {name:"Add reviewer"}));
  await screen.findByRole("button", {name:"Supporting reviewer 2 harness and model"});
  expect(put.mock.lastCall?.[1].body).toEqual(failed);
});

it("locks addition and approval controls during a save", async () => {
  let finish!: (value: unknown) => void;
  put.mockImplementation(() => new Promise(resolve => {finish=resolve;}));
  show();
  await userEvent.click(await screen.findByRole("button", {name:"Add reviewer"}));
  await userEvent.click(screen.getByRole("button", {name:"Add reviewer"}));
  for (const name of ["Add reviewer", "Cancel", "New reviewer approval", "Main reviewer approval", "Supporting reviewer 1 approval"]) {
    expect(screen.getByRole("button",{name})).toBeDisabled();
  }
  finish({data:put.mock.lastCall?.[1].body});
  await screen.findByRole("button",{name:"Supporting reviewer 2 harness and model"});
  expect(screen.getByRole("button",{name:"Add reviewer"})).toBeEnabled();
});

it("keeps skipped members and limits the roster to eight supporting reviewers", async () => {
  get.mockResolvedValue({data:{reviewers:[roster().reviewers[0],...Array.from({length:8},(_,i)=>({...roster().reviewers[1],id:`support-${i}`,disabled:true}))]}});
  show();
  expect(await screen.findByRole("button", {name:"Add reviewer"})).toBeDisabled();
  expect(screen.getAllByRole("button",{name:/Require supporting reviewer/})).toHaveLength(8);
  expect(screen.getByText("Up to eight supporting reviewers can be configured.")).toBeInTheDocument();
});

it.each(["", "default"])("shows Codex permission %j as the selectable read-only default", async (permissions) => {
  const settings = roster();
  settings.reviewers[0].agentConfig.permissions = permissions;
  get.mockResolvedValue({data:settings});
  show();
  const approval = await screen.findByRole("button", {name:"Main reviewer approval"});
  expect(approval).toHaveTextContent("Read-only (default)");
  await userEvent.click(approval);
  expect(screen.getByRole("menuitem", {name:"Read-only (default)"})).toBeInTheDocument();
  await userEvent.click(screen.getByRole("menuitem", {name:"Auto"}));
  await waitFor(() => expect(put.mock.lastCall?.[1].body.reviewers[0].agentConfig.permissions).toBe("auto"));
  expect(approval).toHaveTextContent("Auto");
  await userEvent.click(approval);
  await userEvent.click(screen.getByRole("menuitem", {name:"Read-only (default)"}));
  await waitFor(() => expect(put.mock.lastCall?.[1].body.reviewers[0].agentConfig).toEqual({model:"original",permissions:"default"}));
  expect(approval).toHaveTextContent("Read-only (default)");
});

it.each(["codex", "deepseek-harness"])("starts new %s reviewers restricted and saves an explicit Auto choice", async (harness) => {
  const settings=roster(); settings.reviewers[0].harness=harness;
  get.mockResolvedValue({data:settings});
  show();
  await userEvent.click(await screen.findByRole("button", {name:"Add reviewer"}));
  const approval=screen.getByRole("button",{name:"New reviewer approval"});
  expect(approval).toHaveTextContent("Read-only (default)");
  await userEvent.click(approval);
  await userEvent.click(screen.getByRole("menuitem",{name:"Auto"}));
  expect(approval).toHaveTextContent("Auto");
  await userEvent.click(screen.getByRole("button",{name:"Add reviewer"}));
  await screen.findByRole("button",{name:"Supporting reviewer 2 harness and model"});
  expect(put.mock.lastCall?.[1].body.reviewers[2].agentConfig.permissions).toBe("auto");
});

it.each(["claude-code", "copilot", "grok", "kimi", "opencode"])("does not offer unsupported approval overrides for %s", async (harness) => {
  const settings=roster();
  settings.reviewers[0].harness=harness;
  settings.reviewers[0].agentConfig.permissions="bypass-permissions";
  get.mockResolvedValue({data:settings});
  show();
  expect(await screen.findByLabelText("Main reviewer approval")).toHaveTextContent("Fixed reviewer policy");
  expect(screen.queryByRole("button",{name:"Main reviewer approval"})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button",{name:"Add reviewer"}));
  expect(screen.getByLabelText("New reviewer approval")).toHaveTextContent("Fixed reviewer policy");
  expect(screen.queryByRole("button",{name:"New reviewer approval"})).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button",{name:"Add reviewer"}));
  await screen.findByRole("button",{name:"Supporting reviewer 2 harness and model"});
  expect(put.mock.lastCall?.[1].body.reviewers[2].agentConfig).toEqual({});
});

it("defaults reviewers off and saves primary and supporting memory choices independently", async () => {
 show();
 await screen.findByRole("button",{name:"Main reviewer harness and model"});
 const toggles=screen.getAllByRole("checkbox",{name:"Use memories"});
 await waitFor(()=>expect(toggles[0]).toBeEnabled());
 expect(toggles[0]).not.toBeChecked();expect(toggles[1]).not.toBeChecked();
 await userEvent.click(toggles[1]);
 await waitFor(()=>expect(put.mock.lastCall?.[1].body.reviewers[1].agentConfig.useMemories).toBe(true));
 expect(put.mock.lastCall?.[1].body.reviewers[0].agentConfig.useMemories).toBeUndefined();
 await userEvent.click(screen.getAllByRole("checkbox",{name:"Use memories"})[1]);
 await waitFor(()=>expect(put.mock.lastCall?.[1].body.reviewers[1].agentConfig.useMemories).toBe(false));
});
