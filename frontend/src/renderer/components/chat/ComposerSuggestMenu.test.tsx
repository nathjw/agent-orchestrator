import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ComposerSuggestMenu } from "./ComposerSuggestMenu";

afterEach(() => vi.restoreAllMocks());

describe("suggestion scroll fades", () => {
	it.each(["skill", "file"] as const)("observes the portalled %s list on every opening", async (kind) => {
		vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(64);
		vi.spyOn(Element.prototype, "scrollHeight", "get").mockReturnValue(640);
		const menu = <div className="relative"><ComposerSuggestMenu id="fade-suggestions" kind={kind}
			items={Array.from({ length: 20 }, (_, index) => ({ label: `Result ${index}`, value: `result-${index}` }))}
			highlighted={0} onPick={vi.fn()} onDismiss={vi.fn()} /></div>;
		const view = render(menu);
		for (let opening = 0; opening < 2; opening++) {
			const list = await screen.findByRole("listbox");
			await waitFor(() => expect(list).toHaveAttribute("data-fade-end"));
			expect(list).not.toHaveAttribute("data-fade-start");
			list.scrollTop = 576;
			fireEvent.scroll(list);
			expect(list).toHaveAttribute("data-fade-start");
			expect(list).not.toHaveAttribute("data-fade-end");
			list.scrollTop = 0;
			fireEvent.scroll(list);
			expect(list).not.toHaveAttribute("data-fade-start");
			expect(list).toHaveAttribute("data-fade-end");
			view.rerender(<div />);
			if (opening === 0) view.rerender(menu);
		}
	});
});
