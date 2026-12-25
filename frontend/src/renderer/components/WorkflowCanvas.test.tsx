import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import { WorkflowEditor } from "./WorkflowEditor";
import { WorkflowThumbnail } from "./WorkflowThumbnail";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); host.POST.mockReset(); });

function open(name: string, published = false) {
	const definition = { ...fixtureDefinition(name), published };
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowEditor hostId="fake" projectId="isolated" document={{ definition }}
			catalogue={{ templates: fixtureTemplates, definitions: [definition], examples: [], contracts: [], replacement: "{}" }} />
	</QueryClientProvider>);
	return userEvent.setup();
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const item = (name: string) => screen.findByRole("menuitem", { name });
const source = () => (screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value;

it("adds, reorders and undoes a branch, focuses a decision, and saves exactly the shared YAML", async () => {
	const user = open("testdata/panel");
	await user.click(button("Security"));
	expect(screen.getByLabelText("Bind pr")).toHaveValue("$in.pr");
	await user.click(button("Add branch"));
	await user.click(await item("Start from Security"));
	await waitFor(() => expect(screen.getByLabelText("Step ID")).toHaveFocus());
	expect(screen.getByLabelText("Step ID")).toHaveValue("security2");
	await user.click(button("Actions for Security2"));
	await user.click(await item("Move earlier"));
	expect(screen.getByText(/Branch 4 of 5/)).toBeVisible();
	await user.click(button("Undo"));
	expect(screen.getByText(/Branch 5 of 5/)).toBeVisible();
	await user.click(button("Insert after Combined"));
	await user.click(await item("Human decision"));
	await waitFor(() => expect(screen.getByLabelText("human")).toHaveFocus());
	await user.click(button("YAML"));
	const yaml = source();
	const doc = load(yaml) as { steps: { parallel: { id: string }[] }[] };
	expect(doc.steps[0].parallel.map(n => n.id)).toEqual(["general", "intent", "compliance", "security", "security2"]);
	expect(doc.steps[2]).toMatchObject({ human: "Approve this version?", with: { candidate: "$in.spec" } });
	expect(doc.steps[3]).toEqual({ end: { report: "$combined" } });
	await user.click(button("Canvas"));
	expect(screen.getByLabelText("human")).toBeVisible();
	host.POST.mockResolvedValue({ data: { definition: {
		...fixtureDefinition("testdata/panel"), document: JSON.stringify(doc), source: yaml, revision: 2,
	} } });
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "draft", definition: { source: yaml, revision: 1 } });
	expect(screen.getByLabelText("human")).toBeVisible();
});

it("navigates handler steps independently and never edits a published definition", async () => {
	const user = open("implementation", true);
	await user.click(button(/Event handlers/));
	await user.click(await item("A review is due"));
	expect(button("Ask your usual reviewers")).toBeVisible();
	expect(screen.queryByText("Wait for Task completion")).toBeNull();
	expect(screen.queryByRole("button", { name: /Insert/ })).toBeNull();
	await user.click(button("Ask your usual reviewers"));
	expect(screen.getByLabelText("action")).toBeDisabled();
	await user.click(button("Main flow"));
	expect(button("Wait for Task completion")).toBeVisible();
	expect(host.POST).not.toHaveBeenCalled();
});

it("opens a repeat and edits its condition without exposing sibling outcomes as a drop target", async () => {
	const user = open("testdata/specification");
	await user.click(button(/Steps.*4 steps/));
	await user.click(button(/Then.*rejected/));
	await user.click(button("Insert before End · rejected"));
	await user.click(await item("Prepare values"));
	expect(button("Data")).toHaveAttribute("aria-pressed", "true");
	await user.click(button("Undo"));
	expect(button("End · rejected")).toBeVisible();
	await user.click(button("Redo"));
	await user.click(button("YAML"));
	expect(source()).toMatch(/id: "data"\s+transform: \{\}\s+- end: "rejected"/);
});

