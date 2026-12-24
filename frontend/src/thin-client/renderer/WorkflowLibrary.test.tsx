import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ComponentProps } from "react";
import { ShellProvider } from "../../renderer/lib/shell-context";
import { TaskWorkflowFields } from "../../renderer/components/TaskWorkflowFields";
import { WorkflowLibrary } from "./WorkflowLibrary";

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForSessionHost: (host: string) => ({
		GET: (_: string, request?: { params: { path: { projectId: string } } }) => api.get(host, request?.params.path.projectId),
		POST: api.post,
	}),
}));

afterEach(() => { cleanup(); vi.resetAllMocks(); });

function definition(ref: string, published = true, taskType?: string) {
	const source = JSON.stringify({ id: ref, steps: [{ wait: "ao.taskCompleted" }] });
	return { ref, source, document: source as string | undefined, published, taskType, revision: 1 };
}
const catalogue = {
	definitions: [
		definition("ao.planning@1", true, "planning"),
		definition("team.panel@2"), definition("team.panel@10"),
		{ ...definition("team.broken@1", false), document: undefined, source: "steps: [" },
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
	yaml.focus();
	await user.keyboard("{Escape}");
	expect(yaml).toHaveFocus();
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

it("groups numeric revisions, opens immutable sources and keeps a renamed copy", async () => {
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
	expect(screen.getByLabelText("Revision")).toHaveValue("team.panel@3");
	await user.click(button("Back to workflows"));
	await user.click(button("Drafts"));
	await user.click(button(/Unsaved/));
	fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.renamed@1" } });
	await user.click(button("Back to workflows"));
	expect(button(/Unsaved/)).toHaveTextContent("team.renamed@1");
	expect(api.post).not.toHaveBeenCalled();
});

it.each(["active", "inactive"])("reopens only the saved revision when the project is %s at write completion", async (state) => {
	const ref = "team.notes@1";
	const draft = (revision: number, step: string) => {
		const steps = [{ id: step, wait: "ao.taskCompleted" }];
		const source = `apiVersion: ao/v1\nid: ${ref}\nsteps:\n  - id: ${step}\n    wait: ao.taskCompleted`;
		return { ...definition(ref, false), revision, source, document: JSON.stringify({ apiVersion: "ao/v1", id: ref, steps }) };
	};
	const initial = draft(1, "initial");
	const saved = draft(2, "first");
	const next = draft(3, "second");
	const response = (d: typeof initial) => ({ data: { ...catalogue, definitions: [...catalogue.definitions, d] } });
	api.get.mockResolvedValue(response(initial));
	const { user, show } = setup();
	const pending = Promise.withResolvers<unknown>();
	api.post.mockReturnValueOnce(pending.promise);
	await user.click(await screen.findByRole("button", { name: /Notes/ }));
	await user.click(button("YAML"));
	const edit = (value: string) => fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value } });
	edit(saved.source);
	await user.click(button("Save draft"));
	expect(api.post.mock.calls[0][1].body).not.toHaveProperty("review");
	expect(api.post.mock.calls[0][1].body.definition.revision).toBe(1);
	await user.click(button("Back to workflows"));
	expect(button(/Notes/)).toBeDisabled();
	expect(button(/Planning/)).toBeEnabled();
	show("b");
	expect(await screen.findByRole("button", { name: /Notes/ })).toBeEnabled();
	show("a");
	expect(await screen.findByRole("button", { name: /Notes/ })).toBeDisabled();
	const project = () => screen.getByLabelText("Workflow project");
	if (state === "inactive") {
		await user.selectOptions(project(), "same");
		expect(await screen.findByRole("button", { name: /Notes/ })).toBeEnabled();
	}
	const refresh = Promise.withResolvers<unknown>();
	api.get.mockReturnValueOnce(refresh.promise);
	await act(async () => pending.resolve({ data: { definition: saved } }));
	if (state === "inactive") {
		await user.selectOptions(project(), "other");
		expect(screen.queryByRole("button", { name: /Notes/ })).toBeNull();
		expect(screen.getByText("Loading workflows…")).toBeVisible();
	} else {
		expect(button(/Notes/)).toBeDisabled();
	}
	expect(api.get).toHaveBeenLastCalledWith("a", "other");
	await act(async () => refresh.resolve(response(saved)));
	await waitFor(() => expect(button(/Notes/)).toBeEnabled());
	await user.click(button(/Notes/));
	await user.click(button("YAML"));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(saved.source);
	edit(next.source);
	api.post.mockResolvedValueOnce({ data: { definition: next } });
	api.get.mockResolvedValueOnce(response(next));
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(api.post.mock.calls[1][1].body.definition).toMatchObject({ ref, revision: 2, source: next.source });
});

