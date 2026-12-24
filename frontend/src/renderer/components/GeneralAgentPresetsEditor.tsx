import { useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { ProjectSettingsRow, ProjectSettingsSection } from "@aoagents/product-ui";
import type { components } from "../../api/schema";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { agentLabel } from "../lib/agent-options";
import { modelIdLabel } from "../lib/model-labels";
import { isLaunchableAgent } from "../lib/agent-select-options";
import { AgentAvatar } from "./AgentAvatar";
import { RequiredAgentField } from "./CreateProjectAgentSheet";
import { Plus, Trash2 } from "./app-icons";
import { formatEffortLabel } from "./settings/EffortPicker";
import { AgentModelField } from "./settings/ProjectAgentRoleControls";
import { ProjectRolePermissions } from "./settings/ProjectRolePermissions";
import { ConfigMemoryOptIn } from "./MemoryOptIn";
import { Button } from "./ui/button";

export type AgentPreset = components["schemas"]["AgentPreset"];

export function generalAgentPresetsError(presets: AgentPreset[]): string | undefined {
	if (presets.length > 100) return "You can add up to 100 agents.";
	const names = new Set<string>();
	for (const preset of presets) {
		const name = preset.name.trim();
		if (!name) return "Enter an agent name.";
		if ([...name].length > 100) return "Use 100 characters or fewer for the name.";
		if (name !== preset.name || /[\p{Cc}]/u.test(name)) return "Use a single-line name without extra spaces.";
		if (names.has(name.toLowerCase())) return `“${name}” is already in this list. Choose a different name.`;
		names.add(name.toLowerCase());
		if (!preset.harness) return `Choose an agent for ${name}.`;
		if (!preset.agentConfig.model && !preset.agentConfig.mode) return `Choose a model for ${name}.`;
		if (!preset.agentConfig.permissions) return `Choose an approval setting for ${name}.`;
	}
	return undefined;
}

function PresetModel({ preset }: { preset: AgentPreset }) {
	const { harness, agentConfig: config } = preset;
	const label = config.model ? modelIdLabel(config.model) : config.mode;
	return <span className="inline-flex min-w-0 items-center gap-1.5">
		<span title={agentLabel(harness)}><AgentAvatar provider={harness} className="size-4" decorative /></span>
		<span className="sr-only">{agentLabel(harness)}</span>
		<span className="max-w-72 truncate font-medium text-settings-label" title={label}>{label}</span>
	</span>;
}

/** Shares the project's catalog/effort/permission controls and save lifecycle. */
export function GeneralAgentPresetsEditor({ value, inherited = [], scope, hostId, memoryDirectory, onChange, onValidityChange, title = "General agents", description = "Agents you can ask for by name." }: {
	title?: string;
 description?: string;
 value: AgentPreset[] | undefined;
	inherited?: AgentPreset[];
	scope: "global" | "project";
	hostId?: string;
 memoryDirectory?: string;
	onChange: Dispatch<SetStateAction<AgentPreset[] | undefined>>;
	onValidityChange: (valid: boolean) => void;
}) {
	const agents = useAgentReadinessQuery(true, hostId);
	const inherits = scope === "project" && value === undefined;
	const presets = value ?? inherited;
	const [invalidRows, setInvalidRows] = useState<Map<number, AgentPreset>>(() => new Map());
	const error = inherits ? undefined : generalAgentPresetsError(presets);
	const [touchedNames, setTouchedNames] = useState<Set<number>>(() => new Set());
	const valid = inherits || (!error && !presets.some((preset, index) => invalidRows.get(index) === preset));
	useEffect(() => onValidityChange(valid), [onValidityChange, valid]);
	const patch = (index: number, change: Partial<AgentPreset>) => onChange((current) => (current ?? inherited).map((preset, i) => i === index ? { ...preset, ...change } : preset));
	const patchConfig = (index: number, change: Partial<AgentPreset["agentConfig"]>) => onChange((current) => (current ?? inherited).map((preset, i) => i === index ? { ...preset, agentConfig: { ...preset.agentConfig, ...change } } : preset));
	return <ProjectSettingsSection title={title}>
		<p className="text-control text-settings-muted">
			{description}
		</p>
		{scope === "project" && <div className="settings-content-row flex flex-wrap items-center justify-between gap-2 rounded-md bg-card">
			<p className="text-sm text-settings-muted">{inherits ? presets.length ? "Using project defaults" : "No agents in project defaults yet." : "Custom for this project"}</p>
			<Button type="button" size="sm" variant="quiet" onClick={() => onChange(inherits ? structuredClone(inherited) : undefined)}>
				{inherits ? "Customize" : "Use project defaults"}
			</Button>
		</div>}
		{inherits ? presets.length ? <div className="settings-grouped-rows">
			{presets.map((preset) => <ProjectSettingsRow key={preset.name} label={preset.name} className="flex-wrap gap-x-4 gap-y-1">
				<div className="flex min-w-0 flex-wrap items-center justify-end gap-x-2 gap-y-1 text-sm text-settings-muted">
					<PresetModel preset={preset} />
					{preset.agentConfig.effort && <><span aria-hidden="true">·</span><span>{`${formatEffortLabel(preset.agentConfig.effort)} effort`}</span></>}
					<span aria-hidden="true">·</span><span>{preset.agentConfig.permissions === "bypass-permissions" ? "Bypass permissions" : preset.agentConfig.permissions === "accept-edits" ? "Accept edits" : preset.agentConfig.permissions === "auto" ? "Auto" : "Agent default"}</span>
				</div>
			</ProjectSettingsRow>)}
		</div> : null : <>
			{presets.map((preset, index) => <div key={index} role="group" aria-label={`General agent ${index + 1}`} className="settings-grouped-rows">
				<ProjectSettingsRow label="Name"><div className="flex min-w-0 items-center gap-2">
					<input aria-label={`General agent ${index + 1} name`} value={preset.name} maxLength={100} placeholder="e.g. Deepseek" className="h-control-md w-52 min-w-0 rounded-md border border-border bg-transparent px-2 text-sm aria-invalid:border-error" onBlur={() => { setTouchedNames((current) => new Set([...current, index])); if (preset.name !== preset.name.trim()) patch(index, { name: preset.name.trim() }); }} aria-invalid={touchedNames.has(index) && (!preset.name.trim() || presets.some((other, i) => i < index && other.name.trim().toLowerCase() === preset.name.trim().toLowerCase()))} onChange={(event) => patch(index, { name: event.target.value })} />
					<Button type="button" size="icon-sm" variant="quiet" aria-label={`Remove General agent ${index + 1}`} title={preset.name ? `Remove ${preset.name}` : "Remove agent"} onClick={() => onChange(presets.filter((_, i) => i !== index))}><Trash2 aria-hidden="true" /></Button>
				</div></ProjectSettingsRow>
				{touchedNames.has(index) && (!preset.name.trim() || presets.some((other, i) => i < index && other.name.trim().toLowerCase() === preset.name.trim().toLowerCase())) && <p role="alert" className="px-(--settings-row-inset) text-xs text-error">{preset.name.trim() ? "Choose a unique name." : "Enter a name."}</p>}
				<ProjectSettingsRow label="Agent" className="flex-wrap items-start justify-end gap-x-2 gap-y-1.5 [&>:first-child]:mr-auto [&>:first-child]:min-h-control-md [&>:last-child]:contents"><div className="contents"><div className="min-w-0">
					<RequiredAgentField id={`general-agent-${index}`} label={`General agent ${index + 1} harness`} placeholder="Select agent" variant="settings-control" value={preset.harness} hostId={hostId} agents={agents.data?.agents.filter(isLaunchableAgent)} disabled={agents.isFetching && !agents.data} onChange={(harness) => patch(index, { harness, agentConfig: { permissions: preset.agentConfig.permissions || "auto" } })} />
				</div><div className="contents">
					<AgentModelField warningClassName="order-last basis-full px-0" role="worker" roleLabel={`General agent ${index + 1}`} agentId={preset.harness} hostId={hostId} model={preset.agentConfig.model ?? ""} mode={preset.agentConfig.mode ?? ""} effort={preset.agentConfig.effort ?? ""} keepDefaultSelection
						onModelChange={(model) => patchConfig(index, { model })}
						onModeChange={(mode) => patchConfig(index, { mode })}
						onEffortChange={(effort) => patchConfig(index, { effort })}
						onValidityChange={(rowValid) => setInvalidRows((current) => {
							if (current.get(index) === (rowValid ? undefined : preset)) return current;
							const next = new Map(current); if (rowValid) next.delete(index); else next.set(index, preset); return next;
						})} />
				</div></div></ProjectSettingsRow>
				<ProjectSettingsRow label="Approval"><ProjectRolePermissions role="worker" label={`General agent ${index + 1} approval`} agent={preset.harness} value={preset.agentConfig.permissions ?? "auto"} onChange={(permissions) => patchConfig(index, { permissions })} /></ProjectSettingsRow>
				<ProjectSettingsRow label="Memories"><ConfigMemoryOptIn hostId={hostId} directory={memoryDirectory} harness={preset.harness} value={preset.useMemories} defaultEnabled onChange={useMemories => patch(index, {useMemories})} /></ProjectSettingsRow>
			</div>)}
			{presets.length === 0 && <p className="px-(--settings-row-inset) text-sm text-settings-muted">{scope === "project" ? "No agents for this project." : "No agents yet."}</p>}
			<div className="px-(--settings-row-inset)"><Button type="button" size="sm" variant="quiet" disabled={presets.length >= 100} onClick={() => onChange([...presets, { name: "", harness: "", agentConfig: { permissions: "auto" } }])}><Plus aria-hidden="true" />Add agent</Button></div>
		</>}
		{presets.length > 100 && <p role="alert" className="px-(--settings-row-inset) text-xs text-error">You can add up to 100 agents.</p>}
	</ProjectSettingsSection>;
}
