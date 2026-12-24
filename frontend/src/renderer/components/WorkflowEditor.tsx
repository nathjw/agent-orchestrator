import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { AgentModelField } from "./settings/ProjectAgentRoleControls";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { Button } from "./ui/button";
import { Copy } from "./app-icons";
import {
	draftKey, newWorkflow, rememberDraft, workflowName,
	type Catalogue, type Definition, type WorkflowDocument,
} from "../lib/workflow-definitions";

type Schema = components["schemas"];
type Fields = { [key: string]: Value };
type Value = string | number | boolean | Fields | Value[];
type Options = {
	readOnly: boolean;
	hostId: string;
	path: string;
	problem?: string;
	issues?: string[];
	calls: string[];
	roles: string[];
	localRoles: Fields;
	ports: Record<string, string>;
	outputs: Record<string, Fields>;
	schemas: Fields;
	contracts: Catalogue["contracts"];
	inputs: Record<string, Fields>;
	expected?: Fields;
};
const input = "max-w-full rounded border border-border bg-background px-2 py-1 min-w-0";
const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";
const templates: Record<string, Value> = {
	Agent: {
		id: "reader",
		agent: "specification-writer",
		session: "fresh",
		prompt: "Write the plan.",
		with: { brief: "$in.prompt", files: "$in.files", changes: "" },
		returns: "Artifact",
	},
	Action: { action: "ao.sendCI", with: { failure: "$event" } },
	Call: { id: "build", call: "ao.implementation@1", with: { prompt: "$in.prompt", files: "$in.files" } },
	Parallel: { id: "reports", parallel: [], join: "all" },
	Transform: { id: "data", transform: {} },
	Condition: { if: "$ctx.assign", then: [], else: [] },
	Wait: { id: "closed", wait: "ao.taskCompleted" },
	Decision: {
		id: "decision",
		human: "Approve this version?",
		with: { candidate: "" },
		choices: ["approve", "revise", "reject"],
		requireNotes: ["revise"],
	},
	Repeat: { repeat: 3, initial: {}, steps: [], next: {} },
	Emit: { emit: "ready", value: "$event" },
	End: { end: {} },
};
const expressions = {
	Equals: { eq: ["", ""] },
	All: { all: "" },
	Empty: { empty: "" },
	Flatten: { flatten: "" },
	Concat: { concat: ["", ""] },
};
const operations = [
	"agent",
	"action",
	"call",
	"parallel",
	"transform",
	"if",
	"wait",
	"human",
	"repeat",
	"emit",
	"end",
	"event",
];
const isRecord = (v: Value | undefined): v is Fields => !!v && typeof v === "object" && !Array.isArray(v);
function bindings(node: Fields, options: Options) {
	const result: Record<string, string> = {};
	if (node.id) {
		const branch = Array.isArray(node.parallel) ? node.parallel[0] : undefined;
		result["$" + node.id] = String(
			node.returns ??
				node.call ??
				options.contracts.find((c) => c.name === (node.action ?? node.wait))?.result ??
				node.action ??
				node.wait ??
				(node.human ? "Decision" : isRecord(branch) ? String(branch.returns ?? "Record") + "[]" : "Record"),
		);
		if (isRecord(node.transform))
			for (const k of Object.keys(node.transform)) result["$" + node.id + "." + k] = "Field";
		if (node.human)
			for (const k of ["choice", "notes", "actor", "evidence"]) result["$" + node.id + "." + k] = "Text";
		const fields = options.outputs[String(node.call)];
		if (fields) for (const [key, t] of Object.entries(fields)) result["$" + node.id + "." + key] = String(t);
		const schema = options.schemas[String(isRecord(branch) ? branch.returns : result["$" + node.id])];
		if (isRecord(schema))
			for (const [k, t] of Object.entries(schema))
				result["$" + node.id + (branch ? "[]." : ".") + k] = String(t);
	}
	return result;
}
function Add({
	label,
	items,
	onAdd,
}: {
	label: string;
	items: Record<string, Value>;
	onAdd: (v: Value) => void;
}) {
	return (
		<select
			aria-label={label}
			className={input}
			value=""
			onChange={(e) => onAdd(structuredClone(items[e.target.value]))}
		>
			<option value="" disabled>
				{label}
			</option>
			{Object.keys(items).map((k) => (
				<option key={k}>{k}</option>
			))}
		</select>
	);
}

function sameRecord(a: Value | undefined, b: Value | undefined) {
	if (!isRecord(a) || !isRecord(b)) return false;
	const shape = (record: Fields) =>
		JSON.stringify(Object.entries(record).sort(([left], [right]) => left.localeCompare(right)));
	return shape(a) === shape(b);
}

