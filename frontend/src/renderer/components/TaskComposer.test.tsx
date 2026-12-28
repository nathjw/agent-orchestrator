import { TaskWorkflowFields } from "./TaskWorkflowFields";
import { launchClient } from "./workflow-picker.test-support";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fixtureTemplates } from "../lib/workflow-fixtures.test-support";
import { pickWorkflow } from "./workflow-picker.test-support";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
	realPermissionDiscovery: false,
	delete: vi.fn(),
	get: vi.fn(),
	post: vi.fn(),
	remoteGet: vi.fn(),
	remotePost: vi.fn(),
	remoteDelete: vi.fn(),
	connectedHostIds: ["box-a"],
	connectionRevision: 1,
	ensureReadiness: vi.fn(),
	ensureTargetedReadiness: vi.fn(),
	agentValues: [] as string[],
	agentCatalog: undefined as { agents: ReturnType<typeof import("../test/agent-readiness-fixtures").agentReadiness>[] } | undefined,
}));

vi.mock("../hooks/useChatPermissionModes", async (importOriginal) => {
	const actual = await importOriginal<typeof import("../hooks/useChatPermissionModes")>();
	return {
		...actual,
		useChatPermissionModesQuery: (host: string | undefined, harness: string | undefined) => h.realPermissionDiscovery
			? actual.useChatPermissionModesQuery(host, harness)
			: { data: harness ? new Map([[harness, harness === "deepseek-harness" ? ["default"] : ["default", "accept-edits", "auto", "bypass-permissions"]]]) : undefined, isPending: false },
	};
});

vi.mock("../hooks/useAgentReadinessQuery", async (importOriginal) => {
	const actual = await importOriginal<typeof import("../hooks/useAgentReadinessQuery")>();
	return {
		...actual,
		ensureAgentReadiness: h.ensureTargetedReadiness,
		useAgentReadinessQuery: () => ({ data: h.agentCatalog, isFetching: false, isSuccess: h.agentCatalog !== undefined }),
		useEnsureAgentReadiness: h.ensureReadiness,
	};
});

vi.mock("./CreateProjectAgentSheet", () => ({
	RequiredAgentField: ({
		value,
		onChange,
		triggerClassName,
		disabled,
	}: {
		value: string;
		onChange: (value: string) => void;
		triggerClassName?: string;
		disabled?: boolean;
	}) => {
		h.agentValues.push(value);
		return (
			<button
				type="button"
				aria-label="Agent"
				className={triggerClassName}
				data-testid="agent-field"
				data-value={value}
				disabled={disabled}
				onClick={() => onChange(value === "codex" ? "claude-code" : "codex")}
			/>
		);
	},
}));

vi.mock("../lib/api-client", () => ({
	apiClient: {
		DELETE: h.delete,
		GET: h.get,
		POST: h.post,
	},
	apiErrorCode: (error: { code?: string }) => error?.code,
	apiErrorMessage: (error: { message?: string }, fallback = "err") => error?.message ?? fallback,
}));

vi.mock("../lib/host-clients", () => ({
	clientForSessionHost: (host?: string) => ({ ...launchClient(host ? h.remoteGet : h.get, host ? h.remotePost : h.post) }),
	clientForHost: (host: string) => host === "settings-fixture" ? { GET: h.get } : { GET: h.remoteGet, POST: h.remotePost, DELETE: h.remoteDelete },
	connectedHosts: () => h.connectedHostIds,
	connectionRevisionForHost: () => h.connectionRevision,
	subscribeConnectedHosts: () => () => undefined,
}));

// These component tests supply a daemon settings fixture even when isolating
// launch logic without a routed host. The real unscoped boundary is tested separately.
vi.mock("../hooks/useSettings", async (original) => {
	const actual = await original<typeof import("../hooks/useSettings")>();
	return { ...actual, useSettings: (host?: string, enabled?: boolean) => actual.useSettings(host ?? "settings-fixture", enabled) };
});

vi.mock("../hooks/useWorkspaceQuery", () => ({
}));

import { TaskComposer, useTaskLaunch, type LaunchReplay } from "./TaskComposer";
import { TaskGroupPicker } from "./TaskGroups";
import { NewChatTray } from "./NewChatTray";
import { agentReadiness } from "../test/agent-readiness-fixtures";
import { AGENT_OPTIONS, agentLabel } from "../lib/agent-options";
import { agentReadinessQueryKey } from "../hooks/useAgentReadinessQuery";
import { cacheAgentModels, clearCachedAgentModels } from "../lib/agent-model-cache";
import { useUiStore } from "../stores/ui-store";

