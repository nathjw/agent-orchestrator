export function SettingSwitch({ label, enabled, help, disabled, change }: {
	label: string; enabled: boolean; help: string; disabled: boolean; change: (enabled: boolean) => void;
}) {
	return <>
		<button type="button" className="ghost setting-switch" role="switch" aria-label={label} aria-checked={enabled}
			aria-description={help} disabled={disabled} onClick={() => change(!enabled)}>
			{label} <span aria-hidden="true" />
		</button>
		<small>{help}</small>
	</>;
}
