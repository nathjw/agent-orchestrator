import { screen } from "@testing-library/react";
import type userEvent from "@testing-library/user-event";

type User = ReturnType<typeof userEvent.setup>;

export async function pickWorkflow(user: User, picker: HTMLElement, ref: string) {
	await user.click(picker);
	if (!ref) return user.click(await screen.findByRole("button", { name: "Default" }));
	const input = await screen.findByRole("searchbox", { name: "Search workflows and versions" });
	await user.type(input, ref);
	await user.keyboard("{Enter}");
}

export async function duplicateWorkflow(user: User) {
	await user.click(screen.getByRole("button", { name: "Duplicate as new" }));
	await user.click(await screen.findByRole("button", { name: "Create draft" }));
}
