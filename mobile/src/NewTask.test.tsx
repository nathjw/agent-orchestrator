import { pull } from "./test/navigation";
import "@testing-library/jest-dom/vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Profiler } from "react";
import { expect, it, onTestFinished, vi } from "vitest";
import { digest } from "./Attachments";
import { full, phone } from "./test/setup";
import { Connection } from "./Header";
import { NewTask } from "./NewTask";
import { checkTask, receipt, reviewLaunch } from "./taskLaunch";
import { AgentFields, TaskFields, WorkTitle } from "./WorkFields";
import { Workspace } from "./Workspace";
import { PairedClient } from "./client";
import type { NativePort } from "./bridge";
import type { Navigation } from "./Shell";
import { initialSettings, previewIssues, validateWork, workOptions, type Preview } from "./workSettings";

const policies = [undefined, false, true].flatMap((autoReview, i) => [false, true].map(autoMerge => ({
	autoReview, autoMerge, key: String(2 + i * 2 + Number(autoMerge)).repeat(64),
})));

function fixture(initial?: string) {
	const agent = { id: "codex", installation: { state: "installed" }, authentication: { state: "authorized" }, effectiveReadiness: "ready" };
	const defaults = { projectId: "lab", defaultWorker: "codex", worker: "codex", config: { model: "survey" },
		key: "1".repeat(64), reviewers: [{ harness: "codex" }], autoReview: true };
	const definition = { ref: "lab.design@2", revision: 9, taskType: "implementation", published: true };
	const panel = { active: true, key: "panel", matches: true, reviewers: defaults.reviewers };
	const session = { id: "lab-9", projectId: "lab", kind: "worker", mode: "chat", prs: [], createdAt: "1", updatedAt: "2" };
	const catalog = { agentId: agent.id, customModelEntry: "none", models: [{ id: "survey", label: "Survey", efforts: ["low"] }] };
	const state = { modes: ["default", "auto", "accept-edits", "bypass-permissions"], modeStatus: 200,
		reviewerHarnesses: undefined as string[] | undefined,
		automation: undefined as typeof policies | undefined, merge: false, eligibility: { implementationReview: true, autoMerge: true },
		capabilities: { launchInputs: true, launchChecks: true }, agent, defaults, panel, catalog, session, noReceipt: false, receiptOffline: false, apiKey: false, storageFailure: false, incompatible: false, incomplete: false, timeout: false,
		hold: "", release: undefined as (() => void) | undefined,
		saved: initial, modelError: false, missing: false, retired: false, launchStatus: 200, signedIn: true, rejected: false,
		readerKey: "b".repeat(64), holdSave: false, acknowledge: undefined as (() => void) | undefined,
		publisher: { id: 12, login: "field" }, requests: [] as Array<{ op: string; args: Record<string, unknown> }> };
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const req = JSON.parse(raw);
		const { op } = req;
		if (op === "cancel") return;
		state.requests.push(req);
		const reply = (body: object, status = 200) => {
			const data = JSON.stringify({ ...req, status, body });
			const deliver = () => queueMicrotask(() => port.onmessage?.(new MessageEvent("message", { data })));
			if (op !== state.hold) return deliver();
			state.hold = "";
			state.release = deliver;
		};
		if (op === "listProjects") return reply({ projects: [{ id: "lab", folderMissing: state.missing }] });
		if (op === "getTaskLaunch") return state.launchStatus !== 200 ? reply({}, state.launchStatus) :
			reply({ defaults, automation: state.automation, chatHarnesses: ["codex"], reviewerHarnesses: state.reviewerHarnesses, outputs: ["plan", "exploration"] });
		if (op === "getTaskTypes") return reply({ types: [{ type: "implementation", eligibility: state.eligibility }, { type: "planning" }, { type: "pr_review" }] });
		if (op === "getWorkflowCatalogue") return reply({ ...state.capabilities, definitions: [
			{ ...definition, ref:"ao.implementation@1" }, ...state.retired ? [] : [{ ...definition, reviewPanel: true }], { ...definition, ref: "lab.design@3" },
			{ ...definition, published: false }, { ...definition, taskType: undefined }, { ...definition, family: { archived: true } },
		], examples: [definition], templates: [definition] });
		if (op === "getAgentReadiness" || op === "ensureAgentReadiness") return reply({ agents: [agent, { ...agent, id: "claude-code" }] });
		if (op === "listTaskGroups") return reply({ groups: [] });
		if (op === "listChatPermissionModes") return reply({ launchApprovalCheck: true,
			agents: state.modes.length ? [{ agent: req.args.agents, modes: state.modes }] : [] }, state.modeStatus);
		if (op === "getAgentModels") return state.modelError ? reply({}, 502) : reply(catalog);
		if (op === "listAgentAccounts") return reply({ accounts: [{ id: "a", default: true, provider: "codex", device: state.apiKey, loggedIn: state.apiKey, signedIn: state.signedIn }] });
		if (op === "previewWorkflow") {
			const active = req.args.direct?.autoReview ?? req.args.queue?.autoReview ?? defaults.autoReview;
			const review = active ? { panel, workflowPublisher: state.publisher } : { panel: { active: false } };
			return reply({ ...(req.args.workflowRef === definition.ref && review), definition: { ...definition, ref: req.args.workflowRef },
				readerKey: state.readerKey, digest: "pin" });
		}
		if (op === "getTaskAutoMerge") return reply({ taskId: session.id, enabled: state.merge, owner: "task" });
		if (op === "spawnSession") {
			Object.assign(session, { autoReviewEnabled: req.args.body.autoReview ?? defaults.autoReview });
			state.merge = req.args.body.autoMerge ?? false;
			if (state.timeout) return reply({}, 504);
			if (state.incompatible) return queueMicrotask(() => port.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ ...req, failure: "INCOMPATIBLE" }),
			})));
			if (state.incomplete) return reply({ code: "CLIENT_REQUEST_INCOMPLETE" }, 409);
			return state.rejected ? reply({ code: "CHAT_AUTH_REQUIRED" }, 409) : reply({ session }, 201);
		}
		if (op === "getTaskReceipt" && state.noReceipt) return reply({ ...req.args, sessionId: "" });
		if (op === "getTaskReceipt" && state.receiptOffline) return reply({}, 503);
		if (op === "getTaskReceipt") return state.incomplete ? reply({ code: "CLIENT_REQUEST_INCOMPLETE" }, 409) :
			reply({ ...req.args, sessionId: "lab-9" });
		if (op === "getSession") return reply({ session });
		throw new Error("Unexpected operation");
	} };
	const client = new PairedClient(port, { handle: "home", generation: "1" }, vi.fn());
	client.reconciled(0);
	const replace = vi.fn();
	const nav = { replace, back: vi.fn() } as unknown as Navigation;
	const storage: NativePort = { onmessage: null, postMessage(raw) {
		const { id, op, workspace } = JSON.parse(raw);
		if (op === "checkpoint" && !state.storageFailure) state.saved = workspace;
		if (op !== "commitCheckpoint") return;
		const acknowledge = () => {
			if (!state.storageFailure) state.saved = workspace;
			storage.onmessage?.(new MessageEvent("message", {
				data: JSON.stringify({ v: 1, id, result: { error: state.storageFailure ? "STORAGE" : "" } }),
			}));
		};
		if (state.holdSave) state.acknowledge = acknowledge;
		else queueMicrotask(acknowledge);
	} };
	const editor = (api?: PairedClient) => <Workspace initial={initial} handle="home" port={storage}>
		<NewTask client={api} host={{ handle: "home", label: "Lab", status: "ONLINE", address: "https://lab.invalid" }}
			project="lab" nav={nav} />
	</Workspace>;
	return { state, view: editor(client), editor, client, replace, writes: () => state.requests.filter(r => r.op === "spawnSession") };
}

const button = (name: string) => screen.getByRole<HTMLButtonElement>("button", { name });
const taskSettings = () => screen.getByRole("button", { name: /^Settings · / });
const brief = () => screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Brief" });
async function openReview(panel: boolean) {
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	if (panel) {
		fireEvent.click(taskSettings());
		fireEvent.change(screen.getByLabelText("Workflow"), { target: { value: "lab.design@2" } });
		fireEvent.click(button("Close Settings"));
	}
	fireEvent.click(button("Review & start"));
}

async function prepare(panel = false) {
	await openReview(panel);
	if (panel) fireEvent.click(await screen.findByRole("checkbox"));
	await waitFor(() => expect(button("Start task").disabled).toBe(false));
}

it("keeps quick task checks silent and shows a slow approval check as progress while Review stays locked", async () => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	const { view, state, writes } = fixture();
	state.hold = "listChatPermissionModes";
	const app = render(<Connection value={{}}>{view}</Connection>);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	const notices = document.querySelector<HTMLElement>(".editor-notices")!;
	expect(notices).toBeEmptyDOMElement();
	expect(screen.queryByRole("status")).toBeNull();
	await act(() => vi.advanceTimersByTimeAsync(0));
	expect(state.release).toBeDefined();
	await act(() => vi.advanceTimersByTimeAsync(150));
	expect(notices).toBeEmptyDOMElement();
	expect(screen.queryByRole("status")).toBeNull();
	expect(button("Review & start")).toBeDisabled();
	await act(() => vi.advanceTimersByTimeAsync(100));
	const status = screen.getByRole("status");
	expect(status).toHaveTextContent("Loading settings…");
	expect(status.closest(".bar")).toBeTruthy();
	app.rerender(<Connection value={{ phase: "checking" }}>{view}</Connection>);
	expect(status).toHaveTextContent("Reconnecting · Drafts only");
	app.rerender(<Connection value={{}}>{view}</Connection>);
	expect(screen.getByRole("status")).toBe(status);
	expect(status).toHaveTextContent("Loading settings…");
	expect(notices).toBeEmptyDOMElement();
	expect(screen.queryByRole("alert")).toBeNull();
	expect(button("Review & start")).toBeDisabled();
	await act(async () => state.release!());
	expect(notices).toBeEmptyDOMElement();
	expect(screen.queryByRole("status")).toBeNull();
	expect(button("Review & start")).toBeEnabled();
	expect(writes()).toEqual([]);
});

