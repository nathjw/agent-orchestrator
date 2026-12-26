import { apiErrorException } from "../lib/api-error-exception";
import { Dialog } from "radix-ui";
import { Dialog as NavigationDialog } from "./ui/dialog";
import { AnimatePresence, motion } from "motion/react";
import {
	CheckCircle2,
	CircleDashed,
	ChevronRight,
	Folder,
	FolderClosed,
	Folders,
	GitFork,
	Globe,
	Lock,
	XCircle,
} from "@/components/app-icons";
import { useEffect, useReducer, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import type { components } from "../../api/schema";
import { useProjectAgentDefaults } from "../hooks/useAgentReadinessQuery";
import { useSettings } from "../hooks/useSettings";
import { type CloneProgress, usePreparedClone } from "../hooks/usePreparedClone";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorCode, apiErrorMessage } from "../lib/api-client";
import { useUiStore } from "../stores/ui-store";
import {
	onboardingPanelClass,
	onboardingPanelDescriptionClass,
	onboardingPanelTitleClass,
} from "../lib/onboarding-ui";
import { cn } from "../lib/utils";
import type { ProjectKind } from "../types/workspace";
import { CreateProjectAgentSheet, type CreateProjectSetup } from "./CreateProjectAgentSheet";
import { RemoteDirectoryPicker } from "./RemoteDirectoryPicker";
import CloneRepositoryDialog, { type CloneRepositoryDetails, type CloneRepositorySelection } from "./CloneRepositoryDialog";
import { PathRow } from "./PathRow";
import { Button } from "./ui/button";
import { CloseButton } from "./ui/close-button";
import { Checkbox } from "./ui/checkbox";
import { Input } from "./ui/input";
import { Label } from "./ui/label";
import { Pressable } from "./ui/pressable";
import { Switch } from "./ui/switch";

// The reviewer is set only when the project starts on its default agents
// (Developer Mode); the setup sheet asks for the worker and orchestrator only.
type ProjectAgents = CreateProjectSetup & {
	workerAgent: string;
	orchestratorAgent: string;
	reviewerAgent?: string;
};
export type CreateProjectInput = {
	path: string;
	asWorkspace?: boolean;
	workspaceRepoNames?: string[];
	clonePreparationId?: string;
} & ProjectAgents;

const GIT_PREPARATION_ACTIONS = ["git_init", "git_commit", "create_remote_repository", "set_remote"] as const;
const GIT_ACTION_LABELS: Record<string, string> = {
	git_init: "Git initialization", git_commit: "Initial commit", create_remote_repository: "Create remote repository", set_remote: "Remote setup",
};
type ImportValidationResult = components["schemas"]["ImportValidationResult"];
type GitPreparationEvent = components["schemas"]["GitPreparationEvent"];
type ProjectImportStep = "blocked" | "prepare_git";
type CreateProjectView = "source" | "clone" | "folder" | ProjectImportStep | null;
type CreateProjectViewAction =
	| { type: "open"; view: Exclude<CreateProjectView, null> }
	| { type: "close"; view: Exclude<CreateProjectView, null> }
	| { type: "closeProjectImport" };
type DisplayImportRepo = ReturnType<typeof workspaceImportRepos>[number];
type ProjectGitHubRepository = { owner: string; name: string; private: boolean };

type ProjectSource = "clone" | "local" | "workspace";

type RemoteBrowseRequest = { kind: ProjectKind; preserveCurrentDialog: boolean } | { kind: "clone_destination" };

function initialCloneDetails(): CloneRepositoryDetails {
	return { remoteUrl: "", destinationParent: "" };
}

function createProjectViewReducer(state: CreateProjectView, action: CreateProjectViewAction): CreateProjectView {
	if (action.type === "open") return action.view;
	if (action.type === "closeProjectImport") return state === "blocked" || state === "prepare_git" ? null : state;
	return state === action.view ? null : state;
}

