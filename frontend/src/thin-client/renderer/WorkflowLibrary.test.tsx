import { fixtureDefinition, fixtureTemplates } from "../../renderer/lib/workflow-fixtures.test-support";
import { duplicateWorkflow } from "../../renderer/components/workflow-picker.test-support";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { useState, type ComponentProps } from "react";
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
	examples: [definition("team.panel@1", false)], contracts: [], replacement: "{}",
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
	return { cache, show: (id: string, props?: Partial<ComponentProps<typeof WorkflowLibrary>>) => result.rerender(view(id, props)), user: userEvent.setup() };
}

const button = (name: string | RegExp) => screen.getByRole("button", { name });

it.each(["Workflows", "Agent templates"])("returns focus to the host summary shortcut when leaving %s", async (tab) => {
	api.get.mockResolvedValue({ data: catalogue });
	const user = userEvent.setup();
	const host = { hostId: "lab", label: "Lab", url: "", status: "connected" as const };
	function Summary() {
		const [open, setOpen] = useState(false);
		return <>
			<button inert={open} onClick={() => setOpen(true)}>Explore workflows</button>
			{open && <WorkflowLibrary hostId="lab" host={host} loaded failed={false} onRetry={vi.fn()} onClose={() => setOpen(false)}
				workspaces={[{ id: "demo", hostId: "lab", name: "Demo", path: "/", sessions: [] }]} />}
		</>;
	}
	render(<QueryClientProvider client={new QueryClient()}><Summary /></QueryClientProvider>);
	const opener = button("Explore workflows");
	opener.focus();
	await user.keyboard("{Enter}");
	const library = screen.getByRole("region", { name: "Workflows" });
	await user.click(await screen.findByRole("button", { name: tab }));
	expect(button(tab)).toHaveAttribute("aria-pressed", "true");
	button("Back to workspace").focus();
	await user.keyboard("{Enter}");
	expect(library).not.toBeInTheDocument();
	await waitFor(() => expect(opener).toHaveFocus());
});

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

it("discards pending input rule removal when leaving a draft, project or host", async () => {
	const definitions = ["team.notes@1", "team.report@1"].map(ref => {
		const source = JSON.stringify({ id: ref, steps: [], inputs: { items: { type: "Text[]", minItems: 2 } } });
		return { ...definition(ref, false), source, document: source };
	});
	api.get.mockResolvedValue({ data: { ...catalogue, definitions } });
	const { user, show } = setup();
	async function inspect(name: RegExp) {
		await user.click(await screen.findByRole("button", { name }));
		await user.click(button("Workflow settings"));
		expect(screen.queryByText("Keep current type")).toBeNull();
		expect(screen.getByLabelText("items minimum items")).toHaveValue("2");
		expect(button("Undo")).toBeDisabled();
		await user.click(screen.getByLabelText("items list"));
		expect(button("Keep current type")).toHaveFocus();
	}
	await inspect(/Notes/);
	await user.click(button("Back to workflows"));
	await inspect(/Report/);
	await user.selectOptions(screen.getByLabelText("Workflow project"), "same");
	await inspect(/Report/);
	show("b");
	await user.selectOptions(screen.getByLabelText("Workflow project"), "same");
	await inspect(/Report/);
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
	await user.click(button("Open full map"));
	expect(screen.getByLabelText("Revision")).toBeDisabled();
	expect(screen.queryByRole("button", { name: "Publish" })).toBeNull();
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	await user.click(button("Examples"));
	await user.click(button(/View template/));
	await duplicateWorkflow(user);
	expect(screen.getByLabelText("Revision")).toHaveValue("team.panel-2@1");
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
	api.post.mockResolvedValueOnce({ data: { definition: saved } }).mockReturnValueOnce(pending.promise);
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
	api.post.mockResolvedValueOnce({ data: { definition: next } }).mockResolvedValueOnce({ data: { definition: next } });
	api.get.mockResolvedValueOnce(response(next));
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	expect(api.post.mock.calls[3][1].body.definition).toMatchObject({ ref, revision: 2, source: next.source });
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
	await screen.findByText("Conflicted");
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
	await waitFor(() => expect(screen.getByLabelText("Revision")).toHaveValue("team.new-2@1"));
	expect(api.post).not.toHaveBeenCalled();
});

