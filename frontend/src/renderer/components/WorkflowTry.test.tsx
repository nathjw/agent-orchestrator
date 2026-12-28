import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowEditor } from "./WorkflowEditor";
import { WorkflowTry } from "./WorkflowTry";
import { fixtureDefinition, fixtureTemplates } from "../lib/workflow-fixtures.test-support";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); localStorage.clear(); host.POST.mockReset(); });
const catalogue = { definitions: [], contracts: [], examples: [], replacement: "", templates: fixtureTemplates };
const definition = fixtureDefinition("testdata/specification");
const button = (name: string) => screen.getByRole("button", { name });
const scope = { hostId: "a", projectId: "demo", catalogue };
const dir = process.env.AO_WORKFLOW_TEST_INSPECTIONS;
function fixture(name: string) {
	return { data: JSON.parse(readFileSync(join(dir!, "try-" + name + ".json"), "utf8")) };
}
const trigger = () => button("Try workflow");
const sample = () => screen.getByRole("complementary", { name: "Sample step" });
const example = () => screen.getByLabelText("Example");

it("discards a late trace after changing host, project or working source", async () => {
	const pending = Promise.withResolvers<unknown>();
	host.POST.mockReturnValueOnce(pending.promise);
	const view = (hostId: string, projectId: string, source: string) =>
		<WorkflowTry key={hostId + projectId} scope={{ ...scope, hostId, projectId }} definition={{ ...definition, source }} repair={vi.fn()} />;
	const user = userEvent.setup();
	const page = render(view("a", "demo", "old"));
	await user.click(trigger());
	const signal = host.POST.mock.calls[0][1].signal;
	page.rerender(view("a", "demo", "new"));
	expect(signal.aborted).toBe(true);
	page.rerender(view("b", "other", "new"));
	await act(() => pending.resolve({ error: { message: "old private failure" } }));
	expect(screen.queryByText(/old private/)).toBeNull();
	host.POST.mockResolvedValueOnce({ error: { message: "missing design file" } });
	await user.click(trigger());
	expect(await screen.findByRole("alert")).toHaveTextContent("missing design file");
	expect(host.POST.mock.calls[1][1].params.path.projectId).toBe("other");
	await user.click(button("Open in editor"));
	expect(screen.queryByRole("dialog")).toBeNull();
});

it.skipIf(!dir)("engine inspections · replay changed notes from a dirty draft and preserve YAML, undo and validation", async () => {
	const user = userEvent.setup();
	host.POST.mockResolvedValueOnce(fixture("revise")).mockResolvedValueOnce(fixture("notes")).mockResolvedValueOnce(fixture("reject"));
	render(<QueryClientProvider client={new QueryClient()}><WorkflowEditor {...scope} document={{ definition }} /></QueryClientProvider>);
	await user.click(button("YAML"));
	const source = "# unsaved\n" + definition.source;
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	trigger().focus();
	await user.keyboard("{Enter}");
	expect(await screen.findByText("Simulation only")).toBeVisible();
	expect(host.POST.mock.calls[0][1].body.source).toBe(source);
	await user.click(button("Step"));
	await user.click(button("Step"));
	expect(sample()).toHaveTextContent("Draft 1 of 3");
	await user.click(button("Back"));
	expect(sample()).toHaveTextContent("Sample reply");
	await user.click(button("Play"));
	expect(sample()).toHaveTextContent("Completed this example");
	expect(screen.getByLabelText("Simulated conversations")).toHaveTextContent("2 conversations · 2 assignments");
	const trail = within(screen.getByRole("navigation", { name: "Sample trace" }));
	await user.click(trail.getByRole("button", { name: /Is this specification ready.*Round 1/ }));
	expect(host.POST).toHaveBeenCalledTimes(1);
	const notes = "Check files of exactly 20 MB and explain why.";
	fireEvent.change(screen.getByLabelText("Example notes"), { target: { value: notes } });
	await user.click(button("Replay with changes"));
	const body = host.POST.mock.calls[1][1].body;
	expect(body.answers).toHaveLength(2);
	expect(body.answers[1].notes).toBe(notes);
	expect(body.snapshot).toBe(fixture("revise").data.snapshot);
	await user.click(within(screen.getByRole("navigation")).getByRole("button", { name: /Draft.*Would ask.*Round 2/ }));
	expect(sample()).toHaveTextContent(notes);
	await user.click(button("Restart"));
	await user.selectOptions(example(), "Reject the draft");
	await user.click(button("Play"));
 expect(sample()).toHaveTextContent("The proposed specification was rejected.");
 expect(host.POST.mock.calls[2][1].body.answers).toEqual([]);
	expect(host.POST.mock.calls[2][1].body.scenario).toBe("Reject the draft");
	await user.keyboard("{Escape}");
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(source);
	expect(button("Undo")).toBeEnabled();
	expect(screen.getByText("Unsaved")).toBeVisible();
	expect(host.POST.mock.calls.every(([route]) => route.endsWith("/simulate"))).toBe(true);
	host.POST.mockResolvedValueOnce({ data: { definition, readers: [], actions: [], issues: [] } });
	await user.click(button("Validate and preview"));
	expect(host.POST.mock.calls[3][1].body.operation).toBe("validate");
	expect(host.POST.mock.calls[3][1].body.definition.source).toBe(source);
});

