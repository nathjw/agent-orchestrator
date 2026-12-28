import type { RelatedTask } from "./TaskGroups";
import { LaunchDocuments, documentChecks, type DocumentCheck } from "./LaunchDocuments";
import { NewChatTray } from "./NewChatTray";
import { MemoryOptIn } from "./MemoryOptIn";
import { apiErrorException } from "../lib/api-error-exception";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useRouter } from "@tanstack/react-router";
import { Folder, Plus, StickyNote } from "@/components/app-icons";
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { prepareCreatedRemoteSession, useRemoteWorkspaces, useWorkspaceQuery, workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { seedOpeningLocalEcho, useStageAttachments, type ConversationLocalEcho } from "../hooks/useConversation";
import { purgeFileAttachments, type FileAttachmentPayload } from "../hooks/useFileAttachments";
import { fetchWorkspacePaths } from "../hooks/useSessionWorkspaceFiles";
import { apiErrorCode, apiErrorMessage } from "../lib/api-client";
import { dropReportPrompt, sessionNameFromBrief } from "../lib/report-problem";
import { chatDraftScopeKey, newChatDraftScope, readChatSessionDraft, writeChatAttachments, writeChatComposerText } from "../lib/chat-drafts";
import { clientForSessionHost, connectionRevisionForHost, labelForHost } from "../lib/host-clients";
import { sessionNavigateTarget } from "../lib/navigate-to-session";
import { openComposerModelPicker } from "../lib/composer-shortcuts";
import { useSessionShortcut } from "../hooks/useAppShortcut";
import { isScratchpadWorkspace, STANDALONE_WORKSPACE_ID } from "../types/workspace";
import type { ApprovalMode, ChatConfigOption, ChatConfigOptionValue, ChatModel, ConversationSnapshot, TurnSettings } from "../types/conversation";
import { readChatSettingsTemplate, readChatSkills } from "../lib/chat-settings-template";
import { agentModelDisplayLabel } from "../lib/agent-model-choices";
import { modelRoute } from "../lib/model-labels";
import { ChatWorkspace } from "./chat/ChatWorkspace";
import { startingConversationSnapshot } from "./chat/OrchestratorStartingChat";
import { LaunchSettingsBar, rememberLaunchSettings, rememberOpeningStart, type LaunchSettings } from "./chat/LaunchSettingsBar";
import { hasProviderPermissionMode, partitionConfigOptions, TRIGGER_CLASS, TurnSettingsBar } from "./chat/TurnSettingsBar";
import { SettingsOptionMenu } from "./settings/SettingsOptionMenu";
import { taskRequirements } from "./WorkflowBriefing";
import { useCatalogue } from "../hooks/useTaskTypes";
import { readRunDraft, recoveryScope } from "../lib/workflow-recovery";
import { useUiStore, type RunDraft } from "../stores/ui-store";
import { BareTopbarDragStrip } from "./BareTopbarDragStrip";
import { SessionTabsTopbar } from "./PageTopbar";
import { useTaskLaunch, type LaunchReplay } from "./TaskComposer";
import { agentAccountLabel, useAgentAccounts, withoutSameLogins } from "../hooks/useAgentAccounts";
import type { AccountChoice } from "./chat/AgentSwitchPicker";
import { Button } from "./ui/button";
import { cn } from "../lib/utils";
import { SessionInterfacePicker } from "../../thin-client/renderer/SessionInterfacePicker";

/**
 * New task as a chat that has no session yet. The first send creates the
 * session; the page keeps the brief on screen and hands it to the session's own
 * chat, so starting a task reads as one continuous conversation.
 */
// A page opened from Report a problem is `report`: its agent runs on Scratchpad only.
type NewChatProps = {
	workflow?: { ref: string; type: "planning" | "implementation"; onCreated: (id: string) => void };
	related?: RelatedTask;
	projectId: string;
	hostId?: string;
	report?: boolean;
	/** Embedded in a task: the checkout and navigation are owned by its parent. */
	taskAgent?: { parentId: string; onCreated: (id: string) => void; onCancel: () => void };
};

export function NewChatPage({ recoveryId, ...props }: NewChatProps & { recoveryId?: string }) {
	const { hostId, projectId } = props;
	const recovery = useMemo(() => hostId && recoveryId !== undefined
		? readRunDraft(hostId, projectId, recoveryId) : undefined, [hostId, projectId, recoveryId]);
	if (recoveryId !== undefined && !recovery)
		return <p className="p-6" role="alert">This recovery draft is unavailable. Open the original run to start another draft.</p>;
	return <ChatDraftPage {...props} recovery={recovery} />;
}

function ChatDraftPage({ projectId, hostId, report, taskAgent, related, workflow, recovery }: NewChatProps & { recovery?: RunDraft }) {
	const navigate = useNavigate();
	const router = useRouter();
	const queryClient = useQueryClient();
	const hostKey = recovery && hostId ? recoveryScope(hostId, projectId, recovery.draftId) : workflow ? JSON.stringify([hostId, projectId, "workflow", workflow.ref]) : related ? JSON.stringify([hostId, projectId, "related", related.draftId]) : taskAgent ? `${hostId}:task-agent:${taskAgent.parentId}` : hostId ?? "local";
	const draftId = `new-chat:${hostKey}`;
	const page = useRef<HTMLDivElement>(null);
	const draftScope = useMemo(() => newChatDraftScope(recovery || workflow || taskAgent || related ? hostKey : hostId), [hostKey, hostId, taskAgent?.parentId]);
	const [agentName, setAgentName] = useState(() => readPendingLaunch(hostKey, draftScope)?.taskAgentName ?? "");
	const [nameInvalid, setNameInvalid] = useState(false);
	const nameInput = useRef<HTMLInputElement>(null);
	const nameErrorId = useId();
	const validateAgentName = () => {
		const valid = !taskAgent || Boolean(agentName.trim());
		setNameInvalid(!valid);
		if (!valid) nameInput.current?.focus();
		return valid;
	};
	const task = useTaskLaunch({ projectId, hostId, related, initialWorkflow: recovery ? { taskType: "planning", workflowRef: recovery.ref } : workflow && { taskType: workflow.type, workflowRef: workflow.ref }, ...(taskAgent ? { taskParentId: taskAgent.parentId, taskAgentName: agentName } : {}) });
	const selectedWorkflow = task.workflowControl?.value.workflowRef;
	const recovered = useCatalogue(hostId, projectId, !!recovery && !!selectedWorkflow);
	const minimumFiles = recovered.isError ? undefined : taskRequirements(recovered.data?.definitions.find(d => d.published && d.ref === selectedWorkflow))?.files.minItems;
	const requiresFiles = !!minimumFiles;
	const [promptProvided, setPromptProvided] = useState(() => !!readChatSessionDraft(draftScope).composer.text.trim());
	const promptChanged = useCallback((text: string) => setPromptProvided(!!text.trim()), []);
	const opened = useRef(false);
	useEffect(() => {
		if (!recovery || opened.current || !page.current) return;
		const element = page.current;
		const focus = () => {
			const button = element.querySelector<HTMLButtonElement>(requiresFiles ?
				'button[data-workflow-fix]' : "button[data-workflow-picker]");
			if (!button || button.matches(":disabled")) return;
			opened.current = true;
			observer.disconnect();
			button.focus();
			if (!recovery.ref) button.click();
		};
		const observer = new MutationObserver(focus);
		observer.observe(element, { childList: true, subtree: true, attributes: true, attributeFilter: ["disabled"] });
		focus();
		return () => observer.disconnect();
	}, [recovery, requiresFiles]);
	const hostAccounts = useAgentAccounts(Boolean(task.account), hostId);
	const providerRows = task.account ? (hostAccounts.data ?? []).filter((row) => row.provider === task.account?.provider) : [];
	const accountRows = withoutSameLogins(providerRows, task.account?.value ?? providerRows.find((row) => row.default)?.id);
	const stalePick = Boolean(task.account?.value && hostAccounts.data && !accountRows.some((row) => row.id === task.account?.value && row.signedIn));
	const keepAccount = !!task.workflowControl?.value.workflowRef;
	const accountBlocked = keepAccount && stalePick ? "Restore the selected account in Host settings or choose another account." : undefined;
	useEffect(() => {
		if (stalePick && !keepAccount) task.account?.choose(undefined);
	}, [stalePick, keepAccount]);
	const accountChoice: AccountChoice | undefined = task.account && accountRows.length > 0 ? {
		options: accountRows.map((row) => ({ id: row.id, label: agentAccountLabel(row, accountRows), disabled: !row.signedIn })),
		value: task.account.value ?? accountRows.find((row) => row.default)?.id,
		onPick: task.account.choose,
		disabled: !accountBlocked && accountRows.length < 2,
	} : undefined;
	// Sends read the latest render's launch, not the one they started in.
	const taskRef = useRef(task);
	taskRef.current = task;
	// The page this render shows. A send is bound to the page it started on.
	const targetRef = useRef({ projectId, hostId });
	targetRef.current = { projectId, hostId };
	// The session's own composer shortcuts, before the session exists.
	useSessionShortcut("model-picker", openComposerModelPicker);
	const mounted = useRef(true);
	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);
	// One draft per host, so switching project keeps what was typed.
	const draftRevision = useUiStore((state) => state.newChatDraftRevision);
	// The name field sends on the same key the composer does.
	const enterSends = useUiStore((state) => state.chatSendKeyMode === "enter");
	const [echo, setEcho] = useState<ConversationLocalEcho>();
	// The settings bar the brief was sent with, held still until the session takes over.
	const [launched, setLaunched] = useState<LaunchSettings>();
	// A failed fallback start has no composer send to report it, so the page does.
	const [fallbackFailed, setFallbackFailed] = useState(false);
	// A load error a send already reported in the composer.
	const [reportedLoadError, setReportedLoadError] = useState<string>();
	// Why the daemon refused a retry of a send whose first answer was lost.
	const [refusedRetry, setRefusedRetry] = useState<string>();
	// A fallback start keeps its request id until it is answered, so a retry after a
	// lost response cannot create a second session.
	const fallbackRequest = useRef<string | undefined>(undefined);
	const fallbackInFlight = useRef(false);
	const [heldAttachments, setHeldAttachments] = useState<FileAttachmentPayload[]>([]);
	const [heldIds, setHeldIds] = useState<string[]>([]);
	const [attachmentsPreparing, setAttachmentsPreparing] = useState(false);
	const onHeldAttachmentsChange = useCallback((attachments: FileAttachmentPayload[], preparing: boolean, ids: string[] = []) => {
		setHeldIds(ids);
		setHeldAttachments(attachments);
		setAttachmentsPreparing(preparing);
	}, []);
	// Bumped when a saved launch is resolved, so the page re-reads it.
	const [, setLaunchRevision] = useState(0);
	// "@" files and attachments go through the prepared worktree's session, which
	// becomes the task's session on send. Until it is ready, and in Scratchpad, which
	// has none, attachments stay in the composer and are uploaded with the task.
	const preparedId = task.preparedSessionId || undefined;
	const workspaceFiles = useQuery({
		queryKey: ["new-chat-files", hostKey, preparedId ?? ""],
		enabled: Boolean(preparedId),
		retry: false,
		staleTime: 30_000,
		// The worktree is still being created when the id arrives; ask again until it
		// exists, backing off so a stalled preparation is not polled every 1.5s.
		refetchInterval: (query) => (query.state.data ? 30_000 : Math.min(1_500 * 2 ** query.state.errorUpdateCount, 15_000)),
		queryFn: () => fetchWorkspacePaths(preparedId as string, hostId),
	});
	const stagePrepared = useStageAttachments(preparedId, hostId);
	const workspaceReady = Boolean(preparedId && workspaceFiles.data);
	// Files staged into one project's worktree do not exist in another's.
	const attachmentsProject = useRef(projectId);
	if (attachmentsProject.current !== projectId) {
		attachmentsProject.current = projectId;
		writeChatAttachments(draftScope, []);
	}
	const skills = useMemo(() => readChatSkills(task.agent.value, hostId), [hostId, task.agent.value]);
	const snapshot = useMemo<ConversationSnapshot>(
		() => ({ ...startingConversationSnapshot(draftId, task.agent.value || "claude-code"), controller: { state: "ready" } }),
		[draftId, task.agent.value],
	);
	const harness = task.agent.value;
	const template = useMemo(
		() => readChatSettingsTemplate(harness, hostId),
		[harness, hostId],
	);
	const barFor = (settings: TurnSettings): LaunchSettings => {
		const providerOptions = template ? draftProviderOptions(template.options, harness, task.chatModels, settings, task.approvalModes) : undefined;
		return {
			harness,
			projectId,
			hostId,
			models: providerOptions ? [] : task.chatModels,
			settings,
			configOptions: providerOptions,
			showApprovalMode: !task.approvalModes || task.approvalModes.length > 0,
			approvalModes: task.approvalModes,
		};
	};
	const barSettings = barFor(task.turnSettings);
	const providerOptions = barSettings.configOptions;
	// Sends capture the bar as it is once loading finishes, not as it was at Enter.
	const barRef = useRef(barSettings);
	barRef.current = barSettings;
	const chooseProviderOption = (optionId: string, value: ChatConfigOptionValue) => {
		const option = template?.options.find((candidate) => candidate.id === optionId);
		if (!option || !("value" in value)) return;
		// Partitioning returns copies of the options, so match them by id.
		const grouped = partitionConfigOptions(template?.options ?? []);
		const choice = option.choices.find((candidate) => candidate.value === value.value);
		if (grouped.model.some((candidate) => candidate.id === optionId)) {
			const model = choice ? catalogModelFor(choice, harness, task.chatModels) : undefined;
			if (model) task.chooseTurnSettings({ ...task.turnSettings, model: model.id });
		} else if (grouped.effort.some((candidate) => candidate.id === optionId)) {
			task.chooseTurnSettings({ ...task.turnSettings, reasoningEffort: value.value === "default" ? undefined : value.value });
		} else if (grouped.mode?.id === optionId && choice?.permissionMode) {
			task.chooseTurnSettings({ ...task.turnSettings, approvalMode: choice.permissionMode });
		}
	};

	// A send whose response was lost is retried with the same request id. It is saved
	// with its project and request, so the retry repeats exactly that request, even
	// after a reload; the page returns to that project until it is resolved.
	const pendingLaunch = readPendingLaunch(hostKey, draftScope);
	const [verified, setVerified] = useState<{ id: string; files: FileAttachmentPayload[] }>();
	const retryFiles = verified && verified.id === pendingLaunch?.clientMessageId ? verified.files : undefined;
	// A workflow selected in the ordinary composer may be absent from the
	// fresh form after a reload. The unresolved request owns its uploads.
	const verifyRetry = !!(recovery || (pendingLaunch ? pendingLaunch.replay.workflowRef : workflow));
	const pendingDelivery = verifyRetry && readChatSessionDraft(draftScope).composer.delivery;
	const missingJournal = pendingDelivery && pendingDelivery.state === "dispatching" && !Array.isArray(pendingLaunch?.documents);
	// A missing or rejected reader pin cannot settle an earlier lost send.
	// Only an empty receipt allows review with the original delivery ID.
	const [reviewId, setReviewId] = useState<string>();
	const needsReceipt = pendingLaunch?.projectId !== STANDALONE_WORKSPACE_ID &&
		!!pendingLaunch?.replay.workflowRef && (!pendingLaunch.replay.workflowReaderKey || pendingLaunch.receiptRequired === true);
	const reviewing = needsReceipt && reviewId === pendingLaunch?.clientMessageId;
	const checkReceipt = needsReceipt && !reviewing;
	const needsFiles = Boolean(pendingLaunch?.documents?.length && !retryFiles);
	const reviewed = reviewing ? task.launchSnapshot() : undefined;
	const reviewBlocked = reviewing && (accountBlocked || !task.workflowPreviewReady || !reviewed?.workflowReaderKey ||
		reviewed.workflowRef !== pendingLaunch?.replay.workflowRef);
	const retryBlocked = checkReceipt ? undefined : missingJournal ? "The original launch details are unavailable. Check your tasks before starting another run."
		: needsFiles ? "Reattach the original documents to retry."
		: reviewBlocked ? "Review the original workflow and its readers before retrying." : undefined;
	useEffect(() => {
		if (!pendingLaunch || pendingLaunch.projectId === projectId) return;
		void navigate({
			to: "/new",
			search: { project: pendingLaunch.projectId === STANDALONE_WORKSPACE_ID ? undefined : pendingLaunch.projectId, host: hostId, report },
			replace: true,
		});
	}, [hostId, navigate, pendingLaunch, projectId, report]);
	const resolveLaunch = (clientMessageId: string) => {
		clearPendingLaunch(hostKey, clientMessageId);
		setVerified(undefined);
		setLaunchRevision((revision) => revision + 1);
	};

	// Escape leaves, as closing the old dialog did; the draft is kept. Not while
	// Settings (which closes on the same key) or an input method owns it.
	const pendingRef = useRef(false);
	useEffect(() => {
		if (workflow) return;
		let settingsOwnsEscape = false;
		const noteSettings = (event: KeyboardEvent) => {
			if (event.key === "Escape") settingsOwnsEscape = useUiStore.getState().settingsModal !== null;
		};
		const onKeyDown = (event: KeyboardEvent) => {
			if (event.key !== "Escape" || event.defaultPrevented || event.isComposing || event.keyCode === 229) return;
			if (settingsOwnsEscape || pendingRef.current) return;
			if (document.querySelector('[role="menu"], [role="dialog"], [role="alertdialog"], [role="listbox"]')) return;
			if (taskAgent) taskAgent.onCancel();
			else if (router.history.canGoBack()) router.history.back();
		};
		window.addEventListener("keydown", noteSettings, true);
		window.addEventListener("keydown", onKeyDown);
		return () => {
			window.removeEventListener("keydown", noteSettings, true);
			window.removeEventListener("keydown", onKeyDown);
		};
	}, [router, taskAgent?.onCancel]);

	// Load the session page's code now: a first visit otherwise renders the
	// router's empty pending frame between this page and the session.
	useEffect(() => {
		if (taskAgent) return;
		void router.preloadRoute(sessionNavigateTarget(projectId, "preload", hostId)).catch(() => undefined);
	}, [hostId, projectId, router, taskAgent?.parentId]);

	const openSession = async (
		sessionId: string,
		brief: ConversationLocalEcho,
		settings: LaunchSettings,
		interfaceMode: "chat" | "tui",
		target: { projectId: string; hostId?: string },
	) => {
		if (interfaceMode === "chat" && (!taskAgent || brief.text.trim())) {
			seedOpeningLocalEcho(queryClient, sessionId, target.hostId, brief);
			rememberLaunchSettings(queryClient, sessionId, target.hostId, settings);
			rememberOpeningStart(queryClient, sessionId, target.hostId, brief.createdAt);
		}
		await queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(target.hostId) });
		if (target.hostId && !taskAgent) {
			await prepareCreatedRemoteSession(queryClient, target.hostId, sessionId);
		}
		const sessionProjectId = target.projectId;
		// After the composer settles this send, so its draft never outlives the page.
		// Someone who has since left, or opened another new task, stays where they are.
		setTimeout(() => {
			if (!mounted.current) return;
			const here = targetRef.current;
			if (here.projectId === target.projectId && here.hostId === target.hostId) {
				if (workflow) workflow.onCreated(sessionId);
				else if (taskAgent) taskAgent.onCreated(sessionId);
				else void navigate({ ...sessionNavigateTarget(sessionProjectId, sessionId, target.hostId), replace: true });
				return;
			}
			// The page now shows another project: the task is in the sidebar, and this
			// page is a fresh new chat again.
			setEcho(undefined);
			setLaunched(undefined);
		}, 0);
	};

	const send = async (text: string, attachments?: FileAttachmentPayload[], clientMessageId: string = crypto.randomUUID()) => {
		if (!validateAgentName()) throw Object.assign(new Error("Agent name is required. Enter a name to continue."), { name: "TaskCreateError", code: "TASK_CREATE_FAILED" });
		const target = { ...targetRef.current };
		const saved = readPendingLaunch(hostKey, draftScope, clientMessageId);
		if (retryBlocked || (verifyRetry && pendingLaunch && !saved)) {
			throw new Error(retryBlocked ?? "The pending launch changed. Reopen this draft.");
		}
		const reconcile = async (attempt: PendingLaunch) => {
			if (attempt.projectId !== target.projectId) throw new Error("Reopen the original project to check this receipt.");
			const sessionId = await taskReceipt(target.hostId, attempt).catch(() => undefined);
			if (!mounted.current || targetRef.current.hostId !== target.hostId || targetRef.current.projectId !== target.projectId ||
				!readPendingLaunch(hostKey, draftScope, clientMessageId)) throw new Error("The pending launch changed.");
			if (sessionId === undefined) {
				const message = "Couldn’t verify the original task receipt. Reconnect to the host and retry.";
				setRefusedRetry(message);
				throw new Error(message);
			}
			if (sessionId) {
				await openSession(sessionId, { clientMessageId, text, createdAt: new Date().toISOString() },
					attempt.settings, attempt.replay.mode ?? task.effectiveInterface, target);
				resolveLaunch(clientMessageId);
				return;
			}
			const { taskType, workflowRef, requestedOutput } = attempt.replay;
			task.workflowControl?.onChange({ taskType, workflowRef, requestedOutput });
			setRefusedRetry(undefined);
			setReviewId(clientMessageId);
			// Keep the composer delivery unresolved until the user retries explicitly.
			throw new Error("Review workflow settings before retrying.");
		};
		if (saved && checkReceipt) return reconcile(saved);
		if (saved && (verifyRetry || saved.replay.workflowRef)) {
			if (!saved.documents || saved.documents.length !== (retryFiles?.length ?? 0) ||
				JSON.stringify(saved.documents) !== JSON.stringify(pendingLaunch?.documents)) {
				throw new Error("Reattach the original documents to retry.");
			}
			attachments = retryFiles;
		}
		// An echo removes the tray that owns live preview validation. Leave it
		// mounted for a fresh send so a refetch or consent can still finish.
		if (!saved && (accountBlocked || !taskRef.current.workflowPreviewReady)) {
			throw Object.assign(
				new Error(accountBlocked ?? "Check the workflow preview and confirm the GitHub publisher if required, then send again."),
				{ name: "TaskCreateError", code: "TASK_CREATE_FAILED" },
			);
		}
		const brief = { clientMessageId, text, createdAt: new Date().toISOString() };
		setEcho(brief);
		setRefusedRetry(undefined);
		// Held still from Enter; replaced by the loaded bar once the page is ready.
		setLaunched(saved?.settings ?? barRef.current);
		try {
			// A saved send belongs to its own project; the page is on its way back there.
			if (saved && saved.projectId !== target.projectId) throw new Error("Unable to start task");
			// A send right after opening waits for the project and agents to load,
			// unless loading has already failed or the page has gone.
			const ready = () => saved && !reviewing ? taskRef.current.canRetryPending : taskRef.current.canSubmit;
			if (!(await until(() => !mounted.current || ready() || Boolean(taskRef.current.remoteLoadError), 10_000)) || !mounted.current || !ready()) {
				// The composer shows this reason with the returned brief, so the notice below steps aside.
				setReportedLoadError(taskRef.current.remoteLoadError);
				throw Object.assign(new Error(taskRef.current.remoteLoadError ?? "Unable to start task"), { code: "TASK_NOT_READY" });
			}
			// Nothing was created yet, so a page that moved to another project or host
			// returns the brief rather than starting it there.
			const here = targetRef.current;
			if (here.projectId !== target.projectId || here.hostId !== target.hostId) {
				throw Object.assign(new Error("Unable to start task"), { code: "TASK_RETARGETED" });
			}
			const launch = taskRef.current;
			const settings = saved && !reviewing ? saved.settings : barRef.current;
			const replay = reviewed ?? saved?.replay ?? launch.launchSnapshot();
			if (reviewing && saved) {
				// Persist the reviewed request before dispatch so a lost response replays it exactly.
				if (!replay.workflowReaderKey || replay.workflowRef !== saved.replay.workflowRef ||
					!readPendingLaunch(hostKey, draftScope, clientMessageId) ||
					!writePendingLaunch(hostKey, { ...saved, replay, settings, receiptRequired: undefined })) {
					throw new Error("Couldn’t save the reviewed workflow. Check the selection and retry.");
				}
			}
			setLaunched(settings);
			let documents: DocumentCheck[] | undefined;
			if (!saved && (recovery || replay.workflowRef)) {
				try {
					documents = await documentChecks(attachments ?? []);
				} catch {
					throw Object.assign(new Error("Couldn’t verify the documents for a safe retry. Nothing was sent."), { name: "TaskCreateError" });
				}
				if (!mounted.current || targetRef.current.projectId !== target.projectId || targetRef.current.hostId !== target.hostId) {
					throw Object.assign(new Error("Reopen this draft before sending."), { name: "TaskCreateError" });
				}
			}
			if (!saved) {
				const recorded = writePendingLaunch(hostKey, {
					clientMessageId, projectId: target.projectId, replay, settings, documents,
					...(taskAgent ? { taskAgentName: agentName } : {}),
				});
				if (documents && !recorded) {
					throw Object.assign(new Error("Couldn’t save the launch details for a safe retry. Nothing was sent."), { name: "TaskCreateError" });
				}
				if (documents?.length && attachments) setVerified({ id: clientMessageId, files: attachments });
			}
			const sessionId = await launch.launch(text, { clientRequestId: clientMessageId, replay, attachments, retryPending: Boolean(saved) });
			resolveLaunch(clientMessageId);
			await openSession(sessionId, brief, settings, replay.mode ?? launch.effectiveInterface, target);
		} catch (error) {
			setEcho(undefined);
			if (saved?.replay.workflowRef && saved.projectId !== STANDALONE_WORKSPACE_ID &&
				error instanceof Error && "status" in error && error.status === 409 && apiErrorCode(error) === "TASK_CHANGED") {
				// A reviewed retry may have replaced the original replay. Keep the
				// latest attempt and require another receipt even after a reload.
				const attempt = readPendingLaunch(hostKey, draftScope, clientMessageId);
				if (!attempt || attempt.projectId !== target.projectId) throw new Error("The pending launch changed.");
				setReviewId(undefined);
				if (!writePendingLaunch(hostKey, { ...attempt, receiptRequired: true })) {
					throw new Error("Couldn’t save the receipt check. Check your tasks before retrying.");
				}
				return reconcile(attempt);
			}
			// Only a refusal from the daemon is final: it returns the brief with the
			// reason. A lost response, or a failure after the session may have started,
			// stays uncertain, so the composer retries with the same request id. A refused
			// retry says nothing about the attempt whose answer was lost: the composer
			// still holds it, so it stays pinned to its project and settings.
			if (saved && !sendIsUncertain(error)) setRefusedRetry(apiErrorMessage(error, "Unable to start task"));
			if (sendIsUncertain(error) || saved) throw error;
			resolveLaunch(clientMessageId);
			throw Object.assign(apiErrorException(error, "Unable to start task"), { code: "TASK_CREATE_FAILED" });
		}
	};

	// The fallback starts what the composer holds now; a brief the user cleared stays cleared.
	const sendFallback = async () => {
		const text = readChatSessionDraft(draftScope).composer.text.trim();
		// A second click before the page re-renders must not start it twice.
		if (!text || fallbackInFlight.current || accountBlocked || attachmentsPreparing || !validateAgentName()) return;
		fallbackInFlight.current = true;
		const target = { ...targetRef.current };
		fallbackRequest.current ??= crypto.randomUUID();
		const clientMessageId = fallbackRequest.current;
		const brief = { clientMessageId, text, createdAt: new Date().toISOString() };
		const fallback = task.fallbackAction;
		// The bar shows what the fallback actually sends.
		const settings = fallback === "bypass-permissions"
			? barFor({ ...task.turnSettings, approvalMode: "bypass-permissions" })
			: barSettings;
		setFallbackFailed(false);
		setEcho(brief);
		setLaunched(settings);
		try {
			const sessionId = await task.launchFallback(brief.text, clientMessageId, heldAttachments);
			fallbackRequest.current = undefined;
			writeChatComposerText(draftScope, "");
			writeChatAttachments(draftScope, []);
			purgeFileAttachments(chatDraftScopeKey(draftScope));
			await openSession(sessionId, brief, settings, fallback === "tui" ? "tui" : task.effectiveInterface, target);
		} catch (error) {
			if (!sendIsUncertain(error)) fallbackRequest.current = undefined;
			// The hook keeps the reason; the notice below shows it.
			setFallbackFailed(true);
			setEcho(undefined);
		} finally {
			fallbackInFlight.current = false;
		}
	};

	const pending = Boolean(echo);
	const frozen = pending || Boolean(pendingLaunch && !reviewing);
	const frozenSettings = launched ?? pendingLaunch?.settings;
	// A saved send took a report page to its project; once settled, the report goes back.
	useEffect(() => {
		if (!report || frozen || projectId === STANDALONE_WORKSPACE_ID) return;
		void navigate({ to: "/new", search: { host: hostId, report }, replace: true });
	}, [frozen, hostId, navigate, projectId, report]);
	useEffect(() => {
		if (!recovery && !report && !frozen) dropReportPrompt(draftScope);
	}, [draftScope, frozen, recovery, report]);
	pendingRef.current = pending;
	// From the send on, the shell gives this page the session's top bar, before the
	// first message paints, so the message sits where the session shows it.
	useLayoutEffect(() => {
		if (taskAgent) return;
		useUiStore.getState().setNewChatSending(pending);
		return () => useUiStore.getState().setNewChatSending(false);
	}, [pending, taskAgent?.parentId]);
	const notice = pending ? null : checkReceipt ? (
		refusedRetry ? <p role="alert">{refusedRetry}</p> :
			<p role="status">Retry safely to check the original task receipt. This check won’t start another task.</p>
	) : missingJournal ? (
		<p role="alert">{retryBlocked}</p>
	) : needsFiles && pendingLaunch?.documents ? (
		<LaunchDocuments key={pendingLaunch.clientMessageId} expected={pendingLaunch.documents}
			onVerified={files => setVerified({ id: pendingLaunch.clientMessageId, files })} />
	) : reviewing ? (
		<p role="status">No task was recorded. Review {pendingLaunch?.replay.workflowRef}, its readers and the current task settings, then retry safely.</p>
	) : task.error && (task.errorAction || fallbackFailed) ? (
		<div role="alert" className="flex items-center gap-2 px-1 text-xs text-destructive">
			<span>{task.error}</span>
			{task.errorAction ? <div className="flex items-center gap-2">
				{task.errorAction.input ? <input
					aria-label={task.errorAction.input.label}
					value={task.errorAction.input.value}
					onChange={(event) => task.errorAction?.input?.onChange(event.target.value)}
					className="min-w-0 max-w-40 rounded border border-current bg-background px-2 py-1 text-foreground"
				/> : null}
				<Button size="sm" variant="ghost" disabled={Boolean(task.errorAction.input && !task.errorAction.input.value.trim())} onClick={task.errorAction.onClick}>{task.errorAction.label}</Button>
			</div> : null}
		</div>
	) : task.status ? (
		<p role="status" className="px-1 text-xs text-foreground">{task.status}</p>
	) : task.fallbackAction && !(verifyRetry && pendingLaunch) ? (
		<div className="flex items-center justify-end">
			<Button size="sm" variant="secondary" disabled={!!accountBlocked || attachmentsPreparing || !task.workflowPreviewReady} onClick={() => void sendFallback()}>{task.fallbackLabel}</Button>
		</div>
	) : pendingLaunch && refusedRetry ? (
		<p role="alert" className="px-1 text-xs text-destructive">{refusedRetry}</p>
	) : retryFiles ? (
		<p role="status" className="break-words text-sm">Ready to retry with the original documents. {retryFiles.map(file => file.name).join(", ")}</p>
	) : task.remoteLoadError && !task.groupControl?.needsConfirmation && task.remoteLoadError !== reportedLoadError ? (
		<p role="alert" className="px-1 text-xs text-destructive">{task.remoteLoadError}</p>
	) : typeof task.modelWarning === "string" ? (
		<div className="flex items-center gap-2 px-1">
			<p role="status" className="min-w-0 text-xs text-warning">{task.modelWarning}</p>
			{task.modelWarningRetries ? (
				<Button size="xs" variant="ghost" className="shrink-0" onClick={() => void task.refreshModels().catch(() => undefined)}>
					Retry
				</Button>
			) : null}
		</div>
	) : task.modelWarning;

	return (
		<div ref={page} className="flex h-full min-h-0 flex-col">
			{accountBlocked && (!pendingLaunch || reviewing) && <p role="alert" className="px-4 py-2 text-sm">{accountBlocked}</p>}
			{recovery && !pendingLaunch && <p role="status" className="px-4 py-2 text-sm">New Planning draft · Files stay with the original task. {recovery.missing && "The original question is unavailable. Enter it here. "}{minimumFiles && heldIds.length < minimumFiles ? "Attach your documents before sending." : selectedWorkflow ? "Review the question and workflow before sending." : "Choose a workflow before sending."}</p>}
			{/* No session yet: the shared session frame with no tabs holds the header's
			    place and surface, so nothing moves or changes colour at handoff. The
			    divider is dropped (styles.css) so the bar reads as bare chrome. */}
			{taskAgent || workflow ? null : <div aria-hidden="true" className="new-chat-topbar flex h-toolbar w-full shrink-0 overflow-hidden">
				<SessionTabsTopbar hideActions tabs={null} />
			</div>}
			{/* The placeholder bar above is its drag region; without it (bar-less panel) this keeps the top edge draggable. */}
			{taskAgent || workflow ? null : <BareTopbarDragStrip />}
			<ChatWorkspace
				// A different project is a different worktree: the composer reloads its
				// draft (text kept, staged files dropped above). So does a draft written
				// from outside this page.
				key={`${projectId}:${draftRevision}`}
				snapshot={snapshot}
				uiSessionId={draftId}
				// The pending launch below tracks its own unanswered send.
				parkUnsentSends={false}
				// The session is titled after its brief, so the tab already reads that way.
				sessionTitle={echo ? sessionNameFromBrief(echo.text) : "New task"}
				sessionRole="worker"
				hideHeader
				centerInWindow
				welcomeHeading={report ? "What went wrong?" : undefined}
				welcomeFields={taskAgent ? (submit) => <label className="mb-3 flex flex-col gap-1.5 text-sm">
					<span className="text-muted-foreground">Agent name</span>
					<input
						ref={nameInput}
						aria-label="Agent name"
						required
						aria-invalid={nameInvalid}
						aria-describedby={nameInvalid ? nameErrorId : undefined}
						maxLength={100}
						value={agentName}
						disabled={frozen}
						onChange={(event) => {
							setAgentName(event.target.value);
							if (event.target.value.trim()) setNameInvalid(false);
						}}
						onKeyDown={(event) => {
							// Enter sends from here too, on the composer's configured key.
							if (event.key !== "Enter" || event.shiftKey || event.altKey || event.nativeEvent.isComposing || event.keyCode === 229) return;
							if (!enterSends && !event.metaKey && !event.ctrlKey) return;
							event.preventDefault();
							submit();
						}}
						onBlur={() => setNameInvalid(!agentName.trim())}
						placeholder="Second review, implementation round 2…"
						className={cn("rounded-lg border bg-background px-3 py-2 outline-none", nameInvalid ? "border-destructive focus:border-destructive" : "border-border focus:border-ring")}
					/>
					{nameInvalid ? <span id={nameErrorId} role="alert" className="text-xs text-destructive">Agent name is required. Enter a name to continue.</span> : null}
				</label> : undefined}
				localEchos={echo ? [echo] : undefined}
				openingStartedAt={echo?.createdAt}
				holdAttachments
				onHeldAttachmentsChange={onHeldAttachmentsChange}
				onComposerInput={promptChanged}
				// Workflow input files come from launch attachments. Staging would
				// replace their bytes with paths in the prompt.
				onStageAttachments={workspaceReady && !recovery && !task.workflowControl?.value.workflowRef ? stagePrepared : undefined}
				filePaths={workspaceFiles.data?.paths}
				filePathsTruncated={workspaceFiles.data?.truncated}
				skills={skills}
				composerTray={taskAgent ? (
					<div className="flex flex-wrap items-center gap-2">
						<Button type="button" size="sm" variant="quiet" disabled={frozen} onClick={taskAgent.onCancel}>Cancel</Button>
						{task.interfaceControl ? <SessionInterfacePicker {...task.interfaceControl} disabled={frozen || task.interfaceControl.disabled} /> : null}
						{task.memories ? <MemoryOptIn {...task.memories} disabled={frozen} /> : null}
						<Button type="button" size="sm" variant="quiet" disabled={frozen || task.isSubmitting || !task.canSubmit || !agentName.trim()} onClick={() => { void send("").catch(() => setFallbackFailed(true)); }}>Start empty</Button>
					</div>
				) : (
					<NewChatTray key={hostKey} task={task} files={{
						promptProvided: reviewing && pendingDelivery ? !!pendingDelivery.requestText.trim() : promptProvided,
						ids: reviewing ? (retryFiles ?? []).map((_, i) => String(i)) : heldIds, pending: attachmentsPreparing,
						attach: () => page.current?.querySelector<HTMLInputElement>(reviewing ? '[aria-label="Reattach documents"]' : '[aria-label="Message tools"] input[type="file"]')?.click(),
					}} frozen={frozen} replay={reviewing ? undefined : pendingLaunch?.replay}>
						<NewChatProjectPicker projectId={projectId} hostId={hostId} disabled={frozen || reviewing || report || !!related || !!workflow || !!recovery} onChange={(project) => void navigate({ to: "/new", search: { project, host: hostId }, replace: true })} />
					</NewChatTray>
				)}
				sendBlockedReason={retryBlocked ?? (!pendingLaunch ? accountBlocked ?? (!task.workflowPreviewReady ? "Check the workflow setup before sending." : undefined) : undefined)}
				validateSend={taskAgent ? validateAgentName : undefined}
				onSend={send}
				busy={pending}
				draftSettings={frozen ? (frozenSettings ? <LaunchSettingsBar {...frozenSettings} /> : null) : (
					<>
						<TurnSettingsBar
							models={barSettings.models}
							settings={barSettings.settings}
							harness={harness}
							onChange={providerOptions && hasProviderPermissionMode(providerOptions) ? undefined : task.chooseTurnSettings}
							configOptions={providerOptions}
							onChangeConfigOption={providerOptions ? chooseProviderOption : undefined}
							showApprovalMode={barSettings.showApprovalMode}
							unsetModelLabel={barSettings.unsetModelLabel}
							approvalModes={barSettings.approvalModes}
							// The session's own picker, so the bar is the one the chat keeps. With no
							// session to switch yet, picking another agent changes it at once.
							agentSwitch={{
								projectId,
								hostId,
								agents: task.agentChoices,
								disabled: task.agent.disabled,
								onPendingChange: (next) => {
									if (next) task.switchAgent(next.harness, { model: next.model, effort: next.effort ?? next.shownEffort });
								},
								account: accountChoice,
							}}
							autoSelectEffortOnOpen
						/>
					</>
				)}
				draftNotice={notice}
			/>
		</div>
	);
}