// Shared create-project flow. The daemon owner determines the folder picker,
// Git preparation, and agent catalog; the screens stay the same.
export function CreateProjectFlow({
	agentDefaults,
	connected = true,
	hostId,
	hostLabel,
	initialOpen = false,
	onCreateProject,
	onInitializeProject,
	openSignal,
}: {
	agentDefaults?: { workerAgent: string; orchestratorAgent: string; reviewerAgent?: string };
	connected?: boolean;
	hostId: string;
	hostLabel?: string;
	initialOpen?: boolean;
	onCreateProject: (input: CreateProjectInput) => Promise<void>;
	onInitializeProject: (path: string) => Promise<void>;
	// Monotonic counter: each new value opens the flow programmatically (the ⌘N
	// "no project in scope" fallback). Lets the shortcut reuse the sidebar's own
	// create-project flow instead of a separate delegating component.
	openSignal?: number;

}) {
	const [error, setError] = useState<string | null>(null);
	const [activeView, dispatchView] = useReducer(createProjectViewReducer, initialOpen ? "source" : null);
	const modePickerOpen = activeView === "source";
	const cloneDialogOpen = activeView === "clone";
	const [cloneDetails, setCloneDetails] = useState<CloneRepositoryDetails>(() => initialCloneDetails());
	const [cloneSelection, setCloneSelection] = useState<CloneRepositorySelection | null>(null);
	const [cloneActivity, setCloneActivity] = useState<"cloning" | "validating" | null>(null);
	const [cloneProgress, setCloneProgress] = useState<CloneProgress | null>(null);
	const [cloneRegistrationFailed, setCloneRegistrationFailed] = useState(false);
	const preparedClone = usePreparedClone(hostId);
	const [remoteBrowse, setRemoteBrowse] = useState<RemoteBrowseRequest | null>(null);
	const folderPickerOpen = activeView === "folder";
	const [childTransitioning, setChildTransitioning] = useState(false);
	const [selectedKind, setSelectedKind] = useState<ProjectKind>("single_repo");
	const [selectedPath, setSelectedPath] = useState<string | null>(null);
	const [validationScan, setValidationScan] = useState<{ path: string } | null>(null);
	const [workspaceRepoNames, setWorkspaceRepoNames] = useState<string[]>([]);
	const [projectValidation, setProjectValidation] = useState<ImportValidationResult | null>(null);
	const projectImportStep = activeView === "blocked" || activeView === "prepare_git" ? activeView : null;
	const [projectPrepEvents, setProjectPrepEvents] = useState<GitPreparationEvent[]>([]);
	const [projectApprovedActions, setProjectApprovedActions] = useState<string[]>([]);
	const [projectRemoteUrl, setProjectRemoteUrl] = useState("");
	const [projectGitHubRepo, setProjectGitHubRepo] = useState<ProjectGitHubRepository | null>(null);
	const [shakePhase, setShakePhase] = useState<"pending" | "active" | null>(null);
	const projectImportShake = shakePhase === "active";
	useEffect(() => {
		if (shakePhase === null) return;
		if (shakePhase === "pending") {
			const frame = window.requestAnimationFrame(() => setShakePhase("active"));
			return () => window.cancelAnimationFrame(frame);
		}
		const timer = window.setTimeout(() => setShakePhase(null), 320);
		return () => window.clearTimeout(timer);
	}, [shakePhase]);
	const [isChoosingPath, setIsChoosingPath] = useState(false);
	const [isCreating, setIsCreating] = useState(false);
	const [isInitializing, setIsInitializing] = useState(false);
	const [isPreparingGit, setIsPreparingGit] = useState(false);
	const [repositorySetup, setRepositorySetup] = useState<"NOT_A_GIT_REPO" | "PROJECT_UNBORN" | null>(null);
	const [repositorySetupWarning, setRepositorySetupWarning] = useState<string | null>(null);
	const projectImportOpen = projectImportStep !== null && projectValidation !== null;
	const folderDialogOpen = folderPickerOpen && validationScan !== null;
	const isBusy = isChoosingPath || isCreating || isInitializing || isPreparingGit || preparedClone.isCleaning;
	// Developer Mode previews the automatic flow: the project starts on the most
	// preferred ready agent without asking. Otherwise the setup sheet asks for
	// the worker and orchestrator agents.
	const automaticAgents = useUiStore((state) => state.developerMode);
	// Refresh agent checks while the flow is open so the project starts on the
	// best agent this machine (or host) has right now, not a stale snapshot.
	const loadAgentDefaults = useProjectAgentDefaults(
		automaticAgents && (activeView !== null || selectedPath !== null) && connected,
		hostId,
	);
	const { settings: flowSettings, isLoading: settingsLoading } = useSettings(hostId);
	const intakeVisible = !!flowSettings?.trackerIntakeEnabled;
	// Without agent pickers the sheet only asks for tracker intake, shows a
	// repository setup notice, or reports a failed create. With none of those
	// there is nothing to decide, so the project is created as soon as its folder
	// is chosen. While settings still load the sheet stays up, so the wait is
	// visible and can be cancelled.
	const sheetNeeded = !automaticAgents || intakeVisible || repositorySetup !== null || error !== null;
	const sheetOpen = selectedPath !== null && (sheetNeeded || settingsLoading);
	const autoCreatedPath = useRef<string | null>(null);
	const setModePickerOpen = (open: boolean) => dispatchView(open ? { type: "open", view: "source" } : { type: "close", view: "source" });
	const setCloneDialogOpen = (open: boolean) => dispatchView(open ? { type: "open", view: "clone" } : { type: "close", view: "clone" });
	const setFolderPickerOpen = (open: boolean) => dispatchView(open ? { type: "open", view: "folder" } : { type: "close", view: "folder" });
	const setProjectImportStep = (step: ProjectImportStep | null) => dispatchView(step ? { type: "open", view: step } : { type: "closeProjectImport" });

	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	// Settings opens as a page in the center pane; this flow stays mounted under it,
	// so its modals and backdrop step aside instead of covering the page.
	const settingsOpen = useUiStore((state) => state.settingsModal?.scope === "global");
	const resetProjectImportState = () => {
		setCloneRegistrationFailed(false);
		setProjectValidation(null);
		setWorkspaceRepoNames([]);
		setProjectImportStep(null);
		setProjectPrepEvents([]);
		setProjectApprovedActions([]);
		setProjectRemoteUrl("");
		setProjectGitHubRepo(null);
		setShakePhase(null);
	};

	const reportProjectError = (message: string) => {
		setError(message);
		showGlobalToast("Project setup failed", message, "error");
		setShakePhase("pending");
	};

	const abandonPreparedClone = async (): Promise<boolean> => {
		try {
			await preparedClone.cleanup();
			return true;
		} catch (err) {
			reportProjectError(apiErrorMessage(err, "Could not add project"));
			return false;
		}
	};

	const transitionToChild = (open: () => void) => {
		setChildTransitioning(true);
		window.setTimeout(() => {
			open();
			setChildTransitioning(false);
		}, 80);
	};
	const transitionFromFolder = (open: () => void) => {
		setFolderPickerOpen(false);
		if (cloneDialogOpen) {
			setCloneDialogOpen(false);
		}
		transitionToChild(open);
	};

	const selectSource = async (source: ProjectSource) => {
		if (preparedClone.current() && !(await abandonPreparedClone())) return;
		setError(null);
		setValidationScan(null);
		resetProjectImportState();
		if (source === "clone") {
			setCloneDetails(initialCloneDetails());
			setCloneSelection(null);
			transitionToChild(() => setCloneDialogOpen(true));
			return;
		}
		setCloneSelection(null);
		preparedClone.complete();
		void chooseDirectory(source === "workspace" ? "workspace" : "single_repo");
	};

	const chooseDirectory = async (kind: ProjectKind, presetPath?: string, preserveCurrentDialog = false) => {
		if (!presetPath) {
			setRemoteBrowse({ kind, preserveCurrentDialog });
			return;
		}
		if (!preserveCurrentDialog) {
			setError(null);
			setValidationScan(null);
			resetProjectImportState();
			setRepositorySetup(null);
			setRepositorySetupWarning(null);
			setSelectedKind(kind);
		}
		setIsChoosingPath(true);
		try {
			if (!connected) throw new Error("Connect this remote host before starting a task.");
			const path = presetPath;
			if (path && kind === "single_repo") {
				const validation = await validateImportFolder(path, "project", hostId);
				const applyProjectValidation = () => {
					setError(null);
					setValidationScan(null);
					resetProjectImportState();
					setRepositorySetup(null);
					setRepositorySetupWarning(null);
					setSelectedKind(kind);
					setProjectValidation(validation);
					setProjectPrepEvents([]);
					setProjectApprovedActions(validation.root.requiredActions);
					const needsRemoteSetup = importNeedsRemoteSetup(validation.root.requiredActions);
					const githubRepo = needsRemoteSetup ? defaultProjectGitHubRepository(validation.root.repoPath) : null;
					setProjectGitHubRepo(githubRepo);
					setProjectRemoteUrl(needsRemoteSetup && githubRepo ? githubRepositoryRemoteUrl(githubRepo) : "");
				};
				if (!preserveCurrentDialog) applyProjectValidation();
				const openProjectStep = (step: ProjectImportStep) => {
					if (preserveCurrentDialog) transitionFromFolder(() => {
						applyProjectValidation();
						setProjectImportStep(step);
					});
					else setProjectImportStep(step);
				};
				if (!validation.isValid || validation.nextStep === "error") {
					reportProjectError(importValidationMessage(validation));
					openProjectStep("blocked");
					return;
				}
				if (validation.nextStep === "choose_import_kind") {
					openProjectStep("blocked");
					return;
				}
				if (validation.nextStep === "prepare_git") {
					openProjectStep("prepare_git");
					return;
				}
				if (validation.warning) {
					openProjectStep("blocked");
					return;
				}
				if (preserveCurrentDialog) {
					setModePickerOpen(false);
					transitionFromFolder(() => {
						applyProjectValidation();
						setSelectedPath(path);
					});
					return;
				}
			}
			if (path && kind === "workspace") {
				try {
					const validation = await validateImportFolder(path, "workspace", hostId);
					const selectedNames = workspaceImportRepos(validation).filter(isSelectableWorkspaceRepo).map((repo) => repo.name);
					setWorkspaceRepoNames(selectedNames);
					setValidationScan({ path: validation.root.repoPath });
					setProjectValidation(validation);
					setProjectPrepEvents([]);
					setProjectApprovedActions(validation.root.requiredActions);
					setProjectRemoteUrl("");
					setProjectGitHubRepo(null);
					if (workspaceSelectionBlocked(validation, selectedNames) && !validation.blockingErrors.includes("WORKSPACE_CHILD_REPO_REQUIRED")) {
						reportProjectError(importValidationMessage(validation));
					}
					setFolderPickerOpen(true);
					return;
				} catch (err) {
					setValidationScan({ path });
					setError(err instanceof Error ? err.message : "Could not add project");
					setFolderPickerOpen(true);
					return;
				}
			}
			if (path) {
				setModePickerOpen(false);
				if (preserveCurrentDialog) transitionFromFolder(() => setSelectedPath(path));
				else {
					setSelectedPath(path);
					setFolderPickerOpen(false);
				}
			}
		} catch (err) {
			reportProjectError(err instanceof Error ? err.message : "Could not add project");
		} finally {
			setIsChoosingPath(false);
		}
	};

	const startFlow = () => {
		resetProjectImportState();
		setCloneDetails(initialCloneDetails());
		setError(null);
		setCloneSelection(null);
		setModePickerOpen(true);
	};

	// Seed with the current value so we never open on mount; open when it changes.
	const lastOpenSignal = useRef(openSignal);
	useEffect(() => {
		if (openSignal === undefined || openSignal === lastOpenSignal.current) return;
		lastOpenSignal.current = openSignal;
		startFlow();
	}, [openSignal]);

	const createProject = async (setup: CreateProjectSetup) => {
		if (!selectedPath || isCreating || isInitializing) return;
		setError(null);
		setIsCreating(true);
		useUiStore.getState().setProjectCreationPending(true);
		try {
			const selection: ProjectAgents = automaticAgents
				? { ...(await loadAgentDefaults()), ...agentDefaults, ...setup }
				: { ...setup, workerAgent: setup.workerAgent ?? "", orchestratorAgent: setup.orchestratorAgent ?? "" };
			if (cloneSelection) {
				const prepared = preparedClone.current();
				if (!prepared) throw new Error("Could not add project");
				for (let attempt = 0; ; attempt++) {
					try {
						await onCreateProject({ path: selectedPath, clonePreparationId: prepared.preparationId, ...selection });
						break;
					} catch (err: unknown) {
						if (attempt === 2 || !(err instanceof TypeError || apiErrorCode(err) === "SERVICE_UNAVAILABLE")) throw err;
						await new Promise((resolve) => window.setTimeout(resolve, (attempt + 1) * 1000));
					}
				}
				setSelectedPath(null);
				setCloneSelection(null);
				preparedClone.complete();
				return;
			}
			if (selectedKind === "single_repo" && repositorySetup) {
				setIsCreating(false);
				setIsInitializing(true);
				await onInitializeProject(selectedPath);
				setRepositorySetup(null);
				setRepositorySetupWarning(null);
				setIsInitializing(false);
				setIsCreating(true);
			}
		await onCreateProject({
			path: selectedPath,
			asWorkspace: selectedKind === "workspace",
			...(selectedKind === "workspace" ? { workspaceRepoNames } : {}),
			...selection,
		});
			setSelectedPath(null);
		} catch (err) {
			const code = err instanceof Error && "code" in err ? (err.code as string | undefined) : undefined;
			const message = cloneSelection
				? `Project setup failed. Your checkout is safe at ${selectedPath}. ${safeProjectCreationError(apiErrorMessage(err), "Orchestrator could not create this project. Try again.")}`
				: apiErrorMessage(err, "Could not add project");
			if (!cloneSelection && selectedKind === "single_repo" && isRepositorySetupRecoveryCode(code)) {
				setRepositorySetup(code);
			}
			if (cloneSelection) {
				setCloneRegistrationFailed(true);
				reportProjectError(message);
			}
			else if (selectedKind === "single_repo") reportProjectError(safeProjectCreationError(
				message,
				"Orchestrator could not create this project. Try again.",
				code,
			));
			else reportProjectError(message);
			if (!cloneSelection && selectedKind !== "single_repo") {
				setValidationScan(null);
				setFolderPickerOpen(false);
				setModePickerOpen(true);
				setSelectedPath(null);
			}
		} finally {
			useUiStore.getState().setProjectCreationPending(false);
			setIsCreating(false);
			setIsInitializing(false);
		}
	};

	useEffect(() => {
		if (selectedPath === null) {
			autoCreatedPath.current = null;
			return;
		}
		if (sheetNeeded || settingsLoading || isCreating || isInitializing) return;
		if (autoCreatedPath.current === selectedPath) return;
		autoCreatedPath.current = selectedPath;
		void createProject({});
	}, [selectedPath, sheetNeeded, settingsLoading, isCreating, isInitializing]);

	const prepareClone = async (next: CloneRepositorySelection) => {
		if (!connected) {
			reportProjectError("Connect this remote host before starting a task.");
			return;
		}
		const previous = preparedClone.current();
		if (previous && !preparedClone.matches(next) && !(await abandonPreparedClone())) return;
		setError(null);
		setCloneRegistrationFailed(false);
		setIsPreparingGit(true);
		setCloneActivity(preparedClone.current() ? "validating" : "cloning");
		setCloneProgress(null);
		let clonedPath: string | null = null;
		try {
			const data = preparedClone.current() ?? await preparedClone.prepare(next.remoteUrl, next.destinationParent, setCloneProgress);
			clonedPath = data.path;
			setCloneActivity("validating");
			const validation = await validateImportFolder(data.path, "project", hostId);
			setCloneDialogOpen(false);
			setCloneSelection(next);
			setSelectedKind("single_repo");
			setModePickerOpen(false);
			setProjectValidation(validation);
			setProjectPrepEvents([]);
			setProjectApprovedActions(validation.root.requiredActions);
			setProjectRemoteUrl(validation.root.requiredActions.includes("set_remote") ? next.remoteUrl : "");
			if (!validation.isValid || validation.nextStep === "error") {
				reportProjectError(importValidationMessage(validation));
				setProjectImportStep("blocked");
				return;
			}
			if (validation.nextStep === "prepare_git") {
				setProjectImportStep("prepare_git");
				return;
			}
			setSelectedPath(data.path);
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				setError("Clone cancelled. You can retry or change the URL and destination.");
			} else {
				reportProjectError(clonedPath
					? `The repository was cloned to ${clonedPath}, but Orchestrator could not check it. Retry to check this checkout again without cloning.`
					: apiErrorCode(err) === "GIT_CLONE_TIMED_OUT"
						? "Cloning took too long and was stopped. Check your network connection and try again."
						: safeProjectCreationError(apiErrorMessage(err), "Could not clone this repository. Check the URL, your Git credentials, and your network connection."));
			}
			setCloneDialogOpen(true);
		} finally {
			setCloneActivity(null);
			setCloneProgress(null);
			setIsPreparingGit(false);
		}
	};

	const reopenSourcePicker = async () => {
		if (!(await abandonPreparedClone())) return;
		setCloneSelection(null);
		resetProjectImportState();
		setModePickerOpen(true);
	};

	const leaveCloneDialog = async (back: boolean) => {
		if (!(await abandonPreparedClone())) return;
		setError(null);
		setCloneDialogOpen(false);
		setCloneSelection(null);
		setCloneDetails(initialCloneDetails());
		if (back) setModePickerOpen(true);
	};

	const tryProjectAsWorkspace = () => {
		if (!projectValidation) return;
		void chooseDirectory("workspace", projectValidation.root.repoPath);
	};

	const prepareProjectGit = async () => {
		if (!projectValidation) return;
		if (!connected) {
			reportProjectError("Connect this remote host before starting a task.");
			return;
		}
		setError(null);
		const needsRemoteSetup = importNeedsRemoteSetup(projectValidation.root.requiredActions);
		const githubRepository = needsRemoteSetup && projectGitHubRepo
			? { ...projectGitHubRepo, name: normalizeGitHubRepositoryName(projectGitHubRepo.name) }
			: null;
		const remoteUrl = githubRepository ? githubRepositoryRemoteUrl(githubRepository) : projectRemoteUrl.trim();
		if (remoteUrl !== "" && !isValidProjectRemote(remoteUrl)) {
			reportProjectError("Enter a valid HTTPS, SSH, Git, or file URL.");
			return;
		}
		setProjectPrepEvents((current) => mergePreparationEvents(current, projectRequestedActionEvents(
			projectValidation.root.repoPath,
			projectValidation.root.requiredActions,
		)));
		setIsPreparingGit(true);
		try {
			let currentValidation = projectValidation;
			while (currentValidation.nextStep === "prepare_git") {
				const activeAction = orderedProjectActions(currentValidation.root.requiredActions)[0];
				if (!activeAction) throw new Error("Could not add project");
				setProjectPrepEvents((current) => mergePreparationEvents(current, [{
					repoPath: currentValidation.root.repoPath,
					action: activeAction as GitPreparationEvent["action"],
					state: "running",
				}]));
				const { data, error: apiError } = await clientForSessionHost(hostId).POST("/api/v1/imports/prepare-git", {
					body: {
						importKind: "project",
						path: currentValidation.root.repoPath,
							approvedActions: projectApprovedActions,
							remoteUrl: remoteUrl || undefined,
							githubRepository: githubRepository ?? undefined,
							stepwise: true,
						},
				});
				if (apiError || !data) throw apiErrorException(apiError, "Could not add project");
				setProjectPrepEvents((current) => mergePreparationEvents(current, data.events));
				setProjectValidation(data.validation);
				setProjectApprovedActions(data.validation.root.requiredActions);
				const failed = data.events.find((event) => event.state === "error");
				if (failed) {
					reportProjectError(projectPreparationFailureMessage(failed));
					return;
				}
				if (!data.validation.isValid || data.validation.nextStep === "error") {
					reportProjectError(importValidationMessage(data.validation));
					setProjectImportStep("blocked");
					return;
				}
				if (data.validation.nextStep !== "prepare_git" && data.validation.nextStep !== "continue") {
					throw new Error("Could not add project");
				}
				if (data.validation.nextStep === "prepare_git" && orderedProjectActions(data.validation.root.requiredActions)[0] === activeAction) {
					throw new Error("Could not add project");
				}
				currentValidation = data.validation;
			}
			setModePickerOpen(false);
			setProjectImportStep(null);
			setSelectedPath(currentValidation.root.repoPath);
		} catch (err) {
			reportProjectError(err instanceof Error ? err.message : "Could not add project");
		} finally {
			setIsPreparingGit(false);
		}
	};
	return (
		<>
			{!isCreating && !isInitializing ? <CreateProjectFlowBackdrop open={!settingsOpen && (modePickerOpen || cloneDialogOpen || folderDialogOpen || selectedPath !== null || childTransitioning || projectImportOpen || remoteBrowse !== null)} /> : null}
			<CreateProjectSourceDialog
				childOpen={childTransitioning || cloneDialogOpen || folderDialogOpen || projectImportOpen || selectedPath !== null || remoteBrowse !== null}
				closeDisabled={isBusy}
				disabled={isBusy || !connected}
				hostLabel={hostLabel}
				open={modePickerOpen && !settingsOpen}
				onOpenChange={(open) => {
					if (isBusy) return;
					setModePickerOpen(open);
				}}
				onSelect={selectSource}
			/>
			{cloneDialogOpen ? (
				<CloneRepositoryDialog
					onChooseRemoteDestination={() => setRemoteBrowse({ kind: "clone_destination" })}
					disabled={isBusy}
					cloning={cloneActivity === "cloning"}
					error={error}
					onBack={() => {
						void leaveCloneDialog(true);
					}}
					onChange={(next) => {
						setCloneDetails(next);
						setError(null);
					}}
					onClose={() => {
						void leaveCloneDialog(false);
					}}
					onCheckDestination={preparedClone.checkDestination}
					onUseExisting={(path) => {
						setError(null);
						setCloneSelection(null);
						void chooseDirectory("single_repo", path, true);
					}}
					onCancel={preparedClone.cancel}
					activity={cloneActivity}
					progress={cloneProgress}
					onContinue={(next) => void prepareClone(next)}
					onError={reportProjectError}
					open={cloneDialogOpen && !settingsOpen}
					shake={projectImportShake}
					value={cloneDetails}
				/>
			) : null}
			<CreateProjectFolderDialog
				selectedRepoNames={workspaceRepoNames}
				onRepoSelectionChange={setWorkspaceRepoNames}
				disabled={isBusy}
				error={error}
				kind={selectedKind}
				open={folderDialogOpen && !settingsOpen}
				scan={validationScan}
				validation={projectValidation}
				isPreparingGit={isPreparingGit}
				shake={projectImportShake}
				onContinueAsProject={() => {
					if (projectValidation) void chooseDirectory("single_repo", projectValidation.root.repoPath, true);
				}}
				onContinue={() => {
					if (!validationScan) return;
					if (selectedKind === "workspace") {
						if (workspaceRepoNames.length === 0) return;
						setFolderPickerOpen(false);
						setModePickerOpen(false);
						setSelectedPath(validationScan.path);
						return;
					}
					setFolderPickerOpen(false);
					setSelectedPath(validationScan.path);
					setModePickerOpen(false);
				}}
				onBack={() => {
					setError(null);
					setValidationScan(null);
					setModePickerOpen(true);
				}}
				onChooseFolder={() => void chooseDirectory(selectedKind)}
				onOpenChange={(open) => {
					if (!isBusy) {
						setFolderPickerOpen(open);
						if (!open) {
							setError(null);
							setValidationScan(null);
						}
					}
				}}
			/>
			<ProjectImportDialog
				disabled={isBusy}
				approvedActions={projectApprovedActions}
				onBack={() => void reopenSourcePicker()}
				onChangeApprovedActions={setProjectApprovedActions}
				onChangeFolder={() => void chooseDirectory("single_repo")}
				onChangeGitHubRepository={setProjectGitHubRepo}
				onChangeRemote={setProjectRemoteUrl}
				onContinue={() => void prepareProjectGit()}
				onContinueProject={() => {
					if (projectValidation?.root.requiredActions.length) {
						setProjectImportStep("prepare_git");
					} else if (projectValidation) {
						setModePickerOpen(false);
						setProjectImportStep(null);
						setSelectedPath(projectValidation.root.repoPath);
					}
				}}
				shake={projectImportShake}
				onOpenChange={(open) => {
					if (isBusy) return;
					if (!open) {
						void (async () => {
							if (!(await abandonPreparedClone())) return;
							setCloneSelection(null);
							resetProjectImportState();
							setError(null);
						})();
					}
				}}
				onTryWorkspace={tryProjectAsWorkspace}
				open={projectImportOpen && !settingsOpen}
				githubRepository={projectGitHubRepo}
				remoteUrl={projectRemoteUrl}
				step={projectImportStep}
				isPreparingGit={isPreparingGit}
				events={projectPrepEvents}
				validation={projectValidation}
			/>
			<CreateProjectAgentSheet initialAgents={agentDefaults}
				preparedClonePath={cloneSelection ? selectedPath ?? undefined : undefined}
				onKeepCheckout={cloneRegistrationFailed ? async () => {
					if (!(await abandonPreparedClone())) return;
					setSelectedPath(null);
					setCloneSelection(null);
					setCloneRegistrationFailed(false);
					setError(null);
				} : undefined}
				chooseAgents={!automaticAgents}
				connected={connected}
				error={error}
				hostId={hostId}
				intakeVisible={intakeVisible}
				settingsLoading={settingsLoading}
				isCreating={isCreating}
				isInitializing={isInitializing}
				kind={selectedKind}
				shake={projectImportShake}
				onOpenChange={(open) => {
					if (!open) {
						void (async () => {
							if (!(await abandonPreparedClone())) return;
							setSelectedPath(null);
							setCloneSelection(null);
							resetProjectImportState();
							if (!folderPickerOpen) setError(null);
						})();
					}
				}}
					onBack={
					cloneSelection
						? () => {
								void (async () => {
									if (!(await abandonPreparedClone())) return;
									setCloneSelection(null);
									setSelectedPath(null);
									setCloneDetails(initialCloneDetails());
									setCloneDialogOpen(true);
								})();
							}
						: undefined
				}
				onSubmit={createProject}
				open={sheetOpen}
				path={selectedPath}
				repositorySetupNeeded={repositorySetup !== null}
				repositorySetupWarning={repositorySetupWarning}
			/>
			{remoteBrowse ? <RemoteDirectoryPicker
				key={`${hostId}:${remoteBrowse.kind}`}
				hostId={hostId}
				hostLabel={hostLabel ?? hostId}
				connected={connected}
				initialPath={remoteBrowse.kind === "clone_destination" ? cloneDetails.destinationParent : ""}
				onClose={() => setRemoteBrowse(null)}
				onChoose={(path) => {
					setRemoteBrowse(null);
					if (remoteBrowse.kind === "clone_destination") setCloneDetails((current) => ({ ...current, destinationParent: path }));
					else void chooseDirectory(remoteBrowse.kind, path, remoteBrowse.preserveCurrentDialog);
				}}
			/> : null}
		</>
	);
}

