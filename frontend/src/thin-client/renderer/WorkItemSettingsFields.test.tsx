import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { agentReadiness } from "../../renderer/test/agent-readiness-fixtures";
import { QueueRole, type WorkItemSettings } from "./WorkItemSettingsFields";

vi.mock("../../renderer/hooks/useAgentReadinessQuery", () => ({useAgentReadinessQuery: (_enabled: boolean, host: string) => ({data:{agents:host==="review-host"?[agentReadiness("deepseek-harness","DeepSeek")]:[]}})}));
vi.mock("../../renderer/components/settings/ProjectAgentRoleControls", () => ({AgentModelField: () => null}));

it.each([undefined, "default", "auto", "accept-edits", "bypass-permissions"] as const)("preserves the primary queue reviewer's approval choice (%s) when selecting DeepSeek", async permissions => {
 function Editor() {
  const [value,setValue]=useState<WorkItemSettings["reviewer"]>({harness:"codex",agentConfig:{permissions}});
  return <><QueueRole role="reviewer" label="Reviewer" value={value} hostId="review-host" onChange={setValue} onValidityChange={()=>{}}/><output data-testid="saved">{JSON.stringify(value)}</output></>;
 }
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
 render(<QueryClientProvider client={client}><Editor/></QueryClientProvider>);
 await userEvent.click(screen.getByRole("button",{name:"Reviewer harness"}));
 await userEvent.click(screen.getByRole("menuitem",{name:/DeepSeek/}));
 const saved=JSON.parse(screen.getByTestId("saved").textContent!);
 expect(saved.harness).toBe("deepseek-harness");
 expect(saved.agentConfig.permissions).toBe(permissions);
 if (!permissions || permissions==="default") {
  expect(screen.getByRole("button",{name:"Reviewer approval"})).toHaveTextContent("Read-only (default)");
  await userEvent.click(screen.getByRole("button",{name:"Reviewer approval"}));
  await userEvent.click(screen.getByRole("menuitem",{name:"Auto"}));
  expect(JSON.parse(screen.getByTestId("saved").textContent!).agentConfig.permissions).toBe("auto");
 }
});
