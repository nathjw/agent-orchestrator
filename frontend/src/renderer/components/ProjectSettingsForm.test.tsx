import { useState, type ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render as rtlRender, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { agentReadiness } from "../test/agent-readiness-fixtures";
import { TooltipProvider } from "./ui/tooltip";

function render(ui: ReactElement) {
	return rtlRender(<TooltipProvider>{ui}</TooltipProvider>);
}

const { getMock, putMock, postMock, navigateMock, closeSettingsMock, openGlobalSettingsMock, setOrchestratorReplacementErrorMock, captureOrchestratorReplacementFailureMock, ensureAgentReadinessMock, trackerIntakeGate } = vi.hoisted(() => ({
	getMock: vi.fn(),
	putMock: vi.fn(),
	postMock: vi.fn(),
	navigateMock: vi.fn(),
	closeSettingsMock: vi.fn(),
	openGlobalSettingsMock: vi.fn(),
	setOrchestratorReplacementErrorMock: vi.fn(),
	captureOrchestratorReplacementFailureMock: vi.fn(),
	ensureAgentReadinessMock: vi.fn(),
	trackerIntakeGate: { enabled: true },
}));

vi.mock("../hooks/useAgentReadinessQuery", async (importOriginal) => {
	const actual = await importOriginal<typeof import("../hooks/useAgentReadinessQuery")>();
	return { ...actual, useEnsureAgentReadiness: ensureAgentReadinessMock };
});

vi.mock("@tanstack/react-router", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@tanstack/react-router")>();
	return {
		...actual,
		useNavigate: () => navigateMock,
	};
});

vi.mock("../stores/ui-store", () => ({
	useUiStore: (selector: (state: Record<string, unknown>) => unknown) =>
		selector({
			closeSettings: closeSettingsMock,
			openGlobalSettings: openGlobalSettingsMock,
			setOrchestratorReplacementError: setOrchestratorReplacementErrorMock,
		}),
}));

vi.mock("../hooks/useSettings", () => ({
	useSettings: () => ({ settings: { trackerIntakeEnabled: trackerIntakeGate.enabled }, isLoading: false, error: undefined }),
}));

vi.mock("../lib/api-client", () => ({
	apiClient: {
		GET: getMock,
		PUT: putMock,
		POST: postMock,
	},
	apiErrorCode: (error: unknown) =>
		typeof error === "object" && error !== null && "code" in error
			? String((error as { code: unknown }).code)
			: undefined,
	apiErrorRequestId: (error: unknown) =>
		typeof error === "object" && error !== null && "requestId" in error
			? String((error as { requestId: unknown }).requestId)
			: undefined,
	apiErrorDetails: (error: unknown) =>
		typeof error === "object" && error !== null && "details" in error
			? (error as { details: Record<string, unknown> }).details
			: undefined,
	apiErrorMessage: (error: unknown) => {
		if (error instanceof Error) return error.message;
		if (typeof error === "object" && error !== null && "message" in error) {
			return String((error as { message: unknown }).message);
		}
		return "Request failed";
	},
}));

import { ProjectSettingsForm, type ProjectSettingsSaveState, type ProjectSettingsSection } from "./ProjectSettingsForm";
import { workspaceQueryKey } from "../hooks/useWorkspaceQuery";
import type { WorkspaceSummary } from "../types/workspace";

async function beginEdit(label: string) {
	await userEvent.click(await screen.findByRole("button", { name: `Edit ${label}` }));
	return screen.getByLabelText(label);
}

function TestProjectSettings({
	projectId,
	section,
}: {
	projectId: string;
	section?: ProjectSettingsSection;
}) {
	const [saveState, setSaveState] = useState<ProjectSettingsSaveState>({
		phase: "idle",
	});
	return (
		<>
			<ProjectSettingsForm projectId={projectId} section={section} onSaveState={setSaveState} />
			{saveState.error && <span>{saveState.error}</span>}
			{saveState.phase === "saved" && <span>{"Saved"}</span>}
			{saveState.replacementError && <span>{`Orchestrator restart failed: ${saveState.replacementError}`}</span>}
		</>
	);
}

function renderSettings(projectId = "proj-1", workspaces?: WorkspaceSummary[], section?: ProjectSettingsSection) {
	const queryClient = new QueryClient({
		defaultOptions: {
			queries: { retry: false },
			mutations: { retry: false },
		},
	});
	if (workspaces) {
		queryClient.setQueryData(workspaceQueryKey, workspaces);
	}
	render(
		<QueryClientProvider client={queryClient}>
			<TestProjectSettings projectId={projectId} section={section} />
		</QueryClientProvider>,
	);
	return queryClient;
}

async function chooseOption(trigger: HTMLElement, optionName: string) {
	await userEvent.click(trigger);
	const escaped = optionName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
	await userEvent.click(await screen.findByRole("menuitem", { name: new RegExp(`^${escaped}$`, "i") }));
}

async function chooseCustomModel(label: string, model: string) {
	await userEvent.click(screen.getByRole("button", { name: label }));
	await userEvent.type(screen.getByRole("searchbox", { name: `Search ${label.toLowerCase()}` }), model);
	await userEvent.click(screen.getByRole("menuitem", { name: `Use “${model}” as a custom model` }));
}

function submitSettings() {
	fireEvent.submit(document.getElementById("project-settings-form")!);
}

async function expectReplacementWithoutNavigation() {
	await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
	expect(navigateMock).not.toHaveBeenCalled();
	expect(closeSettingsMock).not.toHaveBeenCalled();
}

const agentCatalogResponse = {
	data: {
		agents: [
			agentReadiness("claude-code", "Claude Code"),
			agentReadiness("codex", "Codex"),
			agentReadiness("deepseek-harness", "DeepSeek"),
			agentReadiness("opencode-v2", "OpenCode 2", { authentication: "unknown" }),
			agentReadiness("opencode", "OpenCode"),
		],
	},
	error: undefined,
};

function mockProject(project: Record<string, unknown>, agentResponse = agentCatalogResponse) {
	getMock.mockImplementation(async (path: string) => {
		if (path === "/api/v1/agents/readiness") return agentResponse;
		if (path === "/api/v1/agents/{agent}/models") {
			return {
				data: {
					agentId: "test-agent",
					selectionMode: "text",
					models: [],
					allowCustom: true,
					source: "manual",
					fetchedAt: "2026-07-31T00:00:00Z",
					stale: false,
				},
				error: undefined,
			};
		}
		return {
			data: {
				status: "ok",
				project,
			},
			error: undefined,
		};
	});
}

beforeEach(() => {
	getMock.mockReset();
	putMock.mockReset();
	postMock.mockReset();
	navigateMock.mockReset();
	closeSettingsMock.mockReset();
	openGlobalSettingsMock.mockReset();
	setOrchestratorReplacementErrorMock.mockReset();
	captureOrchestratorReplacementFailureMock.mockReset();
	ensureAgentReadinessMock.mockReset();
	trackerIntakeGate.enabled = true;
	putMock.mockResolvedValue({ data: { project: {} }, error: undefined });
	postMock.mockResolvedValue({
		data: { orchestrator: { id: "proj-1-orch-2" } },
		error: undefined,
		response: { status: 200 },
	});
});

