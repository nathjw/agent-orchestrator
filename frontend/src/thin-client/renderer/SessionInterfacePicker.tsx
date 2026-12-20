import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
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
			label: (mode === "default" ? "Use agent permissions" : mode === "auto" ? "Auto" : mode === "accept-edits" ? "Accept edits" : "Bypass permissions"),
		}))}
	/>;
}