/**
 * The agent's model, effort, and permission options, set to this chat's choices.
 * Undefined when they cannot show exactly what the task will start with; the page
 * then draws AO's own controls instead.
 */
function draftProviderOptions(options: ChatConfigOption[], harness: string, models: ChatModel[], settings: TurnSettings, approvalModes?: ApprovalMode[]): ChatConfigOption[] | undefined {
	const grouped = partitionConfigOptions(options);
	const out: ChatConfigOption[] = [];
	const model = grouped.model[0];
	if (!model) return undefined;
	// The agent's own rows, as its session's bar is given them. The bar folds a
	// Default row into the model its description names; folded here as well, that
	// model's row would be gone before the bar sees it (Fable, where it is this
	// agent's default).
	const rows = options.find((option) => option.id === model.id)?.choices ?? model.choices;
	// Resolve each template row once. A disabled route must not reappear via
	// another model with the same catalog name.
	const matches = rows.flatMap((choice) => {
		const item = catalogModelFor(choice, harness, models);
		return item ? [{ choice, item }] : [];
	});
	// Fall back to AO's controls if the template cannot show every offered model.
	const listed = new Set(matches.map(({ item }) => item.id));
	if (models.some((item) => item.id !== "default" && !listed.has(item.id))) return undefined;
	const selected = matches.find(({ choice }) => choice.value === settings.model) ??
		matches.find(({ item }) => item.id === settings.model);
	if (!selected?.choice.value) return undefined;
	const modelChoices = matches.map(({ choice, item }) => item.hint ? { ...choice, hint: item.hint } : choice);
	out.push({ ...model, choices: modelChoices, currentValue: selected.choice.value });
	const effort = grouped.effort[0];
	if (effort) {
		// Efforts belong to a model; the template's list must match the chosen one's.
		const offered = new Set(selected.item.efforts ?? []);
		const listedEfforts = effort.choices.map((choice) => choice.value).filter((value) => value !== "default");
		if (listedEfforts.length !== offered.size || listedEfforts.some((value) => !offered.has(value))) return undefined;
		out.push({ ...effort, currentValue: settings.reasoningEffort || "default" });
	}
	if (grouped.mode) {
		// Only choices a new task can start with: those with an AO permission equivalent.
		const choices = grouped.mode.choices.filter((choice) => choice.permissionMode && (!approvalModes || approvalModes.includes(choice.permissionMode)));
		const value = choices.find((choice) => choice.permissionMode === settings.approvalMode)?.value;
		if (!value) return undefined;
		out.push({ ...grouped.mode, choices, currentValue: value });
	}
	return out;
}

