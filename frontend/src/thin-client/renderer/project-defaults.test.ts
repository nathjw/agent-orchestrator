import { afterEach, expect, it, vi } from "vitest";
import type { AgentModelCatalog } from "../../renderer/hooks/useAgentModelsQuery";
const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), invalidate: vi.fn(), host: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({
	clientForHost: (host: string) => {
		mocks.host(host);
		return { GET: mocks.get, PUT: mocks.put };
	},
}));
vi.mock("../../renderer/lib/query-client", () => ({ queryClient: { invalidateQueries: mocks.invalidate } }));
import {
	defaultsConfig,
	emptyProjectDefaults,
	enabledRoleConfig,
	prepareRemoteOrchestrator,
	readProjectDefaults,
	resolveRemoteModels,
	saveProjectDefaults,
} from "./project-defaults";

afterEach(() => {
	vi.clearAllMocks();
	localStorage.clear();
});
const catalog = {
	models: [
		{ id: "litellm/glm", label: "GLM", isDefault: true },
		{ id: "litellm/deepseek", label: "DeepSeek", efforts: ["low", "high"] },
	],
} as AgentModelCatalog;

it("resolves a disabled or implicit provider default to an enabled model, preserving approvals", () => {
	expect(enabledRoleConfig({ permissions: "auto" }, catalog, ["litellm/glm"])).toEqual({
		model: "litellm/deepseek",
		permissions: "auto",
	});
	expect(
		enabledRoleConfig({ model: "litellm/glm", effort: "max", permissions: "bypass-permissions" }, catalog, [
			"litellm/glm",
		]),
	).toEqual({ model: "litellm/deepseek", permissions: "bypass-permissions" });
});

it("retains an explicit enabled model and its effort without changing existing policy", () => {
	const tuning = { model: "litellm/deepseek", effort: "high", permissions: "auto" as const };
	expect(enabledRoleConfig(tuning, catalog, ["litellm/glm"])).toBe(tuning);
});

it("preserves an explicit effort when the replacement model's effort support is unknown", () => {
	const unknown = { ...catalog, models: [{ id: "litellm/deepseek", label: "DeepSeek" }] };
	expect(enabledRoleConfig({ model: "litellm/glm", effort: "high" }, unknown, ["litellm/glm"])).toEqual({ model: "litellm/deepseek", effort: "high" });
});

it("refuses an automatic fallback when every runnable model is disabled", () => {
	expect(() =>
		enabledRoleConfig(
			undefined,
			catalog,
			catalog.models.map((model) => model.id),
		),
	).toThrow("no enabled runnable model");
});

it("keeps defaults isolated by host and maps role effort/approval fields into project configuration", () => {
	const values = {
		...emptyProjectDefaults,
		workerAgent: "opencode-v2",
		workerModel: "litellm/deepseek",
		workerEffort: "high",
		workerPermissions: "auto",
		orchestratorAgent: "codex",
		orchestratorEffort: "low",
		reviewerHarness: "opencode-v2",
		reviewerPermissions: "bypass-permissions",
		autoReview: true,
	};
	saveProjectDefaults("a", values);
	expect(readProjectDefaults("a")).toEqual(values);
	expect(readProjectDefaults("b")).toBeUndefined();
	expect(defaultsConfig(values)).toMatchObject({
		worker: { agent: "opencode-v2", agentConfig: { model: "litellm/deepseek", effort: "high", permissions: "auto" } },
		orchestrator: { agentConfig: { effort: "low" } },
		reviewers: [{ harness: "opencode-v2", agentConfig: { permissions: "bypass-permissions" } }],
		autoReview: true,
	});
});

it("shares one host catalog across role resolution and preserves unrelated project config", async () => {
	mocks.get.mockImplementation((path) =>
		Promise.resolve(
			path === "/api/v1/settings"
				? { data: { harnessDefaults: { "opencode-v2": { disabledModels: ["litellm/glm"] } } } }
				: { data: catalog },
		),
	);
	const result = await resolveRemoteModels("box", {
		defaultBranch: "main",
		worker: { agent: "opencode-v2", agentConfig: { permissions: "auto" } },
		orchestrator: { agent: "opencode-v2", agentConfig: { permissions: "bypass-permissions" } },
		reviewers: [{ harness: "opencode-v2" }],
 additionalReviewers: [{harness: "opencode-v2"}],
	});
	expect(result.defaultBranch).toBe("main");
	expect(result.worker?.agentConfig).toEqual({ model: "litellm/deepseek", permissions: "auto" });
	expect(result.reviewers?.[0].agentConfig?.model).toBe("litellm/deepseek");
 expect(result.additionalReviewers?.[0].agentConfig?.model).toBe("litellm/deepseek");
	expect(mocks.get.mock.calls.filter(([path]) => path === "/api/v1/agents/{agent}/models")).toHaveLength(1);
	expect(mocks.host.mock.calls.every(([host]) => host === "box")).toBe(true);
});

