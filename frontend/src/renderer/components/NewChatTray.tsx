import { useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, SlidersHorizontal } from "@/components/app-icons";
import { SessionInterfacePicker } from "../../thin-client/renderer/SessionInterfacePicker";
import { cn } from "../lib/utils";
import { MemoryOptIn } from "./MemoryOptIn";
import { TaskAutoMergeField } from "./TaskAutoMerge";
import type { LaunchReplay, TaskLaunch } from "./TaskComposer";
import { TaskCostLimitField } from "./TaskCostLimit";
import { TaskGroupPicker, useTaskGroups } from "./TaskGroups";
import { TaskWorkflowFields } from "./TaskWorkflowFields";
import { Button } from "./ui/button";

export function NewChatTray({ children, task, frozen, replay, files }: {
	children: ReactNode;
	files?: React.ComponentProps<typeof TaskWorkflowFields>["files"];
	task: TaskLaunch;
	frozen: boolean;
	replay?: LaunchReplay;
}) {
	const optionsId = useId();
	const options = useRef<HTMLDivElement>(null);
	const [showOptions, setShowOptions] = useState(true);
	const group = task.groupControl;
	const selection = replay ? replay.taskGroup?.group : group?.value;
	// The mounted picker owns the fetch. Read its cache for the collapsed label and conflicts.
	const groups = useTaskGroups(group?.hostId ?? "", group?.projectId ?? "", false).data;
	const selected = groups?.find(item => item.id === selection?.id);
	const changed = selection?.id && groups && selected?.revision !== selection.revision;
	const required = task.editingGroup || !task.costValid || Boolean(group?.needsConfirmation || group?.includeTask || changed);
	const expanded = showOptions || required;
	useLayoutEffect(() => {
		if (expanded) options.current?.scrollIntoView?.({ block: "nearest" });
	}, [expanded]);
	const cost = replay ? replay.maxCostUsd : task.costLimit?.value;
	const autoMerge = replay ? replay.autoMerge : task.autoMerge?.value;
	const memoryHarness = replay?.agent ?? task.memories?.harness;
	const memories = replay ? replay.useMemories : task.memories?.value;
	const summary = [
		autoMerge && "Auto Merge on",
		cost != null && `$${cost} max`,
		memories === false && task.memories?.directory && memoryHarness !== "claude-code" && "Memories off",
		selection?.id && `Group: ${selected?.name ?? selection.id}`,
	].filter(Boolean).join(" · ");

	return (
		<div className="w-full min-w-0">
			<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
				{children}
				{task.workflowControl ? (
					<fieldset disabled={frozen} className="min-w-0 max-w-full space-y-3 has-[section]:w-full has-[section]:max-h-[45vh] has-[section]:overflow-y-auto">
						<TaskWorkflowFields {...task.workflowControl} disabled={frozen} files={files} compact />
						{task.reviewerControl}
					</fieldset>
				) : null}
				{task.interfaceControl ? <SessionInterfacePicker {...task.interfaceControl} disabled={frozen || task.interfaceControl.disabled} /> : null}
				<div className="ml-auto flex min-w-0 max-w-full items-center gap-2">
					{!expanded && summary ? <span className="truncate text-xs text-muted-foreground" title={summary}>{summary}</span> : null}
					<Button
						type="button" size="sm" variant="quiet"
						aria-expanded={expanded} aria-controls={optionsId} data-active={expanded}
						disabled={required}
						onClick={() => setShowOptions(!expanded)}
					>
						<SlidersHorizontal aria-hidden className="size-3.5" />
						Options
						<ChevronDown aria-hidden className={cn("size-3", expanded && "rotate-180")} />
					</Button>
				</div>
			</div>
			{/* Keep edits and validation alive while the options are collapsed. */}
			<div ref={options} id={optionsId} hidden={!expanded} className="mx-2 mt-1.5 border-t border-border pt-2 pb-1">
				<div className="flex flex-wrap items-center gap-x-6 gap-y-2">
					{group ? <TaskGroupPicker {...group} value={selection} disabled={frozen} /> : null}
					{task.costLimit ? <TaskCostLimitField {...task.costLimit} value={cost} compact disabled={frozen} /> : null}
					<div className="flex flex-wrap items-center gap-x-4 gap-y-1">
						{task.memories ? <MemoryOptIn {...task.memories} harness={memoryHarness} value={memories ?? task.memories.value} disabled={frozen} /> : null}
						{task.autoMerge ? <TaskAutoMergeField {...task.autoMerge} value={Boolean(autoMerge)} compact disabled={frozen} /> : null}
					</div>
				</div>
			</div>
		</div>
	);
}
