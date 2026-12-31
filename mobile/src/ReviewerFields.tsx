import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Plus, X } from "lucide-react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { Choice } from "./Choice";
import type { PairedClient, ReviewerConfig, TaskReviewer } from "./client";
import { useLive } from "./discovery";
import { memoryChoice } from "./LaunchMemories";
import { QueueApproval } from "./QueueApproval";
import { rolePreferences } from "./queueItemForm";
import { reviewerName, rolePolicy } from "./queuePolicy";
import { SettingSwitch } from "./SettingSwitch";
import { useDelayedNotice } from "./Status";
import { join, roleLabel } from "./WorkFacts";
import type { WorkOptions } from "./workSettings";

export function ReviewerFields({ value, label, options, client, reselect, change, remember, task, panel }: {
	remember?: (result: { agentId: string; models: WorkOptions["models"] }) => void;
	task?: boolean;
	panel?: boolean;
	value: ReviewerConfig; label: string; options?: Pick<WorkOptions, "agents" | "project">; client?: PairedClient;
	reselect?: boolean; change: (value: ReviewerConfig, policyChanged?: boolean) => void;
}) {
	const agent = value.harness;
	const query = useLive(agent ? client : undefined, options?.project ?? "", "reviewer/" + agent,
		async (api, signal) => (await api.read("getAgentModels", { agent }, signal)).body);
	useEffect(() => {
		if (query.value?.agentId === agent) remember?.(query.value);
	}, [query.value, agent, remember]);
	const models = query.value?.agentId === agent ? query.value.models : [];
	const config = value.agentConfig ?? {};
	const selected = task && config.model === "default" ? "" : config.model ?? "";
	const model = models.find(m => selected ? m.id === selected : m.isDefault);
	return <>
		<Choice label={label} caption={task ? "Agent" : undefined} wide value={agent} rows={[["", "Choose reviewer", true], ...(options?.agents ?? []).map(a =>
			[a.id, getAgentIdentity(a.id).label, a.installation.state === "not_installed"] as [string, string, boolean])]}
			change={harness => change({ ...value, harness, agentConfig: panel ? {} : task ?
				{ useMemories: config.useMemories } : rolePreferences(value.agentConfig) }, panel)} />
		<Choice label={label + " model"} caption={task ? "Model" : undefined} value={selected} rows={[["", "Default"],
			...models.map(m => [m.id, m.label || m.id, !!(m.unavailableReason || m.requiresVersion)] as [string, string, boolean])]}
			change={model => change({ ...value, agentConfig: { ...config, model: model || undefined, effort: undefined, ...(task && { mode: undefined }) } })} />
		<Choice label={label + " effort"} caption={task ? "Effort" : undefined} value={task && config.effort === "default" ? "" : config.effort ?? ""} rows={[["", "Default"],
			...(model?.efforts ?? []).map(e => [e, e] as [string, string])]}
			change={effort => change({ ...value, agentConfig: { ...config, effort: effort || undefined } })} />
		{agent && !panel && <QueueApproval name={label} harness={agent} reviewer task={task} client={client} project={options?.project ?? ""}
			model={selected || model?.id} value={config.permissions} reselect={reselect}
			change={permissions => change({ ...value, agentConfig: { ...config, permissions } }, true)} />}
		{task && !panel && options && agent !== "claude-code" && <ReviewerMemory client={client} project={options.project} agent={agent}
			enabled={!!config.useMemories} change={useMemories => change({ ...value, agentConfig: { ...config, useMemories } })} />}
		{query.error && <p className="wide-choice" role="alert">Can’t load reviewer models. Saved settings are kept.
			<button className="inline-action" onClick={query.refresh}>Retry models</button></p>}
	</>;
}