function Wrap({ children, queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } }) }: {
	children: ReactNode;
	queryClient?: QueryClient;
}) {
	return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

const task = () => screen.getByRole("textbox", { name: "Task" });
const startTask = () => screen.getByRole("button", { name: "Start task" });
const localModelReads = () => h.get.mock.calls.filter(([path]) => String(path).includes("/models"));

/** The bodies of the local tasks delegated so far. */
const delegated = () => h.post.mock.calls
	.filter(([path]) => path === "/api/v1/orchestrators/delegate")
	.map(([, init]) => (init as { body: Record<string, unknown> }).body);

async function waitForTaskReady() {
	await waitFor(() => expect(startTask()).toBeEnabled());
}

beforeEach(() => {
	h.realPermissionDiscovery = false;
	h.connectionRevision = 1;
	useUiStore.setState({ developerMode: true, remoteHosts: true });
	h.agentCatalog = { agents: AGENT_OPTIONS.map((id) => agentReadiness(id, agentLabel(id))) };
	// An older control plane, unless a test says otherwise.
	h.get.mockImplementation(async (path: string) => {
		if (path.includes("/models")) {
			return {
				data: {
					agent: "codex",
					selectionMode: "text",
					models: [],
					allowCustom: true,
					refreshRecommended: false,
				},
			};
		}
		return { data: { status: "ok", project: { config: {} } } };
	});
});

afterEach(() => {
	cleanup();
	useUiStore.setState({ developerMode: false, remoteHosts: false });
	h.delete.mockReset();
	h.get.mockReset();
	h.post.mockReset();
	h.remoteGet.mockReset();
	h.remotePost.mockReset();
	h.remotePost.mockResolvedValue({ data: {} });
	h.remoteDelete.mockReset();
	h.ensureReadiness.mockReset();
	h.ensureTargetedReadiness.mockReset();
	h.agentCatalog = undefined;
	vi.unstubAllGlobals();
	h.agentValues.length = 0;
	window.localStorage.removeItem("ao.taskComposer.preferences.v1");
	clearCachedAgentModels("codex");
});

describe("TaskComposer", () => {
 it.each([
  ["project-a", true], ["__standalone__", true],
  ["project-a", false], ["__standalone__", false],
 ])("defaults memories on and preserves choice for %s (%s)", async (projectId, useMemories) => {
  h.agentCatalog = {agents:[agentReadiness("codex","Codex")]};
  h.remoteGet.mockImplementation(async (path:string)=>{
   if(path.includes("/models"))return {data:{agent:"codex",selectionMode:"text",models:[],allowCustom:true}};
   if(path==="/api/v1/settings")return {data:{defaultSessionMode:"chat",chatHarnesses:["codex"],memoryDirectory:"/host/memories"}};
   return {data:{status:"ok",project:{id:projectId,config:{worker:{agent:"codex"},memoryDirectory:"/project/memories"}}}};
  });
  h.remotePost.mockImplementation(async(path:string)=>path==="/api/v1/sessions"?{data:{session:{id:"memory-task"}}}:path==="/api/v1/orchestrators/delegate"?{data:{workerId:"memory-task"}}:{data:{}});
  const created=vi.fn();render(<Wrap><TaskComposer hostId="box-a" projectId={projectId} onCreated={created}/></Wrap>);
  const memories=screen.getByRole("checkbox",{name:"Use memories"});
  await waitFor(()=>expect(memories).toBeEnabled());expect(memories).toBeChecked();
  if (!useMemories) fireEvent.click(memories);
  fireEvent.change(task(),{target:{value:"Use relevant memories"}});
  await waitFor(()=>expect(startTask()).toBeEnabled());fireEvent.click(startTask());
  await waitFor(()=>expect(created).toHaveBeenCalledWith("memory-task"));
  expect(h.remotePost).toHaveBeenCalledWith(projectId==="__standalone__"?"/api/v1/sessions":"/api/v1/orchestrators/delegate",expect.objectContaining({body:expect.objectContaining({useMemories})}));
 });

 it("waits for memory settings, preserves opt-out, and resets it for a new target", async () => {
  let loadSettings!: (value: unknown) => void;
  h.remoteGet.mockImplementation(async (path: string) => {
   if (path === "/api/v1/settings") return new Promise(resolve => { loadSettings = resolve; });
   if (path.includes("/models")) return {data:{models:[],allowCustom:true,selectionMode:"text"}};
   return {data:{status:"ok",project:{id:"project-a",config:{worker:{agent:"codex"}}}}};
  });
  let launch!: ReturnType<typeof useTaskLaunch>;
  function Launcher({projectId, parent}: {projectId: string; parent?: string}) {
   launch = useTaskLaunch({hostId:"box-a",projectId,taskParentId:parent}); return null;
  }
  const cache = new QueryClient({defaultOptions:{queries:{retry:false}}});
  const view = render(<Wrap queryClient={cache}><Launcher projectId="project-a"/></Wrap>);
  await waitFor(() => expect(loadSettings).toEqual(expect.any(Function)));
  expect(launch.memories?.value).toBe(false);
  await act(async () => {loadSettings({data:{memoryDirectory:"/host/memories"}});});
  await waitFor(() => expect(launch.memories?.value).toBe(true));
  expect(launch.isDirty).toBe(false);
  act(() => launch.memories!.onChange(false));
  expect(launch.launchSnapshot().useMemories).toBe(false);
  expect(launch.isDirty).toBe(true);
  act(() => launch.switchAgent("claude-code"));
  expect(launch.launchSnapshot().useMemories).toBe(false);
  act(() => launch.switchAgent("codex"));
  expect(launch.memories?.value).toBe(false);
  view.rerender(<Wrap queryClient={cache}><Launcher projectId="project-b"/></Wrap>);
  await waitFor(() => expect(launch.memories?.value).toBe(true));
  act(() => launch.switchAgent("claude-code"));
  expect(launch.launchSnapshot().useMemories).toBe(false);
  act(() => launch.switchAgent("codex"));
  expect(launch.memories?.value).toBe(true);
  view.rerender(<Wrap queryClient={cache}><Launcher projectId="project-b" parent="parent"/></Wrap>);
  expect(launch.memories?.value).toBe(true);
  expect(launch.launchSnapshot().useMemories).toBe(true);
 });

	it("requires a named branch and a second Start before retrying a checked out branch", async () => {
		let delegates = 0;
		h.post.mockImplementation(async (path: string) => {
			if (path !== "/api/v1/orchestrators/delegate") return { data: {} };
			delegates += 1;
			return delegates === 1
				? { error: { code: "BRANCH_CHECKED_OUT_ELSEWHERE", message: "Branch is in use" } }
				: { data: { workerId: "new-task" } };
		});
		const onCreated = vi.fn();
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={onCreated} /></Wrap>);
		await waitForTaskReady();
		fireEvent.change(task(), { target: { value: "Fix branch conflict" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		const choose = await screen.findByRole("button", { name: "Choose new branch" });
		expect(choose).toBeDisabled();
		fireEvent.change(screen.getByRole("textbox", { name: "New branch name" }), { target: { value: "ao/new-task" } });
		fireEvent.click(choose);
		expect(await screen.findByRole("status")).toHaveTextContent("Branch ao/new-task selected for your next task.");
		expect(delegates).toBe(1);
		fireEvent.click(startTask());
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("new-task"));
		const requests = h.post.mock.calls.filter(([path]) => path === "/api/v1/orchestrators/delegate");
		expect(requests[1][1].body.branch).toBe("ao/new-task");
		expect(requests[1][1].body.clientRequestId).not.toBe(requests[0][1].body.clientRequestId);
	});

	it("chooses a ready installed agent when the project has no agent", async () => {
		h.agentCatalog = { agents: [
			agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" }),
			agentReadiness("codex", "Codex"),
		] };
		h.post.mockResolvedValue({ data: { workerId: "ready-worker" } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "codex"));
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.objectContaining({
			body: expect.objectContaining({ agent: "codex" }),
		})));
	});

	it("explains why a project without a ready agent cannot start", async () => {
		h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" })] };
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		expect(await screen.findByText("No agent is ready. Set one up in Settings.")).toBeInTheDocument();
		expect(startTask()).toBeDisabled();
		expect(h.post).not.toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.anything());
	});

	it("offers the agent default after a stale saved model is rejected without retrying the spawn", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [{ id: "available", label: "Available", isDefault: true }], allowCustom: true } }
			: { data: { status: "ok", project: { agent: "codex", config: { worker: { agentConfig: { model: "retired" } } } } } });
		h.post.mockResolvedValueOnce({ error: { code: "UNSUPPORTED_MODEL", message: "unsupported" } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("retired"));
		fireEvent.click(startTask());
		expect(await screen.findByText("The saved model is unavailable. The agent default is selected. Review it and start again.")).toBeInTheDocument();
		expect(h.post).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("Available");
	});
	it("offers the agent default after a stale saved effort is rejected without another spawn", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"], defaultEffort: "low" }], allowCustom: true } }
			: { data: { status: "ok", project: { config: { worker: { agent: "codex", agentConfig: { model: "gpt-test", effort: "retired" } } } } } });
		h.post.mockResolvedValueOnce({ error: { code: "UNSUPPORTED_EFFORT", message: "unsupported" } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await screen.findByRole("button", { name: "Effort" });
		await waitForTaskReady();
		fireEvent.click(startTask());
		expect(await screen.findByText("The saved effort is unavailable. The agent default is selected. Review it and start again.")).toBeInTheDocument();
		expect(h.post).toHaveBeenCalledTimes(1);
		expect(screen.getByRole("button", { name: "Effort" })).toHaveTextContent("Low");
	});
	it("keeps an explicit effort choice when the daemon rejects it", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"], defaultEffort: "low" }], allowCustom: true } }
			: { data: { status: "ok", project: { agent: "codex", config: {} } } });
		h.post.mockResolvedValueOnce({ error: { code: "UNSUPPORTED_EFFORT", message: "unsupported" } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await userEvent.click(await screen.findByRole("button", { name: "Effort" }));
		await userEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
		fireEvent.click(startTask());
		expect(await screen.findByText("The selected effort is unavailable. Choose another level before starting.")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Effort" })).toHaveTextContent("High");
		expect(h.post).toHaveBeenCalledTimes(1);
	});
	it("explains how to resolve a missing base branch", async () => {
		h.post.mockImplementation(async (path: string) => path === "/api/v1/orchestrators/delegate"
			? { error: { code: "DEFAULT_BRANCH_UNRESOLVED", message: "unresolved" } }
			: { data: {} });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitForTaskReady();
		fireEvent.click(startTask());
		expect(await screen.findByText("Choose a base branch in project settings, then start again.")).toBeInTheDocument();
	});
	it("does not launch a remote project task without a ready agent", async () => {
		h.agentCatalog = { agents: [] };
		h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
			? { data: { defaultSessionMode: "chat", chatHarnesses: [] } }
			: { data: { status: "ok", project: { id: "project-a", config: {} } } });
		h.remotePost.mockImplementation(async (path: string) => path === "/api/v1/agents/readiness/ensure"
			? { data: { agents: [] } }
			: { data: {} });
		render(<Wrap><TaskComposer hostId="box-a" projectId="project-a" onCreated={vi.fn()} /></Wrap>);
		await screen.findByText("No agent is ready on this host. Configure one there first.");
		expect(startTask()).toBeDisabled();
		expect(h.remotePost.mock.calls.some(([path]) => path === "/api/v1/orchestrators/delegate")).toBe(false);
	});

	it("does not start a remote task with the project's uninstalled default agent", async () => {
		h.agentCatalog = { agents: [
			agentReadiness("claude-code", "Claude Code", { installation: "not_installed" }),
			agentReadiness("opencode-v2", "OpenCode", { authentication: "unknown" }),
		] };
		h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
			? { data: { defaultSessionMode: "chat", chatHarnesses: ["opencode-v2"] } }
			: { data: { status: "ok", project: { id: "project-a", config: { worker: { agent: "claude-code" } } } } });
		h.remotePost.mockImplementation(async (path: string) => path === "/api/v1/agents/readiness/ensure"
			? { data: { agents: [
				agentReadiness("claude-code", "Claude Code", { installation: "not_installed" }),
				agentReadiness("opencode-v2", "OpenCode", { authentication: "unknown" }),
			] } }
			: { data: {} });
		render(<Wrap><TaskComposer hostId="box-a" projectId="project-a" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "claude-code"));
		await waitFor(() => expect(screen.getByTestId("agent-field")).toBeEnabled());
		expect(startTask()).toBeDisabled();
		expect(screen.queryByText("No agent is ready on this host. Configure one there first.")).not.toBeInTheDocument();
	});

	it("creates a remote project task through its host, not the local daemon", async () => {
		h.agentCatalog = { agents: [agentReadiness("opencode-v2", "OpenCode", { authentication: "unknown" })] };
		const onCreated = vi.fn();
		h.remoteGet.mockImplementation(async (path: string) => {
			if (path.includes("/models")) return { data: { agent: "opencode-v2", selectionMode: "text", models: [], allowCustom: true } };
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["opencode-v2"] } };
			return { data: { status: "ok", project: { id: "project-a", config: { worker: { agent: "opencode-v2" } } } } };
		});
		h.remotePost.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness/ensure") return { data: { agents: [agentReadiness("opencode-v2", "OpenCode", { authentication: "unknown" })] } };
			if (path === "/api/v1/projects/{id}/tasks/prepare") return { data: { taskPreparation: "" } };
			if (path === "/api/v1/orchestrators/delegate") return { data: { workerId: "remote-task" } };
			return { data: {} };
		});
		render(<Wrap><TaskComposer hostId="box-a" projectId="project-a" onCreated={onCreated} /></Wrap>);
		await waitFor(() => expect(startTask()).toBeEnabled());
		expect(screen.queryByText("No agent is ready on this host. Configure one there first.")).not.toBeInTheDocument();
		fireEvent.change(task(), { target: { value: "Fix the issue" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("remote-task"));
		expect(h.remotePost).toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.objectContaining({
			body: expect.objectContaining({ projectId: "project-a", brief: "Fix the issue" }),
		}));
		expect(h.post.mock.calls.some(([path]) => path === "/api/v1/orchestrators/delegate")).toBe(false);
	});

	it("reuses a task request id after an uncertain response and changes it with the draft", async () => {
		h.agentCatalog = { agents: [agentReadiness("opencode-v2", "OpenCode")] };
		h.remoteGet.mockImplementation(async (path: string) => {
			if (path.includes("/models")) return { data: { agent: "opencode-v2", selectionMode: "text", models: [], allowCustom: true } };
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["opencode-v2"] } };
			return {
				data: {
					status: "ok",
					project: { id: "project-a", config: { worker: { agent: "opencode-v2" } } },
				},
			};
		});
		h.remotePost.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness/ensure") return { data: { agents: [agentReadiness("opencode-v2", "OpenCode")] } };
			if (path === "/api/v1/projects/{id}/tasks/prepare") return { data: { taskPreparation: "" } };
			if (path === "/api/v1/orchestrators/delegate") return { error: { code: "SPAWN_TIMEOUT", message: "response lost" } };
			return { data: {} };
		});
		render(<Wrap><TaskComposer hostId="box-a" projectId="project-a" onCreated={vi.fn()} /></Wrap>);
		await waitForTaskReady();
		fireEvent.change(task(), { target: { value: "Fix it" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await screen.findByText("response lost");
		fireEvent.click(startTask());
		await waitFor(() => expect(h.remotePost.mock.calls.filter(([path]) => path === "/api/v1/orchestrators/delegate")).toHaveLength(2));
		const requests = h.remotePost.mock.calls.filter(([path]) => path === "/api/v1/orchestrators/delegate");
		const firstID = requests[0][1].body.clientRequestId;
		expect(firstID).toBeTruthy();
		expect(requests[1][1].body.clientRequestId).toBe(firstID);
		await screen.findByText("response lost");
		fireEvent.change(task(), { target: { value: "Fix something else" } });
		fireEvent.click(startTask());
		await waitFor(() => expect(h.remotePost.mock.calls.filter(([path]) => path === "/api/v1/orchestrators/delegate")).toHaveLength(3));
		const changed = h.remotePost.mock.calls.filter(([path]) => path === "/api/v1/orchestrators/delegate")[2][1].body.clientRequestId;
		expect(changed).not.toBe(firstID);
	});

	it("uses fixed harness priority for standalone tasks regardless of usage", async () => {
		h.agentCatalog = {
			agents: [
				agentReadiness("claude-code", "Claude Code"),
				agentReadiness("codex", "Codex", { usageCount: 3, lastUsedAt: "2026-09-20T12:00:00Z" }),
				agentReadiness("opencode-v2", "OpenCode", { authentication: "unauthorized" }),
			],
		};

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "claude-code"));
		await waitFor(() => expect(screen.queryByRole("status", { name: "Loading models…" })).not.toBeInTheDocument());
	});

	it("preserves an explicitly selected standalone agent when readiness rankings refresh", async () => {
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		h.agentCatalog = {
			agents: [
				agentReadiness("codex", "Codex", { usageCount: 3, lastUsedAt: "2026-09-20T12:00:00Z" }),
				agentReadiness("claude-code", "Claude Code"),
			],
		};

		const { rerender } = render(
			<Wrap queryClient={queryClient}>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "claude-code"));
		fireEvent.click(screen.getByLabelText("Agent"));
		expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex");

		h.agentCatalog = {
			agents: [
				agentReadiness("claude-code", "Claude Code"),
				agentReadiness("codex", "Codex", { usageCount: 10, lastUsedAt: "2026-09-21T12:00:00Z" }),
			],
		};
		rerender(
			<Wrap queryClient={queryClient}>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() =>
			expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"),
		);
	});

	it("restores a standalone agent's draft model after switching away and back", async () => {
		h.agentCatalog = {
			agents: [
				agentReadiness("codex", "Codex", { usageCount: 3, lastUsedAt: "2026-09-20T12:00:00Z" }),
				agentReadiness("claude-code", "Claude Code"),
			],
		};
		h.get.mockImplementation(async (path: string, request?: { params?: { path?: { agent?: string } } }) => {
			if (path.includes("/models")) {
				return request?.params?.path?.agent === "claude-code"
					? {
							data: {
								agent: "claude-code",
								selectionMode: "text",
								models: [{ id: "fable-5.1", label: "Fable 5.1", isDefault: true }],
								allowCustom: true,
							},
						}
					: {
							data: {
								agent: "codex",
								selectionMode: "text",
								models: [
									{ id: "gpt-6-astra", label: "GPT-6-Astra", isDefault: true },
									{ id: "gpt-5.5", label: "GPT-5.5" },
								],
								allowCustom: true,
							},
						};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);

		fireEvent.click(await screen.findByLabelText("Agent"));
		const model = await screen.findByRole("button", { name: "Model" });
		await waitFor(() => expect(model).toHaveTextContent("GPT-6-Astra"));
		await userEvent.click(model);
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT-5.5" }));
		expect(model).toHaveTextContent("GPT-5.5");

		fireEvent.click(screen.getByLabelText("Agent"));
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("Fable 5.1"));
		fireEvent.click(screen.getByLabelText("Agent"));

		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT-5.5"));
	});

	it("starts a new standalone composer from defaults after an explicit launch override", async () => {
		h.agentCatalog = {
			agents: [
				agentReadiness("codex", "Codex", { usageCount: 3, lastUsedAt: "2026-09-20T12:00:00Z" }),
				agentReadiness("claude-code", "Claude Code"),
			],
		};
		h.get.mockImplementation(async (path: string, request?: { params?: { path?: { agent?: string } } }) => {
			if (path.includes("/models")) {
				return request?.params?.path?.agent === "claude-code"
					? {
							data: {
								agent: "claude-code",
								selectionMode: "text",
								models: [{ id: "fable-5.1", label: "Fable 5.1", isDefault: true }],
								allowCustom: true,
							},
						}
					: {
							data: {
								agent: "codex",
								selectionMode: "text",
								models: [
									{ id: "gpt-6-astra", label: "GPT-6-Astra", isDefault: true },
									{ id: "gpt-5.5", label: "GPT-5.5" },
								],
								allowCustom: true,
							},
						};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-remembered" } } });

		const first = render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);
		fireEvent.click(await screen.findByLabelText("Agent"));
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT-6-Astra");
		fireEvent.change(task(), { target: { value: "Remember this setup" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body.harness).toBe("codex");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
		first.unmount();

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "claude-code"));
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("Fable 5.1");
	});

	it("returns to configured project defaults in every new composer", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [
							{ id: "gpt-6-astra", label: "GPT-6-Astra", isDefault: true },
							{ id: "gpt-5.5", label: "GPT-5.5" },
						],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: { worker: { agent: "codex", agentConfig: { model: "gpt-6-astra" } } } } } };
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "project-remembered" } });

		const first = render(<Wrap><TaskComposer projectId="project-a" onCreated={vi.fn()} /></Wrap>);
		const model = await screen.findByRole("button", { name: "Model" });
		await userEvent.click(model);
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT-5.5" }));
		fireEvent.change(task(), { target: { value: "Remember this project setup" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body.model).toBe("gpt-5.5");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
		first.unmount();

		const reopened = render(<Wrap><TaskComposer projectId="project-a" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT-6-Astra"));
		reopened.unmount();

		render(<Wrap><TaskComposer projectId="project-b" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT-6-Astra"));
	});

	it("does not persist a standalone preference when task creation fails", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [
							{ id: "gpt-6-astra", label: "GPT-6-Astra", isDefault: true },
							{ id: "gpt-5.5", label: "GPT-5.5" },
						],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ error: { code: "SPAWN_FAILED", message: "Could not start task" } });

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);
		const model = await screen.findByRole("button", { name: "Model" });
		await userEvent.click(model);
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT-5.5" }));
		fireEvent.change(task(), { target: { value: "This spawn will fail" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		expect(await screen.findByText("Could not start task")).toBeInTheDocument();
		expect(window.localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it("falls back when remembered standalone harness and model choices are no longer valid", async () => {
		window.localStorage.setItem("ao.taskComposer.preferences.v1", JSON.stringify({
			__standalone__: {
				lastAgent: "removed-agent",
				agents: {
					codex: { model: "retired-model", mode: "" },
					"removed-agent": { model: "removed-model", mode: "" },
				},
			},
		}));
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [{ id: "gpt-6-astra", label: "GPT-6-Astra", isDefault: true }],
						allowCustom: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT-6-Astra");
	});

	it("keeps a standalone task unselected when no agent is ready", () => {
		h.agentCatalog = {
			agents: [
				agentReadiness("claude-code", "Claude Code", { installation: "not_installed" }),
				agentReadiness("codex", "Codex", { authentication: "unauthorized" }),
			],
		};

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "");
		expect(screen.getByLabelText("Model")).toHaveTextContent("Select agent");
		expect(screen.getByLabelText("Model")).toHaveAttribute("aria-disabled", "true");
	});

	it("does not show another view's failed lookup of the standalone sentinel as a Scratchpad error", async () => {
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		// A Scratchpad chat elsewhere asked the daemon for the sentinel as a project.
		await queryClient.prefetchQuery({
			queryKey: ["project", "__standalone__"],
			queryFn: async () => { throw new Error("Project id failed storage-path validation"); },
		});
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };

		render(
			<Wrap queryClient={queryClient}>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		expect(screen.queryByText("Project id failed storage-path validation")).not.toBeInTheDocument();
		await waitForTaskReady();
		expect(screen.getByText("Start task")).toBeEnabled();
	});

	it("starts a standalone worker without loading or sending a project", async () => {
		const onCreated = vi.fn();
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={onCreated} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		fireEvent.change(task(), { target: { value: "Research release options" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("standalone-1"));
		expect(h.post).toHaveBeenCalledWith(
			"/api/v1/sessions",
			expect.objectContaining({
				body: expect.objectContaining({
					kind: "worker",
					harness: "codex",
					prompt: "Research release options",
				}),
			}),
		);
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("projectId");
		expect(h.get.mock.calls.some(([path]) => path === "/api/v1/projects/{id}")).toBe(false);
	});

	it.each([false,true])("persists explicit Auto Merge choice %s when creating a task", async (autoMerge) => {
		const onCreated = vi.fn();
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={onCreated} />
			</Wrap>,
		);

		expect(screen.getByRole("checkbox",{name:"Auto Merge PRs"})).not.toBeChecked();
  if(autoMerge) await userEvent.setup().click(screen.getByRole("checkbox",{name:"Auto Merge PRs"}));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		fireEvent.change(task(), { target: { value: "Research release options" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("standalone-1"));
		expect(h.post).toHaveBeenCalledWith(
			"/api/v1/sessions",
			expect.objectContaining({
				body: expect.objectContaining({
					autoMerge,
					kind: "worker",
					harness: "codex",
					prompt: "Research release options",
				}),
			}),
		);
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("projectId");
		expect(h.get.mock.calls.some(([path]) => path === "/api/v1/projects/{id}")).toBe(false);
	});

	it("sends the visible default model when starting a standalone worker", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-6-astra", label: "GPT-6 Astra", isDefault: true },
							{ id: "gpt-5.6-luna", label: "GPT-5.6 Luna" },
						],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);

		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT-6 Astra"));
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/sessions",
				expect.objectContaining({ body: expect.objectContaining({ model: "gpt-6-astra" }) }),
			),
		);
	});

	it("sends the visible default effort when starting a standalone worker", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{
							id: "gpt-5.6-sol",
							label: "GPT-5.6 Sol",
							isDefault: true,
							efforts: ["low", "high"],
							defaultEffort: "high",
						}],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);

		expect(await screen.findByRole("button", { name: "Effort" })).toHaveTextContent("High");
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/sessions",
				expect.objectContaining({
					body: expect.objectContaining({ model: "gpt-5.6-sol", effort: "high" }),
				}),
			),
		);
	});

	it("sends the selected effort when starting a standalone worker", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [{ id: "gpt-5", label: "GPT-5", isDefault: true, efforts: ["high"] }],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		fireEvent.click(screen.getByLabelText("Agent"));
		const effort = await screen.findByRole("button", { name: "Effort" });
		await userEvent.click(effort);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/sessions",
				expect.objectContaining({ body: expect.objectContaining({ effort: "high" }) }),
			),
		);
	});

	it("selects and sends a middle effort when the model reports levels but no default", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [{ id: "gpt-5", label: "GPT-5", isDefault: true, efforts: ["low", "medium", "high", "xhigh"] }],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { session: { id: "standalone-1" } } });

		render(
			<Wrap>
				<TaskComposer projectId="__standalone__" onCreated={vi.fn()} />
			</Wrap>,
		);

		fireEvent.click(screen.getByLabelText("Agent"));
		const effort = await screen.findByRole("button", { name: "Effort" });
		expect(effort).toHaveTextContent(/^Medium$/);
		await userEvent.click(effort);
		expect(screen.getByRole("menuitemradio", { name: "Medium" })).toHaveAttribute("aria-checked", "true");
		await userEvent.keyboard("{Escape}");
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/sessions",
				expect.objectContaining({ body: expect.objectContaining({ effort: "medium" }) }),
			),
		);
	});

	it("does not run provider readiness before Start", async () => {
		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByLabelText("Task")).toBeInTheDocument());
		expect(h.ensureReadiness).not.toHaveBeenCalled();
	});

	it("submits a gateway-backed Claude project when refreshed global readiness is unauthorized", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "claude-code", selectionMode: "text", models: [], allowCustom: true } };
			}
			return {
				data: {
					status: "ok",
					project: {
						agent: "claude-code",
						config: { env: { ANTHROPIC_BASE_URL: "https://gateway.example" } },
					},
				},
			};
		});
		const unauthorized = agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" });
		h.ensureTargetedReadiness.mockResolvedValueOnce({ agents: [unauthorized] });
		h.post.mockResolvedValueOnce({ data: { workerId: "worker-1" } });
		const onCreated = vi.fn();

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={onCreated} />
			</Wrap>,
		);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "claude-code"));
		fireEvent.click(screen.getByRole("button", { name: "Start task" }));

		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("worker-1"));
		expect(h.ensureTargetedReadiness).toHaveBeenCalledWith(["claude-code"], "launch", undefined);
	});

	it("keeps submission enabled for a gateway-backed Claude project when cached global readiness is unauthorized", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "claude-code", selectionMode: "text", models: [], allowCustom: true } };
			}
			return {
				data: {
					status: "ok",
					project: {
						agent: "claude-code",
						config: { env: { ANTHROPIC_BASE_URL: "https://gateway.example" } },
					},
				},
			};
		});
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		h.agentCatalog = {
			agents: [agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" })],
		};
		h.ensureTargetedReadiness.mockResolvedValueOnce({
			agents: [agentReadiness("claude-code", "Claude Code", { authentication: "authorized" })],
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "worker-1" } });

		render(
			<Wrap queryClient={queryClient}>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "claude-code"));
		const submit = screen.getByRole("button", { name: "Start task" });
		expect(submit).toBeEnabled();
		fireEvent.click(submit);

		await waitFor(() => expect(h.ensureTargetedReadiness).toHaveBeenCalledWith(["claude-code"], "launch", undefined));
		await waitFor(() => expect(h.post).toHaveBeenCalled());
	});

	it("waits for project context before allowing a local task to start", async () => {
		let resolveProject!: (value: unknown) => void;
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			}
			if (path === "/api/v1/projects/{id}") {
				return new Promise((resolve) => {
					resolveProject = resolve;
				});
			}
			return { data: undefined };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(startTask()).toBeDisabled();
		expect(screen.queryByTestId("execution-context")).not.toBeInTheDocument();
		fireEvent.change(task(), { target: { value: "should wait" } });
		fireEvent.keyDown(task(), { key: "Enter", shiftKey: false, altKey: false });
		expect(h.post).not.toHaveBeenCalled();

		await act(async () =>
			resolveProject({ data: { status: "ok", project: { name: "my-app", repo: "acme/my-app", defaultBranch: "main", path: "/repo", config: {} } } }),
		);
		await waitForTaskReady();
	});

	it.each([
		["binary launch failure", "AGENT_BINARY_NOT_FOUND"],
		["project credential rejection", "AGENT_AUTH_REQUIRED"],
	] as const)("waits for and caches targeted readiness after a %s", async (_name, errorCode) => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		h.post.mockResolvedValueOnce({
			error: { code: errorCode, message: "Codex is not ready" },
		});
		const stale = agentReadiness("codex", "Codex", { freshness: "stale" });
		const completed = agentReadiness("codex", "Codex", { installation: "not_installed" });
		let finishReadiness!: (value: { agents: ReturnType<typeof agentReadiness>[] }) => void;
		h.ensureTargetedReadiness
			.mockResolvedValueOnce({ agents: [stale] })
			.mockReturnValueOnce(
			new Promise((resolve) => {
				finishReadiness = resolve;
			}),
			);
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		queryClient.setQueryData(agentReadinessQueryKey, { agents: [stale] });

		render(
			<Wrap queryClient={queryClient}>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "codex"));
		fireEvent.click(screen.getByRole("button", { name: "Start task" }));

		await waitFor(() => expect(h.ensureTargetedReadiness).toHaveBeenCalledTimes(2));
		expect(h.ensureTargetedReadiness).toHaveBeenLastCalledWith(["codex"], "launch", undefined);
		const expectedError = errorCode === "AGENT_BINARY_NOT_FOUND"
			? "This agent is not installed. Open Agent Harnesses settings to install it, then try again."
			: "Codex is not ready";
		expect(screen.queryByText(expectedError)).not.toBeInTheDocument();

		await act(async () => finishReadiness({ agents: [completed] }));
		expect(await screen.findByText(expectedError)).toBeInTheDocument();
		if (errorCode === "AGENT_BINARY_NOT_FOUND") {
			fireEvent.click(screen.getByRole("button", { name: "Open Agent Harnesses" }));
			expect(useUiStore.getState().settingsModal).toEqual(expect.objectContaining({ section: "harness", focusAgentId: "codex" }));
		}
		expect(queryClient.getQueryData(agentReadinessQueryKey)).toEqual({ agents: [completed] });
	});

	it("starts a promptless worker when the task is empty", async () => {
		const onCreated = vi.fn();
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-empty" } });

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={onCreated} />
			</Wrap>,
		);

		expect(task().getAttribute("placeholder")).toBeTruthy();
		expect(task()).toHaveClass("min-h-[calc(3lh+1.125rem)]");
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/orchestrators/delegate",
				expect.objectContaining({ body: expect.objectContaining({ projectId: "proj-1", brief: "" }) }),
			),
		);
		expect(onCreated).toHaveBeenCalledWith("sess-empty");
	});

	it("keeps prompt guidance in the field instead of adding a separate footer row", () => {
		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(task().getAttribute("placeholder")).toBeTruthy();
		expect(screen.queryByText("Start now — details can come later.")).not.toBeInTheDocument();
		expect(screen.queryByText("Shift+Enter for a new line")).not.toBeInTheDocument();
		fireEvent.change(task(), { target: { value: "Investigate the failure" } });
		expect(task()).toHaveValue("Investigate the failure");
	});

	it("does not rerender the agent control for every prompt keystroke", async () => {
		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByTestId("agent-field")).toBeInTheDocument());
		h.agentValues.length = 0;

		fireEvent.change(task(), { target: { value: "a" } });
		const rendersAfterFirstKeystroke = h.agentValues.length;
		fireEvent.change(task(), { target: { value: "ab" } });
		fireEvent.change(task(), { target: { value: "abc" } });

		expect(h.agentValues).toHaveLength(rendersAfterFirstKeystroke);
	});

	it("uses 2:2:1 toolbar tracks when the selected model advertises effort", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: {
					agent: "codex",
					selectionMode: "catalog",
					models: [{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"] }],
					allowCustom: true,
				} };
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await screen.findByRole("button", { name: "Effort" });
		const runControls = screen.getByRole("group", { name: "Runs with" });
		expect(runControls).toHaveClass("composer-run-controls", "composer-run-controls-with-effort");
		expect(runControls.closest(".composer-toolbar")).not.toBeNull();
		expect(runControls.querySelectorAll(".composer-toolbar-slot")).toHaveLength(3);
		expect(screen.getByTestId("agent-field").closest(".composer-toolbar-slot")).not.toBeNull();
		expect(screen.getByLabelText("Model").closest(".composer-toolbar-slot")).not.toBeNull();
		expect(screen.getByLabelText("Effort").closest(".composer-toolbar-effort-slot")).not.toBeNull();
	});

	it("keeps the file attach control in the bottom action row", () => {
		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(screen.getByRole("button", { name: "Add file" }).closest(".composer-toolbar")).not.toBeNull();
	});

	it("emits busy state around an in-flight create and reports the new session", async () => {
		const onSubmittingChange = vi.fn();
		const onCreated = vi.fn();
		let resolveCreate!: (value: { data: { workerId: string } }) => void;
		h.post.mockReturnValueOnce(new Promise((resolve) => (resolveCreate = resolve)));

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={onCreated} onSubmittingChange={onSubmittingChange} />
			</Wrap>,
		);

		fireEvent.change(task(), { target: { value: "Do the thing" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(onSubmittingChange).toHaveBeenLastCalledWith(true));
		expect(h.post).toHaveBeenCalledWith(
			"/api/v1/orchestrators/delegate",
			expect.objectContaining({
				body: expect.not.objectContaining({ attachments: expect.anything() }),
			}),
		);
		expect(h.post).toHaveBeenCalledWith(
			"/api/v1/orchestrators/delegate",
			expect.objectContaining({
				body: expect.objectContaining({ projectId: "proj-1", brief: "Do the thing" }),
			}),
		);

		await act(async () => resolveCreate({ data: { workerId: "sess-1" } }));
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sess-1"));
		await waitFor(() => expect(onSubmittingChange).toHaveBeenLastCalledWith(false));
	});

	it("locks agent and model selection while task creation is in flight, then unlocks them after failure", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		let rejectCreate!: (error: Error) => void;
		h.post.mockReturnValueOnce(new Promise((_resolve, reject) => (rejectCreate = reject)));

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const agent = await screen.findByTestId("agent-field");
		await waitFor(() => expect(agent).toHaveAttribute("data-value", "codex"));
		const model = await screen.findByRole("button", { name: "Model" });
		const prompt = task();
		expect(agent).toBeEnabled();
		expect(model).toBeEnabled();
		expect(prompt).toBeEnabled();

		fireEvent.click(screen.getByRole("button", { name: "Start task" }));

		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(agent).toBeDisabled();
		expect(model).toBeDisabled();
		expect(prompt).toBeDisabled();

		await act(async () => rejectCreate(new Error("creation failed")));
		await screen.findByText("creation failed");
		expect(agent).toBeEnabled();
		expect(model).toBeEnabled();
		expect(prompt).toBeEnabled();
	});

	it.each([
		{
			name: "mode",
			catalog: {
				agent: "codex",
				selectionMode: "mode",
				models: [{ id: "plan", label: "Plan", isDefault: true }],
				customModelEntry: "none",
				allowCustom: false,
			},
			controls: async () => [await screen.findByRole("button", { name: "Model" })],
		},
		{
			name: "catalog",
			catalog: {
				agent: "codex",
				selectionMode: "catalog",
				models: [{ id: "gpt-5", label: "GPT-5", isDefault: true }],
				customModelEntry: "none",
				allowCustom: false,
			},
			controls: async () => [await screen.findByRole("button", { name: "Model" })],
		},
	])("locks the $name selector while creating and restores it after failure", async ({ catalog, controls }) => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) return { data: catalog };
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		let rejectCreate!: (error: Error) => void;
		h.post.mockReturnValueOnce(new Promise((_resolve, reject) => (rejectCreate = reject)));

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent(catalog.models[0].label));
		const modelControls = await controls();
		for (const control of modelControls) expect(control).toBeEnabled();

		fireEvent.click(screen.getByRole("button", { name: "Start task" }));

		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		for (const control of modelControls) expect(control).toBeDisabled();

		await act(async () => rejectCreate(new Error("creation failed")));
		await screen.findByText("creation failed");
		for (const control of modelControls) expect(control).toBeEnabled();
	});

	it("attaches a selected file and sends it in the delegate body", async () => {
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-1" } });

		const { container } = render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		const file = new File([new Uint8Array([1, 2, 3])], "notes.txt", { type: "text/plain" });
		fireEvent.change(input, { target: { files: [file] } });

		expect(await screen.findByText("notes.txt")).toBeInTheDocument();

		fireEvent.change(task(), { target: { value: "Use the notes" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		const body = h.post.mock.calls[0][1].body as {
			attachments?: Array<{ mimeType: string; data: string }>;
		};
		expect(h.post.mock.calls[0][1].headers).toEqual({ "X-AO-Attachment-Upload": "1" });
		expect(body.attachments).toHaveLength(1);
		expect(body.attachments?.[0].mimeType).toBe("text/plain");
		expect(body.attachments?.[0].data.length).toBeGreaterThan(0);
	});

	it("waits for a selected file read before submitting", async () => {
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-1" } });
		let finishRead!: () => void;
		class SlowFileReader {
			error: Error | null = null;
			result: string | ArrayBuffer | null = null;
			onerror: (() => void) | null = null;
			onload: (() => void) | null = null;

			readAsDataURL(file: File) {
				finishRead = () => {
					this.result = `data:${file.type};base64,AQID`;
					this.onload?.();
				};
			}
		}
		vi.stubGlobal("FileReader", SlowFileReader);

		const { container } = render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		fireEvent.change(input, {
			target: { files: [new File([new Uint8Array([1, 2, 3])], "slow.txt", { type: "text/plain" })] },
		});
		fireEvent.change(task(), { target: { value: "Use the slow file" } });
		expect(startTask()).toBeDisabled();

		expect(h.post).not.toHaveBeenCalled();

		await act(async () => finishRead());
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body).toMatchObject({
			attachments: [{ mimeType: "text/plain", data: "AQID" }],
		});
	});

	it("waits for both rapidly selected file batches before delegating", async () => {
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-1" } });
		const pendingReads: Array<() => void> = [];
		class SlowFileReader {
			error: Error | null = null;
			result: string | ArrayBuffer | null = null;
			onerror: (() => void) | null = null;
			onload: (() => void) | null = null;

			readAsDataURL(file: File) {
				pendingReads.push(() => {
					this.result = `data:${file.type};base64,${file.name === "first.txt" ? "AQ==" : "Ag=="}`;
					this.onload?.();
				});
			}
		}
		vi.stubGlobal("FileReader", SlowFileReader);
		const { container } = render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		fireEvent.change(input, {
			target: { files: [new File([new Uint8Array([1])], "first.txt", { type: "text/plain" })] },
		});
		fireEvent.change(input, {
			target: { files: [new File([new Uint8Array([2])], "second.txt", { type: "text/plain" })] },
		});
		fireEvent.change(task(), { target: { value: "Use both files" } });
		expect(startTask()).toBeDisabled();
		expect(h.post).not.toHaveBeenCalled();

		await act(async () => pendingReads.shift()?.());
		await waitFor(() => expect(pendingReads).toHaveLength(1));
		expect(h.post).not.toHaveBeenCalled();
		await act(async () => pendingReads.shift()?.());

		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body).toMatchObject({
			attachments: [
				{ mimeType: "text/plain", data: "AQ==" },
				{ mimeType: "text/plain", data: "Ag==" },
			],
		});
	});

	it("removes a selected file before submitting", async () => {
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-1" } });

		const { container } = render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		const file = new File([new Uint8Array([1, 2, 3])], "notes.txt", { type: "text/plain" });
		fireEvent.change(input, { target: { files: [file] } });

		expect(await screen.findByText("notes.txt")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "Remove notes.txt" }));
		await waitFor(() => expect(screen.queryByText("notes.txt")).not.toBeInTheDocument());

		fireEvent.change(task(), { target: { value: "No attachment now" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].headers).toBeUndefined();
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("attachments");
	});

	it("clears busy state when a create rejects", async () => {
		const onSubmittingChange = vi.fn();
		h.post.mockRejectedValueOnce(new Error("nope"));

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} onSubmittingChange={onSubmittingChange} />
			</Wrap>,
		);

		fireEvent.change(task(), { target: { value: "B" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(screen.getByText("nope")).toBeInTheDocument());
		await waitFor(() => expect(onSubmittingChange).toHaveBeenLastCalledWith(false));
	});

	it("silently routes agents without Chat support to Terminal UI", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path === "/api/v1/settings") {
				return { data: { defaultSessionMode: "chat", chatHarnesses: ["claude-code"] } };
			}
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{ id: "example-model", label: "example-model", isDefault: true }],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-codex" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);

		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("example-model");
		expect(screen.queryByRole("status")).not.toBeInTheDocument();
		fireEvent.change(task(), { target: { value: "Do the thing" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(h.post).toHaveBeenCalledWith(
			"/api/v1/orchestrators/delegate",
			expect.objectContaining({ body: expect.objectContaining({ agent: "codex", mode: "tui" }) }),
		));
	});

	it("preserves Codex effort when retrying in Terminal UI", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path === "/api/v1/settings") {
				return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex"] } };
			}
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{
							id: "gpt-test",
							label: "GPT Test",
							isDefault: true,
							efforts: ["low", "high"],
						}],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		h.post
			.mockResolvedValueOnce({ error: { code: "CHAT_DRIVER_UNAVAILABLE" } })
			.mockResolvedValueOnce({ data: { workerId: "sess-tui" } });
		const onCreated = vi.fn();

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={onCreated} />
			</Wrap>,
		);
		await userEvent.click(await screen.findByRole("button", { name: "Effort" }));
		await userEvent.click(await screen.findByRole("menuitemradio", { name: "High" }));
		fireEvent.change(task(), { target: { value: "Do the thing" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		const fallback = await screen.findByRole("button", { name: "Create as Terminal UI" });
		fireEvent.click(fallback);
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sess-tui"));
		expect(h.post).toHaveBeenLastCalledWith(
			"/api/v1/orchestrators/delegate",
			expect.objectContaining({ body: expect.objectContaining({ effort: "high", mode: "tui" }) }),
		);
	});

	it("refreshes a stale model list and retries once when the effort cannot be checked", async () => {
		const catalog = { agent: "codex", selectionMode: "catalog", models: [{ id: "gpt-5", label: "GPT-5", isDefault: true, efforts: ["low", "high"] }], allowCustom: false };
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: catalog }
			: { data: { status: "ok", project: { agent: "codex", config: {} } } });
		const unavailable = { error: { code: "MODEL_CAPABILITIES_UNAVAILABLE", message: "spawn: model capabilities unavailable for model \"gpt-5\"" } };
		const delegate = vi.fn()
			.mockResolvedValueOnce(unavailable)
			.mockResolvedValueOnce({ data: { workerId: "sess-after-refresh" } });
		h.post.mockImplementation(async (path: string, request: unknown) => {
			if (path === "/api/v1/agents/{agent}/models/refresh") return { data: catalog };
			if (path === "/api/v1/orchestrators/delegate") return delegate(path, request);
			return { data: {} };
		});
		const onCreated = vi.fn();

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={onCreated} /></Wrap>);
		await waitForTaskReady();
		fireEvent.change(task(), { target: { value: "Retry past a stale catalog" } });
		await waitForTaskReady();
		fireEvent.click(startTask());

		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sess-after-refresh"));
		expect(h.post).toHaveBeenCalledWith("/api/v1/agents/{agent}/models/refresh", expect.anything());
		expect(delegate).toHaveBeenCalledTimes(2);
		// One request id for both tries, so a lost first response cannot create a second session.
		expect(delegate.mock.calls[1][1].body.clientRequestId).toBe(delegate.mock.calls[0][1].body.clientRequestId);
	});

	it("offers an explicit approval-less retry from structured capability details", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "opencode-v2", selectionMode: "text", models: [], allowCustom: true } };
			}
			return { data: { status: "ok", project: { agent: "opencode-v2", config: {} } } };
		});
		h.post
			.mockResolvedValueOnce({
				error: {
					code: "SESSION_MODE_UNSUPPORTED",
					message: "This provider cannot satisfy the selected approval policy",
					details: {
						missingCapabilities: ["approvals"],
						allowedApprovalModes: ["bypass-permissions"],
					},
				},
			})
			.mockResolvedValueOnce({ data: { workerId: "sess-pi" } });
		const onCreated = vi.fn();

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={onCreated} />
			</Wrap>,
		);
		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "opencode-v2"));
		fireEvent.change(task(), { target: { value: "Use approval-less Chat" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		const fallback = await screen.findByRole("button", { name: "Start without approvals" });
		fireEvent.click(fallback);
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sess-pi"));
		expect(h.post).toHaveBeenLastCalledWith(
			"/api/v1/orchestrators/delegate",
			expect.objectContaining({
				body: expect.objectContaining({ approvalMode: "bypass-permissions" }),
			}),
		);
		expect(h.post.mock.calls[1][1].body).not.toHaveProperty("mode");
	});

	it("reports a standalone create failure", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.post.mockResolvedValue({ error: { code: "SESSION_CREATE_FAILED", message: "no session" } });
		render(<Wrap><TaskComposer projectId="__standalone__" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		fireEvent.change(task(), { target: { value: "Say hello" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));
		expect(await screen.findByRole("alert")).toHaveTextContent("no session");
	});

	it("reports dirty then clears it on unmount", () => {
		const onDirtyChange = vi.fn();
		const { unmount } = render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} onDirtyChange={onDirtyChange} />
			</Wrap>,
		);
		fireEvent.change(task(), { target: { value: "T" } });
		expect(onDirtyChange).toHaveBeenLastCalledWith(true);
		unmount();
		expect(onDirtyChange).toHaveBeenLastCalledWith(false);
	});

	it("preselects the project worker agent and spawns with it", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			}
			return {
				data: { status: "ok", project: { agent: "claude-code", config: { worker: { agent: "codex" } } } },
			};
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-3" } });

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "codex"));

		fireEvent.change(task(), { target: { value: "Ship it" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/orchestrators/delegate",
				expect.objectContaining({ body: expect.objectContaining({ agent: "codex" }) }),
			),
		);
	});

	it("renders a known default agent without an empty intermediate selection", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol", isDefault: true }],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		queryClient.setQueryData(["project", "proj-1"], { agent: "codex", config: {} });

		render(
			<QueryClientProvider client={queryClient}>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</QueryClientProvider>,
		);

		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT-5.6 Sol"));
		expect(h.agentValues).not.toContain("");
	});

	it("falls back to the global default agent when the project sets no worker agent", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return { data: { agent: "claude-code", selectionMode: "text", models: [], allowCustom: true } };
			}
			return { data: { status: "ok", project: { agent: "claude-code", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "claude-code"));
	});

	it("exposes effort for any harness whose selected model advertises it", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "claude-code",
						selectionMode: "catalog",
						models: [{ id: "sonnet", label: "Sonnet", isDefault: true, efforts: ["low", "high"] }],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "claude-code", config: {} } } };
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "claude-worker" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);

		await waitFor(() => expect(screen.getByTestId("agent-field")).toHaveAttribute("data-value", "claude-code"));
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("Sonnet");
		expect(await screen.findByRole("button", { name: "Effort" })).toBeInTheDocument();
	});

	it("omits the repeated Claude prefix from Claude Code model labels", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "claude-code",
						selectionMode: "catalog",
						models: [
							{ id: "claude-sonnet-4-5", label: "Claude Sonnet 4.5", isDefault: true },
							{ id: "claude-opus-4-7", label: "Claude Opus 4.7" },
						],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "claude-code", config: {} } } };
		});

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);

		const picker = await screen.findByRole("button", { name: "Model" });
		expect(picker).toHaveTextContent("Sonnet 4.5");
		expect(picker).not.toHaveTextContent("Claude");

		await userEvent.click(picker);
		expect(await screen.findByRole("menuitem", { name: "Sonnet 4.5" })).toBeInTheDocument();
		expect(screen.getByRole("menuitem", { name: "Opus 4.7" })).toBeInTheDocument();
		expect(screen.queryByText(/^Claude /)).not.toBeInTheDocument();
	});

	it("preselects the agent's default model when the project configures none", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [
							{ id: "gpt-5", label: "GPT-5" },
							{ id: "gpt-5-codex", label: "GPT-5 Codex", isDefault: true },
						],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT-5 Codex");
	});

	it.each(["catalog", "mode"])("uses the %s default instead of the most recently used option", async (selectionMode) => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode, models: [
				{ id: "recent", label: "Recent", lastUsedAt: "2026-11-30T10:00:00Z" },
				{ id: "configured", label: "Configured", isDefault: true },
			] } }
			: { data: { status: "ok", project: { agent: "codex", config: {} } } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("Configured"));
	});

	it.each([
		{ name: "the newest Opus when nothing was run", agent: "claude-code", lastUsed: {}, expected: "Opus 5.5" },
		{ name: "Opus even when another model was run most recently", agent: "claude-code", lastUsed: { "claude-fable-5-1": "2026-10-01T12:00:00Z", "claude-sonnet-5-5": "2026-10-05T12:00:00Z" }, expected: "Opus 5.5" },
		{ name: "the project model, ahead of the last run", agent: "claude-code", lastUsed: { "claude-sonnet-5-5": "2026-10-05T12:00:00Z" }, projectModel: "claude-opus-4-8", expected: "Opus 4.8" },
		{ name: "the first listed model for another agent", agent: "codex", lastUsed: {}, expected: "Claude Fable 5.1" },
	])("opens $agent on $name", async ({ agent, lastUsed, projectModel, expected }) => {
		const models = ["fable-5-1", "opus-4-8", "opus-5-5", "sonnet-5-5"].map((slug) => ({
			id: `claude-${slug}`,
			label: `Claude ${slug.replace(/^(\w)/, (c) => c.toUpperCase()).replace(/-(\d)-(\d)/, " $1.$2")}`,
			lastUsedAt: (lastUsed as Record<string, string>)[`claude-${slug}`],
		}));
		h.get.mockImplementation(async (path: string) =>
			path.includes("/models")
				? { data: { agent, selectionMode: "text", models, allowCustom: false } }
				: { data: { status: "ok", project: { agent, config: { worker: { agent, agentConfig: projectModel ? { model: projectModel } : {} } } } } },
		);

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent(expected);
	});

	it("shows the saved frontend models immediately and updates the picker from the DB without a loader", async () => {
		const cached = {
			agentId: "codex", selectionMode: "catalog" as const, customModelEntry: "none" as const,
			models: [{ id: "cached-model", label: "GPT Cached", isDefault: true }],
			allowCustom: false, source: "cli", stale: false, fetchedAt: "2026-10-18T00:00:00Z",
		};
		cacheAgentModels(cached, "codex");
		const updated = { ...cached, models: [{ id: "fresh-model", label: "GPT Fresh", isDefault: true }] };
		let finishDB!: (value: { data: typeof cached }) => void;
		const dbResponse = new Promise<{ data: typeof cached }>((resolve) => { finishDB = resolve; });
		h.get.mockImplementation(async (path: string, options?: { params?: { query?: { catalogOnly?: boolean } } }) => {
			if (path.includes("/models")) return options?.params?.query?.catalogOnly ? dbResponse : { data: updated };
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		queryClient.setQueryData(["project", "proj-1"], { agent: "codex", config: {} });
		const view = render(<Wrap queryClient={queryClient}><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		try {
			expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT Cached");
			expect(screen.queryByRole("status", { name: "Loading models…" })).not.toBeInTheDocument();
			await act(async () => finishDB({ data: updated }));
			await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT Fresh"));
			expect(screen.queryByRole("status", { name: "Loading models…" })).not.toBeInTheDocument();
		} finally {
			finishDB({ data: updated });
			view.unmount();
			queryClient.clear();
		}
	});

	it("keeps the picker visible without a loader while a new agent's DB catalog resolves", async () => {
		let resolveClaudeCatalog!: (value: {
			data: {
				agent: string;
				selectionMode: "text";
				models: Array<{ id: string; label: string; isDefault: boolean }>;
				allowCustom: boolean;
			};
		}) => void;
		h.get.mockImplementation(async (path: string, request?: { params?: { path?: { agent?: string } } }) => {
			if (path.includes("/models")) {
				if (request?.params?.path?.agent === "claude-code") {
					return new Promise((resolve) => {
						resolveClaudeCatalog = resolve;
					});
				}
				return {
					data: {
						agent: "codex",
						selectionMode: "text",
						models: [{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol", isDefault: true }],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT-5.6 Sol");
		fireEvent.click(screen.getByTestId("agent-field"));

		expect(screen.getByLabelText("Model")).not.toHaveTextContent("GPT-5.6 Sol");
		expect(screen.queryByRole("status", { name: "Loading models…" })).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("Select model");

		await act(async () => {
			resolveClaudeCatalog({
				data: {
					agent: "claude-code",
					selectionMode: "text",
					models: [{ id: "opus[1m]", label: "opus[1m]", isDefault: true }],
					allowCustom: true,
				},
			});
		});
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("opus[1m]");
	});

	it("selects the first listed model when the provider reports no default", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{ id: "gpt-5", label: "GPT-5" }],
						allowCustom: true,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const picker = await screen.findByRole("button", { name: "Model" });
		expect(picker).toHaveTextContent("GPT-5");

		h.post.mockResolvedValueOnce({ data: { workerId: "sess-unreported-model" } });
		fireEvent.change(task(), { target: { value: "Use the first model" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalled());
		expect(h.post.mock.calls[0][1].body).toHaveProperty("model", "gpt-5");
	});

	it("inherits the project worker model without saving it as a task override", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-5", label: "GPT-5" },
							{ id: "gpt-5-codex", label: "GPT-5 Codex", isDefault: true },
						],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						agent: "codex",
						config: { worker: { agent: "codex", agentConfig: { model: "gpt-5" } } },
					},
				},
			};
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-default-model" } });

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT-5");
		fireEvent.change(task(), { target: { value: "Use project default model" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body).toEqual(expect.objectContaining({ agent: "codex" }));
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("model");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it("forwards model refresh metadata to the task picker", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{ id: "gpt-5", label: "GPT-5", isDefault: true }],
						allowCustom: true,
						refreshState: "error",
						refreshError: "Provider temporarily unavailable",
						retryAt: "2026-09-23T08:05:00Z",
					},
				};
			}
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		await userEvent.click(await screen.findByRole("button", { name: "Model" }));
		expect(await screen.findByTitle("Provider temporarily unavailable")).toBeInTheDocument();
	});

	it("does not render free text when models must be configured in the agent", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agentId: "opencode-v2",
						selectionMode: "catalog",
						models: [],
						customModelEntry: "configured",
						allowCustom: false,
					},
				};
			}
			return { data: { status: "ok", project: { agent: "opencode-v2", config: {} } } };
		});

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const picker = await screen.findByRole("button", { name: "Model" });
		expect(screen.queryByRole("textbox", { name: "Model" })).not.toBeInTheDocument();
		await waitFor(() => expect(localModelReads().length).toBeGreaterThan(0));
		await userEvent.click(picker);
		expect(await screen.findByText("Configure the model in OpenCode, then refresh.")).toBeInTheDocument();
	});

	it("uses the project worker model as the new task model default", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-5", label: "GPT-5" },
							{ id: "gpt-5.1", label: "GPT-5.1" },
						],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						config: { worker: { agent: "codex", agentConfig: { model: "gpt-5" } } },
					},
				},
			};
		});
		h.post.mockResolvedValueOnce({ data: { workerId: "sess-2" } });

		render(
			<Wrap>
				<TaskComposer projectId="proj-1" onCreated={vi.fn()} />
			</Wrap>,
		);

		const model = await screen.findByRole("button", { name: "Model" });
		await userEvent.click(model);
		expect(screen.queryByRole("menuitem", { name: "Use agent model" })).not.toBeInTheDocument();
		expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("menuitem", { name: "GPT-5.1" }));
		fireEvent.change(task(), { target: { value: "Use the selected model" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));

		await waitFor(() =>
			expect(h.post).toHaveBeenCalledWith(
				"/api/v1/orchestrators/delegate",
				expect.objectContaining({
					body: expect.objectContaining({ model: "gpt-5.1" }),
				}),
			),
		);
	});

	function mockDisabledModels(disabledModels: string[]) {
		h.get.mockImplementation(async (path: string) => {
			if (path === "/api/v1/settings") {
				return { data: { defaultSessionMode: "tui", chatHarnesses: [], harnessDefaults: { codex: { disabledModels } } } };
			}
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-default", label: "GPT Default", isDefault: true },
							{ id: "gpt-other", label: "GPT Other" },
						],
						allowCustom: false,
						refreshRecommended: false,
					},
				};
			}
			return { data: { status: "ok", project: { config: { worker: { agent: "codex" } } } } };
		});
	}

	it("opens on an offered model when Settings hides the catalog default", async () => {
		mockDisabledModels(["gpt-default"]);
		h.post.mockResolvedValue({ data: { workerId: "sess-offered" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const model = await screen.findByRole("button", { name: "Model" });
		await waitFor(() => expect(model).toHaveTextContent("GPT Other"));
		await userEvent.click(model);
		expect(screen.queryByRole("menuitem", { name: "GPT Default" })).not.toBeInTheDocument();
		await userEvent.keyboard("{Escape}");
		fireEvent.change(task(), { target: { value: "Use an offered model" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body).toMatchObject({ model: "gpt-other" });
	});

	it("keeps the composer usable when the catalog response has no model list", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { status: "ok" } }
			: { data: { status: "ok", project: { config: { worker: { agent: "codex" } } } } });
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(h.get).toHaveBeenCalledWith("/api/v1/agents/{agent}/models", expect.anything()));
		expect(task()).toBeVisible();
		fireEvent.change(task(), { target: { value: "Use the native model" } });
		expect(task()).toHaveValue("Use the native model");
	});

	it("keeps the catalog default when Settings switches off no model", async () => {
		mockDisabledModels([]);
		h.post.mockResolvedValue({ data: { workerId: "sess-all" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const model = await screen.findByRole("button", { name: "Model" });
		await waitFor(() => expect(model).toHaveTextContent("GPT Default"));
		fireEvent.change(task(), { target: { value: "Use the default model" } });
		await waitForTaskReady();
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body).toMatchObject({ model: "gpt-default" });
	});

	it("inherits worker effort visually but sends only explicit task overrides", async () => {
		h.get.mockImplementation(async (path: string) => {
			if (path.includes("/models")) {
				return {
					data: {
						agent: "codex",
						selectionMode: "catalog",
						models: [{
							id: "gpt-test",
							label: "GPT Test",
							isDefault: true,
							efforts: ["default", "low", "high"],
							defaultEffort: "low",
						}],
						allowCustom: true,
						refreshRecommended: false,
					},
				};
			}
			return {
				data: { status: "ok", project: { config: { worker: { agent: "codex", agentConfig: {
					model: "gpt-test", effort: "high",
				} } } } },
			};
		});
		h.post.mockResolvedValue({ data: { workerId: "sess-tuned" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const picker = await screen.findByRole("button", { name: "Model" });
		expect(picker).toHaveTextContent("GPT Test");
		const effortPicker = await screen.findByRole("button", { name: "Effort" });
		expect(effortPicker).toHaveTextContent("High");

		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(1));
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("effort");

		await userEvent.click(effortPicker);
		await userEvent.click(await screen.findByRole("menuitemradio", { name: "Low" }));
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(2));
		expect(h.post.mock.calls[1][1].body).toEqual(expect.objectContaining({ effort: "low" }));

		await userEvent.click(effortPicker);
		expect(screen.queryByRole("menuitem", { name: "Default" })).not.toBeInTheDocument();
		await userEvent.click(await screen.findByRole("menuitemradio", { name: "High" }));
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(3));
		expect(h.post.mock.calls[2][1].body).not.toHaveProperty("effort");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it("returns to the reported agent effort without pinning it", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [
				{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"], defaultEffort: "low" },
			], allowCustom: true } }
			: { data: { status: "ok", project: { config: { worker: { agent: "codex" } } } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-tuned" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const picker = await screen.findByRole("button", { name: "Effort" });
		await waitFor(() => expect(picker).toHaveTextContent("Low"));
		await userEvent.click(picker);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
		await userEvent.click(picker);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "Low" }));
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("effort");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it("offers only concrete effort choices when the agent reports no preferred level", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [
				{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"] },
			], allowCustom: true } }
			: { data: { status: "ok", project: { config: { worker: { agent: "codex" } } } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-tuned" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const picker = await screen.findByRole("button", { name: "Effort" });
		await userEvent.click(picker);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
		await userEvent.click(picker);
		expect(screen.queryByRole("menuitem", { name: "Use agent effort" })).not.toBeInTheDocument();
		await userEvent.keyboard("{Escape}");
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body).toEqual(expect.objectContaining({ effort: "high" }));
	});

	it("shows a stored implicit model as the catalog choice without pinning it", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [{ id: "gpt-test", label: "GPT Test", isDefault: true }], allowCustom: true } }
			: { data: { status: "ok", project: { config: { worker: { agent: "codex", agentConfig: { model: "default" } } } } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-1" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT Test");
		fireEvent.click(screen.getByText("Start task"));
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body).not.toHaveProperty("model");
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it.each([
		{ selectionMode: "catalog", preferred: "GPT New", alternative: "GPT Old", expectedModel: "preferred" },
		{ selectionMode: "mode", preferred: "Plan", alternative: "Fast", expectedModel: undefined },
	] as const)("returns $selectionMode to the provider's choice after a custom selection", async ({ selectionMode, preferred, alternative, expectedModel }) => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode, models: [
				{ id: "preferred", label: preferred, isDefault: true },
				{ id: "alternative", label: alternative },
			], allowCustom: selectionMode === "catalog" } }
			: { data: { status: "ok", project: { agent: "codex", config: {} } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-1" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent(preferred));
		const picker = screen.getByRole("button", { name: "Model" });
		await userEvent.click(picker);
		await userEvent.click(await screen.findByRole("menuitem", { name: alternative }));
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body.model).toBe("alternative");

		await userEvent.click(picker);
		await userEvent.click(await screen.findByRole("menuitem", { name: preferred }));
		expect(picker).toHaveTextContent(preferred);
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledTimes(2));
		expect(h.post.mock.calls[1][1].body.model).toBe(expectedModel);
		expect(localStorage.getItem("ao.taskComposer.preferences.v1")).toBeNull();
	});

	it("overrides an explicitly configured project model when choosing the provider's model", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "catalog", models: [
				{ id: "gpt-new", label: "GPT New", isDefault: true },
				{ id: "gpt-old", label: "GPT Old" },
			], allowCustom: true } }
			: { data: { status: "ok", project: { agent: "codex", config: { worker: { agent: "codex", agentConfig: { model: "gpt-old" } } } } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-1" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const picker = await screen.findByRole("button", { name: "Model" });
		expect(picker).toHaveTextContent("GPT Old");
		await userEvent.click(picker);
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT New" }));
		expect(picker).toHaveTextContent("GPT New");
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body.model).toBe("gpt-new");
	});

	it("selects the first mode when the agent reports no preferred mode", async () => {
		h.get.mockImplementation(async (path: string) => path.includes("/models")
			? { data: { agent: "codex", selectionMode: "mode", models: [{ id: "fast", label: "Fast" }, { id: "deep", label: "Deep" }], allowCustom: false } }
			: { data: { status: "ok", project: { agent: "codex", config: {} } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-1" } });

		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		// The mode picker replaces the model picker once the catalog says it lists modes.
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("Fast"));
		fireEvent.change(task(), { target: { value: "Use the first mode" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledOnce());
		expect(h.post.mock.calls[0][1].body).toHaveProperty("model", "fast");
	});

	describe("model login errors", () => {
		const expiredDetail = "claude-code model discovery: claude-code: model discovery: Anthropic rejected the credential: OAuth access token has expired. Re-authenticate to continue.";
		function claudeCatalog(extra: Record<string, unknown>) {
			return {
				agent: "claude-code",
				selectionMode: "catalog",
				models: [
					{ id: "sonnet", label: "Sonnet 5.5" },
					{ id: "opus", label: "Opus 5.5" },
				],
				allowCustom: true,
				stale: true,
				...extra,
			};
		}
		function serveClaude(catalog: () => Record<string, unknown>) {
			h.get.mockImplementation(async (path: string) => path.includes("/models")
				? { data: catalog() }
				: { data: { status: "ok", project: { agent: "claude-code", config: {} } } });
		}

		afterEach(() => {
			useUiStore.setState({ settingsModal: null });
		});

		it("replaces the raw provider error with a login shortcut and an inline retry", async () => {
			h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" })] };
			serveClaude(() => claudeCatalog({ warning: expiredDetail, warningCode: "auth_required" }));
			h.post.mockImplementation(async (path: string) => path === "/api/v1/agents/{agent}/models/refresh"
				? { data: claudeCatalog({ stale: false }) }
				: { data: {} });

			render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);

			const notice = await screen.findByTestId("model-catalog-notice");
			expect(notice).toHaveTextContent("Claude Code isn't logged in on this computer, so its models couldn't load.");
			expect(screen.queryByText(expiredDetail)).not.toBeInTheDocument();
			await userEvent.click(screen.getByRole("button", { name: "Details" }));
			expect(screen.getByText(expiredDetail)).toBeInTheDocument();

			await userEvent.click(screen.getByRole("button", { name: "Log in" }));
			expect(useUiStore.getState().settingsModal).toEqual(expect.objectContaining({
				scope: "global", section: "harness", focusAgentId: "claude-code", startLogin: true,
			}));

			await userEvent.click(screen.getByRole("button", { name: "Retry" }));
			await waitFor(() => expect(h.post).toHaveBeenCalledWith("/api/v1/agents/{agent}/models/refresh", expect.objectContaining({
				params: expect.objectContaining({ path: { agent: "claude-code" } }),
			})));
			await waitFor(() => expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument());
		});

		it("stays quiet about an expired login that Claude Code renews on its own", async () => {
			h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code", { authentication: "configured" })] };
			serveClaude(() => claudeCatalog({ warning: "the saved Claude Code login token expired", warningCode: "auth_expired" }));
			render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
			await waitFor(() => expect(h.get).toHaveBeenCalledWith(expect.stringContaining("/models"), expect.anything()));
			// The catalog has rendered once its models are listed; only then is
			// the absence of the notice meaningful.
			await userEvent.click(await screen.findByRole("button", { name: "Model" }));
			expect(await screen.findByText("Sonnet 5.5")).toBeInTheDocument();
			expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument();
			expect(screen.queryByText("the saved Claude Code login token expired")).not.toBeInTheDocument();
		});

		it("lets the remote agent renew an expired login at launch", async () => {
			const claude = agentReadiness("claude-code", "Claude Code", { authentication: "configured" });
			h.agentCatalog = { agents: [claude] };
			h.remoteGet.mockImplementation(async (path: string) => {
				if (path.includes("/models")) return { data: claudeCatalog({ warning: "the saved Claude Code login token expired", warningCode: "auth_expired" }) };
				if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: [] } };
				return { data: { status: "ok", project: { id: "project-a", config: { worker: { agent: "claude-code" } } } } };
			});
			h.remotePost.mockImplementation(async (path: string) => path === "/api/v1/agents/readiness/ensure"
				? { data: { agents: [claude] } }
				: { data: {} });
			render(<Wrap><TaskComposer hostId="box-a" projectId="project-a" onCreated={vi.fn()} /></Wrap>);
			await userEvent.click(await screen.findByRole("button", { name: "Model" }));
			expect(await screen.findByText("Sonnet 5.5")).toBeInTheDocument();
			expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument();
			expect(screen.queryByText("the saved Claude Code login token expired")).not.toBeInTheDocument();
		});

		it("keeps other model warnings as plain text", async () => {
			serveClaude(() => claudeCatalog({ warning: "provider temporarily unavailable" }));
			render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
			expect(await screen.findByText("provider temporarily unavailable")).toBeInTheDocument();
			expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument();
		});

		it("re-reads the catalog by itself once the agent reads as logged in", async () => {
			h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" })] };
			let loggedIn = false;
			serveClaude(() => loggedIn ? claudeCatalog({ stale: false }) : claudeCatalog({ warning: expiredDetail, warningCode: "auth_required" }));
			const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
			const view = render(<Wrap queryClient={queryClient}><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
			await screen.findByTestId("model-catalog-notice");

			loggedIn = true;
			h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code", { authentication: "authorized" })] };
			view.rerender(<Wrap queryClient={queryClient}><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
			await waitFor(() => expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument());
		});

		it("re-reads the catalog when the window regains focus while a login error shows", async () => {
			let loggedIn = false;
			serveClaude(() => loggedIn ? claudeCatalog({ stale: false }) : claudeCatalog({ warning: expiredDetail, warningCode: "auth_required" }));
			render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
			await screen.findByTestId("model-catalog-notice");
			loggedIn = true;
			act(() => { window.dispatchEvent(new Event("focus")); });
			await waitFor(() => expect(screen.queryByTestId("model-catalog-notice")).not.toBeInTheDocument());
		});
	});
});

describe("TaskComposer draft choices", () => {
	const PREFERENCES = "ao.taskComposer.preferences.v1";

	/** A local Codex project, with the worker effort `projectEffort` names, and one model list for every agent. */
	function localProject(projectEffort?: string) {
		h.get.mockImplementation(async (path: string, init?: { params?: { path?: Record<string, string> } }) => path.includes("/models")
			? { data: { agent: init?.params?.path?.agent ?? "codex", selectionMode: "catalog", allowCustom: true, refreshRecommended: false, models: [
				{ id: "gpt-a", label: "GPT A", isDefault: true, efforts: ["low", "high"] },
				{ id: "gpt-b", label: "GPT B", efforts: ["low", "high"] },
			] } }
			: { data: { status: "ok", project: { agent: "codex", config: { worker: { agent: "codex", ...(projectEffort ? { agentConfig: { effort: projectEffort } } : {}) } } } } });
		h.post.mockResolvedValue({ data: { workerId: "sess-1" } });
	}

	it("ignores a previously saved effort in favor of the project default", async () => {
		window.localStorage.setItem(PREFERENCES, JSON.stringify({
			"proj-1": { lastAgent: "codex", agents: { codex: { model: "", mode: "", effort: "low" } } },
		}));
		localProject("high");
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		const effort = await screen.findByRole("button", { name: "Effort" });
		await waitFor(() => expect(effort).toHaveTextContent("High"));
		fireEvent.change(task(), { target: { value: "Keep my effort" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(h.post).toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.anything()));
		expect(delegated()[0]).not.toHaveProperty("effort");
	});

	it.each([undefined, "box-a"])("ignores saved harness, model and mode choices for project tasks on %s", async (hostId) => {
		localStorage.setItem(PREFERENCES, JSON.stringify({
			[hostId ? `${hostId}:proj-1` : "proj-1"]: {
				lastAgent: "claude-code", agents: { codex: { model: "gpt-b", mode: "old-mode", effort: "low" } },
			},
		}));
		localProject("high");
		h.remoteGet.mockImplementation(h.get.getMockImplementation()!);
		h.remotePost.mockResolvedValue({ data: { workerId: "remote-1" } });
		render(<Wrap><TaskComposer hostId={hostId} projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		expect(await screen.findByRole("button", { name: "Model" })).toHaveTextContent("GPT A");
		expect(await screen.findByRole("button", { name: "Effort" })).toHaveTextContent("High");
	});

	it("resets explicit choices when moving to another project in the same composer", async () => {
		localProject("high");
		const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
		const page = (projectId: string) => <Wrap queryClient={client}><TaskComposer projectId={projectId} onCreated={vi.fn()} /></Wrap>;
		const { rerender } = render(page("proj-1"));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		await userEvent.click(screen.getByRole("button", { name: "Model" }));
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT B" }));
		fireEvent.click(screen.getByLabelText("Agent"));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "claude-code"));
		rerender(page("proj-2"));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT A");
		expect(screen.getByRole("button", { name: "Effort" })).toHaveTextContent("High");
	});

	it("does not save launch choices as defaults", async () => {
		localProject();
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT A"));
		fireEvent.change(task(), { target: { value: "Untouched" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(delegated()).toHaveLength(1));
		expect(localStorage.getItem(PREFERENCES)).toBeNull();
	});

	it("keeps model choices within the current draft when switching agents", async () => {
		localProject();
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()} /></Wrap>);
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		await waitFor(() => expect(screen.getByRole("button", { name: "Model" })).toHaveTextContent("GPT A"));
		fireEvent.click(screen.getByLabelText("Agent"));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "claude-code"));
		fireEvent.click(screen.getByLabelText("Agent"));
		await waitFor(() => expect(screen.getByLabelText("Agent")).toHaveAttribute("data-value", "codex"));
		fireEvent.change(task(), { target: { value: "Back on Codex" } });
		await waitForTaskReady();
		fireEvent.click(startTask());
		await waitFor(() => expect(delegated()).toHaveLength(1));
		// Switching agents preserves this draft, without changing future defaults.
		expect(delegated()[0].model).toBe("gpt-a");
		expect(localStorage.getItem(PREFERENCES)).toBeNull();
	});
});

