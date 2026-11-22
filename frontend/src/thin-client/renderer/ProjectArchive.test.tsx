import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { ProjectArchive } from "./ProjectArchive";

afterEach(cleanup);
function setup(kind: "workspace" | "single_repo" = "workspace") {
	const onConfirm = vi.fn();
	const onClose = vi.fn();
	render(<ProjectArchive workspace={{ id: "shared", hostId: "asb", name: "My workspace", path: "/remote/repo", kind, sessions: [] }} hostLabel="ASB" onConfirm={onConfirm} onClose={onClose} />);
	return { onConfirm, onClose };
}

it("names the host and keeps archive cancellation separate from confirmation", () => {
	const { onConfirm, onClose } = setup();
	expect(screen.getByRole("dialog")).toHaveTextContent("My workspace");
	expect(screen.getByRole("dialog")).toHaveTextContent("ASB");
	expect(screen.getByRole("dialog")).toHaveTextContent("Original repositories and session history are kept");
	fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
	expect(onClose).toHaveBeenCalledOnce();
	expect(onConfirm).not.toHaveBeenCalled();
});

it("requires an explicit archive confirmation", () => {
	const { onConfirm } = setup("single_repo");
	expect(onConfirm).not.toHaveBeenCalled();
	fireEvent.click(screen.getByRole("button", { name: "Archive project" }));
	expect(onConfirm).toHaveBeenCalledOnce();
});
