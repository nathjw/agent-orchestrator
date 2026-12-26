import { producerMatches } from "../lib/workflow-composition";
import { CallOptions, SourceLink } from "./WorkflowSourceLink";
import { dataType, mismatch, port } from "../lib/workflow-language";
import { record } from "../lib/workflow-graph";
import { fits, sameList, type Source, typeName } from "../lib/workflow-ports";
import { isRecord, type Fields, type Value } from "../lib/workflow-session";
import { NamedEntry } from "./WorkflowContracts";
import { button, input } from "./WorkflowField";

const operators: Record<string, string> = {
	eq: "Equals", all: "All true", empty: "Is empty", flatten: "Flatten lists", concat: "Join lists",
};
export type ExpressionContext = {
	sources: Map<string, Source>;
	doc: Fields;
	readOnly: boolean;
	choices?: Map<string, Value[]>;
	producers?: Record<string, string>;
};
type Props = ExpressionContext & {
	name: string;
	value?: Value;
	expected?: string | Source;
	change: (value: Value) => void;
};

export function Expression(props: Props) {
	const { sources, name, value, expected: target, change, readOnly, doc, choices } = props;
	const expected = typeof target === "string" ? target : target?.type;
	const op = isRecord(value) ? Object.keys(value)[0] : undefined;
	const ref = typeof value === "string" && value.startsWith("$") && !value.startsWith("$$");
	const literal = !op && !ref && value !== undefined && typeof value !== "object";
	const mode = op ? "#" + op : ref ? value : literal ? "#" + typeof value : "";
	const source = ref && sources.get(value);
	const args = op ? record(value)[op] : undefined;
	const parts: Value[] = Array.isArray(args) ? args : args === undefined ? [] : [args];
	const actual = source || (literal ? { type: typeof value === "number" ? "Int" : typeof value === "boolean" ? "Bool" : "Text", ref: "", title: "" } : undefined);
	const required = props.producers && Object.hasOwn(props.producers, name) ? props.producers[name] : undefined;
	const constrained = expected && !["Unknown", "Expression"].includes(expected);
	const accepts = (item: Source) => !constrained || !target || fits(item, target, doc);
	const options = [...sources.values()].filter(item => accepts(item) &&
		(!required || producerMatches(item, required)));
	const first = sources.get(String(parts[0]));
	const listType = expected?.replace(/\?$/, "");
	const operand = typeof target === "object" && listType?.endsWith("[]") && (op === "concat" || op === "flatten")
		? { ...target, type: op === "flatten" ? listType + "[]" : listType } : undefined;
	const listProblem = op === "empty" || op === "concat" || op === "flatten" ? parts.some(part => {
		const item = sources.get(String(part));
		return item && !["Unknown", "Expression"].includes(item.type) &&
			(!item.type.endsWith(op === "flatten" ? "[][]" : "[]") || (op === "concat" && first && !sameList(first, item, doc)));
	}) : false;
	const problem = listProblem ? op === "concat" ? "Join lists of the same type." :
		op === "flatten" ? "Choose a list of lists." : "Choose a list." :
		ref && !source ? "Source unavailable. Choose a value in this scope." :
		expected && value === undefined && !expected.endsWith("?") ? options.length ? "Choose a source." : "No compatible source at this point." :
		expected && actual && !["Unknown", "Expression"].includes(actual.type) && !accepts(actual)
			? mismatch(actual.type, expected, source ? source.ref === "$in.prompt" ? "The task description" : source.title : undefined)
			: source && !options.includes(source) ? "Choose the verified result required by this step." : "";
	const outcomes = op === "eq" && typeof parts[1] === "string" && !parts[1].startsWith("$") ? choices?.get(String(parts[0])) : undefined;
	return <div className="wf-port">
		<select className={input + " w-full"} aria-label={"Bind " + name} value={mode} disabled={readOnly}
			aria-invalid={!!problem} title={source ? source.title : undefined}
			onChange={e => {
				const key = e.target.value;
				if (!key.startsWith("#")) return change(key);
				const kind = key.slice(1);
				if (kind === "string") return change("");
				if (kind === "number") return change(0);
				if (kind === "boolean") return change(true);
				change({ [kind]: ["eq", "concat"].includes(kind) ? [value ?? "", ""] : value ?? "" });
			}}>
			<option disabled value="">Get from…</option>
			{ref && (!source || !options.includes(source)) && <option disabled value={value}>{source ? source.title + " · " + dataType(source.type) : "Unavailable source"}</option>}
			{options.map(s => <option key={s.ref} value={s.ref}>{s.title} · {dataType(s.type, true)}</option>)}
			{expected && <CallOptions sources={sources} available={options} expected={expected} current={source || undefined} />}
			{!required && <optgroup label="Literal">
				{[["string", "Text"], ["boolean", "Bool"], ["number", "Int"]].map(([kind, type]) => {
					const permitted = !constrained || expected?.replace(/\?$/, "") === type;
					return permitted || mode === "#" + kind ? <option disabled={!permitted} key={kind} value={"#" + kind}>{dataType(type)}</option> : null;
				})}
			</optgroup>}
			<optgroup label="Operation">
				{Object.entries(operators).map(([k, title]) => {
					const permitted = !required && (!constrained || (["eq", "all", "empty"].includes(k) ?
						expected?.startsWith("Bool") && !expected.includes("[") : expected?.includes("[]")));
					return permitted || op === k ? <option disabled={!permitted} key={k} value={"#" + k}>{title}</option> : null;
				})}
			</optgroup>
		</select>
		{value !== undefined && !op && !literal && !ref && <p className="text-error">Choose a value or fix this expression in YAML.</p>}
		{source && <SourceLink source={source} />}
		{value === undefined && options.length > 0 && constrained && <p>Get from {options.slice(0, 2).map(s => s.title).join(" or ")}{options.length > 2 && " or another earlier value"}.</p>}
		{(expected || ref || op) && <details className="text-xs"><summary>Details</summary>
			<code>{name} · {expected} {value !== undefined ? JSON.stringify(value) : ""}</code>
		</details>}
		{literal && (typeof value === "boolean" ?
			<select className={input} aria-label={name + " value"} value={String(value)} disabled={readOnly}
				onChange={e => change(e.target.value === "true")}><option>true</option><option>false</option></select> :
			<input className={input} aria-label={name + " value"} type={typeof value === "number" ? "number" : "text"}
				placeholder="Empty text" readOnly={readOnly} value={String(value).replace(/^\$\$/, "$")}
				onChange={e => {
					const raw = e.target.value;
					if (typeof value === "number") {
						if (Number.isSafeInteger(Number(raw))) change(Number(raw));
					} else change(raw.startsWith("$") ? "$" + raw : raw);
				}} />)}
		{op && <div className="grid min-w-0 gap-2 border-l-2 border-border pl-2">
			{parts.map((part, i) => {
				const update = (v: Value) => change({ [op]: Array.isArray(args) ? parts.map((a, j) => i === j ? v : a) : v });
				return <div className="grid min-w-0 gap-1" key={i}>
					{outcomes && i === 1 ? <select className={input} aria-label="Decision choice" disabled={readOnly} value={String(part)}
						onChange={e => update(e.target.value)}>
						{!outcomes.includes(part) && <option disabled value={String(part)}>{String(part) || "Choose outcome"}</option>}
						{outcomes.map(v => <option key={String(v)}>{String(v)}</option>)}
					</select> :
						<Expression {...props} name={name + " " + (i + 1)} value={part} change={update}
							expected={op === "all" ? "Bool[]" : op === "eq" && i === 1 ? first?.type : operand} />}
					{op === "concat" && !readOnly && parts.length > 1 && <button onClick={() => change({ concat: parts.filter((_, j) => j !== i) })}>Remove list {i + 1}</button>}
				</div>;
			})}
			{op === "concat" && !readOnly && <button className={button} onClick={() => change({ concat: [...parts, ""] })}>Add list</button>}
		</div>}
		{problem && <p className="text-error">{problem}</p>}
	</div>;
}

