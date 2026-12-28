import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ProjectSettingsDialogLayer } from "../../renderer/components/ProjectSettingsDialog";
import { TooltipProvider } from "../../renderer/components/ui/tooltip";
import { RemoteProjectSettings } from "./ProjectSettings";

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), catalog: vi.fn() }));
vi.mock("../../renderer/components/ProjectSettingsForm", () => ({ ProjectSettingsForm: () => null }));
vi.mock("../../renderer/components/ProjectSettingsDialog", () => ({
 ProjectSettingsDialog: ({ layer }: { layer: ProjectSettingsDialogLayer }) => <>
  {layer.navItems.map(item => <button key={item.id} onClick={item.onSelect}>{item.label}</button>)}
  {layer.body()}
 </>,
}));
vi.mock("../../renderer/hooks/useHostConnection", () => ({ useHostConnection: () => ({baseUrl:"http://fixture.localhost"}) }));
vi.mock("../../renderer/hooks/useSettings", () => ({ useSettings: () => ({settings:{}}) }));
vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({ useAgentReadinessQuery: () => ({data:{agents:[]}}) }));
vi.mock("../../renderer/hooks/useAgentModelsQuery", () => ({
 agentModelsQueryOptions: () => ({queryKey:["fixture-models"], queryFn:mocks.catalog, staleTime:Infinity}),
}));
vi.mock("../../renderer/lib/host-clients", () => {
 const client = () => ({ GET:mocks.get, PUT:mocks.put, POST:async () => ({data:{width:1,maxTurns:2}}) });
 return { clientForHost:client, clientForSessionHost:client };
});