// Errors raised after the daemon may have created the session: a retry with the
// same request id must be possible, so these never count as a final refusal.
const POST_START_ERRORS = new Set([
	"SPAWN_COMMIT_FAILED", "SPAWN_INTERNAL", "SPAWN_PROMPT_DELIVERY_FAILED", "SPAWN_LAUNCH_COMMAND_FAILED",
	"SPAWN_SUPERVISOR_FAILED", "SPAWN_PREPARE_LAUNCH_FAILED", "RUNTIME_CREATE_FAILED",
]);

/**
 * A send whose outcome is unknown: no answer, a server error (the create may
 * have gone through before it failed), a rate limit that names no plan limit,
 * or a failure after the session may exist.
 */
function sendIsUncertain(error: unknown): boolean {
	if (!(error instanceof Error)) return true;
	const code = "code" in error && typeof error.code === "string" ? error.code : undefined;
	const status = "status" in error && typeof error.status === "number" ? error.status : undefined;
	if (status !== undefined && (status === 0 || status >= 500)) return true;
	// A plan's limit has its own message and its Upgrade; any other 429 is retried.
	if (status === 429) return true;
	if (code) return POST_START_ERRORS.has(code);
	return error.name !== "TaskCreateError";
}

type PendingLaunch = {
	documents?: DocumentCheck[];
	clientMessageId: string;
	projectId: string;
	replay: LaunchReplay;
	settings: LaunchSettings;
	taskAgentName?: string;
	receiptRequired?: boolean;
};
const PENDING_LAUNCH_KEY = "ao.newTask.pendingLaunch.v1";

