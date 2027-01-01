import { cleanRun, nextConversation } from "../../../../packages/product-ui/src/schedule-conversation";
import { draftPermission } from "../../../../packages/product-ui/src/schedule-drafts";
import { filePolicy, nextFile, reportsPolicy } from "../../../../packages/product-ui/src/schedule-file";
import { approvalCopyFor } from "../../../../packages/product-ui/src/approval";
import { Bot, FileText, MessageSquare, Monitor, ShieldCheck } from "../../renderer/components/app-icons";
import { conversationSummary, disposable, validRepositories, type Repository } from "../../../../packages/product-ui/src/schedule-workspace";
import { Repositories } from "./AutomationRepositories";
import { MemoryOptIn } from "../../renderer/components/MemoryOptIn";
import { TurnSettingsBar } from "../../renderer/components/chat/TurnSettingsBar";
import { formatEffortLabel } from "../../renderer/components/settings/EffortPicker";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { fallbackEffort } from "../../renderer/lib/effort";
import { agentLabel } from "../../renderer/lib/agent-options";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { memoryLabel, policies, policyLabel, type Agent } from "./automation-draft";
import { control, field } from "./AutomationSchedule";
import { SessionApprovalPicker } from "./SessionInterfacePicker";
import type { Automation, Run } from "./automation-queries";
import type { useAutomationAgent } from "./useAutomationAgent";

export function AgentFields({ hostId, projectId, agent, selection, change, switchAgent, disabled }: {
	hostId: string;
	projectId?: string;
	agent: Agent;
	selection: ReturnType<typeof useAutomationAgent>;
	change: (patch: Partial<Agent>) => void;
	switchAgent: (harness: string, model?: string, effort?: string) => void;
	disabled: boolean;
}) {
	const { approvalMode, useMemories } = agent;
	const { modelId: model, effort } = selection;
	const { harness, agents, choice, models, options, loading, accountLabel, accountId } = selection;
	const modes = policies(choice);
	const selected = modes.find(mode => mode === approvalMode);
	const source = choice?.memoryStatus === "available" && (choice.memoryScope === "host" || choice.memoryScope === "project")
		? choice.memoryScope : undefined;
	const unsupported = harness === "claude-code" || choice?.memoryStatus === "unsupported";
	const memory = (on: boolean) => change({ useMemories: on, memoryScope: on && source ? source : "" });
	const updateIdentity = (patch: Partial<Agent>) => {
		void selection.refreshCapabilities();
		change({ ...patch, approvalMode: selected === "auto" ? selected : "" });
	};
	if (!harness) return loading ? <p role="status">Checking available agents…</p> : null;
	return <>
		<div className="flex min-w-0 flex-wrap items-center gap-1 rounded-md border border-border bg-input/50 p-1">
			<TurnSettingsBar key={agent.model ? undefined : JSON.stringify([projectId, model])} harness={harness} showApprovalMode={false} disabled={disabled || loading}
				models={models.map(m => ({ id: m.id, displayName: m.label, default: !!m.isDefault,
					efforts: m.efforts, defaultEffort: m.defaultEffort, unavailableReason: m.unavailableReason }))}
				settings={{ model: model || undefined, reasoningEffort: effort || undefined }}
				onChange={(next, pickedField) => {
					// A model pick or favorite pins the inherited model even when the ID matches.
					const pin = !agent.model && pickedField === "model";
					if (!pin && (next.model ?? "") === model) return change({ effort: next.reasoningEffort ?? "" });
					const picked = models.find(m => m.id === next.model);
					const levels = picked?.efforts ?? [];
					const preferred = picked?.defaultEffort;
					const level = preferred && levels.includes(preferred) && preferred !== "default" ? preferred : fallbackEffort(levels);
					updateIdentity({ model: next.model ?? "", effort: next.reasoningEffort ?? level ?? "" });
				}}
				agentSwitch={{
					hostId, projectId: projectId || STANDALONE_WORKSPACE_ID, agents, disabled,
					pickerLabel: "Agent, model, effort and account",
					onPendingChange: next => {
						if (!next || next.harness === harness) return;
						void selection.refreshCapabilities();
						switchAgent(next.harness, next.model, next.effort ?? next.shownEffort);
					},
					account: options.length ? {
						options, value: accountId, disabled: options.length === 1 && options[0].id === accountId,
						onPick: id => updateIdentity({ accountId: id }),
					} : undefined,
				}} />
			<span className="max-w-[45%] truncate px-2 text-xs text-muted-foreground" title={accountLabel}>{accountLabel}</span>
		</div>
		{loading && <p role="status" className="text-xs text-muted-foreground">Checking agent settings…</p>}
		{agent.effort && !selection.model?.efforts?.includes(agent.effort) && !loading &&
			<Button variant="quiet" onClick={() => change({ effort: "" })}>Reset effort</Button>}
		<div className={field}>Approval policy
			<SessionApprovalPicker harness={harness} triggerClassName={control} value={selected} modes={modes}
				disabled={disabled || selection.selecting || loading} onChange={mode => change({ approvalMode: mode })}
				placeholder={approvalMode ? "Saved policy unavailable" : modes.length ? "Choose a policy" : "None available"} />
			<p className="text-xs font-normal text-muted-foreground">{selected ? approvalCopyFor(harness)[selected].description + "." :
				"Only policies that run without human approval are available."} Work-item permissions are separate.</p>
		</div>
		<div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
			{!unsupported && <MemoryOptIn harness={harness} value={useMemories} disabled={disabled || selection.selecting || loading} onChange={memory} source={source} />}
			{unsupported && useMemories && <Button variant="quiet" onClick={() => memory(false)}>Turn off AO memories</Button>}
			<span>{harness === "claude-code" ? "Claude Code uses its own memories. AO memories are unavailable."
				: unsupported ? "This agent does not support AO memories."
				: source ? (source === "host" ? projectId ? "Host memories (fallback)" : "Host memories" : "Project memories") + " · Available across runs"
				: choice?.memoryStatus === "unconfigured" ? "Configure a memory folder in Host settings to use AO memories."
				: "AO memories unavailable. Check the memory folder and refresh settings."}</span>
			{!unsupported && !source && <Button variant="quiet" size="xs" onClick={() => void selection.refreshCapabilities()}>Refresh settings</Button>}
		</div>
	</>;
}

