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

export function pull(name: string) {
	const action = screen.getByRole("button", { name: "Refresh " + name });
	const pane = action.parentElement!;
	const finger = (clientY: number) => ({ identifier: 5, clientX: 80, clientY });
	fireEvent.touchStart(pane, { touches: [finger(20)] });
	fireEvent.touchMove(pane, { touches: [finger(120)] });
	fireEvent.touchEnd(pane, { touches: [], changedTouches: [finger(120)] });
}