async function taskReceipt(hostId: string | undefined, { projectId, clientMessageId }: PendingLaunch) {
	const connection = hostId && connectionRevisionForHost(hostId);
	const { data } = await clientForSessionHost(hostId).GET("/api/v1/projects/{projectId}/task-receipts/{clientRequestId}", {
		params: { path: { projectId, clientRequestId: clientMessageId } },
	});
	if (hostId && connection !== connectionRevisionForHost(hostId)) return;
	if (data?.projectId !== projectId || data.clientRequestId !== clientMessageId || typeof data.sessionId !== "string") return;
	return data.sessionId;
}

function readPendingLaunches(): Record<string, PendingLaunch> {
	try {
		const parsed: unknown = JSON.parse(window.localStorage.getItem(PENDING_LAUNCH_KEY) ?? "{}");
		return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? (parsed as Record<string, PendingLaunch>) : {};
	} catch {
		return {};
	}
}

/**
 * This host's unresolved send, while the composer still holds its delivery; a send
 * the composer no longer holds is dropped. With an id, only that send.
 */
function readPendingLaunch(hostKey: string, scope: { sessionId: string; incarnation: string }, clientMessageId?: string): PendingLaunch | undefined {
	const saved = readPendingLaunches()[hostKey];
	if (!saved) return undefined;
	if (readChatSessionDraft(scope).composer.delivery?.clientMessageId !== saved.clientMessageId) {
		clearPendingLaunch(hostKey);
		return undefined;
	}
	return clientMessageId === undefined || saved.clientMessageId === clientMessageId ? saved : undefined;
}

