import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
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
import { aoToolView, mcpToolArguments, mcpToolLabel } from "../../frontend/src/renderer/lib/mcp-tool";
import type { ConversationActivity } from "../../frontend/src/renderer/types/conversation";
import type { PairedClient } from "./client";
import type { Activity, Message, ThreadSnapshot } from "./conversation";
import { Layers } from "lucide-react";
import { cadence, type Clock, type Stamp } from "./ChatTime";
import { ReadBody } from "./ReplyReader";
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
export function humanSteer(item: Activity) {
	return item.detail?.event === "steer" && item.detail.origin === "human" &&
		!item.detail.senderSessionId && !item.detail.senderProjectId && !item.detail.senderDisplayName &&
		!item.presentation?.metadata?.sender;
}

function ordinaryProgress(item: Activity) {
	const meta = item.presentation?.metadata;
	return (item.detail?.event === "agent.progress" || meta?.sourceKind === "agent_progress") &&
		(!meta || meta.intent === "progress" || meta.intent === "update") &&
		!meta?.result && !meta?.requestId && !meta?.pause && !meta?.sources?.length && !item.presentation?.reports?.length;
}

function recipient({ turnId, detail, presentation }: Activity) {
	const meta = presentation?.metadata;
	return JSON.stringify([turnId, meta?.recipient, meta?.sender, detail?.senderProjectId, detail?.senderSessionId,
		detail?.recipientSessionId, detail?.recipientProjectId]);
}

function separate(row: Activity) {
	const d = row.detail;
	if (["failed", "cancelled"].includes(row.status) || d?.error || d?.success === false ||
		typeof d?.exitCode === "number" && d.exitCode !== 0 || d?.href ||
		aoToolView(row)?.state === "failed") return true;
	if (row.activityKind === "auto_review") return !!d?.riskLevel && d.riskLevel !== "low" ||
		!!d?.status && !["approved", "inProgress"].includes(string(d.status));
	return false;
}

// Unknown system events stay visible. Policies, returned files, questions
// and authored messages have their own renderers and aren't work steps.
function standalone(row: Activity) {
	if (row.detail?.event === "steer" || row.activityKind === "error") return true;
	if (row.activityKind === "approval" || row.activityKind === "user_input")
		return !["completed", "resolved"].includes(row.status);
	if (ordinaryProgress(row)) return false;
	if (row.presentation) return true;
	if (row.activityKind !== "system") return false;
	return !monitorOutput(row) && !["progress", "claude.background_tasks_reset"].includes(string(row.detail?.event));
}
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
		if (memory) return { row, memory, separate: separate(row) };
	}
	return { row, separate: separate(row) };
}

