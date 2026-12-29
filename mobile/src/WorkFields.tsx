import { effectiveWorkflow, implementationLabel, implementationRef, workflowLabel } from "../../packages/product-ui/src/workflow-default";
import { useLayoutEffect, useRef, type ReactNode } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { useFieldFocus, useView, type Scope } from "./Workspace";
import type { GroupCost } from "./client";
import type { SettingSection } from "./BriefEditor";
import { types } from "./discovery";
import { rolePolicy } from "./queuePolicy";
import { LaunchApproval } from "./LaunchApproval";
import type { LaunchPolicy } from "./launchPolicy";
import { MemorySwitch, type MemoryChoice } from "./LaunchMemories";
import { mergeHelp, SettingSwitch } from "./SettingSwitch";
import { automationKey, launchAutomation, outputs, purpose, requirements, selection, workflowName, type Brief, type Definition,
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

function useTextSelection<T extends HTMLInputElement | HTMLTextAreaElement>(scope: Scope, label: string) {
	const input = useRef<T>(null);
	const focus = useFieldFocus(scope, label);
	const [range, save] = useView<number[]>(scope, label + "-range", []);
	useLayoutEffect(() => {
		if (!focus.restore()) return;
		if (input.current) input.current.dataset.restoreFocus = "";
		input.current?.focus({ preventScroll: true });
		if (range.length) input.current?.setSelectionRange(range[0], range[1]);
	}, []);
	return { ref: input, onFocus: focus.capture, onSelect: () => {
		const field = input.current!;
		save([field.selectionStart ?? 0, field.selectionEnd ?? 0]);
	} };
}

export function TextField({ scope, label, value, change, maxLength, numeric, placeholder }: {
	scope: Scope; label: string; value: string; change: (text: string) => void; maxLength: number; numeric?: boolean; placeholder?: string;
}) {
	const selection = useTextSelection<HTMLInputElement>(scope, label);
	return <label data-anchor={label}>{label}
		<input autoComplete="off" {...selection} value={value} maxLength={maxLength}
			inputMode={numeric ? "numeric" : "text"} placeholder={placeholder ?? (numeric ? "Unlimited" : undefined)}
			onChange={e => change(e.target.value)} />
	</label>;
}

const label = (id: string) => id ? getAgentIdentity(id).label : "Not configured";

interface Controls {
	mode: "direct" | "queue";
	scope: Scope;
	settings: WorkSettings;
	options?: WorkOptions;
	memory?: MemoryChoice;
	policy?: LaunchPolicy;
	refresh?: () => void;
	change: (next: WorkSettings) => void;
}

export function WorkTitle({ scope, mode, title, rename }: Pick<Controls, "scope" | "mode"> & {
	title: string; rename: (title: string) => void;
}) {
	const direct = mode === "direct";
	const name = direct ? "Title · optional" : "Title";
	const selection = useTextSelection<HTMLTextAreaElement>(scope, name);
	return <textarea {...selection} autoComplete="off" aria-label={name} data-anchor={name} rows={1}
		placeholder={name} maxLength={direct ? 100 : 120} value={title}
		onKeyDown={e => { if (e.key === "Enter" && !e.nativeEvent.isComposing) e.preventDefault(); }}
		onChange={e => rename(e.target.value.replace(/[\r\n]+/g, " "))} />;
}

export function TaskFields({ mode, settings: s, change, options }: Controls) {
	const patch = (next: Partial<WorkSettings>) => change({ ...s, ...next });
	const selected = options && selection(s, options);
	return <>
		<div className="work-grid">
			<Choice label="Task type" value={s.taskType} rows={(options?.types ?? []).map(t => [t, types[t]])}
				change={taskType => patch({ taskType: taskType as WorkSettings["taskType"], workflowRef: "", output: "",
					...(mode === "direct" && { autoMerge: undefined }) })} />
			<Choice label="Workflow" wide value={effectiveWorkflow(s)} rows={[...(s.taskType === "implementation" ? [] : [["", "Default"] as [string, string]]),
				...(options?.workflows ?? []).filter(w => w.taskType === s.taskType)
					.map(w => [w.ref, w.ref === implementationRef ? implementationLabel : workflowName(w) + " · " + w.ref] as [string, string])]}
				change={workflowRef => patch({ workflowRef })} />
		</div>
		{selected?.workflow && <>
			{selected.workflow.ref !== implementationRef && <WorkflowInfo definition={selected.workflow} />}
			{mode === "queue" && <small>Workflow revision · {selected.workflow.revision}</small>}
		</>}
		<div className="work-grid">
			{s.taskType === "planning" && <Choice label="Expected output" value={s.output}
				rows={[["", "No preference"], ...(options?.outputs ?? []).map(o => [o, outputs[o]] as [string, string])]}
				change={output => patch({ output: output as WorkSettings["output"] })} />}
			<Choice label="Task group" value={s.group} rows={[["", "No group"],
				...(options?.groups ?? []).map(g => [g.id, g.name] as [string, string])]} change={group => patch({ group })} />
		</div>
	</>;
}

function memorySwitch({ settings, memory, change }: Controls) {
	return memory && <MemorySwitch choice={memory} enabled={settings.useMemories === true}
		change={useMemories => change({ ...settings, useMemories })} />;
}

type ProviderSettings = Pick<WorkSettings, "model" | "effort" | "account">;
export function ProviderFields({ settings: s, options, showAccount, model, patch, defaultModel }: {
	settings: ProviderSettings; options?: Pick<WorkOptions, "accounts" | "models">; showAccount: boolean;
	model?: WorkOptions["models"][number]; defaultModel?: string; patch: (next: Partial<ProviderSettings>) => void;
}) {
	const account = options?.accounts.find(a => a.default);
	return <>
		{showAccount && <Choice label="Account" wide value={s.account}
			rows={[["", account ? "Default · " + (account.email || account.id) : "Host default"],
				...(options?.accounts ?? []).map(a => [a.id, [a.email || a.id, a.orgName,
					!a.signedIn && (a.device && a.loggedIn ? "Default only" : "Sign in on Desktop")]
					.filter(Boolean).join(" · "), !a.signedIn] as [string, string, boolean])]}
			change={account => patch({ account })} />}
		<Choice label="Model" value={s.model} rows={[["", "Default · " + (defaultModel ||
			options?.models.find(m => m.isDefault)?.label || "Provider")],
			...(options?.models ?? []).map(m => [m.id, m.label || m.id, !!(m.unavailableReason || m.requiresVersion)] as [string, string, boolean])]}
			change={model => patch({ model, effort: "" })} />
		<Choice label="Effort" value={s.effort} rows={[["", "Default"],
			...(model?.efforts ?? []).map(e => [e, e] as [string, string])]} change={effort => patch({ effort })} />
	</>;
}

export function AgentFields(props: Controls & { children?: ReactNode }) {
	const { mode, scope, settings: s, change, options } = props;
	const patch = (next: Partial<WorkSettings>) => change({ ...s, ...next });
	const selected = options && selection(s, options);
	const { defaults } = options ?? {};
	return <div className="work-grid">
		<Choice label="Lead agent" wide value={s.worker}
			rows={[["", "Project · " + label(defaults?.defaultWorker ?? "")], ...(options?.agents ?? []).map(a =>
				[a.id, label(a.id) + (a.installation.state === "not_installed" ? " · Install on Desktop" : ""),
					a.installation.state === "not_installed"] as [string, string, boolean])]}
			change={worker => patch({ worker: worker as WorkSettings["worker"], model: "", effort: "", account: "" })} />
		<ProviderFields settings={s} patch={patch} options={options} showAccount={mode === "direct"}
			defaultModel={defaults?.config.model} model={selected?.model} />
		{mode === "direct" && props.policy && props.refresh && <LaunchApproval policy={props.policy} recipient="Lead agent"
			model={selected?.modelId || selected?.model?.id || s.model}
			change={approval => patch({ approval })} refresh={props.refresh} />}
		{props.children ?? memorySwitch(props)}
		<TextField scope={scope} label="Max cost · USD" numeric maxLength={12} value={s.budget} change={budget => patch({ budget })} />
	</div>;
}

const planningReview = <p>Planning results require acceptance. PR automation stays off.</p>;
const onOff = (enabled: boolean) => enabled ? "On" : "Off";
function automationSummary({ autoReview, autoMerge }: { autoReview: boolean; autoMerge: boolean }) {
	return <span className="automation-summary">Auto Review {onOff(autoReview)} · Auto Merge PRs {onOff(autoMerge)}</span>;
}

function LaunchReviewFields({ settings: s, options, change }: Controls) {
	if (s.taskType === "planning") return planningReview;
	if (!options) return <small>Connect to check project settings.</small>;
	const { defaults, eligibility } = options;
	const { autoReview, autoMerge } = launchAutomation(s, options);
	const published = !!selection(s, options).workflow;
	const reviewKey = automationKey(options, !autoReview, autoMerge);
	const mergeKey = automationKey(options, s.autoReview, !autoMerge);
	const inherited = s.autoReview === undefined;
	return <>
		<section data-anchor="Review">
			<SettingSwitch label="Auto Review" enabled={autoReview}
				help={inherited ? "Project default · " + onOff(defaults.autoReview) :
					"This task · " + onOff(autoReview) + " · Project default · " + onOff(defaults.autoReview)}
				disabled={!published || !reviewKey || !autoReview && eligibility?.implementationReview === false}
				change={autoReview => change({ ...s, autoReview })} />
			{!inherited && <button className="secondary" onClick={() => change({ ...s, autoReview: undefined })}>Use project default</button>}
			<ReviewerInfo options={options} autoReview={autoReview} />
		</section>
		<section>
			<SettingSwitch label="Auto Merge PRs" enabled={autoMerge} help={mergeHelp}
				disabled={!autoMerge && (!published || !mergeKey || eligibility?.autoMerge === false)}
				change={autoMerge => change({ ...s, autoMerge: autoMerge || undefined })} />
		</section>
		{(!reviewKey || !mergeKey) && <small>Update AO on the host to choose both PR settings for this task.</small>}
		{(!published || eligibility?.implementationReview === false || eligibility?.autoMerge === false) &&
			<small>Some PR settings are unavailable for this task or workflow.</small>}
	</>;
}

export function launchSections(props: Controls): SettingSection[] {
	const { settings: s, options } = props;
	const selected = options && selection(s, options);
	const defaults = options?.defaults;
	const implementation = s.taskType === "implementation";
	const model = selected?.model?.label || selected?.model?.id || selected?.modelId || s.model || "Provider default";
	return [
		{ name: "Task", summary: types[s.taskType],
			detail: [workflowLabel(s), selected?.workflow && requirements(selected.workflow),
				!implementation && (s.output ? outputs[s.output] : "No output preference"),
				selected?.group?.name || s.group || "No group"].filter(Boolean).join(" · "),
			fields: <TaskFields {...props} /> },
		{ name: "Agent", summary: label(s.worker || defaults?.worker || "") + " · " + model,
			detail: [selected?.effort || selected?.model?.defaultEffort || "Default effort", props.policy?.summary,
				"Memories " + (s.useMemories === true ? "On" : "Off"), s.budget ? "$" + s.budget + " USD" : "Unlimited"].filter(Boolean).join(" · "),
			inline: memorySwitch(props),
			fields: <AgentFields {...props} /> },
		{ name: "Reviewers", summary: "Review",
			detail: !implementation ? "Planning acceptance" : !options ? "Project settings" : automationSummary(launchAutomation(s, options)),
			fields: <LaunchReviewFields {...props} /> },
	];
}

export function WorkSummary({ policy, memory, attachments, brief, options, host, preview, groupCost, queuePolicy }: {
	policy?: LaunchPolicy; memory?: MemoryChoice; attachments?: ReactNode; brief: Brief; options: WorkOptions; host: string; preview?: Preview; groupCost?: GroupCost;
	queuePolicy?: { autoMerge: boolean; autoReview: boolean };
}) {
	const { settings: s, files } = brief;
	const { account, agent, model, modelId, effort, group, workflow } = selection(s, options);
	const { defaults } = options;
	const { autoReview, autoMerge } = queuePolicy ?? launchAutomation(s, options);
	return <section className="summary launch-summary">
		<h2>{brief.title.trim() || types[s.taskType] + " task"}</h2>
		<small>{host} · {options.project} · Chat</small>
		<p className="launch-brief" tabIndex={0} aria-label="Brief to send">{brief.prompt}</p>
		{files.length > 0 && <section><strong>Files to send to {options.project}</strong>
			{attachments ?? files.map((f, i) => <bdi key={i}>{f.name} · {f.bytes.toLocaleString()} bytes</bdi>)}</section>}
		<dl>
			<dt>Task</dt><dd>{types[s.taskType]}{group && " · " + group.name}</dd>
			<dt>Workflow</dt><dd>{workflowLabel(s)}{effectiveWorkflow(s) && !workflow && " · Unavailable"}</dd>
			{s.output && <><dt>Output</dt><dd>{outputs[s.output]}</dd></>}
			<dt>Lead</dt><dd>{label(defaults.worker)} · {account?.email || account?.id || agent?.authentication.account?.email || "Host account"}</dd>
			<dt>Model</dt><dd>{model?.label || model?.id || modelId || "Provider default"} · {effort || model?.defaultEffort || "Default effort"}</dd>
			{memory && <><dt>Memories</dt><dd>{s.useMemories === true ? "On" : "Off"} · {memory.note}</dd></>}
			<dt>Approval policy</dt><dd>{queuePolicy ? rolePolicy(defaults.worker, defaults.config.permissions).summary : policy?.summary || "Unconfirmed"}</dd>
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
			<strong>{queuePolicy ? "Auto Review " + (autoReview ? "on" : "off") + " · " + (autoMerge ? "Auto Merge on" : "Manual merge") :
				automationSummary({ autoReview, autoMerge })}</strong>
			<ReviewerInfo options={options} preview={preview} autoReview={autoReview} queued={!!queuePolicy} />
		</> : <>
			{planningReview}
			{queuePolicy && <ReviewerInfo options={options} autoReview={false} queued inactive />}
		</>}
	</section>;
}

function ReviewerInfo({ options, preview, autoReview, queued, inactive }: {
	queued?: boolean; inactive?: boolean;
	options: WorkOptions; preview?: Preview; autoReview: boolean;
}) {
	const { defaults } = options;
	return <>
		{!inactive && defaults.workersRequestReview && <p>The lead is instructed to request PR reviews.</p>}
		{(queued || autoReview || defaults.workersRequestReview) && defaults.reviewers.map((r, i) => {
			if (!r.harness) return null;
			const row = preview?.panel?.rows?.[i]?.current;
			return <p key={i}>{[i ? "Supporting reviewer " + i : "Primary reviewer", label(r.harness), row?.model || r.agentConfig?.model,
				row?.effort || r.agentConfig?.effort, row?.account || options.agents.find(a => a.id === r.harness)?.authentication.account?.email,
				queued && rolePolicy(r.harness, r.agentConfig?.permissions, true).summary, inactive && "Inactive"].filter(Boolean).join(" · ")}</p>;
		})}
	</>;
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
