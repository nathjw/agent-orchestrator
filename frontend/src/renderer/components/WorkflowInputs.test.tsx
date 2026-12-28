import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { load } from "js-yaml";
import { afterEach, expect, it, vi } from "vitest";
import { draftKey, type Definition } from "../lib/workflow-definitions";
import { workflowGraph } from "../lib/workflow-graph";
import { formatSource, type Fields, type Session } from "../lib/workflow-session";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => { cleanup(); localStorage.clear(); host.POST.mockReset(); });

const source = `apiVersion: ao/v1
id: lab.review-data@1
inputs:
  items: {type: "Text[]", minItems: 2}
  question: {type: Text, nonBlank: true}
outputs: {summary: Text}
steps:
  - end: {summary: $in.question}
`;
const fixture = load(source) as Fields;
const field = (name: string) => screen.getByLabelText(name);
const button = (name: string) => screen.getByRole("button", { name });
const apply = "Change type and remove rule";
const keep = "Keep current type";

async function open(doc = fixture, published = false) {
	const user = userEvent.setup();
	const client = new QueryClient();
	const definition = { ref: String(doc.id), source: doc === fixture ? source : formatSource(doc),
		document: JSON.stringify(doc), published, revision: 1 };
	function show(draft: Definition) {
		return render(<QueryClientProvider client={client}>
			<WorkflowEditor hostId="host" projectId="project" document={{ definition: draft }}
				catalogue={{ definitions: [draft], contracts: [], examples: [], replacement: "{}" }} />
		</QueryClientProvider>);
	}
	const view = show(definition);
	await user.click(button("Workflow settings"));
	const session = () => client.getQueryData<Session[]>(draftKey("host", "project"))![0];
	return { user, session, show, ...view };
}

it("retains the input boundary through a visual edit, save, reopen and YAML export", async () => {
	const { user, session, unmount, show } = await open();
	fireEvent.change(field("items type"), { target: { value: "Text" } });
	expect(button("Undo")).toBeDisabled();
	await user.selectOptions(field("items type"), "Int");
	expect(field("items minimum items")).toHaveValue("2");
	expect(field("question must not be blank")).toBeChecked();
	expect(screen.queryByRole("alert")).toBeNull();
	const next = load(session().definition.source) as Fields;
	expect(next).toEqual({ ...fixture, inputs: { ...(fixture.inputs as Fields), items: { type: "Int[]", minItems: 2 } } });
	expect(workflowGraph(next)?.inputs).toEqual({ items: "Int[]", question: "Text" });
	const saved = { ...session().definition, revision: 2 };
	host.POST.mockResolvedValueOnce({ data: { definition: saved } });
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "draft", definition: { source: saved.source } });
	unmount();
	show(saved);
	await user.click(button("Workflow settings"));
	expect(field("items minimum items")).toHaveValue("2");
	await user.click(button("YAML"));
	expect(field("Workflow YAML")).toHaveValue(saved.source);
});

it("keeps pending changes out of the draft and removes a rule in one reversible edit", async () => {
	const { user, session } = await open();
	await user.click(field("items list"));
	expect(button(keep)).toHaveFocus();
	expect(button(keep)).toHaveAccessibleDescription(/items to Text .*minimum of 2.*required lists/);
	expect(field("items list")).toBeChecked();
	expect(screen.getByText("Draft saved")).toBeVisible();
	await user.keyboard("{Escape}");
	expect(field("items type")).toHaveFocus();
	expect(button("Undo")).toBeDisabled();
	await user.click(field("items optional"));
	expect(field("items optional")).not.toBeChecked();
	await user.click(button(keep));
	expect(field("items type")).toHaveFocus();
	expect(session().definition.source).toBe(source);
	expect(session().selection).toBe("$.inputs");
	expect(button("Undo")).toBeDisabled();
	await user.click(field("items optional"));
	await user.click(button(apply));
	expect(field("items type")).toHaveFocus();
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Text[]?", question: { nonBlank: true } } });
	await user.click(button("Undo"));
	expect(session().definition.source).toBe(source);
	expect(button("Undo")).toBeDisabled();
	expect(field("items minimum items")).toHaveValue("2");
	await user.click(button("Redo"));
	expect(field("items optional")).toBeChecked();
	expect(screen.queryByLabelText("items minimum items")).toBeNull();
});

it("keeps the picker editable when removing an optional list of optional items", async () => {
	const inputs = { ...(fixture.inputs as Fields), items: { type: "Text?[]", minItems: 2 } };
	const { user, session } = await open({ ...fixture, inputs });
	await user.click(field("items optional"));
	await user.click(button(apply));
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Text?[]?" } });
	await user.click(field("items list"));
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Text?" } });
	expect(field("items optional")).toBeChecked();
	await user.selectOptions(field("items type"), "Int");
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Int?" } });
});