function compatible(type: string, expected: string, schemas: Fields) {
	if (sameRecord(schemas[type], schemas[expected.replace(/\?$/, "")])) return true;
	return !expected || type === "State" || type === "Field" || type === expected || type + "?" === expected;
}
function describe(fields?: Fields) {
	return Object.entries(fields ?? {})
		.map(([key, t]) => key + " · " + String(t))
		.join(", ");
}

function Field({
	name,
	value,
	options,
	change,
}: {
	name: string;
	value: Value;
	options: Options;
	change: (next: Value) => void;
}) {
	const list = useId();
	const [key, setKey] = useState("");
	if (Array.isArray(value)) {
		const steps = ["steps", "parallel", "then", "else"].includes(name);
		const ports = { ...options.ports };
		return (
			<div className="space-y-2">
				{value.map((v, i) => {
					const scope = { ...options, path: options.path + "." + i, ports: { ...ports } };
					if (isRecord(v) && name !== "parallel") Object.assign(ports, bindings(v, options));
					const op = isRecord(v) ? operations.find((k) => k in v) : undefined;
					const update = (next: Value) => change(value.map((old, j) => (i === j ? next : old)));
					const move = (j: number) => {
						const copy = value.slice();
						copy.splice(i, 1);
						copy.splice(j, 0, v);
						change(copy);
					};
					const row = <Field name={String(i + 1)} value={v} options={scope} change={update} />;
					return (
						<div className="flex flex-wrap items-start rounded border border-border p-2 [&>button]:size-6 [&>button]:rounded [&>button:hover]:bg-muted [&>button:disabled]:opacity-40" key={i}>
							<div className="min-w-0 flex-[1_1_12rem]">
								{op && isRecord(v) ? (
									<details
										open={
											options.problem?.includes(scope.path + ".") ||
											options.problem === scope.path ||
											undefined
										}
									>
										<summary className="cursor-pointer break-words">
											{i + 1}. {v.id ? String(v.id) + " · " : ""}
											{op}{" "}
											{typeof v[op] === "string"
												? String(v[op])
												: Array.isArray(v[op])
													? v[op].length + " branches"
													: ""}
											{isRecord(v.with) && (
												<span className="text-muted-foreground"> · {Object.keys(v.with).join(", ")}</span>
											)}
											{v.returns && " → " + v.returns}
										</summary>
										{typeof v.call === "string" && (
											<p className="py-1">
												{describe(options.inputs[String(v.call)])} →{" "}
												{describe(options.outputs[String(v.call)]) || "Choose a published revision"}
											</p>
										)}
										{Array.isArray(v.parallel) && (
											<p>All branches must return the same type. Join in the order shown.</p>
										)}
										{row}
									</details>
								) : (
									row
								)}
							</div>
							<button
								type="button"
								aria-label={"Move " + (i + 1) + " up"}
								disabled={!i}
								onClick={() => move(i - 1)}
							>
								↑
							</button>
							<button
								type="button"
								aria-label={"Move " + (i + 1) + " down"}
								disabled={i === value.length - 1}
								onClick={() => move(i + 1)}
							>
								↓
							</button>
							<button
								type="button"
								aria-label={"Remove " + (i + 1)}
								onClick={() => change(value.filter((_, j) => j !== i))}
							>
								×
							</button>
						</div>
					);
				})}
				{(name === "eq" || name === "concat") && (
					<Add label="Add expression" items={expressions} onAdd={(v) => change([...value, v])} />
				)}
				{steps ? (
					<Add label="Add step" items={templates} onAdd={(v) => change([...value, v])} />
				) : (
					<button
						type="button"
						className={button}
						onClick={() =>
							change([
								...value,
								name === "watch" ? { id: "handler", event: "ao.reviewBatch", steps: [] } : "",
							])
						}
					>
						{name === "watch" ? "Add handler" : "Add value"}
					</button>
				)}
			</div>
		);
	}
	if (isRecord(value)) {
		const agentRole = /^\$\.roles\.[^.]+$/.test(options.path);
		const contract = options.inputs[String(value.agent ?? value.call ?? value.action)];
		const child = { ...options, ports: { ...options.ports } };
		if (value.event)
			child.ports.$event =
				options.contracts.find((c) => c.name === value.event)?.result ?? String(value.event);
		const nextPorts = { ...child.ports };
		if (Array.isArray(value.steps) && isRecord(value.next)) {
			for (const n of value.steps) if (isRecord(n)) Object.assign(nextPorts, bindings(n, options));
		}
		if (isRecord(value.initial))
			for (const field of Object.keys(value.initial)) child.ports["$state." + field] = "State";
		return (
			<div className="space-y-2 border-l border-border pl-3 py-1">
				{agentRole && (
					<WorkflowAgentFields
						hostId={options.hostId}
						readOnly={options.readOnly}
						name={name}
						harness={String(value.harness ?? "")}
						model={String(value.model ?? "default")}
						effort={String(value.effort ?? "default")}
						onChange={(cfg) => change({ ...value, ...cfg })}
					/>
				)}
				{Object.entries(value)
					.filter(([k]) => !agentRole || !["harness", "model", "effort"].includes(k))
					.map(([k, v]) => (
						<div key={k}>
							<div className="flex items-center justify-between gap-2">
								<span className="text-muted-foreground">
									{k}
									{options.expected?.[k] != null && " · " + String(options.expected[k])}
								</span>
								<button
									type="button"
									aria-label={"Remove " + k}
									onClick={() => {
										const next = { ...value };
										delete next[k];
										change(next);
									}}
								>
									×
								</button>
							</div>
							<Field
								value={v}
								name={k}
								options={{
									...child,
									path: options.path + "." + k,
									ports: k === "next" ? { ...child.ports, ...nextPorts } : child.ports,
									expected:
										k === "with"
											? value.human
												? { candidate: "Artifact", previous: "Artifact?" }
												: contract
											: name === "with"
												? options.expected
												: undefined,
								}}
								change={(next) => {
									if (k === "call" && typeof next === "string" && options.calls.includes(next)) {
										const prior = isRecord(value.with) ? value.with : {};
										const ports: Fields = {};
										for (const [port, t] of Object.entries(options.inputs[next] ?? {})) {
											const ref = "$in." + port;
											if (prior[port] != null) ports[port] = prior[port];
											else if (options.ports[ref] && compatible(options.ports[ref], String(t), options.schemas))
												ports[port] = ref;
											else if (!String(t).endsWith("?")) ports[port] = "";
										}
										change({ ...value, call: next, with: ports });
										return;
									}
									const role = typeof next === "string" ? options.localRoles[next] : undefined;
									if (
										k === "agent" &&
										typeof next === "string" &&
										value.session === "fresh" &&
										isRecord(role) &&
										isRecord(role.inputs) &&
										typeof role.returns === "string"
									) {
										const prior = isRecord(value.with) ? value.with : {};
										const ports = Object.fromEntries(
											Object.keys(role.inputs).map((port) => [
												port,
												prior[port] ?? (options.ports["$in." + port] ? "$in." + port : ""),
											]),
										);
										change({ ...value, agent: next, with: ports, returns: role.returns });
									} else change({ ...value, [k]: next });
								}}
							/>
							{options.problem === options.path + "." + k && (
								<p role="alert" className="text-error">
									Check {k} against the declared contract.
								</p>
							)}
							{k === "harness" &&
								options.issues
									?.filter((issue) => issue.startsWith(name + "."))
									.map((issue) => <p key={issue}>{issue}</p>)}
						</div>
					))}
				{name === "with" &&
					Object.entries(options.expected ?? {})
						.filter(([port]) => !Object.hasOwn(value, port))
						.map(([port, t]) => (
							<button
								key={port}
								type="button"
								className={button}
								onClick={() => change({ ...value, [port]: "" })}
							>
								Bind {port} · {String(t)}
							</button>
						))}
				<details className="text-muted-foreground">
					<summary>More fields</summary>
					<div className="flex flex-wrap gap-2">
						<input
							className={input}
							value={key}
							aria-label={"New field in " + name}
							placeholder="Field name"
							onChange={(e) => setKey(e.target.value)}
						/>
						<Add
							label="Add field"
							items={{
								Text: "",
								Record: {},
								List: [],
								Number: 1,
								Boolean: true,
								Enum: { enum: ["option"] },
								...expressions,
							}}
							onAdd={(v) => {
								if (/^[a-zA-Z][\w-]*$/.test(key) && !Object.hasOwn(value, key)) {
									change({ ...value, [key]: v });
									setKey("");
								}
							}}
						/>
					</div>
				</details>
			</div>
		);
	}
	if (typeof value === "boolean")
		return (
			<input type="checkbox" aria-label={name} checked={value} onChange={(e) => change(e.target.checked)} />
		);
	if (
		!options.expected &&
		(name === "instructions" || (name === "prompt" && !String(value).startsWith("$") && value !== "Text"))
	)
		return (
			<textarea
				className={input + " w-full min-h-24"}
				aria-label={name}
				value={value}
				onChange={(e) => change(e.target.value)}
			/>
		);
	const choices =
		name === "returns"
			? ["Artifact", "Text", "Bool", "Int", ...Object.keys(options.schemas)]
			: name === "call"
				? options.calls
				: name === "agent"
					? options.roles
					: ["action", "event", "wait"].includes(name)
						? options.contracts
								.filter((c) => c.kind === (name === "wait" ? "event" : name))
								.map((c) => c.name)
						: undefined;
	const expected = String(options.expected?.[name] ?? "");
	const actual = options.ports[String(value)];
	const invalid =
		!!expected &&
		((String(value).startsWith("$") && (!actual || !compatible(actual, expected, options.schemas))) ||
			(!String(value).startsWith("$") && !["Text", "Int", "Bool"].includes(expected.replace(/\?$/, ""))));
	const choicesForInput = Object.entries(options.ports).filter(([, t]) => compatible(t, expected, options.schemas));
	return (
		<>
			<input
				className={input + " w-full"}
				list={list}
				aria-invalid={invalid}
				type={typeof value === "number" ? "number" : "text"}
				aria-label={name}
				value={value}
				onChange={(e) => change(typeof value === "number" ? Number(e.target.value) : e.target.value)}
			/>
			{invalid && (
				<p className="text-error">
					Bind {name} to {expected}. {actual && "Selected output is " + actual + "."}
				</p>
			)}
			{expected && (
				<select
					aria-label={"Bind " + name}
					className={input + " w-full"}
					value=""
					onChange={(e) => change(e.target.value)}
				>
					<option value="" disabled>
						Choose {expected}
					</option>
					{choicesForInput.map(([ref, type]) => (
						<option key={ref} value={ref}>
							{ref} · {type}
						</option>
					))}
				</select>
			)}
			<datalist id={list}>
				{choices
					? choices.map((k) => <option key={k} value={k} />)
					: choicesForInput.map(([k, t]) => (
							<option key={k} value={k}>
								{t}
							</option>
						))}
			</datalist>
		</>
	);
}

