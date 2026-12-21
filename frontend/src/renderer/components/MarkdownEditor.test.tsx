import userEvent from "@testing-library/user-event";
import { render, screen } from "@testing-library/react";
import { MarkdownEditor } from "./MarkdownEditor";

describe("MarkdownEditor", () => {
	it("renders the source and reports edits without recreating the editor", () => {
		const onChange = vi.fn();
		const { rerender } = render(<MarkdownEditor filePath="README.md" onChange={onChange} value="# Hello" />);
		const editor = screen.getByRole("textbox", { name: "Edit README.md" });
		expect(editor.querySelector(".cm-content")).toHaveTextContent("# Hello");
		expect(screen.getByRole("toolbar", { name: "Markdown formatting" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Bold" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Bulleted list" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Insert link" })).toBeInTheDocument();

		rerender(<MarkdownEditor filePath="README.md" onChange={onChange} value="# Hello" />);
		expect(editor.querySelector(".cm-content")).toHaveTextContent("# Hello");
		expect(onChange).not.toHaveBeenCalled();
	});

	it("highlights memory fields and Markdown markers without changing the source", () => {
		const value = "---\nname: example\nmetadata:\n  type: project\n---\n\n**Why:** Use `test` and ~~remove~~ [links](file.md).";
		const onChange = vi.fn();
		const { container } = render(<MarkdownEditor variant="memory" filePath="example.md" value={value} onChange={onChange} />);
		const lines = [...container.querySelectorAll(".cm-line")];
		expect(lines.map(line => line.textContent).join("\n")).toBe(value);
		const tokens = [...container.querySelectorAll(".cm-line span")].map(span => span.textContent);
		expect(tokens).toEqual(expect.arrayContaining(["name", "type", "**", "Why:", "`", "test", "~~", "remove", "file.md"]));
		expect(onChange).not.toHaveBeenCalled();
	});

	it("keeps local edits when the source value refreshes", async () => {
		const user = userEvent.setup();
		const onChange = vi.fn();
		const { rerender } = render(<MarkdownEditor filePath="README.md" onChange={onChange} value="# Hello" />);
		const content = screen.getByRole("textbox", { name: "Edit README.md" }).querySelector(".cm-content");
		expect(content).not.toBeNull();

		await user.click(content!);
		await user.type(content!, "!");
		expect(content).toHaveTextContent("!# Hello");

		rerender(<MarkdownEditor filePath="README.md" onChange={onChange} value="# Refreshed from disk" />);
		expect(content).toHaveTextContent("!# Hello");
		expect(content).not.toHaveTextContent("Refreshed from disk");
	});

	it("preserves CRLF line endings when emitting edits", async () => {
		const user = userEvent.setup();
		const onChange = vi.fn();
		const { container } = render(<MarkdownEditor filePath="README.md" onChange={onChange} value={"# Hello\r\n\r\nWorld"} />);
		const content = container.querySelector(".cm-content");
		expect(content).not.toBeNull();

		await user.click(content!);
		await user.type(content!, "!");

		expect(onChange).toHaveBeenLastCalledWith("!# Hello\r\n\r\nWorld");
	});
});


it("locks source and formatting while read-only without losing the editor", async () => {
 const onChange = vi.fn();
 const { rerender } = render(<MarkdownEditor filePath="MEMORY.md" ariaLabel="Memory Markdown" value="# Index" onChange={onChange} />);
 const content = screen.getByRole("textbox", { name: "Memory Markdown" });
 expect(content).toHaveAttribute("contenteditable", "true");
 rerender(<MarkdownEditor filePath="MEMORY.md" ariaLabel="Memory Markdown" value="# Index" onChange={onChange} readOnly />);
 expect(content).not.toHaveAttribute("contenteditable", "true");
 expect(screen.getByRole("button", { name: "Bold" })).toBeDisabled();
 await userEvent.click(screen.getByRole("button", { name: "Bold" }));
 expect(onChange).not.toHaveBeenCalled();
 rerender(<MarkdownEditor filePath="MEMORY.md" ariaLabel="Memory Markdown" value="# Index" onChange={onChange} />);
 expect(content).toHaveAttribute("contenteditable", "true");
 expect(content).toHaveTextContent("# Index");
 expect(screen.getByRole("button", { name: "Bold" })).toBeEnabled();
});
