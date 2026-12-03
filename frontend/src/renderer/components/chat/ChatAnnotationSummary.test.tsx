import { captureFileReference } from "../../../shared/chat-file-reference";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { ChatAnnotationSummary } from "./ChatAnnotationSummary";

describe("ChatAnnotationSummary", () => {
	it("shows every comment inline in a keyboard-focusable horizontal row", async () => {
		const comment = "A comment that stays fully visible.\n".repeat(20);
		render(<ChatAnnotationSummary annotations={[
			{ id: "one", text: "first quote", comment: "short comment" },
			{ id: "two", text: "second quote", comment },
		]} />);
		const row = screen.getByRole("region", { name: "Referenced chat annotations" });
		expect(screen.getByText("short comment")).toBeVisible();
		expect(screen.getByText(comment, { normalizer: value => value })).toBeVisible();
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "2 annotations" })).not.toBeInTheDocument();
		expect(row).toHaveClass("flex", "items-stretch", "overflow-x-auto", "overflow-y-hidden");
		expect(row).not.toHaveClass("flex-wrap");
		await userEvent.tab();
		expect(row).toHaveFocus();
	});

	it("expands captured file text without introducing a vertical scroll container", async () => {
		const reference = captureFileReference({ path: "src/long.ts", side: "file", line: 1, endLine: 20,
			lines: Array.from({ length: 20 }, (_, index) => ({ kind: "context" as const, oldNo: index + 1, newNo: index + 1, text: `line ${index + 1}` })),
		}, "session");
		render(<ChatAnnotationSummary annotations={[{ id: reference.id, text: reference.path, fileReference: reference }]} />);
		await userEvent.click(screen.getByRole("button", { name: "Show more" }));
		const preview = screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre");
		expect(preview).toHaveTextContent("line 20");
		for (const className of ["max-h-48", "overflow-auto", "line-clamp-6"]) expect(preview).not.toHaveClass(className);
	});

	it("navigates from the preview body and keeps a standalone keyboard-accessible header", async () => {
		const user = userEvent.setup();
		const onSelect = vi.fn();
		const annotation = { id: "one", text: "click the whole preview" };
		render(<ChatAnnotationSummary annotations={[annotation]} onSelect={onSelect} />);
		const preview = screen.getByText(annotation.text, { selector: "pre" });
		expect(preview.closest("button,[role=button]")).toBeNull();
		await user.click(preview);
		expect(onSelect).toHaveBeenCalledExactlyOnceWith(annotation);
		for (const key of ["{Enter}", " "]) {
			screen.getByRole("button", { name: annotation.text }).focus();
			await user.keyboard(key);
		}
		expect(onSelect).toHaveBeenCalledTimes(3);
	});
	it("does not navigate on preview text selection, dragging, expansion, or disabled body clicks", async () => {
		const user = userEvent.setup();
		const onSelect = vi.fn();
		const annotations = [{ id: "one", text: "preview\n".repeat(8) }];
		const view = render(<ChatAnnotationSummary annotations={annotations} onSelect={onSelect} />);
		const preview = screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre")!;
		const selection = vi.spyOn(window, "getSelection").mockReturnValue({
			isCollapsed: false, rangeCount: 1, getRangeAt: () => ({ intersectsNode: () => true }),
		} as unknown as Selection);
		fireEvent.click(preview);
		expect(onSelect).not.toHaveBeenCalled();
		selection.mockRestore();
		fireEvent.pointerDown(preview, { clientX: 1, clientY: 1 });
		fireEvent.pointerMove(preview, { clientX: 30, clientY: 1 });
		fireEvent.pointerUp(preview);
		fireEvent.click(preview);
		expect(onSelect).not.toHaveBeenCalled();
		await user.click(screen.getByRole("button", { name: "Show more" }));
		expect(onSelect).not.toHaveBeenCalled();
		expect(screen.getByRole("region", { name: "Referenced chat annotations" })).toBeVisible();
		view.rerender(<ChatAnnotationSummary annotations={annotations} onSelect={onSelect} disabled />);
		await user.click(preview);
		expect(onSelect).not.toHaveBeenCalled();
	});


	it("removes without navigating, focuses the next then previous control, and hides when empty", async () => {
		const user = userEvent.setup();
		const onSelect = vi.fn();
		function EditableSummary() {
			const [annotations, setAnnotations] = useState([
				{ id: "one", text: "first" }, { id: "two", text: "second" }, { id: "three", text: "third" },
			]);
			return <ChatAnnotationSummary annotations={annotations} onSelect={onSelect} onRemove={(removed) => setAnnotations((items) => items.filter((item) => item.id !== removed.id))} />;
		}
		render(<EditableSummary />);
		await user.click(screen.getByRole("button", { name: "Remove annotation 2" }));
		expect(screen.queryByRole("button", { name: "second" })).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Remove annotation 2" })).toHaveFocus();
		await user.keyboard("{Enter}");
		expect(screen.queryByRole("button", { name: "third" })).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Remove annotation 1" })).toHaveFocus();
		await user.keyboard("{Enter}");
		expect(screen.queryByRole("region", { name: "Referenced chat annotations" })).not.toBeInTheDocument();
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(onSelect).not.toHaveBeenCalled();
	});

	it("shows a compact multiline preview with expandable text and no tooltip", async () => {
		const user = userEvent.setup();
		const text = "A long annotation excerpt\nwith several lines\nand more context\nthat should remain available in full.\nline five\nline six\nline seven";
		render(<ChatAnnotationSummary annotations={[{ id: "one", text }]} />);
		const item = screen.getByRole("button", { name: /A long annotation excerpt/ });
		expect(screen.getByText(/A long annotation excerpt/, { selector: "pre" })).toHaveClass("whitespace-pre-wrap", "line-clamp-6");
		await user.click(screen.getByRole("button", { name: "Show more" }));
		expect(screen.getByText(text, { selector: "pre", exact: true, normalizer: value => value })).toBeVisible();
		expect(item).not.toHaveAttribute("title");
		for (const className of ["max-h-48", "overflow-auto"]) {
			expect(screen.getByText(text, { selector: "pre", exact: true, normalizer: value => value })).not.toHaveClass(className);
		}
		await user.hover(item);
		expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
		await user.unhover(item);
		await user.keyboard("{Enter}");
		expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
	});

	it("keeps sent references read-only and disables inline controls", async () => {
		const user = userEvent.setup();
		const annotations = [{ id: "one", text: "selected text" }];
		const onSelect = vi.fn();
		const onRemove = vi.fn();
		const { rerender } = render(<ChatAnnotationSummary annotations={annotations} onSelect={onSelect} />);
		expect(screen.queryByRole("button", { name: /Remove annotation/ })).not.toBeInTheDocument();
		rerender(<ChatAnnotationSummary annotations={annotations} onSelect={onSelect} onRemove={onRemove} disabled />);
		const remove = screen.getByRole("button", { name: "Remove annotation 1" });
		expect(remove).toBeDisabled();
		expect(remove).toHaveClass("absolute", "right-1", "top-1");
		expect(remove.parentElement).toHaveClass("relative");
		expect(screen.getByRole("button", { name: "selected text" }).parentElement?.parentElement).toHaveClass("pr-7");
		expect(remove.querySelector("svg")).toHaveClass("size-3");
		expect(screen.getByRole("button", { name: "selected text" })).toBeDisabled();
		await user.click(remove);
		expect(onRemove).not.toHaveBeenCalled();
		expect(onSelect).not.toHaveBeenCalled();
	});

	it("clears the inline annotations without navigating", async () => {
		const user = userEvent.setup();
		const onSelect = vi.fn();
		const onRemoveAll = vi.fn();
		function EditableSummary() {
			const [annotations, setAnnotations] = useState([{ id: "one", text: "first" }, { id: "two", text: "second" }]);
			return <ChatAnnotationSummary annotations={annotations} onSelect={onSelect} onRemoveAll={() => { onRemoveAll(); setAnnotations([]); }} />;
		}
		render(<EditableSummary />);
		const clear = screen.getByRole("button", { name: "Remove all annotations" });
		await user.click(clear);
		expect(onRemoveAll).toHaveBeenCalledOnce();
		expect(onSelect).not.toHaveBeenCalled();
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(screen.queryByRole("region", { name: "Referenced chat annotations" })).not.toBeInTheDocument();
	});

	it("disables bulk removal and keeps read-only references without a bulk X", async () => {
		const onRemoveAll = vi.fn();
		const annotations = [{ id: "one", text: "first" }];
		const { rerender } = render(<ChatAnnotationSummary annotations={annotations} onRemoveAll={onRemoveAll} disabled />);
		const clear = screen.getByRole("button", { name: "Remove all annotations" });
		expect(clear).toHaveClass("shrink-0");
		expect(clear.parentElement).toHaveClass("flex", "min-w-0");
		expect(clear.querySelector("svg")).toHaveClass("size-3");
		expect(clear).toBeDisabled();
		await userEvent.click(clear);
		expect(onRemoveAll).not.toHaveBeenCalled();
		rerender(<ChatAnnotationSummary annotations={annotations} />);
		expect(screen.queryByRole("button", { name: "Remove all annotations" })).not.toBeInTheDocument();
	});

});