function isRepositorySetupRecoveryCode(code: string | undefined): code is "NOT_A_GIT_REPO" | "PROJECT_UNBORN" {
	return code === "NOT_A_GIT_REPO" || code === "PROJECT_UNBORN";
}

function safeProjectCreationError(message: string, fallback: string, code?: string): string {
	const cleaned = message
		.replace(/^Setup failed:\s*/i, "")
		.replace(/\s*\([A-Z][A-Z0-9_]+\)\s*$/, "")
		.trim();
	if (
		code !== undefined ||
		cleaned === "" ||
		/\b(?:request[_ -]?id|rpc|stack|stderr|stdout|exit status|internal server error|panic)\b/i.test(cleaned) ||
		/\bfatal:/i.test(cleaned) ||
		/\b[A-Z][A-Z0-9_]{3,}\b/.test(cleaned)
	) {
		return fallback;
	}
	return cleaned;
}

async function validateImportFolder(path: string, importKind: "project" | "workspace", hostId: string): Promise<ImportValidationResult> {
	const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/imports/validate", { body: { importKind, path } });
	if (error || !data) throw apiErrorException(error, "Could not validate this folder.");
	return data;
}

function importValidationMessage(result: ImportValidationResult): string {
	if (result.blockingErrors.length === 0) return "This folder cannot be imported yet.";
	return result.blockingErrors.map(importBlockingErrorLabel).join(" ");
}