function ReviewerMemory({ client, project, agent, enabled, change }: {
	client?: PairedClient; project: string; agent: string; enabled: boolean; change: (value: boolean) => void;
}) {
	const query = useLive(project ? client : undefined, project, agent, async (api, signal) => {
		const { body: { defaults } } = await api.read("getTaskLaunch", { projectId: project, worker: agent }, signal);
		return defaults?.projectId === project && defaults.worker === agent ? memoryChoice(agent, defaults.memories) : undefined;
	}, { watch: false });
	const choice = query.verified && query.value || undefined;
	const pending = client && project && !query.verified && !query.error;
	const progress = useDelayedNotice(pending ? "Checking memories…" : undefined);
	return <div className="memory-choice">
		<SettingSwitch label="Use memories" enabled={enabled} disabled={!choice?.key && !enabled}
			help={choice?.note ?? (pending ? progress ?? "" : "Can’t verify memories for this reviewer.")}
			change={change} />
	</div>;
}

type Editor = { client?: PairedClient; project: string; agents: WorkOptions["agents"]; panel?: boolean } & (
	{ saved?: never; rows: ReviewerConfig[]; change: (next: ReviewerConfig[]) => void } |
	{ saved: number; rows: TaskReviewer[]; change: (next: TaskReviewer[]) => void }
);

// A new task can replace its entire roster. Once created, the host keeps
// each slot in order, including skipped reviewers and their review history.
export function ReviewerEditor(props: Editor) {
	const { agents, client, project, saved = 0 } = props;
	const rows = props.saved !== undefined ? props.rows : props.rows.map(({ harness, agentConfig }, i) =>
		({ id: String(i), disabled: false, harness, agentConfig: agentConfig ?? {} }));
	const [expanded, expand] = useState(props.saved ? 0 : -1);
	const current = useRef<HTMLButtonElement>(null);
	useLayoutEffect(() => {
		current.current?.scrollIntoView?.({ block: "nearest" });
	}, [expanded]);
	function update(next: TaskReviewer[]) {
		if (props.saved !== undefined) props.change(next);
		else props.change(next.map(({ harness, agentConfig }) => ({ harness, agentConfig })));
	}
	function patch(index: number, changes: Partial<TaskReviewer>) {
		update(rows.map((r, i) => i === index ? { ...r, ...changes } : r));
	}
	function add() {
		update([...rows, { id: crypto.randomUUID(), disabled: false, harness: rows[0].harness, agentConfig: {} }]);
		expand(rows.length);
	}
	return <div className="task-reviewers">
		{rows.map((r, i) => {
			const label = reviewerName(i);
			const open = expanded === i;
			const login = agents.find(a => a.id === r.harness)?.authentication.account?.email;
			return <div key={r.id}>
				<button className="ghost setting-summary" aria-expanded={open} ref={open ? current : undefined}
					onClick={() => expand(open ? -1 : i)}>
					<span>{label}{r.disabled && " · Skipped"}
						<small>{roleLabel(r.harness, r.agentConfig)}</small>
						{login && <small>{login}</small>}
						{!open && !props.panel && <small>{join(rolePolicy(r.harness, r.agentConfig.permissions, true).summary,
							r.agentConfig.useMemories && r.harness !== "claude-code" && "Memories on")}</small>}
					</span>
					<ChevronIcon direction={open ? "down" : "right"} />
				</button>
				{open && <div className="setting-fields">
					<div className="work-grid">
						<ReviewerFields task panel={props.panel} label={label} options={{ agents, project }} value={r}
							client={client} change={next => patch(i, next)} />
					</div>
					{i > 0 && (i < saved ? <div>
						<SettingSwitch label={"Require supporting reviewer " + i} enabled={!r.disabled} disabled={false}
							help="Skipping this reviewer also releases the primary reviewer’s wait for their report."
							change={required => patch(i, { disabled: !required })} />
					</div> : <button className="inline-action" onClick={() => {
						update(rows.filter((_, n) => i !== n));
						expand(-1);
					}}><X />Remove supporting reviewer {i}</button>)}
				</div>}
			</div>;
		})}
		{rows.length < 9 ? <button className="inline-action" onClick={add}><Plus />Add supporting reviewer</button> :
			<small>Up to eight supporting reviewers.</small>}
	</div>;
}
