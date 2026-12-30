import { TextWindows, inlineSource } from "./textWindows";
import { TextSections } from "./TextSections";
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

it("retains exact UTF-16 source and bounded sections through a multi-megabyte fenced block", async () => {
	const text = "# Intro\r\n\r\n~~~js\r\n" + "const example = '🌉';\r\n\r\n# not a heading\r\n".repeat(54000) +
		"~~~\r\n\r\n## Final landmark\r\n";
	const windows = new TextWindows(inlineSource(text));
	const signal = new AbortController().signal;
	let offset = 0;
	const { rerender, container } = render(<TextSections windows={windows} />);
	for (;;) {
		const section = windows.sections.at(-1)!;
		expect(windows.sections.length).toBeLessThanOrEqual(4);
		expect(section.text.length).toBeLessThanOrEqual(16384);
		expect(section.text).toBe(text.slice(offset, offset + section.text.length));
		expect(section.text).not.toMatch(/\r$|[\ud800-\udbff]$/);
		offset += section.text.length;
		if (!section.next) break;
		await windows.move(false, signal);
	}
	expect(offset).toBe(text.length);
	rerender(<TextSections windows={windows} />);
	expect(container.querySelector("h1")).toBeNull();
	expect(container.querySelector("code")?.textContent).toContain("# not a heading");
	expect(container.querySelector("h2")?.textContent).toBe("Final landmark");
	while (windows.sections[0].index) await windows.move(true, signal);
	expect(windows.sections[0].text).toBe("# Intro\r\n\r\n");
});

it.each(["## Final heading", "- One\n- Two", "Name | Count\n---|---\nRiver | 2", "[Map](https://example.org)"])(
	"reassembles %s across transport frames without duplicate content", async text => {
		const open = vi.fn();
		const first = text.slice(0, Math.floor(text.length / 2));
		const windows = new TextWindows({ first: { text: first, next: first.length }, size: text.length,
			read: async offset => ({ text: text.slice(offset), next: text.length }) });
		await windows.move(false, new AbortController().signal);
		const { container } = render(<TextSections windows={windows} open={open} />);
		expect(container.querySelectorAll("h3, ul, table, button.document-link")).toHaveLength(1);
		expect(windows.sections.map(s => s.text).join("")).toBe(text);
		if (text.startsWith("[")) {
			fireEvent.click(container.querySelector("button.document-link")!);
			expect(open).toHaveBeenCalledWith("https://example.org");
		}
	});

it("continues a long table without repeating its heading or dropping rows", async () => {
	const rows = Array.from({ length: 600 }, (_, i) => "Place " + i + " | Open");
	const windows = new TextWindows(inlineSource(["Name | Status", "---|---", ...rows].join("\n")));
	while (windows.sections.at(-1)?.next) await windows.move(false, new AbortController().signal);
	const { container } = render(<TextSections windows={windows} />);
	expect(container.querySelectorAll("thead")).toHaveLength(1);
	expect(container.querySelectorAll("tbody tr")).toHaveLength(600);
	expect([...container.querySelectorAll("tbody tr")].map(row => row.firstElementChild?.textContent))
		.toEqual(rows.map(row => row.split(" | ")[0]));
});

it("rebuilds an evicted anchor in sequence and only publishes the restored window after a successful retry", async () => {
	const text = "a".repeat(300000);
	const source = inlineSource(text);
	const read = vi.fn(source.read).mockRejectedValueOnce(new Error("Interrupted"));
	const windows = new TextWindows({ ...source, read });
	const controller = new AbortController();
	const original = windows.sections;
	await expect(windows.restore(14, controller.signal)).rejects.toThrow("Interrupted");
	expect(windows.sections).toBe(original);
	await windows.restore(14, controller.signal);
	expect(read.mock.calls.map(([offset]) => offset)).toEqual([98304, 98304, 196608]);
	expect(windows.sections.map(section => section.index)).toEqual([11, 12, 13, 14]);
	const restored = windows.sections;
	await windows.move(false, controller.signal, () => false);
	expect(windows.sections).toBe(restored);
	await windows.move(true, controller.signal);
	expect(windows.sections.map(section => section.index)).toEqual([10, 11, 12, 13]);
});