describe("useTaskLaunch agent choices", () => {
	function Choices() {
		const task = useTaskLaunch({ projectId: "proj-1" });
		return <ul>{task.agentChoices.map((agent) => <li key={agent.id}>{agent.id}</li>)}</ul>;
	}

	it("offers locally only agents that can start, never an \"Auth unknown\" one", async () => {
		h.get.mockResolvedValue({ data: { status: "ok", project: { agent: "claude-code", config: {} } } });
		h.agentCatalog = { agents: [
			agentReadiness("claude-code", "Claude Code"),
			agentReadiness("deepseek-harness", "DeepSeek", { authentication: "unknown" }),
			agentReadiness("opencode-v2", "OpenCode", { authentication: "configured" }),
			agentReadiness("codex", "Codex", { installation: "unknown" }),
		] };
		render(<Wrap><Choices /></Wrap>);
		await waitFor(() => expect(screen.getAllByRole("listitem").map((item) => item.textContent).sort()).toEqual(["claude-code", "opencode-v2"]));
	});
});

describe("useTaskLaunch on the new chat page", () => {
	it.each([
		["dsh-project", "chat"], ["dsh-project", "tui"],
		["__standalone__", "chat"], ["__standalone__", "tui"],
	] as const)("offers DSH effort before starting %s in %s and preserves the selected route", async (projectId, mode) => {

		const model = '["litellm","deepseek-v4.1-flash"]';
		const disabled = '["litellm","glm-5.3-flash"]';
		localStorage.setItem("ao.thin.session-defaults.box-a", JSON.stringify({ harness: "deepseek-harness", model, mode: "", effort: "", approvalMode: "auto" }));
		try {
			h.agentCatalog = { agents: [agentReadiness("deepseek-harness", "DeepSeek")] };
			h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
				? { data: { defaultSessionMode: mode, chatHarnesses: ["deepseek-harness"], harnessDefaults: { "deepseek-harness": { disabledModels: [disabled] } } } }
				: path.includes("/models") ? { data: { agent: "deepseek-harness", selectionMode: "catalog", refreshRecommended: false, models: [
					{ id: disabled, label: "GLM 5.3 Flash", isDefault: true, efforts: ["low", "high"] },
					{ id: '["litellm","fast"]', label: "Fast", efforts: ["low"] },
					{ id: model, label: "DeepSeek V4.1 Flash", efforts: ["low", "medium", "high", "xhigh", "max"] },
				] } }
				: { data: { status: "ok", project: { id: projectId, config: { worker: { agent: "deepseek-harness", agentConfig: { model: '["litellm","fast"]' } } } } } });
			h.remotePost.mockImplementation(async (path: string) => path === "/api/v1/orchestrators/delegate"
				? { data: { workerId: "dsh-launch" } } : { data: { session: { id: "dsh-launch" } } });
			const created = vi.fn();
			render(<Wrap><TaskComposer projectId={projectId} hostId="box-a" onCreated={created} /></Wrap>);
			await userEvent.click(await screen.findByRole("button", { name: "Model" }));
			expect(screen.queryByRole("menuitem", { name: "GLM 5.3 Flash" })).not.toBeInTheDocument();
			await userEvent.click(screen.getByRole("menuitem", { name: "DeepSeek V4.1 Flash" }));
			expect(screen.getByRole("button", { name: "Session interface" })).toHaveTextContent(mode === "chat" ? "Chat UI" : "Terminal UI");
			await userEvent.click(await screen.findByRole("button", { name: "Effort" }));
			await userEvent.click(screen.getByRole("menuitemradio", { name: "Extra high" }));
			expect(screen.getByRole("button", { name: "Effort" })).toHaveTextContent("Extra high");
			fireEvent.change(task(), { target: { value: "Use the chosen local DeepSeek route" } });
			await waitForTaskReady();
			fireEvent.click(startTask());
			await waitFor(() => expect(created).toHaveBeenCalledWith("dsh-launch"));
			const path = projectId === "__standalone__" ? "/api/v1/sessions" : "/api/v1/orchestrators/delegate";
			expect(h.remotePost).toHaveBeenCalledWith(path, expect.objectContaining({ body: expect.objectContaining({ effort: "xhigh", model }) }));
			const body = h.remotePost.mock.calls.find(([url]) => url === path)?.[1].body;
			expect(body.model).not.toBe(disabled);
		} finally { vi.unstubAllEnvs(); localStorage.removeItem("ao.thin.session-defaults.box-a"); }
	});

	it.each([
		["project-interface", "chat", "tui"],
		["project-interface", "tui", "chat"],
		["__standalone__", "chat", "tui"],
		["__standalone__", "tui", "chat"],
	] as const)("starts %s in %s's alternative %s with the saved OpenCode approvals", async (projectId, defaultMode, chosenMode) => {

		localStorage.setItem("ao.thin.session-defaults.box-a", JSON.stringify({ harness: "opencode-v2", model: "local/deepseek", mode: "", effort: "", approvalMode: "bypass-permissions" }));
		try {
			h.agentCatalog = { agents: [agentReadiness("opencode-v2", "OpenCode")] };
			h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
				? { data: { defaultSessionMode: defaultMode, chatHarnesses: ["opencode-v2"] } }
				: path.includes("/models") ? { data: { agent: "opencode-v2", selectionMode: "catalog", refreshRecommended: false, models: [{ id: "local/deepseek", label: "DeepSeek", isDefault: true }] } }
				: { data: { status: "ok", project: { id: projectId, config: { worker: { agent: "opencode-v2", agentConfig: { model: "local/deepseek", permissions: "bypass-permissions" } } } } } });
			h.remotePost.mockImplementation(async (path: string) => path === "/api/v1/orchestrators/delegate"
				? { data: { workerId: "interface-choice" } }
				: { data: { session: { id: "interface-choice" } } });
			const created = vi.fn();
			render(<Wrap><TaskComposer projectId={projectId} hostId="box-a" onCreated={created} /></Wrap>);
			const picker = await screen.findByRole("button", { name: "Session interface" });
			await waitFor(() => expect(picker).toBeEnabled());
			expect(picker).toHaveTextContent(defaultMode === "chat" ? "Chat UI" : "Terminal UI");
			expect(screen.getByRole("button", { name: "Session approval" })).toHaveTextContent("Bypass permissions");
			fireEvent.change(task(), { target: { value: "Keep this prompt while choosing the interface" } });
			await userEvent.click(picker);
			await userEvent.click(screen.getByRole("menuitem", { name: chosenMode === "chat" ? "Chat UI" : "Terminal UI" }));
			expect(task()).toHaveValue("Keep this prompt while choosing the interface");
			expect(screen.getByRole("button", { name: "Session approval" })).toHaveTextContent("Bypass permissions");
			await userEvent.click(screen.getByRole("button", { name: "Session approval" }));
			await userEvent.click(screen.getByRole("menuitem", { name: "Auto" }));
			expect(screen.getByRole("button", { name: "Session approval" })).toHaveTextContent("Auto");
			await userEvent.click(screen.getByRole("button", { name: "Session approval" }));
			await userEvent.click(screen.getByRole("menuitem", { name: "Bypass permissions" }));
			await waitForTaskReady();
			fireEvent.click(startTask());
			await waitFor(() => expect(created).toHaveBeenCalledWith("interface-choice"));
			const path = projectId === "__standalone__" ? "/api/v1/sessions" : "/api/v1/orchestrators/delegate";
			expect(h.remotePost).toHaveBeenCalledWith(path, expect.objectContaining({ body: expect.objectContaining({ mode: chosenMode, approvalMode: "bypass-permissions" }) }));
			expect(h.post).not.toHaveBeenCalled();
		} finally { vi.unstubAllEnvs(); localStorage.removeItem("ao.thin.session-defaults.box-a"); }
	});

	it("disables Chat for a Terminal-only harness without changing the saved default", async () => {

		try {
			h.agentCatalog = { agents: [agentReadiness("opencode-v2", "OpenCode")] };
			h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
				? { data: { defaultSessionMode: "chat", chatHarnesses: [] } }
				: { data: { status: "ok", project: { id: "terminal-only", config: { worker: { agent: "opencode-v2" } } }, models: [], selectionMode: "text", allowCustom: true } });
			render(<Wrap><TaskComposer projectId="terminal-only" hostId="box-a" onCreated={vi.fn()} /></Wrap>);
			const picker = await screen.findByRole("button", { name: "Session interface" });
			await waitFor(() => expect(picker).toBeEnabled());
			expect(picker).toHaveTextContent("Terminal UI");
			await userEvent.click(picker);
			expect(screen.getByRole("menuitem", { name: "Chat UI" })).toHaveAttribute("aria-disabled", "true");
			expect(h.remotePost.mock.calls.some(([path]) => path === "/api/v1/sessions" || path === "/api/v1/orchestrators/delegate")).toBe(false);
		} finally { vi.unstubAllEnvs(); }
	});

	it.each([undefined, "parent-task"])("uses host session defaults after an explicit override with parent %s", async (taskParentId) => {

		localStorage.setItem("ao.thin.session-defaults.box-a", JSON.stringify({ harness: "opencode-v2", model: "local/deepseek", mode: "", effort: "80", approvalMode: "accept-edits" }));
		try {
			h.agentCatalog = { agents: [agentReadiness("codex", "Codex"), agentReadiness("opencode-v2", "OpenCode")] };
			h.remoteGet.mockImplementation(async (path: string) => path === "/api/v1/settings"
				? { data: { defaultSessionMode: "chat", chatHarnesses: ["codex", "opencode-v2"] } }
				: path.includes("/models") ? { data: { agent: "opencode-v2", selectionMode: "catalog", refreshRecommended: false, models: [{ id: "local/deepseek", label: "DeepSeek", isDefault: true, efforts: ["tiny", "80"], defaultEffort: "tiny" }] } }
				: { data: {} });
			h.remotePost.mockResolvedValue({ data: { session: { id: "standalone-defaults-test" } } });
			h.ensureTargetedReadiness.mockResolvedValue(h.agentCatalog);
			let launch!: ReturnType<typeof useTaskLaunch>;
			function Launcher() { launch = useTaskLaunch({ projectId: "__standalone__", hostId: "box-a", taskParentId, taskAgentName: "Helper" }); return launch.workflowControl ? <TaskWorkflowFields {...launch.workflowControl} /> : null; }
			const first = render(<Wrap><Launcher /></Wrap>);
			await waitFor(() => expect(launch.canSubmit).toBe(true));
			act(() => launch.switchAgent("codex", { model: "local/deepseek", effort: "tiny" }));
			await waitFor(() => expect(launch.canSubmit).toBe(true));
			await act(async () => { await launch.launch("One-off Codex choice", { interfaceMode: "chat" }); });
			expect(h.remotePost).toHaveBeenCalledWith("/api/v1/sessions", expect.objectContaining({ body: expect.objectContaining({ harness: "codex", effort: "tiny" }) }));
			first.unmount();
			render(<Wrap><Launcher /></Wrap>);
			await waitFor(() => expect(launch.canSubmit).toBe(true));
			expect(launch.agent.value).toBe("opencode-v2");
			expect(launch.turnSettings).toMatchObject({ model: "local/deepseek", reasoningEffort: "80", approvalMode: "accept-edits" });
			await act(async () => { await launch.launch("Verify the new session settings", { interfaceMode: "chat" }); });
			expect(h.remotePost).toHaveBeenCalledWith("/api/v1/sessions", expect.objectContaining({ body: expect.objectContaining({ harness: "opencode-v2", model: "local/deepseek", effort: "80", approvalMode: "accept-edits", mode: "chat" }) }));
		} finally { vi.unstubAllEnvs(); localStorage.removeItem("ao.thin.session-defaults.box-a"); }
	});

	function LoadError() {
		const task = useTaskLaunch({ projectId: "__standalone__" });
		return <p>{task.remoteLoadError ?? "ready"}</p>;
	}

	it.each(["UNSUPPORTED_MODEL", "AGENT_BINARY_NOT_FOUND", "BRANCH_CHECKED_OUT_ELSEWHERE", "AGENT_AUTH_REQUIRED"])(
		"preserves the typed %s refusal for New Chat delivery handling",
		async (code) => {
			const details = { source: "daemon" };
			h.post.mockImplementation(async (path: string) => path === "/api/v1/orchestrators/delegate"
				? { error: { code, message: "Daemon refused", details } }
				: { data: {} });
			let launch!: ReturnType<typeof useTaskLaunch>;
			function Launcher() {
				launch = useTaskLaunch({ projectId: "proj-1" });
				return launch.workflowControl ? <TaskWorkflowFields {...launch.workflowControl} /> : null;
			}
			render(<Wrap><Launcher /></Wrap>);
			await waitFor(() => expect(launch.canSubmit).toBe(true));
			let refusal: unknown;
			await act(async () => { refusal = await launch.launch("Fix the build").catch((error: unknown) => error); });
			expect(refusal).toMatchObject({ name: "TaskCreateError", code, details });
			expect(h.post).toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.anything());
		},
	);

	it("says at once that Scratchpad has no ready agent", async () => {
		h.agentCatalog = { agents: [agentReadiness("opencode-v2", "OpenCode", { authentication: "unauthorized" })] };
		render(<Wrap><LoadError /></Wrap>);
		await screen.findByText("No agent is ready. Set one up in Settings.");
	});

	it("reports no load error for Scratchpad once an agent is ready", async () => {
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		render(<Wrap><LoadError /></Wrap>);
		await screen.findByText("ready");
	});

	it("keeps the prepared worktree a send in flight will claim when the page goes away", async () => {
		h.agentCatalog = { agents: [agentReadiness("claude-code", "Claude Code")] };
		h.get.mockResolvedValue({ data: { status: "ok", project: { id: "proj-1", config: { worker: { agent: "claude-code" } } } } });
		h.delete.mockResolvedValue({});
		let created!: (value: unknown) => void;
		h.post.mockImplementation(async (path: string) => {
			if (path === "/api/v1/projects/{id}/tasks/prepare") return { data: { taskPreparation: "proj-1-7" } };
			if (path === "/api/v1/orchestrators/delegate") return new Promise((done) => { created = done; });
			return { data: {} };
		});
		// The readiness check before the create is the window in which the page can go away.
		let checked!: () => void;
		h.ensureTargetedReadiness.mockReturnValue(new Promise((done) => { checked = () => done({ agents: [] }); }));
		let task!: ReturnType<typeof useTaskLaunch>;
		function Launcher() {
			task = useTaskLaunch({ projectId: "proj-1" });
			return <><TaskWorkflowFields {...task.workflowControl!} /><p>{task.preparedSessionId || "unprepared"}{task.canSubmit ? " ready" : ""}</p></>;
		}
		const { unmount } = render(<Wrap><Launcher /></Wrap>);
		await screen.findByText("proj-1-7 ready");
		let launched!: Promise<string>;
		act(() => { launched = task.launch("Fix it"); });
		unmount();
		expect(h.delete).not.toHaveBeenCalled();

		await act(async () => { checked(); });
		await waitFor(() => expect(h.post).toHaveBeenCalledWith("/api/v1/orchestrators/delegate", expect.objectContaining({
			body: expect.objectContaining({ taskPreparation: "proj-1-7" }),
		})));
		await act(async () => {
			created({ data: { workerId: "proj-1-7" } });
			await launched;
		});
		// Answered, the send releases it as any send does.
		expect(h.delete).toHaveBeenCalledWith("/api/v1/task-preparations/{token}", { params: { path: { token: "proj-1-7" } } });
	});
});

