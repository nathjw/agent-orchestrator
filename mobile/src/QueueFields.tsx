import { ChevronDown } from "lucide-react";
import { workflowLabel } from "../../packages/product-ui/src/workflow-default";
import { useEffect, useReducer, useState } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { PlusIcon, XIcon } from "../../packages/product-ui/src/icons";
import type { PairedClient } from "./client";
import type { SettingSection } from "./BriefEditor";
import { types } from "./discovery";
import { modelLabels } from "./modelLabels";
import { leadMemories, type Item, type Queue } from "./queue";
import { cycleTargets, dependencyLabel, reviewerSources, updateFields, workFields, type QueueForm } from "./queueItemForm";
import { ReviewerFields } from "./ReviewerFields";
import { QueueApproval } from "./QueueApproval";
import { reviewerName, rolePolicy } from "./queuePolicy";
import { SettingSwitch } from "./SettingSwitch";
import { Sheet } from "./Surface";
import { AgentFields, Choice, TaskFields, TextField } from "./WorkFields";
import { useView, type Scope } from "./Workspace";
import { join, panelAccess, reviewersActive, roleDetails } from "./WorkFacts";
import { known, outputs, requirements, selection, type WorkOptions, type WorkSettings } from "./workSettings";

interface Fields {
	form: QueueForm;
	change: (patch: Partial<QueueForm>) => void;
}

// Both the lead settings and the reviewer pickers refresh catalogues. Keep the
// latest successful result for each harness in this editor, outside the form.
export function useReviewerModels(options?: WorkOptions) {
	const [byHarness, remember] = useReducer((previous, { agentId, models }: {
		agentId: string; models: WorkOptions["models"];
	}) => {
		const labels = modelLabels(models.map(m => ({ value: m.id, name: m.label, group: m.provider })));
		return new Map(previous).set(agentId, models.map((m, i) => ({ ...m, label: labels[i].name })));
	}, new Map<string, WorkOptions["models"]>());
	useEffect(() => {
		if (!options || options.agentError) return;
		const agentId = options.defaults.worker;
		if (options.agents.some(a => a.id === agentId && a.installation.state !== "not_installed"))
			remember({ agentId, models: options.models });
	}, [options]);
	return { byHarness, remember };
}

type ReviewerModels = ReturnType<typeof useReviewerModels>;

export function queueSections({ form, view, change, scope, item, options, client, switchTask, reviewerModels }: Fields & {
	reviewerModels?: ReviewerModels;
	scope: Scope; view: Queue; item?: Item; options?: WorkOptions; client?: PairedClient;
	switchTask: (type: WorkSettings["taskType"]) => void;
}): SettingSection[] {
	const q = form.settings;
	const settings = workFields(form);
	const selected = options && selection(settings, options);
	const panel = q.autoReview && selected?.workflow?.reviewPanel;
	const controls = { scope, settings, options, mode: "queue" as const, change: (next: WorkSettings) => {
		if (settings.taskType !== next.taskType && settings.workflowRef) switchTask(next.taskType);
		else change(updateFields(form, next));
	} };
	const harness = settings.worker || options?.defaults.worker || "";
	const savedPolicy = q.lead.agentConfig?.permissions;
	const leadValue = savedPolicy === undefined ? options?.defaults.config.permissions : savedPolicy;
	const reselect = form.leadPolicyFor !== undefined && form.leadPolicyFor !== harness;
	const lane = view.lanes.find(l => l.id === form.laneId);
	const ids = form.dependencyIds;
	const model = selected?.model?.label || selected?.model?.id || selected?.modelId || settings.model || "Default";
	return [
		{ name: "Lane", summary: lane?.name || form.laneId || "Choose lane",
			detail: [form.category.charAt(0).toUpperCase() + form.category.slice(1), form.parallelisable ? "Parallelisable" : "Serial",
				lane?.paused && "Paused"].filter(Boolean).join(" · "),
			fields: <>
				<Choice label="Lane" value={form.laneId} rows={view.lanes.map(l => [l.id, l.name + (l.paused ? " · Paused" : "")])}
					change={laneId => change({ laneId })} />
				<Choice label="Category" value={form.category} rows={[["feature", "Feature"], ["bug", "Bug"], ["chore", "Chore"], ["other", "Other"]]}
					change={category => change({ category: category as QueueForm["category"] })} />
				<label className="choice"><input type="checkbox" checked={form.parallelisable}
					onChange={e => change({ parallelisable: e.target.checked })} />Parallelisable · Allow overlap within lane limits</label>
			</> },
		{ name: "Task", summary: types[settings.taskType],
			detail: [workflowLabel(settings), selected?.workflow && requirements(selected.workflow), settings.taskType === "planning" &&
				(settings.output ? outputs[settings.output] : "No output preference"), selected?.group?.name || settings.group || "No group"]
				.filter(Boolean).join(" · "),
			fields: <TaskFields {...controls} /> },
		{ name: "Agent", summary: getAgentIdentity(settings.worker || options?.defaults.worker || "Project default").label + " · " + model,
			detail: [settings.effort || selected?.model?.defaultEffort || "Default effort",
				reselect ? "Choose approval policy" : rolePolicy(harness, leadValue).summary, leadMemories(q),
				settings.budget ? "$" + settings.budget + " USD" : "Unlimited"].filter(Boolean).join(" · "),
			fields: <>
				<AgentFields {...controls}>
					<QueueApproval name="Lead" harness={harness} client={client} project={scope.project}
						model={selected?.modelId || selected?.model?.id || settings.model} reselect={reselect}
						inherited={savedPolicy === undefined && leadValue !== undefined} value={leadValue}
						change={permissions => change({ leadPolicyFor: harness, settings: { ...q,
							lead: { ...q.lead, agentConfig: { ...q.lead.agentConfig, permissions } } } })} />
					{/* The phone cannot verify the memory directory. Only allow opting out. */}
					{(settings.worker !== "claude-code" || q.useMemories) && <div className="memory-choice">
						<SettingSwitch label={settings.worker === "claude-code" ? "Saved AO memory preference" : "Use memories"}
							enabled={!!q.useMemories} disabled={!q.useMemories}
							help={settings.worker === "claude-code" ? "Claude Code ignores this saved preference." :
								"Check the memory directory and enable memories on Desktop."}
							change={() => change({ settings: { ...q, useMemories: false } })} />
					</div>}
				</AgentFields>
				{!!q.taskAgents.length && <section>
					<strong>Task agents · {q.taskAgents.length}</strong>
					{q.taskAgents.map(a => <QueueApproval key={a.name} name={a.name} harness={a.harness}
						client={client} project={scope.project} value={a.agentConfig?.permissions} model={a.agentConfig?.model}
						change={permissions => change({ settings: { ...q, taskAgents: q.taskAgents.map(row => row === a ?
							{ ...a, agentConfig: { ...a.agentConfig, permissions } } : row) } })} />)}
				</section>}
			</> },
		{ name: "Prerequisites", summary: ids.length ? "Prerequisites · " + ids.length : "Prerequisites",
			detail: ids.length ? dependencyLabel(view, ids[0], item) + (ids.length > 1 ? " +" + (ids.length - 1) : "") : "None",
			fields: <Prerequisites scope={scope} form={form} view={view} item={item} change={change} /> },
		{ name: "Reviewers", summary: "Reviewers",
			detail: <ReviewerSummary panel={panel} form={form} options={options} models={reviewerModels?.byHarness} />,
			fields: <ReviewFields panel={panel} form={form} change={change} options={options} client={client} remember={reviewerModels?.remember} /> },
	];
}

