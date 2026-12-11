import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { InspectionContent, inspectionType } from "./inspection-content";
afterEach(cleanup);
it("defaults context to native JSON and switches to readable paragraphs including thinking", () => {
	const raw = { type: "thinking", thinking: "First\n\nSecond" };
	render(<InspectionContent kind="thinking" text={raw.thinking} raw={raw} rawSource="native" defaultRaw />);
	expect(screen.getByRole("button", { name: "Raw JSON" })).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByText(/"thinking": "First/)).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Parsed text" }));
	expect(screen.getByText("First Second").textContent).toBe("First\n\nSecond");
});
it("keeps timeline parsed and puts tool input before its result with a raw option", () => {
	const { container } = render(
		<InspectionContent
			kind="tool_call"
			text="legacy output"
			detail={{ command: "git status", output: "legacy output" }}
			raw={{ type: "tool_use", name: "shell", input: { command: "git status" } }}
			resultText="working tree clean"
		/>,
	);
	expect(screen.getByRole("button", { name: "Parsed text" })).toHaveAttribute("aria-pressed", "true");
	expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["Input", "Result"]);
	expect(container.querySelector("pre")?.textContent).not.toContain("legacy output");
	fireEvent.click(screen.getByRole("button", { name: "Raw JSON" }));
	expect(screen.getByText(/"type": "tool_use"/)).toBeVisible();
});
it("shows missing raw coverage honestly and classifies roles consistently", () => {
	render(<InspectionContent kind="tool_result" text="Available result" defaultRaw />);
	expect(screen.getByText(/Raw JSON was not retained/)).toBeVisible();
	expect(inspectionType("user_request").label).toBe("User request");
	expect(inspectionType("tool_result").group).toBe("results");
	expect(inspectionType("reasoning").label).toBe("Thinking");
});

it("opts into Markdown without changing raw JSON or the default plain text", () => {
	const text = "# Plan\n\n**Check** the change.\n\n- First step\n\n| Result | Status |\n| --- | --- |\n| Tests | Passed |\n\n```ts\nconst ok = true;\n```";
	const raw = { content: text };
	const { container, unmount } = render(<InspectionContent kind="thinking" text={text} raw={raw} defaultRaw />);
	expect(screen.queryByRole("button", { name: "Render Markdown" })).not.toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Parsed text" }));
	expect(container.querySelector("pre")).toHaveTextContent("# Plan");
	const toggle = screen.getByRole("button", { name: "Render Markdown" });
	expect(toggle).toHaveAttribute("aria-pressed", "false");
	fireEvent.click(toggle);
	expect(toggle).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByRole("heading", { name: "Plan" })).toBeVisible();
	expect(container.querySelector("strong")).toHaveTextContent("Check");
	expect(screen.getByRole("listitem")).toHaveTextContent("First step");
	expect(screen.getByRole("table")).toHaveTextContent("TestsPassed");
	expect(container.querySelector("pre code")).toHaveTextContent("const ok = true;");
	fireEvent.click(screen.getByRole("button", { name: "Raw JSON" }));
	expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(raw, null, 2));
	fireEvent.click(screen.getByRole("button", { name: "Parsed text" }));
	expect(screen.getByRole("heading", { name: "Plan" })).toBeVisible();
	fireEvent.click(screen.getByRole("button", { name: "Render Markdown" }));
	expect(container.querySelector("pre")?.textContent).toBe(text);
	unmount();
	render(<InspectionContent kind="thinking" text={text} />);
	expect(screen.getByRole("button", { name: "Render Markdown" })).toHaveAttribute("aria-pressed", "false");
});
it("keeps tool input and schemas as code while rendering descriptions and results", () => {
	const input = { command: "echo **literal**" };
	const { container, rerender } = render(<InspectionContent kind="tool_call" detail={{ input }} resultText="## Result\n\n**Passed**" />);
	fireEvent.click(screen.getByRole("button", { name: "Render Markdown" }));
	expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(input, null, 2));
	expect(container.querySelector("strong")).toHaveTextContent("Passed");
	const schema = { type: "object", description: "**literal**" };
	rerender(<InspectionContent kind="tool_definition" raw={{ description: "**Read** a file", input_schema: schema }} />);
	expect(container.querySelector("strong")).toHaveTextContent("Read");
	expect(container.querySelector("pre")?.textContent).toBe(JSON.stringify(schema, null, 2));
});
it("renders captured HTML, links and images without active content or resource requests", () => {
	const text = '<script>alert(1)</script>\n\n<img src="https://example.com/raw.png" onerror="alert(1)">\n\n[web](https://example.com) [file](/private/file) [artifact](ao://sessions/project/owner/artifacts/page.html)\n\n![remote](https://example.com/image.png)';
	const { container } = render(<InspectionContent kind="assistant_response" text={text} />);
	fireEvent.click(screen.getByRole("button", { name: "Render Markdown" }));
	expect(container.querySelector("script, img, a, iframe")).toBeNull();
	expect(screen.getByText("remote")).toBeVisible();
	expect(container.textContent).toContain('<script>alert(1)</script>');
});
