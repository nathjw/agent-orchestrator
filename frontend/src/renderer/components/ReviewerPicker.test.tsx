import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { ReviewerPicker } from "./ReviewerPicker";
import { TooltipProvider } from "./ui/tooltip";
const { catalog } = vi.hoisted(() => ({catalog:{selectionMode:"catalog",models:[
  {id:"large",label:"Large",isDefault:true,efforts:["low","high"],defaultEffort:"low"},
  {id:"small",label:"Small",efforts:["low"],defaultEffort:"low"},
  {id:"offline",label:"Offline",unavailableReason:"Not available"},
]}}));
vi.mock("../hooks/useAgentModelsQuery", () => ({agentModelsQueryOptions: () => ({queryKey:["models"],queryFn:async()=>catalog})}));
vi.mock("../hooks/useOfferedModels", () => ({useOfferedModels: (_agent: string, models: unknown[]) => ({models:models??[]})}));
vi.mock("../hooks/useAgentManagementMenu", () => ({useAgentManagementMenu: () => ({})}));
beforeEach(() => {catalog.selectionMode="catalog";});
function show(effort="high") {
  const onConfigChange=vi.fn(), onAgentChange=vi.fn();
  const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
  render(<QueryClientProvider client={client}><TooltipProvider><ReviewerPicker defaultHarness="codex" value="codex" model={catalog.selectionMode==="mode"?"":"large"} mode={catalog.selectionMode==="mode"?"large":""} effort={effort} allowInherit={false} ariaLabel="Reviewer settings" onConfigChange={onConfigChange} onAgentChange={onAgentChange}/></TooltipProvider></QueryClientProvider>);
  return {onConfigChange,onAgentChange};
}
async function menu(label:string) {
  await screen.findByText("Large");
  await userEvent.click(screen.getByRole("button",{name:"Reviewer settings"}));
  await userEvent.click(await screen.findByRole("menuitem",{name:new RegExp(`^${label}`)}));
}
it("keeps explicit task harness selection without clearing its model", async () => {
  const {onAgentChange}=show();
  await menu("Agent");
  await userEvent.click(await screen.findByRole("menuitemradio",{name:/^Codex/i}));
  expect(onAgentChange).not.toHaveBeenCalled();
});
it("drops an effort unsupported by the selected model", async () => {
  const {onConfigChange}=show();
  await menu("Model");
  await userEvent.click(await screen.findByRole("menuitemradio",{name:"Small"}));
  expect(onConfigChange).toHaveBeenCalledWith({model:"small"});
});
it("preserves an effort supported by the selected model", async () => {
  const {onConfigChange}=show("low");
  await menu("Model");
  await userEvent.click(await screen.findByRole("menuitemradio",{name:"Small"}));
  expect(onConfigChange).toHaveBeenCalledWith({model:"small",effort:"low"});
});
it("cannot pick an unavailable model", async () => {
  const {onConfigChange}=show();
  await menu("Model");
  expect(await screen.findByRole("menuitemradio",{name:/Offline/})).toHaveAttribute("aria-disabled","true");
  expect(onConfigChange).not.toHaveBeenCalled();
});
it("saves mode-based selections without a model override", async () => {
  catalog.selectionMode="mode";
  const {onConfigChange}=show("low");
  await menu("Mode");
  await userEvent.click(await screen.findByRole("menuitemradio",{name:"Small"}));
  expect(onConfigChange).toHaveBeenCalledWith({mode:"small",effort:"low"});
});
