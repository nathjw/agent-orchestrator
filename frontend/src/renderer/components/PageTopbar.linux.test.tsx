import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useUiStore } from "../stores/ui-store";

vi.mock("./NotificationCenter", () => ({ NotificationCenter: () => <button type="button" aria-label="Notifications" /> }));

vi.mock("../lib/platform", async (importOriginal) => {
	const actual = await importOriginal<typeof import("../lib/platform")>();
	return {
		...actual,
		isLinuxPlatform: () => true,
		isMacPlatform: () => false,
	};
});

const { PageTopbar, PageTopbarTitle } = await import("./PageTopbar");

describe("PageTopbar on Linux", () => {
	afterEach(() => vi.unstubAllEnvs());
	beforeEach(() => {
		useUiStore.setState({ isSidebarOpen: true });
	});

	it("keeps title padding stable when the sidebar is off-canvas", () => {
		useUiStore.setState({ isSidebarOpen: false });
		render(<PageTopbar lead={<PageTopbarTitle data-testid="title">Board</PageTopbarTitle>} />);

		const header = screen.getByTestId("title").closest("header");
		expect(header?.style.paddingLeft).toBe("var(--space-4_5)");
	});

	it("keeps the default title padding while the sidebar is open", () => {
		render(<PageTopbar lead={<PageTopbarTitle data-testid="title">Board</PageTopbarTitle>} />);

		expect(screen.getByTestId("title").closest("header")?.style.paddingLeft).toBe("var(--space-4_5)");
	});

	it("keeps normal title padding with the thin client's separate collapsed rail", () => {

		useUiStore.setState({ isSidebarOpen: false });
		render(<PageTopbar lead={<PageTopbarTitle data-testid="title">Board</PageTopbarTitle>} />);
		expect(screen.getByTestId("title").closest("header")?.style.paddingLeft).toBe("var(--space-4_5)");
	});
});
