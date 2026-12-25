import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { draftKey, type Definition } from "../lib/workflow-definitions";
import { fixtureTemplates, fixtureDefinition, workflowFixtures } from "../lib/workflow-fixtures.test-support";
import { formatSource, type Session } from "../lib/workflow-session";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); localStorage.clear(); host.POST.mockReset(); });
const definitions = workflowFixtures.map(name => ({ ...fixtureDefinition(name), published: true }));
const panel = fixtureDefinition("testdata/panel");
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const field = (name: string) => screen.getByLabelText(name);
const stage = (n: number) => button(new RegExp("^Stage " + n + " of "));
const inspector = () => screen.getByRole("complementary", { name: "Step inspector" });

function open(definition: Definition, hostId = "one", projectId = "p") {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	const catalogue = { definitions: definitions.filter(d => d.ref !== definition.ref), examples: [], replacement: "{}",
		templates:fixtureTemplates,contracts: [] };
	const show = (document: { definition: Definition }) => render(<QueryClientProvider client={client}>
		<WorkflowEditor hostId={hostId} projectId={projectId} document={document} catalogue={catalogue} />
	</QueryClientProvider>);
	show({ definition });
	return { show, user: userEvent.setup(), drafts: () => client.getQueryData<Session[]>(draftKey(hostId, projectId))! };
}

it("preserves one reviewer, history, viewport and draft through all three views and a save", async () => {
	const doc = JSON.parse(panel.document!);
	doc.inputs.other = "PullRequest";
	doc.steps[0].parallel[3].with.pr = "$in.other";
	const { user, show, drafts } = open({ ...panel, source: formatSource(doc), document: JSON.stringify(doc) });
	host.POST.mockImplementation((_path, { body }) => ({ data: { definition: {
		...body.definition, document: JSON.stringify(load(body.definition.source)), revision: 2,
	}, width: 4, maxTurns: 4 } }));
	await user.click(button("Security"));
	fireEvent.change(field("Step prompt"), { target: { value: "Check access." } });
	await user.click(button("Zoom in"));
	await user.click(button("Focus"));
	expect(stage(2)).toHaveAttribute("aria-current", "step");
	expect(button("Security")).toHaveAttribute("aria-pressed", "true");
	expect(button("Security")).toHaveAccessibleDescription(/security.*pr.*\$in.other/);
	expect(screen.getByText(/Wait for all 4/)).toBeVisible();
	await user.click(button("Move Security earlier"));
	expect(button("Security")).toHaveFocus();
	expect(within(inspector()).getByText(/Branch 3 of 4/)).toBeVisible();
	expect(field("Bind pr").querySelector('option[value="$in.other"]')).toBeDisabled();
	await user.selectOptions(field("Bind pr"), "$in.pr");
	await user.click(button("YAML"));
	const yaml = field("Workflow YAML") as HTMLTextAreaElement;
	fireEvent.change(yaml, { target: { value: yaml.value.replace("Check access.", "Check role access.") } });
	yaml.setSelectionRange(15, 21);
	await user.click(button("Canvas"));
	expect(button("Reset zoom")).toHaveTextContent("110%");
	expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.2");
	expect(field("Step prompt")).toHaveValue("Check role access.");
	expect(field("Bind pr")).toHaveValue("$in.pr");
	await user.click(button("YAML"));
	expect((field("Workflow YAML") as HTMLTextAreaElement).selectionStart).toBe(15);
	await user.click(button("Focus"));
	expect(drafts()).toHaveLength(1);
	expect(drafts()[0].past).toHaveLength(4);
	await user.click(button("Undo"));
	expect(field("Step prompt")).toHaveValue("Check access.");
	await user.click(button("Canvas"));
	await user.click(button("Undo"));
	expect(field("Bind pr")).toHaveValue("$in.other");
	await user.click(button("Undo"));
	expect(button("Security")).toHaveAttribute("data-node", "$.steps.0.parallel.3");
	for (let i = 0; i < 3; i++) await user.click(button("Redo"));
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(drafts()).toHaveLength(1);
	cleanup();
	show(drafts()[0]);
	expect(field("Step ID")).toHaveValue("security");
	expect(field("Bind pr")).toHaveValue("$in.pr");
	await user.click(button("Validate and preview"));
	await screen.findByText("Validation passed");
	expect(host.POST.mock.calls.map(([, req]) => req.body.operation)).toEqual(["parse", "draft", "validate"]);
});

