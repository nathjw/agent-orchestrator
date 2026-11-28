import type { ConversationActivity } from "../types/conversation";

/**
 * Reading an MCP tool call the same way whichever harness made it.
 *
 * Each harness records the call in its own shape. Claude Code (ACP) titles the row
 * with its internal name, `mcp__<server>__<tool>`, and keeps the arguments under
 * `input`. Codex titles it `Called <server>/<tool>`, sends `server` and `toolName`
 * separately, and keeps the arguments under `arguments`. ACP also files built-in
 * tools such as Read or ToolSearch under `mcp_tool`; those carry no server and keep
 * their own name.
 */

export interface McpToolName {
	tool: string;
	server?: string;
}

const CLAUDE_MCP_NAME = /^mcp__(.+?)__(.+)$/;
const CODEX_MCP_SUMMARY = /^Called (\S+?)\/(\S+)$/;

export function mcpToolName(activity: ConversationActivity): McpToolName {
	const detail = activity.detail;
	const server = detail?.server ?? detail?.namespace;
	if (detail?.toolName && server) return { tool: detail.toolName, server };
	for (const name of [detail?.providerToolName, detail?.toolName, activity.summary]) {
		const match = name ? CLAUDE_MCP_NAME.exec(name.trim()) : null;
		if (match) return { server: match[1], tool: match[2] };
	}
	const called = CODEX_MCP_SUMMARY.exec(activity.summary.trim());
	if (called) return { server: called[1], tool: called[2] };
	return { tool: detail?.toolName ?? activity.summary, server };
}

/** The arguments the agent passed: Codex sends `arguments`, ACP `input`. */
export function mcpToolArguments(activity: ConversationActivity): unknown {
	return activity.detail?.arguments ?? activity.detail?.input;
}

/**
 * The text blocks a tool answered with. Codex keeps the MCP result under `result`,
 * ACP wraps each block in a `content` item. Images are skipped: AO strips their data
 * before storing, and a Codex screenshot's base64 is not text.
 */
export function mcpResultTexts(activity: ConversationActivity): string[] {
	const detail = activity.detail;
	const texts: string[] = [];
	const collect = (block: unknown) => {
		if (!block || typeof block !== "object") return;
		const record = block as Record<string, unknown>;
		if (record.type === "content") return collect(record.content);
		if (record.type === "text" && typeof record.text === "string") texts.push(record.text);
	};
	const resultContent = asRecord(detail?.result).content;
	if (Array.isArray(resultContent)) resultContent.forEach(collect);
	const content: unknown = detail?.content;
	if (Array.isArray(content)) content.forEach(collect);
	if (texts.length === 0 && detail?.output) texts.push(detail.output);
	return texts
		.map((text) => stripCodeFence(text).trim())
		// Claude Code adds a line naming the temp file it saved a returned image to.
		.filter((text) => text && !/^\[Image: source: [^\]]*\]$/.test(text));
}

/** Claude Code fences a tool error as a code block. */
function stripCodeFence(text: string): string {
	const match = /^```[^\n]*\n([\s\S]*?)\n?```\s*$/.exec(text.trim());
	return match ? match[1] : text;
}

/* -------------------------------------------------------------------------- */
/* AO's own tools                                                              */
/* -------------------------------------------------------------------------- */

export type AOToolState = "running" | "completed" | "failed" | "unknown";

export interface AOToolLine {
	tone: "error" | "muted";
	text: string;
}

/**
 * A call to AO's own MCP server, in the words the user would use for it.
 *
 * The tools answer the agent, not the user: a page check reports sizes for the
 * agent to pick a frame height, a render tells the agent not to describe the page.
 * None of that is shown. The row says what was done and, when something went wrong,
 * what.
 */
export interface AOToolView {
	label: string;
	/** A short addition after the label, such as "1 console error". */
	note?: string;
	state: AOToolState;
	/** The call needs no row: a shown page is already on screen as a render row. */
	hidden?: boolean;
	error?: string;
	/** What expanding the row shows. */
	lines?: AOToolLine[];
	text?: string;
}

interface Copy {
	running: string;
	done: string;
	failed: string;
}

export function aoToolView(activity: ConversationActivity): AOToolView | undefined {
	if (activity.activityKind !== "mcp_tool") return undefined;
	const { tool, server } = mcpToolName(activity);
	if (server !== "ao") return undefined;
	const texts = mcpResultTexts(activity);
	const detail = activity.detail;

	let state: AOToolState;
	if (activity.status === "failed" || detail?.success === false || detail?.error) state = "failed";
	else if (activity.status === "running" || activity.status === "pending") state = "running";
	else if (activity.status === "completed") state = "completed";
	else state = "unknown";
	const error = readableError(detail?.error || texts.join("\n"));

	if (tool === "html_preview") return pageCheckView(state, texts, error);
	if (tool === "html_render") return pageShowView(state, texts, error);

	return undefined;
}