it("restores independent histories for two copies of one base after disconnect and Back", async () => {
	api.get.mockResolvedValue({ data: catalogue });
	const { user, show } = setup();
	for (const [index, name] of ["first", "second"].entries()) {
		await user.click(await screen.findByRole("button", { name: "Open editor · ao.planning@1" }));
		await duplicateWorkflow(user);
		const field = screen.getByLabelText("Revision");
		expect(field).toHaveValue(index ? "team.planning-2@1" : "team.planning@1");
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
	await user.click(button(/team.planning-2@1/));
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
	await user.click(button("Insert after Wait for Task completion"));
	await user.click(await screen.findByRole("menuitem", { name: "Human decision" }));
	api.post.mockRejectedValueOnce(new Error("revision changed or published, reload the draft or choose a new revision"));
	await user.click(button("Save draft"));
	await screen.findByText("Conflicted");
	await user.click(button("Reload host version"));
	await waitFor(() => expect(screen.queryByText("Conflicted")).toBeNull());
	expect(button("Save draft")).toBeEnabled();
	expect(screen.queryByText(/Another local draft uses/)).toBeNull();
	expect(screen.queryByText(/Approve this version/)).toBeNull();
	await user.click(button("Back to workflows"));
	await user.click(button(/Busy.*Unsaved/));
	await user.click(button("Use team.busy@2"));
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
	api.post.mockReturnValueOnce(pending.promise);
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Alpha/ }));
	await user.click(button("YAML"));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: source } });
	await user.click(button("Save draft"));
	await user.click(button("Back to workflows"));
	await act(async () => pending.resolve({
		data: { definition: { ...b, revision: 0, source, document: JSON.stringify({ id: b.ref, steps: [] }) } },
	}));
	await waitFor(() => expect(button(/Unsaved/)).toBeEnabled());
	await user.click(button(/Unsaved/));
	expect(screen.getByLabelText("Workflow YAML")).toHaveValue(source);
	await user.click(button("Reload host version"));
	await waitFor(() => expect(screen.queryByText("Conflicted")).toBeNull());
	expect(screen.getByLabelText("Revision")).toHaveValue(b.ref);
	expect(api.post.mock.calls[0][1]).toMatchObject({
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
	await user.click(await screen.findByRole("button", { name: "Open editor · ao.planning@1" }));
	await duplicateWorkflow(user);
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
	await screen.findByText("Published · Read-only");
	await waitFor(() => expect(refreshes()).toBe(2));
	const fields = screen.getAllByRole("button", { name: "Workflow" });
	expect(fields[1]).toHaveValue("");
	await user.click(fields[0]);
	expect(screen.queryByRole("button", { name: /team.panel@10.*v10/ })).toBeNull();
	await user.click(screen.getByRole("button", { name: /team.planning@1/ }));
	expect(choose).toHaveBeenCalledWith(expect.objectContaining({ workflowRef: ref }));
	definitions = [];
	page.rerender(view(2));
	await screen.findByRole("button", { name: /View template/ });
	expect(refreshes()).toBe(3);
	expect(screen.queryByRole("option", { name: /team.planning@1/ })).toBeNull();
});

const family = { generation: 1, archived: false, name: "", description: "" };
const unused = { uses: [], uncertain: [], versions: 2 };

it("keeps keyboard focus on Manage when the library opens before the sidebar returns focus", async () => {
	api.get.mockResolvedValue({ data: { ...catalogue, management: true } });
	let focusOnOpen: FrameRequestCallback | undefined;
	const frame = vi.spyOn(window, "requestAnimationFrame").mockImplementationOnce(callback => {
		focusOnOpen = callback;
		return 1;
	});
	try {
		const { user } = setup();
		const manage = await screen.findByRole("button", { name: "Manage Published team.panel@10" });
		manage.focus();
		expect(focusOnOpen).toBeDefined();
		act(() => focusOnOpen!(performance.now()));
		expect(manage).toHaveFocus();
		await user.keyboard("{Enter}");
		expect(await screen.findByLabelText("Manage workflow")).toBeVisible();
	} finally {
		frame.mockRestore();
	}
});

