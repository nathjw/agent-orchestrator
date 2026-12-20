import { taskPollInterval } from "../../renderer/lib/remote-polling";
import {
	Archive,
	Brain,
	Clock3,
	GitFork,
	Loader2,
	Lock,
	Pencil,
	Play,
	Square,
} from "../../renderer/components/app-icons";
import { SessionPaneTab } from "../../renderer/components/CenterPane";
import { AgentAvatar } from "../../renderer/components/AgentAvatar";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { NewChatPage } from "../../renderer/components/NewChatPage";
import {
	TabDropdownMenu,
	type TabMenuSpec,
} from "../../renderer/components/TabContextMenu";
import type { MenuEntry } from "../../renderer/components/menu-model";
import { RoundedInterfaceIcon } from "../../renderer/components/SessionInterfaceSwitch";
import { useSessionForkOptions } from "../../renderer/components/SessionForkControls";
import { useSessionInterfaceSwitch } from "../../renderer/hooks/useSessionInterfaceSwitch";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { aoBridge } from "../../renderer/lib/bridge";
import { apiErrorMessage } from "../../renderer/lib/api-client";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import {
	baseUrlForHost,
	clientForSessionHost,
} from "../../renderer/lib/host-clients";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import {
	conversationQueryKey,
	useConversation,
} from "../../renderer/hooks/useConversation";
import {
	SessionChatSurface,
	type ConversationWorkState,
} from "../../renderer/components/chat/SessionChatSurface";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { TerminalPane } from "../../renderer/components/TerminalPane";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import {
	createTerminalMux,
	muxUrlFromApiBase,
} from "../../renderer/lib/terminal-mux";
import {
	clampTerminalFontSize,
	initialTerminalFontSize,
	terminalFontSizeStorageKey,
} from "../../renderer/lib/terminal-font-size";
import { useSessionLinkNavigation } from "../../renderer/lib/use-session-link-navigation";
import { LOCAL_HOST, sessionUiKey } from "../../renderer/lib/hosts";
import { useResolvedTheme, useUiStore } from "../../renderer/stores/ui-store";
import { useSessionInsightsStore } from "../../renderer/stores/session-insights-store";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";
import { createSessionTabState } from "../../renderer/lib/session-tab-state";
import type { WorkspaceSession } from "../../renderer/types/workspace";

const useSelectedAgent = createSessionTabState<string | undefined>(undefined);
const useArchivedAgents = createSessionTabState(false);

type Agent = components["schemas"]["ControllersSessionView"];
type AgentAction =
	| "lock"
	| "unlock"
	| "archive"
	| "restore"
	| "rename"
	| "resume"
	| "fork";
const keyFor = (hostId: string | undefined, taskId: string) => [
	"task-agents",
	hostId ?? "local",
	taskId,
];
const tabKey = (id: string) => `task-agent:${id}`;
const frozenAgent = (agent: Agent, parent?: WorkspaceSession) =>
	Boolean(
		agent.isTerminated ||
		agent.taskAgentLocked ||
			agent.taskAgentArchived ||
			agent.taskAgentStopPending ||
			parent?.isTerminated,
	);
function workspaceAgent(
	agent: Agent,
	parent: WorkspaceSession,
	hostId?: string,
): WorkspaceSession {
	return {
		...toWorkspaceSession(agent, {
			id: parent.workspaceId,
			name: parent.workspaceName,
		}),
		taskCostLimitReached: parent.taskCostLimitReached || agent.taskCostLimitReached,
		hostId,
	};
}