it("keeps zero distinct from unspecified and never clamps an over-limit file minimum", async () => {
	const { user, session } = await open({ ...fixture, types: { Row: { count: "Int" } } });
	await user.selectOptions(field("items type"), "Artifact");
	expect(field("items minimum files")).toHaveValue("2");
	await user.selectOptions(field("items minimum files"), "0");
	await user.selectOptions(field("items type"), "Row");
	expect(field("items minimum items")).toHaveValue("0");
	await user.selectOptions(field("items type"), "Artifact");
	expect(field("items minimum files")).toHaveValue("0");
	await user.click(field("items list"));
	expect(screen.getByRole("alert")).toHaveTextContent(/minimum of 0/);
	await user.click(button(apply));
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Artifact" } });
	await user.click(button("Undo"));
	expect(field("items minimum files")).toHaveValue("0");
	await user.selectOptions(field("items minimum files"), "");
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Artifact[]" } });
	await user.click(button("Undo"));
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: { type: "Artifact[]", minItems: 0 } } });
	await user.click(button("Redo"));
	await user.selectOptions(field("items type"), "Int");
	expect(load(session().definition.source)).toMatchObject({ inputs: { items: "Int[]" } });
	await user.selectOptions(field("items minimum items"), "12");
	await user.selectOptions(field("items type"), "Artifact");
	expect(screen.getByRole("alert")).toHaveTextContent(/List of files.*minimum of 12.*8 files/);
	expect(field("items type")).toHaveValue("Int");
	expect(field("items minimum items")).toHaveValue("12");
	await user.click(button(apply));
	expect(field("items minimum files")).toHaveValue("");
	await user.click(button("Undo"));
	expect(field("items minimum items")).toHaveValue("12");
});

it("drops stale choices after another edit, undo or YAML replacement", async () => {
	const { user, session } = await open();
	await user.selectOptions(field("question type"), "Int");
	expect(screen.getByRole("alert")).toHaveTextContent(/Integer.*Can’t be blank.*required Text/);
	const stale = button(apply);
	await user.selectOptions(field("items type"), "Int");
	expect(stale).not.toBeInTheDocument();
	fireEvent.click(stale);
	expect(field("question must not be blank")).toBeChecked();
	await user.selectOptions(field("question type"), "#enum");
	expect(screen.getByRole("alert")).toHaveTextContent(/Enum.*Can’t be blank/);
	await user.click(button("Undo"));
	expect(screen.queryByRole("alert")).toBeNull();
	expect(session().definition.source).toBe(source);
	await user.click(field("items list"));
	await user.click(button("YAML"));
	const replacement = source.replace("minItems: 2", "minItems: 7");
	fireEvent.change(field("Workflow YAML"), { target: { value: replacement } });
	host.POST.mockResolvedValueOnce({ data: { definition: { ...session().definition, document: JSON.stringify(load(replacement)) } } });
	await user.click(button("Canvas"));
	expect(await screen.findByLabelText("items minimum items")).toHaveValue("7");
	expect(screen.queryByRole("alert")).toBeNull();
	await user.selectOptions(field("question type"), "#enum");
	await user.click(button(apply));
	expect(field("question option 1")).toHaveValue("option");
	expect(field("items minimum items")).toHaveValue("7");
});

it("keeps unsupported imports in YAML and agent, output and record fields in shorthand", async () => {
	const inputs = { ...(fixture.inputs as Fields), unknown: { type: "Other[]", minItems: 2 },
		mixed: { type: "Text", enum: ["a"] }, malformed: { type: "Text[]", minItems: "2" } };
	const { user, session } = await open({ ...fixture, inputs, signals: { update: "Text" }, types: { Row: { cells: "Text[]" } },
		agents: { reader: { inputs: { notes: "Text[]" }, returns: "Text" } } });
	expect(screen.getAllByText("Check this input in YAML.")).toHaveLength(3);
	await user.click(screen.getByText("Record types"));
	await user.click(screen.getByText(/Row · 1 fields/));
	await user.selectOptions(field("cells type"), "Int");
	await user.click(screen.getByText("Workflow agents"));
	await user.click(screen.getByText(/reader · Independent agent/));
	await user.selectOptions(field("notes type"), "Int");
	await user.click(screen.getByText("Outputs"));
	await user.click(field("summary list"));
	await user.click(screen.getByText("Updates to pass on"));
	await user.click(field("update list"));
	expect(screen.getAllByLabelText(/minimum items/)).toHaveLength(1);
	expect(load(session().definition.source)).toMatchObject({ inputs, types: { Row: { cells: "Int[]" } },
		agents: { reader: { inputs: { notes: "Int[]" } } }, outputs: { summary: "Text[]" }, signals: { update: "Text[]" } });
});

it("does not edit a published version", async () => {
	const { user } = await open(fixture, true);
	expect(field("items type")).toBeDisabled();
	expect(field("items minimum items")).toBeDisabled();
	await user.click(field("items optional"));
	expect(screen.queryByRole("alert")).toBeNull();
	await user.click(button("YAML"));
	expect(field("Workflow YAML")).toHaveValue(source);
	expect(host.POST).not.toHaveBeenCalled();
});