it("manages an entire family by keyboard, restores it, and rechecks deletion after a new use", async () => {
	const ref = "team.build@12";
	const rows = [definition("team.build@2"), definition(ref)];
	let metadata = { ...family };
	let deleted = false;
	let used = false;
	api.get.mockImplementation(async () => {
		const versions = deleted ? [] : rows.map(d => ({ ...d, family: metadata }));
		return { data: { ...catalogue, management: true, definitions: metadata.archived ? [] : versions,
			archived: metadata.archived ? versions : [] } };
	});
	api.post.mockImplementation(async (path, { body, params }) => {
		expect(path).toMatch(/workflows\/manage$/);
		expect(params.path.projectId).toBe("other");
		expect(body).toMatchObject({ ref, revision: 1, generation: metadata.generation });
		if (body.action === "assess") return { data: { ...unused, uses: used ? ["Queue item · queued"] : [] } };
		if (body.action === "deletePermanently" && used) return { error: { message: "Saved uses changed." } };
		if (body.action === "deletePermanently") deleted = true;
		metadata = { ...metadata, ...body.details, archived: body.action === "archive", generation: metadata.generation + 1 };
		return { data: unused };
	});
	const { user } = setup();
	const open = async (archived = false) => {
		const el = await screen.findByRole("button", { name: "Manage " + (archived ? "Archived " : "Published ") + ref });
		el.focus();
		await user.keyboard("{Enter}");
		await screen.findByText(/2 published versions/);
	};
	const confirm = async (label: string) => {
		await user.click(button(label));
		await user.click(button(label));
		await waitFor(() => expect(screen.queryByLabelText("Manage workflow")).toBeNull());
	};
	await open();
	await user.click(button("Edit details"));
	const input = screen.getByLabelText("Name");
	expect(input).toHaveFocus();
	fireEvent.change(input, { target: { value: "  " } });
	expect(button("Save details")).toBeDisabled();
	fireEvent.change(input, { target: { value: "仕様 <build>" } });
	fireEvent.change(screen.getByLabelText("Description"), { target: { value: "Checks releases" } });
	await user.click(button("Back"));
	await user.click(button("Edit details"));
	expect(screen.getByLabelText("Name")).toHaveValue("仕様 <build>");
	await user.click(button("Save details"));
	await screen.findByText("仕様 <build>");
	const search = screen.getByLabelText("Search workflows");
	await user.type(search, "releases");
	expect(button(/Callable only/)).toHaveTextContent("仕様 <build>");
	await user.clear(search);
	await open();
	await confirm("Archive workflow");
	expect(screen.queryByText(/team.build@/)).toBeNull();
	await user.click(button("Archived"));
	await open(true);
	await confirm("Restore workflow");
	await user.click(button("All workflows"));
	await open();
	await confirm("Archive workflow");
	await user.click(button("Archived"));
	await open(true);
	await user.click(button("Delete permanently"));
	await user.click(button("Cancel"));
	expect(deleted).toBe(false);
	await user.click(button("Delete permanently"));
	used = true;
	await user.click(button("Delete permanently"));
	await screen.findByText("Queue item · queued");
	expect(button("Delete permanently")).toBeDisabled();
	await user.click(button("Cancel"));
	await user.click(button("Close details"));
	used = false;
	await open(true);
	await confirm("Delete permanently");
	expect(deleted).toBe(true);
	expect(screen.getByText(/No archived workflows/)).toBeVisible();
});

it("discards one local buffer, reveals its host copy and independently deletes only the exact draft", async () => {
	const d = { ...definition("team.release@2", false), family, source: "steps: [", document: undefined };
	let present = true;
	api.get.mockImplementation(async () => ({ data: { ...catalogue, management: true,
		definitions: [definition("team.release@1"), ...(present ? [d] : [])] } }));
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: "Drafts" }));
	await user.click(button(/Resume draft/));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: "steps: [changed" } });
	await user.click(button("Back to workflows"));
	const manage = () => button(/Manage local changes/);
	await user.click(manage());
	expect(screen.queryByRole("button", { name: "Delete draft" })).toBeNull();
	await user.click(button("Discard local changes"));
	await user.keyboard("{Escape}");
	await user.keyboard("{Escape}");
	await waitFor(() => expect(manage()).toHaveFocus());
	await user.click(manage());
	await user.click(button("Discard local changes"));
	await user.click(button("Discard local changes"));
	expect(api.post).not.toHaveBeenCalled();
	await user.click(await screen.findByRole("button", { name: "Manage Draft team.release@2" }));
	await user.click(button("Delete draft"));
	api.post.mockImplementationOnce(async (_, { body }) => {
		expect(body).toEqual({ action: "deleteDraft", ref: d.ref, generation: 1, revision: 1 });
		present = false;
		return { data: unused };
	});
	await user.click(button("Delete draft"));
	await screen.findByText(/draft deleted/);
	await user.click(button("All workflows"));
	expect(button(/Callable only/)).toHaveTextContent("team.release@1");
});