function panelCall(handler?: Fields) {
	if (!Array.isArray(handler?.steps)) return;
	return handler.steps.find((step): step is Fields => isRecord(step) && typeof step.call === "string");
}

function panelHandler(catalogue: Catalogue, panel: string): Fields {
	const handler = JSON.parse(catalogue.replacement) as Fields;
	const call = panelCall(handler);
	if (!call) return handler;
	call.call = panel;
	const selected = catalogue.definitions.find((d) => d.published && d.ref === panel);
	const doc = selected && parse(selected.document ?? selected.source);
	if (isRecord(doc?.roles) && Array.isArray(doc.steps)) {
		const group = doc.steps.find((step) => isRecord(step) && Array.isArray(step.parallel));
		if (isRecord(group) && Array.isArray(group.parallel)) {
			const roster = group.parallel.filter(isRecord).map((branch) => branch.agent);
			if (roster.every((role) => typeof role === "string")) call.roster = roster;
		}
	}
	return handler;
}

function parse(source: string): Fields | undefined {
	try {
		const d: Value = JSON.parse(source);
		return isRecord(d) ? d : undefined;
	} catch {
		return undefined;
	}
}
export function WorkflowEditor({
	hostId,
	projectId,
	catalogue,
	document: opened,
}: {
	hostId: string;
	projectId: string;
	catalogue: Catalogue;
	document: WorkflowDocument;
}) {
	const cache = useQueryClient();
	const draftsKey = draftKey(hostId, projectId);
	const initial = opened.definition;
	const [localId, setLocalId] = useState(() => opened.localId ?? crypto.randomUUID());
	const [base, setBase] = useState(opened.base ?? (opened.example ? undefined : initial.ref));
	const [example, setExample] = useState(!!opened.example);
	const [draft, setDraft] = useState(initial);
	const readOnly = draft.published || example;
	const revisionInput = useRef<HTMLInputElement>(null);
	const result = useRef<HTMLParagraphElement>(null);
	const validation = useRef<HTMLElement>(null);
	const [dirty, setDirty] = useState(!!opened.localId);
	const mounted = useRef(false);
	useLayoutEffect(() => {
		mounted.current = true;
		return () => { mounted.current = false; };
	}, []);
	const [doc, setDoc] = useState(() => parse(initial.document ?? initial.source));
	const [preview, setPreview] = useState<Schema["WorkflowPreview"]>();
	const [message, setMessage] = useState("");
	const [roleName, setRoleName] = useState("");
	const [panel, setPanel] = useState(() => String(panelCall(parse(catalogue.replacement))?.call ?? ""));
	const [yaml, setYaml] = useState(() => opened.yaml || !doc);
	const update = (d: Definition, next = parse(d.document ?? d.source), raw = yaml) => {
		if (readOnly) return;
		rememberDraft(cache, draftsKey, { definition: d, localId, base, yaml: raw });
		setDirty(true);
		setDoc(next);
		setDraft(d);
		setPreview(undefined);
		setMessage("");
	};
	const copy = () => {
		const local = cache.getQueryData<WorkflowDocument[]>(draftsKey) ?? [];
		const next = newWorkflow([
			...catalogue.definitions.map((d) => d.ref), ...local.map((item) => item.definition.ref),
		], draft);
		rememberDraft(cache, draftsKey, next);
		setLocalId(next.localId);
		requestAnimationFrame(() => revisionInput.current?.focus());
		setDirty(true);
		setBase(next.base);
		setExample(false);
		setDraft(next.definition);
		setDoc(parse(next.definition.source));
		setYaml(false);
		setMessage("");
		setPreview(undefined);
	};
	const edit = (next: Fields) => {
		const ref = String(next.id ?? "");
		const revision = ref === draft.ref ? draft.revision : 0;
		update({ ...draft, ref, revision, source: JSON.stringify(next), document: undefined }, next);
	};
	const original = catalogue.definitions.find((d) => d.ref === base);
	const defaults = parse(original?.document ?? original?.source ?? "");
	const activeRoles = new Set<string>();
	function collect(v: Value) {
		if (Array.isArray(v)) v.forEach(collect);
		else if (isRecord(v)) {
			if (typeof v.agent === "string") activeRoles.add(v.agent);
			Object.values(v).forEach(collect);
		}
	}
	if (doc) collect(doc);
	const presets = new Map(catalogue.presets.filter((p) => activeRoles.has(p.role)).map((p) => [p.role, p]));
	for (const saved of draft.presets ?? []) presets.set(saved.role, saved);
	// The gallery observes pending writes even if Back unmounts this editor.
	const { mutate: submit, isPending: busy } = useMutation({
		mutationKey: [...draftsKey, draft.ref],
		networkMode: "always",
		retry: false,
		mutationFn: async (operation: "validate" | "draft" | "publish" | "parse") => {
			const { data, error } = await clientForSessionHost(hostId).POST(
				"/api/v1/projects/{projectId}/workflows",
				{
					params: { path: { projectId } },
					body: {
						operation,
						base: catalogue.definitions.some((d) => d.ref === base) ? base : undefined,
						definition: { ...draft, document: undefined },
					},
				},
			);
			if (error || !data) throw apiErrorException(error);
			const saved = data.definition;
			const savedDoc = parse(saved.document ?? saved.source);
			if (operation === "draft" || operation === "publish") {
				// A later edit after leaving and reopening must survive a late save.
				cache.setQueryData<WorkflowDocument[]>(draftsKey, (current) =>
					current?.filter((item) => item.localId !== localId || item.definition.source !== draft.source ||
						JSON.stringify(item.definition.presets) !== JSON.stringify(draft.presets)),
				);
				setDirty(false);
				setBase(saved.ref);
				setDoc(savedDoc);
				setDraft(saved);
				setPreview(undefined);
				setMessage(operation === "draft" ? "Draft saved" : "Published. Select the revision to use it.");
			} else if (mounted.current) {
				if (!readOnly) update(saved, savedDoc, false);
				setYaml(false);
				if (operation === "validate") setPreview(data);
			}
		},
		onError: (error) => setMessage(error.message),
		onSettled: async (_, _error, operation) => {
			if (operation !== "draft" && operation !== "publish") return;
			const queryKey = ["workflow-catalogue", hostId, projectId];
			// Invalidation only refetches active catalogues. On return to another
			// project, wait for fresh data before offering its draft revisions.
			cache.removeQueries({ queryKey, type: "inactive" });
			await cache.invalidateQueries({ queryKey });
		},
	});
	useLayoutEffect(() => {
		if (busy) return;
		if (message) result.current?.focus();
		else if (preview) validation.current?.focus();
	}, [busy, message, preview]);
	const options: Options = {
		readOnly,
		hostId,
		path: "$",
		problem: message.match(/\$[.\w-]+/)?.[0],
		issues: preview?.issues,
		contracts: catalogue.contracts ?? [],
		inputs: Object.fromEntries((catalogue.contracts ?? []).map((c) => [c.name, c.inputs ?? {}])),
		outputs: {},
		schemas: { ...catalogue.records, ...(isRecord(doc?.types) ? doc.types : {}) },
		calls: catalogue.definitions.filter((d) => d.published).map((d) => d.ref),
		roles: ["task.lead", ...catalogue.presets.map((p) => p.role)],
		localRoles: isRecord(doc?.roles) ? doc.roles : {},
		ports: { "$ctx.assign": "Bool" },
	};
	for (const [name, role] of Object.entries(options.localRoles)) {
		options.roles.push(name);
		if (isRecord(role) && isRecord(role.inputs)) options.inputs[name] = role.inputs;
	}
	for (const d of catalogue.definitions) {
		const call = parse(d.document ?? d.source);
		const outputs = call?.outputs;
		if (d.published && isRecord(call?.inputs)) {
			const types = call.types;
			options.inputs[d.ref] = Object.fromEntries(
				Object.entries(call.inputs).map(([key, t]) => {
					if (isRecord(types) && typeof t === "string" && isRecord(types[t])) {
						const alias = Object.keys(options.schemas).find((name) => sameRecord(options.schemas[name], types[t]));
						if (alias) return [key, alias];
					}
					return [key, t];
				}),
			);
		}
		if (d.published && isRecord(outputs)) options.outputs[d.ref] = outputs;
	}
	if (isRecord(doc?.inputs))
		for (const [k, v] of Object.entries(doc.inputs)) options.ports["$in." + k] = String(v);
	return (
		<section aria-label="Workflow editor" className="flex min-h-0 flex-1 flex-col text-sm [overflow-wrap:anywhere]">
			<header className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3">
				<div className="mr-auto min-w-0">
					<h2 className="font-semibold">{workflowName(draft.ref)}</h2>
					<p className="text-xs text-muted-foreground">
						{draft.ref} · {example ? "Example" : draft.published ? "Published" : dirty ? "Unsaved" : "Draft"}
						{readOnly && " · Read-only"}
					</p>
				</div>
				<Button size="sm" variant="outline" disabled={busy || (!doc && readOnly)}
					onClick={() => yaml && !doc ? submit("parse") : setYaml(!yaml)}>
					{yaml ? "Rows" : "YAML"}
				</Button>
				{readOnly ? (
					<Button size="sm" disabled={busy || !doc} onClick={copy}><Copy />Make a copy</Button>
				) : (
					<Button size="sm" variant="outline" disabled={busy} onClick={() => submit("draft")}>Save draft</Button>
				)}
				<Button size="sm" variant="outline" disabled={busy} onClick={() => submit("validate")}>
					Validate and preview
				</Button>
				{!readOnly && (
					<Button size="sm" disabled={busy || !preview} onClick={() => submit("publish")}>Publish</Button>
				)}
			</header>
			<div className="min-h-0 overflow-auto p-4">
				<div className="mx-auto max-w-5xl space-y-3">
					{message && <p ref={result} tabIndex={-1} role="status" className="rounded-md bg-muted p-2">{message}</p>}
					{yaml && !readOnly && (
						<p className="text-muted-foreground">Validation normalises YAML and removes comments.</p>
					)}
					{base === "ao.implementation@1" && (
						<p className="text-muted-foreground">
							For a panel, publish the review-panel and specification examples first. Copy this workflow and
							replace native review under While running. In Design first, point build at your published copy
							and bind plan to $design.spec.
						</p>
					)}
					<fieldset className="min-w-0 space-y-3 data-[readonly=true]:[&_button]:hidden data-[readonly=true]:[&_select]:hidden" data-readonly={readOnly} disabled={busy || readOnly}>
						{yaml || !doc ? (
							<textarea
								aria-label="Workflow YAML"
								className={input + " w-full min-h-80 h-[55vh] font-mono"}
								value={draft.source}
								onChange={(e) => update({ ...draft, source: e.target.value, document: undefined }, undefined)}
							/>
						) : (
							<>
								<label>
									Revision{" "}
									<input
										className={input}
										ref={revisionInput}
										value={draft.ref}
										onChange={(e) => edit({ ...doc, id: e.target.value })}
									/>
								</label>
								{[
									"inputs",
									"outputs",
									"signals",
									"types",
									"validate",
									"roles",
									"steps",
									"watch",
								].map((k) => (
									<details key={k} open={k === "steps" || options.problem?.startsWith("$." + k) || undefined}>
										<summary className="cursor-pointer font-medium">
											{k === "watch"
												? "While running"
												: k === "steps"
													? "Steps"
													: k === "roles"
														? "Custom fresh roles"
														: k}
										</summary>
										{k === "roles" && (
											<div className="space-y-2 py-2">
												<p>
													Define records under types. Use Type[] for lists and Type? for optional fields. Each
													agent starts a new conversation and shares the task worktree.
												</p>
												<input
													aria-label="Role name"
													placeholder="Role name"
													className={input}
													value={roleName}
													onChange={(e) => setRoleName(e.target.value)}
												/>
												<button
													className={button}
													type="button"
													disabled={
														!/^[a-zA-Z][\w-]{0,79}$/.test(roleName) || options.roles.includes(roleName)
													}
													onClick={() => {
														edit({
															...doc,
															roles: {
																...options.localRoles,
																[roleName]: {
																	harness: "deepseek-harness",
																	model: "default",
																	effort: "default",
																	instructions: "Write a concise assessment.",
																	inputs: { prompt: "Text", files: "Artifact[]" },
																	returns: "Artifact",
																},
															},
														});
														setRoleName("");
													}}
												>
													Add fresh role
												</button>
											</div>
										)}
										{k === "watch" &&
											Array.isArray(doc.watch) &&
											doc.watch.some((h) => isRecord(h) && h.event === "ao.reviewBatch") && (
												<div className="flex flex-wrap items-center gap-2 py-2">
													<label>
														Review workflow{" "}
														<select
															aria-label="Review workflow"
															className={input}
															value={panel}
															onChange={(e) => setPanel(e.target.value)}
														>
															{Array.from(
																new Set([
																	panel,
																	...options.calls.filter(
																		(ref) => options.outputs[ref]?.report === "PanelReport",
																	),
																]),
															).map((ref) => (
																<option key={ref} value={ref}>
																	{ref}
																	{!options.calls.includes(ref) && " · publish first"}
																</option>
															))}
														</select>
													</label>
													<button
														className={button}
														type="button"
														onClick={() =>
															edit({
																...doc,
																inputs: { ...(isRecord(doc.inputs) ? doc.inputs : {}), plan: "Artifact" },
																watch: (doc.watch as Value[]).map((h) =>
																	isRecord(h) && h.event === "ao.reviewBatch"
																		? panelHandler(catalogue, panel)
																		: h,
																),
															})
														}
													>
														Replace native review with panel
													</button>
												</div>
											)}
										<Field
											name={k}
											value={doc[k] ?? (k === "steps" || k === "watch" ? [] : {})}
											options={{ ...options, path: "$." + k }}
											change={(v) => {
												const next = { ...doc, [k]: v };
												if (k === "watch" && Array.isArray(v) && !v.length) delete next.watch;
												edit(next);
											}}
										/>
									</details>
								))}
								<details>
									<summary>Task agent presets</summary>
									{Array.from(presets.entries())
										.map(([name, role]) => {
											return (
												<details className="p-2" key={name}>
													<summary>
														{name} · {role.model}
														{preview?.issues?.some((issue) => issue.startsWith(name + ".")) &&
															" · unavailable"}
													</summary>
													<button
														type="button"
														className={button}
														onClick={() =>
															update(
																{ ...draft, presets: draft.presets?.filter((r) => r.role !== name) },
																doc,
															)
														}
													>
														Reset preset
													</button>
													<WorkflowAgentFields
														hostId={hostId}
														readOnly={readOnly}
														name={name}
														harness={role.harness}
														model={role.model}
														effort={role.effort}
														onChange={(cfg) =>
															update(
																{
																	...draft,
																	presets: [
																		...(draft.presets?.filter((r) => r.role !== name) ?? []),
																		{ ...role, ...cfg },
																	],
																},
																doc,
															)
														}
													/>
													{(["instructions"] as const).map((k) => (
														<label className="block" key={k}>
															{k}
															<input
																className={input + " w-full"}
																value={role[k]}
																onChange={(e) =>
																	update(
																		{
																			...draft,
																			presets: [
																				...(draft.presets?.filter((r) => r.role !== name) ?? []),
																				{ ...role, [k]: e.target.value },
																			],
																		},
																		doc,
																	)
																}
															/>
														</label>
													))}
												</details>
											);
										})}
								</details>
							</>
						)}
					</fieldset>
					{preview?.issues?.map((issue) => (
						<p key={issue} role="alert" className="text-error">
							{issue}
						</p>
					))}
					{preview && (
						<section ref={validation} tabIndex={-1} className="space-y-1 break-words border-t border-border p-2">
							<h3>Preview · {preview.definition.taskType ?? "Callable only"}</h3>
							<p>Changed fields · {preview.changes?.join(", ") || "None"}</p>
							{preview.changes?.map((k) => (
								<details key={k}>
									<summary>{k}</summary>
									<div className="grid grid-cols-2 gap-2">
										<pre className="overflow-auto max-h-56">
											{JSON.stringify(k === "presets" ? original?.presets : defaults?.[k], null, 2)}
										</pre>
										<pre className="overflow-auto max-h-56">
											{JSON.stringify(k === "presets" ? draft.presets : doc?.[k], null, 2)}
										</pre>
									</div>
								</details>
							))}
							{preview.bindings?.map((b, i) => <p key={i}>{b}</p>)}
							{preview.definition.taskType === "implementation" && (
								<p>
									The lead keeps the task’s permissions. Review publication and merge still require the saved
									policy and current access.
								</p>
							)}
							{preview.definition.taskType && (
								<p>
									{preview.definition.taskType === "planning"
										? "Lane release requires explicit acceptance."
										: "Lane release requires readiness or confirmed merge under Auto Merge."}
								</p>
							)}
							{preview.workflowPublisher && <p>GitHub publisher · @{preview.workflowPublisher.login} · COMMENT review</p>}
							{preview.panelRoles && <p>Required reviewers in order · {preview.panelRoles.join(" → ")}. Check the roster and GitHub account when selecting this workflow for a task.</p>}
							{preview.actions?.includes("ao.submitReview") && (
								<p>
									Agents share the checkout and have separate conversations. AO publishes one combined comment review through the approved GitHub account. Each pass can start{" "}
									{preview.panelRoles?.length} task agents, plus permitted retries.
								</p>
							)}
							{!!preview.readers?.length && (
								<p>
									Each agent shares the task worktree and uses its usual tools. Reported USD counts toward
									task and group limits when enabled for the harness.
								</p>
							)}
							<p>
								{preview.maxTurns} initial turns at most · {preview.width} parallel branches{" "}
								{preview.reactive && "· Event handlers can run repeatedly"}
							</p>
							<p>{preview.calls?.join(" · ")}</p>
							<p>{preview.actions?.join(" · ")}</p>
							{preview.readers?.map((r) => (
								<details key={r.role}>
									<summary className="cursor-pointer">
										{r.role} · {r.harness} · {r.model} · {r.effort}
									</summary>
									<p className="whitespace-pre-wrap">{r.instructions}</p>
									{preview.readerContracts
										?.filter((c) => c.role === r.role)
										.map((c) => (
											<div key={c.role}>
												<p>
													{Object.entries(c.inputs ?? {})
														.map(([k, t]) => k + " · " + t)
														.join(", ")}{" "}
													→ {c.returns}
												</p>
												<p className="font-mono text-xs">{c.output}</p>
											</div>
										))}
								</details>
							))}
						</section>
					)}
				</div>
			</div>
		</section>
	);
}