it("traverses a long sequence by keyboard, inserts inline and returns from the inspector", async () => {
	const doc = { id: "team.long@1", steps: Array.from({ length: 90 }, (_, i) => ({ id: "step" + i, transform: {} })) };
	const { user } = open({ ...panel, ref: doc.id, document: JSON.stringify(doc), source: formatSource(doc) });
	await user.click(button("Focus"));
	stage(1).focus();
	await user.keyboard("{End}{ArrowLeft}");
	expect(stage(90)).toHaveFocus();
	expect(stage(90)).toHaveAttribute("aria-current", "step");
	await user.keyboard("{Home}{ArrowRight}");
	expect(stage(2)).toHaveFocus();
	expect(button("Undo")).toBeDisabled();
	await user.tab();
	expect(button("Insert after Step0")).toHaveFocus();
	await user.keyboard("{Enter}");
	await user.click(await screen.findByRole("menuitem", { name: "Human decision" }));
	await waitFor(() => expect(field("human")).toHaveFocus());
	await user.keyboard("{Escape}");
	expect(button("Approve this version?")).toHaveFocus();
	expect(stage(3)).toHaveAttribute("aria-current", "step");
});

it("drills through the pinned specification, distinguishes exits and returns to the caller", async () => {
	const { user } = open(fixtureDefinition("testdata/design"));
	await user.click(button("Focus"));
	await user.click(stage(4));
	await user.click(button("Inspect workflow"));
	const dialog = within(screen.getByRole("dialog"));
	const step = (i: number) => dialog.getByRole("button", { name: new RegExp("^Stage " + i + " of ") });
	await user.click(step(2));
	expect(dialog.getByLabelText("Maximum iterations")).toHaveValue(3);
	await user.click(dialog.getByRole("button", { name: /Steps.*4 steps/ }));
	await user.click(step(3));
	expect(dialog.getByLabelText("human")).toHaveAttribute("readonly");
	await user.click(step(5));
	expect(dialog.queryByRole("button", { name: /Insert/ })).toBeNull();
	expect(dialog.queryByRole("button", { name: /Stage.*rejected/ })).toBeNull();
	await user.click(dialog.getByRole("button", { name: /Then.*rejected/ }));
	await user.click(step(2));
	expect(dialog.getByLabelText("Outcome")).toHaveValue("rejected");
	await user.click(dialog.getByRole("button", { name: "Back" }));
	expect(step(5)).toHaveAttribute("aria-current", "step");
	await user.click(dialog.getByRole("button", { name: "Close" }));
	await waitFor(() => expect(button("Inspect workflow")).toHaveFocus());
	expect(stage(4)).toHaveAttribute("aria-current", "step");
	expect(button("Undo")).toBeDisabled();
});

it("keeps subscriptions independent and restores the main selection", async () => {
	const { user } = open(definitions[0]);
	await user.click(button("Focus"));
	await user.click(stage(3));
	await user.click(button("While running"));
	expect(screen.queryByLabelText("Workflow stages")).toBeNull();
	await user.click(button("A review is due"));
	expect(stage(2)).toHaveAccessibleName(/Ask your usual reviewers/);
	await user.click(stage(2));
	expect(field("action")).toBeDisabled();
	await user.click(button("Main flow"));
	expect(stage(3)).toHaveAttribute("aria-current", "step");
	expect(host.POST).not.toHaveBeenCalled();
});

