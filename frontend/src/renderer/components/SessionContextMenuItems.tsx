import { useNavigate } from "@tanstack/react-router";
import { canGroup, groupRef, useTaskGroups, type RelatedTask } from "./TaskGroups";
import { useOrchestratorContextEntries } from "../../thin-client/renderer/OrchestratorContext";
import { useCallback, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Archive, Brain, Clock3, Code2, Copy, ExternalLink, GitBranch, GitFork, Pencil, Plus, Pin, PinOff, Play, Square } from "@/components/app-icons";
import type { OpenTarget } from "../../shared/editor-handoff";
import { resumeAgentOnOpen, useCanResumeAgent } from "../hooks/useCanResumeAgent";
import { conversationQueryKey } from "../hooks/useConversation";
import { editorHandoffErrorMessage, useEditorHandoffState, useOpenSessionTarget } from "../hooks/useEditorHandoff";
import { useSwitchToImplementation } from "../hooks/useSwitchToImplementation";
import { usePinSession, useUnpinSession } from "../hooks/usePinSession";
import { workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { aoBridge } from "../lib/bridge";
import { sessionBranchPresentation } from "../lib/session-branch";
import { useUiStore } from "../stores/ui-store";
import { useSessionInsightsStore } from "../stores/session-insights-store";
import { useAgentStopStore } from "../stores/agent-stop-store";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { isOrchestratorSession, primaryPR, type WorkspaceSession } from "../types/workspace";
import { MenuEntries, type MenuEntry } from "./menu-model";
import { OpenTargetIcon } from "./OpenTargetIcon";
import { useForkSessionFromMenu, useSessionForkOptions } from "./SessionForkControls";

/** Copy from a menu, which has no inline place to confirm the copy. */
export function useCopyToClipboard() {
	const { t } = useTranslation();
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	return useCallback(
		(text: string) => {
			void aoBridge.clipboard.writeText(text).then(
				() => showGlobalToast(t("shell.copied")),
				() => showGlobalToast(t("shell.copyFailed"), undefined, "error"),
			);
		},
		[showGlobalToast, t],
	);
}

export type SessionMenuOptions = {
	/** Absent where the session cannot be archived from here. */
	onArchive?: () => void;
	/** Absent where the title is not editable here; the row shows disabled. */
	onRename?: () => void;
	/** Key hint for the rename row, where a focused trigger takes one. */
	renameShortcut?: string;
};

/**
 * A session's actions as menu entries: open in and copy path, rename and pin,
 * resume, PR and branch links, then archive. Call it from menu content, which
 * Radix mounts only while open, so the lookups run on demand rather than once
 * per sidebar row. An absent session yields no entries.
 */
export function useSessionMenuEntries(session: WorkspaceSession | undefined, { onArchive, onRename, renameShortcut }: SessionMenuOptions = {}): MenuEntry[] {
	const { t } = useTranslation();
	const queryClient = useQueryClient();
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	const copyToClipboard = useCopyToClipboard();
	const { mutate: pinSession } = usePinSession();
	const { mutate: unpinSession } = useUnpinSession();
	// A local worker whose agent exited and that is not switching interfaces;
	// orchestrators and remote sessions resume elsewhere, so they skip the check.
	const canResume = useCanResumeAgent(!session || session.hostId || isOrchestratorSession(session) ? undefined : session);
	// Remote sessions have no local workspace for Electron to hand off.
	const hasLocalWorkspace = Boolean(session && !session.hostId);
	const workspaceEntries = useSessionWorkspaceEntries(hasLocalWorkspace ? session : undefined);
	const forkSession = useForkSessionFromMenu();
	// The daemon determines whether this session can be forked.
	const forkable = Boolean(session);
	const forkOptions = useSessionForkOptions(session, forkable);
	const orchestratorEntries = useOrchestratorContextEntries(session);
 const navigate = useNavigate();
 const groups = useTaskGroups(session?.hostId ?? "", session?.workspaceId ?? "", canGroup(session));
	const switchWorkflow = useSwitchToImplementation(session);
	if (!session) return [];

	const branch = sessionBranchPresentation(session).branch;
	const showBranch = Boolean(branch) && !isOrchestratorSession(session) && branch !== `session/${session.id}`;
	const pr = primaryPR(session);
	const resume = () => {
		void resumeAgentOnOpen(session.id)
			.catch((error: unknown) => {
				showGlobalToast(t("inspector.resumeAgent"), error instanceof Error ? error.message : undefined, "error");
			})
			.finally(() => {
				void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(session.hostId) });
				void queryClient.invalidateQueries({ queryKey: conversationQueryKey(session.id) });
			});
	};
	const openPullRequest = (url: string, title: string) => {
		aoBridge.app.openExternal(url).catch((error: unknown) => {
			showGlobalToast(title, error instanceof Error ? error.message : undefined, "error");
		});
	};

	const entries: MenuEntry[] = [...orchestratorEntries, ...workspaceEntries, { kind: "separator", id: "session-workspace-sep" }];
	{
		entries.push({
			kind: "item",
			id: "session-copy-name-id",
			icon: <Copy aria-hidden="true" />,
			label: "Copy session name and ID",
			onSelect: () => copyToClipboard(`${session.title}\n${session.id}`),
		});
	}
	entries.push(
		{
			kind: "item",
			id: "session-rename",
			ariaLabel: t("shell.renameSession", { title: session.title }),
			disabled: !onRename,
			icon: <Pencil aria-hidden="true" />,
			label: t("shell.rename"),
			onSelect: onRename,
			shortcut: renameShortcut,
		},
		{
			kind: "item",
			id: "session-pin",
			icon: session.isPinned ? <PinOff aria-hidden="true" /> : <Pin aria-hidden="true" />,
			label: session.isPinned ? t("shell.unpinSession") : t("shell.pinSession"),
			onSelect: () => (session.isPinned ? unpinSession(session) : pinSession(session)),
		},
	);
 if (session.hostId) {
  for (const view of ["context", "timeline"] as const) entries.push({kind:"item", id:`session-${view}`,label:`Session ${view}`,icon:view === "context" ? <Brain aria-hidden="true" /> : <Clock3 aria-hidden="true" />,onSelect:()=>useSessionInsightsStore.getState().open({hostId:session.hostId!,sessionId:session.id,title:session.title,view})});
 }
	if (canResume) {
		entries.push({ kind: "item", id: "session-resume", icon: <Play aria-hidden="true" />, label: t("command.resumeAgent"), onSelect: resume });
	}
	if (session.hostId && !session.isTerminated) {
		if (session.activity?.state === "exited" && session.taskLifecycle !== "on_hold" && !session.taskCostLimitReached) entries.push({
			kind: "item", id: "session-resume-remote", icon: <Play aria-hidden="true" />, label: "Resume agent",
			onSelect: () => { void clientForSessionHost(session.hostId).POST("/api/v1/sessions/{sessionId}/resume-agent", { params: { path: { sessionId: session.id } } }).then(({ error }) => { if (error) throw apiErrorException(error); }).catch((error: unknown) => showGlobalToast("Could not resume agent", error instanceof Error ? error.message : undefined, "error")).finally(() => { void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(session.hostId) }); void queryClient.invalidateQueries({ queryKey: conversationQueryKey(session.id, session.hostId) }); }); },
		});
		entries.push({ kind: "item", id: "session-stop-agent", icon: <Square aria-hidden="true" />, label: "Stop agent",
			onSelect: () => useAgentStopStore.getState().request({ scope: "agent", hostId: session.hostId!, sessionId: session.id, label: session.title }) });
		if (session.kind === "worker" && session.workspaceId !== "__standalone__" && !session.taskParentId) entries.push({ kind: "item", id: "session-stop-task", icon: <Square aria-hidden="true" />, label: "Stop all task agents",
			onSelect: () => useAgentStopStore.getState().request({ scope: "task", hostId: session.hostId!, sessionId: session.id, label: session.title }) });
	}

	if (session.hostId && session.kind === "worker" && !session.taskParentId) {
		if (switchWorkflow) entries.push({
			kind: "item", id: "session-implement", icon: <Code2 aria-hidden="true" />, ...switchWorkflow,
		});
		const command = async (recover: boolean) => {
			const client = clientForSessionHost(session.hostId);
			const params = { path: { sessionId: session.id } };
			const { data, error } = await client.GET("/api/v1/sessions/{sessionId}/workflow", { params });
			if (error || !data) throw apiErrorException(error);
			if (recover && !data.task.operation) return;
			const result = recover && data.task.operation
				? await client.POST("/api/v1/sessions/{sessionId}/workflow/recover", { params, body: { operationId: data.task.operation.id } })
				: await client.POST("/api/v1/sessions/{sessionId}/workflow", { params, body: { requestId: crypto.randomUUID(), command: "complete", reason: "accepted", expectedRevision: data.task.revision } });
			if (result.error) throw apiErrorException(result.error);
		};
		if (!session.taskOperationId && (session.taskLifecycle === "open" || session.taskLifecycle === "on_hold")) {
			const held = session.taskLifecycle === "on_hold";
			entries.push({
				kind: "item", id: "session-hold", icon: <Clock3 aria-hidden="true" />,
				label: held ? "Move to active" : "Put on hold",
				description: held ? "Release the hold without starting agents" : "Stop task work and keep it for later",
				onSelect: () => {
					void (async () => {
						const client = clientForSessionHost(session.hostId);
						const params = { path: { sessionId: session.id } };
						const { data, error } = await client.GET("/api/v1/sessions/{sessionId}/workflow", { params });
						if (error || !data) throw apiErrorException(error);
						const result = await client.POST("/api/v1/sessions/{sessionId}/workflow", { params, body: {
							requestId: crypto.randomUUID(), command: held ? "release_hold" : "hold", expectedRevision: data.task.revision,
						} });
						if (result.error) throw apiErrorException(result.error);
					})().catch((error: unknown) => showGlobalToast("Task state unchanged", error instanceof Error ? error.message : undefined, "error"))
					.finally(() => { void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(session.hostId) }); void queryClient.invalidateQueries({ queryKey: ["task-workflow", session.hostId, session.id] }); });
				},
			});
		}
		const recover = Boolean(session.taskOperationId);
		if (recover || session.taskLifecycle === "open") entries.push({
			kind: "item", id: "session-complete-task", icon: <Square aria-hidden="true" />,
			label: recover ? "Retry task operation" : "Accept task as completed",
			onSelect: () => { void command(recover).catch((error: unknown) => showGlobalToast("Task state unchanged", error instanceof Error ? error.message : undefined, "error")).finally(() => { void queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(session.hostId) }); }); },
		});
	}
	if (session.hostId && groups.data && canGroup(session)) {
  const selected = groups.data.find(g => g.id === session.taskGroupId);
  const hostId = session.hostId;
  entries.push({
   kind: "item",
   id: "new-related-task",
   icon: <Plus aria-hidden="true" />,
   label: t("taskGroup.related"),
   disabled: Boolean(session.taskGroupId && !selected),
   onSelect: () => {
    const related: RelatedTask = {
     hostId, projectId: session.workspaceId, sourceId: session.id,
     sourceRevision: session.taskGroupRevision ?? 0, draftId: crypto.randomUUID(),
     ...(selected ? {group: groupRef(selected)} : {}),
    };
    void navigate({ to: "/new", search: { host: hostId, project: session.workspaceId, related } });
   },
  });
 }
 // Forks at the latest finished turn; terminal sessions have no turn rows,
	// so this is their way to fork. A session that can't be forked shows the
	// item disabled, with the reason under it.
	if (forkable) {
		const refused = forkOptions.data && !forkOptions.data.allowed ? forkOptions.data : undefined;
		entries.push({
			kind: "item",
			id: "session-fork",
			icon: <GitFork aria-hidden="true" />,
			label: t("sessionFork.forkSession"),
			disabled: Boolean(refused),
			description: refused?.refusal?.message,
			onSelect: () => forkSession(session),
		});
	}
	entries.push({ kind: "separator", id: "session-links-sep" });
	if (pr) {
		entries.push(
			{
				kind: "item",
				id: "session-open-pr",
				icon: <ExternalLink aria-hidden="true" />,
				label: t("command.openPr", { number: pr.number }),
				onSelect: () => openPullRequest(pr.url, t("command.openPr", { number: pr.number })),
			},
			{
				kind: "item",
				id: "session-copy-pr",
				icon: <Copy aria-hidden="true" />,
				label: t("command.copyPrUrl", { number: pr.number }),
				onSelect: () => copyToClipboard(pr.url),
			},
		);
	}
	if (showBranch && branch) {
		entries.push({ kind: "item", id: "session-copy-branch", icon: <GitBranch aria-hidden="true" />, label: t("command.copyBranch"), onSelect: () => copyToClipboard(branch) });
	}
	if (onArchive) {
		entries.push(
			{ kind: "separator", id: "session-archive-sep" },
			{ kind: "item", id: "session-archive", icon: <Archive aria-hidden="true" />, label: t("shell.archiveSession"), onSelect: onArchive },
		);
	}
	return entries;
}

