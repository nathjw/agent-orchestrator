import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { NewTask } from "./NewTask";
import { WorkFields } from "./WorkFields";
import { Workspace } from "./Workspace";
import { PairedClient } from "./client";
import type { NativePort } from "./bridge";
import type { Navigation } from "./Shell";
import { initialSettings, previewIssues, validateWork, workOptions, type Preview } from "./workSettings";

function fixture() {
	const agent = { id: "codex", installation: { state: "installed" }, authentication: { state: "authorized" }, effectiveReadiness: "ready" };
	const defaults = { projectId: "lab", defaultWorker: "codex", worker: "codex", config: { model: "survey" },
		key: "1".repeat(64), reviewers: [{ harness: "codex" }], autoReview: true };
	const definition = { ref: "lab.design@2", revision: 9, taskType: "implementation", published: true };
	const panel = { active: true, key: "panel", matches: true, reviewers: defaults.reviewers };
	const state = { agent, defaults, panel, modelError: false, missing: false, retired: false, legacy: false, signedIn: true, rejected: false,
		publisher: { id: 12, login: "field" }, requests: [] as Array<{ op: string; args: Record<string, unknown> }> };
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const req = JSON.parse(raw);
		const { op } = req;
		if (op === "cancel") return;
		state.requests.push(req);
		const reply = (body: object, status = 200) => queueMicrotask(() => port.onmessage?.(new MessageEvent("message", {
			data: JSON.stringify({ ...req, status, body }),
		})));
		if (op === "listProjects") return reply({ projects: [{ id: "lab", folderMissing: state.missing }] });
		if (op === "getTaskLaunch") return state.legacy ? reply({}, 501) :
			reply({ defaults, chatHarnesses: ["codex"], outputs: ["plan", "exploration"] });
		if (op === "getTaskTypes") return reply({ types: [{ type: "implementation" }, { type: "planning" }, { type: "pr_review" }] });
		if (op === "getWorkflowCatalogue") return reply({ launchInputs: true, launchChecks: true, definitions: [
			...state.retired ? [] : [definition], { ...definition, ref: "lab.design@3" },
			{ ...definition, published: false }, { ...definition, taskType: undefined }, { ...definition, family: { archived: true } },
		], examples: [definition], templates: [definition] });
		if (op === "getAgentReadiness" || op === "ensureAgentReadiness") return reply({ agents: [agent] });
		if (op === "listTaskGroups") return reply({ groups: [] });
		if (op === "getAgentModels") return state.modelError ? reply({}, 502) : reply({ agentId: agent.id, models: [{ id: "survey", label: "Survey", efforts: ["low"] }] });
		if (op === "listAgentAccounts") return reply({ accounts: [{ id: "a", default: true, provider: "codex", signedIn: state.signedIn }] });
		if (op === "previewWorkflow") return reply({ panel, workflowPublisher: state.publisher, definition, digest: "pin" });
		if (op === "spawnSession") return state.rejected ? reply({ code: "CHAT_AUTH_REQUIRED" }, 409) :
			reply({ session: { id: "lab-9", projectId: "lab", kind: "worker", mode: "chat", prs: [], createdAt: "1", updatedAt: "2" } }, 201);
		throw new Error("Unexpected operation");
	} };
	const client = new PairedClient(port, { handle: "home", generation: "1" }, vi.fn());
	client.reconciled(0);
	const replace = vi.fn();
	const nav = { replace } as unknown as Navigation;
	const view = <Workspace handle="home" port={{ postMessage: vi.fn(), onmessage: null }}>
		<NewTask client={client} host={{ handle: "home", label: "Lab", status: "ONLINE", address: "https://lab.invalid" }}
			project="lab" nav={nav} />
	</Workspace>;
	return { state, view, client, replace, writes: () => state.requests.filter(r => r.op === "spawnSession") };
}

const button = (name: string) => screen.getByRole<HTMLButtonElement>("button", { name });
const brief = () => screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Brief" });
async function prepare(panel = false) {
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	if (panel) fireEvent.change(screen.getByLabelText("Workflow"), { target: { value: "lab.design@2" } });
	fireEvent.click(button("Review & start"));
	if (panel) fireEvent.click(await screen.findByRole("checkbox"));
	await waitFor(() => expect(button("Start task").disabled).toBe(false));
}

