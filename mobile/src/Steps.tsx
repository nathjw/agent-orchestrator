import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Activity as ActivityIcon, BookOpen, ChevronDown } from "../../frontend/src/renderer/components/app-icons";
import { LatticeLoader } from "../../frontend/src/renderer/components/chat/LatticeLoader";
import { actionDetailLines, describeConversationActivity } from "../../frontend/src/renderer/components/chat/activity-action";
import { caretNotation, stripAnsi } from "../../packages/shared/chat/ansi";
import { commandOutputText, formatJson, normalizeToolCode, toolContentText, truncationNote } from "../../frontend/src/renderer/components/chat/activity-payload";
import { activityIcon, stepIcon } from "../../frontend/src/renderer/components/chat/activity-icons";
import { activityMemoryFiles, activityToolStep, describeCommandStep, fileBasename } from "../../frontend/src/renderer/components/chat/activity-step";
import { splitSummary, stepInProgress, stepTense } from "../../frontend/src/renderer/components/chat/activity-summary";
import { activityMemoryWrites } from "../../frontend/src/renderer/components/chat/memory-writes";
import { activityOrchestratorCommands } from "../../frontend/src/renderer/components/chat/orchestrator-commands";
import { aoToolView, mcpToolArguments, mcpToolLabel, mcpToolName } from "../../frontend/src/renderer/lib/mcp-tool";
import type { ConversationActivity } from "../../frontend/src/renderer/types/conversation";
import type { Conversation, PairedClient } from "./client";
import type { Activity, Message } from "./conversation";
import { cadence, Day, ExactTime, ShortTime, type Clock, type Stamp } from "./ChatTime";
import { Markdown } from "./Markdown";
import { useView, type Scope } from "./Workspace";
import "../../frontend/src/renderer/components/chat/lattice.css";

const states = { running: "Running", pending: "Pending", completed: "Completed", resolved: "Resolved",
	failed: "Failed", recovered: "Recovered", cancelled: "Cancelled" };
const kinds = { command: "Command", file_change: "File change", plan: "Plan", approval: "Permission",
	user_input: "Question", usage: "Usage", system: "Update", error: "Error", mcp_tool: "Tool",
	auto_review: "Automatic review", ao_action: "Orchestrator", reasoning: "Thought" };

export function activityLabel(item: Activity) {
	return [kinds[item.activityKind] ?? "Activity", states[item.status]].filter(Boolean).join(" · ");
}

type Memory = { directory: string; workspacePath: string };
type Step = { row: Activity; memory?: string; separate: boolean };
const toolKinds = ["command", "mcp_tool", "file_change"];
const string = (value: unknown) => typeof value === "string" ? value : "";

// Only the session's own configuration can identify memory. Older hosts can
// still show the ordinary tool call. Never request the contents of a file.
function useMemory(client: PairedClient | undefined, sessionId: string, needed: boolean) {
	const [context, set] = useState<{ client: PairedClient; sessionId: string; memory: Memory }>();
	useEffect(() => {
		if (!client || !needed) return;
		const controller = new AbortController();
		client.read("getSessionMemoryContext", { sessionId }, controller.signal).then(({ body }) => {
			if (!controller.signal.aborted && string(body?.directory) && typeof body.workspacePath === "string")
				set({ client, sessionId, memory: body });
		}).catch(() => {});
		return () => controller.abort();
	}, [client, sessionId, needed]);
	return context && context.client === client && context.sessionId === sessionId ? context.memory : undefined;
}

// Monitor stdout is mirrored into text. Only output is capped for the page.
function monitorOutput(item: Activity) {
	return item.activityKind === "system" && item.detail?.event === "claude.background_task" && typeof item.detail.output === "string";
}