export function Prerequisites({ scope, view, item, form, change }: Fields & { scope: Scope; view: Queue; item?: Item }) {
	const [open, show] = useState(false);
	const [query, search] = useView(scope, "search", "");
	const [limit, more] = useState(30);
	const selected = form.dependencyIds;
	const blocked = cycleTargets(view, item?.id);
	const term = query.trim().toLowerCase();
	const rows = open ? view.items.filter(row => row.id !== item?.id &&
		(!term || (row.id + " " + dependencyLabel(view, row.id)).toLowerCase().includes(term))) : [];
	function remove(id: string) { change({ dependencyIds: selected.filter(d => d !== id) }); }
	return <section className="prerequisites" data-anchor="links">
		<div className="queue-bar"><strong>Depends on · {selected.length}</strong>
			<button className="ghost" onClick={() => show(true)}><PlusIcon />Choose</button></div>
		<small>Wait for success in any lane. Links don’t change queue position.</small>
		{selected.map(id => <div className="row" key={id}>
			<span>{dependencyLabel(view, id, item)}</span>
			<button className="ghost" aria-label={"Remove prerequisite " + dependencyLabel(view, id, item)}
				onClick={() => remove(id)}><XIcon /></button>
		</div>)}
		{open && <Sheet title="Depends on" close={() => show(false)}
			actions={<button onClick={() => show(false)}>Done · {selected.length} selected</button>}>
			<section className="new-task">
				<TextField scope={scope} label="Search prerequisites" value={query} maxLength={160}
					placeholder="Title, ID, lane or outcome" change={value => { search(value); more(30); }} />
				{view.hasMore && <small>Only the first {view.items.length} items are available. The host checks the full graph.</small>}
				{!rows.length && <p>{term ? "No matches." : "No other items in this project."}</p>}
				{rows.slice(0, limit).map(row => {
					const checked = selected.includes(row.id);
					const reason = checked ? "" : blocked.has(row.id) ? "Would create a cycle" :
						row.outcome === "cancelled" ? "Cancelled work cannot succeed" : "";
					return <label className="choice dependency" key={row.id}>
						<input type="checkbox" checked={checked} disabled={!!reason} onChange={() => checked ?
							remove(row.id) : change({ dependencyIds: [...selected, row.id] })} />
						<span>{dependencyLabel(view, row.id)}<small>{row.id}{reason && " · " + reason}</small></span>
					</label>;
				})}
				{rows.length > limit && <button className="inline-action" onClick={() => more(limit + 30)}><ChevronDown />Show more</button>}
			</section>
		</Sheet>}
	</section>;
}