it("stores only the preferred arrangement for the same host and project", async () => {
	const { user } = open(panel);
	await user.click(button("Focus"));
	await user.click(stage(2));
	await user.click(button("Security"));
	await user.click(button("YAML"));
	for (const [hostId, projectId] of [["two", "p"], ["one", "q"], ["one", "p"]]) {
		cleanup();
		open(panel, hostId, projectId);
		const same = hostId === "one" && projectId === "p";
		expect(button(same ? "Focus" : "Canvas")).toHaveAttribute("aria-pressed", "true");
		if (same) expect(stage(1)).toHaveAttribute("aria-current", "step");
		expect(button("Undo")).toBeDisabled();
	}
});

it("shows partial steps, an invalid join and record rules without invoking another editor", async () => {
	const doc = JSON.parse(panel.document!);
	doc.steps[0].join = "any";
	doc.steps.push({});
	const { user } = open({ ...panel, document: JSON.stringify(doc), source: formatSource(doc) });
	await user.click(button("Focus"));
	await user.click(stage(2));
	expect(screen.getByText("Check join · any")).toBeVisible();
	expect(screen.queryByText(/Wait for all/)).toBeNull();
	await user.click(button("Join all branches"));
	expect(screen.getByText(/Wait for all 4/)).toBeVisible();
	await user.click(stage(5));
	expect(inspector()).toHaveTextContent("Open YAML");
	await user.click(button("Workflow settings"));
	await user.click(screen.getByText("Validation rules"));
	expect(field("Bind ReviewResult rule 1")).toHaveValue("$value.approved");
	await user.selectOptions(field("Bind ReviewResult rule 2"), "#boolean");
	await user.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toMatchObject({
		validate: { ReviewResult: { eq: ["$value.approved", true] } },
	});
});

it("reveals the new stage after returning to a zoomed Canvas without waiting for a scroll event", async () => {
	const doc = { id: panel.ref, steps: Array.from({ length: 50 }, (_, i) => ({ id: "step" + i, transform: {} })) };
	const width = vi.spyOn(Element.prototype, "clientWidth", "get").mockImplementation(function (this: Element) {
		if (!this.matches(".wf-viewport")) return 0;
		return this.closest("[data-focus=true]") ? 800 : 900;
	});
	const original = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollIntoView");
	const reveals: string[] = [];
	// jsdom has no layout. Model the synchronous position change and leave the
	// browser's later scroll event undelivered through the zoom and width effects.
	Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value(this: HTMLElement) {
		const canvas = this.closest<HTMLElement>('[aria-label="Workflow canvas"]');
		if (!canvas || this.dataset.node !== "$.steps.49") return;
		reveals.push(this.closest<HTMLElement>(".wf-drawing")!.style.zoom);
		canvas.scrollTop = 6000;
	} });
	try {
		const { user } = open({ ...panel, document: JSON.stringify(doc), source: formatSource(doc) });
		await user.click(button("Zoom in"));
		await user.click(button("Focus"));
		stage(1).focus();
		await user.keyboard("{End}");
		await user.click(button("Canvas"));
		expect(reveals).toEqual(["1.1"]);
		expect(field("Workflow canvas").scrollTop).toBe(6000);
	} finally {
		width.mockRestore();
		if (original) Object.defineProperty(HTMLElement.prototype, "scrollIntoView", original);
		else Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
	}
});

it("focuses the inner parallel group on keyboard entry and on Escape from its inspector", async () => {
	const doc = { id: panel.ref, steps: [
		{ id: "a", parallel: [{ id: "b", parallel: [{ id: "r", agent: "reader", with: {} }], join: "all" }], join: "all" },
	] };
	const { user } = open({ ...panel, document: JSON.stringify(doc), source: formatSource(doc) });
	await user.click(button("Focus"));
	await user.click(stage(2));
	button("1 branch").focus();
	await user.keyboard("{Enter}");
	const group = button(/Group settings/);
	expect(group).toHaveAttribute("data-node", "$.steps.0.parallel.0");
	expect(group).toHaveFocus();
	await user.keyboard("{Enter}");
	expect(field("Step ID")).toHaveValue("b");
	expect(field("Step ID")).toHaveFocus();
	await user.keyboard("{Escape}");
	expect(group).toHaveFocus();
});

