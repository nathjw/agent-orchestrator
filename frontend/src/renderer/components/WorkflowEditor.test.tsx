import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(() => {
	cleanup();
	host.POST.mockReset();
});

async function openDraft() {
	const definitions = ["team.a@1", "team.b@1"].map((ref) => {
		const source = JSON.stringify({ apiVersion: "ao/v1", id: ref, inputs: {}, outputs: {}, steps: [] });
		return { ref, source, document: source, revision: 1, published: false };
	});
	const user = userEvent.setup();
	render(
		<QueryClientProvider client={new QueryClient()}>
			<WorkflowEditor
				hostId="h"
				projectId="p"
				catalogue={{ definitions, contracts: [], examples: [], presets: [], replacement: "{}" }}
			/>
		</QueryClientProvider>,
	);
	await user.click(screen.getByRole("button", { name: "Edit workflows" }));
	return user;
}

it("uses a draft revision only for its own reference, even when another draft has the same counter", async () => {
	host.POST.mockRejectedValue(new Error("Conflict"));
	const user = await openDraft();
	const save = screen.getByRole("button", { name: "Save draft" });
	for (const [i, ref] of ["team.a@1", "team.b@1", "team.new@1"].entries()) {
		fireEvent.change(screen.getByLabelText("Revision"), { target: { value: ref } });
		await user.click(save);
		await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(i + 1));
		expect(host.POST.mock.calls[i][1].body.definition).toMatchObject({ ref, revision: i === 0 ? 1 : 0 });
	}
});

it("continues editing the reference returned by a direct YAML save without preview", async () => {
	const source = "apiVersion: ao/v1\nid: team.new@1\nsteps: []\n";
	const saved = { ref: "team.new@1", revision: 1, source, published: false };
	host.POST.mockResolvedValue({ data: { definition: saved } });
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "YAML" }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	const save = screen.getByRole("button", { name: "Save draft" });
	await user.click(save);
	await screen.findByText("Draft saved");
	expect(host.POST.mock.calls[0][1].body).toMatchObject({ operation: "draft", definition: { source } });
	await user.click(save);
	expect(host.POST.mock.calls[1][1].body.definition).toMatchObject(saved);
});

it("builds a local reader in rows and sends the selected contract in the workflow source", async () => {
	const user = await openDraft();
	await user.click(screen.getByRole("button", { name: "New" }));
	await user.click(screen.getByText("Custom fresh roles"));
	fireEvent.change(screen.getByLabelText("Role name"), { target: { value: "architect" } });
	await user.click(screen.getByRole("button", { name: "Add fresh role" }));
	fireEvent.change(screen.getByLabelText("instructions"), { target: { value: "Assess the architecture." } });
	fireEvent.change(screen.getByLabelText("returns"), { target: { value: "Assessment" } });
	await user.selectOptions(screen.getByLabelText("Add step"), "Agent");
	fireEvent.change(screen.getByLabelText("agent"), { target: { value: "architect" } });
	host.POST.mockRejectedValue(new Error("$.roles.architect.returns: unknown type Assessment"));
	await user.click(screen.getByRole("button", { name: "Validate and preview" }));
	await screen.findByText("$.roles.architect.returns: unknown type Assessment");
	const body = host.POST.mock.calls[0][1].body;
	const doc = JSON.parse(body.definition.source);
	expect(doc.roles.architect).toMatchObject({
		instructions: "Assess the architecture.",
		inputs: { prompt: "Text", files: "Artifact[]" },
		returns: "Assessment",
	});
	expect(doc.steps[0]).toMatchObject({
		agent: "architect",
		session: "fresh",
		with: { prompt: "$in.prompt", files: "$in.files" },
		returns: "Assessment",
	});
	expect(screen.getByRole("button", { name: "Publish" })).toHaveProperty("disabled", true);
});