type AgentChoice = { harness: string; model: string; effort: string };
function WorkflowAgentFields({
	readOnly,
	hostId,
	name,
	harness,
	model,
	effort,
	onChange,
}: AgentChoice & { readOnly: boolean; hostId: string; name: string; onChange: (value: AgentChoice) => void }) {
	const agents = useAgentReadinessQuery(!readOnly, hostId);
	const id = useId();
	// The task picker reports model and effort synchronously in one event.
	// Compose both edits before React renders the updated document.
	const choice = useRef({ harness, model, effort });
	useLayoutEffect(() => {
		choice.current = { harness, model, effort };
	}, [harness, model, effort]);
	if (readOnly) {
		return (
			<div className="flex flex-wrap gap-x-4 gap-y-1 py-1">
				<span>Harness · {harness || "default"}</span>
				<span>Model · {model || "default"}</span>
				<span>Effort · {effort || "default"}</span>
			</div>
		);
	}
	function updateChoice(patch: Partial<AgentChoice>) {
		choice.current = { ...choice.current, ...patch };
		onChange(choice.current);
	}
	return (
		<div className="flex flex-wrap items-center gap-2">
			<RequiredAgentField
				id={id}
				label={name + " harness"}
				placeholder="Select agent"
				variant="settings-control"
				value={harness}
				hostId={hostId}
				agents={agents.data?.agents.filter(isLaunchableAgent)}
				disabled={!agents.data}
				onChange={(next) => updateChoice({ harness: next, model: "default", effort: "default" })}
			/>
			{harness && (
				<AgentModelField
					role="worker"
					roleLabel={name}
					variant="task"
					agentId={harness}
					hostId={hostId}
					model={model === "default" ? "" : model}
					mode=""
					effort={effort === "default" ? "" : effort}
					keepDefaultSelection
					onModelChange={(next) => updateChoice({ model: next || "default", effort: "default" })}
					onModeChange={() => {}}
					onEffortChange={(next) => updateChoice({ effort: next || "default" })}
					onPresetDefault={() => {}}
					onValidityChange={() => {}}
				/>
			)}
		</div>
	);
}