/** The sidebar and board rows' menu: a session's entries in the surrounding menu. */
export function SessionContextMenuItems({ session, ...options }: SessionMenuOptions & { session: WorkspaceSession }) {
	return <MenuEntries entries={useSessionMenuEntries(session, options)} />;
}

/** Open in the default editor, or any other detected target from its submenu,
 *  and copy the worktree path: the same Electron handoff as the session topbar's
 *  editor button. The editor row holds its place while the lookup runs so the
 *  menu does not jump when it resolves. No session, no lookup and no entries. */
function useSessionWorkspaceEntries(session: WorkspaceSession | undefined): MenuEntry[] {
	const { t } = useTranslation();
	const showGlobalToast = useUiStore((state) => state.showGlobalToast);
	// An empty id leaves the query disabled.
	const handoff = useEditorHandoffState(session?.id ?? "", {
		sessionCreatedAt: session?.createdAt,
		sessionTerminated: session?.isTerminated,
	});
	const { data: state, isPending } = handoff;
	const refreshedTargets = useRef(false);
	const open = useOpenSessionTarget();
	if (!session) return [];
	const targets = state?.workspaceAvailable ? state.targets : [];
	const preferred = targets.find((target) => target.kind === "editor" && target.id === state?.preferredEditorId);
	// The default editor leads the submenu; the file manager and terminals follow.
	const editors = targets.filter((target) => target.kind === "editor" && target !== preferred);
	const editorTargets = preferred ? [preferred, ...editors] : editors;
	const otherTargets = targets.filter((target) => target.kind !== "editor");
	// The menu unmounts as soon as an item is picked, so report failure from the
	// promise rather than from mutate callbacks that only run while mounted.
	const launch = (target: OpenTarget) => {
		open.mutateAsync({ sessionId: session.id, projectId: session.workspaceId, targetId: target.id }).catch((error: unknown) => {
			showGlobalToast(t("editor.openInTarget", { name: target.name }), error instanceof Error ? error.message : undefined, "error");
		});
	};
	const copyPath = () => {
		aoBridge.editorHandoff.copyWorkspacePath(session.id).then(
			() => showGlobalToast(t("shortcut.sessionPathCopied")),
			(error: unknown) =>
				showGlobalToast(t("shortcut.sessionPathCopyFailed"), editorHandoffErrorMessage(error) ?? undefined, "error"),
		);
	};
	const targetEntry = (target: OpenTarget): MenuEntry => ({
		kind: "item",
		id: `open-in-${target.id}`,
		icon: <OpenTargetIcon target={target} />,
		label: target.name,
		onSelect: () => launch(target),
	});
	const entries: MenuEntry[] = [];
	if (isPending) {
		entries.push({ kind: "item", id: "open-in-pending", disabled: true, icon: <Code2 aria-hidden="true" />, label: t("editor.preparingWorkspace") });
	} else if (targets.length > 0) {
		// Opening the submenu is all this row does, so it names no single target;
		// the default editor leads the list.
		entries.push({
			kind: "submenu",
			id: "open-in",
			icon: <OpenTargetIcon target={preferred} />,
			label: t("editor.openIn"),
			items: [...editorTargets.map(targetEntry), { kind: "separator", id: "open-in-sep" }, ...otherTargets.map(targetEntry)],
			onOpenChange: (isOpen) => {
				// Like the topbar menu, look for newly installed terminals, once per menu.
				if (!isOpen || refreshedTargets.current) return;
				refreshedTargets.current = true;
				void handoff.refreshTargets().catch(() => undefined);
			},
		});
	}
	if (state?.workspaceAvailable !== false) {
		entries.push({ kind: "item", id: "copy-workspace-path", icon: <Copy aria-hidden="true" />, label: t("editor.copyPath"), onSelect: copyPath });
	}
	return entries;
}