it("keeps pending details scoped after disconnect and ignores a late result from another host", async () => {
	const deferred = Promise.withResolvers<unknown>();
	const draft = { ...definition("team.test@1", false), family };
	api.get.mockResolvedValue({ data: { ...catalogue, management: true, definitions: [draft] } });
	api.post.mockReturnValueOnce(deferred.promise);
	const { user, show } = setup();
	const edit = async () => {
		await user.click(await screen.findByRole("button", { name: "Manage Draft team.test@1" }));
		await user.click(button("Edit details"));
		return screen.getByLabelText("Name");
	};
	fireEvent.change(await edit(), { target: { value: "Pending name" } });
	await user.click(button("Save details"));
	show("a", { host: { hostId: "a", label: "a", status: "offline", url: "" } });
	show("b");
	expect(await edit()).toHaveValue("Test");
	await act(async () => deferred.resolve({ error: { message: "Workflow changed" } }));
	expect(screen.queryByText("Workflow changed")).toBeNull();
	show("a", { host: { hostId: "a", label: "a", status: "connected", revision: 2, url: "" } });
	expect(await edit()).toHaveValue("Pending name");
});

it("keeps the exact archived queue choice valid and out of new task choices", async () => {
	const archived = { ...definition("team.release@7", true, "implementation"), family: { ...family, archived: true, name: "Old release" } };
	const builtIn = definition("ao.implementation@1", true, "implementation");
	api.get.mockImplementation(async (_, id) => id ? { data: { ...catalogue, definitions: [builtIn], archived: [archived] } }
		: { data: { types: [{ type: "implementation" }] } });
	api.post.mockResolvedValue({ data: { definition: archived } });
	const onChange = vi.fn();
	render(<QueryClientProvider client={new QueryClient()}>
		<TaskWorkflowFields hostId="a" projectId="other" value={{ workflowRef: archived.ref }} onChange={onChange} />
		<TaskWorkflowFields hostId="a" projectId="other" value={{}} onChange={onChange} />
	</QueryClientProvider>);
	await screen.findByText("Archived");
	const fields = screen.getAllByRole("button", { name: "Workflow" });
	expect(fields[0]).toHaveValue(archived.ref);
	expect(fields[1]).toHaveValue(builtIn.ref);
	expect(screen.queryByText(/does not support/)).toBeNull();
	expect(onChange).not.toHaveBeenCalled();
});

it("keeps creation details with a local experiment and blocks uncertain local references", async () => {
	const archived = { ...definition("team.old@1"), family: { ...family, archived: true } };
	api.get.mockResolvedValue({ data: { ...catalogue, management: true, definitions: [], examples: [], archived: [archived] } });
	api.post.mockResolvedValue({ data: unused });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: "Start from scratch" }));
	await user.click(screen.getByText(/Name and description/));
	fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Experiment" } });
	fireEvent.change(screen.getByLabelText("Description"), { target: { value: "First pass" } });
	await user.click(button("YAML"));
	fireEvent.change(screen.getByLabelText("Workflow YAML"), { target: { value: "steps: [" } });
	await user.click(button("Back to workflows"));
	expect(screen.getByText("First pass")).toBeVisible();
	await user.click(button("Archived"));
	await user.click(button("Manage Archived team.old@1"));
	await screen.findByText("Check the YAML in your unsaved drafts first.");
	expect(button("Delete permanently")).toBeDisabled();
	await user.click(button("Close details"));
	await user.click(button("Drafts"));
	await user.click(button(/Manage local changes/));
	await user.click(button("Discard local changes"));
	await user.click(button("Discard local changes"));
	await screen.findByText("Experiment local changes discarded.");
	expect(api.post.mock.calls.map(([, args]) => args.body.action)).toEqual(["assess"]);
});

it("keeps the original generation when reopening pending details after a remote edit", async () => {
	let metadata = { ...family, name: "Team build", description: "First description" };
	const ref = "team.build@1";
	api.get.mockImplementation(async () => ({ data: { ...catalogue, management: true,
		definitions: [{ ...definition(ref, false), family: metadata }] } }));
	api.post.mockResolvedValue({ data: unused });
	const { user, cache } = setup();
	const edit = async () => {
		await user.click(await screen.findByRole("button", { name: "Manage Draft " + ref }));
		await user.click(button("Edit details"));
	};
	await edit();
	fireEvent.change(screen.getByLabelText("Name"), { target: { value: "My build" } });
	await user.click(button("Close details"));
	metadata = { ...metadata, generation: 2, description: "New remote description" };
	await act(async () => { await cache.invalidateQueries({ queryKey: ["workflow-catalogue"] }); });
	await edit();
	expect(screen.getByLabelText("Name")).toHaveValue("My build");
	expect(button("Save details")).toBeDisabled();
	expect(screen.getByRole("alert")).toHaveTextContent("New remote description");
	expect(api.post).not.toHaveBeenCalled();
	await user.click(button("Reapply my edits"));
	expect(screen.getByLabelText("Description")).toHaveValue("New remote description");
	await user.click(button("Save details"));
	expect(api.post.mock.calls[0][1].body).toMatchObject({
		action: "details", generation: 2, details: { name: "My build", description: "New remote description" },
	});
});

