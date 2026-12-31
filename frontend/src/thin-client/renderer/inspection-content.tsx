import { useState } from "react";
import Markdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import "github-markdown-css/github-markdown.css";
import "../../renderer/components/markdown/markdown-file.css";
import { ArrowDown, ArrowUp, Bot, Brain, FileJson2, FileText, Settings2, User, Users, Wrench } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";

// Inspection is a read-only view of captured content, without resource loading
// or navigation inferred from provider text. Raw HTML remains escaped.
const markdownComponents: Components = {
	a: ({ children }) => <>{children}</>,
	img: ({ alt }) => <span>{alt}</span>,
};
const markdownPlugins = [remarkGfm];

export function InspectionMarkdown({ value }: { value: string }) {
	return <div className="markdown-body ao-markdown min-w-0 select-text break-words [&_ul]:list-disc [&_ol]:list-decimal" style={{ padding: 0, maxWidth: "none", backgroundColor: "transparent" }}>
		<Markdown remarkPlugins={markdownPlugins} components={markdownComponents}>{value}</Markdown>
	</div>;
}

const types = {
	request: { label: "Request", icon: User, group: "requests" },
	model_request: { label: "Model request", icon: ArrowUp, group: "requests" },
	user_request: { label: "User request", icon: User, group: "requests" },
	assistant_response: { label: "Assistant response", icon: Bot, group: "responses" },
	system_prompt: { label: "System prompt", icon: Settings2, group: "system" },
	system_message: { label: "System message", icon: Settings2, group: "system" },
	instructions: { label: "Instructions", icon: FileText, group: "system" },
	runtime_context: { label: "Runtime context", icon: FileText, group: "system" },
	tool_definition: { label: "Tool definition", icon: Wrench, group: "definitions" },
	tool_call: { label: "Tool call", icon: Wrench, group: "calls" },
	tool_result: { label: "Tool result", icon: ArrowDown, group: "results" },
	thinking: { label: "Thinking", icon: Brain, group: "thinking" },
	subagent: { label: "Harness agent", icon: Users, group: "calls" },
	request_settings: { label: "Request settings", icon: Settings2, group: "settings" },
	compaction: { label: "Compaction", icon: FileText, group: "other" },
};
export function inspectionType(kind: string, role?: string) {
	const aliases: Record<string, string> = {
		user: "user_request",
		assistant: "assistant_response",
		reasoning: "thinking",
		command: "tool_call",
		mcp_tool: "tool_call",
		tool: "tool_call",
		system: "system_prompt",
		message: role === "assistant" ? "assistant_response" : role === "user" ? "user_request" : "message",
	};
	return types[(aliases[kind] ?? kind) as keyof typeof types] ?? { label: kind.replaceAll("_", " "), icon: FileJson2, group: "other" };
}
export function InspectionIcon({ kind, role }: { kind: string; role?: string }) {
	const type = inspectionType(kind, role);
	const Icon = type.icon;
	return (
		<span title={type.label} className="inline-flex shrink-0 text-muted-foreground">
			<Icon className="size-3.5" aria-hidden="true" />
		</span>
	);
}
export const contextGroups = [
	["all", "All"],
	["system", "System & context"],
	["definitions", "Tool definitions"],
	["requests", "Requests"],
	["responses", "Responses"],
	["calls", "Tool calls"],
	["results", "Tool results"],
	["thinking", "Thinking"],
	["settings", "Settings"],
	["other", "Other"],
] as const;
const sourceLabels: Record<string, string> = {
	"claude-native-request": "Claude saved model request",
	"opencode-recorded-request": "OpenCode captured model request",
	"native-projected-context": "Dsh projected native context",
	"codex-native-context": "Codex recorded context",
	"native-recorded-history": "Recorded native history",
	"recorded-conversation": "Recorded AO conversation",
};
export const requestSourceLabel = (source: string) => sourceLabels[source] ?? "Recorded context";
const pretty = (value: unknown): string => {
	if (typeof value !== "string") return JSON.stringify(value, null, 2) ?? "";
	try {
		return JSON.stringify(JSON.parse(value), null, 2);
	} catch {
		return value;
	}
};
const object = (value: unknown): Record<string, unknown> =>
	value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
