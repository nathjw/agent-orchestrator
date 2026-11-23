import { Lock } from "../../renderer/components/app-icons";
import { SessionPaneTab } from "../../renderer/components/CenterPane";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { apiErrorMessage } from "../../renderer/lib/api-client";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import {
	conversationQueryKey,
	useConversation,
} from "../../renderer/hooks/useConversation";
import { SessionChatSurface } from "../../renderer/components/chat/SessionChatSurface";
import { ChatWorkspace } from "../../renderer/components/chat/ChatWorkspace";
import { TerminalPane } from "../../renderer/components/TerminalPane";
import {
	createTerminalMux,
	muxUrlFromApiBase,
} from "../../renderer/lib/terminal-mux";
import { agentLabel } from "../../renderer/lib/agent-options";
import { initialTerminalFontSize } from "../../renderer/lib/terminal-font-size";
import { LOCAL_HOST } from "../../renderer/lib/hosts";
import { baseUrlForHost } from "../../renderer/lib/host-clients";
import { useTaskLaunch } from "../../renderer/components/TaskComposer";
import { TurnSettingsBar } from "../../renderer/components/chat/TurnSettingsBar";
import { useResolvedTheme } from "../../renderer/stores/ui-store";
import type { WorkspaceSession } from "../../renderer/types/workspace";
import { useChatWidth } from "./chat-width";
import { SessionInterfacePicker } from "./SessionInterfacePicker";

type Agent = components["schemas"]["ControllersSessionView"];
const keyFor = (hostId: string | undefined, taskId: string) => [
	"task-agents",
	hostId ?? "local",
	taskId,
];
const tabKey = (id: string) => `task-agent:${id}`;

