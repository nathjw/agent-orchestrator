import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Pull } from "./Pull";

function drag(target: Element, interrupt?: () => void) {
	const point = (clientY: number) => ({ identifier: 1, clientX: 90, clientY });
	fireEvent.touchStart(target, { touches: [point(50)] });
	fireEvent.touchMove(target, { touches: [point(160)] });
	interrupt?.();
	fireEvent.touchEnd(target, { touches: [], changedTouches: [point(160)] });
}

it("cancels a pending pull when the pane loses its pointer or leaves the foreground", () => {
	const read = vi.fn();
	render(<div><Pull read={read} name="tasks"><p>Reading</p></Pull></div>);
	const text = screen.getByText("Reading");
	const action = screen.getByRole("button", { name: "Refresh tasks" });
	for (const type of ["ao-background", "blur", "pagehide", "resize", "ao-navigate"]) {
		drag(text, () => {
			expect(action.dataset.pull).toBe("ready");
			fireEvent(window, new Event(type));
		});
		expect(action.dataset.pull).toBeUndefined();
	}
	drag(text, () => fireEvent.pointerCancel(text));
	drag(text, () => fireEvent.lostPointerCapture(text, { buttons: 1 }));
	expect(read).not.toHaveBeenCalled();
	drag(text);
	expect(read).toHaveBeenCalledTimes(1);
});

it("leaves controls, code, reorder handles and nested scrollers alone", () => {
	const read = vi.fn();
	render(<div><Pull read={read} name="conversation">
		<section className="request"><button>Allow</button></section>
		<textarea /><pre>code</pre><span draggable>Move</span>
		<div style={{ overflowY: "auto" }}>Nested</div>
	</Pull></div>);
	const nested = screen.getByText("Nested");
	Object.defineProperty(nested, "scrollHeight", { value: 200 });
	for (const target of [nested, screen.getByText("Move"), screen.getByText("code"), screen.getByRole("textbox"), screen.getByText("Allow")])
		drag(target);
	expect(read).not.toHaveBeenCalled();
});

it("routes keyboard refresh to the focused pane and gives the open sheet priority", () => {
	const list = vi.fn(), chat = vi.fn(), sheet = vi.fn();
	render(<div className="dual">
		<div className="pane master"><Pull name="tasks" read={list}><button>Task</button></Pull></div>
		<div className="pane primary"><Pull name="chat" read={chat}><textarea /></Pull></div>
		<dialog><Pull name="settings" read={sheet} /></dialog>
	</div>);
	const field = screen.getByRole("textbox");
	field.focus();
	fireEvent.keyDown(field, { key: "r", ctrlKey: true });
	expect(chat).toHaveBeenCalledTimes(1);
	expect(list).not.toHaveBeenCalled();
	const row = screen.getByText("Task");
	row.focus();
	fireEvent.keyDown(row, { key: "F5" });
	expect(list).toHaveBeenCalledTimes(1);
	const dialog = document.querySelector("dialog")!;
	dialog.open = true;
	drag(row);
	fireEvent.click(screen.getByRole("button", { name: "Refresh settings" }));
	expect(sheet).toHaveBeenCalledTimes(1);
	expect(list).toHaveBeenCalledTimes(1);
});

it("keeps the pull arrow through release and shows the lattice only during the read", async () => {
	let finish!: () => void;
	const read = () => new Promise<void>(resolve => { finish = resolve; });
	render(<div><Pull name="tasks" read={read}><p>Tasks</p></Pull></div>);
	const action = screen.getByRole("button", { name: "Refresh tasks" });
	drag(screen.getByText("Tasks"), () => {
		expect(action.dataset.pull).toBe("ready");
		expect(action.querySelector("svg")).toBeTruthy();
		expect(action.querySelector(".chat-lattice")).toBeNull();
	});
	expect(action.dataset.pull).toBe("busy");
	expect(action.querySelector(".chat-lattice")).toBeTruthy();
	expect(action.querySelector("svg")).toBeNull();
	await act(async () => finish());
	expect(action.dataset.pull).toBeUndefined();
	expect(action.querySelector(".chat-lattice")).toBeNull();
	expect(action.querySelector("svg")).toBeTruthy();
});