it("commits a handle drop only on a sibling and discards outside or cancelled drops", async () => {
	const user = open("testdata/panel");
	const viewport = screen.getByRole("region", { name: "Workflow canvas" });
	const hit = vi.fn();
	const original = Object.getOwnPropertyDescriptor(document, "elementFromPoint");
	Object.defineProperty(document, "elementFromPoint", { configurable: true, value: hit });
	try {
		const drag = (target: HTMLElement | null, cancel = false) => {
			const grip = button("Security").parentElement!.querySelector("[data-grip]")!;
			const pointer = { button: 0, pointerId: 1, isPrimary: true, clientX: 18, clientY: 24 };
			fireEvent.pointerDown(grip, pointer);
			hit.mockReturnValue(target);
			fireEvent.pointerMove(viewport, { ...pointer, clientX: 120 });
			if (cancel) fireEvent.pointerCancel(viewport, pointer);
			fireEvent.pointerUp(viewport, { ...pointer, clientX: 120 });
		};
		drag(null);
		drag(button("Combined"));
		drag(button("General"), true);
		expect(button("Undo")).toBeDisabled();
		drag(button("General"));
		expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.0");
		await user.click(button("Undo"));
		expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.3");
	} finally {
		if (original) Object.defineProperty(document, "elementFromPoint", original);
		else Reflect.deleteProperty(document, "elementFromPoint");
	}
});

it("returns keyboard focus from the inspector and keeps zoom through YAML", async () => {
	const user = open("testdata/panel");
	button("Security").focus();
	await user.keyboard("{Enter}");
	expect(screen.getByLabelText("Step ID")).toHaveFocus();
	await user.keyboard("{Escape}");
	expect(button("Security")).toHaveFocus();
	await user.tab();
	expect(button("Actions for Security")).toHaveFocus();
	await user.click(button("Zoom in"));
	await user.click(button("YAML"));
	await user.click(button("Canvas"));
	expect(button("Reset zoom")).toHaveTextContent("110%");
	expect(button("Security")).toHaveAttribute("aria-pressed", "true");
	expect(button("Undo")).toBeDisabled();
});

it("keeps the second identical anonymous action selected and groups typing into one undo", async () => {
	const user = open("testdata/panel");
	await user.click(button("Insert after Combined"));
	await user.click(await item("Action"));
	await user.click(button("Insert after Choose action"));
	await user.click(await item("Action"));
	const action = screen.getByLabelText("action");
	await waitFor(() => expect(action).toHaveFocus());
	await user.keyboard("ao.present");
	expect(action).toHaveFocus();
	expect(action).toHaveValue("ao.present");
	expect(button("Present the file")).toHaveAttribute("data-node", "$.steps.3");
	await user.click(button("Undo"));
	expect(screen.getByLabelText("action")).toHaveValue("");
	expect(screen.getAllByRole("button", { name: "Choose action" })[1]).toHaveAttribute("aria-pressed", "true");
	await user.click(button("Redo"));
	expect(screen.getByLabelText("action")).toHaveValue("ao.present");
});

it("focuses visible settings without a second event editor", async () => {
	const user = open("implementation");
	await user.click(button("Close inspector"));
	button("Workflow settings").focus();
	await user.keyboard("{Enter}");
	const pane = screen.getByRole("complementary", { name: "Step inspector" });
	expect(screen.queryByText("Handler details")).toBeNull();
	expect(pane.querySelector("details[open] input")).toHaveFocus();
});

it("keeps a 20,000-step uncompiled draft accessible in YAML in both the gallery and editor", async () => {
	const largeSource = "id: team.large@1\nsteps:\n" + "- id: x\n".repeat(20_000);
	const definition = { ref: "team.large@1", source: largeSource, document: JSON.stringify(load(largeSource)), published: false, revision: 1 };
	render(<QueryClientProvider client={new QueryClient()}>
		<WorkflowThumbnail definition={definition} />
		<WorkflowEditor hostId="fake" projectId="isolated" document={{ definition }}
			catalogue={{ templates: fixtureTemplates, definitions: [definition], examples: [], contracts: [], replacement: "{}" }} />
	</QueryClientProvider>);
	expect(screen.getByText("Open YAML to inspect this draft")).toBeVisible();
	expect(screen.getByText(/exceeds the visual editor limit/)).toBeVisible();
	expect(button("Canvas")).toBeDisabled();
	expect(button("Focus")).toBeDisabled();
	expect(source()).toBe(largeSource);
	const yaml = screen.getByLabelText("Workflow YAML");
	fireEvent.change(yaml, { target: { value: "id: team.large@1\nsteps: []\n" } });
	expect(button("Canvas")).toBeEnabled();
	await userEvent.setup().click(button("Undo"));
	expect(source()).toBe(largeSource);
});

it("focuses the inspector itself when read-only settings offer no editable field", async () => {
	const user = open("implementation", true);
	await user.click(button("Close inspector"));
	button("Workflow settings").focus();
	await user.keyboard("{Enter}");
	expect(screen.getByRole("complementary", { name: "Step inspector" })).toHaveFocus();
});