it.skipIf(!dir)("engine inspections · recover a missing reviewer and retain the prefix", async () => {
	const user = userEvent.setup();
	host.POST.mockResolvedValueOnce(fixture("missing")).mockResolvedValueOnce(fixture("fixed"));
	render(<WorkflowTry scope={scope} definition={fixtureDefinition("testdata/panel")} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByRole("button", { name: "Play" }));
	expect(sample()).toHaveTextContent("Security reviewer");
	expect(screen.getByRole("status")).toHaveTextContent("all branches must reply");
	expect(screen.getByRole("status")).not.toHaveTextContent(" of ");
	await user.click(button("Request changes"));
	await user.click(button("Supply and continue"));
	const answers = host.POST.mock.calls[1][1].body.answers;
	expect(answers).toHaveLength(4);
	expect(JSON.parse(answers[3].value).approved).toBe(false);
	expect(sample()).toHaveTextContent("Completed this example");
});

it.skipIf(!dir).each(["2", "3", "independent"])("engine inspections · render the pinned v%s assignment", async version => {
	const user = userEvent.setup();
	host.POST.mockResolvedValueOnce(fixture(version === "independent" ? version : "v" + version));
	render(<WorkflowTry scope={scope} definition={fixtureDefinition("testdata/guide-2")} repair={vi.fn()} />);
	await user.click(trigger());
	expect(sample()).toHaveTextContent(version === "independent" ? "Independent agent" : "team.impact@" + version);
	expect(sample()).toHaveTextContent(version === "3" ? "migration risks" : "integration risks");
	expect(sample()).toHaveTextContent("Check the upload boundary first");
});

it("lets an author clear obsolete sample inputs after removing the last custom port", async () => {
	const user = userEvent.setup();
	const view = (source: string) => <WorkflowTry scope={scope} definition={{ ...definition, source }} repair={vi.fn()} />;
	const trace = { snapshot: "pin", scenario: "Manual", scenarios: ["Manual"], steps: [], status: "invalid", reason: "Missing flag" };
	host.POST.mockResolvedValueOnce({ data: { ...trace, ports: { flag: "Bool" } } })
		.mockResolvedValueOnce({ data: { ...trace, ports: {}, reason: "Unexpected flag" } })
		.mockResolvedValueOnce({ data: { ...trace, ports: {}, status: "success", reason: "Complete", steps: [{ location: {}, title: "Complete" }] } });
	const page = render(view("inputs: {flag: Bool}"));
	await user.click(trigger());
	await user.click(screen.getByText("Sample inputs"));
	await user.type(screen.getByLabelText(/Other inputs/), "flag: true");
	await user.keyboard("{Escape}");
	page.rerender(view("inputs: {}"));
	await user.click(trigger());
	await user.click(button("Try current draft"));
	expect(await screen.findByRole("alert")).toHaveTextContent("Unexpected flag");
	await user.click(screen.getByText("Sample inputs"));
	const other = screen.getByLabelText(/Other inputs/);
	expect(other).toHaveValue("flag: true");
	await user.clear(other);
	await user.click(button("Replay example"));
	expect(host.POST.mock.calls[2][1].body.inputs).toBe("");
	expect(sample()).toHaveTextContent("Complete");
});

it.skipIf(!dir)("engine inspections · tries a question without files and explains unavailable sources", async () => {
	const user = userEvent.setup();
	host.POST.mockResolvedValueOnce(fixture("investigation")).mockResolvedValueOnce(fixture("no-sources"));
	render(<WorkflowTry scope={scope} definition={{...fixtureDefinition("testdata/open-research"), taskType:"planning", requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:0} }}} repair={vi.fn()} />);
	await user.click(trigger());
	await screen.findByLabelText("Example");
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ files: [], prompt: expect.any(String) });
	await user.click(button("Play"));
	expect(sample()).toHaveTextContent("challenges");
	expect(screen.queryByRole("link")).toBeNull();
	await user.selectOptions(example(), "No usable sources");
	await user.click(button("Play"));
	expect(sample()).toHaveTextContent("No briefing was written");
	expect(sample()).toHaveTextContent("Review the source gaps");
	expect(sample()).not.toHaveTextContent("source file");
	expect(host.POST.mock.calls.map(([path]) => path)).toEqual(Array(2).fill("/api/v1/projects/{projectId}/workflows/simulate"));
});

it.skipIf(!dir)("engine inspections · missing input shows a remedy without a first step", async () => {
	host.POST.mockResolvedValueOnce(fixture("missing-input"));
	render(<WorkflowTry scope={scope} definition={fixtureDefinition("testdata/research")} repair={vi.fn()} />);
	await userEvent.setup().click(trigger());
	const issue = await screen.findByRole("alert");
	expect(issue).toHaveTextContent("Add 1 more file");
	expect(issue).toHaveTextContent("No steps ran");
	expect(screen.queryByRole("button", { name:"Play" })).toBeNull();
});