export function InspectionContent({
	kind,
	text,
	raw,
	rawSource,
	detail,
	resultText,
	defaultRaw = false,
}: {
	kind: string;
	text?: string;
	raw?: unknown;
	rawSource?: string;
	detail?: unknown;
	resultText?: string;
	defaultRaw?: boolean;
}) {
	const [showRaw, setShowRaw] = useState(defaultRaw);
	const [renderMarkdown, setRenderMarkdown] = useState(false);
	const record = object(raw),
		state = object(record.state),
		functionRecord = object(record.function);
	const legacy = !rawSource || rawSource === "ao-event";
	const detailObject = object(detail);
	const legacyInput = Object.fromEntries(Object.entries(detailObject).filter(([key]) => !["output", "content", "result"].includes(key)));
	const input =
		state.input ??
		(legacy ? (detailObject.input ?? (Object.keys(legacyInput).length ? legacyInput : detail)) : detail) ??
		record.input ??
		record.arguments ??
		functionRecord.arguments;
	const call = ["tool_call", "subagent", "command", "mcp_tool", "tool"].includes(kind);
	const section = (label: string, value: string, prose = true) => (
		<section className="mt-4" key={label}>
			<h3 className="mb-2 text-xs font-medium text-muted-foreground">{label}</h3>
			{renderMarkdown && prose ? (
				<InspectionMarkdown value={value} />
			) : (
				<pre className="select-text whitespace-pre-wrap break-words font-mono text-xs leading-6">{value}</pre>
			)}
		</section>
	);
	const inputText = pretty(input);
	const output =
		resultText ??
		(legacy && detailObject.output != null ? pretty(detailObject.output) : call && text?.trim() !== inputText.trim() ? text : "");
	const definition = Object.keys(functionRecord).length ? functionRecord : record;
	const nativeLabel =
		rawSource === "ao-event"
			? "Recorded AO event"
			: rawSource === "provider-request-body"
				? "Captured request JSON"
				: rawSource?.includes("projection")
					? "Projected native JSON"
					: "Recorded native JSON";
	return (
		<div className="mt-4 min-w-0">
			<div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-2">
				<div role="group" aria-label="Record format" className="flex flex-wrap items-center gap-1">
					<Button size="sm" variant={showRaw ? "secondary" : "quiet"} aria-pressed={showRaw} onClick={() => setShowRaw(true)}>
						<FileJson2 className="size-3.5" />
						Raw JSON
					</Button>
					<Button size="sm" variant={!showRaw ? "secondary" : "quiet"} aria-pressed={!showRaw} onClick={() => setShowRaw(false)}>
						<FileText className="size-3.5" />
						Parsed text
					</Button>
					{!showRaw ? (
						<label className="flex cursor-pointer items-center gap-1.5 px-1 text-xs text-muted-foreground">
							<input type="checkbox" className="size-3.5 accent-primary" aria-label="Render Markdown" checked={renderMarkdown} onChange={(event) => setRenderMarkdown(event.target.checked)} />
							Markdown
						</label>
					) : null}
				</div>
				<span className="text-[11px] text-muted-foreground">{showRaw ? nativeLabel : inspectionType(kind).label}</span>
			</div>
			{showRaw ? (
				raw != null ? (
					<pre className="mt-4 select-text whitespace-pre-wrap break-words rounded-md bg-muted/30 p-4 font-mono text-xs leading-6">
						{JSON.stringify(raw, null, 2)}
					</pre>
				) : (
					<p className="mt-4 text-xs text-muted-foreground">
						Raw JSON was not retained for this item. Its available text is in Parsed text.
					</p>
				)
			) : kind === "tool_definition" ? (
				<>
					{typeof definition.description === "string" ? section("Description", definition.description) : null}
					{section("Input schema", pretty(definition.input_schema ?? definition.parameters ?? definition.inputSchema ?? raw ?? text), false)}
				</>
			) : call ? (
				<>
					{inputText ? section("Input", inputText, false) : text ? section("Input", text, false) : null}
					{output ? section("Result", output) : null}
				</>
			) : text ? (
				section(kind === "tool_result" ? "Result" : inspectionType(kind).label, text)
			) : raw ? (
				section("Details", pretty(raw), false)
			) : (
				<p className="mt-4 text-xs text-muted-foreground">No recorded content for this item.</p>
			)}
		</div>
	);
}