// The wire detail is an open JSON map. Only pass strings to Desktop's
// command and tool classifiers, even for unfamiliar provider shapes.
function describe(item: Activity, context?: Memory): Step {
	let row = item;
	const detail = item.detail;
	const strings = ["command", "providerToolName", "toolName", "server", "namespace", "error", "toolKind"];
	if (detail && strings.some(
		key => detail[key] !== undefined && typeof detail[key] !== "string")) {
		const clean = { ...detail };
		for (const key of strings)
			if (typeof clean[key] !== "string") delete clean[key];
		row = { ...item, detail: clean };
	}
	if (row.activityKind === "file_change" && Array.isArray(detail?.files) &&
		detail.files.some(file => typeof file?.path !== "string")) {
		row = { ...row, detail: { ...row.detail, files: detail.files.filter(file => typeof file?.path === "string") } };
	}
	if (typeof row.summary !== "string") row = { ...row, summary: "" };
	const activity: ConversationActivity = row;
	if (context) {
		const writes = activityMemoryWrites(activity, context.directory, context.workspacePath);
		const reads = activityMemoryFiles(activity, context.directory, context.workspacePath)
			.filter(path => !writes.some(w => w.path === path));
		const live = stepInProgress(activity);
		const uncertain = ["failed", "cancelled", "recovered"].includes(row.status);
		const action = writes.every(w => w.operation === "create") ? ["Creating", "Created"] :
			writes.every(w => w.operation === "update") ? ["Updating", "Updated"] : ["Writing", "Wrote"];
		const memory = [
			reads.length && [uncertain ? "Memory read" : live ? "Reading memory" : "Read memory", reads.map(fileBasename).join(", ")].join(" "),
			writes.length && [uncertain ? "Memory write" : action[live ? 0 : 1] + " memory", writes.map(w => fileBasename(w.path)).join(", ")].join(" "),
		].filter(Boolean).join(" · ");
		if (memory) return { row, memory, separate: true };
	}
	return { row, separate: !toolKinds.includes(row.activityKind) ||
		!["running", "pending", "completed", "resolved"].includes(row.status) ||
		!!row.detail?.error || row.detail?.success === false || !!row.detail?.event ||
		activityOrchestratorCommands(activity).length > 0 || mcpToolName(activity).server === "ao" };
}

export function useTimeline(chat: Conversation, hidden: Set<string>, scope: Scope, clock: Clock, client?: PairedClient) {
	const context = useMemory(client, chat.sessionId, chat.activities.some(a => !!a.detail &&
		toolKinds.includes(a.activityKind)));
	const cache = useMemo(() => new WeakMap<Activity, Step>(), [context]);
	const rows = useMemo(() => {
		const items = [...chat.messages, ...chat.activities].sort((a, b) => a.sequence - b.sequence);
		const rows: (Message | Activity | Step[])[] = [];
		const seen = new Set<string>();
		for (const item of items) {
			if (seen.has(item.id) || item.kind === "message" && hidden.has(item.id)) continue;
			seen.add(item.id);
			if (item.kind === "message" || item.presentation || item.detail?.event === "steer" ||
				item.activityKind === "system" && !!item.detail?.event && !monitorOutput(item) ||
				["user_input", "approval", "error"].includes(item.activityKind)) {
				rows.push(item);
				continue;
			}
			const step = cache.get(item) ?? describe(item, context);
			cache.set(item, step);
			const last = rows.at(-1);
			if (!step.separate && Array.isArray(last) && !last[0].separate && last[0].row.turnId === item.turnId)
				last.push(step);
			else rows.push([step]);
		}
		return rows;
	}, [chat, hidden, context, cache]);
	const [runs, save] = useView<Run[]>(scope, "expandedRuns", emptyRuns);
	const ended = chat.turns.at(-1);
	const { times, outcome } = useMemo(() => {
		const next = cadence(clock);
		const times = new Map<string, Stamp | undefined>();
		for (const item of rows) {
			if (!Array.isArray(item)) {
				const sent = item.kind === "message" && item.role === "assistant";
				times.set(item.id, next(item.createdAt, sent ? "Sent" : "Recorded", true));
				continue;
			}
			const first = item[0].row;
			if (item.length > 1) {
				// A group's header owns the first step's time, even while open.
				times.set(first.id, next(first.createdAt, "Group started"));
				if (!isExpanded(runs, item)) continue;
			}
			for (const { row } of item) {
				if (item.length > 1 && row === first) continue;
				const routine = toolKinds.includes(row.activityKind) || ["plan", "reasoning"].includes(row.activityKind);
				times.set(row.id, next(row.createdAt, "Recorded", !routine || row.status === "failed" ||
					!!row.detail?.error || row.detail?.success === false));
			}
		}
		return { times, outcome: next(ended?.completedAt, "Turn ended", true) };
	}, [rows, runs, clock, ended]);
	return { rows, times, outcome, runs, save };
}