function writePendingLaunch(hostKey: string, launch: PendingLaunch): boolean {
	try {
		window.localStorage.setItem(PENDING_LAUNCH_KEY, JSON.stringify({ ...readPendingLaunches(), [hostKey]: launch }));
		return true;
	} catch {
		return false;
	}
}

/** Drops this host's saved send; with an id, only when it is still that send. */
function clearPendingLaunch(hostKey: string, clientMessageId?: string): void {
	const all = readPendingLaunches();
	if (!(hostKey in all)) return;
	if (clientMessageId !== undefined && all[hostKey]?.clientMessageId !== clientMessageId) return;
	delete all[hostKey];
	try {
		window.localStorage.setItem(PENDING_LAUNCH_KEY, JSON.stringify(all));
	} catch {
		// Nothing to undo: an unreadable entry is dropped on the next read.
	}
}

/** Resolves once `ready` holds, or false when it has not within `ms`. */
async function until(ready: () => boolean, ms: number): Promise<boolean> {
	const deadline = Date.now() + ms;
	while (!ready() && Date.now() < deadline) await new Promise((resolve) => setTimeout(resolve, 100));
	return ready();
}

/** Only plain IDs can be aliases. Encoded routes must match exactly in both directions. */
function catalogModelFor(choice: { value: string; name: string }, harness: string, models: ChatModel[]): ChatModel | undefined {
	const exact = models.find((item) => item.id === choice.value);
	if (exact || modelRoute(choice.value)) return exact;
	return models.find((item) => !modelRoute(item.id) && agentModelDisplayLabel(harness, item.displayName) === choice.name);
}

