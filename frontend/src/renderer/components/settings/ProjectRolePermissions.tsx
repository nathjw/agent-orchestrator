import { useTranslation } from "react-i18next";
import { SettingsOptionMenu } from "./SettingsOptionMenu";

export function ProjectRolePermissions({ role, agent, value, runtimeDefaults, onChange, label: customLabel }: { role: "worker" | "orchestrator" | "reviewer"; agent: string; value: string; runtimeDefaults?: boolean; onChange: (value: string) => void; label?: string }) {
	const { t } = useTranslation();
	const label = customLabel ?? t("settings.project.roleApproval", { role: t(`settings.models.${role}Role`) });
	const values = runtimeDefaults ? ["", "default", "auto", ...(agent === "opencode" ? [] : ["accept-edits"]), "bypass-permissions"] : [...(agent === "codex" ? [] : ["default"]), "auto", "accept-edits", "bypass-permissions"];
	const options = values.map((permission) => ({ value: permission, label: permission === "" ? t("settings.cloudProject.sessionPolicy") : permission === "default" ? t(agent === "claude-code" ? "settings.project.permissionUseClaude" : "settings.project.permissionUseAgent") : t(permission === "accept-edits" ? "settings.project.permissionAcceptEdits" : permission === "auto" ? "settings.project.permissionAuto" : "settings.project.permissionBypass") }));
	return <SettingsOptionMenu aria-label={label} value={runtimeDefaults ? value : value === "default" && agent === "codex" ? "bypass-permissions" : value || "auto"} options={options} disabled={runtimeDefaults && !agent} placeholder={t("settings.project.permissionNotReported")} triggerClassName="w-fit" onChange={onChange} />;
}