it("offers a newer host draft after a conflict and preserves the stale local edit separately", async () => {
	api.get.mockResolvedValue({ data: catalogue });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Broken/ }));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: "steps: [local]" } });
	const newer = { ...definition("team.broken@1", false), revision: 2, document: undefined, source: "steps: [remote]" };
	api.get.mockResolvedValue({ data: { ...catalogue, definitions: [newer] } });
	api.post.mockRejectedValueOnce(new Error("Revision changed"));
	await user.click(button("Save draft"));
	await screen.findByText("Revision changed");
	await user.click(button("Back to workflows"));
	await user.click(button(/Broken.*Host draft/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(newer.source);
	await user.click(button("Back to workflows"));
	await user.click(button(/Broken.*Unsaved/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("steps: [local]");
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

it("restores independent histories for two copies of one base after disconnect and Back", async () => {
	api.get.mockResolvedValue({ data: catalogue });
	const { user, show } = setup();
	for (const [index, name] of ["first", "second"].entries()) {
		await user.click(await screen.findByRole("button", { name: /ao.planning@1/ }));
		await user.click(button("Make a copy"));
		const field = screen.getByLabelText("Revision");
		expect(field).toHaveValue("team.planning@" + (index + 1));
		await user.click(button("YAML"));
		fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: name + ": [" } });
		await user.click(button("Back to workflows"));
	}
	await user.click(button(/team.planning@1/));
	show("a", { host: { hostId: "a", url: "", label: "a", status: "offline" } });
	expect(screen.getByText("Offline")).toBeVisible();
	show("a", { host: { hostId: "a", url: "", label: "a", status: "connected", revision: 2 } });
	await user.click(await screen.findByRole("button", { name: /team.planning@1/ }));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("first: [");
	await user.click(button("Undo"));
	expect((screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value).toContain("team.planning@1");
	await user.click(button("Back to workflows"));
	await user.click(button(/team.planning@2/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("second: [");
	await user.click(button("Back to workflows"));
	await user.click(button(/team.planning@1/));
	await user.click(button("Redo"));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue("first: [");
	expect(api.post).not.toHaveBeenCalled();
});

it("reloads a competing revision and can fork the preserved local document with no write authority", async () => {
	const initial = definition("team.busy@1", false);
	const newer = { ...initial, revision: 2 };
	api.get.mockResolvedValueOnce({ data: { ...catalogue, definitions: [initial] } })
		.mockResolvedValue({ data: { ...catalogue, definitions: [newer] } });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Busy/ }));
	await user.click(button("Insert after Wait for Task Completed"));
	await user.click(await screen.findByRole("menuitem", { name: "Human decision" }));
	api.post.mockRejectedValueOnce(new Error("revision changed or published, reload the draft or choose a new revision"));
	await user.click(button("Save draft"));
	await screen.findByText("Conflicted");
	await user.click(button("Reload host version"));
	await waitFor(() => expect(screen.queryByText("Conflicted")).toBeNull());
	expect(screen.queryByText(/Approve this version/)).toBeNull();
	await user.click(button("Back to workflows"));
	await user.click(button(/Busy.*Unsaved/));
	await user.click(button("Make a copy"));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.busy@2");
	await user.click(button("YAML"));
	expect((screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value).toContain("Approve this version");
	api.post.mockRejectedValueOnce(new Error("Disconnected"));
	await user.click(button("Save draft"));
	expect(api.post.mock.calls[1][1].body.definition).toMatchObject({ ref: "team.busy@2", revision: 0 });
});

it("reloads the submitted YAML ID when a conflicting rename returns after Back", async () => {
	const a = definition("team.alpha@1", false);
	const b = definition("team.beta@1", false);
	api.get.mockResolvedValue({ data: { ...catalogue, definitions: [a, b] } });
	const pending = Promise.withResolvers<unknown>();
	const source = "id: team.beta@1\nsteps: []\n# local";
	api.post.mockReturnValueOnce(pending.promise).mockResolvedValueOnce({
		data: { definition: { ...b, revision: 0, source, document: JSON.stringify({ id: b.ref, steps: [] }) } },
	});
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Alpha/ }));
	await user.click(button("YAML"));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	await user.click(button("Save draft"));
	await user.click(button("Back to workflows"));
	await act(async () => pending.reject(new Error("revision changed or published")));
	await waitFor(() => expect(button(/Unsaved/)).toBeEnabled());
	await user.click(button(/Unsaved/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(source);
	await user.click(button("Reload host version"));
	await waitFor(() => expect(screen.queryByText("Conflicted")).toBeNull());
	expect(screen.getByLabelText("Revision")).toHaveValue(b.ref);
	expect(api.post.mock.calls[1][1]).toMatchObject({
		params: { path: { projectId: "other" } }, body: { operation: "parse", definition: { source } },
	});
});

it("finds older published revisions by ref and by their own launch eligibility", async () => {
	api.get.mockResolvedValue({ data: { ...catalogue, definitions: [
		definition("team.build@2", true, "implementation"), definition("team.build@20"),
	] } });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: "Tasks" }));
	expect(button(/Build/)).toHaveTextContent("team.build@2");
	await user.click(button("Reusable"));
	expect(button(/Build/)).toHaveTextContent("team.build@20");
	await user.click(button("All workflows"));
	await user.type(screen.getByLabelText("Search workflows"), "team.build@2");
	expect(screen.queryByText("team.build@20")).toBeNull();
	expect(button(/Build/)).toHaveTextContent("team.build@2");
});