it("requires a choice when a local sibling saves its own family details first", async () => {
	const first = { ...definition("team.new@1", false), family: { ...family, name: "First name" } };
	let saved = false;
	api.get.mockImplementation(async () => ({ data: { ...catalogue, management: true,
		examples: [], definitions: saved ? [first] : [] } }));
	api.post.mockImplementation(async (_, { body }) => {
		saved = true;
		return { data: { definition: { ...first, ref: body.definition.ref } } };
	});
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: "Start from scratch" }));
	for (const name of ["First name", "Second name"]) {
		if (name === "Second name") {
			await user.click(button("New workflow"));
			await user.click(await screen.findByRole("menuitem", { name: "From scratch" }));
			fireEvent.change(screen.getByLabelText("Revision"), { target: { value: "team.new@2" } });
		}
		await user.click(await screen.findByText(/Name and description/));
		fireEvent.change(screen.getByLabelText("Name"), { target: { value: name } });
		await user.click(button("Back to workflows"));
	}
	await user.click(button(/First name/));
	await user.click(button("Save draft"));
	await screen.findByText("Draft saved");
	await user.click(button("Back to workflows"));
	await user.click(button(/Second name/));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.new@2");
	expect(button("Save draft")).toBeDisabled();
	expect(screen.getByLabelText("Name")).toHaveValue("Second name");
	const revision = screen.getByLabelText("Revision");
	fireEvent.change(revision, { target: { value: "team.independent@1" } });
	expect(button("Save draft")).toBeEnabled();
	expect(screen.getByLabelText("Name")).toHaveValue("Second name");
	fireEvent.change(revision, { target: { value: "team.new@2" } });
	await user.click(button("Use existing details"));
	await user.click(button("Save draft"));
	await waitFor(() => expect(api.post).toHaveBeenCalledTimes(2));
	expect(api.post.mock.calls[0][1].body.definition.initialDetails.name).toBe("First name");
	expect(api.post.mock.calls[1][1].body.definition.initialDetails).toBeUndefined();
});

it("edits the latest project version, resumes the unsaved buffer and restores older content above it", async () => {
	const versions = [9, 10, 12].map(n => {
		const ref = "team.design@" + n;
		const source = JSON.stringify({ id: ref, agents:{reader:{template:"team.read@"+n}}, steps: [{ id: "step" + n, call: "team.prepare@2" }] });
		return { ...definition(ref), source, document: source, revision: 43, family: { name: "Design first", generation: 1 } };
	});
	api.get.mockResolvedValue({ data: { ...catalogue, management: true, definitions: versions, examples: [] } });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Design first.*Published/ }));
	await user.click(button("Edit workflow"));
	expect(screen.getByText(/From team.design@12/)).toHaveTextContent("Publish as team.design@13");
	await user.click(button("YAML"));
	const raw = screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement;
	expect(raw.value).toContain("step12");
	fireEvent.change(raw, { target: { value: raw.value + "# keep local" } });
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	await user.click(button(/Design first.*Published/));
	await user.click(button(/Resume v13/));
	expect((screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value).toContain("# keep local");
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	await user.click(screen.getByText(/Older revisions/));
	await user.click(button("team.design@9"));
	await user.click(button("Restore as new version"));
	expect(screen.getByText(/From team.design@9/)).toHaveTextContent("Publish as team.design@14");
	expect(api.post).not.toHaveBeenCalled();
	api.post.mockRejectedValueOnce(new Error("revision changed or published"));
	await user.click(button("Save draft"));
	await screen.findByText("Conflicted");
	const restored = api.post.mock.calls[0][1].body.definition;
	expect(restored).toMatchObject({ ref: "team.design@14", revision: 0 });
	expect(restored.source).toContain("step9");
	expect(restored.source).toContain("team.read@9");
	expect(restored.source).toContain("team.prepare@2");
	await user.click(button("Use team.design@15"));
	expect(button("Publish")).toBeDisabled();
	await user.click(button("Undo"));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.design@14");
	await user.click(button("Redo"));
	expect(screen.getByLabelText("Revision")).toHaveValue("team.design@15");
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	expect(screen.getAllByRole("button", { name: /Unsaved/ })).toHaveLength(2);
	expect(screen.getAllByRole("button", { name: /Design first.*Published/ })).toHaveLength(1);
});

