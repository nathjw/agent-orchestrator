import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { useState } from "react";
import { TaskWorkflowFields } from "./TaskWorkflowFields";
import { workflowFields, type WorkflowDraft } from "../hooks/useTaskTypes";
const api=vi.hoisted(()=>({get:vi.fn()}));
vi.mock("../lib/host-clients",()=>({clientForSessionHost:(host:string)=>({GET:()=>api.get(host)})}));
afterEach(()=>{cleanup();vi.clearAllMocks();});
it("scopes workflow capabilities to the selected host and retains unsupported selection visibly",async()=>{
 api.get.mockImplementation(async(host:string)=>host==="new"?{data:{types:[{type:"implementation",eligibility:{}},{type:"planning",eligibility:{}},{type:"pr_review",eligibility:{}}]}}:{error:{message:"not found"}});
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 function Form({host}:{host:string}){const [value,onChange]=useState<WorkflowDraft>({});return <QueryClientProvider client={cache}><TaskWorkflowFields value={value} onChange={onChange} hostId={host}/></QueryClientProvider>;}
 const view=render(<Form host="new"/>);
 await waitFor(()=>expect(screen.getByRole("option",{name:"Planning"})).toBeEnabled());
 await userEvent.setup().selectOptions(screen.getByRole("combobox",{name:"Task type"}),"planning");
 view.rerender(<Form host="old"/>);
 await screen.findByRole("alert");
 expect(screen.getByRole("combobox",{name:"Task type"})).toHaveValue("planning");
 expect(screen.getByRole("option",{name:"PR Review"})).toBeDisabled();
 expect(api.get).toHaveBeenCalledWith("old");
});
it("drops irrelevant workflow fields from every request",()=>{
 const stale:WorkflowDraft={taskType:"planning",requestedOutput:"plan",review:{pr:"7",publish:true}};
 expect(workflowFields(stale)).toEqual({taskType:"planning",requestedOutput:"plan"});
 expect(workflowFields({...stale,taskType:"implementation"})).toEqual({});
 expect(workflowFields({...stale,taskType:"pr_review"})).toEqual({taskType:"pr_review",review:stale.review});
});
