import { useId, useRef, useState } from "react";
import { editableInput, inputListLimit, inputTransition } from "../lib/workflow-input";
import { dataType } from "../lib/workflow-language";
import { label, record } from "../lib/workflow-graph";
import { baseName, safeTypes, validName } from "../lib/workflow-ports";
import { inputType, isRecord, type Fields, type Value } from "../lib/workflow-session";
import { button, input } from "./WorkflowField";

export function NamedEntry({ name, taken, add, action }: { action?: string; name: string; taken: string[]; add: (key: string) => void }) {
	const [key, set] = useState("");
	const entry = useRef<HTMLInputElement>(null);
	const conflict = taken.includes(key);
	return <div className="flex flex-wrap items-center gap-2">
		<input ref={entry} className={input + " flex-1 basis-28"} aria-label={name + " name"} placeholder={name + " name"}
			value={key} onChange={e => set(e.target.value)} />
		<button type="button" className={button} disabled={!validName(key) || conflict}
			onClick={() => { entry.current?.focus(); add(key); set(""); }}>{action ?? "Add " + name}</button>
		{key && (conflict || !validName(key)) && <p className="w-full text-error">
			{conflict ? "Name already in use." : "Start with a letter. Use up to 80 letters, digits, underscores or hyphens."}
		</p>}
	</div>;
}

export function TypeChoice({ value, name, doc, result, change, workflowTypes }: {
	value: Value; name: string; doc: Fields; result?: boolean; workflowTypes?: string[]; change: (v: Value) => void;
}) {
	const types = workflowTypes ?? safeTypes(doc);
	const values = record(value).enum;
	const enumeration = Array.isArray(values);
	const base = enumeration ? "#enum" : baseName(String(value));
	const optional = String(value).endsWith("?");
	const list = String(value).replace(/\?$/, "").endsWith("[]");
	const suffix = enumeration ? "" : String(value).slice(base.length);
	const required = suffix.replace(/\?$/, "");
	return <div className="flex min-w-0 flex-wrap items-center gap-2">
		<select className={input + " flex-1"} aria-label={name + " type"} value={base}
			onChange={e => change(e.target.value === "#enum" ? { enum: ["option"] } : e.target.value + (result ? required : suffix))}>
			{!types.includes(base) && !enumeration && <option disabled value={base}>{base || "Choose type"}</option>}
			{types.map(t => <option key={t} value={t}>{dataType(t)}</option>)}
			{!result && <option value="#enum">Enum</option>}
		</select>
		{enumeration ? <div className="grid w-full gap-1">
			{values.map((v, i) => <div key={i} className="flex gap-2">
				<input className={input + " flex-1"} aria-label={name + " option " + (i + 1)} value={String(v)}
					onChange={e => change({ enum: values.map((old, j) => i === j ? e.target.value : old) })}/>
				<button type="button" aria-label={"Remove option " + (i + 1)} disabled={values.length === 1}
					onClick={() => change({ enum: values.filter((_, j) => j !== i) })}>×</button>
			</div>)}
			<button className={button} type="button" onClick={() => change({ enum: [...values, ""] })}>Add option</button>
		</div> : <>
			<label><input type="checkbox" aria-label={name + " list"} checked={list}
				onChange={e => {
					const next = e.target.checked ? required + "[]" : required.slice(0, -2);
					change(base + next + (optional && !next.endsWith("?") ? "?" : ""));
				}} /> List</label>
			{!result && <label><input type="checkbox" aria-label={name + " optional"} checked={optional}
				onChange={e => change(base + required + (e.target.checked ? "?" : ""))} /> Optional</label>}
		</>}
	</div>;
}