it("persists the orchestrator's enabled model on its owning host before launch", async () => {
	mocks.get.mockImplementation((path) =>
		Promise.resolve(
			path === "/api/v1/projects/{id}"
				? { data: { project: { config: { worker: { agent: "codex" }, orchestrator: { agent: "opencode-v2" } } } } }
				: path === "/api/v1/settings"
					? { data: { harnessDefaults: { "opencode-v2": { disabledModels: ["litellm/glm"] } } } }
					: { data: catalog },
		),
	);
	mocks.put.mockResolvedValue({ data: {} });
	await prepareRemoteOrchestrator("box", "project");
	expect(mocks.put).toHaveBeenCalledWith("/api/v1/projects/{id}/config", {
		params: { path: { id: "project" } },
		body: {
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "opencode-v2", agentConfig: { model: "litellm/deepseek" } },
			},
		},
	});
	expect(mocks.invalidate).toHaveBeenCalledWith({ queryKey: ["project", "box", "project"] });
});

it("retains host-scoped supporting reviewers while the main reviewer is inherited", () => {
 const additionalReviewers = [{harness:"codex",agentConfig:{model:"cheap-model"}},{harness:"codex",agentConfig:{model:"second-model"}}];
 const draft = {...emptyProjectDefaults,additionalReviewers};
 saveProjectDefaults("a",draft);
 expect(readProjectDefaults("a")?.additionalReviewers).toEqual(additionalReviewers);
 expect(readProjectDefaults("b")).toBeUndefined();
 expect(defaultsConfig(readProjectDefaults("a")!).additionalReviewers).toEqual(additionalReviewers);
 expect(defaultsConfig(draft).reviewers).toEqual([]);
});

it("resolves disabled models inside work-item templates while preserving their workflow choices",async()=>{
 mocks.get.mockImplementation(path=>Promise.resolve({data:path==="/api/v1/settings"?{workQueueDefaultsSupported:true,harnessDefaults:{"opencode-v2":{disabledModels:["litellm/glm"]}}}:catalog}));
 const tuning={model:"litellm/glm",effort:"max",permissions:"auto"};
 const result=await resolveRemoteModels("host",{workQueueDefaults:{lead:{agent:"opencode-v2",agentConfig:tuning},reviewer:{harness:"opencode-v2",agentConfig:tuning},taskAgents:[{name:"Cross check",harness:"opencode-v2",agentConfig:tuning}],autoReview:false,autoMerge:false,mode:"tui"}});
 expect(result.workQueueDefaults).toMatchObject({lead:{agentConfig:{model:"litellm/deepseek",permissions:"auto"}},reviewer:{agentConfig:{model:"litellm/deepseek"}},taskAgents:[{agentConfig:{model:"litellm/deepseek"}}],autoReview:false,autoMerge:false,mode:"tui"});
 expect(mocks.get.mock.calls.filter(([path])=>path.includes("/models"))).toHaveLength(1);
});

it("refuses to copy a work-item template to a daemon without support",async()=>{
 mocks.get.mockResolvedValue({data:{}});
 await expect(resolveRemoteModels("old-host",{workQueueDefaults:{lead:{agent:"codex",agentConfig:{model:"model",permissions:"auto"}},reviewer:{harness:"codex"},taskAgents:[],autoReview:false,autoMerge:false,mode:"chat"}})).rejects.toThrow("Update this host");
});


it("omits the unused reviewer extension for older hosts", () => {
 expect(defaultsConfig(emptyProjectDefaults)).not.toHaveProperty("additionalReviewers");
});

it.each([true, false])("preserves reviewer memory defaults for a host (%s)", useMemories => {
 const draft={...emptyProjectDefaults,reviewerHarness:"codex",reviewerUseMemories:useMemories};
 saveProjectDefaults("memory-host",draft);
 expect(defaultsConfig(readProjectDefaults("memory-host")!).reviewers?.[0]?.agentConfig?.useMemories).toBe(useMemories);
});
