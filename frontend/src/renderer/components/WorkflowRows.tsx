import { ContractFields, RecordTypes } from "./WorkflowContracts";
import { WorkflowRoles } from "./WorkflowRoles";
import { primitives, sameRecord } from "../lib/workflow-ports";
import { record } from "../lib/workflow-graph";
import { useState } from "react";
import type { Catalogue, Definition } from "../lib/workflow-definitions";
import { projection as parse, isRecord, type EditTarget, type Fields, type Value } from "../lib/workflow-session";
import type { FlowNode } from "../lib/workflow-graph";
import { replaceNode } from "../lib/workflow-edits";
import { bindings, button, input, Field, WorkflowAgentFields, type Options } from "./WorkflowField";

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

export type RowsProps = {
	node?: FlowNode;
	settings?: boolean;
	hostId: string;
	catalogue: Catalogue;
	doc: Fields;
	draft: Definition;
	edit: (doc: Fields, target?: EditTarget) => void;
	update: (draft: Definition) => void;
	readOnly: boolean;
	message: string;
	preview?: { issues?: string[] };
	selection: string;
	select: (path: string) => void;
};
export function WorkflowRows(props: RowsProps) {
	const {
		hostId, catalogue, doc, draft, edit, update, readOnly, message, preview, selection, select, node, settings,
	} = props;
	const [roleName, setRoleName] = useState("");
	const [panel, setPanel] = useState(() => String(panelCall(parse(catalogue.replacement))?.call ?? ""));
	const activeRoles = new Set<string>();
	function collect(v: Value) {
		if (Array.isArray(v)) v.forEach(collect);
		else if (isRecord(v)) {
			if (typeof v.agent === "string") activeRoles.add(v.agent);
			Object.values(v).forEach(collect);
		}
	}
	if (doc) collect(doc);
	const workflowTypes = [...new Set([...primitives, ...Object.keys(record(doc.types)), "Decision", "Receipt",
		...catalogue.contracts.filter(c => c.kind === "event" && !catalogue.records?.[c.result]).map(c => c.result)])];
	const presets = new Map(catalogue.presets.filter((p) => activeRoles.has(p.role)).map((p) => [p.role, p]));
	for (const saved of draft.presets ?? []) presets.set(saved.role, saved);
	const options: Options = {
		selection, select,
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
	if (node) {
		for (const step of node.available) {
			if (step.event) options.ports.$event = options.contracts.find(c => c.name === step.event)?.result ?? String(step.event);
			else if (isRecord(step.initial)) {
				for (const k of Object.keys(step.initial)) options.ports["$state." + k] = "State";
			} else Object.assign(options.ports, bindings(step, options));
		}
		return (
			<fieldset className="min-w-0 data-[readonly=true]:[&_button]:hidden data-[readonly=true]:[&_select]:hidden"
				data-readonly={readOnly} disabled={readOnly}>
				<Field name={node.kind} value={node.value} options={{ ...options, path: node.path, step: true }}
					change={value => {
						// The row stayed in place even if another anonymous sibling still
						// matches its old contents. Preserve the active inspector and caret.
						if (isRecord(value)) edit(replaceNode(doc, node, value), { selection, inPlace: true });
					}} />
			</fieldset>
		);
	}
	return (
		<fieldset className="min-w-0 space-y-3 data-[readonly=true]:[&_button]:hidden data-[readonly=true]:[&_select]:hidden" data-readonly={readOnly} disabled={readOnly}>
			{[
				"inputs",
				"outputs",
				"signals",
				"types",
				"validate",
				"roles",
				"steps",
				"watch",
			].filter(k => !settings || k !== "steps").map((k) => (
				<details key={k} open={(settings && k === "inputs") || k === "steps" || options.problem?.startsWith("$." + k) || selection.startsWith("$." + k + ".") || undefined}>
					<summary className="cursor-pointer font-medium">
						{k === "watch"
							? "While running"
							: k === "steps"
								? "Steps"
								: k === "roles"
									? "Custom fresh roles"
									: settings ? k === "types" ? "Record types" : k[0].toUpperCase() + k.slice(1) : k}
					</summary>
					{settings && (k === "inputs" || k === "outputs") ? (
						<ContractFields workflowTypes={workflowTypes} name={k === "inputs" ? "workflow input" : "workflow output"} doc={doc}
							fields={record(doc[k])} change={fields => edit({ ...doc, [k]: fields })} />
					) : settings && k === "types" ? <RecordTypes doc={doc} edit={edit} /> :
						settings && k === "roles" ? <WorkflowRoles {...props} /> : <>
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
												harness: "",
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
					</>}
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
												)
											}
										/>
									</label>
								))}
							</details>
						);
					})}
			</details>
		</fieldset>
	);
}
