import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { SessionApprovalPicker } from "./SessionInterfacePicker";

afterEach(cleanup);

it("keeps the inherited Bypass label visible when Chat permission discovery has no choices", () => {
	render(<SessionApprovalPicker value="bypass-permissions" modes={[]} disabled={false} onChange={vi.fn()} />);
	expect(screen.getByRole("button", { name: "Session approval" })).toHaveTextContent("Bypass permissions");
	expect(screen.getByRole("button", { name: "Session approval" })).toBeDisabled();
});

it("shows an inherited unsupported approval without offering it as a new choice", async () => {
	const change = vi.fn();
	render(<SessionApprovalPicker value="bypass-permissions" modes={["default"]} disabled={false} onChange={change} />);
	await userEvent.click(screen.getByRole("button", { name: "Session approval" }));
	expect(screen.getByRole("menuitem", { name: "Bypass permissions" })).toHaveAttribute("aria-disabled", "true");
	await userEvent.click(screen.getByRole("menuitem", { name: "Use agent permissions" }));
	expect(change).toHaveBeenCalledWith("default");
});
