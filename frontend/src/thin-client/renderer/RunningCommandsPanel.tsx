import { useEffect, useMemo, useState } from "react";
import { ChevronDown, Loader2, SquareTerminal } from "../../renderer/components/app-icons";
import { TurnDuration } from "../../renderer/components/chat/ChatTimelineItems";
import type { ConversationActivity, ConversationSnapshot } from "../../renderer/types/conversation";

function inputFor(activity: ConversationActivity): Record<string, unknown> {
	const value = activity.detail?.input ?? activity.detail?.arguments;
	return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}
function commandFor(activity: ConversationActivity) {
	const input = inputFor(activity);
	return [activity.detail?.rawCommand, activity.detail?.command, input.command, input.cmd].find(
		(value): value is string => typeof value === "string" && value.trim().length > 0,
	);
}

// DSH sends shell/job results as ACP text content rather than detail.output.
function contentOutputFor(activity: ConversationActivity) {
	const content = activity.detail?.content;
	if (!Array.isArray(content)) return "";
	return content
		.flatMap((entry: unknown) => {
			if (!entry || typeof entry !== "object") return [];
			const item = entry as Record<string, unknown>;
			const text = item.type === "content" ? item.content : item;
			if (!text || typeof text !== "object") return [];
			const block = text as Record<string, unknown>;
			return block.type === "text" && typeof block.text === "string" ? [block.text] : [];
		})
		.join("\n");
}
function outputFor(activity: ConversationActivity) {
	return activity.detail?.output || contentOutputFor(activity);
}

type RunningCommand = ConversationActivity & { backgroundJobId?: string };

