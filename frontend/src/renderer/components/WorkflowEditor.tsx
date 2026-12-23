import { useId, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { Dialog, DialogContent, DialogTitle, DialogTrigger, DialogDescription } from "./ui/dialog";

type Schema = components["schemas"];
type Catalogue = Schema["ControllersWorkflowCatalogue"];
type Definition = Schema["WorkflowDefinition"];
type Fields = { [key: string]: Value };
type Value = string | number | boolean | Fields | Value[];
type Options = {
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
const input = "rounded border border-border bg-background px-2 py-1 min-w-0";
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
	Decision: { id: "decision", human: "Approve?", with: {}, choices: ["approve", "reject"] },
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
		const fields =
			options.outputs[String(node.call)] ??
			(node.action === "ao.reserveReview" ? { head: "Head", diff: "Artifact", source: "Snapshot" } : undefined);
		if (fields) for (const [key, t] of Object.entries(fields)) result["$" + node.id + "." + key] = String(t);
		const schema = options.schemas[String(isRecord(branch) ? branch.returns : node.returns)];
		if (isRecord(schema))
			for (const [k, t] of Object.entries(schema)) result["$" + node.id + (branch ? "[]." : ".") + k] = String(t);
	}
	return result;
}
function Add({ label, items, onAdd }: { label: string; items: Record<string, Value>; onAdd: (v: Value) => void }) {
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
					const scope = { ...options, ports: { ...ports } };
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
						<div className="flex items-start gap-1 rounded border border-border p-2" key={i}>
							<div className="min-w-0 flex-1">
								{op && isRecord(v) ? (
									<details>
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
							change([...value, name === "watch" ? { id: "handler", event: "ao.reviewBatch", steps: [] } : ""])
						}
					>
						{name === "watch" ? "Add handler" : "Add value"}
					</button>
				)}
			</div>
		);
	}
	if (isRecord(value)) {
		const child = { ...options, ports: { ...options.ports } };
		if (value.event)
			child.ports.$event = options.contracts.find((c) => c.name === value.event)?.result ?? String(value.event);
		const nextPorts = { ...child.ports };
		if (Array.isArray(value.steps) && isRecord(value.next)) {
			for (const n of value.steps) if (isRecord(n)) Object.assign(nextPorts, bindings(n, options));
		}
		if (isRecord(value.initial))
			for (const field of Object.keys(value.initial)) child.ports["$state." + field] = "State";
		return (
			<div className="space-y-2 border-l border-border pl-3 py-1">
				{Object.entries(value).map(([k, v]) => (
					<div key={k}>
						<div className="flex items-center justify-between gap-2">
							<span className="text-muted-foreground">{k}</span>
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
								ports: k === "next" ? { ...child.ports, ...nextPorts } : child.ports,
								expected:
									k === "with" ? options.inputs[String(value.agent ?? value.call ?? value.action)] : undefined,
							}}
							change={(next) => {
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
					</div>
				))}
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
			</div>
		);
	}
	if (typeof value === "boolean")
		return <input type="checkbox" aria-label={name} checked={value} onChange={(e) => change(e.target.checked)} />;
	if (name === "instructions" || (name === "prompt" && !String(value).startsWith("$") && value !== "Text"))
		return (
			<textarea
				className={input + " w-full"}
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
						? options.contracts.filter((c) => c.kind === (name === "wait" ? "event" : name)).map((c) => c.name)
						: undefined;
	const expected = String(options.expected?.[name] ?? "");
	return (
		<>
			<input
				className={input + " w-full"}
				list={list}
				type={typeof value === "number" ? "number" : "text"}
				aria-label={name}
				value={value}
				onChange={(e) => change(typeof value === "number" ? Number(e.target.value) : e.target.value)}
			/>
			<datalist id={list}>
				{choices
					? choices.map((k) => <option key={k} value={k} />)
					: Object.entries(options.ports)
							.filter(
								([, t]) => !expected || t === "State" || t === "Field" || t === expected || t + "?" === expected,
							)
							.map(([k, t]) => (
								<option key={k} value={k}>
									{t}
								</option>
							))}
			</datalist>
		</>
	);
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
	selected,
}: {
	hostId: string;
	projectId: string;
	catalogue: Catalogue;
	selected?: string;
}) {
	const cache = useQueryClient();
	const all = [...catalogue.definitions, ...catalogue.examples];
	const initial = all.find((d) => d.ref === selected) ?? all[0];
	const [base, setBase] = useState(initial.ref);
	const [example, setExample] = useState(catalogue.examples.includes(initial));
	const index = all.findIndex((d, i) => d.ref === base && i >= catalogue.definitions.length === example);
	const [draft, setDraft] = useState<Definition>(initial);
	const [doc, setDoc] = useState(() => parse(initial.document ?? initial.source));
	const [preview, setPreview] = useState<Schema["WorkflowPreview"]>();
	const [message, setMessage] = useState("");
	const [busy, setBusy] = useState(false);
	const [roleName, setRoleName] = useState("");
	const [yaml, setYaml] = useState(false);
	const update = (d: Definition, next = parse(d.document ?? d.source)) => {
		setDoc(next);
		setDraft(d);
		setPreview(undefined);
		setMessage("");
	};
	const edit = (next: Fields) => {
		const ref = String(next.id ?? "");
		const revision = ref === draft.ref ? draft.revision : 0;
		update({ ...draft, ref, revision, source: JSON.stringify(next), document: undefined }, next);
	};
	const load = (i: number) => {
		const d = all[i];
		setExample(i >= catalogue.definitions.length);
		setBase(d.ref);
		update(d);
		setYaml(!d.document);
	};
	const original = all.find((d) => d.ref === base);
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
	const submit = async (operation: "preview" | "draft" | "publish") => {
		setBusy(true);
		try {
			const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows", {
				params: { path: { projectId } },
				body: {
					operation,
					base: catalogue.definitions.some((d) => d.ref === base) ? base : undefined,
					definition: { ...draft, document: undefined },
				},
			});
			if (error || !data) throw apiErrorException(error);
			const saved = data.definition;
			update(saved, saved.document ? parse(saved.document) : doc);
			if (operation === "preview") {
				setPreview(data);
				setYaml(false);
			} else {
				setMessage(operation === "draft" ? "Draft saved" : "Published. Select the revision to use it.");
				await cache.invalidateQueries({ queryKey: ["workflow-catalogue", hostId, projectId] });
			}
		} catch (e) {
			setMessage(e instanceof Error ? e.message : String(e));
		} finally {
			setBusy(false);
		}
	};
	const options: Options = {
		contracts: catalogue.contracts ?? [],
		inputs: Object.fromEntries((catalogue.contracts ?? []).map((c) => [c.name, c.inputs ?? {}])),
		outputs: {},
		schemas: isRecord(doc?.types) ? doc.types : {},
		calls: catalogue.definitions.filter((d) => d.published).map((d) => d.ref),
		roles: ["task.lead", ...catalogue.presets.map((p) => p.role)],
		localRoles: isRecord(doc?.roles) ? doc.roles : {},
		ports: { "$ctx.assign": "Bool", "$ctx.source": "Snapshot" },
	};
	for (const [name, role] of Object.entries(options.localRoles)) {
		options.roles.push(name);
		if (isRecord(role) && isRecord(role.inputs)) options.inputs[name] = role.inputs;
	}
	for (const d of catalogue.definitions) {
		const call = parse(d.document ?? d.source);
		const outputs = call?.outputs;
		if (d.published && isRecord(call?.inputs)) options.inputs[d.ref] = call.inputs;
		if (d.published && isRecord(outputs)) options.outputs[d.ref] = outputs;
	}
	if (isRecord(doc?.inputs))
		for (const [k, v] of Object.entries(doc.inputs)) options.ports["$in." + k] = String(v);
	return (
		<Dialog>
			<DialogTrigger asChild>
				<button className="text-primary" type="button">
					Edit workflows
				</button>
			</DialogTrigger>
			<DialogContent className="max-w-3xl max-h-[90vh] text-sm" onKeyDown={(e) => e.stopPropagation()}>
				<DialogTitle>Project workflows</DialogTitle>
				<DialogDescription>Copy a revision or start from an example. Publishing starts no work.</DialogDescription>
				<fieldset disabled={busy} className="flex flex-wrap gap-2">
					<select
						className={input}
						aria-label="Definition"
						value={String(index)}
						onChange={(e) => load(Number(e.target.value))}
					>
						{index === -1 && (
							<option value="-1" disabled>
								New draft
							</option>
						)}
						{all.map((d, i) => (
							<option key={i} value={i}>
								{d.ref} {i >= catalogue.definitions.length ? "· example" : d.published ? "" : "· draft"}
							</option>
						))}
					</select>
					<button
						type="button"
						className={button}
						disabled={!doc}
						onClick={() => {
							if (doc) {
								const id = draft.ref.startsWith("ao.")
									? draft.ref.replace(/^ao\./, "team.")
									: draft.ref.replace(/@(\d+)$/, (_, n) => "@" + (Number(n) + 1));
								update({
									...draft,
									ref: id,
									published: false,
									revision: 0,
									source: JSON.stringify({ ...doc, id }),
									document: undefined,
								});
							}
						}}
					>
						Make a copy
					</button>
					<button
						type="button"
						className={button}
						onClick={() => {
							setExample(false);
							setBase("");
							update({
								ref: "team.new@1",
								revision: 0,
								published: false,
								source: JSON.stringify({
									apiVersion: "ao/v1",
									id: "team.new@1",
									inputs: { prompt: "Text", files: "Artifact[]" },
									outputs: {},
									steps: [],
								}),
							});
							setYaml(false);
						}}
					>
						New
					</button>
					<button
						type="button"
						className={button}
						onClick={() => (yaml && !doc ? submit("preview") : setYaml(!yaml))}
					>
						{yaml ? "Rows" : "YAML"}
					</button>
				</fieldset>
				<div className="min-h-0 overflow-auto space-y-3 pr-2">
					<fieldset className="space-y-3" disabled={busy || draft.published}>
						{yaml || !doc ? (
							<textarea
								aria-label="Workflow YAML"
								className={input + " w-full h-80 font-mono"}
								value={draft.source}
								onChange={(e) => update({ ...draft, source: e.target.value, document: undefined }, undefined)}
							/>
						) : (
							<>
								<label>
									Revision{" "}
									<input
										className={input}
										value={draft.ref}
										onChange={(e) => edit({ ...doc, id: e.target.value })}
									/>
								</label>
								{["inputs", "outputs", "signals", "types", "validate", "roles", "steps", "watch"].map((k) => (
									<details key={k} open={k === "steps"}>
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
													Define records under types. Use Type[] for lists and Type? for optional fields. Fresh
													readers receive only bound inputs and have no tools.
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
													disabled={!/^[a-zA-Z][\w-]{0,79}$/.test(roleName) || options.roles.includes(roleName)}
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
												<button
													className={button}
													type="button"
													onClick={() =>
														edit({
															...doc,
															inputs: { ...(isRecord(doc.inputs) ? doc.inputs : {}), plan: "Artifact" },
															watch: (doc.watch as Value[]).map((h) =>
																isRecord(h) && h.event === "ao.reviewBatch"
																	? JSON.parse(catalogue.replacement)
																	: h,
															),
														})
													}
												>
													Replace native review with panel
												</button>
											)}
										<Field
											name={k}
											value={doc[k] ?? (k === "steps" || k === "watch" ? [] : {})}
											options={options}
											change={(v) => {
												const next = { ...doc, [k]: v };
												if (k === "watch" && Array.isArray(v) && !v.length) delete next.watch;
												edit(next);
											}}
										/>
									</details>
								))}
								<details>
									<summary>Agent presets · fresh, selected inputs only</summary>
									{catalogue.presets
										.filter(
											(p) => activeRoles.has(p.role) || draft.presets?.some((saved) => p.role === saved.role),
										)
										.map((p) => {
											const role = draft.presets?.find((r) => r.role === p.role) ?? p;
											return (
												<details className="p-2" key={p.role}>
													<summary>
														{p.role} · {role.model}
													</summary>
													<button
														type="button"
														className={button}
														onClick={() =>
															update({ ...draft, presets: draft.presets?.filter((r) => r.role !== p.role) }, doc)
														}
													>
														Reset preset
													</button>
													{(["harness", "model", "effort", "instructions"] as const).map((k) => (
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
																				...(draft.presets?.filter((r) => r.role !== p.role) ?? []),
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
					{preview && (
						<section className="space-y-1 break-words border-t border-border pt-2">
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
							{preview.bindings?.map((b, i) => (
								<p key={i}>{b}</p>
							))}
							{preview.definition.taskType && (
								<p>
									{preview.definition.taskType === "planning"
										? "Lane release requires explicit acceptance."
										: "Lane release requires readiness or confirmed merge under Auto Merge."}
								</p>
							)}
							{preview.panelRoles && <p>Required reviewers in order · {preview.panelRoles.join(" → ")}</p>}
							{preview.actions?.includes("ao.submitReview") && (
								<p>Only the authorised primary can publish the combined review to GitHub.</p>
							)}
							{!!preview.readers?.length && (
								<p>
									Fresh readers use only the listed inputs. Reported USD counts toward task and group limits when
									enabled for the harness.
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
				{message && (
					<p role="status" className="break-words">
						{message}
					</p>
				)}
				<div className="flex gap-2 justify-end">
					<button
						className={button}
						type="button"
						disabled={busy || draft.published}
						onClick={() => submit("draft")}
					>
						Save draft
					</button>
					<button className={button} type="button" disabled={busy} onClick={() => submit("preview")}>
						Validate and preview
					</button>
					<button
						className={button}
						type="button"
						disabled={busy || draft.published || !preview}
						onClick={() => submit("publish")}
					>
						Publish
					</button>
				</div>
			</DialogContent>
		</Dialog>
	);
}
