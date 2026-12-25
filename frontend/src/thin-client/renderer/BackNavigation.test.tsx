import { useState, type ReactNode } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createHashHistory } from "@tanstack/react-router";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Dialog, DialogContent, DialogTitle, DialogTrigger } from "../../renderer/components/ui/dialog";
import { useBackNavigation, useBackNavigationAction } from "../../renderer/lib/back-navigation";
import { ChatImage, ChatImageViewerScope } from "../../renderer/components/chat/ChatImage";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { WorkflowEditor } from "../../renderer/components/WorkflowEditor";
import { fixtureDefinition } from "../../renderer/lib/workflow-fixtures.test-support";
import { ThinBackNavigation } from "./BackNavigation";

const router = vi.hoisted(() => ({ history: undefined as unknown as ReturnType<typeof createHashHistory> }));
vi.mock("@tanstack/react-router", async (original) => ({
	...await original<typeof import("@tanstack/react-router")>(),
	useRouter: () => router,
}));

beforeEach(() => {

	window.history.replaceState(null, "", "#/previous");
	router.history = createHashHistory();
	router.history.push("/current");
	router.history.flush();
});
afterEach(() => { cleanup(); router.history.destroy(); vi.unstubAllEnvs(); vi.restoreAllMocks(); });

function mount(children: ReactNode) {
	return render(<ThinBackNavigation>{children}</ThinBackNavigation>);
}
const back = async () => {
	await act(async () => { router.history.back(); });
};
function mouseBack(target: Element | Window = window, prevented = true) {
	for (const type of ["pointerdown", "mousedown", "pointerup", "mouseup", "auxclick"]) {
		const event = new MouseEvent(type, { button: 3, bubbles: true, cancelable: true });
		fireEvent(target, event);
		expect(event.defaultPrevented).toBe(prevented);
	}
}
function Editor({ busy = false, children }: { busy?: boolean; children?: ReactNode }) {
	const [open, setOpen] = useState(true);
	return <Dialog open={open} onOpenChange={(value) => { if (!busy) setOpen(value); }}>
		<DialogContent aria-describedby={undefined}><DialogTitle>Work item</DialogTitle>{children}</DialogContent>
	</Dialog>;
}

