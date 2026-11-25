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
