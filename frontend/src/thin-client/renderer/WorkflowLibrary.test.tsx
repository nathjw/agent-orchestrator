import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ComponentProps } from "react";
import { WorkflowLibrary } from "./WorkflowLibrary";

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForSessionHost: (host: string) => ({
		GET: (_: string, request: { params: { path: { projectId: string } } }) => api.get(host, request.params.path.projectId),
		POST: api.post,
	}),
}));

afterEach(() => { cleanup(); vi.resetAllMocks(); });

function definition(ref: string, published = true, taskType?: string) {
	return { ref, source: JSON.stringify({ id: ref, steps: [{ wait: "ao.taskCompleted" }] }), published, taskType, revision: 1 };
}
const catalogue = {
	definitions: [
		definition("ao.planning@1", true, "planning"),
		definition("team.panel@2"), definition("team.panel@10"),
		{ ...definition("team.broken@1", false), source: "steps: [" },
	],
	examples: [definition("team.panel@1", false)], presets: [], contracts: [], replacement: "{}",
};

function setup() {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	const projects = ["a", "b"].flatMap((hostId) => ["same", "other"].map((id) =>
		({ id, hostId, name: hostId + id, path: "/", sessions: [] })));
	const view = (hostId: string, extra?: Partial<ComponentProps<typeof WorkflowLibrary>>) => (
		<QueryClientProvider client={cache}>
			<WorkflowLibrary key={hostId} hostId={hostId} host={{ hostId, label: hostId, url: "", status: "connected", revision: 1 }}
				workspaces={projects} preferredProject="other" loaded failed={false} onClose={vi.fn()} onRetry={vi.fn()} {...extra} />
		</QueryClientProvider>
	);
	const result = render(view("a"));
	return { show: (id: string, props?: Partial<ComponentProps<typeof WorkflowLibrary>>) => result.rerender(view(id, props)), user: userEvent.setup() };
}

const button = (name: string | RegExp) => screen.getByRole("button", { name });

it("ignores late catalogues for an identical project on another host and refreshes after reconnect", async () => {
	const pending = Promise.withResolvers<unknown>();
	api.get.mockReturnValueOnce(pending.promise).mockResolvedValueOnce({ data: catalogue });
	const { show } = setup();
	expect(screen.getByText("Loading workflows…")).toBeVisible();
	show("b");
	await screen.findByText("Planning");
	await act(async () => pending.resolve({ data: { ...catalogue, definitions: [definition("secret@1")] } }));
	expect(screen.queryByText("Secret")).toBeNull();
	expect(api.get.mock.calls).toEqual([["a", "other"], ["b", "other"]]);
	show("b", { host: { hostId: "b", label: "b", url: "", status: "offline" } });
	expect(screen.queryByText("Planning")).toBeNull();
	expect(screen.getByText("Offline")).toBeVisible();
	api.get.mockResolvedValueOnce({ error: {} }).mockResolvedValueOnce({ data: catalogue });
	show("b", { host: { hostId: "b", label: "b", url: "", status: "connected", revision: 2 } });
	fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
	await screen.findByText("Planning");
	expect(api.get).toHaveBeenCalledTimes(4);
});

it("keeps invalid YAML by host, project and draft and restores a valid recent project", async () => {
	api.get.mockResolvedValue({ data: catalogue });
	const { show, user } = setup();
	await screen.findByText("Planning");
	const project = () => screen.getByLabelText("Workflow project");
	await user.selectOptions(project(), "same");
	await user.click(await screen.findByRole("button", { name: /Broken/ }));
	const yaml = screen.getByLabelText("Workflow YAML");
	expect(yaml).toHaveValue("steps: [");
	fireEvent.change(yaml, { target: { value: "steps: [unfinished" } });
	await user.selectOptions(project(), "other");
	await user.click(button(/Broken/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("steps: [");
	show("b");
	await user.selectOptions(project(), "same");
	await user.click(await screen.findByRole("button", { name: /Broken/ }));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("steps: [");
	show("a");
	expect(project()).toHaveValue("other");
	await user.selectOptions(project(), "same");
	await user.click(button(/Unsaved/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("steps: [unfinished");
	expect(api.post).not.toHaveBeenCalled();
});

it("groups numeric revisions, opens immutable sources and never overwrites a later edit on save", async () => {
	api.get.mockResolvedValue({ data: catalogue });
	const { user } = setup();
	await screen.findByText("Planning");
	await user.click(button("Reusable"));
	expect(screen.queryByText("Planning")).toBeNull();
	expect(button(/Callable only/)).toHaveTextContent("team.panel@10");
	await user.click(screen.getByText(/Older revisions/));
	await user.click(button("team.panel@2"));
	expect(screen.getByLabelText("Revision")).toBeDisabled();
	expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
	await user.click(button("Back to workflows"));
	await user.click(button("Examples"));
	await user.click(button(/View template/));
	await user.click(button("Make a copy"));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.panel@1");
	const pending = Promise.withResolvers<unknown>();
	api.post.mockReturnValueOnce(pending.promise);
	await user.click(button("Save draft"));
	expect(api.post.mock.calls[0][1].body).not.toHaveProperty("review");
	await user.click(button("Back to workflows"));
	await user.click(button("Drafts"));
	await user.click(button(/Unsaved/));
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.renamed@1" } });
	await act(async () => pending.resolve({ data: { definition: definition("team.panel@1", false) } }));
	await user.click(button("Back to workflows"));
	expect(button(/Unsaved/)).toHaveTextContent("team.renamed@1");
	expect(api.post).toHaveBeenCalledTimes(1);
});

it("does not query absent projects and offers a blank workflow for an empty catalogue", async () => {
	api.get.mockResolvedValue({ data: { ...catalogue, definitions: [], examples: [] } });
	const { show, user } = setup();
	show("b", { workspaces: [] });
	expect(screen.getByText(/Add a project/)).toBeVisible();
	expect(api.get).not.toHaveBeenCalledWith("b", expect.anything());
	show("b", { preferredProject: "removed" });
	await user.click(await screen.findByRole("button", { name: "Start from scratch" }));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.new@1");
	await user.click(button("Back to workflows"));
	await user.click(button("New workflow"));
	await user.click(await screen.findByRole("menuitem", { name: "From scratch" }));
	await waitFor(() => expect(screen.getByLabelText("Revision")).toHaveValue("team.new@2"));
	expect(api.post).not.toHaveBeenCalled();
});
