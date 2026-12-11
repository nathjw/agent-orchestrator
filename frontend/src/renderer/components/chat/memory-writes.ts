import { parse, type Node, type Expression } from "acorn";
import { fileChangeFiles, type ConversationActivity } from "../../types/conversation";
import { mcpToolName } from "../../lib/mcp-tool";
import { memoryShellWrites } from "./activity-step";
import { isMemoryPath, memoryAbsolutePath } from "./memory-path";

export type MemoryWrite = { path: string; operation: "create" | "update" | "write" };
type Add = (path: unknown, cwd: string, operation?: MemoryWrite["operation"]) => void;
const SHELL_TOOLS = new Set(["bash", "shell", "exec_command", "run_shell_command", "shell_command"]);

function record(value: unknown): Record<string, unknown> | undefined {
	if (typeof value === "string") {
		try { value = JSON.parse(value); } catch { return undefined; }
	}
	return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

/** Best-effort requests, never execution evidence. No output/prose scanning or script execution. */
export function activityMemoryWrites(activity: ConversationActivity, directory: string, workspace: string): MemoryWrite[] {
	if (!directory || !["command", "mcp_tool", "file_change"].includes(activity.activityKind)) return [];
	const detail = activity.detail;
	if (!detail || mcpToolName(activity).server) return [];
	const writes: MemoryWrite[] = [];
	const add: Add = (value, cwd, operation = "write") => {
		if (typeof value !== "string") return;
		const path = memoryAbsolutePath(value, cwd);
		if (!path || !isMemoryPath(path, directory)) return;
		const existing = writes.find(write => write.path === path);
		if (!existing) writes.push({ path, operation });
		else if (existing.operation !== operation) existing.operation = "write";
	};
	const script = (language: string, source: string, cwd: string) => {
		if (source.length > 262144) return;
		if (language === "python") pythonWrites(source, cwd, add);
		if (language === "patch" && source.trimStart().startsWith("*** Begin Patch")) {
			for (const match of source.matchAll(/^\*\*\* (Add|Update) File: (.+)\r?$/gm)) add(match[2]!.trim(), cwd, match[1] === "Add" ? "create" : "update");
		}
	};
	const tool = (rawName: string, raw: unknown, cwd: string) => {
		const name = rawName.toLowerCase().replace(/^functions\./, "");
		const input = record(raw);
		cwd = [input?.workdir, input?.cwd].find((value): value is string => typeof value === "string" && !!value) ?? cwd;
		if (SHELL_TOOLS.has(name)) {
			const command = input?.cmd ?? input?.command;
			if (typeof command === "string") memoryShellWrites(command, cwd, add, script);
		} else if (name === "apply_patch") {
			const patch = input?.patch ?? input?.input ?? raw;
			if (typeof patch === "string") script("patch", patch, cwd);
		} else if (["write", "write_file", "writefile", "write_text_file", "create_file", "edit", "edit_file", "editfile", "multiedit"].includes(name)) {
			add(input?.file_path ?? input?.filePath ?? input?.path ?? input?.absolute_path, cwd,
				name === "create_file" ? "create" : name.includes("edit") ? "update" : "write");
		}
	};
	const input = record(detail.input) ?? record(detail.arguments);
	const cwd = [detail.cwd, input?.workdir, input?.cwd].find((value): value is string => typeof value === "string" && !!value) ?? workspace;
	if (activity.activityKind === "file_change") {
		for (const file of fileChangeFiles(activity)) {
			if (file.status === "added" || file.status === "modified" || !file.status) add(file.path, cwd, file.status === "added" ? "create" : "update");
		}
		return writes;
	}
	if (detail.command) memoryShellWrites(detail.command, cwd, add, script);
	else {
		let raw = detail.input ?? detail.arguments;
		const envelope = record(raw);
		if (envelope?.type && envelope.type !== "tool-call") return [];
		const name = detail.providerToolName ?? detail.toolName ?? (envelope?.type === "tool-call" && typeof envelope.name === "string" ? envelope.name : activity.summary.trim());
		if (envelope?.type === "tool-call") raw = envelope.arguments;
		if (name.replace(/^functions\./, "") === "exec") {
			const source = typeof raw === "string" ? raw : record(raw)?.code;
			if (typeof source === "string") compositeWrites(source, cwd, tool);
		} else {
			tool(name, raw, cwd);
			if (detail.toolKind === "edit" && Array.isArray(detail.locations)) for (const location of detail.locations) add(location.path, cwd, "update");
		}
	}
	return writes;
}

/** Only literal calls on the tools object in functions.exec; dynamic values stay unknown. */
function compositeWrites(source: string, cwd: string, tool: (name: string, raw: unknown, cwd: string) => void) {
	if (source.length > 262144) return;
	let root: Node;
	try { root = parse(source, { ecmaVersion: "latest", sourceType: "module", allowAwaitOutsideFunction: true }); }
	catch { return; }
	const literal = (node: Expression | undefined): unknown => {
		if (node?.type === "Literal") return node.value;
		if (node?.type === "TemplateLiteral" && node.expressions.length === 0) return node.quasis[0]?.value.cooked;
		return undefined;
	};
	const visit = (node: Node, depth: number) => {
		if (depth > 64) return;
		if (node.type === "CallExpression") {
			const call = node as import("acorn").CallExpression, callee = call.callee;
			if (callee.type === "MemberExpression" && !callee.computed && callee.object.type === "Identifier" && callee.object.name === "tools" && callee.property.type === "Identifier") {
				const arg = call.arguments[0];
				if (arg?.type === "ObjectExpression") {
					const input: Record<string, unknown> = {};
					for (const prop of arg.properties) {
						if (prop.type !== "Property" || prop.computed || prop.kind !== "init") continue;
						const key = prop.key.type === "Identifier" ? prop.key.name : literal(prop.key);
						if (typeof key === "string") input[key] = literal(prop.value as Expression);
					}
					tool(callee.property.name, input, cwd);
				} else if (arg && arg.type !== "SpreadElement") tool(callee.property.name, literal(arg), cwd);
			}
		}
		for (const value of Object.values(node)) for (const child of Array.isArray(value) ? value : [value]) {
			if (child && typeof child === "object" && typeof child.type === "string") visit(child, depth + 1);
		}
	};
	visit(root, 0);
}

type Token = { text: string; value?: string };
/** A tiny, bounded Python recognizer: literal paths, Path wrappers, aliases and / joins.
 * Strings/comments are tokens, so examples inside written memory content aren't scanned.
 * Unknown expressions invalidate aliases. No imports, external files or dynamic evaluation.
 */
function pythonWrites(source: string, cwd: string, add: Add) {
	const tokens: Token[] = [];
	const lexer = /#[^\n]*|(?:[rubf]{0,2})(?:"""[\s\S]*?"""|'''[\s\S]*?'''|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*')|[A-Za-z_]\w*|==|:=|[^\S\n]+|./giy;
	let offset = 0;
	while (offset < source.length) {
		if (source[offset] === "\n") { tokens.push({ text: "\n" }); offset++; continue; }
		lexer.lastIndex = offset;
		const match = lexer.exec(source);
		if (!match) return;
		const text = match[0]; offset = lexer.lastIndex;
		if (text.startsWith("#") || /^\s+$/.test(text)) continue;
		const quoted = /^([rubf]*)("""|'''|"|')/i.exec(text);
		if (!quoted) tokens.push({ text });
		else {
			const value = text.slice(quoted[0].length, -quoted[2]!.length);
			tokens.push({ text: "string", value: !/[bf]/i.test(quoted[1]!) && (!value.includes("\\") || /r/i.test(quoted[1]!)) ? value : undefined });
		}
	}
	const aliases = new Map<string, string>();
	const expr = (start: number, depth = 0, joins = true): { value?: string; end: number } => {
		if (depth > 16) return { end: start };
		let index = start, value: string | undefined;
		const token = tokens[index];
		if (!token) return { end: index };
		if (token.text === "(") {
			const inner = expr(index + 1, depth + 1);
			if (tokens[inner.end]?.text !== ")") return { end: start };
			value = inner.value; index = inner.end + 1;
		} else if ((token.text === "Path" || (token.text === "pathlib" && tokens[index + 1]?.text === "." && tokens[index + 2]?.text === "Path")) && tokens[index + (token.text === "Path" ? 1 : 3)]?.text === "(") {
			const inner = expr(index + (token.text === "Path" ? 2 : 4), depth + 1);
			if (tokens[inner.end]?.text !== ")") return { end: start };
			value = inner.value; index = inner.end + 1;
		} else { value = token.text === "string" ? token.value : aliases.get(token.text); index++; }
		while (joins && tokens[index]?.text === "/") {
			const right = expr(index + 1, depth + 1, false);
			value = value !== undefined && right.value !== undefined ? memoryAbsolutePath(right.value, memoryAbsolutePath(value, cwd) ?? "") : undefined;
			if (right.end <= index) break;
			index = right.end;
		}
		return { value, end: index };
	};
	for (let i = 0; i < tokens.length; i++) {
		const token = tokens[i]!;
		if (/^[A-Za-z_]\w*$/.test(token.text) && tokens[i + 1]?.text === "=") {
			const result = expr(i + 2);
			if (result.value !== undefined && ["\n", ";", undefined].includes(tokens[result.end]?.text)) aliases.set(token.text, result.value);
			else aliases.delete(token.text);
		}
		const result = expr(i);
		if (result.value !== undefined && tokens[result.end]?.text === "." && ["write_text", "write_bytes"].includes(tokens[result.end + 1]?.text ?? "") && tokens[result.end + 2]?.text === "(") add(result.value, cwd);
		if (token.text === "open" && tokens[i + 1]?.text === "(") {
			const path = expr(i + 2);
			const modeIndex = tokens[path.end + 1]?.text === "mode" && tokens[path.end + 2]?.text === "=" ? path.end + 3 : path.end + 1;
			const mode = tokens[path.end]?.text === "," ? tokens[modeIndex]?.value : undefined;
			if (mode && /^[wax][bt+]*$/.test(mode)) add(path.value, cwd, mode.startsWith("x") ? "create" : "write");
		}
	}
}