export function ContractFields({ doc, fields, change, name, workflowTypes, workflowInput, readOnly }: {
	doc: Fields; fields: Fields; change: (v: Fields) => void; name: string; workflowTypes?: string[]; workflowInput?: boolean; readOnly?: boolean;
}) {
	const [pending, setPending] = useState<{ doc: Fields; key: string; type: Value }>();
	const description = useId();
	const active = useRef<HTMLDivElement>(null);
	// The editor keys the inspector by scope, draft and selection. Within
	// that inspector a new projection (including undo) invalidates the choice.
	const current = pending?.doc === doc && !readOnly ? pending : undefined;
	if (pending && !current) setPending(undefined);

	function dismiss() {
		active.current?.querySelector("select")?.focus();
		setPending(undefined);
	}

	function field(key: string, value: Value) {
		function save(next: Value) {
			if (!readOnly) change({ ...fields, [key]: next });
		}
		if (!workflowInput) return <TypeChoice workflowTypes={workflowTypes} value={inputType(value)} name={key} doc={doc} change={save} />;
		if (!editableInput(value, workflowTypes ?? safeTypes(doc))) {
			return <p className="text-muted-foreground">Check this input in YAML.</p>;
		}
		const proposal = current?.key === key ? inputTransition(value, current.type) : undefined;
		return <div ref={proposal ? active : undefined}>
			<TypeChoice workflowTypes={workflowTypes} value={inputType(value)} name={key} doc={doc} change={type => {
				if (readOnly) return;
				const { next, removal } = inputTransition(value, type);
				if (removal) setPending({ doc, key, type });
				else if (next !== value) save(next);
			}} />
			<InputRule name={key} value={value} change={save} />
			{proposal?.removal && <div className="mt-2 space-y-2 rounded-lg bg-muted/60 p-2">
				<p role="alert" id={description}>
					Changing {key} to {isRecord(proposal.next) ? "Enum" : dataType(proposal.next)} {proposal.removal}
				</p>
				<div className="flex flex-wrap gap-2">
					<button type="button" className={button} aria-describedby={description} autoFocus onClick={dismiss}>Keep current type</button>
					<button type="button" className={button} aria-describedby={description} onClick={() => {
						dismiss();
						save(proposal.next);
					}}>Change type and remove rule</button>
				</div>
			</div>}
		</div>;
	}

	return <div className="space-y-3 py-2" onKeyDown={e => {
		if (current && e.key === "Escape" && !e.nativeEvent.isComposing) {
			e.preventDefault();
			e.stopPropagation();
			dismiss();
		}
	}}>
		{Object.entries(fields).map(([key, value]) => <div key={key}>
			<div className="flex items-center justify-between gap-2">
				<span>{key} · {dataType(value)}</span>
				<button type="button" className="px-2" aria-label={"Remove " + name + " " + key}
					onClick={() => { const next = { ...fields }; delete next[key]; change(next); }}>×</button>
			</div>
			{field(key, value)}
		</div>)}
		<NamedEntry name={name} taken={Object.keys(fields)} add={key => change({ ...fields, [key]: "Text" })} />
	</div>;
}

function InputRule({ name, value, change }: { name: string; value: Value; change: (value: Value) => void }) {
	const type = inputType(value);
	const rule = record(value);
	if (type === "Text") return <label className="mt-2 flex items-center gap-2">
		<input type="checkbox" aria-label={name + " must not be blank"} checked={rule.nonBlank === true}
			onChange={e => change(e.target.checked ? { type, nonBlank: true } : type)} /> Can’t be blank
	</label>;
	if (typeof type !== "string" || !type.endsWith("[]")) return null;
	const files = type === "Artifact[]";
	return <label className="mt-2 flex flex-wrap items-center gap-2">
		{files ? "Minimum files" : "Minimum items"}
		<select className={input} aria-label={name + (files ? " minimum files" : " minimum items")}
			value={String(rule.minItems ?? "")} onChange={e => change(e.target.value === "" ? type : { type, minItems: Number(e.target.value) })}>
			<option value="">Unspecified</option>
			{Array.from({ length: inputListLimit(type) + 1 }, (_, i) => <option key={i} value={i}>{i}</option>)}
		</select>
	</label>;
}

export function RecordTypes({ doc, edit }: { doc: Fields; edit: (d: Fields) => void }) {
	const types = record(doc.types);
	return <div className="space-y-2 py-2">
		<p>Records can be reused across inputs and results. Edit their rules under Validation rules.</p>
		{Object.entries(types).map(([key, fields]) => <details key={key}>
			<summary>{key} · {Object.keys(record(fields)).length} fields</summary>
			<ContractFields name="field" doc={doc} fields={record(fields)}
				change={next => edit({ ...doc, types: { ...types, [key]: next } })} />
			<button className={button} type="button" onClick={() => {
				const next = { ...types };
				delete next[key];
				edit({ ...doc, types: next });
			}}>Remove {key}</button>
		</details>)}
		<NamedEntry name="record" taken={[...Object.keys(types), ...safeTypes(doc), "Decision", "Receipt", "Settlement"]}
			add={key => edit({ ...doc, types: { ...types, [key]: {} } })} />
	</div>;
}

export function ResultShape({ doc, type, depth = 0 }: { doc: Fields; type: string; depth?: number }) {
	const [expanded, setExpanded] = useState<string>();
	const key = baseName(type);
	const fields = record(doc.types)[key];
	const rule = record(doc.validate)[key];
	if (depth > 8 || !isRecord(fields)) return type === "Artifact" ? <p>Return the file content. AO keeps the exact file.</p> : null;
	return <div className="space-y-1 border-l border-border pl-2">
		{Object.entries(fields).map(([name, t]) => {
			const title = label(name);
			const row = <span className="inline-flex max-w-full flex-wrap gap-x-2"><span>{title}</span>
				<span className="text-muted-foreground">{dataType(t)}</span></span>;
			return typeof t === "string" && isRecord(record(doc.types)[baseName(t)])
				? <details key={name} open={expanded === name}>
					<summary onClick={e => { e.preventDefault(); setExpanded(expanded === name ? undefined : name); }}>{row}</summary>
					{expanded === name && <ResultShape doc={doc} type={t} depth={depth + 1} />}
				</details>
				: <div key={name}>{row}</div>;
		})}
		{rule !== undefined && <details><summary>Validation rule</summary><code>{JSON.stringify(rule)}</code></details>}
	</div>;
}