it("checks and starts one default task and opens its exact conversation once", async () => {
	const { view, state, replace, writes } = fixture();
	render(view);
	await prepare();
	const start = button("Start task");
	act(() => { start.click(); start.click(); });
	await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
	expect(replace.mock.calls[0][0]).toMatchObject({ sessionId: "lab-9", agent: "lab-9", tab: "Chat" });
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args).toMatchObject({ scope: { project: "lab" }, ids: [],
		body: { taskType: "implementation", harness: "codex", expectedLaunchKey: state.defaults.key, prompt: "Compare routes" } });
	expect(writes()[0].args.body).not.toHaveProperty("workflowPublisher");
	expect(state.requests.filter(r => r.op === "ensureAgentReadiness")).toHaveLength(2);
});

it.each(["publisher", "reviewers", "default", "retired", "missing folder"])("fences a changed %s at start", async change => {
	const { view, state, writes } = fixture();
	render(view);
	await prepare(true);
	if (change === "publisher") state.publisher.id++;
	if (change === "reviewers") state.panel.matches = false;
	if (change === "default") state.defaults.key = "2".repeat(64);
	if (change === "missing folder") state.missing = true;
	if (change === "retired") state.retired = true;
	fireEvent.click(button("Start task"));
	await screen.findByText(/Launch details changed/);
	expect(button("Start task").disabled).toBe(true);
	expect(screen.queryByRole<HTMLInputElement>("checkbox")?.checked).toBeFalsy();
	expect(writes()).toHaveLength(0);
	fireEvent.click(button("Edit"));
	expect(brief().value).toBe("Compare routes");
	expect(screen.getByLabelText<HTMLSelectElement>("Workflow").value).toBe("lab.design@2");
});

it.each(["legacy", "rejected", "signedOut"])("keeps the draft during %s recovery", async failure => {
	const { view, state, replace } = fixture();
	state.legacy = failure === "legacy";
	state.rejected = failure === "rejected";
	state.signedIn = failure !== "signedOut";
	render(view);
	if (state.rejected) {
		await prepare();
		fireEvent.click(button("Start task"));
	} else fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await screen.findByText(state.legacy ? /Update AO on the host/ : /Restore the provider sign-in|or sign in on Desktop/i);
	expect(brief().value).toBe("Compare routes");
	expect(replace).not.toHaveBeenCalled();
});

it("shares validation and fields with a queue draft without granting direct launch", async () => {
	const { client, writes } = fixture();
	const options = await workOptions(client, "lab", "", client.signal);
	expect(options.types).toEqual(["implementation", "planning"]);
	expect(options.workflows.map(d => d.ref)).toEqual(["lab.design@3", "lab.design@2"]);
	const wf = options.workflows[0];
	wf.requirements = { sources: { type: "Artifact[]", minItems: 2 } };
	const settings = { ...initialSettings, workflowRef: wf.ref };
	const value = { settings, title: "Compare", prompt: "Question", files: [] };
	expect(validateWork(value, options, "draft")).toBeUndefined();
	expect(validateWork(value, options, "queue")).toMatch(/2 more files/);
	expect(validateWork({ ...value, settings: { ...settings, budget: "0.1" } }, options, "direct")).toMatch(/whole USD/);
	expect(previewIssues({ panelRoles: ["review"] } as Preview)).not.toEqual([]);
	render(<Workspace handle="home" port={{ postMessage: vi.fn(), onmessage: null }}>
		<WorkFields scope={{ project: "lab", form: "queue" }} mode="queue" settings={settings} options={options}
			title={value.title} rename={vi.fn()} change={vi.fn()}>{null}</WorkFields>
	</Workspace>);
	expect(screen.queryByRole("button", { name: /start/i })).toBeNull();
	expect(writes()).toHaveLength(0);
});


it("keeps the lead picker and draft available when a provider lookup fails", async () => {
	const { view, state, writes } = fixture();
	state.modelError = true;
	render(view);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await screen.findByText(/Cannot check this lead/);
	expect(button("Review & start").disabled).toBe(true);
	expect(screen.getByLabelText<HTMLSelectElement>("Lead agent").disabled).toBe(false);
	state.modelError = false;
	fireEvent.click(button("Refresh settings"));
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	expect(brief().value).toBe("Compare routes");
	expect(writes()).toHaveLength(0);
});
