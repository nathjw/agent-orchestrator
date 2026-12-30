import { fireEvent, render } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { createMarkdownRenderer, FileMarkdown, Markdown, PlainPrompt } from "./Markdown";

it("renders Desktop emoji only in prose, leaving literal tokens and link targets alone", () => {
	const open = vi.fn();
	const literal = ["🧭 :river_atlas: :constructor:", "tools/:robot:/run C:\\repo\\:robot: :robot:.txt file-:robot:.md",
		"echo :robot:", "$ printf ':robot:'", "git commit -m ':robot:'", "/review :robot:", "ao --label=:robot:"];
	const url = "https://example.org/:robot:/run";
	const text = ["(:robot:), **:white_check_mark:**! *:+1:* \\:robot:.", "- :rocket:.", "- :robot::rocket:",
		...literal, "[Inspect](" + url + ") " + url, "`:robot:` and ``a  `b` & <c>!``", "~~~js\nconst label = ':robot:';\n~~~"].join("\n\n");
	const { container, getByText } = render(<Markdown text={text} open={open} />);
	expect(container.textContent).toContain("(🤖), ✅! 👍 :robot:.");
	expect(container.querySelector("strong")?.textContent).toBe("✅");
	expect(container.querySelector("ul")?.textContent).toBe("🚀.🤖🚀");
	for (const value of literal) expect(container.textContent).toContain(value);
	expect(container.textContent).toContain(url);
	fireEvent.click(getByText("Inspect"));
	expect(open).toHaveBeenCalledWith(url);
	expect([...container.querySelectorAll("code")].map(node => node.textContent)).toEqual([":robot:", "a  `b` & <c>!", "const label = ':robot:';"]);
	expect(container.querySelector("pre code")?.className).toBe("");
});

it("re-lexes streamed fragments, excerpts and table cells without changing the source", () => {
	const open = vi.fn();
	const { container, rerender } = render(<Markdown text="Ready :rob" open={open} />);
	expect(container.textContent).toBe("Ready :rob");
	const text = "Ready :robot: `:robot:`\n\n|Label|\n|---|\n|:robot: `a  b`|";
	rerender(<Markdown text={text} open={open} />);
	expect(container.querySelector("p")?.textContent).toBe("Ready 🤖 :robot:");
	expect(container.querySelector("td")?.textContent).toBe("🤖 a  b");
	rerender(<>{createMarkdownRenderer()(text)}</>);
	expect(container.querySelector("p")?.textContent).toBe("Ready 🤖 :robot:");
	expect(container.querySelector("td code")?.textContent).toBe("a  b");
});

it("falls back to bounded literal output when emoji exhaust the shared node budget", () => {
	const markdown = createMarkdownRenderer(vi.fn());
	const text = ":robot: ".repeat(6100);
	const { container } = render(<>{markdown(text)}{markdown("**:robot:**")}</>);
	expect([...container.querySelectorAll(".literal")].map(p => p.textContent)).toEqual([text, "**:robot:**"]);
});

it("keeps plain prompts plain while protecting code, links and escapes", () => {
	const text = "**Ready :robot:**  `:robot:` \\:robot:\n\n- :rocket: [help](https://example.org/:robot:)\n\n~~~\n:robot:\n~~~";
	const { container } = render(<PlainPrompt text={text} />);
	expect(container.textContent).toBe(text.replace(":robot:", "🤖").replace(":rocket:", "🚀"));
	expect(container.querySelector("strong, code, a, button, li")).toBeNull();
});

it("keeps file Markdown anchors and literal shortcodes independent of chat formatting", () => {
	const { container } = render(<FileMarkdown text={"# :robot:\n\n- `:robot:`\n\n~~~\n:robot:\n~~~"} />);
	expect(container.querySelector("[data-anchor] h1")?.textContent).toBe(":robot:");
	expect(container.querySelector("li[data-anchor] code")?.textContent).toBe(":robot:");
	expect(container.querySelector("pre")?.tabIndex).toBe(0);
	expect(container.querySelector(".inline-code, [data-shortcode]")).toBeNull();
});
