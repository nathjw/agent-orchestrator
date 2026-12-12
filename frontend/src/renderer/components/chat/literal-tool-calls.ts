import { parse, type Node, type Expression } from "acorn";

/** Only literal calls on the tools object in functions.exec; dynamic values stay unknown. */
export function literalToolCalls(source: string, cwd: string, tool: (name: string, raw: unknown, cwd: string) => void) {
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
				if (arg?.type === "ObjectExpression" && arg.properties.every(prop => prop.type === "Property" && !prop.computed && prop.kind === "init")) {
					const input: Record<string, unknown> = {};
					let known = true;
					for (const prop of arg.properties) {
						if (prop.type !== "Property" || prop.computed || prop.kind !== "init") continue;
						const key = prop.key.type === "Identifier" ? prop.key.name : literal(prop.key);
						const value = literal(prop.value as Expression);
						if (typeof key !== "string" || value === undefined) known = false;
						else input[key] = value;
					}
					if (known) tool(callee.property.name, input, cwd);
				} else if (arg && arg.type !== "SpreadElement") tool(callee.property.name, literal(arg), cwd);
			}
		}
		for (const value of Object.values(node)) for (const child of Array.isArray(value) ? value : [value]) {
			if (child && typeof child === "object" && typeof child.type === "string") visit(child, depth + 1);
		}
	};
	visit(root, 0);
}