it.each([
	["omitted", "Review"], ["rejected", "Review"],
	["omitted", "Retry preview"], ["rejected", "Retry preview"],
])("invalidates approval through Edit when the policy is %s during %s", async (failure, stage) => {
	const { view, state, writes } = fixture();
	render(view);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	const review = button("Review & start");
	await waitFor(() => expect(review).toBeEnabled());
	if (stage === "Retry preview") {
		state.modeStatus = 503;
		fireEvent.click(review);
		const retry = await screen.findByRole("button", { name: "Retry preview" });
		expect(review).toBeDisabled();
		// Hold only the preview so the editor confirms its policy first.
		state.modeStatus = 200;
		state.hold = "ensureAgentReadiness";
		fireEvent.click(retry);
		await waitFor(() => expect(state.release).toBeDefined());
		await waitFor(() => expect(review).toBeEnabled());
	}
	const resumePreview = state.release;
	state.release = undefined;
	state.hold = "listChatPermissionModes";
	if (failure === "omitted") state.modes = [];
	else state.modeStatus = 503;
	if (resumePreview) await act(async () => resumePreview());
	else fireEvent.click(review);
	await waitFor(() => expect(state.release).toBeDefined());
	const releaseReview = state.release!;
	state.release = undefined;
	state.modes = ["auto"];
	state.modeStatus = 200;
	state.hold = "listChatPermissionModes";
	await act(async () => releaseReview());
	await screen.findByRole("button", { name: /^Fix Approval policy.*Couldn’t confirm/ });
	expect(button("Start task")).toBeDisabled();
	fireEvent.click(button("Edit"));
	expect(button("Review & start")).toBeDisabled();
	expect(state.release).toBeDefined();
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	const field = sheet().getByRole("button", { name: /^Approval policy/ });
	expect(field).toHaveAccessibleName(/Unconfirmed/);
	await act(async () => state.release!());
	expect(field).toHaveAccessibleName(/Project default/);
	fireEvent.click(button("Close Settings"));
	expect(button("Review & start")).toBeEnabled();
	expect(writes()).toEqual([]);
});

it.each([503, 501])("handles a failed task settings read (%i) inside the approval picker", async status => {
	const { view, state, writes } = fixture();
	state.launchStatus = status;
	render(view);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	const message = status === 501 ? /Update AO on the host/ : /Couldn’t confirm the host response/;
	await screen.findByText(message);
	expect(button("Review & start")).toBeDisabled();
	await editApproval();
	const picker = within(screen.getByRole("dialog", { name: "Approval policy" }));
	expect(picker.getByRole("status")).toHaveTextContent(message);
	expect(state.requests.some(req => req.op === "listChatPermissionModes")).toBe(false);
	if (status === 501) {
		expect(picker.queryByRole("button", { name: "Retry" })).toBeNull();
		return;
	}
	state.launchStatus = 200;
	state.hold = "getTaskLaunch";
	fireEvent.click(picker.getByRole("button", { name: "Retry" }));
	await picker.findByText("Loading policies…");
	expect(picker.queryByRole("button", { name: "Retry" })).toBeNull();
	await act(async () => state.release!());
	expect(await picker.findByRole("radio", { name: /^Project default/ })).toBeChecked();
	fireEvent.click(button("Close Approval policy"));
	fireEvent.click(button("Close Settings"));
	expect(button("Review & start")).toBeEnabled();
	expect(writes()).toEqual([]);
});

it("keeps automatic approval retries quiet until the agent needs attention", async () => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); });
	const { view, state } = fixture();
	state.modes = [];
	render(view);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await act(() => vi.advanceTimersByTimeAsync(250));
	for (let i = 0; i < 9; i++) {
		expect(screen.queryByRole("alert")).toBeNull();
		expect(button("Review & start")).toBeDisabled();
		await act(() => vi.advanceTimersByTimeAsync(3000));
	}
	await act(() => vi.advanceTimersByTimeAsync(250));
	expect(screen.getByRole("alert")).toHaveTextContent(/still unconfirmed/);
	fireEvent.click(screen.getByRole("button", { name: /^Fix Agent .*still unconfirmed/ }));
	expect(document.activeElement).toHaveAccessibleName(/^Approval policy/);
});

it("rechecks files on return and only warns about persistent loss of access", async () => {
	vi.useFakeTimers();
	onTestFinished(() => { vi.useRealTimers(); delete window.aoDocuments; });
	const file = { id: "local", name: "map.jpg", mimeType: "image/jpeg", bytes: 120 };
	phone.set("home", { [legacyKey("draft")]: JSON.stringify(oldBrief), [legacyKey("files")]: JSON.stringify([file]) });
	let available = true;
	const checks: string[] = [];
	window.aoDocuments = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op !== "check") return;
		checks.push(msg.file);
		const data = JSON.stringify({ ...msg, result: available ? file : "STALE" });
		this.onmessage?.(new MessageEvent("message", { data }));
	} };
	const { editor, client, writes } = fixture();
	const online = <Connection value={{}}>{editor(client)}</Connection>;
	const background = <Connection value={{ phase: "checking", background: true }}>{editor()}</Connection>;
	const resuming = <Connection value={{ phase: "checking" }}>{editor()}</Connection>;
	const { rerender } = render(online);
	const tick = () => act(() => vi.advanceTimersByTimeAsync(250));
	await tick();
	expect(button("Review & start")).toBeEnabled();
	available = false;
	rerender(background);
	await tick();
	expect(screen.getByText(/Reconnecting/)).toBeVisible();
	expect(document.querySelector(".editor-notices")).toBeEmptyDOMElement();
	expect(button("Review & start")).toBeDisabled();
	expect(checks).toHaveLength(1);
	available = true;
	rerender(resuming);
	await tick();
	expect(checks).toHaveLength(2);
	expect(button("Attach files")).toBeEnabled();
	expect(button("Review & start")).toBeDisabled();
	rerender(online);
	await tick();
	expect(checks).toHaveLength(2);
	expect(button("Review & start")).toBeEnabled();
	expect(screen.queryByRole("alert")).toBeNull();
	rerender(background);
	available = false;
	rerender(resuming);
	await act(() => vi.advanceTimersByTimeAsync(0));
	expect(screen.queryByRole("alert")).toBeNull();
	expect(button("Review & start")).toBeDisabled();
	await tick();
	expect(screen.getByRole("alert")).toHaveTextContent(/reselect/i);
	fireEvent.click(screen.getByRole("button", { name: /^Remove map.jpg/ }));
	rerender(online);
	await tick();
	expect(screen.queryByRole("alert")).toBeNull();
	expect(button("Review & start")).toBeEnabled();
	expect(brief()).toHaveValue(oldBrief.text);
	expect(writes()).toEqual([]);
});

it("checks only the lead and active reviewers when a queued preset is unavailable", async () => {
	const { client, state } = fixture();
	const taskAgents = [{ name: "Optional", harness: "claude-code", agentConfig: { permissions: "auto" as const } }];
	const review = await reviewLaunch(client, { handle: "home", scope: { kind: "queue", project: "lab",
		owner: "row", instance: "row", version: "1", draft: "edit" } },
		{ settings: initialSettings, title: "Retitled", prompt: "Check routes", files: [] }, new AbortController().signal,
		{ draft: false, settings: { taskAgents, lead: { agent: "codex", agentConfig: { model: "survey", permissions: "auto" } },
			mode: "chat", reviewer: { harness: "codex" }, autoReview: true } });
	expect(review.issues).toEqual([]);
	expect(state.requests.find(r => r.op === "ensureAgentReadiness")?.args.agentIds).toEqual(["codex"]);
});

it("checks and starts one default task and opens its exact conversation once", async () => {
	const { view, state, replace, writes } = fixture();
	render(view);
	await prepare();
	const start = button("Start task");
	const details = button("Execution details");
	expect(details).toHaveAttribute("aria-expanded", "false");
	expect(screen.getByText(/https:\/\/lab.invalid/)).not.toBeVisible();
	fireEvent.click(details);
	expect(screen.getByText(/https:\/\/lab.invalid/)).toBeVisible();
	expect(screen.getByText(/ao.implementation@1/)).toBeVisible();
	fireEvent.click(details);
	expect(screen.getByText(/ao.implementation@1/)).not.toBeVisible();
	expect(writes()).toEqual([]);
	act(() => { start.click(); start.click(); });
	await waitFor(() => expect(replace).toHaveBeenCalledTimes(1));
	expect(replace.mock.calls[0][0]).toMatchObject({ sessionId: "lab-9", agent: "lab-9", tab: "Chat" });
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args).toMatchObject({ scope: { project: "lab" }, ids: [],
		body: { workflowRef:"ao.implementation@1",workflowReaderKey:state.readerKey,taskType: "implementation", harness: "codex", expectedLaunchKey: state.defaults.key, prompt: "Compare routes" } });
	expect(writes()[0].args.body).not.toHaveProperty("workflowPublisher");
	expect(state.requests.filter(r => r.op === "ensureAgentReadiness")).toHaveLength(2);
});