export function useTimeline(chat: ThreadSnapshot, hidden: Set<string>, scope: Scope, clock: Clock, client?: PairedClient, target?: string) {
	const context = useMemory(client, chat.sessionId, chat.activities.some(a => !!a.detail &&
		toolKinds.includes(a.activityKind)));
	const cache = useMemo(() => new WeakMap<Activity, Step>(), [context]);
	const rows = useMemo(() => {
		const items = [...chat.messages, ...chat.activities].sort((a, b) => a.sequence - b.sequence);
		const rows: (Message | Activity | Step[])[] = [];
		const seen = new Set<string>();
		const promoted = new Set(chat.activities.flatMap(a => a.detail?.event === "steer" &&
			typeof a.detail.sourceTurnId === "string" ? [a.detail.sourceTurnId] : []));
		let boundary = false;
		for (const item of items) {
			if (seen.has(item.id)) continue;
			seen.add(item.id);
			if (item.kind === "message" && (hidden.has(item.id) ||
				item.role === "user" && item.turnId && promoted.has(item.turnId))) {
				boundary = true;
				continue;
			}
			if (item.kind === "message" || standalone(item)) {
				rows.push(item);
				continue;
			}
			const step = cache.get(item) ?? describe(item, context);
			cache.set(item, step);
			const last = rows.at(-1);
			if (!boundary && !step.separate && Array.isArray(last) && !(chat.gapBefore && item.sequence >= chat.gapBefore && last[0].row.sequence < chat.gapBefore) && !last[0].separate && recipient(last[0].row) === recipient(item))
				last.push(step);
			else rows.push([step]);
			boundary = false;
		}
		return rows;
	}, [chat, hidden, context, cache]);
	const [runs, save] = useView<Run[]>(scope, "expandedRuns", emptyRuns);
	const revealed = useRef<string | undefined>(undefined);
	useLayoutEffect(() => {
		if (!target || target === revealed.current) return;
		for (const group of rows) {
			if (!Array.isArray(group) || group[0].separate || !group.some(step => step.row.id === target)) continue;
			revealed.current = target;
			save(setRun(runs, group[0].row.sequence, group[group.length - 1].row.sequence, true));
			break;
		}
	}, [rows, target]);
	const times = useMemo(() => {
		const next = cadence(clock);
		const times = new Map<string, Stamp | undefined>();
		for (const item of rows) {
			if (Array.isArray(item)) continue;
			if (item.kind === "activity" ? humanSteer(item) :
				!item.continuation && (item.origin === "human" || item.role === "assistant" && item.origin === "provider"))
				times.set(item.id, next(item.createdAt, item.kind === "message" && item.role === "assistant" ? "Sent" : "Recorded"));
		}
		return times;
	}, [rows, clock]);
	return { rows, times, runs, save };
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
	if (row.activityKind === "user_input" || row.activityKind === "approval") return { Icon, label: activityLabel(row) };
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

type Part = { id: string; name: string; value: unknown; note?: string; shortNote?: string };
function parts(row: Activity, label: string): Part[] {
	const d = row.detail ?? {};
	const result: Part[] = [];
	const seen = new Set<unknown>([undefined, null, ""]);
	function add(id: string, name: string, value: unknown, note?: string, shortNote?: string) {
		if (seen.has(value)) return;
		seen.add(value);
		result.push({ id, name, value, note, shortNote });
	}
	const args = row.activityKind === "mcp_tool" ? mcpToolArguments(row) : undefined;
	const input = args && typeof args === "object" ? args as Record<string, unknown> : {};
	// Some providers supply the exact shell line only as a backticked title.
	const command = string(d.command) || string(d.rawCommand) || string(input.command) || string(input.cmd) ||
		(row.activityKind === "command" ? row.summary.trim().match(/^`(.+)`$/s)?.[1] : undefined);
	if (command?.trim()) add("command", "Command", command);
	add("raw", "Original shell invocation", d.rawCommand);
	if (args && (!command || Object.keys(input).length > 1)) add("arguments", "Arguments", args);
	seen.add(label);
	seen.add(d.error);
	add("cwd", "Working directory", d.cwd);
	add("rationale", "Rationale", d.rationale);
	add("risk", "Risk", d.riskLevel);
	const request = row.activityKind === "approval" || row.activityKind === "user_input";
	add("decision", "Decision", d.decision ?? (request ? d.action : undefined));
	add("source", "Decision source", d.decisionSource ?? d.resolvedBy);
	add("input", "Terminal input", d.terminalInput, d.terminalInputTruncated ? "Truncated" : undefined);
	if (row.activityKind !== "reasoning" && !monitorOutput(row) && d.text !== d.output) add("text", "Details", d.text, d.textTruncated ? "Truncated" : undefined);
	if (row.activityKind !== "reasoning" || d.text) add("reason", "Explanation", d.reason);
	if (request) {
		add("prompt", "Request", row.summary);
		add("answer", "Response", d.answer ?? d.content);
		add("schema", "Choices", d.schema);
	}
	add("files", "Files", d.files);
	add("plan", "Plan", d.steps);
	add("progress", "Progress", d.progress, d.progressTruncated ? "Truncated" : undefined);
	add("log", "Console log", d.consoleLog);
	if (d.output != null && d.output !== "") {
		seen.delete(d.output);
		const bytes = typeof d.outputBytes === "number" && d.outputBytes > 0 ? d.outputBytes.toLocaleString("en-US") : "";
		const note = bytes ? "Partial output · " + bytes + " bytes on host" :
			d.outputTruncated || monitorOutput(row) && d.textTruncated ? "Partial output · Truncated" :
				d.outputMayBePartial ? "May be partial" : undefined;
		add("output", "Output", d.output, note, bytes ? "Partial · " + bytes + " bytes" : undefined);
	}
	add("result", command && !d.output ? "Output" : "Result", d.result);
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

function Disclosure({ scope, item, name, label, children }: {
	scope: Scope; item: string; name: ReactNode; label?: string; children: () => ReactNode;
}) {
	const [open, set] = useView(scope, item, false);
	return <>
		<button className="step-part" aria-label={label} aria-expanded={open} onClick={() => set(open ? undefined : true)}>
			{name}<ChevronDown />
		</button>
		{open && children()}
	</>;
}

type Props = { scope: Scope; visit: (href: string) => void };
function StepRow({ step, scope, visit, single, restore, onToggle }: Props & {
	step: Step; single?: boolean; restore: boolean; onToggle: (open: boolean) => void;
}) {
	const { row } = step;
	const { Icon, label, action, ao } = useMemo(() => title(step), [step]);
	const thinking = row.activityKind === "reasoning";
	const d = row.detail;
	const live = stepInProgress(row) && !d?.error && d?.success !== false;
	const summary = thinking && (string(d?.text) || string(d?.reason));
	const fields = parts(row, label).filter(field => !row.bodyRef || field.id !== "output");
	const long = label.length > 80 || label.includes("\n");
	if (long) fields.push({ id: "summary", name: "Summary", value: label });
	const [choice, save] = useView(scope, JSON.stringify(["step", row.id]), false);
	const expanded = restore && choice;
	const short = long ? label.split("\n", 1)[0].slice(0, 80) + "…" : label;
	const compactCommand = !single && row.bodyRef && row.status === "completed" && fields.length === 1 &&
		fields[0].id === "command" && !action && !ao && !d?.error && d?.success !== false && (d?.exitCode === undefined || d.exitCode === 0);
	if (compactCommand) return <div className="step output-command" data-anchor={row.id} data-sequence={row.sequence}>
		<pre tabIndex={0} aria-label="Command">{string(fields[0].value)}</pre>
		<ReadBody item={row} author={short} />
	</div>;
	const details = !!summary || !!fields.length || !!row.bodyRef;
	const failed = ao?.state === "failed" || d?.success === false || d?.error ||
		typeof d?.exitCode === "number" && d.exitCode !== 0;
	const status = failed ? "Failed" : states[row.status];
	const heading = <>
		<Icon /><strong>{short}</strong>
		{live && single && <Working />}
		{!["Completed", "Resolved"].includes(status) && <small className={status === "Failed" ? "attention" : undefined}>
			{status}{typeof d?.exitCode === "number" && d.exitCode !== 0 && " · Exit " + d.exitCode}
		</small>}
		{details && <ChevronDown />}
	</>;
	return <div className="step" data-anchor={row.id} data-sequence={row.sequence}>
		{details ? <button className="step-title" data-disclosure={single ? row.id : undefined} aria-expanded={expanded}
			onClick={() => { save(expanded ? undefined : true); onToggle(!expanded); }}>
			{heading}
		</button> : <div className="step-title">{heading}</div>}
		{action && <div>{actionDetailLines(row).filter(line => line !== status && line !== "Completed").map((line, i) => <p key={i}>{line}</p>)}
			{action.href && <button className="ghost" onClick={() => visit(action.href!)}>{action.linkLabel}</button>}</div>}
		{!action && (ao?.error || string(d?.error)) && <p role="alert">{ao?.error || string(d?.error)}</p>}
		{row.bodyRef && (!single || expanded) && <ReadBody item={row} author={short} />}
		{row.desktopDetails && <small>Additional step details are available on Desktop.</small>}
		{expanded && summary && <div className="step-body">
			<Markdown text={summary} open={visit} />
			{!!d?.textTruncated && <small>This thinking text is longer than Orchestrator stores, so it stops early.</small>}
		</div>}
		{expanded && !!fields.length && <div className="step-body" role="group" aria-label={short}>
			{fields.map(part => part.id === "command" ?
				<pre tabIndex={0} key={part.id} aria-label="Command">{string(part.value)}</pre> :
				<Disclosure key={part.id} scope={scope} item={JSON.stringify(["part", row.id, part.id])}
					label={part.shortNote ? part.name + " · " + part.note : undefined}
					name={<span>{part.name}{part.note && <small>{part.shortNote ?? part.note}</small>}</span>}>
					{() => <pre tabIndex={0}>{payload(part)}</pre>}
				</Disclosure>)}
			{d?.exitCode === 0 && <small>Exit 0</small>}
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

export function Steps({ rows, runs, save, ...props }: Props & { rows: Step[] } &
	Pick<ReturnType<typeof useTimeline>, "runs" | "save">) {
	const first = rows[0].row;
	const start = first.sequence, end = rows[rows.length - 1].row.sequence;
	const expanded = isExpanded(runs, rows);
	if (rows[0].separate) {
		return <div className="single-step"><StepRow single step={rows[0]} {...props} restore={expanded}
			onToggle={next => save(setRun(runs, start, end, next))} /></div>;
	}
	const live = rows.findLast(({ row }) => stepInProgress(row));
	const recent = live ?? rows.findLast(step => step.row.activityKind !== "reasoning") ?? rows[0];
	const summary = title(recent).label;
	const recovered = rows.some(({ row }) => row.status === "recovered");
	return <div className="step-group" data-start={first.id} data-start-sequence={first.sequence}>
		<button data-anchor={expanded ? undefined : first.id} data-sequence={expanded ? undefined : first.sequence}
			className="step-title" data-disclosure={first.id} aria-expanded={expanded} onClick={() => save(setRun(runs, start, end, !expanded))}>
			{live ? <Working /> : <Layers />}
			<span>{rows.length} {rows.length === 1 ? "step" : "steps"}</span>{" "}
			{recovered && <small className="attention">Recovered</small>}
			<span className="step-summary">{summary}</span><ChevronDown />
		</button>
		{expanded && rows.map(step => {
			const seq = step.row.sequence;
			const restore = runs.some(([lo, hi]) => lo <= seq && seq <= hi);
			return <StepRow key={step.row.id} step={step} {...props} restore={restore} onToggle={next => {
				// Newly appended or prepended steps can lie outside the saved run.
				if (next && !restore) save(setRun(runs, seq, seq, true));
			}} />;
		})}
	</div>;
}
