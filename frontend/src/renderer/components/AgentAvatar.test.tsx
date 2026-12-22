import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { AgentAvatar } from "./AgentAvatar";
import codexLogo from "../assets/agents/codex.svg";

describe("AgentAvatar", () => {
	it("renders a single mark when the brand reads on both themes", () => {
		render(<AgentAvatar provider="codex" />);

		expect(screen.getByRole("img", { name: "codex" })).toHaveAttribute("src", codexLogo);
	});

	it("gives every harness a theme-safe brand mark", () => {
		const providers = ["claude-code", "codex", "deepseek-harness", "opencode-v2"];
		render(
			<>
				{providers.map((provider) => (
					<AgentAvatar key={provider} provider={provider} />
				))}
			</>,
		);

		for (const provider of providers) {
			const name = provider === "opencode-v2" ? "OpenCode" : provider;
			const mark = screen.getByRole("img", { name });
			expect(mark).toHaveAttribute("title", name);
			expect(mark.tagName === "IMG" || mark.querySelectorAll("img").length === 2).toBe(true);
		}
	});
});
