import { templates } from "../lib/workflow-edits";
import { operations } from "../lib/workflow-graph";
import { useQuery } from "@tanstack/react-query";
import { agentModelsQueryOptions } from "../hooks/useAgentModelsQuery";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { AgentModelField } from "./settings/ProjectAgentRoleControls";
import { useId, useRef, useState } from "react";
import type { Catalogue } from "../lib/workflow-definitions";
import { isRecord, type Fields, type Value } from "../lib/workflow-session";

export type Options = {
	step?: boolean;
	selection: string;
	select: (path: string) => void;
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
export const input = "max-w-full rounded border border-border bg-background px-2 py-1 min-w-0";
export const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";
const expressions = {
	Equals: { eq: ["", ""] },
	All: { all: "" },
	Empty: { empty: "" },
	Flatten: { flatten: "" },
	Concat: { concat: ["", ""] },
};

export function bindings(node: Fields, options: Options) {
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

export function sameRecord(a: Value | undefined, b: Value | undefined) {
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

export function Field({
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
											options.selection === scope.path || options.selection.startsWith(scope.path + ".") ||
											undefined
										}
									>
										<summary className="cursor-pointer break-words" onClick={(event) => {
											event.preventDefault();
											const open = event.currentTarget.parentElement?.hasAttribute("open");
											options.select(open ? options.path : scope.path);
										}}>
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
		const child = { ...options, step: false, ports: { ...options.ports } };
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
					.filter(([k]) => !options.step || !["steps", "parallel", "then", "else", "join"].includes(k))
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
									disabled={options.step && (k === "id" || operations.some(op => op === k))}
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
								if (/^[a-zA-Z][\w-]*$/.test(key) && !Object.hasOwn(value, key) &&
									(!options.step || !["steps", "then", "else", "join", ...operations].includes(key))) {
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

type AgentChoice = { harness: string; model: string; effort: string };
export function WorkflowAgentFields({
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
	const offered = agents.data?.agents.filter(a => isLaunchableAgent(a) && a.effectiveReadiness !== "not_ready");
	const unavailable = harness && offered && !offered.some(a => a.id === harness);
	const catalog = useQuery(agentModelsQueryOptions(readOnly || unavailable ? "" : harness, hostId)).data;
	const modeOnly = catalog?.selectionMode === "mode";
	const missing = model && model !== "default" && catalog?.customModelEntry === "none" &&
		!catalog.models?.some(item => item.id === model);
	// TaskModelSelection reports model then effort synchronously for one
	// menu choice. Commit both values in the final callback for one Undo.
	const pendingModel = useRef<string | undefined>(undefined);
	if (readOnly) {
		return (
			<div className="flex flex-wrap gap-x-4 gap-y-1 py-1">
				<span>Harness · {harness || "default"}</span>
				<span>Model · {model || "default"}</span>
				<span>Effort · {effort || "default"}</span>
			</div>
		);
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
				agents={offered}
				disabled={!agents.data}
				onChange={(next) => next !== harness && onChange({ harness: next, model: "default", effort: "default" })}
			/>
			{agents.isLoading && <span>Loading harnesses…</span>}
			{agents.isError && <button type="button" className={button} onClick={() => agents.refetch()}>Harnesses unavailable · Retry</button>}
			{unavailable && <p className="text-error">{harness} unavailable. Check Host settings.</p>}
			{missing && <p className="text-error">{model} unavailable. Choose another model or use defaults.</p>}
			{modeOnly && <p>Native modes follow the harness default for workflow agents.</p>}
			{harness && !unavailable && !modeOnly && (
				<AgentModelField
					key={harness}
					role="worker"
					roleLabel={name}
					variant="task"
					agentId={harness}
					hostId={hostId}
					model={model === "default" ? "" : model}
					mode=""
					effort={effort === "default" ? "" : effort}
					keepDefaultSelection
					onModelChange={(next) => { pendingModel.current = next || "default"; }}
					onModeChange={() => {}}
					onEffortChange={(next) => {
						// Ignore tuning resets from catalogue refreshes. Only a
						// deliberate picker action starts a model/effort transaction.
						if (pendingModel.current === undefined) return;
						const selected = pendingModel.current;
						pendingModel.current = undefined;
						onChange({ harness, model: selected, effort: next || "default" });
					}}
					onPresetDefault={() => {}}
					onValidityChange={() => {}}
				/>
			)}
			{harness && <div className="flex w-full flex-wrap items-center justify-between gap-1 text-xs text-muted-foreground">
				<span>Model · {model || "unset"} / Effort · {effort || "unset"}</span>
				{(model !== "default" || effort !== "default") && <button type="button" className="underline"
					onClick={() => onChange({ harness, model: "default", effort: "default" })}>Use defaults</button>}
			</div>}
		</div>
	);
}
