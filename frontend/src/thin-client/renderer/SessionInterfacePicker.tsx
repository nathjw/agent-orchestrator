import { approvalCopyFor } from "../../../../packages/product-ui/src/approval";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import type { ApprovalMode } from "../../renderer/types/conversation";

export function SessionInterfacePicker({ value, onChange, chatAvailable, disabled }: {
	value: "chat" | "tui";
	onChange: (value: "chat" | "tui") => void;
	chatAvailable: boolean;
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
				{ value: "tui", label: "Terminal UI" },
			]}
			triggerVariant="ghost"
		/>
	</div>;
}

export function SessionApprovalPicker({ value, modes, disabled, onChange, harness, placeholder, triggerClassName }: {
	value?: ApprovalMode;
	harness?: string;
	placeholder?: string;
	triggerClassName?: string;
	modes?: ApprovalMode[];
	disabled: boolean;
	onChange: (value: ApprovalMode) => void;
}) {
	const available: ApprovalMode[] = modes ?? ["default", "auto", "accept-edits", "bypass-permissions"];
	const visible = !value || available.includes(value) ? available : [value, ...available];
	const copy = harness ? approvalCopyFor(harness) : undefined;
	return <SettingsOptionMenu
		aria-label={harness ? "Approval policy" : "Session approval"}
		placeholder={placeholder}
		triggerClassName={triggerClassName}
		value={value ?? ""}
		onChange={mode => { if (mode) onChange(mode); }}
		renderMenuItem={copy && (({ value: mode, label }) => mode && <div className="max-w-64 whitespace-normal">
			<div>{label}</div>
			<div className="text-xs text-muted-foreground">{copy[mode].description}</div>
		</div>)}
		disabled={disabled || available.length === 0}
		triggerVariant="ghost"
		options={visible.map((mode) => ({
			value: mode,
			disabled: !available.includes(mode),
			label: copy?.[mode].label ?? (mode === "default" ? "Use agent permissions" : mode === "auto" ? "Auto" : mode === "accept-edits" ? "Accept edits" : "Bypass permissions"),
		}))}
	/>;
}