export function useTaskAgents(
	session: WorkspaceSession | undefined,
	hostId?: string,
	initialAgentId?: string,
) {
	const enabled =
		import.meta.env.VITE_AO_THIN_CLIENT === "1" &&
		Boolean(
			hostId &&
				hostId !== LOCAL_HOST &&
				session &&
				!session.cloud &&
				!session.taskParentId &&
				session.kind === "worker",
		);
	const [selected, setSelected] = useState<string>();
	const [showArchived, setShowArchived] = useState(false);
	const clear = useCallback(() => setSelected(undefined), []);
	useEffect(() => {
		setSelected(initialAgentId);
		setShowArchived(Boolean(initialAgentId));
	}, [session?.id, hostId, initialAgentId]);
	const query = useQuery({
		queryKey: keyFor(hostId, session?.id ?? ""),
		enabled,
		retry: false,
		refetchInterval: 2000,
		queryFn: async () => {
			const { data, error, response } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/task-agents",
				{ params: { path: { sessionId: session!.id } } },
			);
			// An older remote daemon keeps its original main/reviewer UI.
			if (response?.status === 404 || response?.status === 501) return null;
			if (error) throw error;
			return data?.agents ?? null;
		},
	});
	const agents = query.data ?? undefined;
	const archived = agents?.filter((agent) => agent.taskAgentArchived) ?? [];

	const agentTabs = useMemo(
		() =>
			(
				agents?.filter((agent) => !agent.taskAgentArchived || showArchived) ??
				[]
			).map((agent) => ({
				key: tabKey(agent.id),
				content: (
					<SessionPaneTab
						label={`${agent.displayName || agent.id}${agent.taskAgentArchived ? " (archived)" : ""}`}
						isActive={selected === agent.id}
						onSelect={() => setSelected(agent.id)}
						tabKey={tabKey(agent.id)}
						icon={
							agent.taskAgentLocked ? (
								<Lock aria-label="Locked" className="size-3" />
							) : undefined
						}
					/>
				),
				onSelect: () => setSelected(agent.id),
			})),
		[agents, showArchived, selected],
	);
	const tabs =
		selected === "new"
			? [
					...agentTabs,
					{
						key: tabKey("new"),
						content: (
							<SessionPaneTab
								label="New agent"
								isActive
								onSelect={() => setSelected("new")}
								tabKey={tabKey("new")}
							/>
						),
						onSelect: () => setSelected("new"),
					},
				]
			: agentTabs;
	const available = enabled && agents !== undefined;
	const selectedAgent = agents?.find((agent) => agent.id === selected);
	const activeKey = selected ? tabKey(selected) : undefined;
	const action = available ? (
		<div className="flex shrink-0 items-center gap-1">
			{archived.length ? (
				<button
					className="rounded px-2 py-1 text-xs text-muted-foreground hover:bg-surface-hover"
					onClick={() => setShowArchived((value) => !value)}
					aria-pressed={showArchived}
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
					<TaskAgentStart
						key={`${hostId}:${session.id}`}
						parent={session}
						hostId={hostId}
						onCancel={clear}
						onCreated={(id) => {
							setSelected(id);
							void query.refetch();
						}}
					/>
				) : selectedAgent ? (
					<TaskAgentSurface
						key={selectedAgent.id}
						agent={selectedAgent}
						parent={session}
						hostId={hostId}
						onChanged={(action) => {
							if (action === "archive" && !showArchived) clear();
							void query.refetch();
						}}
					/>
				) : query.isFetching ? (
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
		activeKey,
		action,
		surface,
		clear,
		selected: Boolean(selected) && available,
		error: enabled && query.error ? apiErrorMessage(query.error) : undefined,
	};
}

function TaskAgentStart({
	parent,
	hostId,
	onCancel,
	onCreated,
}: {
	parent: WorkspaceSession;
	hostId?: string;
	onCancel: () => void;
	onCreated: (id: string) => void;
}) {
	const width = useChatWidth();
	const [name, setName] = useState("");
	const [prompt, setPrompt] = useState("");
	const [error, setError] = useState<string>();
	const task = useTaskLaunch({
		projectId: parent.workspaceId,
		hostId,
		taskParentId: parent.id,
		taskAgentName: name,
	});
	return (
		<form
			className="mx-auto flex w-full min-h-0 flex-1 flex-col justify-center gap-4 overflow-auto p-6"
			style={{ maxWidth: width.maxWidth }}
			onSubmit={(event) => {
				event.preventDefault();
				if (!name.trim()) return;
				setError(undefined);
				void task
					.launch(prompt, { interfaceMode: task.effectiveInterface })
					.then(onCreated)
					.catch((err) => setError(apiErrorMessage(err)));
			}}
		>
			<div>
				<h2 className="text-lg font-semibold">Add an agent to this task</h2>
				<p className="mt-1 text-sm text-muted-foreground">
					A fresh conversation in the same checkout. Give it its own
					instructions.
				</p>
			</div>
			<label className="flex flex-col gap-2 text-sm">
				Tab name
				<input
					autoFocus
					required
					maxLength={100}
					value={name}
					onChange={(event) => setName(event.target.value)}
					placeholder="Second review, implementation round 2…"
					className="rounded border border-border bg-background px-3 py-2"
				/>
			</label>
			<label className="flex min-h-0 flex-col gap-2 text-sm">
				Instructions
				<textarea
					value={prompt}
					onChange={(event) => setPrompt(event.target.value)}
					rows={6}
					placeholder="What would you like this agent to do?"
					className="resize-y rounded border border-border bg-background px-3 py-2"
				/>
			</label>
			<TurnSettingsBar
				harness={task.agent.value}
				models={task.chatModels}
				settings={task.turnSettings}
				onChange={task.chooseTurnSettings}
				approvalModes={task.approvalModes}
				agentSwitch={{
					hostId,
					projectId: task.catalogProjectId,
					agents: task.agentChoices,
					disabled: task.agent.disabled,
					onPendingChange: (next) => {
						if (next)
							task.switchAgent(next.harness, {
								model: next.model,
								effort: next.effort ?? next.shownEffort,
							});
					},
				}}
				autoSelectEffortOnOpen
			/>
			{task.interfaceControl ? (
				<SessionInterfacePicker {...task.interfaceControl} />
			) : null}
			{task.modelWarning ? (
				<div className="text-xs text-muted-foreground">{task.modelWarning}</div>
			) : null}
			{error || task.error || task.remoteLoadError ? (
				<p
					role="alert"
					className="rounded border border-destructive p-3 text-sm text-destructive"
				>
					{error ?? task.error ?? task.remoteLoadError}
				</p>
			) : null}
			<div className="flex justify-end gap-3">
				<button
					type="button"
					onClick={onCancel}
					disabled={task.isSubmitting}
					className="rounded px-3 py-2 text-sm"
				>
					Cancel
				</button>
				<button
					disabled={!name.trim() || !task.canSubmit || task.isSubmitting}
					className="rounded bg-primary px-3 py-2 text-sm text-primary-foreground disabled:opacity-40"
				>
					{task.isSubmitting ? "Starting…" : "Start agent"}
				</button>
			</div>
		</form>
	);
}

function TaskAgentSurface({
	agent,
	parent,
	hostId,
	onChanged,
}: {
	agent: Agent;
	parent: WorkspaceSession;
	hostId?: string;
	onChanged: (action?: string) => void;
}) {
	const client = clientForSessionHost(hostId);
	const queryClient = useQueryClient();
	const theme = useResolvedTheme();
	const [fontSize] = useState(initialTerminalFontSize);
	const [name, setName] = useState(agent.displayName ?? "");
	useEffect(() => setName(agent.displayName ?? ""), [agent.displayName]);
	const session = useMemo(
		() => ({
			...toWorkspaceSession(agent, {
				id: parent.workspaceId,
				name: parent.workspaceName,
			}),
			hostId,
		}),
		[agent, parent.workspaceId, parent.workspaceName, hostId],
	);
	const readonly = Boolean(
		agent.taskAgentLocked ||
			agent.taskAgentArchived ||
			agent.taskAgentStopPending ||
			parent.isTerminated,
	);
	const stopped = agent.isTerminated || agent.activity?.state === "exited";
	const mutation = useMutation({
		mutationFn: async (action: string) => {
			if (action === "resume") {
				const { error } = await client.POST(
					agent.isTerminated
						? "/api/v1/sessions/{sessionId}/restore"
						: "/api/v1/sessions/{sessionId}/resume-agent",
					{ params: { path: { sessionId: agent.id } } },
				);
				if (error) throw error;
			} else {
				const { error } = await client.PATCH(
					"/api/v1/sessions/{sessionId}/task-agent",
					{
						params: { path: { sessionId: agent.id } },
						body: {
							action: action as
								| "lock"
								| "unlock"
								| "archive"
								| "restore"
								| "rename",
							...(action === "rename" ? { name } : {}),
						},
					},
				);
				if (error) throw error;
			}
		},
		onSettled: (_data, error, action) => {
			onChanged(error ? undefined : action);
			void queryClient.invalidateQueries({
				queryKey: conversationQueryKey(agent.id, hostId),
			});
		},
	});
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
		<>
			<div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-2 text-xs">
				<input
					aria-label="Agent tab name"
					maxLength={100}
					value={name}
					onChange={(event) => setName(event.target.value)}
					className="min-w-24 max-w-64 rounded border border-border bg-background px-2 py-1"
				/>
				<button
					disabled={
						mutation.isPending || !name.trim() || name === agent.displayName
					}
					onClick={() => mutation.mutate("rename")}
				>
					Rename
				</button>
				<span className="mr-auto text-muted-foreground">
					{agent.taskAgentStopPending
						? "Stop pending · input blocked"
						: agent.taskAgentLocked
							? "Locked · history only"
							: agent.taskAgentArchived
								? "Archived · history only"
								: stopped
									? "Stopped"
									: (agent.activity?.state ?? "Starting")}{" "}
					· {agentLabel(agent.harness ?? "")}
				</span>
				{agent.taskAgentStopPending ? (
					<button
						disabled={mutation.isPending}
						onClick={() =>
							mutation.mutate(agent.taskAgentArchived ? "archive" : "lock")
						}
					>
						Retry stop
					</button>
				) : null}
				{stopped && !readonly ? (
					<button
						disabled={mutation.isPending}
						onClick={() => mutation.mutate("resume")}
					>
						Resume agent
					</button>
				) : null}
				<button
					disabled={mutation.isPending}
					onClick={() =>
						mutation.mutate(agent.taskAgentLocked ? "unlock" : "lock")
					}
				>
					{agent.taskAgentLocked ? "Unlock" : "Lock"}
				</button>
				<button
					disabled={mutation.isPending}
					onClick={() =>
						mutation.mutate(agent.taskAgentArchived ? "restore" : "archive")
					}
				>
					{agent.taskAgentArchived ? "Restore" : "Archive"}
				</button>
			</div>
			{readonly ? (
				<p className="shrink-0 border-b border-border px-4 py-2 text-xs text-muted-foreground">
					{agent.taskAgentStopPending
						? "Shutdown has not been confirmed. Retry the stop before resuming."
						: parent.isTerminated
							? "Restore the task before resuming its agents."
							: `${agent.taskAgentLocked ? "Unlock" : "Restore"} to make changes. The agent stays stopped until you explicitly resume it.`}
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
			<div className="relative min-h-0 flex-1">
				{agent.mode === "chat" ? (
					readonly ? (
						<TaskAgentHistory id={agent.id} hostId={hostId} />
					) : (
						<SessionChatSurface
							hideHeader
							session={session}
							hostId={hostId}
							assetBaseUrl={remoteBase}
							daemonReady
							theme={theme}
						/>
					)
				) : readonly || stopped ? (
					<pre
						className="h-full overflow-auto whitespace-pre-wrap p-4 font-mono text-xs"
						aria-label="Retained terminal output"
					>
						{history.error
							? apiErrorMessage(history.error)
							: history.data || "No terminal output was retained."}
					</pre>
				) : (
					<TerminalPane
						session={session}
						theme={theme}
						fontSize={fontSize}
						daemonReady
						createMux={createMux}
					/>
				)}
			</div>
		</>
	);
}
function TaskAgentHistory({ id, hostId }: { id: string; hostId?: string }) {
	const { snapshot, error, hasOlder, isLoadingOlder, loadOlder } =
		useConversation(id, hostId);
	if (!snapshot)
		return <p className="p-6 text-sm">{error ?? "Loading history…"}</p>;
	return (
		<ChatWorkspace
			snapshot={snapshot}
			hideHeader
			hideControllerBanner
			newWorkDisabled
			uiSessionId={`${hostId}:${id}`}
			remoteHostId={hostId}
			hasOlder={hasOlder}
			loadingOlder={isLoadingOlder}
			onLoadOlder={loadOlder}
		/>
	);
}
