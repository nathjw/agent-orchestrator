import { parse, type Node } from "acorn";
import type { ConversationActivity } from "../../types/conversation";
import { orchestratorShellCommands } from "./activity-step";

const cache = new WeakMap<ConversationActivity, string[]>();
const SHELL_TOOLS = new Set(["bash", "shell", "exec_command", "run_shell_command", "shell_command"]);

/** Read command inputs only. Output, descriptions and arbitrary quoted examples are not calls. */
export function activityOrchestratorCommands(activity: ConversationActivity): string[] {
	const cached = cache.get(activity);
	if (cached) return cached;
	const commands = collect(activity);
	cache.set(activity, commands);
	return commands;
}

function record(value: unknown): Record<string, unknown> | undefined {
	if (typeof value === "string") {
		try { value = JSON.parse(value); } catch { return undefined; }
	}
	return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

function collect(activity: ConversationActivity): string[] {
	if (activity.activityKind !== "command" && activity.activityKind !== "mcp_tool") return [];
	const detail = activity.detail;
	if (!detail) return [];
	// Normalized commands take precedence over duplicate provider input/rawCommand.
	if (detail.command) return orchestratorShellCommands(detail.command);
	let input: unknown = detail.input ?? detail.arguments;
	let name = detail.providerToolName ?? detail.toolName ?? activity.summary;
	const envelope = record(input);
	if (envelope?.type === "tool-call" && typeof envelope.name === "string") {
		name = envelope.name;
		input = envelope.arguments;
	}
	name = name.toLowerCase().replace(/^functions\./, "");
	const args = record(input);
	if (SHELL_TOOLS.has(name)) {
		const command = args?.cmd ?? args?.command;
		return typeof command === "string" ? orchestratorShellCommands(command) : [];
	}
	if (name === "exec") {
		const code = typeof input === "string" ? input : args?.code;
		return typeof code === "string" ? scriptCommands(code).flatMap(command => orchestratorShellCommands(command)) : [];
	}
	return [];
}

/** Parse composite functions.exec source without executing it or guessing dynamic values. */
function scriptCommands(source: string): string[] {
	if (source.length > 262144) return [];
	let root: Node;
	try { root = parse(source, { ecmaVersion: "latest", sourceType: "module", allowAwaitOutsideFunction: true }); }
	catch { return []; }
	const commands: string[] = [];
	const visit = (node: Node, depth: number) => {
		if (depth > 64) return;
		if (node.type === "CallExpression") {
			const call = node as import("acorn").CallExpression;
			const callee = call.callee;
			if (callee.type === "MemberExpression" && callee.object.type === "Identifier" && callee.object.name === "tools"
				&& !callee.computed && callee.property.type === "Identifier" && SHELL_TOOLS.has(callee.property.name)) {
				const arg = call.arguments[0];
				if (arg?.type === "ObjectExpression") {
					for (const prop of arg.properties) {
						if (prop.type !== "Property" || prop.computed || prop.kind !== "init") continue;
						const key = prop.key.type === "Identifier" ? prop.key.name : prop.key.type === "Literal" ? prop.key.value : undefined;
						if (key !== "cmd" && key !== "command") continue;
						const value = prop.value;
						if (value.type === "Literal" && typeof value.value === "string") commands.push(value.value);
						if (value.type === "TemplateLiteral" && value.expressions.length === 0) commands.push(value.quasis[0]?.value.cooked ?? "");
					}
				}
			}
		}
		for (const value of Object.values(node)) {
			for (const child of Array.isArray(value) ? value : [value]) {
				if (child && typeof child === "object" && typeof child.type === "string") visit(child, depth + 1);
			}
		}
	};
	visit(root, 0);
	return commands;
}
