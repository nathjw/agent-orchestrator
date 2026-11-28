import { AGENT_OPTIONS, agentLabel } from "./agent-options";

describe("AGENT_OPTIONS", () => {
	it("offers exactly the supported harnesses without duplicates", () => {
		expect([...AGENT_OPTIONS].sort()).toEqual([
			"claude-code", "codex", "copilot", "deepseek-harness", "docker-agent",
			"gemini", "grok", "kimi", "opencode", "opencode-v2", "qwen",
		]);
	});
	it("uses the concise DeepSeek display name", () => {
		expect(agentLabel("deepseek-harness")).toBe("DeepSeek");
	});

	it("exposes OpenCode 2 as a distinct worker option", () => {
		expect(AGENT_OPTIONS).toContain("opencode-v2");
		expect(agentLabel("opencode-v2")).toBe("OpenCode 2");
		expect(agentLabel("opencode")).toBe("OpenCode");
	});
});