it("keeps consent clicked as soon as the reviewed publisher appears", async () => {
	const { view, writes } = fixture();
	// Click on the first commit showing the checkbox, before passive effects run.
	let clicked = false;
	render(<Profiler id="preview" onRender={() => {
		if (clicked) return;
		const input = screen.queryByRole<HTMLInputElement>("checkbox");
		if (input && !input.disabled) {
			clicked = true;
			input.click();
		}
	}}>{view}</Profiler>);
	await openReview(true);
	await waitFor(() => expect(button("Start task").disabled).toBe(false));
	expect(screen.getByRole<HTMLInputElement>("checkbox").checked).toBe(true);
	expect(writes()).toHaveLength(0);
});

it("keeps publisher consent and focus through a held preview and checks again after an event during storage", async () => {
	const { view, state, client, replace, writes } = fixture();
	render(view);
	await prepare(true);
	const start = button("Start task");
	const consent = screen.getByRole<HTMLInputElement>("checkbox");
	start.focus();
	state.hold = "previewWorkflow";
	const event = { projectId: "lab", sessionId: "", type: "project_updated", seq: "1" };
	act(() => client.invalidate(event));
	await waitFor(() => expect(state.release).toBeDefined(), { timeout: 2000 });
	expect(document.activeElement).toBe(start);
	expect(consent.checked).toBe(true);
	expect(consent.disabled).toBe(false);
	expect(screen.queryByText("Preparing review…")).toBeNull();
	state.holdSave = true;
	fireEvent.click(start);
	await waitFor(() => expect(state.acknowledge).toBeDefined());
	expect(writes()).toEqual([]);
	act(() => {
		client.invalidate({ ...event, seq: "2" });
		state.release!();
		state.acknowledge!();
	});
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toMatchObject({ prompt: "Compare routes", workflowPublisher: state.publisher,
		workflowReaderKey: state.readerKey, clientRequestId: expect.any(String) });
});

it("stops a changed publisher during the durable save without reporting a lost launch", async () => {
	const { view, state, client, writes } = fixture();
	render(view);
	await prepare(true);
	state.holdSave = true;
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(state.acknowledge).toBeDefined());
	act(() => {
		state.publisher.login = "replacement";
		client.invalidate({ projectId: "lab", sessionId: "", type: "project_updated", seq: "1" });
		state.acknowledge!();
	});
	await screen.findByText(/Launch details changed/);
	expect(screen.queryByText(/unconfirmed/)).toBeNull();
	expect(state.requests.some(r => r.op === "getTaskReceipt")).toBe(false);
	expect(writes()).toEqual([]);
	expect(brief().value).toBe("Compare routes");
});

it("preserves an explicit Off and the reviewed login when an unused memory preview changes", async () => {
	const { view, state, writes, replace } = fixture();
	render(view);
	await prepare(true);
	Object.assign(state.defaults, { memories: available });
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toMatchObject({ useMemories: false, workflowPublisher: state.publisher });
});

it("requires a new receipt after dispatching a retry with the same launch ID", async () => {
	const { view, state, writes, replace } = fixture();
	state.timeout = state.noReceipt = true;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	fireEvent.click(button("Review retry"));
	await waitFor(() => expect(button("Retry identical request").disabled).toBe(false));
	expect(screen.getByText("Retry the original request")).toBeVisible();
	expect(screen.queryByText("Start when you confirm")).toBeNull();
	// The retry preflight still finds no receipt. The retry creates the task
	// and loses its reply, so only the next receipt can resolve the launch.
	state.holdSave = true;
	fireEvent.click(button("Retry identical request"));
	await waitFor(() => expect(state.acknowledge).toBeDefined());
	state.noReceipt = false;
	state.hold = "getTaskReceipt";
	state.acknowledge!();
	await waitFor(() => expect(state.release).toBeDefined());
	expect(writes()).toHaveLength(2);
	expect(writes()[1].args).toEqual(writes()[0].args);
	expect(screen.queryByRole("button", { name: "Prepare separate draft" })).toBeNull();
	expect(button("Review retry").disabled).toBe(true);
	expect(brief().value).toBe("Compare routes");
	state.release!();
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(replace.mock.calls[0][0]).toMatchObject({ sessionId: "lab-9" });
	expect(writes()).toHaveLength(2);
});

it.each([false, true])("keeps a newer brief through a late receipt and clears only used reviewer grants (edited %s)", async edited => {
	const { view, state, writes, replace, client } = fixture();
	state.incompatible = true;
	state.automation = policies;
	state.reviewerHarnesses = ["codex"];
	state.hold = "getTaskReceipt";
	render(view);
	await automationSettings();
	fireEvent.click(mergeSwitch());
	fireEvent.click(sheet().getByRole("button", { name: /^Primary reviewer/ }));
	fireEvent.click(sheet().getByRole("button", { name: /^Approval policy · Primary reviewer/ }));
	fireEvent.click(await screen.findByRole("radio", { name: /^Bypass permissions/ }));
	fireEvent.click(button("Close Settings"));
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(state.release).toBeDefined());
	fireEvent.change(brief(), { target: { value: "My next task" } });
	expect(button("Review retry").disabled).toBe(true);
	if (edited) {
		fireEvent.click(taskSettings());
		fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
		fireEvent.click(sheet().getByRole("button", { name: /^Primary reviewer/ }));
		fireEvent.click(sheet().getByRole("button", { name: /^Approval policy · Primary reviewer/ }));
		fireEvent.click(await screen.findByRole("radio", { name: /^Auto/ }));
		fireEvent.click(button("Close Settings"));
	}
	act(() => {
		client.invalidate({ projectId: "lab", sessionId: "other", type: "session_updated", seq: "1" });
		state.release!();
	});
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(brief().value).toBe("My next task");
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toHaveProperty("autoMerge", true);
	expect(writes()[0].args.body).toHaveProperty("reviewers.0.agentConfig.permissions", "bypass-permissions");
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "false");
	expect(sheet().getByRole("button", { name: /^Primary reviewer/ })).toHaveTextContent(edited ? "Auto" : "Read-only (default)");
	expect(!!sheet().queryByRole("button", { name: "Use project reviewers" })).toBe(edited);
});

it("requires fresh publisher consent after losing write access", async () => {
	const { view, client, writes } = fixture();
	render(view);
	await prepare(true);
	act(() => client.loseContinuity());
	const consent = screen.getByRole<HTMLInputElement>("checkbox");
	expect(consent.disabled).toBe(true);
	expect(consent.checked).toBe(false);
	act(() => client.reconciled(client.continuity));
	await waitFor(() => expect(consent.disabled).toBe(false));
	expect(consent.checked).toBe(false);
	expect(button("Start task").disabled).toBe(true);
	expect(writes()).toHaveLength(0);
});

it.each(["publisher", "reviewers", "default", "retired", "missing folder", "reader key"])("fences a changed %s at start", async change => {
	const { view, state, writes } = fixture();
	render(view);
	await prepare(true);
	if (change === "reader key") state.readerKey = "";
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
	fireEvent.click(taskSettings());
	expect(screen.getByLabelText<HTMLSelectElement>("Workflow").value).toBe("lab.design@2");
});

it.each(["legacy", "rejected", "signedOut"])("keeps the draft during %s recovery", async failure => {
	const { view, state, replace } = fixture();
	if (failure === "legacy") state.launchStatus = 501;
	state.rejected = failure === "rejected";
	state.signedIn = failure !== "signedOut";
	render(view);
	if (state.rejected) {
		await prepare();
		fireEvent.click(button("Start task"));
	} else fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await screen.findByText(failure === "legacy" ? /Update AO on the host/ : /Restore the provider sign-in|or sign in on Desktop/i);
	expect(brief().value).toBe("Compare routes");
	expect(replace).not.toHaveBeenCalled();
});

it("shares validation and fields with a queue draft without granting direct launch", async () => {
	const { client, writes } = fixture();
	const options = await workOptions(client, "lab", "", client.signal);
	expect(options.types).toEqual(["implementation", "planning"]);
	expect(options.workflows.map(d => d.ref)).toEqual(["ao.implementation@1", "lab.design@3", "lab.design@2"]);
	const wf = options.workflows[1];
	wf.requirements = { question: { type:"Text", nonBlank:true }, documents: { type: "Artifact[]", minItems: 2 } };
	const settings = { ...initialSettings, workflowRef: wf.ref };
	const value = { settings, title: "Compare", prompt: "Question", files: [] };
	expect(validateWork(value, options, "draft")).toBeUndefined();
	expect(validateWork(value, options, "queue")).toMatch(/2 more files/);
	expect(validateWork(value, options, "direct")).toMatch(/2 more files/);
	expect(validateWork({ ...value, settings: { ...settings, workflowRef: "", budget: "0.1" } }, options, "direct")).toMatch(/whole USD/);
	expect(previewIssues({ panelRoles: ["review"] } as Preview)).not.toEqual([]);
	render(<Workspace handle="home" port={{ postMessage: vi.fn(), onmessage: null }}>
		<WorkTitle scope={{ project: "lab", form: "queue" }} mode="queue" title={value.title} rename={vi.fn()} />
		<TaskFields scope={{ project: "lab", form: "queue" }} mode="queue" settings={settings} options={options} change={vi.fn()} />
		<AgentFields scope={{ project: "lab", form: "queue" }} mode="queue" settings={settings} options={options} change={vi.fn()} />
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
	fireEvent.click(screen.getByRole("button", { name: /^Fix Agent/ }));
	expect(document.activeElement).toBe(screen.getByLabelText("Lead agent"));
	expect(screen.getByLabelText<HTMLSelectElement>("Lead agent").disabled).toBe(false);
	fireEvent.click(button("Close Settings"));
	state.modelError = false;
	pull("settings");
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	expect(brief().value).toBe("Compare routes");
	expect(writes()).toHaveLength(0);
});

it("uses the host default login for an API key while rejecting explicit non-subscription picks", async () => {
	const { view, state, replace, writes, client } = fixture();
	state.apiKey = true;
	state.signedIn = false;
	const options = await workOptions(client, "lab", "", client.signal);
	expect(validateWork({ settings: { ...initialSettings, account: "a" }, prompt: "Test", title: "", files: [] },
		options, "direct")).toMatch(/signed-in/);
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).not.toHaveProperty("accountId");
	expect(writes()[0].args.body).toMatchObject({ expectedDefaultAccountId: "a" });
});

