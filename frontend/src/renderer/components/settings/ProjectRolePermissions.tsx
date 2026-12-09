import { useTranslation } from "react-i18next";
import { SettingsOptionMenu } from "./SettingsOptionMenu";

export function ProjectRolePermissions({ role, agent, value, onChange, label: customLabel, triggerVariant }: { role: "worker" | "orchestrator" | "reviewer"; agent: string; value: string; onChange: (value: string) => void; label?: string; triggerVariant?: "secondary" | "ghost" }) {
	const { t } = useTranslation();
	const label = customLabel ?? t("settings.project.roleApproval", { role: t(`settings.models.${role}Role`) });
	const restrictedReviewer = role === "reviewer" && agent === "deepseek-harness";
	const values = [...(agent === "codex" ? [] : ["default"]), "auto", "accept-edits", "bypass-permissions"];
	const options = values.map((permission) => ({ value: permission, label: permission === "default" ? restrictedReviewer ? t("reviewerSettings.readOnlyDefault") : t(agent === "claude-code" ? "settings.project.permissionUseClaude" : "settings.project.permissionUseAgent") : t(permission === "accept-edits" ? "settings.project.permissionAcceptEdits" : permission === "auto" ? "settings.project.permissionAuto" : "settings.project.permissionBypass") }));
	return <SettingsOptionMenu aria-label={label} value={value === "default" && agent === "codex" ? "bypass-permissions" : value || (restrictedReviewer ? "default" : "auto")} options={options} placeholder={t("settings.project.permissionNotReported")} triggerClassName="w-fit" triggerVariant={triggerVariant} onChange={onChange} />;
}
