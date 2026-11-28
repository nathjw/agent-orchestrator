// Harnesses supported by the current Chat provider-switch flow.
export const CHAT_SWITCH_TARGETS = [
	"claude-code", "codex", "opencode", "opencode-v2", "kimi", "qwen", "deepseek-harness",
] as const;
// Terminal targets that accept the handoff note on their command line.
export const TERMINAL_SWITCH_TARGETS = [
	...CHAT_SWITCH_TARGETS, "copilot",
] as const;
// One-shot Terminal targets remain available in Chat.
export const TERMINAL_ONE_SHOT_TARGETS: ReadonlySet<string> = new Set(["deepseek-harness"]);