it("waits for acknowledgement before sending the recorded request", async () => {
	const { view, state, writes, replace } = fixture();
	state.holdSave = true;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(state.acknowledge).toBeDefined());
	expect(writes()).toHaveLength(0);
	state.acknowledge!();
	const saved = JSON.parse(state.saved!).entries.find(([key]: [string]) => key.includes("intentId"))[1];
	expect(saved).toEqual({ id: expect.any(String), hash: expect.any(String), draft: expect.any(String), version: 2, policy: expect.stringContaining("project") });
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).toMatchObject({ clientRequestId: saved.id });
});

it.each(["full", "failed"])("blocks dispatch when recovery storage is %s", async failure => {
	const initial = failure === "full" ? JSON.stringify({ v: 1, handle: "home", entries: [["other", "x".repeat(130800)]] }) : undefined;
	const { view, state, writes } = fixture(initial);
	render(view);
	await prepare();
	expect((state.saved ?? "").length).toBeLessThanOrEqual(131072);
	state.storageFailure = failure === "failed";
	fireEvent.click(button("Start task"));
	await screen.findByText(/Couldn’t save the launch ID/);
	expect(writes()).toHaveLength(0);
	expect(brief().value).toBe("Compare routes");
});

it("looks up the committed task after an undecodable success", async () => {
	const { view, state, writes, replace } = fixture();
	state.incompatible = true;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(state.requests.find(r => r.op === "getTaskReceipt")?.args.clientRequestId)
		.toBe((writes()[0].args.body as { clientRequestId: string }).clientRequestId);
});

it("allows setting aside a persistently incomplete receipt across reload only after confirmation", async () => {
	const first = fixture();
	first.state.incomplete = true;
	const { unmount } = render(first.view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/inspect Tasks/);
	unmount();
	const second = fixture(first.state.saved);
	second.state.incomplete = true;
	render(second.view);
	await screen.findByText(/inspect Tasks/);
	fireEvent.change(brief(), { target: { value: "Separate work" } });
	expect(button("Review retry").disabled).toBe(true);
	fireEvent.click(button("Set aside launch"));
	fireEvent.click(button("Cancel"));
	expect(button("Review retry").disabled).toBe(true);
	fireEvent.click(button("Set aside launch"));
	fireEvent.click(button("Set aside"));
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	expect(second.writes()).toHaveLength(0);
	expect(brief().value).toBe("Separate work");
	expect(second.state.saved).not.toContain("intentId");
});

it("reviews and launches the inherited project model ID with an empty direct-entry catalog", async () => {
	const { view, state, replace, writes } = fixture();
	state.defaults.config.model = "gateway/field";
	state.catalog.customModelEntry = "direct";
	state.catalog.models = [];
	render(view);
	await prepare();
	expect(screen.getByText(/gateway\/field · Default effort/)).toBeTruthy();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).not.toHaveProperty("model");
});

it("limits unlisted model IDs to direct-entry defaults and rejects known unavailable models", async () => {
	const { state, client } = fixture();
	state.defaults.config.model = "gateway/field";
	state.catalog.customModelEntry = "direct";
	const options = await workOptions(client, "lab", "", client.signal);
	const brief = { settings: initialSettings, prompt: "Compare routes", title: "", files: [] };
	expect(validateWork(brief, options, "direct")).toBeUndefined();
	const explicit = { ...brief, settings: { ...initialSettings, model: "gateway/field" } };
	expect(validateWork(explicit, options, "direct")).toMatch(/Model unavailable/);
	state.catalog.customModelEntry = "configured";
	expect(validateWork(brief, await workOptions(client, "lab", "", client.signal), "direct")).toMatch(/Model unavailable/);
	options.models.push({ id: "gateway/field", label: "Field", unavailableReason: "Upgrade" });
	expect(validateWork(brief, options, "direct")).toMatch(/Model unavailable/);
	expect(validateWork(explicit, options, "direct")).toMatch(/Model unavailable/);
});

it.each([["chat", "Chat"], ["tui", "Details"]])("recovers a committed %s task across reload without a second spawn", async (mode, tab) => {
	const first = fixture();
	first.state.incompatible = true;
	first.state.receiptOffline = true;
	const { unmount } = render(first.view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/Couldn’t confirm the host response/);
	expect(first.writes()).toHaveLength(1);
	expect(first.replace).not.toHaveBeenCalled();
	unmount();
	const second = fixture(first.state.saved);
	second.state.session.mode = mode;
	render(second.view);
	await waitFor(() => expect(second.replace).toHaveBeenCalledOnce());
	expect(second.replace.mock.calls[0][0]).toMatchObject({ sessionId: "lab-9", agent: "lab-9", tab });
	expect(second.state.requests.find(r => r.op === "getTaskReceipt")?.args.clientRequestId)
		.toBe((first.writes()[0].args.body as { clientRequestId: string }).clientRequestId);
	expect(second.state.saved).not.toContain("intentId");
	expect(second.writes()).toHaveLength(0);
});

it("keeps new launches Chat-only", async () => {
	const { state, client } = fixture();
	state.session.mode = "tui";
	const { body: { session } } = await client.read("getSession", { sessionId: "lab-9" });
	expect(() => checkTask(session, "lab")).toThrow();
});

it.each([{ id: "other" }, { projectId: "other" }, { kind: "orchestrator" }, { taskParentId: "parent" }])(
	"refuses a receipt with a mismatched worker %o", async patch => {
		const { state, client } = fixture();
		Object.assign(state.session, { mode: "tui" }, patch);
		await expect(receipt(client, "lab", "request", client.signal)).rejects.toMatchObject({ operation: "getTaskReceipt" });
	}
);

it("keeps the original request across reload when a retry becomes stale during checkpoint", async () => {
	const first = fixture();
	first.state.incompatible = first.state.noReceipt = true;
	const { unmount } = render(first.view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	const { clientRequestId } = first.writes()[0].args.body as { clientRequestId: string };
	first.state.holdSave = true;
	fireEvent.click(button("Review retry"));
	await waitFor(() => expect(button("Retry identical request").disabled).toBe(false));
	fireEvent.click(button("Retry identical request"));
	await waitFor(() => expect(first.state.acknowledge).toBeDefined());
	act(() => first.client.loseContinuity());
	first.state.acknowledge!();
	await screen.findByText(/host or launch settings changed/);
	expect(first.writes()).toHaveLength(1);
	unmount();

	const second = fixture(first.state.saved);
	render(second.view);
	await waitFor(() => expect(second.replace).toHaveBeenCalledOnce());
	expect(second.state.requests.find(r => r.op === "getTaskReceipt")?.args.clientRequestId).toBe(clientRequestId);
	expect(second.writes()).toHaveLength(0);
});

it("requires a separate draft for a changed request after a missing receipt", async () => {
	const { view, state, writes } = fixture();
	state.incompatible = state.noReceipt = true;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	fireEvent.change(brief(), { target: { value: "Different route" } });
	fireEvent.click(button("Review retry"));
	await screen.findByText(/This request changed/);
	expect(button("Retry identical request").disabled).toBe(true);
	expect(writes()).toHaveLength(1);
	fireEvent.click(button("Edit"));
	fireEvent.click(await screen.findByRole("button", { name: "Prepare separate draft" }));
	fireEvent.click(button("Set aside"));
	await screen.findByRole("button", { name: "Review & start" });
	expect(brief().value).toBe("Different route");
	expect(writes()).toHaveLength(1);
});

it("opens the exact unavailable workflow in one action after a failed preview", async () => {
	const { state, view, writes } = fixture();
	render(view);
	await prepare(true);
	state.retired = true;
	fireEvent.click(button("Start task"));
	fireEvent.click(await screen.findByRole("button", { name: /^Fix Workflow/ }));
	const field = screen.getByLabelText<HTMLSelectElement>("Workflow");
	expect(document.activeElement).toBe(field);
	expect(field.value).toBe("lab.design@2");
	expect(field.selectedOptions[0].disabled).toBe(true);
	expect(brief().value).toBe("Compare routes");
	expect(writes()).toHaveLength(0);
});

it.each(["launchChecks", "launchInputs"] as const)("keeps unsent text and the pin if refresh loses %s", async capability => {
	const { view, state, writes } = fixture();
	render(view);
	await prepare(true);
	const count = () => state.requests.filter(request => request.op === "previewWorkflow").length;
	const before = count();
	state.capabilities[capability] = false;
	fireEvent.click(button("Start task"));
	await screen.findByText(/Update AO on the host.*reconnect/);
	expect(count()).toBe(before);
	expect(writes()).toHaveLength(0);
	expect(brief().value).toBe("Compare routes");
	fireEvent.click(taskSettings());
	expect(screen.getByLabelText<HTMLSelectElement>("Workflow").value).toBe("lab.design@2");
});

it("checks a workflow draft with explicit empty inputs on the paired connection", async () => {
	const { client, state, writes } = fixture();
	const settings = { ...initialSettings, workflowRef:"lab.design@2" };
	const review = await reviewLaunch(client, { handle:"home", scope: { kind:"queue", project:"lab", owner:"row",
		instance:"row", version:"1", draft:"edit" } }, { settings, title:"Compare", prompt:"  \t", files:[] }, client.signal,
		{ draft:true, settings: { taskAgents:[], lead:{agent:"codex", agentConfig:{permissions:"auto"}}, mode:"chat", reviewer:{harness:"codex"}, autoReview:true, autoMerge:true } });
	expect(review.issues).toEqual([]);
	expect(state.requests.find(request => request.op === "previewWorkflow")?.args).toEqual({
		fileCount:0, promptProvided:false, workflowRef:settings.workflowRef, taskType:"implementation", worker:"codex",
		projectId:"lab", queue: {draft:true, autoReview:true, autoMerge:true, reviewers:[{harness:"codex"}]},
	});
	expect(writes()).toHaveLength(0);
});

const available = { status: "available", source: "host", key: "c".repeat(64) };
const sheet = () => within(screen.getByRole("dialog", { name: "Settings" }));
const memorySwitch = () => sheet().getByRole<HTMLButtonElement>("switch", { name: "Use memories" });

it.each([
	[undefined, "Update AO on the host"],
	[{ status: "unconfigured" }, "No memories configured"],
	[{ status: "unsupported" }, "This agent doesn’t support AO memories"],
	[{ status: "unavailable", source: "project" }, "Project memories are unavailable"],
	[{ ...available, key: "invalid" }, "Update AO on the host"],
] as const)("keeps memories off without verified eligibility (%j)", async (memories, reason) => {
	const { state, view, writes, replace } = fixture();
	Object.assign(state.defaults, { memories });
	render(view);
	await openReview(false);
	await screen.findByText(new RegExp("Off · " + reason));
	fireEvent.click(button("Edit"));
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	expect(memorySwitch().disabled).toBe(true);
	expect(memorySwitch().getAttribute("aria-checked")).toBe("false");
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review & start"));
	await waitFor(() => expect(button("Start task").disabled).toBe(false));
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).toMatchObject({ useMemories: false });
	expect(writes()[0].args.body).not.toHaveProperty("expectedMemoryKey");
});

