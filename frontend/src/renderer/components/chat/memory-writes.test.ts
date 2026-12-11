import { describe, expect, it } from "vitest";
import { activityMemoryWrites } from "./memory-writes";
import type { ConversationActivity } from "../../types/conversation";

const activity = (detail: ConversationActivity["detail"], activityKind: ConversationActivity["activityKind"] = "command"): ConversationActivity => ({
	kind: "activity", id: "write", sequence: 1, revision: 1, activityKind, status: "completed", summary: "", createdAt: "", detail,
});
const writes = (command: string) => activityMemoryWrites(activity({ command }), "/memories", "/workspace");
const target = (operation = "write", path = "/memories/preferences.md") => [{ path, operation }];

describe("memory write requests", () => {
	it.each([
		"cat > /memories/preferences.md <<'EOF'\nnew content\nEOF",
		"printf '%s' text >> '/memories/preferences.md'",
		"echo text | tee /memories/preferences.md",
		"env LANG=C command tee -a /memories/preferences.md",
		"bash -lc 'echo text > /memories/preferences.md'",
		"cd /memories && echo text > preferences.md",
		"python3 -c 'from pathlib import Path; Path(\"/memories/preferences.md\").write_text(\"text\")'",
		"python3 - <<'PY'\nfrom pathlib import Path\nPath('/memories/preferences.md').write_text('text')\nPY",
		"python3 - <<'PY'\nwith open('/memories/preferences.md', 'w') as f:\n f.write('text')\nPY",
	])("recognizes writes in shell input: %s", command => expect(writes(command)).toEqual(target()));

	it("recognizes the screenshot's Python root, path joins and conditional index update", () => {
		expect(writes(`python3 - <<'PY'
from pathlib import Path
root=Path('/memories')
(root/'preferences.md').write_text('''---
name: preferences
---
Example: Path('/memories/not-written.md').write_text('not code')
''')
p=root/'MEMORY.md'
s=p.read_text()
line='- Preferences'
if line not in s: p.write_text(s+line)
PY`)).toEqual([...target(), ...target("write", "/memories/MEMORY.md")]);
	});
	it("recognizes edits and explicit creates", () => {
		expect(writes("sed -i 's/old/new/' /memories/preferences.md")).toEqual(target("update"));
		expect(writes("python -c 'open(\"/memories/preferences.md\", mode=\"x\").write(\"hi\")'")).toEqual(target("create"));
	});
	it.each(["Write", "write_file", "writeFile", "write_text_file", "Edit", "edit_file", "MultiEdit", "create_file"])("recognizes native %s calls", name => {
		expect(activityMemoryWrites(activity({providerToolName:name,input:{file_path:"/memories/preferences.md"}}, "mcp_tool"), "/memories", "/workspace"))
			.toEqual(target(name === "create_file" ? "create" : name.toLowerCase().includes("edit") ? "update" : "write"));
	});
	it("decodes DSH native envelopes and JSON arguments", () => {
		expect(activityMemoryWrites(activity({input:{type:"tool-call",name:"edit",arguments:'{"file_path":"/memories/preferences.md"}'}}, "mcp_tool"), "/memories", "/workspace")).toEqual(target("update"));
	});
	const patch = "*** Begin Patch\n*** Add File: /memories/preferences.md\n+text\n*** Update File: /memories/MEMORY.md\n@@\n-old\n+new\n*** End Patch";
	it("recognizes patch paths without scanning added content", () => {
		expect(activityMemoryWrites(activity({toolName:"apply_patch",input:patch}, "mcp_tool"), "/memories", "")).toEqual([...target("create"), ...target("update", "/memories/MEMORY.md")]);
		expect(writes(`apply_patch <<'PATCH'\n${patch}\nPATCH`)).toEqual([...target("create"), ...target("update", "/memories/MEMORY.md")]);
	});
	it("recognizes shell and patch calls inside functions.exec", () => {
		const code = `await tools.exec_command({cmd: "echo hi > preferences.md", workdir: "/memories"}); await tools.apply_patch(${JSON.stringify(patch)});`;
		expect(activityMemoryWrites(activity({toolName:"functions.exec",input:code}, "mcp_tool"), "/memories", "/workspace")).toEqual([...target(), ...target("update", "/memories/MEMORY.md")]);
	});
	it.each([
		"cat /memories/preferences.md", "echo 'echo hi > /memories/preferences.md'", "echo 'Path(\"/memories/preferences.md\").write_text(\"hi\")'",
		"cat <<'EOF'\npython -c 'Path(\"/memories/preferences.md\").write_text(\"hi\")'\nEOF",
		"python3 - <<'PY'\n# Path('/memories/preferences.md').write_text('hi')\nprint(\"Path('/memories/preferences.md').write_text('hi')\")\nPY",
		"python3 - <<'PY'\np=Path('/memories/preferences.md')\np=get_other_path()\np.write_text('hi')\nPY",
		"python3 external-script.py /memories/preferences.md",
		"python3 -c 'open(\"/memories/preferences.md\", \"r\").read()'",
		"echo hi > /memories-other/preferences.md", "echo hi > /memories/../secret.md", "echo hi > $ROOT/preferences.md",
		"(cd /memories; echo ready); echo hi > preferences.md", "tee --help /memories/preferences.md",
	])("does not infer writes from unrelated or dynamic input: %s", command => expect(writes(command)).toEqual([]));
	it("ignores tool outputs, remote MCP servers and result envelopes", () => {
		for (const detail of [
			{toolName:"write",server:"remote-files",input:{path:"/memories/preferences.md"}},
			{input:{type:"tool-result",name:"write",arguments:{path:"/memories/preferences.md"}}},
			{toolName:"custom_tool",input:{path:"/memories/preferences.md"},output:"echo hi > /memories/preferences.md"},
			{toolName:"exec",input:'const example = "echo hi > /memories/preferences.md"; await tools.exec_command({cmd: example});'},
		]) expect(activityMemoryWrites(activity(detail,"mcp_tool"), "/memories", "/workspace")).toEqual([]);
	});
	it("uses host path semantics and bounds scans", () => {
		expect(activityMemoryWrites(activity({toolName:"Edit",input:{file_path:"C:\\Memories\\Preferences.md"}},"mcp_tool"),"c:\\memories", "C:\\work")).toEqual(target("update","c:/Memories/Preferences.md"));
		expect(writes(" ".repeat(262145)+"echo hi > /memories/preferences.md")).toEqual([]);
		expect(activityMemoryWrites(activity({command:"echo hi > /memories/preferences.md"}),"", "/workspace")).toEqual([]);
	});
});