function NewChatProjectPicker({ projectId, hostId, disabled, onChange }: { projectId: string; hostId?: string; disabled?: boolean; onChange: (projectId: string) => void }) {
	const localWorkspaces = useWorkspaceQuery().data ?? [];
	const remoteWorkspaces = useRemoteWorkspaces().data ?? [];
	const workspaces = hostId ? remoteWorkspaces.filter((workspace) => workspace.hostId === hostId) : localWorkspaces;
	const projects = workspaces.filter((workspace) => workspace.id !== STANDALONE_WORKSPACE_ID && !isScratchpadWorkspace(workspace));
	const projectOptions = [
		{ value: STANDALONE_WORKSPACE_ID, label: "Sessions" },
		...projects.map((project) => ({ value: project.id, label: project.name })),
	];
	// A project that is not (or not yet) listed, such as one still loading or deleted,
	// reads as unselected rather than as the scratchpad.
	const selectedProjectName = projectId === STANDALONE_WORKSPACE_ID
		? "Sessions"
		: projects.find((project) => project.id === projectId)?.name ?? "Select project";
	const hostLabel = hostId ? labelForHost(hostId) ?? hostId : undefined;
	const requestCreateProject = useUiStore((state) => state.requestCreateProject);
	return (
		<SettingsOptionMenu
			aria-label={`Project: ${selectedProjectName}`}
			value={projectId}
			options={projectOptions}
			onChange={onChange}
			disabled={disabled}
			menuAlign="start"
			menuClassName="w-48 max-h-72"
			triggerVariant="ghost"
			triggerClassName={cn(TRIGGER_CLASS, "w-fit shrink-0")}
			showCaret={false}
			// Icon and label share the row's colour, so hover changes both together.
			menuItemClassName="gap-2! [&_svg]:text-current!"
			// Adding a project opens the local Add Project flow, so remote hosts skip it.
			action={hostId ? undefined : {
				label: "Create new",
				icon: <Plus aria-hidden="true" className="size-icon-sm shrink-0" />,
				onSelect: requestCreateProject,
			}}
			renderTrigger={() => (
				<span className="inline-flex min-w-0 items-center gap-1.5">
					<ProjectIcon projectId={projectId} className="size-3.5 text-muted-foreground" />
					<span className="min-w-0 truncate">{selectedProjectName}</span>
					{hostLabel ? <span className="max-w-48 truncate text-muted-foreground">· {hostLabel}</span> : null}
				</span>
			)}
			renderMenuItem={(option) => (
				<>
					<ProjectIcon projectId={option.value} className="size-icon-sm" />
					<span className="min-w-0 truncate">{option.label}</span>
				</>
			)}
		/>
	);
}

function ProjectIcon({ projectId, className }: { projectId: string; className: string }) {
	const Icon = projectId === STANDALONE_WORKSPACE_ID ? StickyNote : Folder;
	return <Icon aria-hidden="true" className={cn("shrink-0", className)} />;
}