export function useTaskAgents(
	session: WorkspaceSession | undefined,
	hostId?: string,
	initialAgentId?: string,
) {
	const enabled =
		Boolean(
			hostId &&
				hostId !== LOCAL_HOST &&
				session &&
				!session.taskParentId &&
				session.kind === "worker",
		);
	const selectionKey = sessionUiKey(session?.id ?? "", hostId);
	const [selected, setSelected] = useSelectedAgent(selectionKey);
	const [showArchived, setShowArchived] = useArchivedAgents(selectionKey);
	const [rename, setRename] = useState<{ id: string; name: string }>();
	const renameInput = useRef<HTMLInputElement>(null);
	const forkRequests = useRef(new Map<string, string>());
	const clear = useCallback(() => setSelected(undefined), [setSelected]);
	const previousLink = useRef({ selectionKey, initialAgentId });
	useEffect(() => {
		const previous = previousLink.current;
		previousLink.current = { selectionKey, initialAgentId };
		if (!session) return;
		if (initialAgentId) {
			setSelected(initialAgentId);
			setShowArchived(true);
		} else if (previous.selectionKey === selectionKey && previous.initialAgentId) {
			clear();
		}
	}, [selectionKey, Boolean(session), initialAgentId, setSelected, setShowArchived, clear]);
	const queryClient = useQueryClient();
	const query = useQuery({
		queryKey: keyFor(hostId, session?.id ?? ""),
		enabled,
		retry: false,
		refetchInterval: () => taskPollInterval(queryClient, hostId),
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/task-agents",
				{ params: { path: { sessionId: session!.id } } },
			);
			if (error) throw error;
			if (!data?.agents) throw new Error("Unable to load task agents.");
			return Promise.all(data.agents.map(async (agent) => ({
				...agent,
				artifactFiles: await Promise.all((agent.artifactFiles ?? []).map(async (artifact) => ({
					...artifact,
					inlineUrl: undefined,
					rawUrl: artifact.rawUrl && hostId
						? await aoBridge.remotes.previewUrl(hostId, agent.id, artifact.rawUrl)
						: undefined,
				}))),
			})));
		},
	});
	const agents = query.data;
	const hasAgent = useCallback((id: string) => agents?.some((agent) => agent.id === id) ?? false, [agents]);
	const select = useCallback((id: string) => {
		setSelected(id);
		if (agents?.some((agent) => agent.id === id && agent.taskAgentArchived)) setShowArchived(true);
	}, [agents, setSelected, setShowArchived]);
	const selectedAgent = agents?.find((agent) => agent.id === selected);
	// React Query tracks property reads. The lead only needs roster changes,
	// while an agent selection must wait for an in-flight read before clearing.
	const selectionFetching = Boolean(selected && selected !== "new" && query.isFetching);
	useEffect(() => {
		if (!selected || selected === "new" || !query.isSuccess || selectionFetching) return;
		if (!selectedAgent) clear();
		else if (selectedAgent.taskAgentArchived) setShowArchived(true);
	}, [selected, selectedAgent, query.isSuccess, selectionFetching, clear, setShowArchived]);
	const sessions = useMemo(
		() => session ? (agents ?? []).map((agent) => workspaceAgent(agent, session, hostId)) : [],
		[agents, session, hostId],
	);
	const activeSession = sessions.find((agent) => agent.id === selected);
	const readonly = Boolean(
		selectedAgent && frozenAgent(selectedAgent, session),
	);
	const interfaceUi = useSessionInterfaceSwitch(
		activeSession?.id ?? "",
		enabled && !readonly ? activeSession : undefined,
		hostId,
	);
	const forkOptions = useSessionForkOptions(
		activeSession,
		enabled && !readonly,
	);
	const [work, setWork] = useState<{ id: string; busy: boolean }>();
	const onWorkChange = useCallback(
		(next: ConversationWorkState) => {
			interfaceUi.onConversationWorkChange(next);
			const id = activeSession?.id ?? "";
			const busy = next.controllerBusy || next.hasRunningTurn;
			setWork((old) =>
				old?.id === id && old.busy === busy ? old : { id, busy },
			);
		},
		[activeSession?.id, interfaceUi.onConversationWorkChange],
	);
	useEffect(() => {
		if (
			selectedAgent &&
			interfaceUi.renderedMode &&
			selectedAgent.mode !== interfaceUi.renderedMode
		)
			void query.refetch();
	}, [
		selectedAgent?.id,
		selectedAgent?.mode,
		interfaceUi.renderedMode,
		interfaceUi.activeTransition,
	]);
	const mutation = useMutation({
		mutationFn: async ({
			id,
			action,
			name,
		}: {
			id: string;
			action: AgentAction;
			name?: string;
		}): Promise<string | undefined> => {
			const client = clientForSessionHost(hostId);
			if (action === "fork") {
				let requestId = forkRequests.current.get(id);
				if (!requestId) {
					requestId = crypto.randomUUID();
					forkRequests.current.set(id, requestId);
				}
				const { data, error } = await client.POST(
					"/api/v1/sessions/{sessionId}/fork",
					{
						params: { path: { sessionId: id } },
						body: { clientRequestId: requestId },
					},
				);
				if (error || !data)
					throw apiErrorException(error, "Could not fork this agent.");
				forkRequests.current.delete(id);
				return data.sessionId;
			}
			if (action === "resume") {
				const agent = agents?.find((a) => a.id === id);
				const { error } = await client.POST(
					agent?.isTerminated
						? "/api/v1/sessions/{sessionId}/restore"
						: "/api/v1/sessions/{sessionId}/resume-agent",
					{ params: { path: { sessionId: id } } },
				);
				if (error) throw apiErrorException(error);
			} else {
				const { error } = await client.PATCH(
					"/api/v1/sessions/{sessionId}/task-agent",
					{
						params: { path: { sessionId: id } },
						body: { action, ...(name === undefined ? {} : { name }) },
					},
				);
				if (error) throw apiErrorException(error);
			}
			return undefined;
		},
		onSuccess: (newId, { action }) => {
			if (action === "fork" && newId) setSelected(newId);
			if (action === "rename") setRename(undefined);
			if (action === "archive" && !showArchived) clear();
		},
		onSettled: (_data, _error, { id }) => {
			void query.refetch();
			void queryClient.invalidateQueries({
				queryKey: conversationQueryKey(id, hostId),
			});
			void queryClient.invalidateQueries({
				queryKey: ["session-fork-options"],
			});
		},
	});
	const archived = agents?.filter((agent) => agent.taskAgentArchived) ?? [];
	const available = enabled && agents !== undefined;
	const selectCreated = useCallback(
		(id: string) => {
			setSelected(id);
			void query.refetch();
		},
		[query.refetch, setSelected],
	);
	const tabs = (
		agents?.filter((agent) => !agent.taskAgentArchived || showArchived) ?? []
	).map((agent) => {
		const active = selected === agent.id;
		const frozen = frozenAgent(agent, session);
		const pending = mutation.isPending || (active && interfaceUi.switchPending);
		const stopped = agent.isTerminated || agent.activity?.state === "exited";
		const busy =
			agent.activity?.state === "active" ||
			(active &&
				(interfaceUi.switchPending || (work?.id === agent.id && work.busy)));
		const action = (action: AgentAction, name?: string) =>
			mutation.mutate({ id: agent.id, action, name });
		const entries: MenuEntry[] = [
			{
				kind: "item",
				id: "rename",
				label: "Rename",
				icon: <Pencil aria-hidden="true" />,
				disabled: pending,
				onSelect: () =>
					window.setTimeout(
						() => setRename({ id: agent.id, name: agent.displayName ?? "" }),
						0,
					),
			},
			{
				kind: "item",
				id: "fork",
				label: "Fork agent",
				icon: <GitFork aria-hidden="true" />,
				disabled: pending || frozen || !active || !forkOptions.data?.allowed,
				title: forkOptions.data?.refusal?.message ?? forkOptions.error?.message,
				onSelect: () => action("fork"),
			},
		];
		if (active && interfaceUi.switchAction)
			entries.push({
				kind: "item",
				id: "switch-interface",
				label:
					interfaceUi.target === "chat"
						? "Switch to Chat UI"
						: "Switch to Terminal UI",
				icon: (
					<RoundedInterfaceIcon
						target={interfaceUi.target}
						className="size-icon-lg"
					/>
				),
				disabled: pending || frozen || interfaceUi.switchAction.disabled,
				title: interfaceUi.switchAction.reason,
				onSelect: interfaceUi.switchAction.run,
			});
 if (hostId) for (const view of ["context", "timeline"] as const) entries.push({kind:"item",id:view,label:`Session ${view}`,icon:view === "context" ? <Brain aria-hidden="true" /> : <Clock3 aria-hidden="true" />,onSelect:()=>useSessionInsightsStore.getState().open({hostId,sessionId:agent.id,title:agent.displayName||agent.id,view})});
		if (stopped && !frozen && !agent.taskCostLimitReached && !session?.taskCostLimitReached)
			entries.push({
				kind: "item",
				id: "resume",
				label: "Resume agent",
				icon: <Play aria-hidden="true" />,
				disabled: pending,
				onSelect: () => action("resume"),
			});
		if (!frozen && hostId) entries.push({ kind: "item", id: "stop", label: "Stop agent", icon: <Square aria-hidden="true" />, disabled: pending,
			onSelect: () => useAgentStopStore.getState().request({ scope: "agent", hostId, sessionId: agent.id, label: agent.displayName || agent.id }) });
		if (agent.taskAgentStopPending)
			entries.push({
				kind: "item",
				id: "retry-stop",
				label: "Retry stop",
				disabled: pending,
				onSelect: () => action(agent.taskAgentArchived ? "archive" : "lock"),
			});
		entries.push(
			{ kind: "separator", id: "lifecycle" },
			{
				kind: "item",
				id: "lock",
				label: agent.taskAgentLocked ? "Unlock" : "Lock",
				icon: <Lock aria-hidden="true" />,
				disabled: pending,
				onSelect: () => action(agent.taskAgentLocked ? "unlock" : "lock"),
			},
			{
				kind: "item",
				id: "archive",
				label: agent.taskAgentArchived ? "Restore" : "Archive",
				icon: <Archive aria-hidden="true" />,
				disabled: pending,
				onSelect: () => action(agent.taskAgentArchived ? "restore" : "archive"),
			},
		);
		const spec: TabMenuSpec = {
			kind: "custom",
			tabKey: tabKey(agent.id),
			entries,
		};
		const label = `${agent.displayName || agent.id}${agent.taskAgentArchived ? " (archived)" : agent.taskAgentLocked ? " (locked)" : ""}`;
		return {
			key: tabKey(agent.id),
			onSelect: () => setSelected(agent.id),
			menu: spec,
			content: (
				<span
					className="contents"
					onPointerDownCapture={() => setSelected(agent.id)}
					onFocusCapture={() => setSelected(agent.id)}
					onContextMenuCapture={() => setSelected(agent.id)}
				>
					<SessionPaneTab
						label={label}
						isActive={active}
						onSelect={() => setSelected(agent.id)}
						tabKey={tabKey(agent.id)}
						title={label}
						icon={
							busy ? (
								<Loader2
									aria-label="Agent working"
									className="size-3.5 animate-spin motion-reduce:animate-none"
								/>
							) : (
								<AgentAvatar
									decorative
									provider={agent.harness ?? ""}
									className="size-icon-sm!"
								/>
							)
						}
						tabAction={
							<TabDropdownMenu
								spec={spec}
								label={`Actions for ${agent.displayName || agent.id}`}
							/>
						}
						tabActionPinned
					/>
				</span>
			),
		};
	});
	if (selected === "new")
		tabs.push({
			key: tabKey("new"),
			onSelect: () => setSelected("new"),
			menu: { kind: "custom", entries: [] },
			content: (
				<SessionPaneTab
					label="New agent"
					isActive
					onSelect={() => setSelected("new")}
					tabKey={tabKey("new")}
				/>
			),
		});
	const action = available ? (
		<div className="flex shrink-0 items-center gap-1">
			{archived.length ? (
				<button
					className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-surface-hover"
					aria-pressed={showArchived}
					onClick={() => {
						if (showArchived && selectedAgent?.taskAgentArchived) clear();
						setShowArchived(!showArchived);
					}}
				>
					Archived ({archived.length})
				</button>
			) : null}
			<button
				className="rounded px-2 py-1 text-xs hover:bg-surface-hover disabled:opacity-40"
				disabled={session?.isTerminated}
				onClick={() => setSelected("new")}
				aria-label="Add task agent"
			>
				+ Agent
			</button>
		</div>
	) : null;
	const surface =
		selected && session && available ? (
			<div
				className="absolute inset-0 z-20 flex min-h-0 flex-col bg-background"
				data-testid="task-agent-surface"
			>
				{selected === "new" ? (
					<NewChatPage
						key={`${hostId}:${session.id}`}
						projectId={session.workspaceId}
						hostId={hostId}
						taskAgent={{
							parentId: session.id,
							onCreated: selectCreated,
							onCancel: clear,
						}}
					/>
				) : selectedAgent && activeSession ? (
					<>
						{readonly ? (
							<p
								role="status"
								className="shrink-0 border-b border-border px-4 py-2 text-xs text-muted-foreground"
							>
								{selectedAgent.taskAgentStopPending
									? "Shutdown has not been confirmed. Retry the stop before resuming."
									: session.isTerminated
										? "Restore the task before resuming its agents."
										: `${selectedAgent.taskAgentLocked ? "Locked" : "Archived"} · History only. Use the tab menu to ${selectedAgent.taskAgentLocked ? "unlock" : "restore"}. The agent stays stopped until explicitly resumed.`}
							</p>
						) : null}
						{mutation.error ? (
							<p
								role="alert"
								className="shrink-0 border-b border-destructive p-3 text-sm text-destructive"
							>
								{apiErrorMessage(mutation.error)}
							</p>
						) : null}
						{interfaceUi.notice}
						{interfaceUi.switchErrorNotice}
						<TaskAgentSurface
							agent={selectedAgent}
							session={activeSession}
							readonly={readonly}
							hostId={hostId}
							interfaceUi={interfaceUi}
							onWorkChange={onWorkChange}
							fileSessionId={session.id}
						/>
					</>
				) : selectionFetching ? (
					<p className="p-6 text-sm">Loading agent…</p>
				) : (
					<div className="p-6 text-sm">
						<p>This task agent could not be found.</p>
						<button onClick={clear} className="mt-3 underline">
							Back to task
						</button>
					</div>
				)}
			</div>
		) : null;
	return {
		tabs,
		activeSession,
		sessions,
		select,
		hasAgent,
		artifactsUnsettled: !query.isFetchedAfterMount,
		refetch: query.refetch,
		creating: selected === "new" && available,
		activeKey: selected ? tabKey(selected) : undefined,
		action,
		surface: (
			<>
				{surface}
				{interfaceUi.dialogs}
				<ConfirmDialog
					open={Boolean(rename)}
					title="Rename agent"
					description="Choose a name for this task's agent tab."
					confirmLabel="Rename"
					busy={mutation.isPending}
					confirmDisabled={!rename?.name.trim()}
					initialFocusRef={renameInput}
					error={
						mutation.variables?.action === "rename"
							? mutation.error?.message
							: undefined
					}
					onOpenChange={(open) => {
						if (!open) setRename(undefined);
					}}
					onConfirm={() => {
						if (rename)
							mutation.mutate({
								id: rename.id,
								action: "rename",
								name: rename.name,
							});
					}}
				>
					<input
						ref={renameInput}
						aria-label="Agent name"
						maxLength={100}
						value={rename?.name ?? ""}
						onChange={(event) =>
							setRename((old) =>
								old ? { ...old, name: event.target.value } : old,
							)
						}
						className="w-full rounded-lg border border-border bg-background px-3 py-2"
					/>
				</ConfirmDialog>
			</>
		),
		clear,
		selected: Boolean(selected) && available,
		error: enabled && query.error ? apiErrorMessage(query.error) : undefined,
	};
}

