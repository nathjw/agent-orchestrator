import { type CSSProperties } from "react";
import { Plus } from "@/components/app-icons";
import type { ProjectOrchestratorAction } from "../hooks/useProjectOrchestratorAction";
import { getAgentActivityView } from "../lib/session-presentation";
import { useOrchestratorReplyState } from "../stores/orchestrator-reply-store";
import { Button } from "./ui/button";
import { TopbarActionError } from "./TopbarActionError";
import { OrchestratorReplyIcon, orchestratorReplyLabel } from "./OrchestratorReplyIcon";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";

export function ProjectBoardActions({ actions, placement, quiet = false, newTaskDisabled, style }: {
	actions: ProjectOrchestratorAction;
	placement: "header" | "empty";
	quiet?: boolean;
	newTaskDisabled?: boolean;
	style?: CSSProperties;
}) {
	const { projectId, hostId, orchestrator, isSpawning, isProjectRestarting, isProvisioning, spawnError, canCreateAsTui,
		openNewTask, openOrchestrator } = actions;
	const header = placement === "header";
	const orchestratorReply = useOrchestratorReplyState({ projectId, hostId, orchestrator, viewing: false });
	const busy = isSpawning || isProjectRestarting || isProvisioning;
	const activity = orchestrator ? getAgentActivityView(orchestrator.activity).label : undefined;
	const actionLabel = orchestrator ? "Open orchestrator" : "Spawn orchestrator agent";
	const busyLabel = isProjectRestarting ? "Restarting..." : isProvisioning
		? "Setting up..." : isSpawning ? "Spawning..." : undefined;
	// The header shows Orchestrator quiet, labeled, first. The empty board's
	// body keeps it as the call to action.
	const orchestratorVariant = header || quiet ? "quiet" : "primary";
	const orchestratorButton = (
		<Tooltip>
			<TooltipTrigger asChild>
				<span className="inline-flex" style={style}>
					<Button type="button" size="sm"
						aria-label={orchestratorReplyLabel(activity ? `Orchestrator, ${activity}` : actionLabel, activity && orchestratorReply === "working" ? null : orchestratorReply)}
						aria-busy={busy}
						data-priority={header ? "secondary" : undefined}
						disabled={busy}
						onClick={() => {
							openOrchestrator();
						}}
						variant={orchestratorVariant}
					>
						<OrchestratorReplyIcon
							className="size-icon-md"
							reply={orchestratorReply}
							surface={orchestratorVariant === "primary" ? "filled" : "topbar"}
						/>
						<span data-compact-label={header ? "" : undefined}>{busyLabel ?? "Orchestrator"}</span>
					</Button>
				</span>
			</TooltipTrigger>
			<TooltipContent side="bottom">{busyLabel ?? orchestratorReplyLabel(actionLabel, orchestratorReply)}</TooltipContent>
		</Tooltip>
	);
	const newTaskButton = (
		<Tooltip>
			<TooltipTrigger asChild>
				<span className="inline-flex" style={style}>
					<Button type="button" size="sm"
						aria-label="New task"
						data-priority={header ? "primary" : undefined}
						disabled={newTaskDisabled || isProjectRestarting || isProvisioning}
						onClick={() => {
							openNewTask();
						}}
						// The header's one filled action is New task.
						variant={header ? "primary" : quiet ? "quiet" : "secondary"}
					>
						<Plus className="size-icon-md" aria-hidden="true" />
						<span data-compact-label={header ? "" : undefined}>{header ? "Task" : "New task"}</span>
					</Button>
				</span>
			</TooltipTrigger>
			<TooltipContent shortcut="new-session" side="bottom">New task</TooltipContent>
		</Tooltip>
	);
	const feedback = spawnError && !quiet ? (
		<div className={header ? "contents" : "mt-3 flex flex-col items-center gap-2"}>
			<TopbarActionError role={header ? "alert" : "status"} className={header ? "max-w-content-max truncate" : "text-caption leading-body"} title={spawnError}>
				{spawnError}
			</TopbarActionError>
			{canCreateAsTui ? <Button type="button" size="sm" disabled={busy} onClick={() => openOrchestrator("tui")} style={style} variant="primary">Create as Terminal UI</Button> : null}
		</div>
	) : null;
	return header ? <>{feedback}{orchestratorButton}{newTaskButton}</> : <>
		<div className="mt-5 flex items-center gap-2">{orchestratorButton}{newTaskButton}</div>
		{feedback}
	</>;
}
