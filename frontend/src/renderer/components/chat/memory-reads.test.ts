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
 it.each([
  "cd /memories && cat preferences.md | head -n 20",
  "cd /memories; printf ready | cat preferences.md | head -n 20",
  "printf ready | head -n 20; cd /memories && cat preferences.md",
  "cd /memories && cd /other | cat preferences.md",
  "cd /memories; for f in preferences; do cat $f.md | head -n 20; done",
 ])("preserves the inherited directory across pipelines: %s", command => {
  expect(files(command)).toEqual(["/memories/preferences.md"]);
 });
 it.each([
  "cd /memories; printf ready | cd /other; cat preferences.md",
  "cd /memories | cat preferences.md",
  "printf ready | cd /memories; cat preferences.md",
  "(cd /memories; cat notes.md) | cat preferences.md",
 ])("does not leak a pipeline or subshell directory into other reads: %s", command => {
  expect(files(command)).toEqual([]);
 });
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

describe("compound memory reads", () => {
 const names = ["names-say-what-they-refer-to", "tight-doc-comments", "test-readability-conventions", "named-arguments-in-tests", "self-contained-prs", "no-history-in-pr-text", "isolated-integration-tests-no-signing-key"];
 const command = `cd /data/claude-memories/OctopusDeploy; for f in ${names.join(" ")}; do echo "=== $f"; sed -n '/^---$/,/^---$/!p' $f.md; done`;
 it.each([
  { command },
  { providerToolName: "Bash", input: {command, description: "Read convention memories"} },
  { toolKind: "other", input: {caller:{type:"direct"}, id:"toolu_example", input:{command,description:"Read convention memories"},name:"Bash",type:"tool_use"} },
  { input: {type:"tool-call",name:"Bash",arguments:JSON.stringify({command})} },
 ])("recognizes every memory in the reported Claude loop: %j", detail => {
  expect(activityMemoryFiles(activity(detail, "mcp_tool"), "/data/claude-memories", "/workspace")).toEqual(names.map(name => `/data/claude-memories/OctopusDeploy/${name}.md`));
 });
 it.each([
  ["for f in preferences project; do cat /memories/${f}.md; done", ["/memories/preferences.md", "/memories/project.md"]],
  ["cd /memories\nfor f in 'user preferences.md' project.md\ndo\nhead -n 10 \"$f\"\ndone", ["/memories/user preferences.md", "/memories/project.md"]],
  ["for f in /memories/preferences.md /memories/preferences.md; do cat \"${f}\"; done", ["/memories/preferences.md"]],
  ["cd /memories; cat <preferences.md", ["/memories/preferences.md"]],
  ["for d in /memories; do for f in preferences; do cat \"$d/$f.md\"; done; done", ["/memories/preferences.md"]],
  ["cat < /memories/preferences.md", ["/memories/preferences.md"]],
  ["head -20 </memories/preferences.md", ["/memories/preferences.md"]],
  ["echo ready | cat /memories/preferences.md", ["/memories/preferences.md"]],
  ["sed -n -e '/^---$/,/^---$/!p' /memories/preferences.md", ["/memories/preferences.md"]],
  ["sed --expression='/^---$/,/^---$/d' /memories/preferences.md", ["/memories/preferences.md"]],
  ["sed -n '1,20p;30,40p' /memories/preferences.md", ["/memories/preferences.md"]],
  ["bash -lc 'for f in preferences; do cat /memories/$f.md; done'", ["/memories/preferences.md"]],
  ["cat /memories/user\\ preferences.md", ["/memories/user preferences.md"]],
 ])("resolves explicit read targets: %s", (source, expected) => expect(files(source as string)).toEqual(expected));
 it.each([
  "for f in $(ls /memories); do cat /memories/$f; done",
  "for f in /memories/*.md; do cat $f; done",
  "for f in preferences; do echo /memories/$f.md; done",
  "for f in preferences; do cat '/memories/$f.md'; done",
  "for f in preferences; do cat /memories/\\$f.md; done",
  "for f in 'user preferences'; do cat /memories/$f.md; done",
  "for f in preferences; do read f; cat /memories/$f.md; done",
  "for f in preferences; do for x in one; do f=$OTHER; done; cat /memories/$f.md; done",
  "for f in preferences; do f=$OTHER; cat /memories/$f.md; done",
  "for f in preferences; do cat /memories/${f:-project}.md; done",
  "for f in preferences; do echo done; done; cat /memories/$f.md",
  "for f in preferences; do cat /memories/$f.md",
  "sed -n -e '1p' -e 'w /tmp/copy' /memories/preferences.md",
  "sed -n '1e' /memories/preferences.md",
  "sed -n -f /tmp/script /memories/preferences.md",
  "sed -n 'w /tmp/copy' < /memories/preferences.md",
  "cat <<'EOF'\nfor f in preferences; do cat /memories/$f.md; done\nEOF",
  "if condition; then cd /memories; fi; cat preferences.md",
 ])("leaves unknown or non-read requests unannotated: %s", source => expect(files(source)).toEqual([]));
 it.each(["Bash", "shell", "functions.exec_command", "run_shell_command", "shell_command"])("reads native %s command arguments and working directory", name => {
  expect(activityMemoryFiles(activity({toolName:name, arguments:JSON.stringify({command:"cat preferences.md",workdir:"/memories"})},"mcp_tool"),"/memories","/workspace")).toEqual(["/memories/preferences.md"]);
 });
 it("reads literal shell and native read calls in composite JavaScript", () => {
  const input = 'await Promise.all([tools.exec_command({cmd:"for f in preferences project; do cat $f.md; done",workdir:"/memories"}), tools.read_file({path:"/memories/third.md"})]);';
  expect(activityMemoryFiles(activity({toolName:"functions.exec",input},"mcp_tool"),"/memories","/workspace")).toEqual(["/memories/preferences.md","/memories/project.md","/memories/third.md"]);
 });
 it.each([
  'text("cat /memories/preferences.md")',
  'await tools.exec_command({cmd: dynamic})',
  'await tools.exec_command({cmd: `cat ${root}/preferences.md`})',
  'await tools.exec_command({cmd: "cat /memories/preferences.md", ...dynamic})',
  'await tools.exec_command({cmd: "cat /memories/preferences.md", [key]: dynamic})',
 ])("ignores JavaScript examples and dynamic arguments: %s", input => {
  expect(activityMemoryFiles(activity({toolName:"functions.exec",input},"mcp_tool"),"/memories","/workspace")).toEqual([]);
 });
 it.each([
  {toolName:"Bash",server:"remote",input:{command:"cat /memories/preferences.md"}},
  {command:"cat /memories/preferences.md",server:"remote"},
  {input:{type:"tool_result",name:"Bash",input:{command:"cat /memories/preferences.md"}}},
  {toolName:"Write",input:{type:"tool_use",name:"Bash",input:{command:"cat /memories/preferences.md"}}},
 ])("does not infer local reads from unrelated inputs: %j", detail => {
  expect(activityMemoryFiles(activity(detail,"mcp_tool"),"/memories","/workspace")).toEqual([]);
 });
 it("does not guess a dynamic composite working directory", () => {
  const input = 'await tools.exec_command({cmd:"cat preferences.md",workdir:chooseDirectory()});';
  expect(activityMemoryFiles(activity({toolName:"functions.exec",input},"mcp_tool"),"/memories","/memories")).toEqual([]);
 });
 it("bounds loop expansion and input size", () => {
  expect(files(`for f in ${Array.from({length:129},(_,i)=>`memory${i}`).join(" ")}; do cat /memories/$f.md; done`)).toEqual([]);
  expect(files(`cat /memories/preferences.md #${"x".repeat(262144)}`)).toEqual([]);
 });
});
