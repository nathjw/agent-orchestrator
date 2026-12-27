import { useLayoutEffect, useRef, type ReactNode } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { DraftField, useFieldFocus, useView, type Scope } from "./Workspace";
import type { GroupCost } from "./client";
import { types } from "./discovery";
import { outputs, purpose, requirements, selection, workflowName, type Brief, type Definition,
	type Preview, type WorkOptions, type WorkSettings } from "./workSettings";

export function WorkflowInfo({ definition }: { definition: Definition }) {
	return <section className="workflow-info">
		<strong>{workflowName(definition)}</strong>
		<code>{definition.ref}</code>
		<p>{purpose(definition)}</p>
		<small>{requirements(definition)}</small>
	</section>;
}

export function Choice({ label, value, change, rows, wide }: {
	label: string; value: string; change: (value: string) => void; rows: [string, string, boolean?][]; wide?: boolean;
}) {
	return <label className={wide ? "wide-choice" : undefined} data-anchor={label}>{label}
		<select aria-label={label} value={value} onChange={e => change(e.target.value)}>
			{!rows.some(([key]) => key === value) && <option value={value} disabled>{value} · Unavailable</option>}
			{rows.map(([key, name, disabled]) => <option key={key} value={key} disabled={disabled}>{name}</option>)}
		</select>
	</label>;
}

export function TextField({ scope, label, value, change, maxLength, numeric, placeholder }: {
	scope: Scope; label: string; value: string; change: (text: string) => void; maxLength: number; numeric?: boolean; placeholder?: string;
}) {
	const input = useRef<HTMLInputElement>(null);
	const focus = useFieldFocus(scope, label);
	const [range, save] = useView<number[]>(scope, label + "-range", []);
	useLayoutEffect(() => {
		if (!focus.restore()) return;
		if (input.current) input.current.dataset.restoreFocus = "";
		input.current?.focus({ preventScroll: true });
		if (range.length) input.current?.setSelectionRange(range[0], range[1]);
	}, []);
	return <label data-anchor={label}>{label}
		<input autoComplete="off" ref={input} value={value} onFocus={focus.capture} maxLength={maxLength}
			inputMode={numeric ? "numeric" : "text"} placeholder={placeholder ?? (numeric ? "Unlimited" : undefined)}
			onSelect={e => save([e.currentTarget.selectionStart ?? 0, e.currentTarget.selectionEnd ?? 0])}
			onChange={e => change(e.target.value)} />
	</label>;
}

const label = (id: string) => id ? getAgentIdentity(id).label : "Not configured";

