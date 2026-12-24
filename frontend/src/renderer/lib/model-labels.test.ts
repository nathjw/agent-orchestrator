import { describe, expect, it } from "vitest";
import { distinctRouteLabels, modelIdLabel, modelGroupLabel, providerQualifiedChoice, readableModelLabel } from "./model-labels";

describe("readableModelLabel", () => {
	it("names a routed model by its last part", () => {
		expect(readableModelLabel("openrouter/anthropic/claude-haiku-4.5")).toBe("Claude Haiku 4.5");
	});
});

describe("modelIdLabel", () => {
	it("names a routed model and keeps the provider visible", () => {
		expect(modelIdLabel('["litellm", "deepseek-v4.1-flash"]')).toBe("DeepSeek V4.1 Flash (LiteLLM)");
		expect(modelIdLabel('["openai-codex","org/gpt-5.5"]')).toBe("GPT-5.5 (OpenAI Codex · org)");
		expect(modelIdLabel('["Lab","Custom Model"]')).toBe("Custom Model (Lab)");
	});

	it.each(["local/deepseek", "opus[1m]", "default", "[broken", '["one"]', '["a",2]', '["a"," "]', '["a","b","c"]'])(
		"preserves non-route %s", id => expect(modelIdLabel(id)).toBe(id),
	);
});

describe("distinctRouteLabels", () => {
	it("keeps unique names and distinguishes shared names by provider or full model path", () => {
		const models = [
			{ id: '["local","solo"]', label: "My model" },
			{ id: '["litellm","flash"]', label: "Quick" },
			{ id: '["local","team/flash"]', label: "Quick" },
			{ id: '["local","team/flash-v2"]', label: "Quick" },
			{ id: "standard", label: "Standard" },
			{ id: '["litellm","standard"]', label: "Standard" },
			{ id: "[broken", label: "Invalid" },
		];
		const labels = distinctRouteLabels(models);
		expect(models.map(model => labels.get(model.id))).toEqual([
			"My model", "Quick (LiteLLM)", "Quick (local · team/flash)", "Quick (local · team/flash-v2)",
			undefined, "Standard (LiteLLM)", undefined,
		]);
	});
});

describe("providerQualifiedChoice", () => {
	it("formats provider headings independently of harness-specific group suppression", () => {
		expect(modelGroupLabel("opencode", "opencode-v2")).toBe("OpenCode");
		expect(modelGroupLabel("opencode-go", "opencode-v2")).toBe("OpenCode Go");
		expect(modelGroupLabel("OpenRouter Custom", "opencode-v2")).toBe("OpenRouter Custom");
		expect(providerQualifiedChoice({ value: "opencode/model", name: "Model" }, "opencode-v2"))
			.toMatchObject({ group: "opencode", groupName: "OpenCode" });
	});

	it("names a running agent's model as its catalog does, under its provider", () => {
		expect(providerQualifiedChoice({ value: "openai-codex/gpt-6.1-sol", name: "openai-codex/GPT-6.1 Sol" }, "deepseek-harness"))
			.toEqual({ value: "openai-codex/gpt-6.1-sol", name: "GPT-6.1 Sol", group: "OpenAI Codex" });
		expect(providerQualifiedChoice({ value: "openai-codex/gpt-5.5", name: "openai-codex/gpt-5.5" }, "deepseek-harness").name).toBe("GPT-5.5");
	});

	it("leaves a choice alone that is already grouped or not named by its provider", () => {
		const grouped = { value: "anthropic/claude-opus", name: "anthropic/claude-opus", group: "Anthropic" };
		expect(providerQualifiedChoice(grouped, "deepseek-harness")).toBe(grouped);
		const plain = { value: "anthropic/claude-opus", name: "Claude Opus" };
		expect(providerQualifiedChoice(plain, "deepseek-harness")).toBe(plain);
	});

	it.each(["opencode-v2"])("keeps %s provider identities even when model names match", (harness) => {
		for (const [provider, groupName] of [
			["opencode", "OpenCode"],
			["opencode-go", "OpenCode Go"],
			["opencode-zen", "OpenCode Zen"],
			["zai-coding-plan", "Z.ai Coding Plan"],
			["custom-provider", "Custom Provider"],
		]) {
			const choice = { value: `${provider}/deepseek-v4-flash`, name: "DeepSeek V4 Flash" };
			expect(providerQualifiedChoice(choice, harness)).toEqual({ ...choice, group: provider, groupName });
			expect(providerQualifiedChoice({ ...choice, name: `${provider}/${choice.name}` }, harness))
				.toEqual({ ...choice, group: provider, groupName });
		}
	});

	it.each(["opencode-v2"])("preserves %s's own provider grouping", (harness) => {
		const choice = { value: "opencode-go/deepseek-v4-flash", name: "DeepSeek V4 Flash", group: "go", groupName: "OpenCode Go" };
		expect(providerQualifiedChoice(choice, harness)).toBe(choice);
	});
});
