import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { AgentAvatar } from "./AgentAvatar";
import codexLogo from "../assets/agents/codex.svg";

function themeSources(name: string) {
	const mark = screen.getByRole("img", { name });
	return Array.from(mark.querySelectorAll("img"), (img) => img.getAttribute("src"));
}

describe("AgentAvatar", () => {
	it("renders a single mark when the brand reads on both themes", () => {
		render(<AgentAvatar provider="codex" />);

		expect(screen.getByRole("img", { name: "codex" })).toHaveAttribute("src", codexLogo);
	});

	it("gives every harness a theme-safe brand mark", () => {
		const providers = ["claude-code", "codex", "deepseek-harness", "opencode", "opencode-v2"];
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
});