it("closes a work-item dialog before leaving its queue, then preserves route Back and Forward", async () => {
	mount(<Editor />);
	await back();
	await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	expect(router.history.location.href).toBe("/current");
	// A blocked pop restores browser history asynchronously. Wait for the
	// physical URL before sending another Back; the router stays optimistic.
	await waitFor(() => expect(window.location.hash).toBe("#/current"));
	await back();
	await waitFor(() => expect(router.history.location.href).toBe("/previous"));
	await act(async () => { router.history.forward(); });
	await waitFor(() => expect(router.history.location.href).toBe("/current"));
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("closes an expanded image first, restores focus, then closes the underlying detail dialog", async () => {
	const user = userEvent.setup();
	mount(<Editor><ChatImageViewerScope><ChatImage src="data:image/png;base64,first" alt="Evidence" /></ChatImageViewerScope></Editor>);
	const thumbnail = screen.getByRole("button", { name: "Open image: Evidence" });
	await user.click(thumbnail);
	mouseBack();
	expect(screen.queryByRole("dialog", { name: "Evidence" })).toBeNull();
	expect(screen.getByRole("dialog", { name: "Work item" })).toBeInTheDocument();
	await waitFor(() => expect(thumbnail).toHaveFocus());
	expect(router.history.location.href).toBe("/current");
	mouseBack();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(router.history.location.href).toBe("/current");
	mouseBack(window, false);
	await back();
	await waitFor(() => expect(router.history.location.href).toBe("/previous"));
});

it("keeps a busy editor on screen and uses its latest close callback after saving", async () => {
	const view = mount(<Editor busy />);
	mouseBack();
	expect(screen.getByRole("dialog")).toBeInTheDocument();
	expect(router.history.location.href).toBe("/current");
	view.rerender(<ThinBackNavigation><Editor /></ThinBackNavigation>);
	mouseBack();
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["Escape", "Close"])("does not leave a dead Back step after closing with %s", async (action) => {
	const user = userEvent.setup();
	mount(<Editor />);
	if (action === "Escape") await user.keyboard("{Escape}");
	else await user.click(screen.getByRole("button", { name: "Close" }));
	await back();
	await waitFor(() => expect(router.history.location.href).toBe("/previous"));
});

it("handles trigger-controlled dialogs and keyboard Back on the first route", async () => {
	router.history.destroy();
	window.history.replaceState(null, "", "#/current");
	router.history = createHashHistory();
	expect(router.history.canGoBack()).toBe(false);
	const user = userEvent.setup();
	mount(<Dialog><DialogTrigger>Details</DialogTrigger><DialogContent aria-describedby={undefined}><DialogTitle>Details</DialogTitle></DialogContent></Dialog>);
	await user.click(screen.getByRole("button", { name: "Details" }));
	fireEvent.keyDown(window, { key: "ArrowLeft", altKey: true });
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(router.history.location.href).toBe("/current");
	await user.click(screen.getByRole("button", { name: "Details" }));
	mouseBack();
	expect(screen.queryByRole("dialog")).toBeNull();
});

it("orders nested dialogs by depth even when they mount together", () => {
	function Nested() {
		const [inner, setInner] = useState(true);
		return <Editor><Dialog open={inner} onOpenChange={setInner}><DialogContent aria-describedby={undefined}><DialogTitle>Inner</DialogTitle></DialogContent></Dialog></Editor>;
	}
	mount(<Nested />);
	mouseBack();
	expect(screen.queryByRole("dialog", { name: "Inner" })).toBeNull();
	expect(screen.getByRole("dialog", { name: "Work item" })).toBeInTheDocument();
});

it("unmaximizes a file before closing its preview, and removes unmounted layers", () => {
	function File() {
		const [selected, select] = useState(true);
		const [maximized, maximize] = useState(true);
		useBackNavigation(selected, () => select(false));
		useBackNavigation(maximized, () => maximize(false), 10);
		const { canDismiss, dismiss } = useBackNavigationAction();
		return <><p>{maximized ? "Expanded Markdown" : selected ? "File preview" : "Files"}</p><button disabled={!canDismiss} onClick={dismiss}>Back</button></>;
	}
	const view = mount(<File />);
	fireEvent.click(screen.getByRole("button", { name: "Back" }));
	expect(screen.getByText("File preview")).toBeInTheDocument();
	fireEvent.click(screen.getByRole("button", { name: "Back" }));
	expect(screen.getByText("Files")).toBeInTheDocument();
	expect(screen.getByRole("button", { name: "Back" })).toBeDisabled();
	view.rerender(<ThinBackNavigation><p>Another page</p></ThinBackNavigation>);
	expect(router.history.location.href).toBe("/current");
});

it("keeps ordinary left/right clicks and consumed keyboard events unchanged", () => {
	mount(<Editor />);
	fireEvent.mouseUp(window, { button: 0 });
	fireEvent.mouseUp(window, { button: 2 });
	const event = new KeyboardEvent("keydown", { key: "ArrowLeft", altKey: true, cancelable: true });
	event.preventDefault();
	fireEvent(window, event);
	expect(screen.getByRole("dialog")).toBeInTheDocument();
});

it("does not intercept Back after an open view unmounts", async () => {
	const view = mount(<Editor />);
	view.rerender(<ThinBackNavigation><p>Another page</p></ThinBackNavigation>);
	await back();
	await waitFor(() => expect(router.history.location.href).toBe("/previous"));
});

it.each([
	["MacIntel", { key: "ArrowLeft", altKey: true }, false],
	["MacIntel", { key: "[", code: "BracketLeft", metaKey: true }, true],
	["MacIntel", { key: "[", metaKey: true, altKey: true }, false],
	["MacIntel", { key: "[", metaKey: true, ctrlKey: true }, false],
	["MacIntel", { key: "{", code: "BracketLeft", metaKey: true, shiftKey: true }, false],
	["MacIntel", { key: "ArrowLeft", metaKey: true, altKey: true }, false],
	["Linux", { key: "ArrowLeft", altKey: true }, true],
	["Win32", { key: "ArrowLeft", altKey: true }, true],
	["Linux", { key: "[", metaKey: true }, false],
	["Linux", { key: "ArrowLeft", altKey: true, metaKey: true }, false],
	["Linux", { key: "ArrowLeft", altKey: true, ctrlKey: true }, false],
	["Linux", { key: "ArrowLeft", altKey: true, shiftKey: true }, false],
	["MacIntel", { key: "BrowserBack" }, true],
	["Linux", { key: "BrowserBack", altKey: true }, false],
] as const)("matches exact Back modifiers on %s: %j", (platform, keys, dismisses) => {
	vi.spyOn(navigator, "platform", "get").mockReturnValue(platform);
	vi.spyOn(navigator, "userAgent", "get").mockReturnValue(platform);
	mount(<Editor><textarea aria-label="Draft" defaultValue="Keep this draft" /></Editor>);
	const input = screen.getByRole("textbox", { name: "Draft" });
	input.focus();
	const event = new KeyboardEvent("keydown", { ...keys, bubbles: true, cancelable: true });
	fireEvent(input, event);
	expect(event.defaultPrevented).toBe(dismisses);
	if (dismisses) expect(screen.queryByRole("dialog")).toBeNull();
	else {
		expect(input).toHaveFocus();
		expect(input).toHaveValue("Keep this draft");
		expect(screen.getByRole("dialog")).toBeInTheDocument();
	}
	expect(router.history.location.href).toBe("/current");
});

it.each(["mouse", "keyboard"])("backs out of a compact pinned workflow inspector before returning to the caller by %s", async (input) => {
	const dismiss = () => input === "mouse" ? mouseBack() : fireEvent.keyDown(document.activeElement!, { key: "BrowserBack" });
	const user = userEvent.setup();
	vi.stubGlobal("ResizeObserver", class {
		constructor(private resize: () => void) {}
		observe(element: Element) {
			if (element.matches(".wf-canvas")) this.resize();
		}
		disconnect() {}
	});
	try {
		const catalogue = {
			definitions: [{ ...fixtureDefinition("testdata/specification"), published: true }],
			contracts: [], templates: [], examples: [], replacement: "{}",
		};
		mount(<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor hostId="h" projectId="p" catalogue={catalogue}
				document={{ definition: fixtureDefinition("testdata/design") }} />
		</QueryClientProvider>);
		const button = (name: string) => screen.getByRole("button", { name });
		await user.click(button("Design"));
		const caller = button("Inspect workflow");
		await user.click(caller);
		const dialog = screen.getByRole("dialog");
		const step = button("Repeat up to 3 times");
		await user.click(step);
		expect(screen.getByLabelText("Maximum iterations")).toHaveValue(3);
		dismiss();
		expect(dialog).toBeVisible();
		expect(step).toHaveFocus();
		expect(step).toHaveAttribute("aria-pressed", "true");
		dismiss();
		await waitFor(() => expect(caller).toHaveFocus());
		expect(screen.queryByRole("dialog")).toBeNull();
	} finally {
		vi.unstubAllGlobals();
	}
});
