import { useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { ProjectSettingsRow, ProjectSettingsSection } from "@aoagents/product-ui";
import type { components } from "../../api/schema";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { agentLabel } from "../lib/agent-options";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { AgentModelField } from "./settings/ProjectAgentRoleControls";
import { ProjectRolePermissions } from "./settings/ProjectRolePermissions";
import { Button } from "./ui/button";

export type AgentPreset = components["schemas"]["AgentPreset"];

export function generalAgentPresetsError(presets: AgentPreset[]): string | undefined {
	if (presets.length > 100) return "Use at most 100 General agents.";
	const names = new Set<string>();
	for (const preset of presets) {
		const name = preset.name.trim();
		if (!name || name !== preset.name || [...name].length > 100 || /[\p{Cc}]/u.test(name))
			return "Give each General agent a name of 1–100 characters without surrounding whitespace or control characters.";
		if (names.has(name.toLowerCase())) return `General agent names must be unique: ${name}.`;
		names.add(name.toLowerCase());
		if (!preset.harness) return `Choose a harness for ${name}.`;
		if (!preset.agentConfig.model && !preset.agentConfig.mode) return `Choose a model for ${name}.`;
		if (!preset.agentConfig.permissions) return `Choose an approval policy for ${name}.`;
	}
	return undefined;
}

/** Shares the project's catalog/effort/permission controls and save lifecycle. */
export function GeneralAgentPresetsEditor({ value, inherited = [], scope, hostId, onChange, onValidityChange }: {
	value: AgentPreset[] | undefined;
	inherited?: AgentPreset[];
	scope: "global" | "project";
	hostId?: string;
	onChange: Dispatch<SetStateAction<AgentPreset[] | undefined>>;
	onValidityChange: (valid: boolean) => void;
}) {
	const agents = useAgentReadinessQuery(true, hostId);
	const inherits = scope === "project" && value === undefined;
	const presets = value ?? inherited;
	const [invalidRows, setInvalidRows] = useState<Map<number, AgentPreset>>(() => new Map());
	const error = inherits ? undefined : generalAgentPresetsError(presets);
	const valid = inherits || (!error && !presets.some((preset, index) => invalidRows.get(index) === preset));
	useEffect(() => onValidityChange(valid), [onValidityChange, valid]);
	const patch = (index: number, change: Partial<AgentPreset>) => onChange((current) => (current ?? inherited).map((preset, i) => i === index ? { ...preset, ...change } : preset));
	const patchConfig = (index: number, change: Partial<AgentPreset["agentConfig"]>) => onChange((current) => (current ?? inherited).map((preset, i) => i === index ? { ...preset, agentConfig: { ...preset.agentConfig, ...change } } : preset));
	return <ProjectSettingsSection title="General agents">
		<p className="px-(--settings-row-inset) text-sm text-settings-muted">
			Named configurations for independent agents. They keep their own harness, model, effort and approvals; your worker, orchestrator and reviewer settings stay separate.
		</p>
		{scope === "project" && <div className="flex flex-wrap items-center justify-between gap-2 px-(--settings-row-inset)">
			<p className="text-sm text-settings-muted">{inherits ? "Using global defaults" : "Customized for this project"}</p>
			<Button type="button" size="sm" variant="quiet" onClick={() => onChange(inherits ? structuredClone(inherited) : undefined)}>
				{inherits ? "Customize for project" : "Use global defaults"}
			</Button>
		</div>}
		{inherits ? <div className="space-y-2 px-(--settings-row-inset)">
			{presets.length ? presets.map((preset) => <div key={preset.name} className="flex flex-wrap items-baseline justify-between gap-2 rounded-lg border border-border px-3 py-2 text-sm">
				<span className="font-medium">{preset.name}</span><span className="text-settings-muted">{agentLabel(preset.harness)} · {preset.agentConfig.model || preset.agentConfig.mode}{preset.agentConfig.effort ? ` · ${preset.agentConfig.effort}` : ""} · {preset.agentConfig.permissions}</span>
			</div>) : <p className="text-sm text-settings-muted">No General agents configured in Project defaults.</p>}
		</div> : <>
			{presets.map((preset, index) => <div key={index} role="group" aria-label={`General agent ${index + 1}`} className="rounded-lg border border-border">
				<ProjectSettingsRow label="Name"><input aria-label={`General agent ${index + 1} name`} value={preset.name} maxLength={100} placeholder="e.g. Deepseek" className="h-control-md w-52 max-w-full rounded-md border border-border bg-transparent px-2 text-sm" onChange={(event) => patch(index, { name: event.target.value })} /></ProjectSettingsRow>
				<ProjectSettingsRow label="Harness" className="flex-wrap gap-2">
					<RequiredAgentField id={`general-agent-${index}`} label={`General agent ${index + 1} harness`} placeholder="Select harness" variant="settings-control" value={preset.harness} hostId={hostId} agents={agents.data?.agents.filter(isLaunchableAgent)} disabled={agents.isFetching && !agents.data} onChange={(harness) => patch(index, { harness, agentConfig: { permissions: preset.agentConfig.permissions || "auto" } })} />
				</ProjectSettingsRow>
				<ProjectSettingsRow label="Model and effort" className="flex-wrap gap-2"><div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
					<AgentModelField role="worker" roleLabel={`General agent ${index + 1}`} agentId={preset.harness} projectId="" hostId={hostId} model={preset.agentConfig.model ?? ""} mode={preset.agentConfig.mode ?? ""} effort={preset.agentConfig.effort ?? ""} keepDefaultSelection
						onModelChange={(model) => patchConfig(index, { model })}
						onModeChange={(mode) => patchConfig(index, { mode })}
						onEffortChange={(effort) => patchConfig(index, { effort })}
						onValidityChange={(rowValid) => setInvalidRows((current) => {
							if (current.get(index) === (rowValid ? undefined : preset)) return current;
							const next = new Map(current); if (rowValid) next.delete(index); else next.set(index, preset); return next;
						})} />
				</div></ProjectSettingsRow>
				<ProjectSettingsRow label="Approval"><ProjectRolePermissions role="worker" label={`General agent ${index + 1} approval`} agent={preset.harness} value={preset.agentConfig.permissions ?? "auto"} onChange={(permissions) => patchConfig(index, { permissions })} /></ProjectSettingsRow>
				<div className="flex justify-end px-3 pb-2"><Button type="button" size="sm" variant="quiet" aria-label={`Remove General agent ${index + 1}`} onClick={() => onChange(presets.filter((_, i) => i !== index))}>Remove</Button></div>
			</div>)}
			{presets.length === 0 && <p className="px-(--settings-row-inset) text-sm text-settings-muted">No General agents configured.</p>}
			<div className="px-(--settings-row-inset)"><Button type="button" size="sm" variant="quiet" disabled={presets.length >= 100} onClick={() => onChange([...presets, { name: "", harness: "", agentConfig: { permissions: "auto" } }])}>+ General agent</Button></div>
		</>}
		{error && <p role="alert" className="px-(--settings-row-inset) text-xs text-error">{error}</p>}
		<p className="px-(--settings-row-inset) text-xs text-settings-muted">Agents can discover these with <code>ao agent-preset list</code> and start one with <code>--preset NAME</code>.</p>
	</ProjectSettingsSection>;
}