it.each([false, true])("does not opt an older brief into memories (saved settings %s)", async saved => {
	const key = (name: string) => JSON.stringify(["lab", "lab", "lab", "launch/new", "1", name]);
	const entries = [[key("draft"), { text: "Old brief", top: 0, start: 0, end: 0 }]];
	const { view, state } = fixture(JSON.stringify({ v: 1, handle: "home",
		entries: saved ? [...entries, [key("settings"), initialSettings]] : entries }));
	Object.assign(state.defaults, { memories: available });
	render(view);
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	expect(brief().value).toBe("Old brief");
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	expect(memorySwitch().disabled).toBe(false);
	expect(memorySwitch().getAttribute("aria-checked")).toBe("false");
});

it("rechecks the memory key and publisher consent for a published lead", async () => {
	const { view, state, writes, replace } = fixture();
	Object.assign(state.defaults, { memories: available });
	render(view);
	await prepare(true);
	await screen.findByText("On · Host memories");
	const changed = { ...available, source: "project", key: "d".repeat(64) };
	Object.assign(state.defaults, { memories: changed });
	fireEvent.click(button("Start task"));
	await screen.findByText("On · Project memories");
	expect(writes()).toHaveLength(0);
	expect(button("Start task").disabled).toBe(true);
	fireEvent.click(screen.getByRole("checkbox"));
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).toMatchObject({ useMemories: true, expectedMemoryKey: changed.key });
});

it("does not retry an uncertain request under a new memory key", async () => {
	const { view, state, writes } = fixture();
	Object.assign(state.defaults, { memories: available });
	state.incompatible = state.noReceipt = true;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	Object.assign(state.defaults, { memories: { ...available, key: "d".repeat(64) } });
	fireEvent.click(button("Review retry"));
	await waitFor(() => expect(button("Retry identical request").disabled).toBe(false));
	fireEvent.click(button("Retry identical request"));
	await screen.findByText(/This request changed/);
	expect(writes()).toHaveLength(1);
	expect(brief().value).toBe("Compare routes");
});

it("never applies fresh defaults while an earlier launch awaits a receipt", async () => {
	const key = JSON.stringify(["lab", "lab", "lab", "launch/new", "1", "intentId"]);
	const { view, state, writes } = fixture(JSON.stringify({ v: 1, handle: "home", entries: [[key, { id: "old", hash: "old" }]] }));
	state.noReceipt = true;
	Object.assign(state.defaults, { memories: available });
	render(view);
	await screen.findByText(/No receipt yet/);
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	await waitFor(() => expect(memorySwitch().disabled).toBe(false));
	expect(memorySwitch().getAttribute("aria-checked")).toBe("false");
	expect(writes()).toHaveLength(0);
});

const legacyKey = (field: string) => JSON.stringify(["lab", "lab", "lab", "launch/new", "1", field]);
const oldBrief = { text: "Compare routes", top: 0, start: 0, end: 0 };