function importBlockingErrorLabel(code: string): string {
	switch (code) {
		case "INVALID_PATH":
			return "Choose a folder Orchestrator can read.";
		case "PATH_NOT_DIRECTORY":
			return "Choose a folder, not a file.";
		case "BARE_REPOSITORY":
			return "Choose a normal working checkout instead of a bare Git repository.";
		case "UNSUPPORTED_GIT_METADATA":
			return "Repair the Git metadata or choose a different folder.";
		case "CHILD_REPO_SCAN_FAILED":
			return "Orchestrator could not inspect the repositories under this folder.";
		case "IMPORT_PATH_UNSAFE":
			return "Choose a specific project folder outside Orchestrator's own state directories.";
		case "DETACHED_HEAD":
			return "This repository is checked out in detached HEAD state. Check out a named branch before importing it.";
		case "WORKSPACE_CHILD_REPO_REQUIRED":
			return "This workspace needs at least one direct child Git repository.";
		default:
			return "Choose a different folder or repair the repository before continuing.";
	}
}

function gitActionLabel(action: string): string {
	return GIT_ACTION_LABELS[action] ?? "Git setup";
}

function orderedProjectActions(actions: string[]): string[] {
	const rank = (action: string) => {
		const index = GIT_PREPARATION_ACTIONS.indexOf(action as (typeof GIT_PREPARATION_ACTIONS)[number]);
		return index < 0 ? GIT_PREPARATION_ACTIONS.length : index;
	};
	return [...actions].sort((left, right) => rank(left) - rank(right));
}

function importNeedsRemoteSetup(actions: string[]): boolean {
	return actions.includes("create_remote_repository") || actions.includes("set_remote");
}

function defaultProjectGitHubRepository(repoPath: string): ProjectGitHubRepository {
	return {
		owner: "",
		name: projectNameFromPath(repoPath) || "repository",
		private: true,
	};
}

function projectNameFromPath(repoPath: string): string {
	return repoPath.split(/[\\/]/).filter(Boolean).pop()?.replace(/\.git$/i, "").trim() ?? "";
}

