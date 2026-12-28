import { useMemo, useRef } from "react";

export const mergeHelp = "Until turned off, AO can merge current and future tracked PRs on this task when checks pass, even if the agent is idle.";

export function SettingSwitch({ label, enabled, revision, help, disabled, change }: {
	label: string; enabled: boolean; revision?: number; help: string; disabled: boolean; change: (enabled: boolean) => void;
}) {
	// A live refresh can change the action between press and click. Keep
	// the node and focus, but require a fresh press for the new choice.
	const choice = useMemo(() => ({ enabled, revision, disabled }), [enabled, revision, disabled]);
	const pressed = useRef<typeof choice>(undefined);
	function start() { pressed.current = choice; }
	function activate() {
		const previous = pressed.current;
		pressed.current = undefined;
		// Assistive technologies can activate a switch with just a click.
		if (!previous || previous === choice) change(!enabled);
	}
	return <>
		<button type="button" className="ghost setting-switch" role="switch" aria-label={label} aria-checked={enabled}
			aria-description={help} disabled={disabled} onClick={activate}
			onPointerDown={start} onPointerCancel={() => { pressed.current = undefined; }}
			onKeyDown={event => { if (!event.repeat && (event.key === " " || event.key === "Enter")) start(); }}>
			{label} <span aria-hidden="true" />
		</button>
		<small>{help}</small>
	</>;
}