/**
 * An AO tool error without what is only there for the agent or for a bug report:
 * the error code and the daemon's request id, as in
 * "invalid render: the page is empty (RENDER_INVALID) [request host/abc-0001]".
 */
function readableError(value: string | undefined): string | undefined {
	const text = value
		?.trim()
		.replace(/\s*\[request [^\]]*\]\s*$/, "")
		.replace(/\s*\([A-Z][A-Z0-9_]*\)\s*$/, "")
		.trim();
	if (!text) return undefined;
	// "invalid render: …" reads as a sentence; "type_text needs …" names a tool.
	return /^[a-z]+[\s:,]/.test(text) ? text.charAt(0).toUpperCase() + text.slice(1) : text;
}

function labelFor(copy: Copy, state: AOToolState): string {
	if (state === "running") return copy.running;
	if (state === "failed") return copy.failed;
	return copy.done;
}

/**
 * html_preview. Codex records a tool error as a completed call, so a check that
 * came back without its report failed whatever the status says.
 */
function pageCheckView(state: AOToolState, texts: string[], error: string | undefined): AOToolView {
	const copy = { running: "Previewing the page", done: "Previewed the page", failed: "Couldn't preview the page" };
	if (state !== "completed") {
		return { label: labelFor(copy, state), state, error: state === "failed" ? error : undefined };
	}
	const report = texts.map(parsePageCheckReport).find(Boolean);
	if (!report) {
		return texts.length > 0
			? { label: copy.failed, state: "failed", error }
			: { label: copy.done, state };
	}
	const errors = report.consoleMessages.filter((message) => message.level === "error");
	const notes = [
		errors.length > 0 ? plural(errors.length, "console error") : "",
		report.missingImages.length > 0 ? plural(report.missingImages.length, "missing image") : "",
	].filter(Boolean);
	const lines: AOToolLine[] = [
		...errors.map((message) => ({ tone: "error" as const, text: message.text })),
		...report.missingImages.map((path) => ({ tone: "error" as const, text: `Missing image: ${path}` })),
	];
	return {
		label: copy.done,
		note: notes.join(" · ") || undefined,
		state,
		lines: lines.length > 0 ? lines : undefined,
	};
}

/**
 * html_render. A shown page needs no row: AO records the page itself right after,
 * and the tool's answer is a note to the agent. A render that did not say where it
 * was shown failed, whatever the status says.
 */
function pageShowView(state: AOToolState, texts: string[], error: string | undefined): AOToolView {
	const copy = { running: "Showing the page", done: "Showed the page", failed: "Couldn't show the page" };
	if (state === "completed" && texts.length > 0 && !texts.some((text) => /\(render [^)\s]+\)/.test(text))) {
		return { label: copy.failed, state: "failed", error };
	}
	return {
		label: labelFor(copy, state),
		state,
		hidden: state === "completed",
		error: state === "failed" ? error : undefined,
	};
}

/** Whether a call is a page AO already shows as its own row. */
export function isShownAORender(activity: ConversationActivity): boolean {
	return aoToolView(activity)?.hidden === true;
}

function plural(count: number, noun: string): string {
	return `${count} ${noun}${count === 1 ? "" : "s"}`;
}

function asRecord(value: unknown): Record<string, unknown> {
	return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}

interface PageCheckReport {
	consoleMessages: { level: string; text: string }[];
	missingImages: string[];
}

function parsePageCheckReport(value: string): PageCheckReport | undefined {
	if (!value.startsWith("{")) return undefined;
	let parsed: unknown;
	try {
		parsed = JSON.parse(value);
	} catch {
		return undefined;
	}
	const record = asRecord(parsed);
	if (typeof record.width !== "number" || typeof record.contentHeight !== "number") return undefined;
	const consoleMessages = Array.isArray(record.consoleMessages)
		? record.consoleMessages.flatMap((message) => {
				const entry = asRecord(message);
				return typeof entry.text === "string"
					? [{ level: typeof entry.level === "string" ? entry.level : "log", text: entry.text }]
					: [];
			})
		: [];
	const missingImages = Array.isArray(record.missingImages)
		? record.missingImages.filter((path): path is string => typeof path === "string")
		: [];
	return { consoleMessages, missingImages };
}
