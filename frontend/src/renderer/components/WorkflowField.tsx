import { useQuery } from "@tanstack/react-query";
import { agentModelsQueryOptions } from "../hooks/useAgentModelsQuery";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { modelIdLabel } from "../lib/model-labels";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { AgentModelField } from "./settings/ProjectAgentRoleControls";
import { useId, useRef } from "react";

export const input = "max-w-full rounded border border-border bg-background px-2 py-1 min-w-0";
export const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";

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
	const modelLabel = modelIdLabel(model);
	const modeOnly = catalog?.selectionMode === "mode";
	const missing = model && model !== "default" && catalog?.customModelEntry === "none" &&
		!catalog.models?.some(item => item.id === model);
	// TaskModelSelection reports model then effort synchronously for one
	// menu choice. Commit both values in the final callback for one Undo.
	const pendingModel = useRef<string | undefined>(undefined);
	if (readOnly) {
		return (
			<div data-repair="settings" tabIndex={-1} className="flex flex-wrap gap-x-4 gap-y-1 py-1">
				<span>Harness · {harness || "default"}</span>
				<span>Model · {modelLabel || "default"}</span>
				<span>Effort · {effort || "default"}</span>
			</div>
		);
	}
	return (
		<div data-repair="settings" tabIndex={-1} className="flex flex-wrap items-center gap-2">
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
			{missing && <p className="text-error">{modelLabel} unavailable. Choose another model or use defaults.</p>}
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
				<span>Model · {modelLabel || "unset"} / Effort · {effort || "unset"}</span>
				{(model !== "default" || effort !== "default") && <button type="button" className="underline"
					onClick={() => onChange({ harness, model: "default", effort: "default" })}>Use defaults</button>}
			</div>}
		</div>
	);
}