function Working() {
	const ref = useRef<HTMLSpanElement>(null);
	useEffect(() => {
		if (typeof IntersectionObserver !== "function") return;
		const observer = new IntersectionObserver(([entry]) => {
			entry.target.classList.toggle("in-view", entry.isIntersecting);
		});
		observer.observe(ref.current!);
		return () => observer.disconnect();
	}, []);
	return <span ref={ref} className="working"><LatticeLoader /></span>;
}

function title({ row, memory }: Step) {
	const activity: ConversationActivity = row;
	if (memory) return { Icon: BookOpen, label: memory };
	const Icon = Object.hasOwn(activityIcon, row.activityKind) ? activityIcon[row.activityKind] : ActivityIcon;
	if (row.activityKind === "reasoning") return { Icon, label: stepInProgress(activity) ? "Thinking" : "Thought" };
	const action = describeConversationActivity(activity);
	if (action) return { Icon, label: action.label === "ao action" ? row.summary || "Orchestrator" : action.label, action };
	if (row.activityKind === "mcp_tool") {
		const ao = aoToolView(activity);
		if (ao) return { Icon, label: ao.label, ao };
		const [command] = activityOrchestratorCommands(activity);
		const step = command ? describeCommandStep(command) : activityToolStep(activity);
		return step ? { Icon: stepIcon[step.icon], label: [step[stepTense(activity, step)], step.target].filter(Boolean).join(" ") } :
			{ Icon, label: mcpToolLabel(activity) || "Used a tool" };
	}
	const { label, path, icon } = splitSummary(activity);
	return { Icon: icon ? stepIcon[icon] : Icon, label: [label, path].filter(Boolean).join(" ") || kinds[row.activityKind] };
}

type Part = { id: string; name: string; value: unknown; note?: string };
function parts(row: Activity, label: string): Part[] {
	const d = row.detail ?? {};
	const result: Part[] = [];
	const seen = new Set<unknown>([undefined, null, "", label, d.error]);
	function add(id: string, name: string, value: unknown, note?: string) {
		if (seen.has(value)) return;
		seen.add(value);
		result.push({ id, name, value, note });
	}
	const command = d.command ?? d.rawCommand ?? (row.activityKind === "command" && /^`.+`$/s.test(row.summary) ? row.summary.slice(1, -1) : undefined);
	add("command", "Command", command);
	if (row.activityKind === "mcp_tool" && !command) add("arguments", "Arguments", mcpToolArguments(row));
	add("input", "Terminal input", d.terminalInput, d.terminalInputTruncated ? "Truncated" : undefined);
	if (!monitorOutput(row) && d.text !== d.output) add("text", "Details", d.text, d.textTruncated ? "Truncated" : undefined);
	add("reason", "Explanation", d.reason);
	add("files", "Files", d.files);
	add("plan", "Plan", d.steps);
	add("progress", "Progress", d.progress, d.progressTruncated ? "Truncated" : undefined);
	add("log", "Console log", d.consoleLog);
	add("output", "Output", d.output, typeof d.outputBytes === "number" && d.outputBytes > 0 ?
		"Partial output · " + d.outputBytes.toLocaleString("en-US") + " bytes on host" :
		d.outputTruncated || monitorOutput(row) && d.textTruncated ? "Partial output · Truncated" : d.outputMayBePartial ? "May be partial" : undefined);
	add("result", "Result", d.result);
	add("content", "Tool response", d.content);
	return result;
}