it("only checks the original receipt for a pre-memory launch after upgrade", async () => {
	// Pre-upgrade property order matters for both SHA-256 comparisons.
	const upload = { scope: { project: "lab", owner: "lab", instance: "lab", draft: "new", version: "1", kind: "launch" },
		ids: [], retained: [] };
	const body = { prompt: oldBrief.text, taskType: "implementation", expectedLaunchKey: "1".repeat(64), harness: "codex", accountId: "a" };
	const hash = await digest(JSON.stringify([upload, body]));
	const draft = await digest(JSON.stringify({ settings: initialSettings, files: [], title: "", prompt: oldBrief.text }));
	phone.set("home", { [legacyKey("draft")]: JSON.stringify(oldBrief) });
	const { view, state, writes, replace } = fixture(JSON.stringify({ v: 1, handle: "home",
		entries: [[legacyKey("intentId"), { id: "previous", hash, draft }]] }));
	state.noReceipt = true;
	Object.assign(state.defaults, { memories: available });
	render(view);
	await screen.findByText(/No receipt yet/);
	expect(screen.queryByRole("button", { name: "Review retry" })).toBeNull();
	expect(screen.getByText(/only check the original receipt/i)).toBeTruthy();
	expect(brief().value).toBe(oldBrief.text);
	expect(button("Prepare separate draft").disabled).toBe(false);
	state.noReceipt = false;
	fireEvent.click(button("Check original receipt"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(state.requests.filter(r => r.op === "getTaskReceipt").map(r => r.args.clientRequestId)).toEqual(["previous", "previous"]);
	expect(writes()).toEqual([]);
	await waitFor(() => expect(phone.get("home")?.[legacyKey("draft")]).toBeUndefined());
});

it("retries a restored brief after switching On and back Off with an empty receipt", async () => {
	phone.set("home", { [legacyKey("draft")]: JSON.stringify(oldBrief), [legacyKey("settings")]: JSON.stringify(initialSettings) });
	const first = fixture();
	Object.assign(first.state.defaults, { memories: available });
	first.state.incompatible = first.state.noReceipt = true;
	const { unmount } = render(first.view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	expect(first.writes()[0].args.body).toMatchObject({ useMemories: false });
	unmount();
	const second = fixture(first.state.saved);
	// The host upgraded while this original inherited request was pending.
	second.state.automation = policies;
	Object.assign(second.state.defaults, { memories: available });
	second.state.noReceipt = true;
	// The receipt can arrive before the restored agent's approval policies.
	second.state.hold = "listChatPermissionModes";
	render(second.view);
	await screen.findByText(/No receipt yet/);
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	await waitFor(() => expect(memorySwitch()).toBeEnabled());
	fireEvent.click(memorySwitch());
	expect(memorySwitch().getAttribute("aria-checked")).toBe("true");
	fireEvent.click(memorySwitch());
	expect(memorySwitch().getAttribute("aria-checked")).toBe("false");
	fireEvent.click(button("Close Settings"));
	await waitFor(() => expect(second.state.release).toBeDefined());
	expect(button("Review retry")).toBeDisabled();
	second.state.release!();
	await waitFor(() => expect(button("Review retry")).toBeEnabled());
	fireEvent.click(button("Review retry"));
	await waitFor(() => expect(button("Retry identical request").disabled).toBe(false));
	fireEvent.click(button("Retry identical request"));
	await waitFor(() => expect(second.replace).toHaveBeenCalledOnce());
	expect(second.writes().map(r => r.args)).toEqual([first.writes()[0].args]);
});

it.each(["discard", "launch"])("clears the old type on %s so the next eligible draft starts On", async action => {
	phone.set("home", { [legacyKey("draft")]: JSON.stringify(oldBrief) });
	const first = fixture(JSON.stringify({ v: 1, handle: "home", entries: [[legacyKey("type"), "planning"]] }));
	Object.assign(first.state.defaults, { memories: available });
	const { unmount } = render(first.view);
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	expect(taskSettings().getAttribute("aria-description")).toContain("Planning · Default workflow · Memories Off");
	if (action === "discard") {
		fireEvent.click(button("More"));
		fireEvent.click(button("Discard"));
		fireEvent.click(button("Discard"));
	} else {
		await prepare();
		fireEvent.click(button("Start task"));
		await waitFor(() => expect(first.replace).toHaveBeenCalledOnce());
	}
	await waitFor(() => expect(phone.get("home")?.[legacyKey("draft")]).toBeUndefined());
	unmount();
	const second = fixture(first.state.saved);
	Object.assign(second.state.defaults, { memories: available });
	render(second.view);
	await waitFor(() => expect(taskSettings().getAttribute("aria-description")).toContain("Implementation v1 (Default) · Memories On"));
	expect(brief().value).toBe("");
});

const reviewSwitch = () => sheet().getByRole<HTMLButtonElement>("switch", { name: "Auto Review" });
const mergeSwitch = () => sheet().getByRole<HTMLButtonElement>("switch", { name: "Auto Merge PRs" });
async function automationSettings() {
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await waitFor(() => expect(button("Review & start").disabled).toBe(false));
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
}

it("shows workflow panel access instead of native reviewer overrides during editing and confirmation", async () => {
	const { view, state, writes } = fixture();
	state.automation = policies;
	state.reviewerHarnesses = ["codex"];
	Object.assign(state.defaults, { memories: available });
	Object.assign(state.defaults.config, { permissions: "bypass-permissions" });
	Object.assign(state.defaults.reviewers[0], { agentConfig: { permissions: "default", useMemories: false } });
	render(view);
	fireEvent.change(brief(), { target: { value: "Compare routes" } });
	await waitFor(() => expect(button("Review & start")).toBeEnabled());
	fireEvent.click(taskSettings());
	fireEvent.change(screen.getByLabelText("Workflow"), { target: { value: "lab.design@2" } });
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	fireEvent.click(sheet().getByRole("button", { name: /^Primary reviewer/ }));
	expect(sheet().queryByRole("button", { name: /^Approval policy · Primary reviewer/ })).toBeNull();
	expect(sheet().queryByRole("switch", { name: "Use memories" })).toBeNull();
	expect(sheet().getByText(/project worker permissions/i)).toHaveTextContent(/Bypass permissions.*configured memories/);
	expect(sheet().getByLabelText("Primary reviewer model")).toBeEnabled();
	fireEvent.click(reviewSwitch());
	expect(sheet().getByRole("button", { name: /^Approval policy · Primary reviewer/ })).toBeVisible();
	expect(sheet().getByRole("switch", { name: "Use memories" })).toBeVisible();
	await sheet().findByRole("option", { name: "Survey" });
	fireEvent.change(sheet().getByLabelText("Primary reviewer model"), { target: { value: "survey" } });
	fireEvent.click(reviewSwitch());
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review & start"));
	await screen.findByRole("checkbox");
	const confirm = screen.getByRole("dialog", { name: "Start this task?" });
	expect(confirm).toHaveTextContent(/project worker permissions.*Bypass permissions.*configured memories/i);
	expect(confirm).not.toHaveTextContent("Read-only (default)");
	fireEvent.click(screen.getByRole("checkbox"));
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(writes()).toHaveLength(1));
	const reviewers = [{ harness: "codex", agentConfig: { model: "survey" } }];
	expect(state.requests.find(r => r.op === "previewWorkflow")?.args.direct).toEqual({ autoReview: true, autoMerge: false, reviewers });
	expect((writes()[0].args.body as { reviewers: unknown }).reviewers).toEqual(reviewers);
});

it.each([true, false])("previews and starts with task-specific reviewers when Auto Review is %s", async autoReview => {
	const { view, state, writes, replace } = fixture();
	state.automation = policies;
	state.reviewerHarnesses = ["codex", "claude-code"];
	Object.assign(state.defaults, { autoReview, memories: available });
	render(view);
	await automationSettings();
	fireEvent.click(sheet().getByRole("button", { name: /^Primary reviewer/ }));
	await sheet().findByRole("option", { name: "Survey" });
	fireEvent.change(sheet().getByLabelText("Primary reviewer model"), { target: { value: "survey" } });
	fireEvent.change(sheet().getByLabelText("Primary reviewer effort"), { target: { value: "low" } });
	await waitFor(() => expect(sheet().getByRole("switch", { name: "Use memories" })).toBeEnabled());
	fireEvent.click(sheet().getByRole("switch", { name: "Use memories" }));
	fireEvent.click(sheet().getByRole("button", { name: /^Approval policy · Primary reviewer/ }));
	fireEvent.click(await screen.findByRole("radio", { name: /^Auto/ }));
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.change(sheet().getByLabelText("Supporting reviewer 1"), { target: { value: "claude-code" } });
	expect(sheet().getByText(/Fixed by Claude Code/)).toBeVisible();
	fireEvent.click(button("Close Settings"));
	await prepare();
	const reviewers = [
		{ harness: "codex", agentConfig: { model: "survey", effort: "low", permissions: "auto", useMemories: true } },
		{ harness: "claude-code", agentConfig: {} },
	];
	expect(within(document.querySelector<HTMLElement>(".execution-facts")!).getByText("Supporting reviewer 1")).toBeVisible();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toMatchObject({ reviewers, autoMerge: false });
	expect(state.requests.find(r => r.op === "ensureAgentReadiness")?.args.agentIds)
		.toEqual(autoReview ? ["codex", "claude-code"] : ["codex"]);
	expect(state.requests.find(r => r.op === "previewWorkflow")?.args.direct).toEqual({ autoReview, autoMerge: false, reviewers });
	expect(state.requests.some(r => r.op.startsWith("set"))).toBe(false);
	expect(state.defaults.reviewers).toEqual([{ harness: "codex" }]);
});

it("restores a reviewer draft on an older host and requires explicit reset to project reviewers", async () => {
	const first = fixture();
	first.state.automation = policies;
	first.state.reviewerHarnesses = ["codex"];
	const { unmount } = render(first.view);
	await automationSettings();
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.click(button("Remove supporting reviewer 1"));
	expect(screen.queryByText("Supporting reviewer 1")).toBeNull();
	fireEvent.click(button("Add supporting reviewer"));
	fireEvent.click(button("Close Settings"));
	await waitFor(() => expect(phone.get("home")?.[legacyKey("settings")]).toContain('"reviewers"'));
	unmount();
	const { view, state, writes, replace } = fixture(first.state.saved);
	state.automation = policies;
	render(view);
	fireEvent.click(await screen.findByRole("button", { name: /^Fix .*use project reviewers/ }));
	expect(sheet().getByText(/Supporting reviewer 1/)).toBeVisible();
	fireEvent.click(button("Use project reviewers"));
	fireEvent.click(button("Close Settings"));
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).not.toHaveProperty("reviewers");
});

it.each([true, false])("shows the manual review instruction only when effective Auto Review is off (toggled to %s)", async enabled => {
	const { view, state } = fixture();
	state.automation = policies;
	Object.assign(state.defaults, { workersRequestReview: true, autoReview: !enabled });
	render(view);
	await automationSettings();
	const instruction = "The lead is instructed to request PR reviews.";
	expect(!!sheet().queryByText(instruction)).toBe(enabled);
	fireEvent.click(reviewSwitch());
	expect(!!sheet().queryByText(instruction)).toBe(!enabled);
	expect(sheet().getByText(/Primary reviewer/)).toBeVisible();
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review & start"));
	await screen.findByText("Start when you confirm");
	expect(!!screen.queryByText("Request PR reviews")).toBe(!enabled);
	expect(within(document.querySelector<HTMLElement>(".execution-facts")!).getByText("Primary reviewer")).toBeVisible();
});

it.each([false, true].flatMap(project => policies.map(policy => ({ project, ...policy }))))(
	"binds project $project, review $autoReview and merge $autoMerge to a single launch", async ({ project, autoReview, autoMerge, key }) => {
		const { view, state, writes, replace } = fixture();
		state.automation = policies;
		state.defaults.autoReview = project;
		state.defaults.reviewers = [{ harness: "claude-code" }];
		const { unmount } = render(view);
		await automationSettings();
		const effective = autoReview ?? project;
		expect(reviewSwitch()).toHaveAccessibleDescription("Project default · " + (project ? "On" : "Off"));
		expect(mergeSwitch()).toHaveAttribute("aria-checked", "false");
		if (autoReview !== undefined) {
			fireEvent.click(reviewSwitch());
			if (autoReview === project) fireEvent.click(reviewSwitch());
		}
		if (autoMerge) fireEvent.click(mergeSwitch());
		const summary = "Auto Review " + (effective ? "On" : "Off") + " · Auto Merge PRs " + (autoMerge ? "On" : "Off");
		expect(sheet().getByText(summary)).toBeTruthy();
		expect(!!sheet().queryByText(/Primary reviewer/)).toBe(effective);
		fireEvent.click(button("Close Settings"));
		fireEvent.click(button("Review & start"));
		const review = await screen.findByRole("dialog", { name: "Start this task?" });
		await waitFor(() => expect(review).toHaveTextContent("Auto Review" + (effective ? "On" : "Off") + "Auto Merge" + (autoMerge ? "On" : "Off")));
		expect(!!within(review).queryByText("Primary reviewer", { selector: ".execution-facts dt" })).toBe(effective);
		expect(review).toHaveTextContent("need your request or a project rule");
		expect(review).toHaveTextContent(autoMerge ? "The host can merge when required checks pass." : "Auto Merge is off.");
		expect(review).not.toHaveTextContent(/eligible|Prerequisites|Mark pending/);
		const start = button("Start task");
		act(() => { start.click(); start.click(); });
		await waitFor(() => expect(replace).toHaveBeenCalledOnce());
		expect(writes()).toHaveLength(1);
		expect(writes()[0].args.body).toMatchObject({ expectedLaunchKey: key, autoMerge });
		if (autoReview === undefined) expect(writes()[0].args.body).not.toHaveProperty("autoReview");
		else expect(writes()[0].args.body).toHaveProperty("autoReview", autoReview);
		for (const req of state.requests.filter(r => r.op === "previewWorkflow")) {
			expect(req.args.direct).toEqual({ autoReview: effective, autoMerge });
			expect(req.args).not.toHaveProperty("queue");
		}
		expect(state.requests.find(r => r.op === "ensureAgentReadiness")?.args.agentIds)
			.toEqual(effective ? ["codex", "claude-code"] : ["codex"]);
		expect(state.requests.filter(r => r.op === "getTaskAutoMerge")).toHaveLength(1);
		expect(state.requests.filter(r => r.op.startsWith("set"))).toEqual([]);
		expect(state.defaults.autoReview).toBe(project);
		unmount();
		const next = fixture();
		next.state.defaults.autoReview = project;
		next.state.automation = policies;
		render(next.view);
		await automationSettings();
		expect(reviewSwitch()).toHaveAttribute("aria-checked", String(project));
		expect(mergeSwitch()).toHaveAttribute("aria-checked", "false");
		expect(screen.queryByText("Use project default")).toBeNull();
	});

it("keeps unsupported choices through recreation, allows explicit reset and keeps legacy launch fields", async () => {
	const first = fixture();
	first.state.automation = policies;
	const { unmount } = render(first.view);
	await automationSettings();
	fireEvent.click(reviewSwitch());
	fireEvent.click(mergeSwitch());
	fireEvent.click(button("Close Settings"));
	await waitFor(() => expect(phone.get("home")?.[legacyKey("settings")]).toContain('"autoMerge":true'));
	unmount();
	const { view, state, writes, replace } = fixture(first.state.saved);
	render(view);
	fireEvent.click(await screen.findByRole("button", { name: /^Fix .*unsupported PR/ }));
	expect(reviewSwitch()).toHaveAttribute("aria-checked", "false");
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "true");
	expect(reviewSwitch()).toBeDisabled();
	fireEvent.click(button("Use project default"));
	fireEvent.click(mergeSwitch());
	expect(mergeSwitch()).toBeDisabled();
	expect(reviewSwitch()).toHaveAttribute("aria-checked", "true");
	fireEvent.click(button("Close Settings"));
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).toHaveProperty("expectedLaunchKey", state.defaults.key);
	expect(writes()[0].args.body).not.toHaveProperty("autoReview");
	expect(writes()[0].args.body).not.toHaveProperty("autoMerge");
});