describe("Chat launch permission capability boundary", () => {
	it.each(["proj-1", "__standalone__"])("uses the only available permission mode and preserves the chosen policy when switching back in %s", async (projectId) => {
		h.get.mockImplementation(async (path: string) => {
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex", "deepseek-harness"], agent: "codex" } };
			if (path.includes("/models")) return { data: { models: [], allowCustom: true, selectionMode: "text" } };
			return { data: { status: "ok", project: { id: "proj-1", config: { worker: { agent: "codex", agentConfig: { permissions: "auto" } } } } } };
		});
		h.post.mockResolvedValue({ data: { session: { id: "standalone-1" }, workerId: "proj-1-1" } });
		let task!: ReturnType<typeof useTaskLaunch>;
		function Launcher() { task = useTaskLaunch({ projectId }); return task.workflowControl ? <TaskWorkflowFields {...task.workflowControl} /> : null; }
		render(<Wrap><Launcher /></Wrap>);
		await waitFor(() => expect(task.canSubmit).toBe(true));
		act(() => task.switchAgent("codex"));
		act(() => task.chooseTurnSettings({ ...task.turnSettings, approvalMode: "accept-edits" }));
		expect(task.turnSettings.approvalMode).toBe("accept-edits");
		const path = projectId === "__standalone__" ? "/api/v1/sessions" : "/api/v1/orchestrators/delegate";
		await waitFor(()=>expect(task.canSubmit).toBe(true));
  await act(async () => { await task.launch("supported permissions"); });
		expect(h.post).toHaveBeenCalledWith(path, expect.objectContaining({ body: expect.objectContaining({ approvalMode: "accept-edits" }) }));
		act(() => task.switchAgent("deepseek-harness"));
		await waitFor(() => expect(task.agent.value).toBe("deepseek-harness"));
		expect(task.approvalModes).toEqual(["default"]);
		expect(task.turnSettings.approvalMode).toBe("default");
		expect(task.launchSnapshot().approvalMode).toBe("default");
		await waitFor(()=>expect(task.canSubmit).toBe(true));
  await act(async () => { await task.launch("hello"); });
		expect(h.post).toHaveBeenCalledWith(path, expect.objectContaining({ body: expect.objectContaining({ approvalMode: "default" }) }));
		act(() => task.switchAgent("codex"));
		await waitFor(() => expect(task.agent.value).toBe("codex"));
		expect(task.approvalModes).toContain("auto");
		expect(task.turnSettings.approvalMode).toBe("accept-edits");
		act(() => task.chooseTurnSettings({ ...task.turnSettings, approvalMode: "auto" }));
		await waitFor(()=>expect(task.canSubmit).toBe(true));
  await act(async () => { await task.launch("back on auto"); });
		expect(h.post).toHaveBeenCalledWith(path, expect.objectContaining({ body: expect.objectContaining({ approvalMode: "auto" }) }));
	});
});

