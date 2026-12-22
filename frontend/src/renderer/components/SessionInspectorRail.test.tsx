import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { createRef, useRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { INSPECTOR_SPRING_MS, SessionInspectorRail, inspectorSizing } from "./SessionInspectorRail";

import userEvent from "@testing-library/user-event";
import { inspectorMaxWidthCss } from "../lib/inspector-width";
import { PageTopbarSurface } from "./PageTopbar";
import { TooltipProvider } from "./ui/tooltip";

vi.mock("motion/react", () => ({ useReducedMotion: () => false }));

describe("SessionInspectorRail session navigation", () => {
	const splitRef = createRef<HTMLDivElement>();
	const rail = (sessionKey: string, isOpen: boolean) => <TooltipProvider><SessionInspectorRail
		sessionKey={sessionKey}
		isOpen={isOpen}
		settledClosed={!isOpen}
		sizing={inspectorSizing("summary")}
		splitRef={splitRef}
	><input aria-label="Inspector draft" defaultValue="preserved" /></SessionInspectorRail></TooltipProvider>;

	it.each([[false, true], [true, false], [true, true], [false, false]])(
		"restores %s → %s across sessions without animating or remounting content",
		(from, to) => {
			const { rerender, container } = render(rail("first", from));
			const draft = screen.getByLabelText("Inspector draft");
			rerender(rail("second", to));
			expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "instant");
			expect(container.querySelector('[data-slot="inspector-gap"]')).toHaveAttribute("data-motion", "instant");
			expect(screen.getByLabelText("Inspector draft")).toBe(draft);
			expect(draft).toHaveValue("preserved");
			// Background updates must not re-enable the route transition.
			rerender(rail("second", to));
			expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "instant");
		},
	);

	it("animates explicit toggles in the current session, then snaps on navigation", () => {
		const { rerender, container } = render(rail("first", false));
		rerender(rail("first", true));
		expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "animated");
		expect(container.querySelector('[data-slot="inspector-gap"]')).toHaveAttribute("data-motion", "animated");
		rerender(rail("first", false));
		expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "animated");
		rerender(rail("second", true));
		expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "instant");
		rerender(rail("second", false));
		expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "animated");
	});

	it("settles a close from session navigation before paint", () => {
		const onClose = vi.fn();
		const closing = (sessionKey: string, isOpen: boolean) => <TooltipProvider><SessionInspectorRail
			sessionKey={sessionKey}
			isOpen={isOpen}
			settledClosed={false}
			onCloseAnimationComplete={onClose}
			sizing={inspectorSizing("summary")}
			splitRef={splitRef}
		>content</SessionInspectorRail></TooltipProvider>;
		const { rerender } = render(closing("first", true));
		rerender(closing("second", false));
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("settles an in-session close when the panel's slide ends", () => {
		const onClose = vi.fn();
		const closing = (isOpen: boolean) => <TooltipProvider><SessionInspectorRail
			sessionKey="first"
			isOpen={isOpen}
			settledClosed={false}
			onCloseAnimationComplete={onClose}
			sizing={inspectorSizing("summary")}
			splitRef={splitRef}
		>content</SessionInspectorRail></TooltipProvider>;
		const { rerender } = render(closing(true));
		rerender(closing(false));
		expect(onClose).not.toHaveBeenCalled();
		const panel = screen.getByTestId("panel-inspector");
		const end = new Event("transitionend");
		Object.defineProperty(end, "propertyName", { value: "transform" });
		fireEvent(panel, end);
		expect(onClose).toHaveBeenCalledTimes(1);
	});

	it("settles an in-session close when its slide never reports an end", () => {
		vi.useFakeTimers();
		try {
			const onClose = vi.fn();
			const closing = (isOpen: boolean) => <TooltipProvider><SessionInspectorRail
				sessionKey="first"
				isOpen={isOpen}
				settledClosed={false}
				onCloseAnimationComplete={onClose}
				sizing={inspectorSizing("summary")}
				splitRef={splitRef}
			><span data-testid="inspector-child">content</span></SessionInspectorRail></TooltipProvider>;
			const { rerender } = render(closing(true));
			rerender(closing(false));
			// A child's transition is not the panel's slide.
			const childEnd = new Event("transitionend", { bubbles: true });
			Object.defineProperty(childEnd, "propertyName", { value: "transform" });
			fireEvent(screen.getByTestId("inspector-child"), childEnd);
			expect(onClose).not.toHaveBeenCalled();
			act(() => vi.advanceTimersByTime(INSPECTOR_SPRING_MS + 100));
			expect(onClose).toHaveBeenCalledTimes(1);
			expect(screen.getByTestId("panel-inspector")).toHaveAttribute("data-motion", "instant");
		} finally {
			vi.useRealTimers();
		}
	});
});

function Rail({ isOpen = true, files = false }) {
	const splitRef = useRef<HTMLDivElement>(null);
	const sizing = inspectorSizing(files ? "files" : "summary");
	const style = { "--session-inspector-max-width": inspectorMaxWidthCss(sizing.maxPercent, sizing.chatMinWidth) } as React.CSSProperties;
	return (
		<TooltipProvider>
			<PageTopbarSurface notifications>
				<div ref={splitRef} style={style}>
					<SessionInspectorRail sessionKey="test" isOpen={isOpen} settledClosed={!isOpen} sizing={sizing} splitRef={splitRef}>
						<p>Inspector content</p>
					</SessionInspectorRail>
				</div>
			</PageTopbarSurface>
		</TooltipProvider>
	);
}

