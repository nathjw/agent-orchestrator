import { render, renderHook, screen, fireEvent, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { useState, type ReactNode } from "react";
import { MemoryReadRow } from "./MemoryReadRow";
import { useMemoryReads } from "./useMemoryReads";
import { chatFixtureEmpty } from "../../lib/chat-fixture";
import type { ConversationActivity } from "../../types/conversation";

const get = vi.hoisted(() => vi.fn());
vi.mock("../../lib/host-clients", () => ({ clientForHost: (host: string) => ({ GET: (path: string, options: unknown) => get(host, path, options) }) }));
const activity: ConversationActivity = { kind: "activity", id: "read", sequence: 2, revision: 1, activityKind: "command", status: "completed", summary: "cat", createdAt: "", detail: {command: "cat /memories/user.md"}, memoryRead: { paths: ["/memories/user.md"], sessionId: "task" } };
function wrapper({ children }: { children: ReactNode }) {
 const [client] = useState(() => new QueryClient({ defaultOptions: { queries: {retry:false} } }));
 return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}
beforeEach(() => { get.mockReset(); });
it("loads the full saved file only on expansion and retains tool output", async () => {
 get.mockResolvedValue({ data: { path: "/memories/user.md", content: "Saved full memory\n<script>unsafe()</script>" } });
 render(<MemoryReadRow activity={activity} hostId="source-host"><p>Original partial output</p></MemoryReadRow>, { wrapper });
 expect(get).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button", { name: "Read memory user.md" }));
 expect(await screen.findByText(/Saved full memory/)).toBeVisible();
 expect(document.querySelector("script")).toBeNull();
 expect(get).toHaveBeenCalledWith("source-host", "/api/v1/sessions/{sessionId}/memory-file", expect.objectContaining({ params: {path:{sessionId:"task"}, query:{path:"/memories/user.md"}} }));
 expect(screen.getByText(/Current saved file/)).toBeVisible();
 expect(screen.getByText("Tool call and output")).toBeVisible();
});
it("reports unavailable files and supports retry", async () => {
 get.mockResolvedValueOnce({error:{message:"Memory file is unavailable"}}).mockResolvedValue({data:{content:"Restored memory"}});
 render(<MemoryReadRow activity={activity} hostId="host">tool</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Read memory user.md"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("Memory file is unavailable");
 fireEvent.click(screen.getByRole("button",{name:"Retry"}));
 expect(await screen.findByText("Restored memory")).toBeVisible();
});
it.each([["running","Reading memory"],["failed","Memory read failed"],["cancelled","Memory read cancelled"],["recovered","Memory read attempted"]] as const)("labels %s reads truthfully", (status,label) => {
 render(<MemoryReadRow activity={{...activity,status}} hostId="host">tool</MemoryReadRow>,{wrapper});
 expect(screen.getByRole("button",{name:`${label} user.md`})).toHaveAttribute("aria-expanded","false");
 expect(get).not.toHaveBeenCalled();
});
it("loads configuration independently of opt-in and reclassifies when the host changes",async()=>{
 get.mockImplementation(async(host:string)=>({data:{directory:host==="host-a"?"/memories":"/other",workspacePath:"/workspace"}}));
 const raw={...activity,memoryRead:undefined};
 const snapshot={...chatFixtureEmpty,sessionId:"task",items:[raw]};
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const {result,rerender}=renderHook(({host})=>useMemoryReads(snapshot,host),{initialProps:{host:"host-a"},wrapper:({children})=><QueryClientProvider client={client}>{children}</QueryClientProvider>});
 await waitFor(()=>expect(result.current.items[0]).toMatchObject({memoryRead:{paths:["/memories/user.md"],sessionId:"task"}}));
 expect(raw.memoryRead).toBeUndefined();
 expect(get.mock.calls.every(call=>call[1].endsWith("/memory-context"))).toBe(true);
 rerender({host:"host-b"});
 await waitFor(()=>expect(result.current.items[0]).not.toHaveProperty("memoryRead",expect.anything()));
});

it("shows loading and prevents a previous host's delayed file response from appearing", async () => {
 let finishOld: ((value: unknown) => void) | undefined;
 get.mockImplementation((host: string) => host === "old-host" ? new Promise(resolve => {finishOld=resolve;}) : Promise.resolve({data:{content:"New host memory"}}));
 const {rerender}=render(<MemoryReadRow activity={activity} hostId="old-host">tool</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Read memory user.md"}));
 expect(screen.getByRole("status")).toHaveTextContent("Loading memory");
 rerender(<MemoryReadRow activity={activity} hostId="new-host">tool</MemoryReadRow>);
 expect(await screen.findByText("New host memory")).toBeVisible();
 finishOld?.({data:{content:"Old host memory"}});
 await waitFor(()=>expect(screen.queryByText("Old host memory")).not.toBeInTheDocument());
});

it("uses the owning worker's memory folder for review conversations without guessing the review cwd",async()=>{
 get.mockResolvedValue({data:{directory:"/memories",workspacePath:"/memories"}});
 const absolute={...activity,memoryRead:undefined};
 const relative={...absolute,id:"relative",detail:{command:"cat user.md"}};
 const snapshot={...chatFixtureEmpty,sessionId:"review:one",items:[absolute,relative]};
 const {result}=renderHook(()=>useMemoryReads(snapshot,"host","worker",false),{wrapper});
 await waitFor(()=>expect(result.current.items[0]).toMatchObject({memoryRead:{sessionId:"worker",paths:["/memories/user.md"]}}));
 expect(result.current.items[1]).toBe(relative);
 expect(get).toHaveBeenCalledWith("host","/api/v1/sessions/{sessionId}/memory-context",expect.objectContaining({params:{path:{sessionId:"worker"}}}));
});

it.each(["native-envelope", "acp-replay"])("detects a DSH %s read on its source host before loading the saved file", async shape => {
 const path = "/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md";
 const call = {type:"tool-call",id:"call_d1319087e8ca9b7097d51226",name:"read",arguments:JSON.stringify({file_path:path})};
 const read: ConversationActivity = {...activity,activityKind:"mcp_tool",memoryRead:undefined,summary:"read",detail:{toolKind:"other",input:shape==="native-envelope"?call:{file_path:path}}};
 const snapshot = {...chatFixtureEmpty,sessionId:"dsh-task",harness:"deepseek-harness",items:[read]};
 get.mockImplementation(async(_host:string,endpoint:string)=>({data:endpoint.endsWith("/memory-context")?{directory:"/data/claude-memories",workspacePath:"/work"}:{content:"Full saved DSH memory"}}));
 function DetectedRead() {
  const annotated = useMemoryReads(snapshot,"dsh-host").items[0] as ConversationActivity;
  return annotated.memoryRead ? <MemoryReadRow activity={annotated} hostId="dsh-host">Original tool output</MemoryReadRow> : null;
 }
 render(<DetectedRead/>,{wrapper});
 const row = await screen.findByRole("button",{name:"Read memory no-posting-without-explicit-instruction.md"});
 expect(get.mock.calls.every(call=>call[1].endsWith("/memory-context"))).toBe(true);
 fireEvent.click(row);
 expect(await screen.findByText("Full saved DSH memory")).toBeVisible();
 expect(get).toHaveBeenCalledWith("dsh-host","/api/v1/sessions/{sessionId}/memory-file",expect.objectContaining({params:{path:{sessionId:"dsh-task"},query:{path}}}));
});

const markdownMemory = '---\r\nname: preferences\r\nmetadata:\r\n  type: feedback\r\n---\r\n\r\n# Saved preferences\r\n\r\nUse **plain words** and `focused tests`.\r\n\r\n- Keep changes scoped\r\n- Report results\r\n';

it("renders Markdown by default and toggles the exact source including metadata without refetching", async () => {
 get.mockResolvedValue({data:{content:markdownMemory}});
 render(<MemoryReadRow activity={activity} hostId="host">Original tool output</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Read memory user.md"}));
 expect(await screen.findByRole("heading",{name:"Saved preferences"})).toBeVisible();
 expect(screen.getByText("plain words").tagName).toBe("STRONG");
 expect(screen.getByText("focused tests").tagName).toBe("CODE");
 expect(screen.getAllByRole("listitem")).toHaveLength(2);
 expect(screen.queryByText(/metadata:/)).not.toBeInTheDocument();
 const toggle=screen.getByRole("button",{name:"Raw Markdown"});
 expect(toggle).toHaveAttribute("aria-pressed","false");
 fireEvent.click(toggle);
 expect(toggle).toHaveAttribute("aria-pressed","true");
 expect(screen.queryByRole("heading")).not.toBeInTheDocument();
 expect(screen.getByRole("region",{name:"/memories/user.md"}).querySelector("pre")?.textContent).toBe(markdownMemory);
 fireEvent.click(toggle);
 expect(screen.getByRole("heading",{name:"Saved preferences"})).toBeVisible();
 expect(toggle).toHaveAttribute("aria-pressed","false");
 expect(get).toHaveBeenCalledTimes(1);
});

it("keeps raw mode independent for each file and opens in rendered mode again", async () => {
 get.mockResolvedValue({data:{content:"# Memory body"}});
 render(<MemoryReadRow activity={{...activity,memoryRead:{sessionId:"task",paths:["/memories/user.md","/memories/project.md"]}}} hostId="host">tool</MemoryReadRow>,{wrapper});
 const disclosure=screen.getByRole("button",{name:"Read memory user.md, project.md"});
 fireEvent.click(disclosure);
 const user=within(screen.getByRole("region",{name:"/memories/user.md"}));
 const project=within(screen.getByRole("region",{name:"/memories/project.md"}));
 fireEvent.click(await user.findByRole("button",{name:"Raw Markdown"}));
 expect(user.queryByRole("heading")).not.toBeInTheDocument();
 expect(await project.findByRole("heading",{name:"Memory body"})).toBeVisible();
 fireEvent.click(disclosure);
 fireEvent.click(disclosure);
 expect(await screen.findAllByRole("heading",{name:"Memory body"})).toHaveLength(2);
 expect(screen.getAllByRole("button",{name:"Raw Markdown"}).every(button=>button.getAttribute("aria-pressed")==="false")).toBe(true);
});

it("keeps active HTML inert in rendered and raw modes", async () => {
 const content='# Safe memory\n\n<script>unsafe()</script>\n\n<img src=x onerror="unsafe()">\n\n[unsafe](javascript:unsafe())';
 get.mockResolvedValue({data:{content}});
 const {container}=render(<MemoryReadRow activity={activity} hostId="host">tool</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Read memory user.md"}));
 expect(await screen.findByRole("heading",{name:"Safe memory"})).toBeVisible();
 expect(container.querySelector('script, img, [onerror], a[href^="javascript:"]')).toBeNull();
 fireEvent.click(screen.getByRole("button",{name:"Raw Markdown"}));
 expect(container.querySelector("pre")?.textContent).toBe(content);
 expect(container.querySelector('script, img, [onerror]')).toBeNull();
});


it("preserves leading indentation in Markdown code blocks", async () => {
 get.mockResolvedValue({data:{content:"    **literal code**\n"}});
 render(<MemoryReadRow activity={activity} hostId="host">tool</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Read memory user.md"}));
 await waitFor(()=>expect(screen.getByRole("region",{name:"/memories/user.md"}).querySelector("pre code")).toHaveTextContent("**literal code**"));
});

it.each([
 ["completed","create","Created memory"], ["completed","update","Updated memory"], ["completed","write","Wrote memory"],
 ["pending","create","Creating memory"], ["running","update","Updating memory"], ["running","write","Writing memory"],
 ["failed","write","Memory write failed"], ["cancelled","write","Memory write cancelled"], ["recovered","write","Memory write attempted"],
] as const)("labels %s %s requests and loads saved content lazily", async(status,operation,label)=>{
 get.mockResolvedValue({data:{content:"# Saved preference"}});
 const write: ConversationActivity={...activity,status,memoryRead:undefined,memoryWrite:{sessionId:"task",paths:["/memories/user.md"],operation}};
 render(<MemoryReadRow activity={write} hostId="source-host" write>Original write call</MemoryReadRow>,{wrapper});
 expect(get).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:`${label} user.md`}));
 expect(await screen.findByRole("heading",{name:"Saved preference"})).toBeVisible();
 expect(screen.getByText(/status applies to the whole tool call/)).toBeVisible();
});

it("annotates writes without duplicating read targets, and reclassifies on host changes",async()=>{
 get.mockImplementation(async(host:string)=>({data:{directory:host==="host-a"?"/memories":"/other",workspacePath:"/workspace"}}));
 const raw={...activity,memoryRead:undefined,detail:{command:"cat /memories/user.md /memories/project.md; echo updated > /memories/user.md"}};
 const snapshot={...chatFixtureEmpty,sessionId:"task",items:[raw]};
 const {result,rerender}=renderHook(({host})=>useMemoryReads(snapshot,host),{initialProps:{host:"host-a"},wrapper});
 await waitFor(()=>expect(result.current.items[0]).toMatchObject({memoryWrite:{paths:["/memories/user.md"],operation:"write"},memoryRead:{paths:["/memories/project.md"]}}));
 expect(raw).not.toHaveProperty("memoryWrite");
 expect(get.mock.calls.every(call=>call[1].endsWith("/memory-context"))).toBe(true);
 rerender({host:"host-b"});
 await waitFor(()=>expect(result.current.items[0]).not.toHaveProperty("memoryWrite"));
});

it("refreshes an expanded write when the tool finishes",async()=>{
 get.mockResolvedValueOnce({error:{message:"Not created yet"}}).mockResolvedValue({data:{content:"New saved memory"}});
 const write:ConversationActivity={...activity,status:"running",memoryWrite:{sessionId:"task",paths:["/memories/user.md"],operation:"create"}};
 const {rerender}=render(<MemoryReadRow activity={write} hostId="host" write>tool</MemoryReadRow>,{wrapper});
 fireEvent.click(screen.getByRole("button",{name:"Creating memory user.md"}));
 expect(await screen.findByRole("alert")).toHaveTextContent("Not created yet");
 rerender(<MemoryReadRow activity={{...write,status:"completed"}} hostId="host" write>tool</MemoryReadRow>);
 expect(await screen.findByText("New saved memory")).toBeVisible();
});

it("renders a native Bash loop as memory rows and fetches the selected file on expansion", async () => {
 const command = "cd /memories; for f in user project; do echo \"=== $f\"; sed -n '/^---$/,/^---$/!p' $f.md; done";
 const read: ConversationActivity = {...activity,activityKind:"mcp_tool",memoryRead:undefined,summary:"Bash",detail:{input:{type:"tool_use",name:"Bash",input:{command}}}};
 const snapshot = {...chatFixtureEmpty,sessionId:"task",items:[read]};
 get.mockImplementation(async(_host:string,endpoint:string)=>({data:endpoint.endsWith("/memory-context")?{directory:"/memories",workspacePath:"/work"}:{content:"# Project conventions\nUse focused tests."}}));
 function DetectedRead() {
  const annotated = useMemoryReads(snapshot,"loop-host").items[0] as ConversationActivity;
  return annotated.memoryRead ? <MemoryReadRow activity={annotated} hostId="loop-host">Original loop output</MemoryReadRow> : null;
 }
 render(<DetectedRead/>,{wrapper});
 const row = await screen.findByRole("button",{name:"Read memory user.md, project.md"});
 expect(get.mock.calls.every(call=>call[1].endsWith("/memory-context"))).toBe(true);
 fireEvent.click(row);
 expect((await screen.findAllByRole("heading",{name:"Project conventions"}))[0]).toBeVisible();
 expect(get).toHaveBeenCalledWith("loop-host","/api/v1/sessions/{sessionId}/memory-file",expect.objectContaining({params:{path:{sessionId:"task"},query:{path:"/memories/project.md"}}}));
});
