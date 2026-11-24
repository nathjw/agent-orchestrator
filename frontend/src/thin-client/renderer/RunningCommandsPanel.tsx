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

/** Only unresolved shell work in live turns, never a process inventory inferred from history. */
export function runningCommands(snapshot: ConversationSnapshot) {
	if (!["busy", "ready"].includes(snapshot.controller.state)) return [];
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
	return snapshot.items.filter(
		(item): item is ConversationActivity =>
			item.kind === "activity" &&
			(item.activityKind === "command" || item.activityKind === "mcp_tool") &&
			Boolean(item.turnId && live.has(item.turnId)) &&
			(item.status === "running" || (item.status === "pending" && !blocked.has(item.turnId))) &&
			typeof item.detail?.exitCode !== "number" &&
			!item.detail?.signal &&
			Boolean(commandFor(item)),
	);
}

/** Kept above the composer so a quiet, blocking shell never vanishes in a long transcript. */
export function RunningCommandsPanel({
	snapshot,
	paused = false,
}: {
	snapshot: ConversationSnapshot;
	paused?: boolean;
}) {
	const commands = useMemo(() => (paused ? [] : runningCommands(snapshot)), [paused, snapshot]);
	const [now, setNow] = useState(() => Date.now());
	const active = commands.length > 0;
	useEffect(() => {
		if (!active) return;
		const timer = window.setInterval(() => setNow(Date.now()), 1000);
		return () => window.clearInterval(timer);
	}, [active]);
	if (!active) return null;
	const firstStarted = Math.min(...commands.map((command) => Date.parse(command.createdAt)).filter(Number.isFinite));
	const label = `${commands.length} command${commands.length === 1 ? "" : "s"} in progress`;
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
							<span className="text-muted-foreground">Waiting for result</span>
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
						const output = detail?.output;
						const command = commandFor(activity)!;
						return (
							<article key={activity.id} aria-label={`Command: ${activity.summary}`} className="min-w-0">
								<div className="mb-1 flex items-center gap-2 text-caption text-muted-foreground">
									<SquareTerminal aria-hidden="true" className="size-3.5" />
									<span className="min-w-0 flex-1 truncate">
										{activity.detail?.nestedAgent ? "Subagent command" : "Command"}
										{detail?.processId !== undefined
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
