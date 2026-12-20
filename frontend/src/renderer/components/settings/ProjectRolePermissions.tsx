import { SettingsOptionMenu } from "./SettingsOptionMenu";

export function ProjectRolePermissions({ role, agent, value, onChange, label: customLabel, triggerVariant }: { role: "worker" | "orchestrator" | "reviewer"; agent: string; value: string; onChange: (value: string) => void; label?: string; triggerVariant?: "secondary" | "ghost" }) {
	const label = customLabel ?? `${roleLabels[role]} approval`;
	const restrictedReviewer = role === "reviewer" && agent === "deepseek-harness";
	const values = [...(agent === "codex" ? [] : ["default"]), "auto", "accept-edits", "bypass-permissions"];
	const options = values.map((permission) => ({
		value: permission,
		label: permission === "default"
			? restrictedReviewer ? "Read-only (default)" : agent === "claude-code" ? "Use Claude permissions" : "Use agent permissions"
			: permission === "accept-edits" ? "Accept edits" : permission === "auto" ? "Auto" : "Bypass permissions",
	}));
	return <SettingsOptionMenu aria-label={label} value={value === "default" && agent === "codex" ? "bypass-permissions" : value || (restrictedReviewer ? "default" : "auto")} options={options} placeholder="Agent permissions not reported" triggerClassName="w-fit" triggerVariant={triggerVariant} onChange={onChange} />;
}

export const roleLabels = { worker: "Worker", orchestrator: "Orchestrator agent", reviewer: "Reviewer" };