export function Mappings({ title, section, fields, expected: declared, state, add, change, ...context }: ExpressionContext & {
	title: string; section?: "initial" | "next"; fields: Fields; expected?: Fields; state?: Map<string, Source | undefined>; add?: string; change: (fields: Fields) => void;
}) {
	// Loop state can contain records owned by a called workflow. Keep the
	// complete inferred target alongside the display type of each field.
	const expected = state ? Object.fromEntries([...state].map(([key, item]) => [key, item?.type ?? "Unknown"])) : declared;
	const keys = new Set([...Object.keys(expected ?? {}), ...Object.keys(fields)]);
	return <section data-section={section}><strong>{title}</strong>
		{[...keys].map(key => <div className="grid gap-1" key={key}>
			<div className="flex items-center gap-1">
				<span>{port(key)} {expected?.[key] && "· " + dataType(expected[key], true)}</span>
				{Object.hasOwn(fields, key) && !context.readOnly && <button className="ml-auto px-1 text-xs"
					aria-label={"Disconnect " + key} onClick={() => {
						const next = { ...fields };
						delete next[key];
						change(next);
					}}>Remove</button>}
			</div>
			<Expression {...context} name={key} value={fields[key]} expected={state?.get(key) ?? (expected?.[key] ? typeName(expected[key]) : undefined)}
				change={v => change({ ...fields, [key]: v })} />
			{expected && !Object.hasOwn(expected, key) && !add && <p className="text-error">Undeclared field. Remove or update the contract.</p>}
		</div>)}
		{add && !context.readOnly && <NamedEntry name={add} taken={Object.keys(fields)} add={key => change({ ...fields, [key]: "" })} />}
	</section>;
}