it("publishes from the library into both mounted pickers with one catalogue refresh per connection", async () => {
	const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
	const user = userEvent.setup();
	const choose = vi.fn();
	let definitions = catalogue.definitions;
	api.get.mockImplementation(async (_, projectId) => projectId
		? { data: { ...catalogue, definitions } }
		: { data: { types: [{ type: "planning" }] } });
	const refreshes = () => api.get.mock.calls.filter(([, projectId]) => projectId === "demo").length;
	const view = (revision: number) => {
		const host = { hostId: "lab", label: "Lab", url: "", status: "connected" as const, revision };
		const fields = { hostId: "lab", projectId: "demo", value: { taskType: "planning" as const }, onChange: choose };
		return <QueryClientProvider client={cache}>
			<ShellProvider value={{ daemonStatus: { state: "ready" }, workspaceStartupState: "ready",
				openRemoteProjectSettings: vi.fn(), remoteHosts: [host] }}>
				<TaskWorkflowFields {...fields} compact />
				<TaskWorkflowFields {...fields} />
				<WorkflowLibrary hostId="lab" host={host} loaded failed={false} onRetry={vi.fn()} onClose={vi.fn()}
					workspaces={[{ id: "demo", hostId: "lab", name: "Demo", path: "/", sessions: [] }]} />
			</ShellProvider>
		</QueryClientProvider>;
	};
	const page = render(view(1));
	await user.click(await screen.findByRole("button", { name: /Built-in/ }));
	await user.click(button("Make a copy"));
	const ref = "team.planning@1";
	expect(screen.getByLabelText("Revision")).toHaveValue(ref);
	expect(refreshes()).toBe(1);
	const pending = Promise.withResolvers<unknown>();
	api.post.mockReturnValueOnce(pending.promise);
	await user.click(button("Validate and preview"));
	expect(button("Validating…")).toHaveAttribute("aria-disabled", "true");
	await user.keyboard("{Enter}");
	expect(api.post).toHaveBeenCalledTimes(1);
	await act(async () => pending.resolve({ data: { definition: definition(ref, false), width: 1, maxTurns: 1 } }));
	await user.click(button("Close preview"));
	expect(button("Validate and preview")).toHaveFocus();
	await user.click(button("Publish"));
	const published = definition(ref, true, "planning");
	definitions = [...definitions, published];
	api.post.mockResolvedValueOnce({ data: { definition: published } });
	await user.click(button("Publish version"));
	await screen.findByRole("option", { name: /team.planning@1/ });
	expect(refreshes()).toBe(2);
	expect(screen.getByRole("combobox", { name: "Workflow" })).toHaveValue("");
	await user.click(button("Workflow"));
	expect(screen.queryByRole("menuitem", { name: /panel/i })).toBeNull();
	await user.click(screen.getByRole("menuitem", { name: /team.planning@1/ }));
	expect(choose).toHaveBeenCalledWith(expect.objectContaining({ workflowRef: ref }));
	definitions = [];
	page.rerender(view(2));
	await screen.findByRole("button", { name: /View template/ });
	expect(refreshes()).toBe(3);
	expect(screen.queryByRole("option", { name: /team.planning@1/ })).toBeNull();
});