describe("Chat launch permission discovery recovery", () => {
	it.each(["omitted agent", "failed request"])("keeps the terminal retry reachable after %s", async (discovery) => {
		h.realPermissionDiscovery = true;
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		let answerPermissions!: (value: unknown) => void;
		h.get.mockImplementation(async (path: string) => {
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex"] } };
			if (path === "/api/v1/agents/chat/permission-modes") return new Promise((resolve) => { answerPermissions = resolve; });
			if (path.includes("/models")) return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			return { data: { status: "ok", project: { agent: "codex", config: {} } } };
		});
		const delegate = vi.fn(async (options: { body: { mode?: string } }) => options.body.mode === "tui"
			? { data: { workerId: "terminal-recovery" } }
			: { error: { code: "CHAT_DRIVER_INCOMPATIBLE", message: "Codex Chat needs a newer agent version." } });
		h.post.mockImplementation(async (path: string, options) => path === "/api/v1/orchestrators/delegate" ? delegate(options) : { data: {} });
		const onCreated = vi.fn();
		render(<Wrap><TaskComposer projectId="proj-1" onCreated={onCreated} /></Wrap>);
		await waitFor(() => expect(answerPermissions).toEqual(expect.any(Function)));
		fireEvent.change(task(), { target: { value: "Recover this launch" } });
		expect(startTask()).toBeDisabled();
		expect(delegate).not.toHaveBeenCalled();
		await act(async () => { answerPermissions(discovery === "omitted agent"
			? { data: { agents: [] } }
			: { error: { message: "Permission discovery temporarily unavailable" } }); });
		await waitFor(() => expect(startTask()).toBeEnabled());
		fireEvent.click(startTask());
		await screen.findByText("Codex Chat needs a newer agent version.");
		fireEvent.click(await screen.findByRole("button", { name: "Create as Terminal UI" }));
		await waitFor(() => expect(onCreated).toHaveBeenCalledWith("terminal-recovery"));
		expect(delegate).toHaveBeenCalledTimes(2);
		expect(delegate.mock.calls[0][0].body.mode).toBeUndefined();
		expect(delegate.mock.calls[1][0].body.mode).toBe("tui");
	});
});