// The owner supplies the file controls, persistence and action. A queue editor
// can render these fields without mounting a direct launch or its confirmation.
export function WorkFields({ mode, scope, settings: s, title, rename, change, options, children, original, extra, review, expanded, toggle }: {
	mode: "direct" | "queue"; scope: Scope; settings: WorkSettings; title: string; rename: (title: string) => void;
	change: (next: WorkSettings) => void; options?: WorkOptions; children: ReactNode; original?: string; extra?: ReactNode; review?: ReactNode; expanded?: boolean; toggle?: () => void;
}) {
	const patch = (next: Partial<WorkSettings>) => change({ ...s, ...next });
	const selected = options && selection(s, options);
	const { defaults } = options ?? {};
	const account = options?.accounts.find(a => a.default);
	const text = <>
		<TextField scope={scope} label={mode === "queue" ? "Title" : "Title · optional"} maxLength={mode === "queue" ? 120 : 100}
			value={title} change={rename} />
		<div data-anchor="brief"><DraftField scope={scope} label="Brief" original={original} /></div>
		{children}
	</>;
	const fields = <>
		<div className="work-grid">
			<Choice label="Task type" value={s.taskType} rows={(options?.types ?? []).map(t => [t, types[t]])}
				change={taskType => patch({ taskType: taskType as WorkSettings["taskType"], workflowRef: "", output: "" })} />
			<Choice label="Workflow" wide value={s.workflowRef} rows={[["", "Default"],
				...(options?.workflows ?? []).filter(w => w.taskType === s.taskType)
					.map(w => [w.ref, workflowName(w) + " · " + w.ref] as [string, string])]}
				change={workflowRef => patch({ workflowRef })} />
		</div>
		{selected?.workflow && <WorkflowInfo definition={selected.workflow} />}
		<div className="work-grid">
			{s.taskType === "planning" && <Choice label="Expected output" value={s.output}
				rows={[["", "No preference"], ...(options?.outputs ?? []).map(o => [o, outputs[o]] as [string, string])]}
				change={output => patch({ output: output as WorkSettings["output"] })} />}
			<Choice label="Task group" value={s.group} rows={[["", "No group"],
				...(options?.groups ?? []).map(g => [g.id, g.name] as [string, string])]} change={group => patch({ group })} />
		</div>
		{extra}
		{toggle ? <button className="secondary options-toggle" data-anchor="agent" aria-expanded={expanded} onClick={toggle}>
			{s.taskType === "planning" ? "Agent & budget" : "Agent, budget & review"}<span>{expanded ? "−" : "+"}</span></button> :
			<h2 data-anchor="agent">Agent &amp; budget</h2>}
		{(!toggle || expanded) && <><div className="work-grid">
			<Choice label="Lead agent" value={s.worker}
				rows={[["", "Project · " + label(defaults?.defaultWorker ?? "")], ...(options?.agents ?? []).map(a =>
					[a.id, label(a.id) + (a.installation.state === "not_installed" ? " · Install on Desktop" : ""),
						a.installation.state === "not_installed"] as [string, string, boolean])]}
				change={worker => patch({ worker: worker as WorkSettings["worker"], model: "", effort: "", account: "" })} />
			{mode === "direct" && <Choice label="Account" wide value={s.account}
				rows={[["", account ? "Default · " + (account.email || account.id) : "Host default"],
					...(options?.accounts ?? []).map(a => [a.id, [a.email || a.id, a.orgName,
						!a.signedIn && (a.device && a.loggedIn ? "Default only" : "Sign in on Desktop")]
						.filter(Boolean).join(" · "), !a.signedIn] as [string, string, boolean])]}
				change={account => patch({ account })} />}
			<Choice label="Model" value={s.model} rows={[["", "Default · " + (defaults?.config.model ||
				options?.models.find(m => m.isDefault)?.label || "Provider")],
				...(options?.models ?? []).map(m => [m.id, m.label || m.id, !!(m.unavailableReason || m.requiresVersion)] as [string, string, boolean])]}
				change={model => patch({ model, effort: "" })} />
			<Choice label="Effort" value={s.effort} rows={[["", "Default"],
				...(selected?.model?.efforts ?? []).map(e => [e, e] as [string, string])]} change={effort => patch({ effort })} />
			<TextField scope={scope} label="Max cost · USD" numeric maxLength={12} value={s.budget} change={budget => patch({ budget })} />
		</div>
		{review}</>}
		{mode === "direct" && s.taskType === "implementation" && defaults &&
			<p>Auto Review {defaults.autoReview ? "on" : "off"} · Manual merge</p>}
	</>;
	return mode === "queue" ? <><section className="work-fields">{text}</section><section className="work-fields">{fields}</section></> :
		<section className="work-fields">{text}{fields}</section>;
}

