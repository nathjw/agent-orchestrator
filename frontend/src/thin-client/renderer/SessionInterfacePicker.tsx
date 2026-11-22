import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { useTranslation } from "react-i18next";
import type { ApprovalMode } from "../../renderer/types/conversation";

export function SessionInterfacePicker({ value, onChange, chatAvailable, terminalAvailable, disabled }: {
	value: "chat" | "tui";
	onChange: (value: "chat" | "tui") => void;
	chatAvailable: boolean;
	terminalAvailable: boolean;
	disabled: boolean;
}) {
	return <div className="flex items-center gap-1 text-xs text-muted-foreground">
		<span>Start in</span>
		<SettingsOptionMenu
			aria-label="Session interface"
			value={value}
			onChange={onChange}
			disabled={disabled}
			options={[
				{ value: "chat", label: "Chat UI", disabled: !chatAvailable },
				{ value: "tui", label: "Terminal UI", disabled: !terminalAvailable },
			]}
			triggerVariant="ghost"
		/>
	</div>;
}

export function SessionApprovalPicker({ value, modes, disabled, onChange }: {
	value: ApprovalMode;
	modes?: ApprovalMode[];
	disabled: boolean;
	onChange: (value: ApprovalMode) => void;
}) {
	const { t } = useTranslation();
	const available: ApprovalMode[] = modes ?? ["default", "auto", "accept-edits", "bypass-permissions"];
	const visible = available.includes(value) ? available : [value, ...available];
	return <SettingsOptionMenu
		aria-label="Session approval"
		value={value}
		onChange={onChange}
		disabled={disabled || available.length === 0}
		triggerVariant="ghost"
		options={visible.map((mode) => ({
			value: mode,
			disabled: !available.includes(mode),
			label: t(mode === "default" ? "settings.project.permissionUseAgent" : mode === "auto" ? "settings.project.permissionAuto" : mode === "accept-edits" ? "settings.project.permissionAcceptEdits" : "settings.project.permissionBypass"),
		}))}
	/>;
}