function githubRepositoryRemoteUrl(repository: ProjectGitHubRepository): string {
	const owner = repository.owner.trim();
	const name = normalizeGitHubRepositoryName(repository.name);
	if (!owner || !name) return "";
	return `https://github.com/${owner}/${name}.git`;
}

function normalizeGitHubRepositoryName(value: string): string {
	return value.trim().replace(/\s+/g, "-").replace(/\.git$/i, "");
}

function projectRequestedActionEvents(repoPath: string, actions: string[]): GitPreparationEvent[] {
	const ordered = orderedProjectActions(actions);
	return ordered.map((action, index) => ({
		repoPath,
		action: action as GitPreparationEvent["action"],
		state: index === 0 ? "running" : "pending",
	}));
}

function mergePreparationEvents(current: GitPreparationEvent[], incoming: GitPreparationEvent[]): GitPreparationEvent[] {
	const latest = new Map<string, GitPreparationEvent>();
	for (const event of [...current, ...incoming]) latest.set(`${event.repoPath}:${event.action}`, event);
	return [...latest.values()];
}

function isValidProjectRemote(value: string): boolean {
	if (!value || /\s/.test(value) || value.startsWith("-")) return false;
	if (/^[^/@:\s]+@[^/\s]+:.+\/.+$/.test(value)) return true;
	try {
		const parsed = new URL(value);
		return ["file:", "git:", "http:", "https:", "ssh:"].includes(parsed.protocol) &&
			parsed.pathname.split("/").filter(Boolean).length >= 1;
	} catch {
		return false;
	}
}

function projectPreparationFailureMessage(event: GitPreparationEvent): string {
	return `${displayImportPath(event.repoPath)} failed while running ${gitActionLabel(event.action)}. Review the step below, then retry or go back.`;
}

function CreateProjectFlowBackdrop({ open }: { open: boolean }) {
	return createPortal(
		<AnimatePresence>
			{open && (
				<motion.div
					aria-hidden="true"
					className="dialog-overlay z-[calc(var(--z-overlay)-1)]"
					// Arriving from another modal (lib/modal-handoff.ts), it shows at
					// full strength so the dim never dips.
					initial={document.documentElement.dataset.modalHandoff ? false : { opacity: 0 }}
					animate={{ opacity: 1, transition: { duration: 0.08 } }}
					exit={{ opacity: 0, transition: { duration: 0.06 } }}
				/>
			)}
		</AnimatePresence>,
		document.body,
	);
}

function CreateProjectSourceDialog({
	childOpen,
	closeDisabled,
	disabled,
	hostLabel,
	onOpenChange,
	onSelect,
	open,
}: {
	childOpen: boolean;
	closeDisabled: boolean;
	disabled: boolean;
	hostLabel?: string;
	onOpenChange: (open: boolean) => void;
	onSelect: (source: ProjectSource) => void;
	open: boolean;
}) {
	return (
		<NavigationDialog open={open} onOpenChange={onOpenChange}>
			<Dialog.Portal>
				<Dialog.Content
					hidden={childOpen}
					className={cn(
						"fixed left-1/2 top-1/2 z-overlay w-[min(560px,calc(100vw-24px))] -translate-x-1/2 -translate-y-1/2 border-0 bg-transparent p-0 shadow-none outline-none motion-reduce:animate-none",
						childOpen
							? "pointer-events-none opacity-0 animate-modal-out"
							: "data-[state=open]:animate-modal-in data-[state=closed]:animate-modal-out",
					)}
				>
					<Dialog.Title className="sr-only">{hostLabel ? `New project on ${hostLabel}` : "New project"}</Dialog.Title>
					<Dialog.Description className="sr-only">How do you want to start?</Dialog.Description>
					<div className="flex w-full flex-col items-center gap-3">
						<ImportSourcePicker closeDisabled={closeDisabled} disabled={disabled} hostLabel={hostLabel} onClose={() => onOpenChange(false)} onSelect={onSelect} />
					</div>
				</Dialog.Content>
			</Dialog.Portal>
		</NavigationDialog>
	);
}

/** Source chooser for project creation on the selected host. */
function ImportSourcePicker({
	closeDisabled,
	disabled,
	hostLabel,
	onClose,
	onSelect,
}: {
	closeDisabled?: boolean;
	disabled: boolean;
	hostLabel?: string;
	onClose?: () => void;
	onSelect: (source: ProjectSource) => void;
}) {
	const tile = (key: string, icon: ReactNode, label: string, hint: string, onClick?: () => void) => (
		<Pressable
			key={key}
			className="group flex flex-col items-start gap-5 rounded-lg bg-interactive-hover p-4 hover:bg-interactive-active disabled:pointer-events-none disabled:opacity-50"
			aria-label={label}
			disabled={disabled}
			onClick={onClick}
		>
			<span className="flex shrink-0 text-muted-foreground group-hover:text-foreground">{icon}</span>
			<span className="min-w-0">
				<span className="block text-[14px] font-medium text-foreground">{label}</span>
				<span className="mt-1 block text-pretty text-[12px] leading-5 text-muted-foreground">{hint}</span>
			</span>
		</Pressable>
	);
	const localSources: Array<{ source: ProjectSource; icon: ReactNode; label: string; description: string }> = [
		{
			source: "clone",
			icon: <GitFork className="size-6" aria-hidden="true" />,
			label: "Clone a repo",
			description: "Start from any GitHub or Git repo",
		},
		{
			source: "local",
			icon: <FolderClosed className="size-6" aria-hidden="true" />,
			label: "Open a local folder",
			description: hostLabel ? `Pick up a project you already have on ${hostLabel}` : "Pick up a project you already have here",
		},
		{
			source: "workspace",
			icon: <Folders className="size-6" aria-hidden="true" />,
			label: "Open a workspace",
			description: "Work across several repos at once",
		},
	];
	const title = hostLabel ? `New project on ${hostLabel}` : "New project";
	const description = hostLabel
		? `How do you want to start on ${hostLabel}?`
		: "How do you want to start?";
	return (
		<div className={onboardingPanelClass}>
			<Dialog.Title className={onboardingPanelTitleClass}>{title}</Dialog.Title>
			<Dialog.Description className={onboardingPanelDescriptionClass}>{description}</Dialog.Description>
			<div className="grid grid-cols-2 gap-3 px-4 pb-4">
				{localSources.map(({ source, icon, label, description }) => tile(source, icon, label, description, () => onSelect(source)))}
			</div>
			{onClose ? (
				<CloseButton
					className="absolute right-3 top-3"
					aria-label="Close new project dialog"
					disabled={closeDisabled ?? disabled}
					onClick={onClose}
				/>
			) : null}
		</div>
	);
}