function TaskAgentSurface({
	agent,
	session,
	readonly,
	hostId,
	interfaceUi,
	onWorkChange,
	fileSessionId,
}: {
	agent: Agent;
	session: WorkspaceSession;
	readonly: boolean;
	hostId?: string;
	interfaceUi: ReturnType<typeof useSessionInterfaceSwitch>;
	onWorkChange: (work: ConversationWorkState) => void;
	fileSessionId: string;
}) {
	// The parent hosts the file tab; standalone recorded edits remain attributed
	// to the child that made them, rather than searching the parent's transcript.
	const onOpenFile = useCallback((path: string, line?: number) => {
		useUiStore.getState().requestWorkspaceFileOpen(fileSessionId, path, hostId, undefined, line,
			session.workspaceId === STANDALONE_WORKSPACE_ID ? agent.id : undefined);
	}, [fileSessionId, hostId, session.workspaceId, agent.id]);
	const onOpenFiles = useCallback((path?: string) => {
		const state = useUiStore.getState();
		const key = sessionUiKey(fileSessionId, hostId);
		state.setInspectorView(key, "files");
		state.setInspectorOpen(true);
		if (typeof path === "string" && path) onOpenFile(path);
	}, [fileSessionId, hostId, onOpenFile]);
	const onOpenArtifact = useCallback((target: { path: string }) => {
		useUiStore.getState().requestWorkspaceFileOpen(agent.id, target.path, hostId, "artifact");
	}, [agent.id, hostId]);
	const client = clientForSessionHost(hostId);
	const theme = useResolvedTheme();
	const [fontSize, setFontSize] = useState(initialTerminalFontSize);
	const pane = useRef<HTMLDivElement>(null);
	const [isFullscreen, setFullscreen] = useState(false);
	useEffect(() => {
		const update = () =>
			setFullscreen(document.fullscreenElement === pane.current);
		document.addEventListener("fullscreenchange", update);
		return () => document.removeEventListener("fullscreenchange", update);
	}, []);
	const toggleFullscreen = useCallback(async () => {
		if (!pane.current) return;
		if (document.fullscreenElement === pane.current)
			await document.exitFullscreen();
		else await pane.current.requestFullscreen();
	}, []);
	const changeFontSize = useCallback(
		(delta: number) =>
			setFontSize((current) => {
				const next = clampTerminalFontSize(current + delta);
				window.localStorage.setItem(terminalFontSizeStorageKey, String(next));
				return next;
			}),
		[],
	);
	const mode = interfaceUi.renderedMode ?? agent.mode;
	const stopped = agent.isTerminated || agent.activity?.state === "exited";
	const remoteBase = hostId ? baseUrlForHost(hostId) : undefined;
	const createMux = useMemo(
		() =>
			remoteBase
				? () => createTerminalMux(muxUrlFromApiBase(remoteBase))
				: undefined,
		[remoteBase],
	);
	const history = useQuery({
		queryKey: [
			"task-agent-terminal-history",
			hostId,
			agent.id,
			agent.updatedAt,
		],
		enabled: agent.mode === "tui" && (readonly || stopped),
		queryFn: async () => {
			const { data, error } = await client.GET(
				"/api/v1/sessions/{sessionId}/task-agent/terminal-history",
				{ params: { path: { sessionId: agent.id } } },
			);
			if (error) throw error;
			return data?.output ?? "";
		},
	});
	return (
		<div ref={pane} className="relative min-h-0 flex-1 bg-background">
			{mode === "chat" ? (
				readonly ? (
					<TaskAgentHistory id={agent.id} hostId={hostId} onOpenFile={onOpenFile} onOpenFiles={onOpenFiles} onOpenArtifact={onOpenArtifact} />
				) : (
					<SessionChatSurface
						fileSessionId={fileSessionId}
						hideHeader
						session={session}
						hostId={hostId}
						assetBaseUrl={remoteBase}
						daemonReady
						theme={theme}
						controllerTransitioning={interfaceUi.controllerTransitioning}
						newWorkDisabled={interfaceUi.newWorkDisabled}
						onConversationWorkChange={onWorkChange}
						onOpenFile={onOpenFile}
						onOpenFiles={onOpenFiles}
						onOpenArtifact={onOpenArtifact}
					/>
				)
			) : readonly || (stopped && !interfaceUi.switchPending) ? (
				<pre
					className="h-full overflow-auto whitespace-pre-wrap p-4 font-mono text-xs"
					aria-label="Retained terminal output"
				>
					{history.error
						? apiErrorMessage(history.error)
						: history.data || "No terminal output was retained."}
				</pre>
			) : !session.terminalHandleId ? (
				<p role="status" className="p-6 text-sm">
					Switching to Terminal UI…
				</p>
			) : (
				<TerminalPane
					session={session}
					theme={theme}
					fontSize={fontSize}
					daemonReady
					createMux={createMux}
					inputDisabled={interfaceUi.agentInputDisabled}
					isFullscreen={isFullscreen}
					onToggleFullscreen={toggleFullscreen}
					onChangeFontSize={changeFontSize}
				/>
			)}
		</div>
	);
}
function TaskAgentHistory({ id, hostId, onOpenFile, onOpenFiles, onOpenArtifact }: { id: string; hostId?: string; onOpenFile: (path: string, line?: number) => void; onOpenFiles: (path?: string) => void; onOpenArtifact: (target: { path: string }) => void }) {
	const onSessionLinkOpen = useSessionLinkNavigation(hostId);
	const { snapshot, error, hasOlder, isLoadingOlder, loadOlder } =
		useConversation(id, hostId);
	if (!snapshot)
		return <p className="p-6 text-sm">{error ?? "Loading history…"}</p>;
	return (
		<ChatWorkspace
			snapshot={snapshot}
			hideHeader
			hideControllerBanner
			hideComposer
			newWorkDisabled
			uiSessionId={`${hostId}:${id}`}
			remoteHostId={hostId}
			onSessionLinkOpen={onSessionLinkOpen}
			hasOlder={hasOlder}
			loadingOlder={isLoadingOlder}
			onLoadOlder={loadOlder}
			onOpenFile={onOpenFile}
			onOpenFiles={onOpenFiles}
			onOpenArtifact={onOpenArtifact}
		/>
	);
}
