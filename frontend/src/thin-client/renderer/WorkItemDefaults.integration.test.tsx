import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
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
 const client = () => ({ GET:mocks.get, PUT:mocks.put });
 return { clientForHost:client, clientForSessionHost:client };
});

const catalog = { models:[{id:"fixture-model", label:"Fixture model", isDefault:true}] };
beforeEach(() => {
 mocks.catalog.mockResolvedValue(catalog);
 mocks.get.mockImplementation(async (path:string) => {
  if (path.endsWith("work-queue")) return {data:{defaults:{
   lead:{agent:"codex",agentConfig:{model:"fixture-model"}}, reviewer:{harness:"codex"},
   taskAgents:[], autoReview:true, autoMerge:false, mode:"chat", maxCostUsd:1,
  }}};
  if (path.endsWith("task-types")) return {data:{types:[]}};
  if (path.endsWith("settings")) return {data:{}};
  return {data:{status:"ok",project:{config:{}}}};
 });
 mocks.put.mockResolvedValue({data:{}});
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

async function openDefaults() {
 render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}>
  <TooltipProvider><RemoteProjectSettings hostId="host" projectId="project" /></TooltipProvider>
 </QueryClientProvider>);
 fireEvent.click(screen.getByRole("button",{name:"Work items"}));
 await screen.findByRole("checkbox",{name:"Automatic review"});
}

it("keeps inherited defaults when the reviewer catalog arrives and the user leaves without editing", async () => {
 let finish!: (result:typeof catalog) => void;
 mocks.catalog.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
 await openDefaults();
 await act(async () => finish(catalog));
 await waitFor(() => expect(screen.getByRole("button",{name:"Reviewer model"})).toHaveTextContent("Fixture model"));
 await act(async () => { await new Promise(resolve => setTimeout(resolve, 850)); });
 expect(mocks.put).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"General"}));
 expect(screen.queryByRole("checkbox",{name:"Automatic review"})).not.toBeInTheDocument();
 expect(mocks.put).not.toHaveBeenCalled();
});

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
