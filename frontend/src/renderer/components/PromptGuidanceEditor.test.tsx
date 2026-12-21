import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { PromptGuidanceEditor, promptGuidanceError, resolvePromptGuidance, type PromptGuidance } from "./PromptGuidanceEditor";

const defaults = { implementation: "Built-in implementation", review: "Built-in review", planning: "Built-in planning" };
function Editor() {
 const [value, setValue] = useState<PromptGuidance>({});
 return <PromptGuidanceEditor value={value} inherited={resolvePromptGuidance(defaults, { review: "Host review" })} scope="project" onChange={setValue} />;
}
describe("prompt guidance", () => {
 it("inherits per category, edits project advice and resets to the host", () => {
  render(<Editor />);
  const review = screen.getByRole("textbox", { name: "Code review" });
  expect(review).toHaveAttribute("placeholder", "Host review");
  expect(screen.queryByRole("button", { name: "Reset Code review to inherited guidance" })).not.toBeInTheDocument();
  expect(screen.getByRole("textbox", { name: "Planning and outputs" })).toHaveAttribute("placeholder", defaults.planning);
  fireEvent.change(review, { target: { value: "Project review\nCheck races" } });
  expect(review).toHaveValue("Project review\nCheck races");
  expect(screen.getByText("Custom project guidance")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Reset Code review to inherited guidance" }));
  expect(review).toHaveValue("");
  expect(review).toHaveAttribute("placeholder", "Host review");
  expect(screen.queryByRole("button", { name: "Reset Code review to inherited guidance" })).not.toBeInTheDocument();
 });
 it("offers a reset only for host overrides and identifies the built-in fallback", () => {
  const onChange = vi.fn();
  render(<PromptGuidanceEditor inherited={defaults} value={{ review: "Check races" }} scope="host" onChange={onChange} />);
  expect(screen.getByRole("textbox", { name: "Code review" })).toHaveAccessibleDescription("Custom host guidance");
  expect(screen.getByRole("textbox", { name: "Planning and outputs" })).toHaveAccessibleDescription("Using built-in guidance");
  expect(screen.getAllByRole("button", { name: /Reset/ })).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "Reset Code review to inherited guidance" }));
  expect(onChange).toHaveBeenCalledWith({});
 });
 it("bounds UTF-8 bytes and permits empty overrides to inherit", () => {
  expect(promptGuidanceError({ review: "é".repeat(8193) })).toBe("review");
  expect(promptGuidanceError({ planning: "bad\0text" })).toBeDefined();
  expect(promptGuidanceError({ review: "x".repeat(16384) })).toBeUndefined();
  expect(resolvePromptGuidance(defaults, { review: " \n", implementation: "Custom" })).toEqual({ ...defaults, implementation: "Custom" });
 });
});
