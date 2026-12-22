import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import type { components } from "../../api/schema";
import { agentReadiness } from "../../renderer/test/agent-readiness-fixtures";
import { AdditionalReviewersEditor } from "./AdditionalReviewersEditor";

const { readiness } = vi.hoisted(() => ({ readiness: vi.fn() }));
vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({useAgentReadinessQuery: readiness}));
vi.mock("../../renderer/components/settings/ProjectAgentRoleControls", () => ({AgentModelField: ({agentId,hostId,onModelChange,onEffortChange}: {agentId:string;hostId:string;onModelChange:(s:string)=>void;onEffortChange:(s:string)=>void}) => <div><span>{hostId}:{agentId}</span><button onClick={()=>onModelChange('["deepseek-official","deepseek-v4-flash"]')}>Select model</button><button onClick={()=>onEffortChange("high")}>Select effort</button></div>}));

it("selects a ready DeepSeek additional reviewer using only the owning host and retains its configuration", async () => {
 readiness.mockImplementation((_enabled:boolean,host:string)=>({data:{agents:host==="dsh-host"?[agentReadiness("deepseek-harness","DeepSeek"),agentReadiness("opencode-v2","OpenCode",{installation:"not_installed"})]:[]}}));
 type Reviewer=components["schemas"]["WorkQueueSettings"]["reviewer"];
 function Editor(){const [value,setValue]=useState<Reviewer[]>([{harness:"codex",agentConfig:{}}]);return <><AdditionalReviewersEditor hostId="dsh-host" value={value} onChange={setValue} onValidityChange={()=>{}}/><output data-testid="saved">{JSON.stringify(value)}</output></>;}
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
 render(<QueryClientProvider client={client}><Editor/></QueryClientProvider>);
 await userEvent.click(screen.getByRole("button",{name:"Additional reviewer 1 harness"}));
 expect(screen.queryByRole("menuitem",{name:/OpenCode/})).not.toBeInTheDocument();
 await userEvent.click(screen.getByRole("menuitem",{name:/DeepSeek/}));
 expect(screen.getByRole("button",{name:"Additional reviewer 1 approval"})).toHaveTextContent("Read-only (default)");
 await userEvent.click(screen.getByRole("button",{name:"Select model"}));
 await userEvent.click(screen.getByRole("button",{name:"Select effort"}));
 await userEvent.click(screen.getByRole("button",{name:"Additional reviewer 1 approval"}));
 await userEvent.click(screen.getByRole("menuitem",{name:"Accept edits"}));
 expect(JSON.parse(screen.getByTestId("saved").textContent!)).toEqual([{harness:"deepseek-harness",agentConfig:{model:'["deepseek-official","deepseek-v4-flash"]',effort:"high",permissions:"accept-edits"}}]);
 expect(readiness).toHaveBeenCalledWith(true,"dsh-host");
 expect(screen.getByText("dsh-host:deepseek-harness")).toBeVisible();
});