describe("saved workflow creation", () => {
 const types = ["implementation","planning","pr_review"].map(type=>({type,workflowRefs:type==="implementation"?["ao.implementation@1"]:[],eligibility:{autoMerge:type==="implementation",requestedPrReview:type==="pr_review"}}));
 function setupTypes(catalogue = types) {
  const previous=h.get.getMockImplementation();
  h.get.mockImplementation(async(path:string,...args:unknown[])=>path==="/api/v1/task-types"?{data:{types:catalogue}}:previous?.(path,...args));
  h.post.mockResolvedValue({data:{workerId:"created"}});
  h.remoteGet.mockImplementation(async (path: string) => path.endsWith("/workflows") ? {data:{
   launchChecks:true, launchInputs:true, delegateReaderKeys:true,
   definitions:catalogue.flatMap(entry=>entry.workflowRefs.map(ref=>({ref,published:true,taskType:entry.type}))),
  }} : h.get(path));
  h.remotePost.mockImplementation(h.post);
 }
 it("initialises the exact workflow from the library without dispatch or automatic reselection", async () => {
  setupTypes([{ ...types[0],workflowRefs:["team.design@9","team.design@12"] }]);
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({hostId:"box-a",projectId:"proj-1",initialWorkflow:{taskType:"implementation",workflowRef:"team.design@9"}});return null;}
  render(<Wrap><Launcher/></Wrap>);
  expect(task.canSubmit).toBe(false);
  await expect(task.launch("too early")).rejects.toThrow(/workflow preview/);
  act(()=>task.workflowControl!.onValidityChange(true));
  expect(task.canSubmit).toBe(false);
  act(()=>task.workflowControl!.onValidityChange(true, undefined, false, "checked"));
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  expect(task.launchSnapshot().workflowRef).toBe("team.design@9");
  expect(delegated()).toHaveLength(0);
 });
 it("pins the opted-in revision on project launch and replay without changing merge consent",async()=>{
  setupTypes();
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({hostId:"box-a",projectId:"proj-1"});return null;}
  render(<Wrap><Launcher/></Wrap>);
  act(()=>task.autoMerge!.onChange(true));
  act(()=>task.workflowControl!.onChange({workflowRef:"ao.implementation@1"}));
  act(()=>task.workflowControl!.onValidityChange(true, undefined, false, "original"));
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  const saved=task.launchSnapshot();
  await act(async()=>{await task.launch("Implement");});
  expect(delegated().at(-1)).toMatchObject({workflowRef:"ao.implementation@1",workflowReaderKey:"original",autoMerge:true});
  act(()=>task.workflowControl!.onChange({workflowRef:undefined}));
  await act(async()=>{await task.launch("Default");});
  expect(delegated().at(-1)).toMatchObject({workflowRef:"ao.implementation@1",workflowReaderKey:"original"});
  act(()=>task.workflowControl!.onValidityChange(true, undefined, false, "different"));
  await act(async()=>{await task.launch("Retry",{replay:saved});});
  expect(delegated().at(-1)).toMatchObject({workflowRef:"ao.implementation@1",workflowReaderKey:"original",autoMerge:true});
 });
 it.each([false, true])("never replays a project launch on an unsupported or replaced connection (replaced %s)",async replaced=>{
  setupTypes();
  const previous = h.remoteGet.getMockImplementation();
  h.remoteGet.mockImplementation(async (path: string) => path.endsWith("/workflows") ? {data:{
   launchChecks:true, launchInputs:true, delegateReaderKeys:replaced || undefined, definitions:[{ref:"ao.implementation@1",taskType:"implementation",published:true}],
  }} : previous?.(path));
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({hostId:"box-a",projectId:"proj-1"});return null;}
  render(<Wrap><Launcher/></Wrap>);
  await waitFor(()=>expect(task.canRetryPending).toBe(true));
  if (replaced) h.connectionRevision++;
  await act(async()=>{await expect(task.launch("Retry",{retryPending:true,clientRequestId:"pending",
   replay:{workflowRef:"ao.implementation@1",workflowReaderKey:"reviewed"}})).rejects.toThrow(/Update AO.*reconnect/);});
  expect(delegated()).toHaveLength(0);
 });
 it("includes the panel choice in the direct launch and replay only",async()=>{
  const workflowRef="team.design-first@2";
  setupTypes([{...types[0],workflowRefs:[workflowRef]}]);
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({hostId:"box-a",projectId:"proj-1"});return null;}
  render(<Wrap><Launcher/></Wrap>);
  const picked={workflowRef,workflowPanelKey:"verified",workflowPublisher:{id:7,login:"owner"}};
  act(()=>{task.autoMerge!.onChange(true); task.workflowControl!.onChange(picked); task.workflowControl!.onValidityChange(true, undefined, true, "reviewed");});
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  const replay=task.launchSnapshot();
  await act(async()=>{await task.launch("Run");});
  expect(delegated().at(-1)).toMatchObject({...picked,autoMerge:true});
  act(()=>task.workflowControl!.onChange({}));
  await act(async()=>{await task.launch("Ordinary");});
  expect(delegated().at(-1)).not.toHaveProperty("workflowPanelKey");
  expect(delegated().at(-1)).not.toHaveProperty("workflowPublisher");
  act(()=>task.workflowControl!.onValidityChange(false));
  expect(task.canSubmit).toBe(false);
  expect(task.workflowPreviewReady).toBe(false);
  expect(task.canRetryPending).toBe(true);
  await act(async()=>{await task.launch("Run",{replay, retryPending:true, clientRequestId:"panel-retry"});});
  expect(delegated().at(-1)).toMatchObject({...picked,clientRequestId:"panel-retry"});
 });
 it("blocks a PR Review draft with a target when the host omits PR Review",async()=>{
  setupTypes(types.filter(option=>option.type!=="pr_review"));
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({projectId:"proj-1"});return task.workflowControl ? <TaskWorkflowFields {...task.workflowControl} /> : null;}
  render(<Wrap><Launcher/></Wrap>);
  act(()=>task.workflowControl!.onChange({taskType:"planning"}));
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  act(()=>task.workflowControl!.onChange({taskType:"pr_review",review:{pr:"7",publish:true}}));
  expect(task.canSubmit).toBe(false);
  await act(async()=>{await expect(task.launch("Review races")).rejects.toThrow("supported task type");});
  expect(delegated()).toHaveLength(0);
 });
 it("switches workflows without leaking automation, output or review targets and replays the saved choice",async()=>{
  setupTypes();
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher(){task=useTaskLaunch({projectId:"proj-1"});return task.workflowControl ? <TaskWorkflowFields {...task.workflowControl} /> : null;}
  render(<Wrap><Launcher/></Wrap>);
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  act(()=>task.autoMerge!.onChange(true));
  act(()=>task.workflowControl!.onChange({taskType:"planning",requestedOutput:"plan"}));
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  const saved=task.launchSnapshot();
  await act(async()=>{await task.launch("Write a plan");});
  expect(delegated().at(-1)).toMatchObject({taskType:"planning",requestedOutput:"plan",autoMerge:false});
  act(()=>task.workflowControl!.onChange({taskType:"pr_review",review:{pr:"7",publish:false,autoArchiveOnMerge:true}}));
  await act(async()=>{await task.launch("Review races");});
  expect(delegated().at(-1)).toMatchObject({taskType:"pr_review",review:{pr:"7",publish:false,autoArchiveOnMerge:true,reviewer:expect.objectContaining({harness:expect.any(String)})},autoMerge:false});
  expect(delegated().at(-1)).not.toHaveProperty("requestedOutput");
  act(()=>task.workflowControl!.onChange({taskType:"implementation"}));
  await act(async()=>{await task.launch("Retry the plan",{replay:saved});});
  expect(delegated().at(-1)).toMatchObject({taskType:"planning",requestedOutput:"plan",autoMerge:false});
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  await act(async()=>{await task.launch("Implement");});
  expect(delegated().at(-1)).not.toHaveProperty("review");
  expect(delegated().at(-1)).not.toHaveProperty("requestedOutput");
 });
 it("offers accessible type and output controls and disables targetless review",async()=>{
  setupTypes();
  render(<Wrap><TaskComposer projectId="proj-1" onCreated={vi.fn()}/></Wrap>);
  const user=userEvent.setup();
  await waitFor(()=>expect(screen.getByRole("option",{name:"Planning"})).toBeEnabled());
  await user.selectOptions(screen.getByRole("combobox",{name:"Task type"}),"planning");
  expect(screen.getByRole("combobox",{name:"Expected output"})).toBeVisible();
  expect(screen.queryByRole("checkbox",{name:"Auto Merge PRs"})).not.toBeInTheDocument();
  await user.selectOptions(screen.getByRole("combobox",{name:"Task type"}),"pr_review");
  expect(screen.getByRole("textbox",{name:"Target PR"})).toBeRequired();
  expect(screen.getByRole("checkbox",{name:"Auto-archive on merge"})).toBeChecked();
  expect(startTask()).toBeDisabled();
 });
 it("blocks specialized replay when the catalogue is unavailable and leaves task agents without a picker",async()=>{
  let task!:ReturnType<typeof useTaskLaunch>;
  function Launcher({parent}:{parent?:string}){task=useTaskLaunch({projectId:"proj-1",taskParentId:parent});return task.workflowControl ? <TaskWorkflowFields {...task.workflowControl} /> : null;}
  const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
  const view=render(<Wrap queryClient={cache}><Launcher/></Wrap>);
  await waitFor(()=>expect(task.canSubmit).toBe(true));
  await act(async()=>{await expect(task.launch("Plan",{replay:{taskType:"planning"}})).rejects.toThrow("supported task type");});
  expect(delegated()).toHaveLength(0);
  view.rerender(<Wrap queryClient={cache}><Launcher parent="parent"/></Wrap>);
  expect(task.workflowControl).toBeUndefined();
 });
});