const inherited = {
 lead:{agent:"codex",agentConfig:{model:"fixture-model"}}, reviewer:{harness:"codex"},
 taskAgents:[], autoReview:true, mode:"chat", maxCostUsd:1,
};
const catalog = { models:[{id:"fixture-model", label:"Fixture model", isDefault:true}] };
beforeEach(() => {
 mocks.catalog.mockResolvedValue(catalog);
 mocks.get.mockImplementation(async (path:string) => {
  if (path.endsWith("work-queue")) return {data:{defaults:inherited}};
  if (path.endsWith("task-types")) return {data:{types:[{type:"implementation",workflowRefs:["ao.implementation@1"]}]}};
  if (path.endsWith("workflows")) return {data:{
   definitions:[{ref:"ao.implementation@1",published:true,taskType:"implementation",source:"{}"}],
  }};
  if (path.endsWith("settings")) return {data:{}};
  return {data:{status:"ok",project:{config:{}}}};
 });
 mocks.put.mockResolvedValue({data:{}});
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

async function openDefaults() {
 const client = new QueryClient({defaultOptions:{queries:{retry:false}}});
 render(<QueryClientProvider client={client}>
  <TooltipProvider><RemoteProjectSettings hostId="host" projectId="project" /></TooltipProvider>
 </QueryClientProvider>);
 fireEvent.click(screen.getByRole("button",{name:"Work items"}));
 await screen.findByRole("checkbox",{name:"Automatic review"});
 return client;
}

it("groups project defaults by role without changing their values", async () => {
 await openDefaults();
 for (const label of ["Lead", "Reviewer"]) {
  const row = within(screen.getByRole("group", { name: label }));
  expect(await row.findByRole("button", { name: label + " model" })).toBeVisible();
  expect(row.getByRole("button", { name: label + " approval" })).toBeVisible();
  expect(row.getByRole("checkbox", { name: "Use memories" })).toBeVisible();
 }
 expect(mocks.put).not.toHaveBeenCalled();
});

it("keeps edits unsaved when the host cannot resolve the omitted Implementation default", async () => {
 const get = mocks.get.getMockImplementation()!;
 mocks.get.mockImplementation(async (path:string) => path.endsWith("workflows") ? {data:{definitions:[]}} : get(path));
 await openDefaults();
 expect(await screen.findByText(/Update AO on the host/)).toBeVisible();
 const mode = screen.getByRole("combobox",{name:"Lead interface"});
 await userEvent.setup().selectOptions(mode, "tui");
 await act(async () => { await new Promise(resolve => setTimeout(resolve, 850)); });
 expect(mode).toHaveValue("tui");
 expect(mocks.put).not.toHaveBeenCalled();
});

it("rechecks the exact default against delivery requirements before saving Auto merge", async () => {
 const user = userEvent.setup();
 const ref = "team.delivery@12";
 const get = mocks.get.getMockImplementation()!;
 mocks.get.mockImplementation(async (path:string) => {
  if (path.endsWith("work-queue")) return {data:{defaults:{...inherited,workflowRef:ref}}};
  if (path.endsWith("task-types")) return {data:{types:[{type:"implementation"}]}};
  if (path.endsWith("workflows")) return {data:{
   definitions:[ref,"team.delivery@9"].map(ref=>({ref,published:true,taskType:"implementation",source:"{}"})),
   calls:{[ref]:{mergeIssue:"Missing merged signal"}},
  }};
  return get(path);
 });
 await openDefaults();
 const picker = await screen.findByRole("button",{name:"Workflow"});
 await user.click(screen.getByRole("checkbox",{name:"Auto merge"}));
 expect(picker).toHaveValue(ref);
 expect(await screen.findByText(/Missing merged signal/)).toBeVisible();
 await user.click(picker);
 expect(screen.getByRole("button",{name:/team.delivery@9/})).toBeEnabled();
 await user.keyboard("{Escape}");
 await expectNoOverride();
});

it("keeps inherited defaults when the reviewer catalog arrives and the user leaves without editing", async () => {
 let finish!: (result:typeof catalog) => void;
 mocks.catalog.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
 await openDefaults();
 await act(async () => finish(catalog));
 await waitFor(() => expect(screen.getByRole("button",{name:"Reviewer model"})).toHaveTextContent("Fixture model"));
 await expectNoOverride();
});

it("keeps the reviewer model inherited when an interface change is undone", async () => {
 await openDefaults();
 await waitFor(() => expect(screen.getByRole("button",{name:"Reviewer model"})).toHaveTextContent("Fixture model"));
 const user = userEvent.setup();
 const mode = screen.getByRole("combobox",{name:"Lead interface"});
 await user.selectOptions(mode, "tui");
 await user.selectOptions(mode, "chat");
 await expectNoOverride();
});

it("does not save when the default lead model rejects the inherited effort", async () => {
 const lowOnly = { models: [{ ...catalog.models[0], efforts: ["low"] }] };
 let finish!: (value: typeof lowOnly) => void;
 mocks.catalog.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
 const lead = { agent: "codex", agentConfig: { permissions: "auto", effort: "high" } };
 mocks.get.mockResolvedValueOnce({ data: { defaults: { ...inherited, lead } } });
 await openDefaults();
 await act(async () => finish(lowOnly));
 await waitFor(() => expect(screen.getByRole("button", { name: "Lead model" })).toHaveTextContent("Fixture model"));
 await expectNoOverride();
});

it("keeps a later catalog update from resetting an inherited effort into the draft", async () => {
 const lead = { agent: "codex", agentConfig: { permissions: "auto", effort: "high" } };
 mocks.get.mockResolvedValueOnce({ data: { defaults: { ...inherited, lead } } });
 const client = await openDefaults();
 await waitFor(() => expect(screen.getByRole("button", { name: "Lead model" })).toHaveTextContent("Fixture model"));
 act(() => { client.setQueryData(["fixture-models"], {models:[{...catalog.models[0], efforts:["low"]}]}); });
 await expectNoOverride();
});

it.each([
 { effort: undefined, efforts: ["low", "high"], expected: "low" },
 { effort: "high", efforts: ["low"], expected: "low" },
 { effort: "high", efforts: ["low", "high"], expected: "high" },
 { effort: "high", efforts: undefined, expected: "high" },
])("saves the lead default only with a real edit (inherited $effort, supported $efforts)", async ({effort, efforts, expected}) => {
 mocks.catalog.mockResolvedValueOnce({models:[{...catalog.models[0],efforts}]});
 mocks.get.mockResolvedValueOnce({data:{defaults:{...inherited,lead:{agent:"codex",agentConfig:{permissions:"auto",effort}}}}});
 await openDefaults();
 await waitFor(() => expect(screen.getByRole("button",{name:"Lead model"})).toHaveTextContent("Fixture model"));
 const user = userEvent.setup();
 const mode = screen.getByRole("combobox",{name:"Lead interface"});
 await user.selectOptions(mode, "tui");
 await user.selectOptions(mode, "chat");
 await act(async () => { await new Promise(resolve => setTimeout(resolve, 850)); });
 expect(mocks.put).not.toHaveBeenCalled();
 await user.selectOptions(mode, "tui");
 await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce(), {timeout:2000});
 expect(mocks.put.mock.calls[0][1].body.config.workQueueDefaults).toEqual({
  ...inherited, autoMerge:false, mode:"tui", lead:{agent:"codex",agentConfig:{permissions:"auto", model:"fixture-model", effort:expected}},
 });
});

it("treats unchecked Auto merge as the omitted daemon default after undo", async () => {
 mocks.get.mockResolvedValueOnce({data:{defaults:{...inherited,autoReview:false}}});
 await openDefaults();
 const user = userEvent.setup();
 const merge = screen.getByRole("checkbox",{name:"Auto merge"});
 expect(merge).not.toBeChecked();
 await user.click(merge);
 expect(merge).toBeChecked();
 await user.click(merge);
 await expectNoOverride();
});

async function expectNoOverride() {
 await act(async () => { await new Promise(resolve => setTimeout(resolve, 850)); });
 expect(mocks.put).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"General"}));
 expect(screen.queryByRole("checkbox",{name:"Automatic review"})).not.toBeInTheDocument();
 expect(mocks.put).not.toHaveBeenCalled();
}

it.each([false,true])("keeps typing through a delayed save and persists the latest cost (failure %s)", async failed => {
 let finish!: () => void;
 mocks.put.mockImplementationOnce(() => new Promise(resolve => {
  finish = () => resolve(failed ? {error:{message:"Failed earlier save"}} : {data:{}});
 }));
 await openDefaults();
 const user = userEvent.setup();
 const cost = screen.getByRole("textbox",{name:"Maximum task cost (USD)"});
 await user.type(cost,"2");
 await waitFor(() => expect(mocks.put).toHaveBeenCalledOnce(), {timeout:2000});
 expect(mocks.put.mock.calls[0][1].body.config.workQueueDefaults.maxCostUsd).toBe(12);
 expect(cost).toBeEnabled();
 expect(cost).toHaveFocus();
 await user.keyboard("3");
 expect(cost).toHaveValue("123");
 expect(mocks.put).toHaveBeenCalledOnce();
 await act(async () => finish());
 await waitFor(() => expect(mocks.put).toHaveBeenCalledTimes(2), {timeout:2000});
 expect(mocks.put.mock.calls[1][1].body.config.workQueueDefaults.maxCostUsd).toBe(123);
 expect(cost).toHaveFocus();
});
