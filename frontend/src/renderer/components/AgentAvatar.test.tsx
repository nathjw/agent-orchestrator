import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { AgentAvatar } from "./AgentAvatar";
import dockerAgentDarkLogo from "../assets/agents/docker-agent-dark.svg";
import dockerAgentLightLogo from "../assets/agents/docker-agent-light.svg";
import geminiLogo from "../assets/agents/gemini.svg";

function themeSources(name: string) {
	const mark = screen.getByRole("img", { name });
	return Array.from(mark.querySelectorAll("img"), (img) => img.getAttribute("src"));
}

describe("AgentAvatar", () => {
	it("renders a single mark when the brand reads on both themes", () => {
		render(<AgentAvatar provider="gemini" />);

		expect(screen.getByRole("img", { name: "gemini" })).toHaveAttribute("src", geminiLogo);
	});

	it("gives every harness a theme-safe brand mark", () => {
		const providers = ["claude-code", "codex", "copilot", "deepseek-harness", "docker-agent", "gemini", "grok", "kimi", "opencode", "opencode-v2", "qwen"];
		render(
			<>
				{providers.map((provider) => (
					<AgentAvatar key={provider} provider={provider} />
				))}
			</>,
		);

		for (const provider of providers) {
			const mark = screen.getByRole("img", { name: provider });
			expect(mark.tagName === "IMG" || mark.querySelectorAll("img").length === 2).toBe(true);
		}
	});

	it("reuses the OpenCode brand marks for OpenCode 2", () => {
		render(
			<>
				<AgentAvatar provider="opencode" />
				<AgentAvatar provider="opencode-v2" />
			</>,
		);

		expect(themeSources("opencode-v2")).toEqual(themeSources("opencode"));
	});
	it("renders the official Docker Agent light and dark marks", () => {
		render(<AgentAvatar provider="docker-agent" />);

		expect(themeSources("docker-agent")).toEqual([dockerAgentLightLogo, dockerAgentDarkLogo]);
	});
});