describe("ProjectSettingsForm", () => {
	it("scans on demand and adds a child without submitting other settings", async () => {
		const project = {
			id: "proj-1", name: "Workspace", kind: "workspace", path: "/code", repo: "",
			workspaceRepos: [{ name: "api", relativePath: "api", repo: "https://example.com/api" }],
		};
		mockProject(project);
		const scan = "/api/v1/projects/{id}/workspace-repos/candidates";
		const params = { path: { id: project.id } };
		const get = getMock.getMockImplementation()!;
		getMock.mockImplementation(async (path: string) => path === scan ? { data: { names: ["app"] } } : get(path));
		postMock.mockImplementation(async () => {
			const updated = { ...project, workspaceRepos: [...project.workspaceRepos, { name: "app", relativePath: "app", repo: "https://example.com/app" }] };
			mockProject(updated);
			return { data: { project: updated } };
		});

		const client = renderSettings();
		client.setDefaultOptions({ queries: { staleTime: 10_000 } });
		const button = await screen.findByRole("button", { name: "Add repo" });
		expect(getMock).not.toHaveBeenCalledWith(scan, expect.anything());
		await userEvent.click(button);
		expect(getMock).toHaveBeenCalledWith(scan, { params });
		await userEvent.click(await screen.findByRole("button", { name: "Add app" }));
		expect(postMock).toHaveBeenCalledWith("/api/v1/projects/{id}/workspace-repos", { params, body: { name: "app" } });
		expect(await screen.findByText("https://example.com/app")).toBeVisible();
		expect(screen.getByText("api")).toBeVisible();
		expect(screen.queryByRole("button", { name: "Add app" })).toBeNull();
		getMock.mockResolvedValueOnce({ data: { names: [] } });
		await userEvent.click(await screen.findByRole("button", { name: "Add repo" }));
		expect(await screen.findByText(/No repositories available/)).toBeVisible();
		expect(putMock).not.toHaveBeenCalled();
	});

	it("can rescan an empty workspace and recover from a stale selection", async () => {
		mockProject({ id: "proj-1", name: "Workspace", kind: "workspace", path: "/code", repo: "" });
		renderSettings();
		const button = await screen.findByRole("button", { name: "Add repo" });
		getMock.mockResolvedValueOnce({ data: { names: [] } });
		await userEvent.click(button);
		expect(await screen.findByText(/No repositories available.*inside \/code/)).toBeVisible();
		getMock.mockResolvedValueOnce({ data: { names: ["app"] } });
		await userEvent.click(screen.getByRole("button", { name: "Rescan" }));
		postMock.mockResolvedValueOnce({ error: { message: "Repository moved" } });
		await userEvent.click(await screen.findByRole("button", { name: "Add app" }));
		expect(await screen.findByRole("alert")).toHaveTextContent("Repository moved");
		await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
		expect(screen.queryByRole("alert")).toBeNull();
		expect(putMock).not.toHaveBeenCalled();
	});

	it("saves a changed project setting without a submit action", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				autoReview: false,
			},
		});

		renderSettings();
		await userEvent.click(await screen.findByRole("switch", { name: "Auto review PRs" }));
		expect(screen.queryByRole("button", { name: "Add repo" })).toBeNull();
		await waitFor(() => expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", expect.objectContaining({
			body: expect.objectContaining({ config: expect.objectContaining({ autoReview: true }) }),
		})));
	});

	it.each([
		{ field: "Worker agent", selectedAgent: "codex", selectedLabel: "Codex" },
		{ field: "Orchestrator agent", selectedAgent: "claude-code", selectedLabel: "Claude Code" },
	])("shows the New Task agent list and opens management from $field", async ({ field, selectedAgent, selectedLabel }) => {
		const project = {
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				reviewers: [{ harness: "codex" }],
			},
		};
		mockProject(project, {
			data: {
				agents: [
					agentReadiness("claude-code", "Claude Code", { authentication: "unauthorized" }),
					agentReadiness("codex", "Codex", { authentication: "unauthorized" }),
					agentReadiness("opencode", "OpenCode"),
				],
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "agents");
		const trigger = await screen.findByRole("button", { name: field });
		await userEvent.click(trigger);
		expect((await screen.findAllByRole("menuitem")).map((option) => option.textContent)).toEqual([
			"OpenCode",
			"Manage agents…",
		]);
		await userEvent.click(screen.getByRole("menuitem", { name: "Manage agents…" }));
		await waitFor(() => expect(openGlobalSettingsMock).toHaveBeenCalled());

		expect(openGlobalSettingsMock).toHaveBeenCalledWith("harness", { focusAgentId: selectedAgent, preserveProject: true });
		expect(trigger).toHaveTextContent(selectedLabel);
	});

	it("ensures agent readiness in the background without manual refresh buttons", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		await waitFor(() =>
			expect(ensureAgentReadinessMock).toHaveBeenCalledWith(
				expect.objectContaining({
					agentIds: ["codex", "claude-code", ""],
					enabled: true,
				}),
			),
		);
		expect(ensureAgentReadinessMock).toHaveBeenCalledWith({ hostId: undefined });
		expect(screen.getByRole("button", { name: "Worker approval" })).toHaveTextContent("Auto");
		expect(screen.queryByRole("button", { name: "Refresh agents" })).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Refresh worker model list" })).not.toBeInTheDocument();
		expect(screen.queryByRole("button", { name: "Refresh orchestrator model list" })).not.toBeInTheDocument();
	});

	it("does not have its own close button (dialog handles closing)", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();
		await screen.findByRole("button", { name: "Edit Project name" });

		// Close button is now in SettingsDialog, not in the form itself
		expect(screen.queryByRole("button", { name: "Close settings" })).not.toBeInTheDocument();
		expect(navigateMock).not.toHaveBeenCalled();
	});

	it("shows the project name as text with a pencil until edit is clicked", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();

		expect(await screen.findByRole("button", { name: "Edit Project name" })).toHaveTextContent("Project One");
		expect(screen.queryByRole("textbox", { name: "Project name" })).not.toBeInTheDocument();

		await userEvent.click(screen.getByRole("button", { name: "Edit Project name" }));
		expect(screen.getByRole("textbox", { name: "Project name" })).toHaveValue("Project One");
		expect(screen.queryByRole("button", { name: "Edit Project name" })).not.toBeInTheDocument();

		await userEvent.keyboard("{Escape}");
		expect(await screen.findByRole("button", { name: "Edit Project name" })).toBeInTheDocument();
		expect(screen.queryByRole("textbox", { name: "Project name" })).not.toBeInTheDocument();
	});

	it("does not navigate on Escape (dialog handles closing)", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();
		await screen.findByRole("button", { name: "Edit Project name" });

		await userEvent.keyboard("{Escape}");

		// Escape is handled by the Radix Dialog in SettingsDialog, not the form
		expect(navigateMock).not.toHaveBeenCalled();
	});

	it("atomically saves the project display name and config without changing its stable ID", async () => {
		mockProject({
			id: "tg_content_factory_5863f66be3",
			name: "tg_content_factory_5863f66be3",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("tg_content_factory_5863f66be3");

		const projectName = await beginEdit("Project name");
		await userEvent.clear(projectName);
		await userEvent.type(projectName, "TG Content Factory");
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", {
			params: { path: { id: "tg_content_factory_5863f66be3" } },
			body: expect.objectContaining({ displayName: "TG Content Factory" }),
		});
		// Saving can blur the inline editor; check the committed value after reopening it.
		await screen.findByText("Saved");
		await userEvent.tab();
		await beginEdit("Project name");
		expect(screen.getByLabelText("Project name")).toHaveValue("TG Content Factory");
	});

	it("renders git scp-style remotes as clickable https links", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();

		const repoLink = await screen.findByRole("link", { name: "git@github.com:acme/project-one.git" });
		expect(repoLink).toHaveAttribute("href", "https://github.com/acme/project-one");
	});

	it("renders self-managed GitLab nested-group remotes with host and full namespace", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@gitlab.company.com:eng/platform/agent-ops.git",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();

		const repoLink = await screen.findByRole("link", {
			name: "git@gitlab.company.com:eng/platform/agent-ops.git",
		});
		expect(repoLink).toHaveAttribute("href", "https://gitlab.company.com/eng/platform/agent-ops");
	});

	it("renders ssh remotes as clickable https links", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "ssh://git@github.com/acme/project-one.git",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();

		const repoLink = await screen.findByRole("link", { name: "ssh://git@github.com/acme/project-one.git" });
		expect(repoLink).toHaveAttribute("href", "https://github.com/acme/project-one");
	});

	it("saves Codex effort from the effort chip beside the model picker", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: {
				agent: "codex", selectionMode: "catalog", allowCustom: false,
				models: [{ id: "gpt-test", label: "GPT Test", isDefault: true, efforts: ["low", "high"] }],
			} };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
				repo: "", defaultBranch: "main", config: {
					worker: { agent: "codex", agentConfig: { model: "gpt-test", effort: "high" } },
					orchestrator: { agent: "claude-code" },
				},
			} } };
		});
		renderSettings("proj-1", undefined, "agents");
		const picker = await screen.findByRole("button", { name: "Worker model" });
		await waitFor(() => expect(picker).toHaveTextContent("GPT Test"));
		expect(picker).not.toHaveTextContent("High");
		const effort = screen.getByRole("button", { name: "Worker Effort" });
		expect(effort).toHaveTextContent("High");
		await userEvent.click(effort);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "Low" }));
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.worker.agentConfig).toEqual(
			expect.objectContaining({ model: "gpt-test", effort: "low" }),
		);
	});

	it("saves Claude effort from the effort chip beside the model picker", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: {
				agent: "claude-code", selectionMode: "catalog", allowCustom: false,
				models: [{ id: "claude-opus", label: "Claude Opus", isDefault: true, efforts: ["medium", "high"] }],
			} };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
				repo: "", defaultBranch: "main", config: {
					worker: { agent: "claude-code", agentConfig: { model: "claude-opus" } },
					orchestrator: { agent: "codex" },
				},
			} } };
		});
		renderSettings("proj-1", undefined, "agents");
		const picker = await screen.findByRole("button", { name: "Worker model" });
		await waitFor(() => expect(picker).toHaveTextContent("Opus"));
		expect(picker).not.toHaveTextContent("Claude");
		expect(picker).not.toHaveTextContent("Medium");
		await userEvent.click(picker);
		expect(screen.getByRole("menuitem", { name: "Opus" })).toBeInTheDocument();
		expect(screen.queryByRole("menuitem", { name: /Reasoning effort/ })).not.toBeInTheDocument();
		await userEvent.keyboard("{Escape}");
		const effort = screen.getByRole("button", { name: "Worker Effort" });
		expect(effort).toHaveTextContent("Medium");
		await userEvent.click(effort);
		await userEvent.click(screen.getByRole("menuitemradio", { name: "High" }));
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.worker.agentConfig).toEqual(
			expect.objectContaining({ model: "claude-opus", effort: "high" }),
		);
	});

	it("keeps a saved effort the model no longer lists visible and clearable", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: {
				agent: "claude-code", selectionMode: "catalog", allowCustom: false,
				models: [{ id: "claude-haiku", label: "Claude Haiku", isDefault: true, efforts: [] }],
			} };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
				repo: "", defaultBranch: "main", config: {
					worker: { agent: "claude-code", agentConfig: { model: "claude-haiku", effort: "max" } },
					orchestrator: { agent: "codex" },
				},
			} } };
		});
		renderSettings("proj-1", undefined, "agents");
		await screen.findByText(/Worker model tuning is no longer supported/);
		const effort = screen.getByRole("button", { name: "Worker Effort" });
		expect(effort).toHaveTextContent("Max");
		await userEvent.click(effort);
		expect(screen.getByRole("menuitem", { name: "Max (unavailable)" })).toHaveAttribute("aria-disabled", "true");
		await userEvent.click(screen.getByRole("menuitem", { name: "Clear effort" }));
		await waitFor(() => expect(screen.queryByText(/Worker model tuning is no longer supported/)).not.toBeInTheDocument());
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.worker.agentConfig?.effort).toBeUndefined();
	});

	it("keeps a saved effort as current when the listed model reports no efforts", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: {
				agent: "claude-code", selectionMode: "catalog", allowCustom: false,
				models: [{ id: "claude-haiku", label: "Claude Haiku", isDefault: true }],
			} };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
				repo: "", defaultBranch: "main", config: {
					worker: { agent: "claude-code", agentConfig: { model: "claude-haiku", effort: "max" } },
					orchestrator: { agent: "codex" },
				},
			} } };
		});
		renderSettings("proj-1", undefined, "agents");
		await waitFor(() => expect(screen.getByRole("button", { name: "Worker model" })).toHaveTextContent("Haiku"));
		expect(screen.queryByText(/Worker model tuning is no longer supported/)).not.toBeInTheDocument();
		const effort = screen.getByRole("button", { name: "Worker Effort" });
		expect(effort).toHaveTextContent("Max");
		await userEvent.click(effort);
		expect(screen.getByRole("menuitem", { name: "Current effort: Max" })).toHaveAttribute("aria-disabled", "true");
		expect(screen.queryByRole("menuitem", { name: "Max (unavailable)" })).not.toBeInTheDocument();
	});

	it("shows Claude's permission setting and preserves saved permission modes", async () => {
		mockProject({
			id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
			repo: "", defaultBranch: "main", config: {
				worker: { agent: "codex", agentConfig: { permissions: "default" } },
				orchestrator: { agent: "claude-code", agentConfig: { permissions: "default" } },
			},
		});
		renderSettings("proj-1", undefined, "agents");
		const worker = await screen.findByRole("button", { name: "Worker approval" });
		const orchestrator = screen.getByRole("button", { name: "Orchestrator agent approval" });
		expect(worker).toHaveTextContent("Bypass permissions");
		expect(orchestrator).toHaveTextContent("Use Claude permissions");
		await userEvent.click(worker);
		expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
			"Auto", "Accept edits", "Bypass permissions",
		]);
		await userEvent.keyboard("{Escape}");
		await userEvent.click(orchestrator);
		expect(screen.getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
			"Use Claude permissions", "Auto", "Accept edits", "Bypass permissions",
		]);
		await userEvent.keyboard("{Escape}");
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const config = putMock.mock.calls[0][1].body.config;
		expect(config.worker.agentConfig.permissions).toBe("default");
		expect(config.orchestrator.agentConfig.permissions).toBe("default");
	});

	it("can switch back to Claude's own permission setting", async () => {
		mockProject({
			id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
			repo: "", defaultBranch: "main", config: {
				worker: { agent: "claude-code", agentConfig: { permissions: "accept-edits" } },
				orchestrator: { agent: "claude-code" },
			},
		});
		renderSettings("proj-1", undefined, "agents");
		const worker = await screen.findByRole("button", { name: "Worker approval" });
		expect(worker).toHaveTextContent("Accept edits");
		await userEvent.click(worker);
		await userEvent.click(screen.getByRole("menuitem", { name: "Use Claude permissions" }));
		expect(worker).toHaveTextContent("Use Claude permissions");
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.worker.agentConfig.permissions).toBe("default");
	});

	it("shows Auto for unset permissions without saving an override", async () => {
		mockProject({
			id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
			repo: "", defaultBranch: "main", config: {
				worker: { agent: "claude-code" },
				orchestrator: { agent: "claude-code" },
			},
		});
		renderSettings("proj-1", undefined, "agents");
		expect(await screen.findByRole("button", { name: "Worker approval" })).toHaveTextContent("Auto");
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.worker.agentConfig?.permissions).toBeUndefined();
	});

	it("loads agents fields and saves without dropping hidden workflow config", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "main",
			config: {
				canonicalRepoURL: "https://github.com/upstream/project-one",
				defaultBranch: "develop",
				sessionPrefix: "po",
				env: { FOO: "bar" },
				symlinks: [".env"],
				postCreate: ["npm install"],
				worker: {
					agent: "codex",
					agentConfig: { model: "worker-model" },
				},
				orchestrator: { agent: "claude-code" },
				agentConfig: {
					model: "claude-opus-4-5",
					permissions: "auto",
				},
				reviewers: [{ harness: "claude-code" }],
			},
		});

		renderSettings("proj-1", undefined, "agents");

		expect(screen.queryByLabelText("Default branch")).not.toBeInTheDocument();
		expect(await screen.findByRole("button", { name: "Worker model" })).toHaveTextContent("worker-model");
		expect(screen.getByRole("button", { name: "Orchestrator model" })).toHaveTextContent("claude-opus-4-5");

		const workerAgent = screen.getByRole("button", { name: "Worker agent" });
		const orchestratorAgent = screen.getByRole("button", { name: "Orchestrator agent" });
		const permissionMode = screen.getByRole("button", { name: "Worker approval" });
		// The trigger shows the raw harness id until the agent catalog resolves,
		// then its label ("codex" -> "Codex"). Both prove the configured value;
		// exactly which one is on screen depends on unrelated query timing.
		expect(workerAgent).toHaveTextContent(/^codex$/i);
		expect(orchestratorAgent).toHaveTextContent(/^claude[- ]code$/i);
		expect(permissionMode).toHaveTextContent("Auto");

		await chooseOption(workerAgent, "OpenCode");
		await chooseOption(orchestratorAgent, "OpenCode 2");
		await chooseCustomModel("Worker model", "openai/gpt-5.4");
		await chooseCustomModel("Orchestrator model", "anthropic/claude-sonnet");

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalled());
		expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", {
			params: { path: { id: "proj-1" } },
			body: {
				displayName: "Project One",
				config: expect.objectContaining({
					// Hidden workflow config is preserved
					canonicalRepoURL: "https://github.com/upstream/project-one",
					defaultBranch: "develop",
					sessionPrefix: "po",
					env: { FOO: "bar" },
					reviewers: [{ harness: "claude-code", agentConfig: { model: "claude-opus-4-5", permissions: "auto" } }],
					// Agents changes applied
					worker: {
						agent: "opencode",
						agentConfig: { model: "openai/gpt-5.4", permissions: "auto" },
					},
					orchestrator: {
						agent: "opencode-v2",
						agentConfig: { model: "anthropic/claude-sonnet", permissions: "auto" },
					},
					agentConfig: undefined,
				}),
			},
		});
		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		expect(await screen.findByText("Saved")).toBeInTheDocument();
	}, 20_000);

	it("loads workflow fields correctly", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "main",
			config: {
				defaultBranch: "develop",
				sessionPrefix: "po",
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				reviewers: [{ harness: "claude-code" }],
			},
		});

		renderSettings("proj-1", undefined, "general");

		expect(await beginEdit("Default branch")).toHaveValue("develop");
		await userEvent.keyboard("{Escape}");
		expect(await beginEdit("Session and branch prefix")).toHaveValue("po");
	});

	it.each(["single_repo", "scratch"])("keeps a refreshed Docker opt-out on an unrelated %s save", async (kind) => {
		const project = {
			id: "proj-1", name: "Project One", kind,
			path: "/repo/project-one", repo: "",
			config: { worker: { agent: "codex" }, orchestrator: { agent: "claude-code" } },
		};
		mockProject(project);
		const client = renderSettings();
		const toggle = await screen.findByRole("switch", { name: "Docker cleanup" });
		expect(toggle).toBeChecked();

		mockProject({ ...project, config: { ...project.config, containerReap: { disabled: true } } });
		await client.invalidateQueries({ queryKey: ["project", project.id] });
		await waitFor(() => expect(toggle).not.toBeChecked());
		const name = await beginEdit("Project name");
		expect(putMock).not.toHaveBeenCalled();
		fireEvent.change(name, { target: { value: "Renamed project" } });
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0]?.[1].body).toMatchObject({
			displayName: "Renamed project",
			config: { containerReap: { disabled: true } },
		});
	});

	it.each([false, true])("toggles Docker cleanup with disabled=%s", async (disabled) => {
		mockProject({
			id: "proj-1", name: "Project One", kind: "single_repo",
			path: "/repo/project-one", repo: "", defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				containerReap: disabled ? { disabled: true } : undefined,
				preRemove: ["cleanup"],
			},
		});
		renderSettings("proj-1", undefined, "general");
		const toggle = await screen.findByRole("switch", { name: "Docker cleanup" });
		expect(toggle).toHaveAttribute("aria-checked", String(!disabled));
		await userEvent.click(toggle);
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const config = putMock.mock.calls[0]?.[1].body.config;
		expect(config.containerReap?.disabled ?? false).toBe(!disabled);
		expect(config.preRemove).toEqual(["cleanup"]);
	});

	it("loads and saves the project auto review setting", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				autoReview: true,
			},
		});

		renderSettings("proj-1", undefined, "general");

		const toggle = await screen.findByRole("switch", { name: "Auto review PRs" });
		expect(toggle).toBeChecked();

		await userEvent.click(toggle);
		expect(toggle).not.toBeChecked();

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const request = putMock.mock.calls[0]?.[1];
		expect(request?.body.config.autoReview).toBe(false);
	});

	it("loads and saves whether workers request an AO review", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "general");

		const toggle = await screen.findByRole("switch", { name: "Workers request a built-in review" });
		expect(toggle).not.toBeChecked();

		await userEvent.click(toggle);
		expect(toggle).toBeChecked();

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const request = putMock.mock.calls[0]?.[1];
		expect(request?.body.config.workersRequestReview).toBe(true);
		expect(request?.body.config.reviewers).toBeUndefined();
	});

	// With no reviewer configured the daemon reviews with the default worker
	// agent and its model, so the reviewer row must show that model.
	it("shows the default worker model as the inherited reviewer model", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex", agentConfig: { model: "worker-model" } },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		expect(await screen.findByRole("button", { name: "Reviewer agent" })).toHaveTextContent("Codex");
		expect(await screen.findByRole("button", { name: "Reviewer model" })).toHaveTextContent("worker-model");
	});

	it("keeps the automatic default branch unpinned when saving other settings", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "git@github.com:acme/project-one.git",
			defaultBranch: "trunk",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "general");

		expect(await beginEdit("Default branch")).toHaveValue("auto");
		await userEvent.keyboard("{Escape}");
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const request = putMock.mock.calls[0]?.[1];
		expect(request?.body.config.defaultBranch).toBeUndefined();
	});

	it("shows the full model catalog again after selecting a model", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") {
				return {
					data: {
						agentId: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol", isDefault: true },
							{ id: "gpt-5.5", label: "GPT-5.5" },
							{ id: "gpt-5.4", label: "GPT-5.4" },
						],
						allowCustom: true,
						source: "official-catalog",
						fetchedAt: "2026-07-31T00:00:00Z",
						stale: false,
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "codex" },
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		const workerModel = await screen.findByRole("button", { name: "Worker model" });
		await userEvent.click(workerModel);
		expect(screen.getByRole("searchbox", { name: "Search worker model" })).toBeInTheDocument();
		expect(screen.queryByRole("menuitem", { name: "Enter model ID…" })).not.toBeInTheDocument();
		await userEvent.click(screen.getByRole("menuitem", { name: /GPT-5\.4/ }));
		expect(workerModel).toHaveTextContent("GPT-5.4");

		await userEvent.click(workerModel);
		expect(await screen.findByRole("menuitem", { name: /GPT-5\.6 Sol/ })).toBeInTheDocument();
		expect(screen.getByRole("menuitem", { name: /GPT-5\.5/ })).toBeInTheDocument();
		expect(screen.getByRole("menuitem", { name: /GPT-5\.4/ })).toBeInTheDocument();
		expect(screen.getByRole("searchbox", { name: "Search worker model" })).toBeInTheDocument();
	});

	it("does not allow arbitrary model text for configured-only agents", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") {
				return {
					data: {
						agentId: "opencode",
						selectionMode: "catalog",
						models: [],
						customModelEntry: "configured",
						allowCustom: false,
						source: "manual",
						fetchedAt: "2026-08-29T00:00:00Z",
						stale: false,
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: { worker: { agent: "opencode" }, orchestrator: { agent: "opencode" } },
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		const workerModel = await screen.findByRole("button", { name: "Worker model" });
		expect(screen.queryByRole("textbox", { name: "Worker model" })).not.toBeInTheDocument();
		await userEvent.click(workerModel);
		expect(screen.getByText("Configure the model in opencode, then refresh.")).toBeInTheDocument();
	});

	it("preserves existing reviewer-only config fields when saving project settings", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "claude-code" },
							reviewers: [
								{ harness: "codex", agentConfig: { model: "gpt-5", permissions: "bypass-permissions" } },
							],
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1");
		await screen.findByRole("button", { name: "Edit Project name" });
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", {
			params: { path: { id: "proj-1" } },
			body: expect.objectContaining({
				config: expect.objectContaining({
					reviewers: [
						expect.objectContaining({
							harness: "codex",
							agentConfig: expect.objectContaining({
								model: "gpt-5",
								permissions: "bypass-permissions",
							}),
						}),
					],
				}),
			}),
		});
	});

	it("clears the saved reviewer model and reviewer-only config when switching the project reviewer harness", async () => {
		getMock.mockImplementation(async (path: string, init?: { params?: { path?: { agent?: string } } }) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") {
				const agent = init?.params?.path?.agent;
				if (agent === "codex") {
					return {
						data: {
							agentId: "codex",
							selectionMode: "catalog",
							models: [
								{ id: "gpt-5", label: "GPT-5", isDefault: true },
								{ id: "gpt-5-mini", label: "GPT-5 Mini" },
							],
							allowCustom: true,
							source: "official-catalog",
							fetchedAt: "2026-08-30T00:00:00Z",
							stale: false,
						},
						error: undefined,
					};
				}
				return {
					data: {
						agentId: agent ?? "unknown",
						selectionMode: "text",
						models: [],
						allowCustom: true,
						source: "manual",
						fetchedAt: "2026-08-30T00:00:00Z",
						stale: false,
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "claude-code" },
							reviewers: [
								{ harness: "codex", agentConfig: { permissions: "bypass-permissions" } },
							],
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		const reviewer = await screen.findByRole("button", { name: "Reviewer agent" });
		await userEvent.click(reviewer);
		const codexOption = (await screen.findAllByRole("menuitem")).find((option) => option.textContent?.includes("Codex"));
		expect(codexOption).toBeTruthy();
		await userEvent.click(codexOption!);
		await userEvent.click(await screen.findByRole("button", { name: "Reviewer model" }));
		await userEvent.click(await screen.findByRole("menuitem", { name: /GPT-5 Mini/i }));
		expect(reviewer).toHaveTextContent("Codex");
		expect(screen.getByRole("button", { name: "Reviewer model" })).toHaveTextContent("GPT-5 Mini");

		await chooseOption(reviewer, "OpenCode");
		expect(reviewer).toHaveTextContent("OpenCode");

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", {
			params: { path: { id: "proj-1" } },
			body: expect.objectContaining({
				config: expect.objectContaining({
					reviewers: [
						expect.objectContaining({
							harness: "opencode",
							agentConfig: undefined,
						}),
					],
				}),
			}),
		});
	});

	it("shows a warning when background model revalidation fails", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") {
				return {
					data: {
						agentId: "codex",
						selectionMode: "catalog",
						models: [{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol" }],
						allowCustom: true,
						source: "official-catalog",
						fetchedAt: "2026-07-31T00:00:00Z",
						validatedAt: "2026-07-31T00:00:00Z",
						refreshRecommended: true,
						stale: false,
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "codex" },
						},
					},
				},
				error: undefined,
			};
		});
		postMock.mockResolvedValue({ data: undefined, error: { message: "model refresh unavailable" } });

		renderSettings("proj-1", undefined, "agents");

		expect(await screen.findAllByText("model refresh unavailable")).toHaveLength(3);
		expect(screen.getByRole("button", { name: "Worker model" })).toHaveTextContent("Select model");
	});

	it("shows cached models immediately and deduplicates background revalidation", async () => {
		const cachedCatalog = {
			agentId: "codex",
			selectionMode: "catalog" as const,
			models: [{ id: "gpt-5.6-sol", label: "GPT-5.6 Sol" }],
			allowCustom: true,
			source: "official-catalog",
			fetchedAt: "2026-07-31T00:00:00Z",
			validatedAt: "2026-07-31T00:00:00Z",
			refreshRecommended: true,
			stale: false,
		};
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: cachedCatalog, error: undefined };
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "codex" },
						},
					},
				},
				error: undefined,
			};
		});
		postMock.mockResolvedValue({
			data: { ...cachedCatalog, refreshRecommended: false, validatedAt: "2026-08-03T00:00:00Z" },
			error: undefined,
		});

		renderSettings("proj-1", undefined, "agents");

		expect(await screen.findByRole("button", { name: "Worker model" })).toHaveTextContent("Select model");
		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		expect(postMock).toHaveBeenCalledWith("/api/v1/agents/{agent}/models/refresh", {
			params: {
				path: { agent: "codex" },
				query: { projectId: undefined, revalidate: true },
			},
		});
	});

	it("shows the daemon validation message when the atomic settings save fails", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});
		putMock.mockResolvedValue({
			data: undefined,
			error: { message: "invalid permissions" },
		});

		renderSettings();

		const projectName = await beginEdit("Project name");
		await userEvent.clear(projectName);
		await userEvent.type(projectName, "Updated Project");
		submitSettings();

		expect(await screen.findByText("invalid permissions")).toBeInTheDocument();
		expect(screen.queryByText("Saved")).not.toBeInTheDocument();
		expect(postMock).not.toHaveBeenCalled();
	});

	it("rejects a blank project name before sending the settings update", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings();

		const projectName = await beginEdit("Project name");
		await userEvent.clear(projectName);
		await userEvent.type(projectName, "   ");
		submitSettings();

		expect(await screen.findByText("Project name is required.")).toBeInTheDocument();
		expect(putMock).not.toHaveBeenCalled();
	});

	it("requires worker and orchestrator agents for existing projects missing role config", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {},
		});

		renderSettings("proj-1", undefined, "agents");

		expect(await screen.findByText("Worker and orchestrator agents are required.")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Worker agent" })).toHaveTextContent("Select worker agent");
		expect(screen.getByRole("button", { name: "Orchestrator agent" })).toHaveTextContent(
			"Select orchestrator agent",
		);

		submitSettings();

		expect(await screen.findAllByText("Worker and orchestrator agents are required.")).toHaveLength(2);
		expect(putMock).not.toHaveBeenCalled();
	});

	it("shows the resolved reviewer agent without an inherited placeholder", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		const reviewerAgent = await screen.findByRole("button", { name: "Reviewer agent" });
		expect(reviewerAgent).toHaveTextContent("Codex");
		expect(reviewerAgent).not.toHaveTextContent("default");

		await userEvent.click(reviewerAgent);
		expect(await screen.findByRole("menuitem", { name: /Codex/ })).toBeInTheDocument();
	});

	it("disables agent selectors while the initial agent catalog is loading", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") {
				return new Promise(() => {});
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "claude-code" },
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		expect(await screen.findByRole("button", { name: "Worker agent" })).toBeDisabled();
		expect(screen.getByRole("button", { name: "Orchestrator agent" })).toBeDisabled();
	});

	it("orders reviewers using the default agent priority", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		await userEvent.click(await screen.findByRole("button", { name: "Reviewer agent" }));
		const reviewerLabels = (await screen.findAllByRole("menuitem"))
			.map((option) => option.textContent)
			.filter((label) => label !== "Enter model ID…");

		expect(reviewerLabels).toEqual([
			"Codex",
			"Claude Code",
			"OpenCode",
			"DeepSeek",
			"Manage agents…",
		]);
	});

	it("offers unknown-auth agents and management in project settings", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		const workerAgent = await screen.findByRole("button", { name: "Worker agent" });
		await userEvent.click(workerAgent);
		const options = await screen.findAllByRole("menuitem");
		expect(options.map((option) => option.textContent)).toEqual([
			"Claude Code",
			"Codex",
			"OpenCode",
			"DeepSeek",
			"OpenCode 2",
			"Manage agents…",
		]);
		expect(options[4]).not.toHaveAttribute("aria-disabled", "true");
	});

	it("shows DeepSeek as a reviewer option and saves it in the reviewers payload", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		const reviewer = await screen.findByRole("button", { name: "Reviewer agent" });
		await userEvent.click(reviewer);
		const deepseek = await screen.findByRole("menuitem", { name: "DeepSeek" });
		expect(deepseek).not.toHaveAttribute("aria-disabled", "true");
		await userEvent.click(deepseek);
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith(
			"/api/v1/projects/{id}",
			expect.objectContaining({
				body: expect.objectContaining({
					config: expect.objectContaining({ reviewers: [{ harness: "deepseek-harness" }] }),
				}),
			}),
		);
	});

	it("saves a concrete model selected from the inherited reviewer", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") {
				return {
					data: {
						agentId: "codex",
						selectionMode: "catalog",
						models: [
							{ id: "gpt-5", label: "GPT-5", isDefault: true },
							{ id: "gpt-5-mini", label: "GPT-5 Mini" },
						],
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						config: { worker: { agent: "codex" }, orchestrator: { agent: "claude-code" } },
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");
		const reviewer = await screen.findByRole("button", { name: "Reviewer agent" });
		const reviewerModel = await screen.findByRole("button", { name: "Reviewer model" });
		await userEvent.click(reviewerModel);
		await userEvent.click(await screen.findByRole("menuitem", { name: "GPT-5 Mini" }));
		expect(reviewer).toHaveTextContent("Codex");
		expect(reviewerModel).toHaveTextContent("GPT-5 Mini");

		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith(
			"/api/v1/projects/{id}",
			expect.objectContaining({
				body: expect.objectContaining({
					config: expect.objectContaining({
						reviewers: [{ harness: "codex", agentConfig: { model: "gpt-5-mini" } }],
					}),
				}),
			}),
		);
	});

	it("preserves inherited reviewer model and effort when enabling memories", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: { agentId: "codex", selectionMode: "catalog", models: [
				{ id: "default-model", label: "Default model", isDefault: true },
				{ id: "custom-model", label: "Custom model", efforts: ["low", "high"] },
			] } };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one", repo: "",
				config: {
					memoryDirectory: "/memories",
					worker: { agent: "codex", agentConfig: { model: "custom-model", effort: "high" } },
					orchestrator: { agent: "claude-code" },
				},
			} } };
		});

		renderSettings("proj-1", undefined, "agents");
		await waitFor(() => expect(screen.getByRole("button", { name: "Reviewer model" })).toHaveTextContent("Custom model"));
		expect(screen.getByRole("button", { name: "Reviewer Effort" })).toHaveTextContent("High");
		const memories = await screen.findByRole("checkbox", { name: "Use memories" });
		expect(memories).not.toBeChecked();
		await userEvent.click(memories);
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0][1].body.config.reviewers).toEqual([
			{ harness: "codex", agentConfig: { model: "custom-model", effort: "high", useMemories: true } },
		]);
	});

	it("clears the final supporting reviewer without sending an empty extension", async () => {

		try {
			getMock.mockImplementation(async (path: string) => {
				if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
				if (path === "/api/v1/agents/{agent}/models") {
					return { data: { agentId: "codex", selectionMode: "list", models: [{ id: "review-model", label: "Review model", isDefault: true }] } };
				}
				return {
					data: {
						status: "ok",
						project: {
							id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one", repo: "",
							config: {
								defaultBranch: "main",
								worker: { agent: "codex", agentConfig: { model: "review-model" } },
								orchestrator: { agent: "claude-code", agentConfig: { model: "review-model" } },
								reviewers: [{ harness: "codex", agentConfig: { model: "review-model" } }],
								additionalReviewers: [{ harness: "codex", agentConfig: { model: "review-model" } }],
							},
						},
					},
				};
			});
			renderSettings("proj-1", undefined, "agents");
			await waitFor(() => expect(screen.getByRole("button", { name: "Additional reviewer 1 model" })).toHaveTextContent("Review model"));
			await userEvent.click(screen.getByRole("button", { name: "Remove additional reviewer 1" }));
			submitSettings();
			await waitFor(() => expect(putMock).toHaveBeenCalled());
			const config = JSON.parse(JSON.stringify(putMock.mock.calls.at(-1)![1].body.config));
			expect(config).not.toHaveProperty("additionalReviewers");
			expect(config.reviewers[0].harness).toBe("codex");
		} finally {
			vi.unstubAllEnvs();
		}
	});

	it("persists reviewer approval selected from the inherited reviewer after reload", async () => {
		let savedConfig: Record<string, unknown> = {
			worker: { agent: "codex" },
			orchestrator: { agent: "claude-code" },
		};
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") return agentCatalogResponse;
			if (path === "/api/v1/agents/{agent}/models") return { data: { agentId: "codex", selectionMode: "text", models: [] } };
			return { data: { status: "ok", project: {
				id: "proj-1", name: "Project One", kind: "single_repo", path: "/repo/project-one",
				repo: "", config: savedConfig,
			} } };
		});
		putMock.mockImplementation(async (_path: string, request: { body: { config: Record<string, unknown> } }) => {
			savedConfig = request.body.config;
			return { data: { project: {} }, error: undefined };
		});

		const first = render(
			<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
				<TestProjectSettings projectId="proj-1" section="agents" />
			</QueryClientProvider>,
		);
		const approval = await screen.findByRole("button", { name: "Reviewer approval" });
		expect(approval).toHaveTextContent("Auto");
		await chooseOption(approval, "Accept edits");
		submitSettings();
		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(savedConfig.reviewers).toEqual([{ harness: "codex", agentConfig: { permissions: "accept-edits" } }]);

		first.unmount();
		renderSettings("proj-1", undefined, "agents");
		expect(await screen.findByRole("button", { name: "Reviewer approval" })).toHaveTextContent("Accept edits");
	});

	it("hides the DeepSeek reviewer when its binary is missing", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") {
				return {
					data: {
						agents: [agentReadiness("deepseek-harness", "DeepSeek", { installation: "not_installed", authentication: "unknown" })],
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "claude-code" },
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		await userEvent.click(await screen.findByRole("button", { name: "Reviewer agent" }));
		const deepseek = (await screen.findAllByRole("menuitem")).find((option) =>
			option.textContent?.includes("DeepSeek"),
		);
		expect(deepseek).toBeUndefined();
		expect(screen.getByRole("menuitem", { name: "Manage agents…" })).toBeInTheDocument();
	});

	it("hides an installed DeepSeek reviewer until authorization is known", async () => {
		getMock.mockImplementation(async (path: string) => {
			if (path === "/api/v1/agents/readiness") {
				return {
					data: {
						agents: [agentReadiness("deepseek-harness", "DeepSeek", { authentication: "unknown" })],
					},
					error: undefined,
				};
			}
			return {
				data: {
					status: "ok",
					project: {
						id: "proj-1",
						name: "Project One",
						kind: "single_repo",
						path: "/repo/project-one",
						repo: "",
						defaultBranch: "main",
						config: {
							worker: { agent: "codex" },
							orchestrator: { agent: "claude-code" },
						},
					},
				},
				error: undefined,
			};
		});

		renderSettings("proj-1", undefined, "agents");

		await userEvent.click(await screen.findByRole("button", { name: "Reviewer agent" }));
		const deepseek = (await screen.findAllByRole("menuitem")).find((option) =>
			option.textContent?.includes("DeepSeek"),
		);
		expect(deepseek).toBeUndefined();
		expect(screen.getByRole("menuitem", { name: "Manage agents…" })).toBeInTheDocument();
	});

	it("shows scratch identity and saves only scratch-supported settings", async () => {
		mockProject({
			id: "scratch",
			name: "Scratch",
			kind: "scratch",
			path: "/home/me/.ao/scratch/default",
			repo: "",
			defaultBranch: "",
			config: {
				defaultBranch: "main",
				sessionPrefix: "ao",
				env: { FOO: "bar" },
				symlinks: [".env"],
				postCreate: ["npm install"],
				agentRules: "keep work small",
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
				agentConfig: {
					model: "gpt-5-codex",
					permissions: "auto",
				},
				reviewers: [{ harness: "codex" }],
				autoReview: { enabled: true },
				trackerIntake: { enabled: true, provider: "github", assignee: "octocat" },
			},
		});

		renderSettings("scratch");

		expect(await screen.findByText("Project details")).toBeInTheDocument();
		expect(screen.queryByLabelText("Default branch")).not.toBeInTheDocument();
		expect(screen.queryByLabelText("Session and branch prefix")).not.toBeInTheDocument();
		expect(screen.queryByLabelText("Auto-review pull requests")).not.toBeInTheDocument();
		expect(screen.queryByText("Reviewers")).not.toBeInTheDocument();
		expect(screen.queryByText("Tracker intake")).not.toBeInTheDocument();

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock).toHaveBeenCalledWith("/api/v1/projects/{id}", {
			params: { path: { id: "scratch" } },
			body: {
				displayName: "Scratch",
				config: {
					env: { FOO: "bar" },
					sessionPrefix: "ao",
					symlinks: [".env"],
					postCreate: ["npm install"],
					agentRules: "keep work small",
					worker: { agent: "codex", agentConfig: { model: "gpt-5-codex", permissions: "auto" } },
					orchestrator: { agent: "claude-code", agentConfig: { model: "gpt-5-codex", permissions: "auto" } },
					agentConfig: undefined,
				},
			},
		});
		expect(postMock).not.toHaveBeenCalled();
	});

	it("saves GitHub tracker intake settings, deriving the repo from the project's git origin", async () => {
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "git@github.com:acme/project-one.git",
					defaultBranch: "main",
					config: {
						worker: { agent: "codex" },
						orchestrator: { agent: "claude-code" },
					},
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "general");

		await userEvent.click(await screen.findByLabelText("Enable issue intake"));

		// Repository is display-only, derived from the project's own git origin — no input to
		// fill. Assignee is the only eligibility rule in v1.
		expect(screen.getByRole("link", { name: "acme/project-one" })).toHaveAttribute(
			"href",
			"https://github.com/acme/project-one",
		);
		await userEvent.click(await screen.findByRole("button", { name: "Add assignee" }));
		await userEvent.type(screen.getByLabelText("Assignee"), "octocat");

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const body = putMock.mock.calls[0]?.[1]?.body;
		expect(body.config.trackerIntake).toEqual({
			enabled: true,
			assignee: "octocat",
		});
	});

	it("hides the intake section entirely when the daemon gate is off", async () => {
		trackerIntakeGate.enabled = false;
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "git@github.com:acme/project-one.git",
					defaultBranch: "main",
					config: { worker: { agent: "codex" }, orchestrator: { agent: "claude-code" } },
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "general");

		expect(await screen.findByText("Pull requests")).toBeInTheDocument();
		expect(screen.queryByText("Issues")).not.toBeInTheDocument();
		expect(screen.queryByLabelText("Enable issue intake")).not.toBeInTheDocument();
	});

	it("still saves other settings when the gate is off and stored intake lacks an assignee", async () => {
		trackerIntakeGate.enabled = false;
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "git@github.com:acme/project-one.git",
					defaultBranch: "main",
					config: {
						worker: { agent: "codex" },
						orchestrator: { agent: "claude-code" },
						trackerIntake: { enabled: true },
					},
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "general");
		expect(await screen.findByText("Pull requests")).toBeInTheDocument();

		const prefix = await beginEdit("Session and branch prefix");
		await userEvent.clear(prefix);
		await userEvent.type(prefix, "gated");
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		expect(putMock.mock.calls[0]?.[1]?.body.config.trackerIntake).toEqual({ enabled: true });
	});

	it("preserves explicit provider and unmodeled tracker intake fields on save", async () => {
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "git@gitlab.example.com:acme/project-one.git",
					defaultBranch: "main",
					config: {
						worker: { agent: "codex" },
						orchestrator: { agent: "claude-code" },
						trackerIntake: {
							enabled: true,
							provider: "gitlab",
							repo: "acme/project-one",
							assignee: "octocat",
							labels: ["agent-ready"],
						},
					},
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "general");
		await screen.findByRole("button", { name: "Edit Project name" });
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		const body = putMock.mock.calls[0]?.[1]?.body;
		expect(body.config.trackerIntake).toEqual({
			enabled: true,
			provider: "gitlab",
			repo: "acme/project-one",
			assignee: "octocat",
			labels: ["agent-ready"],
		});
	});

	it("does not save or show a save error when intake is enabled with no assignee yet", async () => {
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "git@github.com:acme/project-one.git",
					defaultBranch: "main",
					config: {
						worker: { agent: "codex" },
						orchestrator: { agent: "claude-code" },
					},
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", undefined, "general");

		await userEvent.click(await screen.findByLabelText("Enable issue intake"));
		submitSettings();

		expect(screen.queryByText("Enabling intake requires an assignee.")).not.toBeInTheDocument();
		expect(putMock).not.toHaveBeenCalled();
	});

	it("restarts when the saved orchestrator agent already differs from the running orchestrator", async () => {
		getMock.mockResolvedValue({
			data: {
				status: "ok",
				project: {
					id: "proj-1",
					name: "Project One",
					kind: "single_repo",
					path: "/repo/project-one",
					repo: "",
					defaultBranch: "main",
					config: {
						worker: { agent: "codex" },
						orchestrator: { agent: "opencode-v2" },
					},
				},
			},
			error: undefined,
		});

		renderSettings("proj-1", [
			{
				id: "proj-1",
				name: "Project One",
				path: "/repo/project-one",
				orchestratorAgent: "opencode-v2",
				sessions: [
					{
						id: "proj-1-orchestrator",
						workspaceId: "proj-1",
						workspaceName: "Project One",
						title: "Orchestrator",
						provider: "claude-code",
						kind: "orchestrator",
						branch: "ao/proj-1-orchestrator",
						status: "working",
						createdAt: "2026-07-03T00:00:00Z",
						updatedAt: "2026-07-03T00:00:00Z",
						prs: [],
					},
				],
			},
		], "agents");

		const orchestratorAgent = await screen.findByRole("button", { name: "Orchestrator agent" });
		expect(orchestratorAgent).toHaveTextContent("OpenCode 2");

		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		expect(postMock).toHaveBeenCalledWith("/api/v1/orchestrators", {
			body: { projectId: "proj-1", clean: true },
		});
		await expectReplacementWithoutNavigation();
	});

	it("navigates to the replacement orchestrator after changing the default agent", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});

		renderSettings("proj-1", undefined, "agents");

		const orchestratorAgent = await screen.findByRole("button", { name: "Orchestrator agent" });
		await chooseOption(orchestratorAgent, "OpenCode 2");
		submitSettings();

		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		await expectReplacementWithoutNavigation();
		expect(setOrchestratorReplacementErrorMock).not.toHaveBeenCalled();
	});

	it("keeps the config save successful when orchestrator replacement fails", async () => {
		mockProject({
			id: "proj-1",
			name: "Project One",
			kind: "single_repo",
			path: "/repo/project-one",
			repo: "",
			defaultBranch: "main",
			config: {
				worker: { agent: "codex" },
				orchestrator: { agent: "claude-code" },
			},
		});
		postMock.mockResolvedValue({
			data: undefined,
			error: {
				code: "ORCHESTRATOR_SPAWN_FAILED",
				message: "missing opencode-v2 binary",
				requestId: "request-42",
			},
			response: { status: 500 },
		});

		const queryClient = renderSettings("proj-1", undefined, "agents");
		const invalidateSpy = vi.spyOn(queryClient, "invalidateQueries");

		const orchestratorAgent = await screen.findByRole("button", { name: "Orchestrator agent" });
		await chooseOption(orchestratorAgent, "OpenCode 2");
		submitSettings();

		await waitFor(() => expect(putMock).toHaveBeenCalledTimes(1));
		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		expect(await screen.findByText("Saved")).toBeInTheDocument();
		expect(await screen.findByText("Orchestrator restart failed: missing opencode-v2 binary")).toBeInTheDocument();
		expect(screen.queryByText("Save failed")).not.toBeInTheDocument();
		expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ["project", "proj-1"] });
		expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: workspaceQueryKey });
		expect(closeSettingsMock).not.toHaveBeenCalled();
		expect(setOrchestratorReplacementErrorMock).toHaveBeenCalledWith("proj-1", {
			message: "missing opencode-v2 binary",
			code: "ORCHESTRATOR_SPAWN_FAILED",
			requestId: "request-42",
		});
	});
});