it("drops publisher consent on explicit Off and never re-arms merge on a type change", async () => {
	const { view, state, writes, replace } = fixture();
	state.automation = policies;
	render(view);
	await prepare(true);
	fireEvent.click(button("Edit"));
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	fireEvent.click(reviewSwitch());
	fireEvent.click(mergeSwitch());
	fireEvent.click(sheet().getByRole("button", { name: /^Implementation/ }));
	fireEvent.change(screen.getByLabelText("Task type"), { target: { value: "planning" } });
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(sheet().queryByRole("switch")).toBeNull();
	expect(sheet().getByText(/PR automation stays off/)).toBeTruthy();
	fireEvent.click(sheet().getByRole("button", { name: /^Planning/ }));
	fireEvent.change(screen.getByLabelText("Task type"), { target: { value: "implementation" } });
	fireEvent.change(screen.getByLabelText("Workflow"), { target: { value: "lab.design@2" } });
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "false");
	fireEvent.click(button("Close Settings"));
	await prepare();
	expect(screen.queryByRole("checkbox")).toBeNull();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).toMatchObject({ autoReview: false, autoMerge: false });
	expect(writes()[0].args.body).not.toHaveProperty("workflowPublisher");
	expect(writes()[0].args.body).not.toHaveProperty("workflowPanelKey");
});

it.each(["key", "eligibility", "default"])("rechecks %s on start without replacing a saved choice", async change => {
	const { view, state, writes } = fixture();
	state.automation = policies;
	render(view);
	await automationSettings();
	fireEvent.click(reviewSwitch());
	fireEvent.click(mergeSwitch());
	fireEvent.click(button("Close Settings"));
	await prepare();
	if (change === "key") state.automation = policies.filter(p => p.autoReview !== false || !p.autoMerge);
	if (change === "eligibility") state.eligibility.autoMerge = false;
	if (change === "default") state.defaults.autoReview = false;
	fireEvent.click(button("Start task"));
	await screen.findByText(/Launch details changed/);
	expect(writes()).toEqual([]);
	fireEvent.click(button("Edit"));
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "true");
	expect(reviewSwitch()).toHaveAttribute("aria-checked", "false");
});

it("warns on a mismatched policy after recovery without replaying or patching", async () => {
	const { view, state, writes, replace } = fixture();
	state.automation = policies;
	state.timeout = true;
	state.hold = "getTaskReceipt";
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(state.release).toBeDefined());
	state.merge = true;
	act(() => state.release!());
	fireEvent.click(await screen.findByRole("button", { name: "Open task" }));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(state.requests.filter(r => r.op.startsWith("set"))).toEqual([]);
});

async function missingAutomationReceipt() {
	const first = fixture();
	first.state.automation = policies;
	first.state.timeout = first.state.noReceipt = true;
	const { unmount } = render(first.view);
	await automationSettings();
	fireEvent.click(reviewSwitch());
	fireEvent.click(mergeSwitch());
	fireEvent.click(button("Close Settings"));
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	return { ...first, unmount };
}

it("keeps the launch ID across recreation when the separate draft reset cannot be saved", async () => {
	const first = await missingAutomationReceipt();
	fireEvent.click(button("Prepare separate draft"));
	full.add("home");
	fireEvent.click(button("Set aside"));
	await screen.findByText(/The phone couldn’t store this edit/);
	first.unmount();
	full.delete("home");
	const second = fixture(first.state.saved);
	second.state.automation = policies;
	second.state.noReceipt = true;
	render(second.view);
	await screen.findByText(/No receipt yet/);
	expect(second.state.requests.find(r => r.op === "getTaskReceipt")?.args.clientRequestId)
		.toBe((first.writes()[0].args.body as { clientRequestId: string }).clientRequestId);
	fireEvent.click(button("Prepare separate draft"));
	fireEvent.click(button("Set aside"));
	await screen.findByRole("button", { name: "Review & start" });
	expect(second.state.saved).not.toContain("intentId");
	expect(JSON.parse(phone.get("home")![legacyKey("settings")])).not.toHaveProperty("autoMerge");
	expect(second.writes()).toEqual([]);
});

it("retries the identical policy after restoring the switches in reverse order across recreation", async () => {
	const first = await missingAutomationReceipt();
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	fireEvent.click(button("Use project default"));
	await waitFor(() => expect(phone.get("home")?.[legacyKey("settings")]).not.toContain("autoReview"));
	fireEvent.click(button("Close Settings"));
	first.unmount();
	const second = fixture(first.state.saved);
	second.state.automation = policies;
	second.state.noReceipt = true;
	render(second.view);
	await screen.findByText(/No receipt yet/);
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "true");
	fireEvent.click(reviewSwitch());
	fireEvent.click(button("Close Settings"));
	await waitFor(() => expect(button("Review retry")).toBeEnabled());
	fireEvent.click(button("Review retry"));
	await waitFor(() => expect(button("Retry identical request")).toBeEnabled());
	fireEvent.click(button("Retry identical request"));
	await waitFor(() => expect(second.replace).toHaveBeenCalledOnce());
	expect(second.writes().map(r => r.args)).toEqual([first.writes()[0].args]);
});

it("does not reuse a pending launch ID for a different automation choice", async () => {
	const { writes } = await missingAutomationReceipt();
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	fireEvent.click(button("Use project default"));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "true");
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review retry"));
	await screen.findByText(/This request changed/);
	expect(button("Retry identical request")).toBeDisabled();
	fireEvent.click(button("Edit"));
	fireEvent.click(button("Prepare separate draft"));
	fireEvent.click(button("Set aside"));
	await screen.findByRole("button", { name: "Review & start" });
	expect(brief().value).toBe("Compare routes");
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /^Review/ }));
	expect(mergeSwitch()).toHaveAttribute("aria-checked", "false");
	expect(writes()).toHaveLength(1);
});

it.each(["Open task", "Close Task started"])("preserves a file imported during a policy warning on %s", async dismiss => {
	const { view, state, replace, writes } = fixture();
	state.automation = policies;
	state.timeout = true;
	state.hold = "getTaskReceipt";
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(state.release).toBeDefined());

	const file = { id: "new", name: "notes.md", mimeType: "text/markdown", bytes: 12 };
	let finishPick: (() => void) | undefined;
	const removed: string[] = [];
	const port: NativePort = { onmessage: null, postMessage(raw) {
		const msg = JSON.parse(raw);
		if (msg.op === "remove") return void removed.push(msg.file);
		const result = msg.op === "pick" ? [file] : file;
		const reply = () => port.onmessage?.(new MessageEvent("message", { data: JSON.stringify({ ...msg, result }) }));
		if (msg.op === "pick") finishPick = reply;
		else reply();
	} };
	window.aoDocuments = port;
	onTestFinished(() => { delete window.aoDocuments; });
	fireEvent.click(button("Attach files"));
	expect(finishPick).toBeDefined();
	state.merge = true;
	act(() => state.release!());
	await screen.findByRole("button", { name: "Open task" });
	await act(async () => finishPick!());
	await screen.findByRole("button", { name: /Preview notes.md.*Ready/ });
	fireEvent.click(button(dismiss));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(removed).toEqual([]);
	expect(brief()).toHaveValue("Compare routes");
	expect(JSON.parse(phone.get("home")![legacyKey("files")])).toEqual([file]);
	expect(writes()).toHaveLength(1);
});

