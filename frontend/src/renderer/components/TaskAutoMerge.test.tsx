import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { TaskAutoMergeEditor, TaskAutoMergeField } from "./TaskAutoMerge";
const api=vi.hoisted(()=>({get:vi.fn(),put:vi.fn(),host:vi.fn()}));
vi.mock("../hooks/useHostConnection",()=>({useConnectedHosts:()=>["host-a"]}));
vi.mock("../lib/host-clients",()=>({clientForSessionHost:(host:string)=>{api.host(host);return {GET:api.get,PUT:api.put};}}));
beforeEach(()=>vi.clearAllMocks());
const policy={taskId:"lead",enabled:false,revision:0,owner:"task",state:"off",reason:"Daemon Auto Merge is off"};
function editor(){const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});return render(<QueryClientProvider client={cache}><TaskAutoMergeEditor sessionId="child" hostId="host-a" /></QueryClientProvider>);}
it("shows explicit unchecked opt-in with future PR scope",async()=>{
 const change=vi.fn();render(<TaskAutoMergeField value={false} onChange={change}/>);
 expect(screen.getByRole("checkbox")).not.toBeChecked();expect(screen.getByText(/current and future PRs/)).toBeVisible();
 await userEvent.setup().click(screen.getByRole("checkbox"));expect(change).toHaveBeenCalledWith(true);
});
it("edits the root policy on the selected host using the saved revision",async()=>{
 api.get.mockResolvedValue({data:policy});api.put.mockResolvedValue({data:{...policy,enabled:true,revision:1,state:"pending",reason:"Waiting for review"}});editor();
 await screen.findByRole("switch");await userEvent.setup().click(screen.getByRole("switch"));
 await waitFor(()=>expect(api.put).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/auto-merge",{params:{path:{sessionId:"lead"}},body:{enabled:true,revision:0}}));
 expect(api.host).toHaveBeenLastCalledWith("host-a");await screen.findByText("Waiting for review");
 expect(screen.getByRole("status")).toHaveTextContent("Waiting");
 expect(screen.getByRole("switch")).toBeChecked();
});
it.each([["pending","Waiting"],["blocked","Blocked"],["merged","Merged"]])("shows %s with a reason and prevents competing queue edits",async(state,label)=>{
 api.get.mockResolvedValue({data:{...policy,owner:"queue",state,reason:"Queue policy"}});editor();
 expect(await screen.findByRole("switch")).toBeDisabled();expect(screen.getByRole("status")).toHaveTextContent(label);
 expect(screen.getByText("Queue policy")).toBeVisible();
 expect(api.put).not.toHaveBeenCalled();
});
it("surfaces a failed edit and reloads current policy",async()=>{
 api.get.mockResolvedValue({data:policy});api.put.mockResolvedValue({error:{error:{code:"AUTO_MERGE_CONFLICT",message:"Policy changed"}}});editor();
 await screen.findByRole("switch");await userEvent.setup().click(screen.getByRole("switch"));
 expect(await screen.findByRole("alert")).toBeVisible();await waitFor(()=>expect(api.get).toHaveBeenCalledTimes(2));
});
it("keeps the composer compact and opens scope help without opting in",async()=>{
 const user=userEvent.setup();const change=vi.fn();
 render(<TaskAutoMergeField value={false} onChange={change} compact/>);
 const checkbox=screen.getByRole("checkbox",{name:"Auto Merge PRs"});
 expect(checkbox).not.toBeChecked();
 expect(screen.queryByText(/current and future PRs/)).not.toBeInTheDocument();
 const info=screen.getByRole("button",{name:"About Auto Merge PRs"});
 expect(info).toHaveAttribute("title",expect.stringContaining("current and future PRs"));
 await user.click(info);
 expect(await screen.findByRole("dialog",{name:"Auto Merge PRs"})).toHaveTextContent(/Separate from GitHub auto-merge/);
 expect(change).not.toHaveBeenCalled();
 await user.keyboard("{Escape}");
 await waitFor(()=>expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
 expect(info).toHaveFocus();
 await user.keyboard("{Enter}");
 expect(await screen.findByRole("dialog")).toHaveTextContent(/even when the agent is idle/);
 expect(change).not.toHaveBeenCalled();
});

it("keeps the inspector concise while making the full scope accessible",async()=>{
 api.get.mockResolvedValue({data:policy});editor();
 expect(await screen.findByRole("switch",{name:"Auto Merge PRs"})).not.toBeChecked();
 expect(screen.getByRole("status")).toHaveTextContent("Off");
 expect(screen.queryByText(policy.reason)).not.toBeInTheDocument();
 expect(screen.queryByText(/even when the agent is idle/)).not.toBeInTheDocument();
 await userEvent.setup().click(screen.getByRole("button",{name:"About Auto Merge PRs"}));
 expect(await screen.findByRole("dialog")).toHaveTextContent(/even when the agent is idle/);
 expect(api.put).not.toHaveBeenCalled();
});