function ProjectImportDialog({
	approvedActions,
	disabled,
	events,
	githubRepository,
	onBack,
	onChangeApprovedActions,
	onChangeFolder,
	onChangeGitHubRepository,
	onChangeRemote,
	onContinue,
	onContinueProject,
	onOpenChange,
	onTryWorkspace,
	open,
	remoteUrl,
	shake,
	step,
	isPreparingGit,
	validation,
}: {
	approvedActions: string[];
	disabled: boolean;
	events: GitPreparationEvent[];
	githubRepository: ProjectGitHubRepository | null;
	onBack: () => void;
	onChangeApprovedActions: (actions: string[]) => void;
	onChangeFolder: () => void;
	onChangeGitHubRepository: (repository: ProjectGitHubRepository) => void;
	onChangeRemote: (value: string) => void;
	onContinue: () => void;
	onContinueProject: () => void;
	onOpenChange: (open: boolean) => void;
	onTryWorkspace: () => void;
	open: boolean;
	remoteUrl: string;
	shake: boolean;
	step: ProjectImportStep | null;
	isPreparingGit: boolean;
	validation: ImportValidationResult | null;
}) {
	const requiredActions = validation?.root.requiredActions ?? [];
	const needsRemote = importNeedsRemoteSetup(requiredActions);
	const githubOwner = githubRepository?.owner.trim() ?? "";
	const githubNameInput = githubRepository?.name ?? "";
	const githubName = normalizeGitHubRepositoryName(githubNameInput);
	const githubNameWasNormalized = githubName !== "" && githubName !== githubNameInput.trim();
	const isPrivate = githubRepository?.private ?? true;
	const visibilityLabel = isPrivate
		? "Private repository"
		: "Public repository";
	const visibilityHelper = isPrivate
		? "Only you and people you invite can see this repo"
		: "Anyone on the internet can see this repo";
	const githubNameDescription = githubNameWasNormalized ? "githubRepoNameNormalization" : undefined;
	if (!validation || !step) return null;
	const hasChildRepos = (validation.childRepos?.length ?? 0) > 0;
	const mustImportAsWorkspace = step === "blocked" && validation.nextStep === "choose_import_kind" && hasChildRepos;
	const hasFailedStep = events.some((event) => event.state === "error");
	const latestEvents = mergePreparationEvents([], events);
	const missingApprovals = validation.root.requiredActions.filter((action) => !approvedActions.includes(action));
	const continueDisabled = disabled || missingApprovals.length > 0 || (needsRemote && (!githubOwner || !githubName));
	return (
		<NavigationDialog open={open} onOpenChange={onOpenChange}>
			<Dialog.Portal>
				<Dialog.Content
					className={cn("fixed left-1/2 top-1/2 z-overlay flex max-h-[min(var(--size-settings-dialog-max-h),calc(100svh-var(--space-8)))] w-[min(var(--size-settings-dialog),calc(100vw-var(--space-8)))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-lg border border-(--color-border-overlay) bg-popover p-0 text-popover-foreground shadow-(--shadow-popover) data-[state=open]:animate-modal-in data-[state=closed]:animate-modal-out motion-reduce:animate-none", shake && "modal-shake")}
					onInteractOutside={(event) => event.preventDefault()}
					onPointerDownOutside={(event) => event.preventDefault()}
				>
					<div className="relative flex shrink-0 items-center gap-3 px-4 pt-3">
						<Button type="button" variant="secondary" size="icon" aria-label="Back to import source" disabled={disabled} onClick={onBack}>
							<ChevronRight className="size-4 rotate-180" aria-hidden="true" />
						</Button>
						<div className="min-w-0 flex-1 pr-8">
							<Dialog.Title className="text-[18px] font-semibold text-[var(--color-text-import-title)]">
								{step === "prepare_git"
									? "Prepare project"
									: "Import project"}
							</Dialog.Title>
							<Dialog.Description className="sr-only">
								{step === "blocked"
									? "Orchestrator found a problem with this folder before project setup can continue."
									: "Orchestrator needs your approval before it initializes Git, creates a first commit, or sets the origin remote."}
							</Dialog.Description>
						</div>
						<Dialog.Close asChild>
							<CloseButton aria-label="Close project import dialog" disabled={disabled} />
						</Dialog.Close>
					</div>
					<div className="min-h-0 space-y-4 overflow-y-auto px-4 pb-1 pt-4">
						<div className="space-y-2">
							<Label htmlFor="projectImportFolder" className="text-[13px] font-semibold text-[var(--color-text-import-title)]">
								Project folder
							</Label>
							<PathRow
								action="Change"
								ariaLabel="Change"
								disabled={disabled}
								id="projectImportFolder"
								icon={<Folder className="size-4 shrink-0 text-[var(--color-text-import-muted)]" aria-hidden="true" />}
								onClick={onChangeFolder}
							>
								{displayImportPath(validation.root.repoPath)}
							</PathRow>
						</div>
						{mustImportAsWorkspace ? (
							<p className="text-[14px] leading-6 text-[var(--color-text-import-muted)]">
								This folder contains child Git repositories. Import it as a workspace instead.
							</p>
						) : null}
						{validation.warning ? (
							<div className="border-l-2 border-amber-500/60 pl-3 text-[12px] leading-5 text-muted-foreground">
								{validation.warning}
							</div>
						) : null}
						{step === "prepare_git" ? (
							<section className="space-y-2">
								{needsRemote ? (
									<p className="text-[14px] leading-5 text-[var(--color-text-import-muted)]">
										<code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[0.9em] text-foreground">{projectNameFromPath(validation.root.repoPath)}</code>{" "}
										does not have a GitHub remote. Orchestrator will create a repository, add it as origin, and push the current branch.
									</p>
								) : null}
								{isPreparingGit ? (
									<span className="text-[11px] text-muted-foreground" role="status">
										Running project setup. Orchestrator is preparing this repository now.
									</span>
								) : null}
								{needsRemote ? (
									<div className="space-y-3 pt-1">
											<div className="space-y-1.5">
												<Label htmlFor="githubRepoOwner" className="text-[12px] font-medium text-[var(--color-text-import-title)]">Owner</Label>
													<Input
														id="githubRepoOwner"
														aria-label="Owner"
														className="h-8 bg-[var(--color-bg-import-card)] font-mono text-[12px]"
														disabled={disabled}
														placeholder="Owner"
														value={githubRepository?.owner ?? ""}
														onChange={(event) => {
															const next = { owner: event.target.value, name: githubRepository?.name ?? "", private: githubRepository?.private ?? true };
															onChangeGitHubRepository(next);
															onChangeRemote(githubRepositoryRemoteUrl(next));
														}}
													/>
											</div>
											<div className="space-y-1.5">
												<div className="relative">
													<Label htmlFor="githubRepoName" className="text-[12px] font-medium text-[var(--color-text-import-title)]">Repository name</Label>
												</div>
												<div className="relative">
													<Input
														id="githubRepoName"
														aria-label="Repository name"
														aria-describedby={githubNameDescription}
														className="h-8 bg-[var(--color-bg-import-card)] pr-8 font-mono text-[12px]"
														disabled={disabled}
														value={githubRepository?.name ?? ""}
														onChange={(event) => {
															const next = { owner: githubRepository?.owner ?? "", name: event.target.value, private: githubRepository?.private ?? true };
															onChangeGitHubRepository(next);
															onChangeRemote(githubRepositoryRemoteUrl(next));
														}}
													/>
												</div>
												{githubNameWasNormalized ? (
													<p id="githubRepoNameNormalization" className="text-[11px] leading-4 text-muted-foreground">
														{`Will create \`${githubName}\``}
													</p>
												) : null}
											</div>
											<div className="flex items-center justify-between gap-3 py-1">
												<Label htmlFor="githubRepoPrivate" className="flex cursor-pointer items-center gap-2.5 min-w-0">
													{isPrivate ? (
														<Lock className="size-4 shrink-0 text-[var(--color-text-import-muted)]" aria-hidden="true" />
													) : (
														<Globe className="size-4 shrink-0 text-[var(--color-text-import-muted)]" aria-hidden="true" />
													)}
													<div className="min-w-0 space-y-0.5">
														<span className="block text-[12px] font-medium leading-4 text-[var(--color-text-import-title)]">
															{visibilityLabel}
														</span>
														<span id="githubRepoVisibilityHelp" className="block text-[11px] leading-4 text-[var(--color-text-import-muted)]">
															{visibilityHelper}
														</span>
													</div>
												</Label>
												<Switch
													id="githubRepoPrivate"
													aria-label={visibilityLabel}
													aria-describedby="githubRepoVisibilityHelp"
													checked={isPrivate}
													disabled={disabled}
													onCheckedChange={(privateRepository) =>
														onChangeGitHubRepository({
															owner: githubRepository?.owner ?? "",
															name: githubRepository?.name ?? "",
															private: privateRepository,
														})}
												/>
											</div>
									</div>
								) : (
										<div className="space-y-2 rounded-md border border-border/70 bg-background/40 p-3">
											<GitSetupFields
												actions={validation.root.requiredActions}
												approved={missingApprovals.length === 0}
												disabled={disabled}
												onApprovalChange={(approved) => onChangeApprovedActions(approved ? [...validation.root.requiredActions] : [])}
												onRemoteChange={onChangeRemote}
												remoteUrl={remoteUrl}
												showActionSummary={false}
											/>
										</div>
									)}
									{latestEvents.length > 0 ? (
										<div className="space-y-1.5 rounded-md border border-border/70 bg-background/30 p-3" aria-live="polite">
											{latestEvents.map((event) => (
												<div key={`${event.repoPath}:${event.action}`} className="flex items-center gap-2 text-[12px]">
													{event.state === "success" ? <CheckCircle2 className="size-3.5 text-emerald-500" aria-hidden="true" /> : event.state === "error" ? <XCircle className="size-3.5 text-destructive" aria-hidden="true" /> : <CircleDashed className={cn("size-3.5", event.state === "running" ? "animate-spin text-primary" : "text-muted-foreground")} aria-hidden="true" />}
													<span className="min-w-0 flex-1 truncate">{displayImportPath(event.repoPath)} · {gitActionLabel(event.action)}</span>
													<span className="text-muted-foreground">{event.state === "success" ? "Done" : event.state === "error" ? "Needs attention" : event.state === "running" ? "In progress" : "Queued"}</span>
												</div>
											))}
										</div>
									) : null}
									{missingApprovals.length > 0 ? (
										<p className="text-[11px] leading-4 text-muted-foreground">
											Approve all required setup actions to continue importing this project.
										</p>
									) : null}
							</section>
						) : null}
					</div>
					<div className="flex shrink-0 items-center justify-end gap-2 px-4 pb-4 pt-3">
						{mustImportAsWorkspace ? (
							<Button type="button" variant="primary" disabled={disabled} onClick={onTryWorkspace}>Import as workspace</Button>
						) : step === "blocked" ? (
							<>
								<Button type="button" variant="secondary" disabled={disabled} onClick={onBack}>
									Back
								</Button>
								{hasChildRepos || Boolean(validation.warning) ? <Button type="button" variant="primary" disabled={disabled} onClick={onContinueProject}>Continue</Button> : null}
							</>
						) : null}
						{step === "prepare_git" ? (
							<>
								<Button type="button" variant="secondary" disabled={disabled} onClick={onBack}>
									Back
								</Button>
								<Button type="button" variant="primary" disabled={continueDisabled} onClick={onContinue}>
									{hasFailedStep
										? "Retry"
										: needsRemote
											? "Create repository and continue"
											: "Continue"}
								</Button>
							</>
						) : null}
					</div>
				</Dialog.Content>
			</Dialog.Portal>
		</NavigationDialog>
	);
}