describe("inspector width toggle", () => {
	let splitWidth = 1600;
	beforeEach(() => {
		splitWidth = 1600;
		window.localStorage.clear();
		window.localStorage.setItem("ao.inspector.widthPx", "480");
		vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => splitWidth);
	});
	afterEach(() => vi.restoreAllMocks());

	const panel = () => screen.getByTestId("panel-inspector");
	const gap = () => document.querySelector<HTMLElement>('[data-slot="inspector-gap"]')!;
	const expand = () => screen.getByRole("button", { name: "Expand inspector to maximum width" });
	const restore = () => screen.getByRole("button", { name: "Restore previous inspector width" });
	const preferredWidth = () => panel().style.getPropertyValue("--ao-inspector-w");

	it("expands both panel and gap to the live ceiling and restores the saved width repeatedly", () => {
		render(<Rail />);
		const normalWidth = panel().style.width;
		for (let repeat = 0; repeat < 2; repeat++) {
			fireEvent.pointerDown(expand(), { clientX: 600, pointerId: 1 });
			expect(document.body).not.toHaveClass("is-resizing-x");
			fireEvent.click(expand());
			expect(restore()).toHaveAttribute("aria-pressed", "true");
			expect(panel().style.width).toBe("var(--session-inspector-max-width)");
			expect(gap().style.width).toBe(panel().style.width);
			expect(preferredWidth()).toBe("480px");
			expect(window.localStorage.getItem("ao.inspector.widthPx")).toBe("480");
			fireEvent.click(restore());
			expect(panel().style.width).toBe(normalWidth);
			expect(gap().style.width).toBe(normalWidth);
			expect(expand()).toHaveAttribute("aria-pressed", "false");
		}
	});

	it("supports keyboard activation", async () => {
		const user = userEvent.setup();
		render(<Rail />);
		await user.tab();
		expect(expand()).toHaveFocus();
		await user.keyboard("{Enter}");
		expect(restore()).toHaveFocus();
		await user.keyboard(" ");
		expect(expand()).toHaveFocus();
		expect(preferredWidth()).toBe("480px");
	});

	it("preserves the preference through narrow windows and inspector view changes", async () => {
		splitWidth = 712;
		const { rerender } = render(<Rail />);
		fireEvent.click(expand());
		rerender(<Rail files />);
		expect(preferredWidth()).toBe("300px");
		expect(restore()).toHaveAttribute("aria-pressed", "true");
		splitWidth = 1600;
		fireEvent.resize(window);
		await waitFor(() => expect(preferredWidth()).toBe("480px"));
		fireEvent.click(restore());
		expect(preferredWidth()).toBe("480px");
		expect(window.localStorage.getItem("ao.inspector.widthPx")).toBe("480");
	});

	it("keeps the toggle hidden when closed and retains the previous width on reopen", () => {
		const { rerender } = render(<Rail />);
		fireEvent.click(expand());
		rerender(<Rail isOpen={false} />);
		expect(screen.queryByRole("button")).toBeNull();
		expect(gap().style.width).toBe("0px");
		rerender(<Rail />);
		fireEvent.click(restore());
		expect(preferredWidth()).toBe("480px");
	});

	it("hands sizing back to dragging from the expanded painted width", () => {
		render(<Rail />);
		fireEvent.click(expand());
		vi.spyOn(gap(), "getBoundingClientRect").mockReturnValue({ width: 875 } as DOMRect);
		const handle = screen.getByTestId("inspector-resize-handle");
		fireEvent.pointerDown(handle, { clientX: 600, pointerId: 1 });
		fireEvent.pointerUp(window, { clientX: 600, pointerId: 1 });
		expect(restore()).toHaveAttribute("aria-pressed", "true");
		fireEvent.pointerDown(handle, { clientX: 600, pointerId: 1 });
		fireEvent.pointerMove(window, { clientX: 700, pointerId: 1 });
		fireEvent.pointerUp(window, { clientX: 700, pointerId: 1 });
		expect(expand()).toHaveAttribute("aria-pressed", "false");
		expect(preferredWidth()).toBe("775px");
		expect(gap().style.getPropertyValue("--ao-inspector-w")).toBe("775px");
		expect(window.localStorage.getItem("ao.inspector.widthPx")).toBe("775");
		fireEvent.click(expand());
		fireEvent.click(restore());
		expect(preferredWidth()).toBe("775px");
	});

	it("leaves maximum width when double-click resets the divider", () => {
		render(<Rail />);
		fireEvent.click(expand());
		fireEvent.doubleClick(screen.getByTestId("inspector-resize-handle"));
		expect(expand()).toHaveAttribute("aria-pressed", "false");
		expect(preferredWidth()).toBe("500px");
		expect(window.localStorage.getItem("ao.inspector.widthPx")).toBe("500");
	});
});
