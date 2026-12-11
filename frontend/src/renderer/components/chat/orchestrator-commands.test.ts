import { describe, expect, it } from "vitest";
import type { ConversationActivity } from "../../types/conversation";
import { activityOrchestratorCommands } from "./orchestrator-commands";

function activity(detail: ConversationActivity["detail"], activityKind: ConversationActivity["activityKind"] = "command"): ConversationActivity {
	return { kind: "activity", id: "call", sequence: 1, revision: 0, activityKind, status: "completed", summary: "Tool", detail, createdAt: "2026-12-01T00:00:00Z" };
}

describe("Orchestrator command requests", () => {
	it.each([
		["/usr/bin/env FOO=x /bin/timeout 5 command -- /opt/ao guide review", ["ao guide review"]],
		['value=$(ao session ls); echo "$(ao guide review)"', ["ao session ls", "ao guide review"]],
		["echo '$(ao guide review)'", []],
		["echo ignored\\; ao guide review", []],
		["ao guide coordination --json", ["ao guide coordination --json"]],
		["cd /work && env AO_PROJECT_ID=p /opt/ao guide --json coordination; git status", ["ao guide --json coordination"]],
		["cat README.md; ao session ls --json && ao guide review | head -50", ["ao session ls --json", "ao guide review"]],
		["printf input | ao render --stdin || ao --help", ["ao render --stdin", "ao --help"]],
		["bash -lc 'ao guide review --json; ao session get task'", ["ao guide review --json", "ao session get task"]],
		["(ao guide review) & ao guide review\nao future-command --flag", ["ao guide review", "ao guide review", "ao future-command --flag"]],
		["if true; then command ao guide review; fi", ["ao guide review"]],
		["timeout 20 sudo -u worker ao session ls > sessions.json", ["ao session ls > sessions.json"]],
		["ao send --session worker --message 'Run ao guide review; then stop'", ["ao send --session worker --message 'Run ao guide review; then stop'"]],
		["# ao guide review\necho 'ao guide coordination'; printf '%s' 'ao session ls'", []],
		["cat <<'EOF'\nao guide review\nEOF\nrg 'ao guide' README.md", []],
		["command -v ao; which ao; not-ao guide review; cat /bin/ao", []],
	])("extracts requests from %s", (command, expected) => {
		expect(activityOrchestratorCommands(activity({ command }))).toEqual(expected);
	});

	it.each([
		["bash -lc 'git status\nao guide review'", ["ao guide review"]],
		['bash -lc "git status\nao guide review"', ["ao guide review"]],
		["bash -lc 'ao guide review\nao session ls'", ["ao guide review", "ao session ls"]],
		['bash -lc "ao guide review\nao session ls"', ["ao guide review", "ao session ls"]],
		['bash -lc "echo $(ao session ls)"', ["ao session ls"]],
		["bash -lc 'echo $(ao session ls)'", ["ao session ls"]],
		['bash -lc "echo \\$(ao session ls)"', ["ao session ls"]],
		['bash -lc "echo $(ao session ls); echo $(ao session ls)"', ["ao session ls", "ao session ls"]],
		['bash -lc "echo $(ao session ls); ao session ls"', ["ao session ls", "ao session ls"]],
		['bash -lc "echo $(ao session ls); echo \\$(ao session ls)"', ["ao session ls", "ao session ls"]],
		["bash -lc 'bash -lc \"echo $(ao session ls)\"'", ["ao session ls"]],
		['bash -lc "ao send --message __ao_expansion_0__$(ao guide review)"', ["ao guide review", "ao send --message __ao_expansion_0__$(ao guide review)"]],
		['bash -lc "ao send --message $(ao guide review)"', ["ao guide review", "ao send --message $(ao guide review)"]],
	])("preserves inline-shell invocation boundaries: %s", (command, expected) => {
		expect(activityOrchestratorCommands(activity({ command }))).toEqual(expected);
	});

	it("preserves multiline inline shells inside composite tool calls", () => {
		const command = "bash -lc 'git status\nao guide review\nao session ls'";
		const input = `await tools.exec_command({cmd: ${JSON.stringify(command)}});`;
		expect(activityOrchestratorCommands(activity({ toolName: "functions.exec", input }, "mcp_tool")))
			.toEqual(["ao guide review", "ao session ls"]);
	});

	it.each([
		{ providerToolName: "Bash", input: { command: "ao guide review --json" } },
		{ toolName: "functions.exec_command", arguments: JSON.stringify({ cmd: "ao guide review --json" }) },
		{ input: { type: "tool-call", name: "bash", arguments: JSON.stringify({ command: "ao guide review --json" }) } },
	])("supports native shell envelopes: %j", detail => {
		expect(activityOrchestratorCommands(activity(detail, "mcp_tool"))).toEqual(["ao guide review --json"]);
	});

	it("reads literal shell inputs inside composite JavaScript without treating prose as commands", () => {
		const code = `
			// tools.exec_command({cmd: "ao guide ignored"})
			const example = 'tools.exec_command({cmd: "ao guide ignored"})';
			await Promise.allSettled([
				tools.exec_command({cmd: "cd /work && ao guide review --json; git status"}),
				tools.exec_command({cmd: \`ao session ls --json\`}),
				tools.exec_command({cmd: dynamic, justification: "ao guide ignored"}),
				tools.other({cmd: "ao guide ignored"})
			]);`;
		expect(activityOrchestratorCommands(activity({ toolName: "functions.exec", input: code }, "mcp_tool")))
			.toEqual(["ao guide review --json", "ao session ls --json"]);
	});

	it("prefers normalized input and ignores output, summaries and unrelated tools", () => {
		expect(activityOrchestratorCommands(activity({ command: "ao guide review", input: { command: "ao guide review" }, output: "ao guide other" }))).toEqual(["ao guide review"]);
		expect(activityOrchestratorCommands(activity({ toolName: "Read", input: { command: "ao guide review" }, output: "ao guide other" }, "mcp_tool"))).toEqual([]);
		expect(activityOrchestratorCommands(activity({ toolName: "functions.exec", input: "invalid source {" }, "mcp_tool"))).toEqual([]);
	});
});
