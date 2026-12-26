import { useId, useRef, useState } from "react";
import type { ReactNode } from "react";
import { CallOptions, SourceLink } from "./WorkflowSourceLink";
import { port, dataType, mismatch, expressionName } from "../lib/workflow-language";
import { record, type FlowNode } from "../lib/workflow-graph";
import { availableSources, fits, typeName, type Source } from "../lib/workflow-ports";
import type { Fields, Value } from "../lib/workflow-session";
import type { Catalogue } from "../lib/workflow-definitions";
import { input } from "./WorkflowField";
import { Expression } from "./WorkflowExpression";
import { X } from "./app-icons";

type Port = {
	name: string;
	type?: Value;
	value?: Value;
	doc: Fields;
	sources: Map<string, Source>;
	change: (v?: Value) => void;
	readOnly: boolean;
	extra?: ReactNode;
	fixed?: string;
	lead: boolean;
};

function Binding({ name, type, value, doc, sources, change, readOnly, extra, fixed, lead }: Port) {
	const feedback = useId();
	const picker = useRef<HTMLSelectElement>(null);
	const [inspect, setInspect] = useState(false);
	const expected = typeName(type);
	const required = !expected.endsWith("?") || fixed === "$in.pr" || (lead && !!fixed);
	const base = expected.replace(/\?$/, "");
	const ref = typeof value === "string" && value.startsWith("$") && !value.startsWith("$$");
	const source = ref ? sources.get(value) : undefined;
	const literal = !ref && value !== undefined && typeof value !== "object";
	// The lead requires the exact path. A panel also accepts unchanged projections.
	const matchesInput = (item?: Source) => !fixed || (lead ? item?.ref : item?.inputRef) === fixed;
	const matching = [...sources.values()].filter(item => matchesInput(item) && fits(item, expected, doc));
	const missing = value === undefined;
	const actualLiteral = typeof value === "boolean" ? "Bool" : typeof value === "number" ? "Int" : "Text";
	let error = "";
	if (!type) error = "Undeclared input. Remove it or update the agent.";
	else if (missing && required) error = matching.length ? "Choose a source." : "No compatible source at this point.";
	else if (ref && !source) error = "Source unavailable. Check " + expressionName(value) + " or choose another output.";
	else if (!missing && !matchesInput(source)) error = "Use the matching workflow input for this assignment.";
	else if (source && !matching.includes(source)) error = mismatch(source.type, expected, source.title);
	else if (literal && actualLiteral !== base) error = "Choose a " + expected + " source.";
	const description = source?.title ?? (ref ? "Unavailable source" : literal ? "Literal" : missing ? "Get from…" : "Expression");
	const option = (s: Source) => <option key={s.ref} value={s.ref}>{s.title} · {dataType(s.type, true)}</option>;
	const literalType = ["Bool", "Int", "Text"].includes(base) && !fixed;
	return <div className="wf-port">
		<div className="flex flex-wrap items-center gap-x-2">
			<strong>{port(name)}</strong>
			<span className="text-xs text-muted-foreground">{dataType(expected, true)}</span>
			{!fixed && (!missing || !readOnly) && <button className="ml-auto text-xs underline" type="button" aria-label={"Expression for " + name} aria-expanded={inspect}
				onClick={() => setInspect(!inspect)}>Expression</button>}
		</div>
		<div className="flex items-center gap-1">
			{readOnly ? <span>{description}</span> : <>
				<select ref={picker} title={String(description)} aria-label={"Bind " + name} value={source?.ref ?? ""}
					aria-describedby={error ? feedback : undefined} aria-invalid={!!error} className={input + " flex-1"}
					onChange={e => change(e.target.value === "#literal" ?
						base === "Bool" ? false : base === "Int" ? 0 : "" : e.target.value)}>
					{!matching.some(s => s === source) && <option disabled value={source?.ref ?? ""}>{ref && !source ? "Unavailable source" : description}</option>}
					{matching.map(option)}
					<CallOptions sources={sources} available={matching} expected={expected} current={source} />
					{literalType && <option value="#literal">Set {base} literal</option>}

				</select>
				{!missing && <button className="p-1" aria-label={"Disconnect " + name} type="button"
					onClick={() => { picker.current?.focus(); change(); }}><X className="size-4" /></button>}
			</>}
		</div>
		{literal && !readOnly && (typeof value === "boolean" ?
			<select className={input} value={String(value)} aria-label={name + " literal"} onChange={e => change(e.target.value === "true")}>
				<option>true</option><option>false</option>
			</select> : <input aria-label={name + " literal"} className={input + " w-full"}
				type={typeof value === "number" ? "number" : "text"}
				value={typeof value === "string" ? value.replace(/^\$\$/, "$") : value}
				onChange={e => {
					const raw = e.target.value;
					if (typeof value === "number") {
						if (Number.isSafeInteger(Number(raw))) change(Number(raw));
					} else change(raw.startsWith("$") ? "$" + raw : raw);
				}} />)}
		{inspect && !readOnly && <Expression name={name + " expression"} sources={sources} doc={doc} value={value}
			expected={expected} change={change} readOnly={readOnly} />}
		{!missing && (inspect || (readOnly && literal)) &&
			<code className="block whitespace-pre-wrap rounded bg-muted p-2">{typeof value === "string" ? value : JSON.stringify(value)}</code>}
		{error && <p id={feedback} className="text-xs text-error">{error}</p>}
		{source && <SourceLink source={source} />}
		{extra}
		<details><summary>Details</summary><code>{name} · {expected} {ref ? value : ""}</code></details>
	</div>;
}

export function WorkflowBindings({ doc, node, catalogue, inputs, change, readOnly, extra, target = doc }: {
	extra?: { key: string; content: ReactNode };
	doc: Fields; target?: Fields; node: FlowNode; catalogue: Catalogue; inputs: Fields; change: (bindings: Fields) => void; readOnly: boolean;
}) {
	const sources = availableSources(node, doc, catalogue);
	const bindings = record(node.value.with);
	const keys = [...new Set([...Object.keys(inputs), ...Object.keys(bindings)])];
	const lead = node.value.agent === "task.lead";
	const direct = new Map<string, string>();
	if (lead || (node.scope.lane === "parallel" && node.value.returns === "ReviewResult" &&
		record(doc.outputs).report === "PanelReport" && record(doc.inputs).pr === "PullRequest")) {
		direct.set("brief", "$in.prompt");
		direct.set("files", "$in.files");
		if (!lead) {
			direct.set("pr", "$in.pr");
			direct.set("spec", "$in.spec");
		}
	}
	return <>
		{!keys.length && <p>No inputs declared.</p>}
		{keys.map(name => <Binding key={name} lead={lead} fixed={direct.get(name)} extra={extra?.key === name && extra.content} name={name} type={inputs[name]} value={bindings[name]} doc={target}
			sources={sources} readOnly={readOnly} change={value => {
				const next = { ...bindings };
				if (value === undefined) delete next[name];
				else next[name] = value;
				change(next);
			}} />)}
	</>;
}