function CreateProjectFolderDialog({
	selectedRepoNames,
	onRepoSelectionChange,
	disabled,
	error,
	kind,
	onBack,
	onChooseFolder,
	onContinue,
	onContinueAsProject,
	onOpenChange,
	open,
	scan,
	validation,
	isPreparingGit,
	shake,
}: {
	selectedRepoNames: string[];
	onRepoSelectionChange: (names: string[]) => void;
	disabled: boolean;
	error: string | null;
	kind: ProjectKind;
	onBack: () => void;
	onChooseFolder: () => void;
	onContinue: () => void;
	onContinueAsProject: () => void;
	onOpenChange: (open: boolean) => void;
	open: boolean;
	scan: { path: string } | null;
	validation: ImportValidationResult | null;
	isPreparingGit: boolean;
	shake: boolean;
}) {
	const isWorkspace = kind === "workspace";
	const displayRepos = isWorkspace ? workspaceImportRepos(validation) : [];
	const workspaceHasNoChildGitRepos = isWorkspace && validation?.blockingErrors.includes("WORKSPACE_CHILD_REPO_REQUIRED");
	const workspaceRootIsProject = isWorkspace && validation?.root.isRepo === true && validation.root.hasOrigin === true;
	const workspaceValidationBlocked = isWorkspace && validation !== null && workspaceSelectionBlocked(validation, selectedRepoNames) && !workspaceHasNoChildGitRepos;
	const workspaceExcludedRepos = isWorkspace ? displayRepos.filter((repo) => repo.isRepo && repo.requiredActions.length > 0) : [];
	// The daemon registers children without a commit or origin as not set up and
	// leaves them out of sessions, so only block when no child repo is ready.
	const workspaceHasReadyRepo = displayRepos.some((repo) => repo.isRepo && repo.requiredActions.length === 0 && repo.status !== "error" && repo.blockingErrors.length === 0);
	const workspaceReposNeedSetup = workspaceExcludedRepos.length > 0 && !workspaceHasReadyRepo;
	const workspaceReposExcluded = workspaceExcludedRepos.length > 0 && workspaceHasReadyRepo;
	const workspaceSetupReady = !isWorkspace || (!workspaceHasNoChildGitRepos && !workspaceReposNeedSetup && selectedRepoNames.length > 0);
	const failedRepos =
		displayRepos.filter(
			(repo) =>
				(repo.status === "error" || !repo.hasRemote) &&
				repo.requiredActions.length === 0 &&
				!repo.needsGitInit &&
				repo.reason !== "Repository must have at least one commit.",
		) ?? [];
	const hasScan = scan !== null;
	return (
		<NavigationDialog open={open} onOpenChange={onOpenChange}>
			<Dialog.Portal>
				<Dialog.Content className={cn("fixed left-1/2 top-1/2 z-overlay flex max-h-[min(var(--size-settings-dialog-max-h),calc(100svh-var(--space-8)))] w-[min(var(--size-settings-dialog),calc(100vw-var(--space-8)))] -translate-x-1/2 -translate-y-1/2 flex-col overflow-hidden rounded-lg border border-(--color-border-overlay) bg-popover p-0 text-popover-foreground shadow-(--shadow-popover) data-[state=open]:animate-modal-in data-[state=closed]:animate-modal-out motion-reduce:animate-none", shake && "modal-shake")}>
					<div className="relative flex shrink-0 items-start gap-3 px-4 pt-3">
						<Button
							type="button"
							variant="secondary"
							size="icon"
							aria-label="Back to import type"
							disabled={disabled}
							onClick={onBack}
						>
							<ChevronRight className="size-4 rotate-180" aria-hidden="true" />
						</Button>
						<div className="min-w-0 flex-1 pr-8">
							<Dialog.Title className="text-[18px] font-semibold text-[var(--color-text-import-title)]">
								{isWorkspace ? "Import workspace" : "Import project"}
							</Dialog.Title>
							<Dialog.Description className="sr-only">
								{isWorkspace ? "Pick a folder that contains your Git repositories. Each repo inside it joins the workspace." : "Import a single Git repository as one project."}
							</Dialog.Description>
						</div>
						<Dialog.Close asChild>
							<CloseButton
								aria-label="Close import dialog"
								disabled={disabled}
							/>
						</Dialog.Close>
					</div>
					<div className="min-h-0 flex-1 overflow-y-auto px-4 pb-1 pt-3">
						{hasScan ? (
							<div className="space-y-3">
								{!workspaceHasNoChildGitRepos ? <PathRow
									action="Change"
									disabled={disabled}
									icon={<Folder className="size-4 shrink-0 text-[var(--color-text-import-muted)]" aria-hidden="true" />}
									onClick={onChooseFolder}
								>
									{displayImportPath(scan.path)}
								</PathRow> : null}

								{error && !isWorkspace && (
									<div className="rounded-lg border border-destructive/40 bg-destructive/10">
										<div className="border-b border-destructive/30 px-3 py-2 font-mono text-[11px] font-semibold uppercase tracking-[0.12em] text-destructive">
											<span className="mr-2 inline-block size-2 rounded-full bg-destructive" aria-hidden="true" />
											{isWorkspace ? "Import failed · workspace not registered" : "Import failed · project not registered"}
										</div>
						<div className="px-3 py-2 text-[12px] leading-5 text-destructive">{error}</div>
						<div className="border-t border-destructive/30 px-3 py-2 text-[12px] text-[var(--color-text-import-muted)]">
							Review the error above or choose a different folder
						</div>
										{failedRepos.length > 0 && (
											<div className="border-t border-destructive/30">
									{failedRepos.map((repo) => (
										<ImportRepoRow key={repo.path} repo={repo} failed />
									))}
									<div className="border-t border-destructive/30 px-3 py-2 text-[12px] text-[var(--color-text-import-muted)]">
										{failedRepos.length === 1 ? `Resolve ${failedRepos.length} failed repository to continue` : `Resolve ${failedRepos.length} failed repositories to continue`}
									</div>
								</div>
										)}
									</div>
								)}
								{workspaceHasNoChildGitRepos && !error ? <p className="text-[14px] leading-6 text-[var(--color-text-import-muted)]">Importing a workspace requires at least one direct child Git repository that already has a commit and an origin remote. You can import this folder as a project instead.</p> : null}
								{workspaceRootIsProject && !error ? <p className="text-[14px] leading-6 text-[var(--color-text-import-muted)]">This is a single repository, not a collection of repositories. Import it as a project instead.</p> : null}
								{workspaceReposNeedSetup && !error ? <p className="text-[13px] leading-5 text-destructive">Set an origin remote for the child repositories marked below before importing this workspace.</p> : null}
								{workspaceReposExcluded && !error ? <p className="text-[13px] leading-5 text-[var(--color-text-import-muted)]">{workspaceExcludedRepos.length === 1 ? "The repository marked below has no commit or origin remote yet. Orchestrator will import this workspace without it, and agents will not work in it." : `The ${workspaceExcludedRepos.length} repositories marked below have no commit or origin remote yet. Orchestrator will import this workspace without them, and agents will not work in them.`}</p> : null}

							{workspaceRootIsProject || workspaceHasNoChildGitRepos ? null : isWorkspace ? <WorkspaceImportRepoList disabled={disabled} selectedNames={selectedRepoNames} onSelectionChange={onRepoSelectionChange} excludeUnready={workspaceReposExcluded} repos={displayRepos} /> : displayRepos.length > 0 ? <div className="divide-y divide-border/50 overflow-hidden rounded-sm bg-[var(--color-bg-import-card)]">
								{displayRepos.map((repo) => <ImportRepoRow key={repo.path} repo={repo} />)}
							</div> : null}

								{displayRepos.length === 0 && !workspaceHasNoChildGitRepos && !workspaceRootIsProject && (
									<div className="rounded-md border border-[var(--color-border-import-modal)] bg-[var(--color-bg-import-card)] p-3 text-[12px] text-[var(--color-text-import-muted)]">
										No repositories detected in this folder.
									</div>
								)}
							</div>
						) : null}
					</div>
					<div className="flex shrink-0 justify-end gap-2 px-4 pb-4 pt-3">
						<div className="flex flex-wrap items-center justify-end gap-3">
							<Button type="button" variant="secondary" disabled={disabled} onClick={workspaceHasNoChildGitRepos ? onBack : () => onOpenChange(false)}>
								{workspaceHasNoChildGitRepos ? "Go Back" : "Cancel"}
							</Button>
							{hasScan && workspaceRootIsProject && !error ? (
								<Button type="button" variant="primary" disabled={disabled} onClick={onContinueAsProject}>
									Import as project
								</Button>
							) : hasScan && workspaceHasNoChildGitRepos && !error ? (
								<Button type="button" variant="secondary" disabled={disabled} onClick={onContinueAsProject}>
									Import as project
								</Button>
							) : hasScan && !workspaceValidationBlocked && (isWorkspace || failedRepos.length === 0) && (!error || isWorkspace) ? (
								<Button type="button" variant="primary" disabled={disabled || !workspaceSetupReady} onClick={onContinue}>
									{isPreparingGit ? <><CircleDashed className="size-4 animate-spin" aria-hidden="true" />Setting up...</> : "Continue"}
								</Button>
							) : null}
						</div>
					</div>
				</Dialog.Content>
			</Dialog.Portal>
		</NavigationDialog>
	);
}