it("skips exact versions reserved by the workflow agent cutover", async () => {
	api.get.mockResolvedValue({ data: {
		...catalogue, management: true, definitions: [definition("team.build@1")],
		reserved: ["team.build@2", "team.report@1"],
	} });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: /Build.*Published/ }));
	await user.click(button("Edit workflow"));
	expect(screen.getByText(/From team.build@1/)).toHaveTextContent("Publish as team.build@3");
	await user.click(button("Back to workflow"));
	await user.click(button("Back to workflows"));
	await user.click(button("Open editor · team.build@1"));
	await user.click(button("Duplicate as new"));
	const field = screen.getByLabelText("New workflow name");
	await user.clear(field);
	await user.type(field, "Report");
	expect(screen.getByText(/New draft · team.report-2@1/)).toBeVisible();
});

it("duplicates an exhausted family independently of archived and retired names and saves new details", async () => {
	const source = definition("team.design@999999999");
	const archived = { ...definition("team.release@8"), family: { archived: true } };
	api.get.mockResolvedValue({ data: { ...catalogue, management: true, definitions: [source, archived], retired: ["team.release-2"] } });
	const { user } = setup();
	await user.click(await screen.findByRole("button", { name: "Open editor · team.design@999999999" }));
	expect(screen.getByText("No higher version available.")).toBeVisible();
	expect(screen.queryByRole("button", { name: "Edit workflow" })).toBeNull();
	await user.click(button("Duplicate as new"));
	const field = screen.getByLabelText("New workflow name");
	await user.clear(field);
	expect(button("Create draft")).toBeDisabled();
	await user.type(field, "Release");
	expect(screen.getByText(/New draft · team.release-3@1/)).toBeVisible();
	await user.click(button("Create draft"));
	expect(api.post).not.toHaveBeenCalled();
	api.post.mockRejectedValueOnce(new Error("Disconnected"));
	await user.click(button("Save draft"));
	await screen.findByText("Disconnected");
	expect(api.post.mock.calls[0][1].body).toMatchObject({ operation: "draft", base: source.ref, definition: {
		ref: "team.release-3@1", revision: 0, initialDetails: { name: "Release" },
	} });
});

it("opens the requested project’s examples despite duplicate names and prepares an unused editable family", async () => {
	const example = {
		...fixtureDefinition("testdata/open-research"), taskType: "planning", requirements: { prompt: {type:"Text", nonBlank:true}, files: {type:"Artifact[]", minItems:0} },
		initialDetails: { name: "Open research", description: "Investigate a question and find sources" },
	};
	const existing = { ...example, initialDetails: undefined, published: true, family: { ...family, name: "Research" } };
	api.get.mockResolvedValue({ data: { ...catalogue, management: true, launchChecks: true, templates: fixtureTemplates, definitions: [existing], examples: [example] } });
	const { user, show, cache } = setup();
	cache.setQueryData(["workflow-project", "b"], "other");
	show("b", { examplesProject: "same", workspaces: ["same", "other"].map(id => ({ id, hostId: "b", name: "Desktop", path: "/", sessions: [] })) });
	expect(await screen.findByRole("option", { name: "Desktop · same" })).toBeInTheDocument();
	expect(screen.getByLabelText("Workflow project")).toHaveValue("same");
	expect(await screen.findByText("Open research")).toBeVisible();
	expect(button("Examples")).toHaveAttribute("aria-pressed", "true");
	expect(screen.getByText(/Investigate a question and find sources · Files optional/)).toBeVisible();
	const create = button("Create project copy");
	create.focus();
	await user.keyboard("{Enter}");
	expect(screen.getByLabelText("Revision")).toHaveValue("team.open-research-2@1");
	await user.click(screen.getByText(/Name and description/));
	expect(screen.getByLabelText("Name")).toHaveValue("Open research");
	expect(screen.getByLabelText("Description")).toHaveValue(example.initialDetails.description);
	await user.click(button("YAML"));
	expect((screen.getByLabelText("Workflow YAML") as HTMLTextAreaElement).value).toContain("ao.source-researcher@1");
	expect(api.post).not.toHaveBeenCalled();
});