it("uses the explicit question and documents bindings alongside general inputs", async () => {
	const user = userEvent.setup();
	const ports = { question: "Text", documents: "Artifact[]", flag: "Bool" };
	host.POST.mockResolvedValue({ data: { ports, promptPort: "question", filesPort: "documents", scenario: "Example", scenarios: ["Example"], status: "invalid", steps: [] } });
	render(<WorkflowTry scope={scope} definition={definition} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByText("Sample inputs"));
	fireEvent.change(screen.getByLabelText("Sample prompt"), { target: { value: "Edited question" } });
	fireEvent.change(screen.getByLabelText(/Mock files/), { target: { value: "notes.md, data.csv" } });
	fireEvent.change(screen.getByLabelText(/Other inputs/), { target: { value: "flag: true" } });
	await user.click(button("Replay example"));
	expect(host.POST.mock.calls[1][1].body).toMatchObject({ prompt: "Edited question", files: ["notes.md", "data.csv"], inputs: "flag: true" });
});

it.each([
	{ name: "canonical names without explicit bindings", trace: { ports: { prompt: "Text", files: "Artifact[]" } } },
	{ name: "current ports without a task binding", trace: { ports: { prompt: "Text", files: "Artifact[]" }, requirements: {} } },
])("leaves $name in Other inputs", async ({ trace }) => {
	const user = userEvent.setup();
	host.POST.mockResolvedValue({ data: { ...trace, scenario: "Sample", scenarios: ["Sample"], status: "invalid", steps: [] } });
	render(<WorkflowTry scope={scope} definition={definition} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByText("Sample inputs"));
	expect(screen.queryByLabelText("Sample prompt")).toBeNull();
	expect(screen.queryByLabelText(/Mock files/)).toBeNull();
	expect(screen.getByLabelText(/Other inputs/)).toBeVisible();
});

it.skipIf(!dir).each([[0, 6], [2, 4], [3, 3]])("engine inspections · pairs turns for %i continued reviewers", async (continued, total) => {
	const user = userEvent.setup();
	host.POST.mockResolvedValue(fixture("panel-" + continued));
	render(<WorkflowTry scope={scope} definition={definition} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByRole("button", { name: "Play" }));
	const rounds = screen.getByRole("region", { name: "Simulated conversations" });
	expect(rounds).toHaveTextContent(total + " conversations · 6 assignments");
	expect(within(rounds).queryAllByText(/· Continued$/)).toHaveLength(continued);
	const turns = within(rounds).getAllByRole("button");
	expect(turns).toHaveLength(6);
	await user.click(turns[3]);
	expect(sample()).toHaveTextContent("corrected-B");
	expect(sample()).toHaveTextContent("New assignment");
	expect(sample()).toHaveTextContent("lab.context-reviewer@1");
});

it.skipIf(!dir).each([true, false])("engine inspections · pairs both writer assignments in one simulated conversation (attempts present: %s)", async attempts => {
	const user = userEvent.setup();
	const published = JSON.parse(readFileSync(join(dir!, "spec-definition.json"), "utf8"));
	const trace = fixture("spec");
	if (!attempts) {
		for (const step of trace.data.steps) delete step.request?.attempt;
	}
	host.POST.mockResolvedValue(trace);
	render(<WorkflowTry scope={scope} definition={published} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByRole("button", { name: "Play" }));
	const rounds = screen.getByRole("region", { name: "Simulated conversations" });
	expect(rounds).toHaveTextContent("1 conversation · 2 assignments");
	await user.click(within(rounds).getByRole("button", { name: /Round 2.*Continued/ }));
	expect(sample()).toHaveTextContent("New assignment");
	expect(sample()).toHaveTextContent(/Changes.*Previous/i);
});

it.skipIf(!dir)("engine inspections · explains both sides of the last revision before replay", async () => {
	const user = userEvent.setup();
	host.POST.mockResolvedValueOnce(fixture("proposal"));
	render(<WorkflowTry scope={scope} definition={fixtureDefinition("testdata/proposal")} repair={vi.fn()} />);
	await user.click(trigger());
	await user.click(await screen.findByRole("button", { name: "Play" }));
	const trace = within(screen.getByRole("navigation", { name: "Sample trace" }));
	await user.click(trace.getByRole("button", { name: /Is this specification ready.*Round 2/ }));
	expect(sample()).toHaveTextContent("Draft 2 of 3");
	expect(sample()).toHaveTextContent("approve · Returns this file as the workflow result.");
	expect(sample()).toHaveTextContent("Sends this file and your notes to the writer for draft 3.");
	expect(sample()).not.toHaveTextContent("final draft");
	await user.click(trace.getByRole("button", { name: /Is this specification ready.*Round 3/ }));
	expect(sample()).toHaveTextContent("Draft 3 of 3");
	expect(sample()).toHaveTextContent("revise · This is the final draft. Requesting changes will end this run.");
	expect(sample()).toHaveTextContent("reject · Stops the run. The proposed specification was rejected.");
	expect(screen.getByLabelText("Decision")).toHaveValue("revise");
	expect(host.POST).toHaveBeenCalledTimes(1);
});