function ImportRepoRow({ excluded = false, failed = false, repo, selection }: { excluded?: boolean; failed?: boolean; repo: DisplayImportRepo; selection?: { checked: boolean; disabled: boolean; onChange: (checked: boolean) => void } }) {
	const needsSetup = repo.requiredActions.length > 0;
	return (
		<div className="flex shrink-0 items-center gap-2.5 py-1.5 px-3">
			{selection ? <Checkbox aria-label={`Include ${repo.name}`} checked={selection.checked} disabled={selection.disabled} onCheckedChange={(checked) => selection.onChange(checked === true)} /> : null}
			<div className="flex size-4 shrink-0 items-center justify-center">
				{failed ? <XCircle className="size-4 text-destructive" aria-hidden="true" /> : <Folder className="size-4 text-[var(--color-text-import-muted)]" aria-hidden="true" />}
			</div>
			<div className="min-w-0 flex-1 truncate text-[13px] font-semibold text-[var(--color-text-import-title)]">{repo.name}</div>
			<div className="flex max-w-[220px] shrink-0 items-center gap-1 truncate text-right text-[11px] text-[var(--color-text-import-muted)]">
				{failed ? <span className="truncate" title={repo.reason}>{repo.reason ?? "Repository cannot be imported"}</span> : needsSetup ? <span className="rounded-sm border border-orange-400/40 bg-orange-500/15 px-2 py-0.5 text-orange-300">{excluded ? `${workspaceSetupLabel(repo)} · Not included` : "Setup required"}</span> : null}
			</div>
		</div>
	);
}

function workspaceSetupLabel(repo: DisplayImportRepo): string {
	const actions = new Set(repo.requiredActions);
	if (actions.size === 1 && actions.has("set_remote")) return "No remote";
	if (actions.size === 1 && actions.has("git_commit")) return "No commits";
	if (actions.has("git_init")) return "Not a Git repo";
	return "Git setup needed";
}

function workspaceSelectionBlocked(validation: ImportValidationResult, selectedNames: string[]): boolean {
	// The scan aggregates child errors into blockingErrors. Only errors belonging
	// to excluded children can be ignored; root and unassigned errors still block.
	if (validation.root.blockingErrors.length > 0) return true;
	const childErrors = new Set((validation.childRepos ?? []).flatMap((repo) => repo.blockingErrors));
	if (validation.blockingErrors.some((error) => !childErrors.has(error))) return true;
	if ((!validation.isValid || validation.nextStep === "error") && childErrors.size === 0) return true;
	const repos = workspaceImportRepos(validation);
	return selectedNames.some((name) => {
		const repo = repos.find((candidate) => candidate.name === name);
		return !repo || !isSelectableWorkspaceRepo(repo);
	});
}

function isSelectableWorkspaceRepo(repo: DisplayImportRepo): boolean {
	return repo.isRepo && repo.hasRemote && repo.requiredActions.length === 0 && repo.blockingErrors.length === 0;
}

function WorkspaceImportRepoList({ disabled, excludeUnready, repos, selectedNames, onSelectionChange }: {
	disabled: boolean;
	excludeUnready: boolean;
	repos: DisplayImportRepo[];
	selectedNames: string[];
	onSelectionChange: (names: string[]) => void;
}) {
	const orderedRepos = [...repos].sort((left, right) => (Number(right.requiredActions.length > 0) - Number(left.requiredActions.length > 0)) || left.name.localeCompare(right.name));
	const selectableNames = repos.filter(isSelectableWorkspaceRepo).map((repo) => repo.name);
	return <div className="space-y-2">
		<div className="flex items-center justify-between gap-2 text-[13px] text-[var(--color-text-import-muted)]">
			<span>{`${selectedNames.length} of ${selectableNames.length} repositories selected`}</span>
			<div className="flex gap-2">
				<Button type="button" variant="secondary" size="sm" disabled={disabled || selectedNames.length === selectableNames.length} onClick={() => onSelectionChange(selectableNames)}>Select all</Button>
				<Button type="button" variant="secondary" size="sm" disabled={disabled || selectedNames.length === 0} onClick={() => onSelectionChange([])}>Clear selection</Button>
			</div>
		</div>
		<div className="divide-y divide-border/50 overflow-hidden rounded-sm bg-[var(--color-bg-import-card)]">
			{orderedRepos.map((repo) => <ImportRepoRow failed={repo.status === "error"} excluded={excludeUnready && repo.requiredActions.length > 0} key={repo.path} repo={repo} selection={{
				checked: selectedNames.includes(repo.name),
				disabled: disabled || !isSelectableWorkspaceRepo(repo),
				onChange: (checked) => onSelectionChange(checked ? [...selectedNames, repo.name] : selectedNames.filter((name) => name !== repo.name)),
			}} />)}
		</div>
		{selectedNames.length === 0 && selectableNames.length > 0 ? <p className="text-[13px] text-[var(--color-text-import-muted)]">Select at least one repository to continue.</p> : null}
	</div>;
}

function GitSetupFields({ actions, approved, disabled, onApprovalChange, onRemoteChange, remoteAriaLabel = "Origin remote URL", remotePlaceholder = "https://github.com/owner/repository.git", remoteUrl, showActionSummary = true }: {
	actions: string[];
	approved: boolean;
	disabled: boolean;
	onApprovalChange: (approved: boolean) => void;
	onRemoteChange: (remoteUrl: string) => void;
	remoteAriaLabel?: string;
	remotePlaceholder?: string;
	remoteUrl: string;
	showActionSummary?: boolean;
}) {
	return <div className="space-y-2">
		<label className="flex items-start gap-2 text-[12px] text-[var(--color-text-import-title)]">
			<Checkbox checked={approved} className="mt-0.5" disabled={disabled} onCheckedChange={(checked) => onApprovalChange(checked === true)} />
			<span className="min-w-0 flex-1"><span className="block font-medium">Set up Git for this project</span>{showActionSummary ? <span className="block text-[11px] leading-4 text-[var(--color-text-import-muted)]">{actions.map(gitActionLabel).join(", ")}</span> : null}</span>
		</label>
		{actions.includes("set_remote") ? <Input aria-label={remoteAriaLabel} className="h-8 bg-[var(--color-bg-import-card)] font-mono text-[12px]" disabled={disabled} placeholder={remotePlaceholder} value={remoteUrl} onChange={(event) => onRemoteChange(event.target.value)} /> : null}
	</div>;
}

function workspaceImportRepos(validation: ImportValidationResult | null) {
	return (validation?.childRepos ?? []).filter((repo) => repo.isRepo || repo.blockingErrors.length > 0).map((repo) => ({
		name: repo.repoPath.split(/[\\/]/).pop() ?? repo.repoPath,
		path: repo.repoPath,
		status: repo.blockingErrors.length ? "error" : "ok",
		reason: repo.blockingErrors[0] ? importBlockingErrorLabel(repo.blockingErrors[0]) : undefined,
		hasRemote: repo.hasOrigin,
		needsGitInit: repo.needsGitInit,
		requiredActions: repo.requiredActions,
		blockingErrors: repo.blockingErrors,
		isRepo: repo.isRepo,
	})).sort((left, right) => left.name.localeCompare(right.name));
}

function displayImportPath(value: string) {
	return value.replace(/^\/Users\/[^/]+/, "~");
}