// Monitor returns a start receipt immediately. Its task events, rather than the
// launch tool or enclosing turn, report when the background command ends.
function claudeMonitors(snapshot: ConversationSnapshot, now: number): RunningCommand[] {
	const monitors = new Map<string, RunningCommand>();
	const tasks = new Map<string, { status?: string; output?: string; outputTruncated?: boolean }>();
	const rolledBack = new Set(snapshot.turns.filter((turn) => turn.rolledBack).map((turn) => turn.id));
	for (const item of [...snapshot.items].sort((a, b) => a.sequence - b.sequence)) {
		if (item.kind !== "activity" || (item.turnId && rolledBack.has(item.turnId))) continue;
		if (item.activityKind === "system") {
			if (item.detail?.event === "claude.background_tasks_reset" || item.detail?.event === "provider_switch") {
				monitors.clear();
				tasks.clear();
			}
			const task = item.detail?.event === "claude.background_task" ? item.detail.backgroundTask : undefined;
			if (!task) continue;
			const previous = tasks.get(task.id);
			tasks.set(task.id, {
				status: task.status || previous?.status,
				output: item.detail?.output || previous?.output,
				outputTruncated: item.detail?.output ? item.detail.textTruncated : previous?.outputTruncated,
			});
			continue;
		}
		if (
			!["command", "mcp_tool"].includes(item.activityKind) || item.status !== "completed" ||
			![item.detail?.providerToolName, item.detail?.toolName, item.summary].includes("Monitor") || !commandFor(item)
		) continue;
		// Claude can carry a JSON rawOutput alongside its model-facing ACP text.
		const receipt = [item.detail?.output, contentOutputFor(item)].filter(Boolean).join("\n");
		const taskId = receipt.match(/^Monitor started \(task ([\w.:-]+),/m)?.[1];
		if (!taskId) continue;
		monitors.set(taskId, {
			...item, backgroundJobId: taskId,
			detail: { ...item.detail, output: "", content: undefined },
		});
	}
	return [...monitors.values()].filter((monitor) => {
		const task = tasks.get(monitor.backgroundJobId!);
		if (task?.status && ["completed", "failed", "stopped", "killed", "paused"].includes(task.status)) return false;
		const input = inputFor(monitor);
		// An explicit provider deadline also bounds a quiet monitor if its final
		// notification has not arrived. Persistent watches need a lifecycle event.
		return input.persistent === true || typeof input.timeout_ms !== "number" || input.timeout_ms <= 0 ||
			now < Date.parse(monitor.createdAt) + input.timeout_ms;
	}).map((monitor) => ({
		...monitor,
		detail: { ...monitor.detail, output: tasks.get(monitor.backgroundJobId!)?.output,
			outputTruncated: tasks.get(monitor.backgroundJobId!)?.outputTruncated },
	}));
}

/** Unresolved shell calls/waits, plus watches with an explicit Monitor start receipt. */
export function runningCommands(snapshot: ConversationSnapshot, now = Date.now()) {
	if (!["busy", "ready"].includes(snapshot.controller.state)) return [];
	const rolledBack = new Set(snapshot.turns.filter((turn) => turn.rolledBack).map((turn) => turn.id));
	const live = new Set(
		snapshot.turns.filter((turn) => turn.state === "running" && !turn.rolledBack).map((turn) => turn.id),
	);
	const blocked = new Set(
		snapshot.items
			.filter(
				(item) =>
					item.kind === "activity" &&
					(item.activityKind === "approval" || item.activityKind === "user_input") &&
					item.status === "pending",
			)
			.map((item) => item.turnId),
	);
	const jobs = new Map<string, { launch?: ConversationActivity; output?: string }>();
	const commands: RunningCommand[] = [];
	for (const item of [...snapshot.items].sort((a, b) => a.sequence - b.sequence)) {
		if (
			item.kind !== "activity" ||
			(item.activityKind !== "command" && item.activityKind !== "mcp_tool") ||
			(item.turnId && rolledBack.has(item.turnId))
		) continue;
		const command = commandFor(item);
		const output = outputFor(item);
		// These are the two launch receipts observed in DSH's Process Tests session.
		const startedJob = item.status === "completed" && command
			? (output.match(/^started background job ([\w.:-]+)\s*$/m)?.[1] ??
				output.match(/^\[still running after \d+ms; moved to background job ([\w.:-]+)\]\s*$/m)?.[1])
			: undefined;
		if (startedJob) jobs.set(startedJob, { launch: item });
		const input = inputFor(item);
		const jobId = [item.detail?.toolName, item.detail?.providerToolName, item.summary].includes("job_output") &&
			typeof input.job_id === "string" && input.job_id.trim() ? input.job_id : undefined;
		if (jobId && item.status === "completed" && output) {
			jobs.set(jobId, { ...jobs.get(jobId), output });
		}
		if (
			!item.turnId || !live.has(item.turnId) ||
			!(item.status === "running" || (item.status === "pending" && !blocked.has(item.turnId))) ||
			typeof item.detail?.exitCode === "number" || item.detail?.signal
		) continue;
		if (jobId && input.wait === true) {
			const job = jobs.get(jobId);
			// Keep the wait's own identity/status. The launch is display context only,
			// and may be absent from a paginated snapshot or belong to an earlier turn.
			commands.push({
				...item,
				backgroundJobId: jobId,
				createdAt: job?.launch?.createdAt ?? item.createdAt,
				detail: {
					...job?.launch?.detail,
					...item.detail,
					command: (job?.launch && commandFor(job.launch)) ?? `Background job ${jobId}`,
					cwd: job?.launch?.detail?.cwd ?? item.detail?.cwd,
					input: job?.launch ? inputFor(job.launch) : input,
					content: item.detail?.content,
					output: output || job?.output,
				},
			});
		} else if (command) {
			commands.push(item);
		}
	}
	return [...commands, ...claudeMonitors(snapshot, now)];
}

/** Kept above the composer so a quiet, blocking shell never vanishes in a long transcript. */
export function RunningCommandsPanel({
	snapshot,
	paused = false,
}: {
	snapshot: ConversationSnapshot;
	paused?: boolean;
}) {
	const [now, setNow] = useState(() => Date.now());
	const commands = useMemo(() => (paused ? [] : runningCommands(snapshot, now)), [paused, snapshot, now]);
	const active = commands.length > 0;
	useEffect(() => {
		if (!active) return;
		const timer = window.setInterval(() => setNow(Date.now()), 1000);
		return () => window.clearInterval(timer);
	}, [active]);
	if (!active) return null;
	const firstStarted = Math.min(...commands.map((command) => Date.parse(command.createdAt)).filter(Number.isFinite));
	const label = `${commands.length} command${commands.length === 1 ? "" : "s"} in progress`;
	const backgroundOnly = commands.every((command) => command.backgroundJobId);
	return (
		<section aria-label="Commands in progress" className="rounded-lg bg-surface px-3 py-2">
			<details className="group/commands">
				<summary className="flex cursor-pointer list-none items-center gap-2 [&::-webkit-details-marker]:hidden">
					<Loader2
						aria-hidden="true"
						className="size-3.5 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none"
					/>
					<div className="min-w-0 flex-1">
						<div className="flex items-center gap-2 text-caption">
							<span role="status">{label}</span>
							<span className="text-muted-foreground">{backgroundOnly ? "Waiting for background process" : "Waiting for result"}</span>
						</div>
						<code className="block truncate text-caption text-muted-foreground">{commandFor(commands[0])}</code>
					</div>
					{Number.isFinite(firstStarted) && (
						<span className="text-muted-foreground">
							<TurnDuration durationMs={Math.max(1, now - firstStarted)} />
						</span>
					)}
					<ChevronDown
						aria-hidden="true"
						className="size-3.5 shrink-0 text-muted-foreground transition-transform group-open/commands:rotate-180"
					/>
				</summary>
				<div className="mt-3 max-h-64 space-y-3 overflow-y-auto">
					{commands.map((activity) => {
						const detail = activity.detail;
						const input = inputFor(activity);
						const cwd =
							detail?.cwd ??
							(typeof input.cwd === "string"
								? input.cwd
								: typeof input.workdir === "string"
									? input.workdir
									: undefined);
						const started = Date.parse(activity.createdAt);
						const output = outputFor(activity);
						const command = commandFor(activity)!;
						return (
							<article key={activity.id} aria-label={`Command: ${activity.summary}`} className="min-w-0">
								<div className="mb-1 flex items-center gap-2 text-caption text-muted-foreground">
									<SquareTerminal aria-hidden="true" className="size-3.5" />
									<span className="min-w-0 flex-1 truncate">
										{activity.backgroundJobId ? `Background command · Job ${activity.backgroundJobId}` : activity.detail?.nestedAgent ? "Subagent command" : "Command"}
										{activity.backgroundJobId ? "" : detail?.processId !== undefined
											? ` · Process ${detail.processId}`
											: detail?.terminalId
												? ` · Terminal ${detail.terminalId}`
												: ""}
									</span>
									{Number.isFinite(started) && <TurnDuration durationMs={Math.max(1, now - started)} />}
								</div>
								<pre className="max-h-28 overflow-auto whitespace-pre-wrap break-words rounded-md bg-background px-2.5 py-2 font-mono text-caption">
									{command.slice(0, 8192)}
								</pre>
								{command.length > 8192 && (
									<p className="text-caption text-muted-foreground">Command preview shortened.</p>
								)}
								{cwd && (
									<p className="mt-1 truncate text-caption text-muted-foreground" title={cwd}>
										{cwd}
									</p>
								)}
								{output ? (
									<div className="mt-2">
										<p className="mb-1 text-caption text-muted-foreground">Latest output</p>
										<pre className="max-h-32 overflow-auto whitespace-pre-wrap break-words font-mono text-caption text-muted-foreground">
											{output.slice(-16384)}
										</pre>
										{(detail?.outputTruncated ||
											(detail?.outputBytes ?? 0) > output.length ||
											output.length > 16384) && (
											<p className="text-caption text-muted-foreground">Showing the latest available output.</p>
										)}
									</div>
								) : (
									<p className="mt-2 text-caption text-muted-foreground">
										No output yet. Waiting for the command to finish…
									</p>
								)}
							</article>
						);
					})}
				</div>
			</details>
		</section>
	);
}