// Decode terminal controls and structured provider payloads only on demand.
function payload({ id, value }: Part) {
	const note = truncationNote(value);
	if (note) return note;
	if (id === "input" && typeof value === "string") return caretNotation(value);
	if (id === "output" || id === "log") return stripAnsi(commandOutputText(value));
	if (id === "content") return normalizeToolCode(toolContentText(value)) || formatJson(value);
	return formatJson(value);
}

function Disclosure({ scope, item, name, children }: {
	scope: Scope; item: string; name: ReactNode; children: () => ReactNode;
}) {
	const [open, set] = useView(scope, item, false);
	return <>
		<button className="step-part" aria-expanded={open} onClick={() => set(open ? undefined : true)}>
			{name}<ChevronDown />
		</button>
		{open && children()}
	</>;
}

type Props = { scope: Scope; visit: (href: string) => void };
function StepRow({ step, scope, visit, single, restore, onToggle, stamp, groupStart }: Props & {
	step: Step; stamp?: Stamp; groupStart?: Stamp; single?: boolean; restore: boolean; onToggle: (open: boolean) => void;
}) {
	const { row } = step;
	const { Icon, label, action, ao } = useMemo(() => title(step), [step]);
	const thinking = row.activityKind === "reasoning";
	const d = row.detail;
	const live = stepInProgress(row) && !d?.error && d?.success !== false;
	const summary = thinking && (string(d?.text) || string(d?.reason));
	const fields = thinking || action || ao ? [] : parts(row, label);
	const long = !thinking && (label.length > 80 || label.includes("\n"));
	if (long) fields.unshift({ id: "summary", name: "Summary", value: label });
	const [choice, save] = useView<boolean | undefined>(scope, JSON.stringify(["step", row.id]), undefined);
	// A folded group retains the nested choices for an explicit reopen.
	// A failure or memory lookup turning this into a singleton is not a tap.
	const expanded = restore && (choice ?? (thinking && live));
	const short = long ? label.split("\n", 1)[0].slice(0, 80) + "…" : label;
	const details = !!summary || !!fields.length;
	const status = ao?.state === "failed" || d?.success === false || d?.error ? "Failed" : states[row.status];
	const heading = <>
		<Icon /><strong>{short}</strong>
		{live && <Working />}
		<span className="step-meta">
			{(!thinking || !live && row.status !== "completed") && <small>{status}{typeof d?.exitCode === "number" && d.exitCode !== 0 && " · Exit " + d.exitCode}</small>}
			<ShortTime stamp={stamp} />
		</span>
		{(details || stamp) && <ChevronDown />}
	</>;
	return <div className="step" data-anchor={row.id} data-sequence={row.sequence}>
		{!single && <Day stamp={stamp} />}
		<ExactTime stamp={groupStart} />
		{details || stamp ? <button className={details ? "step-title" : "step-title notice"} aria-description={stamp?.exact} data-disclosure={single ? row.id : undefined} aria-expanded={expanded}
			onClick={() => { save(expanded && !(thinking && live) ? undefined : !expanded); onToggle(!expanded); }}>
			{heading}
		</button> : <div className="step-title">{heading}</div>}
		{expanded && <ExactTime stamp={stamp} />}
		{action && <div>{actionDetailLines(row).filter(line => line !== status).map((line, i) => <p key={i}>{line}</p>)}
			{action.href && <button className="ghost" onClick={() => visit(action.href!)}>{action.linkLabel}</button>}</div>}
		{!action && (ao?.error || string(d?.error)) && <p role="alert">{ao?.error || string(d?.error)}</p>}
		{expanded && summary && <div className="step-body">
			<Markdown text={summary} open={visit} />
			{!!d?.textTruncated && <small>This thinking text is longer than Orchestrator stores, so it stops early.</small>}
		</div>}
		{expanded && !!fields.length && <div className="step-body" role="group" aria-label={short}>
			{fields.map(part => <Disclosure key={part.id} scope={scope} item={JSON.stringify(["part", row.id, part.id])}
				name={<span>{part.name}{part.note && <small>{part.note}</small>}</span>}>
				{() => <pre>{payload(part)}</pre>}
			</Disclosure>)}
		</div>}
	</div>;
}