export function WorkSummary({ attachments, brief, options, host, preview, groupCost, autoMerge, autoReview, reviewers }: {
	attachments?: ReactNode; brief: Brief; options: WorkOptions; host: string; preview?: Preview; groupCost?: GroupCost; autoMerge: boolean; autoReview: boolean;
	reviewers: WorkOptions["defaults"]["reviewers"];
}) {
	const { settings: s, files } = brief;
	const { account, agent, model, modelId, effort, group, workflow } = selection(s, options);
	const { defaults } = options;
	return <section className="summary launch-summary">
		<h2>{brief.title.trim() || types[s.taskType] + " task"}</h2>
		<small>{host} · {options.project} · Chat</small>
		<p className="launch-brief" tabIndex={0} aria-label="Brief to send">{brief.prompt}</p>
		{files.length > 0 && <section><strong>Files to send to {options.project}</strong>
			{attachments ?? files.map((f, i) => <bdi key={i}>{f.name} · {f.bytes.toLocaleString()} bytes</bdi>)}</section>}
		<dl>
			<dt>Task</dt><dd>{types[s.taskType]}{group && " · " + group.name}</dd>
			{workflow ? <><dt>Workflow</dt><dd>{workflow.ref}</dd></> : <><dt>Workflow</dt><dd>Default</dd></>}
			{s.output && <><dt>Output</dt><dd>{outputs[s.output]}</dd></>}
			<dt>Lead</dt><dd>{label(defaults.worker)} · {account?.email || account?.id || agent?.authentication.account?.email || "Host account"}</dd>
			<dt>Model</dt><dd>{model?.label || model?.id || modelId || "Provider default"} · {effort || model?.defaultEffort || "Default effort"}</dd>
			<dt>Permissions</dt><dd>{defaults.config.permissions || "Host default"}</dd>
			<dt>Max cost</dt><dd>{s.budget ? "$" + s.budget + " USD" : "Unlimited"} · Whole task</dd>
			{groupCost?.maxCostUsd != null && <><dt>Group limit</dt><dd>${groupCost.maxCostUsd} USD · Shared</dd></>}
		</dl>
		{workflow && <p>{purpose(workflow)} {requirements(workflow)}</p>}
		{preview && <>
			<p>Up to {preview.maxTurns} initial agent turns. Later events can add work.</p>
			{!!preview.humanSteps?.length && <p>Requires a later human decision · {preview.humanSteps.join(", ")}</p>}
			{preview.readers?.map((r, i) => <p key={i}>{[r.role, label(r.harness), r.model, r.effort, r.account].filter(Boolean).join(" · ")}</p>)}
			{!!preview.actions?.length && <p>Possible actions · {[...new Set(preview.actions)].join(", ")}</p>}
		</>}
		{s.taskType === "implementation" ? <>
			<strong>Auto Review {autoReview ? "on" : "off"} · {autoMerge ? "Auto Merge on" : "Manual merge"}</strong>
			{defaults.workersRequestReview && <p>The lead is instructed to request PR reviews.</p>}
			{(autoReview || defaults.workersRequestReview) && reviewers.map((r, i) => {
				const row = preview?.panel?.rows?.[i]?.current;
				return <p key={i}>{[i ? "Supporting reviewer " + i : "Primary reviewer", label(r.harness), row?.model || r.agentConfig?.model,
					row?.effort || r.agentConfig?.effort, row?.account || options.agents.find(a => a.id === r.harness)?.authentication.account?.email].filter(Boolean).join(" · ")}</p>;
			})}
		</> : <p>Planning results require acceptance. PR automation stays off.</p>}
	</section>;
}

export function WorkReadiness({ issues, preview, checked, consent, disabled }: {
	issues: string[]; preview?: Preview; checked: boolean; disabled?: boolean; consent: (value: boolean) => void;
}) {
	const publisher = preview?.workflowPublisher;
	return <section>
		{issues.map((issue, i) => <p role="alert" key={i}>{issue}</p>)}
		{!issues.length && preview?.panel?.active && publisher && <label className="choice publisher">
			<input type="checkbox" checked={checked} disabled={disabled} onChange={e => consent(e.target.checked)} />
			Use @{publisher.login} (ID {publisher.id}) to post one combined GitHub COMMENT review for this task. It cannot grant PR approval.
		</label>}
	</section>;
}