export function modelSummary(selection: ReturnType<typeof useAutomationAgent>) {
	const model = selection.model?.label || selection.modelId || "Default model";
	const effort = selection.effort || selection.model?.defaultEffort;
	return effort ? model + " · " + formatEffortLabel(effort) + " effort" : model;
}

export function AgentSummary({ manual, agent, invalidTrigger, invalidFile, conversationReset, source, fileReset, account, projectId, repositories, instructions, reviewingMemory, modelLabel, switched }: {
	manual?: boolean;
	invalidTrigger?: boolean;
	modelLabel: string;
	agent: Partial<Agent> & Pick<Automation, "enabled" | "prompt" | "trigger" | "continueConversation" | "compactAfterSuccess" | "checkpointName" | "checkpoint" | "checkpointGeneration" | "latestRun" | "draftGrant">;
	invalidFile?: boolean;
	source?: Run | null;
	conversationReset?: boolean;
	fileReset?: boolean;
	switched?: boolean;
	account?: string;
	projectId?: string;
	instructions?: string;
	repositories?: Repository[];
	reviewingMemory?: boolean;
}) {
	const conversation = conversationSummary(agent, switched);
	const clean = !invalidFile && cleanRun(agent);
	const event = agent.trigger?.kind === "event" ? agent.trigger : undefined;
	const missingBranches = !!projectId && !validRepositories(repositories);
	const workItems = <p className="[overflow-wrap:anywhere]">{draftPermission(agent.draftGrant, agent.enabled)} · Automatic publishing, Auto Review and Auto Merge off</p>;
	const identity = <div className="space-y-3">
		<div className="flex gap-2"><Bot /><div>
			<strong>{agent.harness ? agentLabel(agent.harness) : "Choose an agent"} · {account || agent.accountId || "Default login"}</strong>
			{modelLabel}
		</div></div>
		<div className="flex gap-2"><ShieldCheck /><div>
			<strong>{agent.draftGrant && "Tool approval policy · "}{policyLabel(agent.harness, agent.approvalMode)}</strong>{memoryLabel(agent)}{projectId && agent.memoryScope === "host" && agent.useMemories && " (fallback)"}
			{reviewingMemory && " · Needs review"}
		</div></div>
		<div className="flex gap-2"><Monitor /><div><strong>{projectId || "No repository"}</strong>
			{projectId ? "New private worktree" : "New temporary folder"} for each run</div></div>
		{event && missingBranches ? <p>Branch details unavailable for this event subscription.</p>
			: projectId && <Repositories project={projectId} rows={repositories} />}
		<div className="flex gap-2"><MessageSquare /><div><strong>{conversation.title}</strong>{conversation.detail}
			{agent.continueConversation && <p>{nextConversation(agent, source ?? agent.latestRun, switched || conversationReset)}</p>}
			{clean && <p>{clean}</p>}
			</div></div>
		<div className="flex gap-2"><FileText /><div><strong>Saved file · {invalidFile ? "Check file name" : agent.checkpointName || "Off"}</strong>
			{(agent.checkpointName || agent.checkpoint?.status === "missing") && <p>{nextFile(agent, agent.checkpointName, switched || fileReset)}</p>}
			{reportsPolicy}</div></div>
	</div>;
	return <div className="space-y-4 text-xs text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0 [&_strong]:block [&_strong]:text-sm [&_strong]:text-foreground">
		{identity}
		<p className="text-success">Tools allowed by policy · Artifact output available</p>
		<p className="rounded-md bg-interactive-active p-3">{disposable}</p>
		{workItems}
		<Dialog>
			<DialogTrigger asChild><Button variant="ghost" disabled={invalidTrigger || invalidFile || !agent.prompt.trim() || missingBranches && !event}><FileText />Preview full brief</Button></DialogTrigger>
			<DialogContent className={settingsDialogContentClass} showCloseButton={false}>
				<DialogTitle className={settingsDialogHeaderClass}>Agent brief</DialogTitle>
				<div className={settingsDialogBodyClass + " [overflow-wrap:anywhere]"}>
					<DialogDescription>{manual ? "Manual run with your instructions and no event input." : event ? "Each matching event starts a run with your instructions." : "Each run receives your instructions and its schedule details."}</DialogDescription>
					{identity}
					<strong>Your instructions</strong>
					<p className="select-text whitespace-pre-wrap [overflow-wrap:anywhere]">{agent.prompt.trim()}</p>
					<strong className="border-t pt-4">Added by AO</strong>
					{manual ? <p>AO marks the trigger as manual. The event cursor stays unchanged.</p> : event ? <p>AO supplies the run ID, automation ID, saved revision and matching event from {event.source} as untrusted data.</p>
						: <p>AO supplies the run ID, automation ID, saved revision, scheduled instant and time zone as untrusted data.</p>}
					{agent.checkpointName && !instructions && <p>{filePolicy(agent.checkpointName)}</p>}
					<p>{instructions || "Use permitted Chat tools. Register deliverables as AO artifacts. AO keeps the answer, conversation and registered artifacts. Local changes are discarded."}</p>
					{workItems}
				</div>
				<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
			</DialogContent>
		</Dialog>
	</div>;
}
