import { describe, expect, it } from "vitest";
import { activityMemoryFiles } from "./activity-step";
import type { ConversationActivity } from "../../types/conversation";

const activity = (detail: ConversationActivity["detail"], activityKind: ConversationActivity["activityKind"] = "command"): ConversationActivity => ({
 kind: "activity", id: "read", sequence: 1, revision: 1, activityKind, status: "completed", summary: "", createdAt: "", detail,
});
const files = (command: string) => activityMemoryFiles(activity({ command }), "/memories", "/workspace");

describe("memory reads", () => {
 it.each([
  "cat /memories/preferences.md",
  "head -n 20 /memories/preferences.md",
  "tail --lines 5 /memories/preferences.md",
  "sed -n '1,80p' /memories/preferences.md",
  "env LANG=C command cat '/memories/preferences.md'",
  "bash -lc 'cat /memories/preferences.md'",
  "cd /memories && cat preferences.md",
  "cat ../memories/preferences.md | head -20",
 ])("detects a literal shell read: %s", command => expect(files(command)).toEqual(["/memories/preferences.md"]));
 it("finds and deduplicates multiple files, including spaces", () => {
  expect(files("cat '/memories/user preferences.md' /memories/project.md && cat /memories/project.md")).toEqual(["/memories/user preferences.md", "/memories/project.md"]);
 });
 it.each([
  "echo 'cat /memories/preferences.md'", "cat --help /memories/preferences.md", "(cd /memories; echo ready); cat preferences.md", "ls /memories/preferences.md", "touch /memories/preferences.md",
  "cat /memories-other/preferences.md", "cat /memories/../secret.md", "cat /memories",
  "sed -i 's/a/b/' /memories/preferences.md", "sed -n 'w output.md' /memories/preferences.md",
  "cat $MEMORY/preferences.md", "cat /memories/*.md", "python -c 'print(\"/memories/preferences.md\")'",
  "cat <<'EOF'\ncat /memories/preferences.md\nEOF",
 ])("does not mistake other work for a memory read: %s", command => expect(files(command)).toEqual([]));
 it.each(["Read", "read_file", "readFile", "read_text_file"])("recognizes %s file arguments", name => {
  expect(activityMemoryFiles(activity({ providerToolName: name, input: { file_path: "/memories/preferences.md" } }, "mcp_tool"), "/memories", "/workspace")).toEqual(["/memories/preferences.md"]);
 });
 it("uses argument cwd and multiple paths", () => {
  expect(activityMemoryFiles(activity({ toolName: "read_multiple_files", arguments: { paths: ["preferences.md", "project.md"], cwd: "/memories" } }, "mcp_tool"), "/memories", "/workspace")).toEqual(["/memories/preferences.md", "/memories/project.md"]);
 });
 it("ignores writes, output, and unknown tools", () => {
  for (const name of ["Write", "edit_file", "custom_tool"]) expect(activityMemoryFiles(activity({ providerToolName: name, input: { path: "/memories/preferences.md" }, output: "cat /memories/preferences.md" }, "mcp_tool"), "/memories", "/workspace")).toEqual([]);
 });
 it("matches Windows paths using host semantics", () => {
  expect(activityMemoryFiles(activity({ providerToolName: "Read", input: { file_path: "C:\\Memories\\folder\\..\\Preferences.md" } }, "mcp_tool"), "c:\\memories", "C:\\work")).toEqual(["c:/Memories/Preferences.md"]);
 });
 it("recognizes ACP read categories and locations without a named tool", () => {
  expect(activityMemoryFiles(activity({ toolKind: "read", locations: [{path: "/memories/preferences.md"}] }, "mcp_tool"), "/memories", "/workspace")).toEqual(["/memories/preferences.md"]);
 });
 it.each([
  { summary: "read", detail: { toolKind: "other", input: { file_path: "/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md" } } },
  { detail: { toolName: "read", arguments: '{"file_path":"/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md"}' } },
  { detail: { providerToolName: "read", input: '{"file_path":"/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md"}' } },
  { detail: { toolKind: "other", input: { type: "tool-call", id: "call_d1319087e8ca9b7097d51226", name: "read", arguments: '{"file_path":"/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md"}' } } },
 ])("recognizes DSH read arguments: %j", ({summary, detail}) => {
  const read = { ...activity(detail, "mcp_tool"), summary: summary ?? "Agent tool" };
  expect(activityMemoryFiles(read, "/data/claude-memories", "/workspace")).toEqual(["/data/claude-memories/OctopusDeploy/no-posting-without-explicit-instruction.md"]);
 });
 it.each(['{"file_path":', 'null', '[]', 'true', '"/memories/preferences.md"'])("ignores malformed or non-object encoded arguments: %s", input => {
  expect(activityMemoryFiles(activity({toolName:"read",input}, "mcp_tool"), "/memories", "/workspace")).toEqual([]);
 });
 it.each([
  {input:{type:"tool-result",name:"read",arguments:'{"file_path":"/memories/preferences.md"}'}},
  {input:{type:"tool-call",name:"write",arguments:'{"file_path":"/memories/preferences.md"}'}},
  {toolName:"read",server:"remote-files",arguments:'{"file_path":"/memories/preferences.md"}'},
  {toolName:"write",input:{type:"tool-call",name:"read",arguments:'{"file_path":"/memories/preferences.md"}'}},
 ])("does not infer reads from results, writes, or remote MCP inputs: %j", detail => {
  expect(activityMemoryFiles(activity(detail, "mcp_tool"), "/memories", "/workspace")).toEqual([]);
 });
 it("does not treat a descriptive ACP title as a read tool name", () => {
  const read = {...activity({toolKind:"other",input:{file_path:"/memories/preferences.md"}}, "mcp_tool"),summary:"read this memory later"};
  expect(activityMemoryFiles(read, "/memories", "/workspace")).toEqual([]);
 });
 it("requires a configured directory", () => {
  expect(activityMemoryFiles(activity({ command: "cat /memories/preferences.md" }), "", "/workspace")).toEqual([]);
 });
});