type Reviewer = Item["settings"]["reviewer"];

function reviewerValue({ harness, agentConfig }: Reviewer, active: boolean, panel?: boolean, policyFor?: string, models?: WorkOptions["models"]) {
	if (!harness) return "Not configured";
	if (!known(harness)) return join(!active && "Inactive", "Unavailable agent");
	// Like the outgoing queue review, omitted overrides mean provider defaults.
	const { modelLabel, effortLabel } = roleDetails(agentConfig ?? {});
	const model = agentConfig?.model === "default" ? undefined : models?.find(m => m.id === agentConfig?.model);
	const policy = rolePolicy(harness, agentConfig?.permissions, true);
	const reselect = !policy.fixed && policyFor && policyFor !== harness;
	return <>
		<span className="reviewer-model">{join(getAgentIdentity(harness).label, agentConfig?.mode, model?.label || modelLabel)}</span>
		{join(!active && "Inactive", (model?.unavailableReason || model?.requiresVersion) && "Model unavailable",
			effortLabel, !panel && (reselect ? "Choose approval policy again" : policy.summary))}
	</>;
}

function ReviewerSummary({ form, options, models, panel }: {
	form: QueueForm; options?: WorkOptions; models?: ReviewerModels["byHarness"]; panel?: boolean;
}) {
	const q = form.settings;
	const planning = q.taskType === "planning";
	const autoReview = !planning && q.autoReview;
	const active = reviewersActive(planning, q.autoReview, options?.defaults.workersRequestReview);
	const reviewers = [q.reviewer, ...q.additionalReviewers ?? []];
	const configured = reviewers.some(r => r.harness);
	const sources = reviewerSources(form);
	return <>
		Auto Review {autoReview ? "on" : "off"} · Auto Merge {!planning && q.autoMerge ? "on" : "off"}
		{active && !autoReview && " · Lead instructed to request PR reviews"}
		{(autoReview || configured) && <span className="reviewer-summary">
			{reviewers.map((reviewer, i) => {
				const { harness } = reviewer;
				const catalogue = models?.get(harness) ?? (options?.defaults.worker === harness ? options.models : undefined);
				return <span key={i} className="reviewer-slot">
					<span>{i ? "Supporting " + i : "Primary"}</span>
					<span>{reviewerValue(reviewer, active, panel, sources[i]?.policyFor, catalogue)}</span>
				</span>;
			})}
		</span>}
	</>;
}

export function ReviewFields({ form, change, options, client, remember, panel }: Fields & {
	options?: WorkOptions; client?: PairedClient; remember?: ReviewerModels["remember"]; panel?: boolean;
}) {
	const q = form.settings;
	const extra = q.additionalReviewers ?? [];
	const reviewers = [q.reviewer, ...extra];
	const sources = reviewerSources(form);
	const patch = (next: Partial<typeof q>, reviewerSources = sources) => change({ settings: { ...q, ...next }, reviewerSources });
	const [expanded, expand] = useState(false);
	const configured = reviewers.some(r => !!r.harness);
	const planning = q.taskType === "planning";
	return <>
		{planning ? <p>Planning results require acceptance. PR automation stays off.</p> :
			<small>Publisher · Confirm the host account at Review if a workflow requires a combined review.</small>}
		{!planning && <label className="choice"><input type="checkbox" checked={q.autoReview}
			onChange={e => { expand(false); patch({ autoReview: e.target.checked }); }} />Auto Review eligible PR revisions</label>}
		{!q.autoReview && configured && <button className="ghost setting-summary" aria-expanded={expanded}
			onClick={() => expand(!expanded)}>Saved reviewers · Auto Review off</button>}
		{panel && <p>{panelAccess(options?.defaults)}</p>}
		{(q.autoReview || expanded) && reviewers.map((r, i) => <section key={sources[i].original ?? "new-" + i} className="work-grid queue-reviewer">
			<ReviewerFields panel={panel} value={r} remember={remember} label={reviewerName(i)} options={options} client={client}
				reselect={!!sources[i].policyFor && sources[i].policyFor !== r.harness}
				change={(next, policyChanged) => patch(i ? { additionalReviewers: extra.map((row, n) => n + 1 === i ? next : row) } :
					{ reviewer: next }, policyChanged ? sources.map((source, n) => i === n ?
						{ ...source, policyFor: next.agentConfig?.permissions ? next.harness : undefined } : source) : sources)} />
			{i > 0 && !planning && <button className="ghost wide-choice" onClick={() => patch({
				additionalReviewers: extra.filter((_, n) => n + 1 !== i),
			}, sources.filter((_, n) => n !== i))}>Remove reviewer {i}</button>}
		</section>)}
		{q.autoReview && extra.length < 8 && <button className="inline-action" onClick={() => patch({
			additionalReviewers: [...extra, { harness: "" }],
		}, [...sources, { original: null }])}>
			<PlusIcon />Add supporting reviewer</button>}
		{!planning && <label className="choice"><input type="checkbox" checked={!!q.autoMerge}
			onChange={e => patch({ autoMerge: e.target.checked })} />Auto Merge when the host’s checks pass</label>}
	</>;
}
