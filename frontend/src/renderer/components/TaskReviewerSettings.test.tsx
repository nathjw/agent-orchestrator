import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { TaskReviewerSettings, taskReviewerSettingsKey } from "./TaskReviewerSettings";

const { get, put, clients } = vi.hoisted(() => ({get: vi.fn(), put: vi.fn(), clients: vi.fn()}));
vi.mock("../lib/host-clients", () => ({clientForSessionHost: clients}));
vi.mock("../hooks/useAgentReadinessQuery", () => ({useAgentReadinessQuery: () => ({data:{agents:[]}})}));
vi.mock("./ReviewerPicker", () => ({ReviewerPicker: (props: {ariaLabel:string; value:string; model:string; disabled:boolean; onAgentChange:(harness:string)=>void; onConfigChange:(config:{model:string; effort:string})=>void}) => <div>
  <button aria-label={props.ariaLabel} disabled={props.disabled} onClick={() => props.onAgentChange("claude-code")}>{props.value} {props.model}</button>
  <button aria-label={`Model ${props.ariaLabel}`} disabled={props.disabled} onClick={() => props.onConfigChange({model:"replacement",effort:"high"})}>Change model</button>
</div>}));
const roster = () => ({reviewers:[
  {id:"primary",harness:"codex",agentConfig:{model:"original",permissions:"auto"},disabled:false},
  {id:"additional-1",harness:"codex",agentConfig:{model:"support"},disabled:false},
]});
beforeEach(() => {
  get.mockReset(); put.mockReset(); clients.mockReset();
  clients.mockReturnValue({GET:get,PUT:put});
  get.mockResolvedValue({data:roster()});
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
  await waitFor(() => expect(put.mock.lastCall?.[1].body.reviewers[1]).toEqual({...roster().reviewers[1],harness:"claude-code",agentConfig:{}}));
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