it("renders captured file code as static selectable context alongside navigable chat excerpts", () => {
 const onSelect = vi.fn();
 const fileReference = captureFileReference({path:"src/retry.ts", side:"file", line:3, endLine:3, lines:[{kind:"context",oldNo:3,newNo:3,text:"await retry();"}]}, "session");
 render(<ChatAnnotationSummary annotations={[{id:"chat", text:"chat selection", order:2}, {id:fileReference.id, text:"file", fileReference, order:1}]} onSelect={onSelect} />);
 expect(screen.getByText("1. retry.ts")).toBeVisible();
 expect(screen.getByText("2. Selected text:")).toBeVisible();
 fireEvent.click(screen.getByText("await retry();"));
 expect(onSelect).not.toHaveBeenCalled();
 expect(screen.getByText("await retry();").closest("pre")).toHaveClass("select-text");
 expect(screen.queryByRole("button",{name:/retry.ts/})).not.toBeInTheDocument();
 fireEvent.click(screen.getByRole("button", {name:"chat selection"}));
 expect(onSelect).toHaveBeenCalledOnce();
});

it("keeps raw content and turn context hidden and shows only a diagram badge", async () => {
 render(<ChatAnnotationSummary annotations={[{ id: "diagram", text: "", snapshot: { version: 1, captureMode: "block", rawText: "flowchart LR; A-->B", containsFlowchart: true, badgeOnly: true, sourceTurnId: "t", turn: { id: "t", messages: [{ role: "assistant", text: "hidden turn" }] } } }]} />);
 const badge = screen.getByText("Flowchart attached", { selector: "span" });
 expect(badge).toBeVisible();
 expect(badge.closest("button")).toHaveTextContent("1. Selected text:");
 expect(screen.queryByText("flowchart LR; A-->B")).not.toBeInTheDocument();
 expect(screen.queryByText("hidden turn")).not.toBeInTheDocument();
 expect(screen.queryByText("View selected text")).not.toBeInTheDocument();
 expect(screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre")).toBeNull();
});

it("expands Unicode quotes without navigating and collapses them again", async () => {
 const user = userEvent.setup();
 const onSelect = vi.fn();
 const text = "🙂".repeat(601);
 render(<ChatAnnotationSummary annotations={[{ id: "unicode", text }]} onSelect={onSelect} />);
 expect(screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre")?.textContent).toBe("🙂".repeat(600) + "…");
 await user.click(screen.getByRole("button", { name: "Show more" }));
 expect(screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre")?.textContent).toBe(text);
 await user.click(screen.getByRole("button", { name: "Show less" }));
 expect(screen.getByRole("region", { name: "Referenced chat annotations" }).querySelector("pre")).toHaveClass("line-clamp-6");
 expect(onSelect).not.toHaveBeenCalled();
});

it("does not bubble preview clicks to the composer and steal selection focus", async () => {
 const user = userEvent.setup();
 const focusComposer = vi.fn();
 const reference = captureFileReference({ path: "src/a.ts", side: "file", line: 1, endLine: 1, lines: [{kind: "context", oldNo: 1, newNo: 1, text: "captured();"}] }, "session");
 render(<div onClick={focusComposer}><ChatAnnotationSummary annotations={[{id: reference.id, text: reference.path, fileReference: reference}]} /></div>);
 focusComposer.mockClear();
 await user.click(screen.getByText("captured();"));
 expect(focusComposer).not.toHaveBeenCalled();
 expect(screen.getByRole("region", { name: "Referenced chat annotations" })).toBeVisible();
});
