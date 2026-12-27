import { fireEvent, screen, within } from "@testing-library/react";

export function header(name: string | RegExp) {
	fireEvent.click(within(screen.getByRole("banner")).getByRole("button", { name }));
}

export function choose(name: string) {
	header(/^Choose view/);
	fireEvent.click(within(screen.getByRole("dialog", { name: "Views" })).getByRole("button", { name }));
}

export function menu(name: string | RegExp) {
	header("Menu");
	fireEvent.click(within(screen.getByRole("dialog", { name: "Menu" })).getByRole("button", { name }));
}

export function more(name: string) {
	header("More");
	fireEvent.click(within(screen.getByRole("dialog", { name: "More" })).getByRole("button", { name }));
}
