import type { Activity } from "./conversation";

export type Answer = string | string[] | boolean;
export type Answers = Record<string, Answer>;
type Option = { value: string; label: string; hint?: string };
export interface Field {
	name: string; label: string; hint?: string; required: boolean; other?: string;
	multiple: boolean; boolean: boolean; options?: Option[];
	min: number; max: number;
}

const object = (x: unknown): x is Record<string, unknown> => !!x && typeof x === "object" && !Array.isArray(x);
export const string = (x: unknown) => typeof x === "string" && x.trim() ? x : undefined;

// Chat exposes provider-neutral flat elicitation schemas. Never turn an
// unrecognised constrained field into an unrestricted free-text answer.
export function question(detail: Activity["detail"]): Field[] | undefined {
	const schema = detail?.schema;
	if (detail?.inputMode !== "form" || !object(schema) || schema.type !== "object" || !object(schema.properties)) return;
	const properties = schema.properties;
	const required = schema.required ?? [];
	if (!Array.isArray(required) || !required.every(n => typeof n === "string" && Object.hasOwn(properties, n))) return;
	const fields: Field[] = [];
	const others = new Map<string, string>();
	for (const [name, prop] of Object.entries(properties)) {
		if (!object(prop) || !name || name.length > 256 || Object.hasOwn(Object.prototype, name) ||
			!["string", "boolean", "array"].includes(String(prop.type)) || prop.format || prop.pattern || prop.const !== undefined || prop.anyOf) return;
		const multiple = prop.type === "array";
		const source = multiple ? prop.items : prop;
		if (!object(source) || (multiple && source.type && source.type !== "string")) return;
		const choices = source.oneOf ?? source.anyOf ?? source.enum;
		const options: Option[] = [];
		if (choices !== undefined) {
			if (!Array.isArray(choices) || !choices.length || choices.length > 128 || prop.type === "boolean") return;
			for (const item of choices) {
				const value = string(object(item) ? item.const : item);
				if (!value || options.some(o => o.value === value)) return;
				options.push({ value, label: object(item) && string(item.title) || value,
					hint: object(item) ? string(item.description) : undefined });
			}
		} else if (multiple) return;
		const marker = object(prop._meta) && prop._meta._askUserQuestionCustomAnswer;
		if (object(marker) && marker.isCustomAnswer === true && typeof marker.questionId === "string")
			others.set(marker.questionId, name);
		const min = Number((multiple ? prop.minItems : prop.minLength) ?? 0);
		const max = Number((multiple ? prop.maxItems : prop.maxLength) ?? 65536);
		if (!Number.isSafeInteger(min) || !Number.isSafeInteger(max) || min < 0 || max < min) return;
		fields.push({ name, label: string(prop.title) ?? name, hint: string(prop.description), required: required.includes(name),
			multiple, boolean: prop.type === "boolean", options: options.length ? options : undefined, min, max });
	}
	for (const field of fields) field.other = others.get(field.name);
	return fields.length && fields.length <= 64 ? fields : undefined;
}

export function validate(fields: Field[], values: Answers) {
	const errors: string[] = [];
	const content: Answers = {};
	for (const field of fields) {
		const value = values[field.name];
		const other = field.other && string(values[field.other]);
		if (value === undefined || typeof value === "string" && !value.trim() || Array.isArray(value) && !value.length) {
			if (field.required && !other) errors.push(field.label + " is required.");
			continue;
		}
		if (other) errors.push("Choose an option or enter another answer for " + field.label + ".");
		const length = typeof value === "boolean" ? 1 : [...value].length;
		if (length < field.min || length > field.max || field.boolean !== (typeof value === "boolean") ||
			field.multiple !== Array.isArray(value) || field.options &&
			!(Array.isArray(value) ? value : [value]).every(v => field.options!.some(o => o.value === v)))
			errors.push("Check the value for " + field.label + ".");
		content[field.name] = value;
	}
	if (!errors.length && !Object.keys(content).length) errors.push("Enter an answer first.");
	return { errors, content };
}

export interface Decision { id: string; allow: boolean; label: string }
export function permission(detail: Activity["detail"]) {
	if (!detail || !Array.isArray(detail.decisions)) return;
	// A summary, a title or an unwrapped shell fragment isn't the action.
	const codex = detail.method === "item/commandExecution/requestApproval";
	if (codex && detail.commandScopeComplete !== true) return;
	const acp = detail.protocol === "acp" && detail.toolKind === "execute" && object(detail.input);
	const input = acp && object(detail.input) ? detail.input : undefined;
	const command = string(codex ? detail.rawCommand : input?.command);
	const cwd = string(codex ? detail.cwd : input?.cwd);
	if (!command || !cwd || detail.truncated || detail.inputTruncated || input?.truncated ||
		!(/^(\/|[A-Za-z]:[\\/])/.test(cwd)) || /[\t\n]/.test(cwd) ||
		/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u2028-\u202e\u2066-\u2069]/.test(command + cwd)) return;
	const decisions: Decision[] = [];
	const ids = new Set<string>();
	for (const option of detail.decisions) {
		if (!object(option)) return;
		const id = string(option.id);
		if (!id || ids.has(id)) return;
		ids.add(id);
		const allow = option.kind === "allow_once";
		if (!allow && option.kind !== "reject_once") continue;
		if (codex && (allow ? id !== "accept" : !["decline", "cancel"].includes(id))) return;
		const meaning = allow ? "Allow once" : codex && id === "cancel" ? "Cancel turn" : "Deny";
		const wording = acp && string(option.label)?.trim();
		const label = wording && wording !== meaning ? meaning + " · " + wording : meaning;
		if (decisions.some(d => d.label === label)) return;
		decisions.push({ id, allow, label });
	}
	if (!decisions.length) return;
	return { decisions, command, cwd, tool: codex ? "Command" : string(detail.providerToolName) ?? "Execute",
		reason: string(detail.reason), input };
}