it("clears workflow drafts when switching hosts and projects",async()=>{
 h.connectedHostIds=["box-a","box-b"];
 h.remoteGet.mockImplementation(async(path:string)=>{
  if(path==="/api/v1/task-types")return {data:{types:[{type:"planning",eligibility:{}},{type:"pr_review",eligibility:{requestedPrReview:true}}]}};
  if(path==="/api/v1/settings")return {data:{defaultSessionMode:"chat",chatHarnesses:["codex"]}};
  if(path.includes("/models"))return {data:{models:[],allowCustom:true,selectionMode:"text"}};
  return {data:{status:"ok",project:{id:"proj-1",config:{worker:{agent:"codex"}}}}};
 });
 h.remotePost.mockResolvedValue({data:{workerId:"created"}});
 let current!:ReturnType<typeof useTaskLaunch>;
 function Launcher({host,project}:{host:string;project:string}){current=useTaskLaunch({projectId:project,hostId:host});return current.workflowControl ? <TaskWorkflowFields {...current.workflowControl} /> : null;}
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 const view=render(<Wrap queryClient={cache}><Launcher host="box-a" project="proj-1"/></Wrap>);
 await waitFor(()=>expect(current.canSubmit).toBe(true));
 act(()=>current.workflowControl!.onChange({taskType:"planning",requestedOutput:"plan"}));
 view.rerender(<Wrap queryClient={cache}><Launcher host="box-b" project="proj-1"/></Wrap>);
 await waitFor(()=>expect(current.canSubmit).toBe(true));
 expect(current.launchSnapshot().taskType).toBeUndefined();
 act(()=>current.workflowControl!.onChange({taskType:"pr_review",review:{pr:"7",publish:false}}));
 view.rerender(<Wrap queryClient={cache}><Launcher host="box-b" project="proj-2"/></Wrap>);
 await waitFor(()=>expect(current.canSubmit).toBe(true));
 expect(current.launchSnapshot().review).toBeUndefined();
 await act(async()=>{await current.launch("Implement");});
 const body=h.remotePost.mock.calls.find(([path])=>path==="/api/v1/orchestrators/delegate")![1].body;
 expect(body).not.toHaveProperty("taskType");expect(body).not.toHaveProperty("review");expect(body).not.toHaveProperty("requestedOutput");
});

it("defers related membership until launch and replays the same group on a fresh root",async()=>{
 h.agentCatalog={agents:[agentReadiness("codex","Codex")]};
 const group={id:"release",revision:3};
 h.remoteGet.mockImplementation(async(path:string)=>{
  if(path.endsWith("/task-groups"))return {data:{groups:[{...group,projectId:"project-a",name:"Release"}]}};
  if(path.includes("/models"))return {data:{agent:"codex",selectionMode:"text",models:[],allowCustom:true}};
  if(path==="/api/v1/settings")return {data:{defaultSessionMode:"chat",chatHarnesses:["codex"]}};
  return {data:{status:"ok",project:{id:"project-a",config:{worker:{agent:"codex"}}}}};
 });
 h.remotePost.mockImplementation(async(path:string)=>path.endsWith("/delegate")?{data:{workerId:"fresh"}}:{data:{}});
 let launch!:ReturnType<typeof useTaskLaunch>;
 const related={projectId:"project-a",hostId:"box-a",sourceId:"old",sourceRevision:2,draftId:"new"};
 function Harness({projectId}:{projectId:string}){
  launch=useTaskLaunch({projectId,hostId:"box-a",related});return launch.workflowControl ? <TaskWorkflowFields {...launch.workflowControl} /> : null;
 }
 const {rerender}=render(<Wrap><Harness projectId="project-a"/></Wrap>);
 await waitFor(()=>expect(launch.canSubmit).toBe(true));
 act(()=>{launch.groupControl?.onChange(group);});
 const replay=launch.launchSnapshot();
 expect(replay.taskGroup).toEqual({group,includeTaskId:"old",includeTaskRevision:2});
 expect(h.remotePost.mock.calls.filter(([path])=>path.endsWith("/delegate"))).toHaveLength(0);
 act(()=>{launch.groupControl?.onChange({id:"different",revision:2});});
 await act(async()=>{await launch.launch("New brief",{clientRequestId:"retry",replay});});
 const body=h.remotePost.mock.calls.find(([path])=>path.endsWith("/delegate"))![1].body;
 expect(body).toMatchObject({clientRequestId:"retry",taskGroup:replay.taskGroup,brief:"New brief"});
 for(const key of ["branch","baseBranch","taskParentId","parentSessionId","attachments"])expect(body).not.toHaveProperty(key);
 rerender(<Wrap><Harness projectId="other"/></Wrap>);
 expect(launch.launchSnapshot().taskGroup).toBeUndefined();
});