it("compares enum fields as text while showing the declared choices in validation rules", async () => {
	const { user } = open(fixtureDefinition("testdata/architecture"));
	await user.click(screen.getByText("Validation rules"));
	const verdict = field("Bind Assessment rule 1 1");
	expect(verdict).toHaveValue("$value.verdict");
	expect(verdict).toHaveTextContent("clear | revise");
	expect(field("Assessment rule 1 2 value")).toHaveValue("clear");
	expect(inspector().querySelector('[aria-invalid="true"]')).toBeNull();
});

it("edits nested and projected validation sources within the compiler's projection limits", async () => {
	const doc = {
		id: panel.ref, steps: [], types: {
			Batch: { items: "Item[]", single: "Item", maybe: "Item?", optionalList: "Item[]?", optionalItems: "Item?[]" },
			Item: { approved: "Bool", info: "Info", more: "Info[]" }, Info: { verified: "Bool" },
		}, validate: { Batch: { all: "$value.items[].approved" } },
	};
	const { user } = open({ ...panel, document: JSON.stringify(doc), source: formatSource(doc) });
	host.POST.mockImplementation((_path, { body }) => ({ data: { definition: {
		...body.definition, document: JSON.stringify(load(body.definition.source)),
	} } }));
	await user.click(screen.getByText("Validation rules"));
	const operand = field("Bind Batch rule 1");
	expect(operand).toHaveAttribute("aria-invalid", "false");
	const refs = Array.from(operand.querySelectorAll("option"), option => option.value);
	expect(refs).not.toContain("$value.single.info.verified");
	expect(refs).toContain("$value.single.more[].verified");
	expect(refs).not.toContain("$value.items[].more[].verified");
	expect(refs).not.toContain("$value.maybe.approved");
	expect(refs).not.toContain("$value.optionalList[].approved");
	expect(refs).not.toContain("$value.optionalItems[].approved");
	await user.selectOptions(operand, "$value.items[].info.verified");
	expect(operand).toHaveAttribute("aria-invalid", "false");
	await user.click(button("YAML"));
	expect(load((field("Workflow YAML") as HTMLTextAreaElement).value)).toMatchObject({
		validate: { Batch: { all: "$value.items[].info.verified" } },
	});
	fireEvent.change(field("Workflow YAML"), { target: { value: (field("Workflow YAML") as HTMLTextAreaElement).value + "\n" } });
	await user.click(button("Focus"));
	await user.click(await screen.findByText("Validation rules"));
	expect(field("Bind Batch rule 1")).toHaveValue("$value.items[].info.verified");
	await user.selectOptions(field("Bind Batch rule 1"), "$value.items[].approved");
	expect(field("Bind Batch rule 1")).toHaveAttribute("aria-invalid", "false");
});

it("reveals the selected reviewer when a bottom preview reduces only canvas height", async () => {
	let height = 560;
	let resize: () => void = () => {};
	vi.stubGlobal("ResizeObserver", class {
		constructor(private notify: () => void) {}
		observe(element: Element) {
			if (element.matches(".wf-viewport")) resize = this.notify;
			if (element.matches(".wf-canvas")) this.notify();
		}
		disconnect() {}
	});
	const width = vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(440);
	const measured = vi.spyOn(Element.prototype, "clientHeight", "get").mockImplementation(() => height);
	try {
		const { user } = open(panel);
		const security = button("Security");
		await user.click(security);
		await user.click(button("Close inspector"));
		const reveal = vi.spyOn(security, "scrollIntoView");
		host.POST.mockResolvedValue({ data: { definition: panel, width: 4, maxTurns: 4 } });
		await user.click(button("Validate and preview"));
		await screen.findByText("Validation passed");
		height = 300;
		act(resize);
		expect(reveal).toHaveBeenCalledWith({ block: "nearest", inline: "nearest" });
		act(resize);
		expect(reveal).toHaveBeenCalledTimes(1);
	} finally {
		width.mockRestore();
		measured.mockRestore();
		vi.unstubAllGlobals();
	}
});
