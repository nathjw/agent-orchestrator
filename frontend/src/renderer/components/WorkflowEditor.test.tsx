import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { WorkflowEditor } from "./WorkflowEditor";

const host = vi.hoisted(() => ({ POST: vi.fn() }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: () => host }));
afterEach(cleanup);

it("uses a draft revision only for its own reference, even when another draft has the same counter", async () => {
	const definitions = ["team.a@1", "team.b@1"].map((ref) => {
		const source = JSON.stringify({ apiVersion: "ao/v1", id: ref, inputs: {}, outputs: {}, steps: [] });
		return { ref, source, document: source, revision: 1, published: false };
	});
	const user = userEvent.setup();
	host.POST.mockRejectedValue(new Error("Conflict"));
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
	const save = screen.getByRole("button", { name: "Save draft" });
	for (const [i, ref] of ["team.a@1", "team.b@1", "team.new@1"].entries()) {
		fireEvent.change(screen.getByLabelText("Revision"), { target: { value: ref } });
		await user.click(save);
		await waitFor(() => expect(host.POST).toHaveBeenCalledTimes(i + 1));
		expect(host.POST.mock.calls[i][1].body.definition).toMatchObject({ ref, revision: i === 0 ? 1 : 0 });
	}
});
