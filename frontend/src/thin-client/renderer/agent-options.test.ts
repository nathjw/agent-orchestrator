import { expect, it } from "vitest";
import { AGENT_OPTIONS } from "../../renderer/lib/agent-options";

it("offers only the supported hard-fork harnesses", () => {
 expect([...AGENT_OPTIONS].sort()).toEqual([
  "claude-code", "codex", "copilot", "deepseek-harness", "docker-agent", "gemini", "grok", "kimi", "opencode", "opencode-v2", "qwen",
 ]);
});