// Sequence is stable across revisions and history prepends within this
// conversation and branch. Keep one interval per open run, even for 1,000
// activities. Step and part choices still belong to the exact activity ID.
type Run = [start: number, end: number];

const emptyRuns: Run[] = [];
function isExpanded(runs: Run[], rows: Step[]) {
	return runs.some(([lo, hi]) => lo <= rows[rows.length - 1].row.sequence && hi >= rows[0].row.sequence);
}

function setRun(runs: Run[], start: number, end: number, expand: boolean) {
	const next: Run[] = [];
	for (const [lo, hi] of runs) {
		if (hi < start || lo > end) next.push([lo, hi]);
		else if (expand) {
			start = Math.min(start, lo);
			end = Math.max(end, hi);
		} else {
			// Closing one side of a split leaves the other side alone.
			if (lo < start) next.push([lo, start - 1]);
			if (hi > end) next.push([end + 1, hi]);
		}
	}
	if (expand) next.push([start, end]);
	// Bound even a conversation with hundreds of independently opened runs.
	// 512 pairs of safe integers fit comfortably in the 32 KiB view cache.
	return next.length ? next.slice(-512) : undefined;
}

export function Steps({ rows, times, runs, save, ...props }: Props & { rows: Step[] } &
	Pick<ReturnType<typeof useTimeline>, "times" | "runs" | "save">) {
	const first = rows[0].row;
	const start = first.sequence, end = rows[rows.length - 1].row.sequence;
	const expanded = isExpanded(runs, rows);
	const stamp = times.get(first.id);
	if (rows.length === 1) {
		const tool = toolKinds.includes(first.activityKind);
		return <div className="single-step"><StepRow single stamp={stamp} step={rows[0]} {...props} restore={!tool || expanded}
			onToggle={next => { if (tool && next !== expanded) save(setRun(runs, start, end, next)); }} /></div>;
	}
	const live = rows.find(({ row }) => stepInProgress(row));
	const state = live?.row.status ?? first.status;
	return <div className="step-group" data-start={first.id} data-start-sequence={first.sequence}>
		<button data-anchor={expanded ? undefined : first.id} data-sequence={expanded ? undefined : first.sequence}
			className="step-title" aria-description={stamp?.exact} data-disclosure={first.id} aria-expanded={expanded} onClick={() => save(setRun(runs, start, end, !expanded))}>
			<ActivityIcon /><span>{rows.length} steps · {states[state]}</span>{live && !expanded && <Working />}<ShortTime stamp={stamp} /><ChevronDown />
		</button>
		{expanded && rows.map(step => {
			const seq = step.row.sequence;
			const restore = runs.some(([lo, hi]) => lo <= seq && seq <= hi);
			return <StepRow key={step.row.id} step={step} groupStart={step.row === first ? stamp : undefined}
				stamp={step.row !== first ? times.get(step.row.id) : undefined} {...props} restore={restore} onToggle={next => {
				// Newly appended or prepended steps can lie outside the saved run.
				if (next && !restore) save(setRun(runs, seq, seq, true));
			}} />;
		})}
	</div>;
}