describe("New Chat options", () => {
	const group = { id: "release", revision: 3, projectId: "project-a", name: "Release" };
	let projectAgent: string;
	beforeEach(() => {
		projectAgent = "codex";
		h.remotePost.mockResolvedValue({ data: {} });
		h.remoteGet.mockImplementation(async (path: string) => {
			if (path.endsWith("/task-groups")) return { data: { groups: [group] } };
			if (path.endsWith("/task-types")) return { data: { types: [{ type: "implementation" }, { type: "planning" }] } };
			if (path.includes("/models")) return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex"], memoryDirectory: "/memory" } };
			return { data: { status: "ok", project: { id: group.projectId, config: { worker: { agent: projectAgent } } } } };
		});
	});
	let launch!: ReturnType<typeof useTaskLaunch>;
	function Harness({ replay }: { replay?: LaunchReplay }) {
		launch = useTaskLaunch({ projectId: group.projectId, hostId: "box-a" });
		return <NewChatTray task={launch} frozen={Boolean(replay)} replay={replay}>Project</NewChatTray>;
	}
	it("starts expanded, keeps launch settings and exposes blocking edits and group conflicts", async () => {
		const user = userEvent.setup();
		const cache = new QueryClient();
		render(<Wrap queryClient={cache}><Harness /></Wrap>);
		await waitFor(() => expect(launch.canSubmit).toBe(true));
		const options = screen.getByRole("button", { name: "Options" });
		expect(options).toHaveAttribute("aria-expanded", "true");
		expect(screen.getByRole("button", { name: "Task type" })).toHaveTextContent("Implementation");
		expect(screen.getByRole("button", { name: "Session interface" })).toHaveTextContent("Chat UI");

		await user.click(screen.getByRole("checkbox", { name: "Use memories" }));
		await user.click(screen.getByRole("checkbox", { name: "Auto Merge PRs" }));
		await user.click(screen.getByRole("checkbox", { name: "Unlimited" }));
		const cost = screen.getByLabelText("Maximum task cost (USD)");
		await user.clear(cost);
		expect(screen.getByRole("alert")).toBeVisible();
		expect(options).toBeDisabled();
		await user.type(cost, "0");
		await user.click(screen.getByRole("button", { name: "Create group" }));
		expect(options).toBeDisabled();
		await user.click(screen.getByRole("button", { name: "Cancel" }));
		await user.selectOptions(screen.getByRole("combobox", { name: "Task group" }), group.id);
		options.focus();
		await user.keyboard("{Enter}");
		expect(options).toHaveAttribute("aria-expanded", "false");
		expect(screen.queryByRole("checkbox")).toBeNull();
		expect(screen.queryByRole("combobox")).toBeNull();
		expect(screen.getByText("Auto Merge on · $0 max · Memories off · Group: Release")).toBeVisible();
		expect(launch.launchSnapshot()).toMatchObject({
			useMemories: false, autoMerge: true, maxCostUsd: 0, taskGroup: { group: { id: group.id, revision: 3 } },
		});

		cache.setQueryData(["task-groups", "box-a", group.projectId], [{ ...group, revision: 4 }]);
		expect(await screen.findByRole("button", { name: "Use current group" })).toBeVisible();
		expect(options).toHaveAttribute("aria-expanded", "true");
		expect(cost).toHaveValue("0");
	});

	it.each([
		["codex", "claude-code", false],
		["claude-code", "codex", true],
	] as const)("with %s as the project default, uses the saved %s agent for retry memory controls", async (defaultAgent, agent, showMemories) => {
		projectAgent = defaultAgent;
		render(<Wrap><Harness replay={{ agent, useMemories: false }} /></Wrap>);
		await waitFor(() => expect(launch.memories).toMatchObject({ harness: defaultAgent, directory: "/memory" }));
		const checkbox = screen.queryByRole("checkbox", { name: "Use memories" });
		if (showMemories) {
			expect(checkbox).toBeDisabled();
			expect(checkbox).not.toBeChecked();
		} else {
			expect(checkbox).toBeNull();
		}
		await userEvent.click(screen.getByRole("button", { name: "Options" }));
		expect(Boolean(screen.queryByText("Memories off"))).toBe(showMemories);
	});

	it("shows the saved choices during a retry", async () => {
		const replay = { maxCostUsd: 25, useMemories: false, autoMerge: true, taskGroup: { group } };
		render(<Wrap><Harness replay={replay} /></Wrap>);
		await waitFor(() => expect(launch.canSubmit).toBe(true));
		expect(screen.getByRole("button", { name: "Options" })).toHaveAttribute("aria-expanded", "true");
		expect(screen.getByRole("combobox", { name: "Task group" })).toHaveValue(group.id);
		expect(screen.getByLabelText("Maximum task cost (USD)")).toHaveValue("25");
		expect(screen.getByRole("checkbox", { name: "Auto Merge PRs" })).toBeChecked();
		expect(screen.getByRole("checkbox", { name: "Use memories" })).not.toBeChecked();
		for (const checkbox of screen.getAllByRole("checkbox")) expect(checkbox).toBeDisabled();
	});
});

describe("related launch recovery", () => {
	const group = { id: "release", revision: 3, projectId: "project-a", name: "Release" };
	const other = { ...group, id: "plan", name: "Plan" };
	const related = { hostId: "box-a", projectId: group.projectId, sourceId: "old", sourceRevision: 2, draftId: "draft" };
	let launch: ReturnType<typeof useTaskLaunch>;
	let currentGroup: string | undefined;
	let sourceStatus: number | undefined;
	const delegates = () => h.remotePost.mock.calls.filter(([path]) => path.endsWith("/delegate"));
	beforeEach(async () => {
		currentGroup = undefined;
		sourceStatus = undefined;
		h.agentCatalog = { agents: [agentReadiness("codex", "Codex")] };
		h.remoteGet.mockImplementation(async (path: string) => {
			if (path.endsWith("/task-groups")) {
				return { data: { groups: [group, other] } };
			}
			if (path === "/api/v1/sessions/{sessionId}" && sourceStatus) {
				return { error: { message: "Unavailable" }, response: { status: sourceStatus } };
			}
			if (path === "/api/v1/sessions/{sessionId}") return { data: { session: {
				id: "old", projectId: group.projectId, kind: "worker", taskGroupId: currentGroup, taskGroupRevision: 4,
			} } };
			if (path.includes("/models")) return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
			if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex"] } };
			return { data: { status: "ok", project: { id: group.projectId, config: { worker: { agent: "codex" } } } } };
		});
		h.remotePost.mockImplementation(async (path: string) => path.endsWith("/delegate")
			? { error: { code: "TASK_GROUP_CHANGED", message: "changed" }, response: { status: 409 } }
			: { data: { taskPreparation: "token" } });
		function Harness() {
			launch = useTaskLaunch({ projectId: group.projectId, hostId: "box-a", related });
			return <><TaskWorkflowFields {...launch.workflowControl!} />{launch.groupControl && <TaskGroupPicker {...launch.groupControl} disabled={launch.isSubmitting} />}</>;
		}
		render(<Wrap><Harness /></Wrap>);
		await screen.findByRole("option", { name: "Release" });
		await userEvent.selectOptions(await screen.findByRole("combobox", { name: "Task group" }), group.id);
		await waitFor(() => expect(launch.canSubmit).toBe(true));
	});
	it("never replaces a pinned selection on a refused retry of an uncertain POST", async () => {
		const replay = launch.launchSnapshot();
		const options = { clientRequestId: "same-request", replay, retryPending: true };
		await act(async () => {
			await expect(launch.launch("Brief", options)).rejects.toMatchObject({ code: "TASK_GROUP_CHANGED" });
		});
		expect(h.remoteGet.mock.calls.some(([path]) => path === "/api/v1/sessions/{sessionId}")).toBe(false);
		expect(screen.queryByRole("button", { name: "Use current group" })).toBeNull();
		h.remotePost.mockResolvedValue({ data: { workerId: "created" } });
		await act(async () => { await launch.launch("Brief", options); });
		expect(delegates()[1]).toEqual(delegates()[0]);
	});

	it("requires explicit consent to continue without a deleted source and keeps the prepared draft", async () => {
		const brief = "Review .ao/attachments/plan.txt";
		const replay = launch.launchSnapshot();
		sourceStatus = 404;
		await act(async () => {
			await expect(launch.launch(brief, { replay })).rejects.toMatchObject({ code: "TASK_GROUP_CHANGED" });
		});
		expect(launch.canSubmit).toBe(false);
		expect(screen.getByRole("combobox", {name:"Task group"})).toBeDisabled();
		expect(delegates()).toHaveLength(1);
		expect(replay.taskGroup?.includeTaskId).toBe("old");
		await userEvent.click(screen.getByRole("button", { name: "Continue without old" }));
		await waitFor(() => expect(launch.canSubmit).toBe(true));
		expect(delegates()).toHaveLength(1);
		expect(screen.getByRole("combobox", {name:"Task group"})).toHaveValue(group.id);
		h.remotePost.mockResolvedValue({ data: { workerId: "new" } });
		await act(async () => { await launch.launch(brief); });
		const request = delegates()[1][1].body;
		expect(request).toMatchObject({ brief, taskPreparation: "token" });
		expect(request.taskGroup).toEqual({ group: { id: group.id, revision: group.revision } });
	});

	it("does not offer to drop a source after a transient lookup failure", async () => {
		sourceStatus = 500;
		await act(async () => {
			await expect(launch.launch("Brief")).rejects.toMatchObject({ code: "TASK_GROUP_CHANGED" });
		});
		expect(screen.queryByRole("button", { name: "Continue without old" })).toBeNull();
		expect(launch.launchSnapshot().taskGroup?.includeTaskId).toBe("old");
	});

	it.each([undefined, "plan"])("confirms the refreshed source relationship (%s) before resubmitting", async (id) => {
		currentGroup = id;
		const snapshot = launch.launchSnapshot();
		await act(async () => {
			await expect(launch.launch("Brief", { replay: snapshot })).rejects.toMatchObject({ code: "TASK_GROUP_CHANGED" });
		});
		expect(launch.canSubmit).toBe(false);
		expect(screen.getByRole("combobox", {name:"Task group"})).toHaveValue(id ?? group.id);
		await userEvent.click(screen.getByRole("button", { name: "Use current group" }));
		await waitFor(() => expect(launch.canSubmit).toBe(true));
		h.remotePost.mockResolvedValue({ data: { workerId: "new" } });
		await act(async () => { await launch.launch("Brief"); });
		const body = delegates()[1][1].body;
		expect(body).toMatchObject({ brief: "Brief", taskPreparation: "token" });
		expect(body.taskGroup).toEqual(id ? { group: { id, revision: 3 } } : {
			group: { id: group.id, revision: 3 }, includeTaskId: "old", includeTaskRevision: 4,
		});
		expect(snapshot.taskGroup?.includeTaskRevision).toBe(2);
	});
});

it("rechecks changed Planning readers without resending the project brief or documents", async () => {
	const definition = { ref: "lab.research-brief@3", published: true, taskType: "planning", revision: 3 };
	const previous = h.get.getMockImplementation();
	h.remoteGet.mockImplementation(async (path: string) => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }, { type: "implementation" }] } };
		if (path.endsWith("/workflows")) return { data: { definitions: [definition], launchChecks: true, launchInputs: true, delegateReaderKeys: true } };
		return previous?.(path);
	});
	let account = "original";
	const delegate = vi.fn((body) => body.workflowReaderKey === account ? { data: { workerId: "study" } } :
		{ error: { code: "TASK_CHANGED", message: "Readers changed" }, response: { status: 409 } });
	h.remotePost.mockImplementation(async (path, { body }) => {
		if (path.endsWith("/workflows")) return { data: { definition, readerKey: account, width: 1, maxTurns: 1 } };
		return path.endsWith("/delegate") ? delegate(body) : { data: {} };
	});
	const user = userEvent.setup();
	const created = vi.fn();
	render(<Wrap><TaskComposer hostId="box-a" projectId="project" onCreated={created} /></Wrap>);
	await waitFor(() => expect(screen.getByRole("option", { name: "Planning" })).toBeEnabled());
	await user.selectOptions(screen.getByLabelText("Task type"), "planning");
	fireEvent.change(task(), { target: { value: "Compare sources" } });
	const upload = document.querySelector('input[type="file"]') as HTMLInputElement;
	await user.upload(upload, ["a", "b"].map(name => new File([name], name + ".txt", { type: "text/plain" })));
	await pickWorkflow(user, await screen.findByRole("button", { name: "Workflow" }), definition.ref);
	await waitForTaskReady();
	account = "replacement";
	await user.click(startTask());
	await screen.findByText(/Review the workflow readers before starting again/);
	expect(created).not.toHaveBeenCalled();
	expect(task()).toHaveValue("Compare sources");
	await waitForTaskReady();
	expect(delegate).toHaveBeenCalledTimes(1);
	expect(delegate.mock.calls[0][0].workflowReaderKey).toBe("original");
	expect(delegate.mock.calls[0][0].attachments).toHaveLength(2);
	await user.click(startTask());
	await waitFor(() => expect(created).toHaveBeenCalledWith("study"));
	expect(delegate.mock.calls[1][0]).toMatchObject({ workflowReaderKey: "replacement", attachments: delegate.mock.calls[0][0].attachments });
	expect(delegate.mock.calls[1][0].clientRequestId).not.toBe(delegate.mock.calls[0][0].clientRequestId);
});

it.skipIf(!process.env.AO_WORKFLOW_TEST_INSPECTIONS).each([false, true])("launches the exact published Planning copy from engine inspections with the original question, documents %s", async documents => {
	const data = JSON.parse(readFileSync(join(process.env.AO_WORKFLOW_TEST_INSPECTIONS!, "research-catalogue.json"), "utf8"));
	const [files, open] = data.definitions;
	const question = "How could Agent Orchestrator support its desktop experience on foldable Android phones? Compare options, risks and next steps.";
	h.remoteGet.mockImplementation(async (path: string) => {
		if (path.endsWith("/task-types")) return { data: { types: [{ type: "planning" }, { type: "implementation" }] } };
		if (path.endsWith("/workflows")) return { data: { ...data, templates: fixtureTemplates, launchChecks: true, launchInputs: true, delegateReaderKeys: true } };
		if (path.includes("/models")) return { data: { agent: "codex", selectionMode: "text", models: [], allowCustom: true } };
		if (path === "/api/v1/settings") return { data: { defaultSessionMode: "chat", chatHarnesses: ["codex"] } };
		return { data: { status: "ok", project: { id: "project", config: { worker: { agent: "codex" } } } } };
	});
	h.remotePost.mockImplementation(async (path, { body }) => path.endsWith("/workflows") ?
		{ data: data.previews[body.definition.ref] } : { data: { workerId: "study" } });
	const user = userEvent.setup();
	const created = vi.fn();
	render(<Wrap><TaskComposer hostId="box-a" projectId="project" onCreated={created} /></Wrap>);
	await waitFor(() => expect(screen.getByRole("option", { name: "Planning" })).toBeEnabled());
	await user.selectOptions(screen.getByLabelText("Task type"), "planning");
	fireEvent.change(task(), { target: { value: question } });
	const picker = await screen.findByRole("button", { name: "Workflow" });
	await pickWorkflow(user, picker, files.ref);
	await screen.findByText("Attach 1 more file.");
	expect(picker).toHaveTextContent("Research");
	expect(startTask()).toBeDisabled();
	await user.click(picker);
	expect(screen.queryByRole("button", { name: /Open research/ })).toBeNull();
	expect(screen.getByRole("button", { name: /^Device study/ })).toHaveTextContent("Files optional");
	expect(screen.getByRole("button", { name: /Research.*Project/ })).toHaveTextContent("At least one file required");
	await user.click(screen.getAllByText(/Agent settings/)[0]);
	expect(screen.getByText("Technical researcher")).toBeVisible();
	expect(screen.getByText("codex · default · high")).toBeVisible();
	await user.keyboard("{Escape}");
	if (documents) {
		const upload = document.querySelector('input[type="file"]') as HTMLInputElement;
		fireEvent.change(upload, { target: { files: ["first", "second"].map(name => new File([name], name + ".txt", { type: "text/plain" })) } });
	} else {
		await user.click(screen.getByRole("button", { name: /Use Device study/ }));
	}
	await waitFor(() => expect(startTask()).toBeEnabled());
	expect(task()).toHaveValue(question);
	await user.click(startTask());
	await waitFor(() => expect(created).toHaveBeenCalledWith("study"));
	const launches = h.remotePost.mock.calls.filter(([path]) => path.endsWith("/delegate"));
	expect(launches).toHaveLength(1);
	expect(launches[0][1].body).toMatchObject({ taskType: "planning", workflowRef: documents ? files.ref : open.ref, workflowReaderKey: data.previews[documents ? files.ref : open.ref].readerKey, brief: question, autoMerge: false });
	if (documents) expect(launches[0][1].body.attachments).toHaveLength(2);
	else expect(launches[0][1].body).not.toHaveProperty("attachments");
});