it("uses one task type opener and rechecks a draft approval choice against the new model", async () => {
	const { view, state, writes } = fixture();
	state.catalog.models.push({ id: "route", label: "Route", efforts: ["high"] });
	render(view);
	await waitFor(() => expect(taskSettings()).toHaveAccessibleName("Settings · Implementation"));
	expect(screen.queryByRole("button", { name: "Settings" })).toBeNull();
	expect(taskSettings()).toHaveAttribute("aria-haspopup", "dialog");
	expect(button("Close New task").querySelector("svg.icon-x")).toBeVisible();
	fireEvent.click(taskSettings());
	expect(button("Close Settings").querySelector("svg.icon-check")).toBeVisible();
	fireEvent.change(sheet().getByLabelText("Task type"), { target: { value: "planning" } });
	const agent = sheet().getByRole("button", { name: /Unlimited/ });
	fireEvent.click(agent);
	const policy = await sheet().findByRole("button", { name: /^Approval policy.*Project default/ });
	expect(policy).toHaveAttribute("aria-haspopup", "dialog");
	expect(policy).not.toHaveAttribute("aria-expanded");
	fireEvent.click(policy);
	fireEvent.click(screen.getByRole("radio", { name: /^Ask for approval/ }));
	expect(agent).toHaveAttribute("aria-expanded", "true");
	state.modes = ["auto"];
	fireEvent.change(sheet().getByLabelText("Model"), { target: { value: "route" } });
	await waitFor(() => expect(policy).toHaveAccessibleName(/Ask for approval · Unconfirmed/));
	fireEvent.click(policy);
	expect(screen.getByText("route")).toBeVisible();
	expect(screen.queryByRole("radio", { checked: true })).toBeNull();
	fireEvent.click(button("Close Approval policy"));
	expect(policy).toHaveAccessibleName(/Unconfirmed/);
	fireEvent.click(button("Close Settings"));
	expect(taskSettings()).toHaveAccessibleName("Settings · Planning");
	expect(writes()).toEqual([]);
});

async function editApproval() {
	fireEvent.click(taskSettings());
	fireEvent.click(sheet().getByRole("button", { name: /Unlimited/ }));
	fireEvent.click(await sheet().findByRole("button", { name: /^Approval policy/ }));
}

it("preserves a reviewed choice if the host withdraws it and requires another review", async () => {
	const { view, state, writes, replace } = fixture();
	state.automation = policies;
	Object.assign(state.defaults, { memories: available });
	render(view);
	await prepare(true);
	fireEvent.click(button("Edit"));
	await editApproval();
	fireEvent.click(screen.getByRole("radio", { name: /^Ask for approval/ }));
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review & start"));
	expect(await screen.findByRole("checkbox")).not.toBeChecked();
	fireEvent.click(screen.getByRole("checkbox"));
	state.modes = ["default", "auto"];
	fireEvent.click(button("Start task"));
	fireEvent.click(await screen.findByRole("button", { name: /^Fix Approval policy.*Ask for approval/ }));
	expect(brief().value).toBe("Compare routes");
	expect(writes()).toHaveLength(0);
	fireEvent.click(await sheet().findByRole("button", { name: /^Approval policy.*Unconfirmed/ }));
	expect(screen.queryByRole("radio", { checked: true })).toBeNull();
	fireEvent.click(screen.getByRole("radio", { name: /^Project default/ }));
	fireEvent.click(button("Close Settings"));
	fireEvent.click(button("Review & start"));
	fireEvent.click(await screen.findByRole("checkbox"));
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()).toHaveLength(1);
	expect(writes()[0].args.body).toMatchObject({ accountId: "a", workflowRef: "lab.design@2", workflowPublisher: state.publisher,
		expectedApprovalMode: "auto", useMemories: true, expectedMemoryKey: available.key, autoMerge: false });
	expect(writes()[0].args.body).not.toHaveProperty("approvalMode");
});

it("keeps an explicit grant scoped to a single restored draft and reconciles a lost response", async () => {
	const first = fixture();
	const editor = render(first.view);
	await prepare();
	fireEvent.click(button("Edit"));
	await editApproval();
	fireEvent.click(screen.getByRole("radio", { name: /^Full access/ }));
	fireEvent.click(button("Close Settings"));
	await waitFor(() => expect(phone.get("home")?.[legacyKey("settings")]).toContain('"mode":"default"'));
	editor.unmount();
	const next = fixture();
	next.state.timeout = true;
	render(next.view);
	await waitFor(() => expect(button("Review & start")).toBeEnabled());
	fireEvent.click(button("Review & start"));
	await screen.findByText("Full access");
	const start = button("Start task");
	act(() => { start.click(); start.click(); });
	await waitFor(() => expect(next.replace).toHaveBeenCalledOnce());
	expect(next.writes()).toHaveLength(1);
	expect(next.writes()[0].args.body).toMatchObject({ approvalMode: "default", expectedApprovalMode: "default", useMemories: false });
	expect(phone.get("home")?.[legacyKey("settings")]).toBeUndefined();
});

it("keeps an older host's ordinary inherited launch unmodified", async () => {
	const { view, state, writes, replace } = fixture();
	state.modeStatus = 501;
	render(view);
	await prepare();
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(replace).toHaveBeenCalledOnce());
	expect(writes()[0].args.body).not.toHaveProperty("approvalMode");
	expect(writes()[0].args.body).not.toHaveProperty("expectedApprovalMode");
});

it("replays a pre-policy version 2 attempt byte-for-byte through two empty-receipt retries", async () => {
	const first = fixture();
	first.state.modeStatus = 501;
	first.state.timeout = first.state.noReceipt = true;
	const original = render(first.view);
	await prepare();
	fireEvent.click(button("Start task"));
	await screen.findByText(/No receipt yet/);
	const request = first.writes()[0].args;
	expect(request.body).not.toHaveProperty("expectedApprovalMode");
	original.unmount();
	const workspace = JSON.parse(first.state.saved!);
	const intent = workspace.entries.find(([key]: [string]) => key.includes("intentId"))[1];
	expect(intent.version).toBe(2);
	delete intent.policy;
	let saved = JSON.stringify(workspace);
	for (let retry = 0; retry < 2; retry++) {
		const next = fixture(saved);
		next.state.timeout = next.state.noReceipt = true;
		const editor = render(next.view);
		await screen.findByText(/No receipt yet/);
		await waitFor(() => expect(button("Review retry")).toBeEnabled());
		fireEvent.click(button("Review retry"));
		await waitFor(() => expect(button("Retry identical request")).toBeEnabled());
		fireEvent.click(button("Retry identical request"));
		await waitFor(() => expect(next.writes().map(r => r.args)).toEqual([request]));
		await screen.findByText(/No receipt yet/);
		await waitFor(() => expect(button("Review retry")).toBeEnabled());
		editor.unmount();
		saved = next.state.saved!;
	}
	expect(JSON.parse(saved).entries.find(([key]: [string]) => key.includes("intentId"))[1]).toEqual(intent);
});

it("describes approval and memory settings on native reviewers", async () => {
	const { view, state } = fixture();
	Object.assign(state.defaults, { reviewers: [
		{ harness: "codex", agentConfig: { permissions: "auto", useMemories: true } },
		{ harness: "codex", agentConfig: {} }, { harness: "claude-code" },
	] });
	render(view);
	await prepare();
	const summary = within(document.querySelector<HTMLElement>(".execution-facts")!);
	expect(summary.getByText("Auto · Memories requested")).toBeVisible();
	expect(summary.getByText("Read-only (default)")).toBeVisible();
	expect(summary.getByText("Read-only · Fixed by Claude Code")).toBeVisible();
});

it("reviews each ordered workflow slot with worker access and submits only the confirmed launch", async () => {
	const { view, state, writes } = fixture();
	const reviewers = [
		{ harness: "codex", agentConfig: { model: "old", effort: "low", permissions: "auto", useMemories: true } },
		{ harness: "codex", agentConfig: { model: "support", effort: "xhigh" } },
		{ harness: "claude-code", agentConfig: { model: "third", effort: "medium" } },
		{ harness: "codex", agentConfig: {} },
		{ harness: "codex" },
	];
	state.defaults.reviewers = reviewers;
	Object.assign(state.panel, { reviewers, rows: [
		{ action: "Keep", current: { harness: "codex", model: "resolved", effort: "high", account: "review-login" } },
		{ action: "Keep", current: { harness: "codex", model: "second" } },
		{ action: "Keep", current: { harness: "codex", model: "wrong-harness", effort: "low" } },
	] });
	render(view);
	await openReview(true);
	await screen.findByRole("checkbox");
	const dialog = screen.getByRole("dialog", { name: "Start this task?" });
	const summary = within(dialog.querySelector<HTMLElement>(".execution-facts")!);
	for (const [index, model] of [
		"Codex · resolved · High", "Codex · second · Extra high", "Claude Code · third · Medium",
		"Codex · Provider default · Default effort", "Codex · Model unavailable · Effort unavailable",
	].entries()) {
		const row = summary.getByText(index ? "Supporting reviewer " + index : "Primary reviewer").parentElement!;
		expect(within(row).getByText(model)).toBeVisible();
	}
	expect(summary.getByText(/project worker permissions/)).toBeVisible();
	expect(dialog).not.toHaveTextContent(/wrong-harness|old · Low|Read-only|Memories requested/);
	expect(button("Start task")).toBeDisabled();
	fireEvent.click(button("Execution details"));
	expect(screen.getByText(/review-login/)).toBeVisible();
	fireEvent.click(button("Execution details"));
	expect(writes()).toEqual([]);
	fireEvent.click(screen.getByRole("checkbox"));
	fireEvent.click(button("Start task"));
	await waitFor(() => expect(writes()).toHaveLength(1));
	expect(writes()[0].args.body).toEqual({
		clientRequestId: expect.any(String), prompt: "Compare routes", taskType: "implementation", harness: "codex",
		expectedApprovalMode: "auto", expectedLaunchKey: state.defaults.key, useMemories: false, accountId: "a",
		workflowRef: "lab.design@2", workflowReaderKey: state.readerKey, workflowPanelKey: "panel", workflowPublisher: state.publisher,
	});
});

it("preserves the exact reviewer blocker in the details without enabling a start", async () => {
	const { view, state, writes } = fixture();
	const blocker = "Review account cannot use the selected model.";
	Object.assign(state.panel, { rows: [{ action: "Change", blocker }] });
	render(view);
	await openReview(true);
	await screen.findByText(/Only a matching panel/);
	expect(button("Start task")).toBeDisabled();
	fireEvent.click(button("Execution details"));
	expect(screen.getByText(blocker)).toBeVisible();
	expect(writes()).toEqual([]);
});