it("uses structured file changes, excluding deletions and renames",()=>{
 const files = [
  {path:"/memories/new.md",status:"added" as const,additions:1,deletions:0},
  {path:"/memories/preferences.md",status:"modified" as const,additions:1,deletions:1},
  {path:"/memories/removed.md",status:"deleted" as const,additions:0,deletions:1},
  {path:"/memories/moved.md",status:"renamed" as const,additions:0,deletions:0},
 ];
 expect(activityMemoryWrites(activity({files},"file_change"),"/memories","/workspace")).toEqual([...target("create","/memories/new.md"),...target("update")]);
});

it("recognizes pipeline targets and normalized input cwd",()=>{
 expect(writes("some-command | tee /memories/preferences.md")).toEqual(target());
 expect(activityMemoryWrites(activity({command:"echo hi > preferences.md",input:{workdir:"/memories"}}),"/memories","/workspace")).toEqual(target());
 expect(activityMemoryWrites(activity({toolKind:"edit",locations:[{path:"/memories/preferences.md"}]},"mcp_tool"),"/memories","/workspace")).toEqual(target("update"));
});

it("resolves chained Python path joins",()=>{
 expect(writes("python3 -c 'from pathlib import Path; root=Path(\"/memories\"); (root / \"folder\" / \"preferences.md\").write_text(\"hi\")'"))
  .toEqual(target("write","/memories/folder/preferences.md"));
});

it.each([
	"cat > preferences.md <<'EOF'\nPrefer (focused) tests\n| Check | Result |\n| --- | --- |\nEOF",
	"python3 - <<'PY'\nfrom pathlib import Path\nPath('preferences.md').write_text('Prefer focused tests')\nPY",
])("keeps the known cwd for a relative heredoc write: %s", command => {
	expect(activityMemoryWrites(activity({ command, cwd: "/memories" }), "/memories", "/workspace")).toEqual(target());
});

it("does not let heredoc content hide real shell control operators", () => {
	const command = "(cd /memories; cat > preferences.md <<'EOF'\nPrefer (focused) tests\nEOF\n); echo other > preferences.md";
	expect(writes(command)).toEqual([]);
});
